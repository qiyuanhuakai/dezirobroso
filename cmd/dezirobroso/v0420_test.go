package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func captureRunJSON(t *testing.T, args ...string) map[string]any {
	t.Helper()
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan struct{})
	var raw []byte
	var readErr error
	go func() {
		raw, readErr = io.ReadAll(r)
		close(done)
	}()
	runErr := run(args)
	_ = w.Close()
	os.Stdout = oldStdout
	<-done
	_ = r.Close()
	if readErr != nil {
		t.Fatalf("ReadAll stdout: %v", readErr)
	}
	if runErr != nil {
		t.Fatalf("run(%v) failed: %v\nstdout: %s", args, runErr, string(raw))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal stdout from run(%v): %v\nraw: %s", args, err, string(raw))
	}
	return out
}

func makeRiggedV0420Project(t *testing.T, dir string, widenHair bool) string {
	t.Helper()
	proj := pilot.New()
	faceID := "11111111-1111-4111-8111-111111111111"
	hairID := "55555555-5555-4555-8555-555555555555"

	hairPath := "M 36 18 L 124 18 L 124 62 L 36 62 Z"
	if widenHair {
		hairPath = "M 26 14 L 134 14 L 134 70 L 26 70 Z"
	}

	rev, err := proj.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "face-layer", Name: "face", Marks: []pilot.Mark{
			{ID: "face-m", Stage: pilot.Base, Path: "M 40 30 L 120 30 L 120 130 L 40 130 Z", Color: "#f5d7c2"},
		}},
		{ID: "hair-layer", Name: "hair_front", Marks: []pilot.Mark{
			{ID: "hair-m", Stage: pilot.Base, Path: hairPath, Color: "#4c3c72"},
			{ID: "hair-ink", Stage: pilot.Lineart, Path: "M 38 22 Q 80 34 122 22", Color: "#1e162b", Stroke: 3},
		}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 160
	rev.Height = 160
	rev.Brief.Anchors = nil
	rev.Brief.Palette = map[string]string{
		"skin": "#f5d7c2",
		"hair": "#4c3c72",
		"ink":  "#1e162b",
	}
	rev.MotionParts = []pilot.MotionPart{
		{ID: faceID, Name: "face", Marks: []string{"face-m"}, ExportEnabled: true},
		{ID: hairID, Name: "hair_front", Marks: []string{"hair-m", "hair-ink"}, ExportEnabled: true},
	}

	rig, _, err := pilot.AutoRigRevision(&rev, autorig.RigOptions{EnableSkeleton: true})
	if err != nil {
		t.Fatalf("AutoRigRevision: %v", err)
	}
	rev.Rig = rig
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir
}

func TestV0420_CLI_AllFiveFeaturesAndExportAutoNormal(t *testing.T) {
	tmp := t.TempDir()
	projOld := makeRiggedV0420Project(t, filepath.Join(tmp, "proj-old"), false)
	projNew := makeRiggedV0420Project(t, filepath.Join(tmp, "proj-new"), true)

	// 0. capabilities advertises all five v0.4.20 flags.
	caps := captureRunJSON(t, "capabilities")
	for _, key := range []string{"auto_normal_map", "rig_transfer", "pixel_compile", "mesh_opt", "stroke_vfx"} {
		if caps[key] != true {
			t.Errorf("capabilities[%q] = %v, want true", key, caps[key])
		}
	}

	// 1a. export -format inp -auto-normal embeds 2.5D normal maps into valid .inp.
	inpPath := filepath.Join(tmp, "auto-normal.inp")
	expRes := captureRunJSON(t, "export", "-format", "inp", "-auto-normal", "-normal-profile", "pillow", "-normal-strength", "1.2", "-normal-mode", "composite", "-normal-face-mode", "flat", "-allow-controller-loss", "-out", inpPath, projOld)
	if expRes["status"] != "ok" {
		t.Fatalf("export -auto-normal status=%v", expRes["status"])
	}
	inpBytes, err := os.ReadFile(inpPath)
	if err != nil {
		t.Fatalf("read exported .inp: %v", err)
	}
	if _, err := inoverify.VerifyINPBytes(inpBytes); err != nil {
		t.Fatalf("VerifyINPBytes(-auto-normal): %v", err)
	}

	// 1b. normal-map (per-part PNGs + relight preview PNG).
	normDir := filepath.Join(tmp, "normals")
	nmRes := captureRunJSON(t, "normal-map", "-project", projOld, "-profile", "dome", "-strength", "1.1", "-out", normDir)
	if nmRes["status"] != "ok" || nmRes["mode"] != "composite" || nmRes["face_mode"] != "flat" || int(nmRes["part_count"].(float64)) < 2 {
		t.Fatalf("normal-map result unexpected: %+v", nmRes)
	}
	relightPNG := filepath.Join(tmp, "relight.png")
	rlRes := captureRunJSON(t, "normal-map", "-project", projOld, "-relight", "-cel-steps", "3", "-out", relightPNG)
	if rlRes["status"] != "ok" || rlRes["action"] != "relight" || rlRes["relight"] != true ||
		rlRes["mode"] != "composite" || rlRes["face_mode"] != "flat" || rlRes["light_mode"] != "anime" || rlRes["profile"] != "pillow" {
		t.Fatalf("normal-map -relight unexpected: %+v", rlRes)
	}
	if _, err := os.Stat(relightPNG); err != nil {
		t.Fatalf("relight PNG missing: %v", err)
	}

	// 2. transfer-rig (old -> widened new project, writing out-rig and committing with -apply).
	outRig := filepath.Join(tmp, "transferred-rig.json")
	trRes := captureRunJSON(t, "transfer-rig", "-old", projOld, "-new", projNew, "-method", "hybrid", "-repair-folds=true", "-out-rig", outRig, "-apply")
	if trRes["status"] != "ok" || trRes["applied"] != true {
		t.Fatalf("transfer-rig unexpected: %+v", trRes)
	}
	if _, err := os.Stat(outRig); err != nil {
		t.Fatalf("transferred rig file missing: %v", err)
	}

	// 3. pixel-compile (scene.json + .aseprite).
	pixDir := filepath.Join(tmp, "pixel-scene")
	pxRes := captureRunJSON(t, "pixel-compile", "-project", projOld, "-width", "48", "-height", "48", "-max-colors", "8", "-clean-outline=true", "-remove-orphans=true", "-aseprite=true", "-frames", "2", "-out", pixDir)
	if pxRes["status"] != "ok" {
		t.Fatalf("pixel-compile unexpected: %+v", pxRes)
	}
	if _, err := os.Stat(pxRes["scene_json_path"].(string)); err != nil {
		t.Fatalf("scene.json missing: %v", err)
	}
	if _, err := os.Stat(pxRes["aseprite_path"].(string)); err != nil {
		t.Fatalf(".aseprite missing: %v", err)
	}

	// 4a. mesh-opt -mode arap.
	healedRig := filepath.Join(tmp, "healed-rig.json")
	arapRes := captureRunJSON(t, "mesh-opt", "-mode", "arap", "-project", projOld, "-max-stretch", "1.8", "-out-rig", healedRig, "-apply")
	if arapRes["status"] != "ok" || arapRes["mode"] != "arap" || arapRes["applied"] != true {
		t.Fatalf("mesh-opt arap unexpected: %+v", arapRes)
	}
	if _, err := os.Stat(healedRig); err != nil {
		t.Fatalf("healed rig missing: %v", err)
	}

	// 4b. mesh-opt -mode bleed.
	partPNG := filepath.Join(tmp, "part.png")
	partImg := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := 12; y < 36; y++ {
		for x := 12; x < 36; x++ {
			c := color.NRGBA{240, 196, 170, 255}
			if x == 12 || x == 35 || y == 12 || y == 35 {
				c = color.NRGBA{20, 15, 18, 255}
			}
			partImg.SetNRGBA(x, y, c)
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, partImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partPNG, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	bleedPNG := filepath.Join(tmp, "part-bleed.png")
	blRes := captureRunJSON(t, "mesh-opt", "-mode", "bleed", "-in", partPNG, "-out", bleedPNG, "-margin", "8", "-dir-x", "1", "-dir-y", "0", "-cone", "90", "-expand=true")
	if blRes["status"] != "ok" || blRes["mode"] != "bleed" || int(blRes["added_pixels"].(float64)) <= 0 {
		t.Fatalf("mesh-opt bleed unexpected: %+v", blRes)
	}
	if _, err := os.Stat(bleedPNG); err != nil {
		t.Fatalf("bleed PNG missing: %v", err)
	}

	// 5a. stroke-vfx -mode boil.
	boilPNG := filepath.Join(tmp, "boil.png")
	boilRes := captureRunJSON(t, "stroke-vfx", "-mode", "boil", "-project", projOld, "-frame", "2", "-amplitude", "1.5", "-hold", "2", "-cycle", "3", "-out", boilPNG)
	if boilRes["status"] != "ok" || boilRes["mode"] != "boil" || int(boilRes["affected_paths"].(float64)) <= 0 {
		t.Fatalf("stroke-vfx boil unexpected: %+v", boilRes)
	}
	if _, err := os.Stat(boilPNG); err != nil {
		t.Fatalf("boil PNG missing: %v", err)
	}

	// 5b. stroke-vfx -mode growth.
	growthPNG := filepath.Join(tmp, "growth.png")
	grRes := captureRunJSON(t, "stroke-vfx", "-mode", "growth", "-project", projOld, "-progress", "0.5", "-growth-mode", "cascade", "-ease", "ease_out", "-out", growthPNG)
	if grRes["status"] != "ok" || grRes["mode"] != "growth" || int(grRes["affected_paths"].(float64)) <= 0 {
		t.Fatalf("stroke-vfx growth unexpected: %+v", grRes)
	}
	if _, err := os.Stat(growthPNG); err != nil {
		t.Fatalf("growth PNG missing: %v", err)
	}

	// 5c. stroke-vfx -mode bake-boil.
	boilRig := filepath.Join(tmp, "boil-rig.json")
	bbRes := captureRunJSON(t, "stroke-vfx", "-mode", "bake-boil", "-project", projOld, "-amplitude", "1.4", "-hold", "2", "-cycle", "3", "-out-rig", boilRig, "-apply")
	if bbRes["status"] != "ok" || bbRes["mode"] != "bake-boil" || bbRes["applied"] != true {
		t.Fatalf("stroke-vfx bake-boil unexpected: %+v", bbRes)
	}
	if _, err := os.Stat(boilRig); err != nil {
		t.Fatalf("boil rig missing: %v", err)
	}
}

func makeHiddenSwapNormalProject(t *testing.T, dir string) (string, string, string, string) {
	t.Helper()
	proj := pilot.New()
	faceID := "11111111-1111-4111-8111-111111111111"
	handDefID := "22222222-2222-4222-8222-222222222222"
	handMicID := "33333333-3333-4333-8333-333333333333"
	micPropID := "44444444-4444-4444-8444-444444444444"

	rev, err := proj.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "face-layer", Name: "face", Marks: []pilot.Mark{
			{ID: "face-m", Stage: pilot.Base, Path: "M 40 20 L 120 20 L 120 100 L 40 100 Z", Color: "#ffd8c4"},
		}},
		{ID: "hand-def-layer", Name: "arm_L", VariantGroup: "hand", VariantName: "default", Marks: []pilot.Mark{
			{ID: "hand-def-m", Stage: pilot.Base, Path: "M 10 105 L 45 105 L 45 150 L 10 150 Z", Color: "#f0c4b0"},
		}},
		{ID: "hand-mic-layer", Name: "arm_L_mic", Alternate: true, VariantGroup: "hand", VariantName: "mic", Marks: []pilot.Mark{
			{ID: "hand-mic-m", Stage: pilot.Base, Path: "M 115 105 L 150 105 L 150 150 L 115 150 Z", Color: "#d48872"},
		}},
		{ID: "mic-prop-layer", Name: "mic_prop", Marks: []pilot.Mark{
			{ID: "mic-prop-m", Stage: pilot.Base, Path: "M 65 110 L 95 110 L 95 150 L 65 150 Z", Color: "#303848"},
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
		{ID: handDefID, Name: "arm_L", Marks: []string{"hand-def-m"}, ExportEnabled: true},
		{ID: handMicID, Name: "arm_L_mic", Marks: []string{"hand-mic-m"}, ExportEnabled: true},
		{ID: micPropID, Name: "mic_prop", Marks: []string{"mic-prop-m"}, ExportEnabled: true},
	}
	defZero := float32(0)
	rawRig := pilot.InochiRig{
		Parameters: []pilot.InochiParameter{
			{
				Name:    "MicToggle",
				Keys:    []float32{0, 1},
				Default: &defZero,
				Channels: []pilot.InochiChannel{
					{PartID: micPropID, Property: "opacity", Values: []float32{0, 1}},
				},
			},
		},
	}
	boundRig, err := rev.BindInochiRig(context.Background(), rawRig)
	if err != nil {
		t.Fatalf("BindInochiRig: %v", err)
	}
	rev.Rig = boundRig
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir, handDefID, handMicID, micPropID
}

func decodePNGFile(t *testing.T, path string) *image.NRGBA {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read PNG %q: %v", path, err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode PNG %q: %v", path, err)
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.Set(x-b.Min.X, y-b.Min.Y, img.At(x, y))
		}
	}
	return out
}

func toStringSet(raw any) map[string]bool {
	out := map[string]bool{}
	list, _ := raw.([]any)
	for _, item := range list {
		if s, ok := item.(string); ok {
			out[s] = true
		}
	}
	return out
}

func TestV0426_CLI_NormalMapVisibilityAndAnimeDefaults(t *testing.T) {
	tmp := t.TempDir()
	projDir, handDefID, handMicID, micPropID := makeHiddenSwapNormalProject(t, filepath.Join(tmp, "proj"))

	// 1. Default relight: anime light mode, flat face mode, composite mode, skips alternate hand & opacity-0 mic prop.
	relightPNG := filepath.Join(tmp, "relight-default.png")
	rlRes := captureRunJSON(t, "normal-map", "-project", projDir, "-relight", "-out", relightPNG)
	if rlRes["mode"] != "composite" || rlRes["face_mode"] != "flat" || rlRes["light_mode"] != "anime" || rlRes["profile"] != "pillow" {
		t.Fatalf("unexpected defaults in normal-map -relight: %+v", rlRes)
	}
	skipped := toStringSet(rlRes["skipped_hidden_parts"])
	if !skipped[handMicID] || !skipped[micPropID] || skipped[handDefID] {
		t.Fatalf("unexpected skipped_hidden_parts=%v (want %s and %s, not %s)", rlRes["skipped_hidden_parts"], handMicID, micPropID, handDefID)
	}
	img := decodePNGFile(t, relightPNG)
	if got := img.NRGBAAt(132, 128).A; got != 0 {
		t.Fatalf("alternate mic hand leaked into default relight: alpha=%d", got)
	}
	if got := img.NRGBAAt(80, 130).A; got != 0 {
		t.Fatalf("rig opacity-0 mic prop leaked into default relight: alpha=%d", got)
	}
	if got := img.NRGBAAt(28, 128).A; got == 0 {
		t.Fatal("default resting hand should be visible")
	}
	facePx := img.NRGBAAt(80, 60)
	faceLuma := 0.299*float64(facePx.R) + 0.587*float64(facePx.G) + 0.114*float64(facePx.B)
	if faceLuma < 185 {
		t.Fatalf("anime default relight crushed warm peach face skin: rgba=%v luma=%.1f", facePx, faceLuma)
	}

	// 2. Explicit -variant hand=mic swaps visibility cleanly.
	varPNG := filepath.Join(tmp, "relight-mic-variant.png")
	varRes := captureRunJSON(t, "normal-map", "-project", projDir, "-variant", "hand=mic", "-light-mode", "rim_only", "-face-mode", "sdf_shadow", "-relight", "-out", varPNG)
	if varRes["light_mode"] != "rim_only" || varRes["face_mode"] != "sdf_shadow" {
		t.Fatalf("unexpected variant relight metadata: %+v", varRes)
	}
	varSkipped := toStringSet(varRes["skipped_hidden_parts"])
	if !varSkipped[handDefID] || varSkipped[handMicID] {
		t.Fatalf("variant hand=mic skipped_hidden_parts=%v, expected %s skipped and %s visible", varRes["skipped_hidden_parts"], handDefID, handMicID)
	}
	varImg := decodePNGFile(t, varPNG)
	if got := varImg.NRGBAAt(132, 128).A; got == 0 {
		t.Fatal("variant hand=mic should render alternate mic hand")
	}
	if got := varImg.NRGBAAt(28, 128).A; got != 0 {
		t.Fatalf("variant hand=mic should hide default hand, got alpha=%d", got)
	}

	// 3. -include-hidden + per_layer + tuning flags include all 4 parts.
	allDir := filepath.Join(tmp, "normals-all")
	allRes := captureRunJSON(t, "normal-map", "-project", projDir,
		"-profile", "face_sdf", "-mode", "per_layer", "-face-mode", "rim_only",
		"-light-mode", "physical", "-double-shadow-guard", "0.5",
		"-silhouette-weight", "0.8", "-local-relief", "0.25", "-rim-strength", "0.35",
		"-include-hidden", "-out", allDir)
	if allRes["mode"] != "per_layer" || allRes["face_mode"] != "rim_only" || allRes["light_mode"] != "physical" || int(allRes["part_count"].(float64)) != 4 {
		t.Fatalf("unexpected -include-hidden normal-map result: %+v", allRes)
	}
	if len(toStringSet(allRes["skipped_hidden_parts"])) != 0 {
		t.Fatalf("expected 0 skipped parts with -include-hidden, got %v", allRes["skipped_hidden_parts"])
	}
}
