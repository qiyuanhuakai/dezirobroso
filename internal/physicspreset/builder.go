package physicspreset

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"dezirobroso/internal/collision2d"
)

// PartDescriptor describes a single rig part to be planned with multi-stage
// pendulums and a companion XPBD collision chain.
type PartDescriptor struct {
	PartID        string     `json:"part_id"`
	Name          string     `json:"name"`
	Side          string     `json:"side"` // "", "left", "right", "center"
	Anchor        [2]float64 `json:"anchor"`
	Tip           [2]float64 `json:"tip"`
	LengthPx      float64    `json:"length_px"`
	ParentID      string     `json:"parent_id"`
	CanvasCenterX float64    `json:"canvas_center_x"`
}

// PlanOptions tunes multi-stage generation and bilateral detuning.
// Zero values for scale fields are treated as 1.0.
type PlanOptions struct {
	StageCount     int     `json:"stage_count"`     // 0 = preset default (2 or 3), clamped to 1..3
	DetuneRatio    float64 `json:"detune_ratio"`    // 0 = preset default (0.12), clamped to 0..0.25
	DisableDetune  bool    `json:"disable_detune"`  // true disables L/R detuning and side stagger
	GravityScale   float64 `json:"gravity_scale"`   // 0 treated as 1.0
	FrequencyScale float64 `json:"frequency_scale"` // 0 treated as 1.0
	DampingScale   float64 `json:"damping_scale"`   // 0 treated as 1.0
	GainScale      float64 `json:"gain_scale"`      // 0 treated as 1.0
}

// PendulumPlan defines one pendulum stage node generated for a part.
type PendulumPlan struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	PartID           string     `json:"part_id"`
	StageName        string     `json:"stage_name"`
	StageIndex       int        `json:"stage_index"`
	ParentID         string     `json:"parent_id"`
	ParameterID      string     `json:"parameter_id"`
	ParameterName    string     `json:"parameter_name"`
	Anchor           [2]float64 `json:"anchor"`
	LengthPx         float64    `json:"length_px"`
	ModelType        string     `json:"model_type"`
	MapMode          string     `json:"map_mode"`
	Frequency        float64    `json:"frequency"`
	AngleDamping     float64    `json:"angle_damping"`
	LengthDamping    float64    `json:"length_damping"`
	Gravity          float64    `json:"gravity"`
	Gain             float64    `json:"gain"`
	OutputScale      [2]float64 `json:"output_scale"`
	WeightRange      [2]float64 `json:"weight_range"`
	DetuneMultiplier float64    `json:"detune_multiplier"`
}

// PartChainPlan pairs a planned part with its XPBD collision chain config.
type PartChainPlan struct {
	PartID           string                  `json:"part_id"`
	Side             string                  `json:"side"`
	DetuneMultiplier float64                 `json:"detune_multiplier"`
	Chain            collision2d.ChainConfig `json:"chain"`
}

// PhysicsPlan holds the full multi-stage pendulum cascade and companion XPBD
// chain configurations generated from a preset and part list.
type PhysicsPlan struct {
	Preset       MaterialPreset  `json:"preset"`
	Pendulums    []PendulumPlan  `json:"pendulums"`
	Chains       []PartChainPlan `json:"chains"`
	DetunedPairs int             `json:"detuned_pairs"`
}

const (
	defaultFallbackLengthPx = 80.0
	minEffectiveLengthPx    = 1.0
	maxDetuneRatio          = 0.25
	centerDeadbandPx        = 4.0
	sameSideStaggerStep     = 0.015
)

// BuildMultiStagePlan generates a Root-Mid-Tip multi-stage S-curve pendulum
// cascade and collision2d XPBD chain configs for parts using presetName.
// Bilateral L/R pairs receive deterministic asymmetric frequency detuning.
func BuildMultiStagePlan(parts []PartDescriptor, presetName string, opts PlanOptions) (*PhysicsPlan, error) {
	preset, err := GetPreset(presetName)
	if err != nil {
		return nil, err
	}

	freqScale, err := normalizeScale("FrequencyScale", opts.FrequencyScale)
	if err != nil {
		return nil, err
	}
	gravScale, err := normalizeScale("GravityScale", opts.GravityScale)
	if err != nil {
		return nil, err
	}
	dampScale, err := normalizeScale("DampingScale", opts.DampingScale)
	if err != nil {
		return nil, err
	}
	gainScale, err := normalizeScale("GainScale", opts.GainScale)
	if err != nil {
		return nil, err
	}

	detuneRatio := resolveDetuneRatio(preset.DefaultDetuneRatio, opts)
	stages := resolveStages(preset.Stages, opts.StageCount)
	preset.Stages = stages

	sides := make([]string, len(parts))
	var leftCount, rightCount int
	for i, p := range parts {
		side := classifySide(p)
		sides[i] = side
		switch side {
		case "left":
			leftCount++
		case "right":
			rightCount++
		}
	}

	detunedPairs := 0
	if detuneRatio > 0 {
		detunedPairs = min(leftCount, rightCount)
	}

	plan := &PhysicsPlan{
		Preset:       preset,
		Pendulums:    make([]PendulumPlan, 0, len(parts)*len(stages)),
		Chains:       make([]PartChainPlan, 0, len(parts)),
		DetunedPairs: detunedPairs,
	}

	sideSeen := map[string]int{}
	for i, p := range parts {
		if !isFinite2(p.Anchor) || !isFinite2(p.Tip) {
			return nil, fmt.Errorf("physicspreset: part %q has non-finite Anchor or Tip coordinates", displayPartName(p, i))
		}
		if math.IsNaN(p.LengthPx) || math.IsInf(p.LengthPx, 0) {
			return nil, fmt.Errorf("physicspreset: part %q has non-finite LengthPx", displayPartName(p, i))
		}

		side := sides[i]
		sideIdx := sideSeen[side]
		sideSeen[side] = sideIdx + 1

		mult := detuneMultiplier(side, sideIdx, detuneRatio)

		partID := strings.TrimSpace(p.PartID)
		if partID == "" {
			partID = sanitizeID(p.Name)
			if partID == "" {
				partID = fmt.Sprintf("part_%d", i)
			}
		}
		displayName := displayPartName(p, i)

		ux, uy, lengthPx := resolveGeometry(p)
		cursor := p.Anchor
		parentID := p.ParentID

		for si, st := range stages {
			stageLen := math.Max(minEffectiveLengthPx, lengthPx*st.LengthFraction)
			id := fmt.Sprintf("%s_%s", sanitizeID(partID), st.Name)
			paramID := fmt.Sprintf("phys_%s", id)
			paramName := fmt.Sprintf("%s [%s]", displayName, st.Name)

			freq := math.Max(0.05, st.Frequency*freqScale*mult)
			angleDamp := clampDamping(st.AngleDamping * dampScale)
			lenDamp := clampDamping(st.LengthDamping * dampScale)
			gravity := math.Max(0.01, st.Gravity*gravScale)
			gain := math.Max(0.01, st.Gain*gainScale)

			plan.Pendulums = append(plan.Pendulums, PendulumPlan{
				ID:               id,
				Name:             fmt.Sprintf("%s %s", displayName, st.Name),
				PartID:           partID,
				StageName:        st.Name,
				StageIndex:       si,
				ParentID:         parentID,
				ParameterID:      paramID,
				ParameterName:    paramName,
				Anchor:           cursor,
				LengthPx:         stageLen,
				ModelType:        st.ModelType,
				MapMode:          st.MapMode,
				Frequency:        freq,
				AngleDamping:     angleDamp,
				LengthDamping:    lenDamp,
				Gravity:          gravity,
				Gain:             gain,
				OutputScale:      st.OutputScale,
				WeightRange:      st.WeightRange,
				DetuneMultiplier: mult,
			})

			parentID = id
			cursor = [2]float64{
				cursor[0] + ux*stageLen,
				cursor[1] + uy*stageLen,
			}
		}

		chainCfg := buildChainConfig(preset, p.Anchor, ux, uy, lengthPx, mult, freqScale, gravScale, dampScale)
		plan.Chains = append(plan.Chains, PartChainPlan{
			PartID:           partID,
			Side:             side,
			DetuneMultiplier: mult,
			Chain:            chainCfg,
		})
	}

	return plan, nil
}

func resolveDetuneRatio(defaultRatio float64, opts PlanOptions) float64 {
	if opts.DisableDetune {
		return 0
	}
	if opts.DetuneRatio < 0 {
		return 0
	}
	if opts.DetuneRatio == 0 {
		return clamp(defaultRatio, 0, maxDetuneRatio)
	}
	if math.IsNaN(opts.DetuneRatio) || math.IsInf(opts.DetuneRatio, 0) {
		return clamp(defaultRatio, 0, maxDetuneRatio)
	}
	return clamp(opts.DetuneRatio, 0, maxDetuneRatio)
}

func detuneMultiplier(side string, idx int, detuneRatio float64) float64 {
	if detuneRatio <= 0 {
		return 1.0
	}
	half := detuneRatio * 0.5
	// Scale intra-side stagger proportionally so tiny detune ratios remain subtle.
	stagger := sameSideStaggerStep * float64(idx%4) * clamp(detuneRatio/DefaultDetuneRatio, 0, 1)
	switch side {
	case "left":
		return clamp(1.0-half-stagger, 0.70, 1.35)
	case "right":
		return clamp(1.0+half+stagger, 0.70, 1.35)
	default:
		if idx == 0 {
			return 1.0
		}
		sign := 1.0
		if idx%2 == 0 {
			sign = -1.0
		}
		return clamp(1.0+sign*stagger, 0.70, 1.35)
	}
}

func resolveStages(base []StageSpec, requested int) []StageSpec {
	if len(base) == 0 {
		return nil
	}
	target := requested
	if target <= 0 {
		target = len(base)
	}
	target = max(1, min(3, target))

	if target == len(base) {
		out := make([]StageSpec, len(base))
		copy(out, base)
		return out
	}

	first := base[0]
	last := base[len(base)-1]

	switch target {
	case 1:
		return []StageSpec{{
			Name:           "root",
			ModelType:      first.ModelType,
			MapMode:        first.MapMode,
			LengthFraction: 1.0,
			Frequency:      avgStages(base, func(s StageSpec) float64 { return s.Frequency }),
			AngleDamping:   avgStages(base, func(s StageSpec) float64 { return s.AngleDamping }),
			LengthDamping:  avgStages(base, func(s StageSpec) float64 { return s.LengthDamping }),
			Gravity:        avgStages(base, func(s StageSpec) float64 { return s.Gravity }),
			Gain:           avgStages(base, func(s StageSpec) float64 { return s.Gain }),
			OutputScale: [2]float64{
				avgStages(base, func(s StageSpec) float64 { return s.OutputScale[0] }),
				avgStages(base, func(s StageSpec) float64 { return s.OutputScale[1] }),
			},
			WeightRange: [2]float64{0.0, 1.0},
		}}
	case 2:
		sum := first.LengthFraction + last.LengthFraction
		if sum <= 0 {
			sum = 1.0
			first.LengthFraction, last.LengthFraction = 0.5, 0.5
		}
		first.Name = "root"
		first.LengthFraction /= sum
		first.WeightRange = [2]float64{0.00, 0.58}
		last.Name = "tip"
		last.LengthFraction /= sum
		last.WeightRange = [2]float64{0.42, 1.00}
		return []StageSpec{first, last}
	default: // 3 stages interpolated from 2-stage preset
		mid := StageSpec{
			Name:           "mid",
			ModelType:      first.ModelType,
			MapMode:        first.MapMode,
			LengthFraction: 0.34,
			Frequency:      0.5 * (first.Frequency + last.Frequency),
			AngleDamping:   0.5 * (first.AngleDamping + last.AngleDamping),
			LengthDamping:  0.5 * (first.LengthDamping + last.LengthDamping),
			Gravity:        0.5 * (first.Gravity + last.Gravity),
			Gain:           0.5 * (first.Gain + last.Gain),
			OutputScale: [2]float64{
				0.5 * (first.OutputScale[0] + last.OutputScale[0]),
				0.5 * (first.OutputScale[1] + last.OutputScale[1]),
			},
			WeightRange: [2]float64{0.28, 0.76},
		}
		first.Name = "root"
		first.LengthFraction = 0.34
		first.WeightRange = [2]float64{0.00, 0.42}
		last.Name = "tip"
		last.LengthFraction = 0.32
		last.WeightRange = [2]float64{0.60, 1.00}
		return []StageSpec{first, mid, last}
	}
}

func resolveGeometry(p PartDescriptor) (ux, uy, lengthPx float64) {
	dx := p.Tip[0] - p.Anchor[0]
	dy := p.Tip[1] - p.Anchor[1]
	dist := math.Hypot(dx, dy)

	if p.LengthPx > 0 {
		lengthPx = p.LengthPx
	} else if dist > 1e-6 {
		lengthPx = dist
	} else {
		lengthPx = defaultFallbackLengthPx
	}
	if lengthPx < minEffectiveLengthPx {
		lengthPx = minEffectiveLengthPx
	}

	if dist > 1e-6 {
		return dx / dist, dy / dist, lengthPx
	}
	return 0, 1, lengthPx
}

func buildChainConfig(
	preset MaterialPreset,
	anchor [2]float64,
	ux, uy, lengthPx float64,
	detuneMult, freqScale, gravScale, dampScale float64,
) collision2d.ChainConfig {
	nodes := preset.XPBD.ChainNodes
	if nodes < 2 {
		nodes = 2
	}

	rest := make([][2]float64, nodes)
	denom := float64(nodes - 1)
	for i := 0; i < nodes; i++ {
		t := float64(i) / denom
		rest[i] = [2]float64{
			anchor[0] + ux*lengthPx*t,
			anchor[1] + uy*lengthPx*t,
		}
	}

	stiffFactor := 1.0 + (freqScale-1.0)*0.35 + (detuneMult-1.0)*0.5
	stiffness := clamp(preset.XPBD.Stiffness*stiffFactor, 0, 1)
	damping := math.Max(0, preset.XPBD.Damping*dampScale)
	friction := clamp(preset.XPBD.Friction, 0, 1)
	radius := math.Max(0, preset.XPBD.ParticleRadius)
	gravityY := preset.XPBD.GravityY * gravScale

	substeps := 4
	iterations := 6
	if preset.ID == PresetSilkRibbon {
		substeps = 6
		iterations = 8
	}

	return collision2d.ChainConfig{
		RestPoints:     rest,
		ParticleRadius: radius,
		Gravity:        [2]float64{0, gravityY},
		Wind:           [2]float64{0, 0},
		Damping:        damping,
		Stiffness:      stiffness,
		Friction:       friction,
		Substeps:       substeps,
		Iterations:     iterations,
	}
}

func classifySide(p PartDescriptor) string {
	switch strings.ToLower(strings.TrimSpace(p.Side)) {
	case "left", "l":
		return "left"
	case "right", "r":
		return "right"
	case "center", "centre", "mid", "middle", "c":
		return "center"
	}

	for _, raw := range []string{p.Name, p.PartID} {
		if side := sideFromText(raw); side != "" {
			return side
		}
	}

	if p.CanvasCenterX > 0 && isFinite(p.Anchor[0]) && isFinite(p.CanvasCenterX) {
		dx := p.Anchor[0] - p.CanvasCenterX
		if dx < -centerDeadbandPx {
			return "left"
		}
		if dx > centerDeadbandPx {
			return "right"
		}
	}

	return "center"
}

func sideFromText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "左") {
		return "left"
	}
	if strings.Contains(s, "右") {
		return "right"
	}
	if strings.Contains(s, "中") {
		return "center"
	}

	lower := strings.ToLower(s)
	tokens := strings.FieldsFunc(lower, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == '/' || unicode.IsSpace(r)
	})
	for _, tok := range tokens {
		switch tok {
		case "left":
			return "left"
		case "right":
			return "right"
		case "center", "centre":
			return "center"
		}
	}
	if len(tokens) > 1 {
		switch tokens[len(tokens)-1] {
		case "l":
			return "left"
		case "r":
			return "right"
		}
	}
	return ""
}

func normalizeScale(name string, v float64) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, fmt.Errorf("physicspreset: %s must be finite and >= 0, got %v", name, v)
	}
	if v == 0 {
		return 1.0, nil
	}
	return v, nil
}

func displayPartName(p PartDescriptor, idx int) string {
	if name := strings.TrimSpace(p.Name); name != "" {
		return name
	}
	if id := strings.TrimSpace(p.PartID); id != "" {
		return id
	}
	return fmt.Sprintf("part_%d", idx)
}

func sanitizeID(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	b.Grow(len(s))
	lastUnderscore := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

func avgStages(stages []StageSpec, fn func(StageSpec) float64) float64 {
	sum := 0.0
	for _, s := range stages {
		sum += fn(s)
	}
	return sum / float64(len(stages))
}

func clampDamping(v float64) float64 {
	return clamp(v, 0.01, 1.0)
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

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFinite2(v [2]float64) bool {
	return isFinite(v[0]) && isFinite(v[1])
}
