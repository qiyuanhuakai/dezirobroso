package physicspreset

import (
	"math"
	"testing"

	"dezirobroso/internal/collision2d"
)

func TestListAndGetPresets(t *testing.T) {
	presets := ListPresets()
	if len(presets) != 7 {
		t.Fatalf("ListPresets() returned %d presets, want 7", len(presets))
	}

	wantIDs := []PresetID{
		PresetFineHair,
		PresetLongHair,
		PresetHeavyBraid,
		PresetSilkRibbon,
		PresetPleatedSkirt,
		PresetHeavyCloak,
		PresetFluffyTail,
	}

	seen := make(map[PresetID]bool, len(presets))
	for i, p := range presets {
		if p.ID != wantIDs[i] {
			t.Errorf("preset[%d].ID = %q, want %q", i, p.ID, wantIDs[i])
		}
		if seen[p.ID] {
			t.Errorf("duplicate preset ID %q", p.ID)
		}
		seen[p.ID] = true

		if p.Label == "" || p.Description == "" {
			t.Errorf("preset %q missing label or description", p.ID)
		}
		if len(p.Stages) < 2 || len(p.Stages) > 3 {
			t.Errorf("preset %q has %d stages, want 2 or 3", p.ID, len(p.Stages))
		}
		if p.DefaultDetuneRatio != DefaultDetuneRatio {
			t.Errorf("preset %q DefaultDetuneRatio = %.3f, want %.3f", p.ID, p.DefaultDetuneRatio, DefaultDetuneRatio)
		}

		// Validate stage physics invariants and S-curve progression.
		lenSum := 0.0
		for si, st := range p.Stages {
			if st.ModelType != "Pendulum" && st.ModelType != "SpringPendulum" {
				t.Errorf("preset %q stage %q invalid ModelType %q", p.ID, st.Name, st.ModelType)
			}
			if st.MapMode != "AngleLength" && st.MapMode != "XY" {
				t.Errorf("preset %q stage %q invalid MapMode %q", p.ID, st.Name, st.MapMode)
			}
			if st.Frequency <= 0 {
				t.Errorf("preset %q stage %q Frequency = %v, want > 0", p.ID, st.Name, st.Frequency)
			}
			if st.AngleDamping <= 0 || st.AngleDamping > 1 {
				t.Errorf("preset %q stage %q AngleDamping = %v, want in (0, 1]", p.ID, st.Name, st.AngleDamping)
			}
			if st.LengthDamping <= 0 || st.LengthDamping > 1 {
				t.Errorf("preset %q stage %q LengthDamping = %v, want in (0, 1]", p.ID, st.Name, st.LengthDamping)
			}
			if st.Gravity <= 0 {
				t.Errorf("preset %q stage %q Gravity = %v, want > 0", p.ID, st.Name, st.Gravity)
			}
			if st.Gain <= 0 {
				t.Errorf("preset %q stage %q Gain = %v, want > 0", p.ID, st.Name, st.Gain)
			}
			if st.WeightRange[0] < 0 || st.WeightRange[1] > 1 || st.WeightRange[0] >= st.WeightRange[1] {
				t.Errorf("preset %q stage %q invalid WeightRange %v", p.ID, st.Name, st.WeightRange)
			}
			lenSum += st.LengthFraction

			if si > 0 {
				prev := p.Stages[si-1]
				if st.Frequency >= prev.Frequency {
					t.Errorf("preset %q S-curve violated: stage %q freq %.3f >= prev %q freq %.3f",
						p.ID, st.Name, st.Frequency, prev.Name, prev.Frequency)
				}
				if st.AngleDamping >= prev.AngleDamping {
					t.Errorf("preset %q damping cascade violated: stage %q damp %.3f >= prev %q damp %.3f",
						p.ID, st.Name, st.AngleDamping, prev.Name, prev.AngleDamping)
				}
			}
		}
		if math.Abs(lenSum-1.0) > 1e-6 {
			t.Errorf("preset %q stage LengthFraction sum = %.6f, want 1.0", p.ID, lenSum)
		}

		// Validate XPBD spec invariants.
		if p.XPBD.ChainNodes < 2 {
			t.Errorf("preset %q XPBD.ChainNodes = %d, want >= 2", p.ID, p.XPBD.ChainNodes)
		}
		if p.XPBD.Stiffness < 0 || p.XPBD.Stiffness > 1 {
			t.Errorf("preset %q XPBD.Stiffness = %v, want in [0, 1]", p.ID, p.XPBD.Stiffness)
		}
		if p.XPBD.Friction < 0 || p.XPBD.Friction > 1 {
			t.Errorf("preset %q XPBD.Friction = %v, want in [0, 1]", p.ID, p.XPBD.Friction)
		}
		if p.XPBD.Damping < 0 {
			t.Errorf("preset %q XPBD.Damping = %v, want >= 0", p.ID, p.XPBD.Damping)
		}

		// Ensure GetPreset returns a deep copy.
		got, err := GetPreset(string(p.ID))
		if err != nil {
			t.Fatalf("GetPreset(%q) unexpected error: %v", p.ID, err)
		}
		got.Stages[0].Frequency = 999
		recheck, _ := GetPreset(string(p.ID))
		if recheck.Stages[0].Frequency == 999 {
			t.Errorf("GetPreset(%q) mutated global registry", p.ID)
		}
	}

	// Verify distinctive preset personalities.
	fluffy, _ := GetPreset("fluffy_tail")
	for _, st := range fluffy.Stages {
		if st.ModelType != "SpringPendulum" || st.MapMode != "XY" {
			t.Errorf("fluffy_tail stage %q got (%s, %s), want (SpringPendulum, XY)", st.Name, st.ModelType, st.MapMode)
		}
	}

	braid, _ := GetPreset("heavy_braid")
	cloak, _ := GetPreset("heavy_cloak")
	ribbon, _ := GetPreset("silk_ribbon")
	fine, _ := GetPreset("fine_hair")

	if fine.Stages[0].Frequency <= braid.Stages[0].Frequency {
		t.Errorf("fine_hair root freq %.2f should exceed heavy_braid %.2f", fine.Stages[0].Frequency, braid.Stages[0].Frequency)
	}
	if ribbon.Stages[1].AngleDamping >= braid.Stages[1].AngleDamping {
		t.Errorf("silk_ribbon mid damping %.2f should be lower than heavy_braid %.2f", ribbon.Stages[1].AngleDamping, braid.Stages[1].AngleDamping)
	}
	if cloak.Stages[0].Gravity <= fine.Stages[0].Gravity {
		t.Errorf("heavy_cloak root gravity %.2f should exceed fine_hair %.2f", cloak.Stages[0].Gravity, fine.Stages[0].Gravity)
	}

	// Case/hyphen normalization and unknown preset error.
	if _, err := GetPreset("Long-Hair"); err != nil {
		t.Errorf("GetPreset(Long-Hair) failed: %v", err)
	}
	if _, err := GetPreset("does_not_exist"); err == nil {
		t.Errorf("GetPreset(does_not_exist) expected error, got nil")
	}
}

func TestInferPresetForPart(t *testing.T) {
	cases := []struct {
		name string
		role string
		want PresetID
	}{
		{"front_bangs", "hair", PresetFineHair},
		{"呆毛", "hair", PresetFineHair},
		{"hair_back_long", "back_hair", PresetLongHair},
		{"twintail_L", "hair", PresetLongHair},
		{"ponytail", "hair", PresetLongHair},
		{"双马尾_右", "hair", PresetLongHair},
		{"side_braid_L", "hair", PresetHeavyBraid},
		{"麻花辫", "", PresetHeavyBraid},
		{"hair_ribbon_R", "accessory", PresetSilkRibbon},
		{"丝带飘带", "cloth", PresetSilkRibbon},
		{"pleated_skirt", "bottom", PresetPleatedSkirt},
		{"百褶裙摆", "cloth", PresetPleatedSkirt},
		{"heavy_cloak", "outer", PresetHeavyCloak},
		{"披风", "garment", PresetHeavyCloak},
		{"fluffy_foxtail", "tail", PresetFluffyTail},
		{"狐狸尾巴", "accessory", PresetFluffyTail},
		{"mystery_part", "", PresetFineHair},
	}

	for _, tc := range cases {
		got := InferPresetForPart(tc.name, tc.role)
		if got != tc.want {
			t.Errorf("InferPresetForPart(%q, %q) = %q, want %q", tc.name, tc.role, got, tc.want)
		}
	}
}

func TestBuildMultiStagePlanTwinTailDetune(t *testing.T) {
	parts := []PartDescriptor{
		{
			PartID:        "twintail_l",
			Name:          "Twintail_L",
			Anchor:        [2]float64{380, 220},
			Tip:           [2]float64{300, 620},
			ParentID:      "head_bone",
			CanvasCenterX: 512,
		},
		{
			PartID:        "twintail_r",
			Name:          "Twintail_R",
			Anchor:        [2]float64{644, 220},
			Tip:           [2]float64{724, 620},
			ParentID:      "head_bone",
			CanvasCenterX: 512,
		},
	}

	plan, err := BuildMultiStagePlan(parts, "long_hair", PlanOptions{})
	if err != nil {
		t.Fatalf("BuildMultiStagePlan failed: %v", err)
	}
	if plan.DetunedPairs != 1 {
		t.Fatalf("DetunedPairs = %d, want 1", plan.DetunedPairs)
	}
	if len(plan.Pendulums) != 6 {
		t.Fatalf("got %d pendulums, want 6 (2 parts x 3 stages)", len(plan.Pendulums))
	}
	if len(plan.Chains) != 2 {
		t.Fatalf("got %d chains, want 2", len(plan.Chains))
	}

	// Verify parent chaining for root -> mid -> tip.
	if plan.Pendulums[0].ParentID != "head_bone" ||
		plan.Pendulums[1].ParentID != plan.Pendulums[0].ID ||
		plan.Pendulums[2].ParentID != plan.Pendulums[1].ID {
		t.Errorf("broken left stage parent chain: %q -> %q -> %q",
			plan.Pendulums[0].ParentID, plan.Pendulums[1].ParentID, plan.Pendulums[2].ParentID)
	}

	// Verify ~10%-15% L/R frequency separation across all stages.
	for stage := 0; stage < 3; stage++ {
		leftFreq := plan.Pendulums[stage].Frequency
		rightFreq := plan.Pendulums[3+stage].Frequency
		ratio := (rightFreq - leftFreq) / leftFreq
		if ratio < 0.10 || ratio > 0.15 {
			t.Errorf("stage %d L/R freq separation = %.4f (L=%.4f, R=%.4f), want in [0.10, 0.15]",
				stage, ratio, leftFreq, rightFreq)
		}
	}

	// Verify DisableDetune yields identical L/R frequencies.
	nodetune, err := BuildMultiStagePlan(parts, "long_hair", PlanOptions{DisableDetune: true})
	if err != nil {
		t.Fatalf("BuildMultiStagePlan(DisableDetune) failed: %v", err)
	}
	if nodetune.DetunedPairs != 0 {
		t.Errorf("DisableDetune DetunedPairs = %d, want 0", nodetune.DetunedPairs)
	}
	if math.Abs(nodetune.Pendulums[0].Frequency-nodetune.Pendulums[3].Frequency) > 1e-9 {
		t.Errorf("DisableDetune frequencies differ: %v vs %v",
			nodetune.Pendulums[0].Frequency, nodetune.Pendulums[3].Frequency)
	}
}

func TestBuildMultiStagePlanXPBDAndEdgeCases(t *testing.T) {
	// Include degenerate Anchor==Tip and geometry-based L/R classification.
	parts := []PartDescriptor{
		{
			PartID:        "lock_a",
			Name:          "SideLockA",
			Anchor:        [2]float64{420, 180},
			Tip:           [2]float64{420, 180}, // degenerate -> projects downward +Y by default 80px
			CanvasCenterX: 512,
		},
		{
			PartID:        "lock_b",
			Name:          "SideLockB",
			Anchor:        [2]float64{604, 180},
			Tip:           [2]float64{604, 180},
			LengthPx:      120,
			CanvasCenterX: 512,
		},
		{
			PartID:        "ahoge",
			Name:          "呆毛中",
			Anchor:        [2]float64{512, 120},
			Tip:           [2]float64{520, 210},
			CanvasCenterX: 512,
		},
	}

	for _, preset := range ListPresets() {
		for _, stageCount := range []int{0, 1, 2, 3} {
			plan, err := BuildMultiStagePlan(parts, string(preset.ID), PlanOptions{
				StageCount:     stageCount,
				GravityScale:   1.1,
				FrequencyScale: 1.05,
				DampingScale:   0.95,
				GainScale:      1.0,
			})
			if err != nil {
				t.Fatalf("preset %q stageCount=%d failed: %v", preset.ID, stageCount, err)
			}
			if plan.DetunedPairs != 1 {
				t.Errorf("preset %q geometry-inferred DetunedPairs = %d, want 1", preset.ID, plan.DetunedPairs)
			}
			if len(plan.Chains) != len(parts) {
				t.Fatalf("preset %q got %d chains, want %d", preset.ID, len(plan.Chains), len(parts))
			}

			for ci, ch := range plan.Chains {
				solver, err := collision2d.NewChainSolver(ch.Chain)
				if err != nil {
					t.Errorf("preset %q chain[%d] (%s) NewChainSolver failed: %v", preset.ID, ci, ch.PartID, err)
					continue
				}
				pts := solver.Step(1.0/60.0, ch.Chain.RestPoints[0], 0.1, nil)
				for pi, pt := range pts {
					if math.IsNaN(pt[0]) || math.IsInf(pt[0], 0) || math.IsNaN(pt[1]) || math.IsInf(pt[1], 0) {
						t.Errorf("preset %q chain[%d] point[%d] non-finite: %v", preset.ID, ci, pi, pt)
					}
				}
			}

			// Degenerate lock_a must project downward along +Y by default 80px.
			lockARest := plan.Chains[0].Chain.RestPoints
			endY := lockARest[len(lockARest)-1][1]
			if math.Abs(endY-260) > 1e-6 {
				t.Errorf("preset %q degenerate lock_a endY = %.3f, want 260", preset.ID, endY)
			}
			// Degenerate lock_b uses explicit LengthPx=120.
			lockBRest := plan.Chains[1].Chain.RestPoints
			endBY := lockBRest[len(lockBRest)-1][1]
			if math.Abs(endBY-300) > 1e-6 {
				t.Errorf("preset %q degenerate lock_b endY = %.3f, want 300", preset.ID, endBY)
			}
		}
	}

	// Non-finite anchor should return error.
	_, err := BuildMultiStagePlan([]PartDescriptor{{
		PartID: "bad",
		Anchor: [2]float64{math.NaN(), 0},
	}}, "fine_hair", PlanOptions{})
	if err == nil {
		t.Errorf("expected error for NaN anchor, got nil")
	}
}
