package pixeltool

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

func TestAssembleSavedPosesSharesUnchangedCelsAndPreservesBlankLayer(t *testing.T) {
	makePlan := func(accent string, cellSize int, name string) PlanDocument {
		grid, err := PaletteDocument("Pose", []NamedCells{
			{Name: "Base", Cells: [][]string{{"#006030", ""}}},
			{Name: name, Cells: [][]string{{"", accent}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := PixelPlan(grid, cellSize)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	plans := map[string]PlanDocument{
		"a": makePlan("#fde100", 3, "Accent"),
		"b": makePlan("", 1, "Accent"),
	}
	poses := map[string]string{"ready": "a", "hidden": "b"}
	actions := []Action{{
		Name: "blink",
		Loop: boolPtr(false),
		Frames: []ActionFrame{
			{Pose: "ready", DurationMS: 330},
			{Pose: "hidden", DurationMS: 120},
		},
	}}
	readPose := func(key string) (PlanDocument, any, error) {
		return plans[key], map[string]any{"revision_id": key}, nil
	}

	dir := t.TempDir()
	res, err := AssembleProjectTimeline(dir, poses, actions, readPose)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(res.Timeline)
	if err != nil {
		t.Fatal(err)
	}
	var timeline TimelineDocument
	if err := json.Unmarshal(raw, &timeline); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(timeline.Size, []int{2, 1}) {
		t.Fatalf("size = %v, want [2 1]", timeline.Size)
	}
	if timeline.Poses["ready"]["Base"] != timeline.Poses["hidden"]["Base"] {
		t.Fatalf("expected shared Base cel: %+v", timeline.Poses)
	}
	if _, ok := timeline.Poses["hidden"]["Accent"]; ok {
		t.Fatalf("expected blank Accent omitted from hidden pose")
	}
	if res.UniqueCels != 2 {
		t.Fatalf("unique_cels = %d, want 2", res.UniqueCels)
	}
	wantActions := []Tag{{Name: "blink", Start: 0, End: 1, Loop: false}}
	if !reflect.DeepEqual(res.Actions, wantActions) {
		t.Fatalf("actions = %+v, want %+v", res.Actions, wantActions)
	}
	anim, err := ReadAnimation(res.Timeline)
	if err != nil {
		t.Fatal(err)
	}
	if anim.Frames[1].Cels[1] != nil {
		t.Fatalf("expected nil cel for blank Accent layer")
	}
	revRaw, err := os.ReadFile(res.SourceRevisions)
	if err != nil {
		t.Fatal(err)
	}
	var receipts map[string]map[string]string
	if err := json.Unmarshal(revRaw, &receipts); err != nil {
		t.Fatal(err)
	}
	wantReceipts := map[string]map[string]string{
		"ready":  {"revision_id": "a"},
		"hidden": {"revision_id": "b"},
	}
	if !reflect.DeepEqual(receipts, wantReceipts) {
		t.Fatalf("receipts = %v, want %v", receipts, wantReceipts)
	}

	// Mismatched layer name must fail cleanly without leaving staged files behind.
	invalid := filepath.Join(dir, "invalid")
	if err := os.Mkdir(invalid, 0o755); err != nil {
		t.Fatal(err)
	}
	plans["b"] = makePlan("", 1, "Different")
	if _, err := AssembleProjectTimeline(invalid, poses, actions, readPose); err == nil ||
		!strings.Contains(err.Error(), "same native grid and drawing layers") {
		t.Fatalf("expected mismatch error, got %v", err)
	}
	entries, err := os.ReadDir(invalid)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected empty invalid dir, got %v err=%v", entries, err)
	}
}

func TestExportsLayeredTimelineAndSheetWithNativePixels(t *testing.T) {
	folder := t.TempDir()
	body := filledNRGBA(2, 2, color.NRGBA{0, 96, 48, 255})
	if err := writePNGFile(filepath.Join(folder, "body.png"), body); err != nil {
		t.Fatal(err)
	}
	accent := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	accent.SetNRGBA(0, 0, color.NRGBA{255, 240, 31, 255})
	if err := writePNGFile(filepath.Join(folder, "accent.png"), accent); err != nil {
		t.Fatal(err)
	}
	tlPath := filepath.Join(folder, "timeline.json")
	tlJSON := `{
		"format": "` + AnimationFormat + `",
		"size": [2, 2],
		"layers": ["Base", "Accent"],
		"poses": {
			"closed": {"Base": "body.png"},
			"open": {"Base": "body.png", "Accent": "accent.png"}
		},
		"actions": [{"name": "blink", "frames": [
			{"pose": "open", "duration_ms": 330},
			{"pose": "closed", "duration_ms": 120}
		]}]
	}`
	// Include UTF-8 BOM to verify utf-8-sig compatibility.
	if err := os.WriteFile(tlPath, append([]byte{0xEF, 0xBB, 0xBF}, []byte(tlJSON)...), 0o644); err != nil {
		t.Fatal(err)
	}
	anim, err := ReadAnimation(tlPath)
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := ExportAnimation(anim, folder, "spritesheet")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(sheet.Image)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Size() != image.Pt(4, 2) {
		t.Fatalf("sheet size = %v, want (4,2)", img.Bounds().Size())
	}
	if got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); got != (color.NRGBA{255, 240, 31, 255}) {
		t.Fatalf("pixel (0,0) = %v", got)
	}
	if got := color.NRGBAModel.Convert(img.At(2, 0)).(color.NRGBA); got != (color.NRGBA{0, 96, 48, 255}) {
		t.Fatalf("pixel (2,0) = %v", got)
	}
	metaRaw, err := os.ReadFile(sheet.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	var meta spriteSheetDoc
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	durations := []int{meta.Frames[0].Duration, meta.Frames[1].Duration}
	if !reflect.DeepEqual(durations, []int{330, 120}) {
		t.Fatalf("durations = %v", durations)
	}
	if meta.Meta.FrameTags[0].To != 1 || !meta.Meta.FrameTags[0].Loop {
		t.Fatalf("frameTags = %+v", meta.Meta.FrameTags)
	}

	aseOut, err := ExportAnimation(anim, folder, "aseprite")
	if err != nil {
		t.Fatal(err)
	}
	native, err := os.ReadFile(aseOut.File)
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(native[0:4]) != uint32(len(native)) ||
		binary.LittleEndian.Uint16(native[4:6]) != 0xA5E0 ||
		binary.LittleEndian.Uint16(native[6:8]) != 2 ||
		binary.LittleEndian.Uint16(native[8:10]) != 2 ||
		binary.LittleEndian.Uint16(native[10:12]) != 2 ||
		binary.LittleEndian.Uint16(native[12:14]) != 32 {
		t.Fatalf("unexpected aseprite header")
	}
	f0Size := binary.LittleEndian.Uint32(native[128:132])
	if binary.LittleEndian.Uint16(native[132:134]) != 0xF1FA ||
		binary.LittleEndian.Uint16(native[134:136]) != 5 ||
		binary.LittleEndian.Uint16(native[136:138]) != 330 {
		t.Fatalf("unexpected frame 0 header")
	}
	f1 := native[128+f0Size:]
	if binary.LittleEndian.Uint16(f1[4:6]) != 0xF1FA ||
		binary.LittleEndian.Uint16(f1[6:8]) != 1 ||
		binary.LittleEndian.Uint16(f1[8:10]) != 120 {
		t.Fatalf("unexpected frame 1 header")
	}
}

func TestReadAnimationContactsAndTraversalRejection(t *testing.T) {
	dir := t.TempDir()
	base := filledNRGBA(2, 2, color.NRGBA{10, 20, 30, 255})
	top := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	top.SetNRGBA(0, 0, color.NRGBA{200, 100, 50, 255})
	_ = writePNGFile(filepath.Join(dir, "base.png"), base)
	_ = writePNGFile(filepath.Join(dir, "top.png"), top)

	tl := filepath.Join(dir, "timeline.json")
	_ = os.WriteFile(tl, []byte(`{
		"format": "`+AnimationFormat+`",
		"size": [2, 2],
		"layers": ["Base", "Top"],
		"poses": {"p": {"Base": "base.png", "Top": "top.png"}},
		"actions": [{"name": "a", "frames": [{"pose": "p", "duration_ms": 100}]}],
		"contacts": [{"part": "Base", "joint": "Top", "min_visible": 4}]
	}`), 0o644)
	if _, err := ReadAnimation(tl); err == nil || !strings.Contains(err.Error(), "visible pixels") {
		t.Fatalf("expected visible pixels error, got %v", err)
	}

	_ = os.WriteFile(tl, []byte(`{
		"format": "`+AnimationFormat+`",
		"size": [2, 2],
		"layers": ["Base"],
		"poses": {"p": {"Base": "../escape.png"}},
		"actions": [{"name": "a", "frames": [{"pose": "p", "duration_ms": 100}]}]
	}`), 0o644)
	if _, err := ReadAnimation(tl); err == nil || !strings.Contains(err.Error(), "stay in the timeline folder") {
		t.Fatalf("expected traversal error, got %v", err)
	}
}

func BenchmarkExportSpriteSheet(b *testing.B) {
	base := filledNRGBA(64, 64, color.NRGBA{40, 80, 120, 255})
	top := filledNRGBA(64, 64, color.NRGBA{200, 60, 40, 255})
	frames := make([]Frame, 16)
	for i := range frames {
		frames[i] = Frame{Cels: []*image.NRGBA{base, top}, DurationMS: 100}
	}
	anim := &Animation{
		Size:   image.Pt(64, 64),
		Layers: []string{"Base", "Top"},
		Frames: frames,
		Tags:   []Tag{{Name: "idle", Start: 0, End: 15, Loop: true}},
	}
	dir := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ExportAnimation(anim, dir, "spritesheet"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCheckContactsPartialAlphaOcclusion(t *testing.T) {
	sz := image.Pt(2, 1)
	makeCel := func(a0, a1 uint8) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, sz.X, sz.Y))
		img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: a0})
		img.SetNRGBA(1, 0, color.NRGBA{R: 255, A: a1})
		return img
	}
	cels := []*image.NRGBA{
		makeCel(255, 255), // joint
		makeCel(255, 255), // part (2 opaque pixels)
		makeCel(10, 0),    // semi-transparent layer occluding pixel 0 (255-10=245 != 255)
	}
	err := checkContacts([]ContactRule{{Part: "part", Joint: "joint", MinVisible: 2}}, []string{"joint", "part", "over"}, cels, "idle")
	if err == nil || !strings.Contains(err.Error(), "needs at least 2 visible pixels") {
		t.Fatalf("expected partial alpha occlusion error, got: %v", err)
	}
}
