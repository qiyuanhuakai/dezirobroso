// Package physicspreset provides semantic 2D anime material physics presets,
// part-name inference, and a Root-Mid-Tip multi-stage S-curve cascade planner
// with automatic left/right frequency detuning and XPBD chain generation.
package physicspreset

import (
	"fmt"
	"slices"
	"strings"
)

// PresetID uniquely identifies a semantic 2D anime material physics preset.
type PresetID string

const (
	PresetFineHair     PresetID = "fine_hair"
	PresetLongHair     PresetID = "long_hair"
	PresetHeavyBraid   PresetID = "heavy_braid"
	PresetSilkRibbon   PresetID = "silk_ribbon"
	PresetPleatedSkirt PresetID = "pleated_skirt"
	PresetHeavyCloak   PresetID = "heavy_cloak"
	PresetFluffyTail   PresetID = "fluffy_tail"
)

// DefaultDetuneRatio is the default asymmetric left/right frequency detune
// ratio applied to matched bilateral part pairs (e.g. twin-tails, side locks).
const DefaultDetuneRatio = 0.12

// StageSpec defines a single stage ("root", "mid", or "tip") of a multi-stage
// pendulum cascade.
type StageSpec struct {
	Name           string     `json:"name"`
	ModelType      string     `json:"model_type"`      // "SpringPendulum" or "Pendulum"
	MapMode        string     `json:"map_mode"`        // "XY" or "AngleLength"
	LengthFraction float64    `json:"length_fraction"` // fraction of total part length
	Frequency      float64    `json:"frequency"`       // natural frequency in Hz (> 0)
	AngleDamping   float64    `json:"angle_damping"`   // angular damping in (0, 1]
	LengthDamping  float64    `json:"length_damping"`  // radial damping in (0, 1]
	Gravity        float64    `json:"gravity"`         // normalized gravity (> 0)
	Gain           float64    `json:"gain"`            // output response gain (> 0)
	OutputScale    [2]float64 `json:"output_scale"`    // [x, y] output scaling
	WeightRange    [2]float64 `json:"weight_range"`    // [start, end] mesh weight range in [0, 1]
}

// XPBDSpec configures the companion collision2d XPBD chain solver parameters
// for a material preset.
type XPBDSpec struct {
	Stiffness      float64 `json:"stiffness"`       // 0..1 stretch/bend stiffness
	Damping        float64 `json:"damping"`         // linear velocity drag (1/s, >= 0)
	Friction       float64 `json:"friction"`        // 0..1 Coulomb friction
	ParticleRadius float64 `json:"particle_radius"` // collision radius in px (>= 0)
	GravityY       float64 `json:"gravity_y"`       // downward gravity in px/s^2
	ChainNodes     int     `json:"chain_nodes"`     // particle count (>= 2)
}

// MaterialPreset describes a calibrated semantic material physics preset.
type MaterialPreset struct {
	ID                 PresetID    `json:"id"`
	Label              string      `json:"label"`
	Description        string      `json:"description"`
	Stages             []StageSpec `json:"stages"`
	XPBD               XPBDSpec    `json:"xpbd"`
	DefaultDetuneRatio float64     `json:"default_detune_ratio"`
}

var presetOrder = []PresetID{
	PresetFineHair,
	PresetLongHair,
	PresetHeavyBraid,
	PresetSilkRibbon,
	PresetPleatedSkirt,
	PresetHeavyCloak,
	PresetFluffyTail,
}

var presetRegistry = map[PresetID]MaterialPreset{
	PresetFineHair: {
		ID:          PresetFineHair,
		Label:       "Fine Hair",
		Description: "Lightweight bangs, wisps, and short side locks with crisp high-frequency snap and light damping.",
		Stages: []StageSpec{
			{
				Name:           "root",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.50,
				Frequency:      2.30,
				AngleDamping:   0.42,
				LengthDamping:  0.55,
				Gravity:        0.72,
				Gain:           0.90,
				OutputScale:    [2]float64{0.55, 0.35},
				WeightRange:    [2]float64{0.00, 0.58},
			},
			{
				Name:           "tip",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.50,
				Frequency:      1.75,
				AngleDamping:   0.32,
				LengthDamping:  0.45,
				Gravity:        0.65,
				Gain:           1.05,
				OutputScale:    [2]float64{0.75, 0.45},
				WeightRange:    [2]float64{0.42, 1.00},
			},
		},
		XPBD: XPBDSpec{
			Stiffness:      0.42,
			Damping:        2.20,
			Friction:       0.18,
			ParticleRadius: 3.0,
			GravityY:       680.0,
			ChainNodes:     4,
		},
		DefaultDetuneRatio: DefaultDetuneRatio,
	},
	PresetLongHair: {
		ID:          PresetLongHair,
		Label:       "Long Hair",
		Description: "Smooth flowing 3-stage S-curve cascade tailored for long back hair, twin-tails, and ponytails.",
		Stages: []StageSpec{
			{
				Name:           "root",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.34,
				Frequency:      1.65,
				AngleDamping:   0.48,
				LengthDamping:  0.62,
				Gravity:        0.95,
				Gain:           0.95,
				OutputScale:    [2]float64{0.50, 0.30},
				WeightRange:    [2]float64{0.00, 0.42},
			},
			{
				Name:           "mid",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.36,
				Frequency:      1.25,
				AngleDamping:   0.36,
				LengthDamping:  0.50,
				Gravity:        1.05,
				Gain:           1.15,
				OutputScale:    [2]float64{0.75, 0.45},
				WeightRange:    [2]float64{0.28, 0.76},
			},
			{
				Name:           "tip",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.30,
				Frequency:      0.95,
				AngleDamping:   0.26,
				LengthDamping:  0.40,
				Gravity:        1.10,
				Gain:           1.35,
				OutputScale:    [2]float64{1.00, 0.60},
				WeightRange:    [2]float64{0.60, 1.00},
			},
		},
		XPBD: XPBDSpec{
			Stiffness:      0.28,
			Damping:        1.80,
			Friction:       0.22,
			ParticleRadius: 4.0,
			GravityY:       920.0,
			ChainNodes:     6,
		},
		DefaultDetuneRatio: DefaultDetuneRatio,
	},
	PresetHeavyBraid: {
		ID:          PresetHeavyBraid,
		Label:       "Heavy Braid",
		Description: "Dense braided hair with low frequency, strong downward gravity, and grounded damping.",
		Stages: []StageSpec{
			{
				Name:           "root",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.35,
				Frequency:      1.08,
				AngleDamping:   0.62,
				LengthDamping:  0.72,
				Gravity:        1.45,
				Gain:           0.80,
				OutputScale:    [2]float64{0.40, 0.22},
				WeightRange:    [2]float64{0.00, 0.40},
			},
			{
				Name:           "mid",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.35,
				Frequency:      0.90,
				AngleDamping:   0.56,
				LengthDamping:  0.66,
				Gravity:        1.42,
				Gain:           0.92,
				OutputScale:    [2]float64{0.55, 0.30},
				WeightRange:    [2]float64{0.30, 0.75},
			},
			{
				Name:           "tip",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.30,
				Frequency:      0.74,
				AngleDamping:   0.48,
				LengthDamping:  0.58,
				Gravity:        1.38,
				Gain:           1.05,
				OutputScale:    [2]float64{0.70, 0.38},
				WeightRange:    [2]float64{0.62, 1.00},
			},
		},
		XPBD: XPBDSpec{
			Stiffness:      0.58,
			Damping:        3.60,
			Friction:       0.35,
			ParticleRadius: 6.5,
			GravityY:       1380.0,
			ChainNodes:     5,
		},
		DefaultDetuneRatio: DefaultDetuneRatio,
	},
	PresetSilkRibbon: {
		ID:          PresetSilkRibbon,
		Label:       "Silk Ribbon",
		Description: "Airy cloth ribbons, bows, and scarves with crisp tip lag and low damping for lingering flutter.",
		Stages: []StageSpec{
			{
				Name:           "root",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.30,
				Frequency:      1.90,
				AngleDamping:   0.30,
				LengthDamping:  0.42,
				Gravity:        0.62,
				Gain:           1.05,
				OutputScale:    [2]float64{0.65, 0.40},
				WeightRange:    [2]float64{0.00, 0.38},
			},
			{
				Name:           "mid",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.35,
				Frequency:      1.42,
				AngleDamping:   0.25,
				LengthDamping:  0.34,
				Gravity:        0.58,
				Gain:           1.30,
				OutputScale:    [2]float64{0.95, 0.55},
				WeightRange:    [2]float64{0.25, 0.74},
			},
			{
				Name:           "tip",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.35,
				Frequency:      1.02,
				AngleDamping:   0.20,
				LengthDamping:  0.28,
				Gravity:        0.55,
				Gain:           1.55,
				OutputScale:    [2]float64{1.25, 0.72},
				WeightRange:    [2]float64{0.58, 1.00},
			},
		},
		XPBD: XPBDSpec{
			Stiffness:      0.14,
			Damping:        1.15,
			Friction:       0.12,
			ParticleRadius: 2.5,
			GravityY:       540.0,
			ChainNodes:     7,
		},
		DefaultDetuneRatio: DefaultDetuneRatio,
	},
	PresetPleatedSkirt: {
		ID:          PresetPleatedSkirt,
		Label:       "Pleated Skirt",
		Description: "Structured skirt folds with a stiff waistband root and moderate flare across mid and tip stages.",
		Stages: []StageSpec{
			{
				Name:           "root",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.32,
				Frequency:      2.10,
				AngleDamping:   0.68,
				LengthDamping:  0.78,
				Gravity:        1.18,
				Gain:           0.65,
				OutputScale:    [2]float64{0.32, 0.18},
				WeightRange:    [2]float64{0.00, 0.36},
			},
			{
				Name:           "mid",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.36,
				Frequency:      1.55,
				AngleDamping:   0.50,
				LengthDamping:  0.62,
				Gravity:        1.12,
				Gain:           0.95,
				OutputScale:    [2]float64{0.62, 0.34},
				WeightRange:    [2]float64{0.26, 0.74},
			},
			{
				Name:           "tip",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.32,
				Frequency:      1.18,
				AngleDamping:   0.38,
				LengthDamping:  0.48,
				Gravity:        1.02,
				Gain:           1.22,
				OutputScale:    [2]float64{0.90, 0.48},
				WeightRange:    [2]float64{0.60, 1.00},
			},
		},
		XPBD: XPBDSpec{
			Stiffness:      0.66,
			Damping:        3.20,
			Friction:       0.28,
			ParticleRadius: 5.0,
			GravityY:       1080.0,
			ChainNodes:     4,
		},
		DefaultDetuneRatio: DefaultDetuneRatio,
	},
	PresetHeavyCloak: {
		ID:          PresetHeavyCloak,
		Label:       "Heavy Cloak",
		Description: "Weighted cape or cloak with slow sweeping sway, high gravity, and heavy damping.",
		Stages: []StageSpec{
			{
				Name:           "root",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.34,
				Frequency:      0.96,
				AngleDamping:   0.72,
				LengthDamping:  0.80,
				Gravity:        1.60,
				Gain:           0.72,
				OutputScale:    [2]float64{0.35, 0.18},
				WeightRange:    [2]float64{0.00, 0.38},
			},
			{
				Name:           "mid",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.34,
				Frequency:      0.78,
				AngleDamping:   0.65,
				LengthDamping:  0.74,
				Gravity:        1.55,
				Gain:           0.86,
				OutputScale:    [2]float64{0.52, 0.26},
				WeightRange:    [2]float64{0.28, 0.75},
			},
			{
				Name:           "tip",
				ModelType:      "Pendulum",
				MapMode:        "AngleLength",
				LengthFraction: 0.32,
				Frequency:      0.62,
				AngleDamping:   0.58,
				LengthDamping:  0.68,
				Gravity:        1.48,
				Gain:           1.00,
				OutputScale:    [2]float64{0.68, 0.34},
				WeightRange:    [2]float64{0.60, 1.00},
			},
		},
		XPBD: XPBDSpec{
			Stiffness:      0.48,
			Damping:        4.40,
			Friction:       0.42,
			ParticleRadius: 7.5,
			GravityY:       1520.0,
			ChainNodes:     5,
		},
		DefaultDetuneRatio: DefaultDetuneRatio,
	},
	PresetFluffyTail: {
		ID:          PresetFluffyTail,
		Label:       "Fluffy Tail",
		Description: "Plush bouncy tail driven by SpringPendulum XY dynamics with elastic squash-and-follow-through.",
		Stages: []StageSpec{
			{
				Name:           "root",
				ModelType:      "SpringPendulum",
				MapMode:        "XY",
				LengthFraction: 0.34,
				Frequency:      1.85,
				AngleDamping:   0.38,
				LengthDamping:  0.40,
				Gravity:        0.55,
				Gain:           1.05,
				OutputScale:    [2]float64{0.62, 0.58},
				WeightRange:    [2]float64{0.00, 0.40},
			},
			{
				Name:           "mid",
				ModelType:      "SpringPendulum",
				MapMode:        "XY",
				LengthFraction: 0.34,
				Frequency:      1.45,
				AngleDamping:   0.31,
				LengthDamping:  0.33,
				Gravity:        0.50,
				Gain:           1.25,
				OutputScale:    [2]float64{0.88, 0.82},
				WeightRange:    [2]float64{0.28, 0.76},
			},
			{
				Name:           "tip",
				ModelType:      "SpringPendulum",
				MapMode:        "XY",
				LengthFraction: 0.32,
				Frequency:      1.12,
				AngleDamping:   0.24,
				LengthDamping:  0.26,
				Gravity:        0.45,
				Gain:           1.45,
				OutputScale:    [2]float64{1.12, 1.05},
				WeightRange:    [2]float64{0.60, 1.00},
			},
		},
		XPBD: XPBDSpec{
			Stiffness:      0.54,
			Damping:        1.55,
			Friction:       0.20,
			ParticleRadius: 10.0,
			GravityY:       520.0,
			ChainNodes:     5,
		},
		DefaultDetuneRatio: DefaultDetuneRatio,
	},
}

func clonePreset(p MaterialPreset) MaterialPreset {
	p.Stages = slices.Clone(p.Stages)
	return p
}

// ListPresets returns a deep-copied slice of all 7 calibrated material presets
// in canonical order.
func ListPresets() []MaterialPreset {
	out := make([]MaterialPreset, 0, len(presetOrder))
	for _, id := range presetOrder {
		out = append(out, clonePreset(presetRegistry[id]))
	}
	return out
}

// GetPreset looks up a preset by ID (case-insensitive, allowing '-' or spaces
// in place of '_'). Returns a deep copy or an error if unknown.
func GetPreset(id string) (MaterialPreset, error) {
	norm := strings.TrimSpace(strings.ToLower(id))
	norm = strings.ReplaceAll(norm, "-", "_")
	norm = strings.ReplaceAll(norm, " ", "_")
	if p, ok := presetRegistry[PresetID(norm)]; ok {
		return clonePreset(p), nil
	}
	valid := make([]string, len(presetOrder))
	for i, pid := range presetOrder {
		valid[i] = string(pid)
	}
	return MaterialPreset{}, fmt.Errorf("physicspreset: unknown preset %q (valid: %s)", id, strings.Join(valid, ", "))
}

// InferPresetForPart selects the best matching semantic material preset from a
// part's name and role using English and CJK keywords.
func InferPresetForPart(name, role string) PresetID {
	combined := strings.ToLower(strings.TrimSpace(name + " " + role))

	// Check specific hairstyles that contain "tail" before matching fluffy animal tails.
	if containsAny(combined,
		"twintail", "twin_tail", "twin tail", "ponytail", "pony_tail", "pony tail",
		"双马尾", "马尾",
	) {
		return PresetLongHair
	}

	if containsAny(combined,
		"braid", "plait", "dread", "辫", "麻花辫", "编发",
	) {
		return PresetHeavyBraid
	}

	if containsAny(combined,
		"tail", "foxtail", "cattail", "wolftail", "尾", "尾巴", "毛尾",
	) {
		return PresetFluffyTail
	}

	if containsAny(combined,
		"ribbon", "bow", "scarf", "strap", "tassel", "sash", "streamer", "tie",
		"丝带", "缎带", "飘带", "蝴蝶结", "领结", "流苏", "围巾",
	) {
		return PresetSilkRibbon
	}

	if containsAny(combined,
		"skirt", "pleat", "frill", "hem", "dress", "tutu",
		"裙", "百褶", "裙摆", "荷叶边",
	) {
		return PresetPleatedSkirt
	}

	if containsAny(combined,
		"cloak", "cape", "mantle", "coat", "robe", "poncho", "shawl", "drape",
		"披风", "斗篷", "外套", "大衣", "长袍",
	) {
		return PresetHeavyCloak
	}

	if containsAny(combined,
		"long_hair", "longhair", "long hair", "back_hair", "backhair", "back hair",
		"rear_hair", "rearhair", "rear hair", "side_long", "长发", "后发", "披发",
	) {
		return PresetLongHair
	}

	if containsAny(combined,
		"bang", "ahoge", "fringe", "wisp", "strand", "fine_hair", "short_hair",
		"front_hair", "sidelock", "side_lock", "cheek_hair",
		"刘海", "呆毛", "碎发", "前发", "鬓角", "鬓发", "短发",
	) {
		return PresetFineHair
	}

	return PresetFineHair
}

func containsAny(s string, keywords ...string) bool {
	for _, kw := range keywords {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}
