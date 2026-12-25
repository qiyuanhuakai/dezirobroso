package skeleton

import (
	"errors"
	"image"
	"image/color"
	"math"
	"sort"
)

// AutoWeightOptions configures automatic multi-bone soft skinning weight generation.
type AutoWeightOptions struct {
	MaxInfluences        int      `json:"max_influences,omitempty"`         // default 4
	FalloffPower         float64  `json:"falloff_power,omitempty"`          // default 2.5
	HeatSmoothIterations int      `json:"heat_smooth_iterations,omitempty"` // default 3
	SmoothLambda         float64  `json:"smooth_lambda,omitempty"`          // default 0.35
	DistanceCutoffRatio  float64  `json:"distance_cutoff_ratio,omitempty"`  // default 0 (unlimited among AllowedBones)
	AllowedBones         []string `json:"allowed_bones,omitempty"`          // optional whitelist of candidate bones
}

// AutoWeightReport summarizes generated multi-bone skinning quality metrics.
type AutoWeightReport struct {
	VertexCount          int            `json:"vertex_count"`
	MultiBoneVertices    int            `json:"multi_bone_vertices"`
	MultiBoneRatio       float64        `json:"multi_bone_ratio"`
	BoneUsageCounts      map[string]int `json:"bone_usage_counts"`
	AvgInfluencesPerVert float64        `json:"avg_influences_per_vert"`
}

func pointToSegmentDist(p, a, b [2]float64) float64 {
	vx, vy := b[0]-a[0], b[1]-a[1]
	len2 := vx*vx + vy*vy
	if len2 < 1e-12 {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := ((p[0]-a[0])*vx + (p[1]-a[1])*vy) / len2
	t = clamp(t, 0, 1)
	cx, cy := a[0]+vx*t, a[1]+vy*t
	return math.Hypot(p[0]-cx, p[1]-cy)
}

// ComputeAutoWeights generates smooth, normalized multi-bone capsule + Laplacian
// heat-diffusion skinning weights across restVerts and triangles.
func ComputeAutoWeights(s *Skeleton, restVerts [][2]float64, triangles []int, opts AutoWeightOptions) (PartSkin, AutoWeightReport, error) {
	if s == nil {
		return PartSkin{}, AutoWeightReport{}, errors.New("skeleton is nil")
	}
	if len(restVerts) == 0 {
		return PartSkin{}, AutoWeightReport{}, errors.New("restVerts is empty")
	}
	if len(s.Bones) == 0 {
		return PartSkin{}, AutoWeightReport{}, errors.New("skeleton has no bones")
	}
	if opts.MaxInfluences <= 0 {
		opts.MaxInfluences = 4
	}
	if opts.FalloffPower <= 0 {
		opts.FalloffPower = 2.5
	}
	if opts.HeatSmoothIterations < 0 {
		opts.HeatSmoothIterations = 0
	}
	if opts.SmoothLambda <= 0 {
		opts.SmoothLambda = 0.35
	}
	if opts.SmoothLambda > 0.9 {
		opts.SmoothLambda = 0.9
	}

	bindPose, err := EvalBindPose(s)
	if err != nil {
		return PartSkin{}, AutoWeightReport{}, err
	}

	// Build candidate bone list.
	allowed := make(map[string]bool, len(opts.AllowedBones))
	for _, bn := range opts.AllowedBones {
		allowed[bn] = true
	}
	var candidates []string
	for _, bn := range bindPose.Order {
		if len(allowed) > 0 && !allowed[bn] {
			continue
		}
		candidates = append(candidates, bn)
	}
	if len(candidates) == 0 {
		return PartSkin{}, AutoWeightReport{}, errors.New("no valid candidate bones for auto weights")
	}

	nv := len(restVerts)
	nb := len(candidates)

	// Measure mesh diagonal for epsilon & cutoff scaling.
	minX, minY := restVerts[0][0], restVerts[0][1]
	maxX, maxY := minX, minY
	for _, v := range restVerts[1:] {
		if v[0] < minX {
			minX = v[0]
		}
		if v[0] > maxX {
			maxX = v[0]
		}
		if v[1] < minY {
			minY = v[1]
		}
		if v[1] > maxY {
			maxY = v[1]
		}
	}
	diag := math.Hypot(maxX-minX, maxY-minY)
	if diag < 1.0 {
		diag = 1.0
	}
	eps := math.Max(1.0, diag*0.04)
	cutoff := 0.0
	if opts.DistanceCutoffRatio > 0 {
		cutoff = diag * opts.DistanceCutoffRatio
	}

	// Compute initial inverse-distance capsule weight matrix [vi][bi].
	weights := make([][]float64, nv)
	for vi, p := range restVerts {
		row := make([]float64, nb)
		var sum, bestW float64
		bestBI := 0
		for bi, bn := range candidates {
			bw := bindPose.Bones[bn]
			bone := bindPose.boneByName[bn]
			var d float64
			if bone.IsPin || bone.Length <= 1e-9 {
				d = vecDist(p, bw.Origin)
			} else {
				d = pointToSegmentDist(p, bw.Origin, bw.Tip)
			}
			w := 1.0 / math.Pow(d+eps, opts.FalloffPower)
			if w > bestW {
				bestW = w
				bestBI = bi
			}
			if cutoff > 0 && d > cutoff {
				continue
			}
			row[bi] = w
			sum += w
		}
		if sum <= 0 {
			row[bestBI] = 1.0
		} else {
			inv := 1.0 / sum
			for bi := range row {
				row[bi] *= inv
			}
		}
		weights[vi] = row
	}

	// Build vertex adjacency from triangles for Laplacian heat-diffusion smoothing.
	if opts.HeatSmoothIterations > 0 && len(triangles) >= 3 && nb > 1 {
		adjSets := make([]map[int]struct{}, nv)
		for i := range adjSets {
			adjSets[i] = make(map[int]struct{})
		}
		for i := 0; i+2 < len(triangles); i += 3 {
			a, b, c := triangles[i], triangles[i+1], triangles[i+2]
			if a < 0 || b < 0 || c < 0 || a >= nv || b >= nv || c >= nv {
				continue
			}
			adjSets[a][b], adjSets[a][c] = struct{}{}, struct{}{}
			adjSets[b][a], adjSets[b][c] = struct{}{}, struct{}{}
			adjSets[c][a], adjSets[c][b] = struct{}{}, struct{}{}
		}
		adj := make([][]int, nv)
		for vi, st := range adjSets {
			for nbIdx := range st {
				adj[vi] = append(adj[vi], nbIdx)
			}
		}
		lam := opts.SmoothLambda
		for iter := 0; iter < opts.HeatSmoothIterations; iter++ {
			next := make([][]float64, nv)
			for vi := 0; vi < nv; vi++ {
				if len(adj[vi]) == 0 {
					cp := make([]float64, nb)
					copy(cp, weights[vi])
					next[vi] = cp
					continue
				}
				row := make([]float64, nb)
				invDeg := 1.0 / float64(len(adj[vi]))
				for bi := 0; bi < nb; bi++ {
					var nSum float64
					for _, ni := range adj[vi] {
						nSum += weights[ni][bi]
					}
					row[bi] = (1.0-lam)*weights[vi][bi] + lam*(nSum*invDeg)
				}
				next[vi] = row
			}
			weights = next
		}
	}

	// Prune to top-K influences, drop negligible tails, and normalize.
	skin := PartSkin{Vertices: make([]VertexInfluence, nv)}
	report := AutoWeightReport{
		VertexCount:     nv,
		BoneUsageCounts: make(map[string]int),
	}
	var totalInf int
	for vi, row := range weights {
		type pair struct {
			idx int
			w   float64
		}
		var list []pair
		for bi, w := range row {
			if w > 1e-4 {
				list = append(list, pair{idx: bi, w: w})
			}
		}
		if len(list) == 0 {
			list = []pair{{idx: 0, w: 1.0}}
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].w != list[j].w {
				return list[i].w > list[j].w
			}
			return list[i].idx < list[j].idx
		})
		if len(list) > opts.MaxInfluences {
			list = list[:opts.MaxInfluences]
		}
		var sum float64
		for _, it := range list {
			sum += it.w
		}
		inv := 1.0 / sum
		bws := make([]BoneWeight, len(list))
		for k, it := range list {
			bn := candidates[it.idx]
			bws[k] = BoneWeight{Bone: bn, Weight: it.w * inv}
			report.BoneUsageCounts[bn]++
		}
		skin.Vertices[vi] = VertexInfluence{Weights: bws}
		if len(bws) >= 2 {
			report.MultiBoneVertices++
		}
		totalInf += len(bws)
	}
	if nv > 0 {
		report.MultiBoneRatio = math.Round(float64(report.MultiBoneVertices)/float64(nv)*10000) / 10000
		report.AvgInfluencesPerVert = math.Round(float64(totalInf)/float64(nv)*1000) / 1000
	}
	return skin, report, nil
}

func heatColor(t float64) color.NRGBA {
	t = clamp(t, 0, 1)
	var r, g, b float64
	switch {
	case t < 0.25:
		u := t / 0.25
		r, g, b = 0, u, 1
	case t < 0.5:
		u := (t - 0.25) / 0.25
		r, g, b = 0, 1, 1-u
	case t < 0.75:
		u := (t - 0.5) / 0.25
		r, g, b = u, 1, 0
	default:
		u := (t - 0.75) / 0.25
		r, g, b = 1, 1-u, 0
	}
	return color.NRGBA{
		R: uint8(math.Round(r * 255)),
		G: uint8(math.Round(g * 255)),
		B: uint8(math.Round(b * 255)),
		A: 255,
	}
}

// RenderWeightHeatmapPNG rasterizes a blue→cyan→green→yellow→red skin-weight
// heatmap for boneName over the given mesh geometry.
func RenderWeightHeatmapPNG(restVerts [][2]float64, triangles []int, skin PartSkin, boneName string, width, height int) *image.NRGBA {
	if width <= 0 {
		width = 256
	}
	if height <= 0 {
		height = 256
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	bg := color.NRGBA{26, 28, 36, 255}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}
	if len(restVerts) == 0 {
		return img
	}

	vw := make([]float64, len(restVerts))
	minX, minY := restVerts[0][0], restVerts[0][1]
	maxX, maxY := minX, minY
	for i, v := range restVerts {
		if v[0] < minX {
			minX = v[0]
		}
		if v[0] > maxX {
			maxX = v[0]
		}
		if v[1] < minY {
			minY = v[1]
		}
		if v[1] > maxY {
			maxY = v[1]
		}
		if i < len(skin.Vertices) {
			for _, bw := range skin.Vertices[i].Weights {
				if bw.Bone == boneName {
					vw[i] += bw.Weight
				}
			}
		}
	}
	pad := 16.0
	spanX := math.Max(1.0, maxX-minX)
	spanY := math.Max(1.0, maxY-minY)
	sc := math.Min(float64(width)-2*pad, float64(height)-2*pad) / math.Max(spanX, spanY)
	offX := (float64(width)-spanX*sc)*0.5 - minX*sc
	offY := (float64(height)-spanY*sc)*0.5 - minY*sc
	toPx := func(p [2]float64) (float64, float64) {
		return p[0]*sc + offX, p[1]*sc + offY
	}

	for i := 0; i+2 < len(triangles); i += 3 {
		ia, ib, ic := triangles[i], triangles[i+1], triangles[i+2]
		if ia < 0 || ib < 0 || ic < 0 || ia >= len(restVerts) || ib >= len(restVerts) || ic >= len(restVerts) {
			continue
		}
		ax, ay := toPx(restVerts[ia])
		bx, by := toPx(restVerts[ib])
		cx, cy := toPx(restVerts[ic])
		area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
		if math.Abs(area) < 1e-6 {
			continue
		}
		x0 := int(math.Max(0, math.Floor(math.Min(ax, math.Min(bx, cx)))))
		x1 := int(math.Min(float64(width-1), math.Ceil(math.Max(ax, math.Max(bx, cx)))))
		y0 := int(math.Max(0, math.Floor(math.Min(ay, math.Min(by, cy)))))
		y1 := int(math.Min(float64(height-1), math.Ceil(math.Max(ay, math.Max(by, cy)))))
		invArea := 1.0 / area
		for y := y0; y <= y1; y++ {
			py := float64(y) + 0.5
			for x := x0; x <= x1; x++ {
				px := float64(x) + 0.5
				w0 := ((bx-px)*(cy-py) - (by-py)*(cx-px)) * invArea
				w1 := ((cx-px)*(ay-py) - (cy-py)*(ax-px)) * invArea
				w2 := 1.0 - w0 - w1
				if w0 >= -1e-4 && w1 >= -1e-4 && w2 >= -1e-4 {
					val := w0*vw[ia] + w1*vw[ib] + w2*vw[ic]
					img.SetNRGBA(x, y, heatColor(val))
				}
			}
		}
	}

	// Draw vertex markers.
	for i, v := range restVerts {
		px, py := toPx(v)
		c := heatColor(vw[i])
		for dy := -2; dy <= 2; dy++ {
			for dx := -2; dx <= 2; dx++ {
				ix, iy := int(math.Round(px))+dx, int(math.Round(py))+dy
				if ix >= 0 && ix < width && iy >= 0 && iy < height {
					if dx*dx+dy*dy <= 4 {
						img.SetNRGBA(ix, iy, c)
					}
				}
			}
		}
	}
	return img
}
