package pilot

import (
	"bytes"
	"context"
	"encoding/xml"
	"strings"
	"testing"
)

const testV0437WarmLUT = `TITLE "Warm Anime Grade"
LUT_3D_SIZE 2
0.02 0.01 0.03
0.98 0.05 0.02
0.02 0.96 0.04
0.99 0.96 0.05
0.03 0.02 0.94
0.98 0.05 0.92
0.04 0.95 0.94
1.00 0.98 0.96
`

func TestV0437FullFeatureIntegrationAndZeroDiff(t *testing.T) {
	ctx := context.Background()
	vp2 := [2]float64{124, 34}
	persp := &PerspectiveSpec{
		Kind:          Perspective2Pt,
		HorizonY:      34,
		VP1:           [2]float64{4, 34},
		VP2:           &vp2,
		GridDivisions: 6,
		Color:         "#6688aa",
	}
	groundQuad, err := ProjectPlaneQuad(persp, PlaneProjectionSpec{
		Plane:   PlaneGround,
		OriginX: 64,
		OriginY: 90,
		Width:   60,
		Depth:   40,
	}, 128, 128)
	if err != nil {
		t.Fatalf("ProjectPlaneQuad failed: %v", err)
	}
	gridPath, err := CompilePerspectiveGridPath(persp, 128, 128)
	if err != nil {
		t.Fatalf("CompilePerspectiveGridPath failed: %v", err)
	}
	filletedBox, err := FilletPath("M 18 18 L 62 18 L 62 56 L 18 56 Z", 6)
	if err != nil {
		t.Fatalf("FilletPath failed: %v", err)
	}
	smoothCurve, err := SmoothPath("M 12 108 L 36 96 L 64 112 L 92 94 L 116 106", 0.5, 1)
	if err != nil {
		t.Fatalf("SmoothPath failed: %v", err)
	}

	tailX, tailY := 52.0, 74.0
	cx, cy := 26.0, 24.0
	op80 := uint16(52428)

	plan := Plan{
		Format:      PlanFormat,
		Canvas:      [2]int{128, 128},
		Perspective: persp,
		Brief: Brief{
			Title:  "v0437-integration",
			Prompt: "Exercise all 9 v0.4.37 painting tool categories end-to-end",
			Palette: map[string]string{
				"sky":    "#3b78e7",
				"sun":    "#ffe484",
				"ink":    "#181422",
				"coral":  "#f25c78",
				"mint":   "#46d3a5",
				"cream":  "#fff9ee",
				"shadow": "#1d1530",
				"gold":   "#f5b82e",
			},
		},
		Shapes: map[string]Shape{
			"blend-a": {Path: "M 14 70 L 34 70 L 34 90 L 14 90 Z"},
			"blend-b": {Path: "M 92 74 L 114 74 L 114 96 L 92 96 Z"},
		},
		Symbols: map[string]Symbol{
			"petal": {
				Marks: []Mark{
					{ID: "petal-body", Stage: Base, Path: "M 0 4 Q 6 0 12 4 Q 6 8 0 4 Z", Color: "$mint"},
					{ID: "petal-vein", Stage: Lineart, Path: "M 1 4 L 11 4", Color: "$ink", Stroke: 0.8},
				},
			},
		},
		Layers: []Layer{
			{
				ID:   "bg-atmo",
				Name: "Atmosphere & Perspective",
				ColorAdjust: &ColorAdjust{
					ColorBalance: &ColorBalanceSpec{
						Shadows:    [3]float64{-0.15, 0.0, 0.25},
						Highlights: [3]float64{0.2, 0.05, -0.15},
					},
					SelectiveColor: []SelectiveColorRule{
						{Target: "blues", Saturation: 0.15, Cyan: 0.1},
					},
					LUT3D: &LUT3DSpec{
						InlineCube: testV0437WarmLUT,
						Strength:   0.6,
					},
				},
				Effects: []LayerEffect{
					{Kind: EffectGodRays, CenterX: &cx, CenterY: &cy, Decay: 0.94, Threshold: 0.6, Strength: 0.55, Color: "$sun"},
					{Kind: EffectVignette, Strength: 0.35, Color: "$shadow"},
					{Kind: EffectFilmGrain, Strength: 0.12, Spread: 2, Seed: 37, Mode: "mono"},
				},
				Marks: []Mark{
					{ID: "sky-bg", Stage: Base, Path: "M 0 0 L 128 0 L 128 128 L 0 128 Z", Color: "$sky"},
					{ID: "sun-disc", Stage: Base, Path: "M 18 16 L 34 16 L 34 32 L 18 32 Z", Color: "#ffffff"},
					{ID: "persp-grid", Stage: Lineart, Path: gridPath, Color: "#aaccff", Stroke: 0.75},
				},
			},
			{
				ID:   "ground-warp",
				Name: "Perspective Projected Floor & Screentone",
				Warp: &WarpSpec{Kind: WarpPerspective, DstQuad: groundQuad},
				Effects: []LayerEffect{
					{Kind: EffectHalftoneRamp, Mode: "dots", Spread: 6, Angle: 45, Color: "$ink", Strength: 0.25},
				},
				Marks: []Mark{
					{
						ID:    "tone-ramp",
						Stage: Base,
						Path:  filletedBox,
						Pattern: &PatternFill{
							Kind:       PatternScreentone,
							TileWidth:  6,
							TileHeight: 6,
							Foreground: "$ink",
							Background: "$cream",
							RampStart:  0.15,
							RampEnd:    0.75,
							RampSpan:   48,
							RampAngle:  30,
						},
					},
				},
			},
			{
				ID:      "strokes-fx",
				Name:    "Dry Media, Ribbon, ArtBrush & PathBlend",
				Opacity: &op80,
				Effects: []LayerEffect{
					{Kind: EffectBokehBlur, BlurRadius: 2, Sides: 6, HighlightGain: 2.0},
				},
				Marks: []Mark{
					{
						ID:    "pencil-stroke",
						Stage: Lineart,
						Color: "$ink",
						Pressure: &PressureStroke{
							Brush:           PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        PressureSampling,
							MaxWidth:        7,
							BrushTexture: &BrushTextureSpec{
								Kind:          BrushTexPencil,
								GrainScale:    2.5,
								ToothStrength: 0.75,
								BristleCount:  10,
								StreakFade:    0.35,
								Seed:          11,
							},
							Samples: []PressureSample{
								{12, 46, 0.4}, {44, 40, 0.9}, {84, 52, 0.7}, {114, 44, 0.35},
							},
						},
					},
					{
						ID:    "tapered-ribbon",
						Stage: Base,
						Color: "$coral",
						Ribbon: &RibbonBrush{
							Path:         smoothCurve,
							Width:        8,
							OutlineWidth: 1.5,
							OutlineColor: "$ink",
							TaperStart:   0.25,
							TaperEnd:     0.25,
						},
					},
					{
						ID:    "double-ribbon",
						Stage: Lineart,
						Ribbon: &RibbonBrush{
							Path:         "M 14 118 Q 64 112 114 118",
							Width:        5,
							OutlineWidth: 1.2,
							OutlineColor: "$gold",
							DoubleLine:   true,
						},
					},
					{
						ID:    "vine-art-brush",
						Stage: Base,
						ArtBrush: &ArtBrushSpec{
							Path:     "M 14 64 Q 64 52 114 66",
							SymbolID: "petal",
							Mode:     ArtBrushRepeat,
							Width:    10,
						},
					},
					{
						ID:    "morph-blend",
						Stage: Shade,
						PathBlend: &PathBlendSpec{
							ShapeA:      "blend-a",
							ShapeB:      "blend-b",
							Steps:       4,
							ColorStart:  "$coral",
							ColorEnd:    "$gold",
							ColorSpace:  GradientSpaceOKLab,
							StrokeStart: 1.0,
							StrokeEnd:   2.5,
						},
					},
				},
			},
			{
				ID:   "dialogue",
				Name: "Manga Speech Bubble + Rich Text",
				Marks: []Mark{
					{
						ID:    "bubble-rich-text",
						Stage: Lineart,
						Color: "$ink",
						Bubble: &SpeechBubbleSpec{
							Kind:         BubbleOval,
							TailX:        &tailX,
							TailY:        &tailY,
							Padding:      8,
							FillColor:    "$cream",
							OutlineColor: "$ink",
							OutlineWidth: 2.0,
						},
						Text: &TextSpec{
							X:            64,
							Y:            34,
							Size:         13,
							Align:        TextAlignCenter,
							OutlineColor: "$cream",
							OutlineWidth: 1.5,
							SkewX:        -8,
							Spans: []TextSpan{
								{Content: "GO", Color: "$coral", Font: FontBold},
								{Content: "!", Color: "$ink", Size: 15, OffsetY: -1},
							},
						},
					},
				},
			},
		},
	}

	proj, err := plan.Compile()
	if err != nil {
		t.Fatalf("plan.Compile failed: %v", err)
	}
	rev, err := proj.Find("")
	if err != nil {
		t.Fatalf("proj.Find failed: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("rev.Validate failed: %v", err)
	}
	if rev.Perspective == nil || !rev.Perspective.Equal(persp) {
		t.Fatal("Revision.Perspective not preserved")
	}

	// Verify ShapeInputs/UsesShape tracking for PathBlend.
	blendMark := rev.Layers[2].Marks[4]
	if !blendMark.UsesShape("blend-a") || !blendMark.UsesShape("blend-b") {
		t.Fatal("PathBlend mark must report UsesShape for shape_a and shape_b")
	}

	// Verify InspectGeometry covers all new mark kinds.
	geom := InspectGeometry(rev)
	for _, wantID := range []string{"pencil-stroke", "tapered-ribbon", "double-ribbon", "vine-art-brush", "morph-blend", "bubble-rich-text"} {
		found := false
		for _, l := range geom.Layers {
			if b, ok := l.Marks[wantID]; ok {
				if b.Empty || b.Width <= 0 || b.Height <= 0 {
					t.Fatalf("InspectGeometry mark %q has empty bounds: %+v", wantID, b)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("InspectGeometry missing mark %q", wantID)
		}
	}

	// RenderAtScale (parallel offscreen pipeline) vs ProgressiveSession at t=1.0 -> MUST be 0-pixel diff at scale 1 and 2.
	for _, scale := range []int{1, 2} {
		imgFull, err := RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(scale=%d) failed: %v", scale, err)
		}
		imgFull2, err := RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(scale=%d, 2nd) failed: %v", scale, err)
		}
		if d := diffNRGBA(imgFull, imgFull2); d != 0 {
			t.Fatalf("RenderAtScale(scale=%d) non-deterministic: %d differing pixels", scale, d)
		}

		frame := ProgressiveFrameFromRevision(rev, scale, 1.0)
		imgProg, err := RenderProgressive(ctx, frame)
		if err != nil {
			t.Fatalf("RenderProgressive(scale=%d, t=1.0) failed: %v", scale, err)
		}
		if d := diffNRGBA(imgFull, imgProg); d != 0 {
			t.Fatalf("RenderAtScale vs ProgressiveSession(t=1.0) at scale=%d had %d differing pixels (want 0)", scale, d)
		}

		// Also verify Palette Harmony Audit + Card render on scale=1 output.
		if scale == 1 {
			audit := AnalyzePaletteHarmony(imgFull, 6)
			if audit.OpaquePixels == 0 || len(audit.DominantColors) == 0 || audit.HarmonyScheme == "" {
				t.Fatalf("AnalyzePaletteHarmony returned incomplete report: %+v", audit)
			}
			card := RenderPaletteCard(audit)
			if card.Bounds().Dx() != 640 || card.Bounds().Dy() != 160 {
				t.Fatalf("unexpected palette card size: %v", card.Bounds())
			}
		}
	}

	// Verify SVGHybrid succeeds on the full v0.4.37 scene.
	var hybridSVG bytes.Buffer
	rep, err := WriteSVG(ctx, &hybridSVG, rev, "", SVGHybrid)
	if err != nil {
		t.Fatalf("WriteSVG hybrid failed: %v", err)
	}
	if len(rep.RasterizedParts) == 0 {
		t.Fatal("expected rasterized parts in SVGHybrid for full v0.4.37 scene")
	}
}

func TestV0437SVGStrictVectorVsHybrid(t *testing.T) {
	ctx := context.Background()
	tailX, tailY := 44.0, 60.0

	// 1. Pure-vector v0.4.37 scene MUST export cleanly in SVGStrictVector with 0 rasterized parts!
	vecPlan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{96, 96},
		Brief: Brief{
			Title:  "v0437-strict-vector",
			Prompt: "Pure vector v0.4.37 features",
			Palette: map[string]string{
				"ink":   "#111122",
				"rose":  "#ee5577",
				"gold":  "#ffbb33",
				"cream": "#fffaf0",
			},
		},
		Shapes: map[string]Shape{
			"sqA": {Path: "M 10 64 L 24 64 L 24 78 L 10 78 Z"},
			"sqB": {Path: "M 70 64 L 84 64 L 84 78 L 70 78 Z"},
		},
		Symbols: map[string]Symbol{
			"dia": {
				Marks: []Mark{
					{ID: "d1", Stage: Base, Path: "M 0 3 L 4 0 L 8 3 L 4 6 Z", Color: "$rose"},
				},
			},
		},
		Layers: []Layer{
			{
				ID:   "vec-layer",
				Name: "Vector",
				Marks: []Mark{
					{
						ID:    "vec-ribbon",
						Stage: Base,
						Color: "$rose",
						Ribbon: &RibbonBrush{
							Path:         "M 10 14 Q 48 6 86 14",
							Width:        6,
							OutlineWidth: 1.5,
							OutlineColor: "$ink",
						},
					},
					{
						ID:    "vec-art",
						Stage: Base,
						ArtBrush: &ArtBrushSpec{
							Path:     "M 10 86 L 86 86",
							SymbolID: "dia",
							Mode:     ArtBrushRepeat,
							Width:    8,
						},
					},
					{
						ID:    "vec-blend",
						Stage: Base,
						PathBlend: &PathBlendSpec{
							ShapeA:     "sqA",
							ShapeB:     "sqB",
							Steps:      3,
							ColorStart: "$rose",
							ColorEnd:   "$gold",
						},
					},
					{
						ID:    "vec-bubble-text",
						Stage: Lineart,
						Color: "$ink",
						Bubble: &SpeechBubbleSpec{
							Kind:         BubbleRounded,
							TailX:        &tailX,
							TailY:        &tailY,
							Padding:      6,
							FillColor:    "$cream",
							OutlineColor: "$ink",
							OutlineWidth: 1.5,
						},
						Text: &TextSpec{
							X:            48,
							Y:            42,
							Size:         12,
							Align:        TextAlignCenter,
							OutlineColor: "$cream",
							OutlineWidth: 1.0,
							Spans: []TextSpan{
								{Content: "HI", Color: "$rose"},
								{Content: "!", Color: "$ink"},
							},
						},
					},
				},
			},
		},
	}
	vecProj, err := vecPlan.Compile()
	if err != nil {
		t.Fatalf("vecPlan.Compile failed: %v", err)
	}
	vecRev, _ := vecProj.Find("")
	var strictBuf bytes.Buffer
	rep, err := WriteSVG(ctx, &strictBuf, vecRev, "", SVGStrictVector)
	if err != nil {
		t.Fatalf("SVGStrictVector failed on pure-vector v0.4.37 marks: %v", err)
	}
	if len(rep.RasterizedParts) != 0 || rep.VectorCount < 8 {
		t.Fatalf("expected pure vector export with >=8 vector paths and 0 raster parts, got %+v", rep)
	}
	// Verify valid XML.
	var doc any
	if err := xml.Unmarshal(strictBuf.Bytes(), &doc); err != nil {
		t.Fatalf("strict SVG XML invalid: %v", err)
	}

	// 2. Every raster-only v0.4.37 feature MUST fail SVGStrictVector with E_SVG_RASTER_REQUIRED
	// and succeed cleanly in SVGHybrid!
	baseRect := "M 12 12 L 52 12 L 52 52 L 12 52 Z"
	cases := []struct {
		name  string
		layer Layer
	}{
		{
			name: "brush_texture",
			layer: Layer{
				ID: "l", Name: "L",
				Marks: []Mark{{
					ID: "m", Stage: Lineart, Color: "#111111",
					Pressure: &PressureStroke{
						Brush: PressureBrush, CoordinateSpace: "document", PressureMode: "explicit",
						Sampling: PressureSampling, MaxWidth: 6,
						BrushTexture: &BrushTextureSpec{Kind: BrushTexCharcoal, ToothStrength: 0.8},
						Samples:      []PressureSample{{10, 32, 0.8}, {54, 32, 0.8}},
					},
				}},
			},
		},
		{
			name: "color_balance",
			layer: Layer{
				ID: "l", Name: "L",
				ColorAdjust: &ColorAdjust{ColorBalance: &ColorBalanceSpec{Midtones: [3]float64{0.4, 0, -0.4}}},
				Marks:       []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#808080"}},
			},
		},
		{
			name: "selective_color",
			layer: Layer{
				ID: "l", Name: "L",
				ColorAdjust: &ColorAdjust{SelectiveColor: []SelectiveColorRule{{Target: "reds", HueShift: 30}}},
				Marks:       []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#dd2222"}},
			},
		},
		{
			name: "lut_3d",
			layer: Layer{
				ID: "l", Name: "L",
				ColorAdjust: &ColorAdjust{LUT3D: &LUT3DSpec{InlineCube: testV0437WarmLUT}},
				Marks:       []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#8899aa"}},
			},
		},
		{
			name: "god_rays",
			layer: Layer{
				ID: "l", Name: "L",
				Effects: []LayerEffect{{Kind: EffectGodRays, Decay: 0.94, Strength: 0.7}},
				Marks:   []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#ffffff"}},
			},
		},
		{
			name: "bokeh_blur",
			layer: Layer{
				ID: "l", Name: "L",
				Effects: []LayerEffect{{Kind: EffectBokehBlur, BlurRadius: 4, Sides: 6, HighlightGain: 2.0}},
				Marks:   []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#ffffff"}},
			},
		},
		{
			name: "vignette",
			layer: Layer{
				ID: "l", Name: "L",
				Effects: []LayerEffect{{Kind: EffectVignette, Strength: 0.6}},
				Marks:   []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#cccccc"}},
			},
		},
		{
			name: "film_grain",
			layer: Layer{
				ID: "l", Name: "L",
				Effects: []LayerEffect{{Kind: EffectFilmGrain, Strength: 0.2, Spread: 2, Seed: 7}},
				Marks:   []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#888888"}},
			},
		},
		{
			name: "halftone_ramp",
			layer: Layer{
				ID: "l", Name: "L",
				Effects: []LayerEffect{{Kind: EffectHalftoneRamp, Mode: "dots", Spread: 6}},
				Marks:   []Mark{{ID: "m", Stage: Base, Path: baseRect, Color: "#888888"}},
			},
		},
		{
			name: "pattern_screentone_ramp",
			layer: Layer{
				ID: "l", Name: "L",
				Marks: []Mark{{
					ID: "m", Stage: Base, Path: baseRect,
					Pattern: &PatternFill{
						Kind: PatternScreentone, TileWidth: 6, TileHeight: 6,
						Foreground: "#111111", RampStart: 0.1, RampEnd: 0.8,
					},
				}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Plan{
				Format: PlanFormat,
				Canvas: [2]int{64, 64},
				Brief:  Brief{Title: tc.name, Prompt: tc.name},
				Shapes: map[string]Shape{},
				Layers: []Layer{tc.layer},
			}
			proj, err := p.Compile()
			if err != nil {
				t.Fatalf("Compile failed: %v", err)
			}
			rev, _ := proj.Find("")
			var outStrict bytes.Buffer
			if _, err := WriteSVG(ctx, &outStrict, rev, "", SVGStrictVector); err == nil || !strings.Contains(err.Error(), "E_SVG_RASTER_REQUIRED") {
				t.Fatalf("expected E_SVG_RASTER_REQUIRED in strict-vector for %s, got %v", tc.name, err)
			}
			var outHybrid bytes.Buffer
			hRep, err := WriteSVG(ctx, &outHybrid, rev, "", SVGHybrid)
			if err != nil {
				t.Fatalf("SVGHybrid failed for %s: %v", tc.name, err)
			}
			if len(hRep.RasterizedParts) == 0 {
				t.Fatalf("expected embedded raster part in SVGHybrid for %s", tc.name)
			}
		})
	}
}

func TestV0437ValidationRejectsNestedArtBrushAndLegacyCompat(t *testing.T) {
	// Reject ArtBrush referencing missing symbol or nested symbol.
	badMissing := Plan{
		Format: PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  Brief{Title: "bad", Prompt: "bad"},
		Shapes: map[string]Shape{},
		Layers: []Layer{{
			ID: "l", Name: "L",
			Marks: []Mark{{
				ID: "ab", Stage: Base,
				ArtBrush: &ArtBrushSpec{Path: "M 4 32 L 60 32", SymbolID: "missing"},
			}},
		}},
	}
	if _, err := badMissing.Compile(); err == nil {
		t.Fatal("expected error for ArtBrush referencing missing symbol")
	}

	badNested := Plan{
		Format: PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  Brief{Title: "nested", Prompt: "nested"},
		Shapes: map[string]Shape{},
		Symbols: map[string]Symbol{
			"inner": {Marks: []Mark{{ID: "i1", Stage: Base, Path: "M 0 0 L 4 0 L 4 4 L 0 4 Z", Color: "#000000"}}},
			"outer": {Marks: []Mark{{ID: "o1", Stage: Base, ArtBrush: &ArtBrushSpec{Path: "M 0 0 L 10 0", SymbolID: "inner"}}}},
		},
		Layers: []Layer{{
			ID: "l", Name: "L",
			Marks: []Mark{{
				ID: "ab", Stage: Base,
				ArtBrush: &ArtBrushSpec{Path: "M 4 32 L 60 32", SymbolID: "outer"},
			}},
		}},
	}
	if _, err := badNested.Compile(); err == nil {
		t.Fatal("expected error for nested ArtBrush symbol")
	}

	// Legacy portrait still compiles, validates, and renders cleanly.
	legacy := New()
	rev, err := legacy.Find("")
	if err != nil {
		t.Fatalf("legacy Find failed: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("legacy Validate failed: %v", err)
	}
	img1, err := RenderAtScale(context.Background(), rev, "full", "", 1)
	if err != nil {
		t.Fatalf("legacy RenderAtScale failed: %v", err)
	}
	img2, err := RenderProgressive(context.Background(), ProgressiveFrameFromRevision(rev, 1, 1.0))
	if err != nil {
		t.Fatalf("legacy RenderProgressive failed: %v", err)
	}
	if d := diffNRGBA(img1, img2); d != 0 {
		t.Fatalf("legacy portrait RenderAtScale vs Progressive had %d differing pixels", d)
	}
}
