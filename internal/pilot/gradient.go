package pilot

import (
	"fmt"
	"math"
	"slices"
)

const (
	GradientLinear      = "linear"
	GradientRadial      = "radial"
	GradientConic       = "conic"
	GradientMesh        = "mesh"
	GradientSpaceSRGB   = "srgb"
	GradientSpaceLinear = "linear"
	GradientSpaceOKLab  = "oklab"
	GradientSpacePigment = "pigment"
	MinGradientStops    = 2
	MaxGradientStops    = 32
	MinMeshPoints       = 2
	MaxMeshPoints       = 16
	minMeshWeight       = 0.1
	maxMeshWeight       = 16.0
)

// GradientStop defines one color/opacity keyframe along a gradient in [0, 1].
type GradientStop struct {
	Offset  float64 `json:"offset"`
	Color   string  `json:"color"`
	Opacity *uint16 `json:"opacity_q16,omitempty"`
}

func (s GradientStop) opacity() uint16 {
	if s.Opacity == nil {
		return 65535
	}
	return *s.Opacity
}

// MeshPoint defines one control point for a freeform Shepard-interpolated mesh gradient.
type MeshPoint struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Color   string  `json:"color"`
	Opacity *uint16 `json:"opacity_q16,omitempty"`
	Weight  float64 `json:"weight,omitempty"`
}

func (p MeshPoint) opacity() uint16 {
	if p.Opacity == nil {
		return 65535
	}
	return *p.Opacity
}

func (p MeshPoint) weight() float64 {
	if p.Weight == 0 {
		return 1.0
	}
	return p.Weight
}

// Gradient defines a deterministic linear, radial, conic, or mesh fill/stroke
// gradient in document coordinates.
type Gradient struct {
	Kind       string         `json:"kind"`
	Start      [2]float64     `json:"start"`
	End        [2]float64     `json:"end"`
	Radius     float64        `json:"radius,omitempty"`
	Angle      float64        `json:"angle_degrees,omitempty"`
	Stops      []GradientStop `json:"stops,omitempty"`
	Points      []MeshPoint    `json:"points,omitempty"`
	ColorSpace  string         `json:"color_space,omitempty"`
	AlongStroke bool           `json:"along_stroke,omitempty"`
}

// Clone returns a deep copy of the gradient.
func (g *Gradient) Clone() *Gradient {
	if g == nil {
		return nil
	}
	cp := *g
	if g.Stops != nil {
		cp.Stops = make([]GradientStop, len(g.Stops))
		for i, s := range g.Stops {
			cp.Stops[i] = s
			if s.Opacity != nil {
				v := *s.Opacity
				cp.Stops[i].Opacity = &v
			}
		}
	}
	if g.Points != nil {
		cp.Points = make([]MeshPoint, len(g.Points))
		for i, p := range g.Points {
			cp.Points[i] = p
			if p.Opacity != nil {
				v := *p.Opacity
				cp.Points[i].Opacity = &v
			}
		}
	}
	return &cp
}

// Equal reports whether two gradients are structurally and numerically identical.
func (g *Gradient) Equal(other *Gradient) bool {
	if g == nil || other == nil {
		return g == other
	}
	if g.Kind != other.Kind || g.Start != other.Start || g.End != other.End ||
		g.Radius != other.Radius || g.Angle != other.Angle || g.ColorSpace != other.ColorSpace ||
		g.AlongStroke != other.AlongStroke ||
		len(g.Stops) != len(other.Stops) || len(g.Points) != len(other.Points) {
		return false
	}
	for i := range g.Stops {
		a, b := g.Stops[i], other.Stops[i]
		if a.Offset != b.Offset || a.Color != b.Color || a.opacity() != b.opacity() {
			return false
		}
	}
	for i := range g.Points {
		a, b := g.Points[i], other.Points[i]
		if a.X != b.X || a.Y != b.Y || a.Color != b.Color || a.opacity() != b.opacity() || a.weight() != b.weight() {
			return false
		}
	}
	return true
}

// ResolvePalette returns a cloned gradient with all "$token" stop and mesh point colors resolved.
func (g *Gradient) ResolvePalette(palette map[string]string) (*Gradient, error) {
	if g == nil {
		return nil, nil
	}
	out := g.Clone()
	for i := range out.Stops {
		resolved, err := resolvePaletteColor(palette, out.Stops[i].Color)
		if err != nil {
			return nil, fmt.Errorf("gradient stop %d: %w", i, err)
		}
		out.Stops[i].Color = resolved
	}
	for i := range out.Points {
		resolved, err := resolvePaletteColor(palette, out.Points[i].Color)
		if err != nil {
			return nil, fmt.Errorf("gradient mesh point %d: %w", i, err)
		}
		out.Points[i].Color = resolved
	}
	return out, nil
}

// Validate checks gradient kind, color space, coordinates, radius/angle, stops, and mesh points.
func (g *Gradient) Validate() error {
	if g == nil {
		return nil
	}
	switch g.ColorSpace {
	case "", GradientSpaceSRGB, GradientSpaceLinear, GradientSpaceOKLab, GradientSpacePigment:
	default:
		return fmt.Errorf("unsupported gradient color_space %q", g.ColorSpace)
	}
	switch g.Kind {
	case GradientLinear:
		if !finiteCoord(g.Start[0]) || !finiteCoord(g.Start[1]) {
			return fmt.Errorf("gradient start coordinates out of range")
		}
		if !finiteCoord(g.End[0]) || !finiteCoord(g.End[1]) {
			return fmt.Errorf("gradient end coordinates out of range")
		}
		if g.Angle != 0 || len(g.Points) != 0 {
			return fmt.Errorf("linear gradient does not support angle_degrees or points")
		}
		return validateGradientStops(g.Stops)
	case GradientRadial:
		if !finiteCoord(g.Start[0]) || !finiteCoord(g.Start[1]) {
			return fmt.Errorf("gradient start coordinates out of range")
		}
		if math.IsNaN(g.Radius) || math.IsInf(g.Radius, 0) || g.Radius <= 0 || g.Radius > PathCoordinateLimit*2 {
			return fmt.Errorf("radial gradient requires finite radius in (0, %d]", PathCoordinateLimit*2)
		}
		if math.IsNaN(g.End[0]) || math.IsInf(g.End[0], 0) || math.IsNaN(g.End[1]) || math.IsInf(g.End[1], 0) {
			return fmt.Errorf("gradient end coordinates must be finite")
		}
		if g.Angle != 0 || len(g.Points) != 0 {
			return fmt.Errorf("radial gradient does not support angle_degrees or points")
		}
		return validateGradientStops(g.Stops)
	case GradientConic:
		if !finiteCoord(g.Start[0]) || !finiteCoord(g.Start[1]) {
			return fmt.Errorf("gradient start coordinates out of range")
		}
		if math.IsNaN(g.End[0]) || math.IsInf(g.End[0], 0) || math.IsNaN(g.End[1]) || math.IsInf(g.End[1], 0) {
			return fmt.Errorf("gradient end coordinates must be finite")
		}
		if math.IsNaN(g.Angle) || math.IsInf(g.Angle, 0) || g.Angle < -360 || g.Angle > 360 {
			return fmt.Errorf("conic gradient requires angle_degrees in [-360, 360]")
		}
		if len(g.Points) != 0 {
			return fmt.Errorf("conic gradient does not support points")
		}
		return validateGradientStops(g.Stops)
	case GradientMesh:
		if g.AlongStroke {
			return fmt.Errorf("mesh gradient does not support along_stroke")
		}
		if math.IsNaN(g.Start[0]) || math.IsInf(g.Start[0], 0) || math.IsNaN(g.Start[1]) || math.IsInf(g.Start[1], 0) ||
			math.IsNaN(g.End[0]) || math.IsInf(g.End[0], 0) || math.IsNaN(g.End[1]) || math.IsInf(g.End[1], 0) {
			return fmt.Errorf("gradient coordinates must be finite")
		}
		if g.Angle != 0 || len(g.Stops) != 0 {
			return fmt.Errorf("mesh gradient uses points rather than stops or angle_degrees")
		}
		if len(g.Points) < MinMeshPoints || len(g.Points) > MaxMeshPoints {
			return fmt.Errorf("mesh gradient requires %d to %d points, got %d", MinMeshPoints, MaxMeshPoints, len(g.Points))
		}
		for i, pt := range g.Points {
			if !finiteCoord(pt.X) || !finiteCoord(pt.Y) {
				return fmt.Errorf("gradient mesh point %d coordinates out of range", i)
			}
			if pt.Weight != 0 && !(pt.Weight >= minMeshWeight && pt.Weight <= maxMeshWeight) {
				return fmt.Errorf("gradient mesh point %d weight must be 0 or in [%g, %g]", i, minMeshWeight, maxMeshWeight)
			}
			if _, err := parseColor(pt.Color); err != nil {
				return fmt.Errorf("gradient mesh point %d: %w", i, err)
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported gradient kind %q", g.Kind)
	}
}

func validateGradientStops(stops []GradientStop) error {
	if len(stops) < MinGradientStops || len(stops) > MaxGradientStops {
		return fmt.Errorf("gradient requires %d to %d stops, got %d", MinGradientStops, MaxGradientStops, len(stops))
	}
	prev := -1.0
	for i, stop := range stops {
		if math.IsNaN(stop.Offset) || stop.Offset < 0 || stop.Offset > 1 {
			return fmt.Errorf("gradient stop %d offset must be in [0, 1]", i)
		}
		if stop.Offset < prev {
			return fmt.Errorf("gradient stop %d offset %g is less than previous %g", i, stop.Offset, prev)
		}
		if _, err := parseColor(stop.Color); err != nil {
			return fmt.Errorf("gradient stop %d: %w", i, err)
		}
		prev = stop.Offset
	}
	return nil
}

func finiteCoord(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= PathCoordinateLimit
}

type preparedGradientStop struct {
	offset     float64
	r, g, b    float64 // exact 16-bit sRGB [0, 65535]
	c0, c1, c2 float64 // interpolation color space channels
	ks         [gradPigmentBands]float64
	a          float64
}

type preparedMeshPoint struct {
	x, y       float64
	weight     float64
	r, g, b    float64 // exact 16-bit sRGB [0, 65535]
	c0, c1, c2 float64 // interpolation color space channels
	ks         [gradPigmentBands]float64
	a          float64
}

type preparedGradient struct {
	kind        string
	colorSpace  string
	alongStroke bool
	sx, sy      float64
	dx, dy      float64
	invLen2     float64
	invRadius   float64
	angleRad    float64
	stops       []preparedGradientStop
	points      []preparedMeshPoint
}

func prepareGradient(g *Gradient, scale int) (*preparedGradient, error) {
	if g == nil {
		return nil, nil
	}
	if err := g.Validate(); err != nil {
		return nil, err
	}
	sc := float64(max(1, scale))
	space := g.ColorSpace
	if space == "" {
		space = GradientSpaceSRGB
	}
	pg := &preparedGradient{
		kind:        g.Kind,
		colorSpace:  space,
		alongStroke: g.AlongStroke,
		sx:          g.Start[0] * sc,
		sy:          g.Start[1] * sc,
	}
	switch g.Kind {
	case GradientLinear:
		pg.dx = (g.End[0] - g.Start[0]) * sc
		pg.dy = (g.End[1] - g.Start[1]) * sc
		len2 := pg.dx*pg.dx + pg.dy*pg.dy
		if len2 > 1e-12 {
			pg.invLen2 = 1.0 / len2
		}
	case GradientRadial:
		r := g.Radius * sc
		if r > 1e-12 {
			pg.invRadius = 1.0 / r
		}
	case GradientConic:
		pg.angleRad = g.Angle * math.Pi / 180.0
	case GradientMesh:
		pg.points = make([]preparedMeshPoint, len(g.Points))
		for i, pt := range g.Points {
			rgb, err := parseColor(pt.Color)
			if err != nil {
				return nil, err
			}
			r, gr, b := float64(uint16(rgb>>16)*257), float64(uint16(rgb>>8&255)*257), float64(uint16(rgb&255)*257)
			c0, c1, c2 := gradEncodeColor(space, r, gr, b)
			var ks [gradPigmentBands]float64
			if space == GradientSpacePigment {
				ks = gradEncodePigmentKS(r, gr, b)
			}
			pg.points[i] = preparedMeshPoint{
				x:      pt.X * sc,
				y:      pt.Y * sc,
				weight: pt.weight(),
				r:      r,
				g:      gr,
				b:      b,
				c0:     c0,
				c1:     c1,
				c2:     c2,
				ks:     ks,
				a:      float64(pt.opacity()),
			}
		}
		return pg, nil
	}
	pg.stops = make([]preparedGradientStop, len(g.Stops))
	for i, s := range g.Stops {
		rgb, err := parseColor(s.Color)
		if err != nil {
			return nil, err
		}
		r, gr, b := float64(uint16(rgb>>16)*257), float64(uint16(rgb>>8&255)*257), float64(uint16(rgb&255)*257)
		c0, c1, c2 := gradEncodeColor(space, r, gr, b)
		var ks [gradPigmentBands]float64
		if space == GradientSpacePigment {
			ks = gradEncodePigmentKS(r, gr, b)
		}
		pg.stops[i] = preparedGradientStop{
			offset: s.Offset,
			r:      r,
			g:      gr,
			b:      b,
			c0:     c0,
			c1:     c1,
			c2:     c2,
			ks:     ks,
			a:      float64(s.opacity()),
		}
	}
	return pg, nil
}

// sampleAt evaluates straight 16-bit RGBA at raster pixel (x, y) using pixel center (x+0.5, y+0.5).
func (pg *preparedGradient) sampleAt(x, y int) (r, g, b, a uint16) {
	return pg.sample(float64(x)+0.5, float64(y)+0.5)
}

// sample evaluates straight 16-bit RGBA at scaled coordinate (px, py).
func (pg *preparedGradient) sample(px, py float64) (r, g, b, a uint16) {
	if pg.kind == GradientMesh {
		if pg.colorSpace == GradientSpacePigment {
			var sumW, sumA float64
			var sumKS [gradPigmentBands]float64
			for _, pt := range pg.points {
				dx := px - pt.x
				dy := py - pt.y
				d2 := dx*dx + dy*dy
				if d2 <= 1e-9 {
					return uint16(pt.r), uint16(pt.g), uint16(pt.b), uint16(pt.a)
				}
				w := pt.weight / d2
				sumW += w
				for k := range gradPigmentBands {
					sumKS[k] += w * pt.ks[k]
				}
				sumA += w * pt.a
			}
			invW := 1.0 / sumW
			for k := range gradPigmentBands {
				sumKS[k] *= invW
			}
			r, g, b = gradDecodePigmentKS(sumKS)
			return r, g, b, clampU16Float(sumA * invW)
		}
		var sumW, sumC0, sumC1, sumC2, sumA float64
		for _, pt := range pg.points {
			dx := px - pt.x
			dy := py - pt.y
			d2 := dx*dx + dy*dy
			if d2 <= 1e-9 {
				return uint16(pt.r), uint16(pt.g), uint16(pt.b), uint16(pt.a)
			}
			w := pt.weight / d2
			sumW += w
			sumC0 += w * pt.c0
			sumC1 += w * pt.c1
			sumC2 += w * pt.c2
			sumA += w * pt.a
		}
		invW := 1.0 / sumW
		r, g, b = gradDecodeColor(pg.colorSpace, sumC0*invW, sumC1*invW, sumC2*invW)
		return r, g, b, clampU16Float(sumA * invW)
	}

	var t float64
	switch pg.kind {
	case GradientLinear:
		if pg.invLen2 > 0 {
			t = ((px-pg.sx)*pg.dx + (py-pg.sy)*pg.dy) * pg.invLen2
		}
	case GradientRadial:
		if pg.invRadius > 0 {
			t = math.Hypot(px-pg.sx, py-pg.sy) * pg.invRadius
		}
	case GradientConic:
		ang := math.Atan2(py-pg.sy, px-pg.sx) - pg.angleRad
		ang = math.Mod(ang, 2*math.Pi)
		if ang < 0 {
			ang += 2 * math.Pi
		}
		t = ang / (2 * math.Pi)
	}
	return pg.sampleAtT(t)
}

// sampleAtT evaluates straight 16-bit RGBA directly at normalized parameter t in [0, 1],
// used for AlongStroke pressure-stroke coloring and stop-based gradient evaluation.
func (pg *preparedGradient) sampleAtT(t float64) (r, g, b, a uint16) {
	if pg == nil || len(pg.stops) == 0 {
		return 0, 0, 0, 0
	}
	if t <= pg.stops[0].offset {
		s := pg.stops[0]
		return uint16(s.r), uint16(s.g), uint16(s.b), uint16(s.a)
	}
	last := pg.stops[len(pg.stops)-1]
	if t >= last.offset {
		return uint16(last.r), uint16(last.g), uint16(last.b), uint16(last.a)
	}
	// Linear scan (max 32 stops, cache-friendly and fast).
	for i := 1; i < len(pg.stops); i++ {
		hi := pg.stops[i]
		if t <= hi.offset {
			lo := pg.stops[i-1]
			span := hi.offset - lo.offset
			if span <= 1e-12 {
				return uint16(hi.r), uint16(hi.g), uint16(hi.b), uint16(hi.a)
			}
			f := (t - lo.offset) / span
			a = clampU16Float(lo.a + f*(hi.a-lo.a))
			if pg.colorSpace == GradientSpaceSRGB {
				r = clampU16Float(lo.r + f*(hi.r-lo.r))
				g = clampU16Float(lo.g + f*(hi.g-lo.g))
				b = clampU16Float(lo.b + f*(hi.b-lo.b))
				return r, g, b, a
			}
			if pg.colorSpace == GradientSpacePigment {
				var ks [gradPigmentBands]float64
				for k := range gradPigmentBands {
					ks[k] = lo.ks[k] + f*(hi.ks[k]-lo.ks[k])
				}
				r, g, b = gradDecodePigmentKS(ks)
				return r, g, b, a
			}
			c0 := lo.c0 + f*(hi.c0-lo.c0)
			c1 := lo.c1 + f*(hi.c1-lo.c1)
			c2 := lo.c2 + f*(hi.c2-lo.c2)
			r, g, b = gradDecodeColor(pg.colorSpace, c0, c1, c2)
			return r, g, b, a
		}
	}
	return uint16(last.r), uint16(last.g), uint16(last.b), uint16(last.a)
}

func gradEncodeColor(space string, r16, g16, b16 float64) (float64, float64, float64) {
	switch space {
	case GradientSpaceLinear:
		return gradSRGBToLinear(r16 / 65535.0), gradSRGBToLinear(g16 / 65535.0), gradSRGBToLinear(b16 / 65535.0)
	case GradientSpaceOKLab:
		lr := gradSRGBToLinear(r16 / 65535.0)
		lg := gradSRGBToLinear(g16 / 65535.0)
		lb := gradSRGBToLinear(b16 / 65535.0)
		return gradLinearToOKLab(lr, lg, lb)
	default:
		return r16, g16, b16
	}
}

func gradDecodeColor(space string, c0, c1, c2 float64) (uint16, uint16, uint16) {
	switch space {
	case GradientSpaceLinear:
		return clampU16Float(gradLinearToSRGB(c0) * 65535.0),
			clampU16Float(gradLinearToSRGB(c1) * 65535.0),
			clampU16Float(gradLinearToSRGB(c2) * 65535.0)
	case GradientSpaceOKLab:
		lr, lg, lb := gradOKLabToLinear(c0, c1, c2)
		return clampU16Float(gradLinearToSRGB(lr) * 65535.0),
			clampU16Float(gradLinearToSRGB(lg) * 65535.0),
			clampU16Float(gradLinearToSRGB(lb) * 65535.0)
	default:
		return clampU16Float(c0), clampU16Float(c1), clampU16Float(c2)
	}
}

func gradSRGBToLinear(c float64) float64 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 1
	}
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func gradLinearToSRGB(c float64) float64 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 1
	}
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1.0/2.4) - 0.055
}

func gradLinearToOKLab(r, g, b float64) (L, A, B float64) {
	l := 0.4122214708*r + 0.5363325363*g + 0.0514459929*b
	m := 0.2119034982*r + 0.6806995451*g + 0.1073969566*b
	s := 0.0883024619*r + 0.2817188376*g + 0.6299787005*b
	l_ := math.Cbrt(l)
	m_ := math.Cbrt(m)
	s_ := math.Cbrt(s)
	L = 0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_
	A = 1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_
	B = 0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_
	return L, A, B
}

func gradOKLabToLinear(L, A, B float64) (r, g, b float64) {
	l_ := L + 0.3963377774*A + 0.2158037573*B
	m_ := L - 0.1055613458*A - 0.0638541728*B
	s_ := L - 0.0894841775*A - 1.2914855480*B
	l := l_ * l_ * l_
	m := m_ * m_ * m_
	s := s_ * s_ * s_
	r = +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	b = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	return r, g, b
}

const (
	gradPigmentBands = 7
	gradPigmentEps   = 0.015
)

// gradPigmentBasis maps linear sRGB primaries into 7 overlapping visible-spectrum
// reflectance bands (every row sums to 1 so neutral grays stay exact).
var gradPigmentBasis = [gradPigmentBands][3]float64{
	{0.18, 0.00, 0.82}, // violet (~410nm): blue + red overlap -> purple
	{0.00, 0.00, 1.00}, // blue   (~450nm): pure blue absorbed strongly by yellow
	{0.00, 0.62, 0.38}, // cyan   (~495nm): blue + yellow(green) overlap -> vivid green
	{0.05, 0.75, 0.20}, // green  (~540nm): green peak shared by yellow + blue
	{0.50, 0.50, 0.00}, // yellow (~580nm): red + yellow overlap -> rich orange
	{0.85, 0.15, 0.00}, // orange (~615nm)
	{0.94, 0.00, 0.06}, // red    (~660nm)
}

// gradPigmentRecon is the exact Moore-Penrose left inverse (B^T B)^-1 B^T so P*B == I_3.
var gradPigmentRecon [3][gradPigmentBands]float64

func init() {
	var gram [3][3]float64
	for i := range 3 {
		for j := range 3 {
			var sum float64
			for k := range gradPigmentBands {
				sum += gradPigmentBasis[k][i] * gradPigmentBasis[k][j]
			}
			gram[i][j] = sum
		}
	}
	inv := gradInvert3x3(gram)
	for i := range 3 {
		for k := range gradPigmentBands {
			gradPigmentRecon[i][k] = inv[i][0]*gradPigmentBasis[k][0] +
				inv[i][1]*gradPigmentBasis[k][1] +
				inv[i][2]*gradPigmentBasis[k][2]
		}
	}
}

func gradInvert3x3(m [3][3]float64) [3][3]float64 {
	c00 := m[1][1]*m[2][2] - m[1][2]*m[2][1]
	c01 := -(m[1][0]*m[2][2] - m[1][2]*m[2][0])
	c02 := m[1][0]*m[2][1] - m[1][1]*m[2][0]

	c10 := -(m[0][1]*m[2][2] - m[0][2]*m[2][1])
	c11 := m[0][0]*m[2][2] - m[0][2]*m[2][0]
	c12 := -(m[0][0]*m[2][1] - m[0][1]*m[2][0])

	c20 := m[0][1]*m[1][2] - m[0][2]*m[1][1]
	c21 := -(m[0][0]*m[1][2] - m[0][2]*m[1][0])
	c22 := m[0][0]*m[1][1] - m[0][1]*m[1][0]

	det := m[0][0]*c00 + m[0][1]*c01 + m[0][2]*c02
	invDet := 1.0 / det
	return [3][3]float64{
		{c00 * invDet, c10 * invDet, c20 * invDet},
		{c01 * invDet, c11 * invDet, c21 * invDet},
		{c02 * invDet, c12 * invDet, c22 * invDet},
	}
}

func gradEncodePigmentKS(r16, g16, b16 float64) [gradPigmentBands]float64 {
	lr := gradSRGBToLinear(r16 / 65535.0)
	lg := gradSRGBToLinear(g16 / 65535.0)
	lb := gradSRGBToLinear(b16 / 65535.0)
	var ks [gradPigmentBands]float64
	const span = 1.0 - gradPigmentEps
	for k := range gradPigmentBands {
		refl := gradPigmentEps + span*(gradPigmentBasis[k][0]*lr+gradPigmentBasis[k][1]*lg+gradPigmentBasis[k][2]*lb)
		if refl < gradPigmentEps {
			refl = gradPigmentEps
		} else if refl > 1.0 {
			refl = 1.0
		}
		omr := 1.0 - refl
		ks[k] = (omr * omr) / (2.0 * refl)
	}
	return ks
}

func gradDecodePigmentKS(ks [gradPigmentBands]float64) (uint16, uint16, uint16) {
	var u [gradPigmentBands]float64
	const invSpan = 1.0 / (1.0 - gradPigmentEps)
	for k := range gradPigmentBands {
		v := ks[k]
		if v < 0 {
			v = 0
		}
		refl := 1.0 + v - math.Sqrt(v*v+2.0*v)
		u[k] = (refl - gradPigmentEps) * invSpan
	}
	var lr, lg, lb float64
	for k := range gradPigmentBands {
		lr += gradPigmentRecon[0][k] * u[k]
		lg += gradPigmentRecon[1][k] * u[k]
		lb += gradPigmentRecon[2][k] * u[k]
	}
	return clampU16Float(gradLinearToSRGB(lr) * 65535.0),
		clampU16Float(gradLinearToSRGB(lg) * 65535.0),
		clampU16Float(gradLinearToSRGB(lb) * 65535.0)
}

// TransformGradient returns a deep copy of g with its anchor points, radius,
// conic start angle/sweep, and mesh control points transformed deterministically.
func TransformGradient(g *Gradient, fn func(x, y float64) (float64, float64), scaleFactor float64, rotDeg float64, flipAxis string) *Gradient {
	if g == nil {
		return nil
	}
	out := g.Clone()
	switch out.Kind {
	case GradientLinear:
		out.Start[0], out.Start[1] = fn(out.Start[0], out.Start[1])
		out.End[0], out.End[1] = fn(out.End[0], out.End[1])
	case GradientRadial:
		out.Start[0], out.Start[1] = fn(out.Start[0], out.Start[1])
		if scaleFactor > 0 && scaleFactor != 1 {
			r := out.Radius * scaleFactor
			if r < 1e-6 {
				r = 1e-6
			} else if r > PathCoordinateLimit*2 {
				r = PathCoordinateLimit * 2
			}
			out.Radius = r
		}
	case GradientConic:
		out.Start[0], out.Start[1] = fn(out.Start[0], out.Start[1])
		ang := out.Angle
		flipped := false
		switch flipAxis {
		case "horizontal", "x":
			ang = 180 - ang
			flipped = true
		case "vertical", "y":
			ang = -ang
			flipped = true
		}
		if flipped && len(out.Stops) > 0 {
			// Reflection reverses sweep direction; mirror stop offsets [0,1] -> [1,0] to match exactly.
			n := len(out.Stops)
			reversed := make([]GradientStop, n)
			for i := range n {
				s := out.Stops[n-1-i]
				s.Offset = 1.0 - s.Offset
				if s.Offset == 0 {
					s.Offset = 0
				}
				reversed[i] = s
			}
			out.Stops = reversed
		}
		if rotDeg != 0 {
			ang += rotDeg
		}
		out.Angle = gradNormalizeAngleDeg(ang)
	case GradientMesh:
		for i := range out.Points {
			out.Points[i].X, out.Points[i].Y = fn(out.Points[i].X, out.Points[i].Y)
		}
	}
	return out
}

func gradNormalizeAngleDeg(deg float64) float64 {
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

func clampU16Float(v float64) uint16 {
	if v <= 0 {
		return 0
	}
	if v >= 65535 {
		return 65535
	}
	return uint16(math.Round(v))
}

func gradientCacheKey(g *Gradient) string {
	if g == nil {
		return ""
	}
	var b []byte
	b = fmt.Appendf(b, "%s:%s:%.6g,%.6g:%.6g,%.6g:%.6g:%.6g",
		g.Kind, g.ColorSpace, g.Start[0], g.Start[1], g.End[0], g.End[1], g.Radius, g.Angle)
	if g.AlongStroke {
		b = append(b, ":along"...)
	}
	for _, s := range g.Stops {
		b = fmt.Appendf(b, "|%.6g:%s:%d", s.Offset, s.Color, s.opacity())
	}
	for _, pt := range g.Points {
		b = fmt.Appendf(b, ";%.6g,%.6g:%s:%d:%.6g", pt.X, pt.Y, pt.Color, pt.opacity(), pt.weight())
	}
	return string(b)
}

// resolvePaletteColor expands "$token" against brief.Palette into "#RRGGBB".
func resolvePaletteColor(palette map[string]string, value string) (string, error) {
	if len(value) > 0 && value[0] == '$' {
		token := value[1:]
		if token == "" {
			return "", fmt.Errorf("empty palette token %q", value)
		}
		resolved, ok := palette[token]
		if !ok {
			return "", fmt.Errorf("unknown palette token %q", value)
		}
		if _, err := parseColor(resolved); err != nil {
			return "", fmt.Errorf("palette token %q: %w", value, err)
		}
		return resolved, nil
	}
	return value, nil
}

func validatePalette(palette map[string]string) error {
	for token, hex := range palette {
		if token == "" || token[0] == '$' || token[0] == '#' || slices.Contains([]byte(token), ' ') {
			return fmt.Errorf("invalid palette token name %q", token)
		}
		if _, err := parseColor(hex); err != nil {
			return fmt.Errorf("palette %q: %w", token, err)
		}
	}
	return nil
}
