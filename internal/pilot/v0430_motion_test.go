package pilot

import (
	"bytes"
	"dezirobroso/internal/castshadow"
	"dezirobroso/internal/headturn"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/motionfx"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/retarget"
	"dezirobroso/internal/skeleton"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	v0430TorsoID    = "11111111-1111-4111-8111-111111111101"
	v0430NeckID     = "11111111-1111-4111-8111-111111111102"
	v0430EarLID     = "11111111-1111-4111-8111-111111111103"
	v0430EarRID     = "11111111-1111-4111-8111-111111111104"
	v0430FaceID     = "11111111-1111-4111-8111-111111111105"
	v0430NoseID     = "11111111-1111-4111-8111-111111111106"
	v0430HairSideID = "11111111-1111-4111-8111-111111111107"
	v0430BangsID    = "11111111-1111-4111-8111-111111111108"

	v0430GroupTorsoID = "22222222-2222-4222-8222-222222222201"
	v0430GroupHeadID  = "22222222-2222-4222-8222-222222222202"
	v0430GroupBangsID = "22222222-2222-4222-8222-222222222203"
)

func buildV0430TestBustRevision(t *testing.T) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev, err := rev.RebuildDrawing(map[string]Shape{
		"torso":     {Path: "M 64 170 L 192 170 L 192 250 L 64 250 Z"},
		"neck":      {Path: "M 110 142 L 146 142 L 146 178 L 110 178 Z"},
		"ear_l":     {Path: "M 68 88 L 88 88 L 88 122 L 68 122 Z"},
		"ear_r":     {Path: "M 168 88 L 188 88 L 188 122 L 168 122 Z"},
		"face":      {Path: "M 84 62 L 172 62 L 172 150 L 84 150 Z"},
		"nose":      {Path: "M 124 102 L 132 102 L 132 114 L 124 114 Z"},
		"hair_side": {Path: "M 66 74 L 84 74 L 84 166 L 66 166 Z"},
		"bangs":     {Path: "M 82 54 L 174 54 L 174 96 L 82 96 Z"},
	}, []Layer{
		{ID: "l-torso", Name: "torso", Marks: []Mark{fill("m-torso", "torso", "#5a6b8c")}},
		{ID: "l-neck", Name: "neck", Marks: []Mark{fill("m-neck", "neck", "#f2d2c4")}},
		{ID: "l-ear-l", Name: "ear_L", Marks: []Mark{fill("m-ear-l", "ear_l", "#f0cbba")}},
		{ID: "l-ear-r", Name: "ear_R", Marks: []Mark{fill("m-ear-r", "ear_r", "#f0cbba")}},
		{ID: "l-face", Name: "face", Marks: []Mark{fill("m-face", "face", "#f7dcd0")}},
		{ID: "l-nose", Name: "nose", Marks: []Mark{fill("m-nose", "nose", "#e8bfa8")}},
		{ID: "l-hair-side", Name: "hair_side_L", Marks: []Mark{fill("m-hair-side", "hair_side", "#3a2e54")}},
		{ID: "l-bangs", Name: "hair_front", Marks: []Mark{fill("m-bangs", "bangs", "#3a2e54")}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: v0430TorsoID, Name: "torso", ExportEnabled: true, Marks: []string{"m-torso"}},
		{ID: v0430NeckID, Name: "neck", ExportEnabled: true, Marks: []string{"m-neck"}},
		{ID: v0430EarLID, Name: "ear_L", ExportEnabled: true, Marks: []string{"m-ear-l"}},
		{ID: v0430EarRID, Name: "ear_R", ExportEnabled: true, Marks: []string{"m-ear-r"}},
		{ID: v0430FaceID, Name: "face", ExportEnabled: true, Marks: []string{"m-face"}},
		{ID: v0430NoseID, Name: "nose", ExportEnabled: true, Marks: []string{"m-nose"}},
		{ID: v0430HairSideID, Name: "hair_side_L", ExportEnabled: true, Marks: []string{"m-hair-side"}},
		{ID: v0430BangsID, Name: "hair_front", ExportEnabled: true, Marks: []string{"m-bangs"}},
	}
	return rev
}

func verifyINPStockOK(t *testing.T, inpBytes []byte) map[string]any {
	t.Helper()
	report, err := inoverify.VerifyINPBytes(inpBytes)
	if err != nil {
		t.Fatalf("inoverify.VerifyINPBytes returned error: %v", err)
	}
	ok, _ := report["ok"].(bool)
	if !ok {
		t.Fatalf("inoverify failed: errors=%v round_trip=%v", report["errors"], report["round_trip_failures"])
	}
	if prof, _ := report["runtime_profile"].(string); prof != "stock-inochi-0.8" {
		t.Fatalf("expected stock-inochi-0.8 runtime profile, got %q (features=%v)", prof, report["nijilive_features"])
	}
	return report
}

func TestV0430_1_ApplyMotionFXToRigAndINP(t *testing.T) {
	rev := buildV0430TestBustRevision(t)

	rig := &InochiRig{
		Groups: []InochiGroup{
			{ID: v0430GroupTorsoID, Name: "Torso", Pivot: []float32{128, 210}, Parts: []string{v0430TorsoID, v0430NeckID}},
			{ID: v0430GroupHeadID, Parent: v0430GroupTorsoID, Name: "Head", Pivot: []float32{128, 120}, Parts: []string{v0430FaceID, v0430NoseID, v0430EarLID, v0430EarRID, v0430HairSideID}},
			{ID: v0430GroupBangsID, Parent: v0430GroupHeadID, Name: "Bangs", Pivot: []float32{128, 70}, Parts: []string{v0430BangsID}},
		},
		Parameters: []InochiParameter{
			{
				ID: "p-torso-tilt", Name: "Torso::Tilt", Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430GroupTorsoID, Property: "rotate_z", Values: []float32{-0.2, 0, 0.2}}},
			},
			{
				ID: "p-head-tilt", Name: "Head::Tilt", Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430GroupHeadID, Property: "rotate_z", Values: []float32{-0.3, 0, 0.3}}},
			},
			{
				ID: "p-bangs-sway", Name: "Bangs::Sway", Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430GroupBangsID, Property: "rotate_z", Values: []float32{-0.35, 0, 0.35}}},
			},
		},
		Animations: []InochiAnimation{
			{
				Name:     "NodAnticipated",
				Timestep: 1.0 / 60.0,
				Length:   60,
				Lanes: []InochiAnimationLane{
					{
						Param: "p-torso-tilt",
						Frames: []InochiAnimationFrame{
							{Frame: 0, Value: 0},
							{Frame: 2, Value: 0.7},
							{Frame: 60, Value: 0.7},
						},
					},
				},
			},
		},
	}

	outRig, report, err := ApplyMotionFXToRig(rig, MotionFXRigOptions{
		Preset:          "anticipated",
		OverlapDelaySec: 0.06,
		OverlapGain:     1.12,
		FPS:             60,
	})
	if err != nil {
		t.Fatalf("ApplyMotionFXToRig: %v", err)
	}
	if report.LanesFiltered != 1 || report.OverlapChains < 1 || report.OverlapLanesAdded < 2 {
		t.Fatalf("unexpected MotionFXReport: %+v", report)
	}
	if report.Dynamics != motionfx.PresetAnticipated {
		t.Fatalf("expected PresetAnticipated, got %+v", report.Dynamics)
	}

	// Verify anticipated negative dip exists on the filtered root lane.
	rootLane := outRig.Animations[0].Lanes[0]
	minVal := float32(0)
	for _, fr := range rootLane.Frames {
		if fr.Value < minVal {
			minVal = fr.Value
		}
		if fr.Value < -1 || fr.Value > 1 {
			t.Fatalf("filtered frame value %v out of param range [-1, 1]", fr.Value)
		}
	}
	if minVal >= -0.01 {
		t.Fatalf("expected negative anticipation dip on root lane, got min=%v", minVal)
	}

	// Verify strict JSON round-trip via ReadInochiRig and INP verification.
	raw, err := json.Marshal(outRig)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	parsed, err := ReadInochiRig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadInochiRig: %v", err)
	}
	var inp bytes.Buffer
	inpReport, err := WriteInochi(t.Context(), &inp, rev, parsed)
	if err != nil {
		t.Fatalf("WriteInochi: %v", err)
	}
	if inpReport.Animations != 1 {
		t.Fatalf("expected 1 animation in INP report, got %d", inpReport.Animations)
	}
	verifyINPStockOK(t, inp.Bytes())
}

func TestV0430_2_SynthesizeHeadTurnRigAndINP(t *testing.T) {
	rev := buildV0430TestBustRevision(t)

	// Start with an unrelated existing parameter to prove SynthesizeHeadTurnRig merges cleanly.
	baseRig := &InochiRig{
		Parameters: []InochiParameter{
			{
				ID: "p-breath", Name: "Body::Breath", Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430TorsoID, Property: "translate_y", Values: []float32{2, 0, -2}}},
			},
		},
	}

	outRig, turnRes, err := SynthesizeHeadTurnRig(t.Context(), &rev, baseRig, HeadTurnRigOptions{
		MaxYawDeg:   35,
		MaxPitchDeg: 25,
		MaxRollDeg:  15,
		GridCols:    3,
		GridRows:    3,
		IncludeRoll: true,
		ReferencePoses: []headturn.ReferencePose{
			{Yaw: 1, Pitch: 0, Weight: 0.25},
		},
	})
	if err != nil {
		t.Fatalf("SynthesizeHeadTurnRig: %v", err)
	}
	if len(turnRes.DeformGrids) < 6 {
		t.Fatalf("expected deform grids for bust parts, got %d", len(turnRes.DeformGrids))
	}
	if len(turnRes.ZSortTracks) == 0 {
		t.Fatalf("expected zSort occlusion flip tracks for lateral parts (ear_L/ear_R)")
	}
	// Verify ear foreshortening passes audit.
	if rep, ok := turnRes.Foreshorten[v0430EarLID]; !ok || !rep.PassesAudit {
		t.Fatalf("expected ear_L foreshorten audit pass, got ok=%v rep=%+v", ok, rep)
	}

	// Ensure Body::Breath survived untouched alongside Head::YawPitch, Head::Yaw, and Head::Roll.
	paramNames := make(map[string]InochiParameter)
	for _, p := range outRig.Parameters {
		paramNames[p.Name] = p
	}
	if _, ok := paramNames["Body::Breath"]; !ok {
		t.Fatalf("unrelated parameter Body::Breath was clobbered")
	}
	yp, ok := paramNames["Head::YawPitch"]
	if !ok || len(yp.Keys) != 3 || len(yp.KeysY) != 3 || len(yp.Deformations) == 0 {
		t.Fatalf("missing or invalid 2D Head::YawPitch param: %+v", yp)
	}
	if _, ok := paramNames["Head::Yaw"]; !ok {
		t.Fatalf("expected 1D Head::Yaw zSort parameter")
	}
	if _, ok := paramNames["Head::Roll"]; !ok {
		t.Fatalf("expected 1D Head::Roll parameter when IncludeRoll=true")
	}

	// Strict JSON round-trip + INP compile + inoverify.
	raw, err := json.Marshal(outRig)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	parsed, err := ReadInochiRig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadInochiRig: %v", err)
	}
	var inp bytes.Buffer
	if _, err := WriteInochi(t.Context(), &inp, rev, parsed); err != nil {
		t.Fatalf("WriteInochi: %v", err)
	}
	verifyINPStockOK(t, inp.Bytes())
}

func TestV0430_3_CastShadowsPreviewAndCompileIntoINP(t *testing.T) {
	rev := buildV0430TestBustRevision(t)

	rig := InochiRig{
		AutoCastShadows: true,
		CastShadows: []InochiCastShadowRule{
			{
				Name:        "custom_bangs_shadow",
				CasterID:    v0430BangsID,
				ReceiverID:  v0430FaceID,
				ShadowColor: "#C88A94",
				OffsetX:     3,
				OffsetY:     8,
			},
		},
		Meshes: map[string]InochiGrid{
			v0430BangsID: {Columns: 3, Rows: 3},
		},
		Parameters: []InochiParameter{
			{
				ID: "p-bangs-x", Name: "Bangs::X", Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430BangsID, Property: "translate_x", Values: []float32{-5, 0, 5}}},
			},
		},
	}

	// 1. Verify strict JSON round-trip via ReadInochiRig (DisallowUnknownFields).
	raw, err := json.Marshal(rig)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	parsed, err := ReadInochiRig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadInochiRig: %v", err)
	}
	if !parsed.AutoCastShadows || len(parsed.CastShadows) != 1 {
		t.Fatalf("cast shadow fields did not round-trip: %+v", parsed)
	}

	// 2. Verify PreviewCastShadows renders non-empty preview and discovers anime cast rules.
	preview, applied, err := PreviewCastShadows(t.Context(), &rev, &parsed, nil, [2]float64{0.5, 0.25})
	if err != nil {
		t.Fatalf("PreviewCastShadows: %v", err)
	}
	if preview == nil || preview.Bounds().Dx() != rev.Width || preview.Bounds().Dy() != rev.Height {
		t.Fatalf("unexpected preview image bounds: %v", preview)
	}
	if len(applied) < 2 {
		t.Fatalf("expected explicit + auto anime cast rules, got %d: %+v", len(applied), applied)
	}

	// 3. Compile INP with cast shadows and verify stock Inochi2D v0.8.7 compliance.
	var inp bytes.Buffer
	inpReport, err := WriteInochi(t.Context(), &inp, rev, parsed)
	if err != nil {
		t.Fatalf("WriteInochi with cast shadows: %v", err)
	}
	// Light::X and Light::Y should be auto-added alongside Bangs::X.
	if inpReport.Parameters < 3 {
		t.Fatalf("expected Light::X and Light::Y parameters added, got total %d", inpReport.Parameters)
	}

	vReport := verifyINPStockOK(t, inp.Bytes())
	// Extra shadow parts + textures should be embedded.
	partCount, _ := vReport["part_count"].(int)
	if partCount <= len(rev.MotionParts) {
		t.Fatalf("expected synthesized cast shadow Part nodes in INP, part_count=%d base=%d", partCount, len(rev.MotionParts))
	}

	// Confirm explicit rule name and Multiply blend mode exist in payload.
	doc, err := inoverify.ParseINP(inp.Bytes())
	if err != nil {
		t.Fatalf("ParseINP: %v", err)
	}
	foundShadow := false
	for _, entry := range doc.Walk() {
		if entry.Node["name"] == "custom_bangs_shadow" {
			foundShadow = true
			if entry.Node["blend_mode"] != castshadow.DefaultBlendMode {
				t.Fatalf("expected Multiply blend_mode on shadow, got %v", entry.Node["blend_mode"])
			}
			masks, _ := entry.Node["masks"].([]any)
			if len(masks) != 1 {
				t.Fatalf("expected 1 Mask entry on cast shadow, got %v", entry.Node["masks"])
			}
		}
	}
	if !foundShadow {
		t.Fatalf("custom_bangs_shadow node not found in compiled INP")
	}
}

func TestV0430_4_ChoreographWAVIntoRigAndINP(t *testing.T) {
	rev := buildV0430TestBustRevision(t)

	// Synthesize a 1.5s voiced speech-like WAV in a temp directory.
	const sampleRate = 16000
	n := int(1.5 * sampleRate)
	pcm := make([]float32, n)
	for i := 0; i < n; i++ {
		sec := float64(i) / sampleRate
		if sec >= 0.1 && sec <= 0.6 || sec >= 0.9 && sec <= 1.35 {
			f0 := 180.0 + 60.0*sec
			pcm[i] = float32(0.45 * math.Sin(2*math.Pi*f0*sec))
		}
	}
	wavPath := filepath.Join(t.TempDir(), "speech.wav")
	var wavBuf bytes.Buffer
	if err := prosody.WriteWAV16(&wavBuf, pcm, sampleRate); err != nil {
		t.Fatalf("WriteWAV16: %v", err)
	}
	if err := os.WriteFile(wavPath, wavBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rig := &InochiRig{
		Parameters: []InochiParameter{
			{
				ID: "p-mouth", Name: prosody.ChanMouthOpen, Keys: []float32{0, 1},
				Channels: []InochiChannel{{PartID: v0430FaceID, Property: "scale_y", Values: []float32{1.0, 1.05}}},
			},
			{
				ID: "p-head-pitch", Name: prosody.ChanHeadPitch, Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430FaceID, Property: "translate_y", Values: []float32{-4, 0, 4}}},
			},
			{
				ID: "p-breath", Name: prosody.ChanBodyBreath, Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430TorsoID, Property: "translate_y", Values: []float32{2, 0, -2}}},
			},
		},
	}

	outRig, perf, err := ChoreographWAVIntoRig(wavPath, rig, "VoiceTest", prosody.ChoreographOptions{
		Mode: prosody.ModeSpeech,
		FPS:  30,
		Seed: 42,
	})
	if err != nil {
		t.Fatalf("ChoreographWAVIntoRig: %v", err)
	}
	if perf == nil || len(perf.Channels) != len(prosody.AllChannels()) {
		t.Fatalf("unexpected Performance: %+v", perf)
	}
	if len(outRig.Animations) != 1 || outRig.Animations[0].Name != "VoiceTest" || len(outRig.Animations[0].Lanes) != 3 {
		t.Fatalf("expected 1 animation with 3 mapped lanes, got %+v", outRig.Animations)
	}

	var inp bytes.Buffer
	inpReport, err := WriteInochi(t.Context(), &inp, rev, *outRig)
	if err != nil {
		t.Fatalf("WriteInochi: %v", err)
	}
	if inpReport.Animations != 1 {
		t.Fatalf("expected 1 animation in INP, got %d", inpReport.Animations)
	}
	verifyINPStockOK(t, inp.Bytes())
}

func TestV0430_5_RetargetPresetIntoRigAndINP(t *testing.T) {
	rev := buildV0430TestBustRevision(t)

	// Minimal valid humanoid upper-body skeleton skinned to our bust parts.
	skel := &skeleton.Skeleton{
		Name: "BustSkeleton",
		Bones: []skeleton.Bone{
			{Name: "pelvis", X: 128, Y: 220, Length: 40, RotationDeg: -90},
			{Name: "spine", Parent: "pelvis", X: 40, Y: 0, Length: 40},
			{Name: "neck", Parent: "spine", X: 40, Y: 0, Length: 20},
			{Name: "head", Parent: "neck", X: 20, Y: 0, Length: 50},
		},
		Skin: map[string]skeleton.PartSkin{
			v0430TorsoID: {Vertices: []skeleton.VertexInfluence{
				{Weights: []skeleton.BoneWeight{{Bone: "spine", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "spine", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "spine", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "spine", Weight: 1}}},
			}},
			v0430FaceID: {Vertices: []skeleton.VertexInfluence{
				{Weights: []skeleton.BoneWeight{{Bone: "head", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "head", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "head", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "head", Weight: 1}}},
			}},
		},
	}

	// Nil skeleton must fail cleanly.
	if _, _, err := RetargetPresetIntoRig(&rev, &InochiRig{}, "nod_agree", nil, retarget.RetargetOptions{}); err == nil {
		t.Fatalf("expected error when rig.Skeleton is nil")
	}

	rig := &InochiRig{
		Skeleton: skel,
		Parameters: []InochiParameter{
			{
				ID: "p-breath", Name: "Body::Breath", Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430NeckID, Property: "translate_y", Values: []float32{1, 0, -1}}},
			},
		},
	}

	outRig, retRes, err := RetargetPresetIntoRig(&rev, rig, "nod_agree", nil, retarget.RetargetOptions{SampleFPS: 30})
	if err != nil {
		t.Fatalf("RetargetPresetIntoRig: %v", err)
	}
	if retRes.Clip == nil || retRes.Clip.Name != "nod_agree" {
		t.Fatalf("unexpected retarget result clip: %+v", retRes.Clip)
	}
	if len(outRig.Skeleton.Clips) != 1 {
		t.Fatalf("expected 1 clip appended to outRig.Skeleton.Clips, got %d", len(outRig.Skeleton.Clips))
	}
	if len(outRig.Animations) != 1 || outRig.Animations[0].Name != "nod_agree" {
		t.Fatalf("expected baked nod_agree animation on outRig, got %+v", outRig.Animations)
	}

	var inp bytes.Buffer
	inpReport, err := WriteInochi(t.Context(), &inp, rev, *outRig)
	if err != nil {
		t.Fatalf("WriteInochi with retargeted clip: %v", err)
	}
	if inpReport.Animations < 1 {
		t.Fatalf("expected >= 1 animation in compiled INP, got %d", inpReport.Animations)
	}
	verifyINPStockOK(t, inp.Bytes())
}

func TestV0430_6_AuditAndClampCollisions(t *testing.T) {
	rev := buildV0430TestBustRevision(t)

	// Side-hair pendulum anchored near the left temple hanging down beside the
	// face/neck/shoulder so a wide 60° swing collides with the head/neck/shoulder colliders.
	origScale := [2]float64{1.0, 0.5}
	rig := &InochiRig{
		Parameters: []InochiParameter{
			{
				ID: "p-hair-pend", Name: "Hair::SideL", Keys: []float32{-1, 0, 1},
				Channels: []InochiChannel{{PartID: v0430HairSideID, Property: "rotate_z", Values: []float32{-1.05, 0, 1.05}}},
			},
		},
		Pendulums: []InochiPendulum{
			{
				ID:          "pend-hair-l",
				Name:        "Left Hair Lock",
				Parent:      "root",
				Parameter:   "p-hair-pend",
				Anchor:      []float32{60, 110},
				Length:      75,
				Damping:     0.5,
				Gain:        1.0,
				OutputScale: &origScale,
			},
		},
	}

	// 1. Audit without clamping reports clipping and preserves original Gain/OutputScale.
	unauditedRig, reportOnly, err := AuditAndClampCollisions(t.Context(), &rev, rig, CollisionAuditOptions{
		Clamp:            false,
		ParticleRadiusPx: 4.0,
	})
	if err != nil {
		t.Fatalf("AuditAndClampCollisions(Clamp=false): %v", err)
	}
	if reportOnly.ColliderCount == 0 {
		t.Fatalf("expected body colliders synthesized from bust parts")
	}
	if reportOnly.ClippedCount == 0 || len(reportOnly.Audits) != 1 || !reportOnly.Audits[0].Audit.Clipped {
		t.Fatalf("expected pendulum clipping to be detected, got %+v", reportOnly)
	}
	if unauditedRig.Pendulums[0].Gain != 1.0 {
		t.Fatalf("expected original Gain preserved when Clamp=false, got %v", unauditedRig.Pendulums[0].Gain)
	}

	// 2. Audit with Clamp=true clamps Gain and OutputScale proportionally while staying valid for INP.
	clampedRig, clampedReport, err := AuditAndClampCollisions(t.Context(), &rev, rig, CollisionAuditOptions{
		Clamp:            true,
		ParticleRadiusPx: 4.0,
	})
	if err != nil {
		t.Fatalf("AuditAndClampCollisions(Clamp=true): %v", err)
	}
	if clampedReport.ClampedCount != 1 {
		t.Fatalf("expected 1 clamped pendulum, got %+v", clampedReport)
	}
	audit := clampedReport.Audits[0]
	if !audit.Clamped || audit.ScaleFactor <= 0 && audit.Audit.SafeMaxAngleDeg > 0 {
		t.Fatalf("unexpected clamp result: %+v", audit)
	}
	if clampedRig.Pendulums[0].Gain >= 1.0 {
		t.Fatalf("expected clamped Gain < 1.0, got %v", clampedRig.Pendulums[0].Gain)
	}
	if clampedRig.Pendulums[0].OutputScale == nil || clampedRig.Pendulums[0].OutputScale[0] >= 1.0 {
		t.Fatalf("expected clamped OutputScale[0] < 1.0, got %v", clampedRig.Pendulums[0].OutputScale)
	}

	// Verify clamped rig compiles cleanly to stock INP and passes inoverify.
	var inp bytes.Buffer
	if _, err := WriteInochi(t.Context(), &inp, rev, *clampedRig); err != nil {
		t.Fatalf("WriteInochi with clamped pendulum: %v", err)
	}
	verifyINPStockOK(t, inp.Bytes())

	// Verify unknown fields remain strictly rejected by ReadInochiRig.
	badJSON := `{"parameters":[],"unknown_v0430_field":true}`
	if _, err := ReadInochiRig(strings.NewReader(badJSON)); err == nil {
		t.Fatalf("expected ReadInochiRig to reject unknown JSON fields")
	}
}
