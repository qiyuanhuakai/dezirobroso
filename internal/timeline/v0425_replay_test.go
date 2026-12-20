package timeline

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"testing"

	"dezirobroso/internal/pilot"
)

func diffNRGBAPixels(a, b *image.NRGBA) int {
	if a.Bounds() != b.Bounds() {
		return -1
	}
	diff := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			diff++
		}
	}
	return diff
}

func TestV0425TimelineReplayZeroPixelDiffAtScale1And2(t *testing.T) {
	ctx := context.Background()
	stampPNG := makeReplayTestPNGBase64(t, 4, 4, color.NRGBA{R: 255, G: 200, B: 60, A: 255})
	op70 := uint16(45875)
	op55 := uint16(36044)
	axisX := 48.0

	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{96, 96},
		Brief: pilot.Brief{
			Title:  "v0425-replay",
			Prompt: "v0.4.25 full feature timeline replay zero-diff verification",
			Palette: map[string]string{
				"sky":    "#2266dd",
				"gold":   "#ffdd44",
				"shadow": "#181228",
				"rose":   "#ee5577",
				"ink":    "#121018",
			},
		},
		Shapes: map[string]pilot.Shape{
			"arc":  {Path: "M 12 82 Q 48 70 84 82 Q 48 92 12 82 Z"},
			"card": {Path: "M 16 16 L 80 16 L 80 80 L 16 80 Z"},
		},
		Groups: []pilot.LayerGroup{
			{
				ID:   "grp-v0425",
				Name: "V0425 Group",
				ColorAdjust: &pilot.ColorAdjust{
					GradientMap: []pilot.GradientStop{
						{Offset: 0, Color: "$shadow"},
						{Offset: 1, Color: "$gold"},
					},
					GradientMapStrength: 0.15,
					GradientMapSpace:    pilot.ColorSpaceOKLab,
				},
			},
		},
		Symbols: map[string]pilot.Symbol{
			"star": {
				Marks: []pilot.Mark{
					{ID: "star-poly", Stage: pilot.Base, Path: "M 0 3 L 3 0 L 6 3 L 3 6 Z", Color: "$gold"},
				},
			},
		},
		Layers: []pilot.Layer{
			{
				ID:         "pigment-bg",
				Name:       "Pigment Background",
				ColorSpace: pilot.ColorSpacePigment,
				Marks: []pilot.Mark{
					{
						ID:    "bg-mix",
						Stage: pilot.Base,
						Path:  "M 0 0 L 96 0 L 96 96 L 0 96 Z",
						Gradient: &pilot.Gradient{
							Kind:       pilot.GradientLinear,
							Start:      [2]float64{0, 0},
							End:        [2]float64{96, 0},
							ColorSpace: pilot.GradientSpacePigment,
							Stops: []pilot.GradientStop{
								{Offset: 0, Color: "#0000ff"},
								{Offset: 1, Color: "#ffff00"},
							},
						},
					},
					{
						ID:    "bg-smudge",
						Stage: pilot.Shade,
						Color: "$rose",
						Smudge: &pilot.SmudgeBrush{
							Path:     "M 14 48 L 82 48",
							Radius:   8,
							Strength: 0.65,
							Hardness: 0.35,
							Charge:   0.25,
						},
					},
				},
			},
			{
				ID:   "clip-base",
				Name: "Clip Chain Base",
				Marks: []pilot.Mark{
					{ID: "base-card", Stage: pilot.Base, Source: "card", Color: "#ffffff"},
				},
			},
			{
				ID:          "clip-1",
				Name:        "Clip 1 Pattern",
				ClipToBelow: true,
				BlendMode:   pilot.BlendColor,
				Opacity:     &op70,
				Marks: []pilot.Mark{
					{
						ID:    "pat-fill",
						Stage: pilot.Shade,
						Path:  "M 0 0 L 96 0 L 96 96 L 0 96 Z",
						Pattern: &pilot.PatternFill{
							Kind:       pilot.PatternSymbol,
							TileWidth:  10,
							TileHeight: 10,
							SymbolID:   "star",
						},
					},
				},
			},
			{
				ID:          "clip-2",
				Name:        "Clip 2 AlongStroke",
				ClipToBelow: true,
				BlendMode:   pilot.BlendHue,
				Opacity:     &op55,
				Marks: []pilot.Mark{
					{
						ID:    "ribbon",
						Stage: pilot.Shade,
						Gradient: &pilot.Gradient{
							Kind:        pilot.GradientLinear,
							Start:       [2]float64{0, 0},
							End:         [2]float64{10, 0},
							AlongStroke: true,
							Stops: []pilot.GradientStop{
								{Offset: 0, Color: "$sky"},
								{Offset: 1, Color: "$rose"},
							},
						},
						Pressure: &pilot.PressureStroke{
							Brush:           pilot.PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        pilot.PressureSampling,
							MaxWidth:        5,
							Samples:         []pilot.PressureSample{{18, 30, 0.5}, {48, 22, 1.0}, {78, 32, 0.5}},
						},
					},
				},
			},
			{
				ID:    "fx-layer",
				Name:  "Symmetry Warp FX",
				Group: "grp-v0425",
				ColorAdjust: &pilot.ColorAdjust{
					Levels: &pilot.ToneLevels{InBlack: 0.04, InWhite: 0.96, Gamma: 1.08},
					Curves: &pilot.ToneCurves{Master: []pilot.CurvePoint{{X: 0, Y: 0}, {X: 0.5, Y: 0.56}, {X: 1, Y: 1}}},
				},
				Symmetry: &pilot.SymmetrySpec{Kind: pilot.SymmetryHorizontal, AxisX: &axisX},
				Effects: []pilot.LayerEffect{
					{Kind: pilot.EffectInnerShadow, Color: "$shadow", OffsetX: 2, OffsetY: 2, BlurRadius: 1.5},
					{Kind: pilot.EffectWetEdge, BlurRadius: 2, Strength: 0.5},
					{Kind: pilot.EffectLightWrap, BlurRadius: 3, Strength: 0.45},
					{Kind: pilot.EffectBloom, Threshold: 0.72, BlurRadius: 3, Strength: 0.35},
				},
				Marks: []pilot.Mark{
					{ID: "left-gem", Stage: pilot.Base, Path: "M 20 34 L 40 34 L 40 62 L 20 62 Z", Color: "#ffeedd"},
					{
						ID:    "stamp-dry",
						Stage: pilot.Shade,
						Color: "$gold",
						Dry: &pilot.DryBrush{
							Generator:       pilot.DryGenerator,
							Random:          pilot.DryRandom,
							CoordinateSpace: "document",
							Seed:            5,
							Epoch:           1,
							Centers:         []pilot.DryCenter{{ID: "c1", X: 30, Y: 50, Spread: 5}},
							GrainsPerStamp:  2,
							Diameter:        3,
							Opacity:         65535,
							StampImage:      &pilot.RasterImageSpec{DataBase64: stampPNG, X: 0, Y: 0, Width: 4, Height: 4},
						},
					},
				},
			},
			{
				ID:   "lineart",
				Name: "Auto-Tint Lineart & Speedlines",
				LineartTint: &pilot.LineartTintSpec{
					Radius:          3,
					Darken:          0.4,
					SaturationBoost: 0.2,
					Strength:        0.85,
				},
				Marks: []pilot.Mark{
					{
						ID:    "speed",
						Stage: pilot.Lineart,
						Color: "$ink",
						Speedlines: &pilot.SpeedlinesSpec{
							Kind: pilot.SpeedlinesFocus, CenterX: 48, CenterY: 48, InnerRadius: 28, OuterRadius: 46,
							Count: 12, MinWidth: 0.8, MaxWidth: 2.0, Taper: 0.7, Seed: 3,
						},
					},
					{
						ID:    "txt-arc",
						Stage: pilot.Lineart,
						Color: "$ink",
						Text:  &pilot.TextSpec{Content: "OK", X: 12, Y: 82, Size: 10, FollowShape: "arc"},
					},
				},
			},
			{
				ID:   "warped-accent",
				Name: "Warped Accent",
				Warp: &pilot.WarpSpec{
					Kind:    pilot.WarpPerspective,
					SrcRect: &[4]float64{24, 24, 32, 32},
					DstQuad: [][2]float64{{26, 24}, {56, 22}, {54, 56}, {24, 54}},
				},
				Opacity: &op55,
				Marks: []pilot.Mark{
					{ID: "wa", Stage: pilot.Shade, Path: "M 28 28 L 52 28 L 52 52 L 28 52 Z", Color: "#ffffff"},
				},
			},
		},
	}

	proj, err := plan.Compile()
	if err != nil {
		t.Fatalf("plan.Compile failed: %v", err)
	}
	rev := proj.Revisions[0]
	pd := &ProjectData{
		ProjectID: "v0425-replay",
		Revisions: proj.Revisions,
		ByID:      map[string]pilot.Revision{rev.ID: rev},
	}
	tl, err := Compose(rev, "v0425-replay", ComposeOptions{
		DurationMS: 4000,
	})
	if err != nil {
		t.Fatalf("Compose failed: %v", err)
	}

	for _, scale := range []int{1, 2} {
		eng, err := NewPlaybackEngine(pd, tl, PlaybackOptions{Scale: scale})
		if err != nil {
			t.Fatalf("NewPlaybackEngine(scale=%d) failed: %v", scale, err)
		}

		// Scrub through intermediate timestamps, then forward to 1.0, then backward and back to 1.0
		// to exercise both progressive reveals and cache invalidation.
		for _, frac := range []float64{0.0, 0.25, 0.5, 0.75, 1.0, 0.4, 1.0} {
			if _, _, err := eng.RenderNormalized(ctx, frac); err != nil {
				t.Fatalf("RenderNormalized(scale=%d, t=%.2f) failed: %v", scale, frac, err)
			}
		}

		replayFinal, _, err := eng.RenderNormalized(ctx, 1.0)
		if err != nil {
			t.Fatalf("RenderNormalized(scale=%d, 1.0) failed: %v", scale, err)
		}
		refFinal, err := pilot.RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(scale=%d) failed: %v", scale, err)
		}
		if d := diffNRGBAPixels(replayFinal, refFinal); d != 0 {
			t.Fatalf("scale=%d: timeline replay t=1.0 vs RenderAtScale had %d differing pixels (want 0)", scale, d)
		}
	}
}

func TestV0425ProgressiveSmudgeScrubbing(t *testing.T) {
	ctx := context.Background()
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  pilot.Brief{Title: "smudge-replay", Prompt: "Verify progressive smudge stroke reveal"},
		Layers: []pilot.Layer{
			{
				ID:   "paint",
				Name: "Paint",
				Marks: []pilot.Mark{
					{ID: "left-red", Stage: pilot.Base, Path: "M 0 0 L 32 0 L 32 64 L 0 64 Z", Color: "#ff2222"},
					{ID: "right-blue", Stage: pilot.Base, Path: "M 32 0 L 64 0 L 64 64 L 32 64 Z", Color: "#2222ff"},
					{
						ID:    "drag",
						Stage: pilot.Shade,
						Smudge: &pilot.SmudgeBrush{
							Path:     "M 16 32 L 52 32",
							Radius:   8,
							Strength: 0.85,
							Hardness: 0.5,
						},
					},
				},
			},
		},
	}
	proj, err := plan.Compile()
	if err != nil {
		t.Fatal(err)
	}
	rev := proj.Revisions[0]
	pd := &ProjectData{ProjectID: "smudge-replay", Revisions: proj.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "smudge-replay", ComposeOptions{DurationMS: 3000})
	if err != nil {
		t.Fatal(err)
	}
	eng, err := NewPlaybackEngine(pd, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	midImg, _, err := eng.RenderNormalized(ctx, 0.75)
	if err != nil {
		t.Fatal(err)
	}
	endImg, _, err := eng.RenderNormalized(ctx, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	refImg, err := pilot.RenderAtScale(ctx, rev, "full", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(endImg.Pix, refImg.Pix) {
		t.Fatalf("smudge t=1.0 mismatch vs RenderAtScale: %d differing pixels", diffNRGBAPixels(endImg, refImg))
	}
	// Ensure midImg rendered cleanly without errors (and isn't empty).
	if midImg.NRGBAAt(16, 32).A == 0 {
		t.Fatal("expected non-transparent pixels during smudge playback")
	}
}
