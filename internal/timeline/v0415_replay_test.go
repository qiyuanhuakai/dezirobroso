package timeline

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"

	"dezirobroso/internal/pilot"
)

func makeReplayTestPNGBase64(t *testing.T, w, h int, c color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestV0415TimelineReplayZeroPixelDiffAtScale1And2(t *testing.T) {
	ctx := context.Background()
	pngB64 := makeReplayTestPNGBase64(t, 4, 4, color.NRGBA{R: 60, G: 180, B: 220, A: 255})
	op80 := uint16(52428)
	op60 := uint16(39321)
	crossAng := -50.0

	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{96, 96},
		Brief: pilot.Brief{
			Title:      "v0415-replay",
			Prompt:     "v0.4.15 timeline replay zero-diff verification",
			ColorSpace: pilot.ColorSpaceLinear,
			Palette: map[string]string{
				"warm":   "#ee4422",
				"cool":   "#2255cc",
				"shadow": "#111822",
				"gold":   "#ffdd55",
			},
		},
		Shapes: map[string]pilot.Shape{
			"clip-main": {Path: "M 6 6 L 90 6 L 90 90 L 6 90 Z"},
			"mask-main": {Path: "M 10 10 L 86 10 L 86 86 L 10 86 Z"},
		},
		Groups: []pilot.LayerGroup{
			{
				ID:        "grp-root",
				Name:      "Root Group",
				Opacity:   &op80,
				BlendMode: pilot.BlendNormal,
				Effects: []pilot.LayerEffect{
					{Kind: pilot.EffectDropShadow, Color: "$shadow", Opacity: &op60, OffsetX: 2, OffsetY: 2, BlurRadius: 1.5},
				},
			},
			{
				ID:          "grp-child",
				Name:        "Child OKLab Group",
				ParentID:    "grp-root",
				ColorSpace:  pilot.ColorSpaceOKLab,
				ColorAdjust: &pilot.ColorAdjust{Saturation: 0.1, Lightness: 0.04},
				Mask:        &pilot.AlphaMask{Kind: pilot.MaskShape, Shape: "mask-main", Feather: 1},
			},
			{
				ID:     "grp-hidden",
				Name:   "Hidden Group",
				Hidden: true,
			},
		},
		Symbols: map[string]pilot.Symbol{
			"gem": {
				Marks: []pilot.Mark{
					{ID: "gem-fill", Stage: pilot.Base, Path: "M 0 -6 L 6 0 L 0 6 L -6 0 Z", Color: "#ffffff"},
				},
			},
		},
		Layers: []pilot.Layer{
			{
				ID:   "bg",
				Name: "Background",
				Marks: []pilot.Mark{
					{
						ID:    "mesh-fill",
						Stage: pilot.Base,
						Path:  "M 0 0 L 96 0 L 96 48 L 0 48 Z",
						Gradient: &pilot.Gradient{
							Kind:       pilot.GradientMesh,
							ColorSpace: pilot.GradientSpaceLinear,
							Points: []pilot.MeshPoint{
								{X: 12, Y: 12, Color: "$warm", Weight: 1.2},
								{X: 84, Y: 36, Color: "$cool", Weight: 1.0},
							},
						},
					},
					{
						ID:    "conic-fill",
						Stage: pilot.Base,
						Path:  "M 0 48 L 96 48 L 96 96 L 0 96 Z",
						Gradient: &pilot.Gradient{
							Kind:       pilot.GradientConic,
							Start:      [2]float64{48, 72},
							Angle:      45,
							ColorSpace: pilot.GradientSpaceOKLab,
							Stops: []pilot.GradientStop{
								{Offset: 0, Color: "$warm"},
								{Offset: 0.5, Color: "$cool"},
								{Offset: 1, Color: "$warm"},
							},
						},
					},
				},
			},
			{
				ID:    "hidden-layer",
				Name:  "Hidden Layer",
				Group: "grp-hidden",
				Marks: []pilot.Mark{
					{ID: "hidden-sq", Stage: pilot.Base, Path: "M 0 0 L 96 0 L 96 96 L 0 96 Z", Color: "#ff00ff"},
				},
			},
			{
				ID:    "mid",
				Name:  "Grouped Strokes",
				Group: "grp-child",
				Marks: []pilot.Mark{
					{
						ID:    "dry-stroke",
						Stage: pilot.Shade,
						Color: "$warm",
						Dry: &pilot.DryBrush{
							Generator:       pilot.DryPathGenerator,
							Random:          pilot.DryRandom,
							CoordinateSpace: "document",
							Seed:            555,
							GrainsPerStamp:  2,
							Diameter:        2.0,
							Opacity:         42000,
							Path:            "M 16 26 Q 48 10 80 26",
							Spacing:         6,
							Spread:          2.5,
							TangentAlign:    true,
							FiberAspect:     2.0,
							PressureWidth:   []float64{0.5, 1.3, 0.5},
							HueJitter:       20,
							ValueJitter:     0.15,
						},
					},
					{
						ID:    "cross-hatch",
						Stage: pilot.Shade,
						Color: "#203040",
						Clip:  "clip-main",
						Hatch: &pilot.Hatch{
							Generator:       pilot.HatchGenerator,
							CoordinateSpace: "document",
							Guide:           []pilot.GuidePoint{{20, 44}, {76, 44}},
							BaseSpacing:     14,
							Subdivisions:    1,
							Angle:           40,
							LineLength:      14,
							LineWidth:       2.0,
							TaperStart:      0.2,
							TaperEnd:        0.2,
							CrossAngle:      &crossAng,
							CrossSpacing:    18,
						},
					},
				},
			},
			{
				ID:    "top",
				Name:  "Symbols Image Text",
				Group: "grp-root",
				Marks: []pilot.Mark{
					{
						ID:    "gems",
						Stage: pilot.Shade,
						Symbol: &pilot.SymbolStamp{
							SymbolID: "gem",
							Instances: []pilot.SymbolInstance{
								{X: 28, Y: 66, ScaleX: 1.1, ScaleY: 1.1, Angle: 15, Tint: "$gold"},
								{X: 68, Y: 66, ScaleX: 0.9, ScaleY: 0.9, Angle: -15, Opacity: &op60, Tint: "$warm"},
							},
						},
						Effects: []pilot.LayerEffect{
							{Kind: pilot.EffectOutline, Color: "$shadow", Spread: 1},
						},
					},
					{
						ID:    "photo",
						Stage: pilot.Base,
						Image: &pilot.RasterImageSpec{
							DataBase64: pngB64,
							X:          40,
							Y:          56,
							Width:      16,
							Height:     16,
							Angle:      10,
						},
						Mask: &pilot.AlphaMask{
							Kind:  pilot.MaskLinear,
							Start: [2]float64{40, 56},
							End:   [2]float64{56, 72},
							Stops: []pilot.MaskStop{{Offset: 0, Alpha: 1}, {Offset: 1, Alpha: 0.2}},
						},
					},
					{
						ID:    "label",
						Stage: pilot.Lineart,
						Color: "#111111",
						Text: &pilot.TextSpec{
							Content: "OK",
							X:       48,
							Y:       84,
							Size:    14,
							Align:   pilot.TextAlignCenter,
							Font:    pilot.FontBold,
						},
					},
				},
			},
		},
	}

	proj, err := plan.Compile()
	if err != nil {
		t.Fatalf("plan.Compile: %v", err)
	}
	rev := proj.Revisions[0]
	projData := &ProjectData{
		ProjectID: "v0415-replay",
		Revisions: proj.Revisions,
		ByID:      map[string]pilot.Revision{rev.ID: rev},
	}
	tl, err := Compose(rev, "v0415-replay", ComposeOptions{
		DurationMS: 4000,
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	for _, scale := range []int{1, 2} {
		want, err := pilot.RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(scale=%d): %v", scale, err)
		}
		engine, err := NewPlaybackEngine(projData, tl, PlaybackOptions{Scale: scale})
		if err != nil {
			t.Fatalf("NewPlaybackEngine(scale=%d): %v", scale, err)
		}

		// Render intermediate scrubbed timestamps (forward + backward) to exercise partial reveal & caching.
		for _, normT := range []float64{0.2, 0.5, 0.8, 0.4, 1.0} {
			got, _, err := engine.RenderNormalized(ctx, normT)
			if err != nil {
				t.Fatalf("RenderNormalized(scale=%d, t=%g): %v", scale, normT, err)
			}
			if normT == 1.0 {
				if !bytes.Equal(want.Pix, got.Pix) {
					diffs := 0
					for i := range want.Pix {
						if want.Pix[i] != got.Pix[i] {
							diffs++
						}
					}
					t.Fatalf("scale=%d t=1.0 differed from RenderAtScale by %d channel bytes", scale, diffs)
				}
			}
		}

		// ResetCache and render t=1.0 cold must also be 0-pixel-diff.
		engine.ResetCache()
		cold, _, err := engine.RenderNormalized(ctx, 1.0)
		if err != nil {
			t.Fatalf("RenderNormalized cold(scale=%d): %v", scale, err)
		}
		if !bytes.Equal(want.Pix, cold.Pix) {
			t.Fatalf("scale=%d cold t=1.0 differed from RenderAtScale", scale)
		}
	}
}
