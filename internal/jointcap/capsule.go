package jointcap

import (
	"errors"
	"image"
	"image/color"
	"math"
)

// JointKind identifies the anatomical joint category being split.
type JointKind string

const (
	JointElbow    JointKind = "elbow"
	JointKnee     JointKind = "knee"
	JointWrist    JointKind = "wrist"
	JointShoulder JointKind = "shoulder"
	JointFinger   JointKind = "finger"
)

// Options configures concentric capsule joint splitting and crease generation.
type Options struct {
	Kind           JointKind
	JointCenter    [2]float64
	AutoCenter     bool
	RadiusPx       float64
	OverlapRatio   float64
	FeatherPx      float64
	BleedMarginPx  int
	GenerateCrease bool
	CreaseColor    [3]uint8
	CreaseOpacity  float64
	AlphaThreshold uint8
}

// SplitResult holds the split limb halves, optional multiply crease, geometry,
// tight opaque bounds, and built-in rotation gap verification results.
type SplitResult struct {
	Proximal             *image.NRGBA
	Distal               *image.NRGBA
	Crease               *image.NRGBA
	JointCenter          [2]float64
	AxisDir              [2]float64
	RadiusPx             float64
	LimbWidthPx          float64
	OverlapRatio         float64
	ProximalBounds       image.Rectangle
	DistalBounds         image.Rectangle
	CreaseBounds         image.Rectangle
	MaxRotationTestedDeg float64
	ZeroGapVerified      bool
}

// DefaultOptions returns sensible defaults for elbow/limb capsule splitting.
func DefaultOptions() Options {
	return Options{
		Kind:           JointElbow,
		OverlapRatio:   0.58,
		FeatherPx:      2.0,
		BleedMarginPx:  4,
		GenerateCrease: true,
		CreaseColor:    [3]uint8{96, 70, 92},
		CreaseOpacity:  0.38,
		AlphaThreshold: 16,
	}
}

// SplitJointCapsule splits an NRGBA limb or finger image into overlapping
// proximal and distal halves around a concentric circular cap, applies RGB
// alpha bleed to prevent dark seams, optionally generates a multiply crease
// layer, and verifies ±90° rotation gap freedom.
func SplitJointCapsule(img *image.NRGBA, opts Options) (*SplitResult, error) {
	if img == nil {
		return nil, errors.New("jointcap: input image is nil")
	}
	b := img.Bounds()
	if b.Empty() {
		return nil, errors.New("jointcap: input image has empty bounds")
	}

	opts = normalizeOptions(opts)

	cx, cy, axis, err := estimateAxisAndCentroid(img, opts.AlphaThreshold)
	if err != nil {
		return nil, err
	}

	center := opts.JointCenter
	if opts.AutoCenter || (center[0] == 0 && center[1] == 0) {
		center = [2]float64{cx, cy}
	}

	limbWidth := measureLimbWidth(img, center, axis, opts.AlphaThreshold)
	radius := opts.RadiusPx
	if radius <= 0 {
		radius = limbWidth * opts.OverlapRatio
	}
	if radius < 1.0 {
		radius = 1.0
	}

	prox := image.NewNRGBA(b)
	dist := image.NewNRGBA(b)

	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			off := img.PixOffset(x, y)
			r := img.Pix[off]
			g := img.Pix[off+1]
			bl := img.Pix[off+2]
			a := img.Pix[off+3]
			if a == 0 {
				continue
			}

			px := float64(x) + 0.5 - center[0]
			py := float64(y) + 0.5 - center[1]
			s := px*axis[0] + py*axis[1]
			d := math.Hypot(px, py)

			pf := halfCoverage(s, d, radius, opts.FeatherPx, true)
			df := halfCoverage(s, d, radius, opts.FeatherPx, false)

			pa := uint8(math.Round(float64(a) * pf))
			da := uint8(math.Round(float64(a) * df))

			pOff := prox.PixOffset(x, y)
			if pa > 0 {
				prox.Pix[pOff] = r
				prox.Pix[pOff+1] = g
				prox.Pix[pOff+2] = bl
				prox.Pix[pOff+3] = pa
			}

			dOff := dist.PixOffset(x, y)
			if da > 0 {
				dist.Pix[dOff] = r
				dist.Pix[dOff+1] = g
				dist.Pix[dOff+2] = bl
				dist.Pix[dOff+3] = da
			}
		}
	}

	if opts.BleedMarginPx > 0 {
		bleedRGB(prox, opts.BleedMarginPx)
		bleedRGB(dist, opts.BleedMarginPx)
	}

	var crease *image.NRGBA
	var creaseBounds image.Rectangle
	if opts.GenerateCrease {
		crease = generateCreaseLayer(img, center, axis, limbWidth, radius, opts)
		creaseBounds = opaqueBounds(crease)
	}

	proxBounds := opaqueBounds(prox)
	distBounds := opaqueBounds(dist)

	const maxRotDeg = 90.0
	zeroGap := verifyZeroGap(img, prox, dist, center, axis, limbWidth, radius, opts.AlphaThreshold)

	return &SplitResult{
		Proximal:             prox,
		Distal:               dist,
		Crease:               crease,
		JointCenter:          center,
		AxisDir:              axis,
		RadiusPx:             radius,
		LimbWidthPx:          limbWidth,
		OverlapRatio:         opts.OverlapRatio,
		ProximalBounds:       proxBounds,
		DistalBounds:         distBounds,
		CreaseBounds:         creaseBounds,
		MaxRotationTestedDeg: maxRotDeg,
		ZeroGapVerified:      zeroGap,
	}, nil
}

func normalizeOptions(opts Options) Options {
	if opts.Kind == "" {
		opts.Kind = JointElbow
	}
	if opts.OverlapRatio <= 0 {
		opts.OverlapRatio = 0.58
	}
	if opts.OverlapRatio < 0.35 {
		opts.OverlapRatio = 0.35
	} else if opts.OverlapRatio > 0.95 {
		opts.OverlapRatio = 0.95
	}
	if opts.FeatherPx < 0 {
		opts.FeatherPx = 0
	}
	if opts.BleedMarginPx < 0 {
		opts.BleedMarginPx = 0
	}
	if opts.AlphaThreshold == 0 {
		opts.AlphaThreshold = 16
	}
	if opts.CreaseOpacity < 0 {
		opts.CreaseOpacity = 0
	} else if opts.CreaseOpacity > 1 {
		opts.CreaseOpacity = 1
	}
	return opts
}

func estimateAxisAndCentroid(img *image.NRGBA, alphaThreshold uint8) (float64, float64, [2]float64, error) {
	b := img.Bounds()
	var sumW, sumX, sumY float64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := img.Pix[img.PixOffset(x, y)+3]
			if a < alphaThreshold {
				continue
			}
			w := float64(a) / 255.0
			sumW += w
			sumX += w * (float64(x) + 0.5)
			sumY += w * (float64(y) + 0.5)
		}
	}
	if sumW == 0 {
		return 0, 0, [2]float64{}, errors.New("jointcap: no opaque pixels above alpha threshold")
	}

	cx := sumX / sumW
	cy := sumY / sumW

	var cxx, cxy, cyy float64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := img.Pix[img.PixOffset(x, y)+3]
			if a < alphaThreshold {
				continue
			}
			w := float64(a) / 255.0
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			cxx += w * dx * dx
			cxy += w * dx * dy
			cyy += w * dy * dy
		}
	}

	cxx /= sumW
	cxy /= sumW
	cyy /= sumW

	var axis [2]float64
	if math.Abs(cxy) < 1e-9 && math.Abs(cxx-cyy) < 1e-9 {
		axis = [2]float64{0, 1}
	} else {
		theta := 0.5 * math.Atan2(2.0*cxy, cxx-cyy)
		axis = [2]float64{math.Cos(theta), math.Sin(theta)}
	}

	mag := math.Hypot(axis[0], axis[1])
	if mag < 1e-12 {
		axis = [2]float64{0, 1}
	} else {
		axis[0] /= mag
		axis[1] /= mag
	}

	// Deterministic orientation: prefer +Y, or +X if horizontal.
	if axis[1] < -1e-6 || (math.Abs(axis[1]) <= 1e-6 && axis[0] < 0) {
		axis[0] = -axis[0]
		axis[1] = -axis[1]
	}

	return cx, cy, axis, nil
}

func measureLimbWidth(img *image.NRGBA, center, axis [2]float64, alphaThreshold uint8) float64 {
	b := img.Bounds()
	perp := [2]float64{-axis[1], axis[0]}

	measureBand := func(bandHalf float64, all bool) (float64, bool) {
		tMin := math.Inf(1)
		tMax := math.Inf(-1)
		found := false
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				a := img.Pix[img.PixOffset(x, y)+3]
				if a < alphaThreshold {
					continue
				}
				px := float64(x) + 0.5 - center[0]
				py := float64(y) + 0.5 - center[1]
				if !all {
					s := px*axis[0] + py*axis[1]
					if math.Abs(s) > bandHalf {
						continue
					}
				}
				t := px*perp[0] + py*perp[1]
				if t < tMin {
					tMin = t
				}
				if t > tMax {
					tMax = t
				}
				found = true
			}
		}
		if !found {
			return 0, false
		}
		w := (tMax - tMin) + 1.0
		if w < 1.0 {
			w = 1.0
		}
		return w, true
	}

	for _, band := range []float64{2.0, 6.0, 12.0} {
		if w, ok := measureBand(band, false); ok {
			return w
		}
	}
	w, _ := measureBand(0, true)
	if w < 1.0 {
		return 1.0
	}
	return w
}

func halfCoverage(s, d, radius, feather float64, isProximal bool) float64 {
	inHalf := s <= 0
	if !isProximal {
		inHalf = s >= 0
	}
	if inHalf || d <= radius {
		return 1.0
	}
	if feather <= 0 {
		return 0.0
	}
	// Distance outside the union of the half-plane and the concentric disk.
	distPastPlane := math.Abs(s)
	distPastCap := d - radius
	distOut := distPastPlane
	if distPastCap < distOut {
		distOut = distPastCap
	}
	if distOut >= feather {
		return 0.0
	}
	return 1.0 - smoothstep(0, feather, distOut)
}

func smoothstep(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1.0
		}
		return 0.0
	}
	t := (x - edge0) / (edge1 - edge0)
	if t <= 0 {
		return 0.0
	}
	if t >= 1 {
		return 1.0
	}
	return t * t * (3.0 - 2.0*t)
}

// bleedRGB dilates RGB color from opaque pixels into adjacent transparent
// pixels (keeping their alpha at 0) for marginPx iterations to avoid dark
// halo artifacts during texture filtering.
func bleedRGB(img *image.NRGBA, marginPx int) {
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	n := w * h
	if n == 0 || marginPx <= 0 {
		return
	}

	filled := make([]bool, n)
	nextFilled := make([]bool, n)
	rgb := make([][3]uint8, n)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := img.PixOffset(b.Min.X+x, b.Min.Y+y)
			idx := y*w + x
			if img.Pix[off+3] > 0 {
				filled[idx] = true
				rgb[idx] = [3]uint8{img.Pix[off], img.Pix[off+1], img.Pix[off+2]}
			}
		}
	}

	type pendingPixel struct {
		idx int
		c   [3]uint8
	}
	var updates []pendingPixel

	for iter := 0; iter < marginPx; iter++ {
		copy(nextFilled, filled)
		updates = updates[:0]

		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if filled[idx] {
					continue
				}
				var sr, sg, sb, count int
				for dy := -1; dy <= 1; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nx := x + dx
						if nx < 0 || nx >= w {
							continue
						}
						nIdx := ny*w + nx
						if filled[nIdx] {
							sr += int(rgb[nIdx][0])
							sg += int(rgb[nIdx][1])
							sb += int(rgb[nIdx][2])
							count++
						}
					}
				}
				if count > 0 {
					c := [3]uint8{
						uint8(sr / count),
						uint8(sg / count),
						uint8(sb / count),
					}
					updates = append(updates, pendingPixel{idx: idx, c: c})
					nextFilled[idx] = true
				}
			}
		}

		if len(updates) == 0 {
			break
		}
		for _, u := range updates {
			rgb[u.idx] = u.c
			y := u.idx / w
			x := u.idx % w
			off := img.PixOffset(b.Min.X+x, b.Min.Y+y)
			img.Pix[off] = u.c[0]
			img.Pix[off+1] = u.c[1]
			img.Pix[off+2] = u.c[2]
			// Keep alpha at 0 so silhouette and opaque bounds are preserved.
		}
		copy(filled, nextFilled)
	}
}

func generateCreaseLayer(src *image.NRGBA, center, axis [2]float64, limbWidth, radius float64, opts Options) *image.NRGBA {
	b := src.Bounds()
	crease := image.NewNRGBA(b)
	if opts.CreaseOpacity <= 0 {
		return crease
	}

	perp := [2]float64{-axis[1], axis[0]}
	halfLen := math.Max(0.5*limbWidth*0.92, radius*0.5)
	if halfLen < 1.0 {
		halfLen = 1.0
	}
	curveAmp := math.Max(1.5, 0.14*radius)
	thickness := math.Max(1.5, 0.12*radius)
	sigma := thickness * 0.6

	cr := opts.CreaseColor[0]
	cg := opts.CreaseColor[1]
	cb := opts.CreaseColor[2]

	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			srcA := src.Pix[src.PixOffset(x, y)+3]
			if srcA == 0 {
				continue
			}

			px := float64(x) + 0.5 - center[0]
			py := float64(y) + 0.5 - center[1]
			s := px*axis[0] + py*axis[1]
			t := px*perp[0] + py*perp[1]

			u := t / halfLen
			if math.Abs(u) >= 1.0 {
				continue
			}

			// Crescent arc curve perpendicular to the limb axis.
			sCurve := curveAmp * (u*u - 0.5)
			ds := s - sCurve
			band := math.Exp(-(ds * ds) / (2.0 * sigma * sigma))
			taper := 1.0 - u*u
			alpha := opts.CreaseOpacity * band * taper * (float64(srcA) / 255.0)
			if alpha <= 0 {
				continue
			}
			aByte := uint8(math.Round(alpha * 255.0))
			if aByte == 0 {
				continue
			}
			crease.SetNRGBA(x, y, color.NRGBA{R: cr, G: cg, B: cb, A: aByte})
		}
	}
	return crease
}

func opaqueBounds(img *image.NRGBA) image.Rectangle {
	if img == nil {
		return image.Rectangle{}
	}
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	found := false

	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.Pix[img.PixOffset(x, y)+3] > 0 {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y+1 > maxY {
					maxY = y + 1
				}
				found = true
			}
		}
	}
	if !found {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX, maxY)
}

func verifyZeroGap(src, prox, dist *image.NRGBA, center, axis [2]float64, limbWidth, radius float64, alphaThreshold uint8) bool {
	anglesDeg := [...]float64{-90, -60, -30, 0, 30, 60, 90}
	perp := [2]float64{-axis[1], axis[0]}

	coreHalfWidth := 0.38 * limbWidth
	coreHalfLen := 0.25 * limbWidth
	coreRadius := math.Min(0.42*limbWidth, 0.85*radius)
	if coreRadius < 0.5 {
		return true
	}

	b := src.Bounds()
	minAlpha := float64(alphaThreshold)

	for _, deg := range anglesDeg {
		rad := deg * math.Pi / 180.0
		cosA := math.Cos(-rad)
		sinA := math.Sin(-rad)

		for y := b.Min.Y; y < b.Max.Y; y++ {
			py := float64(y) + 0.5 - center[1]
			for x := b.Min.X; x < b.Max.X; x++ {
				px := float64(x) + 0.5 - center[0]
				if math.Hypot(px, py) > coreRadius {
					continue
				}
				s := px*axis[0] + py*axis[1]
				if math.Abs(s) > coreHalfLen {
					continue
				}
				t := px*perp[0] + py*perp[1]
				if math.Abs(t) > coreHalfWidth {
					continue
				}
				if src.Pix[src.PixOffset(x, y)+3] < alphaThreshold {
					continue
				}

				proxA := float64(prox.Pix[prox.PixOffset(x, y)+3])

				// Rotate point back by -deg around center to sample rotated Distal.
				rx := center[0] + px*cosA - py*sinA
				ry := center[1] + px*sinA + py*cosA
				distA := sampleAlphaBilinear(dist, rx, ry)

				// Porter-Duff source-over combined alpha.
				p := proxA / 255.0
				d := distA / 255.0
				combined := (p + d*(1.0-p)) * 255.0
				if combined+0.5 < minAlpha {
					return false
				}
			}
		}
	}
	return true
}

func sampleAlphaBilinear(img *image.NRGBA, fx, fy float64) float64 {
	b := img.Bounds()
	gx := fx - 0.5
	gy := fy - 0.5

	x0 := int(math.Floor(gx))
	y0 := int(math.Floor(gy))
	tx := gx - float64(x0)
	ty := gy - float64(y0)

	at := func(x, y int) float64 {
		if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
			return 0
		}
		return float64(img.Pix[img.PixOffset(x, y)+3])
	}

	a00 := at(x0, y0)
	a10 := at(x0+1, y0)
	a01 := at(x0, y0+1)
	a11 := at(x0+1, y0+1)

	top := a00*(1-tx) + a10*tx
	bot := a01*(1-tx) + a11*tx
	return top*(1-ty) + bot*ty
}
