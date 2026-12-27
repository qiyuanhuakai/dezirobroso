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
	if ServerVersion != "0.4.65" {
		t.Fatalf("ServerVersion = %q, want 0.4.65", ServerVersion)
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
		"grip_kit", "prop_ik", "leg_ik",
		"contact_seam_audit", "anatomical_rom_guard", "grasp_taxonomy", "ballistic_jump",
		"hand_chirality_solver", "prop_penetration_audit", "prop_rig_blueprint", "hand_scale_parity_audit",
		"hand_synth", "prop_kit_slicer",
		"auto_skin_weights", "advanced_ik_solver", "full_trs_bake", "fullbody_ik", "pixel_compiler_v2", "pet_dual_mode_ik", "sleeve_map_solver",
		"inp_sync_to_project", "auto_split_project_commit",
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

	// 7. Test v0.4.46 grip_kit, prop_ik, leg_ik via both workbench_compile_rig_part and legacy aliases
	v0446Doc := map[string]any{
		"meta": map[string]any{"name": "mcp-v0446-test", "version": "0.8.7"},
		"nodes": map[string]any{
			"uuid": 1, "name": "Root", "type": "Node",
			"transform": map[string]any{"trans": []float64{0, 0, 0}},
			"children": []any{
				map[string]any{"uuid": 2, "name": "TorsoRoot", "type": "Node", "transform": map[string]any{"trans": []float64{0, 120, 0}}},
				map[string]any{"uuid": 3, "name": "GroundShadow", "type": "Part", "transform": map[string]any{"trans": []float64{0, 600, 0}}},
				map[string]any{
					"uuid": 10, "name": "ArmRoot_L", "type": "Node",
					"transform": map[string]any{"trans": []float64{-60, -40, 0}},
					"children": []any{
						map[string]any{
							"uuid": 11, "name": "Elbow_L", "type": "Node",
							"transform": map[string]any{"trans": []float64{-45, 65, 0}},
							"children": []any{
								map[string]any{
									"uuid": 12, "name": "Wrist_L", "type": "Node", "opacity": 1.0, "zsort": -16.0,
									"transform": map[string]any{"trans": []float64{55, 45, 0}},
									"children": []any{
										map[string]any{"uuid": 13, "name": "palm_back_L", "type": "Part", "opacity": 0.0, "zsort": -10.0},
										map[string]any{"uuid": 14, "name": "HandSocket_L", "type": "Node", "opacity": 0.0, "zsort": -72.5},
										map[string]any{"uuid": 15, "name": "grip_front_L", "type": "Part", "opacity": 1.0, "zsort": -60.0},
									},
								},
							},
						},
					},
				},
				map[string]any{
					"uuid": 20, "name": "ArmRoot_R", "type": "Node",
					"transform": map[string]any{"trans": []float64{60, -40, 0}},
					"children": []any{
						map[string]any{
							"uuid": 21, "name": "Elbow_R", "type": "Node",
							"transform": map[string]any{"trans": []float64{45, 65, 0}},
							"children": []any{
								map[string]any{
									"uuid": 22, "name": "Wrist_R", "type": "Node", "opacity": 1.0, "zsort": -16.0,
									"transform": map[string]any{"trans": []float64{-55, 45, 0}},
								},
							},
						},
					},
				},
				map[string]any{"uuid": 30, "name": "Gamepad", "type": "Part", "transform": map[string]any{"trans": []float64{0, 70, 0}}},
				map[string]any{
					"uuid": 40, "name": "Hip_L", "type": "Node",
					"transform": map[string]any{"trans": []float64{-65, 220, 0}},
					"children": []any{
						map[string]any{
							"uuid": 41, "name": "Knee_L", "type": "Node",
							"transform": map[string]any{"trans": []float64{-4, 190, 0}},
							"children": []any{
								map[string]any{"uuid": 42, "name": "Ankle_L", "type": "Node", "transform": map[string]any{"trans": []float64{2, 185, 0}}},
							},
						},
					},
				},
				map[string]any{
					"uuid": 50, "name": "Hip_R", "type": "Node",
					"transform": map[string]any{"trans": []float64{65, 220, 0}},
					"children": []any{
						map[string]any{
							"uuid": 51, "name": "Knee_R", "type": "Node",
							"transform": map[string]any{"trans": []float64{4, 190, 0}},
							"children": []any{
								map[string]any{"uuid": 52, "name": "Ankle_R", "type": "Node", "transform": map[string]any{"trans": []float64{-2, 185, 0}}},
							},
						},
					},
				},
			},
		},
		"param": []any{},
	}
	v0446Raw, err := json.Marshal(v0446Doc)
	if err != nil {
		t.Fatal(err)
	}
	var v0446Buf bytes.Buffer
	v0446Buf.WriteString("TRNSRTS\x00")
	_ = binary.Write(&v0446Buf, binary.BigEndian, uint32(len(v0446Raw)))
	v0446Buf.Write(v0446Raw)
	v0446Buf.WriteString("TEX_SECT\x00\x00\x00\x00")
	if err := os.WriteFile(filepath.Join(wsDir, "v0446.inp"), v0446Buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	// Separate legik fixture using "puppet" root key
	v0446LegDoc := map[string]any{
		"meta":   v0446Doc["meta"],
		"puppet": v0446Doc["nodes"],
		"param":  []any{},
	}
	v0446LegRaw, err := json.Marshal(v0446LegDoc)
	if err != nil {
		t.Fatal(err)
	}
	var v0446LegBuf bytes.Buffer
	v0446LegBuf.WriteString("TRNSRTS\x00")
	_ = binary.Write(&v0446LegBuf, binary.BigEndian, uint32(len(v0446LegRaw)))
	v0446LegBuf.Write(v0446LegRaw)
	v0446LegBuf.WriteString("TEX_SECT\x00\x00\x00\x00")
	if err := os.WriteFile(filepath.Join(wsDir, "v0446_leg_in.inp"), v0446LegBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type": "grip_kit",
		"inp":       "v0446.inp",
		"side":      "left",
		"out_inp":   "v0446_grip.inp",
	})
	mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type": "prop_ik",
		"inp":       "v0446.inp",
		"prop":      "Gamepad",
		"preset":    "gamepad_play",
		"out_inp":   "v0446_prop.inp",
	})
	mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":   "leg_ik",
		"inp":         "v0446_leg_in.inp",
		"mode":        "both",
		"shadow_node": "GroundShadow",
		"out_inp":     "v0446_leg.inp",
	})
	mustCall(t, srv, "workbench_build_grip_kit", map[string]any{
		"inp":  "v0446.inp",
		"side": "left",
	})
	mustCall(t, srv, "workbench_solve_prop_ik", map[string]any{
		"inp":    "v0446.inp",
		"prop":   "Gamepad",
		"preset": "mic_sway",
	})
	mustCall(t, srv, "workbench_solve_leg_ik", map[string]any{
		"inp":  "v0446_leg_in.inp",
		"mode": "crouch",
	})

	// 8. Wave 2 biomechanics MCP tests
	biomechAudit := mustCall(t, srv, "workbench_audit_rig", map[string]any{
		"checks":        []any{"contact", "rom"},
		"artifact":      "v0446.inp",
		"contact_strip": "mcp_contact_strip.png",
	})
	if biomechAudit["contact_audit"] == nil || biomechAudit["rom_audit"] == nil {
		t.Fatalf("missing contact_audit or rom_audit in workbench_audit_rig response: %#v", biomechAudit)
	}
	if fi, err := os.Stat(filepath.Join(wsDir, "mcp_contact_strip.png")); err != nil || fi.Size() == 0 {
		t.Fatalf("mcp_contact_strip.png missing or empty: %v", err)
	}

	graspsRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":   "grip_kit",
		"list_grasps": true,
	})
	graspsRaw, err := json.Marshal(graspsRes["grasps"])
	if err != nil {
		t.Fatal(err)
	}
	var graspsList []map[string]any
	if err := json.Unmarshal(graspsRaw, &graspsList); err != nil || len(graspsList) != 6 {
		t.Fatalf("expected 6 grasps from MCP list_grasps, got %d (err=%v)", len(graspsList), err)
	}

	gripGraspRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type": "grip_kit",
		"inp":       "v0446.inp",
		"side":      "left",
		"prop":      "prop_gamepad_back_body",
		"grasp":     "auto",
	})
	if gripGraspRes["grasp_spec"] == nil {
		t.Fatalf("missing grasp_spec in grip_kit auto response")
	}

	ballisticRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":    "leg_ik",
		"inp":          "v0446_leg_in.inp",
		"jump_style":   "cheerful_jump",
		"jump_fps":     30,
		"out_timeline": "mcp_jump.json",
	})
	if ballisticRes["ballistic_audit"] == nil {
		t.Fatalf("missing ballistic_audit in leg_ik jump_style response")
	}
	if fi, err := os.Stat(filepath.Join(wsDir, "mcp_jump.json")); err != nil || fi.Size() == 0 {
		t.Fatalf("mcp_jump.json missing or empty: %v", err)
	}

	// 9. Chirality topology, PropRig blueprint, prop-penetration, and hand-scale parity MCP tests
	topoRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":          "grip_kit",
		"prop":               "prop_gamepad_back_body",
		"grasp":              "two_hand_rim",
		"prop_facing":        "screen_facing_user",
		"topology":           true,
		"prop_rig_blueprint": true,
	})
	if topoRes["topology"] == nil || topoRes["prop_rig_blueprint"] == nil {
		t.Fatalf("missing topology or prop_rig_blueprint in MCP response: %#v", topoRes)
	}
	penAudit := mustCall(t, srv, "workbench_audit_rig", map[string]any{
		"checks":          []any{"prop_penetration", "hand_scale"},
		"artifact":        "v0446.inp",
		"prop_node":       "Gamepad",
		"prop_facing":     "screen_facing_user",
		"penetration_map": "mcp_pen.png",
	})
	if penAudit["prop_penetration_audit"] == nil || penAudit["hand_scale_audit"] == nil {
		t.Fatalf("missing prop_penetration_audit or hand_scale_audit: %#v", penAudit)
	}
	if fi, err := os.Stat(filepath.Join(wsDir, "mcp_pen.png")); err != nil || fi.Size() == 0 {
		t.Fatalf("mcp_pen.png missing or empty: %v", err)
	}

	// 10. Standalone PropRig painted slicer via MCP workbench_compile_rig_part(part_type="grip_kit", slice_painted=...)
	paintedPath := filepath.Join(wsDir, "painted_gp.png")
	pImg := image.NewNRGBA(image.Rect(0, 0, 120, 100))
	bg := color.NRGBA{248, 243, 240, 255}
	propCol := color.NRGBA{246, 208, 219, 255}
	skinCol := color.NRGBA{254, 225, 213, 255}
	for y := 0; y < 100; y++ {
		for x := 0; x < 120; x++ {
			pImg.SetNRGBA(x, y, bg)
		}
	}
	for y := 25; y < 75; y++ {
		for x := 25; x < 95; x++ {
			pImg.SetNRGBA(x, y, propCol)
		}
	}
	for y := 35; y < 65; y++ {
		for x := 10; x < 35; x++ {
			pImg.SetNRGBA(x, y, skinCol)
		}
		for x := 85; x < 110; x++ {
			pImg.SetNRGBA(x, y, skinCol)
		}
	}
	pf, err := os.Create(paintedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(pf, pImg); err != nil {
		_ = pf.Close()
		t.Fatal(err)
	}
	_ = pf.Close()
	sliceRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":     "grip_kit",
		"slice_painted": "painted_gp.png",
		"slice_mode":    "gamepad_back",
		"slice_out_dir": "sliced_gp",
		"slice_board":   "sliced_gp_board.png",
	})
	if sliceRes["status"] != "ok" || sliceRes["metrics"] == nil {
		t.Fatalf("unexpected slice_painted MCP response: %#v", sliceRes)
	}
	for _, rel := range []string{
		"sliced_gp/cutout.png",
		"sliced_gp/hand_back.png",
		"sliced_gp/prop_body.png",
		"sliced_gp/hand_front.png",
		"sliced_gp/hand_front_L.png",
		"sliced_gp/hand_front_R.png",
		"sliced_gp/composite_verify.png",
		"sliced_gp_board.png",
	} {
		if fi, err := os.Stat(filepath.Join(wsDir, filepath.FromSlash(rel))); err != nil || fi.Size() == 0 {
			t.Fatalf("expected sliced MCP artifact %s missing or empty: %v", rel, err)
		}
	}

	// 11. v0.4.60 auto_weights & fullbody_ik MCP dispatch
	skelJSON := filepath.Join(wsDir, "v0460_skel.json")
	skelDoc := map[string]any{
		"bones": []any{
			map[string]any{"name": "pelvis", "x": 0.0, "y": 0.0, "length": 20.0},
			map[string]any{"name": "torso", "parent": "pelvis", "x": 0.0, "y": -20.0, "length": 60.0},
			map[string]any{"name": "uarm_r", "parent": "torso", "x": 20.0, "y": -50.0, "length": 40.0},
			map[string]any{"name": "farm_r", "parent": "uarm_r", "x": 0.0, "y": 40.0, "length": 40.0},
			map[string]any{"name": "thigh_l", "parent": "pelvis", "x": -12.0, "y": 0.0, "length": 50.0},
			map[string]any{"name": "shin_l", "parent": "thigh_l", "x": 0.0, "y": 50.0, "length": 50.0},
		},
		"ik": []any{
			map[string]any{"name": "arm_r_ik", "solver": "two_bone", "bones": []string{"uarm_r", "farm_r"}, "target_x": 25.0, "target_y": 20.0, "mix": 1.0, "softness": 4.0},
			map[string]any{"name": "leg_l_ik", "solver": "two_bone", "bones": []string{"thigh_l", "shin_l"}, "target_x": -12.0, "target_y": 95.0, "mix": 1.0},
		},
	}
	sb, _ := json.Marshal(skelDoc)
	if err := os.WriteFile(skelJSON, sb, 0o644); err != nil {
		t.Fatal(err)
	}
	awRes := mustCall(t, srv, "workbench_mesh_tool", map[string]any{
		"mode":           "auto_weights",
		"skeleton_json":  "v0460_skel.json",
		"max_influences": 4,
		"smooth_iters":   2,
		"bone":           "torso",
		"heatmap_out":    "v0460_hm.png",
		"out_json":       "v0460_aw.json",
	})
	if awRes["status"] != "ok" || awRes["report"] == nil {
		t.Fatalf("unexpected auto_weights MCP response: %#v", awRes)
	}
	if fi, err := os.Stat(filepath.Join(wsDir, "v0460_hm.png")); err != nil || fi.Size() == 0 {
		t.Fatalf("v0460_hm.png missing or empty: %v", err)
	}
	fbRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":     "fullbody_ik",
		"skeleton_json": "v0460_skel.json",
		"request": map[string]any{
			"pelvis_bone":  "pelvis",
			"balance_com":  true,
			"foot_locks":   []any{map[string]any{"ik_name": "leg_l_ik", "target": []float64{-12, 95}}},
			"hand_targets": []any{map[string]any{"ik_name": "arm_r_ik", "target": []float64{30, 50}, "weight": 1.0}},
		},
		"out_json": "v0460_fb.json",
	})
	if fbRes["status"] != "ok" || fbRes["report"] == nil {
		t.Fatalf("unexpected fullbody_ik MCP response: %#v", fbRes)
	}

	// 12. sleeve_map MCP dispatch end-to-end
	smDoc := map[string]any{
		"nodes": map[string]any{
			"uuid": 1, "name": "Root", "type": "Node",
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children": []any{
				map[string]any{
					"uuid": 10, "name": "ArmRoot_L", "type": "Node",
					"transform": map[string]any{"trans": []float64{-212, -792, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"children": []any{
						map[string]any{
							"uuid": 11, "name": "Elbow_L", "type": "Node",
							"transform": map[string]any{"trans": []float64{-138, 368, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
							"children": []any{
								map[string]any{
									"uuid": 12, "name": "Wrist_L", "type": "Node",
									"transform": map[string]any{"trans": []float64{-122, 300, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
								},
							},
						},
						map[string]any{
							"uuid": 20, "name": "ball-left-sleeve", "type": "Part",
							"mesh": map[string]any{
								"verts": []float64{
									-60, 100, 60, 100,
									-180, 370, -60, 370,
									-260, 640, -140, 640,
								},
								"indices": []int{0, 1, 3, 0, 3, 2, 2, 3, 5, 2, 5, 4},
							},
						},
					},
				},
			},
		},
		"param": []any{
			map[string]any{
				"uuid": 500, "name": "Wave", "is_vec2": false,
				"axis_points": [][]float64{{0, 0.5, 1.0}, {0}},
				"bindings": []any{
					map[string]any{
						"node": 11, "param_name": "transform.r.z",
						"values":           [][]float64{{0}, {0.8}, {1.6}},
						"isSet":            [][]bool{{true}, {true}, {true}},
						"interpolate_mode": "Linear",
					},
				},
			},
		},
	}
	smJSON, _ := json.Marshal(smDoc)
	smINP := make([]byte, 12+len(smJSON)+12)
	copy(smINP[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(smINP[8:12], uint32(len(smJSON)))
	copy(smINP[12:12+len(smJSON)], smJSON)
	copy(smINP[12+len(smJSON):], append([]byte("TEX_SECT"), 0, 0, 0, 0))
	if err := os.WriteFile(filepath.Join(wsDir, "sleeve_test.inp"), smINP, 0o644); err != nil {
		t.Fatal(err)
	}
	smRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":     "sleeve_map",
		"inp":           "sleeve_test.inp",
		"param_name":    "Wave",
		"sleeve_node":   "ball-left-sleeve",
		"arm_root_node": "ArmRoot_L",
		"elbow_node":    "Elbow_L",
		"wrist_node":    "Wrist_L",
		"out_inp":       "sleeve_test_out.inp",
		"out_json":      "sleeve_test.json",
	})
	if smRes["status"] != "ok" || smRes["report"] == nil {
		t.Fatalf("unexpected sleeve_map MCP response: %#v", smRes)
	}
	if fi, err := os.Stat(filepath.Join(wsDir, "sleeve_test_out.inp")); err != nil || fi.Size() == 0 {
		t.Fatalf("sleeve_test_out.inp missing or empty: %v", err)
	}
}
