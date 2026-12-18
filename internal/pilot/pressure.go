package pilot

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	PressureBrush      = "pressure-round.v1"
	PressureFlatBrush  = "pressure-flat.v1"
	PressureSampling   = "polyline-linear.v1"
	PressureCubic      = "cubic-adaptive.v1"
	MaxPressureSamples = 256
	maxPressureWidth   = 64
	MinFlatTipAspect   = 0.15
	MaxFlatTipAspect   = 1.0
)

// PressureSample records document x, document y and explicit normalized pressure.
type PressureSample [3]float64

func (p PressureSample) MarshalJSON() ([]byte, error) {
	for i, value := range p {
		if value == 0 {
			p[i] = 0
		}
	}
	return json.Marshal([3]float64(p))
}

func (p *PressureSample) UnmarshalJSON(data []byte) error {
	var fields []*float64
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if len(fields) != 3 || fields[0] == nil || fields[1] == nil || fields[2] == nil {
		return errors.New("a pressure sample requires numeric x, y and pressure")
	}
	for i, value := range fields {
		p[i] = *value
		if p[i] == 0 {
			p[i] = 0
		}
	}
	return nil
}

type PressureStroke struct {
	Brush           string           `json:"brush"`
	CoordinateSpace string           `json:"coordinate_space"`
	PressureMode    string           `json:"pressure_mode"`
	Sampling        string           `json:"sampling"`
	MaxWidth        float64          `json:"max_width_px"`
	TipAspect       float64          `json:"tip_aspect,omitempty"`
	TipAngle        float64          `json:"tip_angle,omitempty"`
	Samples         []PressureSample `json:"samples"`
}

func (s PressureStroke) validate() error {
	if s.Brush == "" || s.Sampling == "" || s.CoordinateSpace != "document" || s.PressureMode != "explicit" ||
		!(s.MaxWidth >= 0.25 && s.MaxWidth <= maxPressureWidth) {
		return fmt.Errorf("pressure recipe needs a brush, a sampling version, explicit document pressure and width in [0.25, %d]", maxPressureWidth)
	}
	if s.Brush == PressureFlatBrush {
		if !(s.TipAspect >= MinFlatTipAspect && s.TipAspect <= MaxFlatTipAspect) {
			return fmt.Errorf("flat pressure brush requires tip_aspect in [%g, %g]", MinFlatTipAspect, MaxFlatTipAspect)
		}
		if !(s.TipAngle >= -180 && s.TipAngle <= 180) {
			return errors.New("flat pressure brush requires tip_angle in [-180, 180]")
		}
	} else if s.TipAspect != 0 || s.TipAngle != 0 {
		return errors.New("tip_aspect and tip_angle are only supported with pressure-flat.v1")
	}
	if len(s.Samples) == 0 || len(s.Samples) > MaxPressureSamples {
		return fmt.Errorf("E_RESOURCE_LIMIT: pressure recipe requires 1–%d samples", MaxPressureSamples)
	}
	if s.Sampling == PressureCubic && (len(s.Samples) < 4 || (len(s.Samples)-1)%3 != 0) {
		return errors.New("cubic pressure stroke requires a starting point followed by groups of three control points")
	}
	for i, point := range s.Samples {
		if !(math.Abs(point[0]) <= BrushCoordinateLimit && math.Abs(point[1]) <= BrushCoordinateLimit && point[2] >= 0 && point[2] <= 1) {
			return fmt.Errorf("invalid document point or pressure at sample %d", i)
		}
	}
	return nil
}

func (s PressureStroke) Available() bool {
	return (s.Brush == PressureBrush || s.Brush == PressureFlatBrush) &&
		(s.Sampling == PressureSampling || s.Sampling == PressureCubic)
}

func (s PressureStroke) ValidateForEditing() error {
	if err := s.validate(); err != nil {
		return err
	}
	if !s.Available() {
		return fmt.Errorf("E_UNSUPPORTED_GENERATOR: brush %q or sampling %q", s.Brush, s.Sampling)
	}
	return nil
}

// outline emits one frozen nonzero-winding fill. Each segment is the linear
// sweep between two circular nibs. A contained nib needs no connecting strip.
func (s PressureStroke) outline() (string, error) {
	if err := s.ValidateForEditing(); err != nil {
		return "", err
	}
	samples := s.Samples
	if s.Sampling == PressureCubic {
		var err error
		samples, err = s.sampleCubics()
		if err != nil {
			return "", err
		}
	}
	points := simplifyPressure(samples)
	var path strings.Builder
	s.appendPolylineOutline(&path, points)
	if path.Len() == 0 {
		return "M 0 0 Z", nil // An explicit all-zero trajectory deposits no paint.
	}
	return path.String(), nil
}

func (s PressureStroke) appendPolylineOutline(path *strings.Builder, points []PressureSample) {
	radii := make([]float64, len(points))
	if s.Brush == PressureFlatBrush {
		sin, cos := math.Sincos(s.TipAngle * math.Pi / 180)
		aspect := s.TipAspect
		for i, p := range points {
			radii[i] = p[2] * s.MaxWidth / 2
			if radii[i] > 0 {
				appendFlatNib(path, p, radii[i], aspect, cos, sin)
			}
		}
		for i := 1; i < len(points); i++ {
			appendFlatSweep(path, points[i-1], points[i], radii[i-1], radii[i], aspect, cos, sin)
		}
		return
	}
	for i, p := range points {
		radii[i] = p[2] * s.MaxWidth / 2
		if radii[i] > 0 {
			appendPressureCircle(path, p, radii[i])
		}
	}
	for i := 1; i < len(points); i++ {
		appendPressureSweep(path, points[i-1], points[i], radii[i-1], radii[i])
	}
}

// Each cubic uses three handles after the initial (x, y, pressure) point.
// Pressure follows the same Bézier basis as the two position coordinates.
func (s PressureStroke) sampleCubics() ([]PressureSample, error) {
	const maxPoints = 1024
	const tolerance = 0.125
	points := []PressureSample{s.Samples[0]}
	interpolate := func(a, b PressureSample, t float64) PressureSample {
		return PressureSample{a[0] + t*(b[0]-a[0]), a[1] + t*(b[1]-a[1]), a[2] + t*(b[2]-a[2])}
	}
	near := func(mark, chord PressureSample) bool {
		return math.Hypot(mark[0]-chord[0], mark[1]-chord[1]) <= tolerance &&
			math.Abs(mark[2]-chord[2])*s.MaxWidth/2 <= tolerance
	}
	var appendCurve func(PressureSample, PressureSample, PressureSample, PressureSample) error
	appendCurve = func(a, b, c, d PressureSample) error {
		if len(points) >= maxPoints {
			return fmt.Errorf("cubic pressure stroke exceeds %d resolved points; split it into separate strokes", maxPoints)
		}
		if near(b, interpolate(a, d, 1.0/3)) && near(c, interpolate(a, d, 2.0/3)) {
			points = append(points, d)
			return nil
		}
		ab, bc, cd := interpolate(a, b, .5), interpolate(b, c, .5), interpolate(c, d, .5)
		left, right := interpolate(ab, bc, .5), interpolate(bc, cd, .5)
		middle := interpolate(left, right, .5)
		if err := appendCurve(a, ab, left, middle); err != nil {
			return err
		}
		return appendCurve(middle, right, cd, d)
	}
	for i := 0; i+3 < len(s.Samples); i += 3 {
		if err := appendCurve(s.Samples[i], s.Samples[i+1], s.Samples[i+2], s.Samples[i+3]); err != nil {
			return nil, err
		}
	}
	return points, nil
}

func simplifyPressure(samples []PressureSample) []PressureSample {
	points := make([]PressureSample, 0, len(samples))
	for _, p := range samples {
		if n := len(points); n > 0 && points[n-1] == p {
			continue
		}
		for len(points) > 1 {
			n := len(points)
			if !interpolatedPressure(points[n-2], points[n-1], p) {
				break
			}
			points = points[:n-1]
		}
		points = append(points, p)
	}
	return points
}

func interpolatedPressure(a, b, c PressureSample) bool {
	dx, dy := c[0]-a[0], c[1]-a[1]
	length2 := dx*dx + dy*dy
	if length2 == 0 {
		return false
	}
	t := ((b[0]-a[0])*dx + (b[1]-a[1])*dy) / length2
	const tolerance = 1e-9
	return t > 0 && t < 1 && math.Abs(b[0]-(a[0]+t*dx)) <= tolerance &&
		math.Abs(b[1]-(a[1]+t*dy)) <= tolerance && math.Abs(b[2]-(a[2]+t*(c[2]-a[2]))) <= tolerance
}

func appendPressureCircle(path *strings.Builder, p PressureSample, radius float64) {
	const steps = 24
	for i := range steps {
		angle := 2 * math.Pi * float64(i) / steps
		appendPressureVertex(path, i == 0, p[0]+radius*math.Cos(angle), p[1]+radius*math.Sin(angle))
	}
	path.WriteString(" Z")
}

func appendPressureSweep(path *strings.Builder, a, b PressureSample, ar, br float64) {
	dx, dy := b[0]-a[0], b[1]-a[1]
	length := math.Hypot(dx, dy)
	change := br - ar
	if length <= math.Abs(change) || (ar == 0 && br == 0) {
		return
	}
	ux, uy := dx/length, dy/length
	parallel := -change / length
	perp := math.Sqrt(max(0, 1-parallel*parallel))
	tx, ty := parallel*ux+perp*uy, parallel*uy-perp*ux
	bx, by := parallel*ux-perp*uy, parallel*uy+perp*ux
	appendPressureVertex(path, true, a[0]+ar*tx, a[1]+ar*ty)
	appendPressureVertex(path, false, b[0]+br*tx, b[1]+br*ty)
	appendPressureVertex(path, false, b[0]+br*bx, b[1]+br*by)
	appendPressureVertex(path, false, a[0]+ar*bx, a[1]+ar*by)
	path.WriteString(" Z")
}

func appendFlatNib(path *strings.Builder, p PressureSample, radius, aspect, cos, sin float64) {
	const steps = 24
	ry := radius * aspect
	for i := range steps {
		angle := 2 * math.Pi * float64(i) / steps
		lx := radius * math.Cos(angle)
		ly := ry * math.Sin(angle)
		wx := p[0] + lx*cos - ly*sin
		wy := p[1] + lx*sin + ly*cos
		appendPressureVertex(path, i == 0, wx, wy)
	}
	path.WriteString(" Z")
}

// appendFlatSweep computes the exact convex tangent sweep between two rotated
// elliptical nibs by transforming into nib-normalized isotropic coordinates where
// each ellipse is an exact circle of radius r, then mapping the tangent quad back.
func appendFlatSweep(path *strings.Builder, a, b PressureSample, ar, br, aspect, cos, sin float64) {
	if ar == 0 && br == 0 {
		return
	}
	dx, dy := b[0]-a[0], b[1]-a[1]
	// Forward affine transform into nib-isotropic space: rotate by -angle, divide y by aspect.
	du := dx*cos + dy*sin
	dv := (-dx*sin + dy*cos) / aspect
	length := math.Hypot(du, dv)
	change := br - ar
	if length <= math.Abs(change) {
		return
	}
	ux, uy := du/length, dv/length
	parallel := -change / length
	perp := math.Sqrt(max(0, 1-parallel*parallel))
	// Tangent unit offsets in nib-isotropic space.
	tu, tv := parallel*ux+perp*uy, parallel*uy-perp*ux
	bu, bv := parallel*ux-perp*uy, parallel*uy+perp*ux
	// Inverse affine transform back to world space: scale y by aspect, rotate by +angle.
	toWorld := func(origin PressureSample, r, u, v float64) (float64, float64) {
		lx := r * u
		ly := r * v * aspect
		return origin[0] + lx*cos - ly*sin, origin[1] + lx*sin + ly*cos
	}
	x0, y0 := toWorld(a, ar, tu, tv)
	x1, y1 := toWorld(b, br, tu, tv)
	x2, y2 := toWorld(b, br, bu, bv)
	x3, y3 := toWorld(a, ar, bu, bv)
	appendPressureVertex(path, true, x0, y0)
	appendPressureVertex(path, false, x1, y1)
	appendPressureVertex(path, false, x2, y2)
	appendPressureVertex(path, false, x3, y3)
	path.WriteString(" Z")
}

func appendPressureVertex(path *strings.Builder, first bool, x, y float64) {
	if path.Len() != 0 {
		path.WriteByte(' ')
	}
	if first {
		path.WriteString("M ")
	} else {
		path.WriteString("L ")
	}
	path.WriteString(pressureCoordinate(x))
	path.WriteByte(' ')
	path.WriteString(pressureCoordinate(y))
}

func pressureCoordinate(value float64) string {
	const grid = 256
	q := math.Round(value*grid) / grid
	if q == 0 {
		return "0"
	}
	return strconv.FormatFloat(q, 'f', -1, 64)
}

func (s PressureStroke) binding(path string) (string, error) {
	data, err := json.Marshal(struct {
		Recipe PressureStroke `json:"recipe"`
		Path   string         `json:"path"`
	}{s, path})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
