package pilot

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	BoolUnion     = "union"
	BoolSubtract  = "subtract"
	BoolIntersect = "intersect"
	BoolXOR       = "xor"
)

// ErrEmptyBooleanResult is returned when a valid boolean operation yields an empty region.
var ErrEmptyBooleanResult = errors.New("E_GEOMETRY: boolean operation produced empty region")

type boolSeg struct {
	a, b vec2
	minX float64
	minY float64
	maxX float64
	maxY float64
}

func makeBoolSeg(a, b vec2) boolSeg {
	return boolSeg{
		a:    a,
		b:    b,
		minX: min(a.x, b.x),
		minY: min(a.y, b.y),
		maxX: max(a.x, b.x),
		maxY: max(a.y, b.y),
	}
}

func crossVec2(o, a, b vec2) float64 {
	return (a.x-o.x)*(b.y-o.y) - (a.y-o.y)*(b.x-o.x)
}

func dotVec2(a, b vec2) float64 {
	return a.x*b.x + a.y*b.y
}

func distVec2(a, b vec2) float64 {
	return math.Hypot(b.x-a.x, b.y-a.y)
}

func flattenClosedContoursFloat(path string) ([][]vec2, error) {
	segments, err := parseContours(path, false)
	if err != nil {
		return nil, err
	}
	const flattenTol = 0.15
	var contours [][]vec2
	var cur []vec2
	var start, pen [2]float64

	push := func(p [2]float64) {
		v := vec2{p[0], p[1]}
		if len(cur) > 0 && distVec2(cur[len(cur)-1], v) <= 1e-6 {
			return
		}
		cur = append(cur, v)
	}

	flush := func() {
		if len(cur) > 1 && distVec2(cur[len(cur)-1], cur[0]) <= 1e-6 {
			cur = cur[:len(cur)-1]
		}
		if len(cur) >= 3 && math.Abs(vec2SignedArea(cur)) > 1e-8 {
			contours = append(contours, cur)
		}
		cur = nil
	}

	for _, seg := range segments {
		switch seg.kind {
		case "M":
			if len(cur) > 0 {
				flush()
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
			pts := adaptiveFlattenQuad(nil, pen, p1, p2, flattenTol, 0)
			for _, pt := range pts {
				push(pt)
			}
			pen = p2
		case "C":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			p3 := [2]float64{float64(seg.points[2].x), float64(seg.points[2].y)}
			pts := adaptiveFlattenCube(nil, pen, p1, p2, p3, flattenTol, 0)
			for _, pt := range pts {
				push(pt)
			}
			pen = p3
		case "Z":
			flush()
			pen = start
		}
	}
	if len(cur) > 0 {
		flush()
	}
	return contours, nil
}

func pointInContoursNonZero(p vec2, contours [][]vec2) bool {
	var winding int
	for _, c := range contours {
		n := len(c)
		for i := range n {
			a := c[i]
			b := c[(i+1)%n]
			if a.y <= p.y {
				if b.y > p.y && crossVec2(a, b, p) > 0 {
					winding++
				}
			} else {
				if b.y <= p.y && crossVec2(a, b, p) < 0 {
					winding--
				}
			}
		}
	}
	return winding != 0
}

func boolKeep(inA, inB bool, op string) bool {
	switch op {
	case BoolUnion:
		return inA || inB
	case BoolSubtract:
		return inA && !inB
	case BoolIntersect:
		return inA && inB
	case BoolXOR:
		return inA != inB
	default:
		return false
	}
}

// segSplitParams returns parameter values t in (0, 1) on s1 and s2 where they intersect or overlap.
func segSplitParams(s1, s2 boolSeg, eps float64) (t1List, t2List []float64) {
	if s1.maxX+eps < s2.minX || s2.maxX+eps < s1.minX || s1.maxY+eps < s2.minY || s2.maxY+eps < s1.minY {
		return nil, nil
	}
	d1 := s1.b.sub(s1.a)
	d2 := s2.b.sub(s2.a)
	l1 := math.Hypot(d1.x, d1.y)
	l2 := math.Hypot(d2.x, d2.y)
	if l1 <= eps || l2 <= eps {
		return nil, nil
	}
	denom := d1.x*d2.y - d1.y*d2.x
	scale := l1 * l2
	if math.Abs(denom) > 1e-10*scale {
		// Proper intersection (including T-junctions).
		qp := s2.a.sub(s1.a)
		t := (qp.x*d2.y - qp.y*d2.x) / denom
		u := (qp.x*d1.y - qp.y*d1.x) / denom
		tol1 := eps / l1
		tol2 := eps / l2
		if t >= -tol1 && t <= 1+tol1 && u >= -tol2 && u <= 1+tol2 {
			if t > tol1 && t < 1-tol1 {
				t1List = append(t1List, t)
			}
			if u > tol2 && u < 1-tol2 {
				t2List = append(t2List, u)
			}
		}
		return t1List, t2List
	}

	// Parallel/collinear check: perpendicular distance from s2.a to line(s1).
	perp := math.Abs((s2.a.x-s1.a.x)*d1.y-(s2.a.y-s1.a.y)*d1.x) / l1
	if perp > eps {
		return nil, nil
	}
	// Project endpoints of s2 onto s1 and vice versa.
	invL12 := 1.0 / (l1 * l1)
	invL22 := 1.0 / (l2 * l2)
	tol1 := eps / l1
	tol2 := eps / l2
	for _, p := range [2]vec2{s2.a, s2.b} {
		t := dotVec2(p.sub(s1.a), d1) * invL12
		if t > tol1 && t < 1-tol1 {
			t1List = append(t1List, t)
		}
	}
	for _, p := range [2]vec2{s1.a, s1.b} {
		u := dotVec2(p.sub(s2.a), d2) * invL22
		if u > tol2 && u < 1-tol2 {
			t2List = append(t2List, u)
		}
	}
	return t1List, t2List
}

func pointToSegDist(p, a, b vec2) float64 {
	ab := b.sub(a)
	l2 := dotVec2(ab, ab)
	if l2 <= 1e-18 {
		return distVec2(p, a)
	}
	t := dotVec2(p.sub(a), ab) / l2
	if t <= 0 {
		return distVec2(p, a)
	}
	if t >= 1 {
		return distVec2(p, b)
	}
	proj := a.add(ab.mul(t))
	return distVec2(p, proj)
}

type vertexPool struct {
	pts      []vec2
	cellSize float64
	grid     map[[2]int64][]int
	snapEps  float64
}

func newVertexPool(snapEps float64) *vertexPool {
	return &vertexPool{
		cellSize: snapEps * 4,
		grid:     make(map[[2]int64][]int),
		snapEps:  snapEps,
	}
}

func (vp *vertexPool) intern(p vec2) int {
	cx := int64(math.Floor(p.x / vp.cellSize))
	cy := int64(math.Floor(p.y / vp.cellSize))
	for dy := int64(-1); dy <= 1; dy++ {
		for dx := int64(-1); dx <= 1; dx++ {
			for _, id := range vp.grid[[2]int64{cx + dx, cy + dy}] {
				if distVec2(vp.pts[id], p) <= vp.snapEps {
					return id
				}
			}
		}
	}
	id := len(vp.pts)
	vp.pts = append(vp.pts, p)
	key := [2]int64{cx, cy}
	vp.grid[key] = append(vp.grid[key], id)
	return id
}

func simplifyCollinear(pts []vec2) []vec2 {
	if len(pts) <= 3 {
		return pts
	}
	out := make([]vec2, 0, len(pts))
	n := len(pts)
	for i := range n {
		prev := pts[(i+n-1)%n]
		cur := pts[i]
		next := pts[(i+1)%n]
		if distVec2(prev, cur) <= 1e-6 || distVec2(cur, next) <= 1e-6 {
			continue
		}
		segLen := distVec2(prev, next)
		if segLen > 1e-6 {
			perp := math.Abs(crossVec2(prev, next, cur)) / segLen
			// Only drop if truly collinear AND cur lies between prev and next.
			if perp <= 1e-5 && dotVec2(cur.sub(prev), next.sub(cur)) >= 0 {
				continue
			}
		}
		out = append(out, cur)
	}
	if len(out) < 3 {
		return nil
	}
	return out
}

func angleDiffCCW(fromAng, toAng float64) float64 {
	d := toAng - fromAng
	for d <= 0 {
		d += 2 * math.Pi
	}
	for d > 2*math.Pi {
		d -= 2 * math.Pi
	}
	return d
}

// BooleanPath computes a deterministic 2D boolean operation ("union", "subtract",
// "intersect", or "xor") between two closed vector paths and returns a closed
// "M ... L ... Z" path string. Returns ErrEmptyBooleanResult when the result is empty.
func BooleanPath(pathA, pathB, op string) (string, error) {
	switch op {
	case BoolUnion, BoolSubtract, BoolIntersect, BoolXOR:
	default:
		return "", fmt.Errorf("unsupported boolean operation %q (expected union, subtract, intersect, or xor)", op)
	}

	contoursA, err := flattenClosedContoursFloat(pathA)
	if err != nil {
		return "", fmt.Errorf("boolean pathA: %w", err)
	}
	contoursB, err := flattenClosedContoursFloat(pathB)
	if err != nil {
		return "", fmt.Errorf("boolean pathB: %w", err)
	}

	var segs []boolSeg
	for _, c := range contoursA {
		for i := range c {
			s := makeBoolSeg(c[i], c[(i+1)%len(c)])
			if distVec2(s.a, s.b) > 1e-7 {
				segs = append(segs, s)
			}
		}
	}
	for _, c := range contoursB {
		for i := range c {
			s := makeBoolSeg(c[i], c[(i+1)%len(c)])
			if distVec2(s.a, s.b) > 1e-7 {
				segs = append(segs, s)
			}
		}
	}
	if len(segs) == 0 {
		return "", ErrEmptyBooleanResult
	}

	const splitEps = 1e-6
	splits := make([][]float64, len(segs))
	for i := range segs {
		for j := i + 1; j < len(segs); j++ {
			t1, t2 := segSplitParams(segs[i], segs[j], splitEps)
			if len(t1) > 0 {
				splits[i] = append(splits[i], t1...)
			}
			if len(t2) > 0 {
				splits[j] = append(splits[j], t2...)
			}
		}
	}

	// Subdivide all segments and snap vertices into a deterministic planar graph.
	vp := newVertexPool(1e-5)
	type undirKey struct{ u, v int }
	edgeSet := make(map[undirKey]struct{}, len(segs)*2)
	atomicEdges := make([]undirKey, 0, len(segs)*2)

	for i, s := range segs {
		d := s.b.sub(s.a)
		ts := splits[i]
		if len(ts) == 0 {
			u := vp.intern(s.a)
			v := vp.intern(s.b)
			if u == v {
				continue
			}
			if u > v {
				u, v = v, u
			}
			k := undirKey{u, v}
			if _, ok := edgeSet[k]; !ok {
				edgeSet[k] = struct{}{}
				atomicEdges = append(atomicEdges, k)
			}
			continue
		}
		sort.Float64s(ts)
		pts := make([]vec2, 0, len(ts)+2)
		pts = append(pts, s.a)
		prevT := 0.0
		for _, t := range ts {
			if t-prevT > 1e-7 && 1-t > 1e-7 {
				pts = append(pts, s.a.add(d.mul(t)))
				prevT = t
			}
		}
		pts = append(pts, s.b)
		for k := 1; k < len(pts); k++ {
			u := vp.intern(pts[k-1])
			v := vp.intern(pts[k])
			if u == v {
				continue
			}
			if u > v {
				u, v = v, u
			}
			ek := undirKey{u, v}
			if _, ok := edgeSet[ek]; !ok {
				edgeSet[ek] = struct{}{}
				atomicEdges = append(atomicEdges, ek)
			}
		}
	}

	// Precompute bboxes for atomic edges to speed up midpoint clearance checks.
	edgeSegs := make([]boolSeg, len(atomicEdges))
	for i, e := range atomicEdges {
		edgeSegs[i] = makeBoolSeg(vp.pts[e.u], vp.pts[e.v])
	}

	// Classify each atomic edge by probing strictly inside its left and right adjacent faces.
	type dirEdge struct{ u, v int }
	var kept []dirEdge
	for i, e := range atomicEdges {
		es := edgeSegs[i]
		p := es.a
		q := es.b
		d := q.sub(p)
		L := math.Hypot(d.x, d.y)
		if L <= 1e-6 {
			continue
		}
		mid := vec2{0.5 * (p.x + q.x), 0.5 * (p.y + q.y)}
		// Left normal in mathematical coordinates (where CCW cross > 0).
		n := vec2{-d.y / L, d.x / L}

		minDist := min(1e-3, L*0.25)
		for j := range atomicEdges {
			if j == i {
				continue
			}
			other := edgeSegs[j]
			if mid.x-minDist > other.maxX || mid.x+minDist < other.minX ||
				mid.y-minDist > other.maxY || mid.y+minDist < other.minY {
				continue
			}
			dist := pointToSegDist(mid, other.a, other.b)
			if dist < minDist {
				minDist = dist
			}
		}
		probe := max(1e-9, minDist*0.25)
		pLeft := mid.add(n.mul(probe))
		pRight := mid.sub(n.mul(probe))

		outLeft := boolKeep(pointInContoursNonZero(pLeft, contoursA), pointInContoursNonZero(pLeft, contoursB), op)
		outRight := boolKeep(pointInContoursNonZero(pRight, contoursA), pointInContoursNonZero(pRight, contoursB), op)

		if outLeft == outRight {
			continue
		}
		if outLeft {
			// Interior is on the left of p -> q.
			kept = append(kept, dirEdge{e.u, e.v})
		} else {
			// Interior is on the left of q -> p.
			kept = append(kept, dirEdge{e.v, e.u})
		}
	}

	if len(kept) == 0 {
		return "", ErrEmptyBooleanResult
	}

	// Build adjacency list and trace closed contours deterministically.
	outAdj := make(map[int][]int)
	for i, e := range kept {
		outAdj[e.u] = append(outAdj[e.u], i)
	}
	used := make([]bool, len(kept))

	// Sort start indices deterministically by (y, x) of start vertex, then end vertex.
	order := make([]int, len(kept))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := kept[order[i]], kept[order[j]]
		pa, pb := vp.pts[a.u], vp.pts[b.u]
		if pa.y != pb.y {
			return pa.y < pb.y
		}
		if pa.x != pb.x {
			return pa.x < pb.x
		}
		qa, qb := vp.pts[a.v], vp.pts[b.v]
		if qa.y != qb.y {
			return qa.y < qb.y
		}
		return qa.x < qb.x
	})

	var resultContours [][]vec2
	maxSteps := len(kept) + 2
	for _, startEdge := range order {
		if used[startEdge] {
			continue
		}
		var loop []vec2
		curEdge := startEdge
		startVert := kept[startEdge].u
		for step := 0; step < maxSteps; step++ {
			used[curEdge] = true
			e := kept[curEdge]
			loop = append(loop, vp.pts[e.u])
			if e.v == startVert {
				break
			}
			// Pick unused outgoing edge making the sharpest left turn (hugs interior on left).
			candidates := outAdj[e.v]
			backAng := math.Atan2(vp.pts[e.u].y-vp.pts[e.v].y, vp.pts[e.u].x-vp.pts[e.v].x)
			bestIdx := -1
			bestTurn := math.Inf(1)
			for _, cand := range candidates {
				if used[cand] {
					continue
				}
				ce := kept[cand]
				outAng := math.Atan2(vp.pts[ce.v].y-vp.pts[ce.u].y, vp.pts[ce.v].x-vp.pts[ce.u].x)
				turn := angleDiffCCW(backAng, outAng)
				if turn < bestTurn-1e-12 || (math.Abs(turn-bestTurn) <= 1e-12 && cand < bestIdx) {
					bestTurn = turn
					bestIdx = cand
				}
			}
			if bestIdx < 0 {
				break
			}
			curEdge = bestIdx
		}
		loop = simplifyCollinear(loop)
		if len(loop) >= 3 && math.Abs(vec2SignedArea(loop)) > 1e-5 {
			resultContours = append(resultContours, loop)
		}
	}

	if len(resultContours) == 0 {
		return "", ErrEmptyBooleanResult
	}

	// Deterministic contour ordering: largest |area| first, then top-left vertex.
	sort.Slice(resultContours, func(i, j int) bool {
		ai := math.Abs(vec2SignedArea(resultContours[i]))
		aj := math.Abs(vec2SignedArea(resultContours[j]))
		if math.Abs(ai-aj) > 1e-4 {
			return ai > aj
		}
		pi, pj := resultContours[i][0], resultContours[j][0]
		if pi.y != pj.y {
			return pi.y < pj.y
		}
		return pi.x < pj.x
	})

	var out strings.Builder
	for ci, contour := range resultContours {
		if ci > 0 {
			out.WriteByte(' ')
		}
		for i, p := range contour {
			if !validPathPoint(p.x, p.y) {
				return "", fmt.Errorf("boolean path coordinates exceed ±%d px", PathCoordinateLimit)
			}
			if i == 0 {
				out.WriteString("M ")
			} else {
				out.WriteString(" L ")
			}
			out.WriteString(strconv.FormatFloat(float64(float32(p.x)), 'f', -1, 32))
			out.WriteByte(' ')
			out.WriteString(strconv.FormatFloat(float64(float32(p.y)), 'f', -1, 32))
		}
		out.WriteString(" Z")
	}
	return out.String(), nil
}
