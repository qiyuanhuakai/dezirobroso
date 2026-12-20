package pilot

import (
	"fmt"
	"image"
	"image/color"
	"math"
)

const (
	BlendNormal     = "normal"
	BlendMultiply   = "multiply"
	BlendScreen     = "screen"
	BlendOverlay    = "overlay"
	BlendSoftLight  = "soft-light"
	BlendHardLight  = "hard-light"
	BlendAdd        = "add"
	BlendDarken     = "darken"
	BlendLighten    = "lighten"
	BlendColorDodge = "color-dodge"
	BlendColorBurn  = "color-burn"
	BlendErase      = "erase"
	BlendHue        = "hue"
	BlendSaturation = "saturation"
	BlendColor      = "color"
	BlendLuminosity = "luminosity"
)

// ValidateBlendMode checks whether mode is empty or one of the supported blend modes.
func ValidateBlendMode(mode string) error {
	switch mode {
	case "", BlendNormal, BlendMultiply, BlendScreen, BlendOverlay,
		BlendSoftLight, BlendHardLight, BlendAdd, BlendDarken, BlendLighten,
		BlendColorDodge, BlendColorBurn, BlendErase,
		BlendHue, BlendSaturation, BlendColor, BlendLuminosity:
		return nil
	default:
		return fmt.Errorf("unsupported blend mode %q", mode)
	}
}

func isNormalBlend(mode string) bool {
	return mode == "" || mode == BlendNormal
}

func isNonSeparableBlend(mode string) bool {
	switch mode {
	case BlendHue, BlendSaturation, BlendColor, BlendLuminosity:
		return true
	default:
		return false
	}
}

// oraCompositeOp maps a Dezirobroso blend mode to an OpenRaster SVG 1.2 composite-op.
func oraCompositeOp(mode string) string {
	switch mode {
	case "", BlendNormal:
		return "svg:src-over"
	case BlendMultiply:
		return "svg:multiply"
	case BlendScreen:
		return "svg:screen"
	case BlendOverlay:
		return "svg:overlay"
	case BlendSoftLight:
		return "svg:soft-light"
	case BlendHardLight:
		return "svg:hard-light"
	case BlendAdd:
		return "svg:plus"
	case BlendDarken:
		return "svg:darken"
	case BlendLighten:
		return "svg:lighten"
	case BlendColorDodge:
		return "svg:color-dodge"
	case BlendColorBurn:
		return "svg:color-burn"
	case BlendErase:
		return "svg:dst-out"
	case BlendHue:
		return "svg:hue"
	case BlendSaturation:
		return "svg:saturation"
	case BlendColor:
		return "svg:color"
	case BlendLuminosity:
		return "svg:luminosity"
	default:
		return "svg:src-over"
	}
}

// psdBlendKey maps a Dezirobroso blend mode to the 4-byte Adobe PSD blend key.
func psdBlendKey(mode string) string {
	switch mode {
	case "", BlendNormal:
		return "norm"
	case BlendMultiply:
		return "mul "
	case BlendScreen:
		return "scrn"
	case BlendOverlay:
		return "over"
	case BlendSoftLight:
		return "sLit"
	case BlendHardLight:
		return "hLit"
	case BlendAdd:
		return "lddg"
	case BlendDarken:
		return "dark"
	case BlendLighten:
		return "lite"
	case BlendColorDodge:
		return "div "
	case BlendColorBurn:
		return "idiv"
	case BlendHue:
		return "hue "
	case BlendSaturation:
		return "sat "
	case BlendColor:
		return "colr"
	case BlendLuminosity:
		return "lum "
	default:
		return "norm"
	}
}

// svgMixBlendMode maps a Dezirobroso blend mode to CSS mix-blend-mode.
func svgMixBlendMode(mode string) string {
	switch mode {
	case "", BlendNormal, BlendErase:
		return ""
	case BlendAdd:
		return "plus-lighter"
	default:
		return mode
	}
}

// blendPixelMode composites straight 16-bit source (r, g, b) with alpha a onto premultiplied dst.
// When mode is "" or "normal", it uses the exact legacy blendPixel arithmetic.
func blendPixelMode(dst *image.RGBA64, x, y int, r, g, b, a uint16, mode string) {
	if a == 0 {
		return
	}
	if isNormalBlend(mode) {
		blendPixel(dst, x, y, r, g, b, a)
		return
	}
	if mode == BlendErase {
		p := dst.RGBA64At(x, y)
		if p.A == 0 {
			return
		}
		inv := 65535 - a
		dst.SetRGBA64(x, y, color.RGBA64{
			R: mul16(p.R, inv),
			G: mul16(p.G, inv),
			B: mul16(p.B, inv),
			A: mul16(p.A, inv),
		})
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

	const inv65535 = 1.0 / 65535.0
	as := float64(a) * inv65535
	ab := float64(p.A) * inv65535
	ao := as + ab*(1.0-as)

	invPA := 1.0 / float64(p.A)
	br := min(1.0, float64(p.R)*invPA)
	bg := min(1.0, float64(p.G)*invPA)
	bb := min(1.0, float64(p.B)*invPA)

	sr := float64(r) * inv65535
	sg := float64(g) * inv65535
	sb := float64(b) * inv65535

	var mr, mg, mb float64
	if isNonSeparableBlend(mode) {
		mr, mg, mb = blendNonSeparable(br, bg, bb, sr, sg, sb, mode)
	} else {
		mr = blendChannel(br, sr, mode)
		mg = blendChannel(bg, sg, mode)
		mb = blendChannel(bb, sb, mode)
	}

	// W3C Compositing and Blending Level 1 (premultiplied):
	// co = as*(1-ab)*Cs + as*ab*B(Cb, Cs) + (1-as)*ab*Cb
	oneMinusAb := 1.0 - ab
	oneMinusAs := 1.0 - as
	asAb := as * ab
	asOneMinusAb := as * oneMinusAb

	outR := asOneMinusAb*sr + asAb*mr + oneMinusAs*(float64(p.R)*inv65535)
	outG := asOneMinusAb*sg + asAb*mg + oneMinusAs*(float64(p.G)*inv65535)
	outB := asOneMinusAb*sb + asAb*mb + oneMinusAs*(float64(p.B)*inv65535)

	aOut := clampU16Float(ao * 65535.0)
	rOut := min(aOut, clampU16Float(outR*65535.0))
	gOut := min(aOut, clampU16Float(outG*65535.0))
	bOut := min(aOut, clampU16Float(outB*65535.0))

	dst.SetRGBA64(x, y, color.RGBA64{R: rOut, G: gOut, B: bOut, A: aOut})
}

func blendChannel(cb, cs float64, mode string) float64 {
	switch mode {
	case BlendMultiply:
		return cb * cs
	case BlendScreen:
		return cb + cs - cb*cs
	case BlendOverlay:
		if cb <= 0.5 {
			return 2 * cb * cs
		}
		return 1 - 2*(1-cb)*(1-cs)
	case BlendHardLight:
		if cs <= 0.5 {
			return 2 * cb * cs
		}
		return 1 - 2*(1-cb)*(1-cs)
	case BlendSoftLight:
		if cs <= 0.5 {
			return cb - (1-2*cs)*cb*(1-cb)
		}
		var d float64
		if cb <= 0.25 {
			d = ((16*cb-12)*cb + 4) * cb
		} else {
			d = math.Sqrt(cb)
		}
		return cb + (2*cs-1)*(d-cb)
	case BlendAdd:
		return min(1.0, cb+cs)
	case BlendDarken:
		return min(cb, cs)
	case BlendLighten:
		return max(cb, cs)
	case BlendColorDodge:
		if cb <= 0 {
			return 0
		}
		if cs >= 1 {
			return 1
		}
		return min(1.0, cb/(1-cs))
	case BlendColorBurn:
		if cb >= 1 {
			return 1
		}
		if cs <= 0 {
			return 0
		}
		return 1 - min(1.0, (1-cb)/cs)
	default:
		return cs
	}
}

// W3C Compositing and Blending Level 1 Section 10.2 non-separable blend primitives.
func w3cLum(r, g, b float64) float64 {
	return 0.3*r + 0.59*g + 0.11*b
}

func w3cClipColor(r, g, b float64) (float64, float64, float64) {
	l := w3cLum(r, g, b)
	n := min(r, g, b)
	x := max(r, g, b)
	if n < 0 {
		if d := l - n; d > 0 {
			f := l / d
			r = l + (r-l)*f
			g = l + (g-l)*f
			b = l + (b-l)*f
		}
	}
	if x > 1 {
		if d := x - l; d > 0 {
			f := (1.0 - l) / d
			r = l + (r-l)*f
			g = l + (g-l)*f
			b = l + (b-l)*f
		}
	}
	return r, g, b
}

func w3cSetLum(r, g, b, l float64) (float64, float64, float64) {
	d := l - w3cLum(r, g, b)
	return w3cClipColor(r+d, g+d, b+d)
}

func w3cSat(r, g, b float64) float64 {
	return max(r, g, b) - min(r, g, b)
}

func w3cSetSat(r, g, b, s float64) (float64, float64, float64) {
	c := [3]float64{r, g, b}
	iMin, iMid, iMax := 0, 1, 2
	if c[iMin] > c[iMid] {
		iMin, iMid = iMid, iMin
	}
	if c[iMid] > c[iMax] {
		iMid, iMax = iMax, iMid
	}
	if c[iMin] > c[iMid] {
		iMin, iMid = iMid, iMin
	}
	if c[iMax] > c[iMin] {
		c[iMid] = ((c[iMid] - c[iMin]) * s) / (c[iMax] - c[iMin])
		c[iMax] = s
	} else {
		c[iMid] = 0
		c[iMax] = 0
	}
	c[iMin] = 0
	return c[0], c[1], c[2]
}

// blendNonSeparable computes W3C Compositing & Blending Level 1 B(Cb, Cs) for
// hue, saturation, color, and luminosity blend modes.
func blendNonSeparable(br, bg, bb, sr, sg, sb float64, mode string) (float64, float64, float64) {
	switch mode {
	case BlendHue:
		r, g, b := w3cSetSat(sr, sg, sb, w3cSat(br, bg, bb))
		return w3cSetLum(r, g, b, w3cLum(br, bg, bb))
	case BlendSaturation:
		r, g, b := w3cSetSat(br, bg, bb, w3cSat(sr, sg, sb))
		return w3cSetLum(r, g, b, w3cLum(br, bg, bb))
	case BlendColor:
		return w3cSetLum(sr, sg, sb, w3cLum(br, bg, bb))
	case BlendLuminosity:
		return w3cSetLum(br, bg, bb, w3cLum(sr, sg, sb))
	default:
		return sr, sg, sb
	}
}

// compositeOffscreenLayer composites a premultiplied offscreen layer buffer onto dst,
// applying layer opacity, blend mode, and optional clip-to-below alpha mask.
func compositeOffscreenLayer(dst, src *image.RGBA64, opacity uint16, mode string, clipBelow *image.RGBA64) {
	if src == nil {
		return
	}
	compositeOffscreenLayerIn(dst, src, src.Bounds(), opacity, mode, clipBelow)
}

// compositeOffscreenLayerIn is compositeOffscreenLayer restricted to srcBounds,
// which must contain every non-zero pixel of src. Each destination pixel only
// depends on itself and read-only inputs, so row bands run in parallel with
// bit-identical results.
func compositeOffscreenLayerIn(dst, src *image.RGBA64, srcBounds image.Rectangle, opacity uint16, mode string, clipBelow *image.RGBA64) {
	compositeOffscreenLayerInSpace(dst, src, srcBounds, opacity, mode, "", clipBelow)
}

// compositeOffscreenLayerInSpace composites a premultiplied offscreen buffer onto dst
// in the requested working color space ("", "srgb", "linear", "oklab").
func compositeOffscreenLayerInSpace(dst, src *image.RGBA64, srcBounds image.Rectangle, opacity uint16, mode, colorSpace string, clipBelow *image.RGBA64) {
	if opacity == 0 || src == nil {
		return
	}
	bounds := dst.Bounds().Intersect(src.Bounds()).Intersect(srcBounds)
	if clipBelow != nil {
		bounds = bounds.Intersect(clipBelow.Bounds())
	}
	if bounds.Empty() {
		return
	}
	useSpace := colorSpace != "" && colorSpace != ColorSpaceSRGB && mode != BlendErase
	parallelRows(bounds.Min.Y, bounds.Max.Y, bounds.Dx()*4, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := src.PixOffset(bounds.Min.X, y)
			row := src.Pix[off : off+8*bounds.Dx()]
			var clipRow []byte
			if clipBelow != nil {
				coff := clipBelow.PixOffset(bounds.Min.X, y)
				clipRow = clipBelow.Pix[coff : coff+8*bounds.Dx()]
			}
			for i := range bounds.Dx() {
				p := row[8*i : 8*i+8 : 8*i+8]
				spA := uint16(p[6])<<8 | uint16(p[7])
				if spA == 0 {
					continue
				}
				sa := spA
				if opacity != 65535 {
					sa = mul16(sa, opacity)
				}
				if clipRow != nil {
					ba := uint16(clipRow[8*i+6])<<8 | uint16(clipRow[8*i+7])
					if ba == 0 {
						continue
					}
					sa = mul16(sa, ba)
				}
				if sa == 0 {
					continue
				}
				// Unpremultiply src to straight 16-bit RGB.
				a32 := uint32(spA)
				sr := uint16(min(65535, ((uint32(p[0])<<8|uint32(p[1]))*65535+a32/2)/a32))
				sg := uint16(min(65535, ((uint32(p[2])<<8|uint32(p[3]))*65535+a32/2)/a32))
				sb := uint16(min(65535, ((uint32(p[4])<<8|uint32(p[5]))*65535+a32/2)/a32))
				if useSpace {
					BlendPixelInSpace(dst, bounds.Min.X+i, y, sr, sg, sb, sa, mode, colorSpace)
				} else {
					blendPixelMode(dst, bounds.Min.X+i, y, sr, sg, sb, sa, mode)
				}
			}
		}
	})
}

// compositeOffscreenLayerMaskedInSpace composites a premultiplied offscreen buffer onto dst
// with an optional Alpha16 clip mask, opacity, blend mode, and working color space.
func compositeOffscreenLayerMaskedInSpace(dst, src *image.RGBA64, srcBounds image.Rectangle, opacity uint16, mode, colorSpace string, clip *image.Alpha16) {
	if opacity == 0 || src == nil {
		return
	}
	bounds := dst.Bounds().Intersect(src.Bounds()).Intersect(srcBounds)
	if clip != nil {
		bounds = bounds.Intersect(clip.Rect)
	}
	if bounds.Empty() {
		return
	}
	useSpace := colorSpace != "" && colorSpace != ColorSpaceSRGB && mode != BlendErase
	parallelRows(bounds.Min.Y, bounds.Max.Y, bounds.Dx()*4, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := src.PixOffset(bounds.Min.X, y)
			row := src.Pix[off : off+8*bounds.Dx()]
			var clipRow []byte
			if clip != nil {
				coff := clip.PixOffset(bounds.Min.X, y)
				clipRow = clip.Pix[coff : coff+2*bounds.Dx()]
			}
			for i := range bounds.Dx() {
				p := row[8*i : 8*i+8 : 8*i+8]
				spA := uint16(p[6])<<8 | uint16(p[7])
				if spA == 0 {
					continue
				}
				sa := spA
				if opacity != 65535 {
					sa = mul16(sa, opacity)
				}
				if clipRow != nil {
					ca := uint16(clipRow[2*i])<<8 | uint16(clipRow[2*i+1])
					if ca == 0 {
						continue
					}
					sa = mul16(sa, ca)
				}
				if sa == 0 {
					continue
				}
				a32 := uint32(spA)
				sr := uint16(min(65535, ((uint32(p[0])<<8|uint32(p[1]))*65535+a32/2)/a32))
				sg := uint16(min(65535, ((uint32(p[2])<<8|uint32(p[3]))*65535+a32/2)/a32))
				sb := uint16(min(65535, ((uint32(p[4])<<8|uint32(p[5]))*65535+a32/2)/a32))
				if useSpace {
					BlendPixelInSpace(dst, bounds.Min.X+i, y, sr, sg, sb, sa, mode, colorSpace)
				} else {
					blendPixelMode(dst, bounds.Min.X+i, y, sr, sg, sb, sa, mode)
				}
			}
		}
	})
}

// rgba64HasPixels reports whether img has any pixel with non-zero alpha.
func rgba64HasPixels(img *image.RGBA64) bool {
	if img == nil {
		return false
	}
	pix := img.Pix
	for i := 6; i < len(pix); i += 8 {
		if pix[i] != 0 || pix[i+1] != 0 {
			return true
		}
	}
	return false
}

// applyLayerOpacityRGBA64 scales all premultiplied channels of img by opacity in place.
func applyLayerOpacityRGBA64(img *image.RGBA64, opacity uint16) {
	if img == nil {
		return
	}
	applyLayerOpacityRGBA64In(img, img.Bounds(), opacity)
}

// applyLayerOpacityRGBA64In is applyLayerOpacityRGBA64 restricted to bounds,
// which must contain every non-zero pixel.
func applyLayerOpacityRGBA64In(img *image.RGBA64, bounds image.Rectangle, opacity uint16) {
	if opacity == 65535 || img == nil {
		return
	}
	if opacity == 0 {
		clear(img.Pix)
		return
	}
	bounds = bounds.Intersect(img.Bounds())
	parallelRows(bounds.Min.Y, bounds.Max.Y, bounds.Dx(), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := img.PixOffset(bounds.Min.X, y)
			row := img.Pix[off : off+8*bounds.Dx()]
			for i := 0; i < len(row); i += 8 {
				p := row[i : i+8 : i+8]
				pa := uint16(p[6])<<8 | uint16(p[7])
				if pa == 0 {
					continue
				}
				a := mul16(pa, opacity)
				r := min(a, mul16(uint16(p[0])<<8|uint16(p[1]), opacity))
				g := min(a, mul16(uint16(p[2])<<8|uint16(p[3]), opacity))
				b := min(a, mul16(uint16(p[4])<<8|uint16(p[5]), opacity))
				p[0], p[1] = uint8(r>>8), uint8(r)
				p[2], p[3] = uint8(g>>8), uint8(g)
				p[4], p[5] = uint8(b>>8), uint8(b)
				p[6], p[7] = uint8(a>>8), uint8(a)
			}
		}
	})
}
