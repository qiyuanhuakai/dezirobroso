package pilot

import (
	"fmt"
	"math"
	"slices"
)

const (
	GradientLinear   = "linear"
	GradientRadial   = "radial"
	MinGradientStops = 2
	MaxGradientStops = 32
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

// Gradient defines a deterministic linear or radial fill/stroke gradient in document coordinates.
type Gradient struct {
	Kind   string         `json:"kind"`
	Start  [2]float64     `json:"start"`
	End    [2]float64     `json:"end"`
	Radius float64        `json:"radius,omitempty"`
	Stops  []GradientStop `json:"stops"`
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
	return &cp
}

// Equal reports whether two gradients are structurally and numerically identical.
func (g *Gradient) Equal(other *Gradient) bool {
	if g == nil || other == nil {
		return g == other
	}
	if g.Kind != other.Kind || g.Start != other.Start || g.End != other.End || g.Radius != other.Radius || len(g.Stops) != len(other.Stops) {
		return false
	}
	for i := range g.Stops {
		a, b := g.Stops[i], other.Stops[i]
		if a.Offset != b.Offset || a.Color != b.Color || a.opacity() != b.opacity() {
			return false
		}
	}
	return true
}

// ResolvePalette returns a cloned gradient with all "$token" stop colors resolved.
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
	return out, nil
}

// Validate checks gradient kind, coordinates, radius, and 2..32 monotonic stops.
func (g *Gradient) Validate() error {
	if g == nil {
		return nil
	}
	if g.Kind != GradientLinear && g.Kind != GradientRadial {
		return fmt.Errorf("unsupported gradient kind %q", g.Kind)
	}
	if !finiteCoord(g.Start[0]) || !finiteCoord(g.Start[1]) {
		return fmt.Errorf("gradient start coordinates out of range")
	}
	if g.Kind == GradientLinear {
		if !finiteCoord(g.End[0]) || !finiteCoord(g.End[1]) {
			return fmt.Errorf("gradient end coordinates out of range")
		}
	} else {
		if math.IsNaN(g.Radius) || math.IsInf(g.Radius, 0) || g.Radius <= 0 || g.Radius > PathCoordinateLimit*2 {
			return fmt.Errorf("radial gradient requires finite radius in (0, %d]", PathCoordinateLimit*2)
		}
		if math.IsNaN(g.End[0]) || math.IsInf(g.End[0], 0) || math.IsNaN(g.End[1]) || math.IsInf(g.End[1], 0) {
			return fmt.Errorf("gradient end coordinates must be finite")
		}
	}
	if len(g.Stops) < MinGradientStops || len(g.Stops) > MaxGradientStops {
		return fmt.Errorf("gradient requires %d to %d stops, got %d", MinGradientStops, MaxGradientStops, len(g.Stops))
	}
	prev := -1.0
	for i, stop := range g.Stops {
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
	offset  float64
	r, g, b float64
	a       float64
}

type preparedGradient struct {
	kind       string
	sx, sy     float64
	dx, dy     float64
	invLen2    float64
	invRadius  float64
	stops      []preparedGradientStop
}

func prepareGradient(g *Gradient, scale int) (*preparedGradient, error) {
	if g == nil {
		return nil, nil
	}
	if err := g.Validate(); err != nil {
		return nil, err
	}
	sc := float64(max(1, scale))
	pg := &preparedGradient{
		kind:  g.Kind,
		sx:    g.Start[0] * sc,
		sy:    g.Start[1] * sc,
		stops: make([]preparedGradientStop, len(g.Stops)),
	}
	if g.Kind == GradientLinear {
		pg.dx = (g.End[0] - g.Start[0]) * sc
		pg.dy = (g.End[1] - g.Start[1]) * sc
		len2 := pg.dx*pg.dx + pg.dy*pg.dy
		if len2 > 1e-12 {
			pg.invLen2 = 1.0 / len2
		}
	} else {
		r := g.Radius * sc
		if r > 1e-12 {
			pg.invRadius = 1.0 / r
		}
	}
	for i, s := range g.Stops {
		rgb, err := parseColor(s.Color)
		if err != nil {
			return nil, err
		}
		r, gr, b := uint16(rgb>>16)*257, uint16(rgb>>8&255)*257, uint16(rgb&255)*257
		pg.stops[i] = preparedGradientStop{
			offset: s.Offset,
			r:      float64(r),
			g:      float64(gr),
			b:      float64(b),
			a:      float64(s.opacity()),
		}
	}
	return pg, nil
}

// sampleAt evaluates straight 16-bit RGBA at raster pixel (x, y) using pixel center (x+0.5, y+0.5).
func (pg *preparedGradient) sampleAt(x, y int) (r, g, b, a uint16) {
	px, py := float64(x)+0.5, float64(y)+0.5
	var t float64
	if pg.kind == GradientLinear {
		if pg.invLen2 > 0 {
			t = ((px-pg.sx)*pg.dx + (py-pg.sy)*pg.dy) * pg.invLen2
		}
	} else {
		if pg.invRadius > 0 {
			t = math.Hypot(px-pg.sx, py-pg.sy) * pg.invRadius
		}
	}
	if t <= pg.stops[0].offset {
		s := pg.stops[0]
		return uint16(s.r), uint16(s.g), uint16(s.b), uint16(s.a)
	}
	last := pg.stops[len(pg.stops)-1]
	if t >= last.offset {
		return uint16(last.r), uint16(last.g), uint16(last.b), uint16(last.a)
	}
	// Binary search or linear scan (max 32 stops, linear scan is cache-friendly and fast).
	for i := 1; i < len(pg.stops); i++ {
		hi := pg.stops[i]
		if t <= hi.offset {
			lo := pg.stops[i-1]
			span := hi.offset - lo.offset
			if span <= 1e-12 {
				return uint16(hi.r), uint16(hi.g), uint16(hi.b), uint16(hi.a)
			}
			f := (t - lo.offset) / span
			r = clampU16Float(lo.r + f*(hi.r-lo.r))
			g = clampU16Float(lo.g + f*(hi.g-lo.g))
			b = clampU16Float(lo.b + f*(hi.b-lo.b))
			a = clampU16Float(lo.a + f*(hi.a-lo.a))
			return r, g, b, a
		}
	}
	return uint16(last.r), uint16(last.g), uint16(last.b), uint16(last.a)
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
	b = fmt.Appendf(b, "%s:%.6g,%.6g:%.6g,%.6g:%.6g", g.Kind, g.Start[0], g.Start[1], g.End[0], g.End[1], g.Radius)
	for _, s := range g.Stops {
		b = fmt.Appendf(b, "|%.6g:%s:%d", s.Offset, s.Color, s.opacity())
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
