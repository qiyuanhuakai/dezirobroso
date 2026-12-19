package refdiag

import (
	"os"
	"path/filepath"
	"testing"
)

func benchmarkFixtureDir(b *testing.B) string {
	b.Helper()
	dir := filepath.Join("..", "pyparity", "testdata")
	if _, err := os.Stat(filepath.Join(dir, "ref_64.png")); err != nil {
		b.Skipf("benchmark fixtures absent: %v", err)
	}
	return dir
}

func BenchmarkRegisterReference(b *testing.B) {
	dir := benchmarkFixtureDir(b)
	srcP := filepath.Join(dir, "reg_source_32x24.png")
	canP := filepath.Join(dir, "reg_canvas_16x12.png")
	anchors := map[string]Landmark{
		"post": {CanvasXY: [2]float64{2, 2}, SourceXY: [2]float64{10, 6}},
		"rope": {CanvasXY: [2]float64{12, 2}, SourceXY: [2]float64{20, 6}},
		"rail": {CanvasXY: [2]float64{2, 9}, SourceXY: [2]float64{10, 13}},
	}
	tmp := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := filepath.Join(tmp, "r"+strconvItoa(i))
		if _, err := RegisterReference(srcP, canP, anchors, out, RegistrationOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReferenceInk(b *testing.B) {
	dir := benchmarkFixtureDir(b)
	raw, err := os.ReadFile(filepath.Join(dir, "ink_ref_64.png"))
	if err != nil {
		b.Fatal(err)
	}
	img, err := ReadInkReference(raw)
	if err != nil {
		b.Fatal(err)
	}
	boost := 0.18
	guides := InkGuide{
		Title:               "InkSample",
		DetailContrastBoost: &boost,
		Regions: []InkRegion{
			{Name: "core", PolygonXY: [][2]float64{{16, 16}, {48, 16}, {48, 48}, {16, 48}}},
		},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := CompileReferenceInk(img, guides); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLikenessReview(b *testing.B) {
	dir := benchmarkFixtureDir(b)
	ref, _, err := ReadFrame(filepath.Join(dir, "ref_64.png"))
	if err != nil {
		b.Fatal(err)
	}
	draft, _, err := ReadFrame(filepath.Join(dir, "draft_64.png"))
	if err != nil {
		b.Fatal(err)
	}
	regions := map[string]Box{"stroke": {18, 10, 42, 54}, "swatch": {36, 12, 55, 30}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := CompareLikeness(ref, draft, regions, LikenessOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMotionReview(b *testing.B) {
	dir := benchmarkFixtureDir(b)
	neutral, _, err := ReadFrame(filepath.Join(dir, "motion_neutral_96.png"))
	if err != nil {
		b.Fatal(err)
	}
	turn, _, err := ReadFrame(filepath.Join(dir, "motion_turn_96.png"))
	if err != nil {
		b.Fatal(err)
	}
	poses := []NamedFrame{{Name: "turn", Frame: turn}, {Name: "reset", Frame: neutral}}
	opts := MotionOptions{
		Regions: map[string]Box{"shoulder": {25, 25, 65, 82}},
		Attachments: map[string]AttachmentSpec{
			"lock": {Driver: Box{26, 28, 36, 38}, Follower: Box{27, 60, 37, 70}, SearchPx: 12},
		},
		MarginPx: 7,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, _, _, err := AssessMotion(neutral, poses, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAnalyzeReference(b *testing.B) {
	dir := benchmarkFixtureDir(b)
	tmp := b.TempDir()
	regP := filepath.Join(tmp, "regions.json")
	_ = WriteJSON(regP, map[string]Box{"stroke": {18, 10, 42, 54}, "swatch": {36, 12, 55, 30}})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := DiagnoseReference(DiagnoseOptions{
			ReferencePath:  filepath.Join(dir, "ref_64.png"),
			DraftPath:      filepath.Join(dir, "draft_64.png"),
			BaselinePath:   filepath.Join(dir, "base_64.png"),
			OutDir:         filepath.Join(tmp, "out"+strconvItoa(i)),
			RegionsPath:    regP,
			FocusRegion:    "swatch",
			Background:     "#ffffff",
			AlphaMode:      "composite",
			EdgeThreshold:  24,
			EdgeRadius:     3,
			ColorThreshold: 24,
			CellSize:       32,
			MaxHotspots:    8,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDiagnoseLineRegion(b *testing.B) {
	dir := benchmarkFixtureDir(b)
	ref, _, _ := ReadRGBA(filepath.Join(dir, "ref_64.png"))
	draft, _, _ := ReadRGBA(filepath.Join(dir, "draft_64.png"))
	refRGB, draftRGB := ref.RGB(), draft.RGB()
	regions := map[string]Box{"stroke": {18, 10, 42, 54}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, _, err := DiagnoseLineRegion(refRGB, draftRGB, Box{0, 0, 64, 64}, regions, DiagnoseLineRegionOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCIEDE2000_256x256(b *testing.B) {
	a := NewRGB(256, 256, [3]uint8{210, 175, 165})
	c := NewRGB(256, 256, [3]uint8{195, 180, 170})
	lab1, lab2 := RGBToLab(a), RGBToLab(c)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = CIEDE2000(lab1, lab2, 256, 256)
	}
}
