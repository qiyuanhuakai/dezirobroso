package partinpaint

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestDefaultOptionsAndClamp(t *testing.T) {
	def := DefaultOptions()
	if def.ExpandPx != 28 {
		t.Fatalf("ExpandPx = %d, want 28", def.ExpandPx)
	}
	if def.AlphaThreshold != 16 {
		t.Fatalf("AlphaThreshold = %d, want 16", def.AlphaThreshold)
	}
	if !def.ExcludeDarkLineart {
		t.Fatal("ExcludeDarkLineart = false, want true")
	}
	if def.DarkLumaMax != 0.22 {
		t.Fatalf("DarkLumaMax = %v, want 0.22", def.DarkLumaMax)
	}
	if def.DiffusionIters != 24 {
		t.Fatalf("DiffusionIters = %d, want 24", def.DiffusionIters)
	}
	if def.FeatherPx != 2.0 {
		t.Fatalf("FeatherPx = %v, want 2.0", def.FeatherPx)
	}

	base := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	base.SetNRGBA(10, 10, color.NRGBA{R: 220, G: 180, B: 150, A: 255})

	resLow, err := InpaintOccluded(base, nil, Options{ExpandPx: 1, DiffusionIters: -5})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resLow.ExpandPx != 4 {
		t.Fatalf("clamped low ExpandPx = %d, want 4", resLow.ExpandPx)
	}

	resHigh, err := InpaintOccluded(base, nil, Options{ExpandPx: 200, DiffusionIters: 500})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resHigh.ExpandPx != 80 {
		t.Fatalf("clamped high ExpandPx = %d, want 80", resHigh.ExpandPx)
	}
}

func TestForeheadGradientExcludesDarkLineart(t *testing.T) {
	// 40x40 image: forehead skin occupies y in [20, 39], with a horizontal
	// gradient across x, and a 2px dark lineart border at y in [20, 21].
	// We expect the synthesized region y in [8, 19] to smoothly match the skin
	// gradient and NOT smear dark lineart pixels.
	base := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := 20; y < 40; y++ {
		for x := 0; x < 40; x++ {
			if y <= 21 {
				// Dark brown/black outline.
				base.SetNRGBA(x, y, color.NRGBA{R: 20, G: 15, B: 15, A: 255})
			} else {
				// Warm skin tone with horizontal shading gradient.
				tVal := float64(x) / 39.0
				r := uint8(230 + 20*tVal)
				g := uint8(170 + 30*tVal)
				b := uint8(140 + 25*tVal)
				base.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
			}
		}
	}

	opts := DefaultOptions()
	opts.ExpandPx = 12
	res, err := InpaintOccluded(base, nil, opts)
	if err != nil {
		t.Fatalf("InpaintOccluded failed: %v", err)
	}
	if res.FilledPixels == 0 {
		t.Fatal("expected filled pixels > 0")
	}

	// Verify dark lineart pixels in base were preserved untouched.
	origLine := res.Filled.NRGBAAt(20, 20)
	if origLine != (color.NRGBA{R: 20, G: 15, B: 15, A: 255}) {
		t.Fatalf("original lineart modified: got %+v", origLine)
	}

	// Verify synthesized forehead pixels are bright skin, not dark streaks.
	for y := 10; y <= 19; y++ {
		for x := 5; x < 35; x++ {
			c := res.Filled.NRGBAAt(x, y)
			if c.A < 200 {
				t.Fatalf("unexpected low alpha at (%d,%d): %+v", x, y, c)
			}
			luma := relativeLuma(c.R, c.G, c.B)
			if luma < 0.60 {
				t.Fatalf("dark streak detected at (%d,%d): %+v (luma=%.3f)", x, y, c, luma)
			}
		}
	}

	// Verify left-to-right gradient direction is preserved in synthesized region.
	left := res.Filled.NRGBAAt(4, 15)
	right := res.Filled.NRGBAAt(35, 15)
	if right.G <= left.G || right.R <= left.R {
		t.Fatalf("expected horizontal skin gradient preserved: left=%+v right=%+v", left, right)
	}
}

func TestExplicitOccluderMask(t *testing.T) {
	// Base is opaque on right half (x >= 25).
	// Occluder only covers a vertical strip x in [15, 24], y in [10, 29].
	base := image.NewNRGBA(image.Rect(0, 0, 50, 40))
	for y := 0; y < 40; y++ {
		for x := 25; x < 50; x++ {
			base.SetNRGBA(x, y, color.NRGBA{R: 210, G: 165, B: 140, A: 255})
		}
	}

	occluder := image.NewNRGBA(image.Rect(0, 0, 50, 40))
	for y := 10; y < 30; y++ {
		for x := 15; x < 25; x++ {
			occluder.SetNRGBA(x, y, color.NRGBA{R: 60, G: 60, B: 80, A: 255})
		}
	}

	opts := DefaultOptions()
	opts.ExpandPx = 15
	res, err := InpaintOccluded(base, occluder, opts)
	if err != nil {
		t.Fatalf("InpaintOccluded failed: %v", err)
	}

	// Inside occluder and within ExpandPx -> filled.
	if res.Filled.NRGBAAt(20, 20).A == 0 {
		t.Fatal("expected pixel (20,20) inside occluder to be filled")
	}
	// Outside occluder -> must stay transparent.
	if res.Filled.NRGBAAt(20, 5).A != 0 {
		t.Fatalf("expected pixel (20,5) outside occluder to stay transparent, got %+v", res.Filled.NRGBAAt(20, 5))
	}
	if res.Filled.NRGBAAt(12, 20).A != 0 {
		t.Fatalf("expected pixel (12,20) outside occluder to stay transparent, got %+v", res.Filled.NRGBAAt(12, 20))
	}
	// Expected exact count: 10 wide * 20 tall = 200 pixels.
	if res.FilledPixels != 200 {
		t.Fatalf("FilledPixels = %d, want 200", res.FilledPixels)
	}
}

func TestNilOccluderExpansionAndFeather(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 50, 50))
	for y := 20; y < 30; y++ {
		for x := 20; x < 30; x++ {
			base.SetNRGBA(x, y, color.NRGBA{R: 180, G: 210, B: 230, A: 255})
		}
	}

	opts := DefaultOptions()
	opts.ExpandPx = 10
	opts.FeatherPx = 3.0
	res, err := InpaintOccluded(base, nil, opts)
	if err != nil {
		t.Fatalf("InpaintOccluded failed: %v", err)
	}

	if res.FilledPixels == 0 {
		t.Fatal("expected filled pixels > 0")
	}
	// Near boundary (distance 2) -> full opacity.
	near := res.Filled.NRGBAAt(25, 18)
	if near.A != 255 {
		t.Fatalf("expected near pixel full alpha 255, got %+v", near)
	}
	// Outer edge (distance 10) -> feathered alpha (< 255 and > 0).
	outer := res.Filled.NRGBAAt(25, 10)
	if outer.A == 0 || outer.A >= 255 {
		t.Fatalf("expected feathered outer pixel alpha in (0,255), got %+v", outer)
	}
	// Beyond ExpandPx (distance 12) -> untouched transparent.
	beyond := res.Filled.NRGBAAt(25, 8)
	if beyond.A != 0 {
		t.Fatalf("expected pixel beyond ExpandPx to remain transparent, got %+v", beyond)
	}
}

func TestAllDarkHairFallback(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 16; y < 32; y++ {
		for x := 0; x < 32; x++ {
			base.SetNRGBA(x, y, color.NRGBA{R: 25, G: 20, B: 30, A: 255})
		}
	}

	opts := DefaultOptions()
	opts.ExcludeDarkLineart = true
	opts.DarkLumaMax = 0.22
	opts.ExpandPx = 8
	res, err := InpaintOccluded(base, nil, opts)
	if err != nil {
		t.Fatalf("InpaintOccluded failed: %v", err)
	}
	if res.FilledPixels == 0 {
		t.Fatal("expected dark hair fallback to fill pixels")
	}
	c := res.Filled.NRGBAAt(16, 12)
	if c.A == 0 {
		t.Fatal("expected synthesized hair pixel to be visible")
	}
	if math.Abs(float64(c.R)-25) > 2 || math.Abs(float64(c.G)-20) > 2 || math.Abs(float64(c.B)-30) > 2 {
		t.Fatalf("unexpected fallback color: got %+v, want ~{25,20,30}", c)
	}
}

func TestSubImageSafetyAndOverlay(t *testing.T) {
	atlas := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	subRect := image.Rect(30, 30, 60, 60)
	sub := atlas.SubImage(subRect).(*image.NRGBA)

	for y := 45; y < 60; y++ {
		for x := 30; x < 60; x++ {
			sub.SetNRGBA(x, y, color.NRGBA{R: 235, G: 195, B: 170, A: 255})
		}
	}

	occAtlas := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	occSub := occAtlas.SubImage(image.Rect(35, 35, 55, 45)).(*image.NRGBA)
	for y := 35; y < 45; y++ {
		for x := 35; x < 55; x++ {
			occSub.SetNRGBA(x, y, color.NRGBA{R: 100, G: 50, B: 150, A: 255})
		}
	}

	opts := DefaultOptions()
	opts.ExpandPx = 12
	res, err := InpaintOccluded(sub, occSub, opts)
	if err != nil {
		t.Fatalf("InpaintOccluded on SubImage failed: %v", err)
	}
	if res.Bounds != subRect {
		t.Fatalf("Bounds = %v, want %v", res.Bounds, subRect)
	}
	if res.Filled.Bounds() != subRect || res.Overlay.Bounds() != subRect {
		t.Fatalf("output bounds mismatch: filled=%v overlay=%v want=%v", res.Filled.Bounds(), res.Overlay.Bounds(), subRect)
	}
	if res.FilledPixels == 0 {
		t.Fatal("expected filled pixels > 0 on SubImage")
	}

	// Overlay should tint filled pixels magenta/red (R > G and B > G).
	ov := res.Overlay.NRGBAAt(45, 40)
	fl := res.Filled.NRGBAAt(45, 40)
	if ov.A == 0 {
		t.Fatal("expected overlay pixel at (45,40) to be visible")
	}
	if ov == fl {
		t.Fatalf("expected overlay pixel %+v to differ from filled pixel %+v", ov, fl)
	}
	if ov.R <= ov.G {
		t.Fatalf("expected magenta/red tint in overlay (R > G), got %+v", ov)
	}

	// Original base pixel in overlay should remain untouched.
	orig := res.Overlay.NRGBAAt(45, 50)
	if orig != (color.NRGBA{R: 235, G: 195, B: 170, A: 255}) {
		t.Fatalf("overlay altered original base pixel: got %+v", orig)
	}
}
