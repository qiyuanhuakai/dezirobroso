package mcpserver

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/tieraudit"
	"dezirobroso/internal/workspace"
)

func makeV0440MCPProject(t *testing.T, dir string, outfitPrefix string) string {
	t.Helper()
	proj := pilot.New()
	torsoColor := "#885577"
	if outfitPrefix == "winter_" {
		torsoColor = "#334466"
	}
	layers := []pilot.Layer{
		{ID: "l-palm-r", Name: "palm_R", Marks: []pilot.Mark{{ID: "m-palm-r", Stage: pilot.Base, Path: "M 180 150 L 210 150 L 210 190 L 180 190 Z", Color: "#f7dcd0"}}},
		{ID: "l-thumb-r", Name: "thumb_R", Marks: []pilot.Mark{{ID: "m-thumb-r", Stage: pilot.Base, Path: "M 172 155 L 182 155 L 182 180 L 172 180 Z", Color: "#f7dcd0"}}},
		{ID: "l-index-r", Name: "index_R", Marks: []pilot.Mark{{ID: "m-index-r", Stage: pilot.Base, Path: "M 182 122 L 190 122 L 190 152 L 182 152 Z", Color: "#f7dcd0"}}},
		{ID: "l-middle-r", Name: "middle_R", Marks: []pilot.Mark{{ID: "m-middle-r", Stage: pilot.Base, Path: "M 192 118 L 200 118 L 200 152 L 192 152 Z", Color: "#f7dcd0"}}},
		{ID: "l-mouth-cav", Name: "mouth_cavity", Marks: []pilot.Mark{{ID: "m-mouth-cav", Stage: pilot.Base, Path: "M 110 100 L 146 100 L 146 122 L 110 122 Z", Color: "#8b3a4a"}}},
		{ID: "l-mouth-sh", Name: "mouth_shadow_upper", Marks: []pilot.Mark{{ID: "m-mouth-sh", Stage: pilot.Base, Path: "M 112 100 L 144 100 L 144 108 L 112 108 Z", Color: "#5a202c"}}},
		{ID: "l-teeth-up", Name: "teeth_upper", Marks: []pilot.Mark{{ID: "m-teeth-up", Stage: pilot.Base, Path: "M 114 102 L 142 102 L 142 109 L 114 109 Z", Color: "#ffffff"}}},
		{ID: "l-lip-up", Name: "lip_upper", Marks: []pilot.Mark{{ID: "m-lip-up", Stage: pilot.Base, Path: "M 108 98 L 148 98 L 148 103 L 108 103 Z", Color: "#cc6677"}}},
		{ID: "l-lip-lo", Name: "lip_lower", Marks: []pilot.Mark{{ID: "m-lip-lo", Stage: pilot.Base, Path: "M 108 119 L 148 119 L 148 124 L 108 124 Z", Color: "#cc6677"}}},
		{ID: "l-tongue", Name: "tongue_base", Marks: []pilot.Mark{{ID: "m-tongue", Stage: pilot.Base, Path: "M 118 112 L 138 112 L 138 122 L 118 122 Z", Color: "#e07080"}}},
		{ID: "l-sclera-l", Name: "eye_sclera_L", Marks: []pilot.Mark{{ID: "m-sclera-l", Stage: pilot.Base, Path: "M 86 64 L 116 64 L 116 86 L 86 86 Z", Color: "#ffffff"}}},
		{ID: "l-iris-l", Name: "eye_iris_base_L", Marks: []pilot.Mark{{ID: "m-iris-l", Stage: pilot.Base, Path: "M 94 66 L 108 66 L 108 84 L 94 84 Z", Color: "#4a6fa5"}}},
		{ID: "l-pupil-l", Name: "eye_pupil_L", Marks: []pilot.Mark{{ID: "m-pupil-l", Stage: pilot.Base, Path: "M 98 70 L 104 70 L 104 80 L 98 80 Z", Color: "#1c2a44"}}},
		{ID: "l-hi-l", Name: "eye_hi_main_L", Marks: []pilot.Mark{{ID: "m-hi-l", Stage: pilot.Base, Path: "M 96 68 L 101 68 L 101 73 L 96 73 Z", Color: "#ffffff"}}},
		{ID: "l-lash-l", Name: "eye_lash_upper_L", Marks: []pilot.Mark{{ID: "m-lash-l", Stage: pilot.Base, Path: "M 84 62 L 118 62 L 118 67 L 84 67 Z", Color: "#222222"}}},
		{ID: "l-arm-r", Name: "arm_R", Marks: []pilot.Mark{{ID: "m-arm-r", Stage: pilot.Base, Path: "M 40 40 L 68 40 L 68 180 L 40 180 Z", Color: "#f0d0c0"}}},
		{ID: "l-torso", Name: outfitPrefix + "torso", Marks: []pilot.Mark{{ID: "m-torso", Stage: pilot.Base, Path: "M 90 140 L 166 140 L 166 230 L 90 230 Z", Color: torsoColor}}},
	}
	parts := []pilot.MotionPart{
		{ID: "66666666-6666-4666-8666-666666660001", Name: "palm_R", Marks: []string{"m-palm-r"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660002", Name: "thumb_R", Marks: []string{"m-thumb-r"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660003", Name: "index_R", Marks: []string{"m-index-r"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660004", Name: "middle_R", Marks: []string{"m-middle-r"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660005", Name: "mouth_cavity", Marks: []string{"m-mouth-cav"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660006", Name: "mouth_shadow_upper", Marks: []string{"m-mouth-sh"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660007", Name: "teeth_upper", Marks: []string{"m-teeth-up"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660008", Name: "lip_upper", Marks: []string{"m-lip-up"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660009", Name: "lip_lower", Marks: []string{"m-lip-lo"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660010", Name: "tongue_base", Marks: []string{"m-tongue"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660011", Name: "eye_sclera_L", Marks: []string{"m-sclera-l"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660012", Name: "eye_iris_base_L", Marks: []string{"m-iris-l"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660013", Name: "eye_pupil_L", Marks: []string{"m-pupil-l"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660014", Name: "eye_hi_main_L", Marks: []string{"m-hi-l"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660015", Name: "eye_lash_upper_L", Marks: []string{"m-lash-l"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660016", Name: "arm_R", Marks: []string{"m-arm-r"}, ExportEnabled: true},
		{ID: "66666666-6666-4666-8666-666666660017", Name: outfitPrefix + "torso", Marks: []string{"m-torso"}, ExportEnabled: true},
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

func makeSyntheticLimbPNGForMCP(t *testing.T, path string) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 80, 160))
	c := color.NRGBA{R: 240, G: 205, B: 185, A: 255}
	for y := 16; y < 144; y++ {
		for x := 26; x < 54; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode limb png: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
		t.Fatalf("write limb png: %v", err)
	}
}

func TestV0440_MCP_AllSixToolsAndCapabilities(t *testing.T) {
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
	for _, key := range []string{"hand_rig", "vbridger_mouth", "jelly_eye", "joint_cap", "outfit_packer", "tier_audit"} {
		if caps[key] != true {
			t.Errorf("caps[%q] = %v, want true", key, caps[key])
		}
		if engine[key] != true {
			t.Errorf("caps.engine[%q] = %v, want true", key, engine[key])
		}
	}

	projA := makeV0440MCPProject(t, filepath.Join(root, "proj_summer"), "summer_")
	projB := makeV0440MCPProject(t, filepath.Join(root, "proj_winter"), "winter_")

	// Tool 68: workbench_build_hand_rig
	hrRes, err := srv.CallTool("workbench_build_hand_rig", map[string]any{
		"project":       projA,
		"side":          "right",
		"include_flip":  true,
		"socket_z_sort": -72.5,
		"max_curl_deg":  75.0,
		"commit":        true,
	})
	if err != nil {
		t.Fatalf("workbench_build_hand_rig: %v", err)
	}
	if hrRes["status"] != "ok" || hrRes["committed"] != true || hrRes["plan_count"].(int) < 1 {
		t.Fatalf("unexpected hand_rig result: %+v", hrRes)
	}

	// Tool 69: workbench_compile_vbridger_mouth
	vmRes, err := srv.CallTool("workbench_compile_vbridger_mouth", map[string]any{
		"project":              projA,
		"grid_cols":            3,
		"grid_rows":            3,
		"max_open_px":          28.0,
		"enable_vbridger_axes": true,
		"commit":               true,
	})
	if err != nil {
		t.Fatalf("workbench_compile_vbridger_mouth: %v", err)
	}
	if vmRes["status"] != "ok" || vmRes["committed"] != true {
		t.Fatalf("unexpected vbridger_mouth result: %+v", vmRes)
	}

	// Tool 70: workbench_compile_jelly_eye
	jeRes, err := srv.CallTool("workbench_compile_jelly_eye", map[string]any{
		"project":          projA,
		"wave_phase_lag":   0.18,
		"jelly_frequency":  3.2,
		"jelly_damping":    0.32,
		"highlight_detune": 0.15,
		"commit":           true,
	})
	if err != nil {
		t.Fatalf("workbench_compile_jelly_eye: %v", err)
	}
	if jeRes["status"] != "ok" || jeRes["committed"] != true {
		t.Fatalf("unexpected jelly_eye result: %+v", jeRes)
	}

	// Tool 71: workbench_split_joint_capsule (PNG input)
	limbPNG := filepath.Join(root, "limb.png")
	makeSyntheticLimbPNGForMCP(t, limbPNG)
	jcRes, err := srv.CallTool("workbench_split_joint_capsule", map[string]any{
		"input_png":       limbPNG,
		"kind":            "elbow",
		"overlap_ratio":   0.58,
		"bleed_margin_px": 4,
		"generate_crease": true,
	})
	if err != nil {
		t.Fatalf("workbench_split_joint_capsule: %v", err)
	}
	if jcRes["status"] != "ok" {
		t.Fatalf("unexpected joint_cap result: %+v", jcRes)
	}
	for _, k := range []string{"proximal_png", "distal_png", "crease_png", "report_json"} {
		p := asStr(jcRes[k])
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing joint_cap artifact %s (%q): %v", k, p, err)
		}
	}

	// Tool 72: workbench_pack_outfits
	opRes, err := srv.CallTool("workbench_pack_outfits", map[string]any{
		"outfits": []map[string]any{
			{"name": "summer", "project": projA},
			{"name": "winter", "project": projB},
		},
		"switch_param_name":   "Outfit::Select",
		"deduplicate_by_hash": true,
	})
	if err != nil {
		t.Fatalf("workbench_pack_outfits: %v", err)
	}
	packRep := opRes["report"].(*outfitpacker.PackReport)
	if packRep.OutfitCount != 2 || packRep.DeduplicatedParts == 0 {
		t.Fatalf("unexpected pack report: outfits=%d dedup=%d", packRep.OutfitCount, packRep.DeduplicatedParts)
	}

	// Tool 73: workbench_audit_commercial_tier
	taRes, err := srv.CallTool("workbench_audit_commercial_tier", map[string]any{
		"project": projA,
		"title":   "V0440 Test Model",
	})
	if err != nil {
		t.Fatalf("workbench_audit_commercial_tier: %v", err)
	}
	auditRep := taRes["report"].(*tieraudit.TierReport)
	if auditRep.Grade == "" || len(auditRep.Categories) == 0 {
		t.Fatalf("unexpected tier audit report: %+v", auditRep)
	}
	if _, err := os.Stat(asStr(taRes["json_path"])); err != nil {
		t.Fatalf("missing tier audit json: %v", err)
	}
	if _, err := os.Stat(asStr(taRes["md_path"])); err != nil {
		t.Fatalf("missing tier audit md: %v", err)
	}
}
