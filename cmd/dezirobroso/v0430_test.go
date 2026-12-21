package main

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/workspace"
)

func makeV0430BustCLIProject(t *testing.T, dir string) string {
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

func writeSyntheticSpeechWAV(t *testing.T, path string) {
	t.Helper()
	const sr = 16000
	const dur = 1.0
	n := int(sr * dur)
	samples := make([]float32, n)
	phase := 0.0
	for i := 0; i < n; i++ {
		ts := float64(i) / sr
		var amp, f0 float64
		switch {
		case ts < 0.45:
			amp = 0.55
			f0 = 220.0 + 90.0*(ts/0.45)
		case ts < 0.70:
			amp = 0.0
			f0 = 220.0
		default:
			amp = 0.70
			f0 = 260.0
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

func TestV0430_CLI_AllSixCommandsAndCapabilities(t *testing.T) {
	tmp := t.TempDir()
	projDir := makeV0430BustCLIProject(t, filepath.Join(tmp, "proj"))

	// 0. capabilities advertises all six v0.4.30 flags.
	caps := captureRunJSON(t, "capabilities")
	for _, key := range []string{"motion_fx", "head_turn_25d", "cast_shadows", "prosody_choreograph", "motion_retarget", "collision_2d"} {
		if caps[key] != true {
			t.Errorf("capabilities[%q] = %v, want true", key, caps[key])
		}
	}

	// 1. motion-fx
	mfxOut := filepath.Join(tmp, "motionfx-rig.json")
	mfxRes := captureRunJSON(t, "motion-fx", "-project", projDir, "-preset", "anticipated", "-delay", "0.06", "-gain", "1.12", "-fps", "60", "-out-rig", mfxOut, "-apply")
	if mfxRes["status"] != "ok" || mfxRes["applied"] != true {
		t.Fatalf("motion-fx failed: %+v", mfxRes)
	}
	mfxRep := mfxRes["report"].(map[string]any)
	if mfxRep["lanes_filtered"].(float64) < 1 || mfxRep["overlap_chains"].(float64) < 1 {
		t.Fatalf("unexpected motion-fx report: %+v", mfxRep)
	}
	if _, err := os.Stat(mfxOut); err != nil {
		t.Fatalf("motion-fx out-rig missing: %v", err)
	}

	// 2. head-turn (5x5 + include-roll)
	htOut := filepath.Join(tmp, "headturn-rig.json")
	htRes := captureRunJSON(t, "head-turn", "-project", projDir, "-max-yaw", "35", "-max-pitch", "25", "-cols", "5", "-rows", "5", "-include-roll", "-out-rig", htOut, "-apply")
	if htRes["status"] != "ok" || htRes["grid_cols"].(float64) != 5 || htRes["grid_rows"].(float64) != 5 {
		t.Fatalf("head-turn failed: %+v", htRes)
	}
	zSortParts := htRes["zsort_parts"].([]any)
	if len(zSortParts) == 0 {
		t.Fatalf("expected non-empty zsort_parts for ears/side-hair, got %+v", htRes)
	}

	// 3. cast-shadow (preview PNG + apply + verify exported .inp)
	csPreview := filepath.Join(tmp, "cast-shadow-preview.png")
	csOut := filepath.Join(tmp, "castshadow-rig.json")
	csRes := captureRunJSON(t, "cast-shadow", "-project", projDir, "-auto=true", "-blur", "3", "-opacity", "0.45", "-light-x", "0.5", "-light-y", "0.2", "-preview", csPreview, "-out-rig", csOut, "-apply")
	if csRes["status"] != "ok" || csRes["rule_count"].(float64) < 1 {
		t.Fatalf("cast-shadow failed: %+v", csRes)
	}
	pngBytes, err := os.ReadFile(csPreview)
	if err != nil {
		t.Fatalf("cast-shadow preview missing: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
		t.Fatalf("cast-shadow preview invalid PNG: %v", err)
	}
	inpPath := filepath.Join(tmp, "v0430-shadow.inp")
	expRes := captureRunJSON(t, "export", "-format", "inp", "-allow-controller-loss", "-out", inpPath, projDir)
	if expRes["status"] != "ok" {
		t.Fatalf("export inp failed: %+v", expRes)
	}
	inpBytes, err := os.ReadFile(inpPath)
	if err != nil {
		t.Fatalf("read inp: %v", err)
	}
	ver, err := inoverify.VerifyINPBytes(inpBytes)
	if err != nil || ver["ok"] != true {
		t.Fatalf("VerifyINPBytes failed: err=%v report=%+v", err, ver)
	}

	// 4. prosody (synthetic WAV -> choreographed animation)
	wavPath := filepath.Join(tmp, "speech.wav")
	writeSyntheticSpeechWAV(t, wavPath)
	prOut := filepath.Join(tmp, "prosody-rig.json")
	prRes := captureRunJSON(t, "prosody", "-wav", wavPath, "-project", projDir, "-anim", "GreetingSpeech", "-mode", "speech", "-fps", "30", "-expressiveness", "1.1", "-seed", "7", "-out-rig", prOut, "-apply")
	if prRes["status"] != "ok" || prRes["animation_name"] != "GreetingSpeech" || prRes["channel_count"].(float64) < 10 {
		t.Fatalf("prosody failed: %+v", prRes)
	}

	// 5a. retarget -list-presets
	listRes := captureRunJSON(t, "retarget", "-list-presets")
	presets := listRes["presets"].([]any)
	if len(presets) != 8 {
		t.Fatalf("retarget -list-presets count = %d, want 8", len(presets))
	}

	// 5b. retarget -preset wave_hello
	rtOut := filepath.Join(tmp, "retarget-rig.json")
	rtRes := captureRunJSON(t, "retarget", "-project", projDir, "-preset", "wave_hello", "-out-rig", rtOut, "-apply")
	if rtRes["status"] != "ok" || rtRes["clip_name"] != "wave_hello" {
		t.Fatalf("retarget failed: %+v", rtRes)
	}
	mapped := rtRes["mapped_roles"].([]any)
	if len(mapped) == 0 {
		t.Fatalf("retarget expected non-empty mapped_roles: %+v", rtRes)
	}

	// 6. collision-check (-clamp)
	ccOut := filepath.Join(tmp, "collision-rig.json")
	ccRes := captureRunJSON(t, "collision-check", "-project", projDir, "-clamp", "-radius", "4", "-swing-deg", "50", "-out-rig", ccOut, "-apply")
	if ccRes["status"] != "ok" || ccRes["clamp"] != true {
		t.Fatalf("collision-check failed: %+v", ccRes)
	}
	ccRep := ccRes["report"].(map[string]any)
	if ccRep["collider_count"].(float64) < 1 || ccRep["clipped_count"].(float64) < 1 || ccRep["clamped_count"].(float64) < 1 {
		t.Fatalf("collision-check expected clipped+clamped pendulum, got report: %+v", ccRep)
	}
}
