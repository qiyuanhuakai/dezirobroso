package adaptmesh

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/skeleton"
)

const (
	// MaxMeshVertices matches the repository's InochiTopology hard vertex cap.
	MaxMeshVertices = 4096
	// MaxMeshTriangles matches the repository's InochiTopology hard triangle cap.
	MaxMeshTriangles = 8192

	defaultTargetRatio = 0.65
	minTargetRatio     = 0.25
	maxTargetRatio     = 1.50
	cornerAngleDeg     = 24.0
	maxCandidates      = 24000
)

// Options tunes strain-hotspot adaptive remeshing behavior.
//
// Call DefaultOptions() for recommended defaults (TargetRatio: 0.65,
// HotspotPercentile: 0.75, RepairFolds: true).
type Options struct {
	TargetRatio       float64 `json:"target_ratio,omitempty"`
	MinSpacingPx      float64 `json:"min_spacing_px,omitempty"`
	MaxSpacingPx      float64 `json:"max_spacing_px,omitempty"`
	HotspotPercentile float64 `json:"hotspot_percentile,omitempty"`
	RepairFolds       bool    `json:"repair_folds,omitempty"`
}

// DefaultOptions returns recommended adaptive remeshing options.
func DefaultOptions() Options {
	return Options{
		TargetRatio:       defaultTargetRatio,
		HotspotPercentile: defaultHotspotPercentile,
		RepairFolds:       true,
	}
}

// RemeshPartResult holds the adaptively remeshed geometry, transferred rig
// data, strain report, and quality metrics for one mesh part.
//
// Tris are oriented consistently CCW with positive signed area in rest space
// (triSignedArea2(a, b, c) > 0), matching internal/rigtransfer.
type RemeshPartResult struct {
	Name                 string                     `json:"name"`
	RestVerts            [][2]float64               `json:"rest_verts"`
	Tris                 [][3]int                   `json:"tris"`
	UVs                  [][2]float64               `json:"uvs"`
	BeforeVerts          int                        `json:"before_verts"`
	AfterVerts           int                        `json:"after_verts"`
	BeforeTris           int                        `json:"before_tris"`
	AfterTris            int                        `json:"after_tris"`
	VertexReductionRatio float64                    `json:"vertex_reduction_ratio"`
	MaxErrorPx           float64                    `json:"max_error_px"`
	RepairedFolds        int                        `json:"repaired_folds"`
	ParamDeforms         map[string][][][2]float64  `json:"param_deforms,omitempty"`
	Skin                 *skeleton.PartSkin         `json:"skin,omitempty"`
	Anchors              map[string][2]float64      `json:"anchors,omitempty"`
	Strain               *StrainReport              `json:"strain,omitempty"`
}

// BatchReport aggregates adaptive remeshing results across multiple parts.
type BatchReport struct {
	Parts                 []RemeshPartResult `json:"parts"`
	TotalBeforeVerts      int                `json:"total_before_verts"`
	TotalAfterVerts       int                `json:"total_after_verts"`
	OverallReductionRatio float64            `json:"overall_reduction_ratio"`
	MaxErrorPx            float64            `json:"max_error_px"`
	TotalRepairedFolds    int                `json:"total_repaired_folds"`
}

// AdaptiveRemeshPart remeshes src using deformation strain and skin-weight
// transition gradients to concentrate Steiner vertices in hotspots while
// coarsening rigid regions, then transfers all parameter deformations, skin
// weights, and anchors via rigtransfer.TransferPart.
func AdaptiveRemeshPart(src rigtransfer.PartSource, opts Options) (*RemeshPartResult, error) {
	if len(src.RestVerts) < 3 {
		return nil, errors.New("adaptmesh: source mesh requires at least 3 rest vertices")
	}
	if len(src.Tris) == 0 {
		return nil, errors.New("adaptmesh: source mesh requires at least 1 triangle")
	}

	if opts == (Options{}) {
		opts = DefaultOptions()
	}
	targetRatio := opts.TargetRatio
	if targetRatio <= 0 {
		targetRatio = defaultTargetRatio
	}
	if targetRatio < minTargetRatio {
		targetRatio = minTargetRatio
	} else if targetRatio > maxTargetRatio {
		targetRatio = maxTargetRatio
	}
	hotspotPct := opts.HotspotPercentile
	if hotspotPct <= 0 || hotspotPct >= 1 {
		hotspotPct = defaultHotspotPercentile
	}

	// 1. Compute deformation strain & skin-weight gradient heatmap.
	strain, err := computeStrainHeatmapWithPercentile(src.RestVerts, src.Tris, src.ParamDeforms, src.Skin, hotspotPct)
	if err != nil {
		return nil, err
	}

	// 2. Extract and orient outer boundary CCW.
	rawBound := src.Boundary
	if len(rawBound) < 3 {
		rawBound = rigtransfer.ExtractOrderedBoundary(src.RestVerts, src.Tris)
	}
	rawBound = cleanClosedPoly(rawBound)
	if len(rawBound) < 3 {
		return nil, errors.New("adaptmesh: could not extract valid boundary loop with >= 3 points")
	}
	if polygonSignedArea(rawBound) < 0 {
		reversePoints(rawBound)
	}

	polyArea := math.Abs(polygonSignedArea(rawBound))
	if polyArea <= 1e-10 {
		return nil, errors.New("adaptmesh: boundary polygon has degenerate area")
	}

	// Build source spatial query structure for continuous strain evaluation.
	srcField := newStrainField(src.RestVerts, src.Tris, strain.VertStrain)

	// 3. Determine vertex budget and adaptive spacing bounds.
	beforeVerts := len(src.RestVerts)
	beforeTris := len(src.Tris)
	targetVerts := int(math.Round(float64(beforeVerts) * targetRatio))
	if targetVerts < 3 {
		targetVerts = 3
	}
	if targetVerts > MaxMeshVertices {
		targetVerts = MaxMeshVertices
	}

	baseSpacing := math.Sqrt(polyArea / float64(max(targetVerts, 3)))
	hasStrain := srcField.maxVal > strainZeroEps

	// Strong density contrast when localized hotspots exist so rigid zones
	// coarsen substantially while hotspots stay finely sampled.
	densityRatio := 1.0
	if hasStrain {
		densityRatio = 3.5
	}

	minSp := opts.MinSpacingPx
	maxSp := opts.MaxSpacingPx
	if minSp <= 0 {
		if hasStrain {
			minSp = math.Max(1.0, 0.42*baseSpacing)
		} else {
			minSp = math.Max(1.0, 0.85*baseSpacing)
		}
	}
	if maxSp <= 0 {
		if hasStrain {
			maxSp = math.Max(minSp*densityRatio, 2.2*baseSpacing)
		} else {
			maxSp = math.Max(minSp*1.2, 1.35*baseSpacing)
		}
	}
	if maxSp < minSp {
		maxSp = minSp
	}

	// Relative spacing function hRel(p) in [1/densityRatio, 1.0]:
	// low value (dense) in hotspots, 1.0 (sparse) in rigid regions.
	effRatio := maxSp / math.Max(minSp, 1e-9)
	if effRatio < 1.0 {
		effRatio = 1.0
	}
	if !hasStrain {
		effRatio = 1.0
	} else if effRatio < 2.0 {
		effRatio = 2.0
	}
	relSpacing := func(p [2]float64) float64 {
		if !hasStrain {
			return 1.0
		}
		t := srcField.sampleNormalized(p)
		return 1.0 / (1.0 + (effRatio-1.0)*t)
	}

	// 4. Adaptive boundary resampling preserving sharp curvature vertices.
	bScale := calibrateSpacingScale(rawBound, polyArea, targetVerts, relSpacing, minSp, maxSp)
	boundSpacing := func(p [2]float64) float64 {
		return clampFloat(bScale*relSpacing(p), minSp, maxSp)
	}
	remeshedBound := resampleAdaptiveBoundary(rawBound, boundSpacing, targetVerts)
	if len(remeshedBound) < 3 {
		remeshedBound = rawBound
	}
	if polygonSignedArea(remeshedBound) < 0 {
		reversePoints(remeshedBound)
	}

	// 5. Variable-density Poisson-disk interior Steiner placement calibrated to hit targetVerts.
	interiorBudget := targetVerts - len(remeshedBound)
	if interiorBudget < 0 {
		interiorBudget = 0
	}
	maxInteriorAllowed := MaxMeshVertices - len(remeshedBound)
	if interiorBudget > maxInteriorAllowed {
		interiorBudget = maxInteriorAllowed
	}

	var interiorPts [][2]float64
	if interiorBudget > 0 {
		interiorPts = generateAdaptiveSteiner(
			remeshedBound,
			srcField,
			relSpacing,
			minSp,
			maxSp,
			bScale,
			interiorBudget,
		)
	}

	// 6. Clean constrained Delaunay triangulation (CCW, 3..4096 verts, 1..8192 tris).
	finalVerts, finalTris := buildConstrainedDelaunay(remeshedBound, interiorPts)
	if len(finalVerts) < 3 || len(finalTris) == 0 {
		// Safe fallback: triangulate the cleaned boundary alone.
		finalVerts, finalTris = buildConstrainedDelaunay(remeshedBound, nil)
	}
	if len(finalVerts) < 3 || len(finalVerts) > MaxMeshVertices || len(finalTris) == 0 || len(finalTris) > MaxMeshTriangles {
		return nil, fmt.Errorf("adaptmesh: triangulation produced invalid counts (%d verts, %d tris)", len(finalVerts), len(finalTris))
	}

	// Enforce strict non-degenerate CCW invariant on output.
	for i, t := range finalTris {
		area := triSignedArea2(finalVerts[t[0]], finalVerts[t[1]], finalVerts[t[2]])
		if math.Abs(area) <= 1e-10 {
			return nil, fmt.Errorf("adaptmesh: output triangle %d is degenerate (area2=%g)", i, area)
		}
		if area < 0 {
			finalTris[i][1], finalTris[i][2] = finalTris[i][2], finalTris[i][1]
		}
	}

	// 7. Compute normalized [0,1] UVs from the source mesh bounding box.
	uvs := computeNormalizedUVs(finalVerts, src.RestVerts)

	// 8. Transfer parameter deformations, skin weights, and anchors via rigtransfer.
	dstTarget := rigtransfer.PartTarget{
		Name:      src.Name,
		RestVerts: finalVerts,
		Tris:      finalTris,
		Boundary:  remeshedBound,
	}
	rtOpts := rigtransfer.DefaultOptions()
	rtOpts.RepairFolds = opts.RepairFolds
	if len(remeshedBound) > rtOpts.CageSamples {
		rtOpts.CageSamples = min(len(remeshedBound), 64)
	}
	transferred, rtReport, err := rigtransfer.TransferPart(src, dstTarget, rtOpts)
	if err != nil {
		return nil, fmt.Errorf("adaptmesh: rig transfer failed for %q: %w", src.Name, err)
	}

	// 9. Measure L-infinity approximation error against source deformed shapes.
	maxErrorPx := computeDeformMaxError(src.RestVerts, src.ParamDeforms, finalVerts, finalTris, transferred.ParamDeforms)

	afterVerts := len(finalVerts)
	afterTris := len(finalTris)
	reduction := 1.0 - float64(afterVerts)/float64(beforeVerts)

	return &RemeshPartResult{
		Name:                 src.Name,
		RestVerts:            finalVerts,
		Tris:                 finalTris,
		UVs:                  uvs,
		BeforeVerts:          beforeVerts,
		AfterVerts:           afterVerts,
		BeforeTris:           beforeTris,
		AfterTris:            afterTris,
		VertexReductionRatio: reduction,
		MaxErrorPx:           maxErrorPx,
		RepairedFolds:        rtReport.RepairedFolds,
		ParamDeforms:         transferred.ParamDeforms,
		Skin:                 transferred.Skin,
		Anchors:              transferred.Anchors,
		Strain:               strain,
	}, nil
}

// AdaptiveRemeshAll runs AdaptiveRemeshPart across all provided parts and
// aggregates vertex reduction, max deformation error, and fold repair totals.
func AdaptiveRemeshAll(sources []rigtransfer.PartSource, opts Options) (*BatchReport, error) {
	rep := &BatchReport{
		Parts: make([]RemeshPartResult, 0, len(sources)),
	}
	for _, src := range sources {
		res, err := AdaptiveRemeshPart(src, opts)
		if err != nil {
			return nil, fmt.Errorf("adaptmesh: part %q: %w", src.Name, err)
		}
		rep.Parts = append(rep.Parts, *res)
		rep.TotalBeforeVerts += res.BeforeVerts
		rep.TotalAfterVerts += res.AfterVerts
		rep.TotalRepairedFolds += res.RepairedFolds
		if res.MaxErrorPx > rep.MaxErrorPx {
			rep.MaxErrorPx = res.MaxErrorPx
		}
	}
	if rep.TotalBeforeVerts > 0 {
		rep.OverallReductionRatio = 1.0 - float64(rep.TotalAfterVerts)/float64(rep.TotalBeforeVerts)
	}
	return rep, nil
}

// ---------------------------------------------------------------------------
// Boundary cleaning & curvature- + strain-preserving adaptive resampling
// ---------------------------------------------------------------------------

func cleanClosedPoly(poly [][2]float64) [][2]float64 {
	out := make([][2]float64, 0, len(poly))
	for _, p := range poly {
		if len(out) == 0 || math.Hypot(p[0]-out[len(out)-1][0], p[1]-out[len(out)-1][1]) > 1e-9 {
			out = append(out, p)
		}
	}
	if len(out) > 1 && math.Hypot(out[0][0]-out[len(out)-1][0], out[0][1]-out[len(out)-1][1]) <= 1e-9 {
		out = out[:len(out)-1]
	}
	return out
}

func turningAngleDeg(prev, cur, next [2]float64) float64 {
	ax, ay := cur[0]-prev[0], cur[1]-prev[1]
	bx, by := next[0]-cur[0], next[1]-cur[1]
	la := math.Hypot(ax, ay)
	lb := math.Hypot(bx, by)
	if la <= 1e-12 || lb <= 1e-12 {
		return 0
	}
	dot := (ax*bx + ay*by) / (la * lb)
	if dot > 1 {
		dot = 1
	} else if dot < -1 {
		dot = -1
	}
	return math.Acos(dot) * (180.0 / math.Pi)
}

func resampleAdaptiveBoundary(
	poly [][2]float64,
	spacingFn func([2]float64) float64,
	targetTotalVerts int,
) [][2]float64 {
	n := len(poly)
	if n <= 3 {
		return append([][2]float64(nil), poly...)
	}

	// Keep sharp curvature corners unconditionally so silhouettes stay exact.
	isCorner := make([]bool, n)
	cornerCount := 0
	for i := 0; i < n; i++ {
		prev := poly[(i-1+n)%n]
		cur := poly[i]
		next := poly[(i+1)%n]
		if turningAngleDeg(prev, cur, next) >= cornerAngleDeg {
			isCorner[i] = true
			cornerCount++
		}
	}

	// If no sharp corners exist (smooth oval/circle), pick 4 well-spaced anchors.
	if cornerCount < 3 {
		for k := 0; k < 4; k++ {
			idx := (k * n) / 4
			if !isCorner[idx] {
				isCorner[idx] = true
				cornerCount++
			}
		}
	}

	// Budget boundary vertices to avoid starving interior Steiner placement.
	maxBoundBudget := max(3, int(math.Round(0.65*float64(targetTotalVerts))))
	if maxBoundBudget > MaxMeshVertices-1 {
		maxBoundBudget = MaxMeshVertices - 1
	}
	if cornerCount >= maxBoundBudget {
		out := make([][2]float64, 0, cornerCount)
		for i := 0; i < n; i++ {
			if isCorner[i] {
				out = append(out, poly[i])
			}
		}
		if len(out) >= 3 && !polygonSelfIntersects(out) {
			return out
		}
		return poly
	}

	// Collect corner indices in loop order and adaptively walk each chain between them.
	corners := make([]int, 0, cornerCount)
	for i := 0; i < n; i++ {
		if isCorner[i] {
			corners = append(corners, i)
		}
	}

	buildLoop := func(scale float64) [][2]float64 {
		out := make([][2]float64, 0, maxBoundBudget)
		for ci := 0; ci < len(corners); ci++ {
			start := corners[ci]
			end := corners[(ci+1)%len(corners)]
			// Build polyline points from start to end inclusive.
			chain := make([][2]float64, 0, 8)
			idx := start
			for {
				chain = append(chain, poly[idx])
				if idx == end {
					break
				}
				idx = (idx + 1) % n
			}
			out = append(out, chain[0])
			// Compute cumulative arc length and integrate target density along chain.
			cum := make([]float64, len(chain))
			totalU := 0.0
			for j := 1; j < len(chain); j++ {
				segLen := math.Hypot(chain[j][0]-chain[j-1][0], chain[j][1]-chain[j-1][1])
				cum[j] = cum[j-1] + segLen
				mid := [2]float64{0.5 * (chain[j][0] + chain[j-1][0]), 0.5 * (chain[j][1] + chain[j-1][1])}
				sp := math.Max(1e-6, spacingFn(mid)*scale)
				totalU += segLen / sp
			}
			segs := int(math.Round(totalU))
			if segs < 1 {
				segs = 1
			}
			// Sample segs-1 interior points along the chain at equal density increments.
			if segs > 1 {
				uCum := make([]float64, len(chain))
				for j := 1; j < len(chain); j++ {
					segLen := cum[j] - cum[j-1]
					mid := [2]float64{0.5 * (chain[j][0] + chain[j-1][0]), 0.5 * (chain[j][1] + chain[j-1][1])}
					sp := math.Max(1e-6, spacingFn(mid)*scale)
					uCum[j] = uCum[j-1] + segLen/sp
				}
				for s := 1; s < segs; s++ {
					targetU := float64(s) * totalU / float64(segs)
					pt := sampleChainAtParam(chain, uCum, targetU)
					if math.Hypot(pt[0]-out[len(out)-1][0], pt[1]-out[len(out)-1][1]) > 1e-6 {
						out = append(out, pt)
					}
				}
			}
		}
		return out
	}

	bScale := 1.0
	var out [][2]float64
	for iter := 0; iter < 5; iter++ {
		out = buildLoop(bScale)
		if len(out) <= maxBoundBudget {
			break
		}
		bScale *= float64(len(out)) / float64(maxBoundBudget) * 1.08
	}

	out = cleanClosedPoly(out)
	if len(out) < 3 || polygonSelfIntersects(out) {
		return poly
	}
	return out
}

func sampleChainAtParam(chain [][2]float64, uCum []float64, target float64) [2]float64 {
	for i := 1; i < len(chain); i++ {
		if uCum[i] >= target {
			du := uCum[i] - uCum[i-1]
			if du <= 1e-12 {
				return chain[i]
			}
			t := (target - uCum[i-1]) / du
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			return [2]float64{
				chain[i-1][0] + t*(chain[i][0]-chain[i-1][0]),
				chain[i-1][1] + t*(chain[i][1]-chain[i-1][1]),
			}
		}
	}
	return chain[len(chain)-1]
}

// ---------------------------------------------------------------------------
// Continuous strain field & triangle spatial lookup
// ---------------------------------------------------------------------------

type triBox struct {
	minX, minY float64
	maxX, maxY float64
}

type strainField struct {
	verts  [][2]float64
	tris   [][3]int
	boxes  []triBox
	vals   []float64
	maxVal float64
}

func newStrainField(verts [][2]float64, tris [][3]int, vertStrain []float64) *strainField {
	boxes := buildTriBoxes(verts, tris)
	var maxVal float64
	for _, v := range vertStrain {
		if v > maxVal {
			maxVal = v
		}
	}
	return &strainField{
		verts:  verts,
		tris:   tris,
		boxes:  boxes,
		vals:   vertStrain,
		maxVal: maxVal,
	}
}

func (sf *strainField) sampleRaw(p [2]float64) float64 {
	if loc := locateInTris(p, sf.verts, sf.tris, sf.boxes); loc.found {
		t := sf.tris[loc.triIdx]
		return loc.w[0]*sf.vals[t[0]] + loc.w[1]*sf.vals[t[1]] + loc.w[2]*sf.vals[t[2]]
	}
	// Fallback: nearest source vertex strain.
	bestD2 := math.Inf(1)
	bestV := 0.0
	for i, v := range sf.verts {
		dx := p[0] - v[0]
		dy := p[1] - v[1]
		d2 := dx*dx + dy*dy
		if d2 < bestD2 {
			bestD2 = d2
			bestV = sf.vals[i]
		}
	}
	return bestV
}

func (sf *strainField) sampleNormalized(p [2]float64) float64 {
	if sf.maxVal <= strainZeroEps {
		return 0
	}
	t := clampFloat(sf.sampleRaw(p)/sf.maxVal, 0, 1)
	return math.Pow(t, 0.65)
}

func buildTriBoxes(verts [][2]float64, tris [][3]int) []triBox {
	boxes := make([]triBox, len(tris))
	for i, t := range tris {
		a, b, c := verts[t[0]], verts[t[1]], verts[t[2]]
		boxes[i] = triBox{
			minX: math.Min(a[0], math.Min(b[0], c[0])),
			minY: math.Min(a[1], math.Min(b[1], c[1])),
			maxX: math.Max(a[0], math.Max(b[0], c[0])),
			maxY: math.Max(a[1], math.Max(b[1], c[1])),
		}
	}
	return boxes
}

type triLoc struct {
	found  bool
	triIdx int
	w      [3]float64
}

func locateInTris(p [2]float64, verts [][2]float64, tris [][3]int, boxes []triBox) triLoc {
	const eps = 1e-7
	for i, box := range boxes {
		if p[0] < box.minX-eps || p[0] > box.maxX+eps || p[1] < box.minY-eps || p[1] > box.maxY+eps {
			continue
		}
		t := tris[i]
		a, b, c := verts[t[0]], verts[t[1]], verts[t[2]]
		w, ok := barycentric(p, a, b, c)
		if !ok {
			continue
		}
		if w[0] >= -eps && w[1] >= -eps && w[2] >= -eps {
			return triLoc{found: true, triIdx: i, w: w}
		}
	}
	return triLoc{}
}

func barycentric(p, a, b, c [2]float64) ([3]float64, bool) {
	v0x, v0y := b[0]-a[0], b[1]-a[1]
	v1x, v1y := c[0]-a[0], c[1]-a[1]
	v2x, v2y := p[0]-a[0], p[1]-a[1]
	denom := v0x*v1y - v1x*v0y
	if math.Abs(denom) <= 1e-14 {
		return [3]float64{}, false
	}
	inv := 1.0 / denom
	v := (v2x*v1y - v1x*v2y) * inv
	w := (v0x*v2y - v2x*v0y) * inv
	u := 1.0 - v - w
	return [3]float64{u, v, w}, true
}

// ---------------------------------------------------------------------------
// Variable-density Poisson-disk Steiner point generation
// ---------------------------------------------------------------------------

func calibrateSpacingScale(
	poly [][2]float64,
	polyArea float64,
	targetVerts int,
	relSpacing func([2]float64) float64,
	minSp, maxSp float64,
) float64 {
	minX, maxX, minY, maxY := polyBounds(poly)
	nx, ny := 24, 24
	dx := (maxX - minX) / float64(nx)
	dy := (maxY - minY) / float64(ny)
	var sumInvSq float64
	insideCount := 0
	for j := 0; j < ny; j++ {
		y := minY + (float64(j)+0.5)*dy
		for i := 0; i < nx; i++ {
			x := minX + (float64(i)+0.5)*dx
			p := [2]float64{x, y}
			if !pointInPoly(p, poly) {
				continue
			}
			r := math.Max(1e-3, relSpacing(p))
			sumInvSq += 1.0 / (r * r)
			insideCount++
		}
	}
	if insideCount == 0 || sumInvSq <= 0 {
		return maxSp
	}
	meanInvSq := sumInvSq / float64(insideCount)
	// Hex packing density factor: N ≈ area / (sqrt(3)/2 * h^2) = 1.1547 * area * mean(1/h^2).
	scale := math.Sqrt(1.1547 * polyArea * meanInvSq / float64(max(targetVerts, 3)))
	// Clamp scale so average spacing stays within sensible bounds.
	if scale < minSp {
		scale = minSp
	}
	if scale > maxSp*2.5 {
		scale = maxSp * 2.5
	}
	return scale
}

type steinerCandidate struct {
	pt     [2]float64
	strain float64
}

func generateAdaptiveSteiner(
	boundary [][2]float64,
	srcField *strainField,
	relSpacing func([2]float64) float64,
	minSp, maxSp float64,
	initScale float64,
	interiorBudget int,
) [][2]float64 {
	minX, maxX, minY, maxY := polyBounds(boundary)
	w := maxX - minX
	h := maxY - minY
	if w <= 1e-9 || h <= 1e-9 || interiorBudget <= 0 {
		return nil
	}

	// Build a fine deterministic hexagonal candidate lattice inside the polygon.
	candStep := 0.55 * minSp
	estCands := (w / candStep) * (h / (candStep * 0.866))
	if estCands > float64(maxCandidates) {
		candStep *= math.Sqrt(estCands / float64(maxCandidates))
	}
	if candStep < 1e-3 {
		candStep = 1e-3
	}
	dy := candStep * math.Sqrt(3) * 0.5

	cands := make([]steinerCandidate, 0, min(int(estCands)+16, maxCandidates))
	row := 0
	for y := minY + dy*0.5; y < maxY; y += dy {
		xStart := minX + candStep*0.5
		if row%2 == 1 {
			xStart += candStep * 0.5
		}
		for x := xStart; x < maxX; x += candStep {
			p := [2]float64{x, y}
			if !pointInPoly(p, boundary) {
				continue
			}
			cands = append(cands, steinerCandidate{
				pt:     p,
				strain: srcField.sampleNormalized(p),
			})
		}
		row++
	}
	if len(cands) == 0 {
		return nil
	}

	// Sort descending by strain (high-strain hotspots get priority) with
	// deterministic spatial tie-breaking.
	sort.Slice(cands, func(i, j int) bool {
		if math.Abs(cands[i].strain-cands[j].strain) > 1e-6 {
			return cands[i].strain > cands[j].strain
		}
		if cands[i].pt[1] != cands[j].pt[1] {
			return cands[i].pt[1] < cands[j].pt[1]
		}
		return cands[i].pt[0] < cands[j].pt[0]
	})

	// Precompute distance to boundary for every candidate once.
	boundDist := make([]float64, len(cands))
	candRel := make([]float64, len(cands))
	for i, c := range cands {
		boundDist[i] = distToBoundary(c.pt, boundary)
		candRel[i] = relSpacing(c.pt)
	}

	samplePoisson := func(scale float64) [][2]float64 {
		// Pre-seed accepted points with boundary vertices so interior points keep clean clearance.
		type acceptedPt struct {
			pt [2]float64
			sp float64
		}
		cellSize := math.Max(minSp, 0.5*maxSp)
		invCell := 1.0 / cellSize
		grid := make(map[[2]int][]int, len(boundary)+interiorBudget)
		accepted := make([]acceptedPt, 0, len(boundary)+interiorBudget)
		addToGrid := func(pt [2]float64, sp float64) {
			idx := len(accepted)
			accepted = append(accepted, acceptedPt{pt: pt, sp: sp})
			cell := [2]int{int(math.Floor(pt[0] * invCell)), int(math.Floor(pt[1] * invCell))}
			grid[cell] = append(grid[cell], idx)
		}

		for _, bp := range boundary {
			bsp := clampFloat(scale*relSpacing(bp), minSp, maxSp)
			addToGrid(bp, bsp)
		}

		interior := make([][2]float64, 0, interiorBudget)
		for i, c := range cands {
			sp := clampFloat(scale*candRel[i], minSp, maxSp)
			if boundDist[i] < 0.38*sp {
				continue
			}
			cx := int(math.Floor(c.pt[0] * invCell))
			cy := int(math.Floor(c.pt[1] * invCell))
			// Neighbor search radius covers max possible exclusion distance.
			rCells := int(math.Ceil(0.5*(sp+maxSp)*invCell)) + 1
			if rCells > 4 {
				rCells = 4
			}
			blocked := false
			for gy := cy - rCells; gy <= cy+rCells && !blocked; gy++ {
				for gx := cx - rCells; gx <= cx+rCells; gx++ {
					bucket := grid[[2]int{gx, gy}]
					for _, ai := range bucket {
						a := accepted[ai]
						minDist := 0.48 * (sp + a.sp)
						dx := c.pt[0] - a.pt[0]
						dy := c.pt[1] - a.pt[1]
						if dx*dx+dy*dy < minDist*minDist {
							blocked = true
							break
						}
					}
					if blocked {
						break
					}
				}
			}
			if blocked {
				continue
			}
			addToGrid(c.pt, sp)
			interior = append(interior, c.pt)
		}
		return interior
	}

	// Adjust global spacing scale via a few multiplicative steps so the
	// Poisson-disk count closely matches interiorBudget without truncating the rigid zone.
	scale := initScale
	var bestPts [][2]float64
	bestDiff := math.MaxInt
	for iter := 0; iter < 6; iter++ {
		pts := samplePoisson(scale)
		diff := absInt(len(pts) - interiorBudget)
		if len(pts) <= interiorBudget && (len(bestPts) == 0 || diff < bestDiff) {
			bestPts = pts
			bestDiff = diff
		} else if len(bestPts) == 0 {
			bestPts = pts
			bestDiff = diff
		}
		if len(pts) <= interiorBudget && float64(diff) <= math.Max(2.0, 0.12*float64(interiorBudget)) {
			break
		}
		if len(pts) == 0 {
			scale *= 0.65
		} else {
			ratio := math.Sqrt(float64(len(pts)) / float64(max(interiorBudget, 1)))
			scale *= clampFloat(ratio, 0.6, 1.8)
		}
	}

	if len(bestPts) > interiorBudget {
		// Deterministic uniform thinning preserves spatial coverage across both zones.
		thinned := make([][2]float64, 0, interiorBudget)
		step := float64(len(bestPts)) / float64(interiorBudget)
		for i := 0; i < interiorBudget; i++ {
			idx := int(float64(i) * step)
			if idx >= len(bestPts) {
				idx = len(bestPts) - 1
			}
			thinned = append(thinned, bestPts[idx])
		}
		return thinned
	}
	return bestPts
}

// ---------------------------------------------------------------------------
// UVs & deformation approximation error
// ---------------------------------------------------------------------------

func computeNormalizedUVs(verts, refVerts [][2]float64) [][2]float64 {
	minX, maxX, minY, maxY := polyBounds(refVerts)
	w := maxX - minX
	h := maxY - minY
	uvs := make([][2]float64, len(verts))
	for i, p := range verts {
		u := 0.5
		if w > 1e-12 {
			u = clampFloat((p[0]-minX)/w, 0, 1)
		}
		v := 0.5
		if h > 1e-12 {
			v = clampFloat((p[1]-minY)/h, 0, 1)
		}
		uvs[i] = [2]float64{u, v}
	}
	return uvs
}

// computeDeformMaxError measures the L-infinity pixel error between the source
// deformed positions (evaluated at every source vertex) and the remeshed mesh's
// barycentrically interpolated deformed positions across all parameter keyforms.
func computeDeformMaxError(
	srcVerts [][2]float64,
	srcParams map[string][][][2]float64,
	dstVerts [][2]float64,
	dstTris [][3]int,
	dstParams map[string][][][2]float64,
) float64 {
	if len(srcParams) == 0 || len(dstParams) == 0 || len(dstTris) == 0 {
		return 0
	}
	dstBoxes := buildTriBoxes(dstVerts, dstTris)
	locs := make([]triLoc, len(srcVerts))
	for i, p := range srcVerts {
		locs[i] = locateInTris(p, dstVerts, dstTris, dstBoxes)
	}

	var maxErr float64
	for paramName, srcKeys := range srcParams {
		dstKeys, ok := dstParams[paramName]
		if !ok {
			continue
		}
		for ki, sDeltas := range srcKeys {
			if ki >= len(dstKeys) {
				break
			}
			dDeltas := dstKeys[ki]
			for vi := range srcVerts {
				loc := locs[vi]
				if !loc.found {
					continue
				}
				t := dstTris[loc.triIdx]
				sd := safeDelta(sDeltas, vi)
				d0 := safeDelta(dDeltas, t[0])
				d1 := safeDelta(dDeltas, t[1])
				d2 := safeDelta(dDeltas, t[2])
				rx := loc.w[0]*d0[0] + loc.w[1]*d1[0] + loc.w[2]*d2[0]
				ry := loc.w[0]*d0[1] + loc.w[1]*d1[1] + loc.w[2]*d2[1]
				errPx := math.Hypot(rx-sd[0], ry-sd[1])
				if errPx > maxErr {
					maxErr = errPx
				}
			}
		}
	}
	return maxErr
}

func polyBounds(pts [][2]float64) (minX, maxX, minY, maxY float64) {
	if len(pts) == 0 {
		return 0, 0, 0, 0
	}
	minX, maxX = pts[0][0], pts[0][0]
	minY, maxY = pts[0][1], pts[0][1]
	for _, p := range pts[1:] {
		if p[0] < minX {
			minX = p[0]
		}
		if p[0] > maxX {
			maxX = p[0]
		}
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
	}
	return minX, maxX, minY, maxY
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
