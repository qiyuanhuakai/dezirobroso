package pilot

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	MinBlendSteps = 1
	MaxBlendSteps = 64

	blendResampleCount = 64
)

// PathBlendSpec defines a multi-step vector morph blend between two paths/shapes
// with optional color-space and stroke-width interpolation.
type PathBlendSpec struct {
	PathA       string  `json:"path_a,omitempty"`
	ShapeA      string  `json:"shape_a,omitempty"`
	PathB       string  `json:"path_b,omitempty"`
	ShapeB      string  `json:"shape_b,omitempty"`
	Steps       int     `json:"steps"`
	ColorStart  string  `json:"color_start,omitempty"`
	ColorEnd    string  `json:"color_end,omitempty"`
	ColorSpace  string  `json:"color_space,omitempty"`
	StrokeStart float32 `json:"stroke_start,omitempty"`
	StrokeEnd   float32 `json:"stroke_end,omitempty"`
}

// PathBlendStep represents one compiled frame in a PathBlendSpec sequence.
type PathBlendStep struct {
	Path   string
	T      float64
	Color  string
	Stroke float32
}

// Clone returns a deep copy of PathBlendSpec.
func (b *PathBlendSpec) Clone() *PathBlendSpec {
	if b == nil {
		return nil
	}
	cp := *b
	return &cp
}

// Equal reports whether two PathBlendSpec values are structurally and numerically identical.
func (b *PathBlendSpec) Equal(other *PathBlendSpec) bool {
	if b == nil || other == nil {
		return b == other
	}
	return *b == *other
}

// Validate checks path/shape sources, step count, colors, color space, and stroke widths.
func (b *PathBlendSpec) Validate() error {
	if b == nil {
		return nil
	}
	if b.PathA == "" && b.ShapeA == "" {
		return fmt.Errorf("path blend requires path_a or shape_a")
	}
	if b.PathB == "" && b.ShapeB == "" {
		return fmt.Errorf("path blend requires path_b or shape_b")
	}
	if len(b.ShapeA) > 128 {
		return fmt.Errorf("path blend shape_a exceeds 128 characters")
	}
	if len(b.ShapeB) > 128 {
		return fmt.Errorf("path blend shape_b exceeds 128 characters")
	}
	if b.PathA != "" {
		if _, err := parseContours(b.PathA, true); err != nil {
			return fmt.Errorf("invalid path blend path_a: %w", err)
		}
	}
	if b.PathB != "" {
		if _, err := parseContours(b.PathB, true); err != nil {
			return fmt.Errorf("invalid path blend path_b: %w", err)
		}
	}
	if b.Steps < MinBlendSteps || b.Steps > MaxBlendSteps {
		return fmt.Errorf("path blend steps must be in [%d, %d], got %d", MinBlendSteps, MaxBlendSteps, b.Steps)
	}
	if b.ColorStart != "" {
		if _, err := parseColor(b.ColorStart); err != nil {
			return fmt.Errorf("path blend color_start: %w", err)
		}
	}
	if b.ColorEnd != "" {
		if _, err := parseColor(b.ColorEnd); err != nil {
			return fmt.Errorf("path blend color_end: %w", err)
		}
	}
	switch b.ColorSpace {
	case "", GradientSpaceSRGB, GradientSpaceLinear, GradientSpaceOKLab, GradientSpacePigment:
	default:
		return fmt.Errorf("unsupported path blend color_space %q", b.ColorSpace)
	}
	if math.IsNaN(float64(b.StrokeStart)) || math.IsInf(float64(b.StrokeStart), 0) || b.StrokeStart < 0 || b.StrokeStart > MaxStrokeWidth {
		return fmt.Errorf("path blend stroke_start must be in [0, %d]", MaxStrokeWidth)
	}
	if math.IsNaN(float64(b.StrokeEnd)) || math.IsInf(float64(b.StrokeEnd), 0) || b.StrokeEnd < 0 || b.StrokeEnd > MaxStrokeWidth {
		return fmt.Errorf("path blend stroke_end must be in [0, %d]", MaxStrokeWidth)
	}
	return nil
}

// ResolvePalette returns a cloned PathBlendSpec with "$token" start/end colors resolved.
func (b *PathBlendSpec) ResolvePalette(palette map[string]string) (*PathBlendSpec, error) {
	if b == nil {
		return nil, nil
	}
	out := b.Clone()
	if out.ColorStart != "" {
		resolved, err := resolvePaletteColor(palette, out.ColorStart)
		if err != nil {
			return nil, fmt.Errorf("path blend color_start: %w", err)
		}
		out.ColorStart = resolved
	}
	if out.ColorEnd != "" {
		resolved, err := resolvePaletteColor(palette, out.ColorEnd)
		if err != nil {
			return nil, fmt.Errorf("path blend color_end: %w", err)
		}
		out.ColorEnd = resolved
	}
	return out, nil
}

// Transform returns a deep copy of b with its inline paths and stroke widths transformed deterministically.
func (b *PathBlendSpec) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64) (*PathBlendSpec, error) {
	if b == nil {
		return nil, nil
	}
	out := b.Clone()
	if fn != nil {
		if b.PathA != "" {
			tr, err := mapPathPoints(b.PathA, "transformed", func(p PathPoint) (float64, float64) {
				return fn(float64(p.X), float64(p.Y))
			})
			if err != nil {
				return nil, err
			}
			out.PathA = tr
		}
		if b.PathB != "" {
			tr, err := mapPathPoints(b.PathB, "transformed", func(p PathPoint) (float64, float64) {
				return fn(float64(p.X), float64(p.Y))
			})
			if err != nil {
				return nil, err
			}
			out.PathB = tr
		}
	}
	if scaleFactor > 0 && scaleFactor != 1 {
		if out.StrokeStart > 0 {
			out.StrokeStart = float32(dryClampFloat(float64(out.StrokeStart)*scaleFactor, 0.25, float64(MaxStrokeWidth)))
		}
		if out.StrokeEnd > 0 {
			out.StrokeEnd = float32(dryClampFloat(float64(out.StrokeEnd)*scaleFactor, 0.25, float64(MaxStrokeWidth)))
		}
	}
	return out, nil
}

// CompileSteps builds the full blend sequence from t=0 (PathA) through b.Steps
// intermediate morphed steps to t=1 (PathB), interpolating color and stroke width.
func (b *PathBlendSpec) CompileSteps() ([]PathBlendStep, error) {
	if b == nil {
		return nil, fmt.Errorf("path blend spec is nil")
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	if b.PathA == "" || b.PathB == "" {
		return nil, fmt.Errorf("path blend shape_a/shape_b must be resolved to path_a/path_b before compiling")
	}
	midPaths, err := BlendPaths(b.PathA, b.PathB, b.Steps)
	if err != nil {
		return nil, err
	}

	var pg *preparedGradient
	if b.ColorStart != "" && b.ColorEnd != "" {
		g := &Gradient{
			Kind:       GradientLinear,
			Start:      [2]float64{0, 0},
			End:        [2]float64{1, 0},
			ColorSpace: b.ColorSpace,
			Stops: []GradientStop{
				{Offset: 0, Color: b.ColorStart},
				{Offset: 1, Color: b.ColorEnd},
			},
		}
		pg, err = prepareGradient(g, 1)
		if err != nil {
			return nil, err
		}
	}

	total := b.Steps + 2
	out := make([]PathBlendStep, total)
	for i := range total {
		t := float64(i) / float64(total-1)
		var path string
		switch {
		case i == 0:
			path = b.PathA
		case i == total-1:
			path = b.PathB
		default:
			path = midPaths[i-1]
		}
		col := b.ColorStart
		if col == "" {
			col = b.ColorEnd
		}
		if pg != nil {
			r16, g16, b16, _ := pg.sampleAtT(t)
			col = fmt.Sprintf("#%02x%02x%02x", uint8((uint32(r16)+128)/257), uint8((uint32(g16)+128)/257), uint8((uint32(b16)+128)/257))
		}
		stroke := b.StrokeStart + float32(t)*(b.StrokeEnd-b.StrokeStart)
		out[i] = PathBlendStep{
			Path:   path,
			T:      t,
			Color:  col,
			Stroke: stroke,
		}
	}
	return out, nil
}

// BlendPaths arc-length resamples matched subpaths of pathA and pathB and returns
// steps smoothly interpolated SVG paths strictly between pathA and pathB at
// t = (i+1)/(steps+1) for i in 0..steps-1.
func BlendPaths(pathA, pathB string, steps int) ([]string, error) {
	if steps < MinBlendSteps || steps > MaxBlendSteps {
		return nil, fmt.Errorf("blend steps must be in [%d, %d], got %d", MinBlendSteps, MaxBlendSteps, steps)
	}
	subsA, err := flattenPathSubpathsFloat(pathA, 0.2)
	if err != nil {
		return nil, fmt.Errorf("blend pathA: %w", err)
	}
	subsB, err := flattenPathSubpathsFloat(pathB, 0.2)
	if err != nil {
		return nil, fmt.Errorf("blend pathB: %w", err)
	}
	if len(subsA) == 0 || len(subsB) == 0 {
		return nil, fmt.Errorf("blend paths must each contain at least one subpath")
	}

	pairCount := max(len(subsA), len(subsB))
	type alignedPair struct {
		ptsA   []vec2
		ptsB   []vec2
		closed bool
	}
	pairs := make([]alignedPair, 0, pairCount)
	for k := range pairCount {
		sa := subsA[min(k, len(subsA)-1)]
		sb := subsB[min(k, len(subsB)-1)]
		closed := sa.closed && sb.closed
		ra := resampleSubpathUniform(sa.pts, sa.closed, blendResampleCount)
		rb := resampleSubpathUniform(sb.pts, sb.closed, blendResampleCount)
		if closed {
			// Match winding direction so closed contours morph cleanly without twisting inside-out.
			if vec2SignedArea(ra)*vec2SignedArea(rb) < 0 {
				slices.Reverse(rb)
			}
			rb = alignClosedPhase(ra, rb)
		}
		pairs = append(pairs, alignedPair{ptsA: ra, ptsB: rb, closed: closed})
	}

	out := make([]string, steps)
	for s := range steps {
		t := float64(s+1) / float64(steps+1)
		var pb strings.Builder
		for _, pair := range pairs {
			n := len(pair.ptsA)
			interp := make([]vec2, n)
			for i := range n {
				a, b := pair.ptsA[i], pair.ptsB[i]
				interp[i] = vec2{
					x: a.x + t*(b.x-a.x),
					y: a.y + t*(b.y-a.y),
				}
			}
			if pair.closed {
				if err := formatBlendContour(&pb, interp, true); err != nil {
					return nil, err
				}
			} else {
				if err := formatBlendContour(&pb, interp, false); err != nil {
					return nil, err
				}
			}
		}
		out[s] = pb.String()
	}
	return out, nil
}

func resampleSubpathUniform(pts []vec2, closed bool, count int) []vec2 {
	if len(pts) == 0 {
		return nil
	}
	if len(pts) == 1 || count <= 1 {
		out := make([]vec2, max(1, count))
		for i := range out {
			out[i] = pts[0]
		}
		return out
	}

	poly := pts
	if closed {
		poly = make([]vec2, len(pts)+1)
		copy(poly, pts)
		poly[len(pts)] = pts[0]
	}

	cum := make([]float64, len(poly))
	for i := 1; i < len(poly); i++ {
		cum[i] = cum[i-1] + distVec2(poly[i-1], poly[i])
	}
	total := cum[len(poly)-1]
	if total <= 1e-9 {
		out := make([]vec2, count)
		for i := range out {
			out[i] = pts[0]
		}
		return out
	}

	out := make([]vec2, count)
	seg := 0
	for i := range count {
		var target float64
		if closed {
			target = total * float64(i) / float64(count)
		} else {
			target = total * float64(i) / float64(count-1)
		}
		for seg+1 < len(cum)-1 && cum[seg+1] < target {
			seg++
		}
		segLen := cum[seg+1] - cum[seg]
		frac := 0.0
		if segLen > 1e-12 {
			frac = clamp01((target - cum[seg]) / segLen)
		}
		a, b := poly[seg], poly[seg+1]
		out[i] = vec2{a.x + frac*(b.x-a.x), a.y + frac*(b.y-a.y)}
	}
	return out
}

func alignClosedPhase(a, b []vec2) []vec2 {
	n := len(a)
	if n == 0 || len(b) != n {
		return b
	}
	bestShift := 0
	bestCost := math.Inf(1)
	for shift := range n {
		var cost float64
		for i := range n {
			p := a[i]
			q := b[(i+shift)%n]
			dx, dy := p.x-q.x, p.y-q.y
			cost += dx*dx + dy*dy
		}
		if cost < bestCost {
			bestCost = cost
			bestShift = shift
		}
	}
	if bestShift == 0 {
		return b
	}
	shifted := make([]vec2, n)
	for i := range n {
		shifted[i] = b[(i+bestShift)%n]
	}
	return shifted
}

func formatBlendContour(out *strings.Builder, pts []vec2, closed bool) error {
	minPts := 2
	if closed {
		minPts = 3
	}
	if len(pts) < minPts {
		return nil
	}
	for i, p := range pts {
		if !validPathPoint(p.x, p.y) {
			return fmt.Errorf("blended path coordinates exceed ±%d px", PathCoordinateLimit)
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
	if closed {
		out.WriteString(" Z")
	}
	return nil
}
