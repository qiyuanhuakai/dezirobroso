package pilot

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
)

const (
	ColorSpaceSRGB   = "srgb"
	ColorSpaceLinear = "linear"
	ColorSpaceOKLab  = "oklab"

	EffectDropShadow = "drop-shadow"
	EffectOuterGlow  = "outer-glow"
	EffectOutline    = "outline"
	MaxLayerEffects  = 8
	MaxEffectSpread  = 64
)

// ValidateColorSpace checks whether cs is empty or one of the supported color spaces.
func ValidateColorSpace(cs string) error {
	switch cs {
	case "", ColorSpaceSRGB, ColorSpaceLinear, ColorSpaceOKLab:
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
	} else {
		mr := blendChannel(blR, slR, mode)
		mg := blendChannel(blG, slG, mode)
		mb := blendChannel(blB, slB, mode)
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

// ColorAdjust specifies deterministic per-pixel color grading adjustments.
type ColorAdjust struct {
	HueShift    float64 `json:"hue_deg,omitempty"`
	Saturation  float64 `json:"saturation,omitempty"`
	Lightness   float64 `json:"lightness,omitempty"`
	Contrast    float64 `json:"contrast,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
}

// Clone returns a deep copy of ColorAdjust.
func (c *ColorAdjust) Clone() *ColorAdjust {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

// Equal reports whether two ColorAdjust values are identical.
func (c *ColorAdjust) Equal(other *ColorAdjust) bool {
	if c == nil || other == nil {
		return c == other
	}
	return *c == *other
}

// IsZero reports whether ColorAdjust performs no change.
func (c *ColorAdjust) IsZero() bool {
	return c == nil || (c.HueShift == 0 && c.Saturation == 0 && c.Lightness == 0 && c.Contrast == 0 && c.Temperature == 0)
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

// ApplyRGBA64 applies color grading in place to a premultiplied RGBA64 image buffer.
func (c *ColorAdjust) ApplyRGBA64(img *image.RGBA64) {
	if img == nil || c.IsZero() {
		return
	}
	b := img.Bounds()
	if b.Empty() {
		return
	}
	hueDelta := c.HueShift / 360.0
	satScale := 1.0 + c.Saturation
	lightShift := c.Lightness
	contrastFactor := 1.0 + c.Contrast
	tempShift := c.Temperature * 0.25

	doHSL := c.HueShift != 0 || c.Saturation != 0 || c.Lightness != 0
	doTemp := c.Temperature != 0
	doContrast := c.Contrast != 0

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

// LayerEffect defines a non-destructive drop-shadow, outer-glow, or outline effect.
type LayerEffect struct {
	Kind       string  `json:"kind"`
	Color      string  `json:"color"`
	Opacity    *uint16 `json:"opacity_q16,omitempty"`
	OffsetX    float32 `json:"offset_x_px,omitempty"`
	OffsetY    float32 `json:"offset_y_px,omitempty"`
	BlurRadius float32 `json:"blur_radius_px,omitempty"`
	Spread     float32 `json:"spread_px,omitempty"`
}

func (e LayerEffect) opacity() uint16 {
	if e.Opacity == nil {
		return 65535
	}
	return *e.Opacity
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
	return &cp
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
		e.Spread == other.Spread
}

// Validate checks effect kind, color, offsets, blur radius, and spread.
func (e LayerEffect) Validate() error {
	switch e.Kind {
	case EffectDropShadow, EffectOuterGlow, EffectOutline:
	default:
		return fmt.Errorf("unsupported layer effect kind %q", e.Kind)
	}
	if _, err := parseColor(e.Color); err != nil {
		return fmt.Errorf("layer effect color: %w", err)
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
	return nil
}

// ResolvePalette returns a copy of e with "$token" color expanded against palette.
func (e LayerEffect) ResolvePalette(palette map[string]string) (LayerEffect, error) {
	resolved, err := resolvePaletteColor(palette, e.Color)
	if err != nil {
		return LayerEffect{}, fmt.Errorf("layer effect color: %w", err)
	}
	out := *e.Clone()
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

// ApplyEffectsToBuffer renders effects behind src and returns a new premultiplied RGBA64 image.
func ApplyEffectsToBuffer(ctx context.Context, src *image.RGBA64, effects []LayerEffect, scale int) (*image.RGBA64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if len(effects) > MaxLayerEffects {
		return nil, fmt.Errorf("too many layer effects: %d (max %d)", len(effects), MaxLayerEffects)
	}
	for i, eff := range effects {
		if err := eff.Validate(); err != nil {
			return nil, fmt.Errorf("effect %d: %w", i, err)
		}
	}
	if src == nil {
		return nil, nil
	}
	b := src.Bounds()
	out := image.NewRGBA64(b)
	if len(effects) == 0 || b.Empty() {
		copy(out.Pix, src.Pix)
		return out, nil
	}

	w, h := b.Dx(), b.Dy()
	sc := max(1, scale)
	scf := float64(sc)

	baseAlpha := make([]uint32, w*h)
	for y := range h {
		off := src.PixOffset(b.Min.X, b.Min.Y+y)
		row := src.Pix[off : off+8*w]
		aRow := baseAlpha[y*w : (y+1)*w]
		for x := range w {
			aRow[x] = uint32(row[8*x+6])<<8 | uint32(row[8*x+7])
		}
	}

	for _, eff := range effects {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		rgb, err := parseColor(eff.Color)
		if err != nil {
			return nil, err
		}
		er := uint16(rgb>>16) * 257
		eg := uint16(rgb>>8&255) * 257
		eb := uint16(rgb&255) * 257
		eop := eff.opacity()
		if eop == 0 {
			continue
		}

		alpha := baseAlpha
		dx := int(math.Round(float64(eff.OffsetX) * scf))
		dy := int(math.Round(float64(eff.OffsetY) * scf))
		if dx != 0 || dy != 0 {
			alpha = shiftAlpha16(alpha, w, h, dx, dy)
		}
		spreadPx := int(math.Round(float64(eff.Spread) * scf))
		if spreadPx > 0 {
			alpha = dilateAlpha16(alpha, w, h, spreadPx)
		}
		if eff.BlurRadius > 0 {
			alpha = blurCoverage16(alpha, w, h, float64(eff.BlurRadius)*scf)
		}

		parallelRows(0, h, w, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				aRow := alpha[y*w : (y+1)*w]
				for x := range w {
					cov := aRow[x]
					if cov == 0 {
						continue
					}
					a := mul16(uint16(min(65535, cov)), eop)
					if a == 0 {
						continue
					}
					blendPixel(out, b.Min.X+x, b.Min.Y+y, er, eg, eb, a)
				}
			}
		})
	}

	// Composite original src on top of all effect layers.
	parallelRows(b.Min.Y, b.Max.Y, w, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			sOff := src.PixOffset(b.Min.X, y)
			sRow := src.Pix[sOff : sOff+8*w]
			dOff := out.PixOffset(b.Min.X, y)
			dRow := out.Pix[dOff : dOff+8*w]
			for i := 0; i < 8*w; i += 8 {
				sp := sRow[i : i+8 : i+8]
				sa := uint16(sp[6])<<8 | uint16(sp[7])
				if sa == 0 {
					continue
				}
				dp := dRow[i : i+8 : i+8]
				if sa == 65535 {
					copy(dp, sp)
					continue
				}
				inv := 65535 - sa
				sr := uint16(sp[0])<<8 | uint16(sp[1])
				sg := uint16(sp[2])<<8 | uint16(sp[3])
				sb := uint16(sp[4])<<8 | uint16(sp[5])
				dr := uint16(dp[0])<<8 | uint16(dp[1])
				dg := uint16(dp[2])<<8 | uint16(dp[3])
				db := uint16(dp[4])<<8 | uint16(dp[5])
				da := uint16(dp[6])<<8 | uint16(dp[7])
				aOut := sa + mul16(da, inv)
				rOut := min(aOut, sr+mul16(dr, inv))
				gOut := min(aOut, sg+mul16(dg, inv))
				bOut := min(aOut, sb+mul16(db, inv))
				dp[0], dp[1] = uint8(rOut>>8), uint8(rOut)
				dp[2], dp[3] = uint8(gOut>>8), uint8(gOut)
				dp[4], dp[5] = uint8(bOut>>8), uint8(bOut)
				dp[6], dp[7] = uint8(aOut>>8), uint8(aOut)
			}
		}
	})
	return out, nil
}
