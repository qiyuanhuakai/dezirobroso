package pilot

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"math"
	"testing"
)

func fillRectRGBA64(img *image.RGBA64, r image.Rectangle, c color.RGBA64) {
	b := img.Bounds().Intersect(r)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.SetRGBA64(x, y, c)
		}
	}
}

func assertPremulValid(t *testing.T, img *image.RGBA64) {
	t.Helper()
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := img.RGBA64At(x, y)
			if p.R > p.A || p.G > p.A || p.B > p.A {
				t.Fatalf("premultiplied invariant violated at (%d,%d): %+v", x, y, p)
			}
		}
	}
}

func TestV0425LineartTint(t *testing.T) {
	spec := &LineartTintSpec{
		Radius:          4,
		Darken:          0.45,
		SaturationBoost: 0.2,
		HueShift:        0,
		Strength:        1.0,
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("LineartTintSpec.Validate failed: %v", err)
	}
	if spec.IsZero() {
		t.Fatal("expected non-zero LineartTintSpec")
	}
	if !spec.Equal(spec.Clone()) {
		t.Fatal("LineartTintSpec clone should equal original")
	}
	if err := (&LineartTintSpec{Radius: 100}).Validate(); err == nil {
		t.Fatal("expected error for radius > MaxLineartTintRadius")
	}
	if err := (&LineartTintSpec{Strength: 1.5}).Validate(); err == nil {
		t.Fatal("expected error for strength > 1")
	}

	// Build underneath with warm red/peach left [0..30) and sky blue right [30..60),
	// plus transparent bottom [40..60).
	under := image.NewRGBA64(image.Rect(0, 0, 60, 60))
	fillRectRGBA64(under, image.Rect(0, 0, 30, 30), color.RGBA64{R: 65535, G: 32768, B: 20000, A: 65535})
	fillRectRGBA64(under, image.Rect(30, 0, 60, 30), color.RGBA64{R: 12000, G: 30000, B: 65535, A: 65535})

	// Black lineart pixels in three regions + a semi-transparent AA pixel.
	makeLineart := func() *image.RGBA64 {
		la := image.NewRGBA64(image.Rect(0, 0, 60, 60))
		la.SetRGBA64(15, 15, color.RGBA64{R: 0, G: 0, B: 0, A: 65535}) // over red/peach
		la.SetRGBA64(45, 15, color.RGBA64{R: 0, G: 0, B: 0, A: 65535}) // over blue
		la.SetRGBA64(15, 55, color.RGBA64{R: 0, G: 0, B: 0, A: 65535}) // over empty bottom
		la.SetRGBA64(16, 15, color.RGBA64{R: 0, G: 0, B: 0, A: 32768}) // half-alpha AA pixel over red/peach
		return la
	}

	la1 := makeLineart()
	if err := ApplyLineartTint(context.Background(), la1, under, spec, 1); err != nil {
		t.Fatalf("ApplyLineartTint failed: %v", err)
	}
	assertPremulValid(t, la1)

	// Determinism check
	la2 := makeLineart()
	if err := ApplyLineartTint(context.Background(), la2, under, spec, 1); err != nil {
		t.Fatalf("ApplyLineartTint (2nd) failed: %v", err)
	}
	if !bytes.Equal(la1.Pix, la2.Pix) {
		t.Fatal("ApplyLineartTint must be deterministic")
	}

	pRed := la1.RGBA64At(15, 15)
	if pRed.A != 65535 || !(pRed.R > pRed.G && pRed.G > pRed.B && pRed.R > 15000 && pRed.R < 50000) {
		t.Fatalf("lineart over warm peach should tint to dark warm brown/red, got %+v", pRed)
	}
	pBlue := la1.RGBA64At(45, 15)
	if pBlue.A != 65535 || !(pBlue.B > pBlue.G && pBlue.G > pBlue.R && pBlue.B > 15000 && pBlue.B < 50000) {
		t.Fatalf("lineart over sky blue should tint to dark navy blue, got %+v", pBlue)
	}
	pEmpty := la1.RGBA64At(15, 55)
	if pEmpty != (color.RGBA64{R: 0, G: 0, B: 0, A: 65535}) {
		t.Fatalf("lineart far from underneath should stay pure black, got %+v", pEmpty)
	}
	pAA := la1.RGBA64At(16, 15)
	if pAA.A != 32768 || pAA.R == 0 {
		t.Fatalf("semi-transparent lineart pixel must preserve exact alpha 32768 and tint RGB, got %+v", pAA)
	}
	if la1.RGBA64At(0, 0).A != 0 {
		t.Fatal("transparent lineart pixel must stay transparent")
	}
}

func TestV0425EffectsValidationAndPalette(t *testing.T) {
	cx, cy := 32.0, 24.0
	op := uint16(48000)
	valid := []LayerEffect{
		{Kind: EffectInnerShadow, Color: "$ink", OffsetX: 2, OffsetY: 2, BlurRadius: 3, Spread: 1, Opacity: &op},
		{Kind: EffectInnerGlow, Color: "#ffeeaa", BlurRadius: 4},
		{Kind: EffectBloom, Threshold: 0.7, BlurRadius: 8, Strength: 0.65},
		{Kind: EffectLightWrap, BlurRadius: 6, Strength: 0.5},
		{Kind: EffectMotionBlur, BlurRadius: 5, Angle: 30},
		{Kind: EffectRadialBlur, BlurRadius: 6, Mode: "zoom", CenterX: &cx, CenterY: &cy},
		{Kind: EffectRadialBlur, BlurRadius: 6, Mode: "spin"},
		{Kind: EffectChromaticAberration, OffsetX: 3, Mode: "radial", CenterX: &cx, CenterY: &cy},
		{Kind: EffectChromaticAberration, OffsetX: 3, Angle: 45, Mode: "linear"},
		{Kind: EffectWetEdge, BlurRadius: 3, Strength: 0.6},
	}
	palette := map[string]string{"ink": "#1a1428"}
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
		{Kind: EffectInnerShadow}, // missing required color
		{Kind: EffectInnerGlow},   // missing required color
		{Kind: EffectBloom, Threshold: 1.5},
		{Kind: EffectMotionBlur, Angle: 400},
		{Kind: EffectRadialBlur, Mode: "linear"},
		{Kind: EffectChromaticAberration, Mode: "spin"},
		{Kind: EffectWetEdge, Mode: "zoom"},
		{Kind: EffectWetEdge, Strength: -0.1},
	}
	for i, eff := range invalid {
		if err := eff.Validate(); err == nil {
			t.Fatalf("invalid effect %d (%+v) unexpectedly passed Validate", i, eff)
		}
	}
}

func TestV0425InnerShadowAndInnerGlow(t *testing.T) {
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(src, image.Rect(16, 16, 48, 48), color.RGBA64{R: 60000, G: 60000, B: 60000, A: 65535})

	// Inner shadow shifted (+4, +4) -> casts dark shadow on top-left inner edge only.
	outShadow, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectInnerShadow, Color: "#000000", OffsetX: 4, OffsetY: 4, BlurRadius: 2},
	}, 1)
	if err != nil {
		t.Fatalf("inner-shadow failed: %v", err)
	}
	assertPremulValid(t, outShadow)
	// Outside must remain completely transparent.
	if outShadow.RGBA64At(14, 24).A != 0 || outShadow.RGBA64At(50, 30).A != 0 {
		t.Fatal("inner-shadow leaked outside src alpha")
	}
	// Top-left inner pixel (17, 17) must be darker than deep center (32, 32).
	tl := outShadow.RGBA64At(17, 17)
	center := outShadow.RGBA64At(32, 32)
	if !(tl.R < 20000 && center.R == 60000) {
		t.Fatalf("inner-shadow expected dark top-left (%+v) and untouched center (%+v)", tl, center)
	}

	// Inner glow -> illuminates inner perimeter on all sides while zero outside.
	srcDark := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(srcDark, image.Rect(16, 16, 48, 48), color.RGBA64{R: 10000, G: 10000, B: 10000, A: 65535})
	outGlow, err := ApplyEffectsToBuffer(context.Background(), srcDark, []LayerEffect{
		{Kind: EffectInnerGlow, Color: "#00ff88", BlurRadius: 3, Spread: 1},
	}, 1)
	if err != nil {
		t.Fatalf("inner-glow failed: %v", err)
	}
	assertPremulValid(t, outGlow)
	if outGlow.RGBA64At(15, 32).A != 0 || outGlow.RGBA64At(48, 32).A != 0 {
		t.Fatal("inner-glow leaked outside src alpha")
	}
	edgeG := outGlow.RGBA64At(16, 32)
	centerG := outGlow.RGBA64At(32, 32)
	if !(edgeG.G > 40000 && centerG.G == 10000) {
		t.Fatalf("inner-glow expected bright green inner edge (%+v) and untouched center (%+v)", edgeG, centerG)
	}
}

func TestV0425WetEdge(t *testing.T) {
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	// Soft watercolor blue-teal wash inside [16..48, 16..48].
	wash := color.RGBA64{R: 22000, G: 42000, B: 52000, A: 65535}
	fillRectRGBA64(src, image.Rect(16, 16, 48, 48), wash)

	out, err := ApplyEffectsToBuffer(context.Background(), src, []LayerEffect{
		{Kind: EffectWetEdge, BlurRadius: 3, Strength: 0.8},
	}, 1)
	if err != nil {
		t.Fatalf("wet-edge failed: %v", err)
	}
	assertPremulValid(t, out)

	// Zero dark fringes outside alpha.
	for y := range 64 {
		for x := range 64 {
			inRect := x >= 16 && x < 48 && y >= 16 && y < 48
			p := out.RGBA64At(x, y)
			if !inRect && (p.A != 0 || p.R != 0 || p.G != 0 || p.B != 0) {
				t.Fatalf("wet-edge leaked outside alpha at (%d,%d): %+v", x, y, p)
			}
			if inRect && p.A != 65535 {
				t.Fatalf("wet-edge modified interior alpha at (%d,%d): %d", x, y, p.A)
			}
		}
	}

	edge := out.RGBA64At(16, 32)
	center := out.RGBA64At(32, 32)
	_, sEdge, lEdge := rgbToHSL(float64(edge.R)/65535, float64(edge.G)/65535, float64(edge.B)/65535)
	_, sCenter, lCenter := rgbToHSL(float64(center.R)/65535, float64(center.G)/65535, float64(center.B)/65535)
	if !(lEdge < lCenter-0.05 && sEdge > sCenter+0.02) {
		t.Fatalf("wet-edge should deepen & saturate inner perimeter: edge=(L=%.3f,S=%.3f) center=(L=%.3f,S=%.3f)", lEdge, sEdge, lCenter, sCenter)
	}
	if center != wash {
		t.Fatalf("wet-edge center should remain untouched: got %+v want %+v", center, wash)
	}
}

func TestV0425Bloom(t *testing.T) {
	// Bright square above threshold produces halo outside bounds.
	brightSrc := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(brightSrc, image.Rect(24, 24, 40, 40), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})
	outBright, err := ApplyEffectsToBuffer(context.Background(), brightSrc, []LayerEffect{
		{Kind: EffectBloom, Threshold: 0.72, BlurRadius: 6, Strength: 0.8},
	}, 1)
	if err != nil {
		t.Fatalf("bloom failed: %v", err)
	}
	assertPremulValid(t, outBright)
	halo := outBright.RGBA64At(21, 32)
	if halo.A == 0 || halo.R == 0 {
		t.Fatalf("expected luminous bloom halo outside bright square at (21,32), got %+v", halo)
	}

	// Dark square well below threshold produces zero halo.
	darkSrc := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(darkSrc, image.Rect(24, 24, 40, 40), color.RGBA64{R: 12000, G: 12000, B: 12000, A: 65535})
	outDark, err := ApplyEffectsToBuffer(context.Background(), darkSrc, []LayerEffect{
		{Kind: EffectBloom, Threshold: 0.72, BlurRadius: 6, Strength: 0.8},
	}, 1)
	if err != nil {
		t.Fatalf("bloom (dark) failed: %v", err)
	}
	if outDark.RGBA64At(21, 32).A != 0 {
		t.Fatalf("expected zero bloom halo on dark pixels below threshold, got %+v", outDark.RGBA64At(21, 32))
	}
}

func TestV0425LightWrap(t *testing.T) {
	fg := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(fg, image.Rect(16, 16, 48, 48), color.RGBA64{R: 6000, G: 6000, B: 10000, A: 65535})

	under := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(under, under.Bounds(), color.RGBA64{R: 65535, G: 55000, B: 20000, A: 65535})

	out, err := ApplyEffectsToBufferWithUnderneath(context.Background(), fg, under, []LayerEffect{
		{Kind: EffectLightWrap, BlurRadius: 4, Strength: 0.8},
	}, 1)
	if err != nil {
		t.Fatalf("light-wrap failed: %v", err)
	}
	assertPremulValid(t, out)
	// Outside fg stays transparent.
	if out.RGBA64At(14, 32).A != 0 {
		t.Fatal("light-wrap must not draw outside foreground alpha")
	}
	rim := out.RGBA64At(16, 32)
	center := out.RGBA64At(32, 32)
	if !(rim.R > 30000 && rim.G > 25000 && center.R == 6000) {
		t.Fatalf("light-wrap should wrap warm light onto inner rim (%+v) while leaving center dark (%+v)", rim, center)
	}

	// With underneath == nil, light-wrap is a clean no-op.
	noop, err := ApplyEffectsToBuffer(context.Background(), fg, []LayerEffect{
		{Kind: EffectLightWrap, BlurRadius: 4, Strength: 0.8},
	}, 1)
	if err != nil {
		t.Fatalf("light-wrap nil underneath failed: %v", err)
	}
	if !bytes.Equal(noop.Pix, fg.Pix) {
		t.Fatal("light-wrap with nil underneath should be a no-op")
	}
}

func TestV0425MotionRadialAndChromaticScaleInvariant(t *testing.T) {
	// 1. Motion blur: horizontal (Angle=0) smears X, keeps Y sharp.
	dot := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(dot, image.Rect(30, 30, 34, 34), color.RGBA64{R: 65535, G: 30000, B: 10000, A: 65535})
	mb, err := ApplyEffectsToBuffer(context.Background(), dot, []LayerEffect{
		{Kind: EffectMotionBlur, BlurRadius: 6, Angle: 0},
	}, 1)
	if err != nil {
		t.Fatalf("motion-blur failed: %v", err)
	}
	assertPremulValid(t, mb)
	if mb.RGBA64At(26, 32).A == 0 || mb.RGBA64At(37, 32).A == 0 {
		t.Fatal("horizontal motion-blur should smear horizontally")
	}
	if mb.RGBA64At(32, 26).A != 0 || mb.RGBA64At(32, 37).A != 0 {
		t.Fatal("horizontal motion-blur should not smear vertically")
	}

	// 2. Radial blur: zoom and spin both blur off-center feature while keeping center sharp.
	scene := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(scene, image.Rect(46, 30, 50, 34), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})
	zoomOut, err := ApplyEffectsToBuffer(context.Background(), scene, []LayerEffect{
		{Kind: EffectRadialBlur, BlurRadius: 8, Mode: "zoom"},
	}, 1)
	if err != nil {
		t.Fatalf("radial-blur zoom failed: %v", err)
	}
	assertPremulValid(t, zoomOut)
	if zoomOut.RGBA64At(44, 32).A == 0 || zoomOut.RGBA64At(51, 32).A == 0 {
		t.Fatal("radial zoom blur should smear off-center dot radially along X")
	}

	spinOut, err := ApplyEffectsToBuffer(context.Background(), scene, []LayerEffect{
		{Kind: EffectRadialBlur, BlurRadius: 10, Mode: "spin"},
	}, 1)
	if err != nil {
		t.Fatalf("radial-blur spin failed: %v", err)
	}
	assertPremulValid(t, spinOut)
	if spinOut.RGBA64At(48, 29).A == 0 || spinOut.RGBA64At(48, 34).A == 0 {
		t.Fatal("radial spin blur should smear off-center dot tangentially along Y")
	}

	// 3. Chromatic aberration: linear splits R and B on opposite vertical edges.
	whiteSq := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(whiteSq, image.Rect(20, 20, 44, 44), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})
	caLin, err := ApplyEffectsToBuffer(context.Background(), whiteSq, []LayerEffect{
		{Kind: EffectChromaticAberration, OffsetX: 3, Angle: 0, Mode: "linear"},
	}, 1)
	if err != nil {
		t.Fatalf("chromatic-aberration linear failed: %v", err)
	}
	assertPremulValid(t, caLin)
	leftFringe := caLin.RGBA64At(18, 32)
	rightFringe := caLin.RGBA64At(45, 32)
	mid := caLin.RGBA64At(32, 32)
	if !(leftFringe.R > 60000 && leftFringe.G == 0 && leftFringe.B == 0) {
		t.Fatalf("expected pure red left fringe, got %+v", leftFringe)
	}
	if !(rightFringe.B > 60000 && rightFringe.G == 0 && rightFringe.R == 0) {
		t.Fatalf("expected pure blue right fringe, got %+v", rightFringe)
	}
	if mid.R != 65535 || mid.G != 65535 || mid.B != 65535 {
		t.Fatalf("expected pure white center, got %+v", mid)
	}

	// Scale invariance check (scale=1 vs scale=2 for linear chromatic aberration).
	whiteSq2x := image.NewRGBA64(image.Rect(0, 0, 128, 128))
	fillRectRGBA64(whiteSq2x, image.Rect(40, 40, 88, 88), color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535})
	caLin2x, err := ApplyEffectsToBuffer(context.Background(), whiteSq2x, []LayerEffect{
		{Kind: EffectChromaticAberration, OffsetX: 3, Angle: 0, Mode: "linear"},
	}, 2)
	if err != nil {
		t.Fatalf("chromatic-aberration 2x failed: %v", err)
	}
	left2x := caLin2x.RGBA64At(36, 64)
	if math.Abs(float64(left2x.R)-float64(leftFringe.R)) > 100 || left2x.G != 0 || left2x.B != 0 {
		t.Fatalf("expected scale-invariant red fringe at 2x (36,64), got %+v vs 1x %+v", left2x, leftFringe)
	}

	// Radial chromatic aberration: center stays pure white, outer edge splits R/B.
	caRad, err := ApplyEffectsToBuffer(context.Background(), whiteSq, []LayerEffect{
		{Kind: EffectChromaticAberration, OffsetX: 4, Mode: "radial"},
	}, 1)
	if err != nil {
		t.Fatalf("chromatic-aberration radial failed: %v", err)
	}
	assertPremulValid(t, caRad)
	if caRad.RGBA64At(32, 32) != (color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535}) {
		t.Fatalf("radial chromatic aberration center should remain pure white, got %+v", caRad.RGBA64At(32, 32))
	}
	if caRad.RGBA64At(44, 32).B <= caRad.RGBA64At(44, 32).R {
		t.Fatalf("radial chromatic aberration right edge should split B > R, got %+v", caRad.RGBA64At(44, 32))
	}
}

func TestV0425CombinedEffectsDeterminism(t *testing.T) {
	src := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(src, image.Rect(16, 16, 48, 48), color.RGBA64{R: 58000, G: 58000, B: 62000, A: 65535})
	under := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	fillRectRGBA64(under, under.Bounds(), color.RGBA64{R: 65535, G: 50000, B: 30000, A: 65535})

	effects := []LayerEffect{
		{Kind: EffectInnerShadow, Color: "#101030", OffsetX: 2, OffsetY: 2, BlurRadius: 2},
		{Kind: EffectWetEdge, BlurRadius: 2, Strength: 0.5},
		{Kind: EffectLightWrap, BlurRadius: 3, Strength: 0.4},
		{Kind: EffectDropShadow, Color: "#000000", OffsetX: 3, OffsetY: 3, BlurRadius: 2},
		{Kind: EffectBloom, Threshold: 0.7, BlurRadius: 4, Strength: 0.5},
	}

	out1, err := ApplyEffectsToBufferWithUnderneath(context.Background(), src, under, effects, 1)
	if err != nil {
		t.Fatalf("combined effects (1) failed: %v", err)
	}
	out2, err := ApplyEffectsToBufferWithUnderneath(context.Background(), src, under, effects, 1)
	if err != nil {
		t.Fatalf("combined effects (2) failed: %v", err)
	}
	assertPremulValid(t, out1)
	if !bytes.Equal(out1.Pix, out2.Pix) {
		t.Fatal("combined effects output must be bit-identical across runs")
	}
}
