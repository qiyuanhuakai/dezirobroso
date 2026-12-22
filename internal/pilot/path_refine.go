package pilot

import (
	"fmt"
	"math"
)

const (
	MaxSmoothIterations = 4
	filletMaxPullRatio  = 0.49
)

type refineEdge struct {
	kind string // "L", "Q", or "C"
	p0   vec2   // start anchor
	p1   vec2   // control 1 (for Q/C) or unused (for L)
	p2   vec2   // control 2 (for C) or unused
	end  vec2   // end anchor
}

func (e refineEdge) startTangent() (vec2, float64) {
	switch e.kind {
	case "Q":
		d := e.p1.sub(e.p0)
		if l := math.Hypot(d.x, d.y); l > 1e-7 {
			return d.mul(1.0 / l), e.approxLen()
		}
	case "C":
		d := e.p1.sub(e.p0)
		if l := math.Hypot(d.x, d.y); l > 1e-7 {
			return d.mul(1.0 / l), e.approxLen()
		}
		d = e.p2.sub(e.p0)
		if l := math.Hypot(d.x, d.y); l > 1e-7 {
			return d.mul(1.0 / l), e.approxLen()
		}
	}
	d := e.end.sub(e.p0)
	l := math.Hypot(d.x, d.y)
	if l <= 1e-7 {
		return vec2{}, 0
	}
	return d.mul(1.0 / l), l
}

// endTangentBack returns the unit vector pointing BACKWARD into the edge from e.end.
func (e refineEdge) endTangentBack() (vec2, float64) {
	switch e.kind {
	case "Q":
		d := e.p1.sub(e.end)
		if l := math.Hypot(d.x, d.y); l > 1e-7 {
			return d.mul(1.0 / l), e.approxLen()
		}
	case "C":
		d := e.p2.sub(e.end)
		if l := math.Hypot(d.x, d.y); l > 1e-7 {
			return d.mul(1.0 / l), e.approxLen()
		}
		d = e.p1.sub(e.end)
		if l := math.Hypot(d.x, d.y); l > 1e-7 {
			return d.mul(1.0 / l), e.approxLen()
		}
	}
	d := e.p0.sub(e.end)
	l := math.Hypot(d.x, d.y)
	if l <= 1e-7 {
		return vec2{}, 0
	}
	return d.mul(1.0 / l), l
}

func (e refineEdge) approxLen() float64 {
	switch e.kind {
	case "L":
		return math.Hypot(e.end.x-e.p0.x, e.end.y-e.p0.y)
	case "Q":
		prev := e.p0
		var sum float64
		const steps = 16
		for i := 1; i <= steps; i++ {
			cur := e.eval(float64(i) / steps)
			sum += math.Hypot(cur.x-prev.x, cur.y-prev.y)
			prev = cur
		}
		return sum
	case "C":
		prev := e.p0
		var sum float64
		const steps = 16
		for i := 1; i <= steps; i++ {
			cur := e.eval(float64(i) / steps)
			sum += math.Hypot(cur.x-prev.x, cur.y-prev.y)
			prev = cur
		}
		return sum
	}
	return 0
}

func (e refineEdge) eval(t float64) vec2 {
	s := 1.0 - t
	switch e.kind {
	case "Q":
		return vec2{
			x: s*s*e.p0.x + 2*s*t*e.p1.x + t*t*e.end.x,
			y: s*s*e.p0.y + 2*s*t*e.p1.y + t*t*e.end.y,
		}
	case "C":
		return vec2{
			x: s*s*s*e.p0.x + 3*s*s*t*e.p1.x + 3*s*t*t*e.p2.x + t*t*t*e.end.x,
			y: s*s*s*e.p0.y + 3*s*s*t*e.p1.y + 3*s*t*t*e.p2.y + t*t*t*e.end.y,
		}
	default:
		return vec2{
			x: e.p0.x + (e.end.x-e.p0.x)*t,
			y: e.p0.y + (e.end.y-e.p0.y)*t,
		}
	}
}

func (e refineEdge) split(t float64) (refineEdge, refineEdge) {
	lerp := func(a, b vec2, u float64) vec2 {
		return vec2{a.x + (b.x-a.x)*u, a.y + (b.y-a.y)*u}
	}
	switch e.kind {
	case "Q":
		m01 := lerp(e.p0, e.p1, t)
		m12 := lerp(e.p1, e.end, t)
		mid := lerp(m01, m12, t)
		return refineEdge{kind: "Q", p0: e.p0, p1: m01, end: mid},
			refineEdge{kind: "Q", p0: mid, p1: m12, end: e.end}
	case "C":
		m01 := lerp(e.p0, e.p1, t)
		m12 := lerp(e.p1, e.p2, t)
		m23 := lerp(e.p2, e.end, t)
		m012 := lerp(m01, m12, t)
		m123 := lerp(m12, m23, t)
		mid := lerp(m012, m123, t)
		return refineEdge{kind: "C", p0: e.p0, p1: m01, p2: m012, end: mid},
			refineEdge{kind: "C", p0: mid, p1: m123, p2: m23, end: e.end}
	default:
		mid := lerp(e.p0, e.end, t)
		return refineEdge{kind: "L", p0: e.p0, end: mid},
			refineEdge{kind: "L", p0: mid, end: e.end}
	}
}

// trim returns the sub-edge corresponding to parameter interval [t0, t1].
func (e refineEdge) trim(t0, t1 float64) refineEdge {
	if t0 <= 0 && t1 >= 1 {
		return e
	}
	cur := e
	if t0 > 0 {
		_, cur = cur.split(t0)
		if t1 < 1 {
			localT := (t1 - t0) / (1.0 - t0)
			cur, _ = cur.split(localT)
		}
		return cur
	}
	cur, _ = cur.split(t1)
	return cur
}

// paramForStartPull finds t in [0, 0.49] where distance from e.p0 along the edge matches pull.
func (e refineEdge) paramForStartPull(pull float64) float64 {
	if pull <= 0 {
		return 0
	}
	if e.kind == "L" {
		l := math.Hypot(e.end.x-e.p0.x, e.end.y-e.p0.y)
		if l <= 1e-9 {
			return 0
		}
		return min(filletMaxPullRatio, pull/l)
	}
	lo, hi := 0.0, filletMaxPullRatio
	for range 20 {
		mid := 0.5 * (lo + hi)
		p := e.eval(mid)
		if math.Hypot(p.x-e.p0.x, p.y-e.p0.y) < pull {
			lo = mid
		} else {
			hi = mid
		}
	}
	return 0.5 * (lo + hi)
}

// paramForEndPull finds t in [0.51, 1] where distance from e.end along the edge matches pull.
func (e refineEdge) paramForEndPull(pull float64) float64 {
	if pull <= 0 {
		return 1
	}
	if e.kind == "L" {
		l := math.Hypot(e.end.x-e.p0.x, e.end.y-e.p0.y)
		if l <= 1e-9 {
			return 1
		}
		return max(1.0-filletMaxPullRatio, 1.0-pull/l)
	}
	lo, hi := 1.0-filletMaxPullRatio, 1.0
	for range 20 {
		mid := 0.5 * (lo + hi)
		p := e.eval(mid)
		if math.Hypot(p.x-e.end.x, p.y-e.end.y) > pull {
			lo = mid
		} else {
			hi = mid
		}
	}
	return 0.5 * (lo + hi)
}

type refineSubpath struct {
	edges  []refineEdge
	start  vec2
	closed bool
}

func extractRefineSubpaths(segments []segment) []refineSubpath {
	var subpaths []refineSubpath
	var cur *refineSubpath
	var start, pen vec2

	for _, seg := range segments {
		a := vec2{float64(seg.points[0].x), float64(seg.points[0].y)}
		b := vec2{float64(seg.points[1].x), float64(seg.points[1].y)}
		c := vec2{float64(seg.points[2].x), float64(seg.points[2].y)}
		switch seg.kind {
		case "M":
			subpaths = append(subpaths, refineSubpath{start: a})
			cur = &subpaths[len(subpaths)-1]
			start, pen = a, a
		case "L":
			if cur != nil && math.Hypot(a.x-pen.x, a.y-pen.y) > 1e-6 {
				cur.edges = append(cur.edges, refineEdge{kind: "L", p0: pen, end: a})
			}
			pen = a
		case "Q":
			if cur != nil {
				cur.edges = append(cur.edges, refineEdge{kind: "Q", p0: pen, p1: a, end: b})
			}
			pen = b
		case "C":
			if cur != nil {
				cur.edges = append(cur.edges, refineEdge{kind: "C", p0: pen, p1: a, p2: b, end: c})
			}
			pen = c
		case "Z":
			if cur != nil {
				cur.closed = true
				if math.Hypot(start.x-pen.x, start.y-pen.y) > 1e-6 {
					cur.edges = append(cur.edges, refineEdge{kind: "L", p0: pen, end: start})
				}
			}
			pen = start
		}
	}
	return subpaths
}

// FilletPath rounds sharp corners on open or closed SVG paths into exact
// tangent circular/cubic arcs of the requested radius (> 0). Per-corner tangent
// pullback is automatically clamped to 0.49 * min(lenPrev, lenNext) so adjacent
// segments never self-invert.
func FilletPath(pathData string, radius float64) (string, error) {
	if math.IsNaN(radius) || math.IsInf(radius, 0) || radius <= 0 || radius > PathCoordinateLimit {
		return "", fmt.Errorf("fillet radius must be finite and in (0, %d], got %g", PathCoordinateLimit, radius)
	}
	segments, err := parseContours(pathData, true)
	if err != nil {
		return "", err
	}

	subpaths := extractRefineSubpaths(segments)
	var out EditablePath

	emitPt := func(v vec2) (PathPoint, error) {
		if !validPathPoint(v.x, v.y) {
			return PathPoint{}, fmt.Errorf("filleted path coordinates exceed ±%d px", PathCoordinateLimit)
		}
		return PathPoint{X: float32(v.x), Y: float32(v.y)}, nil
	}

	emitEdge := func(e refineEdge) error {
		switch e.kind {
		case "L":
			if math.Hypot(e.end.x-e.p0.x, e.end.y-e.p0.y) <= 1e-5 {
				return nil
			}
			pEnd, err := emitPt(e.end)
			if err != nil {
				return err
			}
			out = append(out, PathCommand{Kind: "L", Points: []PathPoint{pEnd}})
		case "Q":
			p1, err := emitPt(e.p1)
			if err != nil {
				return err
			}
			pEnd, err := emitPt(e.end)
			if err != nil {
				return err
			}
			out = append(out, PathCommand{Kind: "Q", Points: []PathPoint{p1, pEnd}})
		case "C":
			p1, err := emitPt(e.p1)
			if err != nil {
				return err
			}
			p2, err := emitPt(e.p2)
			if err != nil {
				return err
			}
			pEnd, err := emitPt(e.end)
			if err != nil {
				return err
			}
			out = append(out, PathCommand{Kind: "C", Points: []PathPoint{p1, p2, pEnd}})
		}
		return nil
	}

	// emitFilletArc emits 1 (for sweep <= 90deg) or 2 (for sweep > 90deg) exact
	// tangent cubic Bézier circular arc segments from t1 to t2 around corner vertex v.
	emitFilletArc := func(t1, v, t2, uPrev, uNext vec2, effRadius, sweep float64, useQuad bool) error {
		if useQuad {
			pv, err := emitPt(v)
			if err != nil {
				return err
			}
			pt2, err := emitPt(t2)
			if err != nil {
				return err
			}
			out = append(out, PathCommand{Kind: "Q", Points: []PathPoint{pv, pt2}})
			return nil
		}
		if sweep <= math.Pi*0.5+1e-6 {
			k := (4.0 / 3.0) * math.Tan(sweep*0.25) * effRadius
			cp1 := t1.sub(uPrev.mul(k))
			cp2 := t2.sub(uNext.mul(k))
			p1, err := emitPt(cp1)
			if err != nil {
				return err
			}
			p2, err := emitPt(cp2)
			if err != nil {
				return err
			}
			pe, err := emitPt(t2)
			if err != nil {
				return err
			}
			out = append(out, PathCommand{Kind: "C", Points: []PathPoint{p1, p2, pe}})
			return nil
		}

		// Split wide circular arcs (> 90 deg) into two equal-angle exact cubic arcs.
		bisector := uPrev.add(uNext)
		bLen := math.Hypot(bisector.x, bisector.y)
		if bLen < 1e-7 {
			pv, err := emitPt(v)
			if err != nil {
				return err
			}
			pt2, err := emitPt(t2)
			if err != nil {
				return err
			}
			out = append(out, PathCommand{Kind: "Q", Points: []PathPoint{pv, pt2}})
			return nil
		}
		bisUnit := bisector.mul(1.0 / bLen)
		halfTheta := (math.Pi - sweep) * 0.5
		centerDist := effRadius / math.Sin(halfTheta)
		center := v.add(bisUnit.mul(centerDist))
		midPt := center.sub(bisUnit.mul(effRadius))

		// Midpoint unit tangent (perpendicular to bisUnit, pointing from t1 toward t2).
		chordDir := t2.sub(t1)
		midTan := vec2{-bisUnit.y, bisUnit.x}
		if midTan.x*chordDir.x+midTan.y*chordDir.y < 0 {
			midTan = midTan.mul(-1)
		}

		halfSweep := sweep * 0.5
		k := (4.0 / 3.0) * math.Tan(halfSweep*0.25) * effRadius
		cp1a := t1.sub(uPrev.mul(k))
		cp2a := midPt.sub(midTan.mul(k))
		cp1b := midPt.add(midTan.mul(k))
		cp2b := t2.sub(uNext.mul(k))

		for _, seg := range [][3]vec2{{cp1a, cp2a, midPt}, {cp1b, cp2b, t2}} {
			p1, err := emitPt(seg[0])
			if err != nil {
				return err
			}
			p2, err := emitPt(seg[1])
			if err != nil {
				return err
			}
			pe, err := emitPt(seg[2])
			if err != nil {
				return err
			}
			out = append(out, PathCommand{Kind: "C", Points: []PathPoint{p1, p2, pe}})
		}
		return nil
	}

	type cornerFillet struct {
		active    bool
		useQuad   bool
		v         vec2
		t1, t2    vec2
		uPrev     vec2
		uNext     vec2
		effRadius float64
		sweep     float64
		prevEndT  float64 // trimmed end parameter on incoming edge
		nextBegT  float64 // trimmed start parameter on outgoing edge
	}

	for _, sp := range subpaths {
		n := len(sp.edges)
		if n == 0 {
			p0, err := emitPt(sp.start)
			if err != nil {
				return "", err
			}
			out = append(out, PathCommand{Kind: "M", Points: []PathPoint{p0}})
			if sp.closed {
				out = append(out, PathCommand{Kind: "Z"})
			}
			continue
		}
		if n == 1 {
			p0, err := emitPt(sp.edges[0].p0)
			if err != nil {
				return "", err
			}
			out = append(out, PathCommand{Kind: "M", Points: []PathPoint{p0}})
			if err := emitEdge(sp.edges[0]); err != nil {
				return "", err
			}
			if sp.closed {
				out = append(out, PathCommand{Kind: "Z"})
			}
			continue
		}

		// Corner i sits between incoming edge prevIdx and outgoing edge i.
		corners := make([]cornerFillet, n)
		for i := range n {
			corners[i].prevEndT = 1.0
			corners[i].nextBegT = 0.0
			if !sp.closed && i == 0 {
				continue
			}
			prevIdx := (i - 1 + n) % n
			ePrev := sp.edges[prevIdx]
			eNext := sp.edges[i]

			uPrev, lenPrev := ePrev.endTangentBack()
			uNext, lenNext := eNext.startTangent()
			if lenPrev <= 1e-6 || lenNext <= 1e-6 {
				continue
			}
			cosTheta := clampFloat(uPrev.x*uNext.x+uPrev.y*uNext.y, -1.0, 1.0)
			theta := math.Acos(cosTheta)
			// Skip already-smooth or near-collinear joins and degenerate zero-angle hairpins.
			if theta >= math.Pi-1e-3 || theta <= 1e-3 {
				continue
			}

			tanHalf := math.Tan(theta * 0.5)
			if tanHalf <= 1e-6 {
				continue
			}
			maxPull := filletMaxPullRatio * min(lenPrev, lenNext)
			pull := min(radius/tanHalf, maxPull)
			if pull <= 1e-5 {
				continue
			}
			effR := pull * tanHalf
			sweep := math.Pi - theta

			tEndPrev := ePrev.paramForEndPull(pull)
			tBegNext := eNext.paramForStartPull(pull)
			t1 := ePrev.eval(tEndPrev)
			t2 := eNext.eval(tBegNext)

			useQuad := ePrev.kind != "L" || eNext.kind != "L"
			corners[i] = cornerFillet{
				active:    true,
				useQuad:   useQuad,
				v:         eNext.p0,
				t1:        t1,
				t2:        t2,
				uPrev:     uPrev,
				uNext:     uNext,
				effRadius: effR,
				sweep:     sweep,
				prevEndT:  tEndPrev,
				nextBegT:  tBegNext,
			}
		}

		if sp.closed {
			// Start at T1 of corner 0 (or vertex 0 if corner 0 is not filleted).
			startPt := sp.edges[0].p0
			if corners[0].active {
				startPt = corners[0].t1
			}
			pStart, err := emitPt(startPt)
			if err != nil {
				return "", err
			}
			out = append(out, PathCommand{Kind: "M", Points: []PathPoint{pStart}})

			for i := range n {
				if corners[i].active {
					c := corners[i]
					if err := emitFilletArc(c.t1, c.v, c.t2, c.uPrev, c.uNext, c.effRadius, c.sweep, c.useQuad); err != nil {
						return "", err
					}
				}
				nextCorner := (i + 1) % n
				t0 := corners[i].nextBegT
				t1 := corners[nextCorner].prevEndT
				trimmed := sp.edges[i].trim(t0, t1)
				// On the final edge of a closed path, Z automatically draws a straight closing line
				// back to startPt; emit explicitly only if curved.
				if i == n-1 && trimmed.kind == "L" {
					continue
				}
				if err := emitEdge(trimmed); err != nil {
					return "", err
				}
			}
			out = append(out, PathCommand{Kind: "Z"})
		} else {
			pStart, err := emitPt(sp.edges[0].p0)
			if err != nil {
				return "", err
			}
			out = append(out, PathCommand{Kind: "M", Points: []PathPoint{pStart}})
			for i := range n {
				t0 := corners[i].nextBegT
				t1 := 1.0
				if i+1 < n {
					t1 = corners[i+1].prevEndT
				}
				trimmed := sp.edges[i].trim(t0, t1)
				if err := emitEdge(trimmed); err != nil {
					return "", err
				}
				if i+1 < n && corners[i+1].active {
					c := corners[i+1]
					if err := emitFilletArc(c.t1, c.v, c.t2, c.uPrev, c.uNext, c.effRadius, c.sweep, c.useQuad); err != nil {
						return "", err
					}
				}
			}
		}
	}

	if len(out) == 0 {
		return "", fmt.Errorf("fillet produced an empty path")
	}
	return out.String(), nil
}

// SmoothPath simplifies dense or jagged polygonal/curved paths via
// Douglas-Peucker (tolerance >= 0) and optional Chaikin corner-cutting
// (iterations in 0..4), then fits smooth C^1 centripetal Catmull-Rom cubic
// Bézier curves ("C" commands) preserving open vs closed topology.
func SmoothPath(pathData string, tolerance float64, iterations int) (string, error) {
	if math.IsNaN(tolerance) || math.IsInf(tolerance, 0) || tolerance < 0 || tolerance > PathCoordinateLimit {
		return "", fmt.Errorf("smooth tolerance must be finite and in [0, %d], got %g", PathCoordinateLimit, tolerance)
	}
	if iterations < 0 || iterations > MaxSmoothIterations {
		return "", fmt.Errorf("smooth iterations must be in [0, %d], got %d", MaxSmoothIterations, iterations)
	}
	segments, err := parseContours(pathData, true)
	if err != nil {
		return "", err
	}

	subpaths := flattenStrokeSubpaths(segments)
	var out EditablePath

	emitPt := func(v vec2) (PathPoint, error) {
		if !validPathPoint(v.x, v.y) {
			return PathPoint{}, fmt.Errorf("smoothed path coordinates exceed ±%d px", PathCoordinateLimit)
		}
		return PathPoint{X: float32(v.x), Y: float32(v.y)}, nil
	}

	for _, sp := range subpaths {
		pts := dedupSubpathPoints(sp.pts, sp.closed)
		if len(pts) == 0 {
			continue
		}
		if len(pts) == 1 {
			p0, err := emitPt(pts[0])
			if err != nil {
				return "", err
			}
			out = append(out, PathCommand{Kind: "M", Points: []PathPoint{p0}})
			if sp.closed {
				out = append(out, PathCommand{Kind: "Z"})
			}
			continue
		}

		// Stage 1: Douglas-Peucker simplification.
		if tolerance > 0 {
			if sp.closed {
				pts = dpSimplifyClosed(pts, tolerance)
			} else {
				pts = dpSimplifyOpen(pts, tolerance)
			}
		}

		// Stage 2: Optional Chaikin corner-cutting.
		for range iterations {
			pts = chaikinSubdivide(pts, sp.closed)
		}

		// Stage 3: Fit C^1 centripetal Catmull-Rom cubic Bézier segments.
		if len(pts) == 2 {
			p0, err := emitPt(pts[0])
			if err != nil {
				return "", err
			}
			p1, err := emitPt(pts[1])
			if err != nil {
				return "", err
			}
			// Emit exact C command along the straight chord for uniform C-command output.
			c1, err := emitPt(vec2{pts[0].x + (pts[1].x-pts[0].x)/3.0, pts[0].y + (pts[1].y-pts[0].y)/3.0})
			if err != nil {
				return "", err
			}
			c2, err := emitPt(vec2{pts[0].x + 2.0*(pts[1].x-pts[0].x)/3.0, pts[0].y + 2.0*(pts[1].y-pts[0].y)/3.0})
			if err != nil {
				return "", err
			}
			out = append(out,
				PathCommand{Kind: "M", Points: []PathPoint{p0}},
				PathCommand{Kind: "C", Points: []PathPoint{c1, c2, p1}},
			)
			if sp.closed {
				out = append(out, PathCommand{Kind: "Z"})
			}
			continue
		}

		p0, err := emitPt(pts[0])
		if err != nil {
			return "", err
		}
		out = append(out, PathCommand{Kind: "M", Points: []PathPoint{p0}})

		n := len(pts)
		segCount := n - 1
		if sp.closed {
			segCount = n
		}
		for i := range segCount {
			var q0, q1, q2, q3 vec2
			if sp.closed {
				q0 = pts[(i-1+n)%n]
				q1 = pts[i]
				q2 = pts[(i+1)%n]
				q3 = pts[(i+2)%n]
			} else {
				q1 = pts[i]
				q2 = pts[i+1]
				if i == 0 {
					q0 = vec2{2*q1.x - q2.x, 2*q1.y - q2.y}
				} else {
					q0 = pts[i-1]
				}
				if i+2 >= n {
					q3 = vec2{2*q2.x - q1.x, 2*q2.y - q1.y}
				} else {
					q3 = pts[i+2]
				}
			}
			b1, b2 := centripetalCatmullRomCubic(q0, q1, q2, q3)
			pb1, err := emitPt(b1)
			if err != nil {
				return "", err
			}
			pb2, err := emitPt(b2)
			if err != nil {
				return "", err
			}
			pq2, err := emitPt(q2)
			if err != nil {
				return "", err
			}
			out = append(out, PathCommand{Kind: "C", Points: []PathPoint{pb1, pb2, pq2}})
		}
		if sp.closed {
			out = append(out, PathCommand{Kind: "Z"})
		}
	}

	if len(out) == 0 {
		return "", fmt.Errorf("smooth produced an empty path")
	}
	return out.String(), nil
}

func dpPerpDist(p, a, b vec2) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	l2 := dx*dx + dy*dy
	if l2 <= 1e-12 {
		return math.Hypot(p.x-a.x, p.y-a.y)
	}
	t := ((p.x-a.x)*dx + (p.y-a.y)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	projX, projY := a.x+t*dx, a.y+t*dy
	return math.Hypot(p.x-projX, p.y-projY)
}

func dpSimplifyOpen(pts []vec2, tol float64) []vec2 {
	n := len(pts)
	if n <= 2 {
		return pts
	}
	keep := make([]bool, n)
	keep[0] = true
	keep[n-1] = true

	type span struct{ lo, hi int }
	stack := []span{{0, n - 1}}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		maxDist := -1.0
		maxIdx := -1
		a, b := pts[cur.lo], pts[cur.hi]
		for i := cur.lo + 1; i < cur.hi; i++ {
			if d := dpPerpDist(pts[i], a, b); d > maxDist {
				maxDist = d
				maxIdx = i
			}
		}
		if maxDist > tol && maxIdx > cur.lo {
			keep[maxIdx] = true
			stack = append(stack, span{cur.lo, maxIdx}, span{maxIdx, cur.hi})
		}
	}

	out := make([]vec2, 0, n)
	for i, k := range keep {
		if k {
			out = append(out, pts[i])
		}
	}
	return out
}

func dpSimplifyClosed(pts []vec2, tol float64) []vec2 {
	n := len(pts)
	if n <= 3 {
		return pts
	}
	// Split along approximate diameter to avoid start-vertex artifacts.
	idxA := 0
	bestD := -1.0
	for i := 1; i < n; i++ {
		if d := math.Hypot(pts[i].x-pts[0].x, pts[i].y-pts[0].y); d > bestD {
			bestD = d
			idxA = i
		}
	}
	idxB := (idxA + n/2) % n
	bestD = -1.0
	for i := range n {
		if i == idxA {
			continue
		}
		if d := math.Hypot(pts[i].x-pts[idxA].x, pts[i].y-pts[idxA].y); d > bestD {
			bestD = d
			idxB = i
		}
	}

	// Build two open chains idxA -> ... -> idxB and idxB -> ... -> idxA.
	chain1 := make([]vec2, 0, n)
	for i := idxA; ; i = (i + 1) % n {
		chain1 = append(chain1, pts[i])
		if i == idxB {
			break
		}
	}
	chain2 := make([]vec2, 0, n)
	for i := idxB; ; i = (i + 1) % n {
		chain2 = append(chain2, pts[i])
		if i == idxA {
			break
		}
	}

	s1 := dpSimplifyOpen(chain1, tol)
	s2 := dpSimplifyOpen(chain2, tol)

	out := make([]vec2, 0, len(s1)+len(s2))
	out = append(out, s1...)
	if len(s2) > 2 {
		out = append(out, s2[1:len(s2)-1]...)
	}
	if len(out) < 3 {
		// Preserve a valid closed triangle if tolerance exceeded the shape size.
		return []vec2{pts[0], pts[n/3], pts[(2*n)/3]}
	}
	return out
}

func chaikinSubdivide(pts []vec2, closed bool) []vec2 {
	n := len(pts)
	if n < 2 {
		return pts
	}
	if closed {
		if n < 3 {
			return pts
		}
		out := make([]vec2, 0, 2*n)
		for i := range n {
			a := pts[i]
			b := pts[(i+1)%n]
			out = append(out,
				vec2{0.75*a.x + 0.25*b.x, 0.75*a.y + 0.25*b.y},
				vec2{0.25*a.x + 0.75*b.x, 0.25*a.y + 0.75*b.y},
			)
		}
		return out
	}
	if n == 2 {
		return pts
	}
	out := make([]vec2, 0, 2*n)
	out = append(out, pts[0])
	for i := range n - 1 {
		a := pts[i]
		b := pts[i+1]
		out = append(out,
			vec2{0.75*a.x + 0.25*b.x, 0.75*a.y + 0.25*b.y},
			vec2{0.25*a.x + 0.75*b.x, 0.25*a.y + 0.75*b.y},
		)
	}
	out = append(out, pts[n-1])
	return out
}

// centripetalCatmullRomCubic returns the exact C^1 cubic Bézier control points
// (b1, b2) for segment q1 -> q2 under centripetal Catmull-Rom parameterization (alpha = 0.5).
func centripetalCatmullRomCubic(q0, q1, q2, q3 vec2) (vec2, vec2) {
	const eps = 1e-6
	d1 := math.Sqrt(max(eps, math.Hypot(q1.x-q0.x, q1.y-q0.y)))
	d2 := math.Sqrt(max(eps, math.Hypot(q2.x-q1.x, q2.y-q1.y)))
	d3 := math.Sqrt(max(eps, math.Hypot(q3.x-q2.x, q3.y-q2.y)))

	m1 := vec2{
		x: (q1.x-q0.x)/d1 - (q2.x-q0.x)/(d1+d2) + (q2.x-q1.x)/d2,
		y: (q1.y-q0.y)/d1 - (q2.y-q0.y)/(d1+d2) + (q2.y-q1.y)/d2,
	}
	m2 := vec2{
		x: (q2.x-q1.x)/d2 - (q3.x-q1.x)/(d2+d3) + (q3.x-q2.x)/d3,
		y: (q2.y-q1.y)/d2 - (q3.y-q1.y)/(d2+d3) + (q3.y-q2.y)/d3,
	}

	b1 := vec2{x: q1.x + (d2/3.0)*m1.x, y: q1.y + (d2/3.0)*m1.y}
	b2 := vec2{x: q2.x - (d2/3.0)*m2.x, y: q2.y - (d2/3.0)*m2.y}
	return b1, b2
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
