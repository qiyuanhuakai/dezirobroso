package pet

import (
	"math"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/skeleton"
)

// EnvContext supplies live desktop environment signals for runtime IK adaptation.
type EnvContext struct {
	CursorNorm           [2]float64  `json:"cursor_norm"`             // normalized [-1..1] relative to pet center
	WindowEdgeHeightNorm float64     `json:"window_edge_height_norm"` // normalized [0..1] window edge ledge height
	WindowEdgeSide       int         `json:"window_edge_side"`        // -1 left, 0 none/top, +1 right
	TargetReach          *[2]float64 `json:"target_reach,omitempty"`  // optional explicit world/model reach target
	Climbing             bool        `json:"climbing,omitempty"`
}

// EnvIKDriver smoothly converts desktop environment cues (cursor position,
// window ledge height, climbing contact) into live IK-solved limb angles and
// head/gaze/lean pose overrides.
type EnvIKDriver struct {
	Skeleton *skeleton.Skeleton
	ReachIK  string // optional IK constraint name on Skeleton for hand/cursor reach
	ClimbIK  string // optional IK constraint name on Skeleton for ledge climb reach

	smoothX float64
	smoothY float64
	reachW  float64
	climbW  float64
}

// NewEnvIKDriver creates a driver bound to an optional Skeleton.
func NewEnvIKDriver(skel *skeleton.Skeleton) *EnvIKDriver {
	return &EnvIKDriver{Skeleton: skel}
}

// Step advances smoothing and applies environment-aware IK overrides onto pose.
func (d *EnvIKDriver) Step(model *inochi.Model, dt float64, env EnvContext, pose inochi.Pose) {
	if d == nil || model == nil {
		return
	}
	step := min(0.1, max(0.0, dt))
	rate := 1.0 - math.Exp(-step*9.0)
	if step == 0 {
		rate = 1.0
	}
	d.smoothX += (Clamp(env.CursorNorm[0]) - d.smoothX) * rate
	d.smoothY += (Clamp(env.CursorNorm[1]) - d.smoothY) * rate
	targetClimb := 0.0
	if env.Climbing {
		targetClimb = 1.0
	}
	d.climbW += (targetClimb - d.climbW) * rate
	targetReach := 0.0
	if env.TargetReach != nil {
		targetReach = 1.0
	}
	d.reachW += (targetReach - d.reachW) * rate

	lookupParam := func(name string) (inochi.Parameter, bool) {
		if p, ok := model.Lookup(name); ok {
			return p, true
		}
		for _, p := range model.Parameters {
			if p.Name == name {
				return p, true
			}
		}
		return inochi.Parameter{}, false
	}
	setParam := func(name string, normVal float64) {
		p, ok := lookupParam(name)
		if !ok {
			return
		}
		v := p.Defaults
		v[0] = mapped(p, 0, normVal)
		pose[model.Key(p)] = v
	}

	// Head/body lean gently toward cursor or window ledge when climbing.
	if env.Climbing && env.WindowEdgeSide != 0 {
		setParam("BodyLean", -0.22*float64(env.WindowEdgeSide))
		setParam("ClimbReach", Clamp(env.WindowEdgeHeightNorm*2.0-1.0))
	} else if d.reachW > 0.01 {
		setParam("ArmReachL", Clamp(-d.smoothX*0.8+d.reachW*0.4))
		setParam("ArmReachR", Clamp(d.smoothX*0.8+d.reachW*0.4))
	}

	// If a live Skeleton is attached, solve Soft/ROM-limited IK targets and apply
	// solved local rotations onto matching Bone::<name> / Skel::Joint parameters.
	if d.Skeleton != nil && len(d.Skeleton.IK) > 0 {
		poseSkel, err := skeleton.EvalBindPose(d.Skeleton)
		if err != nil {
			return
		}
		targets := make(map[string][2]float64)
		if env.TargetReach != nil && d.ReachIK != "" {
			targets[d.ReachIK] = *env.TargetReach
		}
		if env.Climbing && d.ClimbIK != "" {
			side := float64(env.WindowEdgeSide)
			if side == 0 {
				side = 1
			}
			targets[d.ClimbIK] = [2]float64{side * 80, -env.WindowEdgeHeightNorm * 120}
		}
		if len(targets) == 0 {
			return
		}
		if err := skeleton.SolveIK(d.Skeleton, poseSkel, targets); err != nil {
			return
		}
		for _, b := range d.Skeleton.Bones {
			bw, ok := poseSkel.Bones[b.Name]
			if !ok {
				continue
			}
			deltaDeg := bw.Local.RotationDeg - b.RotationDeg
			if math.Abs(deltaDeg) < 1e-4 {
				continue
			}
			if p, ok := lookupParam("Bone::" + b.Name); ok {
				v := p.Defaults
				v[0] = float32(max(float64(p.Min[0]), min(float64(p.Max[0]), deltaDeg)))
				pose[model.Key(p)] = v
			}
		}
	}
}
