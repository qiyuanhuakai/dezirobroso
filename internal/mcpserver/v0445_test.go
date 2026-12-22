package mcpserver

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func buildV0445MinimalINP(t *testing.T, name string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for y := 4; y < 20; y++ {
		for x := 4; x < 20; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 150, B: 130, A: 255})
		}
	}
	var texBuf bytes.Buffer
	if err := png.Encode(&texBuf, img); err != nil {
		t.Fatal(err)
	}
	texBytes := texBuf.Bytes()
	puppet := map[string]any{
		"meta": map[string]any{"name": name},
		"nodes": map[string]any{
			"uuid": 1, "name": "Root", "type": "Node", "enabled": true,
			"transform": map[string]any{"trans": []float32{0, 0, 0}, "rot": []float32{0, 0, 0}, "scale": []float32{1, 1}},
			"children": []any{
				map[string]any{
					"uuid": 2, "name": name + "_part", "type": "Part", "enabled": true, "zsort": 0.0,
					"transform": map[string]any{"trans": []float32{0, 0, 0}, "rot": []float32{0, 0, 0}, "scale": []float32{1, 1}},
					"textures":  []int{0},
					"mesh": map[string]any{
						"verts":   []float32{-12, -12, 12, -12, 12, 12, -12, 12},
						"uvs":     []float32{0, 0, 1, 0, 1, 1, 0, 1},
						"indices": []int{0, 1, 2, 0, 2, 3},
					},
					"blend_mode": "Normal",
					"opacity":    1.0,
				},
			},
		},
		"param": []any{
			map[string]any{
				"uuid":        10,
				"name":        "Head::Yaw",
				"is_vec2":     false,
				"min":         []float32{0, 0},
				"max":         []float32{1, 1},
				"defaults":    []float32{0, 0},
				"axis_points": [][]float32{{0, 1}, {0}},
				"bindings": []any{
					map[string]any{
						"node":             2,
						"param_name":       "deform",
						"values":           [][][][]float32{{{{0, 0}, {0, 0}, {0, 0}, {0, 0}}}, {{{3, 0}, {3, 0}, {3, 0}, {3, 0}}}},
						"isSet":            [][]bool{{true}, {true}},
						"interpolate_mode": "Linear",
					},
				},
			},
		},
	}
	jBytes, err := json.Marshal(puppet)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString("TRNSRTS\x00")
	_ = binary.Write(&out, binary.BigEndian, uint32(len(jBytes)))
	out.Write(jBytes)
	out.WriteString("TEX_SECT")
	_ = binary.Write(&out, binary.BigEndian, uint32(1))
	_ = binary.Write(&out, binary.BigEndian, uint32(len(texBytes)))
	out.WriteByte(0)
	out.Write(texBytes)
	return out.Bytes()
}

func TestV0445ProfilesAndConsolidatedTools(t *testing.T) {
	wsDir, _, srv := makeTestServer(t)

	// 1. Version & profile counts
	if ServerVersion != "0.4.45" {
		t.Fatalf("ServerVersion = %q, want 0.4.45", ServerVersion)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("default profile tool count = %d, want 40", got)
	}
	if err := srv.SetProfile("live2d"); err != nil {
		t.Fatalf("SetProfile(live2d): %v", err)
	}
	if got := len(srv.Tools()); got != 37 {
		t.Fatalf("live2d profile tool count = %d, want 37", got)
	}
	if err := srv.SetProfile("pixel"); err != nil {
		t.Fatalf("SetProfile(pixel): %v", err)
	}
	if got := len(srv.Tools()); got != 10 {
		t.Fatalf("pixel profile tool count = %d, want 10", got)
	}
	if err := srv.SetProfile("all"); err != nil {
		t.Fatalf("SetProfile(all): %v", err)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("all profile tool count = %d, want 40", got)
	}

	// 2. 8 new v0.4.45 capability flags
	caps := mustCall(t, srv, "workbench_capabilities", map[string]any{})
	engine := caps["engine"].(map[string]any)
	for _, flag := range []string{
		"split_parity", "combo_stress", "rig_mirror", "corner_synth",
		"part_inpaint", "structural_audit", "outfit_merge_inp", "mcp_profiles",
	} {
		if caps[flag] != true {
			t.Fatalf("capability %q missing or false on top-level", flag)
		}
		if engine[flag] != true {
			t.Fatalf("capability %q missing or false on engine", flag)
		}
	}

	// 3. Test consolidated part_inpaint
	inPNG := filepath.Join(wsDir, "part.png")
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 8; y < 24; y++ {
		for x := 8; x < 24; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 180, G: 120, B: 110, A: 255})
		}
	}
	if f, err := os.Create(inPNG); err != nil {
		t.Fatal(err)
	} else {
		_ = png.Encode(f, img)
		_ = f.Close()
	}
	inpaintRes := mustCall(t, srv, "workbench_part_inpaint", map[string]any{
		"input_png": "part.png",
		"expand_px": 6,
	})
	if inpaintRes["status"] != "ok" {
		t.Fatalf("workbench_part_inpaint status = %v", inpaintRes["status"])
	}

	// 4. Test consolidated audit_rig with split_parity and combo_stress
	inpA := filepath.Join(wsDir, "a.inp")
	inpB := filepath.Join(wsDir, "b.inp")
	if err := os.WriteFile(inpA, buildV0445MinimalINP(t, "a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inpB, buildV0445MinimalINP(t, "b"), 0o644); err != nil {
		t.Fatal(err)
	}
	auditRes := mustCall(t, srv, "workbench_audit_rig", map[string]any{
		"checks":        []any{"split_parity", "combo_stress"},
		"artifact":      "b.inp",
		"parity_before": "a.inp",
	})
	if auditRes["status"] != "ok" {
		t.Fatalf("workbench_audit_rig status = %v", auditRes["status"])
	}
	results := auditRes["results"].(map[string]any)
	if _, ok := results["split_parity"]; !ok {
		t.Fatalf("missing split_parity in audit results")
	}
	if _, ok := results["combo_stress"]; !ok {
		t.Fatalf("missing combo_stress in audit results")
	}

	// 5. Test legacy alias dispatch even when profile is restricted to "pixel"
	if err := srv.SetProfile("pixel"); err != nil {
		t.Fatal(err)
	}
	legacyCaps := mustCall(t, srv, "workbench_audit_inochi_rig", map[string]any{
		"artifact": "a.inp",
	})
	if legacyCaps["parts"] == nil {
		t.Fatalf("legacy alias workbench_audit_inochi_rig returned unexpected result: %v", legacyCaps)
	}
	if err := srv.SetProfile("all"); err != nil {
		t.Fatal(err)
	}

	// 6. Test consolidated rig_mirror, corner_synth, compile_rig_part, mesh_tool, compile_shading, test_motion via error/dispatch checks
	projDir := makeV0440MCPProject(t, filepath.Join(wsDir, "proj"), "base_")
	relProj, err := filepath.Rel(wsDir, projDir)
	if err != nil {
		t.Fatal(err)
	}
	mustCall(t, srv, "workbench_auto_rig_inochi", map[string]any{
		"project": relProj,
		"tier":    "s_plus",
		"commit":  true,
	})
	mustCall(t, srv, "workbench_rig_mirror", map[string]any{
		"project":   relProj,
		"direction": "left_to_right",
		"commit":    false,
	})
	mustCall(t, srv, "workbench_corner_synth", map[string]any{
		"project": relProj,
		"damping": 0.88,
		"commit":  false,
	})
	mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type": "vbridger_mouth",
		"project":   relProj,
		"commit":    false,
	})
	mustCall(t, srv, "workbench_mesh_tool", map[string]any{
		"mode":    "arap",
		"project": relProj,
		"commit":  false,
	})
	mustCall(t, srv, "workbench_compile_shading", map[string]any{
		"mode":    "normal_map",
		"project": relProj,
	})
	mustCall(t, srv, "workbench_test_motion", map[string]any{
		"mode":    "wind_tunnel",
		"project": relProj,
	})
	mustCall(t, srv, "workbench_pack_outfits", map[string]any{
		"merge_inps": []any{
			map[string]any{"name": "Base", "path": "a.inp"},
			map[string]any{"name": "Alt", "path": "b.inp"},
		},
		"out_inp": "merged_mcp.inp",
	})
	if fi, err := os.Stat(filepath.Join(wsDir, "merged_mcp.inp")); err != nil || fi.Size() == 0 {
		t.Fatalf("merged_mcp.inp missing or empty: %v", err)
	}
}
