package mcpserver

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestV0425_MCP_VersionCapabilitiesAndInspectValueSilhouette(t *testing.T) {
	root, _, srv := makeTestServer(t)

	if ServerVersion != "0.4.65" {
		t.Fatalf("ServerVersion = %q, want 0.4.65", ServerVersion)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("registered tool count = %d, want 40", got)
	}

	// Verify capabilities advertise all v0.4.25 ops, scopes, blend modes, color spaces, effects, and flags.
	caps, err := srv.CallTool("workbench_capabilities", nil)
	if err != nil {
		t.Fatalf("workbench_capabilities: %v", err)
	}
	engine := caps["engine"].(map[string]any)

	toStrings := func(key string) []string {
		raw, ok := engine[key].([]any)
		if !ok {
			t.Fatalf("engine[%q] missing or not array: %T", key, engine[key])
		}
		out := make([]string, len(raw))
		for i, v := range raw {
			out[i], _ = v.(string)
		}
		return out
	}

	ops := toStrings("operations")
	for _, wantOp := range []string{"flood_fill", "expand_stroke", "warp_layer", "split_symmetry", "set_lineart_tint"} {
		if !slices.Contains(ops, wantOp) {
			t.Errorf("operations missing %q", wantOp)
		}
	}
	scopes := toStrings("inspection_scopes")
	for _, wantScope := range []string{"value", "silhouette"} {
		if !slices.Contains(scopes, wantScope) {
			t.Errorf("inspection_scopes missing %q", wantScope)
		}
	}
	blends := toStrings("blend_modes")
	for _, wantBlend := range []string{"hue", "saturation", "color", "luminosity"} {
		if !slices.Contains(blends, wantBlend) {
			t.Errorf("blend_modes missing %q", wantBlend)
		}
	}
	spaces := toStrings("color_spaces")
	if !slices.Contains(spaces, "pigment") {
		t.Errorf("color_spaces missing pigment")
	}
	effects := toStrings("layer_effects")
	for _, wantEff := range []string{
		"inner-shadow", "inner-glow", "bloom", "light-wrap",
		"motion-blur", "radial-blur", "chromatic-aberration", "wet-edge",
	} {
		if !slices.Contains(effects, wantEff) {
			t.Errorf("layer_effects missing %q", wantEff)
		}
	}
	for _, flag := range []string{
		"clip_to_below_chaining", "lineart_tint", "gradient_map_curves_levels",
		"smudge_brush", "pattern_fill", "speedlines", "expand_stroke",
		"custom_stamp_tips", "gradient_along_stroke", "cjk_vertical_path_text",
		"reference_flood_fill", "symmetry", "perspective_lattice_warp",
		"value_silhouette_diagnostics",
	} {
		if engine[flag] != true {
			t.Errorf("engine[%q] = %v, want true", flag, engine[flag])
		}
	}

	// Test workbench_inspect with include_value_check & include_silhouette + PNG outputs.
	projDir := makeRiggedMCPProject(t, filepath.Join(root, "proj-v0425"), false)
	valPNG := filepath.Join(root, "out-value.png")
	silPNG := filepath.Join(root, "out-silhouette.png")
	dualPNG := filepath.Join(root, "out-dual-bg.png")

	res, err := srv.CallTool("workbench_inspect", map[string]any{
		"project":             projDir,
		"include_value_check": true,
		"include_silhouette":  true,
		"value_out":           valPNG,
		"silhouette_out":      silPNG,
		"dual_bg_out":         dualPNG,
		"silhouette_layers":   []any{"face-layer", "hair-layer"},
	})
	if err != nil {
		t.Fatalf("workbench_inspect with value+silhouette failed: %v", err)
	}

	vc, ok := res["value_check"].(map[string]any)
	if !ok {
		t.Fatalf("missing value_check in inspect result: %+v", res)
	}
	if opPx, _ := asInt(vc["opaque_pixels"]); opPx <= 0 {
		t.Fatalf("expected positive opaque_pixels in value_check, got %+v", vc)
	}
	if asStr(vc["image_path"]) != valPNG {
		t.Fatalf("expected value_check.image_path=%q, got %q", valPNG, asStr(vc["image_path"]))
	}

	sil, ok := res["silhouette"].(map[string]any)
	if !ok {
		t.Fatalf("missing silhouette in inspect result: %+v", res)
	}
	if filled, _ := asInt(sil["filled_pixels"]); filled <= 0 {
		t.Fatalf("expected positive filled_pixels in silhouette, got %+v", sil)
	}
	if asStr(sil["image_path"]) != silPNG {
		t.Fatalf("expected silhouette.image_path=%q, got %q", silPNG, asStr(sil["image_path"]))
	}
	if asStr(sil["dual_bg_image_path"]) != dualPNG {
		t.Fatalf("expected silhouette.dual_bg_image_path=%q, got %q", dualPNG, asStr(sil["dual_bg_image_path"]))
	}

	checkPNG := func(path string, wantW, wantH int) {
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("open %s: %v", path, err)
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if img.Bounds().Dx() != wantW || img.Bounds().Dy() != wantH {
			t.Fatalf("%s size = %dx%d, want %dx%d", path, img.Bounds().Dx(), img.Bounds().Dy(), wantW, wantH)
		}
	}
	checkPNG(valPNG, 160, 160)
	checkPNG(silPNG, 160, 160)
	checkPNG(dualPNG, 320, 160)
}
