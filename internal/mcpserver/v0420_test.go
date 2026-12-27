package mcpserver

import (
	"bytes"
	"context"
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

	// Verify 40 consolidated tools registered and ServerVersion == 0.4.55.
	if ServerVersion != "0.4.65" {
		t.Fatalf("ServerVersion = %q, want 0.4.65", ServerVersion)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("registered tool count = %d, want 40", got)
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
	if nmRes["status"] != "ok" || asStr(nmRes["relight_path"]) == "" ||
		nmRes["mode"] != "composite" || nmRes["face_mode"] != "flat" || nmRes["light_mode"] != "anime" {
		t.Fatalf("unexpected normal map response: %+v", nmRes)
	}
	if _, err := os.Stat(asStr(nmRes["relight_path"])); err != nil {
		t.Fatalf("relight_path missing: %v", err)
	}

	// 1b. workbench_export_inochi with auto_normal_map=true and composite/face-safe flags.
	expRes, err := srv.CallTool("workbench_export_inochi", map[string]any{
		"project":               projOld,
		"format":                "inp",
		"allow_controller_loss": true,
		"auto_normal_map":       true,
		"normal_profile":        "face_sdf",
		"normal_strength":       1.1,
		"normal_mode":           "composite",
		"normal_face_mode":      "flat",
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

func makeHiddenSwapMCPProject(t *testing.T, dir string) (string, string, string, string) {
	t.Helper()
	proj := pilot.New()
	faceID := "11111111-1111-4111-8111-111111111111"
	handDefID := "22222222-2222-4222-8222-222222222222"
	handMicID := "33333333-3333-4333-8333-333333333333"
	micPropID := "44444444-4444-4444-8444-444444444444"

	rev, err := proj.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "face-layer", Name: "face", Marks: []pilot.Mark{
			{ID: "face-m", Stage: pilot.Base, Path: "M 40 20 L 120 20 L 120 100 L 40 100 Z", Color: "#ffd8c4"},
		}},
		{ID: "hand-def-layer", Name: "arm_L", VariantGroup: "hand", VariantName: "default", Marks: []pilot.Mark{
			{ID: "hand-def-m", Stage: pilot.Base, Path: "M 10 105 L 45 105 L 45 150 L 10 150 Z", Color: "#f0c4b0"},
		}},
		{ID: "hand-mic-layer", Name: "arm_L_mic", Alternate: true, VariantGroup: "hand", VariantName: "mic", Marks: []pilot.Mark{
			{ID: "hand-mic-m", Stage: pilot.Base, Path: "M 115 105 L 150 105 L 150 150 L 115 150 Z", Color: "#d48872"},
		}},
		{ID: "mic-prop-layer", Name: "mic_prop", Marks: []pilot.Mark{
			{ID: "mic-prop-m", Stage: pilot.Base, Path: "M 65 110 L 95 110 L 95 150 L 65 150 Z", Color: "#303848"},
		}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 160
	rev.Height = 160
	rev.Brief.Anchors = nil
	rev.MotionParts = []pilot.MotionPart{
		{ID: faceID, Name: "face", Marks: []string{"face-m"}, ExportEnabled: true},
		{ID: handDefID, Name: "arm_L", Marks: []string{"hand-def-m"}, ExportEnabled: true},
		{ID: handMicID, Name: "arm_L_mic", Marks: []string{"hand-mic-m"}, ExportEnabled: true},
		{ID: micPropID, Name: "mic_prop", Marks: []string{"mic-prop-m"}, ExportEnabled: true},
	}
	defZero := float32(0)
	rawRig := pilot.InochiRig{
		Parameters: []pilot.InochiParameter{
			{
				Name:    "MicToggle",
				Keys:    []float32{0, 1},
				Default: &defZero,
				Channels: []pilot.InochiChannel{
					{PartID: micPropID, Property: "opacity", Values: []float32{0, 1}},
				},
			},
		},
	}
	boundRig, err := rev.BindInochiRig(context.Background(), rawRig)
	if err != nil {
		t.Fatalf("BindInochiRig: %v", err)
	}
	rev.Rig = boundRig
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir, handDefID, handMicID, micPropID
}

func TestV0426_MCP_NormalMapVisibilityAndAnimeDefaults(t *testing.T) {
	root, _, srv := makeTestServer(t)
	projDir, handDefID, handMicID, micPropID := makeHiddenSwapMCPProject(t, filepath.Join(root, "proj-hidden-hand"))

	toSet := func(raw any) map[string]bool {
		out := map[string]bool{}
		switch list := raw.(type) {
		case []string:
			for _, s := range list {
				out[s] = true
			}
		case []any:
			for _, item := range list {
				if s, ok := item.(string); ok {
					out[s] = true
				}
			}
		}
		return out
	}

	// 1. Default MCP call: composite + flat + anime + pillow, skips alternate hand & rig opacity-0 mic prop.
	res, err := srv.CallTool("workbench_generate_normal_map", map[string]any{
		"project": projDir,
		"relight": true,
	})
	if err != nil {
		t.Fatalf("workbench_generate_normal_map default: %v", err)
	}
	if res["mode"] != "composite" || res["face_mode"] != "flat" || res["light_mode"] != "anime" || res["profile"] != "pillow" {
		t.Fatalf("unexpected MCP defaults: %+v", res)
	}
	skipped := toSet(res["skipped_hidden_parts"])
	if !skipped[handMicID] || !skipped[micPropID] || skipped[handDefID] {
		t.Fatalf("unexpected skipped_hidden_parts=%v", res["skipped_hidden_parts"])
	}
	rawPNG, err := os.ReadFile(asStr(res["relight_path"]))
	if err != nil {
		t.Fatalf("read relight_path: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		t.Fatalf("decode relight_path: %v", err)
	}
	if _, _, _, a := decoded.At(132, 128).RGBA(); a != 0 {
		t.Fatalf("alternate mic hand leaked into MCP relight: alpha=%d", a)
	}
	if _, _, _, a := decoded.At(80, 130).RGBA(); a != 0 {
		t.Fatalf("rig opacity-0 mic prop leaked into MCP relight: alpha=%d", a)
	}

	// 2. Variant swap via MCP variant map.
	varRes, err := srv.CallTool("workbench_generate_normal_map", map[string]any{
		"project":             projDir,
		"relight":             true,
		"variant":             map[string]any{"hand": "mic"},
		"light_mode":          "rim_only",
		"face_mode":           "sdf_shadow",
		"double_shadow_guard": 0.6,
		"silhouette_weight":   0.75,
		"local_relief":        0.3,
		"rim_strength":        0.25,
	})
	if err != nil {
		t.Fatalf("workbench_generate_normal_map variant: %v", err)
	}
	varSkipped := toSet(varRes["skipped_hidden_parts"])
	if !varSkipped[handDefID] || varSkipped[handMicID] {
		t.Fatalf("unexpected variant skipped_hidden_parts=%v", varRes["skipped_hidden_parts"])
	}

	// 3. include_hidden=true + mode="per_layer" returns all 4 parts with 0 skipped.
	allRes, err := srv.CallTool("workbench_generate_normal_map", map[string]any{
		"project":        projDir,
		"mode":           "per_layer",
		"profile":        "flat",
		"include_hidden": true,
	})
	if err != nil {
		t.Fatalf("workbench_generate_normal_map include_hidden: %v", err)
	}
	if allRes["part_count"] != 4 || len(toSet(allRes["skipped_hidden_parts"])) != 0 {
		t.Fatalf("expected 4 parts and 0 skipped with include_hidden=true, got %+v", allRes)
	}
}
