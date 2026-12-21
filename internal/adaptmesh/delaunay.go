package adaptmesh

import (
	"math"
	"slices"
)

type pt2 struct {
	x, y float64
}

func cross2(a, b, c pt2) float64 {
	return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
}

func triSignedArea2(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

func polygonSignedArea(poly [][2]float64) float64 {
	n := len(poly)
	if n < 3 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		sum += poly[i][0]*poly[j][1] - poly[j][0]*poly[i][1]
	}
	return 0.5 * sum
}

func reversePoints(pts [][2]float64) {
	for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
		pts[i], pts[j] = pts[j], pts[i]
	}
}

func pointInPoly(p [2]float64, poly [][2]float64) bool {
	n := len(poly)
	if n < 3 {
		return false
	}
	inside := false
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		pi, pj := poly[i], poly[j]
		if (pi[1] > p[1]) != (pj[1] > p[1]) {
			xInt := (pj[0]-pi[0])*(p[1]-pi[1])/(pj[1]-pi[1]) + pi[0]
			if p[0] < xInt {
				inside = !inside
			}
		}
	}
	return inside
}

func pointSegmentDist(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	len2 := dx*dx + dy*dy
	if len2 < 1e-18 {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := ((p[0]-a[0])*dx + (p[1]-a[1])*dy) / len2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(p[0]-(a[0]+t*dx), p[1]-(a[1]+t*dy))
}

func distToBoundary(p [2]float64, poly [][2]float64) float64 {
	best := math.Inf(1)
	n := len(poly)
	for i := 0; i < n; i++ {
		d := pointSegmentDist(p, poly[i], poly[(i+1)%n])
		if d < best {
			best = d
		}
	}
	return best
}

func segmentsProperlyIntersect(a, b, c, d pt2) bool {
	const eps = 1e-11
	if max(a.x, b.x) <= min(c.x, d.x)+eps || max(c.x, d.x) <= min(a.x, b.x)+eps ||
		max(a.y, b.y) <= min(c.y, d.y)+eps || max(c.y, d.y) <= min(a.y, b.y)+eps {
		return false
	}
	o1 := cross2(a, b, c)
	o2 := cross2(a, b, d)
	o3 := cross2(c, d, a)
	o4 := cross2(c, d, b)
	return ((o1 > eps && o2 < -eps) || (o1 < -eps && o2 > eps)) &&
		((o3 > eps && o4 < -eps) || (o3 < -eps && o4 > eps))
}

func segmentsIntersectInclusive(a, b, c, d pt2) bool {
	if max(a.x, b.x) < min(c.x, d.x)-1e-12 || max(c.x, d.x) < min(a.x, b.x)-1e-12 ||
		max(a.y, b.y) < min(c.y, d.y)-1e-12 || max(c.y, d.y) < min(a.y, b.y)-1e-12 {
		return false
	}
	o1 := cross2(a, b, c)
	o2 := cross2(a, b, d)
	o3 := cross2(c, d, a)
	o4 := cross2(c, d, b)
	return o1*o2 <= 1e-12 && o3*o4 <= 1e-12
}

func polygonSelfIntersects(poly [][2]float64) bool {
	n := len(poly)
	for i := 0; i < n; i++ {
		a := pt2{poly[i][0], poly[i][1]}
		b := pt2{poly[(i+1)%n][0], poly[(i+1)%n][1]}
		for j := i + 2; j < n; j++ {
			if i == 0 && j == n-1 {
				continue
			}
			c := pt2{poly[j][0], poly[j][1]}
			d := pt2{poly[(j+1)%n][0], poly[(j+1)%n][1]}
			if segmentsIntersectInclusive(a, b, c, d) {
				return true
			}
		}
	}
	return false
}

// buildConstrainedDelaunay runs isotropic-normalized Bowyer-Watson Delaunay
// triangulation over boundary (indices 0..len(boundary)-1) plus interior
// Steiner points, recovers all constrained boundary edges, filters to strictly
// interior non-degenerate triangles, orients every triangle CCW (positive signed
// area), and compacts unused vertices.
func buildConstrainedDelaunay(boundary [][2]float64, interior [][2]float64) ([][2]float64, [][3]int) {
	nBound := len(boundary)
	if nBound < 3 {
		return nil, nil
	}

	rawVerts := make([][2]float64, 0, nBound+len(interior))
	rawVerts = append(rawVerts, boundary...)
	rawVerts = append(rawVerts, interior...)

	// Isotropic normalization into [0,1]^2 preserves Euclidean circumcircles
	// for anisotropic limbs and works uniformly across all pixel scales.
	minX, maxX := rawVerts[0][0], rawVerts[0][0]
	minY, maxY := rawVerts[0][1], rawVerts[0][1]
	for _, p := range rawVerts[1:] {
		if p[0] < minX {
			minX = p[0]
		}
		if p[0] > maxX {
			maxX = p[0]
		}
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
	}
	span := math.Max(maxX-minX, maxY-minY)
	if span <= 1e-12 {
		return nil, nil
	}
	invSpan := 1.0 / span

	normPts := make([]pt2, len(rawVerts))
	for i, p := range rawVerts {
		normPts[i] = pt2{(p[0] - minX) * invSpan, (p[1] - minY) * invSpan}
	}
	normBound := make([][2]float64, nBound)
	for i := 0; i < nBound; i++ {
		normBound[i] = [2]float64{normPts[i].x, normPts[i].y}
	}

	// Build constrained boundary edges.
	edges := make([][2]int, nBound)
	for i := 0; i < nBound; i++ {
		edges[i] = [2]int{i, (i + 1) % nBound}
	}

	tris := bowyerWatson(normPts)
	if len(tris) == 0 {
		return nil, nil
	}

	tris = recoverConstrainedEdges(normPts, tris, edges)

	// Filter to interior triangles and ensure consistent positive CCW winding.
	kept := make([][3]int, 0, len(tris))
	edgeUsed := make(map[[2]int]bool, len(tris)*3)
	for _, t := range tris {
		a, b, c := normPts[t[0]], normPts[t[1]], normPts[t[2]]
		mid := [2]float64{(a.x + b.x + c.x) / 3.0, (a.y + b.y + c.y) / 3.0}
		if !pointInPoly(mid, normBound) {
			continue
		}
		area := cross2(a, b, c)
		if math.Abs(area) < 1e-10 {
			continue
		}
		if area < 0 {
			t[1], t[2] = t[2], t[1]
		}
		e0 := [2]int{t[0], t[1]}
		e1 := [2]int{t[1], t[2]}
		e2 := [2]int{t[2], t[0]}
		if edgeUsed[e0] || edgeUsed[e1] || edgeUsed[e2] {
			continue
		}
		edgeUsed[e0], edgeUsed[e1], edgeUsed[e2] = true, true, true
		kept = append(kept, t)
	}
	if len(kept) == 0 {
		return nil, nil
	}

	// Compact unused vertices while preserving original rest coordinates.
	remap := make([]int, len(rawVerts))
	for i := range remap {
		remap[i] = -1
	}
	finalVerts := make([][2]float64, 0, len(rawVerts))
	for _, t := range kept {
		for _, v := range t {
			if remap[v] == -1 {
				remap[v] = len(finalVerts)
				finalVerts = append(finalVerts, rawVerts[v])
			}
		}
	}
	finalTris := make([][3]int, len(kept))
	for i, t := range kept {
		ft := [3]int{remap[t[0]], remap[t[1]], remap[t[2]]}
		if triSignedArea2(finalVerts[ft[0]], finalVerts[ft[1]], finalVerts[ft[2]]) < 0 {
			ft[1], ft[2] = ft[2], ft[1]
		}
		finalTris[i] = ft
	}
	return finalVerts, finalTris
}

type bwTri struct {
	a, b, c int // oriented with cross2(a, b, c) > 0
}

func bowyerWatson(pts []pt2) [][3]int {
	n := len(pts)
	if n < 3 {
		return nil
	}
	all := make([]pt2, n+3)
	copy(all, pts)
	// Super-triangle strictly enclosing [0,1]^2 with positive cross2.
	s0, s1, s2 := n, n+1, n+2
	all[s0] = pt2{-10.0, -10.0}
	all[s1] = pt2{25.0, -10.0}
	all[s2] = pt2{-10.0, 25.0}

	tris := []bwTri{{a: s0, b: s1, c: s2}}

	for pi := 0; pi < n; pi++ {
		p := all[pi]
		var bad []bwTri
		var good []bwTri
		for _, t := range tris {
			if inCircumcircle(all[t.a], all[t.b], all[t.c], p) {
				bad = append(bad, t)
			} else {
				good = append(good, t)
			}
		}
		if len(bad) == 0 {
			continue
		}

		type uEdge struct{ u, v int }
		counts := make(map[uEdge]int, len(bad)*3)
		directed := make(map[uEdge][2]int, len(bad)*3)
		order := make([]uEdge, 0, len(bad)*3)
		for _, t := range bad {
			es := [3][2]int{{t.a, t.b}, {t.b, t.c}, {t.c, t.a}}
			for _, e := range es {
				key := uEdge{min(e[0], e[1]), max(e[0], e[1])}
				if counts[key] == 0 {
					order = append(order, key)
				}
				counts[key]++
				directed[key] = e
			}
		}

		tris = good
		for _, key := range order {
			if counts[key] != 1 {
				continue
			}
			e := directed[key]
			nt := bwTri{a: e[0], b: e[1], c: pi}
			area := cross2(all[nt.a], all[nt.b], all[nt.c])
			if math.Abs(area) < 1e-14 {
				continue
			}
			if area < 0 {
				nt.b, nt.c = nt.c, nt.b
			}
			tris = append(tris, nt)
		}
	}

	out := make([][3]int, 0, len(tris))
	for _, t := range tris {
		if t.a >= n || t.b >= n || t.c >= n {
			continue
		}
		out = append(out, [3]int{t.a, t.b, t.c})
	}
	return out
}

func inCircumcircle(a, b, c, p pt2) bool {
	ax, ay := a.x-p.x, a.y-p.y
	bx, by := b.x-p.x, b.y-p.y
	cx, cy := c.x-p.x, c.y-p.y
	al := ax*ax + ay*ay
	bl := bx*bx + by*by
	cl := cx*cx + cy*cy
	det := ax*(by*cl-cy*bl) - ay*(bx*cl-cx*bl) + al*(bx*cy-cx*by)
	return det > 1e-13
}

func triHasEdge(t [3]int, u, v int) bool {
	hasU := t[0] == u || t[1] == u || t[2] == u
	hasV := t[0] == v || t[1] == v || t[2] == v
	return hasU && hasV
}

func recoverConstrainedEdges(verts []pt2, tris [][3]int, edges [][2]int) [][3]int {
	for _, ce := range edges {
		u, v := ce[0], ce[1]
		if u == v {
			continue
		}
		exists := false
		for _, t := range tris {
			if triHasEdge(t, u, v) {
				exists = true
				break
			}
		}
		if exists {
			continue
		}

		pu, pv := verts[u], verts[v]
		var crossing [][3]int
		var remaining [][3]int
		for _, t := range tris {
			if triCrossesSegment(verts, t, u, v, pu, pv) {
				crossing = append(crossing, t)
			} else {
				remaining = append(remaining, t)
			}
		}
		if len(crossing) == 0 {
			continue
		}

		boundary := extractCavityBoundary(crossing)
		if len(boundary) < 4 {
			continue
		}
		iu := slices.Index(boundary, u)
		iv := slices.Index(boundary, v)
		if iu < 0 || iv < 0 {
			continue
		}

		ring1 := extractSubRing(boundary, iu, iv)
		ring2 := extractSubRing(boundary, iv, iu)
		new1, ok1 := earClipIndices(verts, ring1)
		new2, ok2 := earClipIndices(verts, ring2)
		if ok1 && ok2 {
			tris = append(remaining, new1...)
			tris = append(tris, new2...)
		}
	}
	return tris
}

func triCrossesSegment(verts []pt2, t [3]int, u, v int, pu, pv pt2) bool {
	es := [3][2]int{{t[0], t[1]}, {t[1], t[2]}, {t[2], t[0]}}
	for _, e := range es {
		if e[0] == u || e[0] == v || e[1] == u || e[1] == v {
			continue
		}
		if segmentsProperlyIntersect(pu, pv, verts[e[0]], verts[e[1]]) {
			return true
		}
	}
	return false
}

func extractCavityBoundary(tris [][3]int) []int {
	type uEdge struct{ a, b int }
	counts := make(map[uEdge]int, len(tris)*3)
	directed := make(map[uEdge][2]int, len(tris)*3)
	order := make([]uEdge, 0, len(tris)*3)
	for _, t := range tris {
		es := [3][2]int{{t[0], t[1]}, {t[1], t[2]}, {t[2], t[0]}}
		for _, e := range es {
			key := uEdge{min(e[0], e[1]), max(e[0], e[1])}
			if counts[key] == 0 {
				order = append(order, key)
			}
			counts[key]++
			directed[key] = e
		}
	}
	nextMap := make(map[int]int, len(counts))
	start := -1
	for _, key := range order {
		if counts[key] == 1 {
			e := directed[key]
			nextMap[e[0]] = e[1]
			if start < 0 || e[0] < start {
				start = e[0]
			}
		}
	}
	if start < 0 {
		return nil
	}
	var ring []int
	cur := start
	for i := 0; i <= len(nextMap); i++ {
		ring = append(ring, cur)
		nxt, ok := nextMap[cur]
		if !ok {
			return nil
		}
		if nxt == start {
			return ring
		}
		cur = nxt
	}
	return nil
}

func extractSubRing(ring []int, from, to int) []int {
	n := len(ring)
	var out []int
	for i := from; ; i = (i + 1) % n {
		out = append(out, ring[i])
		if i == to {
			break
		}
	}
	return out
}

func earClipIndices(verts []pt2, ring []int) ([][3]int, bool) {
	if len(ring) < 3 {
		return nil, false
	}
	work := append([]int(nil), ring...)
	area := 0.0
	for i := range work {
		a := verts[work[i]]
		b := verts[work[(i+1)%len(work)]]
		area += a.x*b.y - b.x*a.y
	}
	if area < 0 {
		slices.Reverse(work)
	}

	var tris [][3]int
	for len(work) >= 3 {
		clipped := false
		m := len(work)
		for i := 0; i < m; i++ {
			a := work[(i-1+m)%m]
			b := work[i]
			c := work[(i+1)%m]
			pa, pb, pc := verts[a], verts[b], verts[c]
			if cross2(pa, pb, pc) <= 1e-12 {
				continue
			}
			blocked := false
			for j := 0; j < m; j++ {
				v := work[j]
				if v == a || v == b || v == c {
					continue
				}
				if pointInTriInclusive(verts[v], pa, pb, pc) {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			tris = append(tris, [3]int{a, b, c})
			work = append(work[:i], work[i+1:]...)
			clipped = true
			break
		}
		if !clipped {
			return nil, false
		}
	}
	return tris, true
}

func pointInTriInclusive(p, a, b, c pt2) bool {
	c1 := cross2(a, b, p)
	c2 := cross2(b, c, p)
	c3 := cross2(c, a, p)
	return c1 >= -1e-11 && c2 >= -1e-11 && c3 >= -1e-11
}
