package pilot

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
)

const (
	minSmudgeRadius   = 0.5
	maxSmudgeRadius   = 256.0
	minSmudgeSpacing  = 0.5
	maxSmudgeSpacing  = 128.0
	maxSmudgeStations = 8192
)

// SmudgeBrush defines a deterministic wet-drag smudge stroke along a vector path.
type SmudgeBrush struct {
	Path          string    `json:"path"`
	Radius        float64   `json:"radius_px"`
	Strength      float64   `json:"strength"`
	Spacing       float64   `json:"spacing_px,omitempty"`
	Hardness      float64   `json:"hardness,omitempty"`
	Charge        float64   `json:"charge,omitempty"`
	PressureWidth []float64 `json:"pressure_width,omitempty"`
}

// Clone returns a deep copy of SmudgeBrush.
func (s *SmudgeBrush) Clone() *SmudgeBrush {
	if s == nil {
		return nil
	}
	cp := *s
	if s.PressureWidth != nil {
		cp.PressureWidth = slices.Clone(s.PressureWidth)
	}
	return &cp
}

// Equal reports whether two SmudgeBrush values are structurally and numerically identical.
func (s *SmudgeBrush) Equal(other *SmudgeBrush) bool {
	if s == nil || other == nil {
		return s == other
	}
	return s.Path == other.Path &&
		s.Radius == other.Radius &&
		s.Strength == other.Strength &&
		s.Spacing == other.Spacing &&
		s.Hardness == other.Hardness &&
		s.Charge == other.Charge &&
		slices.Equal(s.PressureWidth, other.PressureWidth)
}

// Validate checks path syntax, radius, strength, spacing, hardness, charge, and pressure_width.
func (s *SmudgeBrush) Validate() error {
	if s == nil {
		return nil
	}
	if s.Path == "" {
		return fmt.Errorf("smudge brush requires a path")
	}
	if _, err := parseContours(s.Path, true); err != nil {
		return fmt.Errorf("invalid smudge brush path: %w", err)
	}
	if math.IsNaN(s.Radius) || math.IsInf(s.Radius, 0) || s.Radius < minSmudgeRadius || s.Radius > maxSmudgeRadius {
		return fmt.Errorf("smudge brush radius_px must be in [%g, %g]", minSmudgeRadius, maxSmudgeRadius)
	}
	if math.IsNaN(s.Strength) || math.IsInf(s.Strength, 0) || s.Strength <= 0 || s.Strength > 1 {
		return fmt.Errorf("smudge brush strength must be in (0, 1]")
	}
	if math.IsNaN(s.Spacing) || math.IsInf(s.Spacing, 0) || (s.Spacing != 0 && (s.Spacing < minSmudgeSpacing || s.Spacing > maxSmudgeSpacing)) {
		return fmt.Errorf("smudge brush spacing_px must be 0 or in [%g, %g]", minSmudgeSpacing, maxSmudgeSpacing)
	}
	if math.IsNaN(s.Hardness) || math.IsInf(s.Hardness, 0) || s.Hardness < 0 || s.Hardness > 1 {
		return fmt.Errorf("smudge brush hardness must be in [0, 1]")
	}
	if math.IsNaN(s.Charge) || math.IsInf(s.Charge, 0) || s.Charge < 0 || s.Charge > 1 {
		return fmt.Errorf("smudge brush charge must be in [0, 1]")
	}
	if len(s.PressureWidth) != 0 {
		if len(s.PressureWidth) < 2 || len(s.PressureWidth) > 64 {
			return fmt.Errorf("smudge brush pressure_width requires 2–64 entries")
		}
		for i, w := range s.PressureWidth {
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0.05 || w > 1.5 {
				return fmt.Errorf("smudge brush pressure_width[%d] must be in [0.05, 1.5]", i)
			}
		}
	}
	return nil
}

// Transform returns a deep copy of s with its path, radius, and spacing transformed deterministically.
func (s *SmudgeBrush) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64) (*SmudgeBrush, error) {
	if s == nil {
		return nil, nil
	}
	out := s.Clone()
	if s.Path != "" && fn != nil {
		transformedPath, err := mapPathPoints(s.Path, "transformed", func(p PathPoint) (float64, float64) {
			return fn(float64(p.X), float64(p.Y))
		})
		if err != nil {
			return nil, err
		}
		out.Path = transformedPath
	}
	if scaleFactor > 0 && scaleFactor != 1 {
		out.Radius = dryClampFloat(out.Radius*scaleFactor, minSmudgeRadius, maxSmudgeRadius)
		if out.Spacing > 0 {
			out.Spacing = dryClampFloat(out.Spacing*scaleFactor, minSmudgeSpacing, maxSmudgeSpacing)
		}
	}
	return out, nil
}

func (s *SmudgeBrush) effectiveSpacing() float64 {
	if s.Spacing > 0 {
		return s.Spacing
	}
	return max(1.0, s.Radius*0.25)
}

func (s *SmudgeBrush) samplePressureWidth(t float64) float64 {
	n := len(s.PressureWidth)
	if n < 2 {
		return 1.0
	}
	t = dryClamp01(t)
	pos := t * float64(n-1)
	idx := int(math.Floor(pos))
	if idx >= n-1 {
		return s.PressureWidth[n-1]
	}
	frac := pos - float64(idx)
	return s.PressureWidth[idx] + frac*(s.PressureWidth[idx+1]-s.PressureWidth[idx])
}

func (s *SmudgeBrush) maxPressureFactor() float64 {
	if len(s.PressureWidth) < 2 {
		return 1.0
	}
	m := 0.0
	for _, w := range s.PressureWidth {
		if w > m {
			m = w
		}
	}
	if m <= 0 {
		return 1.0
	}
	return m
}

func (s *SmudgeBrush) radialFalloff(normDist float64) float64 {
	if normDist >= 1.0 {
		return 0
	}
	if normDist <= s.Hardness {
		return 1.0
	}
	span := 1.0 - s.Hardness
	if span <= 1e-9 {
		return 0
	}
	u := (normDist - s.Hardness) / span
	return 0.5 * (1.0 + math.Cos(math.Pi*u))
}

type smudgeSample [4]float64 // premultiplied R, G, B, A in [0, 1]

type smudgePickupBuf struct {
	radius int // buffer spans [-radius, +radius] -> dim = 2*radius + 1
	dim    int
	data   []smudgeSample
}

func newSmudgePickupBuf(radius int) *smudgePickupBuf {
	if radius < 1 {
		radius = 1
	}
	dim := 2*radius + 1
	return &smudgePickupBuf{
		radius: radius,
		dim:    dim,
		data:   make([]smudgeSample, dim*dim),
	}
}

func (b *smudgePickupBuf) at(ix, iy int) smudgeSample {
	if ix < 0 {
		ix = 0
	} else if ix >= b.dim {
		ix = b.dim - 1
	}
	if iy < 0 {
		iy = 0
	} else if iy >= b.dim {
		iy = b.dim - 1
	}
	return b.data[iy*b.dim+ix]
}

// sampleBilinear samples the pickup buffer at normalized brush coordinates (nx, ny) in [-1, 1].
func (b *smudgePickupBuf) sampleBilinear(nx, ny float64) smudgeSample {
	fx := (nx + 1.0) * float64(b.radius)
	fy := (ny + 1.0) * float64(b.radius)
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	c00 := b.at(x0, y0)
	c10 := b.at(x0+1, y0)
	c01 := b.at(x0, y0+1)
	c11 := b.at(x0+1, y0+1)

	w00 := (1.0 - tx) * (1.0 - ty)
	w10 := tx * (1.0 - ty)
	w01 := (1.0 - tx) * ty
	w11 := tx * ty

	var out smudgeSample
	for k := range 4 {
		out[k] = w00*c00[k] + w10*c10[k] + w01*c01[k] + w11*c11[k]
	}
	return out
}

func readRGBA64Sample(img *image.RGBA64, x, y int) smudgeSample {
	b := img.Bounds()
	if x < b.Min.X {
		x = b.Min.X
	} else if x >= b.Max.X {
		x = b.Max.X - 1
	}
	if y < b.Min.Y {
		y = b.Min.Y
	} else if y >= b.Max.Y {
		y = b.Max.Y - 1
	}
	off := img.PixOffset(x, y)
	p := img.Pix[off : off+8 : off+8]
	const inv65535 = 1.0 / 65535.0
	return smudgeSample{
		float64(binary.BigEndian.Uint16(p[0:2])) * inv65535,
		float64(binary.BigEndian.Uint16(p[2:4])) * inv65535,
		float64(binary.BigEndian.Uint16(p[4:6])) * inv65535,
		float64(binary.BigEndian.Uint16(p[6:8])) * inv65535,
	}
}

func sampleRGBA64Bilinear(img *image.RGBA64, px, py float64) smudgeSample {
	fx := px - 0.5
	fy := py - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	c00 := readRGBA64Sample(img, x0, y0)
	c10 := readRGBA64Sample(img, x0+1, y0)
	c01 := readRGBA64Sample(img, x0, y0+1)
	c11 := readRGBA64Sample(img, x0+1, y0+1)

	w00 := (1.0 - tx) * (1.0 - ty)
	w10 := tx * (1.0 - ty)
	w01 := (1.0 - tx) * ty
	w11 := tx * ty

	var out smudgeSample
	for k := range 4 {
		out[k] = w00*c00[k] + w10*c10[k] + w01*c01[k] + w11*c11[k]
	}
	return out
}

func writeRGBA64Sample(img *image.RGBA64, x, y int, s smudgeSample) {
	a := clampU16Float(dryClamp01(s[3]) * 65535.0)
	r := min(a, clampU16Float(dryClamp01(s[0])*65535.0))
	g := min(a, clampU16Float(dryClamp01(s[1])*65535.0))
	b := min(a, clampU16Float(dryClamp01(s[2])*65535.0))
	off := img.PixOffset(x, y)
	p := img.Pix[off : off+8 : off+8]
	binary.BigEndian.PutUint16(p[0:2], r)
	binary.BigEndian.PutUint16(p[2:4], g)
	binary.BigEndian.PutUint16(p[4:6], b)
	binary.BigEndian.PutUint16(p[6:8], a)
}

func lerpSmudgeSample(a, b smudgeSample, t float64) smudgeSample {
	inv := 1.0 - t
	return smudgeSample{
		a[0]*inv + b[0]*t,
		a[1]*inv + b[1]*t,
		a[2]*inv + b[2]*t,
		a[3]*inv + b[3]*t,
	}
}

func smudgeCaptureFromDst(buf *smudgePickupBuf, dst *image.RGBA64, cx, cy, rPx float64) {
	invR := 1.0 / float64(buf.radius)
	for by := range buf.dim {
		ny := float64(by-buf.radius) * invR
		wy := cy + ny*rPx
		row := by * buf.dim
		for bx := range buf.dim {
			nx := float64(bx-buf.radius) * invR
			wx := cx + nx*rPx
			buf.data[row+bx] = sampleRGBA64Bilinear(dst, wx, wy)
		}
	}
}

// ApplySmudge drags existing RGBA64 pixels along s.Path up to progress in (0, 1],
// using a circular pickup buffer with soft radial falloff, optional paint charge,
// and optional clip mask. Deterministic and scale-invariant across scale=1 and scale=2.
func (s *SmudgeBrush) ApplySmudge(ctx context.Context, dst *image.RGBA64, clip *image.Alpha16, chargeColor color.RGBA64, progress float64, scale int) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if s == nil {
		return fmt.Errorf("smudge brush is nil")
	}
	if dst == nil {
		return fmt.Errorf("destination image is nil")
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if dst.Bounds().Empty() || progress <= 0 {
		return nil
	}
	if progress > 1 {
		progress = 1
	}

	segments, err := parseContours(s.Path, true)
	if err != nil {
		return err
	}
	subpaths := flattenStrokeSubpaths(segments)

	type poly struct {
		edges  []dryPolyEdge
		length float64
		start  point
	}
	var polys []poly
	var totalLen float64
	for _, sp := range subpaths {
		if len(sp.pts) == 0 {
			continue
		}
		if len(sp.pts) == 1 {
			continue
		}
		pts := sp.pts
		if sp.closed {
			pts = append(slices.Clone(sp.pts), sp.pts[0])
		}
		var edges []dryPolyEdge
		var subLen float64
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			dx, dy := float64(b.x)-float64(a.x), float64(b.y)-float64(a.y)
			l := math.Hypot(dx, dy)
			if l <= 1e-9 {
				continue
			}
			edges = append(edges, dryPolyEdge{
				x0: float64(a.x), y0: float64(a.y),
				ux: dx / l, uy: dy / l,
				start: subLen, end: subLen + l,
			})
			subLen += l
		}
		if len(edges) > 0 {
			polys = append(polys, poly{edges: edges, length: subLen, start: pts[0]})
			totalLen += subLen
		}
	}
	if len(polys) == 0 || totalLen <= 1e-9 {
		return nil
	}

	sc := float64(max(1, scale))
	spacing := s.effectiveSpacing()
	maxDist := totalLen * progress

	// Prepare normalized premultiplied charge color.
	const inv65535 = 1.0 / 65535.0
	chargeA := float64(chargeColor.A) * inv65535
	charge := smudgeSample{
		min(chargeA, float64(chargeColor.R)*inv65535),
		min(chargeA, float64(chargeColor.G)*inv65535),
		min(chargeA, float64(chargeColor.B)*inv65535),
		chargeA,
	}

	// Fixed buffer resolution tied to document radius so pickup sampling is crisp and scale-consistent.
	maxDocR := s.Radius * s.maxPressureFactor()
	bufRadius := max(4, int(math.Ceil(maxDocR*sc)))
	if bufRadius > 256 {
		bufRadius = 256
	}
	pickup := newSmudgePickupBuf(bufRadius)
	snapshot := newSmudgePickupBuf(bufRadius)

	bounds := dst.Bounds()
	if clip != nil {
		bounds = bounds.Intersect(clip.Rect)
	}
	if bounds.Empty() {
		return nil
	}

	var globalOffset float64
	stationCounter := 0
	for _, p := range polys {
		if globalOffset >= maxDist {
			break
		}
		subMax := min(p.length, maxDist-globalOffset)
		count := int(math.Floor(subMax/spacing)) + 1
		if count > maxSmudgeStations {
			count = maxSmudgeStations
		}
		// Ensure the exact endpoint of the progress range is reached.
		reachEnd := subMax > float64(count-1)*spacing+1e-6
		totalSteps := count
		if reachEnd && totalSteps < maxSmudgeStations {
			totalSteps++
		}

		at := 0
		for k := range totalSteps {
			stationCounter++
			if ctx != nil && stationCounter&15 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}

			var dist float64
			if k < count {
				dist = min(float64(k)*spacing, subMax)
			} else {
				dist = subMax
			}
			for at+1 < len(p.edges) && dist >= p.edges[at].end {
				at++
			}
			e := p.edges[at]
			on := min(dist, e.end) - e.start
			sx := e.x0 + on*e.ux
			sy := e.y0 + on*e.uy
			arcT := (globalOffset + dist) / totalLen
			rPx := s.Radius * s.samplePressureWidth(arcT) * sc
			if rPx < 0.5 {
				rPx = 0.5
			}
			cx := sx * sc
			cy := sy * sc

			if k == 0 {
				// Seed pickup buffer from canvas at stroke start.
				smudgeCaptureFromDst(pickup, dst, cx, cy, rPx)
				if s.Charge <= 0 {
					continue
				}
			}

			// Snapshot canvas underneath the current dab before modifying dst so pickup update is order-independent.
			smudgeCaptureFromDst(snapshot, dst, cx, cy, rPx)

			// Stamp pickup (optionally mixed with charge) onto dst inside the brush disc.
			area := image.Rect(
				int(math.Floor(cx-rPx)),
				int(math.Floor(cy-rPx)),
				int(math.Ceil(cx+rPx)),
				int(math.Ceil(cy+rPx)),
			).Intersect(bounds)

			invRPx := 1.0 / rPx
			for py := area.Min.Y; py < area.Max.Y; py++ {
				dy := (float64(py) + 0.5) - cy
				ny := dy * invRPx
				ny2 := ny * ny
				for px := area.Min.X; px < area.Max.X; px++ {
					dx := (float64(px) + 0.5) - cx
					nx := dx * invRPx
					d2 := nx*nx + ny2
					if d2 >= 1.0 {
						continue
					}
					falloff := s.radialFalloff(math.Sqrt(d2))
					if falloff <= 0 {
						continue
					}
					w := s.Strength * falloff
					if clip != nil {
						maskA := clip.Alpha16At(px, py).A
						if maskA == 0 {
							continue
						}
						w *= float64(maskA) * inv65535
					}
					if w <= 0 {
						continue
					}
					srcSample := pickup.sampleBilinear(nx, ny)
					if s.Charge > 0 {
						srcSample = lerpSmudgeSample(srcSample, charge, s.Charge)
					}
					dstSample := readRGBA64Sample(dst, px, py)
					outSample := lerpSmudgeSample(dstSample, srcSample, w)
					writeRGBA64Sample(dst, px, py, outSample)
				}
			}

			// Update pickup buffer: retain Strength*falloff of carried paint, refresh remainder from canvas snapshot.
			invBufR := 1.0 / float64(pickup.radius)
			for by := range pickup.dim {
				ny := float64(by-pickup.radius) * invBufR
				ny2 := ny * ny
				row := by * pickup.dim
				for bx := range pickup.dim {
					nx := float64(bx-pickup.radius) * invBufR
					d2 := nx*nx + ny2
					idx := row + bx
					if d2 >= 1.0 {
						pickup.data[idx] = snapshot.data[idx]
						continue
					}
					carry := pickup.data[idx]
					if s.Charge > 0 {
						carry = lerpSmudgeSample(carry, charge, s.Charge)
					}
					keep := s.Strength * s.radialFalloff(math.Sqrt(d2))
					pickup.data[idx] = lerpSmudgeSample(snapshot.data[idx], carry, keep)
				}
			}
		}

		globalOffset += p.length
	}
	return nil
}
