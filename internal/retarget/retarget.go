package retarget

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"dezirobroso/internal/skeleton"
)

const (
	radToDeg = 180.0 / math.Pi

	defaultMaxReachRatio = 0.98
	defaultSampleFPS     = 30.0
	timeDedupEps         = 1e-6
)

// RigMetrics stores anatomical proportions and role mappings measured from a
// target skeleton's bind pose.
type RigMetrics struct {
	TorsoHeight   float64             `json:"torso_height"`
	ArmLengthL    float64             `json:"arm_length_l"`
	ArmLengthR    float64             `json:"arm_length_r"`
	LegLengthL    float64             `json:"leg_length_l"`
	LegLengthR    float64             `json:"leg_length_r"`
	ShoulderWidth float64             `json:"shoulder_width"`
	GroundY       float64             `json:"ground_y"`
	UpSign        float64             `json:"up_sign"` // +1 for Y-up, -1 for Y-down
	RoleToBone    map[BoneRole]string `json:"role_to_bone"`
	BoneToRole    map[string]BoneRole `json:"bone_to_role"`

	ankleHeightL float64
	ankleHeightR float64
	footBindXL   float64
	footBindXR   float64
	hasFootBindL bool
	hasFootBindR bool
}

// RetargetOptions configures proportion-adaptive retargeting behavior.
type RetargetOptions struct {
	RoleOverrides     map[string]BoneRole // Optional explicit bone name -> BoneRole overrides.
	MaxReachRatio     float64             // Max IK distance as fraction of (L1 + L2); defaults to 0.98.
	EnforceFootLocks  *bool               // Enforce FootLocks via root Y compensation + leg IK pinning (default true).
	BakeMissingIKToFK *bool               // Bake 2-bone IK into FK tracks when target lacks an IKConstraint (default true).
	SampleFPS         float64             // Sampling rate for dynamic IK anchors & foot locks (default 30.0).
	RotationScale     float64             // Optional global rotation delta scale (default 1.0).
	TranslationScale  float64             // Optional global root translation scale (default 1.0).
}

// RetargetResult holds the retargeted skeleton clip, preserved semantic param
// tracks, measured target rig metrics, and role mapping diagnostics.
type RetargetResult struct {
	Clip                *skeleton.Clip          `json:"clip"`
	ParamTracks         map[string][]ParamKeyIR `json:"param_tracks,omitempty"`
	Metrics             *RigMetrics             `json:"metrics"`
	MappedRoles         []BoneRole              `json:"mapped_roles"`
	UnmappedRoles       []BoneRole              `json:"unmapped_roles,omitempty"`
	ClampedIKCount      int                     `json:"clamped_ik_count,omitempty"`
	FootLockAdjustments int                     `json:"foot_lock_adjustments,omitempty"`
}

// AnalyzeSkeleton evaluates s's bind pose, classifies every bone into a
// canonical semantic BoneRole, and measures proportions needed for
// cross-character motion retargeting.
func AnalyzeSkeleton(s *skeleton.Skeleton, overrides map[string]BoneRole) (*RigMetrics, error) {
	if s == nil {
		return nil, errors.New("retarget: skeleton is nil")
	}
	if len(s.Bones) == 0 {
		return nil, errors.New("retarget: skeleton has no bones")
	}
	bindPose, err := skeleton.EvalBindPose(s)
	if err != nil {
		return nil, fmt.Errorf("retarget: eval bind pose: %w", err)
	}

	roleToBone := make(map[BoneRole]string, len(AllBoneRoles))
	boneToRole := make(map[string]BoneRole, len(s.Bones))

	// First pass: exact canonical name or explicit override matches take priority.
	for _, name := range bindPose.Order {
		role := ClassifyBoneRole(name, overrides)
		if !role.IsKnown() {
			continue
		}
		boneToRole[name] = role
		prev, exists := roleToBone[role]
		if !exists || isExactCanonicalMatch(name, role, overrides) && !isExactCanonicalMatch(prev, role, overrides) {
			roleToBone[role] = name
		}
	}

	m := &RigMetrics{
		UpSign:     detectUpSign(bindPose, roleToBone),
		RoleToBone: roleToBone,
		BoneToRole: boneToRole,
	}

	m.TorsoHeight = measureTorsoHeight(bindPose, roleToBone)
	m.ArmLengthL = measureLimbLength(bindPose, roleToBone, RoleUpperArmL, RoleForearmL, RoleHandL)
	m.ArmLengthR = measureLimbLength(bindPose, roleToBone, RoleUpperArmR, RoleForearmR, RoleHandR)
	if m.ArmLengthL <= 0 && m.ArmLengthR > 0 {
		m.ArmLengthL = m.ArmLengthR
	} else if m.ArmLengthR <= 0 && m.ArmLengthL > 0 {
		m.ArmLengthR = m.ArmLengthL
	} else if m.ArmLengthL <= 0 && m.ArmLengthR <= 0 {
		m.ArmLengthL = m.TorsoHeight * 0.9
		m.ArmLengthR = m.TorsoHeight * 0.9
	}

	m.LegLengthL = measureLimbLength(bindPose, roleToBone, RoleThighL, RoleShinL, RoleFootL)
	m.LegLengthR = measureLimbLength(bindPose, roleToBone, RoleThighR, RoleShinR, RoleFootR)
	if m.LegLengthL <= 0 && m.LegLengthR > 0 {
		m.LegLengthL = m.LegLengthR
	} else if m.LegLengthR <= 0 && m.LegLengthL > 0 {
		m.LegLengthR = m.LegLengthL
	} else if m.LegLengthL <= 0 && m.LegLengthR <= 0 {
		m.LegLengthL = m.TorsoHeight
		m.LegLengthR = m.TorsoHeight
	}

	m.ShoulderWidth = measureShoulderWidth(bindPose, roleToBone, m.TorsoHeight)
	m.GroundY = measureGroundY(bindPose, roleToBone, m.UpSign)

	// Measure bind-pose foot ankle heights above GroundY and horizontal rest X.
	if pos, ok := footAnklePos(bindPose, roleToBone, RoleFootL, RoleShinL); ok {
		m.ankleHeightL = math.Max(0, (pos[1]-m.GroundY)*m.UpSign)
		m.footBindXL = pos[0]
		m.hasFootBindL = true
	}
	if pos, ok := footAnklePos(bindPose, roleToBone, RoleFootR, RoleShinR); ok {
		m.ankleHeightR = math.Max(0, (pos[1]-m.GroundY)*m.UpSign)
		m.footBindXR = pos[0]
		m.hasFootBindR = true
	}

	return m, nil
}

func isExactCanonicalMatch(boneName string, role BoneRole, overrides map[string]BoneRole) bool {
	if _, ok := overrides[boneName]; ok {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(boneName), string(role))
}

func detectUpSign(pose *skeleton.Pose, roleToBone map[BoneRole]string) float64 {
	upperRoles := []BoneRole{RoleHead, RoleNeck, RoleChest, RoleSpine}
	lowerRoles := []BoneRole{RoleFootL, RoleFootR, RoleShinL, RoleShinR, RolePelvis, RoleRoot}

	var upperY, lowerY float64
	hasUpper, hasLower := false, false

	for _, r := range upperRoles {
		if bn, ok := roleToBone[r]; ok {
			bw := pose.Bones[bn]
			// Prefer tip for head/spine if bone has length, else origin.
			upperY = bw.Origin[1]
			if r == RoleHead || r == RoleSpine {
				if math.Abs(bw.Tip[1]-bw.Origin[1]) > 1e-6 {
					upperY = bw.Tip[1]
				}
			}
			hasUpper = true
			break
		}
	}
	for _, r := range lowerRoles {
		if bn, ok := roleToBone[r]; ok {
			bw := pose.Bones[bn]
			lowerY = bw.Origin[1]
			if r == RoleShinL || r == RoleShinR {
				lowerY = bw.Tip[1]
			}
			hasLower = true
			break
		}
	}
	if hasUpper && hasLower && math.Abs(upperY-lowerY) > 1e-6 {
		if upperY > lowerY {
			return 1.0
		}
		return -1.0
	}

	// Fallback: check spine or chest tip direction.
	for _, r := range []BoneRole{RoleSpine, RoleChest, RoleNeck, RoleHead} {
		if bn, ok := roleToBone[r]; ok {
			bw := pose.Bones[bn]
			dy := bw.Tip[1] - bw.Origin[1]
			if math.Abs(dy) > 1e-6 {
				if dy > 0 {
					return 1.0
				}
				return -1.0
			}
		}
	}
	return 1.0
}

func measureTorsoHeight(pose *skeleton.Pose, roleToBone map[BoneRole]string) float64 {
	var bottom [2]float64
	hasBottom := false
	for _, r := range []BoneRole{RolePelvis, RoleSpine, RoleRoot} {
		if bn, ok := roleToBone[r]; ok {
			bottom = pose.Bones[bn].Origin
			hasBottom = true
			break
		}
	}

	var top [2]float64
	hasTop := false
	if bn, ok := roleToBone[RoleNeck]; ok {
		top = pose.Bones[bn].Origin
		hasTop = true
	} else if bn, ok := roleToBone[RoleHead]; ok {
		top = pose.Bones[bn].Origin
		hasTop = true
	} else if bn, ok := roleToBone[RoleChest]; ok {
		bw := pose.Bones[bn]
		if vecDist(bw.Origin, bw.Tip) > 1e-6 {
			top = bw.Tip
		} else {
			top = bw.Origin
		}
		hasTop = true
	} else if bn, ok := roleToBone[RoleSpine]; ok {
		top = pose.Bones[bn].Tip
		hasTop = true
	}

	if hasBottom && hasTop {
		vert := math.Abs(top[1] - bottom[1])
		eucl := vecDist(bottom, top)
		if vert > 1e-6 {
			return vert
		}
		if eucl > 1e-6 {
			return eucl
		}
	}

	// Fallback: vertical bounding box span * 0.4.
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, bw := range pose.Bones {
		for _, y := range []float64{bw.Origin[1], bw.Tip[1]} {
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if isFinite(minY) && isFinite(maxY) && maxY-minY > 1e-6 {
		return (maxY - minY) * 0.4
	}
	return 100.0
}

func measureLimbLength(pose *skeleton.Pose, roleToBone map[BoneRole]string, upperRole, lowerRole, endRole BoneRole) float64 {
	upperName, hasUpper := roleToBone[upperRole]
	lowerName, hasLower := roleToBone[lowerRole]
	endName, hasEnd := roleToBone[endRole]

	var l1, l2 float64
	if hasUpper && hasLower {
		u := pose.Bones[upperName]
		l := pose.Bones[lowerName]
		l1 = vecDist(u.Origin, l.Origin)
		if l1 <= 1e-6 {
			l1 = vecDist(u.Origin, u.Tip)
		}
		l2 = vecDist(l.Origin, l.Tip)
		if l2 <= 1e-6 && hasEnd {
			l2 = vecDist(l.Origin, pose.Bones[endName].Origin)
		}
		return l1 + l2
	}
	if hasUpper {
		u := pose.Bones[upperName]
		return vecDist(u.Origin, u.Tip)
	}
	if hasLower {
		l := pose.Bones[lowerName]
		return vecDist(l.Origin, l.Tip)
	}
	return 0
}

func measureShoulderWidth(pose *skeleton.Pose, roleToBone map[BoneRole]string, torsoHeight float64) float64 {
	if ln, okL := roleToBone[RoleUpperArmL]; okL {
		if rn, okR := roleToBone[RoleUpperArmR]; okR {
			w := math.Abs(pose.Bones[rn].Origin[0] - pose.Bones[ln].Origin[0])
			if w > 1e-6 {
				return w
			}
			if d := vecDist(pose.Bones[ln].Origin, pose.Bones[rn].Origin); d > 1e-6 {
				return d
			}
		}
	}
	if ln, okL := roleToBone[RoleShoulderL]; okL {
		if rn, okR := roleToBone[RoleShoulderR]; okR {
			if d := vecDist(pose.Bones[ln].Origin, pose.Bones[rn].Origin); d > 1e-6 {
				return d
			}
		}
	}
	return torsoHeight * 0.4
}

func measureGroundY(pose *skeleton.Pose, roleToBone map[BoneRole]string, upSign float64) float64 {
	found := false
	lowest := 0.0
	consider := func(y float64) {
		if !found || (y-lowest)*upSign < 0 {
			lowest = y
			found = true
		}
	}

	for _, r := range []BoneRole{RoleFootL, RoleFootR} {
		if bn, ok := roleToBone[r]; ok {
			bw := pose.Bones[bn]
			consider(bw.Origin[1])
			consider(bw.Tip[1])
		}
	}
	if found {
		return lowest
	}
	for _, r := range []BoneRole{RoleShinL, RoleShinR} {
		if bn, ok := roleToBone[r]; ok {
			consider(pose.Bones[bn].Tip[1])
		}
	}
	if found {
		return lowest
	}
	if bn, ok := roleToBone[RoleRoot]; ok {
		return pose.Bones[bn].Origin[1]
	}
	for _, bw := range pose.Bones {
		consider(bw.Origin[1])
		consider(bw.Tip[1])
	}
	return lowest
}

func footAnklePos(pose *skeleton.Pose, roleToBone map[BoneRole]string, footRole, shinRole BoneRole) ([2]float64, bool) {
	if bn, ok := roleToBone[footRole]; ok {
		return pose.Bones[bn].Origin, true
	}
	if bn, ok := roleToBone[shinRole]; ok {
		return pose.Bones[bn].Tip, true
	}
	return [2]float64{}, false
}

func (m *RigMetrics) footAnkleHeight(footRole BoneRole) float64 {
	if footRole == RoleFootR {
		return m.ankleHeightR
	}
	return m.ankleHeightL
}

func (m *RigMetrics) footBindX(footRole BoneRole) (float64, bool) {
	if footRole == RoleFootR {
		return m.footBindXR, m.hasFootBindR
	}
	return m.footBindXL, m.hasFootBindL
}

func (m *RigMetrics) resolveScale(basis ScaleBasis, effector BoneRole) float64 {
	switch basis {
	case ScaleBasisTorso:
		return m.TorsoHeight
	case ScaleBasisArmL:
		return m.ArmLengthL
	case ScaleBasisArmR:
		return m.ArmLengthR
	case ScaleBasisArm:
		if effector.Side() == "R" {
			return m.ArmLengthR
		}
		return m.ArmLengthL
	case ScaleBasisLegL:
		return m.LegLengthL
	case ScaleBasisLegR:
		return m.LegLengthR
	case ScaleBasisLeg:
		if effector.Side() == "R" {
			return m.LegLengthR
		}
		return m.LegLengthL
	default:
		switch effector {
		case RoleHandL, RoleForearmL, RoleUpperArmL:
			return m.ArmLengthL
		case RoleHandR, RoleForearmR, RoleUpperArmR:
			return m.ArmLengthR
		case RoleFootL, RoleShinL, RoleThighL:
			return m.LegLengthL
		case RoleFootR, RoleShinR, RoleThighR:
			return m.LegLengthR
		default:
			return m.TorsoHeight
		}
	}
}

// RetargetClip adapts a normalized semantic MotionClipIR onto target's bone
// hierarchy and proportions, clamping IK targets strictly within
// maxReachRatio * (L1 + L2) and enforcing FootLocks via compensating root Y
// shifts and leg IK pinning.
func RetargetClip(ir *MotionClipIR, target *skeleton.Skeleton, opts RetargetOptions) (*RetargetResult, error) {
	if err := ir.Validate(); err != nil {
		return nil, err
	}
	if target == nil {
		return nil, errors.New("retarget: target skeleton is nil")
	}
	if err := target.Validate(); err != nil {
		return nil, fmt.Errorf("retarget: invalid target skeleton: %w", err)
	}

	metrics, err := AnalyzeSkeleton(target, opts.RoleOverrides)
	if err != nil {
		return nil, err
	}
	bindPose, err := skeleton.EvalBindPose(target)
	if err != nil {
		return nil, fmt.Errorf("retarget: eval bind pose: %w", err)
	}

	maxReach := opts.MaxReachRatio
	if maxReach <= 0 {
		maxReach = defaultMaxReachRatio
	}
	if maxReach > 1.0 {
		maxReach = 1.0
	}
	enforceFootLocks := opts.EnforceFootLocks == nil || *opts.EnforceFootLocks
	bakeMissingIK := opts.BakeMissingIKToFK == nil || *opts.BakeMissingIKToFK
	sampleFPS := opts.SampleFPS
	if sampleFPS <= 0 {
		sampleFPS = defaultSampleFPS
	}
	rotScale := opts.RotationScale
	if rotScale <= 0 {
		rotScale = 1.0
	}
	transScale := opts.TranslationScale
	if transScale <= 0 {
		transScale = 1.0
	}

	// Match target IK constraints to semantic effector roles.
	roleToIK := matchTargetIKConstraints(target, metrics, opts.RoleOverrides)

	// Build parent-local inverse linear transform for every target bone so
	// world-space root/pelvis deltas convert cleanly into parent-local coords.
	boneByName := make(map[string]skeleton.Bone, len(target.Bones))
	for _, b := range target.Bones {
		boneByName[b.Name] = b
	}
	worldDeltaToLocal := func(boneName string, worldDX, worldDY float64) (float64, float64) {
		b := boneByName[boneName]
		if b.Parent == "" {
			return worldDX, worldDY
		}
		pw := bindPose.Bones[b.Parent]
		inv, invErr := pw.World.Invert()
		if invErr != nil {
			return worldDX, worldDY
		}
		v := inv.TransformVector([2]float64{worldDX, worldDY})
		return v[0], v[1]
	}

	// Collect mapped & unmapped roles referenced by the IR clip.
	mappedSet := make(map[BoneRole]struct{})
	unmappedSet := make(map[BoneRole]struct{})
	recordRole := func(r BoneRole) {
		if !r.IsKnown() {
			return
		}
		if _, ok := metrics.RoleToBone[r]; ok {
			mappedSet[r] = struct{}{}
			return
		}
		if _, ok := roleToIK[r]; ok {
			mappedSet[r] = struct{}{}
			return
		}
		if _, ok := limbChainForEffector(r, metrics.RoleToBone); ok {
			mappedSet[r] = struct{}{}
			return
		}
		unmappedSet[r] = struct{}{}
	}
	for _, bt := range ir.BoneTracks {
		recordRole(bt.Role)
	}
	for _, it := range ir.IKTracks {
		recordRole(it.EffectorRole)
	}
	for _, fl := range ir.FootLocks {
		recordRole(fl.FootRole)
	}

	mappedRoles := sortedRoles(mappedSet)
	unmappedRoles := sortedRoles(unmappedSet)

	clip := &skeleton.Clip{
		Name:       ir.Name,
		Duration:   ir.Duration,
		Loop:       ir.Loop,
		BoneTracks: make(map[string][]skeleton.BoneKeyframe),
	}

	// Pass 1: Retarget FK bone tracks.
	for _, bt := range ir.BoneTracks {
		boneName, ok := metrics.RoleToBone[bt.Role]
		if !ok || len(bt.Keys) == 0 {
			continue
		}
		sortedKeys := sortedBoneKeysIR(bt.Keys)
		outKeys := make([]skeleton.BoneKeyframe, 0, len(sortedKeys))
		for _, k := range sortedKeys {
			worldDX := k.NormDX * metrics.TorsoHeight * transScale
			worldDY := k.NormDY * metrics.TorsoHeight * transScale * metrics.UpSign
			locDX, locDY := worldDeltaToLocal(boneName, worldDX, worldDY)

			sx := k.ScaleX
			if sx == 0 {
				sx = 1
			}
			sy := k.ScaleY
			if sy == 0 {
				sy = 1
			}
			outKeys = append(outKeys, skeleton.BoneKeyframe{
				Time: k.Time,
				Transform: skeleton.BoneTransform{
					X:           locDX,
					Y:           locDY,
					RotationDeg: k.DeltaRotDeg * rotScale * metrics.UpSign,
					ScaleX:      sx,
					ScaleY:      sy,
				},
				Interp: k.Interp,
				Curve:  cloneCurve(k.Curve),
			})
		}
		clip.BoneTracks[boneName] = outKeys
	}

	// Copy semantic ParamTracks to both RetargetResult and skeleton.Clip.
	var resParams map[string][]ParamKeyIR
	if len(ir.ParamTracks) > 0 {
		resParams = make(map[string][]ParamKeyIR, len(ir.ParamTracks))
		clip.ParamTracks = make(map[string][]skeleton.ParamKeyframe, len(ir.ParamTracks))
		for pname, keys := range ir.ParamTracks {
			sorted := sortedParamKeysIR(keys)
			irCopy := make([]ParamKeyIR, len(sorted))
			skCopy := make([]skeleton.ParamKeyframe, len(sorted))
			for i, k := range sorted {
				k.Curve = cloneCurve(k.Curve)
				irCopy[i] = k
				skCopy[i] = skeleton.ParamKeyframe{
					Time:   k.Time,
					Value:  k.Value,
					Interp: k.Interp,
					Curve:  cloneCurve(k.Curve),
				}
			}
			resParams[pname] = irCopy
			clip.ParamTracks[pname] = skCopy
		}
	}

	res := &RetargetResult{
		Clip:          clip,
		ParamTracks:   resParams,
		Metrics:       metrics,
		MappedRoles:   mappedRoles,
		UnmappedRoles: unmappedRoles,
	}

	hasActiveFootLocks := enforceFootLocks && len(ir.FootLocks) > 0
	if len(ir.IKTracks) == 0 && !hasActiveFootLocks {
		return res, nil
	}

	// Build unified deterministic sample timeline.
	times := buildSampleTimeline(ir, sampleFPS)

	// Index IR IK tracks by EffectorRole.
	irIKByRole := make(map[BoneRole]IKTrackIR, len(ir.IKTracks))
	effectorOrder := make([]BoneRole, 0, len(ir.IKTracks)+2)
	addEffector := func(r BoneRole) {
		if !slices.Contains(effectorOrder, r) {
			effectorOrder = append(effectorOrder, r)
		}
	}
	for _, it := range ir.IKTracks {
		irIKByRole[it.EffectorRole] = it
		addEffector(it.EffectorRole)
	}
	if hasActiveFootLocks {
		for _, fl := range ir.FootLocks {
			addEffector(fl.FootRole)
		}
	}

	// Choose the bone to receive vertical foot-lock root compensation.
	rootShiftBone := selectRootShiftBone(target, metrics, bindPose.Order)

	// Helper: evaluate current clip FK pose at time t.
	evalCurrentFK := func(t float64) (*skeleton.Pose, skeleton.ClipEvalResult, error) {
		workSkel := *target
		workSkel.Clips = []skeleton.Clip{*clip}
		eval := skeleton.EvaluateClipsFull(&workSkel, []skeleton.TrackState{{
			ClipName: clip.Name,
			Time:     t,
			Weight:   1.0,
			Loop:     skeleton.Bool(false),
			Blend:    skeleton.BlendOverride,
		}})
		pose, pErr := skeleton.EvalFK(target, eval.BoneOverrides)
		return pose, eval, pErr
	}

	// Pass 2: FootLock compensating root Y shift.
	// Guarantee locked feet stay reachable within safeReach * (L1 + L2) (strictly
	// below maxReach) so leg IK pins feet cleanly at GroundY without singularity pops.
	if hasActiveFootLocks && rootShiftBone != "" {
		safeReach := maxReach * 0.99
		if safeReach <= 0 {
			safeReach = 0.97
		}
		rootKeys := make([]skeleton.BoneKeyframe, 0, len(times))
		anyAdjusted := false

		for _, t := range times {
			poseFK, eval, fkErr := evalCurrentFK(t)
			if fkErr != nil {
				return nil, fmt.Errorf("retarget: fk eval at t=%g: %w", t, fkErr)
			}

			baseRoot := eval.BoneOverrides[rootShiftBone]
			if baseRoot.ScaleX == 0 {
				baseRoot.ScaleX = 1
			}
			if baseRoot.ScaleY == 0 {
				baseRoot.ScaleY = 1
			}

			// Determine required world Y shift at time t across all locked feet.
			needDrop := 0.0
			pureFKShift := 0.0
			hasPureFKShift := false
			hasLegSolver := false

			for _, fRole := range []BoneRole{RoleFootL, RoleFootR} {
				w := footLockWeight(ir.FootLocks, fRole, t)
				if w <= 0 {
					continue
				}
				shinRole := RoleShinL
				if fRole == RoleFootR {
					shinRole = RoleShinR
				}
				curAnkle, hasAnkle := footAnklePos(poseFK, metrics.RoleToBone, fRole, shinRole)
				if !hasAnkle {
					continue
				}
				desiredY := metrics.GroundY + metrics.footAnkleHeight(fRole)*metrics.UpSign

				// Compute unconstrained foot target X/Y at time t.
				rawX, rawY := curAnkle[0], curAnkle[1]
				if it, hasIT := irIKByRole[fRole]; hasIT {
					normX, normY, _, _ := sampleIKTrackIR(it, t)
					anchorPos := resolveAnchorPos(poseFK, it, metrics.RoleToBone, fRole)
					scale := metrics.resolveScale(it.ScaleBasis, fRole)
					rawX = anchorPos[0] + normX*scale
					rawY = anchorPos[1] + normY*scale*metrics.UpSign
				} else if bindX, ok := metrics.footBindX(fRole); ok {
					rawX = lerp(curAnkle[0], bindX, w)
				}
				targetY := lerp(rawY, desiredY, w)
				targetX := rawX

				chain, hasChain := resolveEffectorChain(fRole, roleToIK, metrics.RoleToBone)
				_, hasIKConstraint := roleToIK[fRole]
				if hasChain && (hasIKConstraint || bakeMissingIK) {
					hasLegSolver = true
					hipPos := poseFK.Bones[chain[0]].Origin
					legReach := chainTotalLength(poseFK, chain)
					if legReach <= 1e-6 {
						continue
					}
					maxR := safeReach * legReach
					dx := targetX - hipPos[0]
					if math.Abs(dx) > maxR*0.95 {
						dx = math.Copysign(maxR*0.95, dx)
					}
					maxVert := math.Sqrt(math.Max(0, maxR*maxR-dx*dx))
					curVert := (hipPos[1] - targetY) * metrics.UpSign
					if curVert > maxVert {
						drop := curVert - maxVert
						if drop > needDrop {
							needDrop = drop
						}
					}
				} else {
					// Pure FK fallback: shift root directly to land foot at targetY.
					shift := targetY - curAnkle[1]
					if !hasPureFKShift || (shift-pureFKShift)*metrics.UpSign < 0 {
						pureFKShift = shift
						hasPureFKShift = true
					}
				}
			}

			worldShiftY := 0.0
			if hasLegSolver && needDrop > 1e-6 {
				worldShiftY = -needDrop * metrics.UpSign
				anyAdjusted = true
				res.FootLockAdjustments++
			} else if !hasLegSolver && hasPureFKShift && math.Abs(pureFKShift) > 1e-6 {
				worldShiftY = pureFKShift
				anyAdjusted = true
				res.FootLockAdjustments++
			}

			locDX, locDY := worldDeltaToLocal(rootShiftBone, 0, worldShiftY)
			adj := baseRoot
			adj.X += locDX
			adj.Y += locDY
			rootKeys = append(rootKeys, skeleton.BoneKeyframe{
				Time:      t,
				Transform: adj,
				Interp:    skeleton.InterpLinear,
			})
		}

		if anyAdjusted {
			clip.BoneTracks[rootShiftBone] = rootKeys
		}
	}

	// Pass 3: Retarget IKTracks & FootLock leg pinning with strict reach clamping.
	if len(clip.IKTracks) == 0 && len(roleToIK) > 0 {
		clip.IKTracks = make(map[string][]skeleton.IKKeyframe)
	}

	// Track any baked FK rotations for missing IK constraints or foot leveling.
	bakedBoneKeys := make(map[string][]skeleton.BoneKeyframe)

	for _, effRole := range effectorOrder {
		it, hasIRTrack := irIKByRole[effRole]
		isFoot := effRole == RoleFootL || effRole == RoleFootR
		hasLockForRole := hasActiveFootLocks && isFoot && hasAnyFootLock(ir.FootLocks, effRole)
		if !hasIRTrack && !hasLockForRole {
			continue
		}

		ikConstraint, hasTargetIK := roleToIK[effRole]
		chain, hasChain := resolveEffectorChain(effRole, roleToIK, metrics.RoleToBone)
		if !hasChain {
			continue
		}
		if !hasTargetIK && !bakeMissingIK {
			continue
		}

		var outIKKeys []skeleton.IKKeyframe
		if hasTargetIK {
			outIKKeys = make([]skeleton.IKKeyframe, 0, len(times))
		}

		footBoneName := ""
		if isFoot {
			footBoneName = metrics.RoleToBone[effRole]
		}
		_, hasExplicitFootTrack := clip.BoneTracks[footBoneName]

		for _, t := range times {
			poseFK, eval, fkErr := evalCurrentFK(t)
			if fkErr != nil {
				return nil, fmt.Errorf("retarget: fk eval pass3 at t=%g: %w", t, fkErr)
			}

			chainRoot := poseFK.Bones[chain[0]].Origin
			totalReach, minReach := chainReachBounds(poseFK, chain)
			if totalReach <= 1e-6 {
				continue
			}

			var tx, ty, mix float64
			var bendPtr *bool

			if hasIRTrack {
				normX, normY, sampledMix, sampledBend := sampleIKTrackIR(it, t)
				anchorPos := resolveAnchorPos(poseFK, it, metrics.RoleToBone, effRole)
				scale := metrics.resolveScale(it.ScaleBasis, effRole)
				tx = anchorPos[0] + normX*scale
				ty = anchorPos[1] + normY*scale*metrics.UpSign
				mix = clamp(sampledMix, 0, 1)
				if sampledBend != nil {
					b := *sampledBend
					if metrics.UpSign < 0 {
						b = !b
					}
					bendPtr = &b
				}
			} else {
				// Foot-lock-only track: start from current FK ankle pose with mix=0 when unlocked.
				lastBW := poseFK.Bones[chain[len(chain)-1]]
				tx, ty = lastBW.Tip[0], lastBW.Tip[1]
				mix = 0
			}

			lockW := 0.0
			if hasLockForRole {
				lockW = footLockWeight(ir.FootLocks, effRole, t)
				if lockW > 0 {
					desiredY := metrics.GroundY + metrics.footAnkleHeight(effRole)*metrics.UpSign
					if !hasIRTrack {
						if bindX, ok := metrics.footBindX(effRole); ok {
							tx = lerp(tx, bindX, lockW)
						}
					}
					ty = lerp(ty, desiredY, lockW)
					if lockW > mix {
						mix = lockW
					}
				}
			}

			// Clamp target strictly within [minReach, maxReach * totalReach] of chainRoot
			// to prevent full-extension and zero-distance singularity pops.
			maxDist := maxReach * totalReach * (1.0 - 1e-9)
			if minReach >= maxDist {
				minReach = maxDist * 0.1
			}
			vx := tx - chainRoot[0]
			vy := ty - chainRoot[1]
			dist := math.Hypot(vx, vy)
			if dist > maxDist {
				s := maxDist / dist
				tx = chainRoot[0] + vx*s
				ty = chainRoot[1] + vy*s
				res.ClampedIKCount++
			} else if dist < minReach {
				if dist < 1e-9 {
					// Push along rest-pose chain direction.
					bindTip := bindPose.Bones[chain[len(chain)-1]].Tip
					bindRoot := bindPose.Bones[chain[0]].Origin
					dx, dy := bindTip[0]-bindRoot[0], bindTip[1]-bindRoot[1]
					d := math.Hypot(dx, dy)
					if d < 1e-9 {
						dx, dy, d = 0, -metrics.UpSign, 1
					}
					tx = chainRoot[0] + (dx/d)*minReach
					ty = chainRoot[1] + (dy/d)*minReach
				} else {
					s := minReach / dist
					tx = chainRoot[0] + vx*s
					ty = chainRoot[1] + vy*s
				}
			}

			if hasTargetIK {
				outIKKeys = append(outIKKeys, skeleton.IKKeyframe{
					Time:         t,
					TargetX:      tx,
					TargetY:      ty,
					Mix:          skeleton.Float64(mix),
					BendPositive: bendPtr,
					Interp:       skeleton.InterpLinear,
				})
			}

			// Solve temporary IK on poseFK when we either need to bake missing IK
			// into FK tracks OR counter-rotate a locked child foot bone to stay flat.
			needTempSolve := (!hasTargetIK && bakeMissingIK && mix > 0) ||
				(lockW > 0 && footBoneName != "" && !hasExplicitFootTrack && boneByName[footBoneName].InheritsRotation())
			if needTempSolve {
				tempIK := ikConstraint
				if !hasTargetIK {
					tempIK = skeleton.IKConstraint{
						Name:         "__retarget_tmp",
						Bones:        chain,
						BendPositive: defaultBendPositive(effRole, metrics.UpSign),
						Mix:          mix,
					}
				} else {
					tempIK.Mix = mix
					if bendPtr != nil {
						tempIK.BendPositive = *bendPtr
					}
				}
				tempSkel := *target
				tempSkel.IK = []skeleton.IKConstraint{tempIK}
				if err := skeleton.SolveIK(&tempSkel, poseFK, map[string][2]float64{tempIK.Name: {tx, ty}}); err != nil {
					return nil, fmt.Errorf("retarget: solve temp IK for %q at t=%g: %w", effRole, t, err)
				}

				if !hasTargetIK && bakeMissingIK {
					for _, bn := range chain {
						rest := boneByName[bn]
						bw := poseFK.Bones[bn]
						baseTr := eval.BoneOverrides[bn]
						if baseTr.ScaleX == 0 {
							baseTr.ScaleX = 1
						}
						if baseTr.ScaleY == 0 {
							baseTr.ScaleY = 1
						}
						baseTr.RotationDeg = wrapAngleDeg(bw.Local.RotationDeg - rest.RotationDeg)
						bakedBoneKeys[bn] = append(bakedBoneKeys[bn], skeleton.BoneKeyframe{
							Time:      t,
							Transform: baseTr,
							Interp:    skeleton.InterpLinear,
						})
					}
				}

				// Keep locked foot bone level with GroundY so toe stays flat on floor.
				if lockW > 0 && footBoneName != "" && !hasExplicitFootTrack {
					fb := boneByName[footBoneName]
					if fb.Parent != "" && fb.InheritsRotation() {
						parentRot := poseFK.Bones[fb.Parent].WorldRot
						desiredWorldRot := bindPose.Bones[footBoneName].WorldRot
						desiredLocalDeg := wrapAngleDeg((desiredWorldRot - parentRot) * radToDeg)
						deltaDeg := wrapAngleDeg(desiredLocalDeg - fb.RotationDeg)
						bakedBoneKeys[footBoneName] = append(bakedBoneKeys[footBoneName], skeleton.BoneKeyframe{
							Time: t,
							Transform: skeleton.BoneTransform{
								RotationDeg: deltaDeg * lockW,
								ScaleX:      1,
								ScaleY:      1,
							},
							Interp: skeleton.InterpLinear,
						})
					}
				}
			} else if !hasTargetIK && bakeMissingIK {
				// Record unlocked FK keyframes on the same timeline so blend stays smooth.
				for _, bn := range chain {
					baseTr := eval.BoneOverrides[bn]
					if baseTr.ScaleX == 0 {
						baseTr.ScaleX = 1
					}
					if baseTr.ScaleY == 0 {
						baseTr.ScaleY = 1
					}
					bakedBoneKeys[bn] = append(bakedBoneKeys[bn], skeleton.BoneKeyframe{
						Time:      t,
						Transform: baseTr,
						Interp:    skeleton.InterpLinear,
					})
				}
			} else if hasLockForRole && footBoneName != "" && !hasExplicitFootTrack && boneByName[footBoneName].InheritsRotation() {
				// Unlocked foot returns cleanly to rest delta 0.
				bakedBoneKeys[footBoneName] = append(bakedBoneKeys[footBoneName], skeleton.BoneKeyframe{
					Time: t,
					Transform: skeleton.BoneTransform{
						RotationDeg: 0,
						ScaleX:      1,
						ScaleY:      1,
					},
					Interp: skeleton.InterpLinear,
				})
			}
		}

		if hasTargetIK && len(outIKKeys) > 0 {
			clip.IKTracks[ikConstraint.Name] = outIKKeys
		}
	}

	// Merge any baked FK bone tracks (unwrap consecutive rotations to prevent 360 jumps).
	for bn, keys := range bakedBoneKeys {
		if len(keys) == 0 {
			continue
		}
		for i := 1; i < len(keys); i++ {
			keys[i].Transform.RotationDeg = unwrapAngleDeg(keys[i-1].Transform.RotationDeg, keys[i].Transform.RotationDeg)
		}
		clip.BoneTracks[bn] = keys
	}

	if len(clip.IKTracks) == 0 {
		clip.IKTracks = nil
	}

	return res, nil
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func matchTargetIKConstraints(s *skeleton.Skeleton, m *RigMetrics, overrides map[string]BoneRole) map[BoneRole]skeleton.IKConstraint {
	out := make(map[BoneRole]skeleton.IKConstraint, len(s.IK))
	for _, ik := range s.IK {
		if len(ik.Bones) < 2 {
			continue
		}
		eff := effectorRoleForIK(ik, m, overrides)
		if eff.IsKnown() {
			if _, exists := out[eff]; !exists {
				out[eff] = ik
			}
		}
	}
	return out
}

func effectorRoleForIK(ik skeleton.IKConstraint, m *RigMetrics, overrides map[string]BoneRole) BoneRole {
	if len(ik.Bones) > 0 {
		leaf := ik.Bones[len(ik.Bones)-1]
		switch m.BoneToRole[leaf] {
		case RoleForearmL, RoleHandL:
			return RoleHandL
		case RoleForearmR, RoleHandR:
			return RoleHandR
		case RoleShinL, RoleFootL:
			return RoleFootL
		case RoleShinR, RoleFootR:
			return RoleFootR
		}
		root := ik.Bones[0]
		switch m.BoneToRole[root] {
		case RoleUpperArmL:
			return RoleHandL
		case RoleUpperArmR:
			return RoleHandR
		case RoleThighL:
			return RoleFootL
		case RoleThighR:
			return RoleFootR
		}
	}
	role := ClassifyBoneRole(ik.Name, overrides)
	switch role {
	case RoleUpperArmL, RoleForearmL, RoleHandL:
		return RoleHandL
	case RoleUpperArmR, RoleForearmR, RoleHandR:
		return RoleHandR
	case RoleThighL, RoleShinL, RoleFootL:
		return RoleFootL
	case RoleThighR, RoleShinR, RoleFootR:
		return RoleFootR
	}
	return RoleUnknown
}

func limbChainForEffector(eff BoneRole, roleToBone map[BoneRole]string) ([]string, bool) {
	var r1, r2 BoneRole
	switch eff {
	case RoleHandL, RoleForearmL:
		r1, r2 = RoleUpperArmL, RoleForearmL
	case RoleHandR, RoleForearmR:
		r1, r2 = RoleUpperArmR, RoleForearmR
	case RoleFootL, RoleShinL:
		r1, r2 = RoleThighL, RoleShinL
	case RoleFootR, RoleShinR:
		r1, r2 = RoleThighR, RoleShinR
	default:
		return nil, false
	}
	b1, ok1 := roleToBone[r1]
	b2, ok2 := roleToBone[r2]
	if !ok1 || !ok2 {
		return nil, false
	}
	return []string{b1, b2}, true
}

func resolveEffectorChain(eff BoneRole, roleToIK map[BoneRole]skeleton.IKConstraint, roleToBone map[BoneRole]string) ([]string, bool) {
	if ik, ok := roleToIK[eff]; ok && len(ik.Bones) >= 2 {
		return ik.Bones, true
	}
	return limbChainForEffector(eff, roleToBone)
}

func resolveAnchorPos(pose *skeleton.Pose, it IKTrackIR, roleToBone map[BoneRole]string, eff BoneRole) [2]float64 {
	anchor := it.AnchorRole
	if anchor == "" {
		switch eff {
		case RoleHandL, RoleForearmL:
			anchor = RoleUpperArmL
		case RoleHandR, RoleForearmR:
			anchor = RoleUpperArmR
		case RoleFootL, RoleShinL:
			anchor = RoleThighL
		case RoleFootR, RoleShinR:
			anchor = RoleThighR
		default:
			anchor = RoleRoot
		}
	}
	if bn, ok := roleToBone[anchor]; ok {
		return pose.Bones[bn].Origin
	}
	// Graceful anchor fallback chain.
	fallbacks := []BoneRole{RoleChest, RoleSpine, RolePelvis, RoleRoot}
	switch anchor {
	case RoleShoulderL:
		fallbacks = []BoneRole{RoleUpperArmL, RoleChest, RoleSpine, RoleRoot}
	case RoleShoulderR:
		fallbacks = []BoneRole{RoleUpperArmR, RoleChest, RoleSpine, RoleRoot}
	case RoleUpperArmL:
		fallbacks = []BoneRole{RoleShoulderL, RoleChest, RoleSpine, RoleRoot}
	case RoleUpperArmR:
		fallbacks = []BoneRole{RoleShoulderR, RoleChest, RoleSpine, RoleRoot}
	case RoleThighL, RoleThighR:
		fallbacks = []BoneRole{RolePelvis, RoleRoot}
	}
	for _, fb := range fallbacks {
		if bn, ok := roleToBone[fb]; ok {
			return pose.Bones[bn].Origin
		}
	}
	if len(pose.Order) > 0 {
		return pose.Bones[pose.Order[0]].Origin
	}
	return [2]float64{}
}

func chainTotalLength(pose *skeleton.Pose, chain []string) float64 {
	total, _ := chainReachBounds(pose, chain)
	return total
}

func chainReachBounds(pose *skeleton.Pose, chain []string) (totalReach, minReach float64) {
	n := len(chain)
	if n < 2 {
		return 0, 0
	}
	if n == 2 {
		bw1 := pose.Bones[chain[0]]
		bw2 := pose.Bones[chain[1]]
		l1 := vecDist(bw1.Origin, bw2.Origin)
		l2 := vecDist(bw2.Origin, bw2.Tip)
		totalReach = l1 + l2
		minReach = math.Abs(l1-l2) + 0.02*totalReach
		return totalReach, minReach
	}
	var longest float64
	for i := 0; i < n; i++ {
		bw := pose.Bones[chain[i]]
		var seg float64
		if i+1 < n {
			seg = vecDist(bw.Origin, pose.Bones[chain[i+1]].Origin)
		} else {
			seg = vecDist(bw.Origin, bw.Tip)
		}
		totalReach += seg
		if seg > longest {
			longest = seg
		}
	}
	minReach = math.Max(0, 2*longest-totalReach) + 0.02*totalReach
	return totalReach, minReach
}

func selectRootShiftBone(s *skeleton.Skeleton, m *RigMetrics, topoOrder []string) string {
	if bn, ok := m.RoleToBone[RoleRoot]; ok {
		return bn
	}
	if bn, ok := m.RoleToBone[RolePelvis]; ok {
		return bn
	}
	if len(topoOrder) > 0 {
		return topoOrder[0]
	}
	if len(s.Bones) > 0 {
		return s.Bones[0].Name
	}
	return ""
}

func defaultBendPositive(eff BoneRole, upSign float64) bool {
	// Natural default bend directions in Y-up space, flipped for Y-down.
	bendYUp := true
	switch eff {
	case RoleHandL:
		bendYUp = false
	case RoleHandR:
		bendYUp = true
	case RoleFootL, RoleFootR:
		bendYUp = false
	}
	if upSign < 0 {
		return !bendYUp
	}
	return bendYUp
}

func buildSampleTimeline(ir *MotionClipIR, sampleFPS float64) []float64 {
	raw := []float64{0}
	if ir.Duration > 0 {
		raw = append(raw, ir.Duration)
		step := 1.0 / sampleFPS
		n := int(math.Ceil(ir.Duration * sampleFPS))
		for i := 1; i < n; i++ {
			t := float64(i) * step
			if t < ir.Duration {
				raw = append(raw, t)
			}
		}
	}
	for _, bt := range ir.BoneTracks {
		for _, k := range bt.Keys {
			if k.Time >= 0 && k.Time <= ir.Duration+timeDedupEps {
				raw = append(raw, clamp(k.Time, 0, ir.Duration))
			}
		}
	}
	for _, it := range ir.IKTracks {
		for _, k := range it.Keys {
			if k.Time >= 0 && k.Time <= ir.Duration+timeDedupEps {
				raw = append(raw, clamp(k.Time, 0, ir.Duration))
			}
		}
	}
	for _, fl := range ir.FootLocks {
		for _, t := range []float64{fl.StartTime, fl.EndTime, fl.StartTime + fl.BlendIn, fl.EndTime - fl.BlendOut} {
			if t >= 0 && t <= ir.Duration+timeDedupEps {
				raw = append(raw, clamp(t, 0, ir.Duration))
			}
		}
	}
	sort.Float64s(raw)
	out := make([]float64, 0, len(raw))
	for _, t := range raw {
		if len(out) == 0 || t-out[len(out)-1] > timeDedupEps {
			out = append(out, t)
		}
	}
	return out
}

func hasAnyFootLock(locks []FootLockInterval, role BoneRole) bool {
	for _, fl := range locks {
		if fl.FootRole == role {
			return true
		}
	}
	return false
}

func footLockWeight(locks []FootLockInterval, role BoneRole, t float64) float64 {
	maxW := 0.0
	for _, fl := range locks {
		if fl.FootRole != role {
			continue
		}
		if t < fl.StartTime-timeDedupEps || t > fl.EndTime+timeDedupEps {
			continue
		}
		w := 1.0
		if fl.BlendIn > 1e-9 && t < fl.StartTime+fl.BlendIn {
			u := clamp((t-fl.StartTime)/fl.BlendIn, 0, 1)
			w = math.Min(w, smoothstep(u))
		}
		if fl.BlendOut > 1e-9 && t > fl.EndTime-fl.BlendOut {
			u := clamp((fl.EndTime-t)/fl.BlendOut, 0, 1)
			w = math.Min(w, smoothstep(u))
		}
		if w > maxW {
			maxW = w
		}
	}
	return maxW
}

func sampleIKTrackIR(it IKTrackIR, t float64) (normX, normY, mix float64, bend *bool) {
	if len(it.Keys) == 0 {
		return 0, 0, 0, it.BendPositive
	}
	sorted := sortedIKKeysIR(it.Keys)
	if t <= sorted[0].Time {
		k := sorted[0]
		b := k.BendPositive
		if b == nil {
			b = it.BendPositive
		}
		return k.NormX, k.NormY, k.Mix, b
	}
	last := sorted[len(sorted)-1]
	if t >= last.Time {
		b := last.BendPositive
		if b == nil {
			b = it.BendPositive
		}
		return last.NormX, last.NormY, last.Mix, b
	}
	idx := sort.Search(len(sorted), func(i int) bool { return sorted[i].Time > t }) - 1
	k0, k1 := sorted[idx], sorted[idx+1]
	span := k1.Time - k0.Time
	var f float64
	if span > 1e-12 {
		f = evalInterpFactor((t-k0.Time)/span, k0.Interp, k0.Curve)
	}
	b := k0.BendPositive
	if b == nil {
		b = it.BendPositive
	}
	return lerp(k0.NormX, k1.NormX, f), lerp(k0.NormY, k1.NormY, f), lerp(k0.Mix, k1.Mix, f), b
}

func sortedBoneKeysIR(keys []BoneKeyIR) []BoneKeyIR {
	if sort.SliceIsSorted(keys, func(i, j int) bool { return keys[i].Time < keys[j].Time }) {
		return keys
	}
	cp := append([]BoneKeyIR(nil), keys...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Time < cp[j].Time })
	return cp
}

func sortedIKKeysIR(keys []IKKeyIR) []IKKeyIR {
	if sort.SliceIsSorted(keys, func(i, j int) bool { return keys[i].Time < keys[j].Time }) {
		return keys
	}
	cp := append([]IKKeyIR(nil), keys...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Time < cp[j].Time })
	return cp
}

func sortedParamKeysIR(keys []ParamKeyIR) []ParamKeyIR {
	if sort.SliceIsSorted(keys, func(i, j int) bool { return keys[i].Time < keys[j].Time }) {
		return keys
	}
	cp := append([]ParamKeyIR(nil), keys...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Time < cp[j].Time })
	return cp
}

func sortedRoles(set map[BoneRole]struct{}) []BoneRole {
	if len(set) == 0 {
		return nil
	}
	out := make([]BoneRole, 0, len(set))
	for r := range set {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

func vecDist(a, b [2]float64) float64 {
	return math.Hypot(b[0]-a[0], b[1]-a[1])
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func smoothstep(u float64) float64 {
	u = clamp(u, 0, 1)
	return u * u * (3 - 2*u)
}

func wrapAngleDeg(deg float64) float64 {
	d := math.Mod(deg+180.0, 360.0)
	if d < 0 {
		d += 360.0
	}
	return d - 180.0
}

func unwrapAngleDeg(prev, cur float64) float64 {
	return prev + wrapAngleDeg(cur-prev)
}

func evalInterpFactor(u float64, mode skeleton.InterpMode, curve *skeleton.CubicCurve) float64 {
	u = clamp(u, 0, 1)
	switch mode {
	case skeleton.InterpStepped:
		if u >= 1 {
			return 1
		}
		return 0
	case skeleton.InterpCubic:
		if curve == nil {
			return smoothstep(u)
		}
		return evalCubicBezierTiming(u, curve.CX1, curve.CY1, curve.CX2, curve.CY2)
	default:
		return u
	}
}

func evalCubicBezierTiming(u, cx1, cy1, cx2, cy2 float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	bezier := func(s, p1, p2 float64) float64 {
		inv := 1 - s
		return 3*inv*inv*s*p1 + 3*inv*s*s*p2 + s*s*s
	}
	bezierDeriv := func(s, p1, p2 float64) float64 {
		inv := 1 - s
		return 3*inv*inv*p1 + 6*inv*s*(p2-p1) + 3*s*s*(1-p2)
	}
	lo, hi := 0.0, 1.0
	s := u
	for i := 0; i < 12; i++ {
		x := bezier(s, cx1, cx2)
		diff := x - u
		if math.Abs(diff) < 1e-7 {
			break
		}
		if diff < 0 {
			lo = s
		} else {
			hi = s
		}
		dx := bezierDeriv(s, cx1, cx2)
		if math.Abs(dx) > 1e-6 {
			next := s - diff/dx
			if next > lo && next < hi {
				s = next
				continue
			}
		}
		s = 0.5 * (lo + hi)
	}
	return bezier(s, cy1, cy2)
}
