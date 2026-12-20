package mcpserver

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func makeRiggedMCPProject(t *testing.T, dir string, widenHair bool) string {
	t.Helper()
	proj := pilot.New()
	faceID := "11111111-1111-4111-8111-111111111111"
	hairID := "55555555-5555-4555-8555-555555555555"

	hairPath := "M 36 18 L 124 18 L 124 62 L 36 62 Z"
	if widenHair {
		hairPath = "M 26 14 L 134 14 L 134 70 L 26 70 Z"
	}

	rev, err := proj.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "face-layer", Name: "face", Marks: []pilot.Mark{
			{ID: "face-m", Stage: pilot.Base, Path: "M 40 30 L 120 30 L 120 130 L 40 130 Z", Color: "#f5d7c2"},
		}},
		{ID: "hair-layer", Name: "hair_front", Marks: []pilot.Mark{
			{ID: "hair-m", Stage: pilot.Base, Path: hairPath, Color: "#4c3c72"},
			{ID: "hair-ink", Stage: pilot.Lineart, Path: "M 38 22 Q 80 34 122 22", Color: "#1e162b", Stroke: 3},
		}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 160
	rev.Height = 160
	rev.Brief.Anchors = nil
	rev.Brief.Palette = map[string]string{
		"skin": "#f5d7c2",
		"hair": "#4c3c72",
		"ink":  "#1e162b",
	}
	rev.MotionParts = []pilot.MotionPart{
		{ID: faceID, Name: "face", Marks: []string{"face-m"}, ExportEnabled: true},
		{ID: hairID, Name: "hair_front", Marks: []string{"hair-m", "hair-ink"}, ExportEnabled: true},
	}

	rig, _, err := pilot.AutoRigRevision(&rev, autorig.RigOptions{EnableSkeleton: true})
	if err != nil {
		t.Fatalf("AutoRigRevision: %v", err)
	}
	rev.Rig = rig
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir
}

func TestV0420_MCP_AllFiveToolsAndCapabilities(t *testing.T) {
	root, _, srv := makeTestServer(t)

	// Verify 51 tools registered and ServerVersion == 0.4.25.
	if ServerVersion != "0.4.25" {
		t.Fatalf("ServerVersion = %q, want 0.4.25", ServerVersion)
	}
	if got := len(srv.Tools()); got != 51 {
		t.Fatalf("registered tool count = %d, want 51", got)
	}

	// Verify capabilities advertise all five v0.4.20 features.
	caps, err := srv.CallTool("workbench_capabilities", nil)
	if err != nil {
		t.Fatalf("workbench_capabilities: %v", err)
	}
	engine := caps["engine"].(map[string]any)
	for _, key := range []string{"auto_normal_map", "rig_transfer", "pixel_compile", "mesh_opt", "stroke_vfx"} {
		if caps[key] != true {
			t.Errorf("caps[%q] = %v, want true", key, caps[key])
		}
		if engine[key] != true {
			t.Errorf("caps.engine[%q] = %v, want true", key, engine[key])
		}
	}

	projOld := makeRiggedMCPProject(t, filepath.Join(root, "proj-old"), false)
	projNew := makeRiggedMCPProject(t, filepath.Join(root, "proj-new"), true)

	// 1a. workbench_generate_normal_map (with relight preview).
	nmRes, err := srv.CallTool("workbench_generate_normal_map", map[string]any{
		"project":   projOld,
		"profile":   "pillow",
		"strength":  1.2,
		"relight":   true,
		"cel_steps": 3,
	})
	if err != nil {
		t.Fatalf("workbench_generate_normal_map: %v", err)
	}
	if nmRes["status"] != "ok" || asStr(nmRes["relight_path"]) == "" {
		t.Fatalf("unexpected normal map response: %+v", nmRes)
	}
	if _, err := os.Stat(asStr(nmRes["relight_path"])); err != nil {
		t.Fatalf("relight_path missing: %v", err)
	}

	// 1b. workbench_export_inochi with auto_normal_map=true.
	expRes, err := srv.CallTool("workbench_export_inochi", map[string]any{
		"project":               projOld,
		"format":                "inp",
		"allow_controller_loss": true,
		"auto_normal_map":       true,
		"normal_profile":        "dome",
		"normal_strength":       1.1,
	})
	if err != nil {
		t.Fatalf("workbench_export_inochi(auto_normal_map): %v", err)
	}
	inpBytes, err := os.ReadFile(asStr(expRes["path"]))
	if err != nil {
		t.Fatalf("read exported .inp: %v", err)
	}
	if _, err := inoverify.VerifyINPBytes(inpBytes); err != nil {
		t.Fatalf("VerifyINPBytes: %v", err)
	}

	// 2. workbench_transfer_rig (commit=true onto widened projNew).
	trRes, err := srv.CallTool("workbench_transfer_rig", map[string]any{
		"project":        projNew,
		"source_project": projOld,
		"method":         "hybrid",
		"repair_folds":   true,
		"commit":         true,
	})
	if err != nil {
		t.Fatalf("workbench_transfer_rig: %v", err)
	}
	if trRes["status"] != "ok" || trRes["committed"] != true {
		t.Fatalf("unexpected transfer_rig response: %+v", trRes)
	}
	if _, err := os.Stat(asStr(trRes["rig_path"])); err != nil {
		t.Fatalf("transferred rig_path missing: %v", err)
	}

	// 3. workbench_compile_pixel.
	pxRes, err := srv.CallTool("workbench_compile_pixel", map[string]any{
		"project":        projOld,
		"width":          48,
		"height":         48,
		"max_colors":     8,
		"clean_outline":  true,
		"remove_orphans": true,
		"aseprite":       true,
		"frames":         2,
	})
	if err != nil {
		t.Fatalf("workbench_compile_pixel: %v", err)
	}
	if pxRes["status"] != "ok" {
		t.Fatalf("unexpected compile_pixel response: %+v", pxRes)
	}
	if _, err := os.Stat(asStr(pxRes["scene_json_path"])); err != nil {
		t.Fatalf("scene_json_path missing: %v", err)
	}
	if _, err := os.Stat(asStr(pxRes["aseprite_path"])); err != nil {
		t.Fatalf("aseprite_path missing: %v", err)
	}

	// 4a. workbench_optimize_mesh mode="arap".
	arapRes, err := srv.CallTool("workbench_optimize_mesh", map[string]any{
		"mode":        "arap",
		"project":     projOld,
		"max_stretch": 1.8,
		"commit":      true,
	})
	if err != nil {
		t.Fatalf("workbench_optimize_mesh(arap): %v", err)
	}
	if arapRes["status"] != "ok" || arapRes["committed"] != true {
		t.Fatalf("unexpected arap response: %+v", arapRes)
	}

	// 4b. workbench_optimize_mesh mode="bleed".
	partPNG := filepath.Join(root, "part.png")
	partImg := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := 12; y < 36; y++ {
		for x := 12; x < 36; x++ {
			c := color.NRGBA{235, 190, 165, 255}
			if x == 12 || x == 35 || y == 12 || y == 35 {
				c = color.NRGBA{22, 16, 20, 255}
			}
			partImg.SetNRGBA(x, y, c)
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, partImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partPNG, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	bleedRes, err := srv.CallTool("workbench_optimize_mesh", map[string]any{
		"mode":   "bleed",
		"input":  partPNG,
		"margin": 8,
		"dir_x":  1.0,
		"dir_y":  0.0,
		"cone":   90.0,
		"expand": true,
	})
	if err != nil {
		t.Fatalf("workbench_optimize_mesh(bleed): %v", err)
	}
	if bleedRes["status"] != "ok" || bleedRes["added_pixels"].(int) <= 0 {
		t.Fatalf("unexpected bleed response: %+v", bleedRes)
	}
	if _, err := os.Stat(asStr(bleedRes["path"])); err != nil {
		t.Fatalf("bleed output missing: %v", err)
	}

	// 5a. workbench_stroke_vfx mode="boil".
	boilRes, err := srv.CallTool("workbench_stroke_vfx", map[string]any{
		"project":   projOld,
		"mode":      "boil",
		"frame":     2,
		"amplitude": 1.5,
		"hold":      2,
		"cycle":     3,
	})
	if err != nil {
		t.Fatalf("workbench_stroke_vfx(boil): %v", err)
	}
	if boilRes["status"] != "ok" || boilRes["affected_paths"].(int) <= 0 {
		t.Fatalf("unexpected boil response: %+v", boilRes)
	}
	if _, err := os.Stat(asStr(boilRes["path"])); err != nil {
		t.Fatalf("boil PNG missing: %v", err)
	}

	// 5b. workbench_stroke_vfx mode="growth".
	growthRes, err := srv.CallTool("workbench_stroke_vfx", map[string]any{
		"project":     projOld,
		"mode":        "growth",
		"progress":    0.5,
		"growth_mode": "cascade",
		"ease":        "ease_out",
	})
	if err != nil {
		t.Fatalf("workbench_stroke_vfx(growth): %v", err)
	}
	if growthRes["status"] != "ok" || growthRes["affected_paths"].(int) <= 0 {
		t.Fatalf("unexpected growth response: %+v", growthRes)
	}
	if _, err := os.Stat(asStr(growthRes["path"])); err != nil {
		t.Fatalf("growth PNG missing: %v", err)
	}

	// 5c. workbench_stroke_vfx mode="bake_boil".
	bakeRes, err := srv.CallTool("workbench_stroke_vfx", map[string]any{
		"project":   projOld,
		"mode":      "bake_boil",
		"amplitude": 1.4,
		"hold":      2,
		"cycle":     3,
		"commit":    true,
	})
	if err != nil {
		t.Fatalf("workbench_stroke_vfx(bake_boil): %v", err)
	}
	if bakeRes["status"] != "ok" || bakeRes["committed"] != true {
		t.Fatalf("unexpected bake_boil response: %+v", bakeRes)
	}
}
