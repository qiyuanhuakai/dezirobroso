package inoverify

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func intPtr(v int) *int { return &v }

func makePNGBytes(t *testing.T, w, h int, fill color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, fill)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeZipReader(t *testing.T, files map[string][]byte) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return zr
}

func makeSampleINP(t *testing.T, tex []byte, bindings []map[string]any, stageZoom int) ([]byte, map[string]any) {
	t.Helper()
	if tex == nil {
		tex = makePNGBytes(t, 100, 120, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	}
	partNode := map[string]any{
		"uuid":      uint32(10),
		"name":      "body",
		"type":      "Part",
		"enabled":   true,
		"zsort":     0,
		"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"textures":  []uint32{0},
		"mesh": map[string]any{
			"verts":   []float64{-50, -60, 50, -60, 50, 60, -50, 60},
			"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
			"indices": []int{0, 1, 2, 0, 2, 3},
			"origin":  []float64{0, 0},
		},
	}
	innerRoot := map[string]any{
		"uuid":      uint32(1),
		"name":      "Root",
		"type":      "Node",
		"enabled":   true,
		"zsort":     0,
		"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"children":  []any{partNode},
	}
	root := innerRoot
	if stageZoom != 1 {
		root = map[string]any{
			"uuid":      uint32(99),
			"name":      "Session Stage",
			"type":      "Node",
			"enabled":   true,
			"zsort":     0,
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{float64(stageZoom), float64(stageZoom)}},
			"children":  []any{innerRoot},
		}
	}
	doc := &Document{
		Payload: map[string]any{
			"meta":  map[string]any{"name": "TestModel", "version": "v0.8.6", "thumbnailId": NoTexture},
			"nodes": root,
			"param": []any{
				map[string]any{
					"uuid":        uint32(100),
					"name":        "Tilt",
					"is_vec2":     false,
					"min":         []float64{-1, 0},
					"max":         []float64{1, 1},
					"defaults":    []float64{0, 0},
					"axis_points": []any{[]float64{0, 0.5, 1}, []float64{0}},
					"bindings": []any{
						map[string]any{
							"node":             uint32(10),
							"param_name":       "transform.r.z",
							"isSet":            []any{[]any{true}, []any{true}, []any{true}},
							"interpolate_mode": "Linear",
							"values":           []any{[]any{-0.2}, []any{0.0}, []any{0.2}},
						},
					},
				},
			},
		},
		Textures: []Texture{{Format: TextureFormatPNG, Data: tex}},
	}
	if len(bindings) > 0 {
		b, err := json.Marshal(bindings)
		if err != nil {
			t.Fatal(err)
		}
		doc.ExtSections = []ExtSection{{Name: SessionBindings, Data: b}}
	}
	raw, err := EncodeINP(doc)
	if err != nil {
		t.Fatal(err)
	}
	details := map[string]any{
		"canvas_px":    []int{400, 600},
		"raster_scale": 1,
		"stage_zoom":   stageZoom,
		"parts": []any{
			map[string]any{
				"part_id":             "body",
				"node_id":             uint32(10),
				"texture_bounds_xywh": []int{150, 240, 100, 120},
			},
		},
	}
	return raw, details
}

// --- Mirrors pilot/test_inochi_obs.py ---

func TestCaptureSizesExistingBundle(t *testing.T) {
	manifest := map[string]any{
		"model_details": map[string]any{"canvas_px": []int{2048, 3072}, "raster_scale": 2, "stage_zoom": 2},
		"obs_scene":     map[string]any{"session_size": []int{1800, 3200}, "obs_size": []int{2560, 1440}},
	}
	ss, osz, err := CaptureSizes(manifest, nil, nil)
	if err != nil || ss != [2]int{1800, 3200} || osz != [2]int{2560, 1440} {
		t.Fatalf("got (%v, %v, %v)", ss, osz, err)
	}
	expSS := [2]int{2000, 3200}
	ss, osz, err = CaptureSizes(manifest, &expSS, nil)
	if err != nil || ss != [2]int{2000, 3200} || osz != [2]int{2560, 1440} {
		t.Fatalf("got (%v, %v, %v)", ss, osz, err)
	}
	expOS := [2]int{1920, 1080}
	ss, osz, err = CaptureSizes(manifest, nil, &expOS)
	if err != nil || ss != [2]int{1800, 3200} || osz != [2]int{1920, 1080} {
		t.Fatalf("got (%v, %v, %v)", ss, osz, err)
	}
}

func TestCaptureSizesNewHDBundle(t *testing.T) {
	manifest := map[string]any{
		"model_details": map[string]any{"canvas_px": []int{2048, 3072}, "raster_scale": 2, "stage_zoom": 2},
	}
	ss, osz, err := CaptureSizes(manifest, nil, nil)
	if err != nil || ss != [2]int{2176, 3200} || osz != [2]int{2560, 1440} {
		t.Fatalf("got (%v, %v, %v)", ss, osz, err)
	}
}

func TestCaptureSizesLegacyBundle(t *testing.T) {
	manifest := map[string]any{
		"model_details": map[string]any{"canvas_px": []int{1024, 1536}},
	}
	ss, osz, err := CaptureSizes(manifest, nil, nil)
	if err != nil || ss != [2]int{1000, 940} || osz != [2]int{1280, 720} {
		t.Fatalf("got (%v, %v, %v)", ss, osz, err)
	}
}

func TestModelBoundsAndRestoreCreatorStage(t *testing.T) {
	raw, details := makeSampleINP(t, nil, nil, 2)
	doc, err := ParseINP(raw)
	if err != nil {
		t.Fatal(err)
	}
	bounds, err := ModelBounds(doc, details)
	if err != nil {
		t.Fatal(err)
	}
	want := [4]float64{150, 240, 250, 360}
	if bounds != want {
		t.Fatalf("bounds = %v, want %v", bounds, want)
	}

	edited, err := ParseINP(raw)
	if err != nil {
		t.Fatal(err)
	}
	edited.Root()["transform"] = transformMap([3]float64{0, 0, 0}, [3]float64{0, 0, 0}, [2]float64{1, 1})
	changed, err := RestoreCreatorStage(doc, edited, details)
	if err != nil || !changed {
		t.Fatalf("RestoreCreatorStage = (%v, %v), want (true, nil)", changed, err)
	}
	changedAgain, err := RestoreCreatorStage(doc, edited, details)
	if err != nil || changedAgain {
		t.Fatalf("second RestoreCreatorStage = (%v, %v), want (false, nil)", changedAgain, err)
	}
}

func TestBuildOBSCollectionAndUUID5(t *testing.T) {
	raw, details := makeSampleINP(t, nil, nil, 1)
	doc, err := ParseINP(raw)
	if err != nil {
		t.Fatal(err)
	}
	bounds, err := ModelBounds(doc, details)
	if err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"title":         "Peach",
		"model_sha256":  doc.SHA256,
		"model_details": details,
	}
	coll, placements, err := BuildOBSCollection(manifest, bounds, 300, [2]int{1000, 940}, [2]int{1280, 720}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if coll["name"] != "Peach · 直播" || coll["version"] != 2 || coll["current_scene"] != "半身聊天" {
		t.Fatalf("unexpected collection metadata: %v", coll)
	}
	if len(placements) != 2 {
		t.Fatalf("expected 2 placements, got %d", len(placements))
	}
	sources := coll["sources"].([]any)
	avatar := sources[0].(map[string]any)
	wantUUID := uuid5URL("dezirobroso/obs/" + doc.SHA256 + "/Peach · 直播/Inochi Session · Spout2")
	if avatar["uuid"] != wantUUID {
		t.Fatalf("uuid = %v, want %v", avatar["uuid"], wantUUID)
	}
	if avatar["prev_ver"] != OBS33_0_1 {
		t.Fatalf("prev_ver = %v, want %d", avatar["prev_ver"], OBS33_0_1)
	}
}

// --- Mirrors pilot/test_inochi_portable.py ---

func TestPortableSetupLauncherVersions(t *testing.T) {
	ss := [2]int{1800, 3200}
	osz := [2]int{2560, 1440}
	scene := map[string]any{"session_size": ss, "obs_size": osz}

	// Verify embedded scripts match disk files (normalized LF).
	for ver, file := range map[int]string{1: "start_inochi_session.ps1", 2: "start_inochi_session_v2.ps1"} {
		disk, err := os.ReadFile(filepath.Join("..", "..", "pilot", file))
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		got, _ := launcherBytes(ver)
		normDisk := strings.ReplaceAll(string(disk), "\r\n", "\n")
		if string(got) != normDisk {
			t.Fatalf("embedded launcher v%d differs from pilot/%s", ver, file)
		}
	}

	legacy, legacyFiles, err := PortableSetupFiles(ss, osz, "vmc", intPtr(39549), intPtr(1), DefaultOBSFPS)
	if err != nil {
		t.Fatal(err)
	}
	current, currentFiles, err := PortableSetupFiles(ss, osz, "vmc", intPtr(39549), nil, DefaultOBSFPS)
	if err != nil {
		t.Fatal(err)
	}
	if current["version"] != 2 {
		t.Fatalf("current version = %v, want 2", current["version"])
	}
	if ok, err := VerifyPortableSetup(makeZipReader(t, legacyFiles), map[string]any{"portable_setup": legacy, "obs_scene": scene}); err != nil || !ok {
		t.Fatalf("verify legacy = (%v, %v)", ok, err)
	}
	if ok, err := VerifyPortableSetup(makeZipReader(t, currentFiles), map[string]any{"portable_setup": current, "obs_scene": scene}); err != nil || !ok {
		t.Fatalf("verify current = (%v, %v)", ok, err)
	}
	tampered := make(map[string][]byte, len(currentFiles))
	for k, v := range currentFiles {
		tampered[k] = v
	}
	tampered[Launcher] = legacyFiles[Launcher]
	if _, err := VerifyPortableSetup(makeZipReader(t, tampered), map[string]any{"portable_setup": current, "obs_scene": scene}); err == nil || !strings.Contains(err.Error(), "Start Session") {
		t.Fatalf("expected Start Session error, got %v", err)
	}
	badVer := map[string]any{"version": true, "tracker": "vmc", "port": 39549, "sha256": current["sha256"]}
	if _, err := VerifyPortableSetup(makeZipReader(t, currentFiles), map[string]any{"portable_setup": badVer, "obs_scene": scene}); err == nil || !strings.Contains(err.Error(), "unsupported version") {
		t.Fatalf("expected unsupported version error, got %v", err)
	}
}

func TestPortableSetupLowerFrameRate(t *testing.T) {
	ss := [2]int{1800, 3200}
	osz := [2]int{2560, 1440}
	scene := map[string]any{"session_size": ss, "obs_size": osz}

	record, files, err := PortableSetupFiles(ss, osz, "vmc", intPtr(39549), nil, 30)
	if err != nil {
		t.Fatal(err)
	}
	if record["version"] != 3 || record["fps"] != 30 {
		t.Fatalf("got version=%v fps=%v, want 3/30", record["version"], record["fps"])
	}
	profile := OBSProfile + "/basic.ini"
	if !bytes.Contains(files[profile], []byte("FPSNum=30\n")) {
		t.Fatalf("basic.ini missing FPSNum=30")
	}
	if ok, err := VerifyPortableSetup(makeZipReader(t, files), map[string]any{"portable_setup": record, "obs_scene": scene}); err != nil || !ok {
		t.Fatalf("verify 30fps = (%v, %v)", ok, err)
	}
	tampered := make(map[string][]byte, len(files))
	for k, v := range files {
		tampered[k] = v
	}
	tampered[profile] = bytes.ReplaceAll(files[profile], []byte("FPSNum=30"), []byte("FPSNum=60"))
	if _, err := VerifyPortableSetup(makeZipReader(t, tampered), map[string]any{"portable_setup": record, "obs_scene": scene}); err == nil || !strings.Contains(err.Error(), "OBS Profile") {
		t.Fatalf("expected OBS Profile error, got %v", err)
	}
	if _, _, err := PortableSetupFiles(ss, osz, "vmc", intPtr(39549), intPtr(2), 30); err == nil || !strings.Contains(err.Error(), "requires 60 FPS") {
		t.Fatalf("expected requires 60 FPS error, got %v", err)
	}
}

// --- Mirrors pilot/test_inochi_retarget.py ---

func sampleRig() map[string]any {
	return map[string]any{
		"parameters": []any{
			map[string]any{
				"name": "Tilt",
				"keys": []any{-1, 0, 1},
				"channels": []any{
					map[string]any{"part_id": "head", "property": "rotate_z", "values": []any{-0.2, 0, 0.2}},
					map[string]any{"part_id": "old-comb", "property": "opacity", "values": []any{1, 1, 1}},
				},
				"tracking": map[string]any{"source": "Head", "kind": "bone_roll", "input_range": []any{-25, 25}},
			},
			map[string]any{
				"name": "Swing",
				"translations": []any{
					map[string]any{"part_id": "old-comb", "at_negative_xy_px": []any{-2, 0}, "at_positive_xy_px": []any{3, 0}},
				},
			},
			map[string]any{
				"name": "Fabric",
				"keys": []any{0, 1},
				"deformations": []any{
					map[string]any{
						"part_id": "old-comb",
						"offsets_xy_px": []any{
							[]any{[]any{0, 0}, []any{0, 0}, []any{0, 0}, []any{0, 0}},
							[]any{[]any{0, 0}, []any{0, 0}, []any{1, 0}, []any{1, 0}},
						},
					},
				},
			},
		},
		"meshes":       map[string]any{"old-comb": map[string]any{"rows": 2, "columns": 2}},
		"pivots_xy_px": map[string]any{"old-comb": []any{430, 150}},
		"groups": []any{
			map[string]any{"id": "head", "name": "Head", "part_ids": []any{"face", "old-comb"}, "pivot_xy_px": []any{512, 250}},
		},
	}
}

func TestRetargetRigPreservesCurvesAndTracking(t *testing.T) {
	rig := sampleRig()
	expected := cloneAny(rig).(map[string]any)
	params := expected["parameters"].([]any)
	params[0].(map[string]any)["channels"].([]any)[1].(map[string]any)["part_id"] = "new-comb"
	params[1].(map[string]any)["translations"].([]any)[0].(map[string]any)["part_id"] = "new-comb"
	params[2].(map[string]any)["deformations"].([]any)[0].(map[string]any)["part_id"] = "new-comb"
	expected["meshes"] = map[string]any{"new-comb": map[string]any{"rows": 2, "columns": 2}}
	expected["pivots_xy_px"] = map[string]any{"new-comb": []any{430, 150}}
	expected["groups"].([]any)[0].(map[string]any)["part_ids"].([]any)[1] = "new-comb"

	if _, err := RetargetRig(rig, map[string]string{"old-comb": "new-comb"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rig, expected) {
		t.Fatalf("retargeted rig mismatch:\ngot:  %#v\nwant: %#v", rig, expected)
	}
}

func TestRetargetRigRejectsCollisionsWithoutMutating(t *testing.T) {
	rig := sampleRig()
	original := cloneAny(rig)
	for _, dest := range []string{"face", "head", "root"} {
		if _, err := RetargetRig(rig, map[string]string{"old-comb": dest}); err == nil {
			t.Fatalf("expected collision error for destination %q", dest)
		}
		if !reflect.DeepEqual(rig, original) {
			t.Fatalf("rig mutated on rejected retarget to %q", dest)
		}
	}
}

// --- Mirrors pilot/test_inochi_creator_atlas.py ---

func makeAtlasDoc(t *testing.T, img *image.NRGBA, meta map[string]any, extraPart map[string]any) *Document {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	children := []any{
		map[string]any{
			"type":     "Part",
			"textures": []any{uint32(0), NoTexture, NoTexture},
			"mesh":     map[string]any{"uvs": []any{0.0625, 0.0625, 0.0625, 0.4375, 0.25, 0.0625, 0.25, 0.4375}},
		},
		map[string]any{
			"type":     "Part",
			"textures": []any{uint32(0), NoTexture, NoTexture},
			"mesh":     map[string]any{"uvs": []any{0.0625, 0.0625, 0.0625, 0.4375, 0.5, 0.0625, 0.5, 0.4375}},
		},
	}
	if extraPart != nil {
		children = append(children, extraPart)
	}
	if meta == nil {
		meta = map[string]any{}
	}
	return &Document{
		Payload: map[string]any{
			"meta":  meta,
			"nodes": map[string]any{"type": "Node", "children": children},
		},
		Textures: []Texture{{Format: TextureFormatPNG, Data: buf.Bytes()}},
	}
}

func makeTestAtlas() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 16; y < 112; y++ {
		for x := 16; x < 128; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 50, G: 40, B: 30, A: 255})
		}
	}
	return img
}

func TestCompactCreatorAtlasesTrimEdges(t *testing.T) {
	atlas := makeTestAtlas()
	doc := makeAtlasDoc(t, atlas, nil, nil)
	children := doc.Root()["children"].([]any)
	origUVs := make([][]float64, 2)
	for i := range 2 {
		uvs, _ := asFloat64Slice(children[i].(map[string]any)["mesh"].(map[string]any)["uvs"])
		origUVs[i] = uvs
	}
	changes, err := CompactCreatorAtlases(doc)
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{{"index": 0, "before_px": []int{256, 256}, "after_px": []int{192, 128}}}
	if !reflect.DeepEqual(changes, want) {
		t.Fatalf("changes = %#v, want %#v", changes, want)
	}
	trimmedImg, err := png.Decode(bytes.NewReader(doc.Textures[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	trimmed := toNRGBA(trimmedImg)
	if trimmed.Bounds().Dx() != 192 || trimmed.Bounds().Dy() != 128 {
		t.Fatalf("trimmed size = %v", trimmed.Bounds())
	}
	for y := range 128 {
		for x := range 192 {
			if trimmed.NRGBAAt(x, y) != atlas.NRGBAAt(x, y) {
				t.Fatalf("pixel mismatch at (%d,%d)", x, y)
			}
		}
	}
	for i := range 2 {
		uvs, _ := asFloat64Slice(children[i].(map[string]any)["mesh"].(map[string]any)["uvs"])
		for j, v := range uvs {
			dim := 192.0
			if j%2 == 1 {
				dim = 128.0
			}
			if !isClose(v*dim, origUVs[i][j]*256.0, 1e-6, 1e-6) {
				t.Fatalf("uv[%d][%d] remap mismatch", i, j)
			}
		}
	}
}

func TestCompactCreatorAtlasesKeepsPixelsOutsideMesh(t *testing.T) {
	atlas := makeTestAtlas()
	atlas.SetNRGBA(240, 16, color.NRGBA{R: 50, G: 20, B: 10, A: 0})
	doc := makeAtlasDoc(t, atlas, nil, nil)
	orig := doc.Textures[0].Data
	changes, err := CompactCreatorAtlases(doc)
	if err != nil || len(changes) != 0 {
		t.Fatalf("got (%v, %v), want empty", changes, err)
	}
	if !bytes.Equal(doc.Textures[0].Data, orig) {
		t.Fatal("texture was modified")
	}
}

func TestCompactCreatorAtlasesSkipsThumbnail(t *testing.T) {
	doc := makeAtlasDoc(t, makeTestAtlas(), map[string]any{"thumbnailId": uint32(0)}, nil)
	changes, err := CompactCreatorAtlases(doc)
	if err != nil || len(changes) != 0 {
		t.Fatalf("got (%v, %v), want empty", changes, err)
	}
}

func TestCompactCreatorAtlasesSkipsMaterialMap(t *testing.T) {
	extra := map[string]any{
		"type":     "Part",
		"textures": []any{uint32(1), uint32(0), NoTexture},
		"mesh":     map[string]any{},
	}
	doc := makeAtlasDoc(t, makeTestAtlas(), nil, extra)
	changes, err := CompactCreatorAtlases(doc)
	if err != nil || len(changes) != 0 {
		t.Fatalf("got (%v, %v), want empty", changes, err)
	}
}

// --- Mirrors pilot/test_openseeface_calibration.py ---

func TestRecenterRigInvertedAsymmetricRange(t *testing.T) {
	pose := map[string]any{
		"name":     "Yaw",
		"keys":     []any{0, 0.3, 2},
		"default":  0.3,
		"tracking": map[string]any{"source": "Head", "kind": "bone_yaw", "input_range": []any{-5, 15}, "inverse": true},
	}
	blink := map[string]any{
		"name":     "Blink",
		"tracking": map[string]any{"source": "ftEyeBlinkLeft", "input_range": []any{0, 1}},
	}
	updated, changes, err := RecenterRig(map[string]any{"parameters": []any{pose, blink}}, [3]float64{0, 0, 13})
	if err != nil {
		t.Fatal(err)
	}
	gotRange := updated["parameters"].([]any)[0].(map[string]any)["tracking"].(map[string]any)["input_range"].([]any)
	if !isClose(gotRange[0].(float64), -4, 0, 1e-9) || !isClose(gotRange[1].(float64), 16, 0, 1e-9) {
		t.Fatalf("updated input_range = %v, want [-4, 16]", gotRange)
	}
	if !reflect.DeepEqual(updated["parameters"].([]any)[1], blink) {
		t.Fatalf("blink parameter changed")
	}
	if !jsonEqualNormalized(pose["tracking"].(map[string]any)["input_range"], []any{-5, 15}) {
		t.Fatalf("original pose mutated")
	}
	if !jsonEqualNormalized(changes[0]["previous_input_range"], []any{-5, 15}) {
		t.Fatalf("previous_input_range = %v, want [-5, 15]", changes[0]["previous_input_range"])
	}
}

func TestMeasureNeutralCSV(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("\xEF\xBB\xBFFrame,FaceID,Success3D,RotationQuat.X,RotationQuat.Y,RotationQuat.Z,RotationQuat.W\n")
	for i := range 15 {
		fmt.Fprintf(&sb, "%d,0,True,0,0,0,1\n", i)
	}
	res, err := MeasureNeutralBytes([]byte(sb.String()), 12, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res["samples"] != 12 || res["first_frame"] != 0 || res["last_frame"] != 11 {
		t.Fatalf("unexpected measurement: %#v", res)
	}
}

// --- INP verification (good + corrupted) ---

func TestVerifyINPGoodAndCorrupted(t *testing.T) {
	bindings := []map[string]any{
		{
			"name":        "Tilt",
			"sourceName":  "Head",
			"sourceType":  "BoneRotRoll",
			"bindingType": "RatioBinding",
			"param":       uint32(100),
			"inRange":     []float64{-25, 25},
			"outRange":    []float64{-1, 1},
			"inverse":     false,
			"dampenLevel": 0,
		},
	}
	raw, _ := makeSampleINP(t, nil, bindings, 1)
	report, err := VerifyINPBytes(raw)
	if err != nil {
		t.Fatalf("valid INP failed: %v", err)
	}
	if report["valid"] != true || report["part_count"] != 1 || report["texture_count"] != 1 || report["parameter_count"] != 1 {
		t.Fatalf("unexpected report: %#v", report)
	}

	// Bad signature.
	badSig := append([]byte(nil), raw...)
	badSig[0] = 'X'
	if _, err := VerifyINPBytes(badSig); err == nil {
		t.Fatal("expected error for corrupted signature")
	}

	// Truncated blob.
	if _, err := VerifyINPBytes(raw[:len(raw)-5]); err == nil {
		t.Fatal("expected error for truncated INP")
	}

	// Trailing bytes.
	trailing := append(append([]byte(nil), raw...), 0xDE, 0xAD)
	if _, err := VerifyINPBytes(trailing); err == nil {
		t.Fatal("expected error for trailing bytes")
	}

	// Corrupt PNG texture payload (structurally valid container, invalid image).
	badPNG, _ := makeSampleINP(t, []byte("not-a-png-at-all"), nil, 1)
	badReport, err := VerifyINPBytes(badPNG)
	if err != nil {
		t.Fatalf("expected structural report for bad PNG, got err: %v", err)
	}
	if badReport["valid"] != false {
		t.Fatalf("expected valid=false for bad PNG, got %#v", badReport)
	}

	// Duplicate node UUID reported in errors.
	dupDoc, _ := ParseINP(raw)
	dupDoc.Root()["children"] = append(dupDoc.Root()["children"].([]any), cloneAny(dupDoc.Root()["children"].([]any)[0]))
	dupRaw, _ := EncodeINP(dupDoc)
	dupReport, err := VerifyINPBytes(dupRaw)
	if err != nil {
		t.Fatalf("unexpected parse err for dup node: %v", err)
	}
	if dupReport["valid"] != false {
		t.Fatalf("expected valid=false for duplicate node UUID")
	}
}

// --- Stream bundle, tracking, OBS, cloth verification ---

func TestStreamBundleRoundTrip(t *testing.T) {
	bindings := []map[string]any{
		{
			"name":        "Tilt",
			"sourceName":  "Head",
			"sourceType":  "BoneRotRoll",
			"bindingType": "RatioBinding",
			"param":       uint32(100),
			"inRange":     []float64{-25, 25},
			"outRange":    []float64{-1, 1},
			"inverse":     false,
			"dampenLevel": 0,
		},
	}
	modelBytes, details := makeSampleINP(t, nil, bindings, 1)
	doc, err := ParseINP(modelBytes)
	if err != nil {
		t.Fatal(err)
	}
	bounds, err := ModelBounds(doc, details)
	if err != nil {
		t.Fatal(err)
	}
	modelSum := sha256.Sum256(modelBytes)
	modelSHA := hex.EncodeToString(modelSum[:])
	manifest := map[string]any{
		"schema":        StreamBundleSchema,
		"title":         "Demo",
		"model":         "model.inp",
		"model_sha256":  modelSHA,
		"model_details": details,
		"tracking": []any{
			map[string]any{
				"parameter":   "Tilt",
				"source":      "Head",
				"kind":        "bone_roll",
				"input_range": []any{-25, 25},
			},
		},
	}
	coll, _, err := BuildOBSCollection(manifest, bounds, 300, [2]int{1000, 940}, [2]int{1280, 720}, "Demo · 直播", "Inochi Session")
	if err != nil {
		t.Fatal(err)
	}
	sceneBytes, err := json.Marshal(coll)
	if err != nil {
		t.Fatal(err)
	}
	sceneSum := sha256.Sum256(sceneBytes)
	manifest["obs_scene"] = map[string]any{
		"file":         OBSSceneFilename,
		"sha256":       hex.EncodeToString(sceneSum[:]),
		"waist_y":      300,
		"session_size": []int{1000, 940},
		"obs_size":     []int{1280, 720},
		"name":         "Demo · 直播",
		"sender":       "Inochi Session",
	}
	setupEntry, setupFiles, err := PortableSetupFiles([2]int{1000, 940}, [2]int{1280, 720}, "vmc", intPtr(39549), nil, DefaultOBSFPS)
	if err != nil {
		t.Fatal(err)
	}
	manifest["portable_setup"] = setupEntry
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	bundlePath := filepath.Join(t.TempDir(), "bundle.zip")
	f, err := os.Create(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	entries := map[string][]byte{
		"manifest.json":  manifestBytes,
		"model.inp":      modelBytes,
		OBSSceneFilename: sceneBytes,
	}
	for k, v := range setupFiles {
		entries[k] = v
	}
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	res, err := VerifyStreamBundle(VerifyBundleOptions{Path: bundlePath})
	if err != nil {
		t.Fatalf("VerifyStreamBundle failed: %v", err)
	}
	if res["manifest_verified"] != true || res["obs_scene_verified"] != true ||
		res["portable_setup_verified"] != true || res["verified_tracking_bindings"] != 1 {
		t.Fatalf("unexpected bundle result: %#v", res)
	}
}

func TestClothPortsAndModelVerification(t *testing.T) {
	inP, sessP, err := ClothPorts(nil, nil)
	if err != nil || inP != 39550 || sessP != 39549 {
		t.Fatalf("ClothPorts = (%d, %d, %v)", inP, sessP, err)
	}
	if _, _, err := ClothPorts(intPtr(39549), intPtr(39549)); err == nil {
		t.Fatal("expected error for identical cloth ports")
	}
	script := ClothLauncherScript(39550, 39549)
	if !bytes.Contains(script, []byte("-input-port 39550 -session-port 39549")) {
		t.Fatal("unexpected launcher script")
	}

	// Build a minimal valid cloth parameter and verify deformation + model binding.
	makeParam := func(uuid uint32, name string, axis int) map[string]any {
		frames := make([]any, 3)
		for k, amt := range [3]float64{-10, 0, 10} {
			verts := make([]any, 4)
			for i := range 4 {
				pair := []any{0.0, 0.0}
				if i == 2 {
					pair[axis] = amt
				}
				verts[i] = pair
			}
			frames[k] = []any{verts}
		}
		return map[string]any{
			"uuid":        uuid,
			"name":        name,
			"is_vec2":     false,
			"min":         []any{-1, 0},
			"max":         []any{1, 1},
			"defaults":    []any{0, 0},
			"axis_points": []any{[]any{0, 0.5, 1}, []any{0}},
			"bindings": []any{
				map[string]any{
					"node":       uint32(10),
					"param_name": "deform",
					"isSet":      []any{[]any{true}, []any{true}, []any{true}},
					"values":     frames,
				},
			},
		}
	}
	px := makeParam(200, "drCloth0_x", 0)
	py := makeParam(201, "drCloth0_y", 1)
	bBytes, _ := json.Marshal([]map[string]any{
		{"name": "drCloth0_x", "sourceName": "drCloth0_x", "sourceType": "Blendshape", "bindingType": "RatioBinding", "param": 200, "inRange": []int{0, 1}, "outRange": []int{-1, 1}, "inverse": false},
		{"name": "drCloth0_y", "sourceName": "drCloth0_y", "sourceType": "Blendshape", "bindingType": "RatioBinding", "param": 201, "inRange": []int{0, 1}, "outRange": []int{-1, 1}, "inverse": false},
	})
	doc := &Document{
		Payload:     map[string]any{"param": []any{px, py}},
		ExtSections: []ExtSection{{Name: SessionBindings, Data: bBytes}},
	}
	manifest := map[string]any{
		"model_details": map[string]any{
			"raster_scale": 1,
			"parts": []any{
				map[string]any{
					"part_id":             "ribbon",
					"node_id":             uint32(10),
					"grid":                map[string]any{"columns": 2, "rows": 2},
					"texture_bounds_xywh": []int{0, 0, 64, 128},
				},
			},
		},
	}
	pieces := []map[string]any{
		{
			"part_id":         "ribbon",
			"columns":         2,
			"rows":            2,
			"texture_size_px": []int{64, 128},
			"max_offset_px":   10,
			"vertices": []any{
				map[string]any{"index": 2, "x": "drCloth0_x", "y": "drCloth0_y"},
			},
		},
	}
	n, err := VerifyClothModel(doc, manifest, pieces)
	if err != nil || n != 2 {
		t.Fatalf("VerifyClothModel = (%d, %v), want (2, nil)", n, err)
	}
}

func TestCompareTextureAndTGA(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "src.png")
	srcPNG := makePNGBytes(t, 16, 16, color.NRGBA{R: 120, G: 80, B: 40, A: 255})
	if err := os.WriteFile(srcPath, srcPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := CompareTexture(srcPath, srcPNG, [4]int{0, 0, 16, 16})
	if err != nil || res["status"] != "matched" {
		t.Fatalf("CompareTexture matched = (%#v, %v)", res, err)
	}
	diffPNG := makePNGBytes(t, 16, 16, color.NRGBA{R: 121, G: 80, B: 40, A: 255})
	res, err = CompareTexture(srcPath, diffPNG, [4]int{0, 0, 16, 16})
	if err != nil || res["status"] != "pixel_mismatch" || res["differing_pixels"] != 256 {
		t.Fatalf("CompareTexture diff = (%#v, %v)", res, err)
	}

	// TGA RLE round-trip.
	orig := image.NewNRGBA(image.Rect(0, 0, 32, 24))
	orig.SetNRGBA(5, 7, color.NRGBA{R: 12, G: 34, B: 56, A: 200})
	var buf bytes.Buffer
	if err := encodeTGARLE(&buf, orig); err != nil {
		t.Fatal(err)
	}
	dec, err := decodeTGA(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if dec.NRGBAAt(5, 7) != orig.NRGBAAt(5, 7) {
		t.Fatalf("TGA round-trip mismatch: got %v want %v", dec.NRGBAAt(5, 7), orig.NRGBAAt(5, 7))
	}
}

func TestPyParityFixtures(t *testing.T) {
	fixturePath := filepath.Join("..", "pyparity", "testdata", "inochi_helpers.json")
	raw, err := os.ReadFile(fixturePath)
	if os.IsNotExist(err) {
		t.Skip("internal/pyparity/testdata/inochi_helpers.json not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Input    map[string]any `json:"input"`
		Expected map[string]any `json:"expected"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&fx); err != nil {
		t.Fatal(err)
	}

	// 1. model_bounds
	mbIn := fx.Input["model_bounds"].(map[string]any)
	mbDoc := &Document{Payload: map[string]any{"nodes": mbIn["root"]}}
	gotBounds, err := ModelBounds(mbDoc, mbIn["details"].(map[string]any))
	if err != nil {
		t.Fatalf("model_bounds: %v", err)
	}
	wantBounds, _ := asFloatQuad(fx.Expected["model_bounds"])
	if gotBounds != wantBounds {
		t.Fatalf("model_bounds = %v, want %v", gotBounds, wantBounds)
	}

	// 2. build_collection (exact UUID5, placements, and JSON tree parity!)
	bcIn := fx.Input["build_collection"].(map[string]any)
	bcBounds, _ := asFloatQuad(bcIn["bounds"])
	bcWaist, _ := strictInt(bcIn["waist_y"])
	bcSS, _ := asIntPair(bcIn["session_size"])
	bcOut, _ := asIntPair(bcIn["output"])
	gotColl, gotPl, err := BuildOBSCollection(bcIn["manifest"].(map[string]any), bcBounds, bcWaist, bcSS, bcOut, "", "")
	if err != nil {
		t.Fatalf("build_collection: %v", err)
	}
	bcExp := fx.Expected["build_collection"].(map[string]any)
	if !jsonEqualNormalized(gotColl, bcExp["collection"]) {
		t.Fatalf("build_collection.collection mismatch:\ngot:  %v\nwant: %v", gotColl, bcExp["collection"])
	}
	if !jsonEqualNormalized(gotPl, bcExp["placements"]) {
		t.Fatalf("build_collection.placements mismatch:\ngot:  %v\nwant: %v", gotPl, bcExp["placements"])
	}

	// 3. capture_sizes
	csIn := fx.Input["capture_sizes"].(map[string]any)
	csExp := fx.Expected["capture_sizes"].(map[string]any)
	for _, key := range []string{"hd", "legacy", "saved"} {
		ss, osz, err := CaptureSizes(csIn[key].(map[string]any), nil, nil)
		if err != nil {
			t.Fatalf("capture_sizes[%s]: %v", key, err)
		}
		gotPair := []any{ss, osz}
		if !jsonEqualNormalized(gotPair, csExp[key]) {
			t.Fatalf("capture_sizes[%s] = %v, want %v", key, gotPair, csExp[key])
		}
	}

	// 4. cloth_ports & cloth_launcher
	inP, sessP, err := ClothPorts(nil, nil)
	if err != nil {
		t.Fatalf("cloth_ports: %v", err)
	}
	if !jsonEqualNormalized([]int{inP, sessP}, fx.Expected["cloth_ports"]) {
		t.Fatalf("cloth_ports = [%d %d], want %v", inP, sessP, fx.Expected["cloth_ports"])
	}
	if string(ClothLauncherScript(inP, sessP)) != fx.Expected["cloth_launcher"].(string) {
		t.Fatalf("cloth_launcher mismatch")
	}

	// 5. measure_neutral
	mnIn := fx.Input["measure_neutral"].(map[string]any)
	mnSamples, _ := strictInt(mnIn["samples"])
	mnFrom, _ := strictInt(mnIn["from_frame"])
	gotMN, err := MeasureNeutralBytes([]byte(mnIn["csv"].(string)), mnSamples, &mnFrom)
	if err != nil {
		t.Fatalf("measure_neutral: %v", err)
	}
	mnExp := fx.Expected["measure_neutral"].(map[string]any)
	for _, k := range []string{"source_sha256", "first_frame", "last_frame", "samples", "max_deviation_degrees"} {
		if !jsonEqualNormalized(gotMN[k], mnExp[k]) {
			t.Fatalf("measure_neutral[%s] = %v, want %v", k, gotMN[k], mnExp[k])
		}
	}
	gotDeg := gotMN["neutral_degrees_roll_pitch_yaw"].([3]float64)
	wantDeg, _ := asFloatTriple(mnExp["neutral_degrees_roll_pitch_yaw"])
	for i := range 3 {
		if !isClose(gotDeg[i], wantDeg[i], 0, 1e-6) {
			t.Fatalf("measure_neutral.neutral_degrees[%d] = %v, want %v", i, gotDeg[i], wantDeg[i])
		}
	}

	// 6. portable_setup_files (v2 and v3 SHA-256 exact parity!)
	psIn := fx.Input["portable_setup_files"].(map[string]any)
	psSS, _ := asIntPair(psIn["session_size"])
	psOS, _ := asIntPair(psIn["obs_size"])
	psPort, _ := strictInt(psIn["port"])
	psTracker := psIn["tracker"].(string)
	psExp := fx.Expected["portable_setup_files"].(map[string]any)

	v2Rec, v2Files, err := PortableSetupFiles(psSS, psOS, psTracker, &psPort, nil, 60)
	if err != nil {
		t.Fatalf("portable_setup_files v2: %v", err)
	}
	if !jsonEqualNormalized(v2Rec, psExp["v2_record"]) {
		t.Fatalf("v2_record mismatch:\ngot:  %#v\nwant: %#v", v2Rec, psExp["v2_record"])
	}
	if string(v2Files[OBSProfile+"/basic.ini"]) != psExp["v2_obs_ini"].(string) {
		t.Fatalf("v2_obs_ini mismatch")
	}
	if string(v2Files[SessionSettings]) != psExp["v2_session_settings"].(string) {
		t.Fatalf("v2_session_settings mismatch")
	}

	v3Rec, v3Files, err := PortableSetupFiles(psSS, psOS, psTracker, &psPort, nil, 30)
	if err != nil {
		t.Fatalf("portable_setup_files v3: %v", err)
	}
	if !jsonEqualNormalized(v3Rec, psExp["v3_record"]) {
		t.Fatalf("v3_record mismatch:\ngot:  %#v\nwant: %#v", v3Rec, psExp["v3_record"])
	}
	if string(v3Files[OBSProfile+"/basic.ini"]) != psExp["v3_obs_ini"].(string) {
		t.Fatalf("v3_obs_ini mismatch")
	}

	// 7. recenter_rig
	rcIn := fx.Input["recenter_rig"].(map[string]any)
	rcNeutral, _ := asFloatTriple(rcIn["neutral"])
	gotRC, gotChanges, err := RecenterRig(rcIn["rig"].(map[string]any), rcNeutral)
	if err != nil {
		t.Fatalf("recenter_rig: %v", err)
	}
	rcExp := fx.Expected["recenter_rig"].(map[string]any)
	if !jsonEqualNormalized(gotRC, rcExp["rig"]) || !jsonEqualNormalized(gotChanges, rcExp["changes"]) {
		t.Fatalf("recenter_rig mismatch:\ngot:  %v %v\nwant: %v %v", gotRC, gotChanges, rcExp["rig"], rcExp["changes"])
	}

	// 8. retarget_rig
	rtIn := fx.Input["retarget_rig"].(map[string]any)
	partMap := map[string]string{}
	for k, v := range rtIn["part_map"].(map[string]any) {
		partMap[k] = v.(string)
	}
	gotRT, err := RetargetRig(rtIn["rig"].(map[string]any), partMap)
	if err != nil {
		t.Fatalf("retarget_rig: %v", err)
	}
	if !jsonEqualNormalized(gotRT, fx.Expected["retarget_rig"]) {
		t.Fatalf("retarget_rig mismatch")
	}
}

func BenchmarkVerifyINP(b *testing.B) {
	t := &testing.T{}
	tex := makePNGBytes(t, 256, 256, color.NRGBA{R: 128, G: 64, B: 32, A: 255})
	raw, _ := makeSampleINP(t, tex, nil, 1)
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for range b.N {
		report, err := VerifyINPBytes(raw)
		if err != nil || report["valid"] != true {
			b.Fatalf("VerifyINPBytes failed: %v %v", err, report)
		}
	}
}

func BenchmarkVerifyINPFile(b *testing.B) {
	t := &testing.T{}
	raw, _ := makeSampleINP(t, nil, nil, 1)
	path := filepath.Join(b.TempDir(), "bench.inp")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		if _, err := VerifyINP(path); err != nil {
			b.Fatal(err)
		}
	}
}

// Keep math used check clean if needed.
var _ = math.Pi

func TestVerifyINPToolkitSupersetChecks(t *testing.T) {
	raw, _ := makeSampleINP(t, nil, nil, 1)

	// Valid INP exposes round_trip_failures, nodes, textures, ok, valid.
	okRep, err := VerifyINPBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	if okRep["ok"] != true || okRep["valid"] != true {
		t.Fatalf("expected ok=true valid=true, got %#v", okRep)
	}
	rtf, ok := okRep["round_trip_failures"].([]string)
	if !ok || len(rtf) != 0 {
		t.Fatalf("expected empty round_trip_failures, got %#v", okRep["round_trip_failures"])
	}
	if okRep["nodes"] != 2 || okRep["textures"] != 1 {
		t.Fatalf("expected nodes=2 textures=1, got nodes=%v textures=%v", okRep["nodes"], okRep["textures"])
	}

	// Unknown node type, missing transform, mesh without indices on non-Part node,
	// physics without pixelsPerMeter, binding using uuid without node -> warnings (still valid).
	warnDoc, _ := ParseINP(raw)
	warnDoc.Root()["children"] = append(warnDoc.Root()["children"].([]any), map[string]any{
		"uuid": uint32(77),
		"name": "Custom",
		"type": "CustomWidget",
		"mesh": map[string]any{
			"verts": []float64{0, 0, 1, 0, 0, 1},
			"uvs":   []float64{0, 0, 1, 0, 0, 1},
		},
	})
	warnDoc.Payload["physics"] = map[string]any{}
	params := warnDoc.Payload["param"].([]any)
	p0 := params[0].(map[string]any)
	p0["bindings"] = append(p0["bindings"].([]any), map[string]any{
		"uuid":       uint32(99999),
		"param_name": "zSort",
	})
	warnRaw, _ := EncodeINP(warnDoc)
	warnRep, err := VerifyINPBytes(warnRaw)
	if err != nil {
		t.Fatal(err)
	}
	if warnRep["ok"] != true {
		t.Fatalf("expected warnings only (ok=true), got errs=%v", warnRep["errors"])
	}
	warns := strings.Join(warnRep["warnings"].([]string), "\n")
	for _, want := range []string{"unknown node type", "no transform", "without 'indices'", "pixelsPerMeter", "binds to uuid 99999"} {
		if !strings.Contains(warns, want) {
			t.Errorf("missing expected warning containing %q in:\n%s", want, warns)
		}
	}

	// Errors: bad mesh on non-Part, non-object transform, missing Part textures,
	// bad blend_mode, bad mask_mode, bad masked_by, non-array param.points, non-object physics.
	errDoc, _ := ParseINP(raw)
	children := errDoc.Root()["children"].([]any)
	part := children[0].(map[string]any)
	delete(part, "textures")
	part["blend_mode"] = 123
	part["mask_mode"] = "InvalidMode"
	part["masked_by"] = []any{"not-a-uuid"}
	errDoc.Root()["children"] = append(children, map[string]any{
		"uuid":      uint32(88),
		"name":      "BadMeshGroup",
		"type":      "MeshGroup",
		"transform": "not-an-object",
		"mesh": map[string]any{
			"verts": []float64{0, 0, 1}, // odd length
		},
	})
	errDoc.Payload["physics"] = "not-an-object"
	ep0 := errDoc.Payload["param"].([]any)[0].(map[string]any)
	ep0["points"] = "not-an-array"
	errRaw, _ := EncodeINP(errDoc)
	errRep, err := VerifyINPBytes(errRaw)
	if err != nil {
		t.Fatal(err)
	}
	if errRep["ok"] != false || errRep["valid"] != false {
		t.Fatalf("expected ok=false valid=false, got %#v", errRep)
	}
	errs := strings.Join(errRep["errors"].([]string), "\n")
	for _, want := range []string{
		"without 'textures'",
		"'blend_mode' must be a string",
		"bad mask_mode",
		"'masked_by'[0] must be a uuid",
		"transform must be an object",
		"mesh.verts must have even length",
		"physics must be an object",
		"points must be an array",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing expected error containing %q in:\n%s", want, errs)
		}
	}
}

func TestInoverifyEdgeCaseFixes(t *testing.T) {
	// CheckCreatorTextureResolution rejects part missing from details bounds.
	raw, details := makeSampleINP(t, nil, nil, 1)
	doc, _ := ParseINP(raw)
	emptyDetails := map[string]any{"canvas_px": details["canvas_px"], "parts": []any{}}
	if err := CheckCreatorTextureResolution(doc, emptyDetails); err == nil {
		t.Fatal("expected error when part uuid is missing from bounds")
	}

	// VerifyClothModel rejects raster_scale < 1.
	badManifest := map[string]any{"model_details": map[string]any{"raster_scale": 0, "parts": []any{}}}
	if _, err := VerifyClothModel(doc, badManifest, nil); err == nil {
		t.Fatal("expected error for raster_scale=0")
	}

	// RecenterRig rejects non-array keys.
	badRig := map[string]any{
		"parameters": []any{
			map[string]any{
				"name":     "HeadYaw",
				"keys":     "bad",
				"tracking": map[string]any{"source": "Head", "kind": "bone_yaw", "input_range": []any{-30, 30}},
			},
		},
	}
	if _, _, err := RecenterRig(badRig, [3]float64{0, 0, 0}); err == nil {
		t.Fatal("expected error for non-array keys")
	}

	// ModelBounds rejects non-object entry in details.parts.
	badParts := map[string]any{"canvas_px": []int{400, 600}, "parts": []any{"bad"}}
	if _, err := ModelBounds(doc, badParts); err == nil {
		t.Fatal("expected error for non-object parts entry")
	}
}
