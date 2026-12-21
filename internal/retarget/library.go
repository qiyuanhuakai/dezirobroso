package retarget

import (
	"strings"

	"dezirobroso/internal/skeleton"
)

var presetOrder = []string{
	"idle_breath",
	"wave_hello",
	"heart_hands",
	"happy_jump",
	"shy_fidget",
	"nod_agree",
	"startled",
	"walk_cycle",
}

// PresetNames returns the names of all built-in gesture and action presets in
// deterministic order.
func PresetNames() []string {
	out := make([]string, len(presetOrder))
	copy(out, presetOrder)
	return out
}

// BuiltinPresets returns fresh deep copies of all 8 built-in normalized
// semantic MotionClipIR presets.
func BuiltinPresets() []*MotionClipIR {
	out := make([]*MotionClipIR, 0, len(presetOrder))
	for _, name := range presetOrder {
		if clip, ok := PresetByName(name); ok {
			out = append(out, clip)
		}
	}
	return out
}

// PresetByName returns a fresh copy of the named built-in MotionClipIR preset.
// Lookup is case-insensitive and ignores surrounding whitespace.
func PresetByName(name string) (*MotionClipIR, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	switch key {
	case "idle_breath":
		return presetIdleBreath(), true
	case "wave_hello":
		return presetWaveHello(), true
	case "heart_hands":
		return presetHeartHands(), true
	case "happy_jump":
		return presetHappyJump(), true
	case "shy_fidget":
		return presetShyFidget(), true
	case "nod_agree":
		return presetNodAgree(), true
	case "startled":
		return presetStartled(), true
	case "walk_cycle":
		return presetWalkCycle(), true
	default:
		return nil, false
	}
}

func cubicKey(t, rot, dx, dy float64) BoneKeyIR {
	return BoneKeyIR{
		Time:        t,
		DeltaRotDeg: rot,
		NormDX:      dx,
		NormDY:      dy,
		ScaleX:      1,
		ScaleY:      1,
		Interp:      skeleton.InterpCubic,
	}
}

func cubicScaleKey(t, rot, sx, sy float64) BoneKeyIR {
	return BoneKeyIR{
		Time:        t,
		DeltaRotDeg: rot,
		ScaleX:      sx,
		ScaleY:      sy,
		Interp:      skeleton.InterpCubic,
	}
}

func ikCubicKey(t, nx, ny, mix float64) IKKeyIR {
	return IKKeyIR{
		Time:   t,
		NormX:  nx,
		NormY:  ny,
		Mix:    mix,
		Interp: skeleton.InterpCubic,
	}
}

func paramCubic(t, v float64) ParamKeyIR {
	return ParamKeyIR{
		Time:   t,
		Value:  v,
		Interp: skeleton.InterpCubic,
	}
}

// 1. idle_breath: calm looping breathing cycle with subtle weight sway, chest
// expansion, natural blink, and planted feet.
func presetIdleBreath() *MotionClipIR {
	return &MotionClipIR{
		Name:     "idle_breath",
		Duration: 3.0,
		Loop:     true,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0, 0.00, -0.025),
					cubicKey(1.5, 0, 0.01, -0.015),
					cubicKey(3.0, 0, 0.00, -0.025),
				},
			},
			{
				Role: RoleSpine,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -1.2, 0, 0),
					cubicKey(1.5, 1.4, 0, 0),
					cubicKey(3.0, -1.2, 0, 0),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicScaleKey(0.0, -0.8, 1.00, 1.00),
					cubicScaleKey(1.5, 1.6, 1.02, 1.02),
					cubicScaleKey(3.0, -0.8, 1.00, 1.00),
				},
			},
			{
				Role: RoleNeck,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.8, 0, 0),
					cubicKey(1.5, -1.2, 0, 0),
					cubicKey(3.0, 0.8, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 1.5, 0, 0),
					cubicKey(1.5, -1.5, 0, 0),
					cubicKey(3.0, 1.5, 0, 0),
				},
			},
			{
				Role: RoleShoulderL,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.0, 0, 0),
					cubicKey(1.5, -2.5, 0, 0),
					cubicKey(3.0, 0.0, 0, 0),
				},
			},
			{
				Role: RoleShoulderR,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.0, 0, 0),
					cubicKey(1.5, 2.5, 0, 0),
					cubicKey(3.0, 0.0, 0, 0),
				},
			},
			{
				Role: RoleUpperArmL,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -2.0, 0, 0),
					cubicKey(1.5, -4.5, 0, 0),
					cubicKey(3.0, -2.0, 0, 0),
				},
			},
			{
				Role: RoleUpperArmR,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 2.0, 0, 0),
					cubicKey(1.5, 4.5, 0, 0),
					cubicKey(3.0, 2.0, 0, 0),
				},
			},
			{
				Role: RoleForearmL,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 4.0, 0, 0),
					cubicKey(1.5, 7.0, 0, 0),
					cubicKey(3.0, 4.0, 0, 0),
				},
			},
			{
				Role: RoleForearmR,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -4.0, 0, 0),
					cubicKey(1.5, -7.0, 0, 0),
					cubicKey(3.0, -4.0, 0, 0),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.0, EndTime: 3.0},
			{FootRole: RoleFootR, StartTime: 0.0, EndTime: 3.0},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Body::Breath": {
				paramCubic(0.0, 0.0),
				paramCubic(1.5, 1.0),
				paramCubic(3.0, 0.0),
			},
			"Head::Yaw": {
				paramCubic(0.0, -0.06),
				paramCubic(1.5, 0.06),
				paramCubic(3.0, -0.06),
			},
			"Eye::BlinkL": {
				paramCubic(0.0, 0.0),
				paramCubic(2.15, 0.0),
				paramCubic(2.28, 1.0),
				paramCubic(2.42, 0.0),
				paramCubic(3.0, 0.0),
			},
			"Eye::BlinkR": {
				paramCubic(0.0, 0.0),
				paramCubic(2.15, 0.0),
				paramCubic(2.28, 1.0),
				paramCubic(2.42, 0.0),
				paramCubic(3.0, 0.0),
			},
		},
	}
}

// 2. wave_hello: cheerful raised right-hand wave with friendly head tilt and
// smiling expression.
func presetWaveHello() *MotionClipIR {
	return &MotionClipIR{
		Name:     "wave_hello",
		Duration: 2.0,
		Loop:     true,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0, -0.02, -0.02),
					cubicKey(1.0, 0, 0.02, -0.015),
					cubicKey(2.0, 0, -0.02, -0.02),
				},
			},
			{
				Role: RoleSpine,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 4.0, 0, 0),
					cubicKey(1.0, 6.5, 0, 0),
					cubicKey(2.0, 4.0, 0, 0),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 3.0, 0, 0),
					cubicKey(1.0, 5.0, 0, 0),
					cubicKey(2.0, 3.0, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -7.0, 0, 0),
					cubicKey(0.5, -10.0, 0, 0),
					cubicKey(1.0, -6.0, 0, 0),
					cubicKey(1.5, -10.0, 0, 0),
					cubicKey(2.0, -7.0, 0, 0),
				},
			},
			{
				Role: RoleUpperArmL,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -8.0, 0, 0),
					cubicKey(1.0, -12.0, 0, 0),
					cubicKey(2.0, -8.0, 0, 0),
				},
			},
			{
				Role: RoleForearmL,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 14.0, 0, 0),
					cubicKey(1.0, 18.0, 0, 0),
					cubicKey(2.0, 14.0, 0, 0),
				},
			},
			{
				Role: RoleHandR,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -12.0, 0, 0),
					cubicKey(0.5, 16.0, 0, 0),
					cubicKey(1.0, -14.0, 0, 0),
					cubicKey(1.5, 16.0, 0, 0),
					cubicKey(2.0, -12.0, 0, 0),
				},
			},
		},
		IKTracks: []IKTrackIR{
			{
				Name:         "wave_hand_R",
				EffectorRole: RoleHandR,
				AnchorRole:   RoleUpperArmR,
				ScaleBasis:   ScaleBasisArmR,
				Keys: []IKKeyIR{
					ikCubicKey(0.0, 0.56, 0.56, 1.0),
					ikCubicKey(0.5, 0.34, 0.68, 1.0),
					ikCubicKey(1.0, 0.66, 0.50, 1.0),
					ikCubicKey(1.5, 0.34, 0.68, 1.0),
					ikCubicKey(2.0, 0.56, 0.56, 1.0),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.0, EndTime: 2.0},
			{FootRole: RoleFootR, StartTime: 0.0, EndTime: 2.0},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Head::Yaw": {
				paramCubic(0.0, 0.12),
				paramCubic(1.0, 0.22),
				paramCubic(2.0, 0.12),
			},
			"Eye::SmileL": {
				paramCubic(0.0, 0.70),
				paramCubic(1.0, 0.85),
				paramCubic(2.0, 0.70),
			},
			"Eye::SmileR": {
				paramCubic(0.0, 0.70),
				paramCubic(1.0, 0.85),
				paramCubic(2.0, 0.70),
			},
			"Mouth::Open": {
				paramCubic(0.0, 0.30),
				paramCubic(1.0, 0.45),
				paramCubic(2.0, 0.30),
			},
			"Mouth::Form": {
				paramCubic(0.0, 0.80),
				paramCubic(2.0, 0.80),
			},
			"Brow::YL": {
				paramCubic(0.0, 0.25),
				paramCubic(1.0, 0.35),
				paramCubic(2.0, 0.25),
			},
			"Brow::YR": {
				paramCubic(0.0, 0.25),
				paramCubic(1.0, 0.35),
				paramCubic(2.0, 0.25),
			},
			"Body::Breath": {
				paramCubic(0.0, 0.2),
				paramCubic(1.0, 0.8),
				paramCubic(2.0, 0.2),
			},
		},
	}
}

// 3. heart_hands: idol/VTuber two-hand heart pose framed cleanly in front of
// the chest regardless of chibi vs tall anime proportions.
func presetHeartHands() *MotionClipIR {
	return &MotionClipIR{
		Name:     "heart_hands",
		Duration: 2.4,
		Loop:     false,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0, 0, -0.02),
					cubicKey(0.6, 0, 0, -0.03),
					cubicKey(1.8, 0, 0, -0.025),
					cubicKey(2.4, 0, 0, -0.02),
				},
			},
			{
				Role: RoleSpine,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.0, 0, 0),
					cubicKey(0.6, 3.0, 0, 0),
					cubicKey(1.8, 3.0, 0, 0),
					cubicKey(2.4, 0.0, 0, 0),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.0, 0, 0),
					cubicKey(0.6, 2.5, 0, 0),
					cubicKey(1.8, 2.5, 0, 0),
					cubicKey(2.4, 0.0, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.0, 0, 0),
					cubicKey(0.6, 11.0, 0, 0),
					cubicKey(1.8, 9.0, 0, 0),
					cubicKey(2.4, 0.0, 0, 0),
				},
			},
			{
				Role: RoleHandL,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.0, 0, 0),
					cubicKey(0.6, 28.0, 0, 0),
					cubicKey(1.8, 28.0, 0, 0),
					cubicKey(2.4, 0.0, 0, 0),
				},
			},
			{
				Role: RoleHandR,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0.0, 0, 0),
					cubicKey(0.6, -28.0, 0, 0),
					cubicKey(1.8, -28.0, 0, 0),
					cubicKey(2.4, 0.0, 0, 0),
				},
			},
		},
		IKTracks: []IKTrackIR{
			{
				Name:         "heart_hand_L",
				EffectorRole: RoleHandL,
				AnchorRole:   RoleChest,
				ScaleBasis:   ScaleBasisArmL,
				Keys: []IKKeyIR{
					ikCubicKey(0.0, -0.42, -0.35, 0.25),
					ikCubicKey(0.6, -0.09, 0.18, 1.0),
					ikCubicKey(1.2, -0.08, 0.22, 1.0),
					ikCubicKey(1.8, -0.09, 0.18, 1.0),
					ikCubicKey(2.4, -0.42, -0.35, 0.25),
				},
			},
			{
				Name:         "heart_hand_R",
				EffectorRole: RoleHandR,
				AnchorRole:   RoleChest,
				ScaleBasis:   ScaleBasisArmR,
				Keys: []IKKeyIR{
					ikCubicKey(0.0, 0.42, -0.35, 0.25),
					ikCubicKey(0.6, 0.09, 0.18, 1.0),
					ikCubicKey(1.2, 0.08, 0.22, 1.0),
					ikCubicKey(1.8, 0.09, 0.18, 1.0),
					ikCubicKey(2.4, 0.42, -0.35, 0.25),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.0, EndTime: 2.4},
			{FootRole: RoleFootR, StartTime: 0.0, EndTime: 2.4},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Eye::SmileL": {
				paramCubic(0.0, 0.1),
				paramCubic(0.6, 0.9),
				paramCubic(1.8, 0.9),
				paramCubic(2.4, 0.1),
			},
			"Eye::SmileR": {
				paramCubic(0.0, 0.1),
				paramCubic(0.6, 0.9),
				paramCubic(1.8, 0.9),
				paramCubic(2.4, 0.1),
			},
			"Mouth::Form": {
				paramCubic(0.0, 0.2),
				paramCubic(0.6, 0.95),
				paramCubic(1.8, 0.95),
				paramCubic(2.4, 0.2),
			},
			"Mouth::Open": {
				paramCubic(0.0, 0.0),
				paramCubic(0.6, 0.22),
				paramCubic(1.8, 0.18),
				paramCubic(2.4, 0.0),
			},
			"Brow::YL": {
				paramCubic(0.0, 0.0),
				paramCubic(0.6, 0.25),
				paramCubic(1.8, 0.25),
				paramCubic(2.4, 0.0),
			},
			"Brow::YR": {
				paramCubic(0.0, 0.0),
				paramCubic(0.6, 0.25),
				paramCubic(1.8, 0.25),
				paramCubic(2.4, 0.0),
			},
			"Cheek::Blush": {
				paramCubic(0.0, 0.1),
				paramCubic(0.6, 0.75),
				paramCubic(1.8, 0.75),
				paramCubic(2.4, 0.1),
			},
			"Body::Breath": {
				paramCubic(0.0, 0.0),
				paramCubic(1.2, 0.7),
				paramCubic(2.4, 0.0),
			},
		},
	}
}

// 4. happy_jump: anticipation crouch -> airborne celebratory V-pose -> soft
// landing squash & recovery, with feet locked before takeoff and after landing.
func presetHappyJump() *MotionClipIR {
	return &MotionClipIR{
		Name:     "happy_jump",
		Duration: 1.2,
		Loop:     false,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0, 0, -0.02),
					cubicKey(0.22, 0, 0, -0.18),
					cubicKey(0.58, 0, 0, 0.52),
					cubicKey(0.92, 0, 0, -0.15),
					cubicKey(1.20, 0, 0, -0.02),
				},
			},
			{
				Role: RoleSpine,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.22, -8.0, 0, 0),
					cubicKey(0.58, 6.0, 0, 0),
					cubicKey(0.92, -6.0, 0, 0),
					cubicKey(1.20, 0.0, 0, 0),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.22, -6.0, 0, 0),
					cubicKey(0.58, 8.0, 0, 0),
					cubicKey(0.92, -4.0, 0, 0),
					cubicKey(1.20, 0.0, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.22, -10.0, 0, 0),
					cubicKey(0.58, 12.0, 0, 0),
					cubicKey(0.92, -6.0, 0, 0),
					cubicKey(1.20, 0.0, 0, 0),
				},
			},
			{
				Role: RoleThighL,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.22, 18.0, 0, 0),
					cubicKey(0.58, -28.0, 0, 0),
					cubicKey(0.92, 16.0, 0, 0),
					cubicKey(1.20, 0.0, 0, 0),
				},
			},
			{
				Role: RoleThighR,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.22, -18.0, 0, 0),
					cubicKey(0.58, 28.0, 0, 0),
					cubicKey(0.92, -16.0, 0, 0),
					cubicKey(1.20, 0.0, 0, 0),
				},
			},
			{
				Role: RoleShinL,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.22, -26.0, 0, 0),
					cubicKey(0.58, 52.0, 0, 0),
					cubicKey(0.92, -22.0, 0, 0),
					cubicKey(1.20, 0.0, 0, 0),
				},
			},
			{
				Role: RoleShinR,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.22, 26.0, 0, 0),
					cubicKey(0.58, -52.0, 0, 0),
					cubicKey(0.92, 22.0, 0, 0),
					cubicKey(1.20, 0.0, 0, 0),
				},
			},
		},
		IKTracks: []IKTrackIR{
			{
				Name:         "jump_hand_L",
				EffectorRole: RoleHandL,
				AnchorRole:   RoleUpperArmL,
				ScaleBasis:   ScaleBasisArmL,
				Keys: []IKKeyIR{
					ikCubicKey(0.00, -0.25, -0.78, 0.6),
					ikCubicKey(0.22, -0.42, -0.58, 1.0),
					ikCubicKey(0.58, -0.50, 0.68, 1.0),
					ikCubicKey(0.92, -0.38, -0.52, 0.9),
					ikCubicKey(1.20, -0.25, -0.78, 0.6),
				},
			},
			{
				Name:         "jump_hand_R",
				EffectorRole: RoleHandR,
				AnchorRole:   RoleUpperArmR,
				ScaleBasis:   ScaleBasisArmR,
				Keys: []IKKeyIR{
					ikCubicKey(0.00, 0.25, -0.78, 0.6),
					ikCubicKey(0.22, 0.42, -0.58, 1.0),
					ikCubicKey(0.58, 0.50, 0.68, 1.0),
					ikCubicKey(0.92, 0.38, -0.52, 0.9),
					ikCubicKey(1.20, 0.25, -0.78, 0.6),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.00, EndTime: 0.24, BlendOut: 0.04},
			{FootRole: RoleFootR, StartTime: 0.00, EndTime: 0.24, BlendOut: 0.04},
			{FootRole: RoleFootL, StartTime: 0.92, EndTime: 1.20, BlendIn: 0.04},
			{FootRole: RoleFootR, StartTime: 0.92, EndTime: 1.20, BlendIn: 0.04},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Eye::SmileL": {
				paramCubic(0.00, 0.2),
				paramCubic(0.58, 1.0),
				paramCubic(1.20, 0.4),
			},
			"Eye::SmileR": {
				paramCubic(0.00, 0.2),
				paramCubic(0.58, 1.0),
				paramCubic(1.20, 0.4),
			},
			"Mouth::Open": {
				paramCubic(0.00, 0.0),
				paramCubic(0.58, 0.78),
				paramCubic(0.92, 0.30),
				paramCubic(1.20, 0.10),
			},
			"Mouth::Form": {
				paramCubic(0.00, 0.5),
				paramCubic(0.58, 0.95),
				paramCubic(1.20, 0.7),
			},
			"Brow::YL": {
				paramCubic(0.00, 0.0),
				paramCubic(0.58, 0.55),
				paramCubic(1.20, 0.15),
			},
			"Brow::YR": {
				paramCubic(0.00, 0.0),
				paramCubic(0.58, 0.55),
				paramCubic(1.20, 0.15),
			},
			"Body::Breath": {
				paramCubic(0.00, 0.2),
				paramCubic(0.58, 1.0),
				paramCubic(1.20, 0.3),
			},
		},
	}
}

// 5. shy_fidget: bashful weight shift, slightly hunched shoulders, fidgeting
// hands in front of waist, glancing away with blush.
func presetShyFidget() *MotionClipIR {
	return &MotionClipIR{
		Name:     "shy_fidget",
		Duration: 2.8,
		Loop:     true,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 0, -0.04, -0.03),
					cubicKey(1.4, 0, 0.04, -0.035),
					cubicKey(2.8, 0, -0.04, -0.03),
				},
			},
			{
				Role: RoleSpine,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -5.0, 0, 0),
					cubicKey(1.4, 5.0, 0, 0),
					cubicKey(2.8, -5.0, 0, 0),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -4.0, 0, 0),
					cubicKey(1.4, 4.0, 0, 0),
					cubicKey(2.8, -4.0, 0, 0),
				},
			},
			{
				Role: RoleNeck,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 5.0, 0, 0),
					cubicKey(1.4, -4.0, 0, 0),
					cubicKey(2.8, 5.0, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 12.0, 0, 0),
					cubicKey(1.4, -9.0, 0, 0),
					cubicKey(2.8, 12.0, 0, 0),
				},
			},
			{
				Role: RoleShoulderL,
				Keys: []BoneKeyIR{
					cubicKey(0.0, -7.0, 0, 0),
					cubicKey(1.4, -10.0, 0, 0),
					cubicKey(2.8, -7.0, 0, 0),
				},
			},
			{
				Role: RoleShoulderR,
				Keys: []BoneKeyIR{
					cubicKey(0.0, 10.0, 0, 0),
					cubicKey(1.4, 7.0, 0, 0),
					cubicKey(2.8, 10.0, 0, 0),
				},
			},
		},
		IKTracks: []IKTrackIR{
			{
				Name:         "shy_hand_L",
				EffectorRole: RoleHandL,
				AnchorRole:   RolePelvis,
				ScaleBasis:   ScaleBasisArmL,
				Keys: []IKKeyIR{
					ikCubicKey(0.0, -0.10, 0.14, 1.0),
					ikCubicKey(0.7, -0.07, 0.20, 1.0),
					ikCubicKey(1.4, -0.12, 0.15, 1.0),
					ikCubicKey(2.1, -0.07, 0.20, 1.0),
					ikCubicKey(2.8, -0.10, 0.14, 1.0),
				},
			},
			{
				Name:         "shy_hand_R",
				EffectorRole: RoleHandR,
				AnchorRole:   RolePelvis,
				ScaleBasis:   ScaleBasisArmR,
				Keys: []IKKeyIR{
					ikCubicKey(0.0, 0.10, 0.14, 1.0),
					ikCubicKey(0.7, 0.07, 0.20, 1.0),
					ikCubicKey(1.4, 0.12, 0.15, 1.0),
					ikCubicKey(2.1, 0.07, 0.20, 1.0),
					ikCubicKey(2.8, 0.10, 0.14, 1.0),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.0, EndTime: 2.8},
			{FootRole: RoleFootR, StartTime: 0.0, EndTime: 2.8},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Head::Yaw": {
				paramCubic(0.0, -0.40),
				paramCubic(1.4, 0.32),
				paramCubic(2.8, -0.40),
			},
			"Eye::BlinkL": {
				paramCubic(0.0, 0.0),
				paramCubic(0.85, 0.0),
				paramCubic(0.95, 1.0),
				paramCubic(1.06, 0.0),
				paramCubic(2.10, 0.0),
				paramCubic(2.20, 1.0),
				paramCubic(2.32, 0.0),
				paramCubic(2.8, 0.0),
			},
			"Eye::BlinkR": {
				paramCubic(0.0, 0.0),
				paramCubic(0.85, 0.0),
				paramCubic(0.95, 1.0),
				paramCubic(1.06, 0.0),
				paramCubic(2.10, 0.0),
				paramCubic(2.20, 1.0),
				paramCubic(2.32, 0.0),
				paramCubic(2.8, 0.0),
			},
			"Brow::YL": {
				paramCubic(0.0, -0.25),
				paramCubic(2.8, -0.25),
			},
			"Brow::YR": {
				paramCubic(0.0, -0.25),
				paramCubic(2.8, -0.25),
			},
			"Mouth::Form": {
				paramCubic(0.0, -0.15),
				paramCubic(1.4, 0.05),
				paramCubic(2.8, -0.15),
			},
			"Mouth::Open": {
				paramCubic(0.0, 0.04),
				paramCubic(1.4, 0.08),
				paramCubic(2.8, 0.04),
			},
			"Cheek::Blush": {
				paramCubic(0.0, 0.85),
				paramCubic(2.8, 0.85),
			},
			"Body::Breath": {
				paramCubic(0.0, 0.2),
				paramCubic(1.4, 0.65),
				paramCubic(2.8, 0.2),
			},
		},
	}
}

// 6. nod_agree: clear double affirmative nod with soft accompanying torso dip
// and agreeing smile/blink.
func presetNodAgree() *MotionClipIR {
	return &MotionClipIR{
		Name:     "nod_agree",
		Duration: 1.4,
		Loop:     false,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0, 0, -0.02),
					cubicKey(0.28, 0, 0, -0.035),
					cubicKey(0.58, 0, 0, -0.02),
					cubicKey(0.88, 0, 0, -0.03),
					cubicKey(1.40, 0, 0, -0.02),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.28, -3.5, 0, 0),
					cubicKey(0.58, 1.0, 0, 0),
					cubicKey(0.88, -2.5, 0, 0),
					cubicKey(1.40, 0.0, 0, 0),
				},
			},
			{
				Role: RoleNeck,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.28, -9.0, 0, 0),
					cubicKey(0.58, 2.5, 0, 0),
					cubicKey(0.88, -7.0, 0, 0),
					cubicKey(1.40, 0.0, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.28, -16.0, 0, 0),
					cubicKey(0.58, 4.0, 0, 0),
					cubicKey(0.88, -12.0, 0, 0),
					cubicKey(1.40, 0.0, 0, 0),
				},
			},
			{
				Role: RoleUpperArmL,
				Keys: []BoneKeyIR{
					cubicKey(0.00, -3.0, 0, 0),
					cubicKey(0.28, -5.0, 0, 0),
					cubicKey(1.40, -3.0, 0, 0),
				},
			},
			{
				Role: RoleUpperArmR,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 3.0, 0, 0),
					cubicKey(0.28, 5.0, 0, 0),
					cubicKey(1.40, 3.0, 0, 0),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.0, EndTime: 1.4},
			{FootRole: RoleFootR, StartTime: 0.0, EndTime: 1.4},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Head::Pitch": {
				paramCubic(0.00, 0.0),
				paramCubic(0.28, -0.75),
				paramCubic(0.58, 0.15),
				paramCubic(0.88, -0.58),
				paramCubic(1.40, 0.0),
			},
			"Eye::BlinkL": {
				paramCubic(0.00, 0.0),
				paramCubic(0.20, 0.0),
				paramCubic(0.30, 0.9),
				paramCubic(0.45, 0.0),
				paramCubic(1.40, 0.0),
			},
			"Eye::BlinkR": {
				paramCubic(0.00, 0.0),
				paramCubic(0.20, 0.0),
				paramCubic(0.30, 0.9),
				paramCubic(0.45, 0.0),
				paramCubic(1.40, 0.0),
			},
			"Eye::SmileL": {
				paramCubic(0.00, 0.25),
				paramCubic(0.60, 0.55),
				paramCubic(1.40, 0.30),
			},
			"Eye::SmileR": {
				paramCubic(0.00, 0.25),
				paramCubic(0.60, 0.55),
				paramCubic(1.40, 0.30),
			},
			"Mouth::Form": {
				paramCubic(0.00, 0.35),
				paramCubic(0.60, 0.65),
				paramCubic(1.40, 0.40),
			},
			"Brow::YL": {
				paramCubic(0.00, 0.0),
				paramCubic(0.58, 0.20),
				paramCubic(1.40, 0.0),
			},
			"Brow::YR": {
				paramCubic(0.00, 0.0),
				paramCubic(0.58, 0.20),
				paramCubic(1.40, 0.0),
			},
			"Body::Breath": {
				paramCubic(0.00, 0.2),
				paramCubic(0.70, 0.5),
				paramCubic(1.40, 0.2),
			},
		},
	}
}

// 7. startled: sharp recoil mini-hop with raised defensive hands, wide eyes,
// and gradual settling recovery.
func presetStartled() *MotionClipIR {
	return &MotionClipIR{
		Name:     "startled",
		Duration: 1.5,
		Loop:     false,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0, 0.00, -0.02),
					cubicKey(0.14, 0, -0.06, 0.14),
					cubicKey(0.36, 0, -0.04, -0.06),
					cubicKey(0.75, 0, -0.02, -0.03),
					cubicKey(1.50, 0, 0.00, -0.02),
				},
			},
			{
				Role: RoleSpine,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.14, 11.0, 0, 0),
					cubicKey(0.45, 7.0, 0, 0),
					cubicKey(1.50, 0.0, 0, 0),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.14, 9.0, 0, 0),
					cubicKey(0.45, 5.0, 0, 0),
					cubicKey(1.50, 0.0, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.14, -12.0, 0, 0),
					cubicKey(0.45, -6.0, 0, 0),
					cubicKey(1.50, 0.0, 0, 0),
				},
			},
			{
				Role: RoleShoulderL,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.14, -16.0, 0, 0),
					cubicKey(0.55, -10.0, 0, 0),
					cubicKey(1.50, 0.0, 0, 0),
				},
			},
			{
				Role: RoleShoulderR,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0.0, 0, 0),
					cubicKey(0.14, 16.0, 0, 0),
					cubicKey(0.55, 10.0, 0, 0),
					cubicKey(1.50, 0.0, 0, 0),
				},
			},
		},
		IKTracks: []IKTrackIR{
			{
				Name:         "startled_hand_L",
				EffectorRole: RoleHandL,
				AnchorRole:   RoleUpperArmL,
				ScaleBasis:   ScaleBasisArmL,
				Keys: []IKKeyIR{
					ikCubicKey(0.00, -0.22, -0.78, 0.3),
					ikCubicKey(0.14, -0.34, 0.36, 1.0),
					ikCubicKey(0.55, -0.32, 0.28, 1.0),
					ikCubicKey(1.50, -0.22, -0.78, 0.3),
				},
			},
			{
				Name:         "startled_hand_R",
				EffectorRole: RoleHandR,
				AnchorRole:   RoleUpperArmR,
				ScaleBasis:   ScaleBasisArmR,
				Keys: []IKKeyIR{
					ikCubicKey(0.00, 0.22, -0.78, 0.3),
					ikCubicKey(0.14, 0.34, 0.36, 1.0),
					ikCubicKey(0.55, 0.32, 0.28, 1.0),
					ikCubicKey(1.50, 0.22, -0.78, 0.3),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.38, EndTime: 1.50, BlendIn: 0.05},
			{FootRole: RoleFootR, StartTime: 0.38, EndTime: 1.50, BlendIn: 0.05},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Brow::YL": {
				paramCubic(0.00, 0.0),
				paramCubic(0.14, 0.95),
				paramCubic(0.60, 0.70),
				paramCubic(1.50, 0.0),
			},
			"Brow::YR": {
				paramCubic(0.00, 0.0),
				paramCubic(0.14, 0.95),
				paramCubic(0.60, 0.70),
				paramCubic(1.50, 0.0),
			},
			"Mouth::Open": {
				paramCubic(0.00, 0.0),
				paramCubic(0.14, 0.85),
				paramCubic(0.55, 0.45),
				paramCubic(1.50, 0.0),
			},
			"Mouth::Form": {
				paramCubic(0.00, 0.0),
				paramCubic(0.14, -0.55),
				paramCubic(1.50, 0.0),
			},
			"Eye::BlinkL": {
				paramCubic(0.00, 0.0),
				paramCubic(0.95, 0.0),
				paramCubic(1.05, 1.0),
				paramCubic(1.18, 0.0),
				paramCubic(1.50, 0.0),
			},
			"Eye::BlinkR": {
				paramCubic(0.00, 0.0),
				paramCubic(0.95, 0.0),
				paramCubic(1.05, 1.0),
				paramCubic(1.18, 0.0),
				paramCubic(1.50, 0.0),
			},
			"Body::Breath": {
				paramCubic(0.00, 0.2),
				paramCubic(0.14, 1.0),
				paramCubic(1.50, 0.2),
			},
		},
	}
}

// 8. walk_cycle: seamless looping 2-step gait with proportion-normalized leg
// stride IK, alternating stance FootLocks on [0, 0.5] and [0.5, 1.0], pelvis
// bob, and natural opposite arm swing.
func presetWalkCycle() *MotionClipIR {
	return &MotionClipIR{
		Name:     "walk_cycle",
		Duration: 1.0,
		Loop:     true,
		BoneTracks: []BoneTrackIR{
			{
				Role: RoleRoot,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 0, 0, -0.09),
					cubicKey(0.25, 0, 0, -0.03),
					cubicKey(0.50, 0, 0, -0.09),
					cubicKey(0.75, 0, 0, -0.03),
					cubicKey(1.00, 0, 0, -0.09),
				},
			},
			{
				Role: RoleSpine,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 3.0, 0, 0),
					cubicKey(0.25, 0.0, 0, 0),
					cubicKey(0.50, -3.0, 0, 0),
					cubicKey(0.75, 0.0, 0, 0),
					cubicKey(1.00, 3.0, 0, 0),
				},
			},
			{
				Role: RoleChest,
				Keys: []BoneKeyIR{
					cubicKey(0.00, -4.0, 0, 0),
					cubicKey(0.25, 0.0, 0, 0),
					cubicKey(0.50, 4.0, 0, 0),
					cubicKey(0.75, 0.0, 0, 0),
					cubicKey(1.00, -4.0, 0, 0),
				},
			},
			{
				Role: RoleHead,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 2.0, 0, 0),
					cubicKey(0.50, -2.0, 0, 0),
					cubicKey(1.00, 2.0, 0, 0),
				},
			},
			{
				Role: RoleUpperArmL,
				Keys: []BoneKeyIR{
					cubicKey(0.00, -22.0, 0, 0),
					cubicKey(0.25, 0.0, 0, 0),
					cubicKey(0.50, 22.0, 0, 0),
					cubicKey(0.75, 0.0, 0, 0),
					cubicKey(1.00, -22.0, 0, 0),
				},
			},
			{
				Role: RoleForearmL,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 12.0, 0, 0),
					cubicKey(0.50, 26.0, 0, 0),
					cubicKey(1.00, 12.0, 0, 0),
				},
			},
			{
				Role: RoleUpperArmR,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 22.0, 0, 0),
					cubicKey(0.25, 0.0, 0, 0),
					cubicKey(0.50, -22.0, 0, 0),
					cubicKey(0.75, 0.0, 0, 0),
					cubicKey(1.00, 22.0, 0, 0),
				},
			},
			{
				Role: RoleForearmR,
				Keys: []BoneKeyIR{
					cubicKey(0.00, 26.0, 0, 0),
					cubicKey(0.50, 12.0, 0, 0),
					cubicKey(1.00, 26.0, 0, 0),
				},
			},
		},
		IKTracks: []IKTrackIR{
			{
				Name:         "walk_foot_L",
				EffectorRole: RoleFootL,
				AnchorRole:   RoleThighL,
				ScaleBasis:   ScaleBasisLegL,
				Keys: []IKKeyIR{
					ikCubicKey(0.00, 0.24, -0.90, 1.0),
					ikCubicKey(0.25, 0.00, -0.95, 1.0),
					ikCubicKey(0.50, -0.24, -0.90, 1.0),
					ikCubicKey(0.75, 0.00, -0.76, 1.0),
					ikCubicKey(1.00, 0.24, -0.90, 1.0),
				},
			},
			{
				Name:         "walk_foot_R",
				EffectorRole: RoleFootR,
				AnchorRole:   RoleThighR,
				ScaleBasis:   ScaleBasisLegR,
				Keys: []IKKeyIR{
					ikCubicKey(0.00, -0.24, -0.90, 1.0),
					ikCubicKey(0.25, 0.00, -0.76, 1.0),
					ikCubicKey(0.50, 0.24, -0.90, 1.0),
					ikCubicKey(0.75, 0.00, -0.95, 1.0),
					ikCubicKey(1.00, -0.24, -0.90, 1.0),
				},
			},
		},
		FootLocks: []FootLockInterval{
			{FootRole: RoleFootL, StartTime: 0.0, EndTime: 0.5},
			{FootRole: RoleFootR, StartTime: 0.5, EndTime: 1.0},
		},
		ParamTracks: map[string][]ParamKeyIR{
			"Head::Yaw": {
				paramCubic(0.00, -0.07),
				paramCubic(0.50, 0.07),
				paramCubic(1.00, -0.07),
			},
			"Mouth::Form": {
				paramCubic(0.00, 0.25),
				paramCubic(1.00, 0.25),
			},
			"Body::Breath": {
				paramCubic(0.00, 0.2),
				paramCubic(0.25, 0.6),
				paramCubic(0.50, 0.2),
				paramCubic(0.75, 0.6),
				paramCubic(1.00, 0.2),
			},
		},
	}
}
