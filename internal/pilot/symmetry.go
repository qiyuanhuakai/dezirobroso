package pilot

import (
	"fmt"
	"image"
	"math"
)

const (
	SymmetryHorizontal = "horizontal"
	SymmetryVertical   = "vertical"
	SymmetryRadial     = "radial"
	MinSymmetryFolds   = 2
	MaxSymmetryFolds   = 24
)

// SymmetrySpec defines deterministic live or baked drawing symmetry across a
// horizontal/vertical mirror axis (optionally rotated by Angle degrees) or
// N-fold radial symmetry around (AxisX, AxisY).
type SymmetrySpec struct {
	Kind  string   `json:"kind"`
	AxisX *float64 `json:"axis_x,omitempty"`
	AxisY *float64 `json:"axis_y,omitempty"`
	Angle float64  `json:"angle_degrees,omitempty"`
	Folds int      `json:"folds,omitempty"`
}

// SymmetryTransform represents a single generated non-identity symmetric copy
// (either a reflection or a rotation) together with metadata for transforming
// gradients, brushes, paths, and premultiplied RGBA64 pixel buffers.
type SymmetryTransform struct {
	Fn          func(x, y float64) (float64, float64)
	RotDeg      float64
	FlipAxis    string
	IsReflected bool

	invFn func(x, y float64) (float64, float64)
}

// Clone returns a deep copy of s.
func (s *SymmetrySpec) Clone() *SymmetrySpec {
	if s == nil {
		return nil
	}
	cp := *s
	if s.AxisX != nil {
		v := *s.AxisX
		cp.AxisX = &v
	}
	if s.AxisY != nil {
		v := *s.AxisY
		cp.AxisY = &v
	}
	return &cp
}

// Equal reports whether two SymmetrySpecs are structurally and numerically identical.
func (s *SymmetrySpec) Equal(other *SymmetrySpec) bool {
	if s == nil || other == nil {
		return s == other
	}
	if s.Kind != other.Kind || s.Angle != other.Angle || s.Folds != other.Folds {
		return false
	}
	if (s.AxisX == nil) != (other.AxisX == nil) {
		return false
	}
	if s.AxisX != nil && *s.AxisX != *other.AxisX {
		return false
	}
	if (s.AxisY == nil) != (other.AxisY == nil) {
		return false
	}
	if s.AxisY != nil && *s.AxisY != *other.AxisY {
		return false
	}
	return true
}

// Validate checks symmetry kind, optional axis coordinates, angle, and fold count.
func (s *SymmetrySpec) Validate() error {
	if s == nil {
		return nil
	}
	if s.AxisX != nil && !finiteCoord(*s.AxisX) {
		return fmt.Errorf("symmetry axis_x out of range")
	}
	if s.AxisY != nil && !finiteCoord(*s.AxisY) {
		return fmt.Errorf("symmetry axis_y out of range")
	}
	if math.IsNaN(s.Angle) || math.IsInf(s.Angle, 0) || s.Angle < -360 || s.Angle > 360 {
		return fmt.Errorf("symmetry angle_degrees must be finite and in [-360, 360]")
	}
	switch s.Kind {
	case SymmetryHorizontal, SymmetryVertical:
		if s.Folds != 0 && s.Folds != 2 {
			return fmt.Errorf("%s symmetry does not support folds=%d (omit or set 2)", s.Kind, s.Folds)
		}
		return nil
	case SymmetryRadial:
		if s.Folds < MinSymmetryFolds || s.Folds > MaxSymmetryFolds {
			return fmt.Errorf("radial symmetry requires folds in [%d, %d], got %d", MinSymmetryFolds, MaxSymmetryFolds, s.Folds)
		}
		return nil
	default:
		return fmt.Errorf("unsupported symmetry kind %q", s.Kind)
	}
}

// Transform returns a deep copy of s with its explicit axis coordinates and
// rotation angle mapped deterministically under fn, rotDeg, and flipAxis.
func (s *SymmetrySpec) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64, rotDeg float64, flipAxis string) *SymmetrySpec {
	if s == nil {
		return nil
	}
	_ = scaleFactor
	out := s.Clone()
	if fn != nil {
		switch {
		case out.AxisX != nil && out.AxisY != nil:
			nx, ny := fn(*out.AxisX, *out.AxisY)
			*out.AxisX, *out.AxisY = nx, ny
		case out.AxisX != nil:
			nx, _ := fn(*out.AxisX, 0)
			*out.AxisX = nx
		case out.AxisY != nil:
			_, ny := fn(0, *out.AxisY)
			*out.AxisY = ny
		}
	}
	ang := out.Angle
	switch flipAxis {
	case "horizontal", "x", "vertical", "y":
		ang = -ang
	}
	if rotDeg != 0 {
		ang += rotDeg
	}
	out.Angle = symNormalizeAngleDeg(ang)
	return out
}

// Copies returns the generated non-identity symmetric transforms for canvasW x canvasH.
// Horizontal and vertical symmetry return 1 reflected copy across the axis
// through (AxisX, AxisY) rotated clockwise by Angle degrees. Radial symmetry
// returns Folds-1 clockwise rotated copies around (AxisX, AxisY).
func (s *SymmetrySpec) Copies(canvasW, canvasH int) []SymmetryTransform {
	if s == nil {
		return nil
	}
	cx := float64(canvasW) * 0.5
	cy := float64(canvasH) * 0.5
	if s.AxisX != nil {
		cx = *s.AxisX
	}
	if s.AxisY != nil {
		cy = *s.AxisY
	}

	switch s.Kind {
	case SymmetryHorizontal:
		// Vertical mirror axis rotated clockwise by s.Angle; unit normal is (cos, sin).
		sinA, cosA := math.Sincos(s.Angle * math.Pi / 180.0)
		nx, ny := cosA, sinA
		fn := func(x, y float64) (float64, float64) {
			dot := (x-cx)*nx + (y-cy)*ny
			return x - 2*dot*nx, y - 2*dot*ny
		}
		return []SymmetryTransform{{
			Fn:          fn,
			RotDeg:      symNormalizeAngleDeg(2 * s.Angle),
			FlipAxis:    "horizontal",
			IsReflected: true,
			invFn:       fn,
		}}

	case SymmetryVertical:
		// Horizontal mirror axis rotated clockwise by s.Angle; unit normal is (-sin, cos).
		sinA, cosA := math.Sincos(s.Angle * math.Pi / 180.0)
		nx, ny := -sinA, cosA
		fn := func(x, y float64) (float64, float64) {
			dot := (x-cx)*nx + (y-cy)*ny
			return x - 2*dot*nx, y - 2*dot*ny
		}
		return []SymmetryTransform{{
			Fn:          fn,
			RotDeg:      symNormalizeAngleDeg(2 * s.Angle),
			FlipAxis:    "vertical",
			IsReflected: true,
			invFn:       fn,
		}}

	case SymmetryRadial:
		if s.Folds < MinSymmetryFolds {
			return nil
		}
		copies := make([]SymmetryTransform, 0, s.Folds-1)
		step := 360.0 / float64(s.Folds)
		for k := 1; k < s.Folds; k++ {
			deg := step * float64(k)
			rad := deg * math.Pi / 180.0
			sinA, cosA := math.Sincos(rad)
			fwd := func(x, y float64) (float64, float64) {
				dx, dy := x-cx, y-cy
				return cx + dx*cosA - dy*sinA, cy + dx*sinA + dy*cosA
			}
			inv := func(x, y float64) (float64, float64) {
				dx, dy := x-cx, y-cy
				return cx + dx*cosA + dy*sinA, cy - dx*sinA + dy*cosA
			}
			copies = append(copies, SymmetryTransform{
				Fn:          fwd,
				RotDeg:      deg,
				FlipAxis:    "",
				IsReflected: false,
				invFn:       inv,
			})
		}
		return copies

	default:
		return nil
	}
}

func (t SymmetryTransform) inverse(x, y float64) (float64, float64) {
	if t.invFn != nil {
		return t.invFn(x, y)
	}
	if t.Fn != nil {
		return t.Fn(x, y)
	}
	return x, y
}

// ApplyRGBA64 returns a new premultiplied RGBA64 buffer containing src
// transformed by t in pixel coordinates via bilinear interpolation.
func (t SymmetryTransform) ApplyRGBA64(src *image.RGBA64) *image.RGBA64 {
	if src == nil {
		return nil
	}
	return symApplyTransformRGBA64(src, t, 1)
}

func symApplyTransformRGBA64(src *image.RGBA64, t SymmetryTransform, scale int) *image.RGBA64 {
	b := src.Bounds()
	dst := image.NewRGBA64(b)
	if b.Empty() {
		return dst
	}
	sc := float64(max(1, scale))
	invSc := 1.0 / sc

	parallelRows(b.Min.Y, b.Max.Y, b.Dx()*4, func(y0, y1 int) {
		for py := y0; py < y1; py++ {
			docY := (float64(py) + 0.5) * invSc
			rowOff := dst.PixOffset(b.Min.X, py)
			for px := b.Min.X; px < b.Max.X; px++ {
				docX := (float64(px) + 0.5) * invSc
				sxDoc, syDoc := t.inverse(docX, docY)
				sr, sg, sb, sa := symSampleRGBA64Bilinear(src, sxDoc*sc-0.5, syDoc*sc-0.5)
				if sa == 0 {
					continue
				}
				off := rowOff + (px-b.Min.X)*8
				dst.Pix[off] = uint8(sr >> 8)
				dst.Pix[off+1] = uint8(sr)
				dst.Pix[off+2] = uint8(sg >> 8)
				dst.Pix[off+3] = uint8(sg)
				dst.Pix[off+4] = uint8(sb >> 8)
				dst.Pix[off+5] = uint8(sb)
				dst.Pix[off+6] = uint8(sa >> 8)
				dst.Pix[off+7] = uint8(sa)
			}
		}
	})
	return dst
}

// ApplySymmetryToBuffer composites src together with every symmetric copy
// generated by s into a new premultiplied RGBA64 buffer via bilinear sampling
// and Porter-Duff src-over blending.
func ApplySymmetryToBuffer(src *image.RGBA64, s *SymmetrySpec, canvasW, canvasH, scale int) *image.RGBA64 {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	dst := image.NewRGBA64(b)
	copy(dst.Pix, src.Pix)
	if s == nil || b.Empty() {
		return dst
	}
	copies := s.Copies(canvasW, canvasH)
	if len(copies) == 0 {
		return dst
	}

	sc := float64(max(1, scale))
	invSc := 1.0 / sc

	parallelRows(b.Min.Y, b.Max.Y, b.Dx()*len(copies)*4, func(y0, y1 int) {
		for py := y0; py < y1; py++ {
			docY := (float64(py) + 0.5) * invSc
			rowOff := dst.PixOffset(b.Min.X, py)
			for px := b.Min.X; px < b.Max.X; px++ {
				docX := (float64(px) + 0.5) * invSc
				off := rowOff + (px-b.Min.X)*8
				dr := uint16(dst.Pix[off])<<8 | uint16(dst.Pix[off+1])
				dg := uint16(dst.Pix[off+2])<<8 | uint16(dst.Pix[off+3])
				db := uint16(dst.Pix[off+4])<<8 | uint16(dst.Pix[off+5])
				da := uint16(dst.Pix[off+6])<<8 | uint16(dst.Pix[off+7])
				changed := false

				for _, cp := range copies {
					sxDoc, syDoc := cp.inverse(docX, docY)
					sr, sg, sb, sa := symSampleRGBA64Bilinear(src, sxDoc*sc-0.5, syDoc*sc-0.5)
					if sa == 0 {
						continue
					}
					dr, dg, db, da = symPorterDuffOverPremul(dr, dg, db, da, sr, sg, sb, sa)
					changed = true
				}
				if changed {
					dst.Pix[off] = uint8(dr >> 8)
					dst.Pix[off+1] = uint8(dr)
					dst.Pix[off+2] = uint8(dg >> 8)
					dst.Pix[off+3] = uint8(dg)
					dst.Pix[off+4] = uint8(db >> 8)
					dst.Pix[off+5] = uint8(db)
					dst.Pix[off+6] = uint8(da >> 8)
					dst.Pix[off+7] = uint8(da)
				}
			}
		}
	})
	return dst
}

// symPorterDuffOverPremul computes premultiplied Porter-Duff src over dst.
func symPorterDuffOverPremul(dr, dg, db, da, sr, sg, sb, sa uint16) (uint16, uint16, uint16, uint16) {
	if sa == 0 {
		return dr, dg, db, da
	}
	if da == 0 || sa == 65535 {
		return sr, sg, sb, sa
	}
	invA := 65535 - sa
	outA := min(uint32(65535), uint32(sa)+uint32(mul16(da, invA)))
	outR := min(outA, uint32(sr)+uint32(mul16(dr, invA)))
	outG := min(outA, uint32(sg)+uint32(mul16(dg, invA)))
	outB := min(outA, uint32(sb)+uint32(mul16(db, invA)))
	return uint16(outR), uint16(outG), uint16(outB), uint16(outA)
}

// symSampleRGBA64Bilinear samples premultiplied RGBA64 at continuous pixel
// coordinates (x, y) using bilinear interpolation, treating out-of-bounds
// pixels as transparent zero.
func symSampleRGBA64Bilinear(src *image.RGBA64, x, y float64) (uint16, uint16, uint16, uint16) {
	b := src.Bounds()
	if x <= float64(b.Min.X-1) || x >= float64(b.Max.X) || y <= float64(b.Min.Y-1) || y >= float64(b.Max.Y) {
		return 0, 0, 0, 0
	}
	fx := math.Floor(x)
	fy := math.Floor(y)
	x0 := int(fx)
	y0 := int(fy)
	tx := x - fx
	ty := y - fy

	// Exact integer fast path eliminates floating rounding noise on aligned mirrors/90° rotations.
	if math.Abs(tx) < 1e-9 && math.Abs(ty) < 1e-9 {
		if x0 < b.Min.X || x0 >= b.Max.X || y0 < b.Min.Y || y0 >= b.Max.Y {
			return 0, 0, 0, 0
		}
		off := src.PixOffset(x0, y0)
		p := src.Pix[off : off+8 : off+8]
		return uint16(p[0])<<8 | uint16(p[1]),
			uint16(p[2])<<8 | uint16(p[3]),
			uint16(p[4])<<8 | uint16(p[5]),
			uint16(p[6])<<8 | uint16(p[7])
	}

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	var r, g, bl, a float64
	sample := func(px, py int, w float64) {
		if w <= 0 || px < b.Min.X || px >= b.Max.X || py < b.Min.Y || py >= b.Max.Y {
			return
		}
		off := src.PixOffset(px, py)
		p := src.Pix[off : off+8 : off+8]
		pa := uint16(p[6])<<8 | uint16(p[7])
		if pa == 0 {
			return
		}
		r += w * float64(uint16(p[0])<<8|uint16(p[1]))
		g += w * float64(uint16(p[2])<<8|uint16(p[3]))
		bl += w * float64(uint16(p[4])<<8|uint16(p[5]))
		a += w * float64(pa)
	}
	sample(x0, y0, w00)
	sample(x0+1, y0, w10)
	sample(x0, y0+1, w01)
	sample(x0+1, y0+1, w11)

	aOut := clampU16Float(a)
	if aOut == 0 {
		return 0, 0, 0, 0
	}
	rOut := min(aOut, clampU16Float(r))
	gOut := min(aOut, clampU16Float(g))
	bOut := min(aOut, clampU16Float(bl))
	return rOut, gOut, bOut, aOut
}

func symNormalizeAngleDeg(deg float64) float64 {
	deg = math.Mod(deg, 360)
	if deg > 180 {
		deg -= 360
	} else if deg < -180 {
		deg += 360
	}
	if deg == 0 {
		return 0
	}
	return deg
}
