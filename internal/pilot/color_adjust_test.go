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

func TestV0425NonSeparableBlendModes(t *testing.T) {
	modes := []string{BlendHue, BlendSaturation, BlendColor, BlendLuminosity}
	for _, m := range modes {
		if err := ValidateBlendMode(m); err != nil {
			t.Fatalf("ValidateBlendMode(%q) failed: %v", m, err)
		}
		if svgMixBlendMode(m) != m {
			t.Fatalf("svgMixBlendMode(%q) = %q, want %q", m, svgMixBlendMode(m), m)
		}
		if oraCompositeOp(m) != "svg:"+m {
			t.Fatalf("oraCompositeOp(%q) = %q, want %q", m, oraCompositeOp(m), "svg:"+m)
		}
	}
	if psdBlendKey(BlendHue) != "hue " || psdBlendKey(BlendSaturation) != "sat " ||
		psdBlendKey(BlendColor) != "colr" || psdBlendKey(BlendLuminosity) != "lum " {
		t.Fatalf("unexpected psdBlendKey mapping")
	}

	blendOnce := func(bg, fg color.RGBA64, mode, cs string) color.RGBA64 {
		dst := image.NewRGBA64(image.Rect(0, 0, 1, 1))
		dst.SetRGBA64(0, 0, bg)
		if cs == "" {
			blendPixelMode(dst, 0, 0, fg.R, fg.G, fg.B, fg.A, mode)
		} else {
			BlendPixelInSpace(dst, 0, 0, fg.R, fg.G, fg.B, fg.A, mode, cs)
		}
		return dst.RGBA64At(0, 0)
	}

	// 1. BlendColor: backdrop mid-gray (0.5, 0.5, 0.5), source pure red (1, 0, 0)
	// Result should have red's hue/sat and backdrop's W3C lum (~0.5).
	gray := color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535}
	red := color.RGBA64{R: 65535, G: 0, B: 0, A: 65535}
	colRes := blendOnce(gray, red, BlendColor, "")
	lum := w3cLum(float64(colRes.R)/65535, float64(colRes.G)/65535, float64(colRes.B)/65535)
	if math.Abs(lum-0.5) > 0.01 {
		t.Fatalf("BlendColor lum = %.4f, want ~0.5 (pixel=%+v)", lum, colRes)
	}
	if !(colRes.R > colRes.G && colRes.G == colRes.B) {
		t.Fatalf("BlendColor(gray, red) should keep red hue, got %+v", colRes)
	}

	// 2. BlendLuminosity: backdrop saturated red, source bright gray (0.8)
	// Result should keep red hue and match source lum (~0.8).
	brightGray := color.RGBA64{R: 52428, G: 52428, B: 52428, A: 65535}
	lumRes := blendOnce(red, brightGray, BlendLuminosity, "")
	gotLum := w3cLum(float64(lumRes.R)/65535, float64(lumRes.G)/65535, float64(lumRes.B)/65535)
	if math.Abs(gotLum-0.8) > 0.01 || lumRes.R <= lumRes.G {
		t.Fatalf("BlendLuminosity(red, 0.8 gray) lum=%.4f pixel=%+v", gotLum, lumRes)
	}

	// 3. BlendHue: backdrop saturated green, source pure blue -> blue hue with green's lum & sat.
	green := color.RGBA64{R: 0, G: 50000, B: 0, A: 65535}
	blue := color.RGBA64{R: 0, G: 0, B: 65535, A: 65535}
	hueRes := blendOnce(green, blue, BlendHue, "")
	greenLum := w3cLum(0, 50000.0/65535.0, 0)
	hueLum := w3cLum(float64(hueRes.R)/65535, float64(hueRes.G)/65535, float64(hueRes.B)/65535)
	if math.Abs(hueLum-greenLum) > 0.01 || hueRes.B <= hueRes.G {
		t.Fatalf("BlendHue(green, blue) expected blue hue with green lum %.4f, got lum=%.4f pixel=%+v", greenLum, hueLum, hueRes)
	}

	// 4. BlendSaturation: backdrop red, source gray (sat=0) -> gray with red's lum (~0.3).
	satRes := blendOnce(red, gray, BlendSaturation, "")
	if satRes.R != satRes.G || satRes.G != satRes.B {
		t.Fatalf("BlendSaturation(red, gray) should be neutral gray, got %+v", satRes)
	}
	satLum := float64(satRes.R) / 65535.0
	if math.Abs(satLum-0.3) > 0.01 {
		t.Fatalf("BlendSaturation(red, gray) lum=%.4f, want ~0.3", satLum)
	}

	// 5. BlendPixelInSpace across non-sRGB spaces (linear, oklab, pigment) with partial alpha.
	semiBlue := color.RGBA64{R: 0, G: 0, B: 65535, A: 32768}
	for _, cs := range []string{ColorSpaceSRGB, ColorSpaceLinear, ColorSpaceOKLab, ColorSpacePigment} {
		for _, m := range modes {
			out := blendOnce(color.RGBA64{R: 40000, G: 20000, B: 10000, A: 50000}, semiBlue, m, cs)
			if out.R > out.A || out.G > out.A || out.B > out.A || out.A == 0 {
				t.Fatalf("premultiplied invariant violated for mode=%q cs=%q: %+v", m, cs, out)
			}
		}
	}
}

func TestV0425ColorSpacePigmentKubelkaMunk(t *testing.T) {
	if err := ValidateColorSpace(ColorSpacePigment); err != nil {
		t.Fatalf("ValidateColorSpace(pigment) failed: %v", err)
	}

	// 1. Blue + Yellow -> vivid green (NOT muddy gray!)
	r, g, b := LerpColorSpace(0, 0, 65535, 65535, 65535, 0, 0.5, ColorSpacePigment)
	if !(g > r+10000 && g > b+5000) {
		t.Fatalf("pigment Blue+Yellow midpoint should be vivid green (G >> R, B), got (%d, %d, %d)", r, g, b)
	}
	h, s, _ := rgbToHSL(float64(r)/65535, float64(g)/65535, float64(b)/65535)
	if h*360 < 95 || h*360 > 175 || s < 0.2 {
		t.Fatalf("pigment Blue+Yellow expected green hue [95..175] and sat >= 0.2, got hue=%.1f sat=%.3f", h*360, s)
	}

	// 2. Red + Yellow -> rich orange
	or, og, ob := LerpColorSpace(65535, 0, 0, 65535, 65535, 0, 0.5, ColorSpacePigment)
	if !(or > 60000 && og > 20000 && og < 45000 && ob < 15000) {
		t.Fatalf("pigment Red+Yellow midpoint should be rich orange, got (%d, %d, %d)", or, og, ob)
	}

	// 3. Blue + White -> clean bright sky blue tint
	tr, tg, tb := LerpColorSpace(0, 0, 65535, 65535, 65535, 65535, 0.5, ColorSpacePigment)
	if !(tb >= 64000 && tg > 25000 && tr > 15000) {
		t.Fatalf("pigment Blue+White should tint cleanly to sky blue, got (%d, %d, %d)", tr, tg, tb)
	}

	// 4. Black + White -> exact neutral gray
	gr, gg, gb := LerpColorSpace(0, 0, 0, 65535, 65535, 65535, 0.5, ColorSpacePigment)
	if math.Abs(float64(gr)-float64(gg)) > 2 || math.Abs(float64(gg)-float64(gb)) > 2 {
		t.Fatalf("pigment Black+White should stay neutral gray, got (%d, %d, %d)", gr, gg, gb)
	}

	// 5. Endpoints & self-mixing roundtrip
	sr, sg, sb := LerpColorSpace(19660, 39321, 52428, 19660, 39321, 52428, 0.5, ColorSpacePigment)
	if math.Abs(float64(sr)-19660) > 2 || math.Abs(float64(sg)-39321) > 2 || math.Abs(float64(sb)-52428) > 2 {
		t.Fatalf("pigment self-mix drift: got (%d, %d, %d)", sr, sg, sb)
	}

	// 6. BlendPixelInSpace with ColorSpacePigment: 50% yellow over opaque blue -> vivid green
	dst := image.NewRGBA64(image.Rect(0, 0, 1, 1))
	dst.SetRGBA64(0, 0, color.RGBA64{R: 0, G: 0, B: 65535, A: 65535})
	BlendPixelInSpace(dst, 0, 0, 65535, 65535, 0, 32768, BlendNormal, ColorSpacePigment)
	got := dst.RGBA64At(0, 0)
	if !(got.G > got.R+10000 && got.G > got.B+5000 && got.A == 65535) {
		t.Fatalf("BlendPixelInSpace pigment 50%% yellow over blue should be vivid green, got %+v", got)
	}
}

func TestV0425ColorAdjustLevelsCurvesGradientMap(t *testing.T) {
	// 1. Levels: InBlack/InWhite + Gamma + OutBlack/OutWhite
	lvl := &ColorAdjust{
		Levels: &ToneLevels{InBlack: 0.2, InWhite: 0.8, Gamma: 2.0, OutBlack: 0.1, OutWhite: 0.9},
	}
	if err := lvl.Validate(); err != nil {
		t.Fatalf("levels validate failed: %v", err)
	}
	if lvl.IsZero() {
		t.Fatal("expected non-zero levels adjust")
	}
	img := image.NewRGBA64(image.Rect(0, 0, 3, 1))
	img.SetRGBA64(0, 0, color.RGBA64{R: 13107, G: 13107, B: 13107, A: 65535}) // 0.2 -> mapped to OutBlack 0.1
	img.SetRGBA64(1, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535}) // 0.5 -> t=0.5 -> 0.5^0.5=0.7071 -> 0.1+0.8*0.7071=0.6657
	img.SetRGBA64(2, 0, color.RGBA64{R: 52428, G: 52428, B: 52428, A: 65535}) // 0.8 -> mapped to OutWhite 0.9
	lvl.ApplyRGBA64(img)
	p0 := float64(img.RGBA64At(0, 0).R) / 65535.0
	p1 := float64(img.RGBA64At(1, 0).R) / 65535.0
	p2 := float64(img.RGBA64At(2, 0).R) / 65535.0
	if math.Abs(p0-0.1) > 0.005 || math.Abs(p1-0.6657) > 0.005 || math.Abs(p2-0.9) > 0.005 {
		t.Fatalf("levels output = (%.4f, %.4f, %.4f), want (0.1, 0.6657, 0.9)", p0, p1, p2)
	}

	// Invalid levels
	if err := (&ColorAdjust{Levels: &ToneLevels{InBlack: 0.8, InWhite: 0.2}}).Validate(); err == nil {
		t.Fatal("expected error for in_black >= in_white")
	}
	if err := (&ColorAdjust{Levels: &ToneLevels{Gamma: 0.05}}).Validate(); err == nil {
		t.Fatal("expected error for gamma < 0.1")
	}

	// 2. Curves: monotone Fritsch-Carlson zero-overshoot test
	stepCurve := []CurvePoint{
		{X: 0.0, Y: 0.0},
		{X: 0.25, Y: 0.0},
		{X: 0.75, Y: 1.0},
		{X: 1.0, Y: 1.0},
	}
	lut := buildFritschCarlsonLUT(stepCurve)
	for i := 1; i < len(lut); i++ {
		if lut[i] < lut[i-1]-1e-12 {
			t.Fatalf("Fritsch-Carlson LUT not monotone at %d: %g < %g", i, lut[i], lut[i-1])
		}
		if lut[i] < 0 || lut[i] > 1 {
			t.Fatalf("Fritsch-Carlson LUT out of [0,1] at %d: %g", i, lut[i])
		}
	}
	// Per-channel red lift curve
	curveAdj := &ColorAdjust{
		Curves: &ToneCurves{
			Red: []CurvePoint{{X: 0, Y: 0.5}, {X: 1, Y: 1.0}},
		},
	}
	if err := curveAdj.Validate(); err != nil {
		t.Fatalf("curves validate failed: %v", err)
	}
	imgC := image.NewRGBA64(image.Rect(0, 0, 1, 1))
	imgC.SetRGBA64(0, 0, color.RGBA64{R: 0, G: 32768, B: 0, A: 65535})
	curveAdj.ApplyRGBA64(imgC)
	gotC := imgC.RGBA64At(0, 0)
	if math.Abs(float64(gotC.R)-32768) > 10 || gotC.G != 32768 || gotC.B != 0 {
		t.Fatalf("red curve lift failed: got %+v", gotC)
	}
	if err := (&ColorAdjust{Curves: &ToneCurves{Master: []CurvePoint{{X: 0.5, Y: 0.5}, {X: 0.5, Y: 0.8}}}}).Validate(); err == nil {
		t.Fatal("expected error for non-ascending curve X")
	}

	// 3. GradientMap + ResolvePalette + Clone + Equal
	gm := &ColorAdjust{
		GradientMap: []GradientStop{
			{Offset: 0.0, Color: "$shadow"},
			{Offset: 1.0, Color: "$highlight"},
		},
		GradientMapSpace: ColorSpaceOKLab,
	}
	if err := gm.Validate(); err == nil {
		t.Fatal("expected error for unresolved palette token before ResolvePalette")
	}
	resolved, err := gm.ResolvePalette(map[string]string{
		"shadow":    "#0000ff",
		"highlight": "#ffff00",
	})
	if err != nil {
		t.Fatalf("ResolvePalette failed: %v", err)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("resolved GradientMap validate failed: %v", err)
	}
	if !resolved.Equal(resolved.Clone()) {
		t.Fatal("GradientMap clone should equal original")
	}
	imgG := image.NewRGBA64(image.Rect(0, 0, 3, 1))
	imgG.SetRGBA64(0, 0, color.RGBA64{R: 0, G: 0, B: 0, A: 65535})         // lum=0 -> #0000ff
	imgG.SetRGBA64(1, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535}) // lum=0.5 -> midpoint
	imgG.SetRGBA64(2, 0, color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535}) // lum=1 -> #ffff00
	resolved.ApplyRGBA64(imgG)
	gDark := imgG.RGBA64At(0, 0)
	gLight := imgG.RGBA64At(2, 0)
	if gDark.B < 65000 || gDark.R > 100 || gDark.G > 100 {
		t.Fatalf("GradientMap dark pixel = %+v, want #0000ff", gDark)
	}
	if gLight.R < 65000 || gLight.G < 65000 || gLight.B > 100 {
		t.Fatalf("GradientMap light pixel = %+v, want #ffff00", gLight)
	}

	// Stage order verification: Levels crushes 0.5 to 1.0 (InWhite=0.5) BEFORE GradientMap maps it to highlight (#ffff00).
	combo := &ColorAdjust{
		Levels: &ToneLevels{InBlack: 0.0, InWhite: 0.5},
		GradientMap: []GradientStop{
			{Offset: 0.0, Color: "#000000"},
			{Offset: 1.0, Color: "#00ff00"},
		},
	}
	imgOrder := image.NewRGBA64(image.Rect(0, 0, 1, 1))
	imgOrder.SetRGBA64(0, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535})
	combo.ApplyRGBA64(imgOrder)
	gotOrder := imgOrder.RGBA64At(0, 0)
	if gotOrder.G < 65000 || gotOrder.R > 100 || gotOrder.B > 100 {
		t.Fatalf("expected Levels->GradientMap order to map 0.5 gray to full #00ff00, got %+v", gotOrder)
	}
}

