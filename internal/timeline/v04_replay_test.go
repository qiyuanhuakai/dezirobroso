package timeline

import (
	"bytes"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestV04ReplayMatchesRenderAtScalePixelExact(t *testing.T) {
	layerOp := uint16(46000)
	markOp := uint16(36000)
	rev := pilot.Revision{
		ID:      "r001",
		Width:   128,
		Height:  128,
		Profile: pilot.RenderProfile,
		Brief: pilot.Brief{
			Title:  "v0.4 Replay Parity",
			Prompt: "Verify layer styles and v0.4.0 primitives match RenderAtScale at t=1.0",
			Palette: map[string]string{
				"bg":    "#e8d5c4",
				"shade": "#a05568",
				"ink":   "#261c22",
			},
		},
		Shapes: map[string]pilot.Shape{
			"panel": {Path: "M 16 16 L 112 16 L 112 112 L 16 112 Z"},
			"inner": {Path: "M 28 28 L 100 28 L 100 100 L 28 100 Z"},
		},
		Layers: []pilot.Layer{
			{
				ID:   "backdrop",
				Name: "Backdrop",
				Marks: []pilot.Mark{
					{
						ID:    "sky",
						Stage: pilot.Base,
						Path:  "M 0 0 L 128 0 L 128 128 L 0 128 Z",
						Gradient: &pilot.Gradient{
							Kind:  pilot.GradientLinear,
							Start: [2]float64{0, 0},
							End:   [2]float64{128, 128},
							Stops: []pilot.GradientStop{
								{Offset: 0, Color: "$bg"},
								{Offset: 1, Color: "#9ec5e8"},
							},
						},
					},
				},
			},
			{
				ID:   "subject",
				Name: "Subject",
				Marks: []pilot.Mark{
					{
						ID:       "ring",
						Stage:    pilot.Base,
						Path:     "M 20 20 L 108 20 L 108 108 L 20 108 Z M 48 48 L 80 48 L 80 80 L 48 80 Z",
						Color:    "$bg",
						FillRule: pilot.FillRuleEvenOdd,
					},
				},
			},
			{
				ID:          "soft-clipped",
				Name:        "Soft Clipped Shade",
				BlendMode:   pilot.BlendMultiply,
				Opacity:     &layerOp,
				BlurRadius:  2.5,
				ClipToBelow: true,
				Texture:     &pilot.TextureOverlay{Kind: pilot.TexturePaperGrain, Scale: 8, Strength: 0.35, Seed: 11},
				Marks: []pilot.Mark{
					{
						ID:         "blush",
						Stage:      pilot.Shade,
						Path:       "M 24 24 L 96 24 L 96 96 L 24 96 Z",
						Clip:       "panel",
						Clips:      []string{"inner"},
						Color:      "$shade",
						Opacity:    &markOp,
						BlurRadius: 3,
					},
				},
			},
			{
				ID:   "lineart",
				Name: "Lineart",
				Marks: []pilot.Mark{
					{
						ID:         "frame",
						Stage:      pilot.Lineart,
						Path:       "M 20 20 L 108 20 L 108 108 L 20 108 Z",
						Color:      "$ink",
						Stroke:     3,
						StrokeCap:  pilot.StrokeCapSquare,
						StrokeJoin: pilot.StrokeJoinMiter,
						StrokeDash: []float32{10, 5},
					},
					{
						ID:    "flourish",
						Stage: pilot.Lineart,
						Color: "$ink",
						Pressure: &pilot.PressureStroke{
							Brush:           pilot.PressureFlatBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        pilot.PressureSampling,
							MaxWidth:        8,
							TipAspect:       0.3,
							TipAngle:        25,
							Samples:         []pilot.PressureSample{{30, 95, 0.4}, {64, 85, 1.0}, {98, 95, 0.3}},
						},
					},
				},
			},
		},
	}
	rebuilt, err := rev.RebuildDrawing(rev.Shapes, rev.Layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	if err := rebuilt.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	tl, err := Compose(rebuilt, "v04-replay", ComposeOptions{
		DurationMS: 4000,
		Explode: &ExplodeConfig{
			DurationMS: 2000,
			Style:      ExplodeStyleIsometric,
		},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	proj := &ProjectData{
		ProjectID: "v04-replay",
		Revisions: []pilot.Revision{rebuilt},
		ByID:      map[string]pilot.Revision{rebuilt.ID: rebuilt},
	}

	for _, scale := range []int{1, 2} {
		want, err := pilot.RenderAtScale(t.Context(), rebuilt, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(%d): %v", scale, err)
		}
		engine, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: scale})
		if err != nil {
			t.Fatalf("NewPlaybackEngine(%d): %v", scale, err)
		}
		// Scrub mid-painting and mid-explode frames to ensure both work cleanly with v0.4.0 layer styles.
		if _, _, err := engine.RenderAt(t.Context(), 2000); err != nil {
			t.Fatalf("RenderAt(mid-paint, scale=%d): %v", scale, err)
		}
		if _, _, err := engine.RenderAt(t.Context(), tl.PaintEndMS()+1000); err != nil {
			t.Fatalf("RenderAt(explode, scale=%d): %v", scale, err)
		}
		// Render exact end of painting (t=1.0 of painting phase) and verify ZERO pixel diff!
		got, _, err := engine.renderPaintingAt(t.Context(), tl.PaintEndMS())
		if err != nil {
			t.Fatalf("renderPaintingAt(PaintEndMS, scale=%d): %v", scale, err)
		}
		if !bytes.Equal(want.Pix, got.Pix) {
			diffs := 0
			for i := 0; i < len(want.Pix); i += 4 {
				if want.Pix[i] != got.Pix[i] || want.Pix[i+1] != got.Pix[i+1] || want.Pix[i+2] != got.Pix[i+2] || want.Pix[i+3] != got.Pix[i+3] {
					diffs++
				}
			}
			t.Fatalf("timeline replay at PaintEndMS (scale=%d) differed from RenderAtScale on %d pixels", scale, diffs)
		}
	}
}
