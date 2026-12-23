package gripkit

import (
	"fmt"
	"math"
	"strings"
)

// GraspKind identifies a canonical human grasp archetype for prop holding.
type GraspKind string

const (
	// GraspPowerCylinder represents a full-finger cylindrical power wrap (e.g. sword, mic, wand).
	GraspPowerCylinder GraspKind = "power_cylinder"
	// GraspTwoHandRim represents a bilateral rim/edge grip (e.g. gamepad, bow, book).
	GraspTwoHandRim GraspKind = "two_hand_rim"
	// GraspPinchPrecision represents a fine tip pinch (e.g. pen, brush, chopsticks, card).
	GraspPinchPrecision GraspKind = "pinch_precision"
	// GraspCradlePalm represents an upward palm cradle (e.g. cup, bowl, pet, orb).
	GraspCradlePalm GraspKind = "cradle_palm"
	// GraspHookCarry represents a hooked-finger carrying grip (e.g. bag, lantern, umbrella).
	GraspHookCarry GraspKind = "hook_carry"
	// GraspOpenPresent represents an open presenting hand (also used as the safe fallback).
	GraspOpenPresent GraspKind = "open_present"
)

// Anatomical range-of-motion and tendon-coupling limits (degrees).
const (
	MinFingerCurlDeg     = -15.0
	MaxFingerCurlDeg     = 95.0
	MinWristAngleDeg     = -55.0
	MaxWristAngleDeg     = 55.0
	MaxTendonCouplingDeg = 35.0
)

// GraspSpec describes a human grasp archetype and its Inochi2D layering hint.
type GraspSpec struct {
	Kind             GraspKind  `json:"kind"`
	NameEN           string     `json:"name_en"`
	NameCN           string     `json:"name_cn"`
	Description      string     `json:"description"`
	FingerCurlsDeg   [5]float64 `json:"finger_curls_deg"` // [thumb, index, middle, ring, pinky]
	WristRangeDeg    [2]float64 `json:"wrist_range_deg"`  // [min, max]
	RequiresDualHand bool       `json:"requires_dual_hand"`
	ThumbOpposed     bool       `json:"thumb_opposed"`
	KeywordsEN       []string   `json:"keywords_en"`
	KeywordsCN       []string   `json:"keywords_cn"`
	SandwichHint     string     `json:"sandwich_hint"`
}

// HandPoseValidation reports anatomical validity and minimally clamped values for a hand pose.
type HandPoseValidation struct {
	ClampedCurlsDeg [5]float64 `json:"clamped_curls_deg"`
	ClampedWristDeg float64    `json:"clamped_wrist_deg"`
	Valid           bool       `json:"valid"`
	Violations      []string   `json:"violations,omitempty"`
}

var fingerNames = [5]string{"thumb", "index", "middle", "ring", "pinky"}

// Ordered deterministically for ListGraspArchetypes and ResolvePropAffordance.
// Note: cradle_palm is checked before hook_carry so "lantern_base" matches cradle_palm
// before the broader "lantern" keyword in hook_carry.
var graspSpecs = []GraspSpec{
	{
		Kind:           GraspPowerCylinder,
		NameEN:         "Power Cylinder",
		NameCN:         "柱状抓握",
		Description:    "Full-finger wrap around a handle or shaft with opposed thumb locking the front.",
		FingerCurlsDeg: [5]float64{55, 78, 82, 80, 76},
		WristRangeDeg:  [2]float64{-35, 35},
		ThumbOpposed:   true,
		KeywordsEN:     []string{"sword", "blade", "mic", "microphone", "wand", "staff", "baton"},
		KeywordsCN:     []string{"剑", "刀", "话筒", "麦克风", "魔杖", "法杖"},
		SandwichHint:   "palm_back (-71.0) behind shaft; HandSocket (-72.5) holds prop shaft; grip_front (-73.5) wraps curled fingers across front; thumb_front (-74.0) locks over index/middle.",
	},
	{
		Kind:             GraspTwoHandRim,
		NameEN:           "Two-Hand Rim",
		NameCN:           "双手边沿握",
		Description:      "Bilateral grip holding opposite edges or rims of a wide prop with symmetric wrist support.",
		FingerCurlsDeg:   [5]float64{38, 62, 68, 66, 60},
		WristRangeDeg:    [2]float64{-25, 25},
		RequiresDualHand: true,
		ThumbOpposed:     true,
		KeywordsEN:       []string{"gamepad", "controller", "bow", "book", "frame", "steering"},
		KeywordsCN:       []string{"手柄", "弓", "书", "画框", "方向盘"},
		SandwichHint:     "prop_facing-dependent 3-channel topology (PropRig recommended): screen_facing_user puts palm (-71.0) & thumb (-71.5, DodgeMask) behind prop, ulnar_fingers (-73.5, rim_outer) & index (-73.8, rim_top) wrapping medially; display_to_camera puts palm (-71.0) & ulnar_fingers (-71.3, DodgeMask) behind prop, index (-73.2, rim_top) & thumb (-74.0, core_front) in front.",
	},
	{
		Kind:           GraspPinchPrecision,
		NameEN:         "Pinch Precision",
		NameCN:         "精密捏持",
		Description:    "Thumb and index tip opposition with relaxed trailing fingers for fine tool control.",
		FingerCurlsDeg: [5]float64{50, 62, 46, 38, 30},
		WristRangeDeg:  [2]float64{-40, 40},
		ThumbOpposed:   true,
		KeywordsEN:     []string{"pen", "stylus", "brush", "chopsticks", "card", "gem", "needle"},
		KeywordsCN:     []string{"笔", "画笔", "毛笔", "筷子", "卡牌", "宝石", "针"},
		SandwichHint:   "palm_back (-71.0) stays open behind tool; HandSocket (-72.5) anchors slim prop; grip_front (-73.5) shows curled index/middle tip; thumb_front (-74.0) closes pinch directly in front.",
	},
	{
		Kind:           GraspCradlePalm,
		NameEN:         "Cradle Palm",
		NameCN:         "掌心托举",
		Description:    "Open cupped palm supporting an object from underneath without crushing it.",
		FingerCurlsDeg: [5]float64{18, 28, 32, 30, 26},
		WristRangeDeg:  [2]float64{-30, 45},
		ThumbOpposed:   false,
		KeywordsEN:     []string{"cup", "mug", "bowl", "pet", "cat", "rabbit", "orb", "lantern_base"},
		KeywordsCN:     []string{"杯", "茶杯", "碗", "宠物", "猫", "兔", "宝珠"},
		SandwichHint:   "palm_back (-71.0) cups beneath prop; HandSocket (-72.5) sits slightly forward on palm; grip_front (-73.5) curls softly around lower rim; thumb_front (-74.0) steadies near-side edge.",
	},
	{
		Kind:           GraspHookCarry,
		NameEN:         "Hook Carry",
		NameCN:         "钩提携带",
		Description:    "Curled finger hook bearing vertical hanging weight from a handle, bail, or strap.",
		FingerCurlsDeg: [5]float64{25, 72, 76, 74, 68},
		WristRangeDeg:  [2]float64{-20, 20},
		ThumbOpposed:   false,
		KeywordsEN:     []string{"bag", "tote", "lantern", "bucket", "umbrella", "basket"},
		KeywordsCN:     []string{"包", "手提袋", "灯笼", "水桶", "伞", "花篮"},
		SandwichHint:   "palm_back (-71.0) behind strap/handle; HandSocket (-72.5) suspends handle at knuckle groove; grip_front (-73.5) hooks downward across front of handle; thumb_front (-74.0) relaxes beside index.",
	},
	{
		Kind:           GraspOpenPresent,
		NameEN:         "Open Present",
		NameCN:         "张开展示",
		Description:    "Relaxed open palm for gestures, presenting, casting, or unrecognized props.",
		FingerCurlsDeg: [5]float64{10, 12, 16, 18, 20},
		WristRangeDeg:  [2]float64{-50, 50},
		ThumbOpposed:   false,
		KeywordsEN:     []string{"fan_display", "greeting", "palm_show", "magic_cast"},
		KeywordsCN:     []string{"展示", "挥手", "托举", "施法"},
		SandwichHint:   "palm_back (-71.0) shows open palm plane; HandSocket (-72.5) floats accent/prop cleanly above palm; grip_front (-73.5) and thumb_front (-74.0) remain relaxed with minimal occlusion.",
	},
}

func cloneGraspSpec(s GraspSpec) GraspSpec {
	out := s
	if s.KeywordsEN != nil {
		out.KeywordsEN = append([]string(nil), s.KeywordsEN...)
	}
	if s.KeywordsCN != nil {
		out.KeywordsCN = append([]string(nil), s.KeywordsCN...)
	}
	return out
}

// ListGraspArchetypes returns all 6 grasp archetypes in deterministic order.
func ListGraspArchetypes() []GraspSpec {
	out := make([]GraspSpec, len(graspSpecs))
	for i, s := range graspSpecs {
		out[i] = cloneGraspSpec(s)
	}
	return out
}

// GetGraspSpec returns the GraspSpec for kind and true if found.
func GetGraspSpec(kind GraspKind) (GraspSpec, bool) {
	for _, s := range graspSpecs {
		if s.Kind == kind {
			return cloneGraspSpec(s), true
		}
	}
	return GraspSpec{}, false
}

// ResolvePropAffordance matches propName case-insensitively against EN and CN
// keywords across the 6 grasp archetypes. Unrecognized prop names safely fall
// back to GraspOpenPresent so they never trigger an unnatural deforming curl.
func ResolvePropAffordance(propName string) GraspSpec {
	lower := strings.ToLower(strings.TrimSpace(propName))
	if lower != "" {
		for _, s := range graspSpecs {
			for _, kw := range s.KeywordsEN {
				if strings.Contains(lower, strings.ToLower(kw)) {
					return cloneGraspSpec(s)
				}
			}
			for _, kw := range s.KeywordsCN {
				if strings.Contains(lower, kw) {
					return cloneGraspSpec(s)
				}
			}
		}
	}
	fallback, _ := GetGraspSpec(GraspOpenPresent)
	return fallback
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

// ValidateAndClampHandPose checks anatomical range-of-motion limits and tendon
// coupling constraints, returning minimally clamped angles and any violations.
//
// Rules:
//   - Each finger curl in [-15°, 95°].
//   - Wrist angle in [-55°, 55°].
//   - Adjacent tendon coupling: |middle - ring| <= 35° and |ring - pinky| <= 35°.
func ValidateAndClampHandPose(curlsDeg [5]float64, wristDeg float64) HandPoseValidation {
	res := HandPoseValidation{
		ClampedCurlsDeg: curlsDeg,
		ClampedWristDeg: wristDeg,
	}

	// 1. Finger ROM clamp [-15, 95]
	for i := 0; i < 5; i++ {
		clamped := clampFloat(res.ClampedCurlsDeg[i], MinFingerCurlDeg, MaxFingerCurlDeg)
		if math.Abs(clamped-res.ClampedCurlsDeg[i]) > 1e-9 {
			res.Violations = append(res.Violations, fmt.Sprintf(
				"finger %s curl %.2f° outside [%.0f°, %.0f°], clamped to %.2f°",
				fingerNames[i], res.ClampedCurlsDeg[i], MinFingerCurlDeg, MaxFingerCurlDeg, clamped,
			))
			res.ClampedCurlsDeg[i] = clamped
		}
	}

	// 2. Wrist ROM clamp [-55, 55]
	clampedWrist := clampFloat(res.ClampedWristDeg, MinWristAngleDeg, MaxWristAngleDeg)
	if math.Abs(clampedWrist-res.ClampedWristDeg) > 1e-9 {
		res.Violations = append(res.Violations, fmt.Sprintf(
			"wrist angle %.2f° outside [%.0f°, %.0f°], clamped to %.2f°",
			res.ClampedWristDeg, MinWristAngleDeg, MaxWristAngleDeg, clampedWrist,
		))
		res.ClampedWristDeg = clampedWrist
	}

	// 3. Tendon coupling: |middle - ring| <= 35°
	if diff := res.ClampedCurlsDeg[2] - res.ClampedCurlsDeg[3]; math.Abs(diff) > MaxTendonCouplingDeg+1e-9 {
		origM, origR := res.ClampedCurlsDeg[2], res.ClampedCurlsDeg[3]
		excess := math.Abs(diff) - MaxTendonCouplingDeg
		adj := excess / 2.0
		if diff > 0 {
			res.ClampedCurlsDeg[2] -= adj
			res.ClampedCurlsDeg[3] += adj
		} else {
			res.ClampedCurlsDeg[2] += adj
			res.ClampedCurlsDeg[3] -= adj
		}
		res.Violations = append(res.Violations, fmt.Sprintf(
			"tendon coupling |middle(%.2f°)-ring(%.2f°)| = %.2f° exceeds %.0f°, adjusted to %.2f°/%.2f°",
			origM, origR, math.Abs(diff), MaxTendonCouplingDeg, res.ClampedCurlsDeg[2], res.ClampedCurlsDeg[3],
		))
	}

	// 4. Tendon coupling: |ring - pinky| <= 35°
	if diff := res.ClampedCurlsDeg[3] - res.ClampedCurlsDeg[4]; math.Abs(diff) > MaxTendonCouplingDeg+1e-9 {
		origR, origP := res.ClampedCurlsDeg[3], res.ClampedCurlsDeg[4]
		excess := math.Abs(diff) - MaxTendonCouplingDeg
		adj := excess / 2.0
		if diff > 0 {
			res.ClampedCurlsDeg[3] -= adj
			res.ClampedCurlsDeg[4] += adj
		} else {
			res.ClampedCurlsDeg[3] += adj
			res.ClampedCurlsDeg[4] -= adj
		}
		// Keep |middle - ring| <= 35° if adjusting ring opened a gap with middle.
		if mr := res.ClampedCurlsDeg[2] - res.ClampedCurlsDeg[3]; mr > MaxTendonCouplingDeg {
			res.ClampedCurlsDeg[2] = res.ClampedCurlsDeg[3] + MaxTendonCouplingDeg
		} else if mr < -MaxTendonCouplingDeg {
			res.ClampedCurlsDeg[2] = res.ClampedCurlsDeg[3] - MaxTendonCouplingDeg
		}
		res.Violations = append(res.Violations, fmt.Sprintf(
			"tendon coupling |ring(%.2f°)-pinky(%.2f°)| = %.2f° exceeds %.0f°, adjusted to %.2f°/%.2f°",
			origR, origP, math.Abs(diff), MaxTendonCouplingDeg, res.ClampedCurlsDeg[3], res.ClampedCurlsDeg[4],
		))
	}

	res.Valid = len(res.Violations) == 0
	return res
}
