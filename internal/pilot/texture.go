package pilot

import (
	"fmt"
	"image"
	"math"
)

const (
	TexturePaperGrain = "paper-grain"
	TextureNoise      = "noise"
	TextureHalftone   = "halftone"
	MinTextureScale   = 1.0
	MaxTextureScale   = 128.0
)

// TextureOverlay configures deterministic procedural surface texture modulation.
type TextureOverlay struct {
	Kind     string  `json:"kind"`
	Scale    float64 `json:"scale_px"`
	Strength float64 `json:"strength"`
	Seed     uint32  `json:"seed,omitempty"`
}

// Clone returns a copy of the texture overlay.
func (t *TextureOverlay) Clone() *TextureOverlay {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// Equal reports whether two texture overlays are identical.
func (t *TextureOverlay) Equal(other *TextureOverlay) bool {
	if t == nil || other == nil {
		return t == other
	}
	return *t == *other
}

// Validate checks kind, scale_px [1..128], and strength [0..1].
func (t *TextureOverlay) Validate() error {
	if t == nil {
		return nil
	}
	switch t.Kind {
	case TexturePaperGrain, TextureNoise, TextureHalftone:
	default:
		return fmt.Errorf("unsupported texture kind %q", t.Kind)
	}
	if math.IsNaN(t.Scale) || math.IsInf(t.Scale, 0) || t.Scale < MinTextureScale || t.Scale > MaxTextureScale {
		return fmt.Errorf("texture scale_px must be in [%g, %g]", MinTextureScale, MaxTextureScale)
	}
	if math.IsNaN(t.Strength) || math.IsInf(t.Strength, 0) || t.Strength < 0 || t.Strength > 1 {
		return fmt.Errorf("texture strength must be in [0, 1]")
	}
	return nil
}

func textureCacheKey(t *TextureOverlay) string {
	if t == nil {
		return ""
	}
	return fmt.Sprintf("%s:%.6g:%.6g:%d", t.Kind, t.Scale, t.Strength, t.Seed)
}

// hash2D deterministically maps integer grid cell (ix, iy) and seed to [0, 1].
func hash2D(ix, iy int32, seed uint32) float64 {
	h := uint32(ix)*374761393 + uint32(iy)*668265263 + seed*2246822519 + 3266489917
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h) * (1.0 / 4294967295.0)
}

func smoothstep5(t float64) float64 {
	return t * t * t * (t*(t*6-15) + 10)
}

func valueNoise2D(x, y float64, seed uint32) float64 {
	fx := math.Floor(x)
	fy := math.Floor(y)
	ix, iy := int32(fx), int32(fy)
	tx := smoothstep5(x - fx)
	ty := smoothstep5(y - fy)

	v00 := hash2D(ix, iy, seed)
	v10 := hash2D(ix+1, iy, seed)
	v01 := hash2D(ix, iy+1, seed)
	v11 := hash2D(ix+1, iy+1, seed)

	x0 := v00 + tx*(v10-v00)
	x1 := v01 + tx*(v11-v01)
	return x0 + ty*(x1-x0)
}

// sampleAt evaluates deterministic texture intensity in [0, 1] at raster pixel (x, y).
func (t *TextureOverlay) sampleAt(x, y, rasterScale int) float64 {
	sc := float64(max(1, rasterScale))
	docX := (float64(x) + 0.5) / sc
	docY := (float64(y) + 0.5) / sc
	u := docX / t.Scale
	v := docY / t.Scale

	switch t.Kind {
	case TextureNoise:
		return valueNoise2D(u, v, t.Seed)
	case TexturePaperGrain:
		// 3-octave fBm + subtle anisotropic paper fiber tooth.
		n1 := valueNoise2D(u, v, t.Seed)
		n2 := valueNoise2D(u*2.03+17.3, v*2.03+31.7, t.Seed^0x9e3779b9)
		n3 := valueNoise2D(u*4.11+53.1, v*4.11+11.9, t.Seed^0x85ebca6b)
		fiber := valueNoise2D(u*0.65, v*3.25, t.Seed^0xc2b2ae35)
		return 0.48*n1 + 0.27*n2 + 0.15*n3 + 0.10*fiber
	case TextureHalftone:
		// 45-degree rotated halftone dot screen with deterministic seed phase.
		const invSqrt2 = 0.7071067811865476
		phaseU := hash2D(11, 23, t.Seed)
		phaseV := hash2D(37, 53, t.Seed)
		ru := (u+v)*invSqrt2 + phaseU
		rv := (u-v)*invSqrt2 + phaseV
		du := (ru - math.Floor(ru)) - 0.5
		dv := (rv - math.Floor(rv)) - 0.5
		dist := math.Hypot(du, dv)
		// Soft-edged circular dot centered in cell (max corner dist ~0.707).
		const radius = 0.36
		const aa = 0.10
		if dist <= radius-aa {
			return 1.0
		}
		if dist >= radius+aa {
			return 0.0
		}
		f := (radius + aa - dist) / (2 * aa)
		return smoothstep5(f)
	default:
		return 0.5
	}
}

// modulate transforms straight 16-bit RGBA according to the procedural texture overlay.
func (t *TextureOverlay) modulate(x, y, rasterScale int, r, g, b, a uint16) (uint16, uint16, uint16, uint16) {
	if t == nil || t.Strength <= 0 || a == 0 {
		return r, g, b, a
	}
	val := t.sampleAt(x, y, rasterScale)
	strength := t.Strength
	switch t.Kind {
	case TextureNoise:
		// Value noise modulates brightness symmetrically around 1.0.
		factor := 1.0 + (val-0.5)*2.0*0.50*strength
		return clampU16Float(float64(r) * factor),
			clampU16Float(float64(g) * factor),
			clampU16Float(float64(b) * factor),
			a
	case TexturePaperGrain:
		// Paper tooth subtly modulates both pigment luminance and paper coverage.
		colorFactor := 1.0 + (val-0.5)*2.0*0.35*strength
		alphaFactor := 1.0 - (1.0-val)*0.35*strength
		return clampU16Float(float64(r) * colorFactor),
			clampU16Float(float64(g) * colorFactor),
			clampU16Float(float64(b) * colorFactor),
			mul16(a, scaleQ16(alphaFactor))
	case TextureHalftone:
		// Halftone screentone breaks coverage into rotated dots proportional to strength.
		alphaFactor := 1.0 - strength*(1.0-val)
		return r, g, b, mul16(a, scaleQ16(alphaFactor))
	default:
		return r, g, b, a
	}
}

// applyTextureRGBA64 applies a texture overlay in place to a premultiplied RGBA64 layer buffer.
func applyTextureRGBA64(img *image.RGBA64, tex *TextureOverlay, rasterScale int) {
	if img == nil {
		return
	}
	applyTextureRGBA64In(img, img.Bounds(), tex, rasterScale)
}

// applyTextureRGBA64In is applyTextureRGBA64 restricted to bounds, which must
// contain every non-zero pixel. Pixels are independent, so row bands run in
// parallel with bit-identical results.
func applyTextureRGBA64In(img *image.RGBA64, bounds image.Rectangle, tex *TextureOverlay, rasterScale int) {
	if img == nil || tex == nil || tex.Strength <= 0 {
		return
	}
	bounds = bounds.Intersect(img.Bounds())
	if bounds.Empty() {
		return
	}
	parallelRows(bounds.Min.Y, bounds.Max.Y, bounds.Dx()*8, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := img.PixOffset(bounds.Min.X, y)
			row := img.Pix[off : off+8*bounds.Dx()]
			for i := range bounds.Dx() {
				p := row[8*i : 8*i+8 : 8*i+8]
				pa := uint16(p[6])<<8 | uint16(p[7])
				if pa == 0 {
					continue
				}
				a32 := uint32(pa)
				pr := uint32(p[0])<<8 | uint32(p[1])
				pg := uint32(p[2])<<8 | uint32(p[3])
				pb := uint32(p[4])<<8 | uint32(p[5])
				sr := uint16(min(65535, (pr*65535+a32/2)/a32))
				sg := uint16(min(65535, (pg*65535+a32/2)/a32))
				sb := uint16(min(65535, (pb*65535+a32/2)/a32))
				mr, mg, mb, ma := tex.modulate(bounds.Min.X+i, y, rasterScale, sr, sg, sb, pa)
				if ma == 0 {
					clear(p)
					continue
				}
				r, g, b := mul16(mr, ma), mul16(mg, ma), mul16(mb, ma)
				p[0], p[1] = uint8(r>>8), uint8(r)
				p[2], p[3] = uint8(g>>8), uint8(g)
				p[4], p[5] = uint8(b>>8), uint8(b)
				p[6], p[7] = uint8(ma>>8), uint8(ma)
			}
		}
	})
}
