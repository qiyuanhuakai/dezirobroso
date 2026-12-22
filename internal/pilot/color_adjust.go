package pilot

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
)

const (
	ColorSpaceSRGB    = "srgb"
	ColorSpaceLinear  = "linear"
	ColorSpaceOKLab   = "oklab"
	ColorSpacePigment = "pigment"

	EffectDropShadow          = "drop-shadow"
	EffectOuterGlow           = "outer-glow"
	EffectOutline             = "outline"
	EffectInnerShadow         = "inner-shadow"
	EffectInnerGlow           = "inner-glow"
	EffectBloom               = "bloom"
	EffectLightWrap           = "light-wrap"
	EffectMotionBlur          = "motion-blur"
	EffectRadialBlur          = "radial-blur"
	EffectChromaticAberration = "chromatic-aberration"
	EffectWetEdge             = "wet-edge"
	EffectGodRays             = "god-rays"
	EffectBokehBlur           = "bokeh-blur"
	EffectVignette            = "vignette"
	EffectFilmGrain           = "film-grain"
	EffectHalftoneRamp        = "halftone-ramp"
	MaxLayerEffects           = 8
	MaxEffectSpread           = 64

	MinGradientMapStops = 2
	MaxGradientMapStops = 16
	MinCurvePoints      = 2
	MaxCurvePoints      = 16
	curveLUTSize        = 4096
)

// ValidateColorSpace checks whether cs is empty or one of the supported color spaces.
func ValidateColorSpace(cs string) error {
	switch cs {
	case "", ColorSpaceSRGB, ColorSpaceLinear, ColorSpaceOKLab, ColorSpacePigment:
		return nil
	default:
		return fmt.Errorf("unsupported color space %q", cs)
	}
}

// SRGBToLinear16 converts a 16-bit sRGB channel sample [0, 65535] to linear light [0, 1].
func SRGBToLinear16(v uint16) float64 {
	c := float64(v) / 65535.0
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// LinearToSRGB16 converts a linear light channel sample [0, 1] to 16-bit sRGB [0, 65535].
func LinearToSRGB16(v float64) uint16 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 65535
	}
	var s float64
	if v <= 0.0031308 {
		s = 12.92 * v
	} else {
		s = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	}
	return clampU16Float(s * 65535.0)
}

// LinearRGBToOKLab converts linear sRGB to Björn Ottosson's OKLab color space.
func LinearRGBToOKLab(r, g, b float64) (L, a, b2 float64) {
	l := 0.4122214708*r + 0.5363325363*g + 0.0514459929*b
	m := 0.2119034982*r + 0.6806995451*g + 0.1073969566*b
	s := 0.0883024619*r + 0.2817188376*g + 0.6299787005*b

	l_ := math.Cbrt(l)
	m_ := math.Cbrt(m)
	s_ := math.Cbrt(s)

	L = 0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_
	a = 1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_
	b2 = 0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_
	return L, a, b2
}

// OKLabToLinearRGB converts OKLab back to linear sRGB (unclamped).
func OKLabToLinearRGB(L, a, b2 float64) (r, g, b float64) {
	l_ := L + 0.3963377774*a + 0.2158037573*b2
	m_ := L - 0.1055613458*a - 0.0638541728*b2
	s_ := L - 0.0894841775*a - 1.2914855480*b2

	l := l_ * l_ * l_
	m := m_ * m_ * m_
	s := s_ * s_ * s_

	r = +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	b = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	return r, g, b
}

// ---------------------------------------------------------------------------
// Spectral Kubelka-Munk subtractive pigment mixing (ColorSpacePigment)
// ---------------------------------------------------------------------------

const kmPigmentBands = 12

// kmPigmentT/K/S hold precomputed 12-band CIE 1931 D65 -> linear sRGB projection
// weights and Kubelka-Munk absorption K(lambda) & scattering S for 5 artist
// base pigments (Blue, Yellow, Red, Titanium White, Carbon Black).
var (
	kmPigmentT [3][kmPigmentBands]float64
	kmPigmentK [5][kmPigmentBands]float64
	kmPigmentS = [5]float64{1.0, 1.0, 1.0, 3.0, 0.35}
)

func init() {
	// Analytical CIE 1931 2-degree CMF piecewise-Gaussian fit (Wyman/Sloan/Shirley 2013)
	// sampled across 12 bands from 410nm to 685nm (25nm spacing).
	cieX := func(w float64) float64 {
		t1 := w - 442.0
		if w < 442.0 {
			t1 *= 0.0624
		} else {
			t1 *= 0.0374
		}
		t2 := w - 599.8
		if w < 599.8 {
			t2 *= 0.0264
		} else {
			t2 *= 0.0323
		}
		t3 := w - 501.1
		if w < 501.1 {
			t3 *= 0.0490
		} else {
			t3 *= 0.0382
		}
		return 0.362*math.Exp(-0.5*t1*t1) + 1.056*math.Exp(-0.5*t2*t2) - 0.065*math.Exp(-0.5*t3*t3)
	}
	cieY := func(w float64) float64 {
		t1 := w - 568.8
		if w < 568.8 {
			t1 *= 0.0213
		} else {
			t1 *= 0.0247
		}
		t2 := w - 530.9
		if w < 530.9 {
			t2 *= 0.0613
		} else {
			t2 *= 0.0322
		}
		return 0.821*math.Exp(-0.5*t1*t1) + 0.286*math.Exp(-0.5*t2*t2)
	}
	cieZ := func(w float64) float64 {
		t1 := w - 437.0
		if w < 437.0 {
			t1 *= 0.0845
		} else {
			t1 *= 0.0278
		}
		t2 := w - 459.0
		if w < 459.0 {
			t2 *= 0.0385
		} else {
			t2 *= 0.0725
		}
		return 1.217*math.Exp(-0.5*t1*t1) + 0.681*math.Exp(-0.5*t2*t2)
	}

	var xs, ys, zs [kmPigmentBands]float64
	var sumX, sumY, sumZ float64
	for i := range kmPigmentBands {
		w := 410.0 + float64(i)*25.0
		xs[i], ys[i], zs[i] = cieX(w), cieY(w), cieZ(w)
		sumX += xs[i]
		sumY += ys[i]
		sumZ += zs[i]
	}
	for i := range kmPigmentBands {
		x := xs[i] * (0.95047 / sumX)
		y := ys[i] * (1.0 / sumY)
		z := zs[i] * (1.08883 / sumZ)
		kmPigmentT[0][i] = 3.2404542*x - 1.5371385*y - 0.4985314*z
		kmPigmentT[1][i] = -0.9692660*x + 1.8760108*y + 0.0415560*z
		kmPigmentT[2][i] = 0.0556434*x - 0.2040259*y + 1.0572252*z
	}
	for c := range 3 {
		var s float64
		for i := range kmPigmentBands {
			s += kmPigmentT[c][i]
		}
		inv := 1.0 / s
		for i := range kmPigmentBands {
			kmPigmentT[c][i] *= inv
		}
	}

	// Calibrated physical reflectance spectra R(lambda) at 410..685nm (25nm step):
	// Blue (0), Yellow (1), Red (2), Titanium White (3), Carbon Black (4).
	pigR := [5][kmPigmentBands]float64{
		{0.96, 0.96, 0.90, 0.34, 0.38, 0.30, 0.08, 0.08, 0.13, 0.13, 0.13, 0.13},
		{0.04, 0.05, 0.08, 0.13, 0.70, 0.92, 0.94, 0.89, 0.87, 0.87, 0.87, 0.87},
		{0.03, 0.03, 0.03, 0.03, 0.03, 0.035, 0.06, 0.36, 0.84, 0.92, 0.94, 0.94},
		{0.99, 0.99, 0.99, 0.99, 0.99, 0.99, 0.99, 0.99, 0.99, 0.99, 0.99, 0.99},
		{0.02, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02},
	}
	for p := range 5 {
		for i := range kmPigmentBands {
			r := pigR[p][i]
			ks := (1.0 - r) * (1.0 - r) / (2.0 * r)
			kmPigmentK[p][i] = ks * kmPigmentS[p]
		}
	}
}

type pigmentLatent struct {
	c   [5]float64 // Blue, Yellow, Red, White, Black concentrations
	res [3]float64 // Linear RGB metamer residual for exact roundtrip & endpoint fidelity
}

func evalPigmentKM(c [5]float64) (float64, float64, float64) {
	sMix := c[0]*kmPigmentS[0] + c[1]*kmPigmentS[1] + c[2]*kmPigmentS[2] + c[3]*kmPigmentS[3] + c[4]*kmPigmentS[4]
	if sMix <= 1e-12 {
		return 0, 0, 0
	}
	invS := 1.0 / sMix
	var rOut, gOut, bOut float64
	for i := range kmPigmentBands {
		kMix := c[0]*kmPigmentK[0][i] + c[1]*kmPigmentK[1][i] + c[2]*kmPigmentK[2][i] + c[3]*kmPigmentK[3][i] + c[4]*kmPigmentK[4][i]
		ks := kMix * invS
		// Inverse Kubelka-Munk: R = 1 + (K/S) - sqrt((K/S)^2 + 2*(K/S))
		ref := 1.0 + ks - math.Sqrt(ks*ks+2.0*ks)
		rOut += kmPigmentT[0][i] * ref
		gOut += kmPigmentT[1][i] * ref
		bOut += kmPigmentT[2][i] * ref
	}
	return rOut, gOut, bOut
}

func linearRGBToPigmentLatent(lr, lg, lb float64) pigmentLatent {
	r := clamp01(lr)
	g := clamp01(lg)
	b := clamp01(lb)
	mn := min(r, g, b)
	mx := max(r, g, b)
	chroma := mx - mn

	// K/S-matched black concentration so bright/mid saturated colors aren't over-dosed with black.
	const kRef = 8.4035 * 0.35 // ((1-0.02)^2/(2*0.02)) * pigmentS[4] * 0.35
	var kFrac float64
	if mx < 1e-6 {
		kFrac = 1.0
	} else {
		kNeed := (1.0 - mx) * (1.0 - mx) / (2.0*mx + 0.04)
		kFrac = kNeed / (kNeed + kRef)
	}

	rem := 1.0 - kFrac
	var wFrac, chFrac float64
	if mx > 1e-9 {
		wFrac = rem * (mn / mx)
		chFrac = rem * (chroma / mx)
	}

	var cB, cY, cR float64
	if chroma > 1e-9 {
		invC := 1.0 / chroma
		nr := (r - mn) * invC
		ng := (g - mn) * invC
		nb := (b - mn) * invC

		if nr >= ng && ng >= nb {
			cY = ng
			cR = 1.0 - ng
		} else if ng >= nr && nr >= nb {
			cY = 0.5 + 0.5*nr
			cB = 0.5 * (1.0 - nr)
		} else if ng >= nb && nb >= nr {
			cY = 0.5 - 0.30*nb
			cB = 0.5 + 0.30*nb
		} else if nb >= ng && ng >= nr {
			cY = 0.20 * ng
			cB = 1.0 - 0.20*ng
		} else if nb >= nr && nr >= ng {
			cR = 0.50 * nr
			cB = 1.0 - 0.50*nr
		} else {
			cB = 0.50 * nb
			cR = 1.0 - 0.50*nb
		}
		cB *= chFrac
		cY *= chFrac
		cR *= chFrac
	}

	c := [5]float64{cB, cY, cR, wFrac, kFrac}
	kr, kg, kb := evalPigmentKM(c)
	return pigmentLatent{
		c:   c,
		res: [3]float64{lr - kr, lg - kg, lb - kb},
	}
}

func mixPigmentLatentToLinearRGB(a, b pigmentLatent, wa, wb float64) (float64, float64, float64) {
	c := [5]float64{
		wa*a.c[0] + wb*b.c[0],
		wa*a.c[1] + wb*b.c[1],
		wa*a.c[2] + wb*b.c[2],
		wa*a.c[3] + wb*b.c[3],
		wa*a.c[4] + wb*b.c[4],
	}
	kr, kg, kb := evalPigmentKM(c)
	return kr + wa*a.res[0] + wb*b.res[0],
		kg + wa*a.res[1] + wb*b.res[1],
		kb + wa*a.res[2] + wb*b.res[2]
}

// LerpColorSpace linearly interpolates between two straight 16-bit sRGB colors in cs.
func LerpColorSpace(r0, g0, b0, r1, g1, b1 uint16, t float64, cs string) (uint16, uint16, uint16) {
	if t <= 0 {
		return r0, g0, b0
	}
	if t >= 1 {
		return r1, g1, b1
	}
	switch cs {
	case ColorSpaceLinear:
		lr := SRGBToLinear16(r0) + t*(SRGBToLinear16(r1)-SRGBToLinear16(r0))
		lg := SRGBToLinear16(g0) + t*(SRGBToLinear16(g1)-SRGBToLinear16(g0))
		lb := SRGBToLinear16(b0) + t*(SRGBToLinear16(b1)-SRGBToLinear16(b0))
		return LinearToSRGB16(lr), LinearToSRGB16(lg), LinearToSRGB16(lb)
	case ColorSpaceOKLab:
		L0, a0, b0_ := LinearRGBToOKLab(SRGBToLinear16(r0), SRGBToLinear16(g0), SRGBToLinear16(b0))
		L1, a1, b1_ := LinearRGBToOKLab(SRGBToLinear16(r1), SRGBToLinear16(g1), SRGBToLinear16(b1))
		L := L0 + t*(L1-L0)
		a := a0 + t*(a1-a0)
		b2 := b0_ + t*(b1_-b0_)
		lr, lg, lb := OKLabToLinearRGB(L, a, b2)
		return LinearToSRGB16(lr), LinearToSRGB16(lg), LinearToSRGB16(lb)
	case ColorSpacePigment:
		l0 := linearRGBToPigmentLatent(SRGBToLinear16(r0), SRGBToLinear16(g0), SRGBToLinear16(b0))
		l1 := linearRGBToPigmentLatent(SRGBToLinear16(r1), SRGBToLinear16(g1), SRGBToLinear16(b1))
		lr, lg, lb := mixPigmentLatentToLinearRGB(l0, l1, 1.0-t, t)
		return LinearToSRGB16(lr), LinearToSRGB16(lg), LinearToSRGB16(lb)
	default:
		r := float64(r0) + t*(float64(r1)-float64(r0))
		g := float64(g0) + t*(float64(g1)-float64(g0))
		b := float64(b0) + t*(float64(b1)-float64(b0))
		return clampU16Float(r), clampU16Float(g), clampU16Float(b)
	}
}

// BlendPixelInSpace composites straight 16-bit source (r, g, b) with alpha a onto
// premultiplied dst using the specified blend mode and working color space.
func BlendPixelInSpace(dst *image.RGBA64, x, y int, r, g, b, a uint16, mode, cs string) {
	if a == 0 {
		return
	}
	if cs == "" || cs == ColorSpaceSRGB || mode == BlendErase {
		blendPixelMode(dst, x, y, r, g, b, a, mode)
		return
	}
	p := dst.RGBA64At(x, y)
	if p.A == 0 {
		dst.SetRGBA64(x, y, color.RGBA64{
			R: mul16(r, a),
			G: mul16(g, a),
			B: mul16(b, a),
			A: a,
		})
		return
	}
	if a == 65535 && isNormalBlend(mode) {
		dst.SetRGBA64(x, y, color.RGBA64{R: r, G: g, B: b, A: 65535})
		return
	}

	const inv65535 = 1.0 / 65535.0
	as := float64(a) * inv65535
	ab := float64(p.A) * inv65535
	ao := as + ab*(1.0-as)
	if ao <= 0 {
		dst.SetRGBA64(x, y, color.RGBA64{})
		return
	}

	// Unpremultiply destination sRGB16.
	invPA := 65535.0 / float64(p.A)
	br16 := clampU16Float(float64(p.R) * invPA)
	bg16 := clampU16Float(float64(p.G) * invPA)
	bb16 := clampU16Float(float64(p.B) * invPA)

	blR, blG, blB := SRGBToLinear16(br16), SRGBToLinear16(bg16), SRGBToLinear16(bb16)
	slR, slG, slB := SRGBToLinear16(r), SRGBToLinear16(g), SRGBToLinear16(b)

	var outR16, outG16, outB16 uint16
	oneMinusAs := 1.0 - as
	asOneMinusAb := as * (1.0 - ab)
	asAb := as * ab
	abOneMinusAs := ab * oneMinusAs
	invAo := 1.0 / ao

	if cs == ColorSpaceOKLab && isNormalBlend(mode) {
		bL, ba, bb2 := LinearRGBToOKLab(blR, blG, blB)
		sL, sa, sb2 := LinearRGBToOKLab(slR, slG, slB)
		wS := as * invAo
		wB := abOneMinusAs * invAo
		oL := wS*sL + wB*bL
		oa := wS*sa + wB*ba
		ob := wS*sb2 + wB*bb2
		lr, lg, lb := OKLabToLinearRGB(oL, oa, ob)
		outR16 = LinearToSRGB16(lr)
		outG16 = LinearToSRGB16(lg)
		outB16 = LinearToSRGB16(lb)
	} else if cs == ColorSpacePigment && isNormalBlend(mode) {
		bLat := linearRGBToPigmentLatent(blR, blG, blB)
		sLat := linearRGBToPigmentLatent(slR, slG, slB)
		wS := as * invAo
		wB := abOneMinusAs * invAo
		lr, lg, lb := mixPigmentLatentToLinearRGB(bLat, sLat, wB, wS)
		outR16 = LinearToSRGB16(lr)
		outG16 = LinearToSRGB16(lg)
		outB16 = LinearToSRGB16(lb)
	} else {
		var mr, mg, mb float64
		if isNonSeparableBlend(mode) {
			mr, mg, mb = blendNonSeparable(blR, blG, blB, slR, slG, slB, mode)
		} else {
			mr = blendChannel(blR, slR, mode)
			mg = blendChannel(blG, slG, mode)
			mb = blendChannel(blB, slB, mode)
		}
		lr := (asOneMinusAb*slR + asAb*mr + abOneMinusAs*blR) * invAo
		lg := (asOneMinusAb*slG + asAb*mg + abOneMinusAs*blG) * invAo
		lb := (asOneMinusAb*slB + asAb*mb + abOneMinusAs*blB) * invAo
		outR16 = LinearToSRGB16(lr)
		outG16 = LinearToSRGB16(lg)
		outB16 = LinearToSRGB16(lb)
	}

	aOut := clampU16Float(ao * 65535.0)
	dst.SetRGBA64(x, y, color.RGBA64{
		R: min(aOut, mul16(outR16, aOut)),
		G: min(aOut, mul16(outG16, aOut)),
		B: min(aOut, mul16(outB16, aOut)),
		A: aOut,
	})
}

// ---------------------------------------------------------------------------
// Tone Curves, Tone Levels, and ColorAdjust
// ---------------------------------------------------------------------------

// CurvePoint defines one control knot (X, Y) in [0, 1] for a tone curve.
type CurvePoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ToneCurves defines per-channel and master monotone Fritsch-Carlson cubic Hermite curves.
type ToneCurves struct {
	Master []CurvePoint `json:"master,omitempty"`
	Red    []CurvePoint `json:"red,omitempty"`
	Green  []CurvePoint `json:"green,omitempty"`
	Blue   []CurvePoint `json:"blue,omitempty"`
}

// Clone returns a deep copy of ToneCurves.
func (tc *ToneCurves) Clone() *ToneCurves {
	if tc == nil {
		return nil
	}
	cp := &ToneCurves{}
	if tc.Master != nil {
		cp.Master = append([]CurvePoint(nil), tc.Master...)
	}
	if tc.Red != nil {
		cp.Red = append([]CurvePoint(nil), tc.Red...)
	}
	if tc.Green != nil {
		cp.Green = append([]CurvePoint(nil), tc.Green...)
	}
	if tc.Blue != nil {
		cp.Blue = append([]CurvePoint(nil), tc.Blue...)
	}
	return cp
}

func curvePointsEqual(a, b []CurvePoint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Equal reports whether two ToneCurves values are identical.
func (tc *ToneCurves) Equal(other *ToneCurves) bool {
	if tc == nil || other == nil {
		return tc == other
	}
	return curvePointsEqual(tc.Master, other.Master) &&
		curvePointsEqual(tc.Red, other.Red) &&
		curvePointsEqual(tc.Green, other.Green) &&
		curvePointsEqual(tc.Blue, other.Blue)
}

// IsZero reports whether ToneCurves performs no change.
func (tc *ToneCurves) IsZero() bool {
	return tc == nil || (len(tc.Master) == 0 && len(tc.Red) == 0 && len(tc.Green) == 0 && len(tc.Blue) == 0)
}

func validateCurveChannel(name string, pts []CurvePoint) error {
	if len(pts) == 0 {
		return nil
	}
	if len(pts) < MinCurvePoints || len(pts) > MaxCurvePoints {
		return fmt.Errorf("curves.%s requires %d to %d points, got %d", name, MinCurvePoints, MaxCurvePoints, len(pts))
	}
	for i, pt := range pts {
		if math.IsNaN(pt.X) || math.IsInf(pt.X, 0) || pt.X < 0 || pt.X > 1 {
			return fmt.Errorf("curves.%s[%d].x must be in [0, 1]", name, i)
		}
		if math.IsNaN(pt.Y) || math.IsInf(pt.Y, 0) || pt.Y < 0 || pt.Y > 1 {
			return fmt.Errorf("curves.%s[%d].y must be in [0, 1]", name, i)
		}
		if i > 0 && pt.X <= pts[i-1].X {
			return fmt.Errorf("curves.%s[%d].x (%g) must be strictly greater than previous (%g)", name, i, pt.X, pts[i-1].X)
		}
	}
	return nil
}

// Validate checks that all non-empty channels have 2..16 ascending-X points in [0, 1].
func (tc *ToneCurves) Validate() error {
	if tc == nil {
		return nil
	}
	if err := validateCurveChannel("master", tc.Master); err != nil {
		return err
	}
	if err := validateCurveChannel("red", tc.Red); err != nil {
		return err
	}
	if err := validateCurveChannel("green", tc.Green); err != nil {
		return err
	}
	if err := validateCurveChannel("blue", tc.Blue); err != nil {
		return err
	}
	return nil
}

// buildFritschCarlsonLUT constructs a 4096-entry monotone cubic Hermite LUT with zero overshoot.
func buildFritschCarlsonLUT(pts []CurvePoint) [curveLUTSize]float64 {
	var lut [curveLUTSize]float64
	n := len(pts)
	if n < 2 {
		for i := range curveLUTSize {
			lut[i] = float64(i) / float64(curveLUTSize-1)
		}
		return lut
	}

	h := make([]float64, n-1)
	delta := make([]float64, n-1)
	for k := range n - 1 {
		h[k] = pts[k+1].X - pts[k].X
		if h[k] > 0 {
			delta[k] = (pts[k+1].Y - pts[k].Y) / h[k]
		}
	}

	m := make([]float64, n)
	m[0] = delta[0]
	m[n-1] = delta[n-2]
	for k := 1; k < n-1; k++ {
		if delta[k-1]*delta[k] <= 0 {
			m[k] = 0
		} else {
			w1 := 2.0*h[k] + h[k-1]
			w2 := h[k] + 2.0*h[k-1]
			m[k] = (w1 + w2) / (w1/delta[k-1] + w2/delta[k])
		}
	}

	// Fritsch-Carlson monotonicity clamp guarantees zero overshoot.
	for k := range n - 1 {
		if math.Abs(delta[k]) < 1e-12 {
			m[k] = 0
			m[k+1] = 0
			continue
		}
		alpha := m[k] / delta[k]
		beta := m[k+1] / delta[k]
		if alpha < 0 {
			alpha = 0
			m[k] = 0
		}
		if beta < 0 {
			beta = 0
			m[k+1] = 0
		}
		s := alpha*alpha + beta*beta
		if s > 9.0 {
			tau := 3.0 / math.Sqrt(s)
			m[k] = tau * alpha * delta[k]
			m[k+1] = tau * beta * delta[k]
		}
	}

	seg := 0
	const invMax = 1.0 / float64(curveLUTSize-1)
	for i := range curveLUTSize {
		x := float64(i) * invMax
		if x <= pts[0].X {
			lut[i] = clamp01(pts[0].Y)
			continue
		}
		if x >= pts[n-1].X {
			lut[i] = clamp01(pts[n-1].Y)
			continue
		}
		for seg < n-2 && x > pts[seg+1].X {
			seg++
		}
		hk := h[seg]
		if hk <= 0 {
			lut[i] = clamp01(pts[seg].Y)
			continue
		}
		t := (x - pts[seg].X) / hk
		t2 := t * t
		t3 := t2 * t
		h00 := 2.0*t3 - 3.0*t2 + 1.0
		h10 := t3 - 2.0*t2 + t
		h01 := -2.0*t3 + 3.0*t2
		h11 := t3 - t2
		y := h00*pts[seg].Y + h10*hk*m[seg] + h01*pts[seg+1].Y + h11*hk*m[seg+1]
		lo := min(pts[seg].Y, pts[seg+1].Y)
		hi := max(pts[seg].Y, pts[seg+1].Y)
		lut[i] = clamp01(max(lo, min(hi, y)))
	}
	return lut
}

func sampleLUT4096(lut *[curveLUTSize]float64, v float64) float64 {
	if v <= 0 {
		return lut[0]
	}
	if v >= 1 {
		return lut[curveLUTSize-1]
	}
	f := v * float64(curveLUTSize-1)
	idx := int(f)
	if idx >= curveLUTSize-1 {
		return lut[curveLUTSize-1]
	}
	frac := f - float64(idx)
	return lut[idx] + frac*(lut[idx+1]-lut[idx])
}

// ToneLevels specifies input black/white points, midtone gamma, and output black/white range.
type ToneLevels struct {
	InBlack  float64 `json:"in_black,omitempty"`
	InWhite  float64 `json:"in_white,omitempty"`
	Gamma    float64 `json:"gamma,omitempty"`
	OutBlack float64 `json:"out_black,omitempty"`
	OutWhite float64 `json:"out_white,omitempty"`
}

func (l *ToneLevels) effective() (inBlack, inWhite, gamma, outBlack, outWhite float64) {
	if l == nil {
		return 0, 1, 1, 0, 1
	}
	inBlack = l.InBlack
	inWhite = l.InWhite
	if inWhite == 0 {
		inWhite = 1.0
	}
	gamma = l.Gamma
	if gamma == 0 {
		gamma = 1.0
	}
	outBlack = l.OutBlack
	outWhite = l.OutWhite
	if outWhite == 0 {
		outWhite = 1.0
	}
	return inBlack, inWhite, gamma, outBlack, outWhite
}

// Clone returns a deep copy of ToneLevels.
func (l *ToneLevels) Clone() *ToneLevels {
	if l == nil {
		return nil
	}
	cp := *l
	return &cp
}

// Equal reports whether two ToneLevels values are identical.
func (l *ToneLevels) Equal(other *ToneLevels) bool {
	if l == nil || other == nil {
		return l == other
	}
	ib1, iw1, g1, ob1, ow1 := l.effective()
	ib2, iw2, g2, ob2, ow2 := other.effective()
	return ib1 == ib2 && iw1 == iw2 && g1 == g2 && ob1 == ob2 && ow1 == ow2
}

// IsZero reports whether ToneLevels performs no change.
func (l *ToneLevels) IsZero() bool {
	if l == nil {
		return true
	}
	ib, iw, g, ob, ow := l.effective()
	return ib == 0 && iw == 1 && g == 1 && ob == 0 && ow == 1
}

// Validate checks that all levels parameters are finite and within supported bounds.
func (l *ToneLevels) Validate() error {
	if l == nil {
		return nil
	}
	vals := []struct {
		name string
		v    float64
	}{
		{"in_black", l.InBlack},
		{"in_white", l.InWhite},
		{"gamma", l.Gamma},
		{"out_black", l.OutBlack},
		{"out_white", l.OutWhite},
	}
	for _, it := range vals {
		if math.IsNaN(it.v) || math.IsInf(it.v, 0) {
			return fmt.Errorf("levels.%s must be finite", it.name)
		}
	}
	if l.InBlack < 0 || l.InBlack > 1 {
		return fmt.Errorf("levels.in_black must be in [0, 1]")
	}
	if l.InWhite < 0 || l.InWhite > 1 {
		return fmt.Errorf("levels.in_white must be in [0, 1]")
	}
	if l.Gamma != 0 && (l.Gamma < 0.1 || l.Gamma > 10.0) {
		return fmt.Errorf("levels.gamma must be in [0.1, 10]")
	}
	if l.OutBlack < 0 || l.OutBlack > 1 {
		return fmt.Errorf("levels.out_black must be in [0, 1]")
	}
	if l.OutWhite < 0 || l.OutWhite > 1 {
		return fmt.Errorf("levels.out_white must be in [0, 1]")
	}
	ib, iw, _, _, _ := l.effective()
	if iw-ib < 1e-6 {
		return fmt.Errorf("levels.in_white (%g) must be greater than levels.in_black (%g)", iw, ib)
	}
	return nil
}

// ColorAdjust specifies deterministic per-pixel color grading adjustments.
type ColorAdjust struct {
	HueShift            float64        `json:"hue_deg,omitempty"`
	Saturation          float64        `json:"saturation,omitempty"`
	Lightness           float64        `json:"lightness,omitempty"`
	Contrast            float64        `json:"contrast,omitempty"`
	Temperature         float64        `json:"temperature,omitempty"`
	GradientMap         []GradientStop `json:"gradient_map,omitempty"`
	GradientMapStrength float64        `json:"gradient_map_strength,omitempty"`
	GradientMapSpace    string         `json:"gradient_map_space,omitempty"`
	Curves              *ToneCurves          `json:"curves,omitempty"`
	Levels              *ToneLevels          `json:"levels,omitempty"`
	ColorBalance        *ColorBalanceSpec    `json:"color_balance,omitempty"`
	SelectiveColor      []SelectiveColorRule `json:"selective_color,omitempty"`
	LUT3D               *LUT3DSpec           `json:"lut_3d,omitempty"`
}

func (c *ColorAdjust) effectiveGradientMapStrength() float64 {
	if c == nil || len(c.GradientMap) == 0 {
		return 0
	}
	if c.GradientMapStrength == 0 {
		return 1.0
	}
	return c.GradientMapStrength
}

func (c *ColorAdjust) effectiveGradientMapSpace() string {
	if c == nil || c.GradientMapSpace == "" {
		return ColorSpaceOKLab
	}
	return c.GradientMapSpace
}

// Clone returns a deep copy of ColorAdjust.
func (c *ColorAdjust) Clone() *ColorAdjust {
	if c == nil {
		return nil
	}
	cp := *c
	if c.GradientMap != nil {
		cp.GradientMap = make([]GradientStop, len(c.GradientMap))
		for i, s := range c.GradientMap {
			cp.GradientMap[i] = s
			if s.Opacity != nil {
				v := *s.Opacity
				cp.GradientMap[i].Opacity = &v
			}
		}
	}
	cp.Curves = c.Curves.Clone()
	cp.Levels = c.Levels.Clone()
	cp.ColorBalance = c.ColorBalance.Clone()
	if c.SelectiveColor != nil {
		cp.SelectiveColor = append([]SelectiveColorRule(nil), c.SelectiveColor...)
	}
	cp.LUT3D = c.LUT3D.Clone()
	return &cp
}

func gradientMapStopsEqual(a, b []GradientStop) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Offset != b[i].Offset || a[i].Color != b[i].Color || a[i].opacity() != b[i].opacity() {
			return false
		}
	}
	return true
}

// Equal reports whether two ColorAdjust values are identical.
func (c *ColorAdjust) Equal(other *ColorAdjust) bool {
	if c == nil || other == nil {
		return c == other
	}
	return c.HueShift == other.HueShift &&
		c.Saturation == other.Saturation &&
		c.Lightness == other.Lightness &&
		c.Contrast == other.Contrast &&
		c.Temperature == other.Temperature &&
		c.GradientMapStrength == other.GradientMapStrength &&
		c.GradientMapSpace == other.GradientMapSpace &&
		gradientMapStopsEqual(c.GradientMap, other.GradientMap) &&
		c.Curves.Equal(other.Curves) &&
		c.Levels.Equal(other.Levels) &&
		c.ColorBalance.Equal(other.ColorBalance) &&
		selectiveColorRulesEqual(c.SelectiveColor, other.SelectiveColor) &&
		c.LUT3D.Equal(other.LUT3D)
}

// IsZero reports whether ColorAdjust performs no change.
func (c *ColorAdjust) IsZero() bool {
	return c == nil || (c.HueShift == 0 && c.Saturation == 0 && c.Lightness == 0 &&
		c.Contrast == 0 && c.Temperature == 0 &&
		len(c.GradientMap) == 0 && c.Curves.IsZero() && c.Levels.IsZero() &&
		c.ColorBalance.IsZero() && selectiveColorRulesZero(c.SelectiveColor) && c.LUT3D.IsZero())
}

// ResolvePalette returns a deep copy of c with "$token" colors in GradientMap expanded against palette.
func (c *ColorAdjust) ResolvePalette(palette map[string]string) (*ColorAdjust, error) {
	if c == nil {
		return nil, nil
	}
	out := c.Clone()
	for i := range out.GradientMap {
		resolved, err := resolvePaletteColor(palette, out.GradientMap[i].Color)
		if err != nil {
			return nil, fmt.Errorf("color_adjust gradient_map stop %d: %w", i, err)
		}
		out.GradientMap[i].Color = resolved
	}
	return out, nil
}

// Validate checks that all adjustment values are finite and within supported bounds.
func (c *ColorAdjust) Validate() error {
	if c == nil {
		return nil
	}
	if math.IsNaN(c.HueShift) || math.IsInf(c.HueShift, 0) || c.HueShift < -180 || c.HueShift > 180 {
		return fmt.Errorf("hue_deg must be in [-180, 180]")
	}
	checks := []struct {
		name string
		val  float64
	}{
		{"saturation", c.Saturation},
		{"lightness", c.Lightness},
		{"contrast", c.Contrast},
		{"temperature", c.Temperature},
	}
	for _, ch := range checks {
		if math.IsNaN(ch.val) || math.IsInf(ch.val, 0) || ch.val < -1 || ch.val > 1 {
			return fmt.Errorf("%s must be in [-1, 1]", ch.name)
		}
	}
	if math.IsNaN(c.GradientMapStrength) || math.IsInf(c.GradientMapStrength, 0) || c.GradientMapStrength < 0 || c.GradientMapStrength > 1 {
		return fmt.Errorf("gradient_map_strength must be in [0, 1]")
	}
	if err := ValidateColorSpace(c.GradientMapSpace); err != nil {
		return fmt.Errorf("gradient_map_space: %w", err)
	}
	if len(c.GradientMap) > 0 {
		if len(c.GradientMap) < MinGradientMapStops || len(c.GradientMap) > MaxGradientMapStops {
			return fmt.Errorf("gradient_map requires %d to %d stops, got %d", MinGradientMapStops, MaxGradientMapStops, len(c.GradientMap))
		}
		prev := -1.0
		for i, stop := range c.GradientMap {
			if math.IsNaN(stop.Offset) || math.IsInf(stop.Offset, 0) || stop.Offset < 0 || stop.Offset > 1 {
				return fmt.Errorf("gradient_map stop %d offset must be in [0, 1]", i)
			}
			if stop.Offset < prev {
				return fmt.Errorf("gradient_map stop %d offset %g is less than previous %g", i, stop.Offset, prev)
			}
			if _, err := parseColor(stop.Color); err != nil {
				return fmt.Errorf("gradient_map stop %d: %w", i, err)
			}
			prev = stop.Offset
		}
	}
	if err := c.Curves.Validate(); err != nil {
		return err
	}
	if err := c.Levels.Validate(); err != nil {
		return err
	}
	if err := c.ColorBalance.Validate(); err != nil {
		return err
	}
	if err := validateSelectiveColorRules(c.SelectiveColor); err != nil {
		return err
	}
	if err := c.LUT3D.Validate(); err != nil {
		return err
	}
	return nil
}

func rgbToHSL(r, g, b float64) (h, s, l float64) {
	maxC := max(r, g, b)
	minC := min(r, g, b)
	l = 0.5 * (maxC + minC)
	d := maxC - minC
	if d <= 1e-12 {
		return 0, 0, l
	}
	if l > 0.5 {
		s = d / (2.0 - maxC - minC)
	} else {
		s = d / (maxC + minC)
	}
	switch maxC {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	case b:
		h = (r-g)/d + 4
	}
	h /= 6.0
	return h, s, l
}

func hueToRGB(p, q, t float64) float64 {
	for t < 0 {
		t += 1
	}
	for t > 1 {
		t -= 1
	}
	switch {
	case t < 1.0/6.0:
		return p + (q-p)*6.0*t
	case t < 0.5:
		return q
	case t < 2.0/3.0:
		return p + (q-p)*(2.0/3.0-t)*6.0
	default:
		return p
	}
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	if s <= 1e-12 {
		return l, l, l
	}
	var q float64
	if l < 0.5 {
		q = l * (1.0 + s)
	} else {
		q = l + s - l*s
	}
	p := 2.0*l - q
	return hueToRGB(p, q, h+1.0/3.0), hueToRGB(p, q, h), hueToRGB(p, q, h-1.0/3.0)
}

type gradMapStop16 struct {
	offset     float64
	r, g, b    uint16
}

func buildGradientMapLUT(stops []GradientStop, cs string) ([curveLUTSize][3]float64, bool) {
	var lut [curveLUTSize][3]float64
	if len(stops) < MinGradientMapStops {
		return lut, false
	}
	parsed := make([]gradMapStop16, len(stops))
	for i, s := range stops {
		rgb, err := parseColor(s.Color)
		if err != nil {
			return lut, false
		}
		parsed[i] = gradMapStop16{
			offset: s.Offset,
			r:      uint16(rgb>>16) * 257,
			g:      uint16(rgb>>8&255) * 257,
			b:      uint16(rgb&255) * 257,
		}
	}
	const inv65535 = 1.0 / 65535.0
	const invMax = 1.0 / float64(curveLUTSize-1)
	seg := 0
	for i := range curveLUTSize {
		lum := float64(i) * invMax
		var r16, g16, b16 uint16
		if lum <= parsed[0].offset {
			r16, g16, b16 = parsed[0].r, parsed[0].g, parsed[0].b
		} else if lum >= parsed[len(parsed)-1].offset {
			last := parsed[len(parsed)-1]
			r16, g16, b16 = last.r, last.g, last.b
		} else {
			for seg < len(parsed)-2 && lum > parsed[seg+1].offset {
				seg++
			}
			s0, s1 := parsed[seg], parsed[seg+1]
			span := s1.offset - s0.offset
			t := 1.0
			if span > 1e-12 {
				t = clamp01((lum - s0.offset) / span)
			}
			r16, g16, b16 = LerpColorSpace(s0.r, s0.g, s0.b, s1.r, s1.g, s1.b, t, cs)
		}
		lut[i] = [3]float64{
			float64(r16) * inv65535,
			float64(g16) * inv65535,
			float64(b16) * inv65535,
		}
	}
	return lut, true
}

// ApplyRGBA64 applies color grading in place to a premultiplied RGBA64 image buffer
// in order: Levels -> Curves -> ColorBalance -> SelectiveColor -> Temp/HSL/Contrast -> GradientMap -> LUT3D.
func (c *ColorAdjust) ApplyRGBA64(img *image.RGBA64) {
	if img == nil || c.IsZero() {
		return
	}
	b := img.Bounds()
	if b.Empty() {
		return
	}

	doLevels := !c.Levels.IsZero()
	var inBlack, invInSpan, invGamma, outBlack, outSpan float64
	if doLevels {
		var inWhite, gamma, outWhite float64
		inBlack, inWhite, gamma, outBlack, outWhite = c.Levels.effective()
		span := inWhite - inBlack
		if span < 1e-6 {
			doLevels = false
		} else {
			invInSpan = 1.0 / span
			invGamma = 1.0 / gamma
			outSpan = outWhite - outBlack
		}
	}

	doCurves := !c.Curves.IsZero()
	var curveRLUT, curveGLUT, curveBLUT [curveLUTSize]float64
	if doCurves {
		var masterLUT [curveLUTSize]float64
		hasMaster := len(c.Curves.Master) >= MinCurvePoints
		if hasMaster {
			masterLUT = buildFritschCarlsonLUT(c.Curves.Master)
		}
		buildCh := func(pts []CurvePoint) [curveLUTSize]float64 {
			hasCh := len(pts) >= MinCurvePoints
			if !hasMaster && !hasCh {
				return buildFritschCarlsonLUT(nil)
			}
			if hasMaster && !hasCh {
				return masterLUT
			}
			chLUT := buildFritschCarlsonLUT(pts)
			if !hasMaster {
				return chLUT
			}
			var combined [curveLUTSize]float64
			for i := range curveLUTSize {
				combined[i] = sampleLUT4096(&chLUT, masterLUT[i])
			}
			return combined
		}
		curveRLUT = buildCh(c.Curves.Red)
		curveGLUT = buildCh(c.Curves.Green)
		curveBLUT = buildCh(c.Curves.Blue)
	}

	hueDelta := c.HueShift / 360.0
	satScale := 1.0 + c.Saturation
	lightShift := c.Lightness
	contrastFactor := 1.0 + c.Contrast
	tempShift := c.Temperature * 0.25

	doHSL := c.HueShift != 0 || c.Saturation != 0 || c.Lightness != 0
	doTemp := c.Temperature != 0
	doContrast := c.Contrast != 0

	doColorBalance := !c.ColorBalance.IsZero()
	doSelective := !selectiveColorRulesZero(c.SelectiveColor)

	var gradLUT [curveLUTSize][3]float64
	doGradMap := false
	gradStrength := c.effectiveGradientMapStrength()
	if len(c.GradientMap) >= MinGradientMapStops && gradStrength > 0 {
		gradLUT, doGradMap = buildGradientMapLUT(c.GradientMap, c.effectiveGradientMapSpace())
	}

	var cubeLUT *CubeLUT
	lutStrength := c.LUT3D.effectiveStrength()
	if !c.LUT3D.IsZero() && lutStrength > 0 {
		if resolved, err := c.LUT3D.Resolve(); err == nil {
			cubeLUT = resolved
		}
	}
	doLUT := cubeLUT != nil && lutStrength > 0

	parallelRows(b.Min.Y, b.Max.Y, b.Dx()*4, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := img.PixOffset(b.Min.X, y)
			row := img.Pix[off : off+8*b.Dx()]
			for i := 0; i < len(row); i += 8 {
				p := row[i : i+8 : i+8]
				pa := uint16(p[6])<<8 | uint16(p[7])
				if pa == 0 {
					continue
				}
				invA := 1.0 / float64(pa)
				r := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invA)
				g := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invA)
				bl := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invA)

				// 1. Levels
				if doLevels {
					tr := clamp01((r - inBlack) * invInSpan)
					tg := clamp01((g - inBlack) * invInSpan)
					tb := clamp01((bl - inBlack) * invInSpan)
					if invGamma != 1.0 {
						tr = math.Pow(tr, invGamma)
						tg = math.Pow(tg, invGamma)
						tb = math.Pow(tb, invGamma)
					}
					r = clamp01(outBlack + tr*outSpan)
					g = clamp01(outBlack + tg*outSpan)
					bl = clamp01(outBlack + tb*outSpan)
				}

				// 2. Curves
				if doCurves {
					r = sampleLUT4096(&curveRLUT, r)
					g = sampleLUT4096(&curveGLUT, g)
					bl = sampleLUT4096(&curveBLUT, bl)
				}

				// 3. Color Balance
				if doColorBalance {
					r, g, bl = applyColorBalancePixel(r, g, bl, c.ColorBalance)
				}

				// 4. Selective Color
				if doSelective {
					r, g, bl = applySelectiveColorPixel(r, g, bl, c.SelectiveColor)
				}

				// 5. Temperature / HSL / Contrast (order preserved bit-for-bit with legacy)
				if doTemp {
					r = clamp01(r + tempShift)
					bl = clamp01(bl - tempShift)
				}
				if doHSL {
					h, s, l := rgbToHSL(r, g, bl)
					h = math.Mod(h+hueDelta, 1.0)
					if h < 0 {
						h += 1.0
					}
					s = clamp01(s * satScale)
					l = clamp01(l + lightShift)
					r, g, bl = hslToRGB(h, s, l)
				}
				if doContrast {
					r = clamp01((r-0.5)*contrastFactor + 0.5)
					g = clamp01((g-0.5)*contrastFactor + 0.5)
					bl = clamp01((bl-0.5)*contrastFactor + 0.5)
				}

				// 6. Gradient Map
				if doGradMap {
					lum := clamp01(0.2126*r + 0.7152*g + 0.0722*bl)
					f := lum * float64(curveLUTSize-1)
					idx := int(f)
					var mr, mg, mb float64
					if idx >= curveLUTSize-1 {
						cEnd := gradLUT[curveLUTSize-1]
						mr, mg, mb = cEnd[0], cEnd[1], cEnd[2]
					} else {
						frac := f - float64(idx)
						c0, c1 := gradLUT[idx], gradLUT[idx+1]
						mr = c0[0] + frac*(c1[0]-c0[0])
						mg = c0[1] + frac*(c1[1]-c0[1])
						mb = c0[2] + frac*(c1[2]-c0[2])
					}
					if gradStrength >= 1.0 {
						r, g, bl = mr, mg, mb
					} else {
						r = clamp01(r + gradStrength*(mr-r))
						g = clamp01(g + gradStrength*(mg-g))
						bl = clamp01(bl + gradStrength*(mb-bl))
					}
				}

				// 7. 3D/1D .cube LUT
				if doLUT {
					lr, lg, lb := cubeLUT.Eval(r, g, bl)
					if lutStrength >= 1.0 {
						r, g, bl = lr, lg, lb
					} else {
						r = clamp01(r + lutStrength*(lr-r))
						g = clamp01(g + lutStrength*(lg-g))
						bl = clamp01(bl + lutStrength*(lb-bl))
					}
				}

				af := float64(pa)
				rOut := min(pa, clampU16Float(r*af))
				gOut := min(pa, clampU16Float(g*af))
				bOut := min(pa, clampU16Float(bl*af))
				p[0], p[1] = uint8(rOut>>8), uint8(rOut)
				p[2], p[3] = uint8(gOut>>8), uint8(gOut)
				p[4], p[5] = uint8(bOut>>8), uint8(bOut)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// LayerEffect
// ---------------------------------------------------------------------------

// LayerEffect defines a non-destructive layer effect (drop-shadow, outer-glow,
// outline, inner-shadow, inner-glow, bloom, light-wrap, motion-blur, radial-blur,
// chromatic-aberration, wet-edge, god-rays, bokeh-blur, vignette, film-grain, or
// halftone-ramp).
type LayerEffect struct {
	Kind          string   `json:"kind"`
	Color         string   `json:"color,omitempty"`
	Opacity       *uint16  `json:"opacity_q16,omitempty"`
	OffsetX       float32  `json:"offset_x_px,omitempty"`
	OffsetY       float32  `json:"offset_y_px,omitempty"`
	BlurRadius    float32  `json:"blur_radius_px,omitempty"`
	Spread        float32  `json:"spread_px,omitempty"`
	Threshold     float64  `json:"threshold,omitempty"`
	Angle         float64  `json:"angle_degrees,omitempty"`
	CenterX       *float64 `json:"center_x,omitempty"`
	CenterY       *float64 `json:"center_y,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	Strength      float64  `json:"strength,omitempty"`
	Sides         int      `json:"sides,omitempty"`
	HighlightGain float64  `json:"highlight_gain,omitempty"`
	Seed          uint32   `json:"seed,omitempty"`
	Decay         float64  `json:"decay,omitempty"`
	Invert        bool     `json:"invert,omitempty"`
}

func (e LayerEffect) opacity() uint16 {
	if e.Opacity == nil {
		return 65535
	}
	return *e.Opacity
}

func effectRequiresColor(kind string) bool {
	switch kind {
	case EffectDropShadow, EffectOuterGlow, EffectOutline, EffectInnerShadow, EffectInnerGlow:
		return true
	default:
		return false
	}
}

// Clone returns a deep copy of LayerEffect.
func (e *LayerEffect) Clone() *LayerEffect {
	if e == nil {
		return nil
	}
	cp := *e
	if e.Opacity != nil {
		v := *e.Opacity
		cp.Opacity = &v
	}
	if e.CenterX != nil {
		v := *e.CenterX
		cp.CenterX = &v
	}
	if e.CenterY != nil {
		v := *e.CenterY
		cp.CenterY = &v
	}
	return &cp
}

func float64PtrEqual(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Equal reports whether two LayerEffect values are identical.
func (e *LayerEffect) Equal(other *LayerEffect) bool {
	if e == nil || other == nil {
		return e == other
	}
	return e.Kind == other.Kind &&
		e.Color == other.Color &&
		e.opacity() == other.opacity() &&
		e.OffsetX == other.OffsetX &&
		e.OffsetY == other.OffsetY &&
		e.BlurRadius == other.BlurRadius &&
		e.Spread == other.Spread &&
		e.Threshold == other.Threshold &&
		e.Angle == other.Angle &&
		float64PtrEqual(e.CenterX, other.CenterX) &&
		float64PtrEqual(e.CenterY, other.CenterY) &&
		e.Mode == other.Mode &&
		e.Strength == other.Strength &&
		e.Sides == other.Sides &&
		e.HighlightGain == other.HighlightGain &&
		e.Seed == other.Seed &&
		e.Decay == other.Decay &&
		e.Invert == other.Invert
}

// Validate checks effect kind, color, offsets, blur radius, spread, and v0.4.25/v0.4.37 effect parameters.
func (e LayerEffect) Validate() error {
	switch e.Kind {
	case EffectDropShadow, EffectOuterGlow, EffectOutline,
		EffectInnerShadow, EffectInnerGlow, EffectBloom, EffectLightWrap,
		EffectMotionBlur, EffectRadialBlur, EffectChromaticAberration, EffectWetEdge,
		EffectGodRays, EffectBokehBlur, EffectVignette, EffectFilmGrain, EffectHalftoneRamp:
	default:
		return fmt.Errorf("unsupported layer effect kind %q", e.Kind)
	}
	if effectRequiresColor(e.Kind) || e.Color != "" {
		if _, err := parseColor(e.Color); err != nil {
			return fmt.Errorf("layer effect color: %w", err)
		}
	}
	if err := ValidateBlurRadius(e.BlurRadius); err != nil {
		return fmt.Errorf("layer effect: %w", err)
	}
	if math.IsNaN(float64(e.Spread)) || math.IsInf(float64(e.Spread), 0) || e.Spread < 0 || e.Spread > MaxEffectSpread {
		return fmt.Errorf("layer effect spread_px must be in [0, %d]", MaxEffectSpread)
	}
	if !finiteCoord(float64(e.OffsetX)) || !finiteCoord(float64(e.OffsetY)) {
		return fmt.Errorf("layer effect offsets out of range")
	}
	if math.IsNaN(e.Threshold) || math.IsInf(e.Threshold, 0) || e.Threshold < 0 || e.Threshold > 1 {
		return fmt.Errorf("layer effect threshold must be in [0, 1]")
	}
	if math.IsNaN(e.Angle) || math.IsInf(e.Angle, 0) || e.Angle < -360 || e.Angle > 360 {
		return fmt.Errorf("layer effect angle_degrees must be in [-360, 360]")
	}
	if e.CenterX != nil && !finiteCoord(*e.CenterX) {
		return fmt.Errorf("layer effect center_x out of range")
	}
	if e.CenterY != nil && !finiteCoord(*e.CenterY) {
		return fmt.Errorf("layer effect center_y out of range")
	}
	if math.IsNaN(e.Strength) || math.IsInf(e.Strength, 0) || e.Strength < 0 || e.Strength > 1 {
		return fmt.Errorf("layer effect strength must be in [0, 1]")
	}
	if e.Sides != 0 && (e.Sides < 5 || e.Sides > 8) {
		return fmt.Errorf("layer effect sides must be 0 or in [5, 8]")
	}
	if math.IsNaN(e.HighlightGain) || math.IsInf(e.HighlightGain, 0) || e.HighlightGain < 0 || e.HighlightGain > 8 {
		return fmt.Errorf("layer effect highlight_gain must be in [0, 8]")
	}
	if math.IsNaN(e.Decay) || math.IsInf(e.Decay, 0) || (e.Decay != 0 && (e.Decay < 0.5 || e.Decay > 0.99)) {
		return fmt.Errorf("layer effect decay must be in [0.5, 0.99]")
	}
	switch e.Kind {
	case EffectRadialBlur:
		switch e.Mode {
		case "", "zoom", "spin":
		default:
			return fmt.Errorf("radial-blur mode must be \"zoom\" or \"spin\", got %q", e.Mode)
		}
	case EffectChromaticAberration:
		switch e.Mode {
		case "", "radial", "linear":
		default:
			return fmt.Errorf("chromatic-aberration mode must be \"radial\" or \"linear\", got %q", e.Mode)
		}
	case EffectGodRays:
		switch e.Mode {
		case "", "bright", "emit", "occlude":
		default:
			return fmt.Errorf("god-rays mode must be \"bright\", \"emit\", or \"occlude\", got %q", e.Mode)
		}
	case EffectFilmGrain:
		switch e.Mode {
		case "", "mono", "color":
		default:
			return fmt.Errorf("film-grain mode must be \"mono\" or \"color\", got %q", e.Mode)
		}
		if e.Spread != 0 && (e.Spread < 1 || e.Spread > 8) {
			return fmt.Errorf("film-grain spread_px must be in [1, 8]")
		}
	case EffectHalftoneRamp:
		switch e.Mode {
		case "", "dots", "lines", "diamonds":
		default:
			return fmt.Errorf("halftone-ramp mode must be \"dots\", \"lines\", or \"diamonds\", got %q", e.Mode)
		}
		if e.Spread != 0 && (e.Spread < 2 || e.Spread > MaxEffectSpread) {
			return fmt.Errorf("halftone-ramp spread_px must be in [2, %d]", MaxEffectSpread)
		}
	default:
		if e.Mode != "" {
			return fmt.Errorf("layer effect %q does not support mode %q", e.Kind, e.Mode)
		}
	}
	return nil
}

// ResolvePalette returns a copy of e with "$token" color expanded against palette.
func (e LayerEffect) ResolvePalette(palette map[string]string) (LayerEffect, error) {
	out := *e.Clone()
	if e.Color == "" && !effectRequiresColor(e.Kind) {
		return out, nil
	}
	resolved, err := resolvePaletteColor(palette, e.Color)
	if err != nil {
		return LayerEffect{}, fmt.Errorf("layer effect color: %w", err)
	}
	out.Color = resolved
	return out, nil
}

// dilateAlpha16 applies a deterministic circular max filter of the given pixel radius.
func dilateAlpha16(src []uint32, width, height int, radius int) []uint32 {
	if radius <= 0 || width <= 0 || height <= 0 {
		return src
	}
	minX, minY, maxX, maxY := width, height, 0, 0
	for y := range height {
		row := src[y*width : (y+1)*width]
		for x, v := range row {
			if v != 0 {
				minX = min(minX, x)
				maxX = max(maxX, x+1)
				minY = min(minY, y)
				maxY = max(maxY, y+1)
			}
		}
	}
	if minX >= maxX || minY >= maxY {
		return make([]uint32, width*height)
	}
	type offset struct{ dx, dy int }
	r2 := radius * radius
	offsets := make([]offset, 0, (2*radius+1)*(2*radius+1))
	for dy := -radius; dy <= radius; dy++ {
		for dx := -radius; dx <= radius; dx++ {
			if dx*dx+dy*dy <= r2 {
				offsets = append(offsets, offset{dx, dy})
			}
		}
	}
	outMinX := max(0, minX-radius)
	outMaxX := min(width, maxX+radius)
	outMinY := max(0, minY-radius)
	outMaxY := min(height, maxY+radius)
	out := make([]uint32, width*height)
	parallelRows(outMinY, outMaxY, (outMaxX-outMinX)*len(offsets), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := outMinX; x < outMaxX; x++ {
				var best uint32
				for _, o := range offsets {
					sx, sy := x+o.dx, y+o.dy
					if sx < minX || sx >= maxX || sy < minY || sy >= maxY {
						continue
					}
					if v := src[sy*width+sx]; v > best {
						best = v
						if best == 65535 {
							break
						}
					}
				}
				out[y*width+x] = best
			}
		}
	})
	return out
}

func shiftAlpha16(src []uint32, width, height, dx, dy int) []uint32 {
	if dx == 0 && dy == 0 {
		return src
	}
	out := make([]uint32, width*height)
	for y := range height {
		sy := y - dy
		if sy < 0 || sy >= height {
			continue
		}
		srcRow := src[sy*width : (sy+1)*width]
		dstRow := out[y*width : (y+1)*width]
		for x := range width {
			sx := x - dx
			if sx < 0 || sx >= width {
				continue
			}
			dstRow[x] = srcRow[sx]
		}
	}
	return out
}

// ApplyEffectsToBuffer renders effects on src and returns a new premultiplied RGBA64 image.
// Delegates to ApplyEffectsToBufferWithUnderneath with underneath = nil.
func ApplyEffectsToBuffer(ctx context.Context, src *image.RGBA64, effects []LayerEffect, scale int) (*image.RGBA64, error) {
	return ApplyEffectsToBufferWithUnderneath(ctx, src, nil, effects, scale)
}
