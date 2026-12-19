package pixeltool

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

func sampleFixture() (GridDocument, Identity) {
	grid := GridDocument{
		Format:  GridFormat,
		Title:   "Sprite",
		Palette: map[string]string{"R": "#FF0000", "B": "#0000FF"},
		Layers:  []GridLayer{{Name: "Ink", Rows: []string{"RRR.", ".B.."}}},
	}
	id := Identity{
		ProjectID:     "sample-grid",
		Revision:      RevisionRef{Number: 3, BlobSHA256: strings.Repeat("1", 64)},
		RenderProfile: "p0b-vector-v1+srgb-src-over-v1",
	}
	return grid, id
}

func makeTestORA(t *testing.T, path, stack string, layers map[string]image.Image) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mw, err := zw.Create("mimetype")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = mw.Write([]byte("image/openraster"))
	sw, err := zw.Create("stack.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = sw.Write([]byte(`<image w="6" h="4" name="Sprite"><stack>` + stack + `</stack></image>`))
	for name, img := range layers {
		lw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(lw, img); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func filledNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestSplitRunAndPaintAtLegacyCellScale(t *testing.T) {
	grid, identity := sampleFixture()
	plan, err := PixelPlan(grid, 4)
	if err != nil {
		t.Fatal(err)
	}
	plan.Brief.PixelCellSize = nil
	req, result, changed, err := MakePixelEdit(plan, identity, "pixel-layer-1", []CellEdit{
		{X: 1, Y: 0, Color: nil},
		{X: 3, Y: 0, Color: strPtr("#ff0000")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantChanged := []image.Point{{X: 1, Y: 0}, {X: 3, Y: 0}}
	if !reflect.DeepEqual(changed, wantChanged) {
		t.Fatalf("changed = %v, want %v", changed, wantChanged)
	}
	if req.PixelGuard.AllowedRectXYWH != [4]int{4, 0, 12, 4} {
		t.Fatalf("allowed_rect_xywh = %v", req.PixelGuard.AllowedRectXYWH)
	}
	wantWrites := []string{"pixel-1-0-0", "pixel-1-2-0", "pixel-layer-1"}
	if !reflect.DeepEqual(req.AllowedWriteIDs, wantWrites) {
		t.Fatalf("allowed_write_ids = %v, want %v", req.AllowedWriteIDs, wantWrites)
	}
	if len(req.Ops) != 2 || req.Ops[0].Op != "set_path" || req.Ops[1].Op != "add_marks" {
		t.Fatalf("unexpected ops: %+v", req.Ops)
	}
	if req.Ops[1].Marks[0].ID != "pixel-1-2-0" {
		t.Fatalf("added mark id = %s", req.Ops[1].Marks[0].ID)
	}
	replan, err := PixelPlan(result, 4)
	if err != nil {
		t.Fatal(err)
	}
	size, layers, err := ReadPixelLayers(replan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if size != 4 {
		t.Fatalf("size = %d, want 4", size)
	}
	wantCells := [][]string{
		{"#ff0000", "", "#ff0000", "#ff0000"},
		{"", "#0000ff", "", ""},
	}
	if !reflect.DeepEqual(layers[0].Cells, wantCells) {
		t.Fatalf("cells = %v, want %v", layers[0].Cells, wantCells)
	}
}

func TestEmptyGridRecordsScaleAndRejectsNonGridGeometry(t *testing.T) {
	empty := GridDocument{
		Format:  GridFormat,
		Title:   "Blank",
		Palette: map[string]string{},
		Layers:  []GridLayer{{Name: "Ink", Rows: []string{"."}}},
	}
	plan, err := PixelPlan(empty, 8)
	if err != nil {
		t.Fatal(err)
	}
	size, _, err := ReadPixelLayers(plan, nil)
	if err != nil || size != 8 {
		t.Fatalf("got size=%d err=%v, want 8, nil", size, err)
	}

	grid, _ := sampleFixture()
	plan, err = PixelPlan(grid, 4)
	if err != nil {
		t.Fatal(err)
	}
	plan.Layers[0].Marks[0].Path = "M 0 0 L 12 0 L 12 5 L 0 5 Z"
	if _, _, err := ReadPixelLayers(plan, nil); err == nil || !strings.Contains(err.Error(), "misaligned") {
		t.Fatalf("expected misaligned error, got %v", err)
	}
}

func TestExtractCellsInsertsAboveSourceWithUnderpaint(t *testing.T) {
	grid, identity := sampleFixture()
	grid.Layers = append(grid.Layers, GridLayer{Name: "Accessory", Rows: []string{".B..", "...."}})
	plan, err := PixelPlan(grid, 4)
	if err != nil {
		t.Fatal(err)
	}
	req, outGrid, extracted, err := MakePixelLayerSplit(plan, identity, "pixel-layer-1", "Eyes", []SplitCell{
		{X: 0, Y: 0, UnderColor: nil},
		{X: 1, Y: 0, UnderColor: strPtr("#8A7059")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if extracted != "pixel-layer-3" {
		t.Fatalf("extracted = %s, want pixel-layer-3", extracted)
	}
	lastOp := req.Ops[len(req.Ops)-1]
	if lastOp.Layer == nil || lastOp.Layer.AfterLayerID != "pixel-layer-1" {
		t.Fatalf("unexpected add_layer op: %+v", lastOp)
	}
	if req.PixelGuard.AllowedRectXYWH != [4]int{0, 0, 8, 4} {
		t.Fatalf("allowed_rect_xywh = %v", req.PixelGuard.AllowedRectXYWH)
	}
	foundWrite := false
	for _, id := range req.AllowedWriteIDs {
		if id == "pixel-3-0-0" {
			foundWrite = true
		}
	}
	if !foundWrite {
		t.Fatalf("pixel-3-0-0 missing from %v", req.AllowedWriteIDs)
	}
	replan, err := PixelPlan(outGrid, 4)
	if err != nil {
		t.Fatal(err)
	}
	_, layers, err := ReadPixelLayers(replan, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"Ink", "Eyes", "Accessory"}
	gotNames := []string{layers[0].Name, layers[1].Name, layers[2].Name}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("names = %v, want %v", gotNames, wantNames)
	}
	wantRow0 := [][]string{
		{"", "#8a7059", "#ff0000", ""},
		{"#ff0000", "#ff0000", "", ""},
		{"", "#0000ff", "", ""},
	}
	gotRow0 := [][]string{layers[0].Cells[0], layers[1].Cells[0], layers[2].Cells[0]}
	if !reflect.DeepEqual(gotRow0, wantRow0) {
		t.Fatalf("row0 = %v, want %v", gotRow0, wantRow0)
	}
	if _, _, _, err := MakePixelLayerSplit(plan, identity, "pixel-layer-1", "Eyes", []SplitCell{
		{X: 3, Y: 0, UnderColor: strPtr("#ffffff")},
	}, nil); err == nil || !strings.Contains(err.Error(), "transparent") {
		t.Fatalf("expected transparent error, got %v", err)
	}
}

func TestImportExactScaledPNGRejectsMixedCells(t *testing.T) {
	scaled := image.NewNRGBA(image.Rect(0, 0, 6, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			scaled.SetNRGBA(x, y, color.NRGBA{255, 0, 0, 255})
		}
		for x := 3; x < 6; x++ {
			scaled.SetNRGBA(x, y, color.NRGBA{33, 11, 25, 0})
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "sprite.png")
	if err := writePNGFile(path, scaled); err != nil {
		t.Fatal(err)
	}
	doc, err := PixelPNGGrid(path, 3, "sprite")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PixelPlan(doc, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, layers, err := ReadPixelLayers(plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"#ff0000", ""}}
	if !reflect.DeepEqual(layers[0].Cells, want) {
		t.Fatalf("cells = %v, want %v", layers[0].Cells, want)
	}
	scaled.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 128})
	if err := writePNGFile(path, scaled); err != nil {
		t.Fatal(err)
	}
	if _, err := PixelPNGGrid(path, 3, "sprite"); err == nil || !strings.Contains(err.Error(), "mixed colors") {
		t.Fatalf("expected mixed colors error, got %v", err)
	}
}

func TestImportPixelORAPreservesLayerOrderAndCroppedOffsets(t *testing.T) {
	stack := `<layer name="眼睛" src="eyes.png" x="2"/>` +
		`<layer name="角色" src="body.png" x="1"/>` +
		`<layer name="留白" src="empty.png"/>`
	eyes := filledNRGBA(2, 2, color.NRGBA{0, 0, 255, 255})
	body := filledNRGBA(5, 4, color.NRGBA{46, 15, 20, 0})
	for y := 0; y < 4; y++ {
		for x := 1; x < 3; x++ {
			body.SetNRGBA(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	path := filepath.Join(t.TempDir(), "sprite.ora")
	makeTestORA(t, path, stack, map[string]image.Image{
		"eyes.png":  eyes,
		"body.png":  body,
		"empty.png": image.NewNRGBA(image.Rect(0, 0, 1, 1)),
	})
	doc, err := PixelORAGrid(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PixelPlan(doc, 1)
	if err != nil {
		t.Fatal(err)
	}
	size, layers, err := ReadPixelLayers(plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if size != 1 {
		t.Fatalf("size = %d, want 1", size)
	}
	wantNames := []string{"留白", "角色", "眼睛"}
	gotNames := []string{layers[0].Name, layers[1].Name, layers[2].Name}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("names = %v, want %v", gotNames, wantNames)
	}
	if !reflect.DeepEqual(layers[0].Cells, [][]string{{"", "", ""}, {"", "", ""}}) {
		t.Fatalf("layer 0 = %v", layers[0].Cells)
	}
	if !reflect.DeepEqual(layers[1].Cells, [][]string{{"", "#ff0000", ""}, {"", "#ff0000", ""}}) {
		t.Fatalf("layer 1 = %v", layers[1].Cells)
	}
	if !reflect.DeepEqual(layers[2].Cells, [][]string{{"", "#0000ff", ""}, {"", "", ""}}) {
		t.Fatalf("layer 2 = %v", layers[2].Cells)
	}
}

func TestImportPixelORARejectsInvalidRasterData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sprite.ora")
	opaque := filledNRGBA(2, 2, color.NRGBA{255, 0, 0, 255})
	semi := filledNRGBA(2, 2, color.NRGBA{255, 0, 0, 160})
	cases := []struct {
		xml    string
		img    image.Image
		reason string
	}{
		{`<layer name="Face" src="paint.png" visibility="hidden"/>`, opaque, "must be visible"},
		{`<layer name="Face" src="paint.png" x="-1"/>`, opaque, "outside the canvas"},
		{`<layer name="Face" src="paint.png" x="1"/>`, opaque, "mixed colors"},
		{`<layer name="Face" src="paint.png"/>`, semi, "partially transparent"},
	}
	for _, tc := range cases {
		t.Run(tc.reason, func(t *testing.T) {
			makeTestORA(t, path, tc.xml, map[string]image.Image{"paint.png": tc.img})
			if _, err := PixelORAGrid(path, 2); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected error containing %q, got %v", tc.reason, err)
			}
		})
	}
}

func TestValidateSizeAndEditValidationErrors(t *testing.T) {
	if err := ValidateSize(128, 128, 32); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := ValidateSize(128, 128, 33); err == nil {
		t.Fatal("expected canvas limit error")
	}
	if err := ValidateSize(1, 1, 0); err == nil {
		t.Fatal("expected cell size error")
	}
	grid, id := sampleFixture()
	plan, err := PixelPlan(grid, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadPixelLayers(plan, intPtr(4)); err == nil || !strings.Contains(err.Error(), "differs") {
		t.Fatalf("expected cell size mismatch error, got %v", err)
	}
	// No-op edit rejected
	if _, _, _, err := MakePixelEdit(plan, id, "pixel-layer-1", []CellEdit{
		{X: 0, Y: 0, Color: strPtr("#ff0000")},
	}, nil); err == nil || !strings.Contains(err.Error(), "No grid cells change") {
		t.Fatalf("expected no-op edit error, got %v", err)
	}
}

func TestSamplePixelReference(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			var c color.NRGBA
			switch {
			case x < 12 && y < 12:
				c = color.NRGBA{220, 80, 60, 255}
			case x >= 12 && y < 12:
				c = color.NRGBA{40, 120, 200, 255}
			case x < 12 && y >= 12:
				c = color.NRGBA{60, 180, 90, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	path := filepath.Join(t.TempDir(), "ref.png")
	if err := writePNGFile(path, img); err != nil {
		t.Fatal(err)
	}
	edges := []int{0, 6, 12, 18, 24}
	doc, err := SamplePixelReference(path, edges, edges, "Ref", WithColors(8), WithAlphaThreshold(150))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Format != GridFormat || len(doc.Palette) != 3 {
		t.Fatalf("unexpected doc: %+v", doc)
	}
}

func BenchmarkSamplePixelReference(b *testing.B) {
	const grid = 32
	const cell = 8
	img := image.NewNRGBA(image.Rect(0, 0, grid*cell, grid*cell))
	for y := 0; y < grid*cell; y++ {
		for x := 0; x < grid*cell; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8((x / cell) * 7), uint8((y / cell) * 7), uint8(((x + y) / cell) * 3), 255})
		}
	}
	path := filepath.Join(b.TempDir(), "ref.png")
	if err := writePNGFile(path, img); err != nil {
		b.Fatal(err)
	}
	edges := make([]int, grid+1)
	for i := range edges {
		edges[i] = i * cell
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := SamplePixelReference(path, edges, edges, "Bench", WithColors(32)); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPixelPlanMultibyteUnknownSymbol(t *testing.T) {
	doc := GridDocument{
		Format:  GridFormat,
		Title:   "UTF8",
		Palette: map[string]string{"A": "#112233"},
		Layers:  []GridLayer{{Name: "base", Rows: []string{"A桃"}}},
	}
	_, err := PixelPlan(doc, 4)
	if err == nil || !strings.Contains(err.Error(), "'桃'") {
		t.Fatalf("expected error mentioning rune '桃', got: %v", err)
	}
}
