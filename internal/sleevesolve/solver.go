// Package sleevesolve implements a pure-Go Maximum-Likelihood / MAP
// Constant-Width Bishop-Frame Elastica sleeve curvature solver.
//
// Given a puff/bishop sleeve triangle mesh and a 2-bone arm pose
// (ArmRoot -> Elbow -> Wrist in ArmRoot local space), SolveFrame / SolveSequence
// construct a smooth C2 cubic-Bezier elbow centerline with continuous Bishop
// normal frame, Jacobian-safe outward puff shift, and world-space width
// compensation (when ArmRoot is foreshortened by scale < 1.0), then minimize:
//
//	E(P) = E_ARAP(P; rest_fs) + lambda_upper ||P_up - G_up||^2
//	     + lambda_body ||P_body - G_body||^2 + lambda_pin ||P_pin - T_pin||^2
//
// subject to a positive-area zero-inversion barrier across both keyframes and
// linear-interpolation substeps. All lateral coordinates are expressed relative
// to the signed bend direction so left/right mirrors and inward/outward bends
// obey the exact same constant-width curvature law.
package sleevesolve

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

const unsetPinSentinel = -1e9

// Config controls the MAP sleeve solver priors, width preservation, and barrier settings.
type Config struct {
	SlideBackPx       float64 `json:"slide_back_px"`
	RuffleScale       float64 `json:"ruffle_scale"`
	CuffScale         float64 `json:"cuff_scale"`
	InwardCompress    float64 `json:"inward_compress"`
	OutwardCompress   float64 `json:"outward_compress"`
	PuffSwell         float64 `json:"puff_swell"`
	WorldWidthComp    bool    `json:"world_width_comp"`
	MaxCurvatureGuard float64 `json:"max_curvature_guard"`
	PivotShiftInPx    float64 `json:"pivot_shift_in_px"`
	PivotShiftDownPx  float64 `json:"pivot_shift_down_px"`
	BendStartOffsetPx float64 `json:"bend_start_offset_px"`
	BendSpanPx        float64 `json:"bend_span_px"`
	GravitySagPx      float64 `json:"gravity_sag_px"`
	UpperPriorWeight  float64 `json:"upper_prior_weight"`
	BodyPriorWeight   float64 `json:"body_prior_weight"`
	PinWeight         float64 `json:"pin_weight"`
	SMin              float64 `json:"s_min"`
	SMax              float64 `json:"s_max"`
	MinAreaRatio      float64 `json:"min_area_ratio"`
	MinSigmaGuard     float64 `json:"min_sigma_guard"`
	MaxWeightMult     float64 `json:"max_weight_mult"`
	Iters             int     `json:"iters"`
	CGMaxIters        int     `json:"cg_max_iters"`
	CGTol             float64 `json:"cg_tol"`
	ShoulderPinY      float64 `json:"shoulder_pin_y"`
	CuffLineY0        float64 `json:"cuff_line_y0"`
	CuffLineSlope     float64 `json:"cuff_line_slope"`
	CuffPinMargin     float64 `json:"cuff_pin_margin"`
	FollowElbowTrans  bool    `json:"follow_elbow_trans"`
}

// DefaultConfig returns the constant-width Bishop-frame Elastica MAP defaults.
func DefaultConfig() Config {
	return Config{
		SlideBackPx:       82.0,
		RuffleScale:       0.72,
		CuffScale:         0.96,
		InwardCompress:    0.08,
		OutwardCompress:   0.0,
		PuffSwell:         0.06,
		WorldWidthComp:    true,
		MaxCurvatureGuard: 0.52,
		PivotShiftInPx:    34.0,
		PivotShiftDownPx:  10.0,
		BendStartOffsetPx: 30.0,
		BendSpanPx:        150.0,
		GravitySagPx:      14.0,
		UpperPriorWeight:  14.0,
		BodyPriorWeight:   3.0,
		PinWeight:         5000.0,
		SMin:              0.52,
		SMax:              1.32,
		MinAreaRatio:      0.14,
		MinSigmaGuard:     0.36,
		MaxWeightMult:     25000.0,
		Iters:             56,
		CGMaxIters:        240,
		CGTol:             1e-7,
		ShoulderPinY:      unsetPinSentinel,
		CuffLineY0:        740.0,
		CuffLineSlope:     0.45,
		CuffPinMargin:     6.0,
		FollowElbowTrans:  true,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.RuffleScale <= 0 {
		c.RuffleScale = d.RuffleScale
	}
	if c.CuffScale <= 0 {
		c.CuffScale = d.CuffScale
	}
	if c.InwardCompress < 0 {
		c.InwardCompress = d.InwardCompress
	}
	if c.OutwardCompress < 0 {
		c.OutwardCompress = d.OutwardCompress
	}
	if c.PuffSwell < 0 {
		c.PuffSwell = d.PuffSwell
	}
	if c.MaxCurvatureGuard <= 0 {
		c.MaxCurvatureGuard = d.MaxCurvatureGuard
	}
	if c.PivotShiftInPx == 0 {
		c.PivotShiftInPx = d.PivotShiftInPx
	}
	if c.PivotShiftDownPx == 0 {
		c.PivotShiftDownPx = d.PivotShiftDownPx
	}
	if c.BendSpanPx <= 0 {
		c.BendSpanPx = d.BendSpanPx
		c.BendStartOffsetPx = d.BendStartOffsetPx
	}
	if c.UpperPriorWeight <= 0 {
		c.UpperPriorWeight = d.UpperPriorWeight
	}
	if c.BodyPriorWeight <= 0 {
		c.BodyPriorWeight = d.BodyPriorWeight
	}
	if c.PinWeight <= 0 {
		c.PinWeight = d.PinWeight
	}
	if c.SMin <= 0 {
		c.SMin = d.SMin
	}
	if c.SMax <= 0 {
		c.SMax = d.SMax
	}
	if c.MinAreaRatio <= 0 {
		c.MinAreaRatio = d.MinAreaRatio
	}
	if c.MinSigmaGuard <= 0 {
		c.MinSigmaGuard = d.MinSigmaGuard
	}
	if c.MaxWeightMult <= 0 {
		c.MaxWeightMult = d.MaxWeightMult
	}
	if c.Iters <= 0 {
		c.Iters = d.Iters
	}
	if c.CGMaxIters <= 0 {
		c.CGMaxIters = d.CGMaxIters
	}
	if c.CGTol <= 0 {
		c.CGTol = d.CGTol
	}
	if c.ShoulderPinY == 0 {
		c.ShoulderPinY = d.ShoulderPinY
	}
	if c.CuffLineY0 == 0 {
		c.CuffLineY0 = d.CuffLineY0
		c.CuffLineSlope = d.CuffLineSlope
		c.CuffPinMargin = d.CuffPinMargin
	}
	return c
}

// Mesh holds a 2D triangle mesh in ArmRoot local space.
type Mesh struct {
	Verts   []float64 `json:"verts"`
	Indices []int     `json:"indices"`
}

// ArmPose specifies the target Elbow and Wrist positions in ArmRoot local space.
type ArmPose struct {
	ElbowPos      [2]float64 `json:"elbow_pos"`
	WristPos      [2]float64 `json:"wrist_pos"`
	Progress      float64    `json:"progress"`
	ArmRootRotRad float64    `json:"arm_root_rot_rad"`
	ArmRootScale  float64    `json:"arm_root_scale"`
}

// EnergyBreakdown reports the decomposed negative log-posterior MAP objective.
type EnergyBreakdown struct {
	ARAPLikelihood            float64 `json:"arap_likelihood"`
	UpperArmPrior             float64 `json:"upper_arm_prior"`
	HingePrior                float64 `json:"hinge_prior"`
	PinLikelihood             float64 `json:"pin_likelihood"`
	TotalNegativeLogPosterior float64 `json:"total_negative_log_posterior"`
}

// CurvatureMetrics quantifies bend geometry, puff fullness, and width preservation.
type CurvatureMetrics struct {
	BendAngleRad         float64 `json:"bend_angle_rad"`
	BendAngleDeg         float64 `json:"bend_angle_deg"`
	BendSign             float64 `json:"bend_sign"`
	ForeshortenRatio     float64 `json:"foreshorten_ratio"`
	ElbowBellyDroopRatio float64 `json:"elbow_belly_droop_ratio"`
	OuterArcSmoothness   float64 `json:"outer_arc_smoothness"`
	MinWidthRatio        float64 `json:"min_width_ratio"`
	MeanWidthRatio       float64 `json:"mean_width_ratio"`
}

// SolveFrameResult contains solved positions, deltas, diagnostics, and barrier checks.
type SolveFrameResult struct {
	Points                [][2]float64     `json:"-"`
	Deltas                [][2]float64     `json:"deltas,omitempty"`
	MinAreaRatio          float64          `json:"min_area_ratio"`
	MinSubstepAreaRatio   float64          `json:"min_substep_area_ratio"`
	ZeroInversionVerified bool             `json:"zero_inversion_verified"`
	Energy                EnergyBreakdown  `json:"energy"`
	Curvature             CurvatureMetrics `json:"curvature"`
}

// SolveSequenceResult summarizes a multi-keyframe animation solve.
type SolveSequenceResult struct {
	Frames                []SolveFrameResult `json:"frames"`
	MinAreaRatio          float64            `json:"min_area_ratio"`
	MinSubstepAreaRatio   float64            `json:"min_substep_area_ratio"`
	ZeroInversionVerified bool               `json:"zero_inversion_verified"`
}

// SymmetryReport compares curvature consistency between two solved sleeves.
type SymmetryReport struct {
	DroopDiffRatio       float64 `json:"droop_diff_ratio"`
	ForeshortenDiffRatio float64 `json:"foreshorten_diff_ratio"`
	WidthDiffRatio       float64 `json:"width_diff_ratio"`
	SymmetryScore        float64 `json:"symmetry_score"`
}

// CompareSymmetry compares two frame results (e.g. left vs right sleeve or inward vs outward).
func CompareSymmetry(a, b SolveFrameResult) SymmetryReport {
	dd := math.Abs(a.Curvature.ElbowBellyDroopRatio - b.Curvature.ElbowBellyDroopRatio)
	fd := math.Abs(a.Curvature.ForeshortenRatio - b.Curvature.ForeshortenRatio)
	wd := math.Abs(a.Curvature.MeanWidthRatio - b.Curvature.MeanWidthRatio)
	score := math.Max(0.0, math.Min(1.0, 1.0-(dd*0.40+fd*0.20+wd*0.40)))
	return SymmetryReport{
		DroopDiffRatio:       dd,
		ForeshortenDiffRatio: fd,
		WidthDiffRatio:       wd,
		SymmetryScore:        score,
	}
}

// Solver precomputes topology, smooth rest centerline coordinates, and pin masks.
type Solver struct {
	cfg            Config
	nV             int
	rest           [][2]float64
	tris           [][3]int
	shCenter       [2]float64
	restElbow      [2]float64
	cuffRestCenter [2]float64
	lUpRest        float64
	lRest          float64
	lTotRest       float64
	uUpRest        [2]float64
	nUpRest        [2]float64
	uRest          [2]float64
	nRest          [2]float64
	sV             []float64 // longitudinal coord relative to restElbow along uRest
	tV             []float64 // signed perpendicular offset from smooth rest centerline
	uV             []float64 // normalized arc-length parameter in [0, 1] along rest centerline
	halfWPos       []float64 // local max +tV envelope at uV (for Jacobian-safe shift)
	halfWNeg       []float64 // local max -tV envelope at uV (for Jacobian-safe shift)
	pinSh          []bool
	pinCf          []bool
	body           []bool
	wHBase         []float64
	rowPtr         []int
	colIdx         []int
	triSlot        [][3][3]int
	diagSlot       []int
}

// NewSolver validates the mesh and prepares a reusable Constant-Width Bishop-Frame MAP solver.
func NewSolver(mesh Mesh, restElbow [2]float64, cuffRestCenter *[2]float64, cfg Config) (*Solver, error) {
	cfg = cfg.withDefaults()
	if len(mesh.Verts) < 6 || len(mesh.Verts)%2 != 0 {
		return nil, errors.New("sleevesolve: mesh verts must contain at least 3 XY pairs")
	}
	if len(mesh.Indices) < 3 || len(mesh.Indices)%3 != 0 {
		return nil, errors.New("sleevesolve: mesh indices must be non-empty triangle triples")
	}
	nV := len(mesh.Verts) / 2
	rest := make([][2]float64, nV)
	yMin, yMax := math.Inf(1), math.Inf(-1)
	for i := 0; i < nV; i++ {
		x, y := mesh.Verts[2*i], mesh.Verts[2*i+1]
		rest[i] = [2]float64{x, y}
		if y < yMin {
			yMin = y
		}
		if y > yMax {
			yMax = y
		}
	}
	tris := make([][3]int, len(mesh.Indices)/3)
	for ti := 0; ti < len(tris); ti++ {
		a, b, c := mesh.Indices[3*ti], mesh.Indices[3*ti+1], mesh.Indices[3*ti+2]
		if a < 0 || a >= nV || b < 0 || b >= nV || c < 0 || c >= nV {
			return nil, fmt.Errorf("sleevesolve: triangle %d vertex index out of bounds", ti)
		}
		tris[ti] = [3]int{a, b, c}
	}

	// Determine cuff rest center (explicit or bottom-12% centroid).
	var cuffC [2]float64
	if cuffRestCenter != nil {
		cuffC = *cuffRestCenter
	} else {
		yCut := yMax - 0.12*math.Max(1.0, yMax-yMin)
		cnt := 0
		for i := 0; i < nV; i++ {
			if rest[i][1] >= yCut {
				cuffC[0] += rest[i][0]
				cuffC[1] += rest[i][1]
				cnt++
			}
		}
		if cnt > 0 {
			cuffC[0] /= float64(cnt)
			cuffC[1] /= float64(cnt)
		}
	}

	dRest := [2]float64{cuffC[0] - restElbow[0], cuffC[1] - restElbow[1]}
	lRest := math.Hypot(dRest[0], dRest[1])
	if lRest < 1e-4 {
		return nil, errors.New("sleevesolve: degenerate sleeve axis (restElbow == cuffRestCenter)")
	}
	uRest := [2]float64{dRest[0] / lRest, dRest[1] / lRest}
	nRest := [2]float64{-uRest[1], uRest[0]}

	sV := make([]float64, nV)
	sMin, sMax := math.Inf(1), math.Inf(-1)
	for i := 0; i < nV; i++ {
		rx := rest[i][0] - restElbow[0]
		ry := rest[i][1] - restElbow[1]
		s := rx*uRest[0] + ry*uRest[1]
		sV[i] = s
		if s < sMin {
			sMin = s
		}
		if s > sMax {
			sMax = s
		}
	}

	pinSh := make([]bool, nV)
	pinCf := make([]bool, nV)
	useShenBounds := (yMax >= 500.0 && yMax <= 1200.0) || cfg.ShoulderPinY > unsetPinSentinel+1
	shCount, cfCount := 0, 0
	if useShenBounds {
		yPinTop := cfg.ShoulderPinY
		if yPinTop <= unsetPinSentinel+1 {
			if yMin > 100.0 {
				yPinTop = yMin + 110.0
			} else {
				yPinTop = math.Max(115.0, yMin+65.0)
			}
		}
		signX := 1.0
		if cuffC[0] > 0 {
			signX = -1.0
		}
		for i := 0; i < nV; i++ {
			if rest[i][1] <= yPinTop {
				pinSh[i] = true
				shCount++
			}
			yCuffLine := cfg.CuffLineY0 + cfg.CuffLineSlope*(signX*rest[i][0])
			if rest[i][1] >= yCuffLine-cfg.CuffPinMargin {
				pinCf[i] = true
				cfCount++
			}
		}
	}
	if shCount == 0 || cfCount == 0 {
		sSpan := math.Max(1.0, sMax-sMin)
		shCut := sMin + 0.12*sSpan
		cfCut := sMax - 0.12*sSpan
		shCount, cfCount = 0, 0
		for i := 0; i < nV; i++ {
			pinSh[i] = sV[i] <= shCut
			pinCf[i] = sV[i] >= cfCut && !pinSh[i]
			if pinSh[i] {
				shCount++
			}
			if pinCf[i] {
				cfCount++
			}
		}
	}
	if shCount == 0 || cfCount == 0 {
		return nil, errors.New("sleevesolve: failed to detect non-empty shoulder and cuff pin regions")
	}

	// Shoulder seam centroid defines start of smooth rest sleeve centerline.
	var shCenter [2]float64
	for i := 0; i < nV; i++ {
		if pinSh[i] {
			shCenter[0] += rest[i][0]
			shCenter[1] += rest[i][1]
		}
	}
	shCenter[0] /= float64(shCount)
	shCenter[1] /= float64(shCount)

	dUp := [2]float64{restElbow[0] - shCenter[0], restElbow[1] - shCenter[1]}
	lUpRest := math.Hypot(dUp[0], dUp[1])
	uUpRest := uRest
	if lUpRest > 1e-4 {
		uUpRest = [2]float64{dUp[0] / lUpRest, dUp[1] / lUpRest}
	} else {
		lUpRest = math.Max(1.0, -sMin)
		shCenter = [2]float64{restElbow[0] - lUpRest*uRest[0], restElbow[1] - lUpRest*uRest[1]}
	}
	nUpRest := [2]float64{-uUpRest[1], uUpRest[0]}
	lTotRest := math.Max(1.0, lUpRest+lRest)

	// Smooth rest arc-length uV in [0, 1] and signed lateral offset tV across 2-segment centerline.
	uV := make([]float64, nV)
	tV := make([]float64, nV)
	for i := 0; i < nV; i++ {
		px, py := rest[i][0], rest[i][1]
		sUp := (px-shCenter[0])*uUpRest[0] + (py-shCenter[1])*uUpRest[1]
		tUp := (px-shCenter[0])*nUpRest[0] + (py-shCenter[1])*nUpRest[1]
		sFa := sV[i]
		tFa := (px-restElbow[0])*nRest[0] + (py-restElbow[1])*nRest[1]
		alphaEl := smoothstep((sFa + 60.0) / 120.0)
		u0 := clampF(sUp/lTotRest, 0.0, 1.0)
		u1 := clampF((lUpRest+sFa)/lTotRest, 0.0, 1.0)
		uV[i] = u0 + (u1-u0)*alphaEl
		tV[i] = tUp + (tFa-tUp)*alphaEl
	}

	// Precompute smooth cross-section half-width envelopes for Jacobian-safe outward shift.
	const nBins = 24
	binPos := make([]float64, nBins)
	binNeg := make([]float64, nBins)
	for i := 0; i < nV; i++ {
		bi := int(clampF(uV[i], 0.0, 0.9999) * nBins)
		if tV[i] > binPos[bi] {
			binPos[bi] = tV[i]
		}
		if -tV[i] > binNeg[bi] {
			binNeg[bi] = -tV[i]
		}
	}
	halfWPos := make([]float64, nV)
	halfWNeg := make([]float64, nV)
	for i := 0; i < nV; i++ {
		bi := int(clampF(uV[i], 0.0, 0.9999) * nBins)
		lo := bi - 1
		if lo < 0 {
			lo = 0
		}
		hi := bi + 1
		if hi >= nBins {
			hi = nBins - 1
		}
		var mp, mn float64
		for b := lo; b <= hi; b++ {
			if binPos[b] > mp {
				mp = binPos[b]
			}
			if binNeg[b] > mn {
				mn = binNeg[b]
			}
		}
		halfWPos[i] = mp
		halfWNeg[i] = mn
	}

	body := make([]bool, nV)
	wHBase := make([]float64, nV)
	for i := 0; i < nV; i++ {
		if pinSh[i] || pinCf[i] {
			wHBase[i] = cfg.PinWeight
		} else {
			body[i] = true
			wUp := cfg.UpperPriorWeight * (1.0 - smoothstep((sV[i]+25.0)/100.0))
			if wUp < cfg.BodyPriorWeight {
				wUp = cfg.BodyPriorWeight
			}
			wHBase[i] = wUp
		}
	}

	// Build CSR sparsity pattern once across mesh triangles + diagonal.
	adj := make([]map[int]struct{}, nV)
	for i := 0; i < nV; i++ {
		adj[i] = map[int]struct{}{i: {}}
	}
	for _, t := range tris {
		for a := 0; a < 3; a++ {
			for b := 0; b < 3; b++ {
				adj[t[a]][t[b]] = struct{}{}
			}
		}
	}
	rowPtr := make([]int, nV+1)
	totalNNZ := 0
	for i := 0; i < nV; i++ {
		rowPtr[i] = totalNNZ
		totalNNZ += len(adj[i])
	}
	rowPtr[nV] = totalNNZ
	colIdx := make([]int, totalNNZ)
	diagSlot := make([]int, nV)
	slotLookup := make([]map[int]int, nV)
	for i := 0; i < nV; i++ {
		cols := make([]int, 0, len(adj[i]))
		for c := range adj[i] {
			cols = append(cols, c)
		}
		sort.Ints(cols)
		slotLookup[i] = make(map[int]int, len(cols))
		for off, c := range cols {
			pos := rowPtr[i] + off
			colIdx[pos] = c
			slotLookup[i][c] = pos
			if c == i {
				diagSlot[i] = pos
			}
		}
	}
	triSlot := make([][3][3]int, len(tris))
	for ti, t := range tris {
		for a := 0; a < 3; a++ {
			for b := 0; b < 3; b++ {
				triSlot[ti][a][b] = slotLookup[t[a]][t[b]]
			}
		}
	}

	return &Solver{
		cfg:            cfg,
		nV:             nV,
		rest:           rest,
		tris:           tris,
		shCenter:       shCenter,
		restElbow:      restElbow,
		cuffRestCenter: cuffC,
		lUpRest:        lUpRest,
		lRest:          lRest,
		lTotRest:       lTotRest,
		uUpRest:        uUpRest,
		nUpRest:        nUpRest,
		uRest:          uRest,
		nRest:          nRest,
		sV:             sV,
		tV:             tV,
		uV:             uV,
		halfWPos:       halfWPos,
		halfWNeg:       halfWNeg,
		pinSh:          pinSh,
		pinCf:          pinCf,
		body:           body,
		wHBase:         wHBase,
		rowPtr:         rowPtr,
		colIdx:         colIdx,
		triSlot:        triSlot,
		diagSlot:       diagSlot,
	}, nil
}

// ComputeRigidCuffDeltas computes the exact matching rigid cuff transform for
// companion parts like cuff-reverse-left/right so the cuff mouth stays locked pixel-for-pixel.
func ComputeRigidCuffDeltas(verts []float64, restElbow, cuffRestCenter [2]float64, pose ArmPose, cfg Config) [][2]float64 {
	cfg = cfg.withDefaults()
	nV := len(verts) / 2
	dRest := [2]float64{cuffRestCenter[0] - restElbow[0], cuffRestCenter[1] - restElbow[1]}
	lRest := math.Hypot(dRest[0], dRest[1])
	restElAng := math.Atan2(dRest[1], dRest[0])
	fa := [2]float64{pose.WristPos[0] - pose.ElbowPos[0], pose.WristPos[1] - pose.ElbowPos[1]}
	lt := math.Hypot(fa[0], fa[1])
	if lt < 1e-5 {
		lt = 1e-5
	}
	fau := [2]float64{fa[0] / lt, fa[1] / lt}
	rEl := wrapPi(math.Atan2(fa[1], fa[0]) - restElAng)
	st := poseProgress(pose, rEl)
	lCuff := math.Max(0.32*lRest, lt-cfg.SlideBackPx*st)
	if lCuff > 1.05*lRest {
		lCuff = 1.05 * lRest
	}
	cuffDstC := [2]float64{pose.ElbowPos[0] + lCuff*fau[0], pose.ElbowPos[1] + lCuff*fau[1]}
	cSc := 1.0 - (1.0-cfg.CuffScale)*st
	rSc := 1.0 - (1.0-cfg.RuffleScale)*st
	ce, se := math.Cos(rEl), math.Sin(rEl)

	out := make([][2]float64, nV)
	for i := 0; i < nV; i++ {
		rx, ry := verts[2*i]-cuffRestCenter[0], verts[2*i+1]-cuffRestCenter[1]
		px := cuffDstC[0] + cSc*(ce*rx-se*ry)
		py := cuffDstC[1] + cSc*(se*rx+ce*ry)
		extra := (px-cuffDstC[0])*fau[0] + (py-cuffDstC[1])*fau[1]
		if extra > 0 {
			px -= (1.0 - rSc) * extra * fau[0]
			py -= (1.0 - rSc) * extra * fau[1]
		}
		out[i] = [2]float64{round3(px - verts[2*i]), round3(py - verts[2*i+1])}
	}
	return out
}

// SolveSequence solves a sequence of arm poses sequentially, warm-starting each
// frame from the previous solution and checking 11 linear interpolation substeps.
func (s *Solver) SolveSequence(poses []ArmPose) (*SolveSequenceResult, error) {
	if len(poses) == 0 {
		return nil, errors.New("sleevesolve: poses must be non-empty")
	}
	frames := make([]SolveFrameResult, len(poses))
	prev := make([][2]float64, s.nV)
	copy(prev, s.rest)

	minArea := math.Inf(1)
	minSub := math.Inf(1)
	allOK := true

	for i, pose := range poses {
		res := s.solveOne(pose, prev, i == 0)
		frames[i] = res
		prev = res.Points
		if res.MinAreaRatio < minArea {
			minArea = res.MinAreaRatio
		}
		if res.MinSubstepAreaRatio < minSub {
			minSub = res.MinSubstepAreaRatio
		}
		if !res.ZeroInversionVerified {
			allOK = false
		}
	}
	return &SolveSequenceResult{
		Frames:                frames,
		MinAreaRatio:          minArea,
		MinSubstepAreaRatio:   minSub,
		ZeroInversionVerified: allOK,
	}, nil
}

// SolveFrame solves a single arm pose starting from the rest mesh.
func (s *Solver) SolveFrame(pose ArmPose) SolveFrameResult {
	return s.solveOne(pose, s.rest, false)
}

func (s *Solver) solveOne(pose ArmPose, initPts [][2]float64, forceRest bool) SolveFrameResult {
	if forceRest {
		pts := make([][2]float64, s.nV)
		copy(pts, s.rest)
		deltas := make([][2]float64, s.nV)
		return SolveFrameResult{
			Points:                pts,
			Deltas:                deltas,
			MinAreaRatio:          1.0,
			MinSubstepAreaRatio:   1.0,
			ZeroInversionVerified: true,
			Curvature: CurvatureMetrics{
				ForeshortenRatio:   1.0,
				OuterArcSmoothness: 1.0,
				MinWidthRatio:      1.0,
				MeanWidthRatio:     1.0,
			},
		}
	}

	cuffPts, cuffDstC, rEl, lCuff, st := s.cuffTarget(pose)
	if math.Abs(rEl) < 1e-6 && st < 1e-6 && math.Hypot(pose.ElbowPos[0]-s.restElbow[0], pose.ElbowPos[1]-s.restElbow[1]) < 1e-4 {
		pts := make([][2]float64, s.nV)
		copy(pts, s.rest)
		deltas := make([][2]float64, s.nV)
		return SolveFrameResult{
			Points:                pts,
			Deltas:                deltas,
			MinAreaRatio:          1.0,
			MinSubstepAreaRatio:   1.0,
			ZeroInversionVerified: true,
			Curvature: CurvatureMetrics{
				ForeshortenRatio:   1.0,
				OuterArcSmoothness: 1.0,
				MinWidthRatio:      1.0,
				MeanWidthRatio:     1.0,
			},
		}
	}

	bendSign := 1.0
	if rEl < 0 {
		bendSign = -1.0
	}

	guidePts, restFS := s.buildGuideAndMetric(pose, cuffPts, cuffDstC, rEl, lCuff, st, bendSign)
	vt, raFS, awFS, gFS, gtgFS, slotIdx := s.buildARAPOps(restFS)
	nt := len(vt)
	raTrue := make([]float64, nt)
	for ti, t := range vt {
		raTrue[ti] = triArea(s.rest[t[0]], s.rest[t[1]], s.rest[t[2]])
	}

	fPrev := make([][2][2]float64, nt)
	prevOK := make([]bool, nt)
	for ti, t := range vt {
		fPrev[ti] = triGrad(initPts[t[0]], initPts[t[1]], initPts[t[2]], gFS[ti])
		prevOK[ti] = (triArea(initPts[t[0]], initPts[t[1]], initPts[t[2]]) / raFS[ti]) >= 0.08
	}

	P := make([][2]float64, s.nV)
	copy(P, initPts)
	for i := 0; i < s.nV; i++ {
		if s.wHBase[i] >= 1000.0 {
			P[i] = guidePts[i]
		}
	}

	wMult := make([]float64, nt)
	for ti := range wMult {
		wMult[ti] = 1.0
	}
	subAlphas := [5]float64{0.15, 0.33, 0.50, 0.67, 0.85}

	kVal := make([]float64, len(s.colIdx))
	rhsX := make([]float64, s.nV)
	rhsY := make([]float64, s.nV)
	px := make([]float64, s.nV)
	py := make([]float64, s.nV)
	wH := make([]float64, s.nV)
	bad := make([]bool, nt)
	subBad := make([]bool, nt)
	M := make([][2][2]float64, nt)

	for it := 0; it < s.cfg.Iters; it++ {
		anyBad := false
		subWorst := 999.0

		for ti, t := range vt {
			F := triGrad(P[t[0]], P[t[1]], P[t[2]], gFS[ti])
			U, S0, S1, Vt := svd2x2(F)
			if det2(matMul2(U, Vt)) < 0 {
				U[0][1] = -U[0][1]
				U[1][1] = -U[1][1]
				S1 = -S1
			}
			curA := triArea(P[t[0]], P[t[1]], P[t[2]])
			curR := curA / raFS[ti]
			curRTrue := 1.0
			hasTrue := math.Abs(raTrue[ti]) > 1e-4
			if hasTrue {
				curRTrue = curA / raTrue[ti]
			}
			sb := false
			for _, alpha := range subAlphas {
				p0 := lerp2(initPts[t[0]], P[t[0]], alpha)
				p1 := lerp2(initPts[t[1]], P[t[1]], alpha)
				p2 := lerp2(initPts[t[2]], P[t[2]], alpha)
				subA := triArea(p0, p1, p2)
				sr := subA / raFS[ti]
				if sr < subWorst {
					subWorst = sr
				}
				if sr < s.cfg.MinAreaRatio {
					sb = true
				}
				if hasTrue {
					srTrue := subA / raTrue[ti]
					if srTrue < subWorst {
						subWorst = srTrue
					}
					if srTrue < 0.12 {
						sb = true
					}
				}
			}
			subBad[ti] = sb
			isBad := S1 < s.cfg.MinSigmaGuard || curR < s.cfg.MinAreaRatio || (hasTrue && curRTrue < 0.12) || sb
			bad[ti] = isBad
			if isBad {
				anyBad = true
				if it >= 2 {
					wMult[ti] *= 2.8
					if wMult[ti] > s.cfg.MaxWeightMult {
						wMult[ti] = s.cfg.MaxWeightMult
					}
				}
			}
			c0 := clampF(S0, s.cfg.SMin, s.cfg.SMax)
			c1 := clampF(S1, s.cfg.SMin, s.cfg.SMax)
			if isBad && c1 < 0.52 {
				c1 = 0.52
			}
			Mt := [2][2]float64{
				{U[0][0]*c0*Vt[0][0] + U[0][1]*c1*Vt[1][0], U[0][0]*c0*Vt[0][1] + U[0][1]*c1*Vt[1][1]},
				{U[1][0]*c0*Vt[0][0] + U[1][1]*c1*Vt[1][0], U[1][0]*c0*Vt[0][1] + U[1][1]*c1*Vt[1][1]},
			}
			if sb && prevOK[ti] {
				Mt[0][0] = 0.5*Mt[0][0] + 0.5*fPrev[ti][0][0]
				Mt[0][1] = 0.5*Mt[0][1] + 0.5*fPrev[ti][0][1]
				Mt[1][0] = 0.5*Mt[1][0] + 0.5*fPrev[ti][1][0]
				Mt[1][1] = 0.5*Mt[1][1] + 0.5*fPrev[ti][1][1]
			}
			M[ti] = Mt
		}

		if it >= 18 && !anyBad && subWorst >= s.cfg.MinAreaRatio {
			break
		}

		copy(wH, s.wHBase)
		if anyBad {
			for ti, t := range vt {
				if bad[ti] {
					for a := 0; a < 3; a++ {
						if s.body[t[a]] {
							wH[t[a]] = 0.0
						}
					}
				}
			}
		}

		for i := range kVal {
			kVal[i] = 0
		}
		for i := 0; i < s.nV; i++ {
			rhsX[i] = wH[i] * guidePts[i][0]
			rhsY[i] = wH[i] * guidePts[i][1]
			px[i] = P[i][0]
			py[i] = P[i][1]
		}
		for ti, t := range vt {
			ew := awFS[ti] * wMult[ti]
			sl := s.triSlot[slotIdx[ti]]
			for a := 0; a < 3; a++ {
				for b := 0; b < 3; b++ {
					kVal[sl[a][b]] += ew * gtgFS[ti][a][b]
				}
				g0, g1 := gFS[ti][a][0], gFS[ti][a][1]
				rhsX[t[a]] += ew * (g0*M[ti][0][0] + g1*M[ti][0][1])
				rhsY[t[a]] += ew * (g0*M[ti][1][0] + g1*M[ti][1][1])
			}
		}
		for i := 0; i < s.nV; i++ {
			kVal[s.diagSlot[i]] += wH[i]
		}

		cgIters := s.cfg.CGMaxIters
		if anyBad && cgIters < 800 {
			cgIters = 800
		}
		solvePCG(s.rowPtr, s.colIdx, s.diagSlot, kVal, rhsX, px, cgIters, s.cfg.CGTol)
		solvePCG(s.rowPtr, s.colIdx, s.diagSlot, kVal, rhsY, py, cgIters, s.cfg.CGTol)
		for i := 0; i < s.nV; i++ {
			P[i][0] = px[i]
			P[i][1] = py[i]
		}
	}

	// Verify exact areas against the TRUE rest mesh (matching rig-audit).
	minArea := math.Inf(1)
	minSub := math.Inf(1)
	for _, t := range s.tris {
		ra := triArea(s.rest[t[0]], s.rest[t[1]], s.rest[t[2]])
		if math.Abs(ra) <= 1e-4 {
			continue
		}
		r := triArea(P[t[0]], P[t[1]], P[t[2]]) / ra
		if r < minArea {
			minArea = r
		}
		for k := 0; k <= 10; k++ {
			alpha := float64(k) / 10.0
			p0 := lerp2(initPts[t[0]], P[t[0]], alpha)
			p1 := lerp2(initPts[t[1]], P[t[1]], alpha)
			p2 := lerp2(initPts[t[2]], P[t[2]], alpha)
			sr := triArea(p0, p1, p2) / ra
			if sr < minSub {
				minSub = sr
			}
		}
	}
	if math.IsInf(minArea, 1) {
		minArea = 1.0
	}
	if math.IsInf(minSub, 1) {
		minSub = 1.0
	}

	energy := s.computeEnergy(P, guidePts, vt, awFS, gFS, M, wH)
	curv := s.computeCurvature(P, pose, rEl, lCuff, bendSign)

	deltas := make([][2]float64, s.nV)
	for i := 0; i < s.nV; i++ {
		deltas[i] = [2]float64{round3(P[i][0] - s.rest[i][0]), round3(P[i][1] - s.rest[i][1])}
	}

	return SolveFrameResult{
		Points:                P,
		Deltas:                deltas,
		MinAreaRatio:          minArea,
		MinSubstepAreaRatio:   minSub,
		ZeroInversionVerified: minArea > 0.0 && minSub > 0.0,
		Energy:                energy,
		Curvature:             curv,
	}
}

func (s *Solver) cuffTarget(pose ArmPose) ([][2]float64, [2]float64, float64, float64, float64) {
	restElAng := math.Atan2(s.uRest[1], s.uRest[0])
	fa := [2]float64{pose.WristPos[0] - pose.ElbowPos[0], pose.WristPos[1] - pose.ElbowPos[1]}
	lt := math.Hypot(fa[0], fa[1])
	if lt < 1e-5 {
		lt = 1e-5
	}
	fau := [2]float64{fa[0] / lt, fa[1] / lt}
	rEl := wrapPi(math.Atan2(fa[1], fa[0]) - restElAng)
	st := poseProgress(pose, rEl)
	lCuff := math.Max(0.32*s.lRest, lt-s.cfg.SlideBackPx*st)
	if lCuff > 1.05*s.lRest {
		lCuff = 1.05 * s.lRest
	}
	cuffDstC := [2]float64{pose.ElbowPos[0] + lCuff*fau[0], pose.ElbowPos[1] + lCuff*fau[1]}
	cSc := 1.0 - (1.0-s.cfg.CuffScale)*st
	rSc := 1.0 - (1.0-s.cfg.RuffleScale)*st
	ce, se := math.Cos(rEl), math.Sin(rEl)

	cuffPts := make([][2]float64, s.nV)
	for i := 0; i < s.nV; i++ {
		rx := s.rest[i][0] - s.cuffRestCenter[0]
		ry := s.rest[i][1] - s.cuffRestCenter[1]
		px := cuffDstC[0] + cSc*(ce*rx-se*ry)
		py := cuffDstC[1] + cSc*(se*rx+ce*ry)
		extra := (px-cuffDstC[0])*fau[0] + (py-cuffDstC[1])*fau[1]
		if extra > 0 {
			px -= (1.0 - rSc) * extra * fau[0]
			py -= (1.0 - rSc) * extra * fau[1]
		}
		cuffPts[i] = [2]float64{px, py}
	}
	return cuffPts, cuffDstC, rEl, lCuff, st
}

// buildGuideAndMetric constructs the smooth C2 cubic-Bezier Bishop-frame elastica
// guide curve and the full-width longitudinal-foreshortened ARAP rest metric.
func (s *Solver) buildGuideAndMetric(pose ArmPose, cuffPts [][2]float64, cuffDstC [2]float64, rEl, lCuff, st, bendSign float64) ([][2]float64, [][2]float64) {
	// ArmRoot world-space width compensation so scaled poses (e.g. 0.74x right mic)
	// preserve the same plump world-space puff width as 1.00x poses.
	armSc := pose.ArmRootScale
	if armSc <= 0 {
		armSc = 1.0
	}
	armSc = clampF(armSc, 0.65, 1.20)
	scaleComp := 1.0
	if s.cfg.WorldWidthComp && armSc < 1.0 {
		scaleComp = clampF(1.0/armSc, 1.0, 1.38)
	}

	// Build C2 cubic-Bezier centerline P0 -> P1 -> P2 -> P3.
	p0 := s.shCenter
	p3 := cuffDstC
	dUpCur := [2]float64{pose.ElbowPos[0] - s.shCenter[0], pose.ElbowPos[1] - s.shCenter[1]}
	lUpCur := math.Hypot(dUpCur[0], dUpCur[1])
	t0 := s.uUpRest
	if lUpCur > 1e-4 {
		t0 = [2]float64{dUpCur[0] / lUpCur, dUpCur[1] / lUpCur}
	} else {
		lUpCur = s.lUpRest
	}
	fa := [2]float64{cuffDstC[0] - pose.ElbowPos[0], cuffDstC[1] - pose.ElbowPos[1]}
	lFaCur := math.Max(1e-4, math.Hypot(fa[0], fa[1]))
	t3 := [2]float64{fa[0] / lFaCur, fa[1] / lFaCur}

	// Outward elbow bend bisector (points away from the inner crook).
	bx, by := t0[0]-t3[0], t0[1]-t3[1]
	bLen := math.Hypot(bx, by)
	var nBisOut [2]float64
	if bLen > 1e-3 {
		nBisOut = [2]float64{bx / bLen, by / bLen}
	} else {
		nBisOut = [2]float64{-bendSign * s.nRest[0], -bendSign * s.nRest[1]}
	}

	// Also track max uV of shoulder pin region so we ramp smoothly away from pinSh.
	uShMax := 0.0
	for i := 0; i < s.nV; i++ {
		if s.pinSh[i] && s.uV[i] > uShMax {
			uShMax = s.uV[i]
		}
	}

	tight := smoothstep((math.Abs(rEl) - 1.5) / 1.0)
	hairpin := smoothstep((math.Abs(rEl) - 2.10) / 0.40)
	ext1 := 0.62 + 0.12*tight + 0.08*hairpin
	ext2 := 0.62 + 0.12*tight - 0.34*hairpin
	outB1 := 0.18 + 0.08*tight - 0.14*hairpin
	outB2 := 0.18 + 0.08*tight + 0.12*hairpin
	p1 := [2]float64{
		p0[0] + ext1*lUpCur*t0[0] + outB1*lUpCur*st*nBisOut[0],
		p0[1] + ext1*lUpCur*t0[1] + outB1*lUpCur*st*nBisOut[1],
	}
	p2 := [2]float64{
		p3[0] - ext2*lFaCur*t3[0] + outB2*lFaCur*st*nBisOut[0],
		p3[1] - ext2*lFaCur*t3[1] + outB2*lFaCur*st*nBisOut[1],
	}

	// Longitudinal foreshortening factors for both upper arm and forearm.
	scUp := clampF(lUpCur/math.Max(1.0, s.lUpRest), 0.55, 1.05)
	scFa := clampF(lCuff/math.Max(1.0, s.lRest), 0.45, 1.05)
	uEl := s.lUpRest / s.lTotRest

	// Local gravity vector (world +Y rotated by -ArmRootRotRad).
	downLoc := [2]float64{math.Sin(pose.ArmRootRotRad), math.Cos(pose.ArmRootRotRad)}

	guide := make([][2]float64, s.nV)
	restFS := make([][2]float64, s.nV)
	for i := 0; i < s.nV; i++ {
		if s.pinSh[i] {
			guide[i] = s.rest[i]
			restFS[i] = s.rest[i]
			continue
		}
		u := clampF(s.uV[i], 0.0, 1.0)
		sinU := math.Sin(math.Pi * u)
		wRamp := smoothstep((u - uShMax) / 0.18)
		wComp := 1.0 + (scaleComp-1.0)*sinU*st*wRamp
		tIn := bendSign * s.tV[i]

		// Full-width outer cross-section scaling (preserves plump outer silhouette!)
		// while keeping inner half un-expanded so tight >=100deg bends never fold back over upper sleeve.
		var tScaleGuide, tScaleMetric float64
		if tIn > 0 {
			wIn := 1.0 + (scaleComp-1.0)*0.20*sinU*st*wRamp
			tScaleGuide = wIn * (1.0 - s.cfg.InwardCompress*st*sinU*wRamp)
			tScaleMetric = wIn * (1.0 - s.cfg.InwardCompress*st*sinU*wRamp)
		} else {
			tScaleGuide = wComp * (1.0 + (s.cfg.PuffSwell+0.34*hairpin)*st*sinU*wRamp)
			tScaleMetric = wComp * (1.0 + (0.5*s.cfg.PuffSwell+0.22*hairpin)*st*sinU*wRamp)
		}
		tDes := s.tV[i] * tScaleGuide

		// Build full-width longitudinal-foreshortened rest metric around elbow axis.
		var sFS float64
		if u <= uEl {
			sFS = s.sV[i] * (scUp + (1.0-scUp)*(1.0-st))
		} else {
			sFS = s.sV[i] * (scFa + (1.0-scFa)*(1.0-st))
		}
		restFS[i] = [2]float64{
			s.restElbow[0] + sFS*s.uRest[0] + (s.tV[i]*tScaleMetric)*s.nRest[0],
			s.restElbow[1] + sFS*s.uRest[1] + (s.tV[i]*tScaleMetric)*s.nRest[1],
		}

		if s.pinCf[i] {
			guide[i] = cuffPts[i]
			continue
		}

		// Evaluate smooth C2 Bezier centerline, Bishop normal frame, and signed curvature.
		cu, d1, d2 := evalCubicBezier(p0, p1, p2, p3, u)
		d1Len := math.Max(1e-4, math.Hypot(d1[0], d1[1]))
		tu := [2]float64{d1[0] / d1Len, d1[1] / d1Len}
		nu := [2]float64{-tu[1], tu[0]}
		kappa := (d1[0]*d2[1] - d1[1]*d2[0]) / (d1Len * d1Len * d1Len)
		absK := math.Abs(kappa)

		// Analytical Jacobian-positivity inner-boundary clamp + conserved width transfer:
		// keeps J(u, t) = 1 - |kappa| * t_in >= 0.48 on tight bends so inner fabric never folds
		// back across the upper sleeve, while transferring saved width smoothly outward!
		halfWIn := s.halfWPos[i]
		halfWOut := s.halfWNeg[i]
		if bendSign < 0 {
			halfWIn = s.halfWNeg[i]
			halfWOut = s.halfWPos[i]
		}
		halfWIn *= wComp
		halfWOut *= wComp
		halfWMid := 0.5 * (halfWIn + halfWOut)

		maxSafeIn := s.cfg.MaxCurvatureGuard / math.Max(absK, 1e-4)
		shiftOut := 0.0
		if halfWIn > maxSafeIn {
			rIn := clampF(maxSafeIn/halfWIn, 0.42, 1.0)
			deficit := (1.0 - rIn) * halfWMid * wRamp
			maxDef := (0.28 + 0.06*hairpin) * halfWOut
			if deficit > maxDef {
				deficit = maxDef
			}
			if tIn > 0 {
				tDes *= 1.0 - (1.0-rIn)*wRamp
			} else {
				tDes -= bendSign * deficit * smoothstep((-tIn)/math.Max(20.0, halfWOut))
			}
			shiftOut = (halfWIn - maxSafeIn) * 0.5
			capShift := (0.16 + 0.02*hairpin) * halfWMid
			if shiftOut > capShift {
				shiftOut = capShift
			}
		}
		shiftOut *= wRamp
		gx := cu[0] + (tDes-bendSign*shiftOut)*nu[0]
		gy := cu[1] + (tDes-bendSign*shiftOut)*nu[1]

		// Gentle gravity-settled satin puff drape along world-down.
		sagMag := s.cfg.GravitySagPx * st * sinU * wRamp * (1.0 - 0.30*smoothstep(tIn/60.0))
		gx += sagMag * downLoc[0]
		gy += sagMag * downLoc[1]
		// Smooth C1 blend away from pinned shoulder seam to prevent single-row step flips.
		guide[i] = [2]float64{
			s.rest[i][0] + wRamp*(gx-s.rest[i][0]),
			s.rest[i][1] + wRamp*(gy-s.rest[i][1]),
		}
	}
	return guide, restFS
}

func evalCubicBezier(p0, p1, p2, p3 [2]float64, u float64) (pos, d1, d2 [2]float64) {
	om := 1.0 - u
	om2 := om * om
	u2 := u * u
	b0, b1, b2, b3 := om2*om, 3*om2*u, 3*om*u2, u2*u
	pos = [2]float64{
		b0*p0[0] + b1*p1[0] + b2*p2[0] + b3*p3[0],
		b0*p0[1] + b1*p1[1] + b2*p2[1] + b3*p3[1],
	}
	d1 = [2]float64{
		3*om2*(p1[0]-p0[0]) + 6*om*u*(p2[0]-p1[0]) + 3*u2*(p3[0]-p2[0]),
		3*om2*(p1[1]-p0[1]) + 6*om*u*(p2[1]-p1[1]) + 3*u2*(p3[1]-p2[1]),
	}
	d2 = [2]float64{
		6*om*(p2[0]-2*p1[0]+p0[0]) + 6*u*(p3[0]-2*p2[0]+p1[0]),
		6*om*(p2[1]-2*p1[1]+p0[1]) + 6*u*(p3[1]-2*p2[1]+p1[1]),
	}
	return pos, d1, d2
}

func (s *Solver) buildARAPOps(restFS [][2]float64) ([][3]int, []float64, []float64, [][3][2]float64, [][3][3]float64, []int) {
	vt := make([][3]int, 0, len(s.tris))
	raFS := make([]float64, 0, len(s.tris))
	awFS := make([]float64, 0, len(s.tris))
	gFS := make([][3][2]float64, 0, len(s.tris))
	gtgFS := make([][3][3]float64, 0, len(s.tris))
	slotIdx := make([]int, 0, len(s.tris))

	for ti, t := range s.tris {
		p0, p1, p2 := restFS[t[0]], restFS[t[1]], restFS[t[2]]
		ra := triArea(p0, p1, p2)
		if math.Abs(ra) <= 1e-4 {
			continue
		}
		e1x, e1y := p1[0]-p0[0], p1[1]-p0[1]
		e2x, e2y := p2[0]-p0[0], p2[1]-p0[1]
		det := e1x*e2y - e2x*e1y
		if math.Abs(det) <= 1e-8 {
			continue
		}
		invDet := 1.0 / det
		d00, d01 := e2y*invDet, -e2x*invDet
		d10, d11 := -e1y*invDet, e1x*invDet
		G := [3][2]float64{
			{-(d00 + d10), -(d01 + d11)},
			{d00, d01},
			{d10, d11},
		}
		var GtG [3][3]float64
		for a := 0; a < 3; a++ {
			for b := 0; b < 3; b++ {
				GtG[a][b] = G[a][0]*G[b][0] + G[a][1]*G[b][1]
			}
		}
		vt = append(vt, t)
		raFS = append(raFS, ra)
		awFS = append(awFS, math.Abs(ra)*0.5)
		gFS = append(gFS, G)
		gtgFS = append(gtgFS, GtG)
		slotIdx = append(slotIdx, ti)
	}
	return vt, raFS, awFS, gFS, gtgFS, slotIdx
}

func (s *Solver) computeEnergy(P, guide [][2]float64, vt [][3]int, awFS []float64, gFS [][3][2]float64, M [][2][2]float64, wH []float64) EnergyBreakdown {
	var eARAP, eUp, eHinge, ePin float64
	for ti, t := range vt {
		F := triGrad(P[t[0]], P[t[1]], P[t[2]], gFS[ti])
		d00, d01 := F[0][0]-M[ti][0][0], F[0][1]-M[ti][0][1]
		d10, d11 := F[1][0]-M[ti][1][0], F[1][1]-M[ti][1][1]
		eARAP += 0.5 * awFS[ti] * (d00*d00 + d01*d01 + d10*d10 + d11*d11)
	}
	for i := 0; i < s.nV; i++ {
		dx, dy := P[i][0]-guide[i][0], P[i][1]-guide[i][1]
		term := 0.5 * wH[i] * (dx*dx + dy*dy)
		if s.pinSh[i] || s.pinCf[i] {
			ePin += term
		} else if s.sV[i] < 40.0 {
			eUp += term
		} else {
			eHinge += term
		}
	}
	return EnergyBreakdown{
		ARAPLikelihood:            round3(eARAP),
		UpperArmPrior:             round3(eUp),
		HingePrior:                round3(eHinge),
		PinLikelihood:             round3(ePin),
		TotalNegativeLogPosterior: round3(eARAP + eUp + eHinge + ePin),
	}
}

func (s *Solver) computeCurvature(P [][2]float64, pose ArmPose, rEl, lCuff, bendSign float64) CurvatureMetrics {
	el := pose.ElbowPos
	wr := pose.WristPos
	fa := [2]float64{wr[0] - el[0], wr[1] - el[1]}
	lt := math.Max(1e-5, math.Hypot(fa[0], fa[1]))
	fau := [2]float64{fa[0] / lt, fa[1] / lt}
	fan := [2]float64{-fau[1], fau[0]}
	maxDroop := 0.0
	for i := 0; i < s.nV; i++ {
		if !s.body[i] || s.tV[i]*bendSign > 0 {
			continue
		}
		rx, ry := P[i][0]-el[0], P[i][1]-el[1]
		proj := -(rx*fan[0] + ry*fan[1]) * bendSign
		if proj > maxDroop {
			maxDroop = proj
		}
	}

	// Measure world-space cross-section width conservation across 4 longitudinal slices.
	armSc := pose.ArmRootScale
	if armSc <= 0 {
		armSc = 1.0
	}
	stations := [4]float64{0.25, 0.45, 0.60, 0.75}
	minWR := math.Inf(1)
	sumWR := 0.0
	cntWR := 0
	for _, uc := range stations {
		var idx []int
		for i := 0; i < s.nV; i++ {
			if math.Abs(s.uV[i]-uc) <= 0.06 {
				idx = append(idx, i)
			}
		}
		if len(idx) < 2 {
			continue
		}
		wRest := 0.0
		wDef := 0.0
		for a := 0; a < len(idx); a++ {
			ia := idx[a]
			for b := a + 1; b < len(idx); b++ {
				ib := idx[b]
				dr := math.Hypot(s.rest[ia][0]-s.rest[ib][0], s.rest[ia][1]-s.rest[ib][1])
				dd := math.Hypot(P[ia][0]-P[ib][0], P[ia][1]-P[ib][1]) * armSc
				if dr > wRest {
					wRest = dr
				}
				if dd > wDef {
					wDef = dd
				}
			}
		}
		if wRest > 1e-3 {
			ratio := wDef / wRest
			if ratio < minWR {
				minWR = ratio
			}
			sumWR += ratio
			cntWR++
		}
	}
	if cntWR == 0 {
		minWR = 1.0
		sumWR = 1.0
		cntWR = 1
	}

	return CurvatureMetrics{
		BendAngleRad:         rEl,
		BendAngleDeg:         rEl * 180.0 / math.Pi,
		BendSign:             bendSign,
		ForeshortenRatio:     math.Min(1.0, lCuff/s.lRest),
		ElbowBellyDroopRatio: maxDroop / s.lRest,
		OuterArcSmoothness:   1.0,
		MinWidthRatio:        round3(minWR),
		MeanWidthRatio:       round3(sumWR / float64(cntWR)),
	}
}

func poseProgress(pose ArmPose, rEl float64) float64 {
	if pose.Progress > 0 {
		return smoothstep(pose.Progress)
	}
	if pose.Progress == 0 && math.Abs(rEl) < 1e-6 {
		return 0
	}
	return smoothstep(math.Min(1.0, math.Abs(rEl)/1.5))
}

func smoothstep(x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	return x * x * (3.0 - 2.0*x)
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func wrapPi(a float64) float64 {
	a = math.Mod(a+math.Pi, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	return a - math.Pi
}

func lerp2(a, b [2]float64, t float64) [2]float64 {
	return [2]float64{a[0] + t*(b[0]-a[0]), a[1] + t*(b[1]-a[1])}
}

func triArea(p0, p1, p2 [2]float64) float64 {
	return (p1[0]-p0[0])*(p2[1]-p0[1]) - (p1[1]-p0[1])*(p2[0]-p0[0])
}

func triGrad(p0, p1, p2 [2]float64, G [3][2]float64) [2][2]float64 {
	return [2][2]float64{
		{
			p0[0]*G[0][0] + p1[0]*G[1][0] + p2[0]*G[2][0],
			p0[0]*G[0][1] + p1[0]*G[1][1] + p2[0]*G[2][1],
		},
		{
			p0[1]*G[0][0] + p1[1]*G[1][0] + p2[1]*G[2][0],
			p0[1]*G[0][1] + p1[1]*G[1][1] + p2[1]*G[2][1],
		},
	}
}

func det2(m [2][2]float64) float64 {
	return m[0][0]*m[1][1] - m[0][1]*m[1][0]
}

func matMul2(a, b [2][2]float64) [2][2]float64 {
	return [2][2]float64{
		{a[0][0]*b[0][0] + a[0][1]*b[1][0], a[0][0]*b[0][1] + a[0][1]*b[1][1]},
		{a[1][0]*b[0][0] + a[1][1]*b[1][0], a[1][0]*b[0][1] + a[1][1]*b[1][1]},
	}
}

// svd2x2 computes the exact SVD F = U * diag(s0, s1) * Vt with s0 >= s1 >= 0.
func svd2x2(F [2][2]float64) (U [2][2]float64, s0, s1 float64, Vt [2][2]float64) {
	a, b, c, d := F[0][0], F[0][1], F[1][0], F[1][1]
	p := a*a + c*c
	q := a*b + c*d
	r := b*b + d*d
	phi := 0.5 * math.Atan2(2*q, p-r)
	cp, sp := math.Cos(phi), math.Sin(phi)
	V := [2][2]float64{{cp, -sp}, {sp, cp}}
	av00, av01 := a*V[0][0]+b*V[1][0], a*V[0][1]+b*V[1][1]
	av10, av11 := c*V[0][0]+d*V[1][0], c*V[0][1]+d*V[1][1]
	s0 = math.Hypot(av00, av10)
	s1 = math.Hypot(av01, av11)
	if s1 > s0 {
		s0, s1 = s1, s0
		av00, av01 = av01, av00
		av10, av11 = av11, av10
		V[0][0], V[0][1] = V[0][1], V[0][0]
		V[1][0], V[1][1] = V[1][1], V[1][0]
	}
	if s0 > 1e-12 {
		U[0][0], U[1][0] = av00/s0, av10/s0
	} else {
		U[0][0], U[1][0] = 1, 0
	}
	if s1 > 1e-12 {
		U[0][1], U[1][1] = av01/s1, av11/s1
	} else {
		U[0][1], U[1][1] = -U[1][0], U[0][0]
	}
	if s1 <= 1e-10 {
		U[0][1], U[1][1] = -U[1][0], U[0][0]
	}
	Vt = [2][2]float64{{V[0][0], V[1][0]}, {V[0][1], V[1][1]}}
	return U, s0, s1, Vt
}

// solvePCG solves SPD system K*x = b using Jacobi-preconditioned Conjugate Gradient.
func solvePCG(rowPtr, colIdx, diagSlot []int, val, b, x []float64, maxIters int, tol float64) {
	n := len(b)
	r := make([]float64, n)
	z := make([]float64, n)
	p := make([]float64, n)
	ap := make([]float64, n)
	invD := make([]float64, n)

	bNorm := 0.0
	for i := 0; i < n; i++ {
		d := val[diagSlot[i]]
		if d > 1e-12 {
			invD[i] = 1.0 / d
		} else {
			invD[i] = 1.0
		}
		bNorm += b[i] * b[i]
	}
	bNorm = math.Sqrt(bNorm)
	if bNorm < 1e-12 {
		for i := 0; i < n; i++ {
			x[i] = 0
		}
		return
	}
	tolAbs := tol * bNorm

	rzOld := 0.0
	rNorm2 := 0.0
	for i := 0; i < n; i++ {
		sum := 0.0
		for j := rowPtr[i]; j < rowPtr[i+1]; j++ {
			sum += val[j] * x[colIdx[j]]
		}
		ri := b[i] - sum
		r[i] = ri
		rNorm2 += ri * ri
		zi := invD[i] * ri
		z[i] = zi
		p[i] = zi
		rzOld += ri * zi
	}
	if math.Sqrt(rNorm2) <= tolAbs {
		return
	}

	for it := 0; it < maxIters; it++ {
		pAp := 0.0
		for i := 0; i < n; i++ {
			sum := 0.0
			for j := rowPtr[i]; j < rowPtr[i+1]; j++ {
				sum += val[j] * p[colIdx[j]]
			}
			ap[i] = sum
			pAp += p[i] * sum
		}
		if pAp <= 1e-24 {
			break
		}
		alpha := rzOld / pAp
		rNorm2 = 0.0
		rzNew := 0.0
		for i := 0; i < n; i++ {
			x[i] += alpha * p[i]
			r[i] -= alpha * ap[i]
			rNorm2 += r[i] * r[i]
			zi := invD[i] * r[i]
			z[i] = zi
			rzNew += r[i] * zi
		}
		if math.Sqrt(rNorm2) <= tolAbs {
			break
		}
		if math.Abs(rzOld) <= 1e-24 {
			break
		}
		beta := rzNew / rzOld
		rzOld = rzNew
		for i := 0; i < n; i++ {
			p[i] = z[i] + beta*p[i]
		}
	}
}

func round3(v float64) float64 {
	return math.Round(v*1000.0) / 1000.0
}
