package mcpserver

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/workspace"
)

func makeV0430BustMCPProject(t *testing.T, dir string) string {
	t.Helper()
	proj := pilot.New()

	const (
		torsoID    = "11111111-1111-4111-8111-111111111101"
		neckID     = "11111111-1111-4111-8111-111111111102"
		earLID     = "11111111-1111-4111-8111-111111111103"
		earRID     = "11111111-1111-4111-8111-111111111104"
		faceID     = "11111111-1111-4111-8111-111111111105"
		noseID     = "11111111-1111-4111-8111-111111111106"
		hairSideID = "11111111-1111-4111-8111-111111111107"
		bangsID    = "11111111-1111-4111-8111-111111111108"

		grpTorsoID = "22222222-2222-4222-8222-222222222201"
		grpHeadID  = "22222222-2222-4222-8222-222222222202"
		grpBangsID = "22222222-2222-4222-8222-222222222203"
	)

	rev, err := proj.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "l-torso", Name: "torso", Marks: []pilot.Mark{{ID: "m-torso", Stage: pilot.Base, Path: "M 64 170 L 192 170 L 192 250 L 64 250 Z", Color: "#5a6b8c"}}},
		{ID: "l-neck", Name: "neck", Marks: []pilot.Mark{{ID: "m-neck", Stage: pilot.Base, Path: "M 110 142 L 146 142 L 146 178 L 110 178 Z", Color: "#f2d2c4"}}},
		{ID: "l-ear-l", Name: "ear_L", Marks: []pilot.Mark{{ID: "m-ear-l", Stage: pilot.Base, Path: "M 68 88 L 88 88 L 88 122 L 68 122 Z", Color: "#f0cbba"}}},
		{ID: "l-ear-r", Name: "ear_R", Marks: []pilot.Mark{{ID: "m-ear-r", Stage: pilot.Base, Path: "M 168 88 L 188 88 L 188 122 L 168 122 Z", Color: "#f0cbba"}}},
		{ID: "l-face", Name: "face", Marks: []pilot.Mark{{ID: "m-face", Stage: pilot.Base, Path: "M 84 62 L 172 62 L 172 150 L 84 150 Z", Color: "#f7dcd0"}}},
		{ID: "l-nose", Name: "nose", Marks: []pilot.Mark{{ID: "m-nose", Stage: pilot.Base, Path: "M 124 102 L 132 102 L 132 114 L 124 114 Z", Color: "#e8bfa8"}}},
		{ID: "l-hair-side", Name: "hair_side_L", Marks: []pilot.Mark{{ID: "m-hair-side", Stage: pilot.Base, Path: "M 66 74 L 84 74 L 84 166 L 66 166 Z", Color: "#3a2e54"}}},
		{ID: "l-bangs", Name: "hair_front", Marks: []pilot.Mark{{ID: "m-bangs", Stage: pilot.Base, Path: "M 82 54 L 174 54 L 174 96 L 82 96 Z", Color: "#3a2e54"}}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Anchors = nil
	rev.MotionParts = []pilot.MotionPart{
		{ID: torsoID, Name: "torso", Marks: []string{"m-torso"}, ExportEnabled: true},
		{ID: neckID, Name: "neck", Marks: []string{"m-neck"}, ExportEnabled: true},
		{ID: earLID, Name: "ear_L", Marks: []string{"m-ear-l"}, ExportEnabled: true},
		{ID: earRID, Name: "ear_R", Marks: []string{"m-ear-r"}, ExportEnabled: true},
		{ID: faceID, Name: "face", Marks: []string{"m-face"}, ExportEnabled: true},
		{ID: noseID, Name: "nose", Marks: []string{"m-nose"}, ExportEnabled: true},
		{ID: hairSideID, Name: "hair_side_L", Marks: []string{"m-hair-side"}, ExportEnabled: true},
		{ID: bangsID, Name: "hair_front", Marks: []string{"m-bangs"}, ExportEnabled: true},
	}

	rig := &pilot.InochiRig{
		Groups: []pilot.InochiGroup{
			{ID: grpTorsoID, Name: "Torso", Pivot: []float32{128, 210}, Parts: []string{torsoID, neckID}},
			{ID: grpHeadID, Parent: grpTorsoID, Name: "Head", Pivot: []float32{128, 110}, Parts: []string{faceID, noseID, earLID, earRID, hairSideID}},
			{ID: grpBangsID, Parent: grpHeadID, Name: "Bangs", Pivot: []float32{128, 70}, Parts: []string{bangsID}},
		},
		Parameters: []pilot.InochiParameter{
			{
				ID: "p-torso-tilt", Name: "Torso::Tilt", Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{PartID: grpTorsoID, Property: "rotate_z", Values: []float32{-0.2, 0, 0.2}}},
			},
			{
				ID: "p-head-tilt", Name: "Head::Tilt", Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{PartID: grpHeadID, Property: "rotate_z", Values: []float32{-0.3, 0, 0.3}}},
			},
			{
				ID: "p-bangs-sway", Name: "Bangs::Sway", Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{PartID: grpBangsID, Property: "rotate_z", Values: []float32{-0.35, 0, 0.35}}},
			},
			{
				ID: "p-hair-side-sway", Name: "Hair::SideL", Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{PartID: hairSideID, Property: "rotate_z", Values: []float32{-0.85, 0, 0.85}}},
			},
			{
				ID: "p-head-yaw", Name: "Head::Yaw", Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{PartID: grpHeadID, Property: "translate_x", Values: []float32{-8, 0, 8}}},
			},
			{
				ID: "p-head-pitch", Name: "Head::Pitch", Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{PartID: grpHeadID, Property: "translate_y", Values: []float32{-6, 0, 6}}},
			},
			{
				ID: "p-mouth-open", Name: "Mouth::Open", Keys: []float32{0, 1},
				Channels: []pilot.InochiChannel{{PartID: noseID, Property: "scale_y", Values: []float32{1, 1.1}}},
			},
			{
				ID: "p-body-breath", Name: "Body::Breath", Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{PartID: grpTorsoID, Property: "translate_y", Values: []float32{2, 0, -2}}},
			},
		},
		Pendulums: []pilot.InochiPendulum{
			{
				ID:          "pend-hair-side-l",
				Name:        "HairSideL",
				Parameter:   "p-hair-side-sway",
				Parent:      grpHeadID,
				Anchor:      []float32{75, 76},
				Gravity:     1.0,
				Length:      110,
				Frequency:   1.4,
				Damping:     0.45,
				Gain:        1.2,
				OutputScale: &[2]float64{1.2, 1.2},
			},
		},
		Animations: []pilot.InochiAnimation{
			{
				Name:     "NodAnticipated",
				Timestep: 1.0 / 60.0,
				Length:   40,
				Lanes: []pilot.InochiAnimationLane{
					{
						Param: "p-torso-tilt",
						Frames: []pilot.InochiAnimationFrame{
							{Frame: 0, Value: 0},
							{Frame: 2, Value: 0.7},
							{Frame: 40, Value: 0.7},
						},
					},
				},
			},
		},
		Skeleton: &skeleton.Skeleton{
			Bones: []skeleton.Bone{
				{Name: "root", X: 128, Y: 240, Length: 0},
				{Name: "pelvis", Parent: "root", X: 0, Y: -20, Length: 20},
				{Name: "spine", Parent: "pelvis", X: 0, Y: -30, Length: 30},
				{Name: "chest", Parent: "spine", X: 0, Y: -30, Length: 30},
				{Name: "neck", Parent: "chest", X: 0, Y: -20, Length: 20},
				{Name: "head", Parent: "neck", X: 0, Y: -40, Length: 40},
				{Name: "shoulder_R", Parent: "chest", X: 24, Y: 0, Length: 16},
				{Name: "upper_arm_R", Parent: "shoulder_R", X: 16, Y: 0, Length: 34},
				{Name: "forearm_R", Parent: "upper_arm_R", X: 34, Y: 0, Length: 30},
				{Name: "hand_R", Parent: "forearm_R", X: 30, Y: 0, Length: 14},
				{Name: "shoulder_L", Parent: "chest", X: -24, Y: 0, Length: 16},
				{Name: "upper_arm_L", Parent: "shoulder_L", X: -16, Y: 0, Length: 34},
				{Name: "forearm_L", Parent: "upper_arm_L", X: -34, Y: 0, Length: 30},
				{Name: "hand_L", Parent: "forearm_L", X: -30, Y: 0, Length: 14},
			},
		},
	}

	boundRig, err := rev.BindInochiRig(context.Background(), *rig)
	if err != nil {
		t.Fatalf("BindInochiRig: %v", err)
	}
	rev.Rig = boundRig
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir
}

func writeSyntheticMCPWAV(t *testing.T, path string) {
	t.Helper()
	const sr = 16000
	const n = sr // 1.0s
	samples := make([]float32, n)
	phase := 0.0
	for i := 0; i < n; i++ {
		ts := float64(i) / sr
		amp := 0.55
		f0 := 220.0 + 80.0*ts
		if ts >= 0.45 && ts < 0.70 {
			amp = 0
		}
		phase += 2 * math.Pi * f0 / sr
		samples[i] = float32(amp * (0.7*math.Sin(phase) + 0.3*math.Sin(2*phase)))
	}
	var buf bytes.Buffer
	if err := prosody.WriteWAV16(&buf, samples, sr); err != nil {
		t.Fatalf("WriteWAV16: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write wav: %v", err)
	}
}

func TestV0430_MCP_AllSixToolsAndCapabilities(t *testing.T) {
	root, _, srv := makeTestServer(t)

	if ServerVersion != "0.4.65" {
		t.Fatalf("ServerVersion = %q, want 0.4.65", ServerVersion)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("registered tool count = %d, want 40", got)
	}

	// Verify capabilities advertise all six v0.4.30 flags at both top-level and engine.
	caps, err := srv.CallTool("workbench_capabilities", nil)
	if err != nil {
		t.Fatalf("workbench_capabilities: %v", err)
	}
	engine := caps["engine"].(map[string]any)
	for _, key := range []string{"motion_fx", "head_turn_25d", "cast_shadows", "prosody_choreograph", "motion_retarget", "collision_2d"} {
		if caps[key] != true {
			t.Errorf("caps[%q] = %v, want true", key, caps[key])
		}
		if engine[key] != true {
			t.Errorf("caps.engine[%q] = %v, want true", key, engine[key])
		}
	}

	projDir := makeV0430BustMCPProject(t, filepath.Join(root, "bust-proj"))

	// 1. workbench_apply_motion_fx
	mfxRes, err := srv.CallTool("workbench_apply_motion_fx", map[string]any{
		"project":           projDir,
		"preset":            "anticipated",
		"overlap_delay_sec": 0.06,
		"overlap_gain":      1.12,
		"fps":               60,
		"commit":            true,
	})
	if err != nil {
		t.Fatalf("workbench_apply_motion_fx: %v", err)
	}
	if mfxRes["status"] != "ok" || mfxRes["committed"] != true {
		t.Fatalf("unexpected motion_fx response: %+v", mfxRes)
	}
	mfxRep := mfxRes["report"].(*pilot.MotionFXReport)
	if mfxRep.LanesFiltered < 1 || mfxRep.OverlapChains < 1 {
		t.Fatalf("unexpected MotionFXReport: %+v", mfxRep)
	}

	// 2. workbench_synthesize_head_turn
	htRes, err := srv.CallTool("workbench_synthesize_head_turn", map[string]any{
		"project":      projDir,
		"max_yaw_deg":  35,
		"max_pitch_deg": 25,
		"grid_cols":    5,
		"grid_rows":    5,
		"include_roll": true,
		"commit":       true,
	})
	if err != nil {
		t.Fatalf("workbench_synthesize_head_turn: %v", err)
	}
	if htRes["status"] != "ok" || htRes["grid_cols"] != 5 || htRes["grid_rows"] != 5 || htRes["committed"] != true {
		t.Fatalf("unexpected head_turn response: %+v", htRes)
	}
	zParts := htRes["zsort_parts"].([]string)
	if len(zParts) == 0 {
		t.Fatalf("expected zsort_parts for ears/side-hair")
	}

	// 3. workbench_compile_cast_shadows
	csRes, err := srv.CallTool("workbench_compile_cast_shadows", map[string]any{
		"project":        projDir,
		"auto":           true,
		"blur_radius_px": 3,
		"opacity":        0.45,
		"light_x":        0.4,
		"light_y":        0.2,
		"preview":        true,
		"commit":         true,
	})
	if err != nil {
		t.Fatalf("workbench_compile_cast_shadows: %v", err)
	}
	if csRes["status"] != "ok" || csRes["committed"] != true || csRes["rule_count"].(int) < 1 {
		t.Fatalf("unexpected cast_shadows response: %+v", csRes)
	}
	prevBytes, err := os.ReadFile(asStr(csRes["preview_path"]))
	if err != nil {
		t.Fatalf("read preview_path: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(prevBytes)); err != nil {
		t.Fatalf("invalid cast shadow preview PNG: %v", err)
	}

	// 4. workbench_choreograph_prosody
	wavPath := filepath.Join(root, "speech.wav")
	writeSyntheticMCPWAV(t, wavPath)
	prRes, err := srv.CallTool("workbench_choreograph_prosody", map[string]any{
		"project":        projDir,
		"wav":            wavPath,
		"animation_name": "MCPGreeting",
		"mode":           "speech",
		"fps":            30,
		"expressiveness": 1.0,
		"seed":           42,
		"commit":         true,
	})
	if err != nil {
		t.Fatalf("workbench_choreograph_prosody: %v", err)
	}
	if prRes["status"] != "ok" || prRes["animation_name"] != "MCPGreeting" || prRes["channel_count"].(int) < 10 {
		t.Fatalf("unexpected prosody response: %+v", prRes)
	}

	// 5a. workbench_retarget_motion (list_presets=true)
	listRes, err := srv.CallTool("workbench_retarget_motion", map[string]any{
		"list_presets": true,
	})
	if err != nil {
		t.Fatalf("workbench_retarget_motion(list_presets): %v", err)
	}
	if len(listRes["presets"].([]string)) != 8 {
		t.Fatalf("expected 8 presets, got %v", listRes["presets"])
	}

	// 5b. workbench_retarget_motion (preset=wave_hello)
	rtRes, err := srv.CallTool("workbench_retarget_motion", map[string]any{
		"project": projDir,
		"preset":  "wave_hello",
		"commit":  true,
	})
	if err != nil {
		t.Fatalf("workbench_retarget_motion(wave_hello): %v", err)
	}
	if rtRes["status"] != "ok" || rtRes["clip_name"] != "wave_hello" || rtRes["committed"] != true {
		t.Fatalf("unexpected retarget response: %+v", rtRes)
	}

	// 6. workbench_audit_collisions (audit + clamp)
	ccRes, err := srv.CallTool("workbench_audit_collisions", map[string]any{
		"project":            projDir,
		"clamp":              true,
		"particle_radius_px": 4.0,
		"default_swing_deg":  50.0,
		"commit":             true,
	})
	if err != nil {
		t.Fatalf("workbench_audit_collisions: %v", err)
	}
	if ccRes["status"] != "ok" || ccRes["committed"] != true {
		t.Fatalf("unexpected collision response: %+v", ccRes)
	}
	ccRep := ccRes["report"].(*pilot.CollisionRigReport)
	if ccRep.ColliderCount < 1 || ccRep.ClippedCount < 1 || ccRep.ClampedCount < 1 {
		t.Fatalf("expected clipped+clamped pendulum, got %+v", ccRep)
	}
}
