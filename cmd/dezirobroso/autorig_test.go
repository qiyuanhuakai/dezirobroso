package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/psdimport"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/workspace"
)

func paintTestEllipse(w, h, cx, cy, rx, ry int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := float64(x-cx) / float64(rx)
			dy := float64(y-cy) / float64(ry)
			if dx*dx+dy*dy <= 1.0 {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	return img
}

func writeSyntheticCharacterPSD(t *testing.T, path string) {
	t.Helper()
	specs := []psdimport.WriteLayerSpec{
		{Name: "hair_back", LayerID: 1, Left: 24, Top: 16, Image: paintTestEllipse(112, 130, 56, 65, 52, 60, color.NRGBA{70, 55, 100, 255})},
		{Name: "torso", LayerID: 2, Left: 40, Top: 112, Image: paintTestEllipse(80, 66, 40, 33, 36, 30, color.NRGBA{90, 130, 195, 255})},
		{Name: "face", LayerID: 3, Left: 40, Top: 32, Image: paintTestEllipse(80, 84, 40, 42, 36, 38, color.NRGBA{255, 226, 204, 255})},
		{Name: "eye_L", LayerID: 4, Left: 52, Top: 60, Image: paintTestEllipse(20, 16, 10, 8, 9, 7, color.NRGBA{250, 250, 255, 255})},
		{Name: "iris_L", LayerID: 5, Left: 57, Top: 63, Image: paintTestEllipse(10, 10, 5, 5, 4, 4, color.NRGBA{55, 100, 220, 255})},
		{Name: "eye_R", LayerID: 6, Left: 88, Top: 60, Image: paintTestEllipse(20, 16, 10, 8, 9, 7, color.NRGBA{250, 250, 255, 255})},
		{Name: "iris_R", LayerID: 7, Left: 93, Top: 63, Image: paintTestEllipse(10, 10, 5, 5, 4, 4, color.NRGBA{55, 100, 220, 255})},
		{Name: "mouth", LayerID: 8, Left: 68, Top: 92, Image: paintTestEllipse(24, 10, 12, 5, 10, 4, color.NRGBA{215, 95, 110, 255})},
		{Name: "hair_front", LayerID: 9, Left: 36, Top: 22, Image: paintTestEllipse(88, 42, 44, 21, 40, 18, color.NRGBA{95, 72, 140, 255})},
		{Name: "custom_ribbon", LayerID: 10, Left: 100, Top: 20, Image: paintTestEllipse(22, 16, 11, 8, 9, 6, color.NRGBA{235, 70, 115, 255})},
	}
	var buf bytes.Buffer
	if err := psdimport.WriteMinimalPSD(&buf, psdimport.WriteOptions{
		CanvasWidth:  160,
		CanvasHeight: 192,
		ColorMode:    psdimport.ColorModeRGB,
		CompressRLE:  true,
		MergedAlpha:  true,
	}, specs); err != nil {
		t.Fatalf("WriteMinimalPSD: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write PSD: %v", err)
	}
}

func makeMotionProjectForCLI(t *testing.T, dir string, withPathDeformer bool) string {
	t.Helper()
	proj := pilot.New()
	faceID := "11111111-1111-4111-8111-111111111111"
	eyeLID := "22222222-2222-4222-8222-222222222222"
	eyeRID := "33333333-3333-4333-8333-333333333333"
	mouthID := "44444444-4444-4444-8444-444444444444"
	hairID := "55555555-5555-4555-8555-555555555555"

	rev, err := proj.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "face-layer", Name: "face", Marks: []pilot.Mark{
			{ID: "face-m", Stage: pilot.Base, Path: "M 40 30 L 120 30 L 120 130 L 40 130 Z", Color: "#f5d7c2"},
		}},
		{ID: "eye-l-layer", Name: "eye_L", Marks: []pilot.Mark{
			{ID: "eye-l-m", Stage: pilot.Base, Path: "M 52 60 L 72 60 L 72 76 L 52 76 Z", Color: "#ffffff"},
		}},
		{ID: "eye-r-layer", Name: "eye_R", Marks: []pilot.Mark{
			{ID: "eye-r-m", Stage: pilot.Base, Path: "M 88 60 L 108 60 L 108 76 L 88 76 Z", Color: "#ffffff"},
		}},
		{ID: "mouth-layer", Name: "mouth", Marks: []pilot.Mark{
			{ID: "mouth-m", Stage: pilot.Base, Path: "M 68 96 L 92 96 L 92 108 L 68 108 Z", Color: "#d86472"},
		}},
		{ID: "hair-layer", Name: "hair_front", Marks: []pilot.Mark{
			{ID: "hair-m", Stage: pilot.Base, Path: "M 36 18 L 124 18 L 124 58 L 36 58 Z", Color: "#4c3c72"},
		}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 160
	rev.Height = 160
	rev.Brief.Anchors = nil
	rev.MotionParts = []pilot.MotionPart{
		{ID: faceID, Name: "face", Marks: []string{"face-m"}, ExportEnabled: true},
		{ID: eyeLID, Name: "eye_L", Marks: []string{"eye-l-m"}, ExportEnabled: true},
		{ID: eyeRID, Name: "eye_R", Marks: []string{"eye-r-m"}, ExportEnabled: true},
		{ID: mouthID, Name: "mouth", Marks: []string{"mouth-m"}, ExportEnabled: true},
		{ID: hairID, Name: "hair_front", Marks: []string{"hair-m"}, ExportEnabled: true},
	}

	if withPathDeformer {
		rig, _, err := pilot.AutoRigRevision(&rev, autorig.RigOptions{EnableSkeleton: true})
		if err != nil {
			t.Fatalf("AutoRigRevision: %v", err)
		}
		if rig.Skeleton == nil {
			rig.Skeleton = &skeleton.Skeleton{Name: "TestSkel"}
		}
		rig.Skeleton.Paths = append(rig.Skeleton.Paths, skeleton.PathDeformerSpec{
			Name:  "hair_ribbon",
			Part:  hairID,
			Curve: skeleton.PathCurveCatmullRom,
			ControlPoints: [][2]float64{
				{40, 24}, {80, 32}, {120, 24},
			},
		})
		rev.Rig = rig
	}

	proj.Revisions[0] = rev
	projectDir := filepath.Join(dir, "char-project")
	if _, err := (workspace.Store{Dir: projectDir}).Init(proj); err != nil {
		t.Fatalf("Init project: %v", err)
	}
	return projectDir
}

func captureStdout(t *testing.T, fn func() error) ([]byte, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = buf.ReadFrom(r)
		close(done)
	}()
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = old
	<-done
	_ = r.Close()
	return buf.Bytes(), runErr
}

func TestCLIAutoRig_PSDMeasureAndINPVerify(t *testing.T) {
	dir := t.TempDir()
	psdPath := filepath.Join(dir, "char.psd")
	writeSyntheticCharacterPSD(t, psdPath)

	// 1. Measure-only mode with -roles override.
	out, err := captureStdout(t, func() error {
		return run([]string{"auto-rig", "-psd", psdPath, "-measure-only", "-roles", "custom_ribbon=accessory"})
	})
	if err != nil {
		t.Fatalf("auto-rig -measure-only failed: %v", err)
	}
	var report autorig.MeasureReport
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("unmarshal measure report: %v\nraw: %s", err, string(out))
	}
	if report.CanvasWidth != 160 || report.CanvasHeight != 192 || len(report.Layers) != 10 {
		t.Fatalf("unexpected measure report: canvas=%dx%d layers=%d", report.CanvasWidth, report.CanvasHeight, len(report.Layers))
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected 0 warnings, got %+v", report.Warnings)
	}

	// 2. PSD -> INP with -arkit52 -vbridger -skeleton + native INP verification.
	inpPath := filepath.Join(dir, "char.inp")
	out, err = captureStdout(t, func() error {
		return run([]string{"auto-rig", "-psd", psdPath, "-out", inpPath, "-arkit52", "-vbridger", "-skeleton"})
	})
	if err != nil {
		t.Fatalf("auto-rig -psd -out failed: %v", err)
	}
	var summary map[string]any
	if err := json.Unmarshal(out, &summary); err != nil {
		t.Fatalf("unmarshal summary: %v\nraw: %s", err, string(out))
	}
	if summary["status"] != "ok" || summary["mode"] != "psd_to_inp" {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	inpBytes, err := os.ReadFile(inpPath)
	if err != nil {
		t.Fatalf("read generated INP: %v", err)
	}
	verifyReport, err := inoverify.VerifyINPBytes(inpBytes)
	if err != nil {
		t.Fatalf("VerifyINPBytes: %v", err)
	}
	if verifyReport["ok"] != true {
		t.Fatalf("generated INP failed verification: %+v", verifyReport)
	}
	if verifyReport["runtime_profile"] != string(inochi.RuntimeProfileStockInochi08) {
		t.Fatalf("expected stock-inochi-0.8 profile, got %v", verifyReport["runtime_profile"])
	}

	// 3. Verify -roles override takes effect end-to-end during PSD -> INP auto-rig:
	// rename mouth to opaque "custom_layer_x" and override it to "mouth".
	overridePSD := filepath.Join(dir, "override.psd")
	var obuf bytes.Buffer
	err = psdimport.WriteMinimalPSD(&obuf, psdimport.WriteOptions{
		CanvasWidth:  160,
		CanvasHeight: 192,
		ColorMode:    psdimport.ColorModeRGB,
		CompressRLE:  true,
		MergedAlpha:  true,
	}, []psdimport.WriteLayerSpec{
		{Name: "face", LayerID: 1, Left: 40, Top: 32, Image: paintTestEllipse(80, 84, 40, 42, 36, 38, color.NRGBA{255, 226, 204, 255})},
		{Name: "eye_L", LayerID: 2, Left: 52, Top: 60, Image: paintTestEllipse(20, 16, 10, 8, 9, 7, color.NRGBA{250, 250, 255, 255})},
		{Name: "eye_R", LayerID: 3, Left: 88, Top: 60, Image: paintTestEllipse(20, 16, 10, 8, 9, 7, color.NRGBA{250, 250, 255, 255})},
		{Name: "custom_layer_x", LayerID: 4, Left: 68, Top: 92, Image: paintTestEllipse(24, 10, 12, 5, 10, 4, color.NRGBA{215, 95, 110, 255})},
	})
	if err != nil {
		t.Fatalf("WriteMinimalPSD override: %v", err)
	}
	if err := os.WriteFile(overridePSD, obuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	overrideINP := filepath.Join(dir, "override.inp")
	out, err = captureStdout(t, func() error {
		return run([]string{"auto-rig", "-psd", overridePSD, "-out", overrideINP, "-roles", "custom_layer_x=mouth"})
	})
	if err != nil {
		t.Fatalf("auto-rig with -roles failed: %v", err)
	}
	var oSummary map[string]any
	if err := json.Unmarshal(out, &oSummary); err != nil {
		t.Fatalf("unmarshal override summary: %v", err)
	}
	if warnings, ok := oSummary["warnings"].([]any); ok && len(warnings) > 0 {
		t.Fatalf("expected 0 warnings after overriding custom_layer_x=mouth, got %+v", warnings)
	}
	oBytes, err := os.ReadFile(overrideINP)
	if err != nil {
		t.Fatal(err)
	}
	oModel, err := inochi.Decode(oBytes)
	if err != nil {
		t.Fatalf("inochi.Decode override INP: %v", err)
	}
	hasMouthOpen := false
	for _, p := range oModel.Parameters {
		if p.Name == "Mouth::Open" {
			hasMouthOpen = true
			break
		}
	}
	if !hasMouthOpen {
		t.Fatalf("expected Mouth::Open parameter when custom_layer_x is overridden to mouth; params=%+v", oModel.Parameters)
	}
}

func TestCLIAutoRig_ProjectModeAndApply(t *testing.T) {
	dir := t.TempDir()
	projDir := makeMotionProjectForCLI(t, dir, false)
	rigPath := filepath.Join(dir, "auto-rig.json")

	out, err := captureStdout(t, func() error {
		return run([]string{"auto-rig", "-project", projDir, "-out-rig", rigPath, "-apply", "-skeleton"})
	})
	if err != nil {
		t.Fatalf("auto-rig -project failed: %v", err)
	}
	var summary map[string]any
	if err := json.Unmarshal(out, &summary); err != nil {
		t.Fatalf("unmarshal summary: %v\nraw: %s", err, string(out))
	}
	if summary["status"] != "ok" || summary["applied"] != true || summary["has_skeleton"] != true {
		t.Fatalf("unexpected project auto-rig summary: %+v", summary)
	}
	if _, err := os.Stat(rigPath); err != nil {
		t.Fatalf("missing -out-rig file: %v", err)
	}

	// Verify the committed revision in the workspace now holds the rig.
	_, snaps, err := (workspace.Store{Dir: projDir}).ReadSnapshots(t.Context(), "")
	if err != nil {
		t.Fatalf("ReadSnapshots: %v", err)
	}
	if snaps[0].Revision.Rig == nil || len(snaps[0].Revision.Rig.Parameters) == 0 {
		t.Fatalf("expected committed rig on project head revision")
	}
}

func TestCLIExport_SpineGodotAndNijiliveProfile(t *testing.T) {
	dir := t.TempDir()
	projDir := makeMotionProjectForCLI(t, dir, true)

	// 1. Export Spine 4.x directory
	spineDir := filepath.Join(dir, "out-spine")
	if _, err := captureStdout(t, func() error {
		return run([]string{"export", "-format", "spine", "-out", spineDir, projDir})
	}); err != nil {
		t.Fatalf("export -format spine failed: %v", err)
	}
	entries, err := os.ReadDir(spineDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected Spine output files in %s, err=%v", spineDir, err)
	}

	// 2. Export Godot 4.x directory
	godotDir := filepath.Join(dir, "out-godot")
	if _, err := captureStdout(t, func() error {
		return run([]string{"export", "-format", "godot", "-out", godotDir, projDir})
	}); err != nil {
		t.Fatalf("export -format godot failed: %v", err)
	}
	entries, err = os.ReadDir(godotDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected Godot output files in %s, err=%v", godotDir, err)
	}

	// 3. Export INP with stock-inochi-0.8 profile vs nijilive-ext profile
	stockINP := filepath.Join(dir, "stock.inp")
	if _, err := captureStdout(t, func() error {
		return run([]string{"export", "-format", "inp", "-profile", "stock-inochi-0.8", "-out", stockINP, projDir})
	}); err != nil {
		t.Fatalf("export stock INP failed: %v", err)
	}
	stockRaw, err := os.ReadFile(stockINP)
	if err != nil {
		t.Fatal(err)
	}
	stockCap, err := inochi.ClassifyINP(stockRaw)
	if err != nil {
		t.Fatal(err)
	}
	if stockCap.RuntimeProfile != inochi.RuntimeProfileStockInochi08 {
		t.Fatalf("stock export classified as %q, want stock-inochi-0.8", stockCap.RuntimeProfile)
	}

	nijiINP := filepath.Join(dir, "niji.inp")
	if _, err := captureStdout(t, func() error {
		return run([]string{"export", "-format", "inp", "-profile", "nijilive-ext", "-out", nijiINP, projDir})
	}); err != nil {
		t.Fatalf("export nijilive-ext INP failed: %v", err)
	}
	nijiRaw, err := os.ReadFile(nijiINP)
	if err != nil {
		t.Fatal(err)
	}
	nijiCap, err := inochi.ClassifyINP(nijiRaw)
	if err != nil {
		t.Fatal(err)
	}
	if nijiCap.RuntimeProfile != inochi.RuntimeProfileNijiliveExt {
		t.Fatalf("nijilive-ext export classified as %q, want nijilive-ext (reasons=%v)", nijiCap.RuntimeProfile, nijiCap.NijiliveReasons)
	}
}
