package pixeltool

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func parityDir() string {
	return filepath.Join("..", "pyparity", "testdata")
}

func TestParityPixelArt(t *testing.T) {
	dir := parityDir()
	raw, err := os.ReadFile(filepath.Join(dir, "pixel_art.json"))
	if os.IsNotExist(err) {
		t.Skip("internal/pyparity/testdata/pixel_art.json absent")
	}
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Input struct {
			CellSize             int          `json:"cell_size"`
			EditChanges          []CellEdit   `json:"edit_changes"`
			EditLayerID          string       `json:"edit_layer_id"`
			ExactORA             string       `json:"exact_ora"`
			ExactORACellSize     int          `json:"exact_ora_cell_size"`
			ExactPNG             string       `json:"exact_png"`
			ExactPNGCellSize     int          `json:"exact_png_cell_size"`
			Grid                 GridDocument `json:"grid"`
			Identity             Identity     `json:"identity"`
			PaletteDocLayers     []struct {
				Name  string      `json:"name"`
				Cells [][]*string `json:"cells"`
			} `json:"palette_doc_layers"`
			PaletteDocTitle      string      `json:"palette_doc_title"`
			SampleAlphaThreshold int         `json:"sample_alpha_threshold"`
			SampleColors         int         `json:"sample_colors"`
			SamplePNG            string      `json:"sample_png"`
			SampleXEdges         []int       `json:"sample_x_edges"`
			SampleYEdges         []int       `json:"sample_y_edges"`
			SplitCells           []SplitCell `json:"split_cells"`
			SplitLayerID         string      `json:"split_layer_id"`
			SplitNewLayerName    string      `json:"split_new_layer_name"`
		} `json:"input"`
		Expected struct {
			EditChanged     [][2]int     `json:"edit_changed"`
			EditGrid        GridDocument `json:"edit_grid"`
			EditRequest     EditRequest  `json:"edit_request"`
			ORAGrid         GridDocument `json:"ora_grid"`
			PaletteDocument GridDocument `json:"palette_document"`
			Plan            PlanDocument `json:"plan"`
			PNGGrid         GridDocument `json:"png_grid"`
			SampledGrid     GridDocument `json:"sampled_grid"`
			SplitExtracted  string       `json:"split_extracted_id"`
			SplitGrid       GridDocument `json:"split_grid"`
			SplitRequest    EditRequest  `json:"split_request"`
		} `json:"expected"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	in, exp := fixture.Input, fixture.Expected

	// 1. PixelPlan
	plan, err := PixelPlan(in.Grid, in.CellSize)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "plan", plan, exp.Plan)

	// 2. MakePixelEdit
	editReq, editGrid, changed, err := MakePixelEdit(plan, in.Identity, in.EditLayerID, in.EditChanges, nil)
	if err != nil {
		t.Fatal(err)
	}
	gotChanged := make([][2]int, len(changed))
	for i, pt := range changed {
		gotChanged[i] = [2]int{pt.X, pt.Y}
	}
	if !reflect.DeepEqual(gotChanged, exp.EditChanged) {
		t.Fatalf("edit_changed = %v, want %v", gotChanged, exp.EditChanged)
	}
	assertJSONEqual(t, "edit_grid", editGrid, exp.EditGrid)
	editReq.RequestID = "pixel-edit-<uuid>"
	assertJSONEqual(t, "edit_request", editReq, exp.EditRequest)

	// 3. MakePixelLayerSplit
	splitReq, splitGrid, extractedID, err := MakePixelLayerSplit(plan, in.Identity, in.SplitLayerID, in.SplitNewLayerName, in.SplitCells, nil)
	if err != nil {
		t.Fatal(err)
	}
	if extractedID != exp.SplitExtracted {
		t.Fatalf("split_extracted_id = %q, want %q", extractedID, exp.SplitExtracted)
	}
	assertJSONEqual(t, "split_grid", splitGrid, exp.SplitGrid)
	splitReq.RequestID = "pixel-edit-<uuid>"
	assertJSONEqual(t, "split_request", splitReq, exp.SplitRequest)

	// 4. PaletteDocument
	named := make([]NamedCells, len(in.PaletteDocLayers))
	for i, l := range in.PaletteDocLayers {
		cells := make([][]string, len(l.Cells))
		for y, row := range l.Cells {
			cells[y] = make([]string, len(row))
			for x, c := range row {
				if c != nil {
					cells[y][x] = *c
				}
			}
		}
		named[i] = NamedCells{Name: l.Name, Cells: cells}
	}
	palDoc, err := PaletteDocument(in.PaletteDocTitle, named)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "palette_document", palDoc, exp.PaletteDocument)

	// 5. PixelPNGGrid
	pngGrid, err := PixelPNGGrid(filepath.Join(dir, in.ExactPNG), in.ExactPNGCellSize, exp.PNGGrid.Title)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "png_grid", pngGrid, exp.PNGGrid)

	// 6. PixelORAGrid
	oraGrid, err := PixelORAGrid(filepath.Join(dir, in.ExactORA), in.ExactORACellSize)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "ora_grid", oraGrid, exp.ORAGrid)

	// 7. SamplePixelReference
	sampled, err := SamplePixelReference(
		filepath.Join(dir, in.SamplePNG),
		in.SampleXEdges, in.SampleYEdges,
		exp.SampledGrid.Title,
		WithColors(in.SampleColors),
		WithAlphaThreshold(in.SampleAlphaThreshold),
	)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "sampled_grid", sampled, exp.SampledGrid)
}

func TestParityPixelAnimation(t *testing.T) {
	dir := parityDir()
	raw, err := os.ReadFile(filepath.Join(dir, "pixel_animation.json"))
	if os.IsNotExist(err) {
		t.Skip("internal/pyparity/testdata/pixel_animation.json absent")
	}
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Input struct {
			Actions []Action                `json:"actions"`
			Plans   map[string]PlanDocument `json:"plans"`
			Poses   map[string]string       `json:"poses"`
		} `json:"input"`
		Expected struct {
			AnimationFromPlan struct {
				CelPixel00 [][4]int `json:"cel_pixel_0_0"`
				CelPixel10 [][4]int `json:"cel_pixel_1_0"`
				CelSizes   [][2]int `json:"cel_sizes"`
				DurationMS int      `json:"duration_ms"`
				FrameCount int      `json:"frame_count"`
				Layers     []string `json:"layers"`
				Size       [2]int   `json:"size"`
			} `json:"animation_from_plan"`
			AsepriteHeader struct {
				Depth              int    `json:"depth"`
				Frame0MagicChunks  [3]int `json:"frame0_magic_chunks_ms"`
				Frame1MagicChunks  [3]int `json:"frame1_magic_chunks_ms"`
				Frames             int    `json:"frames"`
				Height             int    `json:"height"`
				Magic              int    `json:"magic"`
				Width              int    `json:"width"`
			} `json:"aseprite_header"`
			AssembledSummary map[string]any `json:"assembled_summary"`
			SourceRevisions  map[string]any `json:"source_revisions"`
			SpritesheetMeta  map[string]any `json:"spritesheet_meta"`
			Timeline         map[string]any `json:"timeline"`
		} `json:"expected"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	in, exp := fixture.Input, fixture.Expected

	// 1. AnimationFromPlan
	animA, err := AnimationFromPlan(in.Plans["a"])
	if err != nil {
		t.Fatal(err)
	}
	if animA.Size.X != exp.AnimationFromPlan.Size[0] || animA.Size.Y != exp.AnimationFromPlan.Size[1] {
		t.Fatalf("size = %v, want %v", animA.Size, exp.AnimationFromPlan.Size)
	}
	if !reflect.DeepEqual(animA.Layers, exp.AnimationFromPlan.Layers) {
		t.Fatalf("layers = %v, want %v", animA.Layers, exp.AnimationFromPlan.Layers)
	}
	if len(animA.Frames) != exp.AnimationFromPlan.FrameCount || animA.Frames[0].DurationMS != exp.AnimationFromPlan.DurationMS {
		t.Fatalf("frames mismatch")
	}
	for i, cel := range animA.Frames[0].Cels {
		p0 := cel.NRGBAAt(0, 0)
		p1 := cel.NRGBAAt(1, 0)
		if [4]int{int(p0.R), int(p0.G), int(p0.B), int(p0.A)} != exp.AnimationFromPlan.CelPixel00[i] {
			t.Fatalf("cel %d (0,0) = %v, want %v", i, p0, exp.AnimationFromPlan.CelPixel00[i])
		}
		if [4]int{int(p1.R), int(p1.G), int(p1.B), int(p1.A)} != exp.AnimationFromPlan.CelPixel10[i] {
			t.Fatalf("cel %d (1,0) = %v, want %v", i, p1, exp.AnimationFromPlan.CelPixel10[i])
		}
	}

	// 2. AssembleProjectTimeline (SHA-256 cel deduplication must match Python byte-for-byte!)
	outDir := t.TempDir()
	summary, err := AssembleProjectTimeline(outDir, in.Poses, in.Actions, func(key string) (PlanDocument, any, error) {
		return in.Plans[key], map[string]any{"revision_id": key}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	gotSummary := map[string]any{
		"actions":     summary.Actions,
		"frames":      summary.Frames,
		"layers":      summary.Layers,
		"poses":       summary.Poses,
		"size":        summary.Size,
		"unique_cels": summary.UniqueCels,
	}
	assertJSONEqual(t, "assembled_summary", gotSummary, exp.AssembledSummary)

	tlRaw, err := os.ReadFile(summary.Timeline)
	if err != nil {
		t.Fatal(err)
	}
	var gotTL map[string]any
	_ = json.Unmarshal(tlRaw, &gotTL)
	assertJSONEqual(t, "timeline", gotTL, exp.Timeline)

	revRaw, err := os.ReadFile(summary.SourceRevisions)
	if err != nil {
		t.Fatal(err)
	}
	var gotRev map[string]any
	_ = json.Unmarshal(revRaw, &gotRev)
	assertJSONEqual(t, "source_revisions", gotRev, exp.SourceRevisions)

	// 3. ReadAnimation + ExportAnimation (spritesheet + aseprite)
	anim, err := ReadAnimation(summary.Timeline)
	if err != nil {
		t.Fatal(err)
	}
	exportDir := t.TempDir()
	sheet, err := ExportAnimation(anim, exportDir, "spritesheet")
	if err != nil {
		t.Fatal(err)
	}
	metaRaw, err := os.ReadFile(sheet.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	var gotMeta map[string]any
	_ = json.Unmarshal(metaRaw, &gotMeta)
	assertJSONEqual(t, "spritesheet_meta", gotMeta, exp.SpritesheetMeta)

	aseData, err := AsepriteBytes(anim)
	if err != nil {
		t.Fatal(err)
	}
	if int(binary.LittleEndian.Uint16(aseData[4:6])) != exp.AsepriteHeader.Magic ||
		int(binary.LittleEndian.Uint16(aseData[6:8])) != exp.AsepriteHeader.Frames ||
		int(binary.LittleEndian.Uint16(aseData[8:10])) != exp.AsepriteHeader.Width ||
		int(binary.LittleEndian.Uint16(aseData[10:12])) != exp.AsepriteHeader.Height ||
		int(binary.LittleEndian.Uint16(aseData[12:14])) != exp.AsepriteHeader.Depth {
		t.Fatalf("aseprite header mismatch")
	}
	f0Len := binary.LittleEndian.Uint32(aseData[128:132])
	gotF0 := [3]int{
		int(binary.LittleEndian.Uint16(aseData[132:134])),
		int(binary.LittleEndian.Uint16(aseData[134:136])),
		int(binary.LittleEndian.Uint16(aseData[136:138])),
	}
	if gotF0 != exp.AsepriteHeader.Frame0MagicChunks {
		t.Fatalf("frame0 = %v, want %v", gotF0, exp.AsepriteHeader.Frame0MagicChunks)
	}
	f1 := aseData[128+f0Len:]
	gotF1 := [3]int{
		int(binary.LittleEndian.Uint16(f1[4:6])),
		int(binary.LittleEndian.Uint16(f1[6:8])),
		int(binary.LittleEndian.Uint16(f1[8:10])),
	}
	if gotF1 != exp.AsepriteHeader.Frame1MagicChunks {
		t.Fatalf("frame1 = %v, want %v", gotF1, exp.AsepriteHeader.Frame1MagicChunks)
	}
}

func assertJSONEqual(t *testing.T, label string, got, want any) {
	t.Helper()
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s marshal got: %v", label, err)
	}
	wb, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("%s marshal want: %v", label, err)
	}
	var gv, wv any
	_ = json.Unmarshal(gb, &gv)
	_ = json.Unmarshal(wb, &wv)
	if !reflect.DeepEqual(gv, wv) {
		t.Fatalf("%s mismatch:\n  got:  %s\n  want: %s", label, gb, wb)
	}
}
