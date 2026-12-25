package skeleton

import (
	"errors"
	"fmt"
	"math"
)

// FootContactTarget pins a leg IK chain's tip to a world-space ground position.
type FootContactTarget struct {
	IKName string     `json:"ik_name"`
	Target [2]float64 `json:"target"`
	Weight float64    `json:"weight,omitempty"` // default 1.0
}

// EffectorTarget pulls an arm/limb IK chain toward a world-space target.
type EffectorTarget struct {
	IKName string     `json:"ik_name"`
	Target [2]float64 `json:"target"`
	Weight float64    `json:"weight,omitempty"` // default 1.0
}

// FullBodyIKRequest describes a coordinated multi-target full-body pose solve:
// pinned feet, center-of-mass balance, hand reach targets, and optional head gaze.
type FullBodyIKRequest struct {
	PelvisBone    string              `json:"pelvis_bone,omitempty"`
	FootLocks     []FootContactTarget `json:"foot_locks,omitempty"`
	HandTargets   []EffectorTarget    `json:"hand_targets,omitempty"`
	GazeTarget    *[2]float64         `json:"gaze_target,omitempty"`
	HeadBone      string              `json:"head_bone,omitempty"`
	BalanceCoM    bool                `json:"balance_com,omitempty"`
	CoMTargetX    *float64            `json:"com_target_x,omitempty"`
	MaxIterations int                 `json:"max_iterations,omitempty"`
	TolerancePx   float64             `json:"tolerance_px,omitempty"`
}

// FullBodyIKReport reports residual tracking errors, CoM balance, and solved
// local bone transforms (full TRS, including pelvis root translation).
type FullBodyIKReport struct {
	Iterations     int                      `json:"iterations"`
	Converged      bool                     `json:"converged"`
	MaxFootDriftPx float64                  `json:"max_foot_drift_px"`
	MaxHandErrorPx float64                  `json:"max_hand_error_px"`
	PelvisDelta    [2]float64               `json:"pelvis_delta"`
	CoMPosition    [2]float64               `json:"com_position"`
	CoMBalanced    bool                     `json:"com_balanced"`
	BoneTransforms map[string]BoneTransform `json:"bone_transforms"`
}

// FullBodyIKKeyframe pairs a timestamp with a FullBodyIKRequest for clip baking.
type FullBodyIKKeyframe struct {
	Time    float64           `json:"time"`
	Request FullBodyIKRequest `json:"request"`
}

func findIKByName(s *Skeleton, name string) (IKConstraint, bool) {
	for _, ik := range s.IK {
		if ik.Name == name {
			return ik, true
		}
	}
	return IKConstraint{}, false
}

func chainMaxReach(pose *Pose, bones []string) float64 {
	var total float64
	for _, bn := range bones {
		if bw, ok := pose.Bones[bn]; ok {
			total += vecDist(bw.Origin, bw.Tip)
		}
	}
	return total
}

func computePoseCoM(pose *Pose) [2]float64 {
	if pose == nil || len(pose.Order) == 0 {
		return [2]float64{}
	}
	var sx, sy, wSum float64
	for _, bn := range pose.Order {
		bw := pose.Bones[bn]
		w := 1.0 + vecDist(bw.Origin, bw.Tip)*0.02
		sx += 0.5 * (bw.Origin[0] + bw.Tip[0]) * w
		sy += 0.5 * (bw.Origin[1] + bw.Tip[1]) * w
		wSum += w
	}
	if wSum <= 0 {
		return [2]float64{}
	}
	return [2]float64{sx / wSum, sy / wSum}
}

func solveSingleConstraint(ik IKConstraint, pose *Pose, target [2]float64, weight float64) error {
	mix := clamp(weight, 0, 1)
	if mix <= 0 {
		return nil
	}
	switch ik.EffectiveSolver() {
	case IKSolverOneBone:
		return solveOneBoneIK(ik, pose, target, mix)
	case IKSolverTwoBone:
		return solveTwoBoneIK(ik, pose, target, mix)
	case IKSolverFABRIK:
		return solveFABRIK(ik, pose, target, mix)
	default:
		return fmt.Errorf("unsupported solver %q", ik.EffectiveSolver())
	}
}

// SolveFullBodyIK solves coordinated foot locks, CoM pelvis balance, hand
// targets, and head gaze simultaneously via iterative projected optimization,
// mutating pose in-place and returning a residual/balance report.
func SolveFullBodyIK(s *Skeleton, pose *Pose, req FullBodyIKRequest) (*FullBodyIKReport, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	if pose == nil {
		return nil, errors.New("pose is nil")
	}
	maxIter := req.MaxIterations
	if maxIter <= 0 {
		maxIter = 16
	}
	tol := req.TolerancePx
	if tol <= 0 {
		tol = 1.5
	}

	pelvisName := req.PelvisBone
	if pelvisName == "" && len(pose.Order) > 0 {
		pelvisName = pose.Order[0]
	}
	pelvisRest := pose.locals[pelvisName]
	hasPelvis := pelvisName != "" && pose.Bones[pelvisName].Origin == pose.Bones[pelvisName].Origin
	if _, ok := pose.boneByName[pelvisName]; !ok {
		hasPelvis = false
	}

	// Support polygon X span from locked feet.
	var minFootX, maxFootX float64
	if len(req.FootLocks) > 0 {
		minFootX = req.FootLocks[0].Target[0]
		maxFootX = minFootX
		for _, fl := range req.FootLocks[1:] {
			if fl.Target[0] < minFootX {
				minFootX = fl.Target[0]
			}
			if fl.Target[0] > maxFootX {
				maxFootX = fl.Target[0]
			}
		}
	}

	// Pre-validate IK references.
	footIKs := make([]IKConstraint, len(req.FootLocks))
	for i, fl := range req.FootLocks {
		ik, ok := findIKByName(s, fl.IKName)
		if !ok {
			return nil, fmt.Errorf("fullbody ik: unknown foot IK %q", fl.IKName)
		}
		footIKs[i] = ik
	}
	handIKs := make([]IKConstraint, len(req.HandTargets))
	for i, ht := range req.HandTargets {
		ik, ok := findIKByName(s, ht.IKName)
		if !ok {
			return nil, fmt.Errorf("fullbody ik: unknown hand IK %q", ht.IKName)
		}
		handIKs[i] = ik
	}

	rep := &FullBodyIKReport{
		BoneTransforms: make(map[string]BoneTransform, len(pose.Order)),
	}

	for iter := 1; iter <= maxIter; iter++ {
		rep.Iterations = iter

		// 1. Adjust pelvis vertically to help hand reach (crouch-to-reach) while
		// respecting max leg reach so feet can remain locked.
		if hasPelvis && len(req.HandTargets) > 0 {
			var dropSum float64
			var dropCnt float64
			for i, ht := range req.HandTargets {
				ik := handIKs[i]
				rootBW := pose.Bones[ik.Bones[0]]
				reach := chainMaxReach(pose, ik.Bones)
				dist := vecDist(rootBW.Origin, ht.Target)
				if dist > reach && ht.Target[1] > rootBW.Origin[1] {
					excess := dist - reach
					dropSum += excess * 0.65
					dropCnt++
				}
			}
			if dropCnt > 0 {
				loc := pose.locals[pelvisName]
				loc.Y += dropSum / dropCnt
				// Clamp maximum pelvis crouch drop relative to leg reach if feet locked.
				if len(req.FootLocks) > 0 {
					maxLeg := chainMaxReach(pose, footIKs[0].Bones)
					maxDrop := math.Max(0, maxLeg*0.75)
					if loc.Y-pelvisRest.Y > maxDrop {
						loc.Y = pelvisRest.Y + maxDrop
					}
				}
				pose.locals[pelvisName] = loc
				pose.recomputeAll()
			}
		}

		// 2. Balance Center of Mass horizontally inside the foot support span.
		if hasPelvis && req.BalanceCoM && len(req.FootLocks) > 0 {
			com := computePoseCoM(pose)
			targetX := 0.5 * (minFootX + maxFootX)
			if req.CoMTargetX != nil {
				targetX = *req.CoMTargetX
			} else {
				targetX = clamp(com[0], minFootX, maxFootX)
			}
			errX := targetX - com[0]
			if math.Abs(errX) > 0.25 {
				loc := pose.locals[pelvisName]
				loc.X += errX * 0.6
				pose.locals[pelvisName] = loc
				pose.recomputeAll()
			}
		}

		// 3. Project foot locks (high priority).
		for i, fl := range req.FootLocks {
			w := fl.Weight
			if w <= 0 {
				w = 1.0
			}
			if err := solveSingleConstraint(footIKs[i], pose, fl.Target, w); err != nil {
				return nil, err
			}
		}

		// 4. Solve hand reach targets.
		for i, ht := range req.HandTargets {
			w := ht.Weight
			if w <= 0 {
				w = 1.0
			}
			if err := solveSingleConstraint(handIKs[i], pose, ht.Target, w); err != nil {
				return nil, err
			}
		}

		// 5. Aim head toward optional gaze target (1-bone Aim IK).
		if req.GazeTarget != nil && req.HeadBone != "" {
			if _, ok := pose.boneByName[req.HeadBone]; ok {
				headIK := IKConstraint{
					Name:   "__fullbody_gaze__",
					Bones:  []string{req.HeadBone},
					Solver: IKSolverOneBone,
					Mix:    1.0,
				}
				if err := solveOneBoneIK(headIK, pose, *req.GazeTarget, 1.0); err != nil {
					return nil, err
				}
			}
		}

		// Measure residuals.
		rep.MaxFootDriftPx = 0
		for i, fl := range req.FootLocks {
			last := footIKs[i].Bones[len(footIKs[i].Bones)-1]
			drift := vecDist(pose.Bones[last].Tip, fl.Target)
			if drift > rep.MaxFootDriftPx {
				rep.MaxFootDriftPx = drift
			}
		}
		rep.MaxHandErrorPx = 0
		for i, ht := range req.HandTargets {
			last := handIKs[i].Bones[len(handIKs[i].Bones)-1]
			errPx := vecDist(pose.Bones[last].Tip, ht.Target)
			if errPx > rep.MaxHandErrorPx {
				rep.MaxHandErrorPx = errPx
			}
		}
		if rep.MaxFootDriftPx <= tol && rep.MaxHandErrorPx <= tol {
			rep.Converged = true
			break
		}
	}

	if hasPelvis {
		loc := pose.locals[pelvisName]
		rep.PelvisDelta = [2]float64{
			math.Round((loc.X-pelvisRest.X)*1000) / 1000,
			math.Round((loc.Y-pelvisRest.Y)*1000) / 1000,
		}
	}
	rep.MaxFootDriftPx = math.Round(rep.MaxFootDriftPx*1000) / 1000
	rep.MaxHandErrorPx = math.Round(rep.MaxHandErrorPx*1000) / 1000
	rep.CoMPosition = computePoseCoM(pose)
	if len(req.FootLocks) > 0 {
		margin := 15.0
		rep.CoMBalanced = rep.CoMPosition[0] >= minFootX-margin && rep.CoMPosition[0] <= maxFootX+margin
	} else {
		rep.CoMBalanced = true
	}

	for _, bn := range pose.Order {
		loc := pose.locals[bn]
		rest := pose.boneByName[bn]
		rep.BoneTransforms[bn] = BoneTransform{
			X:           loc.X - rest.X,
			Y:           loc.Y - rest.Y,
			RotationDeg: loc.RotationDeg - rest.RotationDeg,
			ScaleX:      loc.EffectiveScaleX() / rest.EffectiveScaleX(),
			ScaleY:      loc.EffectiveScaleY() / rest.EffectiveScaleY(),
		}
	}
	return rep, nil
}

// BakeFullBodyIKClip solves a sequence of FullBodyIKKeyframes and produces both
// a full-TRS Clip and its baked per-frame FK tracks ready for stock .inp export.
func BakeFullBodyIKClip(s *Skeleton, name string, fps float64, keyframes []FullBodyIKKeyframe) (*Clip, *BakedFKClip, []FullBodyIKReport, error) {
	if s == nil {
		return nil, nil, nil, errors.New("skeleton is nil")
	}
	if len(keyframes) == 0 {
		return nil, nil, nil, errors.New("fullbody ik: keyframes is empty")
	}
	if !isFinite(fps) || fps <= 0 {
		fps = 30.0
	}
	if name == "" {
		name = "fullbody_ik"
	}

	clip := &Clip{
		Name:       name,
		Duration:   keyframes[len(keyframes)-1].Time,
		BoneTracks: make(map[string][]BoneKeyframe),
	}
	reports := make([]FullBodyIKReport, len(keyframes))
	for ki, kf := range keyframes {
		pose, err := EvalBindPose(s)
		if err != nil {
			return nil, nil, nil, err
		}
		rep, err := SolveFullBodyIK(s, pose, kf.Request)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("keyframe %d: %w", ki, err)
		}
		reports[ki] = *rep
		for bn, bt := range rep.BoneTransforms {
			clip.BoneTracks[bn] = append(clip.BoneTracks[bn], BoneKeyframe{
				Time:      kf.Time,
				Transform: bt,
				Interp:    InterpLinear,
			})
		}
	}
	baked, err := BakeClipToFKAngles(s, *clip, fps)
	if err != nil {
		return nil, nil, nil, err
	}
	return clip, baked, reports, nil
}
