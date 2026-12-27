package pilot

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func buildAllPrimitivesRevision(t *testing.T) Revision {
	t.Helper()
	halfOpacity := uint16(38000)
	angle := 32.5
	rev := Revision{
		ID:      "r001",
		Width:   256,
		Height:  256,
		Profile: RenderProfile,
		Brief: Brief{
			Title:  "Progressive Test",
			Prompt: "All primitives fixture",
			Anchors: map[string][2]int{
				"center": {128, 128},
			},
			Guides: []Guide{
				{Path: "M 16 128 L 240 128", Stroke: 1.5},
				{Path: "M 127 16 L 129 16 L 129 240 L 127 240 Z"},
			},
		},
		Shapes: map[string]Shape{
			"panel":    {Path: "M 24 24 L 232 24 L 232 232 L 24 232 Z"},
			"occluder": {Path: "M 100 100 L 156 100 L 156 156 L 100 156 Z"},
			"band": {
				Path: "M 40 160 C 90 140 166 140 216 160 L 216 212 C 166 196 90 196 40 212 Z",
			},
		},
		Layers: []Layer{
			{
				ID:            "ref",
				Name:          "Reference",
				ReferenceOnly: true,
				Marks: []Mark{
					{ID: "ref-mark", Stage: Base, Path: "M 0 0 L 256 0 L 256 256 L 0 256 Z", Color: "#ff00ff"},
				},
			},
			{
				ID:        "alt",
				Name:      "Alternate",
				Alternate: true,
				Marks: []Mark{
					{ID: "alt-mark", Stage: Base, Path: "M 10 10 L 60 10 L 60 60 L 10 60 Z", Color: "#00ff00"},
				},
			},
			{
				ID:   "fills",
				Name: "Fills and Shadows",
				Marks: []Mark{
					{
						ID:     "bg-fill",
						Stage:  Base,
						Source: "panel",
						Color:  "#d8e2dc",
					},
					{
						ID:         "clipped-shade",
						Stage:      Shade,
						Path:       "M 20 20 L 236 20 L 236 140 L 20 140 Z",
						Clip:       "panel",
						OccludedBy: []string{"occluder"},
						Color:      "#7d9d9c",
						Opacity:    &halfOpacity,
					},
					{
						ID:           "override-fill",
						Stage:        Shade,
						Source:       "panel",
						OverridePath: "M 40 40 L 90 40 L 90 90 L 40 90 Z",
						Color:        "#c97c5d",
					},
				},
			},
			{
				ID:   "textures",
				Name: "Hatches and Dry",
				Marks: []Mark{
					{
						ID:    "guide-hatch",
						Stage: Shade,
						Clip:  "panel",
						Color: "#354f52",
						Hatch: &Hatch{
							Generator:       HatchGenerator,
							CoordinateSpace: "document",
							Guide:           []GuidePoint{{40, 60}, {210, 60}},
							BaseSpacing:     16,
							Subdivisions:    2,
							Angle:           65,
							LineLength:      36,
							LineWidth:       1.8,
						},
					},
					{
						ID:    "band-hatch",
						Stage: Shade,
						Clip:  "band",
						Color: "#2f3e46",
						Hatch: &Hatch{
							Generator:       HatchBandGenerator,
							CoordinateSpace: "document",
							Subdivisions:    2,
							LineWidth:       1.6,
							Band: &HatchBand{
								Count: 5,
								Bow:   4.5,
							},
						},
					},
					{
						ID:    "dry-grain",
						Stage: Shade,
						Clip:  "panel",
						Color: "#52796f",
						Dry: &DryBrush{
							Generator:       DryGenerator,
							Random:          DryRandom,
							CoordinateSpace: "document",
							Seed:            11,
							Epoch:           1,
							Centers: []DryCenter{
								{ID: "c1", X: 60, Y: 120, Spread: 14},
								{ID: "c2", X: 120, Y: 124, Spread: 16},
								{ID: "c3", X: 180, Y: 118, Spread: 14},
							},
							GrainsPerStamp: 18,
							Diameter:       2.5,
							Opacity:        42000,
						},
					},
					{
						ID:    "dry-angled",
						Stage: Shade,
						Clip:  "panel",
						Color: "#2b2d42",
						Dry: &DryBrush{
							Generator:       DryAngledFiberGenerator,
							Random:          DryRandom,
							CoordinateSpace: "document",
							Seed:            23,
							Epoch:           2,
							Centers: []DryCenter{
								{ID: "a1", X: 80, Y: 180, Spread: 12},
								{ID: "a2", X: 160, Y: 180, Spread: 12},
							},
							GrainsPerStamp: 12,
							Diameter:       2.0,
							Opacity:        36000,
							FiberAspect:    2.2,
							FiberAngle:     &angle,
						},
					},
				},
			},
			{
				ID:   "ink",
				Name: "Lineart and Pressure",
				Marks: []Mark{
					{
						ID:     "uniform-curves",
						Stage:  Lineart,
						Path:   "M 32 48 L 110 48 Q 160 28 210 64 C 230 96 190 140 128 132",
						Color:  "#1d2d44",
						Stroke: 3.2,
					},
					{
						ID:    "pressure-poly",
						Stage: Lineart,
						Color: "#22223b",
						Pressure: &PressureStroke{
							Brush:           PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        PressureSampling,
							MaxWidth:        9,
							Samples: []PressureSample{
								{36, 92, 0.25},
								{100, 74, 0.85},
								{170, 96, 0.95},
								{220, 82, 0.2},
							},
						},
					},
					{
						ID:    "pressure-cubic",
						Stage: Lineart,
						Color: "#4a4e69",
						Pressure: &PressureStroke{
							Brush:           PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        PressureCubic,
							MaxWidth:        8,
							Samples: []PressureSample{
								{40, 224, 0.2},
								{90, 185, 0.9},
								{165, 250, 0.8},
								{215, 210, 0.25},
							},
						},
					},
				},
			},
		},
	}
	if err := rev.freezeAll(); err != nil {
		t.Fatalf("freezeAll: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return rev
}

func entriesForRevision(rev Revision, layerID string, progress float64) []ProgressiveEntry {
	var entries []ProgressiveEntry
	idx := 0
	for _, layer := range rev.Layers {
		selected := selectsLayer(layer, layerID) && (layerID != "" || !layer.Alternate)
		for _, mark := range layer.Marks {
			op := rev.Frozen[idx]
			idx++
			if !selected {
				continue
			}
			entries = append(entries, ProgressiveEntry{
				Key:       rev.ID + ":" + mark.ID,
				LayerID:   layer.ID,
				Mark:      mark,
				Op:        op,
				Progress:  progress,
				AutoAngle: true,
			})
		}
	}
	return entries
}

func countNonZeroAlpha(img *image.NRGBA) int {
	n := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			n++
		}
	}
	return n
}

func TestProgressivePixelIdentityAtFullCompletion(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		rev     Revision
		layerID string
		scale   int
	}{
		{"portrait_full_1x", New().Revisions[0], "", 1},
		{"portrait_full_2x", New().Revisions[0], "", 2},
		{"portrait_face_layer_1x", New().Revisions[0], "face", 1},
		{"all_primitives_full_1x", buildAllPrimitivesRevision(t), "", 1},
		{"all_primitives_full_2x", buildAllPrimitivesRevision(t), "", 2},
		{"all_primitives_textures_1x", buildAllPrimitivesRevision(t), "textures", 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, err := RenderAtScale(ctx, tc.rev, "full", tc.layerID, tc.scale)
			if err != nil {
				t.Fatalf("RenderAtScale: %v", err)
			}

			// Include guides with Opacity: 0 to verify they contribute zero pixels at t=1.0.
			var guides []GuideProgress
			for i, g := range tc.rev.Brief.Guides {
				guides = append(guides, GuideProgress{Index: i, Guide: g, Progress: 1, Opacity: 0})
			}

			frame := ProgressiveFrame{
				Width:   tc.rev.Width,
				Height:  tc.rev.Height,
				Scale:   tc.scale,
				Entries: entriesForRevision(tc.rev, tc.layerID, 1.0),
				Guides:  guides,
			}

			gotStateless, err := RenderProgressive(ctx, frame)
			if err != nil {
				t.Fatalf("RenderProgressive: %v", err)
			}
			if !bytes.Equal(gotStateless.Pix, want.Pix) {
				_, diff := CompareImages(want, gotStateless)
				t.Fatalf("stateless t=1.0 mismatch: %+v", diff)
			}

			// Also verify through a warmed ProgressiveSession (after partial progress + active guides).
			session, err := NewProgressiveSession(tc.rev.Width, tc.rev.Height, tc.scale)
			if err != nil {
				t.Fatalf("NewProgressiveSession: %v", err)
			}
			midFrame := frame
			midFrame.Entries = append([]ProgressiveEntry(nil), frame.Entries...)
			for i := range midFrame.Entries {
				midFrame.Entries[i].Progress = 0.5
			}
			midGuides := make([]GuideProgress, len(guides))
			for i, g := range guides {
				g.Opacity = 0.55
				midGuides[i] = g
			}
			midFrame.Guides = midGuides
			if _, err := session.RenderFrame(ctx, midFrame); err != nil {
				t.Fatalf("session mid RenderFrame: %v", err)
			}

			gotSession, err := session.RenderFrame(ctx, frame)
			if err != nil {
				t.Fatalf("session final RenderFrame: %v", err)
			}
			if !bytes.Equal(gotSession.Pix, want.Pix) {
				_, diff := CompareImages(want, gotSession)
				t.Fatalf("session t=1.0 mismatch: %+v", diff)
			}
		})
	}
}

func TestProgressivePrimitivesMonotonicGrowth(t *testing.T) {
	ctx := context.Background()
	rev := buildAllPrimitivesRevision(t)

	markByID := make(map[string]Mark)
	opByID := make(map[string]Operation)
	idx := 0
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			markByID[mark.ID] = mark
			opByID[mark.ID] = rev.Frozen[idx]
			idx++
		}
	}

	primitiveIDs := []string{
		"bg-fill",
		"clipped-shade",
		"override-fill",
		"guide-hatch",
		"band-hatch",
		"dry-grain",
		"dry-angled",
		"uniform-curves",
		"pressure-poly",
		"pressure-cubic",
	}

	steps := []float64{0, 0.25, 0.5, 0.75, 1.0}
	for _, id := range primitiveIDs {
		t.Run(id, func(t *testing.T) {
			session, err := NewProgressiveSession(rev.Width, rev.Height, 1)
			if err != nil {
				t.Fatal(err)
			}
			prevCount := -1
			for _, p := range steps {
				img, err := session.RenderFrame(ctx, ProgressiveFrame{
					Width:  rev.Width,
					Height: rev.Height,
					Scale:  1,
					Entries: []ProgressiveEntry{{
						Key:       rev.ID + ":" + id,
						Mark:      markByID[id],
						Op:        opByID[id],
						Progress:  p,
						AutoAngle: true,
					}},
				})
				if err != nil {
					t.Fatalf("p=%v: %v", p, err)
				}
				c := countNonZeroAlpha(img)
				if p == 0 && c != 0 {
					t.Fatalf("expected 0 pixels at p=0, got %d", c)
				}
				if c < prevCount {
					t.Fatalf("pixel count regressed at p=%v: %d < %d", p, c, prevCount)
				}
				prevCount = c
			}
			if prevCount == 0 {
				t.Fatalf("expected painted pixels at p=1.0 for %s", id)
			}
		})
	}
}

func TestProgressiveFillRevealStylesAndReverseAndFadeOut(t *testing.T) {
	ctx := context.Background()
	rev := buildAllPrimitivesRevision(t)
	mark := rev.Layers[2].Marks[0] // bg-fill
	op := rev.Frozen[2]            // panel fill

	styles := []RevealStyle{RevealWipe, RevealContour, RevealRadial, RevealFade, RevealPop}
	for _, style := range styles {
		for _, reverse := range []bool{false, true} {
			frame := ProgressiveFrame{
				Width:  rev.Width,
				Height: rev.Height,
				Scale:  1,
				Entries: []ProgressiveEntry{{
					Key:          "r001:bg-fill",
					Mark:         mark,
					Op:           op,
					Progress:     0.5,
					Style:        style,
					WipeAngleDeg: 35,
					Reverse:      reverse,
				}},
			}
			img, err := RenderProgressive(ctx, frame)
			if err != nil {
				t.Fatalf("style=%s reverse=%v: %v", style, reverse, err)
			}
			if countNonZeroAlpha(img) == 0 {
				t.Fatalf("style=%s reverse=%v produced empty image at p=0.5", style, reverse)
			}
		}
	}

	// FadeOut = 1.0 should produce an empty canvas even when Progress = 1.0.
	fadedOut, err := RenderProgressive(ctx, ProgressiveFrame{
		Width:  rev.Width,
		Height: rev.Height,
		Scale:  1,
		Entries: []ProgressiveEntry{{
			Key:      "r001:bg-fill",
			Mark:     mark,
			Op:       op,
			Progress: 1.0,
			FadeOut:  1.0,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if countNonZeroAlpha(fadedOut) != 0 {
		t.Fatalf("expected 0 pixels when FadeOut=1.0, got %d", countNonZeroAlpha(fadedOut))
	}

	// DryBrush with RevealPop at 0 < p < 1 must show all grains immediately (identical to p=1.0).
	var dryMark Mark
	var dryOp Operation
	idx := 0
	for _, layer := range rev.Layers {
		for _, m := range layer.Marks {
			if m.ID == "dry-grain" {
				dryMark, dryOp = m, rev.Frozen[idx]
			}
			idx++
		}
	}
	dryPop, err := RenderProgressive(ctx, ProgressiveFrame{
		Width: rev.Width, Height: rev.Height, Scale: 1,
		Entries: []ProgressiveEntry{{Key: "r001:dry-grain", Mark: dryMark, Op: dryOp, Progress: 0.2, Style: RevealPop}},
	})
	if err != nil {
		t.Fatal(err)
	}
	dryFull, err := RenderProgressive(ctx, ProgressiveFrame{
		Width: rev.Width, Height: rev.Height, Scale: 1,
		Entries: []ProgressiveEntry{{Key: "r001:dry-grain", Mark: dryMark, Op: dryOp, Progress: 1.0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dryPop.Pix, dryFull.Pix) {
		t.Fatal("DryBrush with RevealPop at p=0.2 did not match full p=1.0 render")
	}
}

func TestProgressiveGuidesDrawAndHide(t *testing.T) {
	ctx := context.Background()
	rev := buildAllPrimitivesRevision(t)

	// Draw guides halfway with visible opacity.
	halfGuides := make([]GuideProgress, len(rev.Brief.Guides))
	for i, g := range rev.Brief.Guides {
		halfGuides[i] = GuideProgress{Index: i, Guide: g, Progress: 0.5, Opacity: 0.6}
	}
	halfImg, err := RenderProgressive(ctx, ProgressiveFrame{
		Width:  rev.Width,
		Height: rev.Height,
		Scale:  1,
		Guides: halfGuides,
	})
	if err != nil {
		t.Fatal(err)
	}
	halfCount := countNonZeroAlpha(halfImg)

	// Full guides.
	fullGuides := make([]GuideProgress, len(rev.Brief.Guides))
	for i, g := range rev.Brief.Guides {
		fullGuides[i] = GuideProgress{Index: i, Guide: g, Progress: 1.0, Opacity: 0.6}
	}
	fullImg, err := RenderProgressive(ctx, ProgressiveFrame{
		Width:  rev.Width,
		Height: rev.Height,
		Scale:  1,
		Guides: fullGuides,
	})
	if err != nil {
		t.Fatal(err)
	}
	fullCount := countNonZeroAlpha(fullImg)

	if halfCount == 0 || fullCount <= halfCount {
		t.Fatalf("expected guides to grow from half (%d) to full (%d)", halfCount, fullCount)
	}

	// Hidden guides (Opacity 0) produce zero pixels.
	hiddenGuides := make([]GuideProgress, len(rev.Brief.Guides))
	for i, g := range rev.Brief.Guides {
		hiddenGuides[i] = GuideProgress{Index: i, Guide: g, Progress: 1.0, Opacity: 0}
	}
	hiddenImg, err := RenderProgressive(ctx, ProgressiveFrame{
		Width:  rev.Width,
		Height: rev.Height,
		Scale:  1,
		Guides: hiddenGuides,
	})
	if err != nil {
		t.Fatal(err)
	}
	if countNonZeroAlpha(hiddenImg) != 0 {
		t.Fatalf("expected 0 pixels when guide Opacity=0, got %d", countNonZeroAlpha(hiddenImg))
	}
}

func TestProgressiveDecoupledPaintingVsCompositingOrder(t *testing.T) {
	ctx := context.Background()
	rev := New().Revisions[0]

	// Extract face layer entries in document compositing order (face-fill comes BEFORE face-line).
	baseEntries := entriesForRevision(rev, "face", 0.0)
	fillIdx, lineIdx := -1, -1
	for i, e := range baseEntries {
		if e.Mark.ID == "face-fill" {
			fillIdx = i
		}
		if e.Mark.ID == "face-line" {
			lineIdx = i
		}
	}
	if fillIdx < 0 || lineIdx < 0 || fillIdx >= lineIdx {
		t.Fatalf("expected face-fill (%d) before face-line (%d) in document order", fillIdx, lineIdx)
	}

	session, err := NewProgressiveSession(rev.Width, rev.Height, 1)
	if err != nil {
		t.Fatal(err)
	}

	// Step 1: painter draws face-line FIRST while face-fill is still at progress 0.
	step1Entries := append([]ProgressiveEntry(nil), baseEntries...)
	step1Entries[lineIdx].Progress = 1.0
	step1Img, err := session.RenderFrame(ctx, ProgressiveFrame{
		Width: rev.Width, Height: rev.Height, Scale: 1, Entries: step1Entries,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pick an opaque stroke pixel from face-line.
	lineX, lineY := -1, -1
	for y := range rev.Height {
		for x := range rev.Width {
			if c := step1Img.NRGBAAt(x, y); c.A == 255 {
				lineX, lineY = x, y
				break
			}
		}
		if lineX >= 0 {
			break
		}
	}
	if lineX < 0 {
		t.Fatal("failed to locate opaque face-line pixel")
	}
	lineColor := step1Img.NRGBAAt(lineX, lineY)

	// Step 2: painter now fills face-fill (1.0) while face-line remains 1.0.
	// Because compositing follows document order, face-fill MUST land underneath face-line!
	step2Entries := append([]ProgressiveEntry(nil), step1Entries...)
	step2Entries[fillIdx].Progress = 1.0
	step2Img, err := session.RenderFrame(ctx, ProgressiveFrame{
		Width: rev.Width, Height: rev.Height, Scale: 1, Entries: step2Entries,
	})
	if err != nil {
		t.Fatal(err)
	}
	afterColor := step2Img.NRGBAAt(lineX, lineY)
	if afterColor != lineColor {
		t.Fatalf("face-line pixel at (%d,%d) was occluded by face-fill: before=%+v after=%+v",
			lineX, lineY, lineColor, afterColor)
	}
	if countNonZeroAlpha(step2Img) <= countNonZeroAlpha(step1Img) {
		t.Fatalf("expected face-fill to add pixels underneath face-line")
	}
}

func TestProgressiveRandomScrubCacheEquivalence(t *testing.T) {
	ctx := context.Background()
	rev := buildAllPrimitivesRevision(t)
	baseEntries := entriesForRevision(rev, "", 0.0)

	buildFrame := func(tVal float64) ProgressiveFrame {
		entries := append([]ProgressiveEntry(nil), baseEntries...)
		n := len(entries)
		for i := range n {
			start := float64(i) / float64(n) * 0.85
			end := start + 0.20
			if end > 0.92 {
				end = 0.92
			}
			p := (tVal - start) / (end - start)
			entries[i].Progress = clamp01(p)
		}
		// Add a guide fade-out tail between 0.90 and 1.0.
		guideOpacity := 0.55
		if tVal >= 0.90 {
			guideOpacity = 0.55 * clamp01((1.0-tVal)/0.10)
		}
		guides := make([]GuideProgress, len(rev.Brief.Guides))
		for i, g := range rev.Brief.Guides {
			guides[i] = GuideProgress{
				Index:    i,
				Guide:    g,
				Progress: clamp01(tVal / 0.15),
				Opacity:  guideOpacity,
			}
		}
		return ProgressiveFrame{
			Width:   rev.Width,
			Height:  rev.Height,
			Scale:   1,
			Entries: entries,
			Guides:  guides,
		}
	}

	session, err := NewProgressiveSession(rev.Width, rev.Height, 1)
	if err != nil {
		t.Fatal(err)
	}

	scrubOrder := []float64{0.7, 0.2, 0.95, 1.0, 0.0, 0.5, 0.98, 0.35, 1.0, 0.7}
	for step, tv := range scrubOrder {
		frame := buildFrame(tv)
		got, err := session.RenderFrame(ctx, frame)
		if err != nil {
			t.Fatalf("step %d (t=%v) session RenderFrame: %v", step, tv, err)
		}
		want, err := RenderProgressive(ctx, frame)
		if err != nil {
			t.Fatalf("step %d (t=%v) stateless RenderProgressive: %v", step, tv, err)
		}
		if !bytes.Equal(got.Pix, want.Pix) {
			_, diff := CompareImages(want, got)
			t.Fatalf("step %d (t=%v) cache mismatch vs stateless: %+v", step, tv, diff)
		}
	}

	session.ResetCache()
	afterReset, err := session.RenderFrame(ctx, buildFrame(1.0))
	if err != nil {
		t.Fatal(err)
	}
	wantFull, err := RenderAtScale(ctx, rev, "full", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterReset.Pix, wantFull.Pix) {
		t.Fatal("render after ResetCache did not match RenderAtScale")
	}
}

func TestProgressiveDegenerateGeometryAndEdgeCases(t *testing.T) {
	ctx := context.Background()
	rev := Revision{
		ID:      "r001",
		Width:   128,
		Height:  128,
		Profile: RenderProfile,
		Brief:   Brief{Title: "Degenerate", Prompt: "Edge cases"},
		Shapes:  map[string]Shape{},
		Layers: []Layer{
			{
				ID:   "edge",
				Name: "Edge Cases",
				Marks: []Mark{
					{
						ID:    "zero-pressure",
						Stage: Lineart,
						Color: "#112233",
						Pressure: &PressureStroke{
							Brush:           PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        PressureSampling,
							MaxWidth:        6,
							Samples:         []PressureSample{{20, 20, 0}, {80, 80, 0}},
						},
					},
					{
						ID:    "single-dab-pressure",
						Stage: Lineart,
						Color: "#223344",
						Pressure: &PressureStroke{
							Brush:           PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        PressureSampling,
							MaxWidth:        10,
							Samples:         []PressureSample{{64, 64, 0.8}},
						},
					},
					{
						ID:     "zero-length-stroke",
						Stage:  Lineart,
						Path:   "M 40 40",
						Color:  "#334455",
						Stroke: 5,
					},
					{
						ID:    "empty-dry",
						Stage: Shade,
						Color: "#445566",
						Dry: &DryBrush{
							Generator:       DryGenerator,
							Random:          DryRandom,
							CoordinateSpace: "document",
							Seed:            1,
							Epoch:           0,
							Centers:         []DryCenter{{ID: "c0", X: 64, Y: 64, Spread: 8}},
							GrainsPerStamp:  0,
							Diameter:        2,
							Opacity:         40000,
						},
					},
				},
			},
		},
	}
	if err := rev.freezeAll(); err != nil {
		t.Fatalf("freezeAll: %v", err)
	}

	session, err := NewProgressiveSession(rev.Width, rev.Height, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []float64{math.NaN(), -0.5, 0, 0.3, 0.5, 1.0, 2.5} {
		entries := entriesForRevision(rev, "", p)
		for i := range entries {
			entries[i].FadeOut = math.NaN()
		}
		if _, err := session.RenderFrame(ctx, ProgressiveFrame{
			Width:   rev.Width,
			Height:  rev.Height,
			Scale:   1,
			Entries: entries,
		}); err != nil {
			t.Fatalf("degenerate p=%v failed: %v", p, err)
		}
	}

	// Exact identity at t=1.0 even for degenerate marks.
	want, err := RenderAtScale(ctx, rev, "full", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := session.RenderFrame(ctx, ProgressiveFrame{
		Width:   rev.Width,
		Height:  rev.Height,
		Scale:   1,
		Entries: entriesForRevision(rev, "", 1.0),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("degenerate revision t=1.0 mismatch vs RenderAtScale")
	}

	// Metrics on degenerate operations must never return NaN or Inf.
	idx := 0
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			m, err := MeasureOperation(mark, rev.Frozen[idx])
			idx++
			if err != nil {
				t.Fatalf("MeasureOperation(%s): %v", mark.ID, err)
			}
			if math.IsNaN(m.ArcLength) || math.IsNaN(m.Area) || math.IsNaN(m.AspectRatio) || math.IsNaN(m.MajorAngle) || m.AspectRatio < 1 {
				t.Fatalf("invalid metrics for %s: %+v", mark.ID, m)
			}
		}
	}

	// Cancelled context returns error.
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := session.RenderFrame(cancelCtx, ProgressiveFrame{Width: 128, Height: 128, Scale: 1}); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestMeasureOperationAllPrimitives(t *testing.T) {
	rev := buildAllPrimitivesRevision(t)
	idx := 0
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			op := rev.Frozen[idx]
			idx++
			m, err := MeasureOperation(mark, op)
			if err != nil {
				t.Fatalf("MeasureOperation(%s): %v", mark.ID, err)
			}
			if m.Bounds.Empty() {
				t.Fatalf("empty bounds for %s", mark.ID)
			}
			if m.AspectRatio < 1 || math.IsNaN(m.AspectRatio) || math.IsInf(m.AspectRatio, 0) {
				t.Fatalf("bad aspect ratio for %s: %v", mark.ID, m.AspectRatio)
			}
			if m.SubCount <= 0 {
				t.Fatalf("expected positive SubCount for %s, got %d", mark.ID, m.SubCount)
			}
			if m.ArcLength <= 0 {
				t.Fatalf("expected positive ArcLength for %s, got %v", mark.ID, m.ArcLength)
			}
		}
	}

	// Thin horizontal ribbon should have a higher aspect ratio than a square panel.
	ribbonOp := Operation{ID: "ribbon", Path: "M 10 50 L 210 50 L 210 56 L 10 56 Z", Color: "#000000"}
	squareOp := Operation{ID: "square", Path: "M 10 10 L 110 10 L 110 110 L 10 110 Z", Color: "#000000"}
	rm, err := MeasureOperation(Mark{ID: "ribbon", Stage: Lineart}, ribbonOp)
	if err != nil {
		t.Fatal(err)
	}
	sm, err := MeasureOperation(Mark{ID: "square", Stage: Base}, squareOp)
	if err != nil {
		t.Fatal(err)
	}
	if rm.AspectRatio <= sm.AspectRatio*3 {
		t.Fatalf("expected thin ribbon aspect (%v) >> square aspect (%v)", rm.AspectRatio, sm.AspectRatio)
	}
}

func TestEstimateOperationTipAndGuideTip(t *testing.T) {
	rev := buildAllPrimitivesRevision(t)
	idx := 0
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			op := rev.Frozen[idx]
			idx++
			m, err := MeasureOperation(mark, op)
			if err != nil {
				t.Fatalf("MeasureOperation(%s): %v", mark.ID, err)
			}
			for _, style := range []RevealStyle{RevealAuto, RevealStroke, RevealWipe, RevealContour, RevealRadial, RevealFade} {
				for _, p := range []float64{0.0, 0.35, 0.75, 1.0} {
					tip := EstimateOperationTip(mark, op, p, style, 0, true, false)
					if !tip.Valid {
						t.Fatalf("expected valid tip for %s (style=%q, p=%v)", mark.ID, style, p)
					}
					if math.IsNaN(tip.X) || math.IsNaN(tip.Y) || math.IsInf(tip.X, 0) || math.IsInf(tip.Y, 0) || tip.Radius <= 0 {
						t.Fatalf("invalid tip values for %s (style=%q, p=%v): %+v", mark.ID, style, p, tip)
					}
					margin := 16.0
					if tip.X < float64(m.Bounds.Min.X)-margin || tip.X > float64(m.Bounds.Max.X)+margin ||
						tip.Y < float64(m.Bounds.Min.Y)-margin || tip.Y > float64(m.Bounds.Max.Y)+margin {
						t.Fatalf("tip out of bounds for %s (style=%q, p=%v): tip=(%.1f,%.1f) bounds=%v",
							mark.ID, style, p, tip.X, tip.Y, m.Bounds)
					}
				}
			}
		}
	}
	for i, g := range rev.Brief.Guides {
		t0 := EstimateGuideTip(g, 0.1)
		t1 := EstimateGuideTip(g, 0.9)
		if !t0.Valid || !t1.Valid {
			t.Fatalf("guide %d returned invalid tip: t0=%+v t1=%+v", i, t0, t1)
		}
		if math.Hypot(t1.X-t0.X, t1.Y-t0.Y) < 1.0 {
			t.Fatalf("guide %d tip did not advance: t0=%+v t1=%+v", i, t0, t1)
		}
	}
}

func TestProgressiveRasterImageWipeCacheAndTip(t *testing.T) {
	// Build a crisp 32x48 opaque coral PNG in memory.
	src := image.NewNRGBA(image.Rect(0, 0, 32, 48))
	for y := range 48 {
		for x := range 32 {
			src.SetNRGBA(x, y, color.NRGBA{R: 224, G: 112, B: 140, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, src); err != nil {
		t.Fatal(err)
	}
	spec := &RasterImageSpec{
		DataBase64: base64.StdEncoding.EncodeToString(pngBuf.Bytes()),
		X:          16,
		Y:          12,
		Width:      32,
		Height:     48,
	}
	mark := Mark{ID: "img-layer", Stage: Base, Color: "#e0708c", Image: spec}
	op := Operation{ID: "img-layer", Color: "#e0708c", Image: spec}
	rev := Revision{
		ID:      "r001",
		Width:   64,
		Height:  72,
		Profile: RenderProfile,
		Brief:   Brief{Title: "raster-wipe", Prompt: "test"},
		Layers:  []Layer{{ID: "l1", Name: "L1", Marks: []Mark{mark}}},
	}
	if err := rev.freezeAll(); err != nil {
		t.Fatalf("freezeAll: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	ctx := context.Background()
	refImg, err := RenderAtScale(ctx, rev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale: %v", err)
	}
	sess, err := NewProgressiveSession(64, 72, 1)
	if err != nil {
		t.Fatalf("NewProgressiveSession: %v", err)
	}
	renderP := func(p float64) *image.NRGBA {
		fr := ProgressiveFrameFromRevision(rev, 1, p)
		fr.Entries[0].Style = RevealWipe
		fr.Entries[0].AutoAngle = true
		img, err := sess.RenderFrame(ctx, fr)
		if err != nil {
			t.Fatalf("RenderFrame(%.2f): %v", p, err)
		}
		return img
	}
	mid := renderP(0.45)
	// Top of rect must be visible while bottom is still transparent during top-to-bottom wipe.
	if mid.NRGBAAt(32, 16).A < 200 {
		t.Fatalf("expected top of tall raster image to be revealed at p=0.45, got alpha=%d", mid.NRGBAAt(32, 16).A)
	}
	if mid.NRGBAAt(32, 56).A > 0 {
		t.Fatalf("expected bottom of tall raster image to remain hidden at p=0.45, got alpha=%d", mid.NRGBAAt(32, 56).A)
	}
	if len(sess.rasterCache) != 1 {
		t.Fatalf("expected 1 cached raster image, got %d", len(sess.rasterCache))
	}
	full := renderP(1.0)
	if !bytes.Equal(full.Pix, refImg.Pix) {
		t.Fatalf("expected exact 0-diff at p=1.0 against RenderAtScale")
	}
	t0 := EstimateOperationTip(mark, op, 0.15, RevealWipe, 0, true, false)
	t1 := EstimateOperationTip(mark, op, 0.85, RevealWipe, 0, true, false)
	if !t0.Valid || !t1.Valid || t1.Y <= t0.Y+10 {
		t.Fatalf("expected raster wipe tip to move downward: t0=%+v t1=%+v", t0, t1)
	}
	sess.ResetCache()
	if len(sess.rasterCache) != 0 {
		t.Fatalf("expected rasterCache cleared on ResetCache")
	}
}

func TestRasterStrokeFieldContourAndSerpentine(t *testing.T) {
	// L-shaped silhouette inside 80x80 transparent canvas so we verify tip stays strictly on opaque pixels.
	src := image.NewNRGBA(image.Rect(0, 0, 80, 80))
	for y := 10; y < 70; y++ {
		for x := 12; x < 30; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 200, G: 110, B: 130, A: 255})
		}
	}
	for y := 52; y < 70; y++ {
		for x := 12; x < 68; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 200, G: 110, B: 130, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := EncodePNG(&buf, src); err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}
	spec := &RasterImageSpec{
		DataBase64: base64.StdEncoding.EncodeToString(buf.Bytes()),
		X:          0,
		Y:          0,
		Width:      80,
		Height:     80,
		Filter:     ImageFilterBilinear,
	}
	mark := Mark{ID: "lshape", Stage: Base, Image: spec}
	op := Operation{ID: "lshape", Image: spec}

	for _, tc := range []struct {
		name  string
		style RevealStyle
		stage Stage
	}{
		{"contour", RevealContour, Lineart},
		{"serpentine", RevealWipe, Base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mark.Stage = tc.stage
			field := getRasterStrokeFieldCached(spec, src, resolveRasterStrokeMode(tc.style, tc.stage))
			if field == nil || len(field.tipPath) < 2 {
				t.Fatalf("expected non-empty stroke field for %s", tc.name)
			}
			for _, p := range []float64{0.1, 0.35, 0.65, 0.9} {
				tip := EstimateOperationTip(mark, op, p, tc.style, 0, true, false)
				if !tip.Valid {
					t.Fatalf("invalid tip at p=%.2f", p)
				}
				if tip.X < 0 || tip.X > 80 || tip.Y < 0 || tip.Y > 80 {
					t.Fatalf("tip escaped bounds at p=%.2f: %+v", p, tip)
				}
			}
			// Monotonic coverage growth via ProgressiveSession.
			rev := Revision{
				ID:      "r-stroke-" + tc.name,
				Width:   80,
				Height:  80,
				Profile: RenderProfile,
				Layers:  []Layer{{ID: "l", Name: "l", Marks: []Mark{mark}}},
			}
			if err := rev.FreezeAll(); err != nil {
				t.Fatalf("FreezeAll: %v", err)
			}
			sess, err := NewProgressiveSession(80, 80, 1)
			if err != nil {
				t.Fatalf("NewProgressiveSession: %v", err)
			}
			countP := func(p float64) int {
				fr := ProgressiveFrameFromRevision(rev, 1, p)
				fr.Entries[0].Style = tc.style
				img, err := sess.RenderFrame(context.Background(), fr)
				if err != nil {
					t.Fatalf("RenderFrame(%.2f): %v", p, err)
				}
				return countNonZeroAlpha(img)
			}
			c0, c5, c1 := countP(0.0), countP(0.5), countP(1.0)
			if !(c0 < c5 && c5 < c1) {
				t.Fatalf("expected strict monotonic coverage growth for %s, got c0=%d c5=%d c1=%d", tc.name, c0, c5, c1)
			}
		})
	}
}
