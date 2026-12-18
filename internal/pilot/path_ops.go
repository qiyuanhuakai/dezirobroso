package pilot

import (
	"fmt"
	"math"
)

const MaxPathOffset = 256

// FlipPath mirrors path anchors and Bézier control points across origin along axis.
// axis accepts "horizontal"/"x" (mirrors X around origin.X) or "vertical"/"y" (mirrors Y around origin.Y).
func FlipPath(value string, axis string, origin PathPoint) (string, error) {
	ox, oy := float64(origin.X), float64(origin.Y)
	if !validPathPoint(ox, oy) {
		return "", fmt.Errorf("path flip origin exceeds ±%d px", PathCoordinateLimit)
	}
	switch axis {
	case "horizontal", "x":
		return mapPathPoints(value, "flipped", func(p PathPoint) (float64, float64) {
			return 2*ox - float64(p.X), float64(p.Y)
		})
	case "vertical", "y":
		return mapPathPoints(value, "flipped", func(p PathPoint) (float64, float64) {
			return float64(p.X), 2*oy - float64(p.Y)
		})
	default:
		return "", fmt.Errorf("unsupported flip axis %q (expected horizontal, vertical, x, or y)", axis)
	}
}

// OffsetPath deterministically expands (delta > 0) or insets (delta < 0) closed contours,
// or creates a parallel offset curve for open contours, using miter, bevel, or round joins.
func OffsetPath(value string, delta float64, joinStyle string) (string, error) {
	if math.IsNaN(delta) || math.IsInf(delta, 0) || math.Abs(delta) > MaxPathOffset {
		return "", fmt.Errorf("path offset delta must be finite and in [-%d, %d]", MaxPathOffset, MaxPathOffset)
	}
	switch joinStyle {
	case "":
		joinStyle = StrokeJoinRound
	case StrokeJoinRound, StrokeJoinMiter, StrokeJoinBevel:
	default:
		return "", fmt.Errorf("unsupported offset join %q (expected round, miter, or bevel)", joinStyle)
	}
	segments, err := parseContours(value, true)
	if err != nil {
		return "", err
	}
	if delta == 0 {
		return value, nil
	}

	subpaths := flattenStrokeSubpaths(segments)
	var out EditablePath
	for _, sp := range subpaths {
		pts := dedupSubpathPoints(sp.pts, sp.closed)
		if sp.closed {
			if len(pts) < 3 {
				continue
			}
			offsetPts, ok, err := offsetClosedContour(pts, delta, joinStyle)
			if err != nil {
				return "", err
			}
			if !ok || len(offsetPts) < 3 {
				continue
			}
			out = append(out, PathCommand{Kind: "M", Points: []PathPoint{offsetPts[0]}})
			for _, p := range offsetPts[1:] {
				out = append(out, PathCommand{Kind: "L", Points: []PathPoint{p}})
			}
			out = append(out, PathCommand{Kind: "Z"})
		} else {
			if len(pts) < 2 {
				continue
			}
			offsetPts, err := offsetOpenContour(pts, delta, joinStyle)
			if err != nil {
				return "", err
			}
			if len(offsetPts) < 2 {
				continue
			}
			out = append(out, PathCommand{Kind: "M", Points: []PathPoint{offsetPts[0]}})
			for _, p := range offsetPts[1:] {
				out = append(out, PathCommand{Kind: "L", Points: []PathPoint{p}})
			}
		}
	}
	if len(out) == 0 {
		return "", fmt.Errorf("offset delta %g collapsed all contours", delta)
	}
	return out.String(), nil
}

type vec2 struct{ x, y float64 }

func (a vec2) add(b vec2) vec2    { return vec2{a.x + b.x, a.y + b.y} }
func (a vec2) sub(b vec2) vec2    { return vec2{a.x - b.x, a.y - b.y} }
func (a vec2) mul(s float64) vec2 { return vec2{a.x * s, a.y * s} }

func dedupSubpathPoints(raw []point, closed bool) []vec2 {
	out := make([]vec2, 0, len(raw))
	for _, p := range raw {
		v := vec2{float64(p.x), float64(p.y)}
		if len(out) > 0 && math.Hypot(v.x-out[len(out)-1].x, v.y-out[len(out)-1].y) <= 1e-5 {
			continue
		}
		out = append(out, v)
	}
	if closed && len(out) > 1 && math.Hypot(out[len(out)-1].x-out[0].x, out[len(out)-1].y-out[0].y) <= 1e-5 {
		out = out[:len(out)-1]
	}
	return out
}

type offsetEdge struct {
	from, to vec2
	dir      vec2 // unit direction
	norm     vec2 // offset vector (unit normal * signed distance)
}

func buildOffsetEdges(pts []vec2, closed bool, signedDist float64) []offsetEdge {
	n := len(pts)
	count := n - 1
	if closed {
		count = n
	}
	edges := make([]offsetEdge, 0, count)
	for i := range count {
		a := pts[i]
		b := pts[(i+1)%n]
		d := b.sub(a)
		l := math.Hypot(d.x, d.y)
		if l <= 1e-6 {
			continue
		}
		dir := d.mul(1.0 / l)
		// In screen space (Y-down), (dir.y, -dir.x) points to the left of dir (outward for CW positive signed area).
		norm := vec2{dir.y * signedDist, -dir.x * signedDist}
		edges = append(edges, offsetEdge{from: a, to: b, dir: dir, norm: norm})
	}
	return edges
}

func appendOffsetJoin(out *[]PathPoint, v vec2, e1, e2 offsetEdge, absDelta float64, signedDist float64, joinStyle string) error {
	const miterLimit = 4.0
	p1 := v.add(e1.norm)
	p2 := v.add(e2.norm)

	emit := func(pt vec2) error {
		if !validPathPoint(pt.x, pt.y) {
			return fmt.Errorf("offset path coordinates exceed ±%d px", PathCoordinateLimit)
		}
		pp := PathPoint{X: float32(pt.x), Y: float32(pt.y)}
		if len(*out) == 0 || (*out)[len(*out)-1] != pp {
			*out = append(*out, pp)
		}
		return nil
	}

	cross := e1.dir.x*e2.dir.y - e1.dir.y*e2.dir.x
	dot := e1.dir.x*e2.dir.x + e1.dir.y*e2.dir.y
	if math.Abs(cross) <= 1e-6 && dot > 0 {
		return emit(p1.add(p2).mul(0.5))
	}

	// Positive cross*signedDist indicates an outer (convex) corner on the offset side.
	isOuter := cross*signedDist > 0

	intersect := func() (vec2, bool) {
		if math.Abs(cross) <= 1e-7 {
			return vec2{}, false
		}
		dp := p2.sub(p1)
		t := (dp.x*e2.dir.y - dp.y*e2.dir.x) / cross
		return p1.add(e1.dir.mul(t)), true
	}

	if !isOuter {
		// Concave / inner corner: use exact intersection when well-behaved.
		if m, ok := intersect(); ok && math.Hypot(m.x-v.x, m.y-v.y) <= miterLimit*absDelta*2 {
			return emit(m)
		}
		if err := emit(p1); err != nil {
			return err
		}
		return emit(p2)
	}

	switch joinStyle {
	case StrokeJoinMiter:
		if m, ok := intersect(); ok && math.Hypot(m.x-v.x, m.y-v.y) <= miterLimit*absDelta {
			return emit(m)
		}
		if err := emit(p1); err != nil {
			return err
		}
		return emit(p2)
	case StrokeJoinBevel:
		if err := emit(p1); err != nil {
			return err
		}
		return emit(p2)
	default: // StrokeJoinRound
		a1 := math.Atan2(e1.norm.y, e1.norm.x)
		a2 := math.Atan2(e2.norm.y, e2.norm.x)
		da := a2 - a1
		// Sweep in the direction of the convex turn: cross > 0 sweeps CW (+angle in Y-down), cross < 0 sweeps CCW (-angle).
		if cross > 0 {
			for da <= 0 {
				da += 2 * math.Pi
			}
			if da > math.Pi {
				da -= 2 * math.Pi
			}
		} else {
			for da >= 0 {
				da -= 2 * math.Pi
			}
			if da < -math.Pi {
				da += 2 * math.Pi
			}
		}
		steps := max(1, int(math.Ceil(math.Abs(da)/(math.Pi/12.0))))
		if err := emit(p1); err != nil {
			return err
		}
		for s := 1; s < steps; s++ {
			ang := a1 + da*float64(s)/float64(steps)
			pt := vec2{v.x + absDelta*math.Cos(ang), v.y + absDelta*math.Sin(ang)}
			if err := emit(pt); err != nil {
				return err
			}
		}
		return emit(p2)
	}
}

func vec2SignedArea(pts []vec2) float64 {
	var sum float64
	for i := range pts {
		j := (i + 1) % len(pts)
		sum += pts[i].x*pts[j].y - pts[j].x*pts[i].y
	}
	return sum / 2.0
}

func pathPointsSignedArea(pts []PathPoint) float64 {
	var sum float64
	for i := range pts {
		j := (i + 1) % len(pts)
		sum += float64(pts[i].X)*float64(pts[j].Y) - float64(pts[j].X)*float64(pts[i].Y)
	}
	return sum / 2.0
}

func offsetClosedContour(pts []vec2, delta float64, joinStyle string) ([]PathPoint, bool, error) {
	origArea := vec2SignedArea(pts)
	if math.Abs(origArea) <= 1e-6 {
		return nil, false, nil
	}
	sign := 1.0
	if origArea < 0 {
		sign = -1.0
	}
	signedDist := sign * delta
	edges := buildOffsetEdges(pts, true, signedDist)
	if len(edges) < 3 {
		return nil, false, nil
	}
	absDelta := math.Abs(delta)
	out := make([]PathPoint, 0, len(edges)*2)
	edgeStart := make([]int, len(edges))
	for i := range edges {
		e1 := edges[(i+len(edges)-1)%len(edges)]
		e2 := edges[i]
		edgeStart[i] = len(out)
		if err := appendOffsetJoin(&out, e2.from, e1, e2, absDelta, signedDist, joinStyle); err != nil {
			return nil, false, err
		}
	}
	if delta < 0 && len(out) > 0 {
		surviving := 0
		for i, e := range edges {
			aIdx := edgeStart[i] % len(out)
			bIdx := edgeStart[(i+1)%len(edges)] % len(out)
			a, b := out[aIdx], out[bIdx]
			proj := (float64(b.X)-float64(a.X))*e.dir.x + (float64(b.Y)-float64(a.Y))*e.dir.y
			if proj > 1e-4 {
				surviving++
			}
		}
		if surviving == 0 {
			return nil, false, nil
		}
	}
	if len(out) > 1 && out[len(out)-1] == out[0] {
		out = out[:len(out)-1]
	}
	if len(out) < 3 {
		return nil, false, nil
	}
	if delta < 0 {
		newArea := pathPointsSignedArea(out)
		if newArea*origArea <= 0 || math.Abs(newArea) <= 1e-4 {
			return nil, false, nil
		}
	}
	return out, true, nil
}

func offsetOpenContour(pts []vec2, delta float64, joinStyle string) ([]PathPoint, error) {
	edges := buildOffsetEdges(pts, false, delta)
	if len(edges) == 0 {
		return nil, nil
	}
	absDelta := math.Abs(delta)
	out := make([]PathPoint, 0, len(edges)*2+2)
	first := edges[0].from.add(edges[0].norm)
	if !validPathPoint(first.x, first.y) {
		return nil, fmt.Errorf("offset path coordinates exceed ±%d px", PathCoordinateLimit)
	}
	out = append(out, PathPoint{X: float32(first.x), Y: float32(first.y)})
	for i := 1; i < len(edges); i++ {
		if err := appendOffsetJoin(&out, edges[i].from, edges[i-1], edges[i], absDelta, delta, joinStyle); err != nil {
			return nil, err
		}
	}
	lastEdge := edges[len(edges)-1]
	last := lastEdge.to.add(lastEdge.norm)
	if !validPathPoint(last.x, last.y) {
		return nil, fmt.Errorf("offset path coordinates exceed ±%d px", PathCoordinateLimit)
	}
	lastPP := PathPoint{X: float32(last.x), Y: float32(last.y)}
	if out[len(out)-1] != lastPP {
		out = append(out, lastPP)
	}
	return out, nil
}
