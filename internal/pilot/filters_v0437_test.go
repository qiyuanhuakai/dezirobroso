package pilot

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestV0437EffectsValidationAndPalette(t *testing.T) {
	cx, cy := 32.0, 20.0
	op := uint16(52000)
	valid := []LayerEffect{
		{Kind: EffectGodRays, Color: "$sun", CenterX: &cx, CenterY: &cy, Decay: 0.94, Threshold: 0.5, Strength: 0.8, Mode: "emit", Opacity: &op},
		{Kind: EffectGodRays, Color: "#ffeeaa", Mode: "occlude", Decay: 0.90, Invert: true},
		{Kind: EffectBokehBlur, BlurRadius: 6, Sides: 6, HighlightGain: 3.5, Angle: 15, Threshold: 0.7},
		{Kind: EffectBokehBlur, BlurRadius: 4, Sides: 0, HighlightGain: 0},
		{Kind: EffectVignette, Color: "$shadow", Strength: 0.7, Spread: 16, BlurRadius: 20},
		{Kind: EffectFilmGrain, Strength: 0.25, Spread: 2, Seed: 42, Mode: "mono"},
		{Kind: EffectFilmGrain, Strength: 0.2, Spread: 4, Seed: 99, Mode: "color"},
		{Kind: EffectHalftoneRamp, Color: "$ink", Spread: 8, Angle: 45, Strength: 1.0, Mode: "dots"},
		{Kind: EffectHalftoneRamp, Spread: 10, Angle: 30, Mode: "lines", Invert: true},
		{Kind: EffectHalftoneRamp, Spread: 6, Mode: "diamonds"},
	}
	palette := map[string]string{
		"sun":    "#ffe499",
		"shadow": "#120c24",
		"ink":    "#1a1826",
	}
	for i, eff := range valid {
		res, err := eff.ResolvePalette(palette)
		if err != nil {
			t.Fatalf("effect %d (%s) ResolvePalette failed: %v", i, eff.Kind, err)
		}
		if err := res.Validate(); err != nil {
			t.Fatalf("effect %d (%s) Validate failed: %v", i, eff.Kind, err)
		}
		cp := res.Clone()
		if !res.Equal(cp) {
			t.Fatalf("effect %d (%s) Clone != original", i, eff.Kind)
		}
	}

	invalid := []LayerEffect{
		{Kind: EffectBokehBlur, Sides: 4},
		{Kind: EffectBokehBlur, Sides: 9},
		{Kind: EffectBokehBlur, HighlightGain: -0.5},
		{Kind: EffectBokehBlur, HighlightGain: 8.5},
		{Kind: EffectBokehBlur, Mode: "hex"},
		{Kind: EffectGodRays, Decay: 0.4},
		{Kind: EffectGodRays, Decay: 0.995},
		{Kind: EffectGodRays, Mode: "radial"},
		{Kind: EffectVignette, Mode: "radial"},
		{Kind: EffectFilmGrain, Mode: "rgb"},
		{Kind: EffectFilmGrain, Spread: 0.5},
		{Kind: EffectFilmGrain, Spread: 12},
		{Kind: EffectHalftoneRamp, Mode: "squares"},
		{Kind: EffectHalftoneRamp, Spread: 1},
	}
	for i, eff := range invalid {
		if err := eff.Validate(); err == nil {
			t.Fatalf("invalid effect %d (%+v) unexpectedly passed Validate", i, eff)
		}
	}
}

func TestV0437GodRays(t *testing.T) {
	// 1. Bright-pixel mode: bright sun circle at (16, 32) radiates warm shafts outward.
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(src, image.Rect(12, 28, 20, 36), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})

	cx, cy := 16.0, 32.0
	eff := LayerEffect{
		Kind:      EffectGodRays,
		CenterX:   &cx,
		CenterY:   &cy,
		Decay:     0.95,
		Threshold: 0.5,
		Strength:  0.85,
		Color:     "#ffcc66",
	}
	out1, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{eff}, 1)
	if err != nil {
		t.Fatalf("god-rays bright failed: %v", err)
	}
	assertPremulValid(t, out1)

	// Determinism check.
	out2, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{eff}, 1)
	if err != nil {
		t.Fatalf("god-rays bright (2) failed: %v", err)
	}
	if !bytes.Equal(out1.Pix, out2.Pix) {
		t.Fatal("god-rays must be deterministic")
	}

	// Rays radiate outward from (16, 32) into transparent area with exponential decay.
	near := out1.RGBA64At(24, 32)
	far := out1.RGBA64At(48, 32)
	if !(near.A > 0 && near.R > near.B && near.R > far.R && far.R > 0) {
		t.Fatalf("expected warm decaying god rays from (16,32): near=%+v far=%+v", near, far)
	}

	// 2. Occlude mode: opaque wall with transparent window slit at y=[28..36], sun at (8, 32).
	// Pixels aligned with the gap should receive stronger shafts than pixels behind the solid wall.
	wall := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(wall, image.Rect(20, 0, 28, 28), color.RGBA64{R: 8000, G: 8000, B: 12000, A: 65535})
	fillRectRGBA64(wall, image.Rect(20, 36, 28, 64), color.RGBA64{R: 8000, G: 8000, B: 12000, A: 65535})

	scx, scy := 8.0, 32.0
	occOut, err := ApplyEffectsToBuffer(context.Background(), wall, []LayerEffect{
		{Kind: EffectGodRays, Mode: "occlude", CenterX: &scx, CenterY: &scy, Decay: 0.95, Strength: 0.85, Color: "#ffeeaa"},
	}, 1)
	if err != nil {
		t.Fatalf("god-rays occlude failed: %v", err)
	}
	assertPremulValid(t, occOut)
	beam := occOut.RGBA64At(44, 32)   // aligned with transparent window gap
	shadow := occOut.RGBA64At(44, 12) // behind opaque upper wall
	if !(beam.R > shadow.R+3000 && beam.R > beam.B) {
		t.Fatalf("occlude god rays expected brighter warm shaft through gap (%+v) than behind wall (%+v)", beam, shadow)
	}
}

func TestV0437BokehBlur(t *testing.T) {
	// Small bright white highlight (4x4) on dark opaque background.
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(src, src.Bounds(), color.RGBA64{R: 6000, G: 6000, B: 8000, A: 65535})
	fillRectRGBA64(src, image.Rect(30, 30, 34, 34), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})

	// 1. HighlightGain > 0 blooms highlight into vivid bright bokeh disc vs HighlightGain == 0.
	noGain, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectBokehBlur, BlurRadius: 8, Sides: 0, HighlightGain: 0},
	}, 1)
	if err != nil {
		t.Fatalf("bokeh-blur (no gain) failed: %v", err)
	}
	withGain, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectBokehBlur, BlurRadius: 8, Sides: 0, HighlightGain: 4.0},
	}, 1)
	if err != nil {
		t.Fatalf("bokeh-blur (with gain) failed: %v", err)
	}
	assertPremulValid(t, noGain)
	assertPremulValid(t, withGain)

	discNoGain := noGain.RGBA64At(36, 32)
	discGain := withGain.RGBA64At(36, 32)
	if !(discGain.R > discNoGain.R+15000 && discGain.R > 30000) {
		t.Fatalf("HighlightGain should bloom specular bokeh disc brightly: gain=%+v noGain=%+v", discGain, discNoGain)
	}
	// Far background stays dark and clean.
	bg := withGain.RGBA64At(4, 4)
	if bg.R != 6000 || bg.G != 6000 || bg.B != 8000 {
		t.Fatalf("far uniform background should remain untouched, got %+v", bg)
	}

	// 2. Polygonal aperture (hexagonal, Sides=6) differs from circular aperture (Sides=0).
	hexOut, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectBokehBlur, BlurRadius: 8, Sides: 6, HighlightGain: 4.0, Angle: 0},
	}, 1)
	if err != nil {
		t.Fatalf("bokeh-blur hex failed: %v", err)
	}
	assertPremulValid(t, hexOut)
	if bytes.Equal(hexOut.Pix, withGain.Pix) {
		t.Fatal("hexagonal bokeh (Sides=6) should differ geometrically from circular bokeh (Sides=0)")
	}

	// 3. Transparent canvas bright point highlight forms clean premultiplied bokeh disc.
	trans := image.NewRGBA64(image.Rect(0, 0, 48, 48))
	fillRectRGBA64(trans, image.Rect(23, 23, 25, 25), color.RGBA64{R: 65535, G: 50000, B: 20000, A: 65535})
	transOut, err := ApplyEffectsToBuffer(context.Background(), trans, []LayerEffect{
		{Kind: EffectBokehBlur, BlurRadius: 6, Sides: 5, HighlightGain: 3.0},
	}, 1)
	if err != nil {
		t.Fatalf("bokeh-blur transparent failed: %v", err)
	}
	assertPremulValid(t, transOut)
	if transOut.RGBA64At(26, 24).A == 0 || transOut.RGBA64At(26, 24).R == 0 {
		t.Fatalf("expected glowing bokeh disc on transparent canvas, got %+v", transOut.RGBA64At(26, 24))
	}
}

func TestV0437Vignette(t *testing.T) {
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(src, image.Rect(0, 0, 64, 60), color.RGBA64{R: 50000, G: 50000, B: 50000, A: 65535})
	// Semi-transparent corner pixel & transparent bottom strip to verify alpha preservation.
	src.SetRGBA64(2, 2, color.RGBA64{R: 25000, G: 25000, B: 25000, A: 32768})

	out, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectVignette, Strength: 0.8},
	}, 1)
	if err != nil {
		t.Fatalf("vignette failed: %v", err)
	}
	assertPremulValid(t, out)

	center := out.RGBA64At(32, 32)
	edge := out.RGBA64At(4, 32)
	corner := out.RGBA64At(1, 1)
	if center.R != 50000 {
		t.Fatalf("vignette center should remain untouched (50000), got %+v", center)
	}
	if !(corner.R < edge.R && edge.R < center.R) {
		t.Fatalf("vignette should darken smoothly corner < edge < center: corner=%+v edge=%+v center=%+v", corner, edge, center)
	}
	if out.RGBA64At(2, 2).A != 32768 {
		t.Fatalf("vignette must preserve exact semi-transparent alpha 32768, got %d", out.RGBA64At(2, 2).A)
	}
	if out.RGBA64At(32, 62).A != 0 {
		t.Fatal("vignette must preserve transparent pixels")
	}

	// Optional colored vignette tints corners toward target color.
	tinted, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectVignette, Strength: 0.9, Color: "#0000ff"},
	}, 1)
	if err != nil {
		t.Fatalf("colored vignette failed: %v", err)
	}
	cTint := tinted.RGBA64At(1, 1)
	if !(cTint.B > cTint.R+25000 && cTint.B > cTint.G+25000) {
		t.Fatalf("blue vignette corner should shift strongly toward blue, got %+v", cTint)
	}
}

func TestV0437FilmGrain(t *testing.T) {
	// 3 horizontal bands: dark (0.05), midtone (0.50), pure white (1.0), plus transparent row.
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(src, image.Rect(0, 0, 64, 20), color.RGBA64{R: 3277, G: 3277, B: 3277, A: 65535})
	fillRectRGBA64(src, image.Rect(0, 20, 64, 40), color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535})
	fillRectRGBA64(src, image.Rect(0, 40, 64, 60), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})
	src.SetRGBA64(10, 30, color.RGBA64{R: 16384, G: 16384, B: 16384, A: 32768})

	effMono := LayerEffect{Kind: EffectFilmGrain, Strength: 0.5, Spread: 2, Seed: 77, Mode: "mono"}
	g1, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{effMono}, 1)
	if err != nil {
		t.Fatalf("film-grain mono failed: %v", err)
	}
	g2, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{effMono}, 1)
	if err != nil {
		t.Fatalf("film-grain mono (2) failed: %v", err)
	}
	assertPremulValid(t, g1)
	if !bytes.Equal(g1.Pix, g2.Pix) {
		t.Fatal("film-grain must be deterministic for same seed")
	}

	// Different seed produces different grain.
	effOtherSeed := effMono
	effOtherSeed.Seed = 78
	gOther, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{effOtherSeed}, 1)
	if err != nil {
		t.Fatalf("film-grain other seed failed: %v", err)
	}
	if bytes.Equal(g1.Pix, gOther.Pix) {
		t.Fatal("film-grain with different seed should produce different output")
	}

	// Mono mode keeps R==G==B on neutral gray; midtone variance > dark variance; pure white stays clean.
	bandDev := func(img *image.RGBA64, y0, y1 int, base float64) float64 {
		var sum float64
		var count float64
		for y := y0; y < y1; y++ {
			for x := range 64 {
				p := img.RGBA64At(x, y)
				if p.A != 65535 {
					continue
				}
				if p.R != p.G || p.G != p.B {
					t.Fatalf("mono film-grain broke neutral RGB equality at (%d,%d): %+v", x, y, p)
				}
				d := float64(p.R) - base
				sum += d * d
				count++
			}
		}
		return math.Sqrt(sum / max(1.0, count))
	}
	darkStd := bandDev(g1, 0, 20, 3277)
	midStd := bandDev(g1, 20, 40, 32768)
	whiteStd := bandDev(g1, 40, 60, 65535)
	if !(midStd > darkStd*3.0 && midStd > 1000 && whiteStd == 0) {
		t.Fatalf("expected luminance bell-curve grain (midStd >> darkStd, whiteStd==0): dark=%.1f mid=%.1f white=%.1f", darkStd, midStd, whiteStd)
	}
	if g1.RGBA64At(10, 30).A != 32768 || g1.RGBA64At(10, 62).A != 0 {
		t.Fatal("film-grain must preserve alpha exactly")
	}

	// Color mode produces independent R/G/B variation.
	gCol, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectFilmGrain, Strength: 0.5, Spread: 1, Seed: 77, Mode: "color"},
	}, 1)
	if err != nil {
		t.Fatalf("film-grain color failed: %v", err)
	}
	assertPremulValid(t, gCol)
	chromaDiffs := 0
	for y := 20; y < 40; y++ {
		for x := range 64 {
			p := gCol.RGBA64At(x, y)
			if p.R != p.G || p.G != p.B {
				chromaDiffs++
			}
		}
	}
	if chromaDiffs < 500 {
		t.Fatalf("color film-grain expected chromatic RGB channel divergence, got %d differing pixels", chromaDiffs)
	}
}

func TestV0437HalftoneRamp(t *testing.T) {
	// 3 horizontal bands: pure black, mid-gray (50%), pure white, plus transparent strip & semi-alpha pixel.
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(src, image.Rect(0, 0, 64, 16), color.RGBA64{R: 0, G: 0, B: 0, A: 65535})
	fillRectRGBA64(src, image.Rect(0, 16, 64, 48), color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535})
	fillRectRGBA64(src, image.Rect(0, 48, 64, 60), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})
	src.SetRGBA64(10, 30, color.RGBA64{R: 16384, G: 16384, B: 16384, A: 32768})

	var modeOutputs [3][]byte
	for idx, mode := range []string{"dots", "lines", "diamonds"} {
		out, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
			{Kind: EffectHalftoneRamp, Mode: mode, Spread: 8, Angle: 45, Color: "#112266", Strength: 1.0},
		}, 1)
		if err != nil {
			t.Fatalf("halftone-ramp %s failed: %v", mode, err)
		}
		assertPremulValid(t, out)
		modeOutputs[idx] = append([]byte(nil), out.Pix...)

		// Black band -> solid ink #112266.
		pBlk := out.RGBA64At(32, 8)
		if !(pBlk.B > 25000 && pBlk.R < 6000) {
			t.Fatalf("halftone %s black band should be solid blue ink, got %+v", mode, pBlk)
		}
		// White band -> pure paper white.
		pWht := out.RGBA64At(32, 54)
		if pWht != (color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535}) {
			t.Fatalf("halftone %s white band should stay pure white, got %+v", mode, pWht)
		}
		// Mid-gray band -> crisp mix of dark ink pixels and bright paper pixels.
		inkCount, paperCount := 0, 0
		for y := 16; y < 48; y++ {
			for x := range 64 {
				p := out.RGBA64At(x, y)
				if p.A != 65535 {
					continue
				}
				if p.R < 15000 {
					inkCount++
				} else if p.R > 55000 {
					paperCount++
				}
			}
		}
		if inkCount < 200 || paperCount < 200 {
			t.Fatalf("halftone %s mid-gray band should contain both crisp ink (%d) and paper (%d) regions", mode, inkCount, paperCount)
		}
		// Alpha preservation check.
		if out.RGBA64At(10, 30).A != 32768 || out.RGBA64At(32, 62).A != 0 {
			t.Fatalf("halftone %s failed to preserve exact alpha", mode)
		}
	}
	if bytes.Equal(modeOutputs[0], modeOutputs[1]) || bytes.Equal(modeOutputs[0], modeOutputs[2]) || bytes.Equal(modeOutputs[1], modeOutputs[2]) {
		t.Fatal("dots, lines, and diamonds halftone modes must produce distinct patterns")
	}

	// Invert flips black and white bands.
	invOut, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectHalftoneRamp, Mode: "dots", Spread: 8, Invert: true, Strength: 1.0},
	}, 1)
	if err != nil {
		t.Fatalf("halftone-ramp invert failed: %v", err)
	}
	if invOut.RGBA64At(32, 8).R != 65535 || invOut.RGBA64At(32, 54).R != 0 {
		t.Fatalf("halftone invert should turn black->white and white->black: blk=%+v wht=%+v",
			invOut.RGBA64At(32, 8), invOut.RGBA64At(32, 54))
	}
}
