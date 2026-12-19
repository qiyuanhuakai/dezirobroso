package mcpserver

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/psdimport"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/workspace"
)

func paintMCPEllipse(w, h, cx, cy, rx, ry int, c color.NRGBA) *image.NRGBA {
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

func writeTestCharacterPSD(t *testing.T, path string) {
	t.Helper()
	specs := []psdimport.WriteLayerSpec{
		{Name: "hair_back", LayerID: 1, Left: 24, Top: 16, Image: paintMCPEllipse(112, 130, 56, 65, 52, 60, color.NRGBA{70, 55, 100, 255})},
		{Name: "torso", LayerID: 2, Left: 40, Top: 112, Image: paintMCPEllipse(80, 66, 40, 33, 36, 30, color.NRGBA{90, 130, 195, 255})},
		{Name: "face", LayerID: 3, Left: 40, Top: 32, Image: paintMCPEllipse(80, 84, 40, 42, 36, 38, color.NRGBA{255, 226, 204, 255})},
		{Name: "eye_L", LayerID: 4, Left: 52, Top: 60, Image: paintMCPEllipse(20, 16, 10, 8, 9, 7, color.NRGBA{250, 250, 255, 255})},
		{Name: "iris_L", LayerID: 5, Left: 57, Top: 63, Image: paintMCPEllipse(10, 10, 5, 5, 4, 4, color.NRGBA{55, 100, 220, 255})},
		{Name: "eye_R", LayerID: 6, Left: 88, Top: 60, Image: paintMCPEllipse(20, 16, 10, 8, 9, 7, color.NRGBA{250, 250, 255, 255})},
		{Name: "iris_R", LayerID: 7, Left: 93, Top: 63, Image: paintMCPEllipse(10, 10, 5, 5, 4, 4, color.NRGBA{55, 100, 220, 255})},
		{Name: "mouth", LayerID: 8, Left: 68, Top: 92, Image: paintMCPEllipse(24, 10, 12, 5, 10, 4, color.NRGBA{215, 95, 110, 255})},
		{Name: "hair_front", LayerID: 9, Left: 36, Top: 22, Image: paintMCPEllipse(88, 42, 44, 21, 40, 18, color.NRGBA{95, 72, 140, 255})},
		{Name: "mystery_pin", LayerID: 10, Left: 100, Top: 20, Image: paintMCPEllipse(20, 16, 10, 8, 8, 6, color.NRGBA{235, 70, 115, 255})},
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

func makeMCPMotionProject(t *testing.T, root string, withPathDeformer bool) string {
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
	projectDir := filepath.Join(root, "mcp-char-project")
	if _, err := (workspace.Store{Dir: projectDir}).Init(proj); err != nil {
		t.Fatalf("Init project: %v", err)
	}
	return projectDir
}

func TestMCPCapabilities_ReportsNijiliveRendererAvailable(t *testing.T) {
	_, _, srv := makeTestServer(t)
	caps := mustCall(t, srv, "workbench_capabilities", map[string]any{})
	if _, ok := caps["nijilive_renderer_available"].(bool); !ok {
		t.Fatalf("expected boolean nijilive_renderer_available in capabilities, got %T (%v)", caps["nijilive_renderer_available"], caps["nijilive_renderer_available"])
	}
}

func TestMCPMeasureLayersAndAutoRig_PSDAndProject(t *testing.T) {
	root, _, srv := makeTestServer(t)

	// 1. PSD measure_layers with role_overrides
	psdPath := filepath.Join(root, "character.psd")
	writeTestCharacterPSD(t, psdPath)

	mRes := mustCall(t, srv, "workbench_measure_layers", map[string]any{
		"psd_path":       psdPath,
		"role_overrides": map[string]any{"mystery_pin": "accessory"},
	})
	if mRes["source_kind"] != "psd" {
		t.Fatalf("source_kind = %v, want psd", mRes["source_kind"])
	}
	if lc, _ := asInt(mRes["layer_count"]); lc != 10 {
		t.Fatalf("layer_count = %v, want 10", mRes["layer_count"])
	}
	if wc, _ := asInt(mRes["warning_count"]); wc != 0 {
		t.Fatalf("expected 0 warnings, got %v", mRes["warnings"])
	}

	// 2. PSD auto_rig_inochi -> verified .inp (including role_overrides taking effect!)
	// Without overriding mystery_pin=accessory, there are 2 pendulums (hair_back, hair_front).
	// Overriding mystery_pin=accessory adds a 3rd pendulum (Pendulum::Accessory).
	arPSD := mustCall(t, srv, "workbench_auto_rig_inochi", map[string]any{
		"psd_path":        psdPath,
		"enable_arkit52":  true,
		"enable_vbridger": true,
		"enable_skeleton": true,
		"role_overrides":  map[string]any{"mystery_pin": "accessory"},
	})
	if arPSD["mode"] != "psd_to_inp" {
		t.Fatalf("mode = %v, want psd_to_inp", arPSD["mode"])
	}
	if pc, _ := asInt(arPSD["pendulum_count"]); pc != 3 {
		t.Fatalf("pendulum_count = %v, want 3 (hair_back, hair_front, and overridden mystery_pin=accessory)", arPSD["pendulum_count"])
	}
	if verify, ok := arPSD["verify"].(map[string]any); !ok || verify["ok"] != true {
		t.Fatalf("expected verified INP, got verify=%v", arPSD["verify"])
	}

	// 3. Project measure_layers + auto_rig_inochi (transactional set_inochi_rig)
	projDir := makeMCPMotionProject(t, root, false)
	pmRes := mustCall(t, srv, "workbench_measure_layers", map[string]any{
		"project": projDir,
	})
	if pmRes["source_kind"] != "project" {
		t.Fatalf("project source_kind = %v, want project", pmRes["source_kind"])
	}
	if lc, _ := asInt(pmRes["layer_count"]); lc != 5 {
		t.Fatalf("project layer_count = %v, want 5", pmRes["layer_count"])
	}

	arProj := mustCall(t, srv, "workbench_auto_rig_inochi", map[string]any{
		"project":         projDir,
		"enable_arkit52":  true,
		"enable_skeleton": true,
		"commit":          true,
	})
	if arProj["mode"] != "project_auto_rig" || arProj["committed"] != true {
		t.Fatalf("expected committed project_auto_rig, got %+v", arProj)
	}
	// Verify committed rig exists on project head.
	_, snaps, err := (workspace.Store{Dir: projDir}).ReadSnapshots(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if snaps[0].Revision.Rig == nil || len(snaps[0].Revision.Rig.Parameters) == 0 {
		t.Fatalf("expected committed InochiRig on head revision")
	}
}

func TestMCPExportInochi_SpineGodotAndProfiles(t *testing.T) {
	root, _, srv := makeTestServer(t)
	projDir := makeMCPMotionProject(t, root, true)

	// 1. format="spine"
	spineRes := mustCall(t, srv, "workbench_export_inochi", map[string]any{
		"project": projDir,
		"format":  "spine",
	})
	if spineRes["format"] != "spine" {
		t.Fatalf("spine format = %v", spineRes["format"])
	}
	spineEntries, err := os.ReadDir(asStr(spineRes["path"]))
	if err != nil || len(spineEntries) == 0 {
		t.Fatalf("expected Spine files at %q, err=%v", asStr(spineRes["path"]), err)
	}

	// 2. format="godot"
	godotRes := mustCall(t, srv, "workbench_export_inochi", map[string]any{
		"project": projDir,
		"format":  "godot",
	})
	if godotRes["format"] != "godot" {
		t.Fatalf("godot format = %v", godotRes["format"])
	}
	godotEntries, err := os.ReadDir(asStr(godotRes["path"]))
	if err != nil || len(godotEntries) == 0 {
		t.Fatalf("expected Godot files at %q, err=%v", asStr(godotRes["path"]), err)
	}

	// 3. format="inp" with profile="stock-inochi-0.8" vs profile="nijilive-ext"
	stockRes := mustCall(t, srv, "workbench_export_inochi", map[string]any{
		"project": projDir,
		"format":  "inp",
		"profile": "stock-inochi-0.8",
	})
	stockRaw, err := os.ReadFile(asStr(stockRes["path"]))
	if err != nil {
		t.Fatal(err)
	}
	stockCap, err := inochi.ClassifyINP(stockRaw)
	if err != nil {
		t.Fatal(err)
	}
	if stockCap.RuntimeProfile != inochi.RuntimeProfileStockInochi08 {
		t.Fatalf("stock profile classified as %q", stockCap.RuntimeProfile)
	}

	nijiRes := mustCall(t, srv, "workbench_export_inochi", map[string]any{
		"project": projDir,
		"format":  "inp",
		"profile": "nijilive-ext",
	})
	nijiRaw, err := os.ReadFile(asStr(nijiRes["path"]))
	if err != nil {
		t.Fatal(err)
	}
	nijiCap, err := inochi.ClassifyINP(nijiRaw)
	if err != nil {
		t.Fatal(err)
	}
	if nijiCap.RuntimeProfile != inochi.RuntimeProfileNijiliveExt {
		t.Fatalf("nijilive-ext profile classified as %q (reasons=%v)", nijiCap.RuntimeProfile, nijiCap.NijiliveReasons)
	}

	// 4. Reject profile on non-inp format
	mustFailContaining(t, srv, "workbench_export_inochi", map[string]any{
		"project": projDir,
		"format":  "spine",
		"profile": "nijilive-ext",
	}, "profile applies only")
}
