package pilot

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestColorSpaceConversionsAndLerp(t *testing.T) {
	if err := ValidateColorSpace(ColorSpaceSRGB); err != nil {
		t.Fatal(err)
	}
	if err := ValidateColorSpace(ColorSpaceLinear); err != nil {
		t.Fatal(err)
	}
	if err := ValidateColorSpace(ColorSpaceOKLab); err != nil {
		t.Fatal(err)
	}
	if err := ValidateColorSpace("cmyk"); err == nil {
		t.Fatal("expected error for unsupported color space")
	}

	// sRGB <-> Linear roundtrip
	for _, v := range []uint16{0, 128, 1024, 16384, 32768, 49152, 65535} {
		got := LinearToSRGB16(SRGBToLinear16(v))
		if math.Abs(float64(got)-float64(v)) > 1 {
			t.Fatalf("sRGB<->Linear roundtrip failed for %d: got %d", v, got)
		}
	}

	// Linear RGB <-> OKLab roundtrip
	cases := [][3]float64{
		{0, 0, 0},
		{1, 1, 1},
		{1, 0, 0},
		{0, 1, 0},
		{0, 0, 1},
		{0.2, 0.5, 0.8},
	}
	for _, c := range cases {
		L, a, b := LinearRGBToOKLab(c[0], c[1], c[2])
		r, g, b2 := OKLabToLinearRGB(L, a, b)
		if math.Abs(r-c[0]) > 1e-5 || math.Abs(g-c[1]) > 1e-5 || math.Abs(b2-c[2]) > 1e-5 {
			t.Fatalf("OKLab roundtrip failed for %v: got (%g,%g,%g)", c, r, g, b2)
		}
	}

	// LerpColorSpace endpoints & midpoints differ across sRGB vs Linear
	rS, gS, bS := LerpColorSpace(0, 0, 0, 65535, 65535, 65535, 0.5, ColorSpaceSRGB)
	rL, gL, bL := LerpColorSpace(0, 0, 0, 65535, 65535, 65535, 0.5, ColorSpaceLinear)
	if rS != gS || gS != bS || rL != gL || gL != bL {
		t.Fatalf("gray lerp should stay neutral: srgb=(%d,%d,%d) lin=(%d,%d,%d)", rS, gS, bS, rL, gL, bL)
	}
	if rL <= rS {
		t.Fatalf("expected linear 50%% gray (%d) > sRGB 50%% gray (%d)", rL, rS)
	}
	rO, _, _ := LerpColorSpace(0, 0, 0, 65535, 65535, 65535, 0.5, ColorSpaceOKLab)
	// OKLab L=0.5 -> linear Y=0.5^3=0.125 -> sRGB ~0.38857 -> ~25465.
	if math.Abs(float64(rO)-25465) > 5 {
		t.Fatalf("expected oklab 50%% gray ~25465, got %d", rO)
	}
}

func TestBlendPixelInSpace(t *testing.T) {
	// Normal 50% white over black should be brighter in linear & oklab than sRGB.
	blendMid := func(cs string) uint16 {
		dst := image.NewRGBA64(image.Rect(0, 0, 1, 1))
		dst.SetRGBA64(0, 0, color.RGBA64{R: 0, G: 0, B: 0, A: 65535})
		BlendPixelInSpace(dst, 0, 0, 65535, 65535, 65535, 32768, BlendNormal, cs)
		return dst.RGBA64At(0, 0).R
	}
	s := blendMid(ColorSpaceSRGB)
	l := blendMid(ColorSpaceLinear)
	o := blendMid(ColorSpaceOKLab)
	// linear 50% (Y=0.5 -> ~48192) > sRGB 50% (~32768) > OKLab L=0.5 (Y=0.125 -> ~25465).
	if !(l > s && s > o) {
		t.Fatalf("expected linear (%d) > srgb (%d) > oklab (%d)", l, s, o)
	}
}

func TestColorAdjustValidateAndApply(t *testing.T) {
	adj := &ColorAdjust{
		HueShift:    120,
		Saturation:  0,
		Lightness:   0,
		Contrast:    0,
		Temperature: 0,
	}
	if err := adj.Validate(); err != nil {
		t.Fatalf("validate failed: %v", err)
	}
	if adj.IsZero() {
		t.Fatal("expected non-zero adjust")
	}
	cp := adj.Clone()
	if !adj.Equal(cp) {
		t.Fatal("clone should equal original")
	}
	if err := (&ColorAdjust{HueShift: 200}).Validate(); err == nil {
		t.Fatal("expected error for hue_deg out of range")
	}
	if err := (&ColorAdjust{Saturation: 2}).Validate(); err == nil {
		t.Fatal("expected error for saturation out of range")
	}

	// Rotating pure red +120 deg hue should become pure green.
	img := image.NewRGBA64(image.Rect(0, 0, 2, 2))
	img.SetRGBA64(0, 0, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})
	adj.ApplyRGBA64(img)
	got := img.RGBA64At(0, 0)
	if got.G < 65000 || got.R > 500 || got.B > 500 {
		t.Fatalf("expected red rotated +120 deg -> green, got %+v", got)
	}
	if img.RGBA64At(1, 1).A != 0 {
		t.Fatal("transparent pixel should remain transparent")
	}

	// Full desaturation turns red into gray.
	desat := &ColorAdjust{Saturation: -1}
	img2 := image.NewRGBA64(image.Rect(0, 0, 1, 1))
	img2.SetRGBA64(0, 0, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})
	desat.ApplyRGBA64(img2)
	g2 := img2.RGBA64At(0, 0)
	if g2.R != g2.G || g2.G != g2.B {
		t.Fatalf("expected gray after saturation=-1, got %+v", g2)
	}
}

func TestLayerEffectsValidatePaletteAndApply(t *testing.T) {
	op := uint16(49152)
	eff := LayerEffect{
		Kind:       EffectDropShadow,
		Color:      "$shadow",
		Opacity:    &op,
		OffsetX:    4,
		OffsetY:    4,
		BlurRadius: 2,
		Spread:     1,
	}
	resolved, err := eff.ResolvePalette(map[string]string{"shadow": "#000000"})
	if err != nil {
		t.Fatalf("ResolvePalette failed: %v", err)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("resolved effect validate failed: %v", err)
	}
	cp := resolved.Clone()
	if !resolved.Equal(cp) {
		t.Fatal("clone should equal resolved")
	}

	if err := (LayerEffect{Kind: "bad", Color: "#000000"}).Validate(); err == nil {
		t.Fatal("expected error for invalid effect kind")
	}
	if err := (LayerEffect{Kind: EffectOutline, Color: "#ff0000", Spread: 100}).Validate(); err == nil {
		t.Fatal("expected error for spread > MaxEffectSpread")
	}

	// Draw a solid red square at [20..30, 20..30] and apply drop-shadow + outline.
	src := image.NewRGBA64(image.Rect(0, 0, 60, 60))
	for y := 20; y < 30; y++ {
		for x := 20; x < 30; x++ {
			src.SetRGBA64(x, y, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})
		}
	}
	effects := []LayerEffect{
		{Kind: EffectDropShadow, Color: "#0000ff", OffsetX: 6, OffsetY: 6, BlurRadius: 1, Spread: 1},
		{Kind: EffectOutline, Color: "#00ff00", Spread: 2},
	}
	out, err := ApplyEffectsToBuffer(context.Background(), src, effects, 1)
	if err != nil {
		t.Fatalf("ApplyEffectsToBuffer failed: %v", err)
	}
	// Original red center stays red (composited on top).
	center := out.RGBA64At(25, 25)
	if center.R != 65535 || center.G != 0 || center.B != 0 || center.A != 65535 {
		t.Fatalf("center should remain pure red src, got %+v", center)
	}
	// Green outline pixel at (19, 25) should be green.
	outline := out.RGBA64At(19, 25)
	if outline.G < 60000 || outline.R > 100 {
		t.Fatalf("expected green outline at (19,25), got %+v", outline)
	}
	// Blue drop shadow shifted to (33, 33) should have blue alpha > 0.
	shadow := out.RGBA64At(33, 33)
	if shadow.A == 0 || shadow.B == 0 {
		t.Fatalf("expected blue drop shadow at (33,33), got %+v", shadow)
	}
}
