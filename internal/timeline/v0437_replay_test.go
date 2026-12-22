package timeline

import (
	"context"
	"testing"

	"dezirobroso/internal/pilot"
)

const replayV0437LUT = `TITLE "Replay Warm Grade"
LUT_3D_SIZE 2
0.02 0.01 0.02
0.98 0.04 0.02
0.02 0.96 0.04
0.99 0.95 0.04
0.02 0.02 0.94
0.98 0.04 0.92
0.04 0.95 0.94
1.00 0.98 0.96
`

func TestV0437TimelineReplayZeroPixelDiffAtScale1And2(t *testing.T) {
	ctx := context.Background()
	vp2 := [2]float64{92, 26}
	persp := &pilot.PerspectiveSpec{
		Kind:          pilot.Perspective2Pt,
		HorizonY:      26,
		VP1:           [2]float64{4, 26},
		VP2:           &vp2,
		GridDivisions: 5,
		Color:         "#6688aa",
	}
	groundQuad, err := pilot.ProjectPlaneQuad(persp, pilot.PlaneProjectionSpec{
		Plane:   pilot.PlaneGround,
		OriginX: 48,
		OriginY: 70,
		Width:   44,
		Depth:   30,
	}, 96, 96)
	if err != nil {
		t.Fatalf("ProjectPlaneQuad failed: %v", err)
	}
	cx, cy := 20.0, 20.0
	tailX, tailY := 42.0, 56.0
	op85 := uint16(55705)

	plan := pilot.Plan{
		Format:      pilot.PlanFormat,
		Canvas:      [2]int{96, 96},
		Perspective: persp,
		Brief: pilot.Brief{
			Title:  "v0437-replay",
			Prompt: "v0.4.37 full feature timeline replay zero-diff verification",
			Palette: map[string]string{
				"sky":    "#3066d0",
				"sun":    "#ffe888",
				"ink":    "#161220",
				"coral":  "#f05a78",
				"mint":   "#44cc99",
				"cream":  "#fffaf0",
				"shadow": "#1a1428",
				"gold":   "#f4b82c",
			},
		},
		Shapes: map[string]pilot.Shape{
			"sqA": {Path: "M 10 56 L 24 56 L 24 70 L 10 70 Z"},
			"sqB": {Path: "M 70 58 L 84 58 L 84 72 L 70 72 Z"},
		},
		Symbols: map[string]pilot.Symbol{
			"leaf": {
				Marks: []pilot.Mark{
					{ID: "leaf-shape", Stage: pilot.Base, Path: "M 0 3 Q 4 0 8 3 Q 4 6 0 3 Z", Color: "$mint"},
				},
			},
		},
		Layers: []pilot.Layer{
			{
				ID:   "bg-atmo",
				Name: "Background Atmosphere",
				ColorAdjust: &pilot.ColorAdjust{
					ColorBalance: &pilot.ColorBalanceSpec{
						Shadows:    [3]float64{-0.15, 0, 0.2},
						Highlights: [3]float64{0.2, 0.05, -0.1},
					},
					SelectiveColor: []pilot.SelectiveColorRule{
						{Target: "blues", Saturation: 0.15},
					},
					LUT3D: &pilot.LUT3DSpec{InlineCube: replayV0437LUT, Strength: 0.55},
				},
				Effects: []pilot.LayerEffect{
					{Kind: pilot.EffectGodRays, CenterX: &cx, CenterY: &cy, Decay: 0.94, Threshold: 0.6, Strength: 0.5, Color: "$sun"},
					{Kind: pilot.EffectVignette, Strength: 0.3, Color: "$shadow"},
					{Kind: pilot.EffectFilmGrain, Strength: 0.12, Spread: 2, Seed: 437, Mode: "mono"},
				},
				Marks: []pilot.Mark{
					{ID: "sky", Stage: pilot.Base, Path: "M 0 0 L 96 0 L 96 96 L 0 96 Z", Color: "$sky"},
					{ID: "sun", Stage: pilot.Base, Path: "M 14 14 L 26 14 L 26 26 L 14 26 Z", Color: "#ffffff"},
				},
			},
			{
				ID:   "floor-tone",
				Name: "Warped Screentone",
				Warp: &pilot.WarpSpec{Kind: pilot.WarpPerspective, DstQuad: groundQuad},
				Effects: []pilot.LayerEffect{
					{Kind: pilot.EffectHalftoneRamp, Mode: "diamonds", Spread: 6, Angle: 45, Color: "$ink", Strength: 0.25},
				},
				Marks: []pilot.Mark{
					{
						ID:    "tone",
						Stage: pilot.Base,
						Path:  "M 14 14 L 46 14 L 46 44 L 14 44 Z",
						Pattern: &pilot.PatternFill{
							Kind:       pilot.PatternScreentone,
							TileWidth:  6,
							TileHeight: 6,
							Foreground: "$ink",
							Background: "$cream",
							RampStart:  0.1,
							RampEnd:    0.75,
							RampSpan:   36,
						},
					},
				},
			},
			{
				ID:      "hero-brushes",
				Name:    "Brushes & Morphs",
				Opacity: &op85,
				Effects: []pilot.LayerEffect{
					{Kind: pilot.EffectBokehBlur, BlurRadius: 2, Sides: 6, HighlightGain: 2.0},
				},
				Marks: []pilot.Mark{
					{
						ID:    "dry-pencil",
						Stage: pilot.Lineart,
						Color: "$ink",
						Pressure: &pilot.PressureStroke{
							Brush:           pilot.PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        pilot.PressureSampling,
							MaxWidth:        6,
							BrushTexture: &pilot.BrushTextureSpec{
								Kind:          pilot.BrushTexCharcoal,
								GrainScale:    2.5,
								ToothStrength: 0.78,
								BristleCount:  8,
								StreakFade:    0.3,
								Seed:          9,
							},
							Samples: []pilot.PressureSample{
								{10, 36, 0.45}, {48, 30, 0.9}, {86, 38, 0.4},
							},
						},
					},
					{
						ID:    "ribbon-line",
						Stage: pilot.Base,
						Color: "$coral",
						Ribbon: &pilot.RibbonBrush{
							Path:         "M 10 82 Q 48 74 86 82",
							Width:        6,
							OutlineWidth: 1.5,
							OutlineColor: "$ink",
							TaperStart:   0.2,
							TaperEnd:     0.2,
						},
					},
					{
						ID:    "art-vine",
						Stage: pilot.Base,
						ArtBrush: &pilot.ArtBrushSpec{
							Path:     "M 10 48 Q 48 40 86 50",
							SymbolID: "leaf",
							Mode:     pilot.ArtBrushRepeat,
							Width:    8,
						},
					},
					{
						ID:    "shape-blend",
						Stage: pilot.Shade,
						PathBlend: &pilot.PathBlendSpec{
							ShapeA:      "sqA",
							ShapeB:      "sqB",
							Steps:       3,
							ColorStart:  "$coral",
							ColorEnd:    "$gold",
							ColorSpace:  pilot.GradientSpaceOKLab,
							StrokeStart: 1.0,
							StrokeEnd:   2.0,
						},
					},
				},
			},
			{
				ID:   "bubble-layer",
				Name: "Speech Bubble & Rich Text",
				Marks: []pilot.Mark{
					{
						ID:    "bubble-text",
						Stage: pilot.Lineart,
						Color: "$ink",
						Bubble: &pilot.SpeechBubbleSpec{
							Kind:         pilot.BubbleOval,
							TailX:        &tailX,
							TailY:        &tailY,
							Padding:      6,
							FillColor:    "$cream",
							OutlineColor: "$ink",
							OutlineWidth: 1.5,
						},
						Text: &pilot.TextSpec{
							X:            48,
							Y:            26,
							Size:         11,
							Align:        pilot.TextAlignCenter,
							OutlineColor: "$cream",
							OutlineWidth: 1.2,
							Spans: []pilot.TextSpan{
								{Content: "OK", Color: "$coral", Font: pilot.FontBold},
								{Content: "!", Color: "$ink"},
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

	pd := &ProjectData{
		ProjectID: "v0437-replay",
		Revisions: proj.Revisions,
		ByID:      map[string]pilot.Revision{rev.ID: rev},
	}
	tl, err := Compose(rev, "v0437-replay", ComposeOptions{
		DurationMS: 4000,
	})
	if err != nil {
		t.Fatalf("timeline.Compose failed: %v", err)
	}

	for _, scale := range []int{1, 2} {
		want, err := pilot.RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(scale=%d) failed: %v", scale, err)
		}
		engine, err := NewPlaybackEngine(pd, tl, PlaybackOptions{Scale: scale})
		if err != nil {
			t.Fatalf("NewPlaybackEngine(scale=%d) failed: %v", scale, err)
		}

		// Render intermediate scrubbed timestamps (exercises partial BrushTexture pressure reveal + composite marks).
		for _, frac := range []float64{0.0, 0.25, 0.5, 0.75} {
			if _, _, err := engine.RenderNormalized(ctx, frac); err != nil {
				t.Fatalf("RenderNormalized(scale=%d, t=%.2f) failed: %v", scale, frac, err)
			}
		}

		// Final frame t=1.0 MUST have 0 differing pixels vs pilot.RenderAtScale!
		got, _, err := engine.RenderNormalized(ctx, 1.0)
		if err != nil {
			t.Fatalf("RenderNormalized(scale=%d, t=1.0) failed: %v", scale, err)
		}
		if d := diffNRGBAPixels(want, got); d != 0 {
			t.Fatalf("scale=%d t=1.0 replay vs RenderAtScale had %d differing pixels (want 0)", scale, d)
		}
	}
}
