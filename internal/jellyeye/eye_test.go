package jellyeye

import (
	"fmt"
	"math"
	"testing"
)

func buildCommercialEyeParts() []PartInput {
	defs := []struct {
		suffix string
		cjk    string
		bounds [4]float64
	}{
		{"sclera", "眼白", [4]float64{100, 100, 60, 44}},
		{"sclera_shadow", "眼白阴影", [4]float64{100, 100, 60, 20}},
		{"iris_base", "虹膜", [4]float64{114, 104, 32, 36}},
		{"iris_outer", "虹膜外圈", [4]float64{112, 102, 36, 40}},
		{"iris_glow", "虹膜发光", [4]float64{116, 120, 28, 18}},
		{"pupil", "瞳孔", [4]float64{124, 114, 12, 14}},
		{"hi_main", "主高光", [4]float64{118, 108, 10, 10}},
		{"hi_sub", "副高光", [4]float64{134, 126, 6, 6}},
		{"hi_crescent", "月牙高光", [4]float64{116, 128, 22, 8}},
		{"lash_upper_inner", "上睫毛内", [4]float64{98, 96, 20, 12}},
		{"lash_upper_mid", "上睫毛中", [4]float64{118, 94, 24, 14}},
		{"lash_upper_outer", "上睫毛外", [4]float64{142, 98, 20, 14}},
		{"lash_lower", "下睫毛", [4]float64{104, 138, 52, 8}},
		{"eyelid_crease", "双眼皮", [4]float64{102, 88, 54, 6}},
		{"aegyo_sal", "卧蚕", [4]float64{104, 144, 52, 10}},
		{"closed", "闭眼", [4]float64{98, 118, 64, 10}},
		{"happy", "笑眼", [4]float64{98, 112, 64, 16}},
		{"fx_tear", "眼泪", [4]float64{148, 134, 10, 16}},
		{"fx_sparkle", "闪光", [4]float64{120, 110, 18, 18}},
		{"fx_heart", "爱心", [4]float64{122, 112, 16, 16}},
		{"fx_star", "星星", [4]float64{122, 112, 16, 16}},
		{"fx_dark", "黑化", [4]float64{100, 100, 60, 44}},
	}

	var parts []PartInput
	for _, side := range []struct {
		tok string
		dx  float64
	}{
		{"L", 0},
		{"R", 160},
	} {
		for _, d := range defs {
			parts = append(parts, PartInput{
				PartID: fmt.Sprintf("part_%s_%s", d.suffix, side.tok),
				Name:   fmt.Sprintf("%s_%s", d.cjk, side.tok),
				Bounds: [4]float64{d.bounds[0] + side.dx, d.bounds[1], d.bounds[2], d.bounds[3]},
			})
		}
	}
	return parts
}

func buildLegacy7LayerParts() []PartInput {
	// Legacy 7-layer-per-eye rig (e.g. Shen Hongxue style: single upper lash, single highlight).
	var parts []PartInput
	for _, side := range []struct {
		name string
		tok  string
		dx   float64
	}{
		{"左眼", "left", 0},
		{"右眼", "right", 150},
	} {
		parts = append(parts,
			PartInput{PartID: "sclera_" + side.tok, Name: side.name + "_sclera", Bounds: [4]float64{100 + side.dx, 100, 56, 40}},
			PartInput{PartID: "iris_" + side.tok, Name: side.name + "_iris", Bounds: [4]float64{112 + side.dx, 104, 30, 32}},
			PartInput{PartID: "pupil_" + side.tok, Name: side.name + "_pupil", Bounds: [4]float64{122 + side.dx, 114, 10, 12}},
			PartInput{PartID: "hi_" + side.tok, Name: side.name + "_highlight", Bounds: [4]float64{116 + side.dx, 108, 8, 8}},
			PartInput{PartID: "lash_up_" + side.tok, Name: side.name + "_lashes", Bounds: [4]float64{98 + side.dx, 96, 60, 12}},
			PartInput{PartID: "lash_dn_" + side.tok, Name: side.name + "_lower_lash", Bounds: [4]float64{104 + side.dx, 136, 48, 6}},
			PartInput{PartID: "closed_" + side.tok, Name: side.name + "_closed", Bounds: [4]float64{98 + side.dx, 116, 60, 10}},
		)
	}
	return parts
}

func findParam(plan *JellyEyePlan, name string) *EyeParamSpec {
	for i := range plan.Parameters {
		if plan.Parameters[i].Name == name {
			return &plan.Parameters[i]
		}
	}
	return nil
}

func findChannel(p *EyeParamSpec, partID, prop string) *ChannelSpec {
	for i := range p.Channels {
		if p.Channels[i].PartID == partID && p.Channels[i].Property == prop {
			return &p.Channels[i]
		}
	}
	return nil
}

func TestCommercialFullEye(t *testing.T) {
	parts := buildCommercialEyeParts()
	plan, err := CompileJellyEye(parts, DefaultOptions())
	if err != nil {
		t.Fatalf("CompileJellyEye failed: %v", err)
	}

	if math.Abs(plan.CompletenessScore-1.0) > 1e-6 {
		t.Fatalf("expected CompletenessScore 1.0, got %f (missing: %v)", plan.CompletenessScore, plan.MissingRecommended)
	}
	if len(plan.MissingRecommended) != 0 {
		t.Fatalf("expected no missing recommended roles, got %v", plan.MissingRecommended)
	}

	for _, side := range []EyeSide{EyeLeft, EyeRight} {
		sp := plan.Sides[side]
		if sp == nil {
			t.Fatalf("missing side plan for %s", side)
		}
		if !sp.HasThreeSegLash {
			t.Errorf("side %s expected HasThreeSegLash=true", side)
		}
		if !sp.HasMultiHighlight {
			t.Errorf("side %s expected HasMultiHighlight=true", side)
		}
	}

	// Verify mask wiring: 8 masked roles per eye onto sclera.
	if len(plan.Masks) != 16 {
		t.Fatalf("expected 16 masks (8 per eye), got %d", len(plan.Masks))
	}
	maskMap := make(map[string]MaskSpec)
	for _, m := range plan.Masks {
		if m.Mode != "Mask" {
			t.Errorf("mask %s expected Mode=Mask, got %q", m.PartID, m.Mode)
		}
		maskMap[m.PartID] = m
	}
	for _, tok := range []string{"L", "R"} {
		scleraID := "part_sclera_" + tok
		for _, role := range []string{"sclera_shadow", "iris_base", "iris_outer", "iris_glow", "pupil", "hi_main", "hi_sub", "hi_crescent"} {
			id := fmt.Sprintf("part_%s_%s", role, tok)
			m, ok := maskMap[id]
			if !ok {
				t.Errorf("expected mask for %s", id)
				continue
			}
			if m.SourcePartID != scleraID {
				t.Errorf("mask for %s expected source %s, got %s", id, scleraID, m.SourcePartID)
			}
		}
	}

	// Verify blend modes.
	styleMap := make(map[string]string)
	for _, st := range plan.Styles {
		styleMap[st.PartID] = st.BlendMode
	}
	wantBlend := map[string]string{
		"part_sclera_shadow_L": "Multiply",
		"part_aegyo_sal_L":     "Multiply",
		"part_iris_glow_L":     "Screen",
		"part_hi_crescent_L":   "Screen",
		"part_hi_main_L":       "AddGlow",
		"part_hi_sub_L":        "AddGlow",
		"part_fx_sparkle_L":    "AddGlow",
	}
	for id, want := range wantBlend {
		if got := styleMap[id]; got != want {
			t.Errorf("style for %s: got %q, want %q", id, got, want)
		}
	}

	// Verify emotion toggle params.
	for _, fx := range []string{"EyeFxTear", "EyeFxSparkle", "EyeFxHeart", "EyeFxStar", "EyeFxDark"} {
		p := findParam(plan, fx)
		if p == nil {
			t.Errorf("missing emotion param %s", fx)
			continue
		}
		if len(p.Channels) != 2 {
			t.Errorf("emotion param %s expected 2 channels (L+R), got %d", fx, len(p.Channels))
		}
	}

	// Verify EyeSmile_L lifts lower lash and reveals aegyo_sal + happy.
	smileL := findParam(plan, "EyeSmile_L")
	if smileL == nil {
		t.Fatal("missing EyeSmile_L")
	}
	lowerCh := findChannel(smileL, "part_lash_lower_L", "transform.t.y")
	if lowerCh == nil || lowerCh.Values[1] >= lowerCh.Values[0] {
		t.Errorf("expected EyeSmile_L to lift lower lash upward (negative Y), got %+v", lowerCh)
	}
	if findChannel(smileL, "part_aegyo_sal_L", "opacity") == nil {
		t.Errorf("expected EyeSmile_L to reveal aegyo_sal")
	}
	if findChannel(smileL, "part_happy_L", "opacity") == nil {
		t.Errorf("expected EyeSmile_L to reveal happy eye")
	}

	// Verify layered parallax: |pupil| > |iris| > |highlight|.
	lookXL := findParam(plan, "EyeLookX_L")
	if lookXL == nil {
		t.Fatal("missing EyeLookX_L")
	}
	pupilAmp := math.Abs(float64(findChannel(lookXL, "part_pupil_L", "transform.t.x").Values[2]))
	irisAmp := math.Abs(float64(findChannel(lookXL, "part_iris_base_L", "transform.t.x").Values[2]))
	hiAmp := math.Abs(float64(findChannel(lookXL, "part_hi_main_L", "transform.t.x").Values[2]))
	if !(pupilAmp > irisAmp && irisAmp > hiAmp) {
		t.Errorf("parallax ordering broken: pupil=%.2f iris=%.2f hi=%.2f", pupilAmp, irisAmp, hiAmp)
	}

	// Verify zero "Stepped" interpolate modes anywhere.
	for _, p := range plan.Parameters {
		for _, ch := range p.Channels {
			if ch.InterpolateMode == "Stepped" {
				t.Errorf("param %s channel %s/%s emitted forbidden Stepped mode", p.Name, ch.PartID, ch.Property)
			}
			if ch.InterpolateMode != "Linear" && ch.InterpolateMode != "Nearest" {
				t.Errorf("param %s channel %s/%s emitted invalid mode %q", p.Name, ch.PartID, ch.Property, ch.InterpolateMode)
			}
		}
	}
}

func TestWaveLashLagOrdering(t *testing.T) {
	plan, err := CompileJellyEye(buildCommercialEyeParts(), DefaultOptions())
	if err != nil {
		t.Fatalf("CompileJellyEye failed: %v", err)
	}

	blinkL := findParam(plan, "EyeBlink_L")
	if blinkL == nil {
		t.Fatal("missing EyeBlink_L")
	}
	innerCh := findChannel(blinkL, "part_lash_upper_inner_L", "transform.s.y")
	midCh := findChannel(blinkL, "part_lash_upper_mid_L", "transform.s.y")
	outerCh := findChannel(blinkL, "part_lash_upper_outer_L", "transform.s.y")
	if innerCh == nil || midCh == nil || outerCh == nil {
		t.Fatalf("missing 3-segment wave lash channels on EyeBlink_L")
	}

	// At mid-blink key index 2 (t = 0.5), inner must lead closing (lowest scale.y),
	// mid follows, outer trails (highest scale.y).
	if !(innerCh.Values[2] < midCh.Values[2] && midCh.Values[2] < outerCh.Values[2]) {
		t.Errorf("expected inner < mid < outer at t=0.5, got inner=%.3f mid=%.3f outer=%.3f",
			innerCh.Values[2], midCh.Values[2], outerCh.Values[2])
	}
	// Fully open (last key) and fully closed (first key) should align cleanly.
	if innerCh.Values[0] != midCh.Values[0] || midCh.Values[0] != outerCh.Values[0] {
		t.Errorf("expected aligned closed scale.y, got inner=%.3f mid=%.3f outer=%.3f",
			innerCh.Values[0], midCh.Values[0], outerCh.Values[0])
	}
	if innerCh.Values[4] != 1.0 || midCh.Values[4] != 1.0 || outerCh.Values[4] != 1.0 {
		t.Errorf("expected aligned open scale.y=1.0, got inner=%.3f mid=%.3f outer=%.3f",
			innerCh.Values[4], midCh.Values[4], outerCh.Values[4])
	}
}

func TestDetunedHighlightPendulums(t *testing.T) {
	plan, err := CompileJellyEye(buildCommercialEyeParts(), DefaultOptions())
	if err != nil {
		t.Fatalf("CompileJellyEye failed: %v", err)
	}

	// 4 roles (hi_main, hi_sub, hi_crescent, iris_glow) x 2 sides = 8 pendulums.
	if len(plan.Pendulums) != 8 {
		t.Fatalf("expected 8 detuned pendulums, got %d", len(plan.Pendulums))
	}

	seenFreqs := make(map[float64]string)
	for _, pd := range plan.Pendulums {
		if pd.ModelType != "SpringPendulum" {
			t.Errorf("pendulum %s expected ModelType=SpringPendulum, got %q", pd.ID, pd.ModelType)
		}
		if pd.MapMode != "XY" {
			t.Errorf("pendulum %s expected MapMode=XY, got %q", pd.ID, pd.MapMode)
		}
		if pd.Frequency <= 0 {
			t.Errorf("pendulum %s expected Frequency > 0, got %f", pd.ID, pd.Frequency)
		}
		if pd.AngleDamping <= 0 || pd.AngleDamping > 1 {
			t.Errorf("pendulum %s AngleDamping out of (0,1]: %f", pd.ID, pd.AngleDamping)
		}
		if pd.LengthDamping <= 0 || pd.LengthDamping > 1 {
			t.Errorf("pendulum %s LengthDamping out of (0,1]: %f", pd.ID, pd.LengthDamping)
		}
		if prev, dup := seenFreqs[pd.Frequency]; dup {
			t.Errorf("pendulum %s shares identical frequency %.4f with %s", pd.ID, pd.Frequency, prev)
		}
		seenFreqs[pd.Frequency] = pd.ID
	}
}

func TestLegacy7LayerEye(t *testing.T) {
	plan, err := CompileJellyEye(buildLegacy7LayerParts(), DefaultOptions())
	if err != nil {
		t.Fatalf("CompileJellyEye failed on legacy 7-layer eye: %v", err)
	}

	if plan.CompletenessScore <= 0 || plan.CompletenessScore >= 1.0 {
		t.Fatalf("expected partial completeness score in (0,1), got %f", plan.CompletenessScore)
	}
	for _, side := range []EyeSide{EyeLeft, EyeRight} {
		sp := plan.Sides[side]
		if sp == nil {
			t.Fatalf("missing side plan for %s", side)
		}
		if sp.HasThreeSegLash {
			t.Errorf("legacy eye %s should have HasThreeSegLash=false", side)
		}
		if sp.HasMultiHighlight {
			t.Errorf("legacy eye %s should have HasMultiHighlight=false", side)
		}
	}

	// Single legacy upper lash should still be driven by EyeBlink_L.
	blinkL := findParam(plan, "EyeBlink_L")
	if blinkL == nil {
		t.Fatal("missing EyeBlink_L for legacy eye")
	}
	if findChannel(blinkL, "lash_up_left", "transform.s.y") == nil {
		t.Errorf("expected legacy upper lash to be animated by EyeBlink_L")
	}

	// Still zero Stepped modes.
	for _, p := range plan.Parameters {
		for _, ch := range p.Channels {
			if ch.InterpolateMode == "Stepped" {
				t.Errorf("param %s emitted Stepped mode on legacy eye", p.Name)
			}
		}
	}
}

func TestCompileErrorsOnEmptyOrUnrecognized(t *testing.T) {
	if _, err := CompileJellyEye(nil, DefaultOptions()); err == nil {
		t.Fatal("expected error for nil parts")
	}
	if _, err := CompileJellyEye([]PartInput{{PartID: "bg", Name: "background"}}, DefaultOptions()); err == nil {
		t.Fatal("expected error for unrecognized parts")
	}
}
