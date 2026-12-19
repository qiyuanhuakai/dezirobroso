package pilot

import (
	"bytes"
	"dezirobroso/internal/autorig"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/psdimport"
	"dezirobroso/internal/rigreview"
	"dezirobroso/internal/skeleton"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wave2SkeletonRevision(t *testing.T) (Revision, string, string) {
	t.Helper()
	rev := New().Revisions[0]
	rev, err := rev.RebuildDrawing(map[string]Shape{
		"arm":    {Path: "M 10 10 L 35 10 L 35 50 L 10 50 Z"},
		"sleeve": {Path: "M 30 10 L 55 10 L 55 50 L 30 50 Z"},
	}, []Layer{{ID: "paint", Name: "Paint", Marks: []Mark{
		fill("arm-mark", "arm", "#e0c0a0"),
		fill("sleeve-mark", "sleeve", "#4060c0"),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	const armID = "11111111-1111-4111-8111-111111111111"
	const sleeveID = "22222222-2222-4222-8222-222222222222"
	rev.Brief.Title = "Portrait"
	rev.MotionParts = []MotionPart{
		{ID: armID, Name: "Arm", ExportEnabled: true, Marks: []string{"arm-mark"}},
		{ID: sleeveID, Name: "Sleeve", ExportEnabled: true, Marks: []string{"sleeve-mark"}},
	}
	return rev, armID, sleeveID
}

func wave2SampleSkeleton(armID, sleeveID string) *skeleton.Skeleton {
	return &skeleton.Skeleton{
		Name: "ArmRig",
		Bones: []skeleton.Bone{
			{Name: "root", X: 20, Y: 30, Length: 0},
			{Name: "upper_arm", Parent: "root", X: 0, Y: 0, Length: 20},
			{Name: "lower_arm", Parent: "upper_arm", X: 20, Y: 0, Length: 20},
		},
		Skin: map[string]skeleton.PartSkin{
			// Rigid single-bone part -> becomes FK InochiGroup + Bone::upper_arm param.
			armID: {Vertices: []skeleton.VertexInfluence{
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 1}}},
			}},
			// 2-bone soft-skinned part -> baked via BakeJoint2D (SkinDQS).
			sleeveID: {Vertices: []skeleton.VertexInfluence{
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 0.8}, {Bone: "lower_arm", Weight: 0.2}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 0.7}, {Bone: "lower_arm", Weight: 0.3}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 0.3}, {Bone: "lower_arm", Weight: 0.7}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper_arm", Weight: 0.2}, {Bone: "lower_arm", Weight: 0.8}}},
			}},
		},
		IK: []skeleton.IKConstraint{{
			Name:         "arm_ik",
			Bones:        []string{"upper_arm", "lower_arm"},
			TargetX:      55,
			TargetY:      25,
			BendPositive: true,
			Mix:          1.0,
		}},
		Paths: []skeleton.PathDeformerSpec{{
			Name:          "sleeve_ribbon",
			Part:          sleeveID,
			Curve:         skeleton.PathCurveCatmullRom,
			ControlPoints: [][2]float64{{30, 30}, {42, 30}, {55, 30}},
			ControlBones:  []string{"upper_arm", "lower_arm", "lower_arm"},
		}},
		Welds: []skeleton.WeldConstraint{{
			Name:      "cuff_seam",
			PartA:     armID,
			PartB:     sleeveID,
			Pairs:     []skeleton.WeldPair{{VertA: 2, VertB: 0}, {VertA: 3, VertB: 1}},
			Stiffness: 0.5,
		}},
		RBFBridges: []skeleton.RBFBridgeSpec{{
			Name:    "elbow_bulge",
			Drivers: []string{"bend"},
			Kernel:  skeleton.RBFThinPlate,
			Poses: []skeleton.RBFControlPose{
				{Name: "rest", Coords: []float64{0}, Deltas: map[string][][2]float64{
					sleeveID: {{0, 0}, {0, 0}, {0, 0}, {0, 0}},
				}},
				{Name: "bent", Coords: []float64{1}, Deltas: map[string][][2]float64{
					sleeveID: {{0, -1}, {0, 1}, {0, -1}, {0, 1}},
				}},
			},
		}},
		Clips: []skeleton.Clip{{
			Name:     "wave",
			Duration: 0.2,
			BoneTracks: map[string][]skeleton.BoneKeyframe{
				"upper_arm": {
					{Time: 0, Transform: skeleton.BoneTransform{RotationDeg: 0}},
					{Time: 0.2, Transform: skeleton.BoneTransform{RotationDeg: 25}},
				},
			},
			IKTracks: map[string][]skeleton.IKKeyframe{
				"arm_ik": {
					{Time: 0, TargetX: 55, TargetY: 30},
					{Time: 0.2, TargetX: 50, TargetY: 18},
				},
			},
		}},
	}
}

func TestWave2SkeletonStockBakingAndNijiliveProfile(t *testing.T) {
	rev, armID, sleeveID := wave2SkeletonRevision(t)
	rig := InochiRig{
		Meshes: map[string]InochiGrid{
			armID:    {Columns: 2, Rows: 2},
			sleeveID: {Columns: 2, Rows: 2},
		},
		Skeleton: wave2SampleSkeleton(armID, sleeveID),
	}

	// Verify ReadInochiRig accepts a skeleton-only rig with strict DisallowUnknownFields.
	rawRig, err := json.Marshal(rig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadInochiRig(bytes.NewReader(rawRig)); err != nil {
		t.Fatalf("ReadInochiRig rejected skeleton rig: %v", err)
	}

	// 1. Stock Inochi2D v0.8.7 export (default profile).
	var stockBuf bytes.Buffer
	stockReport, err := WriteInochiWithOptions(t.Context(), &stockBuf, rev, rig, InochiWriteOptions{
		Profile: ProfileStockInochi08,
	})
	if err != nil {
		t.Fatalf("stock WriteInochiWithOptions failed: %v", err)
	}
	if stockReport.Animations != 1 || stockReport.Parameters < 3 || len(stockReport.Groups) < 1 {
		t.Fatalf("unexpected stock report: %+v", stockReport)
	}

	verifyStock, err := inoverify.VerifyINPBytes(stockBuf.Bytes())
	if err != nil {
		t.Fatalf("VerifyINPBytes failed: %v", err)
	}
	if verifyStock["valid"] != true || verifyStock["runtime_profile"] != "stock-inochi-0.8" || verifyStock["required_backend"] != "inochi2d-0.8" {
		t.Fatalf("stock INP failed verify/classification: %+v", verifyStock)
	}

	capStock, err := inochi.ClassifyINP(stockBuf.Bytes())
	if err != nil || capStock.Backend != inochi.BackendInochi08 || capStock.RuntimeProfile != inochi.RuntimeProfileStockInochi08 {
		t.Fatalf("unexpected stock capability report: %+v err=%v", capStock, err)
	}

	audit, err := rigreview.AuditReader(bytes.NewReader(stockBuf.Bytes()))
	if err != nil || audit.Checked == 0 {
		t.Fatalf("rigreview failed on stock baked skeleton INP: %+v err=%v", audit, err)
	}

	// Check compatibility entries include baked skeleton features.
	compat := rig.Compatibility(false)
	var sawFK, sawDQS, sawClip bool
	for _, f := range compat {
		if f.Feature == "skeleton FK bones" {
			sawFK = true
		}
		if f.Feature == "skeleton DQS skinning" && f.Outcome == "baked" {
			sawDQS = true
		}
		if f.Feature == "skeleton clip to INP animation" && f.Outcome == "baked" {
			sawClip = true
		}
	}
	if !sawFK || !sawDQS || !sawClip {
		t.Fatalf("missing skeleton compatibility rows: %+v", compat)
	}

	// 2. nijilive-ext profile export emits PathDeformer, GridDeformer, and welded metadata.
	var nijiBuf bytes.Buffer
	if _, err := WriteInochiWithOptions(t.Context(), &nijiBuf, rev, rig, InochiWriteOptions{
		Profile: ProfileNijiliveExt,
	}); err != nil {
		t.Fatalf("nijilive WriteInochiWithOptions failed: %v", err)
	}

	verifyNiji, err := inoverify.VerifyINPBytes(nijiBuf.Bytes())
	if err != nil {
		t.Fatalf("VerifyINPBytes (nijilive-ext) failed: %v", err)
	}
	if verifyNiji["valid"] != true || verifyNiji["runtime_profile"] != "nijilive-ext" || verifyNiji["required_backend"] != "nijilive" {
		t.Fatalf("nijilive-ext INP failed verify/classification: %+v", verifyNiji)
	}

	capNiji, err := inochi.ClassifyINP(nijiBuf.Bytes())
	if err != nil || capNiji.Backend != inochi.BackendNijilive || capNiji.RuntimeProfile != inochi.RuntimeProfileNijiliveExt {
		t.Fatalf("unexpected nijilive capability report: %+v err=%v", capNiji, err)
	}
	reasons := strings.Join(capNiji.NijiliveReasons, ",")
	for _, want := range []string{"PathDeformer", "GridDeformer", "welded"} {
		if !strings.Contains(reasons, want) {
			t.Fatalf("expected nijilive reasons %q to contain %q", reasons, want)
		}
	}
}

func makeFilledNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestWave2AutoRigPSDToINPAndVerify(t *testing.T) {
	tmp := t.TempDir()
	psdPath := filepath.Join(tmp, "character.psd")
	outINP := filepath.Join(tmp, "character.inp")

	layers := []psdimport.WriteLayerSpec{
		{Name: "torso", Left: 60, Top: 160, Image: makeFilledNRGBA(120, 80, color.NRGBA{120, 140, 200, 255})},
		{Name: "face", Left: 70, Top: 40, Image: makeFilledNRGBA(100, 120, color.NRGBA{245, 220, 200, 255})},
		{Name: "eye_L", Left: 84, Top: 76, Image: makeFilledNRGBA(24, 18, color.NRGBA{255, 255, 255, 255})},
		{Name: "iris_L", Left: 90, Top: 80, Image: makeFilledNRGBA(12, 12, color.NRGBA{40, 80, 160, 255})},
		{Name: "eye_R", Left: 132, Top: 76, Image: makeFilledNRGBA(24, 18, color.NRGBA{255, 255, 255, 255})},
		{Name: "iris_R", Left: 138, Top: 80, Image: makeFilledNRGBA(12, 12, color.NRGBA{40, 80, 160, 255})},
		{Name: "mouth", Left: 105, Top: 124, Image: makeFilledNRGBA(30, 14, color.NRGBA{200, 90, 100, 255})},
		{Name: "hair_front", Left: 65, Top: 24, Image: makeFilledNRGBA(110, 50, color.NRGBA{60, 50, 90, 255})},
	}
	f, err := os.Create(psdPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := psdimport.WriteMinimalPSD(f, psdimport.WriteOptions{
		CanvasWidth:  240,
		CanvasHeight: 260,
		CompressRLE:  true,
	}, layers); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	measured, err := MeasurePSD(psdPath, autorig.MeasureOptions{})
	if err != nil {
		t.Fatalf("MeasurePSD failed: %v", err)
	}
	if len(measured.Layers) != len(layers) || measured.FirstByRole(autorig.RoleFace) == nil {
		t.Fatalf("unexpected MeasurePSD report: %+v", measured)
	}

	plan, report, err := AutoRigPSDToINP(psdPath, outINP, autorig.RigOptions{
		EnableARKit52:  true,
		EnableSkeleton: true,
	})
	if err != nil {
		t.Fatalf("AutoRigPSDToINP failed: %v", err)
	}
	if plan == nil || report == nil || len(plan.Parts) != len(layers) {
		t.Fatalf("unexpected AutoRigPSDToINP result: plan=%+v", plan)
	}

	inpBytes, err := os.ReadFile(outINP)
	if err != nil {
		t.Fatal(err)
	}
	verifyReport, err := inoverify.VerifyINPBytes(inpBytes)
	if err != nil {
		t.Fatalf("VerifyINPBytes failed on PSD auto-rigged INP: %v", err)
	}
	if verifyReport["valid"] != true || verifyReport["runtime_profile"] != "stock-inochi-0.8" {
		t.Fatalf("PSD auto-rigged INP verification failed: %+v", verifyReport)
	}
	audit, err := rigreview.AuditReader(bytes.NewReader(inpBytes))
	if err != nil || audit.Parts != len(layers) || audit.Checked == 0 {
		t.Fatalf("rigreview failed on PSD auto-rigged INP: %+v err=%v", audit, err)
	}
}

func TestWave2AutoRigRevisionAndSpineGodotExport(t *testing.T) {
	rev, err := New().Revisions[0].RebuildDrawing(map[string]Shape{
		"face":   {Path: "M 16 10 L 48 10 L 48 52 L 16 52 Z"},
		"eye_L":  {Path: "M 20 22 L 29 22 L 29 29 L 20 29 Z"},
		"iris_L": {Path: "M 23 23 L 27 23 L 27 28 L 23 28 Z"},
		"eye_R":  {Path: "M 35 22 L 44 22 L 44 29 L 35 29 Z"},
		"iris_R": {Path: "M 37 23 L 41 23 L 41 28 L 37 28 Z"},
		"mouth":  {Path: "M 26 38 L 38 38 L 38 44 L 26 44 Z"},
	}, []Layer{{ID: "paint", Name: "Paint", Marks: []Mark{
		fill("m-face", "face", "#f0d8c8"),
		fill("m-eye-l", "eye_L", "#ffffff"),
		fill("m-iris-l", "iris_L", "#3050a0"),
		fill("m-eye-r", "eye_R", "#ffffff"),
		fill("m-iris-r", "iris_R", "#3050a0"),
		fill("m-mouth", "mouth", "#c06070"),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	rev.Brief.Title = "Portrait"
	rev.MotionParts = []MotionPart{
		{ID: "11111111-1111-4111-8111-111111111111", Name: "face", ExportEnabled: true, Marks: []string{"m-face"}},
		{ID: "22222222-2222-4222-8222-222222222222", Name: "eye_L", ExportEnabled: true, Marks: []string{"m-eye-l"}},
		{ID: "33333333-3333-4333-8333-333333333333", Name: "iris_L", ExportEnabled: true, Marks: []string{"m-iris-l"}},
		{ID: "44444444-4444-4444-8444-444444444444", Name: "eye_R", ExportEnabled: true, Marks: []string{"m-eye-r"}},
		{ID: "55555555-5555-4555-8555-555555555555", Name: "iris_R", ExportEnabled: true, Marks: []string{"m-iris-r"}},
		{ID: "66666666-6666-4666-8666-666666666666", Name: "mouth", ExportEnabled: true, Marks: []string{"m-mouth"}},
	}

	rig, report, err := AutoRigRevision(&rev, autorig.RigOptions{
		MeshMode:       autorig.MeshModeGrid,
		EnableSkeleton: true,
	})
	if err != nil {
		t.Fatalf("AutoRigRevision failed: %v", err)
	}
	if rig == nil || report == nil || rig.Rest == nil || len(rig.Parameters) == 0 || rig.Skeleton == nil {
		t.Fatalf("incomplete AutoRigRevision output: rig=%+v", rig)
	}

	var inp bytes.Buffer
	if _, err := WriteInochi(t.Context(), &inp, rev, *rig); err != nil {
		t.Fatalf("WriteInochi after AutoRigRevision failed: %v", err)
	}
	if vr, err := inoverify.VerifyINPBytes(inp.Bytes()); err != nil || vr["valid"] != true {
		t.Fatalf("VerifyINPBytes failed after AutoRigRevision: %+v err=%v", vr, err)
	}

	// Test Spine 4.x and Godot 4.x single-project export.
	tmp := t.TempDir()
	spineDir := filepath.Join(tmp, "spine_out")
	godotDir := filepath.Join(tmp, "godot_out")
	if err := ExportSpine(&rev, rig, spineDir); err != nil {
		t.Fatalf("ExportSpine failed: %v", err)
	}
	if err := ExportGodot(&rev, rig, godotDir); err != nil {
		t.Fatalf("ExportGodot failed: %v", err)
	}

	// Verify Spine files.
	spineJSON, err := os.ReadFile(filepath.Join(spineDir, "Portrait.json"))
	if err != nil {
		t.Fatalf("missing Spine JSON: %v", err)
	}
	var spineDoc map[string]any
	if err := json.Unmarshal(spineJSON, &spineDoc); err != nil {
		t.Fatalf("invalid Spine JSON: %v", err)
	}
	if _, err := os.Stat(filepath.Join(spineDir, "Portrait.atlas")); err != nil {
		t.Fatalf("missing Spine atlas: %v", err)
	}

	// Verify Godot files.
	tscn, err := os.ReadFile(filepath.Join(godotDir, "Portrait.tscn"))
	if err != nil {
		t.Fatalf("missing Godot tscn: %v", err)
	}
	if !strings.Contains(string(tscn), "Skeleton2D") || !strings.Contains(string(tscn), "Polygon2D") {
		t.Fatalf("Godot tscn missing expected nodes")
	}
}
