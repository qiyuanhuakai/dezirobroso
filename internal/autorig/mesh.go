package autorig

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
)

const (
	// MaxMeshVertices matches InochiTopology's hard upper bound.
	MaxMeshVertices = 4096
	// MaxMeshTriangles matches InochiTopology's hard upper bound.
	MaxMeshTriangles = 8192
)

// MeshOptions tunes alpha-contour extraction, simplification, outward padding,
// and interior Steiner point density for GenerateContourMesh.
type MeshOptions struct {
	Role            Role    // Tunes interior density when InteriorSpacing <= 0.
	AlphaThreshold  uint8   // Solid pixel threshold (default 8 when 0).
	PaddingPx       float64 // Outward dilation padding in pixels (default 3.0 when 0; negative disables padding).
	SimplifyEpsilon float64 // RDP tolerance in pixels (0 = auto from role and padding).
	InteriorSpacing float64 // Steiner lattice spacing in pixels (0 = auto from role and image size).
	MaxVertices     int     // Vertex budget capped to [3, 4096] (default 512 when 0).
	MaxTriangles    int     // Triangle budget capped to [1, 8192] (default 8192 when 0).
}

// GeneratedMesh is a normalized [0,1] triangle mesh ready for Inochi2D / pilot.InochiTopology.
// XY and UV are flat pairs in the part's cropped unit square.
// Triangles follow Inochi2D/pilot winding in Y-down image coordinates:
// cross(a, b, c) = (bx-ax)*(cy-ay) - (by-ay)*(cx-ax) < -1e-10 (CCW on screen).
type GeneratedMesh struct {
	XY             []float64 `json:"xy"`
	UV             []float64 `json:"uv"`
	Indices        []int     `json:"indices"`
	VertexCount    int       `json:"vertex_count"`
	TriangleCount  int       `json:"triangle_count"`
	ContourCount   int       `json:"contour_count,omitempty"`
	SteinerCount   int       `json:"steiner_count,omitempty"`
	IsFallbackGrid bool      `json:"is_fallback_grid,omitempty"`
}

// GenerateGridMesh builds a regular cols x rows triangle grid in [0,1]^2 matching
// pilot/inochi_grid.go and pettool.GridTopology winding.
func GenerateGridMesh(columns, rows int) (*GeneratedMesh, error) {
	if columns < 2 || rows < 2 {
		return nil, fmt.Errorf("autorig: grid mesh requires at least 2x2 vertices, got %dx%d", columns, rows)
	}
	vCount := columns * rows
	tCount := 2 * (columns - 1) * (rows - 1)
	if vCount > MaxMeshVertices || tCount > MaxMeshTriangles {
		return nil, fmt.Errorf("autorig: grid %dx%d exceeds vertex/triangle limits (%d/%d)", columns, rows, vCount, tCount)
	}
	xy := make([]float64, 0, 2*vCount)
	indices := make([]int, 0, 3*tCount)
	for y := 0; y < rows; y++ {
		v := float64(y) / float64(rows-1)
		for x := 0; x < columns; x++ {
			u := float64(x) / float64(columns-1)
			xy = append(xy, u, v)
			if x+1 < columns && y+1 < rows {
				i := y*columns + x
				indices = append(indices, i, i+columns, i+1, i+1, i+columns, i+columns+1)
			}
		}
	}
	m := &GeneratedMesh{
		XY:            xy,
		UV:            append([]float64(nil), xy...),
		Indices:       indices,
		VertexCount:   vCount,
		TriangleCount: tCount,
	}
	return m, nil
}

// ValidateMesh checks every geometric and topological invariant required by
// pilot.InochiTopology: vertex/triangle bounds, finite normalized XY/UV,
// consistent non-degenerate CCW winding, no duplicate oriented edges, and no unused vertices.
func ValidateMesh(m *GeneratedMesh) error {
	if m == nil {
		return errors.New("autorig: nil mesh")
	}
	n := len(m.XY) / 2
	if n < 3 || n > MaxMeshVertices || len(m.XY) != 2*n || len(m.UV) != 2*n {
		return fmt.Errorf("autorig: expected 3..%d XY/UV pairs, got %d", MaxMeshVertices, n)
	}
	if len(m.Indices) == 0 || len(m.Indices)%3 != 0 || len(m.Indices)/3 > MaxMeshTriangles {
		return fmt.Errorf("autorig: expected 1..%d triangles, got %d indices", MaxMeshTriangles, len(m.Indices))
	}
	if m.VertexCount != n || m.TriangleCount != len(m.Indices)/3 {
		return fmt.Errorf("autorig: mesh counts (%d verts, %d tris) out of sync with arrays", m.VertexCount, m.TriangleCount)
	}
	for _, arr := range [][]float64{m.XY, m.UV} {
		for _, v := range arr {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				return fmt.Errorf("autorig: coordinate %v outside [0,1]", v)
			}
		}
	}
	used := make([]bool, n)
	edges := make(map[[2]int]bool, len(m.Indices))
	for i := 0; i < len(m.Indices); i += 3 {
		t0, t1, t2 := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		tri := [3]int{t0, t1, t2}
		for j, v := range tri {
			if v < 0 || v >= n {
				return fmt.Errorf("autorig: triangle %d index %d outside [0,%d)", i/3, v, n)
			}
			used[v] = true
			edge := [2]int{v, tri[(j+1)%3]}
			if edges[edge] {
				return fmt.Errorf("autorig: triangle %d repeats oriented edge %v", i/3, edge)
			}
			edges[edge] = true
		}
		a, b, c := 2*t0, 2*t1, 2*t2
		areaXY := (m.XY[b]-m.XY[a])*(m.XY[c+1]-m.XY[a+1]) - (m.XY[b+1]-m.XY[a+1])*(m.XY[c]-m.XY[a])
		areaUV := (m.UV[b]-m.UV[a])*(m.UV[c+1]-m.UV[a+1]) - (m.UV[b+1]-m.UV[a+1])*(m.UV[c]-m.UV[a])
		if areaXY >= -1e-10 || math.Abs(areaUV) < 1e-10 {
			return fmt.Errorf("autorig: triangle %d has inverted/degenerate winding (areaXY=%g, areaUV=%g)", i/3, areaXY, areaUV)
		}
	}
	for i, u := range used {
		if !u {
			return fmt.Errorf("autorig: unused vertex %d", i)
		}
	}
	return nil
}

type pt2 struct {
	x, y float64
}

func cross2(a, b, c pt2) float64 {
	return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
}

func dist2(a, b pt2) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	return dx*dx + dy*dy
}

// GenerateContourMesh generates an alpha-contour constrained Delaunay triangulation
// (CDT) mesh with outward padding, RDP contour simplification, and role-tuned
// interior Steiner vertices. Falls back cleanly to a regular grid if the alpha
// silhouette is empty or degenerate.
func GenerateContourMesh(img *image.NRGBA, opts MeshOptions) (*GeneratedMesh, error) {
	if img == nil || img.Bounds().Empty() {
		return nil, errors.New("autorig: GenerateContourMesh requires a non-empty image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 3 || h < 3 {
		g, err := GenerateGridMesh(2, 2)
		if err != nil {
			return nil, err
		}
		g.IsFallbackGrid = true
		return g, nil
	}

	alphaThresh := opts.AlphaThreshold
	if alphaThresh == 0 {
		alphaThresh = 8
	}
	padPx := opts.PaddingPx
	if padPx == 0 {
		padPx = 3.0
	} else if padPx < 0 {
		padPx = 0
	}
	maxVerts := opts.MaxVertices
	if maxVerts <= 0 {
		maxVerts = 512
	}
	if maxVerts > MaxMeshVertices {
		maxVerts = MaxMeshVertices
	}
	if maxVerts < 3 {
		maxVerts = 3
	}
	maxTris := opts.MaxTriangles
	if maxTris <= 0 || maxTris > MaxMeshTriangles {
		maxTris = MaxMeshTriangles
	}

	spacing := opts.InteriorSpacing
	if spacing <= 0 {
		spacing = defaultSpacingForRole(opts.Role, w, h)
	}
	eps := opts.SimplifyEpsilon
	if eps <= 0 {
		eps = defaultEpsilonForRole(opts.Role, w, h, padPx)
	}
	if padPx > 0 && eps > 0.55*padPx {
		// Keep RDP deviation smaller than dilation radius so antialiased edges never clip.
		eps = 0.55 * padPx
	}

	// 1. Build binary alpha mask.
	mask := make([]bool, w*h)
	solidCount := 0
	for y := 0; y < h; y++ {
		rowOff := img.PixOffset(b.Min.X, b.Min.Y+y)
		for x := 0; x < w; x++ {
			if img.Pix[rowOff+4*x+3] > alphaThresh {
				mask[y*w+x] = true
				solidCount++
			}
		}
	}
	if solidCount == 0 {
		return fallbackGridForRole(opts.Role)
	}

	// 2. Outward morphological dilation (clamped to image bounds) + hole fill.
	if padPx > 0 {
		mask = dilateMaskEuclidean(mask, w, h, padPx)
	}
	mask = fillMaskHoles(mask, w, h)

	// 3. Extract outer boundary contour loops on pixel corners [0..w] x [0..h].
	rawLoops := traceOuterContours(mask, w, h)
	if len(rawLoops) == 0 {
		return fallbackGridForRole(opts.Role)
	}

	// 4. Simplify each loop with closed-loop RDP and subdivide long edges.
	polys := make([][]pt2, 0, len(rawLoops))
	for _, loop := range rawLoops {
		simplified := simplifyClosedLoopSafe(loop, eps)
		if len(simplified) < 3 {
			continue
		}
		if math.Abs(polySignedArea(simplified)) < 0.5 {
			continue
		}
		subdivided := subdivideLoop(simplified, 1.5*spacing)
		polys = append(polys, subdivided)
	}
	if len(polys) == 0 {
		return fallbackGridForRole(opts.Role)
	}

	// Try building CDT; if vertex/triangle budget is tight, coarsen spacing cleanly.
	curSpacing := spacing
	for attempt := 0; attempt < 4; attempt++ {
		mesh, ok := buildCDTMesh(polys, w, h, curSpacing, maxVerts, maxTris)
		if ok {
			if err := ValidateMesh(mesh); err == nil {
				return mesh, nil
			}
		}
		curSpacing *= 1.6
	}

	return fallbackGridForRole(opts.Role)
}

func defaultSpacingForRole(role Role, w, h int) float64 {
	dim := float64(max(w, h))
	switch role {
	case RoleFace, RoleEyeL, RoleEyeR, RoleMouth,
		RoleHairFront, RoleHairSideL, RoleHairSideR, RoleHairBack:
		return clampFloat(dim/10.0, 6.0, 48.0)
	case RoleBrowL, RoleBrowR, RoleLashL, RoleLashR, RoleTorso, RoleArmL, RoleArmR:
		return clampFloat(dim/7.0, 8.0, 64.0)
	default:
		return clampFloat(dim/5.0, 10.0, 80.0)
	}
}

func defaultEpsilonForRole(role Role, w, h int, padPx float64) float64 {
	dim := float64(max(w, h))
	base := clampFloat(dim*0.015, 0.75, 4.0)
	switch role {
	case RoleFace, RoleEyeL, RoleEyeR, RoleMouth:
		base = clampFloat(dim*0.012, 0.6, 2.5)
	case RoleHairFront, RoleHairSideL, RoleHairSideR, RoleHairBack:
		base = clampFloat(dim*0.015, 0.8, 3.0)
	}
	if padPx > 0 && base > 0.5*padPx {
		base = 0.5 * padPx
	}
	return base
}

func fallbackGridForRole(role Role) (*GeneratedMesh, error) {
	cols, rows := 4, 4
	switch role {
	case RoleFace, RoleHairFront, RoleHairBack, RoleHairSideL, RoleHairSideR:
		cols, rows = 6, 6
	case RoleEyeL, RoleEyeR, RoleMouth:
		cols, rows = 5, 4
	case RoleIrisL, RoleIrisR, RoleNose, RoleBlush:
		cols, rows = 3, 3
	}
	g, err := GenerateGridMesh(cols, rows)
	if err != nil {
		return nil, err
	}
	g.IsFallbackGrid = true
	return g, nil
}

// dilateMaskEuclidean performs an exact O(w*h) Euclidean dilation of radius r
// using the Felzenszwalb-Huttenlocher 1D squared distance transform.
func dilateMaskEuclidean(mask []bool, w, h int, radius float64) []bool {
	const inf = 1e20
	r2 := radius * radius
	dt := make([]float64, w*h)
	for i, solid := range mask {
		if solid {
			dt[i] = 0
		} else {
			dt[i] = inf
		}
	}

	// Transform along rows (X).
	n := max(w, h)
	f := make([]float64, n)
	d := make([]float64, n)
	v := make([]int, n)
	z := make([]float64, n+1)

	for y := 0; y < h; y++ {
		off := y * w
		copy(f[:w], dt[off:off+w])
		dt1D(f[:w], d[:w], v[:w], z[:w+1])
		copy(dt[off:off+w], d[:w])
	}
	// Transform along columns (Y).
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			f[y] = dt[y*w+x]
		}
		dt1D(f[:h], d[:h], v[:h], z[:h+1])
		for y := 0; y < h; y++ {
			dt[y*w+x] = d[y]
		}
	}

	out := make([]bool, w*h)
	for i, distSq := range dt {
		if distSq <= r2+1e-9 {
			out[i] = true
		}
	}
	return out
}

func dt1D(f, d []float64, v []int, z []float64) {
	n := len(f)
	k := 0
	v[0] = 0
	z[0] = -1e20
	z[1] = 1e20
	for q := 1; q < n; q++ {
		fq := f[q]
		if fq >= 1e19 {
			continue
		}
		for {
			r := v[k]
			fr := f[r]
			if fr >= 1e19 {
				v[k] = q
				break
			}
			s := ((fq + float64(q*q)) - (fr + float64(r*r))) / float64(2*(q-r))
			if s <= z[k] {
				if k == 0 {
					v[0] = q
					break
				}
				k--
				continue
			}
			k++
			v[k] = q
			z[k] = s
			z[k+1] = 1e20
			break
		}
	}
	k = 0
	for q := 0; q < n; q++ {
		for z[k+1] < float64(q) {
			k++
		}
		r := v[k]
		if f[r] >= 1e19 {
			d[q] = 1e20
		} else {
			diff := float64(q - r)
			d[q] = diff*diff + f[r]
		}
	}
}

// fillMaskHoles fills any enclosed interior transparent cavities so every solid
// island produces a single simple outer silhouette loop.
func fillMaskHoles(mask []bool, w, h int) []bool {
	pw, ph := w+2, h+2
	outside := make([]bool, pw*ph)
	queue := make([]int, 0, pw*2+ph*2)
	push := func(px, py int) {
		idx := py*pw + px
		if outside[idx] {
			return
		}
		if px >= 1 && px <= w && py >= 1 && py <= h && mask[(py-1)*w+(px-1)] {
			return
		}
		outside[idx] = true
		queue = append(queue, idx)
	}
	push(0, 0)
	for head := 0; head < len(queue); head++ {
		idx := queue[head]
		px, py := idx%pw, idx/pw
		if px > 0 {
			push(px-1, py)
		}
		if px+1 < pw {
			push(px+1, py)
		}
		if py > 0 {
			push(px, py-1)
		}
		if py+1 < ph {
			push(px, py+1)
		}
	}
	out := make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out[y*w+x] = !outside[(y+1)*pw+(x+1)]
		}
	}
	return out
}

type gridEdge struct {
	ax, ay int
	bx, by int
	dir    int // 0=E, 1=S, 2=W, 3=N
	used   bool
}

// traceOuterContours extracts closed, collinear-merged outer boundary polygons
// from a hole-filled binary mask on pixel corners [0..w] x [0..h].
func traceOuterContours(mask []bool, w, h int) [][]pt2 {
	at := func(x, y int) bool {
		if x < 0 || y < 0 || x >= w || y >= h {
			return false
		}
		return mask[y*w+x]
	}

	var edges []gridEdge
	outByVert := make(map[[2]int][]int)
	addEdge := func(ax, ay, bx, by, dir int) {
		idx := len(edges)
		edges = append(edges, gridEdge{ax: ax, ay: ay, bx: bx, by: by, dir: dir})
		k := [2]int{ax, ay}
		outByVert[k] = append(outByVert[k], idx)
	}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if !at(x, y) {
				continue
			}
			if !at(x, y-1) {
				addEdge(x, y, x+1, y, 0) // East
			}
			if !at(x+1, y) {
				addEdge(x+1, y, x+1, y+1, 1) // South
			}
			if !at(x, y+1) {
				addEdge(x+1, y+1, x, y+1, 2) // West
			}
			if !at(x-1, y) {
				addEdge(x, y+1, x, y, 3) // North
			}
		}
	}

	var loops [][]pt2
	for i := range edges {
		if edges[i].used {
			continue
		}
		var raw []pt2
		curIdx := i
		startX, startY := edges[i].ax, edges[i].ay
		for steps := 0; steps <= len(edges); steps++ {
			e := &edges[curIdx]
			if e.used {
				break
			}
			e.used = true
			raw = append(raw, pt2{float64(e.ax), float64(e.ay)})
			nx, ny := e.bx, e.by
			if nx == startX && ny == startY {
				break
			}
			cands := outByVert[[2]int{nx, ny}]
			nextIdx := -1
			// Prefer rightmost turn (CW in Y-down, keeping solid to the right) at saddles.
			preferred := [4]int{(e.dir + 1) % 4, e.dir, (e.dir + 3) % 4, (e.dir + 2) % 4}
			for _, wantDir := range preferred {
				for _, ci := range cands {
					if !edges[ci].used && edges[ci].dir == wantDir {
						nextIdx = ci
						break
					}
				}
				if nextIdx >= 0 {
					break
				}
			}
			if nextIdx < 0 {
				break
			}
			curIdx = nextIdx
		}
		merged := removeCollinearLoop(raw)
		if len(merged) >= 3 && polySignedArea(merged) > 0 {
			loops = append(loops, merged)
		}
	}
	return loops
}

func removeCollinearLoop(pts []pt2) []pt2 {
	if len(pts) < 3 {
		return pts
	}
	out := make([]pt2, 0, len(pts))
	n := len(pts)
	for i := 0; i < n; i++ {
		prev := pts[(i-1+n)%n]
		cur := pts[i]
		next := pts[(i+1)%n]
		if math.Abs(cross2(prev, cur, next)) > 1e-9 {
			out = append(out, cur)
		}
	}
	return out
}

func polySignedArea(poly []pt2) float64 {
	if len(poly) < 3 {
		return 0
	}
	sum := 0.0
	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		sum += a.x*b.y - b.x*a.y
	}
	return 0.5 * sum
}

func simplifyClosedLoopSafe(loop []pt2, eps float64) []pt2 {
	if len(loop) <= 4 || eps <= 0 {
		return append([]pt2(nil), loop...)
	}
	curEps := eps
	for attempt := 0; attempt < 5; attempt++ {
		cand := rdpClosedLoop(loop, curEps)
		cand = removeCollinearLoop(cand)
		if len(cand) >= 3 && polySignedArea(cand) > 0.5 && !polygonSelfIntersects(cand) {
			return cand
		}
		curEps *= 0.5
	}
	return append([]pt2(nil), loop...)
}

func rdpClosedLoop(loop []pt2, eps float64) []pt2 {
	n := len(loop)
	if n <= 3 {
		return append([]pt2(nil), loop...)
	}
	// Split at the farthest pair of vertices for symmetric closed-loop RDP.
	i0, i1 := 0, n/2
	bestD := -1.0
	for i := 0; i < n; i++ {
		d := dist2(loop[0], loop[i])
		if d > bestD {
			bestD = d
			i1 = i
		}
	}
	bestD = -1.0
	for i := 0; i < n; i++ {
		d := dist2(loop[i1], loop[i])
		if d > bestD {
			bestD = d
			i0 = i
		}
	}
	if i0 == i1 {
		return append([]pt2(nil), loop...)
	}
	if i0 > i1 {
		i0, i1 = i1, i0
	}
	chainA := append([]pt2(nil), loop[i0:i1+1]...)
	chainB := make([]pt2, 0, n-(i1-i0)+1)
	chainB = append(chainB, loop[i1:]...)
	chainB = append(chainB, loop[:i0+1]...)

	simA := rdpOpen(chainA, eps)
	simB := rdpOpen(chainB, eps)

	out := make([]pt2, 0, len(simA)+len(simB)-2)
	out = append(out, simA[:len(simA)-1]...)
	out = append(out, simB[:len(simB)-1]...)
	return out
}

func rdpOpen(pts []pt2, eps float64) []pt2 {
	if len(pts) <= 2 {
		return append([]pt2(nil), pts...)
	}
	a, b := pts[0], pts[len(pts)-1]
	maxDist := -1.0
	maxIdx := 0
	for i := 1; i < len(pts)-1; i++ {
		d := pointSegmentDist(pts[i], a, b)
		if d > maxDist {
			maxDist = d
			maxIdx = i
		}
	}
	if maxDist > eps {
		left := rdpOpen(pts[:maxIdx+1], eps)
		right := rdpOpen(pts[maxIdx:], eps)
		out := make([]pt2, 0, len(left)+len(right)-1)
		out = append(out, left[:len(left)-1]...)
		out = append(out, right...)
		return out
	}
	return []pt2{a, b}
}

func pointSegmentDist(p, a, b pt2) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	len2 := dx*dx + dy*dy
	if len2 < 1e-18 {
		return math.Hypot(p.x-a.x, p.y-a.y)
	}
	t := ((p.x-a.x)*dx + (p.y-a.y)*dy) / len2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	proj := pt2{a.x + t*dx, a.y + t*dy}
	return math.Hypot(p.x-proj.x, p.y-proj.y)
}

func subdivideLoop(poly []pt2, maxEdge float64) []pt2 {
	if maxEdge <= 0 {
		return poly
	}
	out := make([]pt2, 0, len(poly))
	n := len(poly)
	for i := 0; i < n; i++ {
		a := poly[i]
		b := poly[(i+1)%n]
		out = append(out, a)
		length := math.Hypot(b.x-a.x, b.y-a.y)
		if length > maxEdge {
			steps := int(math.Ceil(length / maxEdge))
			for s := 1; s < steps; s++ {
				t := float64(s) / float64(steps)
				out = append(out, pt2{a.x + t*(b.x-a.x), a.y + t*(b.y-a.y)})
			}
		}
	}
	return out
}

func polygonSelfIntersects(poly []pt2) bool {
	n := len(poly)
	for i := 0; i < n; i++ {
		a, b := poly[i], poly[(i+1)%n]
		for j := i + 2; j < n; j++ {
			if i == 0 && j == n-1 {
				continue
			}
			c, d := poly[j], poly[(j+1)%n]
			if segmentsIntersectInclusive(a, b, c, d) {
				return true
			}
		}
	}
	return false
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

func pointInPolygon(p pt2, poly []pt2) bool {
	inside := false
	n := len(poly)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		pi, pj := poly[i], poly[j]
		if (pi.y > p.y) != (pj.y > p.y) {
			xInt := (pj.x-pi.x)*(p.y-pi.y)/(pj.y-pi.y) + pi.x
			if p.x < xInt {
				inside = !inside
			}
		}
	}
	return inside
}

func pointInAnyPolygon(p pt2, polys [][]pt2) bool {
	for _, poly := range polys {
		if pointInPolygon(p, poly) {
			return true
		}
	}
	return false
}

func minDistToPolys(p pt2, polys [][]pt2) float64 {
	best := math.Inf(1)
	for _, poly := range polys {
		n := len(poly)
		for i := 0; i < n; i++ {
			d := pointSegmentDist(p, poly[i], poly[(i+1)%n])
			if d < best {
				best = d
			}
		}
	}
	return best
}

func buildCDTMesh(polys [][]pt2, w, h int, spacing float64, maxVerts, maxTris int) (*GeneratedMesh, bool) {
	invW := 1.0 / float64(w)
	invH := 1.0 / float64(h)

	// Normalize polygon vertices to [0,1]^2 and deduplicate vertices.
	var verts []pt2
	addVert := func(p pt2) int {
		p.x = clampFloat(p.x, 0, 1)
		p.y = clampFloat(p.y, 0, 1)
		for i, existing := range verts {
			if dist2(existing, p) < 1e-12 {
				return i
			}
		}
		verts = append(verts, p)
		return len(verts) - 1
	}

	normPolys := make([][]pt2, 0, len(polys))
	var constrainedEdges [][2]int

	for _, poly := range polys {
		npoly := make([]pt2, len(poly))
		idxRing := make([]int, len(poly))
		for i, p := range poly {
			np := pt2{clampFloat(p.x*invW, 0, 1), clampFloat(p.y*invH, 0, 1)}
			npoly[i] = np
			idxRing[i] = addVert(np)
		}
		normPolys = append(normPolys, npoly)
		for i := range idxRing {
			u := idxRing[i]
			v := idxRing[(i+1)%len(idxRing)]
			if u != v {
				constrainedEdges = append(constrainedEdges, [2]int{u, v})
			}
		}
	}

	contourCount := len(verts)
	if contourCount < 3 || contourCount > maxVerts {
		return nil, false
	}

	// Generate staggered hexagonal Steiner points inside polygons in pixel space.
	var steiner []pt2
	minX, minY := float64(w), float64(h)
	maxX, maxY := 0.0, 0.0
	for _, poly := range polys {
		for _, p := range poly {
			if p.x < minX {
				minX = p.x
			}
			if p.y < minY {
				minY = p.y
			}
			if p.x > maxX {
				maxX = p.x
			}
			if p.y > maxY {
				maxY = p.y
			}
		}
	}

	dy := spacing * math.Sqrt(3) * 0.5
	if dy < 2.0 {
		dy = 2.0
	}
	clearance := 0.42 * spacing
	row := 0
	for y := minY + dy*0.5; y < maxY; y += dy {
		xStart := minX + spacing*0.5
		if row%2 == 1 {
			xStart += spacing * 0.5
		}
		for x := xStart; x < maxX; x += spacing {
			p := pt2{x, y}
			if pointInAnyPolygon(p, polys) && minDistToPolys(p, polys) >= clearance {
				steiner = append(steiner, pt2{clampFloat(x*invW, 0, 1), clampFloat(y*invH, 0, 1)})
			}
		}
		row++
	}

	// Respect MaxVertices budget deterministically.
	avail := maxVerts - contourCount
	if len(steiner) > avail && avail > 0 {
		thinned := make([]pt2, 0, avail)
		step := float64(len(steiner)) / float64(avail)
		for i := 0; i < avail; i++ {
			idx := int(float64(i) * step)
			if idx >= len(steiner) {
				idx = len(steiner) - 1
			}
			thinned = append(thinned, steiner[idx])
		}
		steiner = thinned
	} else if avail <= 0 {
		steiner = nil
	}

	for _, sp := range steiner {
		addVert(sp)
	}

	// Bowyer-Watson Delaunay triangulation.
	tris := bowyerWatson(verts)
	if len(tris) == 0 {
		return nil, false
	}

	// Recover any missing constrained boundary edges.
	tris = recoverConstrainedEdges(verts, tris, constrainedEdges)

	// Filter to interior triangles & orient consistently to Inochi2D/pilot winding (cross < -1e-10).
	kept := make([][3]int, 0, len(tris))
	edgeUsed := make(map[[2]int]bool, len(tris)*3)
	for _, t := range tris {
		a, b, c := verts[t[0]], verts[t[1]], verts[t[2]]
		mid := pt2{(a.x + b.x + c.x) / 3.0, (a.y + b.y + c.y) / 3.0}
		if !pointInAnyPolygon(mid, normPolys) {
			continue
		}
		area := cross2(a, b, c)
		if math.Abs(area) < 1e-9 {
			continue
		}
		if area > 0 {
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

	if len(kept) == 0 || len(kept) > maxTris {
		return nil, false
	}

	// Compact unused vertices.
	remap := make([]int, len(verts))
	for i := range remap {
		remap[i] = -1
	}
	var finalVerts []pt2
	finalContour := 0
	finalSteiner := 0
	for _, t := range kept {
		for _, v := range t {
			if remap[v] == -1 {
				remap[v] = len(finalVerts)
				finalVerts = append(finalVerts, verts[v])
				if v < contourCount {
					finalContour++
				} else {
					finalSteiner++
				}
			}
		}
	}

	if len(finalVerts) < 3 || len(finalVerts) > maxVerts {
		return nil, false
	}

	xy := make([]float64, 0, 2*len(finalVerts))
	for _, p := range finalVerts {
		xy = append(xy, p.x, p.y)
	}
	indices := make([]int, 0, 3*len(kept))
	for _, t := range kept {
		indices = append(indices, remap[t[0]], remap[t[1]], remap[t[2]])
	}

	return &GeneratedMesh{
		XY:            xy,
		UV:            append([]float64(nil), xy...),
		Indices:       indices,
		VertexCount:   len(finalVerts),
		TriangleCount: len(kept),
		ContourCount:  finalContour,
		SteinerCount:  finalSteiner,
	}, true
}

type bwTri struct {
	a, b, c int // always oriented with cross2(a, b, c) > 0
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

		// Boundary edges of the cavity appear exactly once among bad triangles.
		// Track insertion order for 100% deterministic triangulation output.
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

// recoverConstrainedEdges ensures every polygon boundary edge (u, v) is present
// in the triangulation by re-triangulating the two halves of any crossing cavity.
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

		// Find all triangles strictly intersecting segment (u, v).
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

		// Extract the ordered cavity boundary around crossing triangles.
		boundary := extractCavityBoundary(crossing)
		if len(boundary) < 4 {
			continue
		}
		iu := slices.Index(boundary, u)
		iv := slices.Index(boundary, v)
		if iu < 0 || iv < 0 {
			continue
		}

		// Split boundary into two closed rings sharing edge (u, v).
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
	// Ensure positive signed area for ear clipping.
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
