package normalmap

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
)

// LightConfig configures deterministic 2.5D CPU cel/Lambert + rim relighting.
type LightConfig struct {
	Dir           [3]float64 // light direction vector (toward light); normalized automatically
	LightColor    [3]float64 // directional light RGB multiplier
	AmbientColor  [3]float64 // ambient shadow RGB multiplier
	RimColor      [3]float64 // silhouette Fresnel rim light RGB
	RimPower      float64    // Fresnel falloff exponent (default 3.0)
	RimStrength   float64    // rim intensity (0 disables rim light)
	CelSteps      int        // 0 = smooth Lambert; >= 2 = quantized cel bands (1 treated as 2-tone)
	CelSmoothness float64    // soft ramp width around cel band thresholds (default 0.06)
}

// DefaultLightConfig returns a clean anime 2.5D key-light + cool ambient + rim preset.
func DefaultLightConfig() LightConfig {
	return LightConfig{
		Dir:           [3]float64{-0.5, 0.5, 0.7071067811865476},
		LightColor:    [3]float64{0.70, 0.70, 0.65},
		AmbientColor:  [3]float64{0.35, 0.35, 0.42},
		RimColor:      [3]float64{1.0, 0.96, 0.90},
		RimPower:      3.0,
		RimStrength:   0.35,
		CelSteps:      0,
		CelSmoothness: 0.06,
	}
}

// Relight performs deterministic CPU 2.5D Lambert/cel and Fresnel rim relighting
// using a tangent-space normal map while preserving albedo alpha and anime palette clarity.
func Relight(albedo, normal *image.NRGBA, cfg LightConfig) (*image.NRGBA, error) {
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

	// Normalize light direction (default upper-left-front OpenGL tangent space).
	lx, ly, lz := cfg.Dir[0], cfg.Dir[1], cfg.Dir[2]
	lLen := math.Sqrt(lx*lx + ly*ly + lz*lz)
	if lLen <= 1e-12 {
		def := DefaultLightConfig()
		lx, ly, lz = def.Dir[0], def.Dir[1], def.Dir[2]
		lLen = math.Sqrt(lx*lx + ly*ly + lz*lz)
	}
	lx /= lLen
	ly /= lLen
	lz /= lLen

	lightCol := cfg.LightColor
	ambientCol := cfg.AmbientColor
	if lightCol == ([3]float64{}) && ambientCol == ([3]float64{}) {
		def := DefaultLightConfig()
		lightCol = def.LightColor
		ambientCol = def.AmbientColor
	}

	rimCol := cfg.RimColor
	rimStrength := cfg.RimStrength
	if rimStrength < 0 {
		rimStrength = 0
	}
	if rimStrength > 0 && rimCol == ([3]float64{}) {
		rimCol = [3]float64{1, 1, 1}
	}
	rimPower := cfg.RimPower
	if rimPower <= 0 {
		rimPower = 3.0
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

	out := image.NewNRGBA(image.Rect(0, 0, w, h))

	for y := 0; y < h; y++ {
		aRow := albedo.PixOffset(ab.Min.X, ab.Min.Y+y)
		nRow := normal.PixOffset(nb.Min.X, nb.Min.Y+y)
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

			ndotl := nx*lx + ny*ly + nz*lz
			if ndotl < 0 {
				ndotl = 0
			} else if ndotl > 1 {
				ndotl = 1
			}

			diffuse := ndotl
			if celSteps >= 2 {
				diffuse = evalCelRamp(ndotl, celSteps, celSmooth)
			}

			rim := 0.0
			if rimStrength > 0 {
				ndotv := nz
				if ndotv < 0 {
					ndotv = 0
				} else if ndotv > 1 {
					ndotv = 1
				}
				rim = math.Pow(1.0-ndotv, rimPower) * rimStrength
			}

			ar := float64(albedo.Pix[aOff+0]) / 255.0
			ag := float64(albedo.Pix[aOff+1]) / 255.0
			abv := float64(albedo.Pix[aOff+2]) / 255.0

			rr := ar*(ambientCol[0]+diffuse*lightCol[0]) + rim*rimCol[0]
			rg := ag*(ambientCol[1]+diffuse*lightCol[1]) + rim*rimCol[1]
			rb := abv*(ambientCol[2]+diffuse*lightCol[2]) + rim*rimCol[2]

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
