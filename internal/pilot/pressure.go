package pilot

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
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

type PressureSpan struct {
	Path      string     `json:"path"`
	Opacity   uint16     `json:"opacity_q16"`
	T         float64    `json:"t,omitempty"`
	Pressure  float64    `json:"pressure,omitempty"`
	Start     [2]float64 `json:"start,omitempty"`
	End       [2]float64 `json:"end,omitempty"`
	ArcStart  float64    `json:"arc_start_px,omitempty"`
	HalfWidth float64    `json:"half_width_px,omitempty"`
}

// LocalUV maps a document-space point (docX, docY) into along-stroke pixel coordinate uPx
// and normalized cross-stroke coordinate vNorm in [-1, 1] using this span's axis metadata.
func (s PressureSpan) LocalUV(docX, docY float64) (uPx, vNorm float64) {
	dx := s.End[0] - s.Start[0]
	dy := s.End[1] - s.Start[1]
	segLen := math.Hypot(dx, dy)
	rx := docX - s.Start[0]
	ry := docY - s.Start[1]
	var cross float64
	if segLen > 1e-9 {
		ux, uy := dx/segLen, dy/segLen
		uPx = s.ArcStart + rx*ux + ry*uy
		cross = -rx*uy + ry*ux
	} else {
		uPx = s.ArcStart + rx
		cross = ry
	}
	if s.HalfWidth > 1e-9 {
		vNorm = math.Max(-1.0, math.Min(1.0, cross/s.HalfWidth))
	}
	return uPx, vNorm
}

type PressureStroke struct {
	Brush           string            `json:"brush"`
	CoordinateSpace string            `json:"coordinate_space"`
	PressureMode    string            `json:"pressure_mode"`
	Sampling        string            `json:"sampling"`
	MaxWidth        float64           `json:"max_width_px"`
	TipAspect       float64           `json:"tip_aspect,omitempty"`
	TipAngle        float64           `json:"tip_angle,omitempty"`
	OpacityPressure bool              `json:"opacity_pressure,omitempty"`
	OpacityMin      float64           `json:"opacity_min,omitempty"`
	OpacityCurve    float64           `json:"opacity_curve,omitempty"`
	BrushTexture    *BrushTextureSpec `json:"brush_texture,omitempty"`
	Samples         []PressureSample  `json:"samples"`
}

// Clone returns a deep copy of PressureStroke.
func (s *PressureStroke) Clone() *PressureStroke {
	if s == nil {
		return nil
	}
	cp := *s
	cp.BrushTexture = s.BrushTexture.Clone()
	if s.Samples != nil {
		cp.Samples = slices.Clone(s.Samples)
	}
	return &cp
}

// Equal reports whether two PressureStroke values are structurally and numerically identical.
func (s *PressureStroke) Equal(other *PressureStroke) bool {
	if s == nil || other == nil {
		return s == other
	}
	return s.Brush == other.Brush &&
		s.CoordinateSpace == other.CoordinateSpace &&
		s.PressureMode == other.PressureMode &&
		s.Sampling == other.Sampling &&
		s.MaxWidth == other.MaxWidth &&
		s.TipAspect == other.TipAspect &&
		s.TipAngle == other.TipAngle &&
		s.OpacityPressure == other.OpacityPressure &&
		s.OpacityMin == other.OpacityMin &&
		s.OpacityCurve == other.OpacityCurve &&
		s.BrushTexture.Equal(other.BrushTexture) &&
		slices.Equal(s.Samples, other.Samples)
}

// Validate checks PressureStroke fields including optional BrushTexture.
func (s *PressureStroke) Validate() error {
	if s == nil {
		return nil
	}
	return s.validate()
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
	if s.OpacityPressure {
		if math.IsNaN(s.OpacityMin) || math.IsInf(s.OpacityMin, 0) || s.OpacityMin < 0 || s.OpacityMin > 1 {
			return errors.New("pressure opacity_min must be in [0, 1]")
		}
		if s.OpacityCurve != 0 && (math.IsNaN(s.OpacityCurve) || math.IsInf(s.OpacityCurve, 0) || s.OpacityCurve < 0.25 || s.OpacityCurve > 4.0) {
			return errors.New("pressure opacity_curve must be 0 or in [0.25, 4.0]")
		}
	} else if s.OpacityMin != 0 || s.OpacityCurve != 0 {
		return errors.New("opacity_min and opacity_curve require opacity_pressure")
	}
	if s.BrushTexture != nil {
		if err := s.BrushTexture.Validate(); err != nil {
			return err
		}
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
	path, _, err := s.outlineWithSpans()
	return path, err
}

func (s PressureStroke) opacityFactor(pressure float64) float64 {
	curve := s.OpacityCurve
	if curve == 0 {
		curve = 1.0
	}
	p := clamp01(pressure)
	t := math.Pow(p, curve)
	return clamp01(s.OpacityMin + (1.0-s.OpacityMin)*t)
}

func (s PressureStroke) outlineWithSpans() (string, []PressureSpan, error) {
	return s.outlineWithOptions(false)
}

func (s PressureStroke) outlineWithOptions(alongStroke bool) (string, []PressureSpan, error) {
	if err := s.ValidateForEditing(); err != nil {
		return "", nil, err
	}
	samples := s.Samples
	if s.Sampling == PressureCubic {
		var err error
		samples, err = s.sampleCubics()
		if err != nil {
			return "", nil, err
		}
	}
	points := simplifyPressure(samples)
	var path strings.Builder
	s.appendPolylineOutline(&path, points)
	if path.Len() == 0 {
		return "M 0 0 Z", nil, nil // An explicit all-zero trajectory deposits no paint.
	}
	if alongStroke || s.BrushTexture != nil {
		spans := s.buildAlongStrokeSpans(points)
		if len(spans) == 0 {
			return "M 0 0 Z", nil, nil
		}
		return path.String(), spans, nil
	}
	if !s.OpacityPressure {
		return path.String(), nil, nil
	}
	spans := s.buildSpans(points)
	if len(spans) == 0 {
		return "M 0 0 Z", nil, nil
	}
	return path.String(), spans, nil
}

// buildAlongStrokeSpans partitions a pressure stroke into sequential arc-length
// spans carrying normalized parameter T in [0, 1] for AlongStroke gradients.
func (s PressureStroke) buildAlongStrokeSpans(points []PressureSample) []PressureSpan {
	if len(points) == 0 {
		return nil
	}
	cumLen := make([]float64, len(points))
	for i := 1; i < len(points); i++ {
		cumLen[i] = cumLen[i-1] + math.Hypot(points[i][0]-points[i-1][0], points[i][1]-points[i-1][1])
	}
	totalLen := cumLen[len(points)-1]
	isFlat := s.Brush == PressureFlatBrush
	var sin, cos float64
	if isFlat {
		sin, cos = math.Sincos(s.TipAngle * math.Pi / 180)
	}
	if totalLen <= 1e-9 || len(points) == 1 {
		var pb strings.Builder
		r := points[0][2] * s.MaxWidth / 2
		if r <= 0 {
			return nil
		}
		if isFlat {
			appendFlatNib(&pb, points[0], r, s.TipAspect, cos, sin)
		} else {
			appendPressureCircle(&pb, points[0], r)
		}
		opQ16 := uint16(65535)
		if s.OpacityPressure {
			opQ16 = clampU16Float(s.opacityFactor(points[0][2]) * 65535.0)
		}
		return []PressureSpan{{
			Path:      pb.String(),
			Opacity:   opQ16,
			T:         0,
			Pressure:  points[0][2],
			Start:     [2]float64{points[0][0], points[0][1]},
			End:       [2]float64{points[0][0], points[0][1]},
			ArcStart:  0,
			HalfWidth: r,
		}}
	}

	const numSpans = 32
	sampleAtDist := func(dist float64) PressureSample {
		if dist <= 0 {
			return points[0]
		}
		if dist >= totalLen {
			return points[len(points)-1]
		}
		lo, hi := 0, len(points)-1
		for lo+1 < hi {
			mid := (lo + hi) / 2
			if cumLen[mid] <= dist {
				lo = mid
			} else {
				hi = mid
			}
		}
		segLen := cumLen[hi] - cumLen[lo]
		if segLen <= 1e-12 {
			return points[lo]
		}
		u := (dist - cumLen[lo]) / segLen
		a, b := points[lo], points[hi]
		return PressureSample{
			a[0] + u*(b[0]-a[0]),
			a[1] + u*(b[1]-a[1]),
			a[2] + u*(b[2]-a[2]),
		}
	}

	spans := make([]PressureSpan, 0, numSpans)
	for k := range numSpans {
		d0 := totalLen * float64(k) / float64(numSpans)
		d1 := totalLen * float64(k+1) / float64(numSpans)
		// Collect polyline vertices inside [d0, d1] so sharp bends stay crisp.
		segPts := make([]PressureSample, 0, 4)
		segPts = append(segPts, sampleAtDist(d0))
		for i := 1; i < len(points)-1; i++ {
			if cumLen[i] > d0+1e-9 && cumLen[i] < d1-1e-9 {
				segPts = append(segPts, points[i])
			}
		}
		segPts = append(segPts, sampleAtDist(d1))

		var pb strings.Builder
		s.appendPolylineOutline(&pb, segPts)
		if pb.Len() == 0 {
			continue
		}
		pStart := segPts[0]
		pEnd := segPts[len(segPts)-1]
		midP := sampleAtDist(0.5 * (d0 + d1))[2]
		opQ16 := uint16(65535)
		if s.OpacityPressure {
			opQ16 = clampU16Float(s.opacityFactor(midP) * 65535.0)
			if opQ16 == 0 {
				continue
			}
		}
		t := float64(k) / float64(numSpans-1)
		hw := max(midP*s.MaxWidth*0.5, 0.25)
		spans = append(spans, PressureSpan{
			Path:      pb.String(),
			Opacity:   opQ16,
			T:         t,
			Pressure:  midP,
			Start:     [2]float64{pStart[0], pStart[1]},
			End:       [2]float64{pEnd[0], pEnd[1]},
			ArcStart:  d0,
			HalfWidth: hw,
		})
	}
	return spans
}

// buildSpans subdivides polyline segments where pressure-opacity varies and
// groups nib/sweep sub-contours by quantized opacity level for max-coverage compositing.
func (s PressureStroke) buildSpans(points []PressureSample) []PressureSpan {
	if len(points) == 0 {
		return nil
	}
	const levels = 64
	subdivided := make([]PressureSample, 0, len(points)*2)
	subdivided = append(subdivided, points[0])
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		opA := s.opacityFactor(a[2])
		opB := s.opacityFactor(b[2])
		steps := max(1, min(levels, int(math.Ceil(math.Abs(opB-opA)*float64(levels)))))
		for step := 1; step <= steps; step++ {
			t := float64(step) / float64(steps)
			subdivided = append(subdivided, PressureSample{
				a[0] + t*(b[0]-a[0]),
				a[1] + t*(b[1]-a[1]),
				a[2] + t*(b[2]-a[2]),
			})
		}
	}

	var buckets [levels + 1]strings.Builder
	radii := make([]float64, len(subdivided))
	isFlat := s.Brush == PressureFlatBrush
	var sin, cos float64
	if isFlat {
		sin, cos = math.Sincos(s.TipAngle * math.Pi / 180)
	}
	for i, p := range subdivided {
		radii[i] = p[2] * s.MaxWidth / 2
		if radii[i] <= 0 {
			continue
		}
		lvl := int(math.Round(s.opacityFactor(p[2]) * float64(levels)))
		if lvl <= 0 {
			continue
		}
		if lvl > levels {
			lvl = levels
		}
		if isFlat {
			appendFlatNib(&buckets[lvl], p, radii[i], s.TipAspect, cos, sin)
		} else {
			appendPressureCircle(&buckets[lvl], p, radii[i])
		}
	}
	for i := 1; i < len(subdivided); i++ {
		if radii[i-1] <= 0 && radii[i] <= 0 {
			continue
		}
		midP := 0.5 * (subdivided[i-1][2] + subdivided[i][2])
		lvl := int(math.Round(s.opacityFactor(midP) * float64(levels)))
		if lvl <= 0 {
			continue
		}
		if lvl > levels {
			lvl = levels
		}
		if isFlat {
			appendFlatSweep(&buckets[lvl], subdivided[i-1], subdivided[i], radii[i-1], radii[i], s.TipAspect, cos, sin)
		} else {
			appendPressureSweep(&buckets[lvl], subdivided[i-1], subdivided[i], radii[i-1], radii[i])
		}
	}

	var spans []PressureSpan
	for lvl := 1; lvl <= levels; lvl++ {
		if buckets[lvl].Len() == 0 {
			continue
		}
		opQ16 := uint16(math.Round(float64(lvl) / float64(levels) * 65535.0))
		if opQ16 == 0 {
			continue
		}
		spans = append(spans, PressureSpan{
			Path:    buckets[lvl].String(),
			Opacity: opQ16,
		})
	}
	return spans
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
	return s.bindingWithSpans(path, nil)
}

func (s PressureStroke) bindingWithSpans(path string, spans []PressureSpan) (string, error) {
	var data []byte
	var err error
	if len(spans) == 0 {
		data, err = json.Marshal(struct {
			Recipe PressureStroke `json:"recipe"`
			Path   string         `json:"path"`
		}{s, path})
	} else {
		data, err = json.Marshal(struct {
			Recipe PressureStroke `json:"recipe"`
			Path   string         `json:"path"`
			Spans  []PressureSpan `json:"spans"`
		}{s, path, spans})
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
