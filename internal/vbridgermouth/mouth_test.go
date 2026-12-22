package vbridgermouth

import (
	"math"
	"testing"
)

func full13RoleParts() []PartInput {
	return []PartInput{
		{PartID: "p_cavity", Name: "mouth-cavity"},
		{PartID: "p_shadow", Name: "mouth-shadow-upper"},
		{PartID: "p_teeth_u", Name: "teeth-upper"},
		{PartID: "p_teeth_l", Name: "teeth-lower"},
		{PartID: "p_tongue_b", Name: "tongue-base"},
		{PartID: "p_tongue_t", Name: "tongue-tip"},
		{PartID: "p_lip_u", Name: "lip-upper"},
		{PartID: "p_lip_l", Name: "lip-lower"},
		{PartID: "p_corner_l", Name: "lip-corner-l"},
		{PartID: "p_corner_r", Name: "lip-corner-r"},
		{PartID: "p_chin", Name: "chin-shadow"},
		{PartID: "p_puff_l", Name: "cheek-puff-l"},
		{PartID: "p_puff_r", Name: "cheek-puff-r"},
	}
}

func TestDefaultOptions(t *testing.T) {
	opts := DefaultOptions()
	if opts.GridCols != 3 || opts.GridRows != 3 {
		t.Fatalf("unexpected default grid: %dx%d", opts.GridCols, opts.GridRows)
	}
	if opts.MaxOpenPx != 28.0 || opts.MaxWidePx != 14.0 || opts.MaxTongueOutPx != 22.0 {
		t.Fatalf("unexpected default amplitudes: %+v", opts)
	}
	if !opts.EnableVBridgerAxes {
		t.Fatal("expected EnableVBridgerAxes to default to true")
	}
	if opts.ShadowTint != ([3]float64{0.42, 0.25, 0.32}) {
		t.Fatalf("unexpected default ShadowTint: %+v", opts.ShadowTint)
	}
	if opts.ShadowMaxOpacity != 0.55 {
		t.Fatalf("unexpected default ShadowMaxOpacity: %v", opts.ShadowMaxOpacity)
	}
}

func TestFull13RoleVBridgerMouth(t *testing.T) {
	parts := full13RoleParts()
	opts := DefaultOptions()
	plan, err := CompileVBridgerMouth(parts, opts)
	if err != nil {
		t.Fatalf("CompileVBridgerMouth failed: %v", err)
	}

	if plan.VBridgerCoverage != 1.0 {
		t.Fatalf("expected coverage 1.0, got %v", plan.VBridgerCoverage)
	}
	if len(plan.MissingRecommended) != 0 {
		t.Fatalf("expected no missing roles, got %v", plan.MissingRecommended)
	}
	if len(plan.DetectedRoles) != 13 {
		t.Fatalf("expected 13 detected roles, got %d", len(plan.DetectedRoles))
	}

	// Verify 5 masks onto p_cavity.
	if len(plan.Masks) != 5 {
		t.Fatalf("expected 5 masks, got %d: %+v", len(plan.Masks), plan.Masks)
	}
	wantMasked := map[string]bool{
		"p_shadow":   false,
		"p_teeth_u":  false,
		"p_teeth_l":  false,
		"p_tongue_b": false,
		"p_tongue_t": false,
	}
	for _, m := range plan.Masks {
		if m.SourcePartID != "p_cavity" || m.Mode != "Mask" {
			t.Fatalf("unexpected mask spec: %+v", m)
		}
		if _, ok := wantMasked[m.PartID]; !ok {
			t.Fatalf("unexpected masked part: %s", m.PartID)
		}
		wantMasked[m.PartID] = true
	}
	for pid, seen := range wantMasked {
		if !seen {
			t.Fatalf("missing mask for part %s", pid)
		}
	}

	// Verify Multiply shadow styles.
	if len(plan.Styles) != 2 {
		t.Fatalf("expected 2 shadow styles, got %d", len(plan.Styles))
	}
	for _, s := range plan.Styles {
		if s.BlendMode != "Multiply" {
			t.Fatalf("expected Multiply blend mode, got %s", s.BlendMode)
		}
		if s.Tint == nil || *s.Tint != opts.ShadowTint {
			t.Fatalf("unexpected tint for %s: %+v", s.PartID, s.Tint)
		}
		if s.BaseOpacity <= 0 || s.BaseOpacity > opts.ShadowMaxOpacity {
			t.Fatalf("unexpected opacity for %s: %v", s.PartID, s.BaseOpacity)
		}
	}

	// 1 2D grid param + 8 VBridger 1D axes.
	if len(plan.Parameters) != 9 {
		t.Fatalf("expected 9 parameters, got %d", len(plan.Parameters))
	}

	grid := plan.Parameters[0]
	if !grid.IsVec2 {
		t.Fatal("first parameter must be Vec2 grid")
	}
	if len(grid.KeysX) != opts.GridCols || len(grid.KeysY) != opts.GridRows {
		t.Fatalf("unexpected grid key counts: %d x %d", len(grid.KeysX), len(grid.KeysY))
	}
	if grid.KeysX[0] != -1 || grid.KeysX[len(grid.KeysX)-1] != 1 {
		t.Fatalf("expected MouthForm KeysX [-1..1], got %v", grid.KeysX)
	}
	if grid.KeysY[0] != 0 || grid.KeysY[len(grid.KeysY)-1] != 1 {
		t.Fatalf("expected MouthOpen KeysY [0..1], got %v", grid.KeysY)
	}
	expectedLen := opts.GridCols * opts.GridRows
	for _, ch := range grid.Channels {
		if len(ch.Values) != expectedLen {
			t.Fatalf("channel %s.%s length %d != %d", ch.PartID, ch.Property, len(ch.Values), expectedLen)
		}
	}

	// Verify X-major flattened convention (Y varies fastest) on p_cavity transform.t.y:
	// At fixed x (xi=0), ty should increase monotonically with yi (MouthOpen).
	var cavityTY []float32
	for _, ch := range grid.Channels {
		if ch.PartID == "p_cavity" && ch.Property == "transform.t.y" {
			cavityTY = ch.Values
			break
		}
	}
	if cavityTY == nil {
		t.Fatal("missing p_cavity transform.t.y channel")
	}
	if !(cavityTY[0] < cavityTY[1] && cavityTY[1] < cavityTY[2]) {
		t.Fatalf("expected Y to vary fastest and increase with open, got %v", cavityTY)
	}

	// Verify VBridger 1D axes and zero "Stepped" emissions across ALL parameters.
	wantAxes := map[string]string{
		"MouthFunnel":     "mouthFunnel",
		"MouthPucker":     "mouthPucker",
		"MouthShrugUpper": "mouthShrugUpper",
		"MouthShrugLower": "mouthShrugLower",
		"MouthX":          "mouthX",
		"TongueOut":       "tongueOut",
		"CheekPuff_L":     "cheekPuff",
		"CheekPuff_R":     "cheekPuff",
	}
	for _, p := range plan.Parameters {
		if !p.IsVec2 {
			wantSrc, ok := wantAxes[p.Name]
			if !ok {
				t.Fatalf("unexpected 1D parameter: %s", p.Name)
			}
			if p.TrackingSource != wantSrc {
				t.Fatalf("param %s tracking source %q != %q", p.Name, p.TrackingSource, wantSrc)
			}
			delete(wantAxes, p.Name)
		}
		for _, ch := range p.Channels {
			if ch.InterpolateMode != "Linear" && ch.InterpolateMode != "Cubic" {
				t.Fatalf("forbidden interpolate mode %q on %s/%s.%s", ch.InterpolateMode, p.Name, ch.PartID, ch.Property)
			}
			if p.IsVec2 && len(ch.Values) != len(p.KeysX)*len(p.KeysY) {
				t.Fatalf("2D channel length mismatch on %s/%s.%s", p.Name, ch.PartID, ch.Property)
			}
			if !p.IsVec2 && len(ch.Values) != len(p.KeysX) {
				t.Fatalf("1D channel length mismatch on %s/%s.%s", p.Name, ch.PartID, ch.Property)
			}
		}
	}
	if len(wantAxes) != 0 {
		t.Fatalf("missing expected VBridger axes: %v", wantAxes)
	}
}

func TestLegacyTwoLayerMouth(t *testing.T) {
	parts := []PartInput{
		{PartID: "legacy_mouth", Name: "mouth"},
		{PartID: "legacy_inside", Name: "mouth-inside"},
	}
	plan, err := CompileVBridgerMouth(parts, DefaultOptions())
	if err != nil {
		t.Fatalf("CompileVBridgerMouth failed: %v", err)
	}

	if plan.DetectedRoles[RoleMouthLegacy] != "legacy_mouth" {
		t.Fatalf("expected mouth_legacy=legacy_mouth, got %v", plan.DetectedRoles)
	}
	if plan.DetectedRoles[RoleMouthCavity] != "legacy_inside" {
		t.Fatalf("expected mouth_cavity=legacy_inside, got %v", plan.DetectedRoles)
	}
	wantCov := 1.0 / 13.0
	if math.Abs(plan.VBridgerCoverage-wantCov) > 1e-6 {
		t.Fatalf("expected coverage %.6f, got %.6f", wantCov, plan.VBridgerCoverage)
	}
	if len(plan.MissingRecommended) != 12 {
		t.Fatalf("expected 12 missing recommended roles, got %d", len(plan.MissingRecommended))
	}
	if len(plan.Masks) != 0 {
		t.Fatalf("expected 0 masks for 2-layer legacy mouth, got %d", len(plan.Masks))
	}
}

func TestClassifyCJKAndExplicitOverride(t *testing.T) {
	parts := []PartInput{
		{PartID: "cjk_1", Name: "口腔"},
		{PartID: "cjk_2", Name: "口腔阴影"},
		{PartID: "cjk_3", Name: "上牙"},
		{PartID: "cjk_4", Name: "下牙"},
		{PartID: "cjk_5", Name: "舌根"},
		{PartID: "cjk_6", Name: "舌尖"},
		{PartID: "cjk_7", Name: "上唇"},
		{PartID: "cjk_8", Name: "下唇"},
		{PartID: "cjk_9", Name: "左嘴角"},
		{PartID: "cjk_10", Name: "右嘴角"},
		{PartID: "cjk_11", Name: "下巴影"},
		{PartID: "cjk_12", Name: "左鼓腮"},
		{PartID: "cjk_13", Name: "右鼓腮"},
		{PartID: "override_cavity", Name: "unrelated-layer", Role: RoleMouthCavity},
	}

	roles := ClassifyMouthParts(parts)
	if roles[RoleMouthCavity] != "override_cavity" {
		t.Fatalf("explicit Role override failed: got %q", roles[RoleMouthCavity])
	}
	if len(roles) != 13 {
		t.Fatalf("expected 13 roles classified, got %d: %v", len(roles), roles)
	}
}

func TestGridXMajorCustomSizeAndDisabledAxes(t *testing.T) {
	opts := DefaultOptions()
	opts.GridCols = 5
	opts.GridRows = 4
	opts.EnableVBridgerAxes = false

	plan, err := CompileVBridgerMouth(full13RoleParts(), opts)
	if err != nil {
		t.Fatalf("CompileVBridgerMouth failed: %v", err)
	}
	if len(plan.Parameters) != 1 {
		t.Fatalf("expected only 2D grid param when EnableVBridgerAxes=false, got %d", len(plan.Parameters))
	}
	grid := plan.Parameters[0]
	for _, ch := range grid.Channels {
		if len(ch.Values) != 20 {
			t.Fatalf("expected 5x4=20 values, got %d on %s.%s", len(ch.Values), ch.PartID, ch.Property)
		}
		if ch.InterpolateMode == "Stepped" {
			t.Fatalf("unexpected Stepped mode on %s.%s", ch.PartID, ch.Property)
		}
	}
}

func TestGenericTongueFallback(t *testing.T) {
	roles := ClassifyMouthParts([]PartInput{
		{PartID: "t1", Name: "tongue"},
		{PartID: "t2", Name: "舌"},
	})
	if roles[RoleTongueBase] != "t1" || roles[RoleTongueTip] != "t2" {
		t.Fatalf("unexpected tongue fallback mapping: %v", roles)
	}
}

func TestValidationErrors(t *testing.T) {
	if _, err := CompileVBridgerMouth(nil, DefaultOptions()); err == nil {
		t.Fatal("expected error for empty parts")
	}
	if _, err := CompileVBridgerMouth([]PartInput{{PartID: "x", Name: "background-sky"}}, DefaultOptions()); err == nil {
		t.Fatal("expected error when no mouth roles detected")
	}
	badOpts := DefaultOptions()
	badOpts.GridCols = 1
	if _, err := CompileVBridgerMouth(full13RoleParts(), badOpts); err == nil {
		t.Fatal("expected error for GridCols < 2")
	}
}
