package refdiag

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func loadParityFixture(t *testing.T) (string, map[string]any) {
	t.Helper()
	dir := filepath.Join("..", "pyparity", "testdata")
	path := filepath.Join(dir, "ref_diag.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("parity fixture not found: %v", err)
	}
	var fx map[string]any
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatalf("parse ref_diag.json: %v", err)
	}
	return dir, fx
}

func toJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

func assertNear(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s: got %v, want %v (tol %v)", label, got, want, tol)
	}
}

func TestParityRegistration(t *testing.T) {
	dir, fx := loadParityFixture(t)
	exp := fx["expected"].(map[string]any)["reference_registration"].(map[string]any)
	anchors := map[string]Landmark{
		"post": {CanvasXY: [2]float64{2, 2}, SourceXY: [2]float64{10, 6}},
		"rope": {CanvasXY: [2]float64{12, 2}, SourceXY: [2]float64{20, 6}},
		"rail": {CanvasXY: [2]float64{2, 9}, SourceXY: [2]float64{10, 13}},
	}
	outDir := filepath.Join(t.TempDir(), "reg")
	res, err := RegisterReference(
		filepath.Join(dir, "reg_source_32x24.png"),
		filepath.Join(dir, "reg_canvas_16x12.png"),
		anchors,
		outDir,
		RegistrationOptions{},
	)
	if err != nil {
		t.Fatalf("RegisterReference: %v", err)
	}
	got := toJSONMap(t, res)
	for _, key := range []string{"canvas_box_xyxy", "native_box_xyxy", "aligned_sample_scale"} {
		if !reflect.DeepEqual(got[key], exp[key]) {
			t.Errorf("%s mismatch:\n got: %v\nwant: %v", key, got[key], exp[key])
		}
	}
	assertNear(t, "scale", res.SourcePixelsPerCanvasPixel, exp["source_pixels_per_canvas_pixel"].(float64), 1e-9)
	assertNear(t, "rms", res.FittedLandmarkRMSCanvasPx, exp["fitted_landmark_rms_canvas_px"].(float64), 1e-9)

	aligned, _, err := ReadRGBA(res.Aligned)
	if err != nil {
		t.Fatalf("read aligned: %v", err)
	}
	off := (6*aligned.W + 4) * 4
	gotPx := []any{float64(aligned.Pix[off]), float64(aligned.Pix[off+1]), float64(aligned.Pix[off+2]), float64(aligned.Pix[off+3])}
	if !reflect.DeepEqual(gotPx, exp["aligned_pixel_4_6"]) {
		t.Errorf("aligned(4,6) = %v, want %v", gotPx, exp["aligned_pixel_4_6"])
	}
}

func TestParityReferenceInk(t *testing.T) {
	dir, fx := loadParityFixture(t)
	exp := fx["expected"].(map[string]any)["reference_ink"].(map[string]any)
	raw, err := os.ReadFile(filepath.Join(dir, "ink_ref_64.png"))
	if err != nil {
		t.Fatalf("read ink_ref_64.png: %v", err)
	}
	img, err := ReadInkReference(raw)
	if err != nil {
		t.Fatalf("ReadInkReference: %v", err)
	}
	boost := 0.18
	plan, err := CompileReferenceInk(img, InkGuide{
		Title:               "InkSample",
		DetailContrastBoost: &boost,
		Regions: []InkRegion{
			{Name: "core", PolygonXY: [][2]float64{{16, 16}, {48, 16}, {48, 48}, {16, 48}}},
		},
	})
	if err != nil {
		t.Fatalf("CompileReferenceInk: %v", err)
	}
	if plan.Format != exp["format"].(string) {
		t.Errorf("format = %q, want %q", plan.Format, exp["format"])
	}
	wantLayers := exp["layer_names"].([]any)
	if len(plan.Layers) != len(wantLayers) {
		t.Fatalf("layer count = %d, want %d (%v)", len(plan.Layers), len(wantLayers), wantLayers)
	}
	for i, wl := range wantLayers {
		if plan.Layers[i].Name != wl.(string) {
			t.Errorf("layer[%d].Name = %q, want %q", i, plan.Layers[i].Name, wl)
		}
	}
	wantCounts := exp["mark_counts"].([]any)
	for i, wc := range wantCounts {
		if len(plan.Layers[i].Marks) != int(wc.(float64)) {
			t.Errorf("layer[%d] (%s) marks = %d, want %v", i, plan.Layers[i].Name, len(plan.Layers[i].Marks), wc)
		}
	}
	// Check wash base color & paths match golden palette.
	expPlan := exp["plan"].(map[string]any)
	expWash := expPlan["layers"].([]any)[0].(map[string]any)["marks"].([]any)
	for i := 0; i < min(len(plan.Layers[0].Marks), len(expWash)); i++ {
		ew := expWash[i].(map[string]any)
		if plan.Layers[0].Marks[i].ID != ew["id"].(string) || plan.Layers[0].Marks[i].Color != ew["color"].(string) {
			t.Errorf("wash[%d] = (%s, %s), want (%s, %s)", i, plan.Layers[0].Marks[i].ID, plan.Layers[0].Marks[i].Color, ew["id"], ew["color"])
		}
	}
}

func TestParityLikenessReview(t *testing.T) {
	dir, fx := loadParityFixture(t)
	exp := fx["expected"].(map[string]any)["likeness_review"].(map[string]any)
	ref, _, err := ReadFrame(filepath.Join(dir, "ref_64.png"))
	if err != nil {
		t.Fatal(err)
	}
	draft, _, err := ReadFrame(filepath.Join(dir, "draft_64.png"))
	if err != nil {
		t.Fatal(err)
	}
	regions := map[string]Box{
		"stroke": {18, 10, 42, 54},
		"swatch": {36, 12, 55, 30},
	}
	sum, _, err := CompareLikeness(ref, draft, regions, LikenessOptions{})
	if err != nil {
		t.Fatalf("CompareLikeness: %v", err)
	}
	gotWhole := toJSONMap(t, sum.Whole)
	expWhole := exp["whole"].(map[string]any)

	// Exact silhouette match.
	if !reflect.DeepEqual(gotWhole["silhouette"], expWhole["silhouette"]) {
		t.Errorf("whole.silhouette mismatch:\n got: %v\nwant: %v", gotWhole["silhouette"], expWhole["silhouette"])
	}
	// Color metrics (CIEDE2000 p50/p95, lightness bias, sample_px).
	gotCol := gotWhole["color"].(map[string]any)
	expCol := expWhole["color"].(map[string]any)
	if gotCol["sample_px"] != expCol["sample_px"] {
		t.Errorf("whole.color.sample_px = %v, want %v", gotCol["sample_px"], expCol["sample_px"])
	}
	assertNear(t, "whole.delta_e00_p50", gotCol["delta_e00_p50"].(float64), expCol["delta_e00_p50"].(float64), 0.02)
	assertNear(t, "whole.delta_e00_p95", gotCol["delta_e00_p95"].(float64), expCol["delta_e00_p95"].(float64), 0.05)
	assertNear(t, "whole.lightness_bias_p50", gotCol["lightness_bias_p50"].(float64), expCol["lightness_bias_p50"].(float64), 0.02)

	// Swatch region color metrics.
	gotSw := toJSONMap(t, sum.Regions["swatch"])["color"].(map[string]any)
	expSw := exp["regions"].(map[string]any)["swatch"].(map[string]any)["color"].(map[string]any)
	assertNear(t, "swatch.delta_e00_p50", gotSw["delta_e00_p50"].(float64), expSw["delta_e00_p50"].(float64), 0.05)
	assertNear(t, "swatch.delta_e00_p95", gotSw["delta_e00_p95"].(float64), expSw["delta_e00_p95"].(float64), 0.05)

	// Structure edge counts and recall/precision.
	gotSt := gotWhole["structure"].(map[string]any)
	expSt := expWhole["structure"].(map[string]any)
	assertNear(t, "whole.reference_edges", gotSt["reference_edges"].(float64), expSt["reference_edges"].(float64), 10)
	assertNear(t, "whole.draft_edges", gotSt["draft_edges"].(float64), expSt["draft_edges"].(float64), 10)
	if gotSt["recall"] != nil && expSt["recall"] != nil {
		assertNear(t, "whole.recall", gotSt["recall"].(float64), expSt["recall"].(float64), 0.05)
	}
}

func TestParityMotionReview(t *testing.T) {
	dir, fx := loadParityFixture(t)
	exp := fx["expected"].(map[string]any)["motion_review"].(map[string]any)
	neutral, _, err := ReadFrame(filepath.Join(dir, "motion_neutral_96.png"))
	if err != nil {
		t.Fatal(err)
	}
	turn, _, err := ReadFrame(filepath.Join(dir, "motion_turn_96.png"))
	if err != nil {
		t.Fatal(err)
	}
	assess, _, _, _, err := AssessMotion(
		neutral,
		[]NamedFrame{{Name: "turn", Frame: turn}, {Name: "reset", Frame: neutral}},
		MotionOptions{
			Regions: map[string]Box{"shoulder": {25, 25, 65, 82}},
			Attachments: map[string]AttachmentSpec{
				"lock": {Driver: Box{26, 28, 36, 38}, Follower: Box{27, 60, 37, 70}, SearchPx: 12},
			},
			MarginPx: 7,
		},
	)
	if err != nil {
		t.Fatalf("AssessMotion: %v", err)
	}
	if assess.WorstPose != exp["worst_pose"].(string) {
		t.Errorf("worst_pose = %q, want %q", assess.WorstPose, exp["worst_pose"])
	}
	expFrames := exp["frames"].(map[string]any)
	expTurn := expFrames["turn"].(map[string]any)
	expShoulder := expTurn["regions"].(map[string]any)["shoulder"].(map[string]any)
	gotShoulder := assess.Frames["turn"].Regions["shoulder"]
	if gotShoulder.ProtectedPx != int(expShoulder["protected_px"].(float64)) {
		t.Errorf("shoulder.protected_px = %d, want %v", gotShoulder.ProtectedPx, expShoulder["protected_px"])
	}
	if gotShoulder.ThinnedPx != int(expShoulder["thinned_px"].(float64)) {
		t.Errorf("shoulder.thinned_px = %d, want %v", gotShoulder.ThinnedPx, expShoulder["thinned_px"])
	}
	if gotShoulder.GapPx != int(expShoulder["gap_px"].(float64)) {
		t.Errorf("shoulder.gap_px = %d, want %v", gotShoulder.GapPx, expShoulder["gap_px"])
	}
	if gotShoulder.LargestThinnedComponentPx != int(expShoulder["largest_thinned_component_px"].(float64)) {
		t.Errorf("shoulder.largest_thinned_component_px = %d, want %v", gotShoulder.LargestThinnedComponentPx, expShoulder["largest_thinned_component_px"])
	}
	// Attachment tracking exact offset & status!
	expLock := expTurn["attachments"].(map[string]any)["lock"].(map[string]any)
	gotLock := assess.Frames["turn"].Attachments["lock"]
	if gotLock.Status != expLock["status"].(string) {
		t.Errorf("lock.status = %q, want %q", gotLock.Status, expLock["status"])
	}
	expDrvOff := expLock["driver"].(map[string]any)["offset_xy_px"].([]any)
	if gotLock.Driver.OffsetXYPx != [2]int{int(expDrvOff[0].(float64)), int(expDrvOff[1].(float64))} {
		t.Errorf("lock.driver.offset = %v, want %v", gotLock.Driver.OffsetXYPx, expDrvOff)
	}
	// New dark strokes detected on turn frame.
	if gotShoulder.NewDarkStrokePx == 0 && int(expShoulder["new_dark_stroke_px"].(float64)) > 0 {
		t.Errorf("shoulder.new_dark_stroke_px = 0, want > 0 (py=%v)", expShoulder["new_dark_stroke_px"])
	}
	if assess.VariableThinningPx != int(exp["variable_thinning_px"].(float64)) {
		t.Errorf("variable_thinning_px = %d, want %v", assess.VariableThinningPx, exp["variable_thinning_px"])
	}
	if assess.ChangedThinningPxAcrossSamples != int(exp["changed_thinning_px_across_samples"].(float64)) {
		t.Errorf("changed_thinning_px_across_samples = %d, want %v", assess.ChangedThinningPxAcrossSamples, exp["changed_thinning_px_across_samples"])
	}
}

func TestParityFocusMask(t *testing.T) {
	dir, fx := loadParityFixture(t)
	exp := fx["expected"].(map[string]any)["build_focus_mask"].(map[string]any)
	mask, report, err := BuildFocusMask(filepath.Join(dir, "focus_mask.ora"), "hair", 1, 1)
	if err != nil {
		t.Fatalf("BuildFocusMask: %v", err)
	}
	expRep := exp["report"].(map[string]any)
	gotRep := toJSONMap(t, report)
	for _, k := range []string{"format", "canvas_size", "layer", "excluded_higher_layers", "search_margin_pixels", "occlusion_margin_pixels", "selected_pixels", "selected_bounds_xyxy"} {
		if !reflect.DeepEqual(gotRep[k], expRep[k]) {
			t.Errorf("focus_mask.%s mismatch:\n got: %v\nwant: %v", k, gotRep[k], expRep[k])
		}
	}
	var gotNZ []any
	for y := 0; y < mask.H; y++ {
		for x := 0; x < mask.W; x++ {
			if mask.Pix[y*mask.W+x] != 0 {
				gotNZ = append(gotNZ, []any{float64(x), float64(y)})
			}
		}
	}
	if !reflect.DeepEqual(gotNZ, exp["nonzero_xy"]) {
		t.Errorf("focus_mask nonzero pixels mismatch:\n got: %v\nwant: %v", gotNZ, exp["nonzero_xy"])
	}
}

func TestParityStyle(t *testing.T) {
	dir, fx := loadParityFixture(t)
	exp := fx["expected"].(map[string]any)["reference_style"].(map[string]any)
	refRGBA, _, err := ReadRGBA(filepath.Join(dir, "ref_64.png"))
	if err != nil {
		t.Fatal(err)
	}
	draftRGBA, _, err := ReadRGBA(filepath.Join(dir, "draft_64.png"))
	if err != nil {
		t.Fatal(err)
	}
	baseRGBA, _, err := ReadRGBA(filepath.Join(dir, "base_64.png"))
	if err != nil {
		t.Fatal(err)
	}
	regions := map[string]Box{"swatch": {36, 12, 55, 30}, "all": {6, 6, 58, 58}}
	rep, err := CompareStyleSamples(regions, refRGBA.RGB(), draftRGBA.RGB(), baseRGBA.RGB(), 1)
	if err != nil {
		t.Fatalf("CompareStyleSamples: %v", err)
	}
	got := toJSONMap(t, rep)
	if !reflect.DeepEqual(got, exp) {
		t.Errorf("reference_style exact parity mismatch:\n got: %v\nwant: %v", got, exp)
	}
}

func TestParityLineDetailAndProbes(t *testing.T) {
	dir, fx := loadParityFixture(t)
	expected := fx["expected"].(map[string]any)

	// probe_segments
	lineRGBA, _, err := ReadRGBA(filepath.Join(dir, "line_ref_96x64.png"))
	if err != nil {
		t.Fatal(err)
	}
	segRes, err := ProbeSegments(
		lineRGBA.RGB(), Box{0, 0, 96, 64}, 1,
		map[string][2][2]float64{
			"bar":   {{16, 35}, {80, 35}},
			"empty": {{16, 12}, {80, 12}},
		},
		4, 1.8,
	)
	if err != nil {
		t.Fatalf("ProbeSegments: %v", err)
	}
	if !reflect.DeepEqual(toJSONMap(t, segRes), expected["probe_segments"]) {
		t.Errorf("probe_segments mismatch:\n got: %v\nwant: %v", toJSONMap(t, segRes), expected["probe_segments"])
	}

	// probe_path
	bendRGBA, _, err := ReadRGBA(filepath.Join(dir, "line_bend_96x64.png"))
	if err != nil {
		t.Fatal(err)
	}
	pathRes, err := ProbePath(
		bendRGBA.RGB(), Box{0, 0, 96, 64}, 1,
		[][2]float64{{14, 30}, {38, 30}, {66, 20}, {88, 20}},
		4, 1.8, ProbePathOptions{},
	)
	if err != nil {
		t.Fatalf("ProbePath: %v", err)
	}
	if !reflect.DeepEqual(toJSONMap(t, pathRes), expected["probe_path"]) {
		t.Errorf("probe_path mismatch:\n got: %v\nwant: %v", toJSONMap(t, pathRes), expected["probe_path"])
	}

	// diagnose_line_region
	ref64, _, err := ReadRGBA(filepath.Join(dir, "ref_64.png"))
	if err != nil {
		t.Fatal(err)
	}
	draft64, _, err := ReadRGBA(filepath.Join(dir, "draft_64.png"))
	if err != nil {
		t.Fatal(err)
	}
	dlr, _, _, err := DiagnoseLineRegion(
		ref64.RGB(), draft64.RGB(), Box{0, 0, 64, 64},
		map[string]Box{"stroke": {18, 10, 42, 54}},
		DiagnoseLineRegionOptions{},
	)
	if err != nil {
		t.Fatalf("DiagnoseLineRegion: %v", err)
	}
	if !reflect.DeepEqual(toJSONMap(t, dlr), expected["diagnose_line_region"]) {
		t.Errorf("diagnose_line_region mismatch:\n got: %v\nwant: %v", toJSONMap(t, dlr), expected["diagnose_line_region"])
	}
}

func TestParityAnalyzeReference(t *testing.T) {
	dir, fx := loadParityFixture(t)
	exp := fx["expected"].(map[string]any)["analyze_reference"].(map[string]any)
	tmp := t.TempDir()
	regPath := filepath.Join(tmp, "regions.json")
	probePath := filepath.Join(tmp, "probes.json")
	if err := WriteJSON(regPath, map[string]Box{"stroke": {18, 10, 42, 54}, "swatch": {36, 12, 55, 30}}); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(probePath, map[string]ColorProbeSpec{
		"blue": {BoxXYXY: Box{36, 12, 55, 30}, SwatchRGB: [3]int{140, 160, 200}, MaxChannelDelta: 12},
	}); err != nil {
		t.Fatal(err)
	}
	rep, err := DiagnoseReference(DiagnoseOptions{
		ReferencePath:   filepath.Join(dir, "ref_64.png"),
		DraftPath:       filepath.Join(dir, "draft_64.png"),
		BaselinePath:    filepath.Join(dir, "base_64.png"),
		OutDir:          filepath.Join(tmp, "diag"),
		RegionsPath:     regPath,
		ColorProbesPath: probePath,
		FocusRegion:     "swatch",
		Background:      "#ffffff",
		AlphaMode:       "composite",
		EdgeThreshold:   24,
		EdgeRadius:      3,
		ColorThreshold:  24,
		CellSize:        32,
		MaxHotspots:     8,
		Previews:        0,
	})
	if err != nil {
		t.Fatalf("DiagnoseReference: %v", err)
	}
	got := toJSONMap(t, rep)
	for _, k := range []string{"format", "canvas_size", "settings", "regions", "contour_hotspots", "appearance_hotspots"} {
		if !reflect.DeepEqual(got[k], exp[k]) {
			t.Errorf("analyze_reference.%s mismatch:\n got: %v\nwant: %v", k, got[k], exp[k])
		}
	}
	gotCP := got["color_probes"].(map[string]any)
	expCP := exp["color_probes"].(map[string]any)
	if !reflect.DeepEqual(gotCP["probes"], expCP["probes"]) {
		t.Errorf("analyze_reference.color_probes.probes mismatch:\n got: %v\nwant: %v", gotCP["probes"], expCP["probes"])
	}
}

func TestParityRankAndSuggestHelpers(t *testing.T) {
	_, fx := loadParityFixture(t)
	expSuggest := fx["expected"].(map[string]any)["suggest_paint_color"].(map[string]any)

	grid := SamplingGrid(RectXYWH{403, 711, 9, 10})
	expGrid := expSuggest["sampling_grid"].([]any)
	if len(grid) != len(expGrid) {
		t.Fatalf("sampling_grid len = %d, want %d", len(grid), len(expGrid))
	}
	for i, gs := range grid {
		row := expGrid[i].([]any)
		pt := row[0].([]any)
		fold := int(row[1].(float64))
		if gs.Point != [2]int{int(pt[0].(float64)), int(pt[1].(float64))} || gs.Fold != fold {
			t.Fatalf("grid[%d] = %+v, want %v", i, gs, row)
		}
	}

	hits := map[[2]int]*PickHit{
		{0, 0}: {AlphaQ16: 65535, Object: PickObject{ID: "center", Kind: "mark", EditOperations: []string{"set_material_rgb"}, RequiredWriteIDs: []string{"center"}}},
		{1, 0}: {AlphaQ16: 65535, Object: PickObject{ID: "center", Kind: "mark", EditOperations: []string{"set_material_rgb"}, RequiredWriteIDs: []string{"center"}}},
		{2, 0}: {AlphaQ16: 65535, Object: PickObject{ID: "petal", Kind: "mark", EditOperations: []string{"set_material_rgb"}, RequiredWriteIDs: []string{"petal"}}},
	}
	mask := NewGray(3, 1)
	mask.Pix = []uint8{255, 255, 0}
	st, choices := IdentifyMissingMark(
		[]GridSample{{Point: [2]int{0, 0}, Fold: 0}, {Point: [2]int{1, 0}, Fold: 1}, {Point: [2]int{2, 0}, Fold: 0}},
		hits, mask, [2]int{0, 0},
	)
	if st != "" || len(choices) != 1 || choices[0].ID != "center" || choices[0].MissingSampleHits != 2 || !choices[0].CanRecolor {
		t.Errorf("IdentifyMissingMark = (%q, %+v)", st, choices)
	}
	before := SwatchMaskSummary{ReferenceMatchPixels: 20, SharedMatchPixels: 10, ExtraMatchPixels: 0}
	if SwatchImproves(before, SwatchMaskSummary{ReferenceMatchPixels: 20, SharedMatchPixels: 12, ExtraMatchPixels: 5}) != expSuggest["swatch_improves_worse"].(bool) {
		t.Errorf("swatch_improves_worse mismatch")
	}
	if SwatchImproves(before, SwatchMaskSummary{ReferenceMatchPixels: 20, SharedMatchPixels: 12, ExtraMatchPixels: 3}) != expSuggest["swatch_improves_better"].(bool) {
		t.Errorf("swatch_improves_better mismatch")
	}
}
