package mcpserver

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/foldshading"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func makeV0435MCPProject(t *testing.T, dir string) string {
	t.Helper()
	proj := pilot.New()
	layers := []pilot.Layer{
		{ID: "l-torso", Name: "torso", Marks: []pilot.Mark{{ID: "m-torso", Stage: pilot.Base, Path: "M 88 150 L 168 150 L 168 240 L 88 240 Z", Color: "#5a6b8c"}}},
		{ID: "l-head", Name: "head", Marks: []pilot.Mark{{ID: "m-head", Stage: pilot.Base, Path: "M 88 52 L 168 52 L 168 138 L 88 138 Z", Color: "#f7dcd0"}}},
		{ID: "l-hair-l", Name: "twintail_L", Marks: []pilot.Mark{{ID: "m-hair-l", Stage: pilot.Base, Path: "M 54 62 L 78 62 L 74 206 L 56 206 Z", Color: "#4a3b72"}}},
		{ID: "l-hair-l-sh", Name: "twintail_L_shadow", Marks: []pilot.Mark{{ID: "m-hair-l-sh", Stage: pilot.Base, Path: "M 58 84 L 74 84 L 72 196 L 60 196 Z", Color: "#30244e"}}},
		{ID: "l-hair-l-hl", Name: "twintail_L_highlight", Marks: []pilot.Mark{{ID: "m-hair-l-hl", Stage: pilot.Base, Path: "M 58 92 L 74 92 L 74 106 L 58 106 Z", Color: "#d8ccff"}}},
		{ID: "l-hair-r", Name: "twintail_R", Marks: []pilot.Mark{{ID: "m-hair-r", Stage: pilot.Base, Path: "M 178 62 L 202 62 L 200 206 L 182 206 Z", Color: "#4a3b72"}}},
	}
	parts := []pilot.MotionPart{
		{ID: "44444444-4444-4444-8444-444444440001", Name: "torso", Marks: []string{"m-torso"}, ExportEnabled: true},
		{ID: "44444444-4444-4444-8444-444444440002", Name: "head", Marks: []string{"m-head"}, ExportEnabled: true},
		{ID: "44444444-4444-4444-8444-444444440003", Name: "twintail_L", Marks: []string{"m-hair-l"}, ExportEnabled: true},
		{ID: "44444444-4444-4444-8444-444444440004", Name: "twintail_L_shadow", Marks: []string{"m-hair-l-sh"}, ExportEnabled: true},
		{ID: "44444444-4444-4444-8444-444444440005", Name: "twintail_L_highlight", Marks: []string{"m-hair-l-hl"}, ExportEnabled: true},
		{ID: "44444444-4444-4444-8444-444444440006", Name: "twintail_R", Marks: []string{"m-hair-r"}, ExportEnabled: true},
	}
	rev, err := proj.Revisions[0].RebuildDrawing(nil, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Anchors = nil
	rev.MotionParts = parts
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir
}

func TestV0435_MCP_AllFourToolsAndCapabilities(t *testing.T) {
	root, _, srv := makeTestServer(t)

	if ServerVersion != "0.4.65" {
		t.Fatalf("ServerVersion = %q, want 0.4.65", ServerVersion)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("registered tool count = %d, want 40", got)
	}

	caps, err := srv.CallTool("workbench_capabilities", nil)
	if err != nil {
		t.Fatalf("workbench_capabilities: %v", err)
	}
	engine := caps["engine"].(map[string]any)
	for _, key := range []string{"ribbon_mesh", "physics_preset", "wind_tunnel", "fold_shading"} {
		if caps[key] != true {
			t.Errorf("caps[%q] = %v, want true", key, caps[key])
		}
		if engine[key] != true {
			t.Errorf("caps.engine[%q] = %v, want true", key, engine[key])
		}
	}

	projDir := makeV0435MCPProject(t, filepath.Join(root, "proj"))

	// 1. workbench_generate_ribbon_mesh (commit=true)
	rmRes, err := srv.CallTool("workbench_generate_ribbon_mesh", map[string]any{
		"project":          projDir,
		"parts":            []string{"twintail_L", "twintail_R"},
		"spine_segments":   6,
		"cross_cols":       3,
		"tip_density_bias": 1.5,
		"root_mode":        "top",
		"attach_skeleton":  true,
		"bone_count":       4,
		"commit":           true,
	})
	if err != nil {
		t.Fatalf("workbench_generate_ribbon_mesh: %v", err)
	}
	if rmRes["status"] != "ok" || rmRes["committed"] != true {
		t.Fatalf("unexpected ribbon_mesh result: %+v", rmRes)
	}
	rmRep := rmRes["report"].(*pilot.RibbonMeshRigReport)
	if len(rmRep.Parts) != 2 || rmRep.TotalBonesAdded == 0 {
		t.Fatalf("unexpected ribbon_mesh report: %+v", rmRep)
	}

	// 2a. workbench_apply_physics_preset (list_only=true)
	listRes, err := srv.CallTool("workbench_apply_physics_preset", map[string]any{
		"list_only": true,
	})
	if err != nil {
		t.Fatalf("workbench_apply_physics_preset(list_only): %v", err)
	}
	if listRes["count"] != 7 {
		t.Fatalf("expected 7 presets, got %v", listRes["count"])
	}

	// 2b. workbench_apply_physics_preset (apply + commit=true)
	ppRes, err := srv.CallTool("workbench_apply_physics_preset", map[string]any{
		"project":     projDir,
		"preset":      "long_hair",
		"parts":       []string{"twintail_L", "twintail_R"},
		"stage_count": 3,
		"commit":      true,
	})
	if err != nil {
		t.Fatalf("workbench_apply_physics_preset: %v", err)
	}
	if ppRes["status"] != "ok" || ppRes["committed"] != true {
		t.Fatalf("unexpected physics_preset result: %+v", ppRes)
	}
	if ppRes["pendulum_count"].(int) < 6 || ppRes["detuned_pairs"].(int) < 1 {
		t.Fatalf("expected >= 6 pendulums and >= 1 detuned pair, got %+v", ppRes)
	}

	// 3. workbench_run_wind_tunnel (sheet PNG + JSON report)
	wtRes, err := srv.CallTool("workbench_run_wind_tunnel", map[string]any{
		"project":      projDir,
		"impulse":      "head_flick_stop",
		"duration_sec": 1.0,
		"fps":          30,
		"preset":       "long_hair",
	})
	if err != nil {
		t.Fatalf("workbench_run_wind_tunnel: %v", err)
	}
	if wtRes["status"] != "ok" || wtRes["frame_count"].(int) <= 0 {
		t.Fatalf("unexpected wind_tunnel result: %+v", wtRes)
	}
	rawSheet, err := os.ReadFile(asStr(wtRes["sheet_path"]))
	if err != nil {
		t.Fatalf("read wind_tunnel sheet: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(rawSheet)); err != nil {
		t.Fatalf("decode wind_tunnel sheet png: %v", err)
	}
	if _, err := os.Stat(asStr(wtRes["json_path"])); err != nil {
		t.Fatalf("missing wind_tunnel json report: %v", err)
	}

	// 4. workbench_compile_fold_shading (commit=true)
	fsRes, err := srv.CallTool("workbench_compile_fold_shading", map[string]any{
		"project":              projDir,
		"parts":                []string{"twintail_L"},
		"highlight_blend_mode": "AddGlow",
		"shadow_base_opacity":  0.08,
		"shadow_max_opacity":   0.70,
		"highlight_slide_gain": 0.60,
		"max_slide_px":         16.0,
		"commit":               true,
	})
	if err != nil {
		t.Fatalf("workbench_compile_fold_shading: %v", err)
	}
	if fsRes["status"] != "ok" || fsRes["committed"] != true {
		t.Fatalf("unexpected fold_shading result: %+v", fsRes)
	}
	fsPlan := fsRes["plan"].(*foldshading.FoldShadingPlan)
	if len(fsPlan.Styles) < 2 {
		t.Fatalf("expected >= 2 fold shading styles (shadow + highlight), got %+v", fsPlan.Styles)
	}
}
