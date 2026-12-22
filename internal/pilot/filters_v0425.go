package pilot

import (
	"context"
	"fmt"
	"image"
	"math"
)

const (
	MaxLineartTintRadius = 64
	defaultTintRadius    = 4.0
	defaultBloomThresh   = 0.72
	defaultBloomStrength = 0.60
	defaultBloomRadius   = 8.0
	defaultWetStrength   = 0.50
	defaultWetRadius     = 3.0
	defaultWrapStrength  = 0.50
	defaultWrapRadius    = 6.0
	defaultChromaShift   = 2.0
)

// LineartTintSpec configures automatic lineart color-tinting by sampling the
// blurred underneath fill buffer.
type LineartTintSpec struct {
	Radius          float32 `json:"sample_radius_px,omitempty"`
	Darken          float64 `json:"darken,omitempty"`
	SaturationBoost float64 `json:"saturation_boost,omitempty"`
	HueShift        float64 `json:"hue_shift_deg,omitempty"`
	Strength        float64 `json:"strength,omitempty"`
}

// Clone returns a deep copy of LineartTintSpec.
func (s *LineartTintSpec) Clone() *LineartTintSpec {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

// Equal reports whether two LineartTintSpec values are identical.
func (s *LineartTintSpec) Equal(other *LineartTintSpec) bool {
	if s == nil || other == nil {
		return s == other
	}
	return *s == *other
}

// IsZero reports whether LineartTintSpec performs no change.
func (s *LineartTintSpec) IsZero() bool {
	return s == nil || s.Strength <= 0
}

// Validate checks that all LineartTintSpec fields are finite and within bounds.
func (s *LineartTintSpec) Validate() error {
	if s == nil {
		return nil
	}
	if math.IsNaN(float64(s.Radius)) || math.IsInf(float64(s.Radius), 0) || s.Radius < 0 || s.Radius > MaxLineartTintRadius {
		return fmt.Errorf("lineart_tint sample_radius_px must be in [0, %d]", MaxLineartTintRadius)
	}
	if math.IsNaN(s.Darken) || math.IsInf(s.Darken, 0) || s.Darken < 0 || s.Darken > 1 {
		return fmt.Errorf("lineart_tint darken must be in [0, 1]")
	}
	if math.IsNaN(s.SaturationBoost) || math.IsInf(s.SaturationBoost, 0) || s.SaturationBoost < -1 || s.SaturationBoost > 1 {
		return fmt.Errorf("lineart_tint saturation_boost must be in [-1, 1]")
	}
	if math.IsNaN(s.HueShift) || math.IsInf(s.HueShift, 0) || s.HueShift < -180 || s.HueShift > 180 {
		return fmt.Errorf("lineart_tint hue_shift_deg must be in [-180, 180]")
	}
	if math.IsNaN(s.Strength) || math.IsInf(s.Strength, 0) || s.Strength < 0 || s.Strength > 1 {
		return fmt.Errorf("lineart_tint strength must be in [0, 1]")
	}
	return nil
}

// boxBlur3PassRGBA64 performs a fast, deterministic O(W*H) 3-pass separable
// integer prefix-sum box blur on premultiplied RGBA64 values (scaled by 256
// internally to eliminate rounding drift) with zero-padding outside bounds.
func boxBlur3PassRGBA64(src *image.RGBA64, b image.Rectangle, radius int) [4][]uint64 {
	w, h := b.Dx(), b.Dy()
	n := w * h
	var cur, tmp [4][]uint64
	for c := range 4 {
		cur[c] = make([]uint64, n)
		tmp[c] = make([]uint64, n)
	}
	parallelRows(0, h, w, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := src.PixOffset(b.Min.X, b.Min.Y+y)
			row := src.Pix[off : off+8*w]
			base := y * w
			for x := range w {
				p := row[8*x : 8*x+8 : 8*x+8]
				a := uint64(uint16(p[6])<<8 | uint16(p[7]))
				if a == 0 {
					continue
				}
				cur[0][base+x] = (uint64(uint16(p[0])<<8|uint16(p[1])) << 8)
				cur[1][base+x] = (uint64(uint16(p[2])<<8|uint16(p[3])) << 8)
				cur[2][base+x] = (uint64(uint16(p[4])<<8|uint16(p[5])) << 8)
				cur[3][base+x] = a << 8
			}
		}
	})
	if radius <= 0 {
		return cur
	}
	div := uint64(2*radius + 1)
	halfDiv := div / 2
	for range 3 {
		// Horizontal prefix-sum pass: cur -> tmp
		parallelRows(0, h, w*4, func(y0, y1 int) {
			prefix := make([]uint64, w+1)
			for c := range 4 {
				srcCh := cur[c]
				dstCh := tmp[c]
				for y := y0; y < y1; y++ {
					base := y * w
					prefix[0] = 0
					var acc uint64
					for x := range w {
						acc += srcCh[base+x]
						prefix[x+1] = acc
					}
					for x := range w {
						lo := max(0, x-radius)
						hi := min(w-1, x+radius)
						dstCh[base+x] = (prefix[hi+1] - prefix[lo] + halfDiv) / div
					}
				}
			}
		})
		// Vertical prefix-sum pass: tmp -> cur (column strips parallelized)
		parallelRows(0, w, h*4, func(x0, x1 int) {
			prefix := make([]uint64, h+1)
			for c := range 4 {
				srcCh := tmp[c]
				dstCh := cur[c]
				for x := x0; x < x1; x++ {
					prefix[0] = 0
					var acc uint64
					for y := range h {
						acc += srcCh[y*w+x]
						prefix[y+1] = acc
					}
					for y := range h {
						lo := max(0, y-radius)
						hi := min(h-1, y+radius)
						dstCh[y*w+x] = (prefix[hi+1] - prefix[lo] + halfDiv) / div
					}
				}
			}
		})
	}
	return cur
}

// ApplyLineartTint tints non-transparent pixels in lineart in place by sampling
// the O(W*H) blurred underneath fill buffer, shifting hue/saturation and
// darkening, and blending by spec.Strength while preserving lineart alpha.
func ApplyLineartTint(ctx context.Context, lineart, underneath *image.RGBA64, spec *LineartTintSpec, scale int) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	if lineart == nil || underneath == nil || spec == nil || spec.Strength <= 0 {
		return nil
	}
	b := lineart.Bounds().Intersect(underneath.Bounds())
	if b.Empty() {
		return nil
	}

	sc := max(1, scale)
	radPx := float64(spec.Radius)
	if radPx == 0 {
		radPx = defaultTintRadius
	}
	// 3-pass box blur with per-pass half-width r covers ~1.5*r*2 smoothly across +/-radPx*sc.
	boxR := max(1, int(math.Round(radPx*float64(sc)*0.5)))
	blurred := boxBlur3PassRGBA64(underneath, b, boxR)

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	w, h := b.Dx(), b.Dy()
	hueDelta := spec.HueShift / 360.0
	satScale := 1.0 + spec.SaturationBoost
	lightScale := 1.0 - spec.Darken
	strength := spec.Strength
	const alphaNormDiv = 65535.0 * 256.0 * 0.05

	parallelRows(0, h, w*4, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := lineart.PixOffset(b.Min.X, b.Min.Y+y)
			row := lineart.Pix[off : off+8*w]
			base := y * w
			for x := range w {
				p := row[8*x : 8*x+8 : 8*x+8]
				la := uint16(p[6])<<8 | uint16(p[7])
				if la == 0 {
					continue
				}
				ua := blurred[3][base+x]
				if ua == 0 {
					continue
				}
				invUA := 1.0 / float64(ua)
				fr := clamp01(float64(blurred[0][base+x]) * invUA)
				fg := clamp01(float64(blurred[1][base+x]) * invUA)
				fb := clamp01(float64(blurred[2][base+x]) * invUA)

				hue, sat, lum := rgbToHSL(fr, fg, fb)
				if hueDelta != 0 {
					hue = math.Mod(hue+hueDelta, 1.0)
					if hue < 0 {
						hue += 1.0
					}
				}
				sat = clamp01(sat * satScale)
				lum = clamp01(lum * lightScale)
				tr, tg, tb := hslToRGB(hue, sat, lum)

				invLA := 1.0 / float64(la)
				lr := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invLA)
				lg := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invLA)
				lb := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invLA)

				covWeight := min(1.0, float64(ua)/alphaNormDiv)
				wMix := strength * covWeight
				outR := lr + wMix*(tr-lr)
				outG := lg + wMix*(tg-lg)
				outB := lb + wMix*(tb-lb)

				af := float64(la)
				r16 := min(la, clampU16Float(outR*af))
				g16 := min(la, clampU16Float(outG*af))
				b16 := min(la, clampU16Float(outB*af))
				p[0], p[1] = uint8(r16>>8), uint8(r16)
				p[2], p[3] = uint8(g16>>8), uint8(g16)
				p[4], p[5] = uint8(b16>>8), uint8(b16)
			}
		}
	})
	return nil
}

// ---------------------------------------------------------------------------
// Effect helpers & ApplyEffectsToBufferWithUnderneath
// ---------------------------------------------------------------------------

func isBehindLayerEffect(kind string) bool {
	switch kind {
	case EffectDropShadow, EffectOuterGlow, EffectOutline:
		return true
	default:
		return false
	}
}

func isInnerSurfaceEffect(kind string) bool {
	switch kind {
	case EffectInnerShadow, EffectInnerGlow, EffectWetEdge, EffectLightWrap:
		return true
	default:
		return false
	}
}

func extractAlpha16(src *image.RGBA64) []uint32 {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	alpha := make([]uint32, w*h)
	for y := range h {
		off := src.PixOffset(b.Min.X, b.Min.Y+y)
		row := src.Pix[off : off+8*w]
		aRow := alpha[y*w : (y+1)*w]
		for x := range w {
			aRow[x] = uint32(row[8*x+6])<<8 | uint32(row[8*x+7])
		}
	}
	return alpha
}

// erodeAlpha16 applies a deterministic circular min filter of the given pixel
// radius (with out-of-bounds treated as 0).
func erodeAlpha16(src []uint32, width, height, radius int) []uint32 {
	if radius <= 0 || width <= 0 || height <= 0 {
		return src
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
	out := make([]uint32, width*height)
	parallelRows(0, height, width*len(offsets), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := range width {
				v0 := src[y*width+x]
				if v0 == 0 {
					continue
				}
				best := v0
				for _, o := range offsets {
					sx, sy := x+o.dx, y+o.dy
					if sx < 0 || sx >= width || sy < 0 || sy >= height {
						best = 0
						break
					}
					if v := src[sy*width+sx]; v < best {
						best = v
						if best == 0 {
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

// sampleBilinearRGBA64 samples premultiplied RGBA64 values at continuous (sx, sy)
// with zero-padding outside img.Bounds().
func sampleBilinearRGBA64(img *image.RGBA64, sx, sy float64) (r, g, b, a float64) {
	bounds := img.Bounds()
	x0 := int(math.Floor(sx))
	y0 := int(math.Floor(sy))
	fx := sx - float64(x0)
	fy := sy - float64(y0)
	x1 := x0 + 1
	y1 := y0 + 1

	w00 := (1.0 - fx) * (1.0 - fy)
	w10 := fx * (1.0 - fy)
	w01 := (1.0 - fx) * fy
	w11 := fx * fy

	addTap := func(x, y int, w float64) {
		if w == 0 || x < bounds.Min.X || x >= bounds.Max.X || y < bounds.Min.Y || y >= bounds.Max.Y {
			return
		}
		off := img.PixOffset(x, y)
		p := img.Pix[off : off+8 : off+8]
		pa := uint16(p[6])<<8 | uint16(p[7])
		if pa == 0 {
			return
		}
		r += float64(uint16(p[0])<<8|uint16(p[1])) * w
		g += float64(uint16(p[2])<<8|uint16(p[3])) * w
		b += float64(uint16(p[4])<<8|uint16(p[5])) * w
		a += float64(pa) * w
	}

	addTap(x0, y0, w00)
	addTap(x1, y0, w10)
	addTap(x0, y1, w01)
	addTap(x1, y1, w11)
	return r, g, b, a
}

// ApplyEffectsToBufferWithUnderneath applies layer effects to src (with optional
// underneath buffer for light-wrap) and returns a new premultiplied RGBA64 image.
func ApplyEffectsToBufferWithUnderneath(ctx context.Context, src, underneath *image.RGBA64, effects []LayerEffect, scale int) (*image.RGBA64, error) {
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
	if len(effects) == 0 || b.Empty() {
		out := image.NewRGBA64(b)
		copy(out.Pix, src.Pix)
		return out, nil
	}

	sc := max(1, scale)
	scf := float64(sc)

	var innerEffects, behindEffects, opticalEffects []LayerEffect
	for _, eff := range effects {
		switch {
		case isInnerSurfaceEffect(eff.Kind):
			innerEffects = append(innerEffects, eff)
		case isBehindLayerEffect(eff.Kind):
			behindEffects = append(behindEffects, eff)
		default:
			opticalEffects = append(opticalEffects, eff)
		}
	}

	// Fast legacy path when only behind-layer effects are present (bit-for-bit identical).
	if len(innerEffects) == 0 && len(opticalEffects) == 0 {
		return applyBehindLayerEffects(ctx, src, behindEffects, scf)
	}

	// Phase 1: Inner-surface effects operate strictly inside src's silhouette alpha.
	fg := image.NewRGBA64(b)
	copy(fg.Pix, src.Pix)
	if len(innerEffects) > 0 {
		baseAlpha := extractAlpha16(fg)
		for _, eff := range innerEffects {
			if ctx != nil {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			switch eff.Kind {
			case EffectInnerShadow, EffectInnerGlow:
				if err := applyInnerShadowOrGlow(fg, baseAlpha, eff, scf); err != nil {
					return nil, err
				}
			case EffectWetEdge:
				if err := applyWetEdge(fg, baseAlpha, eff, scf); err != nil {
					return nil, err
				}
			case EffectLightWrap:
				applyLightWrap(fg, underneath, baseAlpha, eff, scf)
			}
		}
	}

	// Phase 2: Behind-layer effects render behind fg, then composite fg on top.
	cur := fg
	if len(behindEffects) > 0 {
		var err error
		cur, err = applyBehindLayerEffects(ctx, fg, behindEffects, scf)
		if err != nil {
			return nil, err
		}
	}

	// Phase 3: Optical / post-silhouette effects transform or add glow to cur.
	for _, eff := range opticalEffects {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		switch eff.Kind {
		case EffectMotionBlur:
			cur = applyMotionBlur(cur, eff, scf)
		case EffectRadialBlur:
			cur = applyRadialBlur(cur, eff, scf)
		case EffectChromaticAberration:
			cur = applyChromaticAberration(cur, eff, scf)
		case EffectBloom:
			if err := applyBloom(cur, eff, scf); err != nil {
				return nil, err
			}
		case EffectGodRays:
			var err error
			cur, err = applyGodRays(cur, eff, scf)
			if err != nil {
				return nil, err
			}
		case EffectBokehBlur:
			cur = applyBokehBlur(cur, eff, scf)
		case EffectVignette:
			if err := applyVignette(cur, eff, scf); err != nil {
				return nil, err
			}
		case EffectFilmGrain:
			applyFilmGrain(cur, eff, scf)
		case EffectHalftoneRamp:
			if err := applyHalftoneRamp(cur, eff, scf); err != nil {
				return nil, err
			}
		}
	}

	return cur, nil
}

func applyBehindLayerEffects(ctx context.Context, src *image.RGBA64, effects []LayerEffect, scf float64) (*image.RGBA64, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA64(b)
	baseAlpha := extractAlpha16(src)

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

	// Composite src on top of all behind-layer effects.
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

func applyInnerShadowOrGlow(fg *image.RGBA64, baseAlpha []uint32, eff LayerEffect, scf float64) error {
	eop := eff.opacity()
	if eop == 0 {
		return nil
	}
	rgb, err := parseColor(eff.Color)
	if err != nil {
		return err
	}
	er := float64(uint16(rgb>>16)*257) / 65535.0
	eg := float64(uint16(rgb>>8&255)*257) / 65535.0
	eb := float64(uint16(rgb&255)*257) / 65535.0
	opF := float64(eop) / 65535.0

	b := fg.Bounds()
	w, h := b.Dx(), b.Dy()

	// blur(1 - alpha) == 1 - blur(alpha) with zero-padding outside canvas!
	inside := baseAlpha
	spreadPx := int(math.Round(float64(eff.Spread) * scf))
	if spreadPx > 0 {
		inside = erodeAlpha16(inside, w, h, spreadPx)
	}
	dx := int(math.Round(float64(eff.OffsetX) * scf))
	dy := int(math.Round(float64(eff.OffsetY) * scf))
	if dx != 0 || dy != 0 {
		inside = shiftAlpha16(inside, w, h, dx, dy)
	}
	if eff.BlurRadius > 0 {
		inside = blurCoverage16(inside, w, h, float64(eff.BlurRadius)*scf)
	}

	const inv65535 = 1.0 / 65535.0
	parallelRows(0, h, w*2, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := fg.PixOffset(b.Min.X, b.Min.Y+y)
			row := fg.Pix[off : off+8*w]
			inRow := inside[y*w : (y+1)*w]
			for x := range w {
				p := row[8*x : 8*x+8 : 8*x+8]
				sa := uint16(p[6])<<8 | uint16(p[7])
				if sa == 0 {
					continue
				}
				invCov := 65535 - min(uint32(65535), inRow[x])
				if invCov == 0 {
					continue
				}
				s := float64(invCov) * inv65535 * opF
				if s <= 0 {
					continue
				}
				invSA := 1.0 / float64(sa)
				fr := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invSA)
				fgc := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invSA)
				fb := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invSA)

				outR := fr*(1.0-s) + er*s
				outG := fgc*(1.0-s) + eg*s
				outB := fb*(1.0-s) + eb*s

				af := float64(sa)
				r16 := min(sa, clampU16Float(outR*af))
				g16 := min(sa, clampU16Float(outG*af))
				b16 := min(sa, clampU16Float(outB*af))
				p[0], p[1] = uint8(r16>>8), uint8(r16)
				p[2], p[3] = uint8(g16>>8), uint8(g16)
				p[4], p[5] = uint8(b16>>8), uint8(b16)
			}
		}
	})
	return nil
}

func applyWetEdge(fg *image.RGBA64, baseAlpha []uint32, eff LayerEffect, scf float64) error {
	eop := eff.opacity()
	if eop == 0 {
		return nil
	}
	strength := eff.Strength
	if strength == 0 {
		strength = defaultWetStrength
	}
	strength *= float64(eop) / 65535.0
	if strength <= 0 {
		return nil
	}

	hasTint := eff.Color != ""
	var tr, tg, tb float64
	if hasTint {
		rgb, err := parseColor(eff.Color)
		if err != nil {
			return err
		}
		tr = float64(uint16(rgb>>16)*257) / 65535.0
		tg = float64(uint16(rgb>>8&255)*257) / 65535.0
		tb = float64(uint16(rgb&255)*257) / 65535.0
	}

	b := fg.Bounds()
	w, h := b.Dx(), b.Dy()
	blurPx := float64(eff.BlurRadius)
	if blurPx == 0 {
		blurPx = defaultWetRadius
	}
	blurredAlpha := blurCoverage16(baseAlpha, w, h, blurPx*scf)

	const inv65535 = 1.0 / 65535.0
	parallelRows(0, h, w*4, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := fg.PixOffset(b.Min.X, b.Min.Y+y)
			row := fg.Pix[off : off+8*w]
			aRow := baseAlpha[y*w : (y+1)*w]
			bRow := blurredAlpha[y*w : (y+1)*w]
			for x := range w {
				p := row[8*x : 8*x+8 : 8*x+8]
				sa := uint16(p[6])<<8 | uint16(p[7])
				if sa == 0 {
					continue
				}
				srcA := float64(aRow[x]) * inv65535
				blurA := float64(bRow[x]) * inv65535
				edge := srcA - blurA
				if edge <= 1e-6 {
					continue
				}
				band := clamp01(edge*2.0) * strength

				invSA := 1.0 / float64(sa)
				r := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invSA)
				g := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invSA)
				bl := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invSA)

				hue, sat, lum := rgbToHSL(r, g, bl)
				lum = clamp01(lum * (1.0 - 0.35*band))
				sat = clamp01(sat * (1.0 + 0.28*band))
				r, g, bl = hslToRGB(hue, sat, lum)

				if hasTint {
					tw := 0.25 * band
					r = r*(1.0-tw) + tr*tw
					g = g*(1.0-tw) + tg*tw
					bl = bl*(1.0-tw) + tb*tw
				}

				af := float64(sa)
				r16 := min(sa, clampU16Float(r*af))
				g16 := min(sa, clampU16Float(g*af))
				b16 := min(sa, clampU16Float(bl*af))
				p[0], p[1] = uint8(r16>>8), uint8(r16)
				p[2], p[3] = uint8(g16>>8), uint8(g16)
				p[4], p[5] = uint8(b16>>8), uint8(b16)
			}
		}
	})
	return nil
}

func applyLightWrap(fg, underneath *image.RGBA64, baseAlpha []uint32, eff LayerEffect, scf float64) {
	if underneath == nil {
		return
	}
	eop := eff.opacity()
	if eop == 0 {
		return
	}
	strength := eff.Strength
	if strength == 0 {
		strength = defaultWrapStrength
	}
	strength *= float64(eop) / 65535.0
	if strength <= 0 {
		return
	}

	b := fg.Bounds()
	w, h := b.Dx(), b.Dy()
	blurPx := float64(eff.BlurRadius)
	if blurPx == 0 {
		blurPx = defaultWrapRadius
	}
	sigma := blurPx * scf

	blurredSrcAlpha := blurCoverage16(baseAlpha, w, h, sigma)

	// Copy overlapping underneath region into aligned buffer and blur it.
	uBuf := image.NewRGBA64(b)
	ov := b.Intersect(underneath.Bounds())
	if ov.Empty() {
		return
	}
	for y := ov.Min.Y; y < ov.Max.Y; y++ {
		sOff := underneath.PixOffset(ov.Min.X, y)
		dOff := uBuf.PixOffset(ov.Min.X, y)
		copy(uBuf.Pix[dOff:dOff+8*ov.Dx()], underneath.Pix[sOff:sOff+8*ov.Dx()])
	}
	blurRGBA64(uBuf, sigma)

	const inv65535 = 1.0 / 65535.0
	parallelRows(0, h, w*3, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			fOff := fg.PixOffset(b.Min.X, b.Min.Y+y)
			fRow := fg.Pix[fOff : fOff+8*w]
			uOff := uBuf.PixOffset(b.Min.X, b.Min.Y+y)
			uRow := uBuf.Pix[uOff : uOff+8*w]
			aRow := baseAlpha[y*w : (y+1)*w]
			bRow := blurredSrcAlpha[y*w : (y+1)*w]
			for x := range w {
				p := fRow[8*x : 8*x+8 : 8*x+8]
				sa := uint16(p[6])<<8 | uint16(p[7])
				if sa == 0 {
					continue
				}
				srcA := float64(aRow[x]) * inv65535
				blurA := float64(bRow[x]) * inv65535
				rim := srcA * (1.0 - blurA)
				if rim <= 1e-6 {
					continue
				}
				up := uRow[8*x : 8*x+8 : 8*x+8]
				ua := uint16(up[6])<<8 | uint16(up[7])
				if ua == 0 {
					continue
				}
				invUA := 1.0 / float64(ua)
				bgR := clamp01(float64(uint16(up[0])<<8|uint16(up[1])) * invUA)
				bgG := clamp01(float64(uint16(up[2])<<8|uint16(up[3])) * invUA)
				bgB := clamp01(float64(uint16(up[4])<<8|uint16(up[5])) * invUA)

				wMix := clamp01(rim*2.0) * strength * (float64(ua) * inv65535)
				invSA := 1.0 / float64(sa)
				fr := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invSA)
				fgc := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invSA)
				fb := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invSA)

				// Screen blend wrapped background light onto foreground inner rim.
				scrR := 1.0 - (1.0-fr)*(1.0-bgR)
				scrG := 1.0 - (1.0-fgc)*(1.0-bgG)
				scrB := 1.0 - (1.0-fb)*(1.0-bgB)
				outR := fr + wMix*(scrR-fr)
				outG := fgc + wMix*(scrG-fgc)
				outB := fb + wMix*(scrB-fb)

				af := float64(sa)
				r16 := min(sa, clampU16Float(outR*af))
				g16 := min(sa, clampU16Float(outG*af))
				b16 := min(sa, clampU16Float(outB*af))
				p[0], p[1] = uint8(r16>>8), uint8(r16)
				p[2], p[3] = uint8(g16>>8), uint8(g16)
				p[4], p[5] = uint8(b16>>8), uint8(b16)
			}
		}
	})
}

func applyBloom(cur *image.RGBA64, eff LayerEffect, scf float64) error {
	eop := eff.opacity()
	if eop == 0 {
		return nil
	}
	strength := eff.Strength
	if strength == 0 {
		strength = defaultBloomStrength
	}
	strength *= float64(eop) / 65535.0
	if strength <= 0 {
		return nil
	}

	threshold := eff.Threshold
	if threshold == 0 {
		threshold = defaultBloomThresh
	}
	const knee = 0.15
	lo := max(0.0, threshold-knee)
	hi := threshold + knee
	normSpan := max(0.05, 1.0-threshold)

	hasTint := eff.Color != ""
	var tr, tg, tb float64
	if hasTint {
		rgb, err := parseColor(eff.Color)
		if err != nil {
			return err
		}
		tr = float64(uint16(rgb>>16)*257) / 65535.0
		tg = float64(uint16(rgb>>8&255)*257) / 65535.0
		tb = float64(uint16(rgb&255)*257) / 65535.0
	}

	b := cur.Bounds()
	w, h := b.Dx(), b.Dy()
	bright := image.NewRGBA64(b)
	var hasBright bool

	for y := range h {
		sOff := cur.PixOffset(b.Min.X, b.Min.Y+y)
		sRow := cur.Pix[sOff : sOff+8*w]
		dOff := bright.PixOffset(b.Min.X, b.Min.Y+y)
		dRow := bright.Pix[dOff : dOff+8*w]
		for x := range w {
			sp := sRow[8*x : 8*x+8 : 8*x+8]
			sa := uint16(sp[6])<<8 | uint16(sp[7])
			if sa == 0 {
				continue
			}
			invSA := 1.0 / float64(sa)
			r := clamp01(float64(uint16(sp[0])<<8|uint16(sp[1])) * invSA)
			g := clamp01(float64(uint16(sp[2])<<8|uint16(sp[3])) * invSA)
			bl := clamp01(float64(uint16(sp[4])<<8|uint16(sp[5])) * invSA)
			lum := 0.2126*r + 0.7152*g + 0.0722*bl
			if lum <= lo {
				continue
			}
			var contrib float64
			if lum < hi {
				soft := lum - lo
				contrib = (soft * soft) / (4.0 * knee)
			} else {
				contrib = lum - threshold
			}
			factor := clamp01(contrib / normSpan)
			if factor <= 0 {
				continue
			}
			hasBright = true
			if hasTint {
				r = r*0.6 + tr*0.4
				g = g*0.6 + tg*0.4
				bl = bl*0.6 + tb*0.4
			}
			ba := clampU16Float(float64(sa) * factor)
			br := min(ba, clampU16Float(r*float64(ba)))
			bg := min(ba, clampU16Float(g*float64(ba)))
			bb := min(ba, clampU16Float(bl*float64(ba)))
			dp := dRow[8*x : 8*x+8 : 8*x+8]
			dp[0], dp[1] = uint8(br>>8), uint8(br)
			dp[2], dp[3] = uint8(bg>>8), uint8(bg)
			dp[4], dp[5] = uint8(bb>>8), uint8(bb)
			dp[6], dp[7] = uint8(ba>>8), uint8(ba)
		}
	}
	if !hasBright {
		return nil
	}

	blurPx := float64(eff.BlurRadius)
	if blurPx == 0 {
		blurPx = defaultBloomRadius
	}
	sigma := blurPx * scf

	// Two-scale Gaussian blur: tight bright core + wide atmospheric halo.
	wide := image.NewRGBA64(b)
	copy(wide.Pix, bright.Pix)
	blurRGBA64(bright, max(0.5, sigma*0.4))
	blurRGBA64(wide, max(1.0, sigma))

	const inv65535 = 1.0 / 65535.0
	parallelRows(0, h, w*3, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			cOff := cur.PixOffset(b.Min.X, b.Min.Y+y)
			cRow := cur.Pix[cOff : cOff+8*w]
			tOff := bright.PixOffset(b.Min.X, b.Min.Y+y)
			tRow := bright.Pix[tOff : tOff+8*w]
			wOff := wide.PixOffset(b.Min.X, b.Min.Y+y)
			wRow := wide.Pix[wOff : wOff+8*w]
			for x := range w {
				tp := tRow[8*x : 8*x+8 : 8*x+8]
				wp := wRow[8*x : 8*x+8 : 8*x+8]
				ta := uint16(tp[6])<<8 | uint16(tp[7])
				wa := uint16(wp[6])<<8 | uint16(wp[7])
				if ta == 0 && wa == 0 {
					continue
				}
				ga := (0.55*float64(ta) + 0.45*float64(wa)) * inv65535 * strength
				gr := (0.55*float64(uint16(tp[0])<<8|uint16(tp[1])) + 0.45*float64(uint16(wp[0])<<8|uint16(wp[1]))) * inv65535 * strength
				gg := (0.55*float64(uint16(tp[2])<<8|uint16(tp[3])) + 0.45*float64(uint16(wp[2])<<8|uint16(wp[3]))) * inv65535 * strength
				gb := (0.55*float64(uint16(tp[4])<<8|uint16(tp[5])) + 0.45*float64(uint16(wp[4])<<8|uint16(wp[5]))) * inv65535 * strength
				ga = clamp01(ga)
				gr = min(ga, clamp01(gr))
				gg = min(ga, clamp01(gg))
				gb = min(ga, clamp01(gb))

				cp := cRow[8*x : 8*x+8 : 8*x+8]
				da := float64(uint16(cp[6])<<8|uint16(cp[7])) * inv65535
				dr := float64(uint16(cp[0])<<8|uint16(cp[1])) * inv65535
				dg := float64(uint16(cp[2])<<8|uint16(cp[3])) * inv65535
				db := float64(uint16(cp[4])<<8|uint16(cp[5])) * inv65535

				// Premultiplied Screen composite: preserves R,G,B <= A and glows softly outside silhouette.
				ao := clamp01(da + ga*(1.0-da))
				ro := clamp01(dr + gr - dr*gr)
				goC := clamp01(dg + gg - dg*gg)
				bo := clamp01(db + gb - db*gb)

				a16 := clampU16Float(ao * 65535.0)
				r16 := min(a16, clampU16Float(ro*65535.0))
				g16 := min(a16, clampU16Float(goC*65535.0))
				b16 := min(a16, clampU16Float(bo*65535.0))
				cp[0], cp[1] = uint8(r16>>8), uint8(r16)
				cp[2], cp[3] = uint8(g16>>8), uint8(g16)
				cp[4], cp[5] = uint8(b16>>8), uint8(b16)
				cp[6], cp[7] = uint8(a16>>8), uint8(a16)
			}
		}
	})
	return nil
}

func applyMotionBlur(src *image.RGBA64, eff LayerEffect, scf float64) *image.RGBA64 {
	eop := eff.opacity()
	if eop == 0 || eff.BlurRadius <= 0 {
		return src
	}
	b := src.Bounds()
	active := rgba64AlphaBounds(src)
	if active.Empty() {
		return src
	}

	dist := float64(eff.BlurRadius) * scf
	rad := eff.Angle * math.Pi / 180.0
	dx := math.Cos(rad)
	dy := math.Sin(rad)

	halfTaps := max(1, min(128, int(math.Ceil(dist))))
	taps := 2*halfTaps + 1
	invTaps := 1.0 / float64(taps)
	opF := float64(eop) / 65535.0

	padX := int(math.Ceil(math.Abs(dist*dx))) + 2
	padY := int(math.Ceil(math.Abs(dist*dy))) + 2
	region := image.Rect(active.Min.X-padX, active.Min.Y-padY, active.Max.X+padX, active.Max.Y+padY).Intersect(b)

	out := image.NewRGBA64(b)
	parallelRows(region.Min.Y, region.Max.Y, region.Dx()*taps, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			dOff := out.PixOffset(region.Min.X, y)
			dRow := out.Pix[dOff : dOff+8*region.Dx()]
			sOff := src.PixOffset(region.Min.X, y)
			sRow := src.Pix[sOff : sOff+8*region.Dx()]
			for i := range region.Dx() {
				x := region.Min.X + i
				var ar, ag, ab, aa float64
				for k := -halfTaps; k <= halfTaps; k++ {
					u := float64(k) / float64(halfTaps)
					r, g, bl, a := sampleBilinearRGBA64(src, float64(x)+u*dist*dx, float64(y)+u*dist*dy)
					ar += r
					ag += g
					ab += bl
					aa += a
				}
				ar *= invTaps
				ag *= invTaps
				ab *= invTaps
				aa *= invTaps

				if opF < 1.0 {
					sp := sRow[8*i : 8*i+8 : 8*i+8]
					sr := float64(uint16(sp[0])<<8 | uint16(sp[1]))
					sg := float64(uint16(sp[2])<<8 | uint16(sp[3]))
					sb := float64(uint16(sp[4])<<8 | uint16(sp[5]))
					sa := float64(uint16(sp[6])<<8 | uint16(sp[7]))
					ar = sr + opF*(ar-sr)
					ag = sg + opF*(ag-sg)
					ab = sb + opF*(ab-sb)
					aa = sa + opF*(aa-sa)
				}

				a16 := clampU16Float(aa)
				if a16 == 0 {
					continue
				}
				r16 := min(a16, clampU16Float(ar))
				g16 := min(a16, clampU16Float(ag))
				b16 := min(a16, clampU16Float(ab))
				dp := dRow[8*i : 8*i+8 : 8*i+8]
				dp[0], dp[1] = uint8(r16>>8), uint8(r16)
				dp[2], dp[3] = uint8(g16>>8), uint8(g16)
				dp[4], dp[5] = uint8(b16>>8), uint8(b16)
				dp[6], dp[7] = uint8(a16>>8), uint8(a16)
			}
		}
	})
	return out
}

func resolveEffectCenter(eff LayerEffect, b image.Rectangle, scf float64) (cx, cy float64) {
	cx = float64(b.Min.X+b.Max.X) * 0.5
	cy = float64(b.Min.Y+b.Max.Y) * 0.5
	if eff.CenterX != nil {
		cx = *eff.CenterX * scf
	}
	if eff.CenterY != nil {
		cy = *eff.CenterY * scf
	}
	return cx, cy
}

func applyRadialBlur(src *image.RGBA64, eff LayerEffect, scf float64) *image.RGBA64 {
	eop := eff.opacity()
	if eop == 0 || eff.BlurRadius <= 0 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || rgba64AlphaBounds(src).Empty() {
		return src
	}

	cx, cy := resolveEffectCenter(eff, b, scf)
	refDim := max(1.0, math.Hypot(float64(w), float64(h))*0.5)
	maxBlur := float64(eff.BlurRadius) * scf
	halfTaps := max(2, min(32, int(math.Ceil(maxBlur))))
	taps := 2*halfTaps + 1
	invTaps := 1.0 / float64(taps)
	opF := float64(eop) / 65535.0
	isSpin := eff.Mode == "spin"
	maxAngle := maxBlur / refDim

	// Precompute spin sin/cos tables for determinism and speed.
	var spinCos, spinSin []float64
	if isSpin {
		spinCos = make([]float64, taps)
		spinSin = make([]float64, taps)
		for k := -halfTaps; k <= halfTaps; k++ {
			u := float64(k) / float64(halfTaps)
			ang := u * maxAngle
			spinCos[k+halfTaps] = math.Cos(ang)
			spinSin[k+halfTaps] = math.Sin(ang)
		}
	}

	out := image.NewRGBA64(b)
	parallelRows(b.Min.Y, b.Max.Y, w*taps, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			dOff := out.PixOffset(b.Min.X, y)
			dRow := out.Pix[dOff : dOff+8*w]
			sOff := src.PixOffset(b.Min.X, y)
			sRow := src.Pix[sOff : sOff+8*w]
			ry := float64(y) + 0.5 - cy
			for i := range w {
				x := b.Min.X + i
				rx := float64(x) + 0.5 - cx
				var ar, ag, ab, aa float64
				if isSpin {
					for k := range taps {
						ca, sa := spinCos[k], spinSin[k]
						sx := cx + rx*ca - ry*sa - 0.5
						sy := cy + rx*sa + ry*ca - 0.5
						r, g, bl, a := sampleBilinearRGBA64(src, sx, sy)
						ar += r
						ag += g
						ab += bl
						aa += a
					}
				} else {
					stepX := maxBlur * (rx / refDim)
					stepY := maxBlur * (ry / refDim)
					for k := -halfTaps; k <= halfTaps; k++ {
						u := float64(k) / float64(halfTaps)
						r, g, bl, a := sampleBilinearRGBA64(src, float64(x)+u*stepX, float64(y)+u*stepY)
						ar += r
						ag += g
						ab += bl
						aa += a
					}
				}
				ar *= invTaps
				ag *= invTaps
				ab *= invTaps
				aa *= invTaps

				if opF < 1.0 {
					sp := sRow[8*i : 8*i+8 : 8*i+8]
					sr := float64(uint16(sp[0])<<8 | uint16(sp[1]))
					sg := float64(uint16(sp[2])<<8 | uint16(sp[3]))
					sb := float64(uint16(sp[4])<<8 | uint16(sp[5]))
					sa := float64(uint16(sp[6])<<8 | uint16(sp[7]))
					ar = sr + opF*(ar-sr)
					ag = sg + opF*(ag-sg)
					ab = sb + opF*(ab-sb)
					aa = sa + opF*(aa-sa)
				}

				a16 := clampU16Float(aa)
				if a16 == 0 {
					continue
				}
				r16 := min(a16, clampU16Float(ar))
				g16 := min(a16, clampU16Float(ag))
				b16 := min(a16, clampU16Float(ab))
				dp := dRow[8*i : 8*i+8 : 8*i+8]
				dp[0], dp[1] = uint8(r16>>8), uint8(r16)
				dp[2], dp[3] = uint8(g16>>8), uint8(g16)
				dp[4], dp[5] = uint8(b16>>8), uint8(b16)
				dp[6], dp[7] = uint8(a16>>8), uint8(a16)
			}
		}
	})
	return out
}

func applyChromaticAberration(src *image.RGBA64, eff LayerEffect, scf float64) *image.RGBA64 {
	eop := eff.opacity()
	if eop == 0 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || rgba64AlphaBounds(src).Empty() {
		return src
	}

	shiftPx := defaultChromaShift
	switch {
	case eff.OffsetX != 0 || eff.OffsetY != 0:
		shiftPx = math.Hypot(float64(eff.OffsetX), float64(eff.OffsetY))
	case eff.BlurRadius > 0:
		shiftPx = float64(eff.BlurRadius)
	case eff.Spread > 0:
		shiftPx = float64(eff.Spread)
	}
	if eff.Strength > 0 {
		shiftPx *= eff.Strength
	}
	shift := shiftPx * scf
	if shift <= 1e-6 {
		return src
	}

	opF := float64(eop) / 65535.0
	isLinear := eff.Mode == "linear"
	rad := eff.Angle * math.Pi / 180.0
	linDX := shift * math.Cos(rad)
	linDY := shift * math.Sin(rad)
	cx, cy := resolveEffectCenter(eff, b, scf)
	refDim := max(1.0, math.Hypot(float64(w), float64(h))*0.5)

	out := image.NewRGBA64(b)
	parallelRows(b.Min.Y, b.Max.Y, w*6, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			dOff := out.PixOffset(b.Min.X, y)
			dRow := out.Pix[dOff : dOff+8*w]
			sOff := src.PixOffset(b.Min.X, y)
			sRow := src.Pix[sOff : sOff+8*w]
			ry := float64(y) + 0.5 - cy
			for i := range w {
				x := b.Min.X + i
				var dx, dy float64
				if isLinear {
					dx, dy = linDX, linDY
				} else {
					rx := float64(x) + 0.5 - cx
					dx = shift * (rx / refDim)
					dy = shift * (ry / refDim)
				}
				rR, _, _, rA := sampleBilinearRGBA64(src, float64(x)+dx, float64(y)+dy)
				_, _, bB, bA := sampleBilinearRGBA64(src, float64(x)-dx, float64(y)-dy)

				sp := sRow[8*i : 8*i+8 : 8*i+8]
				sr := float64(uint16(sp[0])<<8 | uint16(sp[1]))
				gG := float64(uint16(sp[2])<<8 | uint16(sp[3]))
				sb := float64(uint16(sp[4])<<8 | uint16(sp[5]))
				gA := float64(uint16(sp[6])<<8 | uint16(sp[7]))

				outR := rR
				outG := gG
				outB := bB
				outA := max(rA, gA, bA)

				if opF < 1.0 {
					outR = sr + opF*(outR-sr)
					outG = gG + opF*(outG-gG)
					outB = sb + opF*(outB-sb)
					outA = gA + opF*(outA-gA)
				}

				a16 := clampU16Float(outA)
				if a16 == 0 {
					continue
				}
				r16 := min(a16, clampU16Float(outR))
				g16 := min(a16, clampU16Float(outG))
				b16 := min(a16, clampU16Float(outB))
				dp := dRow[8*i : 8*i+8 : 8*i+8]
				dp[0], dp[1] = uint8(r16>>8), uint8(r16)
				dp[2], dp[3] = uint8(g16>>8), uint8(g16)
				dp[4], dp[5] = uint8(b16>>8), uint8(b16)
				dp[6], dp[7] = uint8(a16>>8), uint8(a16)
			}
		}
	})
	return out
}
