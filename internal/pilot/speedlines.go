package pilot

import (
	"fmt"
	"math"
	"strings"
)

const (
	SpeedlinesFocus    = "focus"
	SpeedlinesParallel = "parallel"
	MinSpeedlines      = 4
	MaxSpeedlines      = 512

	minSpeedlineWidth = 0.25
	maxSpeedlineWidth = 128.0
)

// SpeedlinesSpec defines deterministic manga focus (radial) or parallel action speedlines.
type SpeedlinesSpec struct {
	Kind        string  `json:"kind"`
	CenterX     float64 `json:"center_x,omitempty"`
	CenterY     float64 `json:"center_y,omitempty"`
	InnerRadius float64 `json:"inner_radius_px,omitempty"`
	OuterRadius float64 `json:"outer_radius_px,omitempty"`
	Angle       float64 `json:"angle_degrees,omitempty"`
	Width       float64 `json:"width_px,omitempty"`
	Height      float64 `json:"height_px,omitempty"`
	Count       int     `json:"count"`
	MinWidth    float64 `json:"min_width_px,omitempty"`
	MaxWidth    float64 `json:"max_width_px,omitempty"`
	Taper       float64 `json:"taper,omitempty"`
	Jitter      float64 `json:"jitter,omitempty"`
	Seed        uint32  `json:"seed,omitempty"`
}

// Clone returns a deep copy of SpeedlinesSpec.
func (s *SpeedlinesSpec) Clone() *SpeedlinesSpec {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

// Equal reports whether two SpeedlinesSpec values are identical.
func (s *SpeedlinesSpec) Equal(other *SpeedlinesSpec) bool {
	if s == nil || other == nil {
		return s == other
	}
	return *s == *other
}

// Validate checks speedlines kind, geometry, count, width range, taper, and jitter.
func (s *SpeedlinesSpec) Validate() error {
	if s == nil {
		return nil
	}
	if s.Count < MinSpeedlines || s.Count > MaxSpeedlines {
		return fmt.Errorf("speedlines count must be in [%d, %d], got %d", MinSpeedlines, MaxSpeedlines, s.Count)
	}
	if !finiteCoord(s.CenterX) || !finiteCoord(s.CenterY) {
		return fmt.Errorf("speedlines center coordinates out of range")
	}
	if math.IsNaN(s.Angle) || math.IsInf(s.Angle, 0) || s.Angle < -360 || s.Angle > 360 {
		return fmt.Errorf("speedlines angle_degrees must be in [-360, 360]")
	}
	if math.IsNaN(s.MinWidth) || math.IsInf(s.MinWidth, 0) || (s.MinWidth != 0 && (s.MinWidth < minSpeedlineWidth || s.MinWidth > maxSpeedlineWidth)) {
		return fmt.Errorf("speedlines min_width_px must be 0 or in [%g, %g]", minSpeedlineWidth, maxSpeedlineWidth)
	}
	if math.IsNaN(s.MaxWidth) || math.IsInf(s.MaxWidth, 0) || (s.MaxWidth != 0 && (s.MaxWidth < minSpeedlineWidth || s.MaxWidth > maxSpeedlineWidth)) {
		return fmt.Errorf("speedlines max_width_px must be 0 or in [%g, %g]", minSpeedlineWidth, maxSpeedlineWidth)
	}
	if s.MinWidth > 0 && s.MaxWidth > 0 && s.MaxWidth < s.MinWidth {
		return fmt.Errorf("speedlines max_width_px (%g) must be >= min_width_px (%g)", s.MaxWidth, s.MinWidth)
	}
	if math.IsNaN(s.Taper) || math.IsInf(s.Taper, 0) || s.Taper < 0 || s.Taper > 1 {
		return fmt.Errorf("speedlines taper must be in [0, 1]")
	}
	if math.IsNaN(s.Jitter) || math.IsInf(s.Jitter, 0) || s.Jitter < 0 || s.Jitter > 1 {
		return fmt.Errorf("speedlines jitter must be in [0, 1]")
	}

	switch s.Kind {
	case SpeedlinesFocus:
		if math.IsNaN(s.InnerRadius) || math.IsInf(s.InnerRadius, 0) || s.InnerRadius < 0 || s.InnerRadius > PathCoordinateLimit {
			return fmt.Errorf("focus speedlines inner_radius_px must be in [0, %d]", PathCoordinateLimit)
		}
		if math.IsNaN(s.OuterRadius) || math.IsInf(s.OuterRadius, 0) || s.OuterRadius <= s.InnerRadius || s.OuterRadius > PathCoordinateLimit*2 {
			return fmt.Errorf("focus speedlines outer_radius_px must be > inner_radius_px and <= %d", PathCoordinateLimit*2)
		}
	case SpeedlinesParallel:
		if math.IsNaN(s.Width) || math.IsInf(s.Width, 0) || s.Width <= 0 || s.Width > PathCoordinateLimit*2 {
			return fmt.Errorf("parallel speedlines width_px must be in (0, %d]", PathCoordinateLimit*2)
		}
		if math.IsNaN(s.Height) || math.IsInf(s.Height, 0) || s.Height <= 0 || s.Height > PathCoordinateLimit*2 {
			return fmt.Errorf("parallel speedlines height_px must be in (0, %d]", PathCoordinateLimit*2)
		}
	default:
		return fmt.Errorf("unsupported speedlines kind %q", s.Kind)
	}
	return nil
}

// Transform returns a deep copy of s with its center, dimensions, widths, and angle transformed deterministically.
func (s *SpeedlinesSpec) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64, rotDeg float64, flipAxis string) *SpeedlinesSpec {
	if s == nil {
		return nil
	}
	out := s.Clone()
	if fn != nil {
		out.CenterX, out.CenterY = fn(out.CenterX, out.CenterY)
	}
	if scaleFactor > 0 && scaleFactor != 1 {
		if out.InnerRadius > 0 {
			out.InnerRadius = min(float64(PathCoordinateLimit), out.InnerRadius*scaleFactor)
		}
		if out.OuterRadius > 0 {
			out.OuterRadius = min(float64(PathCoordinateLimit*2), out.OuterRadius*scaleFactor)
		}
		if out.Width > 0 {
			out.Width = min(float64(PathCoordinateLimit*2), out.Width*scaleFactor)
		}
		if out.Height > 0 {
			out.Height = min(float64(PathCoordinateLimit*2), out.Height*scaleFactor)
		}
		if out.MinWidth > 0 {
			out.MinWidth = dryClampFloat(out.MinWidth*scaleFactor, minSpeedlineWidth, maxSpeedlineWidth)
		}
		if out.MaxWidth > 0 {
			out.MaxWidth = dryClampFloat(out.MaxWidth*scaleFactor, minSpeedlineWidth, maxSpeedlineWidth)
		}
		if out.MinWidth > 0 && out.MaxWidth > 0 && out.MaxWidth < out.MinWidth {
			out.MaxWidth = out.MinWidth
		}
	}
	if rotDeg != 0 || flipAxis != "" {
		out.Angle = dryTransformAbsAngle(out.Angle, rotDeg, flipAxis)
	}
	return out
}

// speedlineUnit returns a deterministic float64 in [0, 1) keyed by (seed, index, channel).
func speedlineUnit(seed uint32, index, channel int) float64 {
	x := uint64(seed)*0x9E3779B97F4A7C15 ^ uint64(index+1)*0xBF58476D1CE4E5B9 ^ uint64(channel+1)*0x94D049BB133111EB
	x = (x ^ (x >> 30)) * 0xBF58476D1CE4E5B9
	x = (x ^ (x >> 27)) * 0x94D049BB133111EB
	x = x ^ (x >> 31)
	return float64(x>>11) * (1.0 / (1 << 53))
}

func appendClosedSpeedlinePoly(out *strings.Builder, pts []vec2) error {
	if len(pts) < 3 {
		return nil
	}
	// Ensure consistent positive (CW in Y-down) winding so overlapping wedges always cover cleanly.
	if vec2SignedArea(pts) < 0 {
		for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
			pts[i], pts[j] = pts[j], pts[i]
		}
	}
	for i, p := range pts {
		if !validPathPoint(p.x, p.y) {
			return fmt.Errorf("speedlines path coordinates exceed ±%d px", PathCoordinateLimit)
		}
		if i == 0 {
			if out.Len() > 0 {
				out.WriteByte(' ')
			}
			out.WriteString("M ")
		} else {
			out.WriteString(" L ")
		}
		out.WriteString(fmtPathNum(p.x))
		out.WriteByte(' ')
		out.WriteString(fmtPathNum(p.y))
	}
	out.WriteString(" Z")
	return nil
}

// CompilePath generates deterministic closed tapered SVG polygons ("M ... L ... Z")
// representing manga focus lines or parallel action speedlines.
func (s *SpeedlinesSpec) CompilePath() (string, error) {
	if s == nil {
		return "", fmt.Errorf("speedlines spec is nil")
	}
	if err := s.Validate(); err != nil {
		return "", err
	}

	minW := s.MinWidth
	if minW == 0 {
		minW = 1.0
	}
	maxW := s.MaxWidth
	if maxW == 0 {
		maxW = max(minW, 4.0)
	}
	effTaper := s.Taper
	if effTaper == 0 {
		effTaper = 1.0
	}

	var out strings.Builder
	switch s.Kind {
	case SpeedlinesFocus:
		baseAng := s.Angle * math.Pi / 180.0
		step := 2.0 * math.Pi / float64(s.Count)
		radSpan := s.OuterRadius - s.InnerRadius
		for i := range s.Count {
			dAng := (speedlineUnit(s.Seed, i, 0)*2.0 - 1.0) * 0.45 * step * s.Jitter
			ang := baseAng + float64(i)*step + dAng
			sin, cos := math.Sincos(ang)
			// Unit ray direction u and perpendicular perp.
			ux, uy := cos, sin
			px, py := -sin, cos

			rIn := s.InnerRadius + (speedlineUnit(s.Seed, i, 1)*2.0-1.0)*0.25*radSpan*s.Jitter
			rIn = dryClampFloat(rIn, 0, s.OuterRadius-0.5)
			rOut := s.OuterRadius

			wOuter := minW + speedlineUnit(s.Seed, i, 2)*(maxW-minW)
			wInner := wOuter * (1.0 - effTaper)
			halfOut := wOuter * 0.5
			halfIn := wInner * 0.5

			oL := vec2{s.CenterX + rOut*ux + halfOut*px, s.CenterY + rOut*uy + halfOut*py}
			oR := vec2{s.CenterX + rOut*ux - halfOut*px, s.CenterY + rOut*uy - halfOut*py}

			var poly []vec2
			if halfIn <= 1e-4 {
				tip := vec2{s.CenterX + rIn*ux, s.CenterY + rIn*uy}
				poly = []vec2{tip, oL, oR}
			} else {
				iL := vec2{s.CenterX + rIn*ux + halfIn*px, s.CenterY + rIn*uy + halfIn*py}
				iR := vec2{s.CenterX + rIn*ux - halfIn*px, s.CenterY + rIn*uy - halfIn*py}
				poly = []vec2{iL, oL, oR, iR}
			}
			if err := appendClosedSpeedlinePoly(&out, poly); err != nil {
				return "", err
			}
		}

	case SpeedlinesParallel:
		ang := s.Angle * math.Pi / 180.0
		sin, cos := math.Sincos(ang)
		ux, uy := cos, sin
		px, py := -sin, cos
		bandStep := s.Height / float64(s.Count)

		for i := range s.Count {
			frac := (float64(i)+0.5)/float64(s.Count) - 0.5
			yOff := frac*s.Height + (speedlineUnit(s.Seed, i, 0)*2.0-1.0)*0.45*bandStep*s.Jitter
			halfLen := (s.Width * 0.5) * (1.0 - 0.35*s.Jitter*speedlineUnit(s.Seed, i, 1))
			if halfLen < 0.5 {
				halfLen = 0.5
			}
			xShift := (speedlineUnit(s.Seed, i, 2)*2.0 - 1.0) * (s.Width * 0.15) * s.Jitter

			mx := s.CenterX + xShift*ux + yOff*px
			my := s.CenterY + xShift*uy + yOff*py

			wMid := minW + speedlineUnit(s.Seed, i, 3)*(maxW-minW)
			wTip := wMid * (1.0 - effTaper)
			halfMid := wMid * 0.5
			halfTip := wTip * 0.5

			s0x, s0y := mx-halfLen*ux, my-halfLen*uy
			s1x, s1y := mx+halfLen*ux, my+halfLen*uy

			var poly []vec2
			if halfTip <= 1e-4 {
				// Sharp double-tapered manga action streak.
				poly = []vec2{
					{s0x, s0y},
					{mx + halfMid*px, my + halfMid*py},
					{s1x, s1y},
					{mx - halfMid*px, my - halfMid*py},
				}
			} else {
				poly = []vec2{
					{s0x + halfTip*px, s0y + halfTip*py},
					{mx + halfMid*px, my + halfMid*py},
					{s1x + halfTip*px, s1y + halfTip*py},
					{s1x - halfTip*px, s1y - halfTip*py},
					{mx - halfMid*px, my - halfMid*py},
					{s0x - halfTip*px, s0y - halfTip*py},
				}
			}
			if err := appendClosedSpeedlinePoly(&out, poly); err != nil {
				return "", err
			}
		}
	}

	if out.Len() == 0 {
		return "", fmt.Errorf("speedlines produced no geometry")
	}
	return out.String(), nil
}
