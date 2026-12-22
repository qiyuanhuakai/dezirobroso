package pilot

import (
	"image"
	"math"
)

const (
	defaultGodRaysDecay     = 0.94
	defaultGodRaysThreshold = 0.55
	defaultGodRaysStrength  = 0.65
	defaultVignetteStrength = 0.65
	defaultFilmGrainStr     = 0.15
	defaultHalftonePitch    = 8.0
	defaultHalftoneAngle    = 45.0
	defaultBokehThreshold   = 0.70
)

// ---------------------------------------------------------------------------
// 1. God Rays (volumetric radial light shafts)
// ---------------------------------------------------------------------------

func applyGodRays(src *image.RGBA64, eff LayerEffect, scf float64) (*image.RGBA64, error) {
	eop := eff.opacity()
	if eop == 0 {
		return src, nil
	}
	strength := eff.Strength
	if strength == 0 {
		strength = defaultGodRaysStrength
	}
	strength *= float64(eop) / 65535.0
	if strength <= 0 {
		return src, nil
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return src, nil
	}

	decay := eff.Decay
	if decay == 0 {
		decay = defaultGodRaysDecay
	}
	threshold := eff.Threshold
	if threshold == 0 {
		threshold = defaultGodRaysThreshold
	}

	hasTint := eff.Color != ""
	tr, tg, tb := 1.0, 1.0, 1.0
	if hasTint {
		rgb, err := parseColor(eff.Color)
		if err != nil {
			return nil, err
		}
		tr = float64(uint16(rgb>>16)*257) / 65535.0
		tg = float64(uint16(rgb>>8&255)*257) / 65535.0
		tb = float64(uint16(rgb&255)*257) / 65535.0
	}

	isOcclude := eff.Mode == "occlude"
	n := w * h

	// Precompute emitter map so radial marching avoids redundant per-tap decode.
	emit := make([][4]float64, n)
	hasEmitter := false
	const inv65535 = 1.0 / 65535.0

	if isOcclude {
		for y := range h {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			sRow := src.Pix[sOff : sOff+8*w]
			base := y * w
			for x := range w {
				sa := uint16(sRow[8*x+6])<<8 | uint16(sRow[8*x+7])
				af := float64(sa) * inv65535
				gap := 1.0 - af
				if eff.Invert {
					gap = af
				}
				if gap <= 1e-6 {
					continue
				}
				hasEmitter = true
				emit[base+x] = [4]float64{tr * gap, tg * gap, tb * gap, gap}
			}
		}
	} else {
		normSpan := max(0.05, 1.0-threshold)
		for y := range h {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			sRow := src.Pix[sOff : sOff+8*w]
			base := y * w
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
				lum := rec709Lum(r, g, bl)
				if eff.Invert {
					lum = 1.0 - lum
				}
				if lum <= threshold {
					continue
				}
				f := clamp01((lum-threshold)/normSpan) * (float64(sa) * inv65535)
				if f <= 1e-6 {
					continue
				}
				hasEmitter = true
				if hasTint {
					r = r*0.35 + tr*0.65
					g = g*0.35 + tg*0.65
					bl = bl*0.35 + tb*0.65
				}
				emit[base+x] = [4]float64{r * f, g * f, bl * f, f}
			}
		}
	}

	if !hasEmitter {
		out := image.NewRGBA64(b)
		copy(out.Pix, src.Pix)
		return out, nil
	}

	cx, cy := resolveEffectCenter(eff, b, scf)
	// Local origin relative to b.Min.
	lcx := cx - float64(b.Min.X)
	lcy := cy - float64(b.Min.Y)
	refDim := max(1.0, math.Hypot(float64(w), float64(h))*0.5)

	numSteps := 48
	if eff.BlurRadius > 16 {
		numSteps = 64
	}
	// Precompute exponential decay weights and normalization factor.
	weights := make([]float64, numSteps)
	var sumW float64
	wCur := 1.0
	for k := range numSteps {
		weights[k] = wCur
		sumW += wCur
		wCur *= decay
	}
	invSteps := 1.0 / float64(numSteps)
	// Boost exposure gently so volumetric shafts read clearly while remaining bounded.
	exposure := (2.0 / max(1e-6, sumW)) * strength

	sampleEmit := func(fx, fy float64) (float64, float64, float64, float64) {
		x0 := int(math.Floor(fx))
		y0 := int(math.Floor(fy))
		tx := fx - float64(x0)
		ty := fy - float64(y0)
		var rr, gg, bb, aa float64
		tap := func(ix, iy int, wt float64) {
			if wt == 0 || ix < 0 || ix >= w || iy < 0 || iy >= h {
				return
			}
			e := emit[iy*w+ix]
			rr += e[0] * wt
			gg += e[1] * wt
			bb += e[2] * wt
			aa += e[3] * wt
		}
		tap(x0, y0, (1.0-tx)*(1.0-ty))
		tap(x0+1, y0, tx*(1.0-ty))
		tap(x0, y0+1, (1.0-tx)*ty)
		tap(x0+1, y0+1, tx*ty)
		return rr, gg, bb, aa
	}

	out := image.NewRGBA64(b)
	parallelRows(0, h, w*numSteps, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			sRow := src.Pix[sOff : sOff+8*w]
			dOff := out.PixOffset(b.Min.X, b.Min.Y+y)
			dRow := out.Pix[dOff : dOff+8*w]
			fy := float64(y) + 0.5
			dy := (lcy - fy) * invSteps
			for x := range w {
				fx := float64(x) + 0.5
				dx := (lcx - fx) * invSteps
				var ar, ag, ab, aa float64
				sx, sy := fx, fy
				for k := range numSteps {
					wk := weights[k]
					er, eg, eb, ea := sampleEmit(sx-0.5, sy-0.5)
					ar += er * wk
					ag += eg * wk
					ab += eb * wk
					aa += ea * wk
					sx += dx
					sy += dy
				}

				dist := math.Hypot(fx-lcx, fy-lcy)
				falloff := 1.0 / (1.0 + 0.35*(dist/refDim))
				scale := exposure * falloff

				ga := clamp01(aa * scale)
				gr := min(ga, clamp01(ar*scale))
				gg := min(ga, clamp01(ag*scale))
				gb := min(ga, clamp01(ab*scale))

				sp := sRow[8*x : 8*x+8 : 8*x+8]
				da := float64(uint16(sp[6])<<8|uint16(sp[7])) * inv65535
				dr := float64(uint16(sp[0])<<8|uint16(sp[1])) * inv65535
				dg := float64(uint16(sp[2])<<8|uint16(sp[3])) * inv65535
				db := float64(uint16(sp[4])<<8|uint16(sp[5])) * inv65535

				// Premultiplied Screen composite preserves R,G,B <= A.
				ao := clamp01(da + ga*(1.0-da))
				ro := clamp01(dr + gr - dr*gr)
				goC := clamp01(dg + gg - dg*gg)
				bo := clamp01(db + gb - db*gb)

				a16 := clampU16Float(ao * 65535.0)
				r16 := min(a16, clampU16Float(ro*65535.0))
				g16 := min(a16, clampU16Float(goC*65535.0))
				b16 := min(a16, clampU16Float(bo*65535.0))
				dp := dRow[8*x : 8*x+8 : 8*x+8]
				dp[0], dp[1] = uint8(r16>>8), uint8(r16)
				dp[2], dp[3] = uint8(g16>>8), uint8(g16)
				dp[4], dp[5] = uint8(b16>>8), uint8(b16)
				dp[6], dp[7] = uint8(a16>>8), uint8(a16)
			}
		}
	})
	return out, nil
}

// ---------------------------------------------------------------------------
// 2. Bokeh Blur (polygonal/circular aperture + HDR specular highlight bloom)
// ---------------------------------------------------------------------------

type bokehTap struct {
	dx, dy int
	w      float64
}

func apertureWeight(ux, uy float64, sides int, cosA, sinA, aaWidth float64) float64 {
	var d float64
	if sides == 0 {
		d = math.Hypot(ux, uy)
	} else {
		rx := ux*cosA + uy*sinA
		ry := -ux*sinA + uy*cosA
		dist := math.Hypot(rx, ry)
		if dist <= 1e-12 {
			return 1.0
		}
		theta := math.Atan2(ry, rx)
		sector := 2.0 * math.Pi / float64(sides)
		halfSec := 0.5 * sector
		local := math.Mod(theta+math.Pi+halfSec, sector) - halfSec
		polyR := math.Cos(halfSec) / math.Cos(local)
		d = dist / polyR
	}
	if aaWidth <= 1e-6 {
		if d <= 1.0 {
			return 1.0
		}
		return 0
	}
	return clamp01((1.0-d)/aaWidth + 0.5)
}

func buildBokehKernel(radius float64, sides int, angleDeg float64) ([]bokehTap, int) {
	rInt := max(1, int(math.Ceil(radius)))
	// Subsample step for very large radii so tap count remains fast and deterministic.
	stride := 1
	if rInt > 14 {
		stride = max(1, int(math.Ceil(float64(rInt)/12.0)))
	}
	rad := angleDeg * math.Pi / 180.0
	cosA := math.Cos(rad)
	sinA := math.Sin(rad)
	invR := 1.0 / max(1.0, radius)
	aaWidth := float64(stride) * invR

	taps := make([]bokehTap, 0, (2*(rInt/stride)+1)*(2*(rInt/stride)+1))
	for dy := -rInt; dy <= rInt; dy += stride {
		uy := float64(dy) * invR
		for dx := -rInt; dx <= rInt; dx += stride {
			ux := float64(dx) * invR
			w := apertureWeight(ux, uy, sides, cosA, sinA, aaWidth)
			if w > 1e-4 {
				taps = append(taps, bokehTap{dx: dx, dy: dy, w: w})
			}
		}
	}
	if len(taps) == 0 {
		taps = append(taps, bokehTap{dx: 0, dy: 0, w: 1.0})
	}
	return taps, rInt
}

func applyBokehBlur(src *image.RGBA64, eff LayerEffect, scf float64) *image.RGBA64 {
	eop := eff.opacity()
	if eop == 0 || eff.BlurRadius <= 0 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return src
	}
	active := rgba64AlphaBounds(src)
	if active.Empty() {
		return src
	}

	radius := float64(eff.BlurRadius) * scf
	taps, pad := buildBokehKernel(radius, eff.Sides, eff.Angle)
	gain := eff.HighlightGain
	thresh := eff.Threshold
	if thresh == 0 {
		thresh = defaultBokehThreshold
	}
	normSpan := max(0.05, 1.0-thresh)
	opF := float64(eop) / 65535.0
	if eff.Strength > 0 {
		opF *= eff.Strength
	}
	if opF <= 0 {
		return src
	}

	// Precompute per-pixel premultiplied float64 values and HDR specular boost weight.
	// Using den = sum(w * (1 + (boost - 1) * a)) guarantees:
	//  - opaque highlights bloom cleanly instead of smudging gray,
	//  - transparent-background point highlights form vivid bokeh discs,
	//  - premultiplied invariant 0 <= R, G, B <= A <= 1 holds mathematically everywhere.
	const inv65535 = 1.0 / 65535.0
	type bokehPix struct {
		r, g, b, a float64 // boosted premultiplied samples
		denW       float64 // 1 + (boost - 1)*a
	}
	pix := make([]bokehPix, w*h)
	parallelRows(0, h, w*2, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			sRow := src.Pix[sOff : sOff+8*w]
			base := y * w
			for x := range w {
				sp := sRow[8*x : 8*x+8 : 8*x+8]
				sa := uint16(sp[6])<<8 | uint16(sp[7])
				if sa == 0 {
					pix[base+x] = bokehPix{denW: 1.0}
					continue
				}
				af := float64(sa) * inv65535
				pr := float64(uint16(sp[0])<<8|uint16(sp[1])) * inv65535
				pg := float64(uint16(sp[2])<<8|uint16(sp[3])) * inv65535
				pb := float64(uint16(sp[4])<<8|uint16(sp[5])) * inv65535

				boost := 1.0
				if gain > 0 {
					invA := 1.0 / af
					lum := rec709Lum(clamp01(pr*invA), clamp01(pg*invA), clamp01(pb*invA))
					if lum > thresh {
						excess := clamp01((lum - thresh) / normSpan)
						boost = 1.0 + gain*12.0*excess*excess
					}
				}
				pix[base+x] = bokehPix{
					r:    pr * boost,
					g:    pg * boost,
					b:    pb * boost,
					a:    af * boost,
					denW: 1.0 + (boost-1.0)*af,
				}
			}
		}
	})

	region := image.Rect(active.Min.X-pad, active.Min.Y-pad, active.Max.X+pad, active.Max.Y+pad).Intersect(b)
	out := image.NewRGBA64(b)
	parallelRows(region.Min.Y, region.Max.Y, region.Dx()*len(taps), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			ly := y - b.Min.Y
			dOff := out.PixOffset(region.Min.X, y)
			dRow := out.Pix[dOff : dOff+8*region.Dx()]
			sOff := src.PixOffset(region.Min.X, y)
			sRow := src.Pix[sOff : sOff+8*region.Dx()]
			for i := range region.Dx() {
				lx := region.Min.X + i - b.Min.X
				var numR, numG, numB, numA, den float64
				for _, t := range taps {
					sx := max(0, min(w-1, lx+t.dx))
					sy := max(0, min(h-1, ly+t.dy))
					bp := pix[sy*w+sx]
					numR += t.w * bp.r
					numG += t.w * bp.g
					numB += t.w * bp.b
					numA += t.w * bp.a
					den += t.w * bp.denW
				}
				var ar, ag, ab, aa float64
				if den > 1e-12 {
					invD := 1.0 / den
					ar = numR * invD
					ag = numG * invD
					ab = numB * invD
					aa = numA * invD
				}

				if opF < 1.0 {
					sp := sRow[8*i : 8*i+8 : 8*i+8]
					sr := float64(uint16(sp[0])<<8|uint16(sp[1])) * inv65535
					sg := float64(uint16(sp[2])<<8|uint16(sp[3])) * inv65535
					sb := float64(uint16(sp[4])<<8|uint16(sp[5])) * inv65535
					sa := float64(uint16(sp[6])<<8|uint16(sp[7])) * inv65535
					ar = sr + opF*(ar-sr)
					ag = sg + opF*(ag-sg)
					ab = sb + opF*(ab-sb)
					aa = sa + opF*(aa-sa)
				}

				a16 := clampU16Float(aa * 65535.0)
				if a16 == 0 {
					continue
				}
				r16 := min(a16, clampU16Float(ar*65535.0))
				g16 := min(a16, clampU16Float(ag*65535.0))
				b16 := min(a16, clampU16Float(ab*65535.0))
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

// ---------------------------------------------------------------------------
// 3. Vignette (smooth elliptical radial darkening/tinting, alpha-preserving)
// ---------------------------------------------------------------------------

func applyVignette(cur *image.RGBA64, eff LayerEffect, scf float64) error {
	eop := eff.opacity()
	if eop == 0 {
		return nil
	}
	strength := eff.Strength
	if strength == 0 {
		strength = defaultVignetteStrength
	}
	strength *= float64(eop) / 65535.0
	if strength <= 0 {
		return nil
	}

	vr, vg, vb := 0.0, 0.0, 0.0
	if eff.Color != "" {
		rgb, err := parseColor(eff.Color)
		if err != nil {
			return err
		}
		vr = float64(uint16(rgb>>16)*257) / 65535.0
		vg = float64(uint16(rgb>>8&255)*257) / 65535.0
		vb = float64(uint16(rgb&255)*257) / 65535.0
	}

	b := cur.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	cx, cy := resolveEffectCenter(eff, b, scf)
	invRX := 1.0 / max(1.0, float64(w)*0.5)
	invRY := 1.0 / max(1.0, float64(h)*0.5)

	inner := 0.45
	if eff.Spread > 0 {
		inner = clamp01(0.85 - (float64(eff.Spread)/float64(MaxEffectSpread))*0.80)
	}
	outer := max(inner+0.25, 1.35)
	if eff.BlurRadius > 0 {
		soft := max(0.05, (float64(eff.BlurRadius)/float64(MaxEffectSpread))*1.4)
		outer = inner + soft
	}

	parallelRows(b.Min.Y, b.Max.Y, w*2, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := cur.PixOffset(b.Min.X, y)
			row := cur.Pix[off : off+8*w]
			ny := (float64(y) + 0.5 - cy) * invRY
			ny2 := ny * ny
			for i := range w {
				p := row[8*i : 8*i+8 : 8*i+8]
				sa := uint16(p[6])<<8 | uint16(p[7])
				if sa == 0 {
					continue
				}
				nx := (float64(b.Min.X+i) + 0.5 - cx) * invRX
				d := math.Sqrt(nx*nx + ny2)
				v := smoothstep01(inner, outer, d) * strength
				if v <= 1e-6 {
					continue
				}
				invSA := 1.0 / float64(sa)
				r := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invSA)
				g := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invSA)
				bl := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invSA)

				outR := r*(1.0-v) + vr*v
				outG := g*(1.0-v) + vg*v
				outB := bl*(1.0-v) + vb*v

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

// ---------------------------------------------------------------------------
// 4. Film Grain (deterministic luminance-weighted bell-curve grain)
// ---------------------------------------------------------------------------

func grainHash01(x, y int32, ch, seed uint32) float64 {
	h := uint64(uint32(x))*0x9e3779b185ebca87 ^
		uint64(uint32(y))*0xc2b2ae3d27d4eb4f ^
		uint64(ch)*0x165667b19e3779f9 ^
		uint64(seed)*0x27d4eb2f165667c5 ^
		0x85ebca77c2b2ae63
	h = (h ^ (h >> 30)) * 0xbf58476d1ce4e5b9
	h = (h ^ (h >> 27)) * 0x94d049bb133111eb
	h ^= h >> 31
	return float64(h>>11) * (1.0 / (1 << 53))
}

// grainBell returns a deterministic zero-mean bell-curve noise sample in [-1, 1]
// via 4-sample Irwin-Hall sum (cubic B-spline approximation to Gaussian).
func grainBell(x, y int32, ch, seed uint32) float64 {
	u0 := grainHash01(x, y, ch*4+0, seed)
	u1 := grainHash01(x, y, ch*4+1, seed)
	u2 := grainHash01(x, y, ch*4+2, seed)
	u3 := grainHash01(x, y, ch*4+3, seed)
	return (u0 + u1 + u2 + u3 - 2.0) * 0.5
}

func sampleGrain(x, y int, cellSize float64, ch, seed uint32) float64 {
	if cellSize <= 1.0 {
		return grainBell(int32(x), int32(y), ch, seed)
	}
	fx := float64(x) / cellSize
	fy := float64(y) / cellSize
	gx := int32(math.Floor(fx))
	gy := int32(math.Floor(fy))
	tx := fx - float64(gx)
	ty := fy - float64(gy)
	// Smoothstep interpolation preserves organic film clump feel across grain scales.
	sx := tx * tx * (3.0 - 2.0*tx)
	sy := ty * ty * (3.0 - 2.0*ty)
	n00 := grainBell(gx, gy, ch, seed)
	n10 := grainBell(gx+1, gy, ch, seed)
	n01 := grainBell(gx, gy+1, ch, seed)
	n11 := grainBell(gx+1, gy+1, ch, seed)
	top := n00 + sx*(n10-n00)
	bot := n01 + sx*(n11-n01)
	// Compensate slight variance attenuation from bilinear smoothing.
	return max(-1.0, min(1.0, (top+sy*(bot-top))*1.35))
}

func applyFilmGrain(cur *image.RGBA64, eff LayerEffect, scf float64) {
	eop := eff.opacity()
	if eop == 0 {
		return
	}
	strength := eff.Strength
	if strength == 0 {
		strength = defaultFilmGrainStr
	}
	strength *= float64(eop) / 65535.0
	if strength <= 0 {
		return
	}

	b := cur.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}

	grainScale := float64(eff.Spread)
	if grainScale <= 0 {
		grainScale = 1.0
	}
	cellSize := max(1.0, grainScale*scf)
	isColor := eff.Mode == "color"
	seed := eff.Seed
	const grainAmp = 0.55

	parallelRows(b.Min.Y, b.Max.Y, w*3, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := cur.PixOffset(b.Min.X, y)
			row := cur.Pix[off : off+8*w]
			for i := range w {
				p := row[8*i : 8*i+8 : 8*i+8]
				sa := uint16(p[6])<<8 | uint16(p[7])
				if sa == 0 {
					continue
				}
				invSA := 1.0 / float64(sa)
				r := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invSA)
				g := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invSA)
				bl := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invSA)

				// Silver-halide midtone bell-curve luminance weighting: peaks at lum=0.5,
				// tapers smoothly to 0 at pure black (0) and pure white (1).
				lum := clamp01(rec709Lum(r, g, bl))
				lumW := 4.0 * lum * (1.0 - lum)
				amp := strength * lumW * grainAmp
				if amp <= 1e-7 {
					continue
				}

				x := b.Min.X + i
				var nR, nG, nB float64
				if isColor {
					nR = sampleGrain(x, y, cellSize, 0, seed)
					nG = sampleGrain(x, y, cellSize, 1, seed)
					nB = sampleGrain(x, y, cellSize, 2, seed)
				} else {
					n := sampleGrain(x, y, cellSize, 0, seed)
					nR, nG, nB = n, n, n
				}

				outR := clamp01(r + nR*amp)
				outG := clamp01(g + nG*amp)
				outB := clamp01(bl + nB*amp)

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

// ---------------------------------------------------------------------------
// 5. Halftone Ramp (crisp anti-aliased manga halftone dots/lines/diamonds)
// ---------------------------------------------------------------------------

func applyHalftoneRamp(cur *image.RGBA64, eff LayerEffect, scf float64) error {
	eop := eff.opacity()
	if eop == 0 {
		return nil
	}
	strength := eff.Strength
	if strength == 0 {
		strength = 1.0
	}
	strength *= float64(eop) / 65535.0
	if strength <= 0 {
		return nil
	}

	inkR, inkG, inkB := 0.0, 0.0, 0.0
	if eff.Color != "" {
		rgb, err := parseColor(eff.Color)
		if err != nil {
			return err
		}
		inkR = float64(uint16(rgb>>16)*257) / 65535.0
		inkG = float64(uint16(rgb>>8&255)*257) / 65535.0
		inkB = float64(uint16(rgb&255)*257) / 65535.0
	}

	b := cur.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	pitchPx := float64(eff.Spread)
	if pitchPx <= 0 {
		pitchPx = defaultHalftonePitch
	}
	pitch := max(2.0, pitchPx*scf)
	invPitch := 1.0 / pitch
	aa := invPitch

	angleDeg := eff.Angle
	if angleDeg == 0 {
		angleDeg = defaultHalftoneAngle
	}
	rad := angleDeg * math.Pi / 180.0
	cosA := math.Cos(rad)
	sinA := math.Sin(rad)

	mode := eff.Mode
	if mode == "" {
		mode = "dots"
	}
	invert := eff.Invert

	parallelRows(b.Min.Y, b.Max.Y, w*3, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := cur.PixOffset(b.Min.X, y)
			row := cur.Pix[off : off+8*w]
			fy := float64(y) + 0.5
			for i := range w {
				p := row[8*i : 8*i+8 : 8*i+8]
				sa := uint16(p[6])<<8 | uint16(p[7])
				if sa == 0 {
					continue
				}
				invSA := 1.0 / float64(sa)
				r := clamp01(float64(uint16(p[0])<<8|uint16(p[1])) * invSA)
				g := clamp01(float64(uint16(p[2])<<8|uint16(p[3])) * invSA)
				bl := clamp01(float64(uint16(p[4])<<8|uint16(p[5])) * invSA)

				lum := clamp01(rec709Lum(r, g, bl))
				tone := 1.0 - lum
				if invert {
					tone = lum
				}

				var inkCov float64
				if tone <= 1e-6 {
					inkCov = 0
				} else if tone >= 1.0-1e-6 {
					inkCov = 1
				} else {
					fx := float64(b.Min.X+i) + 0.5
					u := (fx*cosA + fy*sinA) * invPitch
					v := (-fx*sinA + fy*cosA) * invPitch
					lu := u - math.Floor(u) - 0.5
					lv := v - math.Floor(v) - 0.5

					switch mode {
					case "lines":
						d := math.Abs(lv)
						hw := 0.5 * tone
						inkCov = smoothstep01(hw+0.5*aa, hw-0.5*aa, d)
					case "diamonds":
						d := math.Abs(lu) + math.Abs(lv)
						var radD float64
						if tone <= 0.5 {
							radD = math.Sqrt(tone * 0.5)
						} else {
							radD = 1.0 - math.Sqrt((1.0-tone)*0.5)
						}
						inkCov = smoothstep01(radD+aa, radD-aa, d)
					default: // "dots"
						d := math.Hypot(lu, lv)
						radDot := math.Sqrt(tone) * math.Sqrt2 * 0.5
						inkCov = smoothstep01(radDot+0.5*aa, radDot-0.5*aa, d)
					}
				}

				htR := 1.0 - inkCov + inkR*inkCov
				htG := 1.0 - inkCov + inkG*inkCov
				htB := 1.0 - inkCov + inkB*inkCov

				outR := clamp01(r + strength*(htR-r))
				outG := clamp01(g + strength*(htG-g))
				outB := clamp01(bl + strength*(htB-bl))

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
