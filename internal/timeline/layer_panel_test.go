package timeline

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestLayerPanelConfigValidationAndDefaults(t *testing.T) {
	cfg := &LayerPanelConfig{Enabled: true}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default valid config failed: %v", err)
	}
	if w := cfg.ResolvedWidth(1920); w <= 0 || w >= 1920/2 {
		t.Fatalf("unexpected resolved width for 1920: %d", w)
	}
	if th := cfg.ResolvedTheme("#f7f2e6"); th != "light" {
		t.Fatalf("expected light theme for light matte, got %q", th)
	}
	if th := cfg.ResolvedTheme("#16181f"); th != "dark" {
		t.Fatalf("expected dark theme for dark matte, got %q", th)
	}

	badTheme := &LayerPanelConfig{Enabled: true, Theme: "neon"}
	if err := badTheme.Validate(); err == nil {
		t.Fatalf("expected error for invalid theme")
	}
	badWidth := &LayerPanelConfig{Enabled: true, WidthPx: 50}
	if err := badWidth.Validate(); err == nil {
		t.Fatalf("expected error for too-small width")
	}
}

func TestLayerPanel430LayersLightAndDark(t *testing.T) {
	const layerCount = 430
	rev := pilot.Revision{
		ID:      "rev-430",
		Width:   512,
		Height:  512,
		Profile: pilot.RenderProfile,
		Groups:  []pilot.LayerGroup{{ID: "hair", Name: "头发分层"}},
		Layers:  make([]pilot.Layer, 0, layerCount),
	}
	for i := 0; i < layerCount; i++ {
		img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		c := color.NRGBA{
			R: uint8(40 + (i*37)%180),
			G: uint8(50 + (i*53)%170),
			B: uint8(60 + (i*71)%160),
			A: 255,
		}
		for y := 0; y < 32; y++ {
			for x := 0; x < 32; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("encode tile %d: %v", i, err)
		}
		x0 := float64((i * 13) % 460)
		y0 := float64((i * 17) % 460)
		id := fmt.Sprintf("layer-%03d", i)
		rev.Layers = append(rev.Layers, pilot.Layer{
			ID:    id,
			Name:  fmt.Sprintf("图层_%03d_发丝", i),
			Group: "hair",
			Marks: []pilot.Mark{{
				ID:        id + "-img",
				Stage:     pilot.Base,
				Color:     fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B),
				BlendMode: "normal",
				Image: &pilot.RasterImageSpec{
					DataBase64: base64.StdEncoding.EncodeToString(buf.Bytes()),
					X:          x0,
					Y:          y0,
					Width:      32,
					Height:     32,
					Filter:     pilot.ImageFilterBilinear,
				},
			}},
		})
	}
	if err := rev.FreezeAll(); err != nil {
		t.Fatalf("FreezeAll: %v", err)
	}
	proj := &ProjectData{
		ProjectID: "test-430",
		Revisions: []pilot.Revision{rev},
		ByID:      map[string]pilot.Revision{rev.ID: rev},
	}

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			tl, err := Compose(rev, proj.ProjectID, ComposeOptions{
				RevisionID: rev.ID,
				DurationMS: 12000,
				LayerPanel: &LayerPanelConfig{
					Enabled: true,
					Theme:   theme,
					Title:   "沈红雪 · 430层测试",
				},
				Explode: &ExplodeConfig{
					DurationMS: 4000,
					Style:      ExplodeStyleSweep,
				},
			})
			if err != nil {
				t.Fatalf("Compose: %v", err)
			}
			eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
			if err != nil {
				t.Fatalf("NewPlaybackEngine: %v", err)
			}
			outW, outH := 1280, 720
			panelW := tl.LayerPanel.ResolvedWidth(outW)
			stageW := outW - panelW
			matte := color.NRGBA{R: 247, G: 242, B: 230, A: 255}
			if theme == "dark" {
				matte = color.NRGBA{R: 22, G: 24, B: 31, A: 255}
			}

			var prevHash uint64
			for _, ts := range []int64{100, 4000, 9000, tl.PaintEndMS() + 1500} {
				img, _, err := eng.RenderViewportAt(context.Background(), ts, outW, outH, matte)
				if err != nil {
					t.Fatalf("RenderViewportAt(%d): %v", ts, err)
				}
				nonMatte := 0
				var hash uint64
				for y := 0; y < outH; y += 2 {
					for x := stageW; x < outW; x += 2 {
						c := img.NRGBAAt(x, y)
						if c != matte {
							nonMatte++
						}
						hash = hash*1099511628211 ^ uint64(c.R)<<16 ^ uint64(c.G)<<8 ^ uint64(c.B)
					}
				}
				if nonMatte < 1000 {
					t.Fatalf("panel region at ts=%d has too few non-matte pixels: %d", ts, nonMatte)
				}
				if prevHash != 0 && hash == prevHash {
					t.Fatalf("panel pixels did not change at ts=%d", ts)
				}
				prevHash = hash
			}
		})
	}
}
