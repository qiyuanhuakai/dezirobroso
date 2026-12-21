package castshadow

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func TestDefaultAnimeCastRulesDiscoveryAndDeterminism(t *testing.T) {
	roles := map[string]string{
		"torso_part":  "torso",
		"neck_part":   "neck",
		"face_part":   "face",
		"bangs_part":  "hair_front",
		"side_l_part": "hair_side_L",
		"side_r_part": "hair_side_R",
		"eye_l_part":  "eye_L",
		"hair_back":   "hair_back",
	}

	rules := DefaultAnimeCastRules(roles)
	if len(rules) != 5 {
		t.Fatalf("expected 5 anime cast-shadow rules, got %d: %+v", len(rules), rules)
	}

	wantPairs := [][2]string{
		{"bangs_part", "face_part"},
		{"side_l_part", "face_part"},
		{"side_r_part", "face_part"},
		{"face_part", "neck_part"},
		{"neck_part", "torso_part"},
	}
	for i, want := range wantPairs {
		got := rules[i]
		if got.CasterID != want[0] || got.ReceiverID != want[1] {
			t.Errorf("rule[%d]: got %s -> %s, want %s -> %s",
				i, got.CasterID, got.ReceiverID, want[0], want[1])
		}
		if err := got.Validate(); err != nil {
			t.Errorf("rule[%d] invalid: %v", i, err)
		}
		if got.ShadowColor.R <= got.ShadowColor.B || got.ShadowColor.R <= got.ShadowColor.G {
			t.Errorf("rule[%d] shadow color %+v is not warm anime peach/rose (R must exceed G and B)", i, got.ShadowColor)
		}
		if got.Opacity <= 0 || got.Opacity > 1 {
			t.Errorf("rule[%d] invalid opacity %v", i, got.Opacity)
		}
		if got.BlurRadiusPx <= 0 {
			t.Errorf("rule[%d] expected positive blur radius, got %d", i, got.BlurRadiusPx)
		}
		if got.LightShiftPx <= 0 {
			t.Errorf("rule[%d] expected positive LightShiftPx, got %v", i, got.LightShiftPx)
		}
		if !got.InheritDeforms {
			t.Errorf("rule[%d] expected InheritDeforms=true", i)
		}
	}

	// Verify bangs->face and face->neck tuned offsets.
	if rules[0].OffsetX != 3 || rules[0].OffsetY != 8 {
		t.Errorf("bangs->face offset got (%v,%v), want (3,8)", rules[0].OffsetX, rules[0].OffsetY)
	}
	if rules[3].OffsetX != 0 || rules[3].OffsetY != 10 {
		t.Errorf("face->neck offset got (%v,%v), want (0,10)", rules[3].OffsetX, rules[3].OffsetY)
	}

	// Determinism check across repeated map iterations.
	for iter := 0; iter < 10; iter++ {
		again := DefaultAnimeCastRules(roles)
		if len(again) != len(rules) {
			t.Fatalf("non-deterministic rule count on iter %d", iter)
		}
		for i := range rules {
			if again[i] != rules[i] {
				t.Fatalf("non-deterministic rule[%d] on iter %d: %+v vs %+v", i, iter, again[i], rules[i])
			}
		}
	}

	// Verify head fallback when "face" and "neck" roles are omitted.
	headFallback := DefaultAnimeCastRules(map[string]string{
		"head_main":  "head",
		"bangs_main": "hair_front",
		"body_main":  "torso",
	})
	if len(headFallback) != 2 {
		t.Fatalf("expected 2 rules for head fallback (bangs->head, head->torso), got %d: %+v", len(headFallback), headFallback)
	}
	if headFallback[0].CasterID != "bangs_main" || headFallback[0].ReceiverID != "head_main" {
		t.Errorf("unexpected head fallback rule[0]: %+v", headFallback[0])
	}
	if headFallback[1].CasterID != "head_main" || headFallback[1].ReceiverID != "body_main" {
		t.Errorf("unexpected head fallback rule[1]: %+v", headFallback[1])
	}
}

func TestSynthesizeShadowWarmRGBMonotonicBlurNoBorderClipping(t *testing.T) {
	// Place a solid caster block right up to the left edge (x=0) to prove outward
	// padding prevents border clipping, while keeping empty margin on the right/bottom
	// to prove zero alpha outside the padded silhouette.
	const w, h = 64, 64
	caster := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 16; y < 40; y++ {
		for x := 0; x < 24; x++ {
			caster.SetNRGBA(x, y, color.NRGBA{R: 40, G: 35, B: 60, A: 255})
		}
	}

	rule := DefaultCastRule("bangs", "face")
	rule.BlurRadiusPx = 4

	art, err := SynthesizeShadow(caster, rule)
	if err != nil {
		t.Fatalf("SynthesizeShadow failed: %v", err)
	}

	wantPad := int(math.Ceil(2.5 * float64(rule.BlurRadiusPx)))
	if art.PadLeft != wantPad || art.PadTop != wantPad {
		t.Fatalf("pad got (%d,%d), want (%d,%d)", art.PadLeft, art.PadTop, wantPad, wantPad)
	}
	if art.Image.Bounds().Dx() != w+2*wantPad || art.Image.Bounds().Dy() != h+2*wantPad {
		t.Fatalf("image size got %v, want %dx%d", art.Image.Bounds(), w+2*wantPad, h+2*wantPad)
	}
	if art.BlendMode != "Multiply" {
		t.Errorf("BlendMode got %q, want %q", art.BlendMode, "Multiply")
	}
	if art.MaskTargetID != "face" {
		t.Errorf("MaskTargetID got %q, want %q", art.MaskTargetID, "face")
	}
	if art.ZSortOffset >= 0 {
		t.Errorf("ZSortOffset got %v, want negative (in front of receiver in Inochi2D)", art.ZSortOffset)
	}

	// Verify PNG decodes cleanly and matches Image dimensions.
	decoded, err := png.Decode(bytes.NewReader(art.PNG))
	if err != nil {
		t.Fatalf("PNG decode failed: %v", err)
	}
	if decoded.Bounds() != art.Image.Bounds() {
		t.Fatalf("PNG bounds %v != Image bounds %v", decoded.Bounds(), art.Image.Bounds())
	}

	// 1. Every non-transparent pixel must use warm RGB (R > B and R > G, never grey).
	nonZeroCount := 0
	for y := 0; y < art.Image.Bounds().Dy(); y++ {
		for x := 0; x < art.Image.Bounds().Dx(); x++ {
			c := art.Image.NRGBAAt(x, y)
			if c.A == 0 {
				continue
			}
			nonZeroCount++
			if c.R <= c.B || c.R <= c.G {
				t.Fatalf("pixel (%d,%d) has non-warm shadow color %+v (want R > B and R > G)", x, y, c)
			}
			if c.R == c.G && c.G == c.B {
				t.Fatalf("pixel (%d,%d) is cold grey %+v", x, y, c)
			}
			if c.R != rule.ShadowColor.R || c.G != rule.ShadowColor.G || c.B != rule.ShadowColor.B {
				t.Fatalf("pixel (%d,%d) RGB got (%d,%d,%d), want (%d,%d,%d)",
					x, y, c.R, c.G, c.B, rule.ShadowColor.R, rule.ShadowColor.G, rule.ShadowColor.B)
			}
		}
	}
	if nonZeroCount == 0 {
		t.Fatal("synthesized shadow image is completely transparent")
	}

	// 2. Smooth monotonically decaying blurred alpha moving outward from the
	// caster's right edge (x = wantPad + 23) along the vertical center (y = wantPad + 28).
	midY := wantPad + 28
	interiorA := art.Image.NRGBAAt(wantPad+12, midY).A
	if interiorA < 250 {
		t.Errorf("expected full interior shadow alpha near 255, got %d", interiorA)
	}
	prevA := interiorA
	strictlyDecreased := 0
	for dx := 0; dx <= wantPad+2; dx++ {
		a := art.Image.NRGBAAt(wantPad+23+dx, midY).A
		if a > prevA {
			t.Fatalf("alpha not monotonically decaying at dx=%d: got %d after %d", dx, a, prevA)
		}
		if a < prevA {
			strictlyDecreased++
		}
		prevA = a
	}
	if strictlyDecreased < 4 {
		t.Errorf("expected smooth multi-step blur falloff, only %d strictly decreasing steps", strictlyDecreased)
	}

	// 3. No border clipping on the left edge even though caster touched x=0:
	// outermost column (x=0) must decay cleanly to 0.
	for y := 0; y < art.Image.Bounds().Dy(); y++ {
		if a := art.Image.NRGBAAt(0, y).A; a != 0 {
			t.Fatalf("border clipping detected at left border (0,%d): alpha=%d, want 0", y, a)
		}
	}

	// 4. Zero alpha strictly outside the padded caster silhouette.
	// Caster occupies x in [0, 24), y in [16, 40) -> padded x in [0, 24+2*wantPad), y in [16, 40+2*wantPad).
	maxShadowX := 24 + 2*wantPad
	for y := 0; y < art.Image.Bounds().Dy(); y++ {
		for x := maxShadowX; x < art.Image.Bounds().Dx(); x++ {
			if a := art.Image.NRGBAAt(x, y).A; a != 0 {
				t.Fatalf("unexpected non-zero alpha %d outside padded silhouette at (%d,%d)", a, x, y)
			}
		}
	}
	for y := 0; y < 16; y++ {
		for x := 0; x < art.Image.Bounds().Dx(); x++ {
			if a := art.Image.NRGBAAt(x, y).A; a != 0 {
				t.Fatalf("unexpected non-zero alpha %d above padded silhouette at (%d,%d)", a, x, y)
			}
		}
	}
}

func TestCompositeShadowPreviewStrictMaskClippingAndLightShift(t *testing.T) {
	const w, h = 96, 96

	// Receiver: circular anime face centered at (48, 52), radius 24, warm peach skin.
	skin := color.NRGBA{R: 255, G: 218, B: 198, A: 255}
	receiver := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := float64(x - 48)
			dy := float64(y - 52)
			if dx*dx+dy*dy <= 24*24 {
				receiver.SetNRGBA(x, y, skin)
			}
		}
	}

	// Caster: wide bangs strip extending BEYOND the face left/right edges so
	// an unmasked shadow would bleed outside the face silhouette.
	hair := color.NRGBA{R: 72, G: 58, B: 96, A: 255}
	caster := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 20; y < 38; y++ {
		for x := 12; x < 84; x++ {
			caster.SetNRGBA(x, y, hair)
		}
	}

	rule := DefaultCastRule("bangs", "face")
	rule.OffsetX = 0
	rule.OffsetY = 8
	rule.BlurRadiusPx = 3
	rule.LightShiftPx = 10

	art, err := SynthesizeShadow(caster, rule)
	if err != nil {
		t.Fatalf("SynthesizeShadow failed: %v", err)
	}

	// Preview with light from left (-1, 0) vs light from right (+1, 0) vs down-light (0, +1).
	prevLeft, err := CompositeShadowPreview(receiver, caster, art, [2]float64{-1, 0})
	if err != nil {
		t.Fatalf("CompositeShadowPreview (left light) failed: %v", err)
	}
	prevRight, err := CompositeShadowPreview(receiver, caster, art, [2]float64{1, 0})
	if err != nil {
		t.Fatalf("CompositeShadowPreview (right light) failed: %v", err)
	}
	prevHigh, err := CompositeShadowPreview(receiver, caster, art, [2]float64{0, 1})
	if err != nil {
		t.Fatalf("CompositeShadowPreview (high light) failed: %v", err)
	}
	prevLow, err := CompositeShadowPreview(receiver, caster, art, [2]float64{0, -1})
	if err != nil {
		t.Fatalf("CompositeShadowPreview (low light) failed: %v", err)
	}

	// 1. Strict Mask clipping: EVERY pixel where both receiver and caster have
	// alpha == 0 MUST have alpha == 0 in every preview (0 shadow bleed!).
	for name, img := range map[string]*image.NRGBA{
		"left":  prevLeft,
		"right": prevRight,
		"high":  prevHigh,
		"low":   prevLow,
	} {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if receiver.NRGBAAt(x, y).A == 0 && caster.NRGBAAt(x, y).A == 0 {
					if got := img.NRGBAAt(x, y); got.A != 0 {
						t.Fatalf("%s preview leaked shadow outside receiver at (%d,%d): %+v", name, x, y, got)
					}
				}
			}
		}
	}

	// 2. Shadow visibly darkens the face right below the bangs with warm tint (R > G > B).
	sampleBelowBangs := prevHigh.NRGBAAt(48, 44)
	if sampleBelowBangs.R >= skin.R || sampleBelowBangs.G >= skin.G || sampleBelowBangs.B >= skin.B {
		t.Fatalf("expected visible shadow darkening below bangs at (48,44): got %+v vs skin %+v", sampleBelowBangs, skin)
	}
	if !(sampleBelowBangs.R > sampleBelowBangs.G && sampleBelowBangs.G >= sampleBelowBangs.B) {
		t.Errorf("expected warm shadowed skin at (48,44), got %+v", sampleBelowBangs)
	}

	// 3. Changing vertical lightShift (high light vs low light) visibly shifts
	// the shadow center of mass downward on the face!
	shadowCenterY := func(img *image.NRGBA) float64 {
		var sumW, sumY float64
		for y := 38; y < h; y++ {
			for x := 0; x < w; x++ {
				if receiver.NRGBAAt(x, y).A == 0 || caster.NRGBAAt(x, y).A > 0 {
					continue
				}
				c := img.NRGBAAt(x, y)
				// Measure darkening relative to unshadowed skin.
				dark := float64(int(skin.R)-int(c.R)) + float64(int(skin.G)-int(c.G)) + float64(int(skin.B)-int(c.B))
				if dark > 1 {
					sumW += dark
					sumY += dark * float64(y)
				}
			}
		}
		if sumW == 0 {
			return 0
		}
		return sumY / sumW
	}

	yHigh := shadowCenterY(prevHigh)
	yLow := shadowCenterY(prevLow)
	if yHigh <= yLow+4.0 {
		t.Fatalf("expected high light (Light::Y=+1) to cast shadow lower than low light (Light::Y=-1): yHigh=%.2f, yLow=%.2f", yHigh, yLow)
	}

	// 4. Changing horizontal lightShift shifts a narrow central caster's shadow
	// cleanly left vs right on the face.
	narrowCaster := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 30; y < 44; y++ {
		for x := 43; x < 53; x++ {
			narrowCaster.SetNRGBA(x, y, hair)
		}
	}
	narrowArt, err := SynthesizeShadow(narrowCaster, rule)
	if err != nil {
		t.Fatalf("SynthesizeShadow (narrow) failed: %v", err)
	}
	nLeft, err := CompositeShadowPreview(receiver, narrowCaster, narrowArt, [2]float64{-1, 0})
	if err != nil {
		t.Fatalf("CompositeShadowPreview (narrow left) failed: %v", err)
	}
	nRight, err := CompositeShadowPreview(receiver, narrowCaster, narrowArt, [2]float64{1, 0})
	if err != nil {
		t.Fatalf("CompositeShadowPreview (narrow right) failed: %v", err)
	}

	shadowCenterX := func(img *image.NRGBA) float64 {
		var sumW, sumX float64
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if receiver.NRGBAAt(x, y).A == 0 || narrowCaster.NRGBAAt(x, y).A > 0 {
					continue
				}
				c := img.NRGBAAt(x, y)
				dark := float64(int(skin.R)-int(c.R)) + float64(int(skin.G)-int(c.G)) + float64(int(skin.B)-int(c.B))
				if dark > 1 {
					sumW += dark
					sumX += dark * float64(x)
				}
			}
		}
		if sumW == 0 {
			return 0
		}
		return sumX / sumW
	}

	// Light from left (-1, 0) pushes shadow RIGHT (+X); light from right (+1, 0) pushes shadow LEFT (-X).
	xFromLeftLight := shadowCenterX(nLeft)
	xFromRightLight := shadowCenterX(nRight)
	if xFromLeftLight <= xFromRightLight+10.0 {
		t.Fatalf("expected Light::X=-1 shadow center (%.2f) to be significantly right of Light::X=+1 shadow center (%.2f)",
			xFromLeftLight, xFromRightLight)
	}
}

func TestBlurAlphaGaussianIdentityAndErrors(t *testing.T) {
	in := []float64{0, 1, 0, 0.5}
	out, ow, oh, pad, err := BlurAlphaGaussian(in, 2, 2, 0)
	if err != nil {
		t.Fatalf("BlurAlphaGaussian(radius=0) failed: %v", err)
	}
	if ow != 2 || oh != 2 || pad != 0 {
		t.Fatalf("got (%d,%d,pad=%d), want (2,2,pad=0)", ow, oh, pad)
	}
	for i := range in {
		if out[i] != in[i] {
			t.Fatalf("index %d: got %v, want %v", i, out[i], in[i])
		}
	}

	if _, _, _, _, err := BlurAlphaGaussian(in, 0, 2, 2); err == nil {
		t.Error("expected error for zero width")
	}
	if _, _, _, _, err := BlurAlphaGaussian(in[:2], 2, 2, 2); err == nil {
		t.Error("expected error for short buffer")
	}
	if _, _, _, _, err := BlurAlphaGaussian(in, 2, 2, -1); err == nil {
		t.Error("expected error for negative radius")
	}
}

func TestMinimalRuleDefaultsAndCroppedBoundsPreview(t *testing.T) {
	// Cropped caster placed at (20, 16)..(44, 32) on a 64x64 receiver canvas.
	caster := image.NewNRGBA(image.Rect(20, 16, 44, 32))
	for y := 16; y < 32; y++ {
		for x := 20; x < 44; x++ {
			caster.SetNRGBA(x, y, color.NRGBA{R: 50, G: 40, B: 70, A: 255})
		}
	}

	// Minimal rule relies on Normalized() defaults.
	art, err := SynthesizeShadow(caster, CastRule{CasterID: "bangs", ReceiverID: "face"})
	if err != nil {
		t.Fatalf("SynthesizeShadow(minimal rule) failed: %v", err)
	}
	if art.Rule.ShadowColor != DefaultShadowColor {
		t.Errorf("minimal rule ShadowColor got %+v, want %+v", art.Rule.ShadowColor, DefaultShadowColor)
	}
	if art.Rule.Opacity != DefaultOpacity {
		t.Errorf("minimal rule Opacity got %v, want %v", art.Rule.Opacity, DefaultOpacity)
	}
	if art.Rule.BlurRadiusPx != DefaultBlurRadiusPx {
		t.Errorf("minimal rule BlurRadiusPx got %d, want %d", art.Rule.BlurRadiusPx, DefaultBlurRadiusPx)
	}
	if art.Rule.LightShiftPx != DefaultLightShiftPx {
		t.Errorf("minimal rule LightShiftPx got %v, want %v", art.Rule.LightShiftPx, DefaultLightShiftPx)
	}

	// Receiver occupies [24..40, 20..52], narrower than caster horizontally so
	// shadow would extend past left/right edges if unmasked.
	skin := color.NRGBA{R: 255, G: 220, B: 200, A: 255}
	receiver := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 20; y < 52; y++ {
		for x := 24; x < 40; x++ {
			receiver.SetNRGBA(x, y, skin)
		}
	}

	// Preview with nil caster (receiver + masked shadow only) at lightShift (0, +1).
	prev, err := CompositeShadowPreview(receiver, nil, art, [2]float64{0, 1})
	if err != nil {
		t.Fatalf("CompositeShadowPreview(nil caster) failed: %v", err)
	}
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if receiver.NRGBAAt(x, y).A == 0 && prev.NRGBAAt(x, y).A != 0 {
				t.Fatalf("shadow bled outside receiver at (%d,%d): %+v", x, y, prev.NRGBAAt(x, y))
			}
		}
	}
	// At (32, 36) — directly below cropped caster shifted +12px down — receiver must be darkened warmly.
	c := prev.NRGBAAt(32, 36)
	if c.R >= skin.R || c.G >= skin.G || c.B >= skin.B {
		t.Fatalf("expected cropped caster shadow at (32,36): got %+v vs skin %+v", c, skin)
	}

	// Error cases.
	if _, err := SynthesizeShadow(nil, DefaultCastRule("a", "b")); err == nil {
		t.Error("expected error for nil caster image")
	}
	if _, err := SynthesizeShadow(caster, DefaultCastRule("same", "same")); err == nil {
		t.Error("expected error when caster == receiver")
	}
	if _, err := CompositeShadowPreview(nil, caster, art, [2]float64{}); err == nil {
		t.Error("expected error for nil receiver image")
	}
	if _, err := CompositeShadowPreview(receiver, caster, nil, [2]float64{}); err == nil {
		t.Error("expected error for nil artifact")
	}
}
