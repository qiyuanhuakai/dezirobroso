package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var (
	buildEngineOnce sync.Once
	builtEnginePath string
	builtEngineErr  error
)

func testEnginePath(t *testing.T) string {
	t.Helper()
	buildEngineOnce.Do(func() {
		dir, err := os.MkdirTemp("", "dezirobroso-mcp-engine-")
		if err != nil {
			builtEngineErr = err
			return
		}
		exeName := "dezirobroso"
		if runtime.GOOS == "windows" {
			exeName += ".exe"
		}
		out := filepath.Join(dir, exeName)
		repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			builtEngineErr = err
			return
		}
		cmd := exec.Command("go", "build", "-o", out, "./cmd/dezirobroso")
		cmd.Dir = repoRoot
		if raw, err := cmd.CombinedOutput(); err != nil {
			builtEngineErr = errors.New(string(raw) + ": " + err.Error())
			return
		}
		builtEnginePath = out
	})
	if builtEngineErr != nil {
		t.Fatalf("build dezirobroso CLI: %v", builtEngineErr)
	}
	return builtEnginePath
}

func makeTestServer(t *testing.T) (string, *Workspace, *Server) {
	t.Helper()
	root := t.TempDir()
	ws, err := NewWorkspace(root, filepath.Join(root, "artifacts"), testEnginePath(t))
	if err != nil {
		t.Fatalf("NewWorkspace: %v", err)
	}
	return ws.Root, ws, NewServer(ws)
}

func writePlan(t *testing.T, root, filename string, plan map[string]any) string {
	t.Helper()
	p := filepath.Join(root, filename)
	if err := writeJSONFile(p, plan); err != nil {
		t.Fatalf("writePlan: %v", err)
	}
	return p
}

func makeBuiltinProject(t *testing.T, root string, ws *Workspace) string {
	t.Helper()
	proj := filepath.Join(root, "builtin-portrait")
	if _, err := ws.Run("init", proj); err != nil {
		t.Fatalf("init builtin: %v", err)
	}
	return proj
}

func makeVariantProject(t *testing.T, root string, srv *Server) string {
	t.Helper()
	plan := map[string]any{
		"format": "dezirobroso-plan-p0b-v1",
		"canvas": []int{128, 128},
		"brief":  map[string]any{"title": "Variant Portrait", "prompt": "Variant test", "anchors": map[string]any{}},
		"shapes": map[string]any{},
		"layers": []map[string]any{
			{
				"id":   "face-base",
				"name": "Face Base",
				"marks": []map[string]any{{
					"id": "face-fill", "stage": "base", "color": "#f6dcc6",
					"path": "M 24 24 L 104 24 L 104 104 L 24 104 Z",
				}},
			},
			{
				"id": "mouth-neutral", "name": "Mouth Neutral",
				"variant_group": "expr", "variant_name": "neutral",
				"marks": []map[string]any{{
					"id": "mouth-neutral-line", "stage": "lineart", "color": "#2a1b16", "stroke": 3,
					"path": "M 48 80 L 80 80",
				}},
			},
			{
				"id": "mouth-smile", "name": "Mouth Smile", "alternate": true,
				"variant_group": "expr", "variant_name": "smile",
				"marks": []map[string]any{{
					"id": "mouth-smile-line", "stage": "lineart", "color": "#b43c3c", "stroke": 3,
					"path": "M 46 76 Q 64 94 82 76",
				}},
			},
		},
	}
	planPath := writePlan(t, root, "variant-plan.json", plan)
	res, err := srv.CallTool("workbench_init", map[string]any{"source_plan": planPath})
	if err != nil {
		t.Fatalf("workbench_init variant: %v", err)
	}
	return asStr(res["project"])
}

func writeTestPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func mustCall(t *testing.T, srv *Server, tool string, args map[string]any) map[string]any {
	t.Helper()
	res, err := srv.CallTool(tool, args)
	if err != nil {
		t.Fatalf("%s failed: %v", tool, err)
	}
	return res
}

func mustFailContaining(t *testing.T, srv *Server, tool string, args map[string]any, substr string) {
	t.Helper()
	_, err := srv.CallTool(tool, args)
	if err == nil {
		t.Fatalf("%s expected error containing %q, got nil", tool, substr)
	}
	if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(substr)) {
		t.Fatalf("%s error = %q, want substring %q", tool, err.Error(), substr)
	}
}

var expectedTools = map[string]bool{
	// 1. Core (11)
	"workbench_capabilities":       true,
	"workbench_init":               true,
	"workbench_init_reference_ink": true,
	"workbench_fork_drawing":       true,
	"workbench_inspect":            true,
	"workbench_pick":               true,
	"workbench_plan_edit":          true,
	"workbench_preview_edit":       true,
	"workbench_commit":             true,
	"workbench_restore_revision":   true,
	"workbench_export_drawing":     true,
	// 2. Reference & Audits (6)
	"workbench_ref_audit":          true,
	"workbench_variant":            true,
	"workbench_align_reference":    true,
	"workbench_review_likeness":    true,
	"workbench_diagnose_reference": true,
	"workbench_diagnose_region":    true,
	// 3. OpenRaster (2)
	"workbench_inspect_ora":     true,
	"workbench_split_ora_layer": true,
	// 4. Pixel (7)
	"workbench_import_pixel":         true,
	"workbench_edit_pixel":           true,
	"workbench_replace_pixel_frame":  true,
	"workbench_pixel_animation":      true,
	"workbench_export_pixel":         true,
	"workbench_compare_pixel_frames": true,
	"workbench_pixel_review":         true,
	// 5. Replay & Soundtrack (4)
	"workbench_replay_timeline": true,
	"workbench_replay_frame":    true,
	"workbench_replay_export":   true,
	"workbench_soundtrack":      true,
	// 6. Inochi2D & Pet (16)
	"workbench_inspect_inochi":       true,
	"workbench_render_inochi":        true,
	"workbench_export_inochi":        true,
	"workbench_measure_layers":       true,
	"workbench_auto_rig_inochi":      true,
	"workbench_import_pet":           true,
	"workbench_edit_inochi":         true,
	"workbench_sync_inochi_texture": true,
	"workbench_edit_pet_rig":        true,
	"workbench_prepare_live_cloth":  true,
	"workbench_audit_inochi_rig":    true,
	"workbench_transition_audit":    true,
	"workbench_check_inochi_capture": true,
	"workbench_verify_inochi":       true,
	"workbench_review_motion":       true,
	"workbench_sweep_inochi":        true,
	// 7. v0.4.20 Normal Map, Rig Transfer, Pixel Compiler, Mesh Opt & VFX (5)
	"workbench_generate_normal_map": true,
	"workbench_transfer_rig":        true,
	"workbench_compile_pixel":       true,
	"workbench_optimize_mesh":       true,
	"workbench_stroke_vfx":          true,
	// 8. v0.4.30 MotionFX, 2.5D Head-Turn, Cast Shadows, Prosody, Retarget & Collision2D (6)
	"workbench_apply_motion_fx":      true,
	"workbench_synthesize_head_turn": true,
	"workbench_compile_cast_shadows": true,
	"workbench_choreograph_prosody":  true,
	"workbench_retarget_motion":      true,
	"workbench_audit_collisions":     true,
	// 9. v0.4.31 Turnaround, Side Guide, Corrmesh, Adaptmesh, Rig Doctor & DZI6 PostFX (6)
	"workbench_compile_turnaround":       true,
	"workbench_generate_side_guide":      true,
	"workbench_build_correspondent_mesh": true,
	"workbench_adaptive_remesh":          true,
	"workbench_rig_doctor":               true,
	"workbench_render_dzi6_postfx":       true,
	// 10. v0.4.35 Hair/Cloth Ribbon Mesh, Physics Presets, Wind-Tunnel & Fold Shading (4)
	"workbench_generate_ribbon_mesh": true,
	"workbench_apply_physics_preset": true,
	"workbench_run_wind_tunnel":      true,
	"workbench_compile_fold_shading": true,
	// 11. v0.4.40 Commercial Rigging (6)
	"workbench_build_hand_rig":          true,
	"workbench_compile_vbridger_mouth":  true,
	"workbench_compile_jelly_eye":       true,
	"workbench_split_joint_capsule":     true,
	"workbench_pack_outfits":            true,
	"workbench_audit_commercial_tier":   true,
}

var removedLegacyTools = []string{
	"workbench_init_paint_study", "workbench_motion_coverage", "workbench_replay_history",
	"workbench_inochi_nodes", "workbench_inochi_strip", "workbench_export_pet",
	"workbench_preview_inochi", "workbench_verify_inochi_source", "workbench_compare_preview",
	"workbench_diagnose_line_region", "workbench_diagnose_style_region", "workbench_init_pixel_art",
	"workbench_import_pixel_png", "workbench_import_pixel_ora", "workbench_import_pixel_frame",
	"workbench_sample_pixel_reference", "workbench_preview_pixel_cells", "workbench_preview_pixel_layer_split",
	"workbench_build_pixel_animation", "workbench_join_pixel_animation", "workbench_export_pixel_sprite",
	"workbench_export_pixel_grid", "workbench_preview_pet_mesh", "workbench_preview_pet_attachment",
	"workbench_preview_pet_shape", "workbench_preview_pet_accessory", "workbench_preview_pet_repair",
	"workbench_prepare_live_cloth_set",
}

func TestStdioJSONRPCRoundTripAndToolCount(t *testing.T) {
	_, _, srv := makeTestServer(t)

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"workbench_capabilities","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"workbench_transition_audit","arguments":{}}}`,
	}
	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	var out bytes.Buffer
	if err := srv.Serve(in, &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 5 responses (notifications/initialized produces no response).
	if len(lines) != 5 {
		t.Fatalf("got %d responses, want 5:\n%s", len(lines), out.String())
	}

	var resp map[string]any
	// 1. initialize
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil {
		t.Fatal(err)
	}
	initRes := resp["result"].(map[string]any)
	if initRes["protocolVersion"] != "2025-03-26" {
		t.Fatalf("protocolVersion = %v", initRes["protocolVersion"])
	}
	info := initRes["serverInfo"].(map[string]any)
	if info["name"] != ServerName || info["version"] != ServerVersion || ServerVersion != "0.4.40" {
		t.Fatalf("serverInfo = %v", info)
	}

	// 2. ping
	resp = nil
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatal(err)
	}
	if _, ok := resp["result"].(map[string]any); !ok {
		t.Fatalf("ping result = %v", resp)
	}

	// 3. tools/list
	resp = nil
	if err := json.Unmarshal([]byte(lines[2]), &resp); err != nil {
		t.Fatal(err)
	}
	tools := resp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 73 {
		t.Fatalf("tool count = %d, want 73", len(tools))
	}
	gotNames := map[string]bool{}
	for _, raw := range tools {
		tm := raw.(map[string]any)
		name := asStr(tm["name"])
		gotNames[name] = true
		if strings.TrimSpace(asStr(tm["description"])) == "" {
			t.Fatalf("tool %s missing description", name)
		}
		if _, ok := tm["inputSchema"].(map[string]any); !ok {
			t.Fatalf("tool %s missing inputSchema", name)
		}
	}
	for name := range expectedTools {
		if !gotNames[name] {
			t.Fatalf("missing expected tool %q", name)
		}
	}
	for name := range gotNames {
		if !expectedTools[name] {
			t.Fatalf("unexpected extra tool %q", name)
		}
	}
	for _, legacy := range removedLegacyTools {
		if gotNames[legacy] {
			t.Fatalf("legacy tool %q should not be registered", legacy)
		}
	}

	// 4. tools/call workbench_capabilities
	resp = nil
	if err := json.Unmarshal([]byte(lines[3]), &resp); err != nil {
		t.Fatal(err)
	}
	callRes := resp["result"].(map[string]any)
	if callRes["isError"] != false {
		t.Fatalf("capabilities isError = %v", callRes["isError"])
	}
	sc := callRes["structuredContent"].(map[string]any)
	if sc["inochi_toolkit_available"] != true {
		t.Fatalf("inochi_toolkit_available = %v, want true", sc["inochi_toolkit_available"])
	}
	if sc["animation_backend"] != "inochi2d" {
		t.Fatalf("animation_backend = %v", sc["animation_backend"])
	}

	// 5. tools/call error sets isError=true
	resp = nil
	if err := json.Unmarshal([]byte(lines[4]), &resp); err != nil {
		t.Fatal(err)
	}
	errRes := resp["result"].(map[string]any)
	if errRes["isError"] != true {
		t.Fatalf("expected isError=true, got %v", errRes)
	}
}

func TestCapabilitiesBasicPaintingFeatures(t *testing.T) {
	_, _, srv := makeTestServer(t)
	caps := mustCall(t, srv, "workbench_capabilities", nil)
	engine := caps["engine"].(map[string]any)
	hasErase := false
	for _, m := range engine["blend_modes"].([]any) {
		if m == "erase" {
			hasErase = true
		}
	}
	if !hasErase {
		t.Fatalf("blend_modes missing erase")
	}
	if engine["path_arc_command"] != true || engine["pressure_opacity"] != true || engine["pick_color_sampling"] != true {
		t.Fatalf("missing basic painting capability flags: %v", engine)
	}
	if maxR, _ := asInt(engine["pick_sample_radius_max_px"]); maxR != 16 {
		t.Fatalf("pick_sample_radius_max_px = %v, want 16", engine["pick_sample_radius_max_px"])
	}
	ops := map[string]bool{}
	for _, op := range engine["operations"].([]any) {
		ops[asStr(op)] = true
	}
	for _, want := range []string{"flip_path", "offset_path", "duplicate_mark", "duplicate_layer", "rename_layer", "set_layer_hidden"} {
		if !ops[want] {
			t.Fatalf("engine operations missing %q", want)
		}
	}
}

func TestWorkbenchInitStandardPreviewAndPaintStudy(t *testing.T) {
	root, _, srv := makeTestServer(t)
	basicPlan := map[string]any{
		"format": "dezirobroso-plan-p0b-v1",
		"canvas": []int{128, 128},
		"brief":  map[string]any{"title": "Basic Square", "prompt": "Simple square", "anchors": map[string]any{}},
		"shapes": map[string]any{},
		"layers": []map[string]any{{
			"id": "body", "name": "Body",
			"marks": []map[string]any{{
				"id": "body-fill", "stage": "base", "color": "#7aa2c4",
				"path": "M 20 20 L 108 20 L 108 108 L 20 108 Z",
			}},
		}},
	}
	basicPath := writePlan(t, root, "basic.json", basicPlan)

	plain := mustCall(t, srv, "workbench_init", map[string]any{"source_plan": basicPath})
	if !dirExists(asStr(plain["project"])) {
		t.Fatalf("project dir not created")
	}
	if _, hasPrev := plain["preview_path"]; hasPrev {
		t.Fatalf("plain init should not include preview_path")
	}

	withPrev := mustCall(t, srv, "workbench_init", map[string]any{"source_plan": basicPath, "preview": true})
	if filepath.Base(asStr(withPrev["preview_path"])) != "preview.png" || !fileExists(asStr(withPrev["preview_path"])) {
		t.Fatalf("unexpected preview_path: %v", withPrev["preview_path"])
	}

	studyPlan := map[string]any{
		"format": "dezirobroso-plan-p0b-v1",
		"canvas": []int{128, 128},
		"brief": map[string]any{
			"title": "Cup Study", "prompt": "Staged study", "anchors": map[string]any{},
			"paint_study": map[string]any{
				"objects": []map[string]any{{"id": "cup", "name": "Cup", "region": "cup-region"}},
			},
		},
		"shapes": map[string]any{"cup-region": map[string]any{"path": "M 24 24 L 104 24 L 104 104 L 24 104 Z"}},
		"layers": []map[string]any{{
			"id": "cup-line", "name": "Cup Line",
			"marks": []map[string]any{{
				"id": "cup-outline", "stage": "lineart", "source": "cup-region", "color": "#231917", "stroke": 2,
			}},
		}},
	}
	studyPath := writePlan(t, root, "study.json", studyPlan)
	study := mustCall(t, srv, "workbench_init", map[string]any{"source_plan": studyPath})
	if study["stage"] != "lineart" || filepath.Base(asStr(study["preview_path"])) != "lineart.png" {
		t.Fatalf("unexpected paint_study init: %v", study)
	}
}

func TestWorkbenchInitReferenceInkAndAlignLikenessMotion(t *testing.T) {
	root, _, srv := makeTestServer(t)

	// 1. workbench_init_reference_ink (in-process refdiag.ExtractReferenceInk)
	refImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			c := color.NRGBA{255, 255, 255, 255}
			if x >= 16 && x < 48 && y >= 16 && y < 48 {
				c = color.NRGBA{30, 30, 30, 255}
			}
			refImg.SetNRGBA(x, y, c)
		}
	}
	refPath := filepath.Join(root, "ink_ref.png")
	writeTestPNG(t, refPath, refImg)
	inkRes := mustCall(t, srv, "workbench_init_reference_ink", map[string]any{
		"reference": refPath,
		"guides": map[string]any{
			"title": "Ink Box",
			"regions": []map[string]any{{
				"name":       "Box",
				"polygon_xy": [][2]float64{{0, 0}, {64, 0}, {64, 64}, {0, 64}},
			}},
		},
	})
	if inkRes["method"] != "reference_extraction" || !dirExists(asStr(inkRes["project"])) || !fileExists(asStr(inkRes["provenance"])) {
		t.Fatalf("unexpected init_reference_ink: %v", inkRes)
	}

	// 2. workbench_align_reference
	alignedRes := mustCall(t, srv, "workbench_align_reference", map[string]any{
		"reference":  refPath,
		"aligned_to": refPath,
		"landmarks": map[string]any{
			"a": map[string]any{"canvas_xy": []float64{16, 16}, "source_xy": []float64{16, 16}},
			"b": map[string]any{"canvas_xy": []float64{48, 16}, "source_xy": []float64{48, 16}},
			"c": map[string]any{"canvas_xy": []float64{32, 48}, "source_xy": []float64{32, 48}},
		},
	})
	if !fileExists(asStr(alignedRes["aligned"])) {
		t.Fatalf("align_reference missing aligned output: %v", alignedRes)
	}

	// 3. workbench_review_likeness
	likeness := mustCall(t, srv, "workbench_review_likeness", map[string]any{
		"reference": refPath,
		"draft":     refPath,
		"regions":   map[string]any{"center": []int{8, 8, 56, 56}},
	})
	if !fileExists(asStr(likeness["report"])) {
		t.Fatalf("review_likeness missing report: %v", likeness)
	}

	// 4. workbench_review_motion (transparent frames)
	neutral := image.NewNRGBA(image.Rect(0, 0, 96, 96))
	pose1 := image.NewNRGBA(image.Rect(0, 0, 96, 96))
	for y := 16; y < 80; y++ {
		for x := 16; x < 80; x++ {
			neutral.SetNRGBA(x, y, color.NRGBA{220, 180, 160, 255})
			pose1.SetNRGBA(x, y, color.NRGBA{220, 180, 160, 255})
		}
	}
	nPath := filepath.Join(root, "neutral.png")
	pPath := filepath.Join(root, "pose1.png")
	writeTestPNG(t, nPath, neutral)
	writeTestPNG(t, pPath, pose1)
	motion := mustCall(t, srv, "workbench_review_motion", map[string]any{
		"neutral": nPath,
		"poses":   map[string]any{"turn": pPath},
		"regions": map[string]any{"body": []int{16, 16, 80, 80}},
	})
	if _, ok := motion["regions"]; !ok {
		t.Fatalf("review_motion missing regions: %v", motion)
	}
}

func TestInspectPickExportRefAuditVariant(t *testing.T) {
	root, ws, srv := makeTestServer(t)
	builtin := makeBuiltinProject(t, root, ws)

	// workbench_inspect + motion coverage + unknown layer error
	info := mustCall(t, srv, "workbench_inspect", map[string]any{"project": builtin})
	if info["revision_id"] != "r001" {
		t.Fatalf("revision_id = %v", info["revision_id"])
	}
	if _, hasCov := info["motion_coverage"]; hasCov {
		t.Fatalf("unexpected motion_coverage when not requested")
	}
	covered := mustCall(t, srv, "workbench_inspect", map[string]any{"project": builtin, "include_motion_coverage": true, "include_geometry": true})
	mc := covered["motion_coverage"].(map[string]any)
	if !fileExists(asStr(mc["report"])) {
		t.Fatalf("motion_coverage report missing")
	}
	geo, ok := covered["geometry"].(map[string]any)
	if !ok || geo["shapes"] == nil || geo["layers"] == nil {
		t.Fatalf("expected geometry report in workbench_inspect, got %v", covered["geometry"])
	}
	mustFailContaining(t, srv, "workbench_inspect", map[string]any{
		"project": builtin, "expected_omission_layers": []string{"no-such-layer"},
	}, "Unknown expected omission layers")

	// workbench_pick (revision, proposal, eyedropper, errors)
	picked := mustCall(t, srv, "workbench_pick", map[string]any{
		"project": builtin, "points": [][]int{{400, 400}}, "mode": "full", "scale": 1, "limit": 4, "include_occluded": true,
	})
	if picked["status"] != "ok" || picked["include_occluded"] != true {
		t.Fatalf("unexpected pick: %v", picked)
	}
	revObj := info["revision"].(map[string]any)
	preview := mustCall(t, srv, "workbench_preview_edit", map[string]any{
		"project": builtin,
		"request": map[string]any{
			"protocol_version":  "0.1",
			"request_id":        "pick-proposal-1",
			"project_id":        info["project_id"],
			"base_revision":     revObj["number"],
			"allowed_write_ids": []string{"left-eye-iris"},
			"ops": []map[string]any{{
				"op": "set_material_rgb", "part_id": "left-eye-iris", "slot": "base", "rgb": []int{30, 120, 180},
			}},
		},
	})
	pickedProp := mustCall(t, srv, "workbench_pick", map[string]any{
		"project": builtin, "points": [][]int{{400, 400}}, "proposal": preview["proposal_path"],
	})
	if pickedProp["candidate_digest"] != preview["candidate_digest"] {
		t.Fatalf("proposal pick digest mismatch")
	}
	mustFailContaining(t, srv, "workbench_pick", map[string]any{
		"project": builtin, "points": [][]int{{10, 10}}, "revision": "r001", "proposal": preview["proposal_path"],
	}, "either a saved revision or a proposal")

	sampled := mustCall(t, srv, "workbench_pick", map[string]any{
		"project": builtin, "points": [][]int{{400, 400}}, "sample_color": true, "sample_radius": 1,
	})
	pt0 := sampled["points"].([]any)[0].(map[string]any)
	col := pt0["color"].(map[string]any)
	hexRe := regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	if !hexRe.MatchString(asStr(col["hex"])) || !hexRe.MatchString(asStr(col["mean_hex"])) {
		t.Fatalf("unexpected eyedropper color: %v", col)
	}
	mustFailContaining(t, srv, "workbench_pick", map[string]any{"project": builtin, "points": [][]int{{10, 10}}, "sample_color": true, "sample_radius": -1}, "sample_radius")
	mustFailContaining(t, srv, "workbench_pick", map[string]any{"project": builtin, "points": [][]int{{10, 10}}, "sample_color": true, "sample_radius": 17}, "sample_radius")
	mustFailContaining(t, srv, "workbench_pick", map[string]any{"project": builtin, "points": [][]int{{10, 10}}, "sample_color": true, "sample_radius": true}, "sample_radius")
	mustFailContaining(t, srv, "workbench_pick", map[string]any{"project": builtin, "points": [][]int{{10, 10}}, "sample_color": false, "sample_radius": 1}, "sample_color must be True")

	// Variant project: export drawing, ORA inspect, ref_audit, variant list/sheet/audit
	vproj := makeVariantProject(t, root, srv)
	pngOut := mustCall(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "png"})
	if !fileExists(asStr(pngOut["path"])) {
		t.Fatalf("png export missing")
	}
	laOut := mustCall(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "png", "mode": "lineart"})
	if laOut["mode"] != "lineart" || !fileExists(asStr(laOut["path"])) {
		t.Fatalf("lineart export failed")
	}
	baseOut := mustCall(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "png", "mode": "base"})
	if baseOut["mode"] != "base" || !fileExists(asStr(baseOut["path"])) {
		t.Fatalf("base export failed")
	}
	svgOut := mustCall(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "svg", "svg_profile": "hybrid"})
	if svgOut["profile"] != "hybrid" || !fileExists(asStr(svgOut["path"])) {
		t.Fatalf("svg export failed")
	}
	oraOut := mustCall(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "ora"})
	oraInfo := mustCall(t, srv, "workbench_inspect_ora", map[string]any{"source": oraOut["path"]})
	if len(oraInfo["layers"].([]any)) < 1 {
		t.Fatalf("ora-layers returned 0 layers")
	}
	varOut := mustCall(t, srv, "workbench_export_drawing", map[string]any{
		"project": vproj, "format": "png", "variant": map[string]any{"expr": "smile"},
	})
	if !fileExists(asStr(varOut["path"])) {
		t.Fatalf("variant export missing")
	}
	mustFailContaining(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "layer": "face-base", "variant": map[string]any{"expr": "smile"}}, "layer or variant")
	mustFailContaining(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "variant": map[string]any{}}, "at least one GROUP=NAME")
	mustFailContaining(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "ora", "layer": "face-base"}, "PNG or SVG")
	mustFailContaining(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "png", "svg_profile": "hybrid"}, "svg_profile applies only to SVG")
	mustFailContaining(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "png", "mode": "lineart", "svg_profile": "hybrid"}, "svg_profile applies only to SVG")
	mustFailContaining(t, srv, "workbench_export_drawing", map[string]any{"project": vproj, "format": "svg", "mode": "lineart"}, "Non-full render mode")

	// ref_audit
	audit := mustCall(t, srv, "workbench_ref_audit", map[string]any{
		"project": vproj, "reference": pngOut["path"], "layers": []string{"face-base"}, "propose_calibration": true, "max_delta": 15.0,
	})
	if audit["status"] != "ok" || !fileExists(asStr(audit["board_path"])) {
		t.Fatalf("unexpected ref_audit: %v", audit)
	}
	mustFailContaining(t, srv, "workbench_ref_audit", map[string]any{"project": vproj, "reference": pngOut["path"], "layers": []string{"face,base"}}, "Invalid layer ID")

	// diagnose_reference (saved revision)
	diag := mustCall(t, srv, "workbench_diagnose_reference", map[string]any{
		"project": vproj, "reference": pngOut["path"],
	})
	if !fileExists(asStr(diag["report"])) || !fileExists(asStr(diag["appearance"])) {
		t.Fatalf("diagnose_reference missing outputs: %v", diag)
	}

	// diagnose_region (style + line)
	regStyle := mustCall(t, srv, "workbench_diagnose_region", map[string]any{
		"project": vproj, "reference": pngOut["path"], "canvas_box": []int{0, 0, 128, 128}, "kind": "style",
	})
	if !fileExists(asStr(regStyle["report"])) {
		t.Fatalf("diagnose_region style missing report")
	}
	regLine := mustCall(t, srv, "workbench_diagnose_region", map[string]any{
		"project": vproj, "reference": pngOut["path"], "canvas_box": []int{0, 0, 128, 128}, "kind": "line",
	})
	if !fileExists(asStr(regLine["overlay"])) || !fileExists(asStr(regLine["comparison"])) {
		t.Fatalf("diagnose_region line missing outputs")
	}

	// variant list/sheet/audit + errors
	listed := mustCall(t, srv, "workbench_variant", map[string]any{"project": vproj, "action": "list"})
	if listed["status"] != "ok" {
		t.Fatalf("variant list failed: %v", listed)
	}
	sheet := mustCall(t, srv, "workbench_variant", map[string]any{"project": vproj, "action": "sheet", "group": "expr", "scale": 1})
	if !fileExists(asStr(sheet["path"])) || len(sheet["cells"].([]any)) != 2 {
		t.Fatalf("variant sheet failed: %v", sheet)
	}
	vaudit := mustCall(t, srv, "workbench_variant", map[string]any{"project": vproj, "action": "audit", "group": "expr"})
	if !validateEnum(asStr(vaudit["status"]), "ok", "warn", "fail") || !fileExists(asStr(vaudit["report_path"])) || !fileExists(asStr(vaudit["board_path"])) {
		t.Fatalf("variant audit failed: %v", vaudit)
	}
	mustFailContaining(t, srv, "workbench_variant", map[string]any{"project": vproj, "action": "list", "group": "expr"}, "group filter applies only to sheet and audit")
	mustFailContaining(t, srv, "workbench_variant", map[string]any{"project": vproj, "action": "bogus"}, "Unsupported variant action")
}

func TestPixelImportEditExportAnimationAndReview(t *testing.T) {
	root, _, srv := makeTestServer(t)

	// 1. Import from palette grid JSON
	gridDoc := map[string]any{
		"format":  "dezirobroso-pixel-grid-v1",
		"title":   "Tiny Sprite",
		"palette": map[string]string{"A": "#223344", "B": "#cc5533"},
		"layers":  []map[string]any{{"name": "body", "rows": []string{"....", ".AA.", ".BB.", "...."}}},
	}
	gridFile := filepath.Join(root, "sprite.json")
	if err := writeJSONFile(gridFile, gridDoc); err != nil {
		t.Fatal(err)
	}
	importedGrid := mustCall(t, srv, "workbench_import_pixel", map[string]any{"source": gridFile, "cell_size": 4})
	proj1 := asStr(importedGrid["project"])

	// 2. Import PNG & reference sampling
	pngFile := filepath.Join(root, "pixel.png")
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.SetNRGBA(1, 1, color.NRGBA{34, 51, 68, 255})
	img.SetNRGBA(2, 1, color.NRGBA{204, 85, 51, 255})
	writeTestPNG(t, pngFile, img)
	importedPNG := mustCall(t, srv, "workbench_import_pixel", map[string]any{"source": pngFile, "cell_size": 2})
	if !jsonEqual(importedPNG["canvas_px"], []int{8, 8}) {
		t.Fatalf("png canvas_px = %v", importedPNG["canvas_px"])
	}
	importedRef := mustCall(t, srv, "workbench_import_pixel", map[string]any{
		"source": pngFile, "x_edges": []int{0, 1, 2, 3, 4}, "y_edges": []int{0, 1, 2, 3, 4}, "colors": 4,
	})
	if !jsonEqual(importedRef["canvas_px"], []int{4, 4}) {
		t.Fatalf("ref canvas_px = %v", importedRef["canvas_px"])
	}

	mustFailContaining(t, srv, "workbench_import_pixel", map[string]any{"source": pngFile, "kind": "reference"}, "x_edges and y_edges")
	mustFailContaining(t, srv, "workbench_import_pixel", map[string]any{"source": pngFile, "kind": "frame"}, "one-based frame number")
	mustFailContaining(t, srv, "workbench_import_pixel", map[string]any{"source": pngFile, "kind": "unknown"}, "Unsupported pixel import kind")

	// 3. Edit pixel: paint + commit, then split_layer
	paintPrev := mustCall(t, srv, "workbench_edit_pixel", map[string]any{
		"project":  proj1,
		"layer_id": "pixel-layer-1",
		"action":   "paint",
		"cells":    []map[string]any{{"x": 0, "y": 0, "color": "#223344"}},
	})
	if !fileExists(asStr(paintPrev["grid_path"])) {
		t.Fatalf("paint grid_path missing")
	}
	mustCall(t, srv, "workbench_commit", map[string]any{"project": proj1, "proposal": paintPrev["proposal_path"]})

	splitPrev := mustCall(t, srv, "workbench_edit_pixel", map[string]any{
		"project":        proj1,
		"layer_id":       "pixel-layer-1",
		"action":         "split_layer",
		"new_layer_name": "highlight",
		"cells":          []map[string]any{{"x": 1, "y": 2, "under_color": nil}},
	})
	if ec, _ := asInt(splitPrev["extracted_cells"]); ec != 1 {
		t.Fatalf("extracted_cells = %v", splitPrev["extracted_cells"])
	}
	mustFailContaining(t, srv, "workbench_edit_pixel", map[string]any{
		"project": proj1, "layer_id": "pixel-layer-1", "action": "split_layer",
		"cells": []map[string]any{{"x": 1, "y": 2, "under_color": nil}},
	}, "new_layer_name")
	mustFailContaining(t, srv, "workbench_edit_pixel", map[string]any{
		"project": proj1, "layer_id": "pixel-layer-1", "action": "erase_all", "cells": []map[string]any{},
	}, "Unsupported pixel edit action")

	// 4. Export pixel: grid, aseprite, spritesheet + errors
	expGrid := mustCall(t, srv, "workbench_export_pixel", map[string]any{"source": proj1, "format": "grid"})
	if !fileExists(asStr(expGrid["path"])) || !jsonEqual(expGrid["grid_size"], []int{4, 4}) {
		t.Fatalf("unexpected export grid: %v", expGrid)
	}
	expAse := mustCall(t, srv, "workbench_export_pixel", map[string]any{"source": proj1, "format": "aseprite"})
	if !fileExists(asStr(expAse["file"])) {
		t.Fatalf("unexpected export aseprite: %v", expAse)
	}
	expSheet := mustCall(t, srv, "workbench_export_pixel", map[string]any{"source": proj1, "format": "spritesheet"})
	if !fileExists(asStr(expSheet["image"])) || !fileExists(asStr(expSheet["metadata"])) {
		t.Fatalf("unexpected export spritesheet: %v", expSheet)
	}
	mustFailContaining(t, srv, "workbench_export_pixel", map[string]any{"source": proj1, "format": "grid", "all_frames": true}, "apply to MP4 export")
	mustFailContaining(t, srv, "workbench_export_pixel", map[string]any{"source": proj1, "format": "mp4"}, "Open an Aseprite animation")
	mustFailContaining(t, srv, "workbench_export_pixel", map[string]any{"source": proj1, "format": "gif"}, "Unsupported pixel export format")

	// 5. Build 2-frame animation (r001 vs r002) and run workbench_pixel_review
	tl := mustCall(t, srv, "workbench_pixel_animation", map[string]any{
		"action": "build",
		"poses": map[string]any{
			"p1": map[string]any{"project": proj1, "revision": "r001"},
			"p2": map[string]any{"project": proj1, "revision": "r002"},
		},
		"actions": []map[string]any{{
			"name": "idle",
			"frames": []map[string]any{
				{"pose": "p1", "duration_ms": 120},
				{"pose": "p2", "duration_ms": 120},
			},
		}},
	})
	animAse := mustCall(t, srv, "workbench_export_pixel", map[string]any{"source": tl["timeline"], "format": "aseprite"})
	if nf, _ := asInt(animAse["frames"]); nf != 2 {
		t.Fatalf("anim frames = %v, want 2", animAse["frames"])
	}
	okRev := mustCall(t, srv, "workbench_pixel_review", map[string]any{
		"source": animAse["file"],
		"rule":   map[string]any{"mode": "area", "reference": 1, "rect": []int{0, 2, 4, 3}, "sample": []int{1, 2}, "tolerance": 0},
	})
	if okRev["ok"] != true {
		t.Fatalf("expected ok pixel_review, got %v", okRev)
	}
	failRev := mustCall(t, srv, "workbench_pixel_review", map[string]any{
		"source": animAse["file"],
		"rule":   map[string]any{"mode": "area", "reference": 1, "rect": []int{0, 0, 4, 2}, "sample": []int{1, 1}, "tolerance": 0},
	})
	if failRev["ok"] != false || len(failRev["issues"].([]any)) == 0 {
		t.Fatalf("expected findings in pixel_review, got %v", failRev)
	}
	_, err := srv.CallTool("workbench_pixel_review", map[string]any{
		"source": animAse["file"],
		"rule":   map[string]any{"mode": "invalid-mode"},
	})
	var engErr *EngineError
	if !errors.As(err, &engErr) {
		t.Fatalf("expected *EngineError for invalid rule mode, got %T (%v)", err, err)
	}
}

func TestInochiExportInspectVerifyRenderAndPetRig(t *testing.T) {
	root, ws, srv := makeTestServer(t)
	motionPlan := map[string]any{
		"format": "dezirobroso-plan-p0b-v1",
		"canvas": []int{128, 128},
		"brief":  map[string]any{"title": "Motion Head", "prompt": "Simple motion part", "anchors": map[string]any{}},
		"shapes": map[string]any{},
		"layers": []map[string]any{{
			"id": "head-layer", "name": "Head",
			"marks": []map[string]any{{
				"id": "head-fill", "stage": "base", "color": "#f6dcc6",
				"path": "M 24 24 L 104 24 L 104 104 L 24 104 Z",
			}},
		}},
		"motion_parts": []map[string]any{{
			"id": "11111111-1111-4111-8111-111111111111", "name": "Head",
			"export_enabled": true, "mark_ids": []string{"head-fill"},
		}},
	}
	planPath := writePlan(t, root, "motion-plan.json", motionPlan)
	project := asStr(mustCall(t, srv, "workbench_init", map[string]any{"source_plan": planPath})["project"])

	// Export INP & stream bundle
	inpRes := mustCall(t, srv, "workbench_export_inochi", map[string]any{"project": project, "target": "inp"})
	inpPath := asStr(inpRes["path"])
	if !fileExists(inpPath) || filepath.Ext(inpPath) != ".inp" {
		t.Fatalf("inp export failed: %v", inpRes)
	}
	bundleRes := mustCall(t, srv, "workbench_export_inochi", map[string]any{"project": project, "target": "bundle"})
	bundlePath := asStr(bundleRes["path"])
	if !fileExists(bundlePath) {
		t.Fatalf("bundle export failed: %v", bundleRes)
	}

	// Native pure-Go workbench_verify_inochi on BOTH .inp and .zip (with source_project)!
	vINP := mustCall(t, srv, "workbench_verify_inochi", map[string]any{"artifact": inpPath})
	if vINP["valid"] != true || vINP["ok"] != true {
		t.Fatalf("verify_inochi(.inp) = %v", vINP)
	}
	if rtf, ok := vINP["round_trip_failures"].([]string); !ok || len(rtf) != 0 {
		t.Fatalf("verify_inochi(.inp) unexpected round_trip_failures: %T %v", vINP["round_trip_failures"], vINP["round_trip_failures"])
	}
	vBundle := mustCall(t, srv, "workbench_verify_inochi", map[string]any{"artifact": bundlePath, "source_project": project})
	if vBundle["manifest_verified"] != true || vBundle["ok"] != true {
		t.Fatalf("verify_inochi(.zip) = %v", vBundle)
	}
	if rtf, ok := vBundle["round_trip_failures"].([]string); !ok || len(rtf) != 0 {
		t.Fatalf("verify_inochi(.zip) unexpected round_trip_failures: %T %v", vBundle["round_trip_failures"], vBundle["round_trip_failures"])
	}
	srcCheck, hasSrc := vBundle["source_check"].(map[string]any)
	if !hasSrc || !fileExists(asStr(srcCheck["report"])) {
		t.Fatalf("verify_inochi(.zip, source_project) missing source_check.report: %v", vBundle)
	}

	// Inspect INP metadata, node tree, and single node detail
	info := mustCall(t, srv, "workbench_inspect_inochi", map[string]any{"artifact": inpPath})
	if info["model_sha256"] != inpRes["blob_sha256"] {
		t.Fatalf("model_sha256 mismatch")
	}
	withNodes := mustCall(t, srv, "workbench_inspect_inochi", map[string]any{"artifact": inpPath, "include_nodes": true})
	var partUUID int
	for _, raw := range withNodes["nodes"].([]any) {
		nm := raw.(map[string]any)
		if nm["type"] == "Part" {
			partUUID, _ = asInt(nm["uuid"])
			break
		}
	}
	if partUUID == 0 {
		t.Fatalf("no Part node found in INP")
	}
	single := mustCall(t, srv, "workbench_inspect_inochi", map[string]any{"artifact": inpPath, "node": partUUID})
	if len(single["nodes"].([]any)) != 1 {
		t.Fatalf("single node inspect = %v", single)
	}

	// Audit INP rig
	audit := mustCall(t, srv, "workbench_audit_inochi_rig", map[string]any{"artifact": inpPath})
	if audit["model_sha256"] != inpRes["blob_sha256"] {
		t.Fatalf("rig-audit hash mismatch: %v", audit)
	}

	// Export validation errors
	mustFailContaining(t, srv, "workbench_export_inochi", map[string]any{"project": project, "target": "cubism"}, "Unsupported Inochi export target")
	mustFailContaining(t, srv, "workbench_export_inochi", map[string]any{"project": project, "revision": "r001", "proposal": "x.json"}, "either a saved revision or a frozen proposal")
	mustFailContaining(t, srv, "workbench_export_inochi", map[string]any{"project": project, "target": "bundle", "render": true}, "render applies only")

	// Render validation + flag forwarding via Workspace.Runner stub
	tlFile := filepath.Join(root, "inochi-tl.json")
	if err := os.WriteFile(tlFile, []byte(`{"fps":30,"frames":[{"pose":{}}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFailContaining(t, srv, "workbench_render_inochi", map[string]any{"artifact": inpPath, "width": 0}, "1..4096")
	mustFailContaining(t, srv, "workbench_render_inochi", map[string]any{"artifact": inpPath, "strip_frame": 1}, "positive frame number and a timeline")
	mustFailContaining(t, srv, "workbench_render_inochi", map[string]any{"artifact": inpPath, "strip_frame": 1, "timeline": tlFile, "compare": inpPath}, "cannot be combined")
	mustFailContaining(t, srv, "workbench_render_inochi", map[string]any{"artifact": inpPath, "crop": []int{0, 0, 100, 100}}, "crop applies only")
	mustFailContaining(t, srv, "workbench_render_inochi", map[string]any{"artifact": inpPath, "pose": map[string]any{"Head::Yaw": []float64{0, 0}}, "timeline": tlFile}, "Choose pose or timeline")
	mustFailContaining(t, srv, "workbench_render_inochi", map[string]any{"artifact": inpPath, "pet_demo": true, "pose": map[string]any{"Head::Yaw": []float64{0, 0}}}, "single .dzpet")

	var recorded [][]string
	ws.Runner = func(expectJSON bool, args ...string) (map[string]any, error) {
		recorded = append(recorded, append([]string(nil), args...))
		if len(args) > 0 && args[0] == "inochi-render" {
			for i, a := range args {
				if a == "-strip" {
					outVal := ""
					for j, b := range args {
						if b == "-out" && j+1 < len(args) {
							outVal = args[j+1]
						}
					}
					return map[string]any{"sheet": outVal, "focus": 2, "frames": []int{1, 2, 3}}, nil
				}
				_ = i
			}
			return map[string]any{"model_sha256": info["model_sha256"], "width": 256, "height": 384}, nil
		}
		orig := ws.Runner
		ws.Runner = nil
		defer func() { ws.Runner = orig }()
		return ws.runWithMode(expectJSON, args...)
	}
	strip := mustCall(t, srv, "workbench_render_inochi", map[string]any{
		"artifact": inpPath, "timeline": tlFile, "strip_frame": 2, "width": 240, "height": 300, "crop": []int{10, 20, 100, 120},
	})
	if f, _ := asInt(strip["focus"]); f != 2 {
		t.Fatalf("strip focus = %v", strip)
	}
	demo := mustCall(t, srv, "workbench_render_inochi", map[string]any{
		"artifact": inpPath, "pet_demo": true, "width": 256, "height": 384,
	})
	if _, ok := demo["timeline"]; !ok {
		t.Fatalf("pet_demo missing timeline")
	}
	ws.Runner = nil

	// workbench_edit_pet_rig validation errors
	mustFailContaining(t, srv, "workbench_edit_pet_rig", map[string]any{"project": project, "action": "unknown"}, "Unsupported pet rig action")
	mustFailContaining(t, srv, "workbench_edit_pet_rig", map[string]any{"project": project, "action": "mesh", "part_id": "head"}, "Save a project rig first")

	ws.Runner = func(_ bool, args ...string) (map[string]any, error) {
		rev := map[string]any{"number": 1, "blob_sha256": "abc"}
		if len(args) >= 3 && args[0] == "inspect" && args[1] == "-scope" && args[2] == "workflow" {
			return map[string]any{
				"project_id": "proj-1", "revision_id": "r001", "revision": rev,
				"layout": map[string]any{}, "canvas": []int{100, 100}, "status": "ok",
				"render_profile": "p", "export_ready": true, "stages": map[string]any{},
			}, nil
		}
		return map[string]any{
			"revision": rev,
			"motion_parts": []any{
				map[string]any{"id": "head", "export_enabled": true},
				map[string]any{"id": "ribbon", "export_enabled": true},
			},
			"inochi_rig": map[string]any{"parameters": []any{}, "parts": map[string]any{}},
		}, nil
	}
	mustFailContaining(t, srv, "workbench_edit_pet_rig", map[string]any{"project": project, "action": "mesh", "part_id": "disabled-part"}, "Select an enabled motion part")
	mustFailContaining(t, srv, "workbench_edit_pet_rig", map[string]any{"project": project, "action": "attachment", "source_part": "head", "target_part": "ribbon"}, "two enabled parts and an attachment point")
	mustFailContaining(t, srv, "workbench_edit_pet_rig", map[string]any{"project": project, "action": "shape", "parameter": "p1", "source_part": "head", "target_part": "ribbon", "anchor": []any{0.5, 0.5}}, "anchor for shape transfer must map")
	mustFailContaining(t, srv, "workbench_edit_pet_rig", map[string]any{"project": project, "action": "accessory", "parts": map[string]any{"support": "head", "ornament": "ribbon"}, "anchor": "bad"}, "normalized anchor")
	ws.Runner = nil

	// Sandboxing + transition_audit errors
	if _, err := ws.Path("../escape.txt"); err == nil || !strings.Contains(err.Error(), "outside the configured workspace") {
		t.Fatalf("expected sandbox error, got %v", err)
	}
	mustFailContaining(t, srv, "workbench_transition_audit", map[string]any{}, "either frames_dir, or artifact with timeline")
	mustFailContaining(t, srv, "workbench_transition_audit", map[string]any{"artifact": "model.inp", "timeline": "t.json", "frames_dir": root}, "not both")
}

func TestAuditRegressionDiagnoseReferenceRegionAndValidation(t *testing.T) {
	root, _, srv := makeTestServer(t)

	plan := map[string]any{
		"format": "dezirobroso-plan-p0b-v1",
		"canvas": []int{96, 64},
		"brief":  map[string]any{"title": "Audit Diag", "prompt": "Audit test", "anchors": map[string]any{}},
		"shapes": map[string]any{},
		"layers": []map[string]any{
			{
				"id": "bg", "name": "BG",
				"marks": []map[string]any{{
					"id": "bg-fill", "stage": "base", "color": "#e6e6e6",
					"path": "M 0 0 L 96 0 L 96 64 L 0 64 Z",
				}},
			},
			{
				"id": "ink", "name": "Ink",
				"marks": []map[string]any{{
					"id": "ink-bar", "stage": "lineart", "color": "#202020", "stroke": 2,
					"path": "M 14 28 L 82 28",
				}},
			},
			{
				"id": "cover", "name": "Cover",
				"marks": []map[string]any{{
					"id": "cover-patch", "stage": "base", "color": "#b45050",
					"path": "M 36 22 L 60 22 L 60 40 L 36 40 Z",
				}},
			},
		},
	}
	planPath := writePlan(t, root, "audit-plan.json", plan)
	inited := mustCall(t, srv, "workbench_init", map[string]any{"source_plan": planPath, "preview": true})
	proj := asStr(inited["project"])
	info := mustCall(t, srv, "workbench_inspect", map[string]any{"project": proj})
	revObj := info["revision"].(map[string]any)

	// Reference PNG: clean line at y=28 on #e6e6e6 without red patch.
	refImg := image.NewNRGBA(image.Rect(0, 0, 96, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 96; x++ {
			refImg.SetNRGBA(x, y, color.NRGBA{230, 230, 230, 255})
		}
	}
	for y := 27; y <= 29; y++ {
		for x := 14; x < 82; x++ {
			refImg.SetNRGBA(x, y, color.NRGBA{32, 32, 32, 255})
		}
	}
	refPath := filepath.Join(root, "ref.png")
	supPath := filepath.Join(root, "sup.png")
	writeTestPNG(t, refPath, refImg)
	writeTestPNG(t, supPath, refImg)

	// 1. workbench_diagnose_reference in revision mode with style_regions, line_detail, color_probes.
	diagRev := mustCall(t, srv, "workbench_diagnose_reference", map[string]any{
		"project":       proj,
		"reference":     refPath,
		"regions":       map[string]any{"mid": []int{12, 16, 84, 48}},
		"style_regions": map[string]any{"mid": []int{12, 16, 84, 48}},
		"color_probes": map[string]any{
			"patch": map[string]any{"box_xyxy": []int{34, 20, 62, 42}, "swatch_rgb": []int{230, 230, 230}, "max_channel_delta": 10},
		},
		"line_detail": true,
	})
	if diagRev["style_samples"] == nil || diagRev["line_detail"] == nil {
		t.Fatalf("missing style_samples or line_detail: %v", diagRev)
	}
	diagRevJSON, err := readJSONFile(asStr(diagRev["report"]))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := diagRevJSON["project_linking"].(map[string]any); !ok {
		t.Fatalf("expected project_linking in diagnostics.json")
	}

	// 2. workbench_diagnose_reference in proposal mode (verifying ProposalPicker populates project_id + actual_write_ids + edit_error_image).
	prev := mustCall(t, srv, "workbench_preview_edit", map[string]any{
		"project": proj,
		"request": map[string]any{
			"protocol_version":  "0.1",
			"request_id":        "diag-prop-1",
			"project_id":        info["project_id"],
			"base_revision":     revObj["number"],
			"allowed_write_ids": []string{"cover-patch"},
			"ops": []map[string]any{{
				"op": "set_material_rgb", "part_id": "cover-patch", "slot": "base", "rgb": []int{230, 230, 230},
			}},
		},
	})
	diagProp := mustCall(t, srv, "workbench_diagnose_reference", map[string]any{
		"project":   proj,
		"reference": refPath,
		"proposal":  prev["proposal_path"],
		"regions":   map[string]any{"mid": []int{12, 16, 84, 48}},
		"focus":     "mid",
	})
	if asStr(diagProp["project_id"]) == "" {
		t.Fatalf("expected non-empty project_id from ProposalPicker, got %v", diagProp)
	}
	if aw, ok := diagProp["actual_write_ids"].([]any); !ok || len(aw) != 1 || aw[0] != "cover-patch" {
		t.Fatalf("expected actual_write_ids=[cover-patch], got %v", diagProp["actual_write_ids"])
	}
	if !fileExists(asStr(diagProp["edit_error_image"])) {
		t.Fatalf("missing edit_error_image: %v", diagProp)
	}

	// 3. workbench_diagnose_region (kind="line") with supporting_reference (regression for variable shadowing bug!),
	// nearby_radius_canvas_px, centerline, compare_paint_stages, guided_paths + link_guided_lines, link_extra_lines.
	regLine := mustCall(t, srv, "workbench_diagnose_region", map[string]any{
		"project":                 proj,
		"reference":               refPath,
		"canvas_box":              []int{0, 0, 96, 64},
		"kind":                    "line",
		"supporting_reference":    supPath,
		"centerline":              true,
		"nearby_radius_canvas_px": 4,
		"compare_paint_stages":    true,
		"link_extra_lines":        true,
		"guided_paths":            map[string]any{"bar": [][]float64{{18, 28}, {48, 28}, {76, 28}}},
		"link_guided_lines":       true,
	})
	if regLine["supporting_reference"] == nil {
		t.Fatalf("supporting_reference missing in output (variable shadowing regression!)")
	}
	regLineJSON, err := readJSONFile(asStr(regLine["report"]))
	if err != nil {
		t.Fatal(err)
	}
	ld := regLineJSON["line_detail"].(map[string]any)
	if ld["settings"].(map[string]any)["reference_policy"] == nil {
		t.Fatalf("supporting_reference policy missing in line_detail settings")
	}
	if ld["overview"].(map[string]any)["reference_agreement"] == nil {
		t.Fatalf("reference_agreement missing in overview")
	}
	if regLine["guided_paths"] == nil || !fileExists(asStr(regLine["guided_paths"].(map[string]any)["overlay"])) {
		t.Fatalf("guided_paths overlay missing: %v", regLine["guided_paths"])
	}

	// audit_paint_occlusion in lineart mode (uses limit=32 full stack pick)
	regOcc := mustCall(t, srv, "workbench_diagnose_region", map[string]any{
		"project":               proj,
		"reference":             refPath,
		"canvas_box":            []int{0, 0, 96, 64},
		"kind":                  "line",
		"render_mode":           "lineart",
		"audit_paint_occlusion": true,
	})
	if regOcc["line_detail"].(map[string]any)["paint_occlusion"] == nil {
		t.Fatalf("paint_occlusion missing in lineart mode")
	}

	// Early validation errors on nearby_radius_canvas_px
	mustFailContaining(t, srv, "workbench_diagnose_region", map[string]any{
		"project": proj, "reference": refPath, "canvas_box": []int{0, 0, 96, 64}, "nearby_radius_canvas_px": 0,
	}, "1 to 6")
	mustFailContaining(t, srv, "workbench_diagnose_region", map[string]any{
		"project": proj, "reference": refPath, "canvas_box": []int{0, 0, 96, 64}, "nearby_radius_canvas_px": 1, "sample_scale": 1,
	}, "exceed the standard match radius")
	mustFailContaining(t, srv, "workbench_diagnose_region", map[string]any{
		"project": proj, "reference": refPath, "canvas_box": []int{0, 0, 96, 64}, "nearby_radius_canvas_px": 7,
	}, "1 to 6")

	// 4. Strict validation regressions across align, likeness, motion, replay, soundtrack, split_ora.
	mustFailContaining(t, srv, "workbench_align_reference", map[string]any{
		"reference": refPath, "aligned_to": refPath,
		"landmarks": map[string]any{
			"a": map[string]any{"canvas_xy": []float64{10, 10}, "source_xy": []float64{10, 10}, "extra": 1},
			"b": map[string]any{"canvas_xy": []float64{20, 20}, "source_xy": []float64{20, 20}},
		},
	}, "canvas_xy and source_xy")
	mustFailContaining(t, srv, "workbench_align_reference", map[string]any{
		"reference": refPath, "aligned_to": refPath, "sample_scale": 0,
		"landmarks": map[string]any{
			"a": map[string]any{"canvas_xy": []float64{10, 10}, "source_xy": []float64{10, 10}},
			"b": map[string]any{"canvas_xy": []float64{20, 20}, "source_xy": []float64{20, 20}},
		},
	}, "sample_scale")
	mustFailContaining(t, srv, "workbench_review_likeness", map[string]any{
		"reference": refPath, "draft": refPath, "regions": map[string]any{"r": []int{0, 0, 32, 32}}, "line_tolerance_px": 0,
	}, "line tolerance")
	mustFailContaining(t, srv, "workbench_review_motion", map[string]any{
		"neutral": refPath, "poses": map[string]any{"p1": refPath}, "regions": map[string]any{"r": []int{0, 0, 32, 32}}, "margin_px": 0,
	}, "interior margin")
	mustFailContaining(t, srv, "workbench_review_motion", map[string]any{
		"neutral": refPath, "poses": map[string]any{"p1": refPath}, "regions": map[string]any{"r": []int{0, 0, 32, 32}}, "alpha_floor": 0,
	}, "alpha floor")
	mustFailContaining(t, srv, "workbench_review_motion", map[string]any{
		"neutral": refPath, "poses": map[string]any{"p1": refPath}, "regions": map[string]any{"r": []int{0, 0, 32, 32}},
		"attachments": map[string]any{"a": map[string]any{"driver": []int{0, 0, 16, 16}, "follower": []int{16, 0, 32, 16}, "search_px": 0}},
	}, "Attachment search")
	mustFailContaining(t, srv, "workbench_replay_frame", map[string]any{
		"project": proj, "progress": 0.5, "mode": "bogus",
	}, "Unsupported replay mode")
	mustFailContaining(t, srv, "workbench_replay_export", map[string]any{
		"project": proj, "mode": "bogus",
	}, "Unsupported replay mode")
	mustFailContaining(t, srv, "workbench_soundtrack", map[string]any{
		"action": "synth", "timeline": planPath, "style": "bogus",
	}, "Unsupported soundtrack style")
}
