package pilot

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	minRibbonWidth        = 0.25
	maxRibbonWidth        = 256.0
	maxRibbonOutlineWidth = 64.0
)

// RibbonBrush defines a tapered closed ribbon stroke with an optional outer outline,
// or a parallel double-line stroke when DoubleLine is true.
type RibbonBrush struct {
	Path          string    `json:"path"`
	Width         float64   `json:"width_px"`
	OutlineWidth  float64   `json:"outline_width_px,omitempty"`
	OutlineColor  string    `json:"outline_color,omitempty"`
	OutlineCap    string    `json:"outline_cap,omitempty"`
	OutlineJoin   string    `json:"outline_join,omitempty"`
	TaperStart    float64   `json:"taper_start,omitempty"`
	TaperEnd      float64   `json:"taper_end,omitempty"`
	PressureWidth []float64 `json:"pressure_width,omitempty"`
	DoubleLine    bool      `json:"double_line,omitempty"`
}

// Clone returns a deep copy of RibbonBrush.
func (r *RibbonBrush) Clone() *RibbonBrush {
	if r == nil {
		return nil
	}
	cp := *r
	if r.PressureWidth != nil {
		cp.PressureWidth = slices.Clone(r.PressureWidth)
	}
	return &cp
}

// Equal reports whether two RibbonBrush values are structurally and numerically identical.
func (r *RibbonBrush) Equal(other *RibbonBrush) bool {
	if r == nil || other == nil {
		return r == other
	}
	return r.Path == other.Path &&
		r.Width == other.Width &&
		r.OutlineWidth == other.OutlineWidth &&
		r.OutlineColor == other.OutlineColor &&
		r.OutlineCap == other.OutlineCap &&
		r.OutlineJoin == other.OutlineJoin &&
		r.TaperStart == other.TaperStart &&
		r.TaperEnd == other.TaperEnd &&
		r.DoubleLine == other.DoubleLine &&
		slices.Equal(r.PressureWidth, other.PressureWidth)
}

// Validate checks path syntax, widths, outline styling, taper fractions, and pressure_width.
func (r *RibbonBrush) Validate() error {
	if r == nil {
		return nil
	}
	if r.Path == "" {
		return fmt.Errorf("ribbon brush requires a path")
	}
	if _, err := parseContours(r.Path, true); err != nil {
		return fmt.Errorf("invalid ribbon brush path: %w", err)
	}
	if math.IsNaN(r.Width) || math.IsInf(r.Width, 0) || r.Width < minRibbonWidth || r.Width > maxRibbonWidth {
		return fmt.Errorf("ribbon brush width_px must be in [%g, %g]", minRibbonWidth, maxRibbonWidth)
	}
	if math.IsNaN(r.OutlineWidth) || math.IsInf(r.OutlineWidth, 0) || r.OutlineWidth < 0 || r.OutlineWidth > maxRibbonOutlineWidth {
		return fmt.Errorf("ribbon brush outline_width_px must be in [0, %g]", maxRibbonOutlineWidth)
	}
	if r.OutlineColor != "" {
		if _, err := parseColor(r.OutlineColor); err != nil {
			return fmt.Errorf("ribbon brush outline_color: %w", err)
		}
	}
	if err := ValidateStrokeStyle(r.OutlineCap, r.OutlineJoin, nil); err != nil {
		return fmt.Errorf("ribbon brush outline style: %w", err)
	}
	if math.IsNaN(r.TaperStart) || math.IsInf(r.TaperStart, 0) || r.TaperStart < 0 || r.TaperStart > 1 {
		return fmt.Errorf("ribbon brush taper_start must be in [0, 1]")
	}
	if math.IsNaN(r.TaperEnd) || math.IsInf(r.TaperEnd, 0) || r.TaperEnd < 0 || r.TaperEnd > 1 {
		return fmt.Errorf("ribbon brush taper_end must be in [0, 1]")
	}
	if len(r.PressureWidth) != 0 {
		if len(r.PressureWidth) < 2 || len(r.PressureWidth) > 64 {
			return fmt.Errorf("ribbon brush pressure_width requires 2–64 entries")
		}
		for i, w := range r.PressureWidth {
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 || w > 2.0 {
				return fmt.Errorf("ribbon brush pressure_width[%d] must be in [0, 2]", i)
			}
		}
	}
	return nil
}

// ResolvePalette returns a cloned RibbonBrush with "$token" outline_color resolved.
func (r *RibbonBrush) ResolvePalette(palette map[string]string) (*RibbonBrush, error) {
	if r == nil {
		return nil, nil
	}
	out := r.Clone()
	if out.OutlineColor != "" {
		resolved, err := resolvePaletteColor(palette, out.OutlineColor)
		if err != nil {
			return nil, fmt.Errorf("ribbon brush outline_color: %w", err)
		}
		out.OutlineColor = resolved
	}
	return out, nil
}

// Transform returns a deep copy of r with its path and widths transformed deterministically.
func (r *RibbonBrush) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64) (*RibbonBrush, error) {
	if r == nil {
		return nil, nil
	}
	out := r.Clone()
	if r.Path != "" && fn != nil {
		transformed, err := mapPathPoints(r.Path, "transformed", func(p PathPoint) (float64, float64) {
			return fn(float64(p.X), float64(p.Y))
		})
		if err != nil {
			return nil, err
		}
		out.Path = transformed
	}
	if scaleFactor > 0 && scaleFactor != 1 {
		out.Width = dryClampFloat(out.Width*scaleFactor, minRibbonWidth, maxRibbonWidth)
		if out.OutlineWidth > 0 {
			out.OutlineWidth = dryClampFloat(out.OutlineWidth*scaleFactor, 0.25, maxRibbonOutlineWidth)
		}
	}
	return out, nil
}

func (r *RibbonBrush) halfWidthAt(t float64) float64 {
	t = clamp01(t)
	mult := 1.0
	if n := len(r.PressureWidth); n >= 2 {
		pos := t * float64(n-1)
		idx := int(math.Floor(pos))
		if idx >= n-1 {
			mult = r.PressureWidth[n-1]
		} else {
			frac := pos - float64(idx)
			mult = r.PressureWidth[idx] + frac*(r.PressureWidth[idx+1]-r.PressureWidth[idx])
		}
	}
	taper := 1.0
	if r.TaperStart > 0 && t < r.TaperStart {
		taper = min(taper, t/r.TaperStart)
	}
	if r.TaperEnd > 0 && t > 1.0-r.TaperEnd {
		taper = min(taper, (1.0-t)/r.TaperEnd)
	}
	return max(0.0, 0.5*r.Width*mult*taper)
}

// flattenSubpathsFloat adaptively flattens open and closed subpaths from SVG path data.
type flatSubpath struct {
	pts    []vec2
	closed bool
}

func flattenPathSubpathsFloat(pathData string, tol float64) ([]flatSubpath, error) {
	segments, err := parseContours(pathData, true)
	if err != nil {
		return nil, err
	}
	var result []flatSubpath
	var cur []vec2
	var start, pen [2]float64

	push := func(p [2]float64) {
		v := vec2{p[0], p[1]}
		if len(cur) > 0 && distVec2(cur[len(cur)-1], v) <= 1e-6 {
			return
		}
		cur = append(cur, v)
	}

	flush := func(closed bool) {
		if closed && len(cur) > 1 && distVec2(cur[len(cur)-1], cur[0]) <= 1e-6 {
			cur = cur[:len(cur)-1]
		}
		if len(cur) >= 2 {
			result = append(result, flatSubpath{pts: cur, closed: closed})
		}
		cur = nil
	}

	for _, seg := range segments {
		switch seg.kind {
		case "M":
			if len(cur) > 0 {
				flush(false)
			}
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			cur = []vec2{{p[0], p[1]}}
			start, pen = p, p
		case "L":
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			push(p)
			pen = p
		case "Q":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			pts := adaptiveFlattenQuad(nil, pen, p1, p2, tol, 0)
			for _, pt := range pts {
				push(pt)
			}
			pen = p2
		case "C":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			p3 := [2]float64{float64(seg.points[2].x), float64(seg.points[2].y)}
			pts := adaptiveFlattenCube(nil, pen, p1, p2, p3, tol, 0)
			for _, pt := range pts {
				push(pt)
			}
			pen = p3
		case "Z":
			flush(true)
			pen = start
		}
	}
	if len(cur) > 0 {
		flush(false)
	}
	return result, nil
}

// subdividePolylineMaxStep splits long straight segments so variable taper/pressure profiles
// remain smooth even on sparse polylines like "M 10 50 L 200 50".
func subdividePolylineMaxStep(pts []vec2, closed bool, maxStep float64) []vec2 {
	if len(pts) < 2 || maxStep <= 1e-6 {
		return pts
	}
	out := make([]vec2, 0, len(pts)*2)
	edgeCount := len(pts) - 1
	if closed {
		edgeCount = len(pts)
	}
	out = append(out, pts[0])
	for i := range edgeCount {
		a := pts[i]
		b := pts[(i+1)%len(pts)]
		d := distVec2(a, b)
		if d <= 1e-7 {
			continue
		}
		steps := max(1, int(math.Ceil(d/maxStep)))
		if steps > 128 {
			steps = 128
		}
		for s := 1; s <= steps; s++ {
			if closed && i == edgeCount-1 && s == steps {
				break
			}
			f := float64(s) / float64(steps)
			out = append(out, vec2{a.x + f*(b.x-a.x), a.y + f*(b.y-a.y)})
		}
	}
	return out
}

func formatOpenPolyline(out *strings.Builder, pts []vec2) error {
	if len(pts) < 2 {
		return nil
	}
	for i, p := range pts {
		if !validPathPoint(p.x, p.y) {
			return fmt.Errorf("ribbon brush coordinates exceed ±%d px", PathCoordinateLimit)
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
	return nil
}

func formatClosedPolyline(out *strings.Builder, pts []vec2) error {
	if len(pts) < 3 {
		return nil
	}
	for i, p := range pts {
		if !validPathPoint(p.x, p.y) {
			return fmt.Errorf("ribbon brush coordinates exceed ±%d px", PathCoordinateLimit)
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

// CompilePaths generates clean tapered closed ribbon fill path + outer outline path.
// When DoubleLine is true, fillPath is empty and outlinePath contains the two tapered
// parallel edge strokes (open polylines for open centerlines, concentric loops for closed ones).
func (r *RibbonBrush) CompilePaths() (fillPath, outlinePath string, err error) {
	if r == nil {
		return "", "", fmt.Errorf("ribbon brush is nil")
	}
	if err := r.Validate(); err != nil {
		return "", "", err
	}

	subpaths, err := flattenPathSubpathsFloat(r.Path, 0.2)
	if err != nil {
		return "", "", err
	}
	if len(subpaths) == 0 {
		return "", "", fmt.Errorf("ribbon brush path has no usable subpaths")
	}

	var fillBuilder strings.Builder
	var outlineBuilder strings.Builder

	hasVariableWidth := r.TaperStart > 0 || r.TaperEnd > 0 || len(r.PressureWidth) >= 2
	capStyle := r.OutlineCap
	if capStyle == "" {
		capStyle = StrokeCapRound
	}

	for _, sp := range subpaths {
		pts := sp.pts
		if len(pts) < 2 || (sp.closed && len(pts) < 3) {
			continue
		}

		// Compute total length to choose subdivision granularity for variable width.
		var totalLen float64
		edgeCount := len(pts) - 1
		if sp.closed {
			edgeCount = len(pts)
		}
		for i := range edgeCount {
			totalLen += distVec2(pts[i], pts[(i+1)%len(pts)])
		}
		if totalLen <= 1e-6 {
			continue
		}
		if hasVariableWidth {
			maxStep := max(1.5, totalLen/64.0)
			pts = subdividePolylineMaxStep(pts, sp.closed, maxStep)
		}

		n := len(pts)
		cum := make([]float64, n)
		for i := 1; i < n; i++ {
			cum[i] = cum[i-1] + distVec2(pts[i-1], pts[i])
		}
		if sp.closed {
			totalLen = cum[n-1] + distVec2(pts[n-1], pts[0])
		} else {
			totalLen = cum[n-1]
		}
		if totalLen <= 1e-6 {
			continue
		}

		left := make([]vec2, n)
		right := make([]vec2, n)
		halfW := make([]float64, n)

		for i := range n {
			t := cum[i] / totalLen
			hw := r.halfWidthAt(t)
			halfW[i] = hw

			var dPrev, dNext vec2
			var hasPrev, hasNext bool
			if i > 0 {
				dPrev = unitDirVec2(pts[i-1], pts[i])
				hasPrev = true
			} else if sp.closed {
				dPrev = unitDirVec2(pts[n-1], pts[0])
				hasPrev = true
			}
			if i < n-1 {
				dNext = unitDirVec2(pts[i], pts[i+1])
				hasNext = true
			} else if sp.closed {
				dNext = unitDirVec2(pts[n-1], pts[0])
				hasNext = true
			}

			var offVec vec2
			switch {
			case hasPrev && hasNext:
				nPrev := vec2{dPrev.y, -dPrev.x}
				nNext := vec2{dNext.y, -dNext.x}
				bis := nPrev.add(nNext)
				bl := math.Hypot(bis.x, bis.y)
				if bl <= 1e-6 {
					offVec = nNext
				} else {
					bUnit := bis.mul(1.0 / bl)
					denom := dotVec2(bUnit, nPrev)
					scale := 1.0
					if denom > 0.35 {
						scale = min(2.5, 1.0/denom)
					} else {
						scale = 2.5
					}
					offVec = bUnit.mul(scale)
				}
			case hasNext:
				offVec = vec2{dNext.y, -dNext.x}
			case hasPrev:
				offVec = vec2{dPrev.y, -dPrev.x}
			}

			left[i] = pts[i].add(offVec.mul(hw))
			right[i] = pts[i].sub(offVec.mul(hw))
		}

		if sp.closed {
			// Ensure outer loop has positive area (CW in Y-down) and inner loop has negative area.
			outerLoop := left
			innerLoop := right
			if math.Abs(vec2SignedArea(innerLoop)) > math.Abs(vec2SignedArea(outerLoop)) {
				outerLoop, innerLoop = innerLoop, outerLoop
			}
			if vec2SignedArea(outerLoop) < 0 {
				slices.Reverse(outerLoop)
			}
			if vec2SignedArea(innerLoop) > 0 {
				slices.Reverse(innerLoop)
			}
			if r.DoubleLine {
				if err := formatClosedPolyline(&outlineBuilder, outerLoop); err != nil {
					return "", "", err
				}
				if err := formatClosedPolyline(&outlineBuilder, innerLoop); err != nil {
					return "", "", err
				}
			} else {
				if err := formatClosedPolyline(&fillBuilder, outerLoop); err != nil {
					return "", "", err
				}
				if err := formatClosedPolyline(&fillBuilder, innerLoop); err != nil {
					return "", "", err
				}
				if err := formatClosedPolyline(&outlineBuilder, outerLoop); err != nil {
					return "", "", err
				}
				if err := formatClosedPolyline(&outlineBuilder, innerLoop); err != nil {
					return "", "", err
				}
			}
			continue
		}

		// Open subpath.
		if r.DoubleLine {
			if err := formatOpenPolyline(&outlineBuilder, left); err != nil {
				return "", "", err
			}
			if err := formatOpenPolyline(&outlineBuilder, right); err != nil {
				return "", "", err
			}
			continue
		}

		// Build closed tapered ribbon contour: left forward -> end cap -> right backward -> start cap.
		var ring []vec2
		pushRing := func(v vec2) {
			if len(ring) == 0 || distVec2(ring[len(ring)-1], v) > 1e-5 {
				ring = append(ring, v)
			}
		}

		firstDir := unitDirVec2(pts[0], pts[1])
		lastDir := unitDirVec2(pts[n-2], pts[n-1])

		if capStyle == StrokeCapSquare && halfW[0] > 1e-4 {
			pushRing(left[0].sub(firstDir.mul(halfW[0])))
		}
		for _, v := range left {
			pushRing(v)
		}
		if halfW[n-1] > 1e-4 {
			switch capStyle {
			case StrokeCapSquare:
				pushRing(left[n-1].add(lastDir.mul(halfW[n-1])))
				pushRing(right[n-1].add(lastDir.mul(halfW[n-1])))
			case StrokeCapRound:
				appendCapArc(&ring, pts[n-1], left[n-1], right[n-1], halfW[n-1])
			}
		}
		for i := n - 1; i >= 0; i-- {
			pushRing(right[i])
		}
		if halfW[0] > 1e-4 {
			switch capStyle {
			case StrokeCapSquare:
				pushRing(right[0].sub(firstDir.mul(halfW[0])))
			case StrokeCapRound:
				appendCapArc(&ring, pts[0], right[0], left[0], halfW[0])
			}
		}
		if len(ring) > 1 && distVec2(ring[len(ring)-1], ring[0]) <= 1e-5 {
			ring = ring[:len(ring)-1]
		}
		if len(ring) < 3 {
			continue
		}
		if vec2SignedArea(ring) < 0 {
			slices.Reverse(ring)
		}
		if err := formatClosedPolyline(&fillBuilder, ring); err != nil {
			return "", "", err
		}
		if err := formatClosedPolyline(&outlineBuilder, ring); err != nil {
			return "", "", err
		}
	}

	if r.DoubleLine {
		if outlineBuilder.Len() == 0 {
			return "", "", fmt.Errorf("ribbon brush produced no double-line strokes")
		}
		return "", outlineBuilder.String(), nil
	}
	if fillBuilder.Len() == 0 {
		return "", "", fmt.Errorf("ribbon brush produced no closed ribbon contours")
	}
	return fillBuilder.String(), outlineBuilder.String(), nil
}
