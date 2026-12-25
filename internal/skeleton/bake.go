package skeleton

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// MaxBakedKeysPerPart caps adaptive keyframe expansion to prevent combinatorial blowup.
const MaxBakedKeysPerPart = 4096

// BakeAdaptiveOptions configures midpoint error verification and adaptive grid
// refinement for baked 1D/2D skeletal parameter grids.
type BakeAdaptiveOptions struct {
	MaxErrorPx      float64 `json:"max_error_px,omitempty"`      // default 2.0 px
	MaxSubdivRounds int     `json:"max_subdiv_rounds,omitempty"` // default 3
	KeyBudget       int     `json:"key_budget,omitempty"`        // default MaxBakedKeysPerPart (4096)
}

// BakeErrorReport summarizes midpoint interpolation accuracy against exact solves.
type BakeErrorReport struct {
	PartName          string     `json:"part_name,omitempty"`
	ParameterName     string     `json:"parameter_name,omitempty"`
	MaxVertexErrorPx  float64    `json:"max_vertex_error_px"`
	MeanVertexErrorPx float64    `json:"mean_vertex_error_px"`
	SampledKeyCount   int        `json:"sampled_key_count"`
	WorstSampleCoords [2]float64 `json:"worst_sample_coords"`
	BudgetCapped      bool       `json:"budget_capped,omitempty"`
	Passed            bool       `json:"passed"`
}

// BakedIKParam2D stores a stock-Inochi2D-compatible 2D parameter grid generated
// by sampling an IK constraint target over [minXY, maxXY].
type BakedIKParam2D struct {
	IKName      string          `json:"ik_name"`
	KeysX       []float64       `json:"keys_x"`
	KeysY       []float64       `json:"keys_y"`
	TargetsX    []float64       `json:"targets_x"`
	TargetsY    []float64       `json:"targets_y"`
	Grid        [][][][2]float64 `json:"grid"`
	ErrorReport BakeErrorReport `json:"error_report"`
}

// BakeJoint1D evaluates skeletal skinning across anglesDeg for boneName and
// returns per-keyframe rest-relative vertex displacements ([key][vert][dx,dy])
// ready to emit into a stock Inochi2D 1D DeformationParameterBinding.
func BakeJoint1D(
	restVerts [][2]float64,
	skin PartSkin,
	s *Skeleton,
	boneName string,
	anglesDeg []float64,
	mode SkinMode,
) ([][][2]float64, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	if _, ok := s.BoneByName(boneName); !ok {
		return nil, fmt.Errorf("unknown bone %q", boneName)
	}
	bindPose, err := EvalBindPose(s)
	if err != nil {
		return nil, err
	}

	keys := make([][][2]float64, len(anglesDeg))
	for k, deg := range anglesDeg {
		curPose, err := EvalFK(s, map[string]BoneTransform{
			boneName: {RotationDeg: deg},
		})
		if err != nil {
			return nil, err
		}
		deformed := SkinMesh(restVerts, nil, skin, bindPose, curPose, mode)
		deltas := make([][2]float64, len(restVerts))
		for i := range restVerts {
			deltas[i] = [2]float64{
				deformed[i][0] - restVerts[i][0],
				deformed[i][1] - restVerts[i][1],
			}
		}
		keys[k] = deltas
	}
	return keys, nil
}

// BakeJoint2D evaluates skeletal skinning across the 2D grid (anglesX x anglesY)
// for (boneX, boneY) and returns rest-relative vertex displacements indexed as
// [ix][iy][vert][dx,dy], ready to emit into a stock Inochi2D 2D
// DeformationParameterBinding.
func BakeJoint2D(
	restVerts [][2]float64,
	skin PartSkin,
	s *Skeleton,
	boneX string,
	anglesX []float64,
	boneY string,
	anglesY []float64,
	mode SkinMode,
) ([][][][2]float64, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	if _, ok := s.BoneByName(boneX); !ok {
		return nil, fmt.Errorf("unknown boneX %q", boneX)
	}
	if _, ok := s.BoneByName(boneY); !ok {
		return nil, fmt.Errorf("unknown boneY %q", boneY)
	}
	bindPose, err := EvalBindPose(s)
	if err != nil {
		return nil, err
	}

	grid := make([][][][2]float64, len(anglesX))
	for ix, ax := range anglesX {
		grid[ix] = make([][][2]float64, len(anglesY))
		for iy, ay := range anglesY {
			overrides := make(map[string]BoneTransform, 2)
			if boneX == boneY {
				overrides[boneX] = BoneTransform{RotationDeg: ax + ay}
			} else {
				overrides[boneX] = BoneTransform{RotationDeg: ax}
				overrides[boneY] = BoneTransform{RotationDeg: ay}
			}
			curPose, err := EvalFK(s, overrides)
			if err != nil {
				return nil, err
			}
			deformed := SkinMesh(restVerts, nil, skin, bindPose, curPose, mode)
			deltas := make([][2]float64, len(restVerts))
			for i := range restVerts {
				deltas[i] = [2]float64{
					deformed[i][0] - restVerts[i][0],
					deformed[i][1] - restVerts[i][1],
				}
			}
			grid[ix][iy] = deltas
		}
	}
	return grid, nil
}

// BakedBoneSample stores one sampled frame of an FK-baked bone track.
type BakedBoneSample struct {
	Frame            int     `json:"frame"`
	Time             float64 `json:"time"`
	X                float64 `json:"x"`
	Y                float64 `json:"y"`
	RotationDeg      float64 `json:"rotation_deg"`
	ScaleX           float64 `json:"scale_x"`
	ScaleY           float64 `json:"scale_y"`
	DeltaX           float64 `json:"delta_x"`
	DeltaY           float64 `json:"delta_y"`
	DeltaRotationDeg float64 `json:"delta_rotation_deg"`
}

// BakedFKClip holds the per-frame FK bone TRS tracks obtained by evaluating
// a clip and solving all IK constraints at each frame, ready to emit into
// stock Inochi2D `.inp` animations.
type BakedFKClip struct {
	Name        string                       `json:"name"`
	FPS         float64                      `json:"fps"`
	Duration    float64                      `json:"duration"`
	FrameCount  int                          `json:"frame_count"`
	BoneTracks  map[string][]BakedBoneSample `json:"bone_tracks"`
	ParamTracks map[string][]ParamKeyframe   `json:"param_tracks,omitempty"`
}

// BakeClipToFKAngles samples clip at fps, solves FK + all IK constraints at
// every frame, unwraps consecutive rotation angles to prevent 360-degree
// interpolation jumps, and returns the resulting pure-FK bone tracks.
func BakeClipToFKAngles(s *Skeleton, clip Clip, fps float64) (*BakedFKClip, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	if !isFinite(fps) || fps <= 0 {
		return nil, fmt.Errorf("fps must be positive, got %g", fps)
	}
	if !isFinite(clip.Duration) || clip.Duration < 0 {
		return nil, fmt.Errorf("clip duration must be >= 0, got %g", clip.Duration)
	}
	order, err := s.TopologicalOrder()
	if err != nil {
		return nil, err
	}

	// Build a shallow working skeleton that is guaranteed to contain clip.
	workSkel := *s
	workSkel.Clips = []Clip{clip}

	boneByName := make(map[string]Bone, len(s.Bones))
	for _, b := range s.Bones {
		boneByName[b.Name] = b
	}

	frameCount := int(math.Round(clip.Duration*fps)) + 1
	if frameCount < 1 {
		frameCount = 1
	}

	baked := &BakedFKClip{
		Name:       clip.Name,
		FPS:        fps,
		Duration:   clip.Duration,
		FrameCount: frameCount,
		BoneTracks: make(map[string][]BakedBoneSample, len(order)),
	}
	for _, bn := range order {
		baked.BoneTracks[bn] = make([]BakedBoneSample, frameCount)
	}
	if len(clip.ParamTracks) > 0 {
		baked.ParamTracks = make(map[string][]ParamKeyframe, len(clip.ParamTracks))
		for pn := range clip.ParamTracks {
			baked.ParamTracks[pn] = make([]ParamKeyframe, frameCount)
		}
	}

	prevRot := make(map[string]float64, len(order))
	hasPrev := make(map[string]bool, len(order))

	for frame := 0; frame < frameCount; frame++ {
		t := float64(frame) / fps
		if t > clip.Duration {
			t = clip.Duration
		}
		eval := EvaluateClipsFull(&workSkel, []TrackState{{
			ClipName: clip.Name,
			Time:     t,
			Weight:   1.0,
			Loop:     Bool(false),
			Blend:    BlendOverride,
		}})

		pose, err := EvalFK(s, eval.BoneOverrides)
		if err != nil {
			return nil, fmt.Errorf("frame %d FK failed: %w", frame, err)
		}

		// Apply animated IK mix/bend overrides on a shallow copy of IK constraints.
		if len(s.IK) > 0 {
			ikSkel := *s
			ikCopy := make([]IKConstraint, len(s.IK))
			copy(ikCopy, s.IK)
			for i := range ikCopy {
				if m, ok := eval.IKMix[ikCopy[i].Name]; ok {
					ikCopy[i].Mix = m
				}
				if b, ok := eval.IKBend[ikCopy[i].Name]; ok {
					ikCopy[i].BendPositive = b
				}
			}
			ikSkel.IK = ikCopy
			if err := SolveIK(&ikSkel, pose, eval.IKTargets); err != nil {
				return nil, fmt.Errorf("frame %d IK failed: %w", frame, err)
			}
		}

		for _, bn := range order {
			bw := pose.Bones[bn]
			rest := boneByName[bn]
			rot := bw.Local.RotationDeg
			if hasPrev[bn] {
				rot = unwrapAngleDeg(prevRot[bn], rot)
			}
			prevRot[bn] = rot
			hasPrev[bn] = true

			baked.BoneTracks[bn][frame] = BakedBoneSample{
				Frame:            frame,
				Time:             t,
				X:                bw.Local.X,
				Y:                bw.Local.Y,
				RotationDeg:      rot,
				ScaleX:           bw.Local.EffectiveScaleX(),
				ScaleY:           bw.Local.EffectiveScaleY(),
				DeltaX:           bw.Local.X - rest.X,
				DeltaY:           bw.Local.Y - rest.Y,
				DeltaRotationDeg: rot - rest.RotationDeg,
			}
		}

		for pn := range clip.ParamTracks {
			baked.ParamTracks[pn][frame] = ParamKeyframe{
				Time:   t,
				Value:  eval.Params[pn],
				Interp: InterpLinear,
			}
		}
	}

	return baked, nil
}

func unwrapAngleDeg(prev, cur float64) float64 {
	diff := math.Mod(cur-prev+180.0, 360.0)
	if diff < 0 {
		diff += 360.0
	}
	diff -= 180.0
	return prev + diff
}

func lerpDeltaFrames(a, b [][2]float64, t float64) [][2]float64 {
	out := make([][2]float64, len(a))
	for i := range a {
		out[i] = [2]float64{a[i][0] + (b[i][0]-a[i][0])*t, a[i][1] + (b[i][1]-a[i][1])*t}
	}
	return out
}

func maxDeltaErr(approx, exact [][2]float64) (maxErr, sumErr float64) {
	n := len(approx)
	if len(exact) < n {
		n = len(exact)
	}
	for i := 0; i < n; i++ {
		e := math.Hypot(approx[i][0]-exact[i][0], approx[i][1]-exact[i][1])
		sumErr += e
		if e > maxErr {
			maxErr = e
		}
	}
	return maxErr, sumErr
}

// AuditBakeError1D evaluates midpoint linear-interpolation error of a 1D baked
// joint parameter against exact skeletal skinning solves.
func AuditBakeError1D(
	restVerts [][2]float64,
	skin PartSkin,
	s *Skeleton,
	boneName string,
	anglesDeg []float64,
	baked [][][2]float64,
	mode SkinMode,
	maxErrPx float64,
) (BakeErrorReport, error) {
	if maxErrPx <= 0 {
		maxErrPx = 2.0
	}
	if len(anglesDeg) < 2 || len(baked) != len(anglesDeg) {
		return BakeErrorReport{SampledKeyCount: len(anglesDeg), Passed: true}, nil
	}
	bindPose, err := EvalBindPose(s)
	if err != nil {
		return BakeErrorReport{}, err
	}
	rep := BakeErrorReport{
		ParameterName:   boneName,
		SampledKeyCount: len(anglesDeg),
	}
	var totalErr float64
	var totalVerts int
	for k := 0; k < len(anglesDeg)-1; k++ {
		mid := 0.5 * (anglesDeg[k] + anglesDeg[k+1])
		curPose, err := EvalFK(s, map[string]BoneTransform{boneName: {RotationDeg: mid}})
		if err != nil {
			return BakeErrorReport{}, err
		}
		deformed := SkinMesh(restVerts, nil, skin, bindPose, curPose, mode)
		exact := make([][2]float64, len(restVerts))
		for i := range restVerts {
			exact[i] = [2]float64{deformed[i][0] - restVerts[i][0], deformed[i][1] - restVerts[i][1]}
		}
		approx := lerpDeltaFrames(baked[k], baked[k+1], 0.5)
		me, se := maxDeltaErr(approx, exact)
		totalErr += se
		totalVerts += len(restVerts)
		if me > rep.MaxVertexErrorPx {
			rep.MaxVertexErrorPx = me
			rep.WorstSampleCoords = [2]float64{mid, 0}
		}
	}
	if totalVerts > 0 {
		rep.MeanVertexErrorPx = math.Round(totalErr/float64(totalVerts)*1000) / 1000
	}
	rep.MaxVertexErrorPx = math.Round(rep.MaxVertexErrorPx*1000) / 1000
	rep.Passed = rep.MaxVertexErrorPx <= maxErrPx
	return rep, nil
}

// AuditBakeError2D evaluates cell-center bilinear interpolation error of a 2D
// baked joint parameter against exact skeletal skinning solves.
func AuditBakeError2D(
	restVerts [][2]float64,
	skin PartSkin,
	s *Skeleton,
	boneX string,
	anglesX []float64,
	boneY string,
	anglesY []float64,
	baked [][][][2]float64,
	mode SkinMode,
	maxErrPx float64,
) (BakeErrorReport, error) {
	if maxErrPx <= 0 {
		maxErrPx = 2.0
	}
	if len(anglesX) < 2 || len(anglesY) < 2 || len(baked) != len(anglesX) {
		return BakeErrorReport{SampledKeyCount: len(anglesX) * len(anglesY), Passed: true}, nil
	}
	bindPose, err := EvalBindPose(s)
	if err != nil {
		return BakeErrorReport{}, err
	}
	rep := BakeErrorReport{
		ParameterName:   boneX + "x" + boneY,
		SampledKeyCount: len(anglesX) * len(anglesY),
	}
	var totalErr float64
	var totalVerts int
	for ix := 0; ix < len(anglesX)-1; ix++ {
		for iy := 0; iy < len(anglesY)-1; iy++ {
			mx := 0.5 * (anglesX[ix] + anglesX[ix+1])
			my := 0.5 * (anglesY[iy] + anglesY[iy+1])
			ov := map[string]BoneTransform{boneX: {RotationDeg: mx}}
			if boneX == boneY {
				ov[boneX] = BoneTransform{RotationDeg: mx + my}
			} else {
				ov[boneY] = BoneTransform{RotationDeg: my}
			}
			curPose, err := EvalFK(s, ov)
			if err != nil {
				return BakeErrorReport{}, err
			}
			deformed := SkinMesh(restVerts, nil, skin, bindPose, curPose, mode)
			exact := make([][2]float64, len(restVerts))
			for i := range restVerts {
				exact[i] = [2]float64{deformed[i][0] - restVerts[i][0], deformed[i][1] - restVerts[i][1]}
			}
			a0 := lerpDeltaFrames(baked[ix][iy], baked[ix][iy+1], 0.5)
			a1 := lerpDeltaFrames(baked[ix+1][iy], baked[ix+1][iy+1], 0.5)
			approx := lerpDeltaFrames(a0, a1, 0.5)
			me, se := maxDeltaErr(approx, exact)
			totalErr += se
			totalVerts += len(restVerts)
			if me > rep.MaxVertexErrorPx {
				rep.MaxVertexErrorPx = me
				rep.WorstSampleCoords = [2]float64{mx, my}
			}
		}
	}
	if totalVerts > 0 {
		rep.MeanVertexErrorPx = math.Round(totalErr/float64(totalVerts)*1000) / 1000
	}
	rep.MaxVertexErrorPx = math.Round(rep.MaxVertexErrorPx*1000) / 1000
	rep.Passed = rep.MaxVertexErrorPx <= maxErrPx
	return rep, nil
}

func linspace(lo, hi float64, n int) []float64 {
	if n < 2 {
		return []float64{lo, hi}
	}
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		out[i] = lo + (hi-lo)*float64(i)/float64(n-1)
	}
	return out
}

func normalizeKeys(vals []float64) []float64 {
	out := make([]float64, len(vals))
	if len(vals) == 0 {
		return out
	}
	lo, hi := vals[0], vals[len(vals)-1]
	span := hi - lo
	if math.Abs(span) < 1e-12 {
		return out
	}
	for i, v := range vals {
		out[i] = (v-lo)/span*2.0 - 1.0
	}
	return out
}

func insertMidpointSorted(vals []float64, idx int) []float64 {
	if idx < 0 || idx >= len(vals)-1 {
		return vals
	}
	mid := 0.5 * (vals[idx] + vals[idx+1])
	out := make([]float64, len(vals)+1)
	copy(out, vals[:idx+1])
	out[idx+1] = mid
	copy(out[idx+2:], vals[idx+1:])
	return out
}

// BakeIKParam2D samples an IK constraint over the 2D target box [minXY, maxXY],
// adaptively subdividing the highest-error grid row/column until the midpoint
// bilinear error is <= opts.MaxErrorPx or the key budget (<= MaxBakedKeysPerPart)
// is reached.
func BakeIKParam2D(
	restVerts [][2]float64,
	skin PartSkin,
	s *Skeleton,
	ikName string,
	minXY, maxXY [2]float64,
	gridCols, gridRows int,
	mode SkinMode,
	opts BakeAdaptiveOptions,
) (*BakedIKParam2D, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	found := false
	for _, ik := range s.IK {
		if ik.Name == ikName {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("unknown ik constraint %q", ikName)
	}
	if gridCols < 2 {
		gridCols = 3
	}
	if gridRows < 2 {
		gridRows = 3
	}
	if opts.MaxErrorPx <= 0 {
		opts.MaxErrorPx = 2.0
	}
	if opts.MaxSubdivRounds <= 0 {
		opts.MaxSubdivRounds = 3
	}
	if opts.KeyBudget <= 0 || opts.KeyBudget > MaxBakedKeysPerPart {
		opts.KeyBudget = MaxBakedKeysPerPart
	}
	bindPose, err := EvalBindPose(s)
	if err != nil {
		return nil, err
	}

	solveAt := func(tx, ty float64) ([][2]float64, error) {
		pose, err := EvalBindPose(s)
		if err != nil {
			return nil, err
		}
		if err := SolveIK(s, pose, map[string][2]float64{ikName: {tx, ty}}); err != nil {
			return nil, err
		}
		deformed := SkinMesh(restVerts, nil, skin, bindPose, pose, mode)
		deltas := make([][2]float64, len(restVerts))
		for i := range restVerts {
			deltas[i] = [2]float64{deformed[i][0] - restVerts[i][0], deformed[i][1] - restVerts[i][1]}
		}
		return deltas, nil
	}

	targetsX := linspace(minXY[0], maxXY[0], gridCols)
	targetsY := linspace(minXY[1], maxXY[1], gridRows)
	cache := make(map[[2]float64][][2]float64)
	cachedSolve := func(tx, ty float64) ([][2]float64, error) {
		k := [2]float64{tx, ty}
		if v, ok := cache[k]; ok {
			return v, nil
		}
		v, err := solveAt(tx, ty)
		if err != nil {
			return nil, err
		}
		cache[k] = v
		return v, nil
	}

	var grid [][][][2]float64
	var rep BakeErrorReport
	budgetCapped := false

	for round := 0; round <= opts.MaxSubdivRounds; round++ {
		grid = make([][][][2]float64, len(targetsX))
		for ix, tx := range targetsX {
			grid[ix] = make([][][2]float64, len(targetsY))
			for iy, ty := range targetsY {
				d, err := cachedSolve(tx, ty)
				if err != nil {
					return nil, err
				}
				grid[ix][iy] = d
			}
		}

		// Audit cell-center bilinear interpolation errors.
		rep = BakeErrorReport{
			ParameterName:   "Skel::IK2D::" + ikName,
			SampledKeyCount: len(targetsX) * len(targetsY),
		}
		var totalErr float64
		var totalVerts int
		worstIX, worstIY := -1, -1
		for ix := 0; ix < len(targetsX)-1; ix++ {
			for iy := 0; iy < len(targetsY)-1; iy++ {
				mx := 0.5 * (targetsX[ix] + targetsX[ix+1])
				my := 0.5 * (targetsY[iy] + targetsY[iy+1])
				exact, err := cachedSolve(mx, my)
				if err != nil {
					return nil, err
				}
				a0 := lerpDeltaFrames(grid[ix][iy], grid[ix][iy+1], 0.5)
				a1 := lerpDeltaFrames(grid[ix+1][iy], grid[ix+1][iy+1], 0.5)
				approx := lerpDeltaFrames(a0, a1, 0.5)
				me, se := maxDeltaErr(approx, exact)
				totalErr += se
				totalVerts += len(restVerts)
				if me > rep.MaxVertexErrorPx {
					rep.MaxVertexErrorPx = me
					rep.WorstSampleCoords = [2]float64{mx, my}
					worstIX, worstIY = ix, iy
				}
			}
		}
		if totalVerts > 0 {
			rep.MeanVertexErrorPx = math.Round(totalErr/float64(totalVerts)*1000) / 1000
		}
		rep.MaxVertexErrorPx = math.Round(rep.MaxVertexErrorPx*1000) / 1000
		rep.Passed = rep.MaxVertexErrorPx <= opts.MaxErrorPx
		if rep.Passed || round == opts.MaxSubdivRounds || worstIX < 0 {
			break
		}
		nextSize := (len(targetsX) + 1) * (len(targetsY) + 1)
		if nextSize > opts.KeyBudget {
			budgetCapped = true
			break
		}
		// Subdivide the worst cell along both X and Y axes.
		targetsX = insertMidpointSorted(targetsX, worstIX)
		targetsY = insertMidpointSorted(targetsY, worstIY)
		sort.Float64s(targetsX)
		sort.Float64s(targetsY)
	}
	rep.BudgetCapped = budgetCapped
	return &BakedIKParam2D{
		IKName:      ikName,
		KeysX:       normalizeKeys(targetsX),
		KeysY:       normalizeKeys(targetsY),
		TargetsX:    targetsX,
		TargetsY:    targetsY,
		Grid:        grid,
		ErrorReport: rep,
	}, nil
}
