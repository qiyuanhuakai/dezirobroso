package pilot

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"slices"

	vector "dezirobroso/internal/pilot/rastervector"
)

const (
	MaskLinear   = "linear"
	MaskRadial   = "radial"
	MaskShape    = "shape"
	MinMaskStops = 2
	MaxMaskStops = 16
)

// MaskStop defines one alpha keyframe along a linear or radial mask gradient.
type MaskStop struct {
	Offset float64 `json:"offset"`
	Alpha  float64 `json:"alpha"`
}

// AlphaMask defines a deterministic soft alpha mask driven by a gradient or vector path.
type AlphaMask struct {
	Kind    string     `json:"kind"`
	Start   [2]float64 `json:"start,omitempty"`
	End     [2]float64 `json:"end,omitempty"`
	Radius  float64    `json:"radius,omitempty"`
	Stops   []MaskStop `json:"stops,omitempty"`
	Shape   string     `json:"shape,omitempty"`
	Path    string     `json:"path,omitempty"`
	Feather float32    `json:"feather_px,omitempty"`
	Invert  bool       `json:"invert,omitempty"`
}

// Clone returns a deep copy of the mask.
func (m *AlphaMask) Clone() *AlphaMask {
	if m == nil {
		return nil
	}
	cp := *m
	if m.Stops != nil {
		cp.Stops = slices.Clone(m.Stops)
	}
	return &cp
}

// Equal reports whether two masks are structurally and numerically identical.
func (m *AlphaMask) Equal(other *AlphaMask) bool {
	if m == nil || other == nil {
		return m == other
	}
	return m.Kind == other.Kind &&
		m.Start == other.Start &&
		m.End == other.End &&
		m.Radius == other.Radius &&
		m.Shape == other.Shape &&
		m.Path == other.Path &&
		m.Feather == other.Feather &&
		m.Invert == other.Invert &&
		slices.Equal(m.Stops, other.Stops)
}

// Validate checks mask kind, coordinates, radius, feather, stops, and path syntax.
func (m *AlphaMask) Validate() error {
	if m == nil {
		return nil
	}
	if err := ValidateBlurRadius(m.Feather); err != nil {
		return fmt.Errorf("mask feather_px: %w", err)
	}
	switch m.Kind {
	case MaskLinear:
		if !finiteCoord(m.Start[0]) || !finiteCoord(m.Start[1]) {
			return fmt.Errorf("mask start coordinates out of range")
		}
		if !finiteCoord(m.End[0]) || !finiteCoord(m.End[1]) {
			return fmt.Errorf("mask end coordinates out of range")
		}
		if err := validateMaskStops(m.Stops); err != nil {
			return err
		}
	case MaskRadial:
		if !finiteCoord(m.Start[0]) || !finiteCoord(m.Start[1]) {
			return fmt.Errorf("mask start coordinates out of range")
		}
		if math.IsNaN(m.End[0]) || math.IsInf(m.End[0], 0) || math.IsNaN(m.End[1]) || math.IsInf(m.End[1], 0) {
			return fmt.Errorf("mask end coordinates must be finite")
		}
		if math.IsNaN(m.Radius) || math.IsInf(m.Radius, 0) || m.Radius <= 0 || m.Radius > PathCoordinateLimit*2 {
			return fmt.Errorf("radial mask requires finite radius in (0, %d]", PathCoordinateLimit*2)
		}
		if err := validateMaskStops(m.Stops); err != nil {
			return err
		}
	case MaskShape:
		if m.Shape == "" && m.Path == "" {
			return fmt.Errorf("shape mask requires shape or path")
		}
		if m.Path != "" {
			if _, err := parseContours(m.Path, false); err != nil {
				return fmt.Errorf("shape mask path: %w", err)
			}
		}
		if len(m.Stops) > 0 {
			if err := validateMaskStops(m.Stops); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unsupported mask kind %q", m.Kind)
	}
	return nil
}

func validateMaskStops(stops []MaskStop) error {
	if len(stops) < MinMaskStops || len(stops) > MaxMaskStops {
		return fmt.Errorf("mask requires %d to %d stops, got %d", MinMaskStops, MaxMaskStops, len(stops))
	}
	prev := -1.0
	for i, s := range stops {
		if math.IsNaN(s.Offset) || math.IsInf(s.Offset, 0) || s.Offset < 0 || s.Offset > 1 {
			return fmt.Errorf("mask stop %d offset must be in [0, 1]", i)
		}
		if s.Offset < prev {
			return fmt.Errorf("mask stop %d offset %g is less than previous %g", i, s.Offset, prev)
		}
		if math.IsNaN(s.Alpha) || math.IsInf(s.Alpha, 0) || s.Alpha < 0 || s.Alpha > 1 {
			return fmt.Errorf("mask stop %d alpha must be in [0, 1]", i)
		}
		prev = s.Offset
	}
	return nil
}

// Transform returns a cloned mask with its geometry mapped through fn.
func (m *AlphaMask) Transform(fn func(x, y float64) (float64, float64)) *AlphaMask {
	if m == nil {
		return nil
	}
	out := m.Clone()
	if fn == nil {
		return out
	}
	switch out.Kind {
	case MaskLinear:
		sx, sy := fn(out.Start[0], out.Start[1])
		ex, ey := fn(out.End[0], out.End[1])
		out.Start = [2]float64{sx, sy}
		out.End = [2]float64{ex, ey}
	case MaskRadial:
		sx, sy := fn(out.Start[0], out.Start[1])
		ex, ey := fn(out.End[0], out.End[1])
		rx, ry := fn(out.Start[0]+out.Radius, out.Start[1])
		ux, uy := fn(out.Start[0], out.Start[1]+out.Radius)
		r1 := math.Hypot(rx-sx, ry-sy)
		r2 := math.Hypot(ux-sx, uy-sy)
		out.Start = [2]float64{sx, sy}
		out.End = [2]float64{ex, ey}
		if r1 > 0 && r2 > 0 {
			out.Radius = 0.5 * (r1 + r2)
		} else if r1 > 0 {
			out.Radius = r1
		} else if r2 > 0 {
			out.Radius = r2
		}
	case MaskShape:
		if out.Path != "" {
			if ep, err := ParseEditablePath(out.Path); err == nil {
				for i := range ep {
					for j, p := range ep[i].Points {
						nx, ny := fn(float64(p.X), float64(p.Y))
						if validPathPoint(nx, ny) {
							ep[i].Points[j] = PathPoint{X: float32(nx), Y: float32(ny)}
						}
					}
				}
				out.Path = ep.String()
			}
		}
	}
	return out
}

func sampleMaskStops(stops []MaskStop, t float64) float64 {
	if t <= stops[0].Offset {
		return stops[0].Alpha
	}
	last := stops[len(stops)-1]
	if t >= last.Offset {
		return last.Alpha
	}
	for i := 1; i < len(stops); i++ {
		hi := stops[i]
		if t <= hi.Offset {
			lo := stops[i-1]
			span := hi.Offset - lo.Offset
			if span <= 1e-12 {
				return hi.Alpha
			}
			f := (t - lo.Offset) / span
			return lo.Alpha + f*(hi.Alpha-lo.Alpha)
		}
	}
	return last.Alpha
}

func scaleMaskSegments(segs []segment, scale int) []segment {
	if scale <= 1 {
		return segs
	}
	f := float32(scale)
	out := make([]segment, len(segs))
	for i, s := range segs {
		n := pathPointCount(s.kind)
		for j := range n {
			s.points[j] = s.points[j].mul(f)
		}
		out[i] = s
	}
	return out
}

// RenderAlphaMask evaluates m into a deterministic 16-bit alpha mask of the given pixel size.
// Geometry coordinates and feather radius are multiplied by scale (clamped to >= 1).
func RenderAlphaMask(ctx context.Context, m *AlphaMask, size image.Point, scale int) (*image.Alpha16, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if m == nil {
		return nil, fmt.Errorf("alpha mask is nil")
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if size.X <= 0 || size.Y <= 0 {
		return nil, fmt.Errorf("alpha mask size must be positive, got %dx%d", size.X, size.Y)
	}
	sc := max(1, scale)
	scf := float64(sc)
	n := size.X * size.Y
	var samples []uint32

	switch m.Kind {
	case MaskLinear:
		samples = make([]uint32, n)
		sx, sy := m.Start[0]*scf, m.Start[1]*scf
		dx, dy := (m.End[0]-m.Start[0])*scf, (m.End[1]-m.Start[1])*scf
		len2 := dx*dx + dy*dy
		var invLen2 float64
		if len2 > 1e-12 {
			invLen2 = 1.0 / len2
		}
		stops := m.Stops
		parallelRows(0, size.Y, size.X, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				py := float64(y) + 0.5
				row := samples[y*size.X : (y+1)*size.X]
				for x := range size.X {
					var t float64
					if invLen2 > 0 {
						px := float64(x) + 0.5
						t = ((px-sx)*dx + (py-sy)*dy) * invLen2
					}
					row[x] = uint32(clampU16Float(sampleMaskStops(stops, t) * 65535.0))
				}
			}
		})
	case MaskRadial:
		samples = make([]uint32, n)
		sx, sy := m.Start[0]*scf, m.Start[1]*scf
		r := m.Radius * scf
		var invRadius float64
		if r > 1e-12 {
			invRadius = 1.0 / r
		}
		stops := m.Stops
		parallelRows(0, size.Y, size.X, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				py := float64(y) + 0.5
				dy := py - sy
				row := samples[y*size.X : (y+1)*size.X]
				for x := range size.X {
					var t float64
					if invRadius > 0 {
						dx := float64(x) + 0.5 - sx
						t = math.Hypot(dx, dy) * invRadius
					}
					row[x] = uint32(clampU16Float(sampleMaskStops(stops, t) * 65535.0))
				}
			}
		})
	case MaskShape:
		if m.Path == "" {
			return nil, fmt.Errorf("shape mask requires resolved path to render")
		}
		segs, err := parseContours(m.Path, false)
		if err != nil {
			return nil, fmt.Errorf("shape mask path: %w", err)
		}
		segs = scaleMaskSegments(segs, sc)
		var z vector.Rasterizer
		samples = rasterizeCoverage(&z, size, segs, 0)
	}

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	if m.Feather > 0 {
		sigma := float64(m.Feather) * scf
		samples = blurCoverage16(samples, size.X, size.Y, sigma)
	}

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	mask := image.NewAlpha16(image.Rect(0, 0, size.X, size.Y))
	if m.Invert {
		for i, s := range samples {
			a := uint16(min(65535, s))
			binary.BigEndian.PutUint16(mask.Pix[2*i:2*i+2], 65535-a)
		}
	} else {
		writeAlpha16(mask.Pix, samples)
	}
	return mask, nil
}

// ApplyAlphaMaskToRGBA64 multiplies premultiplied R, G, B, A channels of dst by mask alpha in place.
// Pixels outside mask.Rect are cleared to zero alpha.
func ApplyAlphaMaskToRGBA64(dst *image.RGBA64, mask *image.Alpha16) {
	if dst == nil || mask == nil {
		return
	}
	b := dst.Rect
	inter := b.Intersect(mask.Rect)
	parallelRows(b.Min.Y, b.Max.Y, b.Dx(), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := dst.PixOffset(b.Min.X, y)
			row := dst.Pix[off : off+8*b.Dx()]
			if y < inter.Min.Y || y >= inter.Max.Y {
				clear(row)
				continue
			}
			// Clear left of intersection.
			if left := inter.Min.X - b.Min.X; left > 0 {
				clear(row[:8*left])
			}
			// Multiply intersection.
			mOff := mask.PixOffset(inter.Min.X, y)
			mRow := mask.Pix[mOff : mOff+2*inter.Dx()]
			dStart := 8 * (inter.Min.X - b.Min.X)
			for i := range inter.Dx() {
				p := row[dStart+8*i : dStart+8*i+8 : dStart+8*i+8]
				ma := uint16(mRow[2*i])<<8 | uint16(mRow[2*i+1])
				if ma == 65535 {
					continue
				}
				if ma == 0 {
					clear(p)
					continue
				}
				pa := uint16(p[6])<<8 | uint16(p[7])
				if pa == 0 {
					continue
				}
				a := mul16(pa, ma)
				r := min(a, mul16(uint16(p[0])<<8|uint16(p[1]), ma))
				g := min(a, mul16(uint16(p[2])<<8|uint16(p[3]), ma))
				bl := min(a, mul16(uint16(p[4])<<8|uint16(p[5]), ma))
				p[0], p[1] = uint8(r>>8), uint8(r)
				p[2], p[3] = uint8(g>>8), uint8(g)
				p[4], p[5] = uint8(bl>>8), uint8(bl)
				p[6], p[7] = uint8(a>>8), uint8(a)
			}
			// Clear right of intersection.
			if rightStart := inter.Max.X - b.Min.X; rightStart < b.Dx() {
				clear(row[8*rightStart:])
			}
		}
	})
}
