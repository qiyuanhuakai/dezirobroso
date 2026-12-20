package normalmap

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
)

// LightMode selects the relighting model applied by Relight and RelightWithProtection.
type LightMode string

const (
	// LightModeAnime preserves already-painted anime shading with a warm high
	// ambient floor, warm shadow hue shift, double-shadow luminance guard, soft
	// highlight roll-off, and clean directional silhouette rim light.
	LightModeAnime LightMode = "anime"
	// LightModeRimOnly leaves painted interior albedo 100% intact and applies
	// only directional silhouette rim-light + gentle highlight lift along
	// light-facing edges.
	LightModeRimOnly LightMode = "rim_only"
	// LightModePhysical applies classic Lambertian multiply + Fresnel rim
	// lighting (suitable for flat unshaded albedos or dramatic lighting).
	LightModePhysical LightMode = "physical"
)

// LightConfig configures deterministic 2.5D CPU anime/cel/Lambert + rim relighting.
type LightConfig struct {
	Mode              LightMode  // "" defaults to LightModeAnime
	Dir               [3]float64 // light direction vector (toward light); normalized automatically
	LightColor        [3]float64 // directional light RGB multiplier
	AmbientColor      [3]float64 // ambient / shadow floor RGB multiplier
	ShadowTint        [3]float64 // anime shadow-side hue shift multiplier (e.g. warm peach/rose)
	DoubleShadowGuard float64    // [0, 1] reduces additional darkening on already-dark painted shadows (default 0.75 in anime mode)
	RimColor          [3]float64 // silhouette Fresnel rim light RGB
	RimPower          float64    // Fresnel falloff exponent (default 2.5 in anime/rim_only, 3.0 in physical)
	RimStrength       float64    // rim intensity (0 disables rim light)
	CelSteps          int        // 0 = smooth; >= 2 = quantized cel bands (1 treated as 2-tone)
	CelSmoothness     float64    // soft ramp width around cel band thresholds (default 0.06)
}

// DefaultLightConfig returns an anime-safe 2.5D relighting preset that preserves
// already-painted skin & palette clarity with warm ambient, rosy shadow tint,
// double-shadow guard, and clean directional silhouette rim lighting.
func DefaultLightConfig() LightConfig {
	return LightConfig{
		Mode:              LightModeAnime,
		Dir:               [3]float64{-0.5, 0.5, 0.7071067811865476},
		LightColor:        [3]float64{1.06, 1.02, 0.96},
		AmbientColor:      [3]float64{0.84, 0.80, 0.82},
		ShadowTint:        [3]float64{0.96, 0.84, 0.88},
		DoubleShadowGuard: 0.75,
		RimColor:          [3]float64{1.0, 0.96, 0.90},
		RimPower:          2.5,
		RimStrength:       0.28,
		CelSteps:          0,
		CelSmoothness:     0.06,
	}
}

// Relight performs deterministic CPU 2.5D relighting using a tangent-space normal
// map while preserving albedo alpha and anime palette clarity.
func Relight(albedo, normal *image.NRGBA, cfg LightConfig) (*image.NRGBA, error) {
	return RelightWithProtection(albedo, normal, nil, cfg)
}

// RelightWithProtection performs deterministic CPU 2.5D relighting with an
// optional per-pixel protection mask (length >= W*H, values in [0, 1]).
// Protected pixels (such as anime eyes, irises, blush, mouth, and face interior)
// are shielded from darkening/color distortion while still permitting clean
// directional silhouette rim-light.
func RelightWithProtection(albedo, normal *image.NRGBA, protection []float32, cfg LightConfig) (*image.NRGBA, error) {
	if albedo == nil || albedo.Bounds().Empty() {
		return nil, errors.New("normalmap: albedo image is nil or empty")
	}
	if normal == nil || normal.Bounds().Empty() {
		return nil, errors.New("normalmap: normal image is nil or empty")
	}

	ab := albedo.Bounds()
	nb := normal.Bounds()
	w, h := ab.Dx(), ab.Dy()
	if w != nb.Dx() || h != nb.Dy() {
		return nil, fmt.Errorf("normalmap: albedo (%dx%d) and normal (%dx%d) dimensions mismatch",
			w, h, nb.Dx(), nb.Dy())
	}
	if len(protection) > 0 && len(protection) < w*h {
		return nil, fmt.Errorf("normalmap: protection mask length (%d) smaller than image pixels (%d)",
			len(protection), w*h)
	}

	mode := cfg.Mode
	if mode == "" {
		mode = LightModeAnime
	}
	switch mode {
	case LightModeAnime, LightModeRimOnly, LightModePhysical:
	default:
		return nil, fmt.Errorf("normalmap: unknown light mode %q", mode)
	}

	def := DefaultLightConfig()

	// Normalize light direction (default upper-left-front OpenGL tangent space).
	lx, ly, lz := cfg.Dir[0], cfg.Dir[1], cfg.Dir[2]
	lLen := math.Sqrt(lx*lx + ly*ly + lz*lz)
	if lLen <= 1e-12 {
		lx, ly, lz = def.Dir[0], def.Dir[1], def.Dir[2]
		lLen = math.Sqrt(lx*lx + ly*ly + lz*lz)
	}
	lx /= lLen
	ly /= lLen
	lz /= lLen
	lxyLen := math.Hypot(lx, ly)

	// Resolve per-mode defaults when colors/guard are left zero-valued.
	zeroColors := cfg.LightColor == ([3]float64{}) && cfg.AmbientColor == ([3]float64{})
	lightCol := cfg.LightColor
	ambientCol := cfg.AmbientColor
	shadowTint := cfg.ShadowTint
	doubleGuard := cfg.DoubleShadowGuard

	switch mode {
	case LightModePhysical:
		if zeroColors {
			lightCol = [3]float64{0.70, 0.70, 0.65}
			ambientCol = [3]float64{0.35, 0.35, 0.42}
		}
	case LightModeRimOnly:
		if lightCol == ([3]float64{}) {
			lightCol = def.LightColor
		}
	case LightModeAnime:
		if zeroColors {
			lightCol = def.LightColor
			ambientCol = def.AmbientColor
			if shadowTint == ([3]float64{}) {
				shadowTint = def.ShadowTint
			}
			if doubleGuard == 0 {
				doubleGuard = def.DoubleShadowGuard
			}
		} else {
			if lightCol == ([3]float64{}) {
				lightCol = def.LightColor
			}
			if ambientCol == ([3]float64{}) {
				ambientCol = def.AmbientColor
			}
			if shadowTint == ([3]float64{}) {
				shadowTint = [3]float64{1, 1, 1}
			}
		}
	}
	if doubleGuard < 0 {
		doubleGuard = 0
	} else if doubleGuard > 1 {
		doubleGuard = 1
	}

	rimCol := cfg.RimColor
	rimStrength := cfg.RimStrength
	rimPower := cfg.RimPower
	if mode == LightModeRimOnly && rimStrength == 0 && rimPower == 0 && rimCol == ([3]float64{}) {
		rimCol = def.RimColor
		rimPower = def.RimPower
		rimStrength = def.RimStrength
	}
	if rimStrength < 0 {
		rimStrength = 0
	}
	if rimStrength > 0 && rimCol == ([3]float64{}) {
		rimCol = def.RimColor
	}
	if rimPower <= 0 {
		if mode == LightModePhysical {
			rimPower = 3.0
		} else {
			rimPower = def.RimPower
		}
	}

	celSteps := cfg.CelSteps
	if celSteps == 1 {
		celSteps = 2
	}
	celSmooth := cfg.CelSmoothness
	if celSmooth <= 0 {
		celSmooth = 0.06
	}
	celSmooth = clampFloat64(celSmooth, 0.001, 0.5)

	shadowFloor := [3]float64{
		ambientCol[0] * shadowTint[0],
		ambientCol[1] * shadowTint[1],
		ambientCol[2] * shadowTint[2],
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))

	for y := 0; y < h; y++ {
		aRow := albedo.PixOffset(ab.Min.X, ab.Min.Y+y)
		nRow := normal.PixOffset(nb.Min.X, nb.Min.Y+y)
		pRow := y * w
		for x := 0; x < w; x++ {
			aOff := aRow + x*4
			a := albedo.Pix[aOff+3]
			if a == 0 {
				out.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 0})
				continue
			}

			nOff := nRow + x*4
			nx := (float64(normal.Pix[nOff+0])/255.0)*2.0 - 1.0
			ny := (float64(normal.Pix[nOff+1])/255.0)*2.0 - 1.0
			nz := (float64(normal.Pix[nOff+2])/255.0)*2.0 - 1.0
			nLen := math.Sqrt(nx*nx + ny*ny + nz*nz)
			if nLen > 1e-12 {
				nx /= nLen
				ny /= nLen
				nz /= nLen
			} else {
				nx, ny, nz = 0, 0, 1
			}

			var prot float64
			if len(protection) > 0 {
				prot = clampFloat64(float64(protection[pRow+x]), 0, 1)
			}

			ar := float64(albedo.Pix[aOff+0]) / 255.0
			ag := float64(albedo.Pix[aOff+1]) / 255.0
			abv := float64(albedo.Pix[aOff+2]) / 255.0

			ndotv := clampFloat64(nz, 0, 1)

			var rr, rg, rb float64

			switch mode {
			case LightModePhysical:
				ndotl := clampFloat64(nx*lx+ny*ly+nz*lz, 0, 1)
				diffuse := ndotl
				if celSteps >= 2 {
					diffuse = evalCelRamp(ndotl, celSteps, celSmooth)
				}
				rim := 0.0
				if rimStrength > 0 {
					rim = math.Pow(1.0-ndotv, rimPower) * rimStrength
				}
				mr := ambientCol[0] + diffuse*lightCol[0]
				mg := ambientCol[1] + diffuse*lightCol[1]
				mb := ambientCol[2] + diffuse*lightCol[2]
				if prot > 0 {
					if mr < 1.0 {
						mr += (1.0 - mr) * prot
					}
					if mg < 1.0 {
						mg += (1.0 - mg) * prot
					}
					if mb < 1.0 {
						mb += (1.0 - mb) * prot
					}
				}
				rr = ar*mr + rim*rimCol[0]
				rg = ag*mg + rim*rimCol[1]
				rb = abv*mb + rim*rimCol[2]

			case LightModeRimOnly:
				fresnel := math.Pow(1.0-ndotv, rimPower)
				dirMask := directionalRimMask(nx, ny, lx, ly, lxyLen)
				rim := fresnel * dirMask * rimStrength
				edgeLift := fresnel * dirMask * 0.12 * (1.0 - 0.5*prot)
				rr = softHighlightShoulder(ar*(1.0+edgeLift*lightCol[0])+rim*rimCol[0], ar)
				rg = softHighlightShoulder(ag*(1.0+edgeLift*lightCol[1])+rim*rimCol[1], ag)
				rb = softHighlightShoulder(abv*(1.0+edgeLift*lightCol[2])+rim*rimCol[2], abv)

			case LightModeAnime:
				ndotl := clampFloat64(nx*lx+ny*ly+nz*lz, 0, 1)
				diffuse := ndotl
				if celSteps >= 2 {
					diffuse = evalCelRamp(ndotl, celSteps, celSmooth)
				}

				// Smoothly interpolate between warm shadow floor and gentle key-lit target.
				mr := shadowFloor[0] + diffuse*(lightCol[0]-shadowFloor[0])
				mg := shadowFloor[1] + diffuse*(lightCol[1]-shadowFloor[1])
				mb := shadowFloor[2] + diffuse*(lightCol[2]-shadowFloor[2])

				// Double-shadow guard: protect already-dark painted shadows (lum < 0.55)
				// from double-darkening into mud.
				if doubleGuard > 0 {
					lum := 0.299*ar + 0.587*ag + 0.114*abv
					if lum < 0.55 {
						darkMask := 1.0 - smoothstep(0.12, 0.55, lum)
						suppress := doubleGuard * darkMask
						if mr < 1.0 {
							mr += (1.0 - mr) * suppress
						}
						if mg < 1.0 {
							mg += (1.0 - mg) * suppress
						}
						if mb < 1.0 {
							mb += (1.0 - mb) * suppress
						}
					}
				}

				// Face / eye / feature protection shields interior features from darkening
				// or tint shift while still letting outer silhouette rim-light apply cleanly.
				if prot > 0 {
					mr = mr + (1.0-mr)*prot
					mg = mg + (1.0-mg)*prot
					mb = mb + (1.0-mb)*prot
				}

				// Directional silhouette rim light ONLY on edges facing the light.
				rim := 0.0
				if rimStrength > 0 {
					fresnel := math.Pow(1.0-ndotv, rimPower)
					if fresnel > 0 {
						dirMask := directionalRimMask(nx, ny, lx, ly, lxyLen)
						rim = fresnel * dirMask * rimStrength
					}
				}

				rr = softHighlightShoulder(ar*mr+rim*rimCol[0], ar)
				rg = softHighlightShoulder(ag*mg+rim*rimCol[1], ag)
				rb = softHighlightShoulder(abv*mb+rim*rimCol[2], abv)
			}

			out.SetNRGBA(x, y, color.NRGBA{
				R: unitToByte(rr),
				G: unitToByte(rg),
				B: unitToByte(rb),
				A: a,
			})
		}
	}

	return out, nil
}

// directionalRimMask returns a smooth [0, 1] mask isolating silhouette normals
// that face toward the light's 2D XY projection so rim light lands cleanly on
// light-facing edges without glowing on shadow-facing edges.
func directionalRimMask(nx, ny, lx, ly, lxyLen float64) float64 {
	if lxyLen <= 1e-6 {
		return 0.5
	}
	nxyLen := math.Hypot(nx, ny)
	if nxyLen <= 1e-6 {
		return 0.0
	}
	align := (nx*lx + ny*ly) / (nxyLen * lxyLen)
	return smoothstep(-0.05, 0.55, align)
}

// softHighlightShoulder applies a C1-continuous highlight roll-off above 0.85
// (never compressing below orig) so bright whites and eye highlights never
// hard-clip or dim while warm key lifts stay silky smooth.
func softHighlightShoulder(val, orig float64) float64 {
	if val <= 0 {
		return 0
	}
	const knee = 0.85
	if val <= knee || val <= orig {
		return clampFloat64(val, 0, 1)
	}
	base := knee
	if orig > base {
		base = orig
	}
	if base >= 1.0 {
		return 1.0
	}
	headroom := 1.0 - base
	excess := val - base
	return base + headroom*(excess/(excess+headroom))
}

func evalCelRamp(ndotl float64, steps int, smoothness float64) float64 {
	// steps >= 2 produces `steps` plateaus spaced across [0, 1] with smooth
	// anti-aliased transitions at thresholds k/steps (k = 1..steps-1).
	halfW := smoothness * 0.5 / float64(steps)
	sum := 0.0
	for k := 1; k < steps; k++ {
		thresh := float64(k) / float64(steps)
		sum += smoothstep(thresh-halfW, thresh+halfW, ndotl)
	}
	return sum / float64(steps-1)
}

func smoothstep(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := clampFloat64((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3.0 - 2.0*t)
}

func unitToByte(v float64) uint8 {
	c := math.Round(clampFloat64(v, 0, 1) * 255.0)
	return uint8(c)
}
