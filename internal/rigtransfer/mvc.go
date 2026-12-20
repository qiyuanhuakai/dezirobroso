// Package rigtransfer implements pure-Go lossless art-to-rig geometry transfer
// via 2D Mean Value Coordinates (MVC) and Thin-Plate Spline (TPS) Radial Basis
// Functions. It transfers parametric mesh deformations, skeletal skin weights,
// and attachment anchors from a rigged source mesh onto a redesigned target
// mesh with different topology, vertex count, or silhouette.
package rigtransfer

import (
	"math"
	"sort"
)

// ComputeMVC computes exact 2D Hormann-Floater Mean Value Coordinates for pt
// with respect to an arbitrary closed planar polygon cage (convex or
// non-convex, CW or CCW).
//
// Properties:
//   - Partition of unity: sum(weights) == 1.
//   - Linear precision: sum(weights[i] * cage[i]) == pt for interior, boundary,
//     vertex, and generic exterior points.
//   - Exact boundary interpolation: when pt lies on a cage vertex or edge, the
//     returned weights interpolate that vertex or edge directly with no NaN/Inf.
func ComputeMVC(cage [][2]float64, pt [2]float64) []float64 {
	n := len(cage)
	if n == 0 {
		return nil
	}
	w := make([]float64, n)
	if n == 1 {
		w[0] = 1
		return w
	}
	if n == 2 {
		// Project pt onto segment cage[0] -> cage[1] with linear interpolation.
		dx := cage[1][0] - cage[0][0]
		dy := cage[1][1] - cage[0][1]
		lenSq := dx*dx + dy*dy
		if lenSq <= 1e-24 {
			w[0] = 1
			return w
		}
		t := ((pt[0]-cage[0][0])*dx + (pt[1]-cage[0][1])*dy) / lenSq
		w[0] = 1 - t
		w[1] = t
		return w
	}

	// Compute polygon scale for scale-aware vertex/edge coincidence checks.
	scale := polygonScale(cage)
	vertEps := 1e-12 * math.Max(1.0, scale)

	s := make([][2]float64, n)
	r := make([]float64, n)
	for i := 0; i < n; i++ {
		dx := cage[i][0] - pt[0]
		dy := cage[i][1] - pt[1]
		dist := math.Hypot(dx, dy)
		if dist <= vertEps {
			w[i] = 1
			return w
		}
		s[i] = [2]float64{dx, dy}
		r[i] = dist
	}

	// Compute half-angle tangents t[i] = tan(alpha_i / 2) for each edge (i, i+1).
	t := make([]float64, n)
	for i := 0; i < n; i++ {
		j := i + 1
		if j == n {
			j = 0
		}
		// Signed twice-area A_i = det(s_i, s_j) and dot product D_i = s_i . s_j.
		ai := s[i][0]*s[j][1] - s[i][1]*s[j][0]
		di := s[i][0]*s[j][0] + s[i][1]*s[j][1]
		rirj := r[i] * r[j]

		// Check if pt lies strictly on edge (cage[i], cage[j]):
		// collinear (|sin(alpha)| <= eps) and opposing directions (D_i < 0).
		if di < 0 && math.Abs(ai) <= 1e-11*rirj {
			denom := r[i] + r[j]
			if denom <= 0 {
				w[i] = 1
				return w
			}
			w[i] = r[j] / denom
			w[j] = r[i] / denom
			return w
		}

		// Cancellation-free half-angle tangent:
		//   D_i >= 0: tan(a/2) = sin(a) / (1 + cos(a)) = A_i / (r_i*r_j + D_i)
		//   D_i <  0: tan(a/2) = (1 - cos(a)) / sin(a) = (r_i*r_j - D_i) / A_i
		if di >= 0 {
			denom := rirj + di
			if denom > 0 {
				t[i] = ai / denom
			}
		} else {
			t[i] = (rirj - di) / ai
		}
	}

	var wSum float64
	for i := 0; i < n; i++ {
		prev := i - 1
		if prev < 0 {
			prev = n - 1
		}
		wi := (t[prev] + t[i]) / r[i]
		w[i] = wi
		wSum += wi
	}

	// Guard against rare exterior denominator zeros on strongly non-convex cages.
	if math.IsNaN(wSum) || math.IsInf(wSum, 0) || math.Abs(wSum) <= 1e-12 {
		var invSum float64
		for i := 0; i < n; i++ {
			wi := 1.0 / (r[i] * r[i])
			w[i] = wi
			invSum += wi
		}
		if invSum > 0 {
			for i := 0; i < n; i++ {
				w[i] /= invSum
			}
		} else {
			w[0] = 1
		}
		return w
	}

	invW := 1.0 / wSum
	for i := 0; i < n; i++ {
		w[i] *= invW
	}
	return w
}

// EvalMVC evaluates a cage-weighted combination sum(w[i] * values[i]).
func EvalMVC(weights []float64, values [][2]float64) [2]float64 {
	n := len(weights)
	if len(values) < n {
		n = len(values)
	}
	var out [2]float64
	for i := 0; i < n; i++ {
		w := weights[i]
		out[0] += w * values[i][0]
		out[1] += w * values[i][1]
	}
	return out
}

type directedEdge struct{ u, v int }

// ExtractOrderedBoundary extracts the ordered outer boundary loop (in
// canonical CCW orientation) from a triangulated 2D mesh.
//
// Boundary edges are undirected mesh edges belonging to exactly 1 valid
// triangle. When multiple closed loops exist (e.g., meshes with interior holes
// or multiple islands), the loop enclosing the largest absolute area is
// returned. If tris is empty or yields no closed boundary loop, it falls back
// to the 2D convex hull of verts.
func ExtractOrderedBoundary(verts [][2]float64, tris [][3]int) [][2]float64 {
	if len(verts) == 0 {
		return nil
	}
	if len(verts) < 3 {
		out := make([][2]float64, len(verts))
		copy(out, verts)
		return out
	}

	type uEdge struct{ a, b int }

	edgeCount := make(map[uEdge]int, len(tris)*2)
	edgeDir := make(map[uEdge]directedEdge, len(tris)*2)

	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= len(verts) || b < 0 || b >= len(verts) || c < 0 || c >= len(verts) {
			continue
		}
		if a == b || b == c || c == a {
			continue
		}
		// Normalize each triangle to positive signed area so outer boundary
		// half-edges consistently wind CCW around the mesh interior.
		area := triSignedArea2(verts[a], verts[b], verts[c])
		if area < 0 {
			b, c = c, b
		}
		pairs := [3][2]int{{a, b}, {b, c}, {c, a}}
		for _, p := range pairs {
			u, v := p[0], p[1]
			key := uEdge{u, v}
			if u > v {
				key = uEdge{v, u}
			}
			edgeCount[key]++
			edgeDir[key] = directedEdge{u, v}
		}
	}

	// Collect directed half-edges belonging to exactly one triangle.
	outEdges := make(map[int][]int)
	var bEdges []directedEdge
	for key, cnt := range edgeCount {
		if cnt == 1 {
			de := edgeDir[key]
			bEdges = append(bEdges, de)
			outEdges[de.u] = append(outEdges[de.u], len(bEdges)-1)
		}
	}

	if len(bEdges) == 0 {
		return convexHull2D(verts)
	}

	// Sort outgoing lists deterministically so loop tracing is 100% reproducible.
	sort.Slice(bEdges, func(i, j int) bool {
		if bEdges[i].u != bEdges[j].u {
			return bEdges[i].u < bEdges[j].u
		}
		return bEdges[i].v < bEdges[j].v
	})
	for k := range outEdges {
		outEdges[k] = outEdges[k][:0]
	}
	for idx, de := range bEdges {
		outEdges[de.u] = append(outEdges[de.u], idx)
	}

	visited := make([]bool, len(bEdges))
	var bestLoop []int
	bestArea := -1.0
	bestPerim := -1.0

	for startIdx := 0; startIdx < len(bEdges); startIdx++ {
		if visited[startIdx] {
			continue
		}
		loop := traceDirectedLoop(startIdx, bEdges, outEdges, visited, verts)
		if len(loop) < 3 {
			continue
		}
		pts := make([][2]float64, len(loop))
		for i, vi := range loop {
			pts[i] = verts[vi]
		}
		area := math.Abs(polygonSignedArea(pts))
		perim := polygonPerimeter(pts)
		if area > bestArea+1e-9 || (math.Abs(area-bestArea) <= 1e-9 && perim > bestPerim) {
			bestArea = area
			bestPerim = perim
			bestLoop = loop
		}
	}

	if len(bestLoop) < 3 {
		return convexHull2D(verts)
	}

	out := make([][2]float64, len(bestLoop))
	for i, vi := range bestLoop {
		out[i] = verts[vi]
	}
	if polygonSignedArea(out) < 0 {
		reversePoints(out)
	}
	return out
}

func traceDirectedLoop(
	startEdge int,
	edges []directedEdge,
	outEdges map[int][]int,
	visited []bool,
	verts [][2]float64,
) []int {
	startVert := edges[startEdge].u
	curEdge := startEdge
	var loop []int

	for step := 0; step <= len(edges); step++ {
		if visited[curEdge] {
			break
		}
		visited[curEdge] = true
		u := edges[curEdge].u
		v := edges[curEdge].v
		loop = append(loop, u)
		if v == startVert {
			return loop
		}
		cands := outEdges[v]
		nextEdge := -1
		if len(cands) == 1 {
			if !visited[cands[0]] {
				nextEdge = cands[0]
			}
		} else if len(cands) > 1 {
			// Pinch/bowtie vertex: choose the rightmost turn (outer boundary).
			inX := verts[v][0] - verts[u][0]
			inY := verts[v][1] - verts[u][1]
			inAngle := math.Atan2(inY, inX)
			bestTurn := math.Inf(1)
			for _, ce := range cands {
				if visited[ce] {
					continue
				}
				w := edges[ce].v
				outAngle := math.Atan2(verts[w][1]-verts[v][1], verts[w][0]-verts[v][0])
				// Clockwise turn angle in (0, 2*pi].
				turn := math.Mod(inAngle-outAngle+4*math.Pi, 2*math.Pi)
				if turn < 1e-12 {
					turn = 2 * math.Pi
				}
				if turn < bestTurn {
					bestTurn = turn
					nextEdge = ce
				}
			}
		}
		if nextEdge < 0 {
			break
		}
		curEdge = nextEdge
	}
	return nil
}

// ResampleClosedLoop resamples a closed polygon uniformly by arc length into n
// vertices in canonical CCW orientation, with canonical start-angle alignment
// (starting at the outermost crossing of the +X ray from the perimeter-weighted
// centroid, or the boundary point with polar angle closest to 0).
func ResampleClosedLoop(poly [][2]float64, n int) [][2]float64 {
	if n <= 0 || len(poly) == 0 {
		return nil
	}
	clean := cleanClosedPoly(poly)
	if len(clean) == 0 {
		return nil
	}
	if len(clean) == 1 {
		out := make([][2]float64, n)
		for i := range out {
			out[i] = clean[0]
		}
		return out
	}

	// Ensure canonical CCW orientation.
	if len(clean) >= 3 && polygonSignedArea(clean) < 0 {
		reversePoints(clean)
	}

	// Build cumulative arc lengths around the closed loop.
	m := len(clean)
	cum := make([]float64, m+1)
	var cx, cy, totalLen float64
	for i := 0; i < m; i++ {
		j := (i + 1) % m
		segLen := dist2(clean[i], clean[j])
		cum[i+1] = cum[i] + segLen
		cx += segLen * 0.5 * (clean[i][0] + clean[j][0])
		cy += segLen * 0.5 * (clean[i][1] + clean[j][1])
		totalLen += segLen
	}
	if totalLen <= 1e-12 {
		out := make([][2]float64, n)
		for i := range out {
			out[i] = clean[0]
		}
		return out
	}
	centroid := [2]float64{cx / totalLen, cy / totalLen}

	// Canonical start-angle alignment: find the arc-length position s0 where
	// the +X ray (angle == 0) from centroid crosses the boundary farthest out.
	// If the ray misses the boundary (centroid outside a concave shape), fall
	// back to the boundary vertex with minimum |atan2(dy, dx)|.
	s0 := findCanonicalStartArcLen(clean, cum, centroid)

	out := make([][2]float64, n)
	step := totalLen / float64(n)
	for k := 0; k < n; k++ {
		s := math.Mod(s0+float64(k)*step, totalLen)
		if s < 0 {
			s += totalLen
		}
		out[k] = sampleClosedPolyAtArcLen(clean, cum, s)
	}
	return out
}

func findCanonicalStartArcLen(poly [][2]float64, cum []float64, centroid [2]float64) float64 {
	m := len(poly)
	foundRay := false
	bestRayX := math.Inf(-1)
	bestRayS := 0.0

	for i := 0; i < m; i++ {
		j := (i + 1) % m
		p0 := poly[i]
		p1 := poly[j]
		y0 := p0[1] - centroid[1]
		y1 := p1[1] - centroid[1]
		x0 := p0[0] - centroid[0]
		x1 := p1[0] - centroid[0]
		segLen := cum[i+1] - cum[i]
		if segLen <= 1e-15 {
			continue
		}

		// Segment crosses y == centroid[1]?
		if (y0 <= 0 && y1 >= 0) || (y0 >= 0 && y1 <= 0) {
			dy := y1 - y0
			var t float64
			if math.Abs(dy) <= 1e-15 {
				// Horizontal segment along y == cy: pick endpoint with larger x.
				if x1 > x0 {
					t = 1
				} else {
					t = 0
				}
			} else {
				t = -y0 / dy
			}
			if t >= -1e-12 && t <= 1+1e-12 {
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				xCross := x0 + t*(x1-x0)
				if xCross > 1e-12 && xCross > bestRayX {
					bestRayX = xCross
					bestRayS = cum[i] + t*segLen
					foundRay = true
				}
			}
		}
	}
	if foundRay {
		return bestRayS
	}

	// Fallback: point with polar angle closest to 0 (breaking ties by larger radius).
	bestAng := math.Inf(1)
	bestRad := -1.0
	bestS := 0.0
	for i := 0; i < m; i++ {
		dx := poly[i][0] - centroid[0]
		dy := poly[i][1] - centroid[1]
		ang := math.Abs(math.Atan2(dy, dx))
		rad := math.Hypot(dx, dy)
		if ang < bestAng-1e-12 || (math.Abs(ang-bestAng) <= 1e-12 && rad > bestRad) {
			bestAng = ang
			bestRad = rad
			bestS = cum[i]
		}
	}
	return bestS
}

func sampleClosedPolyAtArcLen(poly [][2]float64, cum []float64, s float64) [2]float64 {
	m := len(poly)
	// Binary search for segment i with cum[i] <= s <= cum[i+1].
	idx := sort.Search(m, func(i int) bool { return cum[i+1] >= s })
	if idx >= m {
		idx = m - 1
	}
	segLen := cum[idx+1] - cum[idx]
	j := (idx + 1) % m
	if segLen <= 1e-15 {
		return poly[idx]
	}
	t := (s - cum[idx]) / segLen
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return [2]float64{
		poly[idx][0] + t*(poly[j][0]-poly[idx][0]),
		poly[idx][1] + t*(poly[j][1]-poly[idx][1]),
	}
}

func cleanClosedPoly(poly [][2]float64) [][2]float64 {
	if len(poly) == 0 {
		return nil
	}
	out := make([][2]float64, 0, len(poly))
	for _, p := range poly {
		if len(out) == 0 || dist2(out[len(out)-1], p) > 1e-12 {
			out = append(out, p)
		}
	}
	if len(out) > 1 && dist2(out[0], out[len(out)-1]) <= 1e-12 {
		out = out[:len(out)-1]
	}
	return out
}

func convexHull2D(pts [][2]float64) [][2]float64 {
	if len(pts) <= 2 {
		out := make([][2]float64, len(pts))
		copy(out, pts)
		return out
	}
	sorted := make([][2]float64, len(pts))
	copy(sorted, pts)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i][0] != sorted[j][0] {
			return sorted[i][0] < sorted[j][0]
		}
		return sorted[i][1] < sorted[j][1]
	})

	cross := func(o, a, b [2]float64) float64 {
		return (a[0]-o[0])*(b[1]-o[1]) - (a[1]-o[1])*(b[0]-o[0])
	}

	lower := make([][2]float64, 0, len(sorted))
	for _, p := range sorted {
		for len(lower) >= 2 && cross(lower[len(lower)-2], lower[len(lower)-1], p) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}
	upper := make([][2]float64, 0, len(sorted))
	for i := len(sorted) - 1; i >= 0; i-- {
		p := sorted[i]
		for len(upper) >= 2 && cross(upper[len(upper)-2], upper[len(upper)-1], p) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}
	hull := append(lower[:len(lower)-1], upper[:len(upper)-1]...)
	return hull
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

func polygonPerimeter(poly [][2]float64) float64 {
	n := len(poly)
	if n < 2 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		sum += dist2(poly[i], poly[j])
	}
	return sum
}

func polygonScale(poly [][2]float64) float64 {
	if len(poly) == 0 {
		return 0
	}
	minX, maxX := poly[0][0], poly[0][0]
	minY, maxY := poly[0][1], poly[0][1]
	for _, p := range poly[1:] {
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
	return math.Hypot(maxX-minX, maxY-minY)
}

func reversePoints(pts [][2]float64) {
	for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
		pts[i], pts[j] = pts[j], pts[i]
	}
}

func dist2(a, b [2]float64) float64 {
	return math.Hypot(b[0]-a[0], b[1]-a[1])
}

func triSignedArea2(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

// pointInPolygon tests whether pt lies inside or on the boundary of a closed
// polygon using ray casting with boundary edge tolerance.
func pointInPolygon(pt [2]float64, poly [][2]float64) bool {
	n := len(poly)
	if n < 3 {
		return false
	}
	scale := polygonScale(poly)
	eps := 1e-9 * math.Max(1.0, scale)
	inside := false
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		a := poly[i]
		b := poly[j]
		if pointToSegmentDist(pt, a, b) <= eps {
			return true
		}
		if (a[1] > pt[1]) != (b[1] > pt[1]) {
			xInt := a[0] + (pt[1]-a[1])*(b[0]-a[0])/(b[1]-a[1])
			if pt[0] < xInt {
				inside = !inside
			}
		}
	}
	return inside
}

func pointToSegmentDist(p, a, b [2]float64) float64 {
	abx := b[0] - a[0]
	aby := b[1] - a[1]
	lenSq := abx*abx + aby*aby
	if lenSq <= 1e-24 {
		return dist2(p, a)
	}
	t := ((p[0]-a[0])*abx + (p[1]-a[1])*aby) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	proj := [2]float64{a[0] + t*abx, a[1] + t*aby}
	return dist2(p, proj)
}

func distToPolygonBoundary(pt [2]float64, poly [][2]float64) float64 {
	n := len(poly)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return dist2(pt, poly[0])
	}
	best := math.Inf(1)
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		d := pointToSegmentDist(pt, poly[i], poly[j])
		if d < best {
			best = d
		}
	}
	return best
}
