package refdiag

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fillRGBARect(img *RGBA, box Box, c [4]uint8) {
	for y := box[1]; y < box[3]; y++ {
		for x := box[0]; x < box[2]; x++ {
			o := (y*img.W + x) * 4
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = c[0], c[1], c[2], c[3]
		}
	}
}

func fillRGBRect(img *RGB, box Box, c [3]uint8) {
	for y := box[1]; y < box[3]; y++ {
		for x := box[0]; x < box[2]; x++ {
			o := (y*img.W + x) * 3
			img.Pix[o], img.Pix[o+1], img.Pix[o+2] = c[0], c[1], c[2]
		}
	}
}

func TestRegistrationScaleCropAndErrors(t *testing.T) {
	tmp := t.TempDir()
	// Source 64x64 with a known panel and distinct marker pixels.
	src := NewRGBA(64, 64)
	fillRGBARect(src, Box{0, 0, 64, 64}, [4]uint8{240, 230, 210, 255})
	fillRGBARect(src, Box{20, 20, 40, 40}, [4]uint8{180, 40, 60, 255})
	canvas := NewRGBA(20, 20)
	fillRGBARect(canvas, Box{0, 0, 20, 20}, [4]uint8{255, 255, 255, 255})
	srcPath := filepath.Join(tmp, "src.png")
	canPath := filepath.Join(tmp, "can.png")
	if err := WritePNG(srcPath, src.ToImage()); err != nil {
		t.Fatal(err)
	}
	if err := WritePNG(canPath, canvas.ToImage()); err != nil {
		t.Fatal(err)
	}

	// 2x scale similarity fit inside an artwork panel and canvas box.
	anchors := map[string]Landmark{
		"a": {CanvasXY: [2]float64{2, 2}, SourceXY: [2]float64{14, 14}},
		"b": {CanvasXY: [2]float64{12, 2}, SourceXY: [2]float64{34, 14}},
		"c": {CanvasXY: [2]float64{2, 12}, SourceXY: [2]float64{14, 34}},
	}
	panel := Box{8, 8, 56, 56}
	cbox := Box{2, 2, 18, 18}
	outDir := filepath.Join(tmp, "out")
	res, err := RegisterReference(srcPath, canPath, anchors, outDir, RegistrationOptions{
		SampleScale:      2,
		SourceArtworkBox: &panel,
		CanvasBox:        &cbox,
	})
	if err != nil {
		t.Fatalf("RegisterReference: %v", err)
	}
	assertNear(t, "scale", res.SourcePixelsPerCanvasPixel, 2.0, 1e-6)
	assertNear(t, "rms", res.FittedLandmarkRMSCanvasPx, 0.0, 1e-6)
	if res.AlignedSampleScale != 2 {
		t.Fatalf("aligned_sample_scale = %d, want 2", res.AlignedSampleScale)
	}
	aligned, _, err := ReadRGBA(res.Aligned)
	if err != nil {
		t.Fatal(err)
	}
	if aligned.W != 32 || aligned.H != 32 {
		t.Fatalf("aligned size = %dx%d, want 32x32", aligned.W, aligned.H)
	}
	// Calling again on the same output dir must fail without overwriting.
	if _, err := RegisterReference(srcPath, canPath, anchors, outDir, RegistrationOptions{}); err == nil {
		t.Fatalf("expected FileExists error on repeated output dir")
	}
	// Out-of-panel landmark must fail.
	badPanel := Box{20, 20, 56, 56}
	if _, _, err := FitRegistration(anchors, 20, 20, 64, 64, &badPanel, nil); err == nil {
		t.Fatalf("expected error for landmark outside panel")
	}
	// Fewer than 2 landmarks must fail.
	if _, _, err := FitRegistration(map[string]Landmark{"a": anchors["a"]}, 20, 20, 64, 64, nil, nil); err == nil {
		t.Fatalf("expected error for single landmark")
	}
}

func TestReferenceInkValidationAndRoundTrip(t *testing.T) {
	// Transparent image must be rejected.
	trans := NewRGBA(16, 16)
	var buf bytes.Buffer
	_ = png.Encode(&buf, trans.ToImage())
	if _, err := ReadInkReference(buf.Bytes()); err == nil {
		t.Fatalf("expected error for transparent ink reference")
	}

	// Valid opaque image -> ExtractReferenceInk writes JSON exclusively.
	tmp := t.TempDir()
	img := NewRGB(48, 48, [3]uint8{235, 228, 215})
	fillRGBRect(img, Box{8, 8, 40, 40}, [3]uint8{150, 140, 130})
	fillRGBRect(img, Box{18, 12, 22, 38}, [3]uint8{40, 35, 38})
	refPath := filepath.Join(tmp, "ref.png")
	guidePath := filepath.Join(tmp, "guide.json")
	planPath := filepath.Join(tmp, "plan.json")
	if err := WritePNG(refPath, img.ToImage()); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(guidePath, InkGuide{
		Title: "Study",
		Regions: []InkRegion{
			{Name: "hair", PolygonXY: [][2]float64{{10, 10}, {38, 10}, {38, 38}, {10, 38}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	plan, err := ExtractReferenceInk(refPath, guidePath, planPath)
	if err != nil {
		t.Fatalf("ExtractReferenceInk: %v", err)
	}
	if plan.Format != "dezirobroso-plan-p0b-v1" || len(plan.Layers) < 2 {
		t.Fatalf("unexpected plan: format=%s layers=%d", plan.Format, len(plan.Layers))
	}
	// Exclusive write fails on second call.
	if _, err := ExtractReferenceInk(refPath, guidePath, planPath); err == nil {
		t.Fatalf("expected error when plan.json already exists")
	}
}

func TestLikenessReviewFilesAndPrevious(t *testing.T) {
	tmp := t.TempDir()
	ref := NewRGBA(48, 48)
	fillRGBARect(ref, Box{6, 6, 42, 42}, [4]uint8{220, 200, 195, 255})
	fillRGBARect(ref, Box{20, 10, 23, 38}, [4]uint8{50, 40, 45, 255})
	prev := ref.Clone()
	fillRGBARect(prev, Box{10, 10, 38, 38}, [4]uint8{150, 130, 125, 255})
	cur := ref.Clone()
	fillRGBARect(cur, Box{24, 10, 27, 38}, [4]uint8{50, 40, 45, 255})

	refP, prevP, curP := filepath.Join(tmp, "r.png"), filepath.Join(tmp, "p.png"), filepath.Join(tmp, "c.png")
	_ = WritePNG(refP, ref.ToImage())
	_ = WritePNG(prevP, prev.ToImage())
	_ = WritePNG(curP, cur.ToImage())

	outDir := filepath.Join(tmp, "like")
	res, err := ReviewLikeness(refP, curP, outDir, map[string]Box{"mid": {8, 8, 40, 40}}, LikenessOptions{
		PreviousPath: prevP,
	})
	if err != nil {
		t.Fatalf("ReviewLikeness: %v", err)
	}
	if res.Previous == nil {
		t.Fatalf("expected previous comparison in likeness report")
	}
	for _, p := range []string{res.Report, res.Evidence, res.Difference} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing output %s: %v", p, err)
		}
	}
	// Invalid tolerance rejected.
	if _, err := ReviewLikeness(refP, curP, filepath.Join(tmp, "bad"), nil, LikenessOptions{LineTolerancePx: 20}); err == nil {
		t.Fatalf("expected error for tolerance > 12")
	}
}

func TestMotionReviewFilesAndIntermittent(t *testing.T) {
	tmp := t.TempDir()
	neutral := NewRGBA(64, 64)
	fillRGBARect(neutral, Box{6, 6, 58, 58}, [4]uint8{220, 190, 180, 255})
	poseA := neutral.Clone()
	fillRGBARect(poseA, Box{28, 22, 30, 42}, [4]uint8{220, 190, 180, 100})
	poseB := neutral.Clone()

	nP, aP, bP := filepath.Join(tmp, "n.png"), filepath.Join(tmp, "a.png"), filepath.Join(tmp, "b.png")
	_ = WritePNG(nP, neutral.ToImage())
	_ = WritePNG(aP, poseA.ToImage())
	_ = WritePNG(bP, poseB.ToImage())

	res, err := ReviewMotion(nP, []NamedFramePath{
		{Name: "a", Path: aP}, {Name: "b", Path: bP}, {Name: "a2", Path: aP},
	}, filepath.Join(tmp, "mot"), MotionOptions{MarginPx: 6, AlphaFloor: 240})
	if err != nil {
		t.Fatalf("ReviewMotion: %v", err)
	}
	if res.WorstPose != "a" {
		t.Errorf("worst_pose = %q, want a", res.WorstPose)
	}
	if res.SampleTransitions != 2 || res.VariableThinningPx == 0 || res.ChangedThinningPxAcrossSamples != 2*res.VariableThinningPx {
		t.Errorf("unexpected transitions: %+v", res.MotionAssessment)
	}
	for _, p := range []string{res.Report, res.Evidence, res.DarkStrokeEvidence} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}
}

func TestFocusMaskWriteAndRejects(t *testing.T) {
	tmp := t.TempDir()
	oraPath := filepath.Join(tmp, "flat.ora")
	// Build an ORA with a multiply layer above target to confirm rejection.
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w1, _ := zw.Create("stack.xml")
	_, _ = w1.Write([]byte(`<image w="8" h="8"><stack><layer name="shade" src="data/s.png" composite-op="svg:multiply"/><layer name="base" src="data/b.png"/></stack></image>`))
	layerImg := NewRGBA(8, 8)
	fillRGBARect(layerImg, Box{2, 2, 6, 6}, [4]uint8{100, 100, 100, 255})
	var pb bytes.Buffer
	_ = png.Encode(&pb, layerImg.ToImage())
	for _, n := range []string{"data/s.png", "data/b.png"} {
		fw, _ := zw.Create(n)
		_, _ = fw.Write(pb.Bytes())
	}
	_ = zw.Close()
	_ = os.WriteFile(oraPath, zb.Bytes(), 0o644)

	if _, _, err := BuildFocusMask(oraPath, "base", 0, 0); err == nil {
		t.Fatalf("expected error for multiply layer above target")
	}
	// Valid WriteFocusMask using parity ORA if present, or synthetic ORA.
	validORA := filepath.Join(tmp, "ok.ora")
	zb.Reset()
	zw = zip.NewWriter(&zb)
	w1, _ = zw.Create("stack.xml")
	_, _ = w1.Write([]byte(`<image w="8" h="8"><stack><layer name="base" src="data/b.png"/></stack></image>`))
	fw, _ := zw.Create("data/b.png")
	_, _ = fw.Write(pb.Bytes())
	_ = zw.Close()
	_ = os.WriteFile(validORA, zb.Bytes(), 0o644)

	outPNG := filepath.Join(tmp, "mask.png")
	rep, err := WriteFocusMask(validORA, "base", outPNG, 1, 0)
	if err != nil {
		t.Fatalf("WriteFocusMask: %v", err)
	}
	if rep.SelectedPixels != 36 || rep.SelectedBoundsXYXY != (Box{1, 1, 7, 7}) || rep.Mask == nil {
		t.Errorf("unexpected focus mask report: %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(tmp, "mask.json")); err != nil {
		t.Errorf("missing sibling mask.json: %v", err)
	}
}

func TestDiagnoseLineRegionAdvancedOptions(t *testing.T) {
	// Horizontal dark stroke at y=28 in ref & supporting, shifted to y=31 in painting, intact in lineart.
	ref := NewRGB(96, 64, [3]uint8{230, 230, 230})
	fillRGBRect(ref, Box{14, 27, 82, 29}, [3]uint8{40, 40, 40})
	sup := ref.Clone()
	lineart := ref.Clone()
	painting := NewRGB(96, 64, [3]uint8{230, 230, 230})
	fillRGBRect(painting, Box{14, 31, 82, 33}, [3]uint8{40, 40, 40})

	// Test centerline + supporting_reference + lineart paint stages + nearby + pickers.
	extraPicker := func(pts [][2]int) map[[2]int]*PickHit {
		m := make(map[[2]int]*PickHit, len(pts))
		for _, pt := range pts {
			m[pt] = &PickHit{
				Object:    PickObject{ID: "line-1", LayerID: "l-ink", Stage: "lineart"},
				LayerName: "Ink",
				AlphaQ16:  65535,
			}
		}
		return m
	}
	stackPicker := func(pts [][2]int) map[[2]int]PickStackRecord {
		m := make(map[[2]int]PickStackRecord, len(pts))
		for _, pt := range pts {
			m[pt] = PickStackRecord{
				XY: pt,
				Hits: []PickHit{
					{Object: PickObject{ID: "fill-1", LayerID: "l-base", Stage: "base"}, AlphaQ16: 65535},
					{Object: PickObject{ID: "line-1", LayerID: "l-ink", Stage: "lineart"}, AlphaQ16: 65535, CoveredByOpaque: true},
				},
			}
		}
		return m
	}
	detail, _, diff, err := DiagnoseLineRegion(ref, painting, Box{0, 0, 96, 64}, map[string]Box{"bar": {12, 16, 84, 48}}, DiagnoseLineRegionOptions{
		Centerline:           true,
		SupportingReference:  sup,
		Lineart:              lineart,
		NearbyRadiusCanvasPx: 5,
		ExtraLinePicker:      extraPicker,
		PaintStackPicker:     stackPicker,
	})
	if err != nil {
		t.Fatalf("DiagnoseLineRegion: %v", err)
	}
	if diff.W != 96 || diff.H != 64 {
		t.Errorf("unexpected diff size %dx%d", diff.W, diff.H)
	}
	if _, ok := detail["paint_occlusion"]; !ok {
		t.Errorf("missing paint_occlusion in detail")
	}
	if _, ok := detail["nearby_line_hotspots"]; !ok {
		t.Errorf("missing nearby_line_hotspots in detail")
	}
	if _, ok := detail["paint_stage_hotspots"]; !ok {
		t.Errorf("missing paint_stage_hotspots in detail")
	}

	// CompareGuidedPaths
	samples := map[string][][2]int{}
	gRep, gImg, err := CompareGuidedPaths(ref, lineart, painting, Box{0, 0, 96, 64}, 1, map[string][][2]float64{
		"bar": {{18, 28}, {48, 28}, {76, 28}},
	}, GuidedPathsOptions{SupportingReference: sup, LineartOnlySamples: samples})
	if err != nil {
		t.Fatalf("CompareGuidedPaths: %v", err)
	}
	if gImg.W != 96 || gRep.ReferenceCount != 2 || gRep.Paths["bar"].SampleCounts["lineart_only"] == 0 {
		t.Errorf("unexpected guided paths report: %+v", gRep.Paths["bar"].SampleCounts)
	}
}

func TestRankReferencePreviewsAndBuildReview(t *testing.T) {
	tmp := t.TempDir()
	ref := NewRGBA(24, 24)
	fillRGBARect(ref, Box{0, 0, 24, 24}, [4]uint8{100, 100, 100, 255})
	base := ref.Clone()
	fillRGBARect(base, Box{4, 6, 5, 7}, [4]uint8{160, 100, 100, 255})
	fillRGBARect(base, Box{6, 6, 7, 7}, [4]uint8{130, 100, 100, 255})

	refP := filepath.Join(tmp, "ref.png")
	baseP := filepath.Join(tmp, "base.png")
	regP := filepath.Join(tmp, "regions.json")
	maskP := filepath.Join(tmp, "mask.png")
	_ = WritePNG(refP, ref.ToImage())
	_ = WritePNG(baseP, base.ToImage())
	_ = WriteJSON(regP, map[string]Box{"brow": {2, 2, 12, 12}})
	m := NewGray(24, 24)
	m.Pix[6*24+4] = 255
	m.Pix[6*24+6] = 255
	_ = WritePNG(maskP, m.ToImage())

	makePrev := func(name string, edits map[[2]int][4]uint8) string {
		d := base.Clone()
		minX, minY, maxX, maxY := 999, 999, -1, -1
		for xy, c := range edits {
			fillRGBARect(d, Box{xy[0], xy[1], xy[0] + 1, xy[1] + 1}, c)
			minX, minY = min(minX, xy[0]), min(minY, xy[1])
			maxX, maxY = max(maxX, xy[0]), max(maxY, xy[1])
		}
		hdr := fmt.Sprintf("dezirobroso-render-v1\n%q\n24 24\nstraight-alpha RGBA8\n", "fixture")
		dir := filepath.Join(tmp, name)
		_ = WritePNG(filepath.Join(dir, "preview.png"), d.ToImage())
		_ = WriteJSON(filepath.Join(dir, "observation.json"), map[string]any{
			"render_profile":          "fixture",
			"base":                    map[string]any{"number": 2, "blob_sha256": strings.Repeat("a", 64)},
			"candidate_digest":        SHA256Hex([]byte(name)),
			"baseline_render_digest":  SHA256Hex(append([]byte(hdr), base.Pix...)),
			"candidate_render_digest": SHA256Hex(append([]byte(hdr), d.Pix...)),
			"changed_pixels":          len(edits),
			"bounds_xywh":             [4]int{minX, minY, maxX - minX + 1, maxY - minY + 1},
		})
		return dir
	}

	best := makePrev("best", map[[2]int][4]uint8{{4, 6}: {100, 100, 100, 255}, {6, 6}: {100, 100, 100, 255}})
	weak := makePrev("weak", map[[2]int][4]uint8{{4, 6}: {130, 100, 100, 255}})
	spill := makePrev("spill", map[[2]int][4]uint8{{4, 6}: {100, 100, 100, 255}, {6, 6}: {100, 100, 100, 255}, {5, 7}: {99, 100, 100, 255}})

	outJSON := filepath.Join(tmp, "ranking.json")
	rep, err := RankReferencePreviews(RankPreviewsOptions{
		ReferencePath: refP,
		BaselinePath:  baseP,
		PreviewDirs:   []string{spill, weak, best},
		RegionsPath:   regP,
		FocusRegion:   "brow",
		FocusMaskPath: maskP,
		Background:    "#ffffff",
		AlphaMode:     "composite",
		OutPath:       outJSON,
	})
	if err != nil {
		t.Fatalf("RankReferencePreviews: %v", err)
	}
	if rep.Status != "improved" || rep.SelectedPreview == nil || filepath.Base(*rep.SelectedPreview) != "best" {
		t.Fatalf("unexpected rank result: status=%s selected=%v", rep.Status, rep.SelectedPreview)
	}
	if len(rep.RankedPreviews) != 2 || filepath.Base(rep.RankedPreviews[1]) != "weak" {
		t.Fatalf("unexpected ranked order: %v", rep.RankedPreviews)
	}
	if rep.Candidates[0].Status != "outside_focus" {
		t.Errorf("spill status = %q, want outside_focus", rep.Candidates[0].Status)
	}

	// BuildReferenceReview
	swap := false
	key, err := BuildReferenceReview(refP, baseP, filepath.Join(weak, "preview.png"), filepath.Join(tmp, "review"), ReferenceReviewOptions{
		RegionsPath: regP,
		ShuffleSwap: &swap,
	})
	if err != nil {
		t.Fatalf("BuildReferenceReview: %v", err)
	}
	if key.Format != "dezirobroso-reference-review-v1" || len(key.Boards) != 2 {
		t.Errorf("unexpected review key: %+v", key)
	}
}

func TestSuggestPaintColorEndToEndStubbed(t *testing.T) {
	tmp := t.TempDir()
	ref := NewRGBA(32, 32)
	fillRGBARect(ref, Box{0, 0, 32, 32}, [4]uint8{200, 180, 160, 255})
	fillRGBARect(ref, Box{8, 8, 24, 24}, [4]uint8{90, 120, 200, 255})
	base := NewRGBA(32, 32)
	fillRGBARect(base, Box{0, 0, 32, 32}, [4]uint8{200, 180, 160, 255})
	fillRGBARect(base, Box{8, 8, 24, 24}, [4]uint8{180, 120, 120, 255})

	refP := filepath.Join(tmp, "ref.png")
	_ = WritePNG(refP, ref.ToImage())
	revObj := map[string]any{"number": float64(1), "blob_sha256": strings.Repeat("b", 64)}
	identity := map[string]any{
		"project_id":     "proj-1",
		"revision_id":    "r001",
		"revision":       revObj,
		"render_profile": "default",
	}

	stub := func(engine string, args ...string) (map[string]any, error) {
		switch args[0] {
		case "inspect":
			return map[string]any{
				"project_id": "proj-1", "revision_id": "r001", "revision": revObj, "render_profile": "default",
				"canvas": []any{float64(32), float64(32)},
				"stages": []any{map[string]any{
					"id":    "base",
					"marks": []any{map[string]any{"id": "patch-1", "color": "#b47878"}},
				}},
			}, nil
		case "export":
			outPath := args[len(args)-2]
			_ = WritePNG(outPath, base.ToImage())
			return identity, nil
		case "pick":
			var ptsPath string
			for i := range args {
				if args[i] == "-points" {
					ptsPath = args[i+1]
				}
			}
			raw, _ := os.ReadFile(ptsPath)
			var pts [][2]int
			_ = json.Unmarshal(raw, &pts)
			recs := make([]any, len(pts))
			for i, pt := range pts {
				recs[i] = map[string]any{
					"xy": []any{float64(pt[0]), float64(pt[1])},
					"hits": []any{map[string]any{
						"alpha_q16": float64(65535),
						"object": map[string]any{
							"id": "patch-1", "layer_id": "l1", "stage": "base", "kind": "mark",
							"edit_operations": []any{"set_material_rgb"}, "required_write_ids": []any{"patch-1"},
						},
					}},
				}
			}
			return map[string]any{
				"project_id": "proj-1", "revision_id": "r001", "revision": revObj, "render_profile": "default",
				"points": recs,
			}, nil
		case "preview":
			var outDir string
			for i := range args {
				if args[i] == "-out" {
					outDir = args[i+1]
				}
			}
			hdr := "dezirobroso-render-v1\n\"default\"\n32 32\nstraight-alpha RGBA8\n"
			candDigest := SHA256Hex([]byte("cand-1"))
			_ = WritePNG(filepath.Join(outDir, "preview.png"), ref.ToImage())
			_ = WriteJSON(filepath.Join(outDir, "observation.json"), map[string]any{
				"render_profile":          "default",
				"base":                    revObj,
				"candidate_digest":        candDigest,
				"baseline_render_digest":  SHA256Hex(append([]byte(hdr), base.Pix...)),
				"candidate_render_digest": SHA256Hex(append([]byte(hdr), ref.Pix...)),
				"changed_pixels":          16 * 16,
				"bounds_xywh":             [4]int{8, 8, 16, 16},
			})
			return map[string]any{
				"base":             revObj,
				"candidate_digest": candDigest,
				"actual_write_ids": []any{"patch-1"},
				"pixel_guard":      map[string]any{"outside": map[string]any{"changed_pixels": float64(0)}},
			}, nil
		}
		return nil, fmt.Errorf("unexpected cmd %v", args)
	}

	rect := RectXYWH{8, 8, 16, 16}
	rep, err := SuggestPaintColor(SuggestColorOptions{
		ReferencePath: refP,
		ProjectDir:    filepath.Join(tmp, "proj"),
		OutDir:        filepath.Join(tmp, "suggest"),
		MarkID:        "patch-1",
		SampleRect:    &rect,
		Runner:        stub,
	})
	if err != nil {
		t.Fatalf("SuggestPaintColor: %v", err)
	}
	if rep["status"] != "improved" || rep["fitted_color"] != "#5a78c8" {
		t.Fatalf("unexpected suggest report: status=%v fitted=%v", rep["status"], rep["fitted_color"])
	}
}

func TestCIEDE2000ReferenceValues(t *testing.T) {
	// Sharma et al. (2005) Table 1 pair #1:
	// (50.0, 2.6772, -79.7751) vs (50.0, 0.0, -82.7485) -> ΔE00 = 2.0425
	d := CIEDE2000(
		[]float64{50.0, 2.6772, -79.7751},
		[]float64{50.0, 0.0, -82.7485},
		1, 1,
	)
	if math.Abs(d[0]-2.0425) > 1e-4 {
		t.Fatalf("CIEDE2000 pair #1 = %.6f, want 2.0425", d[0])
	}
}

func TestDiagnoseReferenceProjectLinkingRevisionAndProposal(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ref := NewRGBA(64, 64)
	fillRGBARect(ref, Box{0, 0, 64, 64}, [4]uint8{220, 210, 200, 255})
	fillRGBARect(ref, Box{16, 16, 48, 48}, [4]uint8{40, 80, 180, 255})
	base := ref.Clone()
	fillRGBARect(base, Box{20, 20, 44, 44}, [4]uint8{180, 70, 70, 255})
	draft := ref.Clone()
	fillRGBARect(draft, Box{22, 22, 42, 42}, [4]uint8{120, 80, 130, 255})

	refP := filepath.Join(tmp, "ref.png")
	baseP := filepath.Join(tmp, "base.png")
	draftP := filepath.Join(tmp, "draft.png")
	cleanP := filepath.Join(tmp, "clean.png")
	regP := filepath.Join(tmp, "regions.json")
	probesP := filepath.Join(tmp, "probes.json")
	propFile := filepath.Join(tmp, "proposal.json")
	_ = WritePNG(refP, ref.ToImage())
	_ = WritePNG(baseP, base.ToImage())
	_ = WritePNG(draftP, draft.ToImage())
	_ = WritePNG(cleanP, ref.ToImage())
	_ = WriteJSON(regP, map[string]Box{"center": {12, 12, 52, 52}})
	_ = WriteJSON(probesP, map[string]any{
		"blue": map[string]any{"box_xyxy": []int{16, 16, 48, 48}, "swatch_rgb": []int{40, 80, 180}, "max_channel_delta": 12},
	})
	_ = os.WriteFile(propFile, []byte(`{"proposal":true}`), 0o644)

	revObj := map[string]any{"number": float64(1), "blob_sha256": strings.Repeat("c", 64)}
	hdr := "dezirobroso-render-v1\n\"default\"\n64 64\nstraight-alpha RGBA8\n"
	candDigest := SHA256Hex([]byte("cand-dirty"))
	baseDigest := SHA256Hex(append([]byte(hdr), base.Pix...))
	draftDigest := SHA256Hex(append([]byte(hdr), draft.Pix...))
	obsDirty := filepath.Join(tmp, "obs-dirty.json")
	_ = WriteJSON(obsDirty, map[string]any{
		"render_profile":          "default",
		"base":                    revObj,
		"candidate_digest":        candDigest,
		"baseline_render_digest":  baseDigest,
		"candidate_render_digest": draftDigest,
		"changed_pixels":          24 * 24,
		"bounds_xywh":             [4]int{20, 20, 24, 24},
	})

	// Clean proposal observation (candidate == reference, baseline == reference => 0 changes, 0 hotspots).
	refDigest := SHA256Hex(append([]byte(hdr), ref.Pix...))
	candCleanDigest := SHA256Hex([]byte("cand-clean"))
	obsClean := filepath.Join(tmp, "obs-clean.json")
	_ = WriteJSON(obsClean, map[string]any{
		"render_profile":          "default",
		"base":                    revObj,
		"candidate_digest":        candCleanDigest,
		"baseline_render_digest":  refDigest,
		"candidate_render_digest": refDigest,
		"changed_pixels":          0,
		"bounds_xywh":             [4]int{0, 0, 0, 0},
	})

	exportImg := draft
	activeCandDigest := candDigest
	activeRenderDigest := draftDigest
	propPickCalls := 0

	stub := func(engine string, args ...string) (map[string]any, error) {
		switch args[0] {
		case "capabilities":
			return map[string]any{"pixel_pick_max_points": float64(64)}, nil
		case "export":
			outPath := args[len(args)-2]
			_ = WritePNG(outPath, exportImg.ToImage())
			return map[string]any{
				"project_id": "proj-link", "revision_id": "r001", "revision": revObj, "render_profile": "default",
			}, nil
		case "pick":
			isProposal := false
			var ptsPath, atArg string
			for i := range args {
				if args[i] == "-proposal" {
					isProposal = true
				}
				if args[i] == "-points" {
					ptsPath = args[i+1]
				}
				if args[i] == "-at" {
					atArg = args[i+1]
				}
			}
			if isProposal {
				propPickCalls++
			}
			baseResp := map[string]any{
				"project_id": "proj-link", "revision_id": "r001", "revision": revObj, "render_profile": "default",
			}
			if isProposal {
				baseResp["base"] = revObj
				baseResp["candidate_digest"] = activeCandDigest
				baseResp["candidate_render_digest"] = activeRenderDigest
				baseResp["actual_write_ids"] = []any{"patch-blue"}
			}
			if atArg != "" {
				baseResp["xy"] = []any{float64(0), float64(0)}
				baseResp["hits"] = []any{}
				return baseResp, nil
			}
			raw, _ := os.ReadFile(ptsPath)
			var pts [][2]int
			_ = json.Unmarshal(raw, &pts)
			recs := make([]any, len(pts))
			for i, pt := range pts {
				recs[i] = map[string]any{
					"xy": []any{float64(pt[0]), float64(pt[1])},
					"hits": []any{map[string]any{
						"alpha_q16": float64(65535),
						"object":    map[string]any{"id": "patch-blue", "layer_id": "l-base", "stage": "base"},
					}},
				}
			}
			baseResp["points"] = recs
			return baseResp, nil
		}
		return nil, fmt.Errorf("unexpected cmd %v", args)
	}

	// 1. Revision mode linking
	repRev, err := DiagnoseReference(DiagnoseOptions{
		ReferencePath:   refP,
		DraftPath:       draftP,
		OutDir:          filepath.Join(tmp, "out-rev"),
		RegionsPath:     regP,
		ColorProbesPath: probesP,
		LineDetail:      true,
		Previews:        1,
		DraftProject:    projDir,
		DraftRev:        "r001",
		Runner:          stub,
	})
	if err != nil {
		t.Fatalf("DiagnoseReference revision mode: %v", err)
	}
	pl, ok := repRev["project_linking"].(map[string]any)
	if !ok {
		t.Fatalf("missing project_linking in revision mode report")
	}
	srcs := pl["sources"].(map[string]any)
	draftSrc := srcs["draft"].(map[string]any)
	if draftSrc["verified_matching_rgba_pixels"] != true || draftSrc["project_id"] != "proj-link" {
		t.Fatalf("unexpected draft source: %v", draftSrc)
	}
	appSpots := repRev["appearance_hotspots"].([]RegionMeasurement)
	if len(appSpots) == 0 || len(appSpots[0].ProjectSamples["interior_color_error"]) == 0 {
		t.Fatalf("expected project_samples on appearance_hotspots: %+v", appSpots)
	}
	cpMap := repRev["color_probes"].(map[string]any)["probes"].(map[string]*ColorProbeResult)
	if len(cpMap["blue"].ProjectSamples["reference_only"]) == 0 {
		t.Fatalf("expected project_samples on color probe blue: %+v", cpMap["blue"])
	}

	// 2. Proposal mode linking (dirty proposal with edit_error_map + previews)
	exportImg = base
	repProp, err := DiagnoseReference(DiagnoseOptions{
		ReferencePath:          refP,
		DraftPath:              draftP,
		OutDir:                 filepath.Join(tmp, "out-prop"),
		BaselinePath:           baseP,
		BaselineProject:        projDir,
		DraftProposal:          propFile,
		PreviewObservationPath: obsDirty,
		RegionsPath:            regP,
		FocusRegion:            "center",
		Previews:               1,
		Runner:                 stub,
	})
	if err != nil {
		t.Fatalf("DiagnoseReference proposal mode: %v", err)
	}
	propSrc := repProp["project_linking"].(map[string]any)["sources"].(map[string]any)["draft"].(map[string]any)
	if propSrc["verified_matching_rgba_pixels"] != true || len(propSrc["actual_write_ids"].([]any)) != 1 {
		t.Fatalf("unexpected proposal draft source: %v", propSrc)
	}
	errMap := repProp["comparison"].(map[string]any)["edit_error_map"].(map[string]any)
	insideSpot := errMap["hotspots"].(map[string]map[string]any)["inside_focus"]
	if _, ok := insideSpot["project_samples"]; !ok {
		t.Fatalf("expected project_samples on edit_error_map hotspot: %v", insideSpot)
	}

	// 3. Clean proposal mode (0 hotspot errors -> fallback pick at (0,0) must still verify proposal!)
	exportImg = ref
	activeCandDigest = candCleanDigest
	activeRenderDigest = refDigest
	propPickCalls = 0
	repClean, err := DiagnoseReference(DiagnoseOptions{
		ReferencePath:          refP,
		DraftPath:              cleanP,
		OutDir:                 filepath.Join(tmp, "out-clean"),
		BaselinePath:           cleanP,
		BaselineProject:        projDir,
		DraftProposal:          propFile,
		PreviewObservationPath: obsClean,
		Runner:                 stub,
	})
	if err != nil {
		t.Fatalf("DiagnoseReference clean proposal: %v", err)
	}
	if propPickCalls == 0 {
		t.Fatalf("expected fallback proposal pick call on clean comparison")
	}
	cleanSrc := repClean["project_linking"].(map[string]any)["sources"].(map[string]any)["draft"].(map[string]any)
	if cleanSrc["verified_matching_rgba_pixels"] != true {
		t.Fatalf("clean proposal not verified: %v", cleanSrc)
	}
}

func TestDiagnoseReferenceEdgeRadiusAndOutputCollision(t *testing.T) {
	tmp := t.TempDir()
	img := NewRGBA(32, 32)
	fillRGBARect(img, Box{0, 0, 32, 32}, [4]uint8{200, 200, 200, 255})
	refP := filepath.Join(tmp, "ref.png")
	draftP := filepath.Join(tmp, "draft.png")
	_ = WritePNG(refP, img.ToImage())
	_ = WritePNG(draftP, img.ToImage())

	// Setting ColorThreshold alone must still default EdgeRadius to 3.
	rep1, err := DiagnoseReference(DiagnoseOptions{
		ReferencePath:  refP,
		DraftPath:      draftP,
		OutDir:         filepath.Join(tmp, "o1"),
		ColorThreshold: 12,
	})
	if err != nil {
		t.Fatalf("DiagnoseReference default edge radius: %v", err)
	}
	if rep1["settings"].(map[string]any)["edge_match_radius_pixels"] != 3 {
		t.Fatalf("edge_match_radius_pixels = %v, want 3", rep1["settings"].(map[string]any)["edge_match_radius_pixels"])
	}

	// Explicit EdgeRadiusSet with EdgeRadius=0 must keep 0.
	rep2, err := DiagnoseReference(DiagnoseOptions{
		ReferencePath: refP,
		DraftPath:     draftP,
		OutDir:        filepath.Join(tmp, "o2"),
		EdgeRadius:    0,
		EdgeRadiusSet: true,
	})
	if err != nil {
		t.Fatalf("DiagnoseReference explicit edge radius 0: %v", err)
	}
	if rep2["settings"].(map[string]any)["edge_match_radius_pixels"] != 0 {
		t.Fatalf("edge_match_radius_pixels = %v, want 0", rep2["settings"].(map[string]any)["edge_match_radius_pixels"])
	}

	// Output collision with planned preview file must be rejected.
	outCol := filepath.Join(tmp, "col")
	_ = os.MkdirAll(outCol, 0o755)
	colDraft := filepath.Join(outCol, "contour-01.png")
	_ = WritePNG(colDraft, img.ToImage())
	if _, err := DiagnoseReference(DiagnoseOptions{
		ReferencePath: refP,
		DraftPath:     colDraft,
		OutDir:        outCol,
		Previews:      1,
	}); err == nil || !strings.Contains(err.Error(), "distinct") {
		t.Fatalf("expected output collision error, got %v", err)
	}
}

func TestStrictValidationColorProbesInkAndParseColor(t *testing.T) {
	tmp := t.TempDir()

	// Color probes: reject missing swatch_rgb, extra keys, and booleans.
	badProbes := []string{
		`{"p": {"box_xyxy": [0, 0, 8, 8], "max_channel_delta": 10}}`,
		`{"p": {"box_xyxy": [0, 0, 8, 8], "swatch_rgb": [1, 2, 3], "max_channel_delta": 10, "extra": 1}}`,
		`{"p": {"box_xyxy": [0, 0, 8, 8], "swatch_rgb": [true, 2, 3], "max_channel_delta": 10}}`,
		`{"p": {"box_xyxy": [0, 0, 8, 8], "swatch_rgb": [1, 2], "max_channel_delta": 10}}`,
	}
	for i, body := range badProbes {
		p := filepath.Join(tmp, fmt.Sprintf("probe-%d.json", i))
		_ = os.WriteFile(p, []byte(body), 0o644)
		if _, _, _, err := ReadColorProbesJSON(p, 32, 32); err == nil {
			t.Errorf("case %d: expected ReadColorProbesJSON error for %s", i, body)
		}
	}

	// ExtractReferenceInk: reject missing regions, null regions, 3-coord polygon points, null boost.
	img := NewRGB(32, 32, [3]uint8{220, 210, 200})
	refP := filepath.Join(tmp, "ink-ref.png")
	_ = WritePNG(refP, img.ToImage())
	badGuides := []string{
		`{"title": "Missing Regions"}`,
		`{"title": "Null Regions", "regions": null}`,
		`{"title": "Bad Poly", "regions": [{"name": "a", "polygon_xy": [[0,0,9],[10,0],[10,10]]}]}`,
		`{"title": "Null Boost", "regions": [], "detail_contrast_boost": null}`,
		`{"title": "Bool Boost", "regions": [], "detail_contrast_boost": true}`,
	}
	for i, body := range badGuides {
		gp := filepath.Join(tmp, fmt.Sprintf("guide-%d.json", i))
		_ = os.WriteFile(gp, []byte(body), 0o644)
		if _, err := ExtractReferenceInk(refP, gp, filepath.Join(tmp, fmt.Sprintf("plan-%d.json", i))); err == nil {
			t.Errorf("guide case %d: expected ExtractReferenceInk error for %s", i, body)
		}
	}

	// ParseColor: case-insensitive CSS names & strict alpha hex validation.
	if c, err := ParseColor("WHITE"); err != nil || c != [3]uint8{255, 255, 255} {
		t.Errorf("ParseColor(WHITE) = %v, %v", c, err)
	}
	if _, err := ParseColor("#112233zz"); err == nil {
		t.Errorf("expected ParseColor error for invalid alpha hex #112233zz")
	}
}
