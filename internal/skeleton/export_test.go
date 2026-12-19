package skeleton

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeTestExportDoc() ExportDoc {
	s := makeTwoBoneArm()
	s.Skin = map[string]PartSkin{
		"arm_mesh": {
			Vertices: []VertexInfluence{
				{Weights: []BoneWeight{{Bone: "upper", Weight: 1.0}}},
				{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "forearm", Weight: 0.5}}},
				{Weights: []BoneWeight{{Bone: "forearm", Weight: 1.0}}},
				{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "forearm", Weight: 0.5}}},
			},
		},
	}
	s.Clips = []Clip{
		{
			Name:     "wave",
			Duration: 1.0,
			Loop:     true,
			BoneTracks: map[string][]BoneKeyframe{
				"upper": {
					{Time: 0.0, Transform: BoneTransform{RotationDeg: 0}, Interp: InterpLinear},
					{Time: 0.5, Transform: BoneTransform{RotationDeg: 35}, Interp: InterpCubic, Curve: &CubicCurve{0.25, 0.1, 0.25, 1.0}},
					{Time: 1.0, Transform: BoneTransform{RotationDeg: 0}, Interp: InterpLinear},
				},
			},
			IKTracks: map[string][]IKKeyframe{
				"arm_ik": {
					{Time: 0.0, TargetX: 150, TargetY: 50, Mix: Float64(1.0), BendPositive: Bool(true)},
					{Time: 1.0, TargetX: 100, TargetY: 120, Mix: Float64(0.8), BendPositive: Bool(true)},
				},
			},
		},
	}

	armImg := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			armImg.SetRGBA(x, y, color.RGBA{R: 200, G: 120, B: 80, A: 255})
		}
	}
	badgeImg := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			badgeImg.SetRGBA(x, y, color.RGBA{R: 50, G: 180, B: 220, A: 255})
		}
	}

	return ExportDoc{
		Name:          "hero_rig",
		Width:         256,
		Height:        256,
		FPS:           30,
		YDown:         true,
		Skeleton:      s,
		GodotUseIKMod: true,
		Parts: []ExportPart{
			{
				Name:      "badge",
				Bone:      "hand",
				ZOrder:    5,
				Vertices:  [][2]float64{{190, -10}, {210, -10}, {210, 10}, {190, 10}},
				UVs:       [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
				Triangles: [][3]int{{0, 1, 2}, {0, 2, 3}},
				Image:     badgeImg,
			},
			{
				Name:      "arm_mesh",
				Bone:      "upper",
				ZOrder:    1,
				Vertices:  [][2]float64{{0, -12}, {100, -12}, {200, 0}, {100, 12}},
				UVs:       [][2]float64{{0, 0}, {0.5, 0}, {1, 0.5}, {0.5, 1}},
				Triangles: [][3]int{{0, 1, 3}, {1, 2, 3}},
				Image:     armImg,
			},
		},
		DeformTracks: map[string]map[string][]ExportDeformFrame{
			"wave": {
				"arm_mesh": {
					{Time: 0.0, Deltas: [][2]float64{{0, 0}, {0, 0}, {0, 0}, {0, 0}}},
					{Time: 0.5, Deltas: [][2]float64{{0, 0}, {0, -4}, {2, 0}, {0, 4}}},
				},
			},
		},
	}
}

func TestBuildAndExportSpine4x(t *testing.T) {
	doc := makeTestExportDoc()
	raw, err := BuildSpineJSON(doc)
	if err != nil {
		t.Fatalf("BuildSpineJSON: %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid Spine JSON: %v", err)
	}

	// Verify skeleton header.
	skelHdr, ok := parsed["skeleton"].(map[string]any)
	if !ok {
		t.Fatalf("missing skeleton header")
	}
	if spineVer, _ := skelHdr["spine"].(string); !strings.HasPrefix(spineVer, "4.") {
		t.Fatalf("expected Spine 4.x version, got %q", spineVer)
	}
	if hash, _ := skelHdr["hash"].(string); hash == "" {
		t.Fatalf("expected non-empty skeleton hash")
	}

	// Verify bones are present in parent-before-child order, including synthesized IK target bone.
	bones, ok := parsed["bones"].([]any)
	if !ok || len(bones) < 5 {
		t.Fatalf("expected >= 5 bones (4 rig + 1 synth IK target), got %d", len(bones))
	}
	seenBones := map[string]bool{}
	for _, bAny := range bones {
		bm := bAny.(map[string]any)
		name := bm["name"].(string)
		if parent, hasParent := bm["parent"].(string); hasParent && parent != "" {
			if !seenBones[parent] {
				t.Fatalf("bone %q appears before its parent %q", name, parent)
			}
		}
		seenBones[name] = true
	}

	// Verify slots sorted back-to-front by ZOrder (arm_mesh Z=1 before badge Z=5).
	slots := parsed["slots"].([]any)
	if len(slots) != 2 {
		t.Fatalf("expected 2 slots, got %d", len(slots))
	}
	if slots[0].(map[string]any)["name"] != "arm_mesh" || slots[1].(map[string]any)["name"] != "badge" {
		t.Fatalf("slots not sorted by ZOrder: %v", slots)
	}

	// Verify Spine 4.x skins array and weighted mesh encoding.
	skins, ok := parsed["skins"].([]any)
	if !ok || len(skins) != 1 {
		t.Fatalf("expected Spine 4.x skins array of len 1, got %T", parsed["skins"])
	}
	defSkin := skins[0].(map[string]any)
	atts := defSkin["attachments"].(map[string]any)
	armMesh := atts["arm_mesh"].(map[string]any)["arm_mesh"].(map[string]any)
	if armMesh["type"] != "mesh" {
		t.Fatalf("expected mesh attachment, got %v", armMesh["type"])
	}
	uvs := armMesh["uvs"].([]any)
	verts := armMesh["vertices"].([]any)
	tris := armMesh["triangles"].([]any)
	if len(uvs) != 8 || len(tris) != 6 {
		t.Fatalf("unexpected uvs=%d tris=%d", len(uvs), len(tris))
	}
	// Weighted mesh: vertex 0 has 1 weight (1+4=5 floats), vertex 1 has 2 (1+8=9),
	// vertex 2 has 1 (5), vertex 3 has 2 (9) -> total 28 floats > len(uvs)=8.
	if len(verts) != 28 {
		t.Fatalf("weighted mesh vertices len = %d, want 28", len(verts))
	}

	// Verify IK constraint references a real bone in bones list.
	iks := parsed["ik"].([]any)
	if len(iks) != 1 {
		t.Fatalf("expected 1 ik constraint, got %d", len(iks))
	}
	ikTarget := iks[0].(map[string]any)["target"].(string)
	if !seenBones[ikTarget] {
		t.Fatalf("ik target %q not found in exported bones", ikTarget)
	}

	// Verify animations include bone rotate, IK target translate, IK mix, and deform.
	anims := parsed["animations"].(map[string]any)
	wave := anims["wave"].(map[string]any)
	waveBones := wave["bones"].(map[string]any)
	if _, ok := waveBones["upper"]; !ok {
		t.Fatalf("expected upper bone animation timeline")
	}
	if _, ok := waveBones[ikTarget]; !ok {
		t.Fatalf("expected synthesized IK target bone %q translate timeline", ikTarget)
	}
	if _, ok := wave["ik"]; !ok {
		t.Fatalf("expected ik timeline in wave animation")
	}
	deform := wave["deform"].(map[string]any)
	if _, ok := deform["default"].(map[string]any)["arm_mesh"]; !ok {
		t.Fatalf("expected deform timeline for arm_mesh")
	}

	// Export full bundle to disk and verify files + PNG decodability + atlas entries.
	outDir := t.TempDir()
	if err := ExportSpine(doc, outDir); err != nil {
		t.Fatalf("ExportSpine: %v", err)
	}
	for _, rel := range []string{"hero_rig.json", "hero_rig.atlas", "hero_rig.png", "images/arm_mesh.png", "images/badge.png"} {
		p := filepath.Join(outDir, rel)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected exported file %s: %v", rel, err)
		}
	}
	atlasBytes, err := os.ReadFile(filepath.Join(outDir, "hero_rig.atlas"))
	if err != nil {
		t.Fatalf("read atlas: %v", err)
	}
	atlasStr := string(atlasBytes)
	for _, want := range []string{"hero_rig.png", "format: RGBA8888", "arm_mesh", "badge", "bounds:"} {
		if !strings.Contains(atlasStr, want) {
			t.Fatalf("atlas missing %q:\n%s", want, atlasStr)
		}
	}
	f, err := os.Open(filepath.Join(outDir, "hero_rig.png"))
	if err != nil {
		t.Fatalf("open atlas png: %v", err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("decode atlas png: %v", err)
	}
	if cfg.Width < 32 || cfg.Height < 16 {
		t.Fatalf("unexpected atlas dimensions %dx%d", cfg.Width, cfg.Height)
	}
}

func TestBuildAndExportGodotTSCN(t *testing.T) {
	doc := makeTestExportDoc()
	tscn, err := BuildGodotTSCN(doc)
	if err != nil {
		t.Fatalf("BuildGodotTSCN: %v", err)
	}

	// Verify essential Godot 4 TSCN sections and syntax.
	// load_steps = 1 + 2 textures + 1 IK mod + 1 ModStack + 1 Animation + 1 AnimationLibrary = 7.
	requiredSnippets := []string{
		"[gd_scene load_steps=7 format=3]",
		`[ext_resource type="Texture2D" path="res://textures/arm_mesh.png" id="tex_1"]`,
		`[ext_resource type="Texture2D" path="res://textures/badge.png" id="tex_2"]`,
		`[sub_resource type="SkeletonModification2DTwoBoneIK" id="ik_mod_1"]`,
		`[sub_resource type="SkeletonModificationStack2D" id="mod_stack"]`,
		`[sub_resource type="Animation" id="anim_1"]`,
		`[sub_resource type="AnimationLibrary" id="anim_lib"]`,
		`[node name="hero_rig" type="Node2D"]`,
		`[node name="Skeleton2D" type="Skeleton2D" parent="."]`,
		`modification_stack = SubResource("mod_stack")`,
		`[node name="root" type="Bone2D" parent="Skeleton2D"]`,
		`[node name="upper" type="Bone2D" parent="Skeleton2D/root"]`,
		`[node name="forearm" type="Bone2D" parent="Skeleton2D/root/upper"]`,
		`[node name="hand" type="Bone2D" parent="Skeleton2D/root/upper/forearm"]`,
		`rest = Transform2D(`,
		`[node name="arm_mesh" type="Polygon2D" parent="."]`,
		`skeleton = NodePath("../Skeleton2D")`,
		`polygon = PackedVector2Array(`,
		`uv = PackedVector2Array(`,
		`polygons = [PackedInt32Array(`,
		`bones = ["root", PackedFloat32Array(`,
		`"root/upper", PackedFloat32Array(1, 0.5, 0, 0.5)`,
		`"root/upper/forearm", PackedFloat32Array(0, 0.5, 1, 0.5)`,
		`[node name="AnimationPlayer" type="AnimationPlayer" parent="."]`,
		`&"": SubResource("anim_lib")`,
	}
	for _, want := range requiredSnippets {
		if !strings.Contains(tscn, want) {
			t.Fatalf("TSCN missing expected snippet %q\n--- TSCN ---\n%s", want, tscn)
		}
	}

	// Export full Godot bundle to disk and verify .tscn + textures/*.png.
	outDir := t.TempDir()
	if err := ExportGodot(doc, outDir); err != nil {
		t.Fatalf("ExportGodot: %v", err)
	}
	for _, rel := range []string{"hero_rig.tscn", "textures/arm_mesh.png", "textures/badge.png"} {
		p := filepath.Join(outDir, rel)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected exported file %s: %v", rel, err)
		}
	}
	f, err := os.Open(filepath.Join(outDir, "textures", "arm_mesh.png"))
	if err != nil {
		t.Fatalf("open godot texture png: %v", err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("decode godot texture png: %v", err)
	}
	if cfg.Width != 32 || cfg.Height != 16 {
		t.Fatalf("arm_mesh.png size = %dx%d, want 32x16", cfg.Width, cfg.Height)
	}

	// Also verify Godot FABRIK modification stack and Y-up conversion.
	fabrikSkel := &Skeleton{
		Name: "tail",
		Bones: []Bone{
			{Name: "b0", Length: 40},
			{Name: "b1", Parent: "b0", X: 40, Length: 40},
			{Name: "b2", Parent: "b1", X: 40, Length: 40},
		},
		IK: []IKConstraint{{
			Name:    "tail_ik",
			Bones:   []string{"b0", "b1", "b2"},
			TargetX: 60,
			TargetY: 50,
			Mix:     1.0,
			Solver:  IKSolverFABRIK,
		}},
	}
	fabrikDoc := ExportDoc{
		Name:          "tail_rig",
		YDown:         false, // Y-up input -> flipped to Godot Y-down
		Skeleton:      fabrikSkel,
		GodotUseIKMod: true,
		Parts: []ExportPart{{
			Name:      "tail_mesh",
			Vertices:  [][2]float64{{0, 10}, {120, 10}, {120, -10}},
			UVs:       [][2]float64{{0, 0}, {1, 0}, {1, 1}},
			Triangles: [][3]int{{0, 1, 2}},
		}},
	}
	fTSCN, err := BuildGodotTSCN(fabrikDoc)
	if err != nil {
		t.Fatalf("BuildGodotTSCN FABRIK: %v", err)
	}
	for _, want := range []string{
		`[sub_resource type="SkeletonModification2DFABRIK" id="ik_mod_1"]`,
		`fabrik_data_chain_length = 3`,
		`position = Vector2(60, -50)`, // Y flipped from +50 to -50
	} {
		if !strings.Contains(fTSCN, want) {
			t.Fatalf("FABRIK TSCN missing %q:\n%s", want, fTSCN)
		}
	}
}
