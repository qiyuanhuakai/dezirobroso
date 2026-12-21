// Package corrmesh implements pure-Go isomorphic correspondent mesh mapping
// and continuous view morphing between two 2D silhouettes or layered images.
//
// It aligns source and target boundaries (with optional anatomical landmarks),
// warps source interior vertices into the target contour via rigtransfer
// (hybrid MVC+RBF), and relaxes interior vertices with meshopt.SolveARAP
// (plus adaptive fold untangling) so both views share identical topology with
// zero folded triangles.
package corrmesh

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/rigtransfer"
)

const (
	defaultCageSamples    = 48
	defaultARAPIterations = 8
	defaultMinAreaRatio   = 1e-6
	defaultAlphaThreshold = uint8(8)
	degenerateAreaEps     = 1e-12
)

// Landmark pins an explicit correspondence point between source and target shapes.
type Landmark struct {
	Src   [2]float64 `json:"src"`
	Dst   [2]float64 `json:"dst"`
	Label string     `json:"label,omitempty"`
}

// Options configures isomorphic correspondent mesh construction.
type Options struct {
	CageSamples    int        `json:"cage_samples,omitempty"`    // default 48
	ARAPIterations int        `json:"arap_iterations,omitempty"` // default 8
	TargetMaxVerts int        `json:"target_max_verts,omitempty"`
	Landmarks      []Landmark `json:"landmarks,omitempty"`
}

// CorrespondentMesh holds two topologically identical 2D triangle meshes
// mapping a source silhouette/image onto a target silhouette/image.
type CorrespondentMesh struct {
	SrcVerts           [][2]float64 `json:"src_verts"`
	DstVerts           [][2]float64 `json:"dst_verts"`
	Tris               [][3]int     `json:"tris"`
	SrcUVs             [][2]float64 `json:"src_uvs"`
	DstUVs             [][2]float64 `json:"dst_uvs"`
	SrcBounds          [4]float64   `json:"src_bounds"` // [minX, minY, maxX, maxY]
	DstBounds          [4]float64   `json:"dst_bounds"` // [minX, minY, maxX, maxY]
	SrcFolds           int          `json:"src_folds"`
	DstFolds           int          `json:"dst_folds"`
	MaxLandmarkErrorPx float64      `json:"max_landmark_error_px"`
	ARAPEnergy         float64      `json:"arap_energy"`
}

// Build constructs an isomorphic correspondent mesh mapping srcVerts (with
// topology tris and optional srcBoundary) onto dstBoundary.
//
// Interior vertices are warped via rigtransfer's hybrid MVC+RBF cage warp and
// relaxed via meshopt.SolveARAP with pinned boundary and landmark handles,
// falling back to local fold untangling and meshopt.HealMeshDeform if needed
// to guarantee DstFolds == 0.
func Build(
	srcVerts [][2]float64,
	tris [][3]int,
	srcBoundary, dstBoundary [][2]float64,
	opts Options,
) (*CorrespondentMesh, error) {
	if len(srcVerts) < 3 {
		return nil, fmt.Errorf("corrmesh: need at least 3 source vertices, got %d", len(srcVerts))
	}
	if len(tris) == 0 {
		return nil, errors.New("corrmesh: tris is empty")
	}
	n := len(srcVerts)
	for i, p := range srcVerts {
		if !isFinitePt(p) {
			return nil, fmt.Errorf("corrmesh: srcVerts[%d] has non-finite coordinates", i)
		}
	}
	for ti, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= n || b < 0 || b >= n || c < 0 || c >= n {
			return nil, fmt.Errorf("corrmesh: triangle %d index out of range [0,%d): %v", ti, n, tri)
		}
		if a == b || b == c || c == a {
			return nil, fmt.Errorf("corrmesh: triangle %d has duplicate vertex indices: %v", ti, tri)
		}
	}
	for i, p := range srcBoundary {
		if !isFinitePt(p) {
			return nil, fmt.Errorf("corrmesh: srcBoundary[%d] has non-finite coordinates", i)
		}
	}
	if len(dstBoundary) < 3 {
		return nil, fmt.Errorf("corrmesh: dstBoundary requires at least 3 points, got %d", len(dstBoundary))
	}
	for i, p := range dstBoundary {
		if !isFinitePt(p) {
			return nil, fmt.Errorf("corrmesh: dstBoundary[%d] has non-finite coordinates", i)
		}
	}
	for i, lm := range opts.Landmarks {
		if !isFinitePt(lm.Src) || !isFinitePt(lm.Dst) {
			return nil, fmt.Errorf("corrmesh: landmark %d (%q) has non-finite coordinates", i, lm.Label)
		}
	}

	cageSamples := opts.CageSamples
	if cageSamples <= 0 {
		cageSamples = defaultCageSamples
	}
	if cageSamples < 3 {
		cageSamples = 3
	}
	arapIters := opts.ARAPIterations
	if arapIters <= 0 {
		arapIters = defaultARAPIterations
	}

	// Copy source geometry so the caller's slices are never mutated.
	srcOut := make([][2]float64, n)
	copy(srcOut, srcVerts)
	trisOut := make([][3]int, len(tris))
	copy(trisOut, tris)

	srcBound := srcBoundary
	if len(srcBound) < 3 {
		srcBound = rigtransfer.ExtractOrderedBoundary(srcOut, trisOut)
	}
	if len(srcBound) < 3 {
		return nil, errors.New("corrmesh: could not extract valid source boundary (fewer than 3 points)")
	}

	// 1. Warp every source vertex into target contour via rigtransfer (hybrid MVC+RBF,
	// or exact landmark-consistent piecewise boundary reparameterization + MVC when
	// >= 2 boundary landmarks are present so arcs between landmarks never cross).
	srcBounds := computeBounds(srcOut)
	srcScale := math.Hypot(srcBounds[2]-srcBounds[0], srcBounds[3]-srcBounds[1])
	if srcScale < 1e-9 {
		srcScale = 1.0
	}
	isBnd := findBoundaryVertices(n, trisOut)

	warped := make([][2]float64, n)
	handles := make(map[int][2]float64)

	if pwWarped, pwHandles, ok := tryLandmarkAlignedMVCWarp(srcOut, trisOut, srcBound, dstBoundary, isBnd, opts.Landmarks, cageSamples, srcScale); ok {
		warped = pwWarped
		handles = pwHandles
	} else {
		anchors := make(map[string][2]float64, n)
		for i, p := range srcOut {
			anchors[strconv.Itoa(i)] = p
		}
		rtLandmarks := make([]rigtransfer.LandmarkPair, len(opts.Landmarks))
		for i, lm := range opts.Landmarks {
			rtLandmarks[i] = rigtransfer.LandmarkPair{Src: lm.Src, Dst: lm.Dst}
		}

		tp, _, err := rigtransfer.TransferPart(
			rigtransfer.PartSource{
				Name:      "src",
				RestVerts: srcOut,
				Tris:      trisOut,
				Boundary:  srcBound,
				Anchors:   anchors,
			},
			rigtransfer.PartTarget{
				Name:      "dst",
				RestVerts: dstBoundary,
				Boundary:  dstBoundary,
			},
			rigtransfer.Options{
				CageSamples:       cageSamples,
				Method:            rigtransfer.MethodHybrid,
				ExplicitLandmarks: rtLandmarks,
			},
		)
		if err != nil {
			return nil, fmt.Errorf("corrmesh: rigtransfer warp failed: %w", err)
		}

		for i := 0; i < n; i++ {
			if p, ok := tp.Anchors[strconv.Itoa(i)]; ok && isFinitePt(p) {
				warped[i] = p
			} else {
				warped[i] = srcOut[i]
			}
		}

		// 2. Pin boundary vertices and landmark handles.
		for i := 0; i < n; i++ {
			if isBnd[i] {
				handles[i] = warped[i]
			}
		}
		pinTol := 0.02 * srcScale
		for _, lm := range opts.Landmarks {
			vi, d := nearestVertex(srcOut, lm.Src)
			if vi < 0 {
				continue
			}
			if d <= pinTol {
				handles[vi] = lm.Dst
				warped[vi] = lm.Dst
			} else {
				handles[vi] = warped[vi]
			}
		}
	}

	// 3. Relax interior vertices with meshopt.SolveARAP keeping boundary & landmarks pinned.
	arapRes, err := meshopt.SolveARAP(srcOut, warped, trisOut, handles, meshopt.ARAPOptions{
		MaxIterations: arapIters,
	})
	if err != nil {
		return nil, fmt.Errorf("corrmesh: ARAP solve failed: %w", err)
	}

	dstOut := arapRes.Vertices
	arapEnergy := arapRes.Energy
	dstFolds := countDeformedFolds(srcOut, dstOut, trisOut, defaultMinAreaRatio)

	// 4. Multi-stage fold guarantee when the target contour is strongly non-convex.
	if dstFolds > 0 {
		dstOut, dstFolds, arapEnergy = eliminateFolds(
			srcOut, warped, dstOut, trisOut, handles, isBnd, arapIters, arapEnergy,
		)
	}

	srcFolds := countConsistentSourceFolds(srcOut, trisOut)
	dstBounds := computeBounds(dstOut)
	srcUVs := normalizeVertsToBounds(srcOut, srcBounds)
	dstUVs := normalizeVertsToBounds(dstOut, dstBounds)
	maxLmErr := computeMaxLandmarkError(srcOut, dstOut, trisOut, opts.Landmarks)

	return &CorrespondentMesh{
		SrcVerts:           srcOut,
		DstVerts:           dstOut,
		Tris:               trisOut,
		SrcUVs:             srcUVs,
		DstUVs:             dstUVs,
		SrcBounds:          srcBounds,
		DstBounds:          dstBounds,
		SrcFolds:           srcFolds,
		DstFolds:           dstFolds,
		MaxLandmarkErrorPx: maxLmErr,
		ARAPEnergy:         arapEnergy,
	}, nil
}

// BuildFromImages generates a CDT mesh on srcImg via autorig.GenerateContourMesh,
// extracts ordered outer silhouettes from both alpha masks, and constructs an
// isomorphic CorrespondentMesh with image-normalized UVs.
func BuildFromImages(srcImg, dstImg *image.NRGBA, opts Options) (*CorrespondentMesh, error) {
	if srcImg == nil || srcImg.Bounds().Empty() {
		return nil, errors.New("corrmesh: srcImg is empty")
	}
	if dstImg == nil || dstImg.Bounds().Empty() {
		return nil, errors.New("corrmesh: dstImg is empty")
	}
	if !hasSolidAlpha(srcImg, defaultAlphaThreshold) {
		return nil, errors.New("corrmesh: srcImg has empty alpha silhouette")
	}
	if !hasSolidAlpha(dstImg, defaultAlphaThreshold) {
		return nil, errors.New("corrmesh: dstImg has empty alpha silhouette")
	}

	meshOpts := autorig.MeshOptions{
		AlphaThreshold: defaultAlphaThreshold,
		MaxVertices:    opts.TargetMaxVerts,
	}

	srcGen, err := autorig.GenerateContourMesh(srcImg, meshOpts)
	if err != nil {
		return nil, fmt.Errorf("corrmesh: generate source contour mesh: %w", err)
	}
	dstGen, err := autorig.GenerateContourMesh(dstImg, meshOpts)
	if err != nil {
		return nil, fmt.Errorf("corrmesh: generate target contour mesh: %w", err)
	}

	sw, sh := float64(srcImg.Bounds().Dx()), float64(srcImg.Bounds().Dy())
	dw, dh := float64(dstImg.Bounds().Dx()), float64(dstImg.Bounds().Dy())

	srcVerts, tris := generatedMeshToPixelSpace(srcGen, sw, sh)
	dstVertsRef, dstTrisRef := generatedMeshToPixelSpace(dstGen, dw, dh)

	srcBoundary := rigtransfer.ExtractOrderedBoundary(srcVerts, tris)
	dstBoundary := rigtransfer.ExtractOrderedBoundary(dstVertsRef, dstTrisRef)

	pair, err := Build(srcVerts, tris, srcBoundary, dstBoundary, opts)
	if err != nil {
		return nil, err
	}

	// Set UVs directly in each image's normalized [0,1]^2 texture coordinate space.
	pair.SrcUVs = make([][2]float64, len(pair.SrcVerts))
	for i, p := range pair.SrcVerts {
		pair.SrcUVs[i] = [2]float64{
			clamp01(p[0] / sw),
			clamp01(p[1] / sh),
		}
	}
	pair.DstUVs = make([][2]float64, len(pair.DstVerts))
	for i, p := range pair.DstVerts {
		pair.DstUVs[i] = [2]float64{
			clamp01(p[0] / dw),
			clamp01(p[1] / dh),
		}
	}
	return pair, nil
}

// eliminateFolds attempts progressively stronger fold-removal strategies while
// keeping boundary and landmark distortion as small as possible.
func eliminateFolds(
	srcVerts, warped, cur [][2]float64,
	tris [][3]int,
	handles map[int][2]float64,
	isBnd []bool,
	baseIters int,
	curEnergy float64,
) (best [][2]float64, bestFolds int, bestEnergy float64) {
	best = clonePts(cur)
	bestFolds = countDeformedFolds(srcVerts, best, tris, defaultMinAreaRatio)
	bestEnergy = curEnergy

	// Stage A: longer ARAP relaxation from warped init.
	if res, err := meshopt.SolveARAP(srcVerts, warped, tris, handles, meshopt.ARAPOptions{
		MaxIterations: max(baseIters*4, 48),
	}); err == nil {
		f := countDeformedFolds(srcVerts, res.Vertices, tris, defaultMinAreaRatio)
		if f < bestFolds || (f == bestFolds && res.Energy < bestEnergy) {
			best, bestFolds, bestEnergy = clonePts(res.Vertices), f, res.Energy
		}
		if bestFolds == 0 {
			return best, 0, bestEnergy
		}
	}

	// Stage B: ARAP initialized from rigid Procrustes fit (untangles severe MVC folds).
	if res, err := meshopt.SolveARAP(srcVerts, nil, tris, handles, meshopt.ARAPOptions{
		MaxIterations: max(baseIters*6, 64),
	}); err == nil {
		f := countDeformedFolds(srcVerts, res.Vertices, tris, defaultMinAreaRatio)
		if f < bestFolds || (f == bestFolds && res.Energy < bestEnergy) {
			best, bestFolds, bestEnergy = clonePts(res.Vertices), f, res.Energy
		}
		if bestFolds == 0 {
			return best, 0, bestEnergy
		}
	}

	// Stage C: iterative 1-ring maximin-area untangling on free interior vertices.
	cand := clonePts(best)
	untangleLocalFolds(srcVerts, cand, tris, isBnd, false, 32)
	if f := countDeformedFolds(srcVerts, cand, tris, defaultMinAreaRatio); f < bestFolds {
		best, bestFolds = cand, f
		if bestFolds == 0 {
			return best, 0, computeSimpleARAPEnergy(srcVerts, best, tris)
		}
	}

	// Stage D: meshopt.HealMeshDeform relaxes pinched boundary/interior handles via soft ARAP.
	deltas := make([][2]float64, len(srcVerts))
	for i := range srcVerts {
		deltas[i] = [2]float64{best[i][0] - srcVerts[i][0], best[i][1] - srcVerts[i][1]}
	}
	if hr, err := meshopt.HealMeshDeform(srcVerts, deltas, tris, meshopt.HealOptions{
		MaxStretchRatio: 3.0,
		MinAreaRatio:    defaultMinAreaRatio,
		MaxRepairPasses: 6,
		ARAP: meshopt.ARAPOptions{
			MaxIterations: max(baseIters*4, 48),
		},
	}); err == nil {
		f := countDeformedFolds(srcVerts, hr.Vertices, tris, defaultMinAreaRatio)
		if f < bestFolds || (f == bestFolds && hr.Energy < bestEnergy) {
			best, bestFolds, bestEnergy = clonePts(hr.Vertices), f, hr.Energy
		}
		if bestFolds == 0 {
			return best, 0, bestEnergy
		}
	}

	// Stage E: allow local 1-ring untangling on remaining folded boundary ear vertices too.
	candBnd := clonePts(best)
	untangleLocalFolds(srcVerts, candBnd, tris, isBnd, true, 48)
	if f := countDeformedFolds(srcVerts, candBnd, tris, defaultMinAreaRatio); f < bestFolds {
		best, bestFolds = candBnd, f
		bestEnergy = computeSimpleARAPEnergy(srcVerts, best, tris)
	}

	return best, bestFolds, bestEnergy
}

// untangleLocalFolds iteratively improves folded vertices toward their 1-ring
// centroid / optimal maximin-area position.
func untangleLocalFolds(
	srcVerts, cur [][2]float64,
	tris [][3]int,
	isBnd []bool,
	allowBoundary bool,
	maxIters int,
) {
	n := len(srcVerts)
	vertTris := make([][]int, n)
	nbSets := make([]map[int]struct{}, n)
	restAreas := make([]float64, len(tris))
	for ti, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		restAreas[ti] = triSignedArea2(srcVerts[a], srcVerts[b], srcVerts[c])
		vertTris[a] = append(vertTris[a], ti)
		vertTris[b] = append(vertTris[b], ti)
		vertTris[c] = append(vertTris[c], ti)
		for _, pair := range [3][2]int{{a, b}, {b, c}, {c, a}} {
			u, v := pair[0], pair[1]
			if nbSets[u] == nil {
				nbSets[u] = make(map[int]struct{})
			}
			if nbSets[v] == nil {
				nbSets[v] = make(map[int]struct{})
			}
			nbSets[u][v] = struct{}{}
			nbSets[v][u] = struct{}{}
		}
	}
	neighbors := make([][]int, n)
	for i, s := range nbSets {
		if len(s) == 0 {
			continue
		}
		arr := make([]int, 0, len(s))
		for nb := range s {
			arr = append(arr, nb)
		}
		sort.Ints(arr)
		neighbors[i] = arr
	}

	minRatioAt := func(vi int, pos [2]float64) float64 {
		old := cur[vi]
		cur[vi] = pos
		worst := math.Inf(1)
		for _, ti := range vertTris[vi] {
			ra := restAreas[ti]
			if math.Abs(ra) <= degenerateAreaEps {
				continue
			}
			t := tris[ti]
			r := triSignedArea2(cur[t[0]], cur[t[1]], cur[t[2]]) / ra
			if r < worst {
				worst = r
			}
		}
		cur[vi] = old
		return worst
	}

	for iter := 0; iter < maxIters; iter++ {
		badSet := make(map[int]struct{})
		for ti, tri := range tris {
			ra := restAreas[ti]
			if math.Abs(ra) <= degenerateAreaEps {
				continue
			}
			if triSignedArea2(cur[tri[0]], cur[tri[1]], cur[tri[2]])/ra <= defaultMinAreaRatio {
				for _, v := range tri {
					if allowBoundary || !isBnd[v] {
						badSet[v] = struct{}{}
					}
				}
			}
		}
		if len(badSet) == 0 {
			return
		}
		badVerts := make([]int, 0, len(badSet))
		for v := range badSet {
			badVerts = append(badVerts, v)
		}
		sort.Ints(badVerts)

		improved := false
		for _, vi := range badVerts {
			nbs := neighbors[vi]
			if len(nbs) == 0 {
				continue
			}
			curScore := minRatioAt(vi, cur[vi])
			if curScore > defaultMinAreaRatio {
				continue
			}

			var cx, cy float64
			for _, nb := range nbs {
				cx += cur[nb][0]
				cy += cur[nb][1]
			}
			inv := 1.0 / float64(len(nbs))
			centroid := [2]float64{cx * inv, cy * inv}

			// Evaluate centroid, damped moves, and opposite-edge projections.
			bestPos := cur[vi]
			bestScore := curScore
			tryCand := func(p [2]float64) {
				if !isFinitePt(p) {
					return
				}
				sc := minRatioAt(vi, p)
				if sc > bestScore+1e-9 {
					bestScore = sc
					bestPos = p
				}
			}

			tryCand(centroid)
			for _, alpha := range []float64{0.25, 0.5, 0.75} {
				tryCand([2]float64{
					cur[vi][0] + alpha*(centroid[0]-cur[vi][0]),
					cur[vi][1] + alpha*(centroid[1]-cur[vi][1]),
				})
			}

			// Try shifting strictly across each incident triangle's opposite edge.
			for _, ti := range vertTris[vi] {
				t := tris[ti]
				var j, k int
				switch vi {
				case t[0]:
					j, k = t[1], t[2]
				case t[1]:
					j, k = t[2], t[0]
				default:
					j, k = t[0], t[1]
				}
				mid := [2]float64{0.5 * (cur[j][0] + cur[k][0]), 0.5 * (cur[j][1] + cur[k][1])}
				ex, ey := cur[k][0]-cur[j][0], cur[k][1]-cur[j][1]
				eLen := math.Hypot(ex, ey)
				if eLen <= 1e-9 {
					continue
				}
				sign := 1.0
				if restAreas[ti] < 0 {
					sign = -1.0
				}
				// Inward perpendicular matching source winding sign.
				nx, ny := -ey/eLen*sign, ex/eLen*sign
				for _, frac := range []float64{0.05, 0.15, 0.35, 0.6} {
					tryCand([2]float64{mid[0] + nx*eLen*frac, mid[1] + ny*eLen*frac})
				}
			}

			// Small local pattern search around the best candidate if still folded.
			if bestScore <= defaultMinAreaRatio {
				step := 0.25 * math.Hypot(centroid[0]-bestPos[0], centroid[1]-bestPos[1])
				if step < 1e-3 {
					for _, nb := range nbs {
						if d := math.Hypot(cur[nb][0]-bestPos[0], cur[nb][1]-bestPos[1]); d > step {
							step = d
						}
					}
					step *= 0.2
				}
				for s := 0; s < 8 && bestScore <= defaultMinAreaRatio; s++ {
					moved := false
					for dir := 0; dir < 8; dir++ {
						ang := float64(dir) * (math.Pi / 4.0)
						p := [2]float64{bestPos[0] + step*math.Cos(ang), bestPos[1] + step*math.Sin(ang)}
						sc := minRatioAt(vi, p)
						if sc > bestScore+1e-9 {
							bestScore = sc
							bestPos = p
							moved = true
						}
					}
					if !moved {
						step *= 0.5
					}
				}
			}

			if bestScore > curScore+1e-9 {
				cur[vi] = bestPos
				improved = true
			}
		}
		if !improved {
			break
		}
	}
}

func computeSimpleARAPEnergy(srcVerts, dstVerts [][2]float64, tris [][3]int) float64 {
	res, err := meshopt.SolveARAP(srcVerts, dstVerts, tris, nil, meshopt.ARAPOptions{
		MaxIterations: 1,
	})
	if err != nil {
		return 0
	}
	return res.Energy
}

func generatedMeshToPixelSpace(gm *autorig.GeneratedMesh, w, h float64) ([][2]float64, [][3]int) {
	verts := make([][2]float64, gm.VertexCount)
	for i := 0; i < gm.VertexCount; i++ {
		verts[i] = [2]float64{gm.XY[2*i] * w, gm.XY[2*i+1] * h}
	}
	tris := make([][3]int, gm.TriangleCount)
	for i := 0; i < gm.TriangleCount; i++ {
		tris[i] = [3]int{gm.Indices[3*i], gm.Indices[3*i+1], gm.Indices[3*i+2]}
	}
	return verts, tris
}

func hasSolidAlpha(img *image.NRGBA, thresh uint8) bool {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	for y := 0; y < h; y++ {
		row := img.PixOffset(b.Min.X, b.Min.Y+y)
		for x := 0; x < w; x++ {
			if img.Pix[row+4*x+3] > thresh {
				return true
			}
		}
	}
	return false
}

func findBoundaryVertices(n int, tris [][3]int) []bool {
	type eKey struct{ u, v int }
	counts := make(map[eKey]int, len(tris)*2)
	for _, t := range tris {
		for _, pair := range [3][2]int{{t[0], t[1]}, {t[1], t[2]}, {t[2], t[0]}} {
			u, v := pair[0], pair[1]
			if u > v {
				u, v = v, u
			}
			counts[eKey{u, v}]++
		}
	}
	isBnd := make([]bool, n)
	for k, c := range counts {
		if c == 1 {
			isBnd[k.u] = true
			isBnd[k.v] = true
		}
	}
	return isBnd
}

func countDeformedFolds(srcVerts, dstVerts [][2]float64, tris [][3]int, minAreaRatio float64) int {
	folds := 0
	for _, t := range tris {
		ra := triSignedArea2(srcVerts[t[0]], srcVerts[t[1]], srcVerts[t[2]])
		if math.Abs(ra) <= degenerateAreaEps {
			continue
		}
		da := triSignedArea2(dstVerts[t[0]], dstVerts[t[1]], dstVerts[t[2]])
		if da/ra <= minAreaRatio {
			folds++
		}
	}
	return folds
}

func countConsistentSourceFolds(srcVerts [][2]float64, tris [][3]int) int {
	var sumArea float64
	for _, t := range tris {
		sumArea += triSignedArea2(srcVerts[t[0]], srcVerts[t[1]], srcVerts[t[2]])
	}
	sign := 1.0
	if sumArea < 0 {
		sign = -1.0
	}
	folds := 0
	for _, t := range tris {
		a := triSignedArea2(srcVerts[t[0]], srcVerts[t[1]], srcVerts[t[2]])
		if a*sign <= degenerateAreaEps {
			folds++
		}
	}
	return folds
}

func computeMaxLandmarkError(srcVerts, dstVerts [][2]float64, tris [][3]int, landmarks []Landmark) float64 {
	if len(landmarks) == 0 {
		return 0
	}
	var maxErr float64
	for _, lm := range landmarks {
		mapped := mapPointThroughMesh(lm.Src, srcVerts, dstVerts, tris)
		if d := math.Hypot(mapped[0]-lm.Dst[0], mapped[1]-lm.Dst[1]); d > maxErr {
			maxErr = d
		}
	}
	return maxErr
}

func mapPointThroughMesh(pt [2]float64, srcVerts, dstVerts [][2]float64, tris [][3]int) [2]float64 {
	bestMinW := -1e-6
	var bestMapped [2]float64
	found := false

	for _, t := range tris {
		a, b, c := srcVerts[t[0]], srcVerts[t[1]], srcVerts[t[2]]
		w0, w1, w2, ok := barycentric(pt, a, b, c)
		if !ok {
			continue
		}
		minW := min(w0, min(w1, w2))
		if minW >= bestMinW {
			bestMinW = minW
			cw0, cw1, cw2 := max(0.0, w0), max(0.0, w1), max(0.0, w2)
			sum := cw0 + cw1 + cw2
			if sum > 0 {
				cw0 /= sum
				cw1 /= sum
				cw2 /= sum
			}
			da, db, dc := dstVerts[t[0]], dstVerts[t[1]], dstVerts[t[2]]
			bestMapped = [2]float64{
				cw0*da[0] + cw1*db[0] + cw2*dc[0],
				cw0*da[1] + cw1*db[1] + cw2*dc[1],
			}
			found = true
		}
	}
	if found {
		return bestMapped
	}

	// Fallback: project onto closest triangle edge and interpolate endpoints.
	bestDist := math.Inf(1)
	for _, t := range tris {
		for _, pair := range [3][2]int{{t[0], t[1]}, {t[1], t[2]}, {t[2], t[0]}} {
			u, v := pair[0], pair[1]
			a, b := srcVerts[u], srcVerts[v]
			dx, dy := b[0]-a[0], b[1]-a[1]
			lenSq := dx*dx + dy*dy
			s := 0.0
			if lenSq > 1e-24 {
				s = clamp01(((pt[0]-a[0])*dx + (pt[1]-a[1])*dy) / lenSq)
			}
			proj := [2]float64{a[0] + s*dx, a[1] + s*dy}
			d := math.Hypot(pt[0]-proj[0], pt[1]-proj[1])
			if d < bestDist {
				bestDist = d
				da, db := dstVerts[u], dstVerts[v]
				bestMapped = [2]float64{
					da[0] + s*(db[0]-da[0]),
					da[1] + s*(db[1]-da[1]),
				}
			}
		}
	}
	return bestMapped
}

func nearestVertex(verts [][2]float64, pt [2]float64) (int, float64) {
	bestIdx := -1
	bestDist := math.Inf(1)
	for i, v := range verts {
		if d := math.Hypot(v[0]-pt[0], v[1]-pt[1]); d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx, bestDist
}

func computeBounds(pts [][2]float64) [4]float64 {
	if len(pts) == 0 {
		return [4]float64{}
	}
	minX, maxX := pts[0][0], pts[0][0]
	minY, maxY := pts[0][1], pts[0][1]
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
	return [4]float64{minX, minY, maxX, maxY}
}

func normalizeVertsToBounds(pts [][2]float64, b [4]float64) [][2]float64 {
	w := b[2] - b[0]
	h := b[3] - b[1]
	if w < 1e-12 {
		w = 1
	}
	if h < 1e-12 {
		h = 1
	}
	uvs := make([][2]float64, len(pts))
	for i, p := range pts {
		uvs[i] = [2]float64{clamp01((p[0] - b[0]) / w), clamp01((p[1] - b[1]) / h)}
	}
	return uvs
}

func barycentric(p, a, b, c [2]float64) (w0, w1, w2 float64, ok bool) {
	v0x, v0y := b[0]-a[0], b[1]-a[1]
	v1x, v1y := c[0]-a[0], c[1]-a[1]
	v2x, v2y := p[0]-a[0], p[1]-a[1]
	denom := v0x*v1y - v1x*v0y
	if math.Abs(denom) <= degenerateAreaEps {
		return 0, 0, 0, false
	}
	inv := 1.0 / denom
	w1 = (v2x*v1y - v1x*v2y) * inv
	w2 = (v0x*v2y - v2x*v0y) * inv
	w0 = 1.0 - w1 - w2
	return w0, w1, w2, true
}

func triSignedArea2(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

func isFinitePt(p [2]float64) bool {
	return !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) && !math.IsNaN(p[1]) && !math.IsInf(p[1], 0)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clonePts(pts [][2]float64) [][2]float64 {
	out := make([][2]float64, len(pts))
	copy(out, pts)
	return out
}

type arcLandmark struct {
	uSrc float64
	uDst float64
	lm   Landmark
}

// tryLandmarkAlignedMVCWarp aligns srcBound and dstBoundary piecewise by arc
// length between cyclically consistent boundary landmarks so arcs between
// landmarks never cross or fold, warps interior vertices with rigtransfer MVC,
// and applies exact interior landmark shifts with smooth boundary-vanishing falloff.
func tryLandmarkAlignedMVCWarp(
	srcVerts [][2]float64,
	tris [][3]int,
	srcBound, dstBound [][2]float64,
	isBnd []bool,
	landmarks []Landmark,
	cageSamples int,
	srcScale float64,
) (warped [][2]float64, handles map[int][2]float64, ok bool) {
	if len(landmarks) < 2 {
		return nil, nil, false
	}

	sPoly := ensureCCW(srcBound)
	dPoly := ensureCCW(dstBound)
	sCum, sLen := closedPolyArcLengths(sPoly)
	dCum, dLen := closedPolyArcLengths(dPoly)
	if sLen <= 1e-9 || dLen <= 1e-9 {
		return nil, nil, false
	}

	dstBounds := computeBounds(dPoly)
	dstScale := math.Hypot(dstBounds[2]-dstBounds[0], dstBounds[3]-dstBounds[1])
	if dstScale < 1e-9 {
		dstScale = 1.0
	}
	sBndTol := 0.04 * srcScale
	dBndTol := 0.06 * dstScale

	var bndLMs []arcLandmark
	var intLMs []Landmark
	for _, lm := range landmarks {
		us, ds := projectOntoClosedPoly(lm.Src, sPoly, sCum, sLen)
		ud, dd := projectOntoClosedPoly(lm.Dst, dPoly, dCum, dLen)
		if ds <= sBndTol && dd <= dBndTol {
			bndLMs = append(bndLMs, arcLandmark{uSrc: us, uDst: ud, lm: lm})
		} else {
			intLMs = append(intLMs, lm)
		}
	}
	if len(bndLMs) < 2 {
		return nil, nil, false
	}

	// Sort boundary landmarks by normalized source arc-length uSrc in [0, 1).
	sort.Slice(bndLMs, func(i, j int) bool {
		return bndLMs[i].uSrc < bndLMs[j].uSrc
	})

	// Filter near-duplicate uSrc entries.
	dedup := make([]arcLandmark, 0, len(bndLMs))
	for _, blm := range bndLMs {
		if len(dedup) > 0 && math.Abs(blm.uSrc-dedup[len(dedup)-1].uSrc) < 1e-6 {
			continue
		}
		if len(dedup) > 0 && (1.0-blm.uSrc+dedup[0].uSrc) < 1e-6 {
			continue
		}
		dedup = append(dedup, blm)
	}
	if len(dedup) < 2 {
		return nil, nil, false
	}

	// Verify cyclic monotonicity of uDst (unwrapping relative to dedup[0].uDst).
	uDstUnwrapped := make([]float64, len(dedup))
	baseDst := dedup[0].uDst
	uDstUnwrapped[0] = baseDst
	for i := 1; i < len(dedup); i++ {
		u := dedup[i].uDst
		for u <= uDstUnwrapped[i-1]+1e-6 {
			u += 1.0
		}
		uDstUnwrapped[i] = u
	}
	// Total wrapped arc must stay strictly inside one full loop around baseDst.
	if uDstUnwrapped[len(dedup)-1]-baseDst >= 1.0-1e-6 {
		return nil, nil, false
	}

	mapArc := func(u float64) float64 {
		u = math.Mod(u, 1.0)
		if u < 0 {
			u += 1.0
		}
		m := len(dedup)
		// Find interval [dedup[k].uSrc, dedup[k+1].uSrc] wrapping around 1.0.
		for k := 0; k < m; k++ {
			s0 := dedup[k].uSrc
			s1 := dedup[(k+1)%m].uSrc
			d0 := uDstUnwrapped[k]
			d1 := uDstUnwrapped[(k+1)%m]
			if k+1 == m {
				s1 += 1.0
				d1 = baseDst + 1.0
			}
			uu := u
			if uu < s0-1e-12 {
				uu += 1.0
			}
			if uu >= s0-1e-12 && uu <= s1+1e-12 {
				span := s1 - s0
				f := 0.0
				if span > 1e-12 {
					f = clamp01((uu - s0) / span)
				}
				return math.Mod(d0+f*(d1-d0), 1.0)
			}
		}
		return baseDst
	}

	// Build aligned source & destination MVC cages honoring every boundary landmark.
	srcCage := make([][2]float64, cageSamples)
	dstCage := make([][2]float64, cageSamples)
	for i := 0; i < cageSamples; i++ {
		u := float64(i) / float64(cageSamples)
		srcCage[i] = sampleClosedPolyNormalized(sPoly, sCum, sLen, u)
		dstCage[i] = sampleClosedPolyNormalized(dPoly, dCum, dLen, mapArc(u))
	}

	n := len(srcVerts)
	warped = make([][2]float64, n)
	handles = make(map[int][2]float64)

	for i := 0; i < n; i++ {
		if isBnd[i] {
			us, _ := projectOntoClosedPoly(srcVerts[i], sPoly, sCum, sLen)
			p := sampleClosedPolyNormalized(dPoly, dCum, dLen, mapArc(us))
			warped[i] = p
			handles[i] = p
		} else {
			w := rigtransfer.ComputeMVC(srcCage, srcVerts[i])
			p := rigtransfer.EvalMVC(w, dstCage)
			if isFinitePt(p) {
				warped[i] = p
			} else {
				warped[i] = srcVerts[i]
			}
		}
	}

	// Pin boundary landmarks exactly when near a mesh vertex.
	pinTol := 0.02 * srcScale
	for _, blm := range dedup {
		vi, d := nearestVertex(srcVerts, blm.lm.Src)
		if vi >= 0 && d <= pinTol {
			warped[vi] = blm.lm.Dst
			handles[vi] = blm.lm.Dst
		}
	}

	// Apply smooth boundary-vanishing shifts for interior landmarks and pin
	// enclosing interior triangle vertices so interior landmarks hit accurately.
	sigma := 0.22 * srcScale
	invTwoSig2 := 1.0 / (2.0 * sigma * sigma)
	for _, lm := range intLMs {
		vi, d := nearestVertex(srcVerts, lm.Src)
		if vi >= 0 && !isBnd[vi] && d <= pinTol {
			delta := [2]float64{lm.Dst[0] - warped[vi][0], lm.Dst[1] - warped[vi][1]}
			for j := 0; j < n; j++ {
				if isBnd[j] {
					continue
				}
				dx, dy := srcVerts[j][0]-lm.Src[0], srcVerts[j][1]-lm.Src[1]
				w := math.Exp(-(dx*dx + dy*dy) * invTwoSig2)
				warped[j][0] += w * delta[0]
				warped[j][1] += w * delta[1]
			}
			warped[vi] = lm.Dst
			handles[vi] = lm.Dst
			continue
		}

		ti, w0, w1, w2, found := locateEnclosingTri(lm.Src, srcVerts, tris)
		if !found {
			continue
		}
		t := tris[ti]
		ws := [3]float64{w0, w1, w2}
		curP := [2]float64{
			ws[0]*warped[t[0]][0] + ws[1]*warped[t[1]][0] + ws[2]*warped[t[2]][0],
			ws[0]*warped[t[0]][1] + ws[1]*warped[t[1]][1] + ws[2]*warped[t[2]][1],
		}
		delta := [2]float64{lm.Dst[0] - curP[0], lm.Dst[1] - curP[1]}

		// Compute weight sum over non-boundary vertices of the enclosing triangle.
		var intWSum float64
		for k := 0; k < 3; k++ {
			if !isBnd[t[k]] {
				intWSum += ws[k]
			}
		}
		if intWSum <= 1e-6 {
			continue
		}
		// Scale shift so the interior vertices carry the exact required residual.
		adjDelta := [2]float64{delta[0] / intWSum, delta[1] / intWSum}

		for j := 0; j < n; j++ {
			if isBnd[j] {
				continue
			}
			if _, pinned := handles[j]; pinned {
				continue
			}
			dx, dy := srcVerts[j][0]-lm.Src[0], srcVerts[j][1]-lm.Src[1]
			w := math.Exp(-(dx*dx + dy*dy) * invTwoSig2)
			warped[j][0] += w * adjDelta[0]
			warped[j][1] += w * adjDelta[1]
		}
		// Compute exact residual on the enclosing interior triangle vertices after
		// the Gaussian shift and pin them so ARAP preserves the landmark exactly.
		newP := [2]float64{
			ws[0]*warped[t[0]][0] + ws[1]*warped[t[1]][0] + ws[2]*warped[t[2]][0],
			ws[0]*warped[t[0]][1] + ws[1]*warped[t[1]][1] + ws[2]*warped[t[2]][1],
		}
		corr := [2]float64{(lm.Dst[0] - newP[0]) / intWSum, (lm.Dst[1] - newP[1]) / intWSum}
		for k := 0; k < 3; k++ {
			v := t[k]
			if isBnd[v] {
				continue
			}
			warped[v][0] += corr[0]
			warped[v][1] += corr[1]
			handles[v] = warped[v]
		}
	}

	return warped, handles, true
}

func ensureCCW(poly [][2]float64) [][2]float64 {
	out := clonePts(poly)
	if len(out) < 3 {
		return out
	}
	var sum float64
	for i := range out {
		j := (i + 1) % len(out)
		sum += out[i][0]*out[j][1] - out[j][0]*out[i][1]
	}
	if sum < 0 {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

func closedPolyArcLengths(poly [][2]float64) (cum []float64, total float64) {
	m := len(poly)
	cum = make([]float64, m+1)
	for i := 0; i < m; i++ {
		j := (i + 1) % m
		cum[i+1] = cum[i] + math.Hypot(poly[j][0]-poly[i][0], poly[j][1]-poly[i][1])
	}
	return cum, cum[m]
}

func projectOntoClosedPoly(pt [2]float64, poly [][2]float64, cum []float64, total float64) (u, dist float64) {
	bestDist := math.Inf(1)
	bestS := 0.0
	m := len(poly)
	for i := 0; i < m; i++ {
		j := (i + 1) % m
		a, b := poly[i], poly[j]
		dx, dy := b[0]-a[0], b[1]-a[1]
		lenSq := dx*dx + dy*dy
		f := 0.0
		if lenSq > 1e-24 {
			f = clamp01(((pt[0]-a[0])*dx + (pt[1]-a[1])*dy) / lenSq)
		}
		px, py := a[0]+f*dx, a[1]+f*dy
		d := math.Hypot(pt[0]-px, pt[1]-py)
		if d < bestDist {
			bestDist = d
			bestS = cum[i] + f*(cum[i+1]-cum[i])
		}
	}
	if total > 1e-12 {
		u = math.Mod(bestS/total, 1.0)
		if u < 0 {
			u += 1.0
		}
	}
	return u, bestDist
}

func sampleClosedPolyNormalized(poly [][2]float64, cum []float64, total, u float64) [2]float64 {
	m := len(poly)
	if m == 0 {
		return [2]float64{}
	}
	if m == 1 || total <= 1e-12 {
		return poly[0]
	}
	u = math.Mod(u, 1.0)
	if u < 0 {
		u += 1.0
	}
	s := u * total
	idx := sort.Search(m, func(i int) bool { return cum[i+1] >= s })
	if idx >= m {
		idx = m - 1
	}
	segLen := cum[idx+1] - cum[idx]
	j := (idx + 1) % m
	if segLen <= 1e-15 {
		return poly[idx]
	}
	f := clamp01((s - cum[idx]) / segLen)
	return [2]float64{
		poly[idx][0] + f*(poly[j][0]-poly[idx][0]),
		poly[idx][1] + f*(poly[j][1]-poly[idx][1]),
	}
}

func locateEnclosingTri(pt [2]float64, verts [][2]float64, tris [][3]int) (triIdx int, w0, w1, w2 float64, ok bool) {
	bestMinW := -1e-6
	for i, t := range tris {
		a, b, c := verts[t[0]], verts[t[1]], verts[t[2]]
		bw0, bw1, bw2, valid := barycentric(pt, a, b, c)
		if !valid {
			continue
		}
		minW := min(bw0, min(bw1, bw2))
		if minW >= bestMinW {
			bestMinW = minW
			cw0, cw1, cw2 := max(0.0, bw0), max(0.0, bw1), max(0.0, bw2)
			sum := cw0 + cw1 + cw2
			if sum > 0 {
				cw0 /= sum
				cw1 /= sum
				cw2 /= sum
			}
			triIdx, w0, w1, w2, ok = i, cw0, cw1, cw2, true
		}
	}
	return triIdx, w0, w1, w2, ok
}
