package pilot

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// Layer blend codes in the public ASE file specification.
type aseBlendMode uint16

const (
	aseNormal aseBlendMode = iota
	aseMultiply
	aseScreen
	aseOverlay
	aseDarken
	aseLighten
	aseColorDodge
	aseColorBurn
	aseHardLight
	aseSoftLight
	aseDifference
	aseExclusion
	aseHue
	aseSaturation
	aseColor
	aseLuminosity
	aseAddition
	aseSubtract
	aseDivide
)

func drawPixelCel(dst, src *image.NRGBA, offset image.Point, mode aseBlendMode) {
	bounds := src.Rect.Add(offset)
	if mode == aseNormal {
		draw.Draw(dst, bounds, src, src.Rect.Min, draw.Over)
		return
	}
	bounds = bounds.Intersect(dst.Rect)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			top := src.NRGBAAt(x-offset.X, y-offset.Y)
			if top.A == 0 {
				continue
			}
			bottom := dst.NRGBAAt(x, y)
			dst.SetNRGBA(x, y, blendAsePixel(bottom, top, mode))
		}
	}
}

func blendAsePixel(bottom, top color.NRGBA, mode aseBlendMode) color.NRGBA {
	if bottom.A == 0 {
		return top
	}
	b := [3]int{int(bottom.R), int(bottom.G), int(bottom.B)}
	s := [3]int{int(top.R), int(top.G), int(top.B)}
	mixed := [3]int{}
	if mode >= aseHue && mode <= aseLuminosity {
		mixed = aseBlendChannels(b, s, mode)
	} else {
		for i := range mixed {
			mixed[i] = aseBlendChannel(b[i], s[i], mode)
		}
	}
	sa, ba := int(top.A), int(bottom.A)
	overlap := aseMul255(ba, sa)
	alpha := ba + sa - overlap
	for i := range mixed {
		if sa == 255 && ba == 255 {
			continue
		}
		original := b[i] + (s[i]-b[i])*sa/alpha
		blended := b[i] + (mixed[i]-b[i])*sa/alpha
		// Match Aseprite's default RGBA compositing in partially transparent
		// regions. Use the original source colour as the backdrop disappears.
		// https://github.com/aseprite/aseprite/blob/main/src/doc/blend_funcs.cpp
		partial := original + aseMul255(blended-original, ba)
		mixed[i] = partial + aseMul255(blended-partial, overlap)
	}
	return color.NRGBA{R: byte(mixed[0]), G: byte(mixed[1]), B: byte(mixed[2]), A: byte(alpha)}
}

func aseMul255(a, b int) int {
	product := a * b
	if product < 0 {
		return -((-product + 127) / 255)
	}
	return (product + 127) / 255
}

func aseBlendChannel(b, s int, mode aseBlendMode) int {
	switch mode {
	case aseMultiply:
		return aseMul255(b, s)
	case aseScreen:
		return b + s - aseMul255(b, s)
	case aseOverlay:
		return aseBlendChannel(s, b, aseHardLight)
	case aseDarken:
		return min(b, s)
	case aseLighten:
		return max(b, s)
	case aseColorDodge:
		if b == 0 {
			return 0
		}
		return aseBlendChannel(b, 255-s, aseDivide)
	case aseColorBurn:
		return 255 - aseBlendChannel(255-b, s, aseDivide)
	case aseHardLight:
		if s < 128 {
			return aseMul255(b, 2*s)
		}
		return aseBlendChannel(b, 2*s-255, aseScreen)
	case aseSoftLight:
		base, light := float64(b)/255, float64(s)/255
		if light <= 0.5 {
			return int(math.Round(255 * (base - (1-2*light)*base*(1-base))))
		}
		curve := math.Sqrt(base)
		if base <= 0.25 {
			curve = ((16*base-12)*base + 4) * base
		}
		return int(math.Round(255 * (base + (2*light-1)*(curve-base))))
	case aseDifference:
		return max(b-s, s-b)
	case aseExclusion:
		return b + s - 2*aseMul255(b, s)
	case aseAddition:
		return min(255, b+s)
	case aseSubtract:
		return max(0, b-s)
	case aseDivide:
		if b == 0 {
			return 0
		}
		if b >= s {
			return 255
		}
		return (255*b + s/2) / s
	default:
		return s
	}
}

// The four non-separable blend modes from the W3C compositing model use
// luminance and saturation computed across the RGB channels.
type aseRGB [3]float64

func (c aseRGB) luminance() float64 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func (c aseRGB) saturation() float64 {
	return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2])
}

func (c aseRGB) withSaturation(s float64) aseRGB {
	spread := c.saturation()
	if spread == 0 {
		return aseRGB{}
	}
	lower := min(c[0], c[1], c[2])
	for i := range c {
		c[i] = (c[i] - lower) * s / spread
	}
	return c
}

func (c aseRGB) withLuminance(wanted float64) aseRGB {
	delta := wanted - c.luminance()
	for i := range c {
		c[i] += delta
	}
	lower, upper := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	lum := c.luminance()
	if lower < 0 {
		for i := range c {
			c[i] = lum + (c[i]-lum)*lum/(lum-lower)
		}
	}
	if upper > 1 {
		for i := range c {
			c[i] = lum + (c[i]-lum)*(1-lum)/(upper-lum)
		}
	}
	return c
}

func aseBlendChannels(b, s [3]int, mode aseBlendMode) [3]int {
	var base, top aseRGB
	for i := range b {
		base[i], top[i] = float64(b[i])/255, float64(s[i])/255
	}
	var result aseRGB
	switch mode {
	case aseHue:
		result = top.withSaturation(base.saturation()).withLuminance(base.luminance())
	case aseSaturation:
		result = base.withSaturation(top.saturation()).withLuminance(base.luminance())
	case aseColor:
		result = top.withLuminance(base.luminance())
	case aseLuminosity:
		result = base.withLuminance(top.luminance())
	}
	var channels [3]int
	for i := range channels {
		channels[i] = min(255, max(0, int(255*result[i])))
	}
	return channels
}
