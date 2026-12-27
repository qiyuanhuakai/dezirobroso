package mcpserver

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestV0437_MCP_VersionCapabilitiesAndInspectPalette(t *testing.T) {
	root, _, srv := makeTestServer(t)

	if ServerVersion != "0.4.65" {
		t.Fatalf("ServerVersion = %q, want 0.4.65", ServerVersion)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("registered tool count = %d, want 40", got)
	}

	// Verify capabilities advertise all v0.4.37 ops, palette scope, 16 effects, and 13 flags.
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
	for _, wantOp := range []string{
		"project_perspective", "fillet_path", "smooth_path", "blend_paths", "resize_canvas",
	} {
		if !slices.Contains(ops, wantOp) {
			t.Errorf("operations missing %q", wantOp)
		}
	}

	scopes := toStrings("inspection_scopes")
	if !slices.Contains(scopes, "palette") {
		t.Errorf("inspection_scopes missing \"palette\"")
	}

	effects := toStrings("layer_effects")
	if len(effects) != 16 {
		t.Errorf("layer_effects count = %d, want 16 (%v)", len(effects), effects)
	}
	for _, wantEff := range []string{
		"god-rays", "bokeh-blur", "vignette", "film-grain", "halftone-ramp",
	} {
		if !slices.Contains(effects, wantEff) {
			t.Errorf("layer_effects missing %q", wantEff)
		}
	}

	for _, flag := range []string{
		"perspective_grid", "path_fillet_smooth", "ribbon_brush",
		"color_balance_selective_lut", "uv_brush_texture", "anime_atmosphere_fx",
		"halftone_ramp", "art_brush", "path_blend", "speech_bubble",
		"rich_text_spans", "resize_canvas", "palette_audit",
	} {
		if engine[flag] != true {
			t.Errorf("engine[%q] = %v, want true", flag, engine[flag])
		}
		if caps[flag] != true {
			t.Errorf("caps[%q] = %v, want true", flag, caps[flag])
		}
	}

	// Test workbench_inspect with include_palette_audit + palette_out + palette_max_swatches.
	projDir := makeRiggedMCPProject(t, filepath.Join(root, "proj-v0437"), false)
	palPNG := filepath.Join(root, "out-palette.png")

	res, err := srv.CallTool("workbench_inspect", map[string]any{
		"project":               projDir,
		"include_palette_audit": true,
		"palette_out":           palPNG,
		"palette_max_swatches":  4,
	})
	if err != nil {
		t.Fatalf("workbench_inspect with include_palette_audit failed: %v", err)
	}

	pal, ok := res["palette_audit"].(map[string]any)
	if !ok {
		t.Fatalf("missing palette_audit in inspect result: %+v", res)
	}
	if opPx, _ := asInt(pal["opaque_pixels"]); opPx <= 0 {
		t.Fatalf("expected positive opaque_pixels in palette_audit, got %+v", pal)
	}
	if asStr(pal["harmony_scheme"]) == "" {
		t.Fatalf("expected non-empty harmony_scheme, got %+v", pal)
	}
	swatches, ok := pal["dominant_colors"].([]any)
	if !ok || len(swatches) == 0 || len(swatches) > 4 {
		t.Fatalf("expected 1..4 dominant_colors, got %+v", pal["dominant_colors"])
	}
	if asStr(pal["image_path"]) != palPNG {
		t.Fatalf("palette_audit.image_path = %q, want %q", asStr(pal["image_path"]), palPNG)
	}

	f, err := os.Open(palPNG)
	if err != nil {
		t.Fatalf("open palette card PNG %s: %v", palPNG, err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("decode palette card PNG: %v", err)
	}
	if img.Bounds().Dx() != 640 || img.Bounds().Dy() != 160 {
		t.Fatalf("palette card size = %dx%d, want 640x160", img.Bounds().Dx(), img.Bounds().Dy())
	}
}
