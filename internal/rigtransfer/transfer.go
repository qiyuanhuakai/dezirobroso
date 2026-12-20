package rigtransfer

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"dezirobroso/internal/skeleton"
)

const (
	// MethodHybrid uses MVC inside/on the boundary cage with smooth C1
	// transition to TPS RBF outside the cage and exact landmark pinning.
	MethodHybrid = "hybrid"
	// MethodMVC uses pure 2D Mean Value Coordinates cage warping.
	MethodMVC = "mvc"
	// MethodRBF uses pure 2D Thin-Plate Spline Radial Basis Function warping.
	MethodRBF = "rbf"

	defaultCageSamples  = 48
	defaultMinAreaRatio = 0.05
	maxDeltaTPSControl  = 96
)

// LandmarkPair pins an explicit source-to-target correspondence point.
type LandmarkPair struct {
	Src [2]float64 `json:"src"`
	Dst [2]float64 `json:"dst"`
}

// PartSource describes the rigged source mesh part to transfer from.
type PartSource struct {
	Name         string                        `json:"name"`
	RestVerts    [][2]float64                  `json:"rest_verts"`
	Tris         [][3]int                      `json:"tris"`
	Boundary     [][2]float64                  `json:"boundary,omitempty"`
	ParamDeforms map[string][][][2]float64     `json:"param_deforms,omitempty"`
	Skin         *skeleton.PartSkin            `json:"skin,omitempty"`
	Anchors      map[string][2]float64         `json:"anchors,omitempty"`
}

// PartTarget describes the redesigned target art mesh to transfer onto.
type PartTarget struct {
	Name      string       `json:"name"`
	RestVerts [][2]float64 `json:"rest_verts"`
	Tris      [][3]int     `json:"tris"`
	Boundary  [][2]float64 `json:"boundary,omitempty"`
}

// Options configures rig transfer behavior.
//
// Call DefaultOptions() to obtain the recommended defaults (CageSamples: 48,
// Method: "hybrid", RepairFolds: true, MinAreaRatio: 0.05).
type Options struct {
	CageSamples       int            `json:"cage_samples,omitempty"`
	Method            string         `json:"method,omitempty"`
	PreserveMagnitude bool           `json:"preserve_magnitude,omitempty"`
	RepairFolds       bool           `json:"repair_folds,omitempty"`
	MinAreaRatio      float64        `json:"min_area_ratio,omitempty"`
	ExplicitLandmarks []LandmarkPair `json:"explicit_landmarks,omitempty"`
}

// DefaultOptions returns recommended transfer options with hybrid MVC+RBF
// warping and automatic fold repair enabled.
func DefaultOptions() Options {
	return Options{
		CageSamples:  defaultCageSamples,
		Method:       MethodHybrid,
		RepairFolds:  true,
		MinAreaRatio: defaultMinAreaRatio,
	}
}

// TransferredPart holds all rig data transferred onto a target mesh part.
type TransferredPart struct {
	Name         string                        `json:"name"`
	SourceName   string                        `json:"source_name"`
	ParamDeforms map[string][][][2]float64     `json:"param_deforms,omitempty"`
	Skin         *skeleton.PartSkin            `json:"skin,omitempty"`
	Anchors      map[string][2]float64         `json:"anchors,omitempty"`
	SrcCage      [][2]float64                  `json:"src_cage,omitempty"`
	DstCage      [][2]float64                  `json:"dst_cage,omitempty"`
}

// PartReport summarizes accuracy, coverage, and fold repair for one part transfer.
type PartReport struct {
	SourceName         string  `json:"source_name"`
	TargetName         string  `json:"target_name"`
	Method             string  `json:"method"`
	CageSamples        int     `json:"cage_samples"`
	PhaseShift         int     `json:"phase_shift"`
	SrcVerts           int     `json:"src_verts"`
	DstVerts           int     `json:"dst_verts"`
	CoveredVerts       int     `json:"covered_verts"`
	ExtrapolatedVerts  int     `json:"extrapolated_verts"`
	TransferredParams  int     `json:"transferred_params"`
	TransferredKeys    int     `json:"transferred_keys"`
	TransferredSkin    bool    `json:"transferred_skin"`
	TransferredAnchors int     `json:"transferred_anchors"`
	DetectedFolds      int     `json:"detected_folds"`
	RepairedFolds      int     `json:"repaired_folds"`
	RemainingFolds     int     `json:"remaining_folds"`
	MaxResidualPx      float64 `json:"max_residual_px"`
	BoundaryRMSE       float64 `json:"boundary_rmse"`
}

// BatchReport aggregates transfer metrics across all parts in TransferAll.
type BatchReport struct {
	MatchedParts       int          `json:"matched_parts"`
	UnmatchedTargets   []string     `json:"unmatched_targets,omitempty"`
	TransferredParams  int          `json:"transferred_params"`
	TransferredSkins   int          `json:"transferred_skins"`
	TransferredAnchors int          `json:"transferred_anchors"`
	RepairedFolds      int          `json:"repaired_folds"`
	MaxResidualPx      float64      `json:"max_residual_px"`
	Parts              []PartReport `json:"parts,omitempty"`
}

// BatchResult is returned by TransferAll.
type BatchResult struct {
	Parts  []TransferredPart `json:"parts"`
	Report BatchReport       `json:"report"`
}

// TransferPart transfers parameter deformations, skeletal skin weights, and
// attachment anchors from src to dst via aligned boundary cages and MVC/RBF
// warping.
func TransferPart(src PartSource, dst PartTarget, opts Options) (*TransferredPart, *PartReport, error) {
	if len(src.RestVerts) == 0 {
		return nil, nil, errors.New("rigtransfer: source has no rest vertices")
	}
	if len(dst.RestVerts) == 0 {
		return nil, nil, errors.New("rigtransfer: target has no rest vertices")
	}

	cageSamples := opts.CageSamples
	if cageSamples <= 0 {
		cageSamples = defaultCageSamples
	}
	if cageSamples < 3 {
		cageSamples = 3
	}

	method := opts.Method
	if method == "" {
		method = MethodHybrid
	}
	switch method {
	case MethodHybrid, MethodMVC, MethodRBF:
	default:
		return nil, nil, fmt.Errorf("rigtransfer: unsupported transfer method %q", method)
	}

	minAreaRatio := opts.MinAreaRatio
	if minAreaRatio <= 0 {
		minAreaRatio = defaultMinAreaRatio
	}

	// 1. Extract or use provided boundaries and uniformly resample into aligned cages.
	srcBoundRaw := src.Boundary
	if len(srcBoundRaw) < 3 {
		srcBoundRaw = ExtractOrderedBoundary(src.RestVerts, src.Tris)
	}
	dstBoundRaw := dst.Boundary
	if len(dstBoundRaw) < 3 {
		dstBoundRaw = ExtractOrderedBoundary(dst.RestVerts, dst.Tris)
	}
	if len(srcBoundRaw) < 3 {
		return nil, nil, errors.New("rigtransfer: source boundary has fewer than 3 points")
	}
	if len(dstBoundRaw) < 3 {
		return nil, nil, errors.New("rigtransfer: target boundary has fewer than 3 points")
	}

	srcCage := ResampleClosedLoop(srcBoundRaw, cageSamples)
	dstCageRaw := ResampleClosedLoop(dstBoundRaw, cageSamples)
	dstCage, phaseShift, boundaryRMSE := alignCages(srcCage, dstCageRaw, opts.ExplicitLandmarks)

	// 2. Build forward (src -> dst) and inverse (dst -> src) cage warps.
	invLandmarks := make([]LandmarkPair, len(opts.ExplicitLandmarks))
	for i, lm := range opts.ExplicitLandmarks {
		invLandmarks[i] = LandmarkPair{Src: lm.Dst, Dst: lm.Src}
	}
	fwdWarp := newCageWarp2D(srcCage, dstCage, opts.ExplicitLandmarks, method)
	invWarp := newCageWarp2D(dstCage, srcCage, invLandmarks, method)

	_, srcRMS := pointsCentroidRMS(srcCage)
	_, dstRMS := pointsCentroidRMS(dstCage)
	globalScale := 1.0
	if srcRMS > 1e-12 && dstRMS > 1e-12 {
		globalScale = dstRMS / srcRMS
	}
	srcScale := polygonScale(srcCage)
	if srcScale < 1e-9 {
		srcScale = 1.0
	}

	// 3. Map every dst rest vertex into src rest space, find barycentric
	// containment in src triangles, and precompute safe local Jacobians.
	nDst := len(dst.RestVerts)
	mappedSrc := make([][2]float64, nDst)
	locations := make([]triLocation, nDst)
	localMats := make([][4]float64, nDst) // [j00, j01, j10, j11]
	srcTriBoxes := buildTriBoxes(src.RestVerts, src.Tris)

	var maxResidual float64
	coveredCount := 0
	for i, x := range dst.RestVerts {
		u := invWarp.eval(x)
		mappedSrc[i] = u

		// Measure round-trip mapping residual ||fwd(inv(x)) - x||.
		rt := fwdWarp.eval(u)
		if res := dist2(rt, x); res > maxResidual {
			maxResidual = res
		}

		loc := locateInTriangles(u, src.RestVerts, src.Tris, srcTriBoxes)
		locations[i] = loc
		if loc.found {
			coveredCount++
		}
		localMats[i] = computeSafePushForward(fwdWarp, u, srcScale, globalScale, opts.PreserveMagnitude)
	}
	for _, lm := range opts.ExplicitLandmarks {
		if res := dist2(fwdWarp.eval(lm.Src), lm.Dst); res > maxResidual {
			maxResidual = res
		}
		if res := dist2(invWarp.eval(lm.Dst), lm.Src); res > maxResidual {
			maxResidual = res
		}
	}
	extrapolatedCount := nDst - coveredCount

	// Prepare pre-factored TPS delta extrapolator only if any dst vertex falls
	// outside src.Tris and there are parameter deformations to transfer.
	var deltaBasis *tpsBasis
	var deltaCtrlIdx []int
	if extrapolatedCount > 0 && len(src.ParamDeforms) > 0 {
		deltaCtrlIdx = selectDeltaControlIndices(src.RestVerts, maxDeltaTPSControl)
		ctrlPts := make([][2]float64, len(deltaCtrlIdx))
		for i, vi := range deltaCtrlIdx {
			ctrlPts[i] = src.RestVerts[vi]
		}
		deltaBasis = newTPSBasis(ctrlPts, 1e-5)
	}

	// 4. Transfer all parameter keyforms cleanly through barycentric/TPS + local Jacobian.
	var dstParams map[string][][][2]float64
	transferredKeys := 0
	detectedFolds := 0
	repairedFolds := 0
	remainingFolds := 0

	var dstAdj *meshAdjacency
	if len(dst.Tris) > 0 && len(src.ParamDeforms) > 0 {
		dstAdj = buildMeshAdjacency(len(dst.RestVerts), dst.Tris)
	}

	if len(src.ParamDeforms) > 0 {
		dstParams = make(map[string][][][2]float64, len(src.ParamDeforms))
		paramNames := make([]string, 0, len(src.ParamDeforms))
		for name := range src.ParamDeforms {
			paramNames = append(paramNames, name)
		}
		sort.Strings(paramNames)

		for _, paramName := range paramNames {
			srcKeys := src.ParamDeforms[paramName]
			dstKeys := make([][][2]float64, len(srcKeys))
			for ki, srcDeltas := range srcKeys {
				var extrapTPS *tpsWarp2D
				var maxSrcMag float64
				for _, d := range srcDeltas {
					if m := math.Hypot(d[0], d[1]); m > maxSrcMag {
						maxSrcMag = m
					}
				}
				if deltaBasis != nil {
					ctrlDeltas := make([][2]float64, len(deltaCtrlIdx))
					for i, vi := range deltaCtrlIdx {
						if vi < len(srcDeltas) {
							ctrlDeltas[i] = srcDeltas[vi]
						}
					}
					extrapTPS = deltaBasis.fit2D(ctrlDeltas)
				}

				dstDeltas := make([][2]float64, nDst)
				for i := 0; i < nDst; i++ {
					var dSrc [2]float64
					loc := locations[i]
					if loc.found {
						tri := src.Tris[loc.triIdx]
						var da, db, dc [2]float64
						if tri[0] < len(srcDeltas) {
							da = srcDeltas[tri[0]]
						}
						if tri[1] < len(srcDeltas) {
							db = srcDeltas[tri[1]]
						}
						if tri[2] < len(srcDeltas) {
							dc = srcDeltas[tri[2]]
						}
						dSrc = [2]float64{
							loc.w[0]*da[0] + loc.w[1]*db[0] + loc.w[2]*dc[0],
							loc.w[0]*da[1] + loc.w[1]*db[1] + loc.w[2]*dc[1],
						}
					} else if extrapTPS != nil {
						dSrc = extrapTPS.eval(mappedSrc[i])
						// Guard against runaway far-field extrapolation.
						if maxSrcMag > 0 {
							limit := 2.5 * maxSrcMag
							if mag := math.Hypot(dSrc[0], dSrc[1]); mag > limit {
								scale := limit / mag
								dSrc[0] *= scale
								dSrc[1] *= scale
							}
						} else {
							dSrc = [2]float64{0, 0}
						}
					}

					m := localMats[i]
					dstDeltas[i] = [2]float64{
						m[0]*dSrc[0] + m[1]*dSrc[1],
						m[2]*dSrc[0] + m[3]*dSrc[1],
					}
				}

				if len(dst.Tris) > 0 {
					before := CountFoldedTriangles(dst.RestVerts, dstDeltas, dst.Tris, minAreaRatio)
					detectedFolds += before
					if opts.RepairFolds && before > 0 {
						after := repairMeshFolds(dst.RestVerts, dstDeltas, dst.Tris, dstAdj, minAreaRatio)
						repairedFolds += before - after
						remainingFolds += after
					} else {
						remainingFolds += before
					}
				}

				dstKeys[ki] = dstDeltas
				transferredKeys++
			}
			dstParams[paramName] = dstKeys
		}
	}

	// 5. Transfer skeletal skin weights (barycentric + inverse-distance fallback).
	var dstSkin *skeleton.PartSkin
	transferredSkin := false
	if src.Skin != nil && len(src.Skin.Vertices) > 0 {
		dstSkin = transferSkinWeights(src.RestVerts, src.Tris, src.Skin, mappedSrc, locations)
		transferredSkin = true
	}

	// 6. Transfer attachment/cloth anchors via forward warp.
	var dstAnchors map[string][2]float64
	if len(src.Anchors) > 0 {
		dstAnchors = make(map[string][2]float64, len(src.Anchors))
		for name, pt := range src.Anchors {
			dstAnchors[name] = fwdWarp.eval(pt)
		}
	}

	part := &TransferredPart{
		Name:         dst.Name,
		SourceName:   src.Name,
		ParamDeforms: dstParams,
		Skin:         dstSkin,
		Anchors:      dstAnchors,
		SrcCage:      srcCage,
		DstCage:      dstCage,
	}

	report := &PartReport{
		SourceName:         src.Name,
		TargetName:         dst.Name,
		Method:             method,
		CageSamples:        cageSamples,
		PhaseShift:         phaseShift,
		SrcVerts:           len(src.RestVerts),
		DstVerts:           nDst,
		CoveredVerts:       coveredCount,
		ExtrapolatedVerts:  extrapolatedCount,
		TransferredParams:  len(dstParams),
		TransferredKeys:    transferredKeys,
		TransferredSkin:    transferredSkin,
		TransferredAnchors: len(dstAnchors),
		DetectedFolds:      detectedFolds,
		RepairedFolds:      repairedFolds,
		RemainingFolds:     remainingFolds,
		MaxResidualPx:      maxResidual,
		BoundaryRMSE:       boundaryRMSE,
	}

	return part, report, nil
}

// TransferAll performs batch multi-part rig migration across sources and targets.
//
// partMap optionally maps target part names to source part names (or source
// part names to target part names). Targets not found in partMap fall back to
// exact Name matching against sources. Unmatched targets are recorded in
// BatchResult.Report.UnmatchedTargets without failing the batch.
func TransferAll(
	sources []PartSource,
	targets []PartTarget,
	partMap map[string]string,
	opts Options,
) (*BatchResult, error) {
	srcByName := make(map[string]PartSource, len(sources))
	for _, s := range sources {
		srcByName[s.Name] = s
	}

	// Also index reverse mapping (srcName -> dstName) for caller convenience.
	revMap := make(map[string]string, len(partMap))
	for k, v := range partMap {
		if _, isSrc := srcByName[k]; isSrc {
			if _, exists := revMap[v]; !exists {
				revMap[v] = k
			}
		}
	}

	res := &BatchResult{
		Parts: make([]TransferredPart, 0, len(targets)),
	}

	for _, dst := range targets {
		var src PartSource
		var found bool

		if partMap != nil {
			if mappedSrcName, ok := partMap[dst.Name]; ok {
				src, found = srcByName[mappedSrcName]
			}
		}
		if !found {
			if mappedSrcName, ok := revMap[dst.Name]; ok {
				src, found = srcByName[mappedSrcName]
			}
		}
		if !found {
			src, found = srcByName[dst.Name]
		}
		if !found {
			res.Report.UnmatchedTargets = append(res.Report.UnmatchedTargets, dst.Name)
			continue
		}

		tp, pr, err := TransferPart(src, dst, opts)
		if err != nil {
			return nil, fmt.Errorf("rigtransfer: part %q <- %q: %w", dst.Name, src.Name, err)
		}
		res.Parts = append(res.Parts, *tp)
		res.Report.Parts = append(res.Report.Parts, *pr)
		res.Report.MatchedParts++
		res.Report.TransferredParams += pr.TransferredParams
		if pr.TransferredSkin {
			res.Report.TransferredSkins++
		}
		res.Report.TransferredAnchors += pr.TransferredAnchors
		res.Report.RepairedFolds += pr.RepairedFolds
		if pr.MaxResidualPx > res.Report.MaxResidualPx {
			res.Report.MaxResidualPx = pr.MaxResidualPx
		}
	}

	return res, nil
}

// CountFoldedTriangles returns the number of non-degenerate mesh triangles
// whose deformed signed area ratio (deformedArea / restArea) falls below
// minAreaRatio (including negative/inverted areas).
func CountFoldedTriangles(
	restVerts [][2]float64,
	deltas [][2]float64,
	tris [][3]int,
	minAreaRatio float64,
) int {
	if minAreaRatio <= 0 {
		minAreaRatio = defaultMinAreaRatio
	}
	folds := 0
	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= len(restVerts) || b < 0 || b >= len(restVerts) || c < 0 || c >= len(restVerts) {
			continue
		}
		restArea := triSignedArea2(restVerts[a], restVerts[b], restVerts[c])
		if math.Abs(restArea) <= 1e-10 {
			continue
		}
		pa := addDelta(restVerts[a], deltas, a)
		pb := addDelta(restVerts[b], deltas, b)
		pc := addDelta(restVerts[c], deltas, c)
		defArea := triSignedArea2(pa, pb, pc)
		if defArea/restArea < minAreaRatio {
			folds++
		}
	}
	return folds
}

func addDelta(v [2]float64, deltas [][2]float64, idx int) [2]float64 {
	if idx >= 0 && idx < len(deltas) {
		return [2]float64{v[0] + deltas[idx][0], v[1] + deltas[idx][1]}
	}
	return v
}

// ---------------------------------------------------------------------------
// Contour alignment (centroid + PCA orientation + cyclic phase matching)
// ---------------------------------------------------------------------------

func alignCages(
	srcCage, dstCage [][2]float64,
	landmarks []LandmarkPair,
) (alignedDst [][2]float64, bestShift int, rmse float64) {
	n := len(srcCage)
	if n == 0 || len(dstCage) != n {
		return dstCage, 0, 0
	}

	sMean, sRMS := pointsCentroidRMS(srcCage)
	dMean, dRMS := pointsCentroidRMS(dstCage)
	if sRMS < 1e-12 {
		sRMS = 1
	}
	if dRMS < 1e-12 {
		dRMS = 1
	}

	normS := make([][2]float64, n)
	normD := make([][2]float64, n)
	for i := 0; i < n; i++ {
		normS[i] = [2]float64{(srcCage[i][0] - sMean[0]) / sRMS, (srcCage[i][1] - sMean[1]) / sRMS}
		normD[i] = [2]float64{(dstCage[i][0] - dMean[0]) / dRMS, (dstCage[i][1] - dMean[1]) / dRMS}
	}

	// For anisotropic shapes (without overriding explicit landmarks), align
	// principal PCA axes within +/-60 deg to stay robust under moderate rotation
	// while never flipping a symmetric part 180 degrees.
	if len(landmarks) == 0 {
		angS, anisoS := pcaPrincipalAxis(normS)
		angD, anisoD := pcaPrincipalAxis(normD)
		if anisoS > 1.25 && anisoD > 1.25 {
			dTheta := wrapHalfPi(angD - angS)
			if math.Abs(dTheta) <= math.Pi/3.0 {
				c := math.Cos(-dTheta)
				s := math.Sin(-dTheta)
				for i := range normD {
					x, y := normD[i][0], normD[i][1]
					normD[i] = [2]float64{c*x - s*y, s*x + c*y}
				}
			}
		}
	}

	// Precompute landmark nearest-cage-index pairs if provided.
	type lmIdxPair struct{ sIdx, dIdx float64 }
	var lmPairs []lmIdxPair
	for _, lm := range landmarks {
		lmPairs = append(lmPairs, lmIdxPair{
			sIdx: nearestCageIndex(srcCage, lm.Src),
			dIdx: nearestCageIndex(dstCage, lm.Dst),
		})
	}

	bestCost := math.Inf(1)
	bestRMSE := math.Inf(1)
	fn := float64(n)

	for shift := 0; shift < n; shift++ {
		var l2 float64
		for i := 0; i < n; i++ {
			j := (i + shift) % n
			dx := normS[i][0] - normD[j][0]
			dy := normS[i][1] - normD[j][1]
			l2 += dx*dx + dy*dy
		}
		meanSq := l2 / fn
		cost := meanSq

		if len(lmPairs) > 0 {
			var lmCost float64
			for _, lp := range lmPairs {
				shiftedD := math.Mod(lp.dIdx-float64(shift)+fn, fn)
				diff := math.Abs(lp.sIdx - shiftedD)
				if diff > 0.5*fn {
					diff = fn - diff
				}
				frac := diff / fn
				lmCost += frac * frac
			}
			cost = meanSq + 10.0*(lmCost/float64(len(lmPairs)))
		}

		if cost < bestCost {
			bestCost = cost
			bestShift = shift
			bestRMSE = math.Sqrt(meanSq)
		}
	}

	alignedDst = make([][2]float64, n)
	for i := 0; i < n; i++ {
		alignedDst[i] = dstCage[(i+bestShift)%n]
	}
	return alignedDst, bestShift, bestRMSE
}

func pointsCentroidRMS(pts [][2]float64) ([2]float64, float64) {
	if len(pts) == 0 {
		return [2]float64{}, 0
	}
	var mx, my float64
	for _, p := range pts {
		mx += p[0]
		my += p[1]
	}
	n := float64(len(pts))
	mx /= n
	my /= n
	var sq float64
	for _, p := range pts {
		dx := p[0] - mx
		dy := p[1] - my
		sq += dx*dx + dy*dy
	}
	return [2]float64{mx, my}, math.Sqrt(sq / n)
}

func pcaPrincipalAxis(normPts [][2]float64) (angle float64, anisotropy float64) {
	var cxx, cxy, cyy float64
	for _, p := range normPts {
		cxx += p[0] * p[0]
		cxy += p[0] * p[1]
		cyy += p[1] * p[1]
	}
	n := float64(len(normPts))
	if n == 0 {
		return 0, 1
	}
	cxx /= n
	cxy /= n
	cyy /= n

	tr := cxx + cyy
	diff := cxx - cyy
	disc := math.Hypot(diff, 2*cxy)
	l1 := 0.5 * (tr + disc)
	l2 := 0.5 * (tr - disc)
	if l2 <= 1e-12 {
		anisotropy = 1e6
	} else {
		anisotropy = l1 / l2
	}
	angle = 0.5 * math.Atan2(2*cxy, diff)
	return angle, anisotropy
}

func wrapHalfPi(a float64) float64 {
	for a > math.Pi/2 {
		a -= math.Pi
	}
	for a <= -math.Pi/2 {
		a += math.Pi
	}
	return a
}

func nearestCageIndex(cage [][2]float64, pt [2]float64) float64 {
	n := len(cage)
	bestDist := math.Inf(1)
	bestIdx := 0.0
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		abx := cage[j][0] - cage[i][0]
		aby := cage[j][1] - cage[i][1]
		lenSq := abx*abx + aby*aby
		t := 0.0
		if lenSq > 1e-24 {
			t = ((pt[0]-cage[i][0])*abx + (pt[1]-cage[i][1])*aby) / lenSq
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
		}
		proj := [2]float64{cage[i][0] + t*abx, cage[i][1] + t*aby}
		d := dist2(pt, proj)
		if d < bestDist {
			bestDist = d
			bestIdx = float64(i) + t
		}
	}
	return bestIdx
}

// ---------------------------------------------------------------------------
// Hybrid MVC + TPS RBF Cage Warp
// ---------------------------------------------------------------------------

type cageWarp2D struct {
	method     string
	fromCage   [][2]float64
	toCage     [][2]float64
	fromScale  float64
	tps        *tpsWarp2D
	lmResidual *tpsWarp2D
}

func newCageWarp2D(fromCage, toCage [][2]float64, landmarks []LandmarkPair, method string) *cageWarp2D {
	scale := polygonScale(fromCage)
	if scale < 1e-9 {
		scale = 1.0
	}
	w := &cageWarp2D{
		method:    method,
		fromCage:  fromCage,
		toCage:    toCage,
		fromScale: scale,
	}

	// Build TPS warp (prioritizing explicit landmarks over cage vertices if
	// they coincide) for "rbf" and "hybrid" modes.
	if method == MethodRBF || method == MethodHybrid {
		total := len(landmarks) + len(fromCage)
		srcPts := make([][2]float64, 0, total)
		dstPts := make([][2]float64, 0, total)
		for _, lm := range landmarks {
			srcPts = append(srcPts, lm.Src)
			dstPts = append(dstPts, lm.Dst)
		}
		for i := range fromCage {
			srcPts = append(srcPts, fromCage[i])
			dstPts = append(dstPts, toCage[i])
		}
		w.tps = fitTPS2D(srcPts, dstPts, 1e-8)
	}

	// For MVC and Hybrid modes, if explicit landmarks exist, fit a smooth
	// TPS residual correction that pins landmarks accurately while preserving
	// zero residual along non-coincident boundary cage vertices.
	if len(landmarks) > 0 && (method == MethodMVC || method == MethodHybrid) {
		proxEps := 0.02 * scale
		resSrc := make([][2]float64, 0, len(landmarks)+len(fromCage))
		resVal := make([][2]float64, 0, len(landmarks)+len(fromCage))
		for _, lm := range landmarks {
			base := w.evalBase(lm.Src)
			resSrc = append(resSrc, lm.Src)
			resVal = append(resVal, [2]float64{lm.Dst[0] - base[0], lm.Dst[1] - base[1]})
		}
		for _, cp := range fromCage {
			tooClose := false
			for _, lm := range landmarks {
				if dist2(cp, lm.Src) <= proxEps {
					tooClose = true
					break
				}
			}
			if !tooClose {
				resSrc = append(resSrc, cp)
				resVal = append(resVal, [2]float64{0, 0})
			}
		}
		w.lmResidual = fitTPS2D(resSrc, resVal, 1e-8)
	}

	return w
}

func (w *cageWarp2D) evalBase(pt [2]float64) [2]float64 {
	switch w.method {
	case MethodRBF:
		return w.tps.eval(pt)
	case MethodMVC:
		weights := ComputeMVC(w.fromCage, pt)
		return EvalMVC(weights, w.toCage)
	default: // MethodHybrid
		weights := ComputeMVC(w.fromCage, pt)
		mvcPt := EvalMVC(weights, w.toCage)
		if pointInPolygon(pt, w.fromCage) {
			return mvcPt
		}
		d := distToPolygonBoundary(pt, w.fromCage)
		band := 0.25 * w.fromScale
		if band < 1e-6 {
			band = 1e-6
		}
		t := d / band
		if t > 1 {
			t = 1
		}
		alpha := t * t * (3 - 2*t) // C1 smoothstep
		tpsPt := w.tps.eval(pt)
		return [2]float64{
			mvcPt[0] + alpha*(tpsPt[0]-mvcPt[0]),
			mvcPt[1] + alpha*(tpsPt[1]-mvcPt[1]),
		}
	}
}

func (w *cageWarp2D) eval(pt [2]float64) [2]float64 {
	out := w.evalBase(pt)
	if w.lmResidual != nil {
		corr := w.lmResidual.eval(pt)
		out[0] += corr[0]
		out[1] += corr[1]
	}
	return out
}

// ---------------------------------------------------------------------------
// Safe Local Jacobian Push-Forward (2x2 polar + singular-value clamping)
// ---------------------------------------------------------------------------

func computeSafePushForward(
	fwd *cageWarp2D,
	u [2]float64,
	srcScale float64,
	globalScale float64,
	preserveMagnitude bool,
) [4]float64 {
	h := 1e-4 * math.Max(1.0, srcScale)
	inv2h := 0.5 / h

	px := fwd.eval([2]float64{u[0] + h, u[1]})
	mx := fwd.eval([2]float64{u[0] - h, u[1]})
	py := fwd.eval([2]float64{u[0], u[1] + h})
	my := fwd.eval([2]float64{u[0], u[1] - h})

	a := (px[0] - mx[0]) * inv2h
	b := (py[0] - my[0]) * inv2h
	c := (px[1] - mx[1]) * inv2h
	d := (py[1] - my[1]) * inv2h

	if math.IsNaN(a) || math.IsNaN(b) || math.IsNaN(c) || math.IsNaN(d) ||
		math.IsInf(a, 0) || math.IsInf(b, 0) || math.IsInf(c, 0) || math.IsInf(d, 0) {
		s := globalScale
		if preserveMagnitude {
			s = 1.0
		}
		return [4]float64{s, 0, 0, s}
	}

	det := a*d - b*c
	minDet := 1e-6 * globalScale * globalScale

	// Polar rotation angle phi maximizing tr(R(-phi) * J).
	phi := math.Atan2(c-b, a+d)
	cp := math.Cos(phi)
	sp := math.Sin(phi)

	if preserveMagnitude {
		// Pure SO(2) rotation preserving source delta magnitude.
		return [4]float64{cp, -sp, sp, cp}
	}

	if det <= minDet {
		// Inverted or collapsed local Jacobian: fall back to safe scaled rotation.
		return [4]float64{globalScale * cp, -globalScale * sp, globalScale * sp, globalScale * cp}
	}

	// Symmetric positive-definite stretch S = R(-phi) * J.
	s00 := cp*a + sp*c
	s01 := cp*b + sp*d
	s10 := -sp*a + cp*c
	s11 := -sp*b + cp*d
	symOff := 0.5 * (s01 + s10)

	// Eigenvalues of 2x2 symmetric matrix S and safe clamping.
	tr := s00 + s11
	diff := s00 - s11
	disc := math.Hypot(diff, 2*symOff)
	l1 := 0.5 * (tr + disc)
	l2 := 0.5 * (tr - disc)

	minS := 0.15 * globalScale
	maxS := 4.0 * globalScale
	cl1 := clampFloat(l1, minS, maxS)
	cl2 := clampFloat(l2, minS, maxS)

	// Reconstruct clamped symmetric stretch S'.
	var cs00, cs01, cs11 float64
	if disc <= 1e-12 {
		avg := 0.5 * (cl1 + cl2)
		cs00, cs01, cs11 = avg, 0, avg
	} else {
		theta := 0.5 * math.Atan2(2*symOff, diff)
		ct := math.Cos(theta)
		st := math.Sin(theta)
		cs00 = cl1*ct*ct + cl2*st*st
		cs01 = (cl1 - cl2) * ct * st
		cs11 = cl1*st*st + cl2*ct*ct
	}

	// Safe Jacobian J' = R(phi) * S'.
	return [4]float64{
		cp*cs00 - sp*cs01,
		cp*cs01 - sp*cs11,
		sp*cs00 + cp*cs01,
		sp*cs01 + cp*cs11,
	}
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

// ---------------------------------------------------------------------------
// Source Triangle Location, Delta Control Subsampling, & Skin Transfer
// ---------------------------------------------------------------------------

type triBBox struct {
	minX, minY, maxX, maxY float64
	valid                  bool
}

type triLocation struct {
	found  bool
	triIdx int
	w      [3]float64
}

func buildTriBoxes(verts [][2]float64, tris [][3]int) []triBBox {
	boxes := make([]triBBox, len(tris))
	for i, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= len(verts) || b < 0 || b >= len(verts) || c < 0 || c >= len(verts) {
			continue
		}
		va, vb, vc := verts[a], verts[b], verts[c]
		if math.Abs(triSignedArea2(va, vb, vc)) <= 1e-12 {
			continue
		}
		boxes[i] = triBBox{
			minX:  math.Min(va[0], math.Min(vb[0], vc[0])),
			maxX:  math.Max(va[0], math.Max(vb[0], vc[0])),
			minY:  math.Min(va[1], math.Min(vb[1], vc[1])),
			maxY:  math.Max(va[1], math.Max(vb[1], vc[1])),
			valid: true,
		}
	}
	return boxes
}

func locateInTriangles(pt [2]float64, verts [][2]float64, tris [][3]int, boxes []triBBox) triLocation {
	const baryEps = 1e-6
	bestMinBary := -baryEps
	var best triLocation

	for i, tri := range tris {
		bb := boxes[i]
		if !bb.valid {
			continue
		}
		pad := 1e-5 * math.Max(1.0, math.Max(bb.maxX-bb.minX, bb.maxY-bb.minY))
		if pt[0] < bb.minX-pad || pt[0] > bb.maxX+pad || pt[1] < bb.minY-pad || pt[1] > bb.maxY+pad {
			continue
		}
		va, vb, vc := verts[tri[0]], verts[tri[1]], verts[tri[2]]
		w0, w1, w2, ok := barycentricCoords(pt, va, vb, vc)
		if !ok {
			continue
		}
		minW := math.Min(w0, math.Min(w1, w2))
		if minW >= bestMinBary {
			bestMinBary = minW
			// Clamp tiny negative boundary epsilons and renormalize.
			cw0 := math.Max(0, w0)
			cw1 := math.Max(0, w1)
			cw2 := math.Max(0, w2)
			sum := cw0 + cw1 + cw2
			if sum > 0 {
				cw0 /= sum
				cw1 /= sum
				cw2 /= sum
			}
			best = triLocation{found: true, triIdx: i, w: [3]float64{cw0, cw1, cw2}}
		}
	}
	return best
}

func barycentricCoords(p, a, b, c [2]float64) (w0, w1, w2 float64, ok bool) {
	v0x, v0y := b[0]-a[0], b[1]-a[1]
	v1x, v1y := c[0]-a[0], c[1]-a[1]
	v2x, v2y := p[0]-a[0], p[1]-a[1]

	denom := v0x*v1y - v1x*v0y
	if math.Abs(denom) <= 1e-12 {
		return 0, 0, 0, false
	}
	inv := 1.0 / denom
	w1 = (v2x*v1y - v1x*v2y) * inv
	w2 = (v0x*v2y - v2x*v0y) * inv
	w0 = 1.0 - w1 - w2
	return w0, w1, w2, true
}

func selectDeltaControlIndices(verts [][2]float64, maxCtrl int) []int {
	n := len(verts)
	if n <= maxCtrl {
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out
	}
	// Deterministic farthest-point sampling starting from vertex 0.
	selected := make([]int, 0, maxCtrl)
	selected = append(selected, 0)
	minDistSq := make([]float64, n)
	for i := 0; i < n; i++ {
		dx := verts[i][0] - verts[0][0]
		dy := verts[i][1] - verts[0][1]
		minDistSq[i] = dx*dx + dy*dy
	}
	for len(selected) < maxCtrl {
		bestIdx := -1
		bestD := -1.0
		for i := 0; i < n; i++ {
			if minDistSq[i] > bestD {
				bestD = minDistSq[i]
				bestIdx = i
			}
		}
		if bestIdx < 0 || bestD <= 1e-18 {
			break
		}
		selected = append(selected, bestIdx)
		p := verts[bestIdx]
		for i := 0; i < n; i++ {
			dx := verts[i][0] - p[0]
			dy := verts[i][1] - p[1]
			d := dx*dx + dy*dy
			if d < minDistSq[i] {
				minDistSq[i] = d
			}
		}
	}
	return selected
}

func transferSkinWeights(
	srcVerts [][2]float64,
	srcTris [][3]int,
	srcSkin *skeleton.PartSkin,
	mappedSrc [][2]float64,
	locations []triLocation,
) *skeleton.PartSkin {
	nDst := len(mappedSrc)
	out := &skeleton.PartSkin{
		Vertices: make([]skeleton.VertexInfluence, nDst),
	}

	// Collect indices of weighted source vertices for inverse-distance fallback.
	var weightedSrc []int
	for vi := 0; vi < len(srcVerts) && vi < len(srcSkin.Vertices); vi++ {
		var s float64
		for _, bw := range srcSkin.Vertices[vi].Weights {
			if bw.Weight > 0 && !math.IsNaN(bw.Weight) && !math.IsInf(bw.Weight, 0) {
				s += bw.Weight
			}
		}
		if s > 0 {
			weightedSrc = append(weightedSrc, vi)
		}
	}
	if len(weightedSrc) == 0 {
		return out
	}

	const kNearest = 4
	for i := 0; i < nDst; i++ {
		accum := make(map[string]float64)

		if locations[i].found {
			tri := srcTris[locations[i].triIdx]
			for ci := 0; ci < 3; ci++ {
				vi := tri[ci]
				bary := locations[i].w[ci]
				if bary <= 0 || vi < 0 || vi >= len(srcSkin.Vertices) {
					continue
				}
				for _, bw := range srcSkin.Vertices[vi].Weights {
					if bw.Weight > 0 && !math.IsNaN(bw.Weight) && !math.IsInf(bw.Weight, 0) {
						accum[bw.Bone] += bary * bw.Weight
					}
				}
			}
		}

		// Inverse-distance Shepard fallback for uncovered or zero-weight regions.
		if len(accum) == 0 {
			u := mappedSrc[i]
			type cand struct {
				vi     int
				distSq float64
			}
			cands := make([]cand, len(weightedSrc))
			for ci, vi := range weightedSrc {
				dx := srcVerts[vi][0] - u[0]
				dy := srcVerts[vi][1] - u[1]
				cands[ci] = cand{vi: vi, distSq: dx*dx + dy*dy}
			}
			sort.Slice(cands, func(a, b int) bool {
				if cands[a].distSq != cands[b].distSq {
					return cands[a].distSq < cands[b].distSq
				}
				return cands[a].vi < cands[b].vi
			})

			if cands[0].distSq <= 1e-18 {
				for _, bw := range srcSkin.Vertices[cands[0].vi].Weights {
					if bw.Weight > 0 && !math.IsNaN(bw.Weight) && !math.IsInf(bw.Weight, 0) {
						accum[bw.Bone] += bw.Weight
					}
				}
			} else {
				k := kNearest
				if len(cands) < k {
					k = len(cands)
				}
				for ci := 0; ci < k; ci++ {
					invD := 1.0 / cands[ci].distSq
					for _, bw := range srcSkin.Vertices[cands[ci].vi].Weights {
						if bw.Weight > 0 && !math.IsNaN(bw.Weight) && !math.IsInf(bw.Weight, 0) {
							accum[bw.Bone] += invD * bw.Weight
						}
					}
				}
			}
		}

		var total float64
		for _, w := range accum {
			total += w
		}
		if total <= 0 {
			continue
		}

		ws := make([]skeleton.BoneWeight, 0, len(accum))
		for bone, w := range accum {
			nw := w / total
			if nw >= 1e-6 {
				ws = append(ws, skeleton.BoneWeight{Bone: bone, Weight: nw})
			}
		}
		if len(ws) == 0 {
			for bone, w := range accum {
				ws = append(ws, skeleton.BoneWeight{Bone: bone, Weight: w / total})
			}
		}
		sort.Slice(ws, func(a, b int) bool {
			if ws[a].Weight != ws[b].Weight {
				return ws[a].Weight > ws[b].Weight
			}
			return ws[a].Bone < ws[b].Bone
		})
		out.Vertices[i] = skeleton.VertexInfluence{Weights: ws}
	}

	out.NormalizeWeights()
	return out
}

// ---------------------------------------------------------------------------
// Iterative Fold Detection & Repair (1-ring Laplacian/median + delta scaling)
// ---------------------------------------------------------------------------

type meshAdjacency struct {
	neighbors  [][]int
	vertTris   [][]int
	isBoundary []bool
}

func buildMeshAdjacency(nVerts int, tris [][3]int) *meshAdjacency {
	adj := &meshAdjacency{
		neighbors:  make([][]int, nVerts),
		vertTris:   make([][]int, nVerts),
		isBoundary: make([]bool, nVerts),
	}
	nbSets := make([]map[int]struct{}, nVerts)
	type uEdge struct{ a, b int }
	edgeCount := make(map[uEdge]int, len(tris)*2)

	for ti, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= nVerts || b < 0 || b >= nVerts || c < 0 || c >= nVerts {
			continue
		}
		if a == b || b == c || c == a {
			continue
		}
		adj.vertTris[a] = append(adj.vertTris[a], ti)
		adj.vertTris[b] = append(adj.vertTris[b], ti)
		adj.vertTris[c] = append(adj.vertTris[c], ti)

		pairs := [3][2]int{{a, b}, {b, c}, {c, a}}
		for _, p := range pairs {
			u, v := p[0], p[1]
			if nbSets[u] == nil {
				nbSets[u] = make(map[int]struct{})
			}
			if nbSets[v] == nil {
				nbSets[v] = make(map[int]struct{})
			}
			nbSets[u][v] = struct{}{}
			nbSets[v][u] = struct{}{}

			ek := uEdge{u, v}
			if u > v {
				ek = uEdge{v, u}
			}
			edgeCount[ek]++
		}
	}

	for ek, cnt := range edgeCount {
		if cnt == 1 {
			adj.isBoundary[ek.a] = true
			adj.isBoundary[ek.b] = true
		}
	}
	for vi, set := range nbSets {
		if len(set) == 0 {
			continue
		}
		nbs := make([]int, 0, len(set))
		for nb := range set {
			nbs = append(nbs, nb)
		}
		sort.Ints(nbs)
		adj.neighbors[vi] = nbs
	}
	return adj
}

func repairMeshFolds(
	restVerts [][2]float64,
	deltas [][2]float64,
	tris [][3]int,
	adj *meshAdjacency,
	minAreaRatio float64,
) int {
	if adj == nil {
		adj = buildMeshAdjacency(len(restVerts), tris)
	}
	restAreas := make([]float64, len(tris))
	for ti, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a >= 0 && a < len(restVerts) && b >= 0 && b < len(restVerts) && c >= 0 && c < len(restVerts) {
			restAreas[ti] = triSignedArea2(restVerts[a], restVerts[b], restVerts[c])
		}
	}

	minRatioForVert := func(vi int, candDelta [2]float64) float64 {
		worst := math.Inf(1)
		old := deltas[vi]
		deltas[vi] = candDelta
		for _, ti := range adj.vertTris[vi] {
			ra := restAreas[ti]
			if math.Abs(ra) <= 1e-10 {
				continue
			}
			tri := tris[ti]
			pa := addDelta(restVerts[tri[0]], deltas, tri[0])
			pb := addDelta(restVerts[tri[1]], deltas, tri[1])
			pc := addDelta(restVerts[tri[2]], deltas, tri[2])
			r := triSignedArea2(pa, pb, pc) / ra
			if r < worst {
				worst = r
			}
		}
		deltas[vi] = old
		return worst
	}

	collectBadVerts := func() ([]int, int) {
		badSet := make(map[int]struct{})
		foldCount := 0
		for ti, tri := range tris {
			ra := restAreas[ti]
			if math.Abs(ra) <= 1e-10 {
				continue
			}
			pa := addDelta(restVerts[tri[0]], deltas, tri[0])
			pb := addDelta(restVerts[tri[1]], deltas, tri[1])
			pc := addDelta(restVerts[tri[2]], deltas, tri[2])
			if triSignedArea2(pa, pb, pc)/ra < minAreaRatio {
				foldCount++
				badSet[tri[0]] = struct{}{}
				badSet[tri[1]] = struct{}{}
				badSet[tri[2]] = struct{}{}
			}
		}
		if foldCount == 0 {
			return nil, 0
		}
		verts := make([]int, 0, len(badSet))
		for vi := range badSet {
			verts = append(verts, vi)
		}
		sort.Ints(verts)
		return verts, foldCount
	}

	// Stage 1: Iterative 1-ring median / Laplacian smoothing on folded vertices.
	for iter := 0; iter < 24; iter++ {
		badVerts, folds := collectBadVerts()
		if folds == 0 {
			return 0
		}
		improved := false
		for _, vi := range badVerts {
			nbs := adj.neighbors[vi]
			if len(nbs) == 0 {
				continue
			}
			curScore := minRatioForVert(vi, deltas[vi])
			if curScore >= minAreaRatio {
				continue
			}

			// Candidate 1: component-wise median of 1-ring neighbor deltas.
			xs := make([]float64, len(nbs))
			ys := make([]float64, len(nbs))
			var avgDX, avgDY, avgPX, avgPY float64
			for k, nb := range nbs {
				xs[k] = deltas[nb][0]
				ys[k] = deltas[nb][1]
				avgDX += deltas[nb][0]
				avgDY += deltas[nb][1]
				avgPX += restVerts[nb][0] + deltas[nb][0]
				avgPY += restVerts[nb][1] + deltas[nb][1]
			}
			invNb := 1.0 / float64(len(nbs))
			avgDX *= invNb
			avgDY *= invNb
			avgPX *= invNb
			avgPY *= invNb

			medDelta := [2]float64{medianFloat64(xs), medianFloat64(ys)}
			lapDelta := [2]float64{avgDX, avgDY}
			blendDelta := [2]float64{0.5 * (deltas[vi][0] + avgDX), 0.5 * (deltas[vi][1] + avgDY)}
			dampedDelta := [2]float64{0.5 * deltas[vi][0], 0.5 * deltas[vi][1]}

			cands := [][2]float64{medDelta, lapDelta, blendDelta, dampedDelta}
			if !adj.isBoundary[vi] {
				posLapDelta := [2]float64{avgPX - restVerts[vi][0], avgPY - restVerts[vi][1]}
				cands = append(cands, posLapDelta)
			}

			bestCand := deltas[vi]
			bestScore := curScore
			for _, cand := range cands {
				sc := minRatioForVert(vi, cand)
				if sc > bestScore+1e-9 {
					bestScore = sc
					bestCand = cand
				}
			}
			if bestScore > curScore+1e-9 {
				deltas[vi] = bestCand
				improved = true
			}
		}
		if !improved {
			break
		}
	}

	// Stage 2: Local neighborhood delta damping for stubborn folded regions.
	for iter := 0; iter < 16; iter++ {
		badVerts, folds := collectBadVerts()
		if folds == 0 {
			return 0
		}
		dampSet := make(map[int]struct{}, len(badVerts)*2)
		for _, vi := range badVerts {
			dampSet[vi] = struct{}{}
			for _, nb := range adj.neighbors[vi] {
				dampSet[nb] = struct{}{}
			}
		}
		for vi := range dampSet {
			deltas[vi][0] *= 0.7
			deltas[vi][1] *= 0.7
		}
	}

	// Stage 3: Guaranteed safe global delta scaling bisection if any folds remain.
	if _, folds := collectBadVerts(); folds > 0 {
		orig := make([][2]float64, len(deltas))
		copy(orig, deltas)
		lo, hi := 0.0, 1.0
		for step := 0; step < 18; step++ {
			mid := 0.5 * (lo + hi)
			for i := range deltas {
				deltas[i][0] = orig[i][0] * mid
				deltas[i][1] = orig[i][1] * mid
			}
			if CountFoldedTriangles(restVerts, deltas, tris, minAreaRatio) == 0 {
				lo = mid
			} else {
				hi = mid
			}
		}
		for i := range deltas {
			deltas[i][0] = orig[i][0] * lo
			deltas[i][1] = orig[i][1] * lo
		}
	}

	return CountFoldedTriangles(restVerts, deltas, tris, minAreaRatio)
}

func medianFloat64(xs []float64) float64 {
	n := len(xs)
	if n == 0 {
		return 0
	}
	cp := make([]float64, n)
	copy(cp, xs)
	sort.Float64s(cp)
	if n%2 == 1 {
		return cp[n/2]
	}
	return 0.5 * (cp[n/2-1] + cp[n/2])
}
