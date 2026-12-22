package tieraudit

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
)

func TestCategoryWeightsSumToOne(t *testing.T) {
	rep, err := EvaluateModel(ModelSnapshot{Title: "weights-check"})
	if err != nil {
		t.Fatalf("EvaluateModel: %v", err)
	}
	if len(rep.Categories) != 8 {
		t.Fatalf("expected 8 categories, got %d", len(rep.Categories))
	}
	sum := 0.0
	for _, c := range rep.Categories {
		sum += c.Weight
	}
	if math.Abs(sum-1.0) > 1e-6 {
		t.Fatalf("weights sum to %.6f, want 1.0", sum)
	}
}

func TestMinimalBGradeModel(t *testing.T) {
	snap := ModelSnapshot{
		Title: "Minimal-B",
		Parts: []PartSummary{
			{Name: "face_base", ParentName: "Root", Depth: 1, VertexCount: 16, TriangleCount: 24},
			{Name: "eye_l", ParentName: "Root", Depth: 1, VertexCount: 12, TriangleCount: 18},
			{Name: "eye_r", ParentName: "Root", Depth: 1, VertexCount: 12, TriangleCount: 18},
			{Name: "mouth_line", ParentName: "Root", Depth: 1, VertexCount: 8, TriangleCount: 10},
			{Name: "hair_front", ParentName: "Root", Depth: 1, VertexCount: 20, TriangleCount: 30},
			{Name: "hair_back", ParentName: "Root", Depth: 1, VertexCount: 20, TriangleCount: 30},
			{Name: "body_torso", ParentName: "Root", Depth: 1, VertexCount: 24, TriangleCount: 36},
		},
		ParamNames:         []string{"Head::Yaw", "Head::Pitch", "Eye::Blink::L", "Eye::Blink::R"},
		PhysicsCount:       1,
		RootDirectChildren: 7,
		EstimatedVRAMMB:    48,
	}

	rep, err := EvaluateModel(snap)
	if err != nil {
		t.Fatalf("EvaluateModel: %v", err)
	}
	if rep.Grade != GradeB {
		t.Fatalf("expected GradeB, got %s (score=%.1f)", rep.Grade, rep.OverallScore)
	}
	if len(rep.ActionableTodo) == 0 {
		t.Fatalf("expected actionable todos for B-grade model")
	}
}

func TestShenHongxueLikeProfile(t *testing.T) {
	parts := make([]PartSummary, 0, 95)
	// 12 face volume slices
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("face_cel_slice_%d", i)
		if i == 0 {
			name = "face_base"
		} else if i == 1 {
			name = "cheek_blush"
		} else if i == 2 {
			name = "nose_shade"
		} else if i == 3 {
			name = "neck_shadow"
		}
		parts = append(parts, PartSummary{Name: name, ParentName: "Root", Depth: 1, VertexCount: 40, TriangleCount: 60})
	}
	// 2-layer simplified mouth
	parts = append(parts,
		PartSummary{Name: "mouth_upper", ParentName: "Root", Depth: 1, VertexCount: 20, TriangleCount: 28},
		PartSummary{Name: "mouth_lower", ParentName: "Root", Depth: 1, VertexCount: 20, TriangleCount: 28},
	)
	// Rich hair layers (35)
	for i := 0; i < 35; i++ {
		name := fmt.Sprintf("hair_strand_%d", i)
		if i < 10 {
			name = fmt.Sprintf("hair_bang_%d", i)
		} else if i == 10 {
			name = "hair_angel_ring"
		} else if i == 11 {
			name = "forehead_shadow"
		}
		parts = append(parts, PartSummary{Name: name, ParentName: "Root", Depth: 1, VertexCount: 60, TriangleCount: 90})
	}
	// Decent eyes (18)
	for _, n := range []string{
		"eye_sclera_l", "eye_sclera_r", "eye_iris_l_1", "eye_iris_l_2", "eye_iris_r_1", "eye_iris_r_2",
		"eye_pupil_l", "eye_pupil_r", "eye_hl_l_1", "eye_hl_l_2", "eye_hl_r_1", "eye_hl_r_2",
		"eye_lash_l_1", "eye_lash_l_2", "eye_lash_r_1", "eye_lash_r_2", "lower_lash_l", "double_lid_l",
	} {
		parts = append(parts, PartSummary{Name: n, ParentName: "Root", Depth: 1, VertexCount: 25, TriangleCount: 36})
	}
	// Body & cloth + a few redundant Summer_rear- layers (28)
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("body_cloth_%d", i)
		switch i {
		case 0:
			name = "thigh_l"
		case 1:
			name = "thigh_r"
		case 2:
			name = "calf_l"
		case 3:
			name = "calf_r"
		case 4:
			name = "collar_front"
		case 5, 6, 7, 8:
			name = fmt.Sprintf("skirt_pleat_%d", i)
		}
		parts = append(parts, PartSummary{Name: name, ParentName: "Root", Depth: 1, VertexCount: 50, TriangleCount: 80})
	}
	for i := 0; i < 4; i++ {
		parts = append(parts, PartSummary{Name: fmt.Sprintf("Summer_rear-part_%d", i), ParentName: "Root", Depth: 1, VertexCount: 30, TriangleCount: 40})
	}

	snap := ModelSnapshot{
		Title: "Shen-Hongxue-Like",
		Parts: parts,
		ParamNames: []string{
			"Eye::Blink::L", "Eye::Blink::R", "EyeLookInLeft", "EyeLookOutLeft", "EyeLookUpLeft", "EyeLookDownLeft",
			"EyeLookInRight", "EyeLookOutRight", "EyeLookUpRight", "EyeLookDownRight",
			"MouthOpen", "MouthForm", "MouthSmileLeft", "MouthSmileRight", "MouthFrownLeft", "MouthFrownRight",
			"Head::Yaw", "Head::Pitch", "BrowInnerUp", "BrowDownLeft", "BrowDownRight", "BrowOuterUpLeft", "BrowOuterUpRight",
			"CheekPuff", "JawOpen", "MouthPucker", "MouthFunnel",
		},
		PhysicsCount:          8,
		RootDirectChildren:    95,
		EstimatedVRAMMB:       320,
		DuplicateTextureCount: 3,
	}

	rep, err := EvaluateModel(snap)
	if err != nil {
		t.Fatalf("EvaluateModel: %v", err)
	}
	if rep.Grade != GradeA && rep.Grade != GradeS {
		t.Fatalf("expected Shen-Hongxue-like profile in A/S range, got %s (score=%.1f)", rep.Grade, rep.OverallScore)
	}
	cats := catMap(rep)
	if cats["hands_props"].Status != "gap" {
		t.Fatalf("expected hands_props gap, got %s (%.1f)", cats["hands_props"].Status, cats["hands_props"].Score)
	}
	if cats["mouth_vbridger"].Status != "gap" {
		t.Fatalf("expected mouth_vbridger gap, got %s (%.1f)", cats["mouth_vbridger"].Status, cats["mouth_vbridger"].Score)
	}
	if cats["hierarchy_dedup"].Status == "pass" {
		t.Fatalf("expected hierarchy_dedup flagged (warn/gap), got %s (%.1f)", cats["hierarchy_dedup"].Status, cats["hierarchy_dedup"].Score)
	}
}

func TestSGradeModel(t *testing.T) {
	parts := buildCommercialParts(160, false)
	params := append(allARKit52Params(), "MouthOpen", "MouthForm", "MouthX", "MouthY", "TongueX", "TongueY")
	params = append(params, "LeftHand", "RightHand", "WristRoll", "ThumbCurl", "IndexCurl", "MiddleCurl")

	snap := ModelSnapshot{
		Title:              "Commercial-S",
		Parts:              parts,
		ParamNames:         params,
		PhysicsCount:       10,
		AnimationCount:     4,
		RootDirectChildren: 18,
		EstimatedVRAMMB:    280,
		HasTurnaroundViews: true,
	}

	rep, err := EvaluateModel(snap)
	if err != nil {
		t.Fatalf("EvaluateModel: %v", err)
	}
	if rep.Grade != GradeS {
		t.Fatalf("expected GradeS, got %s (score=%.1f)", rep.Grade, rep.OverallScore)
	}
}

func TestSPlus300LayerCommercialModel(t *testing.T) {
	parts := buildCommercialParts(320, true)
	params := append(allARKit52Params(),
		"MouthOpen", "MouthForm", "MouthX", "MouthY", "TongueX", "TongueY",
		"MouthShrugUpper", "MouthRollUpper", "MouthPressLeft",
		"LeftHand", "RightHand", "WristRoll", "WristPitch", "WristYaw",
		"ThumbCurl", "IndexCurl", "MiddleCurl", "RingCurl", "PinkyCurl",
		"FingerSpread", "HandGesture", "HandGrip", "HandPinch",
		"Turnaround::Yaw",
	)

	snap := ModelSnapshot{
		Title:                 "Commercial-SPlus-320",
		Parts:                 parts,
		ParamNames:            params,
		PhysicsCount:          18,
		AnimationCount:        12,
		RootDirectChildren:    14,
		EstimatedVRAMMB:       384,
		DuplicateTextureCount: 0,
		HasTurnaroundViews:    true,
		HasSkeleton:           true,
	}

	rep, err := EvaluateModel(snap)
	if err != nil {
		t.Fatalf("EvaluateModel: %v", err)
	}
	if rep.Grade != GradeSPlus {
		t.Fatalf("expected GradeSPlus, got %s (score=%.1f)", rep.Grade, rep.OverallScore)
	}
	if rep.TotalParts < 300 {
		t.Fatalf("expected 300+ parts, got %d", rep.TotalParts)
	}
	if rep.ARKit52Coverage < 0.99 {
		t.Fatalf("expected ~100%% ARKit52 coverage, got %.3f", rep.ARKit52Coverage)
	}
	if rep.VBridgerCoverage < 0.95 {
		t.Fatalf("expected high VBridger coverage, got %.3f", rep.VBridgerCoverage)
	}
	if rep.HandTrackingCoverage < 0.95 {
		t.Fatalf("expected high HandTracking coverage, got %.3f", rep.HandTrackingCoverage)
	}
}

func TestSnapshotFromINPBytes(t *testing.T) {
	pngA := makeSolidPNG(t, 16, 16, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	pngB := makeSolidPNG(t, 32, 32, color.RGBA{R: 0, G: 128, B: 255, A: 255})
	// Duplicate pngA intentionally to test SHA256 deduplication detection.
	puppet := map[string]any{
		"meta": map[string]any{"name": "Synthetic-INP"},
		"param": []map[string]any{
			{"name": "Turnaround::Yaw"},
			{"name": "MouthOpen"},
		},
		"physics": []map[string]any{{"name": "hair_phys_1"}, {"name": "hair_phys_2"}},
		"animations": map[string]any{
			"idle": map[string]any{},
		},
		"nodes": map[string]any{
			"uuid": 1,
			"name": "Session Stage",
			"type": "Node",
			"children": []map[string]any{
				{
					"uuid": 2,
					"name": "Root",
					"type": "Node",
					"children": []map[string]any{
						{
							"uuid":       3,
							"name":       "face_base",
							"type":       "Part",
							"zsort":      1.5,
							"blend_mode": "Normal",
							"textures":   []int{0},
							"masks":      []map[string]any{},
							"mesh": map[string]any{
								"verts":   []float64{0, 0, 1, 0, 1, 1, 0, 1},
								"indices": []int{0, 1, 2, 0, 2, 3},
							},
						},
						{
							"uuid": 4,
							"name": "SideRightRig",
							"type": "Node",
							"children": []map[string]any{
								{
									"uuid":     5,
									"name":     "hair_side_1",
									"type":     "Part",
									"textures": []int{1},
									"mesh": map[string]any{
										"verts":   []float64{0, 0, 2, 0, 1, 2},
										"indices": []int{0, 1, 2},
									},
								},
							},
						},
						{
							"uuid": 6,
							"name": "spine_bone",
							"type": "Bone",
						},
					},
				},
			},
		},
	}

	jsonBytes, err := json.Marshal(puppet)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	var buf bytes.Buffer
	buf.WriteString(inpMagic)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(jsonBytes)))
	buf.Write(jsonBytes)

	// TEX_SECT with 3 textures (pngA, pngB, pngA-dup)
	buf.WriteString(texMagic)
	_ = binary.Write(&buf, binary.BigEndian, uint32(3))
	for _, blob := range [][]byte{pngA, pngB, pngA} {
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(blob)))
		buf.WriteByte(0) // PNG
		buf.Write(blob)
	}

	// EXT_SECT with skeleton extension
	buf.WriteString(extMagic)
	_ = binary.Write(&buf, binary.BigEndian, uint32(1))
	extName := "dezirobroso.skeleton"
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(extName)))
	buf.WriteString(extName)
	extPayload := []byte("{}")
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(extPayload)))
	buf.Write(extPayload)

	snap, err := SnapshotFromINPBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("SnapshotFromINPBytes: %v", err)
	}
	if snap.Title != "Synthetic-INP" {
		t.Fatalf("Title = %q, want Synthetic-INP", snap.Title)
	}
	if snap.RootDirectChildren != 3 {
		t.Fatalf("RootDirectChildren = %d, want 3 (Session Stage -> Root)", snap.RootDirectChildren)
	}
	if snap.DuplicateTextureCount != 1 {
		t.Fatalf("DuplicateTextureCount = %d, want 1", snap.DuplicateTextureCount)
	}
	if snap.TotalTextureBytes != len(pngA)*2+len(pngB) {
		t.Fatalf("TotalTextureBytes = %d, want %d", snap.TotalTextureBytes, len(pngA)*2+len(pngB))
	}
	if snap.EstimatedVRAMMB <= 0 {
		t.Fatalf("expected positive EstimatedVRAMMB, got %f", snap.EstimatedVRAMMB)
	}
	if !snap.HasTurnaroundViews {
		t.Fatalf("expected HasTurnaroundViews=true")
	}
	if !snap.HasSkeleton {
		t.Fatalf("expected HasSkeleton=true")
	}
	if snap.PhysicsCount != 2 || snap.AnimationCount != 1 {
		t.Fatalf("Physics=%d Anim=%d, want 2/1", snap.PhysicsCount, snap.AnimationCount)
	}
	if len(snap.Parts) != 2 {
		t.Fatalf("Parts len = %d, want 2", len(snap.Parts))
	}
	if snap.Parts[0].ParentName != "Root" || snap.Parts[0].Depth != 2 || snap.Parts[0].VertexCount != 4 || snap.Parts[0].TriangleCount != 2 {
		t.Fatalf("unexpected part[0]: %+v", snap.Parts[0])
	}
	if snap.Parts[0].TextureSHA256 == "" {
		t.Fatalf("expected populated TextureSHA256 on part[0]")
	}
	if snap.Parts[1].ParentName != "SideRightRig" || snap.Parts[1].Depth != 3 || snap.Parts[1].TriangleCount != 1 {
		t.Fatalf("unexpected part[1]: %+v", snap.Parts[1])
	}
}

func TestSnapshotFromINPBytesRejectsInvalidSignature(t *testing.T) {
	if _, err := SnapshotFromINPBytes([]byte("NOT_INP_DATA")); err == nil {
		t.Fatal("expected error for invalid INP header")
	}
}

func TestRenderMarkdownReport(t *testing.T) {
	rep, err := EvaluateModel(ModelSnapshot{
		Title:              "测试模型",
		Parts:              []PartSummary{{Name: "face_base", ParentName: "Root", Depth: 1, VertexCount: 10, TriangleCount: 12}},
		ParamNames:         []string{"EyeBlinkLeft", "MouthOpen"},
		RootDirectChildren: 1,
	})
	if err != nil {
		t.Fatalf("EvaluateModel: %v", err)
	}
	md := RenderMarkdownReport(rep)
	for _, want := range []string{
		"# 测试模型 分级体检报告",
		"## 总览",
		"## 八维评分卡",
		"## 优先升级清单",
		"hands_props",
		"mouth_vbridger",
		"eyes_jelly",
		"hair_layers",
		"face_volume",
		"body_limbs_cloth",
		"hierarchy_dedup",
		"tracking_budget",
		"- [ ]",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown report missing %q:\n%s", want, md)
		}
	}
}

// --- helpers ---

func catMap(rep *TierReport) map[string]CategoryScore {
	m := make(map[string]CategoryScore, len(rep.Categories))
	for _, c := range rep.Categories {
		m[c.ID] = c
	}
	return m
}

func makeSolidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func allARKit52Params() []string {
	return []string{
		"eyeBlinkLeft", "eyeLookDownLeft", "eyeLookInLeft", "eyeLookOutLeft", "eyeLookUpLeft", "eyeSquintLeft", "eyeWideLeft",
		"eyeBlinkRight", "eyeLookDownRight", "eyeLookInRight", "eyeLookOutRight", "eyeLookUpRight", "eyeSquintRight", "eyeWideRight",
		"jawForward", "jawLeft", "jawRight", "jawOpen",
		"mouthClose", "mouthFunnel", "mouthPucker", "mouthLeft", "mouthRight",
		"mouthSmileLeft", "mouthSmileRight", "mouthFrownLeft", "mouthFrownRight",
		"mouthDimpleLeft", "mouthDimpleRight", "mouthStretchLeft", "mouthStretchRight",
		"mouthRollLower", "mouthRollUpper", "mouthShrugLower", "mouthShrugUpper",
		"mouthPressLeft", "mouthPressRight", "mouthLowerDownLeft", "mouthLowerDownRight",
		"mouthUpperUpLeft", "mouthUpperUpRight",
		"browDownLeft", "browDownRight", "browInnerUp", "browOuterUpLeft", "browOuterUpRight",
		"cheekPuff", "cheekSquintLeft", "cheekSquintRight",
		"noseSneerLeft", "noseSneerRight", "tongueOut",
	}
}

func buildCommercialParts(targetTotal int, includeHandsAndFullMouth bool) []PartSummary {
	var parts []PartSummary
	add := func(name, parent string, depth int) {
		parts = append(parts, PartSummary{
			Name:          name,
			ParentName:    parent,
			Depth:         depth,
			VertexCount:   40,
			TriangleCount: 60,
		})
	}

	// Face volume (14)
	add("face_base", "HeadGroup", 2)
	add("cheek_blush_l", "HeadGroup", 2)
	add("cheek_blush_r", "HeadGroup", 2)
	add("nose_shade", "HeadGroup", 2)
	add("neck_shadow", "HeadGroup", 2)
	for i := 0; i < 9; i++ {
		add(fmt.Sprintf("face_cel_slice_%d", i), "HeadGroup", 2)
	}

	// Eyes jelly (30)
	add("eye_sclera_l", "EyeGroup", 2)
	add("eye_sclera_r", "EyeGroup", 2)
	add("eye_pupil_l", "EyeGroup", 2)
	add("eye_pupil_r", "EyeGroup", 2)
	for i := 0; i < 4; i++ {
		add(fmt.Sprintf("eye_iris_%d", i), "EyeGroup", 2)
		add(fmt.Sprintf("eye_highlight_%d", i), "EyeGroup", 2)
	}
	for i := 0; i < 6; i++ {
		add(fmt.Sprintf("eye_lash_seg_%d", i), "EyeGroup", 2)
	}
	add("lower_lash_l", "EyeGroup", 2)
	add("lower_lash_r", "EyeGroup", 2)
	add("double_lid_l", "EyeGroup", 2)
	add("double_lid_r", "EyeGroup", 2)
	add("aegyo_sal_l", "EyeGroup", 2)
	add("aegyo_sal_r", "EyeGroup", 2)
	add("eye_fx_sparkle", "EyeGroup", 2)
	add("eye_fx_tear", "EyeGroup", 2)

	// Mouth (full for S+, basic for S)
	if includeHandsAndFullMouth {
		add("mouth_cavity", "MouthGroup", 2)
		add("upper_teeth", "MouthGroup", 2)
		add("lower_teeth", "MouthGroup", 2)
		add("tongue_main", "MouthGroup", 2)
		add("upper_lip", "MouthGroup", 2)
		add("lower_lip", "MouthGroup", 2)
		add("cheek_puff_l", "MouthGroup", 2)
		add("cheek_puff_r", "MouthGroup", 2)
	} else {
		add("mouth_cavity", "MouthGroup", 2)
		add("upper_teeth", "MouthGroup", 2)
		add("upper_lip", "MouthGroup", 2)
		add("lower_lip", "MouthGroup", 2)
	}

	// Hands & props (full for S+, none for S)
	if includeHandsAndFullMouth {
		add("palm_l", "forearm_l", 3)
		add("palm_r", "forearm_r", 3)
		add("HandSocket_R", "forearm_r", 3)
		add("prop_mic", "HandSocket_R", 4)
		for _, f := range []string{"thumb", "index", "middle", "ring", "pinky"} {
			add(f+"_l_seg1", "palm_l", 4)
			add(f+"_r_seg1", "palm_r", 4)
		}
	}

	// Body limbs & cloth (52)
	add("thigh_l", "LegGroup", 2)
	add("thigh_r", "LegGroup", 2)
	add("calf_l", "LegGroup", 3)
	add("calf_r", "LegGroup", 3)
	add("knee_l", "LegGroup", 3)
	add("knee_r", "LegGroup", 3)
	add("collar_main", "ClothGroup", 2)
	add("skirt_lining", "ClothGroup", 2)
	for i := 0; i < 10; i++ {
		add(fmt.Sprintf("skirt_pleat_%d", i), "ClothGroup", 2)
	}
	for i := 0; i < 4; i++ {
		add(fmt.Sprintf("shoe_outsole_%d", i), "LegGroup", 3)
	}
	for i := 0; i < 30; i++ {
		add(fmt.Sprintf("body_sleeve_%d", i), "ClothGroup", 2)
	}

	// Hair layers fill the rest (with bangs, angel rings, forehead shadow)
	add("forehead_shadow", "HairGroup", 2)
	for i := 0; i < 3; i++ {
		add(fmt.Sprintf("hair_angel_ring_%d", i), "HairGroup", 2)
	}
	for i := 0; i < 14; i++ {
		add(fmt.Sprintf("hair_bang_%d", i), "HairGroup", 2)
	}
	idx := 0
	for len(parts) < targetTotal {
		add(fmt.Sprintf("hair_strand_%d", idx), "HairGroup", 2)
		idx++
	}
	return parts
}
