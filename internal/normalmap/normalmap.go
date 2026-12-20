package normalmap

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
)

// Profile selects the 2.5D cross-sectional height profile derived from the SDF.
type Profile string

const (
	// ProfileDome produces a spherical hemisphere cross-section.
	ProfileDome Profile = "dome"
	// ProfilePillow produces a smooth cubic S-curve pillow cross-section.
	ProfilePillow Profile = "pillow"
	// ProfileBevel produces a linear chamfer rising to a flat plateau.
	ProfileBevel Profile = "bevel"
	// ProfileCylinder produces a cylindrical limb/hair profile along StrokeAngleRad.
	ProfileCylinder Profile = "cylinder"
	// ProfileFlat produces a frontal (0, 0, 1) interior with only a subtle outer
	// silhouette rim bevel (RimWidthPx, default 6px) — ideal for anime faces & eyes.
	ProfileFlat Profile = "flat"
	// ProfileFaceSDF produces a Genshin-style directional horizontal face plane
	// (soft symmetric left-right X normal ramp + subtle outer jaw/cheek rim bevel,
	// with zero vertical forehead/chin egg curvature).
	ProfileFaceSDF Profile = "face_sdf"
)

// Options controls 2.5D normal map and heightfield synthesis.
type Options struct {
	Profile        Profile
	RadiusPx       float64 // <= 0 auto-derives from max interior SDF clamped to [4, 64]
	RimWidthPx     float64 // <= 0 defaults to 6px; outer silhouette rim bevel width for flat/face_sdf profiles
	Strength       float64 // <= 0 defaults to 1.0
	InvertY        bool    // false = OpenGL (+Y up), true = DirectX (+Y down)
	AlphaThreshold uint8   // 0 defaults to 16
	StrokeAngleRad float64 // axis angle in radians for cylinder profile / anisotropic stroke bias
	Anisotropy     float64 // [0, 1] directional bias attenuating slope along StrokeAngleRad
	DepthBias      float64 // additive normalized layer thickness bias in [-1, 1]
	BlurPasses     int     // separable [1, 2, 1]/4 Gaussian height smoothing passes
}

// Result holds the generated tangent-space normal map, normalized heightfield,
// and maximum interior Euclidean radius in pixels.
type Result struct {
	Normal      *image.NRGBA
	Height      []float32
	MaxRadiusPx float32
}

const (
	defaultAutoRadiusMin = 4.0
	defaultAutoRadiusMax = 64.0
	defaultRimWidthPx    = 6.0
	defaultAlphaThresh   = uint8(16)
	bevelRampFraction    = 0.5
)

// Generate synthesizes a tangent-space 2.5D normal map and normalized heightfield
// from a layered RGBA/NRGBA part image.
func Generate(src *image.NRGBA, opts Options) (*Result, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("normalmap: source image is nil or empty")
	}

	profile := opts.Profile
	if profile == "" {
		profile = ProfileDome
	}
	switch profile {
	case ProfileDome, ProfilePillow, ProfileBevel, ProfileCylinder, ProfileFlat, ProfileFaceSDF:
	default:
		return nil, fmt.Errorf("normalmap: unknown profile %q", profile)
	}

	strength := opts.Strength
	if strength <= 0 {
		strength = 1.0
	}
	threshold := opts.AlphaThreshold
	if threshold == 0 {
		threshold = defaultAlphaThresh
	}
	anisotropy := clampFloat64(opts.Anisotropy, 0, 1)
	depthBias := clampFloat64(opts.DepthBias, -1, 1)
	blurPasses := opts.BlurPasses
	if blurPasses < 0 {
		blurPasses = 0
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	n := w * h

	alpha := make([]uint8, n)
	hasInside := false
	for y := 0; y < h; y++ {
		rowOff := src.PixOffset(b.Min.X, b.Min.Y+y)
		for x := 0; x < w; x++ {
			a := src.Pix[rowOff+x*4+3]
			alpha[y*w+x] = a
			if a >= threshold {
				hasInside = true
			}
		}
	}

	normalImg := image.NewNRGBA(image.Rect(0, 0, w, h))
	heightOut := make([]float32, n)

	// Transparent / empty-alpha fast path: neutral normals with preserved alpha.
	if !hasInside {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				a := alpha[y*w+x]
				normalImg.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: a})
			}
		}
		return &Result{
			Normal:      normalImg,
			Height:      heightOut,
			MaxRadiusPx: 0,
		}, nil
	}

	sdf := ComputeSignedDistance(alpha, w, h, threshold)

	var maxSDF float32
	for i := 0; i < n; i++ {
		if sdf[i] > maxSDF {
			maxSDF = sdf[i]
		}
	}

	radius := opts.RadiusPx
	if radius <= 0 {
		radius = clampFloat64(float64(maxSDF), defaultAutoRadiusMin, defaultAutoRadiusMax)
	}
	rimWidth := opts.RimWidthPx
	if rimWidth <= 0 {
		rimWidth = defaultRimWidthPx
	}

	// Select distance basis: isotropic 2D SDF or cross-section distance for cylinders.
	distField := sdf
	if profile == ProfileCylinder {
		distField = computeCrossSectionDistance(alpha, w, h, threshold, opts.StrokeAngleRad)
		if opts.RadiusPx <= 0 {
			var maxPerp float32
			for i := 0; i < n; i++ {
				if distField[i] > maxPerp {
					maxPerp = distField[i]
				}
			}
			if maxPerp > 0 {
				radius = clampFloat64(float64(maxPerp), defaultAutoRadiusMin, defaultAutoRadiusMax)
			}
		}
	}

	// For face-safe NPR profiles (ProfileFlat and ProfileFaceSDF), synthesize a
	// flat-plateau heightfield with a crisp outer silhouette rim bevel of width
	// rimWidth, plus (for ProfileFaceSDF) a symmetric horizontal face plane with
	// zero vertical egg curvature.
	if profile == ProfileFlat || profile == ProfileFaceSDF {
		return generateFaceSafeProfile(alpha, sdf, w, h, threshold, maxSDF, rimWidth, profile, strength, depthBias, blurPasses, opts.InvertY), nil
	}

	// Map distance to normalized height [0, 1].
	smoothH := make([]float64, n)
	for i := 0; i < n; i++ {
		if alpha[i] < threshold || distField[i] <= 0 {
			continue
		}
		t := clampFloat64(float64(distField[i])/radius, 0, 1)
		hv := evalProfile(profile, t)
		if depthBias != 0 {
			hv = clampFloat64(hv+depthBias, 0, 1)
		}
		smoothH[i] = hv
	}

	if blurPasses > 0 {
		blurFieldSeparable(smoothH, w, h, blurPasses)
	}

	for i := 0; i < n; i++ {
		if alpha[i] >= threshold {
			heightOut[i] = float32(clampFloat64(smoothH[i], 0, 1))
		}
	}

	// Precompute stroke axis (a) and cross-stroke (p) unit vectors for anisotropy.
	ax := math.Cos(opts.StrokeAngleRad)
	ay := math.Sin(opts.StrokeAngleRad)
	px := -ay
	py := ax
	heightScale := radius * strength

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			a := alpha[idx]
			if a < threshold {
				normalImg.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: a})
				continue
			}

			// 3x3 Scharr gradient on smoothH for strong rotational isotropy.
			gx, gy := scharrGradient(smoothH, w, h, x, y)
			gx *= heightScale
			gy *= heightScale

			if anisotropy > 0 {
				gPar := gx*ax + gy*ay
				gPerp := gx*px + gy*py
				gPar *= (1.0 - anisotropy)
				gx = gPar*ax + gPerp*px
				gy = gPar*ay + gPerp*py
			}

			// OpenGL tangent space (+X right, +Y up, +Z out of screen):
			// dH/dX = +gx => nx = -gx
			// dH/dY_gl = -gy => ny = +gy
			nx := -gx
			ny := gy
			if opts.InvertY {
				ny = -ny
			}
			nz := 1.0

			invLen := 1.0 / math.Sqrt(nx*nx+ny*ny+nz*nz)
			nx *= invLen
			ny *= invLen
			nz *= invLen

			normalImg.SetNRGBA(x, y, color.NRGBA{
				R: encodeNormalByte(nx),
				G: encodeNormalByte(ny),
				B: encodeNormalByte(nz),
				A: a,
			})
		}
	}

	return &Result{
		Normal:      normalImg,
		Height:      heightOut,
		MaxRadiusPx: maxSDF,
	}, nil
}

// generateFaceSafeProfile produces tangent-space normals for ProfileFlat and
// ProfileFaceSDF:
//   - ProfileFlat keeps exact (0, 0, 1) across the entire interior beyond the
//     outer rimWidth bevel, eliminating egg-head curvature on anime faces & eyes.
//   - ProfileFaceSDF adds a Genshin-style symmetric horizontal left-right normal
//     ramp with zero vertical forehead/chin curvature plus the outer rim bevel.
func generateFaceSafeProfile(
	alpha []uint8,
	sdf []float32,
	w, h int,
	threshold uint8,
	maxSDF float32,
	rimWidth float64,
	profile Profile,
	strength, depthBias float64,
	blurPasses int,
	invertY bool,
) *Result {
	n := w * h
	normalImg := image.NewNRGBA(image.Rect(0, 0, w, h))
	heightOut := make([]float32, n)

	// Build flat-plateau rim heightfield: hemisphere bevel over [0, rimWidth],
	// exact constant 1.0 across the entire interior.
	rimH := make([]float64, n)
	minX, maxX := w, -1
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			idx := row + x
			if alpha[idx] < threshold || sdf[idx] <= 0 {
				continue
			}
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			t := clampFloat64(float64(sdf[idx])/rimWidth, 0, 1)
			hv := evalProfile(ProfileDome, t)
			if depthBias != 0 {
				hv = clampFloat64(hv+depthBias, 0, 1)
			}
			rimH[idx] = hv
		}
	}

	if blurPasses > 0 {
		blurFieldSeparable(rimH, w, h, blurPasses)
	}

	// Horizontal face symmetry axis for ProfileFaceSDF.
	cx := 0.5 * float64(minX+maxX)
	halfW := 0.5 * float64(maxX-minX)
	if halfW < 1.0 {
		halfW = 1.0
	}
	planeStrength := clampFloat64(0.45*strength, 0, 0.75)

	// Scale rim slope proportionally to rimWidth so the outer 1..3px silhouette
	// bevel reaches crisp rim normals while interior plateau stays exact (0,0,1).
	rimScale := rimWidth * 1.5 * strength

	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			idx := row + x
			a := alpha[idx]
			if a < threshold {
				normalImg.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: a})
				continue
			}

			heightOut[idx] = float32(clampFloat64(rimH[idx], 0, 1))

			// Interior pixels well past the rim bevel have zero rim gradient.
			var nx, ny float64
			gx, gy := scharrGradient(rimH, w, h, x, y)
			if gx != 0 || gy != 0 {
				nx = -gx * rimScale
				ny = gy * rimScale
			}

			if profile == ProfileFaceSDF {
				// Symmetric horizontal left-right face plane with zero vertical
				// (Y) curvature across forehead, eyes, nose, cheeks, and chin.
				u := clampFloat64((float64(x)-cx)/halfW, -1, 1)
				nx += u * planeStrength
			}

			if invertY {
				ny = -ny
			}
			nz := 1.0

			invLen := 1.0 / math.Sqrt(nx*nx+ny*ny+nz*nz)
			nx *= invLen
			ny *= invLen
			nz *= invLen

			normalImg.SetNRGBA(x, y, color.NRGBA{
				R: encodeNormalByte(nx),
				G: encodeNormalByte(ny),
				B: encodeNormalByte(nz),
				A: a,
			})
		}
	}

	return &Result{
		Normal:      normalImg,
		Height:      heightOut,
		MaxRadiusPx: maxSDF,
	}
}

// EncodePNG encodes an NRGBA image deterministically to PNG bytes
// (suitable for Inochi2D part bump/normal texture slot textures[2]).
func EncodePNG(img *image.NRGBA) ([]byte, error) {
	if img == nil || img.Bounds().Empty() {
		return nil, errors.New("normalmap: image is nil or empty")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func evalProfile(p Profile, t float64) float64 {
	switch p {
	case ProfileDome, ProfileCylinder:
		// Exact hemisphere arc: sqrt(1 - (1 - t)^2) = sqrt(2t - t^2)
		v := 2.0*t - t*t
		if v <= 0 {
			return 0
		}
		return math.Sqrt(v)
	case ProfilePillow:
		// Smooth cubic S-curve: 3t^2 - 2t^3
		return t * t * (3.0 - 2.0*t)
	case ProfileBevel:
		// Linear chamfer up to bevelRampFraction, then flat plateau at 1.0
		if t >= bevelRampFraction {
			return 1.0
		}
		return t / bevelRampFraction
	default:
		return t
	}
}

// computeCrossSectionDistance computes the 1D interior distance to the nearest
// silhouette boundary perpendicular to axisAngleRad in O(W*H) time via two
// directional dynamic programming passes.
func computeCrossSectionDistance(alpha []uint8, w, h int, threshold uint8, axisAngleRad float64) []float32 {
	n := w * h
	out := make([]float32, n)

	// Perpendicular direction p = (-sin(theta), cos(theta)).
	px := -math.Sin(axisAngleRad)
	py := math.Cos(axisAngleRad)

	fwd := make([]float64, n)
	bwd := make([]float64, n)

	if math.Abs(px) >= math.Abs(py) {
		// Sweep along X with step (1, dy).
		dy := py / px
		ds := math.Hypot(1.0, dy)
		// Forward pass: x = 0..w-1
		for x := 0; x < w; x++ {
			for y := 0; y < h; y++ {
				idx := y*w + x
				if alpha[idx] < threshold {
					continue
				}
				prev := sampleColLinear(fwd, w, h, x-1, float64(y)-dy)
				if prev <= 0 {
					fwd[idx] = 0.5 * ds
				} else {
					fwd[idx] = prev + ds
				}
			}
		}
		// Backward pass: x = w-1..0
		for x := w - 1; x >= 0; x-- {
			for y := 0; y < h; y++ {
				idx := y*w + x
				if alpha[idx] < threshold {
					continue
				}
				next := sampleColLinear(bwd, w, h, x+1, float64(y)+dy)
				if next <= 0 {
					bwd[idx] = 0.5 * ds
				} else {
					bwd[idx] = next + ds
				}
			}
		}
	} else {
		// Sweep along Y with step (dx, 1).
		dx := px / py
		ds := math.Hypot(dx, 1.0)
		// Forward pass: y = 0..h-1
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if alpha[idx] < threshold {
					continue
				}
				prev := sampleRowLinear(fwd, w, h, float64(x)-dx, y-1)
				if prev <= 0 {
					fwd[idx] = 0.5 * ds
				} else {
					fwd[idx] = prev + ds
				}
			}
		}
		// Backward pass: y = h-1..0
		for y := h - 1; y >= 0; y-- {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if alpha[idx] < threshold {
					continue
				}
				next := sampleRowLinear(bwd, w, h, float64(x)+dx, y+1)
				if next <= 0 {
					bwd[idx] = 0.5 * ds
				} else {
					bwd[idx] = next + ds
				}
			}
		}
	}

	for i := 0; i < n; i++ {
		if alpha[i] < threshold {
			continue
		}
		d := fwd[i]
		if bwd[i] < d {
			d = bwd[i]
		}
		out[i] = float32(d)
	}
	return out
}

func sampleColLinear(buf []float64, w, h, x int, yf float64) float64 {
	if x < 0 || x >= w {
		return 0
	}
	y0 := int(math.Floor(yf))
	frac := yf - float64(y0)
	v0 := 0.0
	if y0 >= 0 && y0 < h {
		v0 = buf[y0*w+x]
	}
	if frac == 0 {
		return v0
	}
	y1 := y0 + 1
	v1 := 0.0
	if y1 >= 0 && y1 < h {
		v1 = buf[y1*w+x]
	}
	return v0*(1.0-frac) + v1*frac
}

func sampleRowLinear(buf []float64, w, h int, xf float64, y int) float64 {
	if y < 0 || y >= h {
		return 0
	}
	x0 := int(math.Floor(xf))
	frac := xf - float64(x0)
	v0 := 0.0
	if x0 >= 0 && x0 < w {
		v0 = buf[y*w+x0]
	}
	if frac == 0 {
		return v0
	}
	x1 := x0 + 1
	v1 := 0.0
	if x1 >= 0 && x1 < w {
		v1 = buf[y*w+x1]
	}
	return v0*(1.0-frac) + v1*frac
}

func blurFieldSeparable(field []float64, w, h, passes int) {
	tmp := make([]float64, w*h)
	for p := 0; p < passes; p++ {
		// Horizontal pass [1, 2, 1] / 4
		for y := 0; y < h; y++ {
			rowOff := y * w
			for x := 0; x < w; x++ {
				xm := x - 1
				if xm < 0 {
					xm = 0
				}
				xp := x + 1
				if xp >= w {
					xp = w - 1
				}
				tmp[rowOff+x] = 0.25*field[rowOff+xm] + 0.5*field[rowOff+x] + 0.25*field[rowOff+xp]
			}
		}
		// Vertical pass [1, 2, 1] / 4
		for y := 0; y < h; y++ {
			ym := y - 1
			if ym < 0 {
				ym = 0
			}
			yp := y + 1
			if yp >= h {
				yp = h - 1
			}
			r0 := ym * w
			r1 := y * w
			r2 := yp * w
			for x := 0; x < w; x++ {
				field[r1+x] = 0.25*tmp[r0+x] + 0.5*tmp[r1+x] + 0.25*tmp[r2+x]
			}
		}
	}
}

func scharrGradient(field []float64, w, h, x, y int) (gx, gy float64) {
	xm := x - 1
	if xm < 0 {
		xm = 0
	}
	xp := x + 1
	if xp >= w {
		xp = w - 1
	}
	ym := y - 1
	if ym < 0 {
		ym = 0
	}
	yp := y + 1
	if yp >= h {
		yp = h - 1
	}

	tl := field[ym*w+xm]
	tc := field[ym*w+x]
	tr := field[ym*w+xp]
	ml := field[y*w+xm]
	mr := field[y*w+xp]
	bl := field[yp*w+xm]
	bc := field[yp*w+x]
	br := field[yp*w+xp]

	gx = (3.0*tr + 10.0*mr + 3.0*br - 3.0*tl - 10.0*ml - 3.0*bl) / 32.0
	gy = (3.0*bl + 10.0*bc + 3.0*br - 3.0*tl - 10.0*tc - 3.0*tr) / 32.0
	return gx, gy
}

func encodeNormalByte(v float64) uint8 {
	c := math.Round((v*0.5 + 0.5) * 255.0)
	if c < 0 {
		return 0
	}
	if c > 255 {
		return 255
	}
	return uint8(c)
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
