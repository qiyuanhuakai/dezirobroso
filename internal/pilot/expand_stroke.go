package pilot

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	expandRoundSteps       = 24
	maxDissolveSegments    = 3000
	expandMinContourArea   = 1e-5
	expandCollinearSnapEps = 1e-5
)

// ExpandStrokePath converts a uniform-width vector stroke (including open/closed
// subpaths, caps, joins, and dash patterns) into clean closed SVG outline contours
// ("M ... L ... Z") suitable for BooleanPath, fill, and clipping.
func ExpandStrokePath(pathData string, width float32, capStyle, joinStyle string, dash []float32) (string, error) {
	if math.IsNaN(float64(width)) || math.IsInf(float64(width), 0) || width <= 0 || width > MaxStrokeWidth {
		return "", fmt.Errorf("expand stroke width must be in (0, %d]", MaxStrokeWidth)
	}
	if err := ValidateStrokeStyle(capStyle, joinStyle, dash); err != nil {
		return "", err
	}
	segments, err := parseContours(pathData, true)
	if err != nil {
		return "", err
	}
	if capStyle == "" {
		capStyle = StrokeCapRound
	}
	if joinStyle == "" {
		joinStyle = StrokeJoinRound
	}

	subpaths := flattenStrokeSubpaths(segments)
	if len(dash) > 0 {
		subpaths = dashSubpaths(subpaths, dash)
	}

	radius := float64(width) * 0.5
	var rawContours [][]vec2
	for _, sp := range subpaths {
		contours, err := expandOneStrokeSubpath(sp, radius, capStyle, joinStyle)
		if err != nil {
			return "", err
		}
		rawContours = append(rawContours, contours...)
	}
	if len(rawContours) == 0 {
		return "", fmt.Errorf("stroke produced no outline contours")
	}

	resolved := dissolveOrKeepContours(rawContours)
	if len(resolved) == 0 {
		resolved = rawContours
	}
	return formatClosedContours(resolved)
}

// ExpandPressureStrokePath converts a variable-width PressureStroke (round or flat nib,
// polyline or cubic) into clean closed SVG outline contours ("M ... L ... Z")
// suitable for BooleanPath, fill, and clipping.
func ExpandPressureStrokePath(stroke *PressureStroke) (string, error) {
	if stroke == nil {
		return "", fmt.Errorf("pressure stroke is nil")
	}
	raw, err := stroke.outline()
	if err != nil {
		return "", err
	}
	if raw == "M 0 0 Z" {
		return raw, nil
	}
	contours, err := flattenClosedContoursFloat(raw)
	if err != nil {
		return "", err
	}
	if len(contours) == 0 {
		return raw, nil
	}
	resolved := dissolveOrKeepContours(contours)
	if len(resolved) == 0 {
		return raw, nil
	}
	return formatClosedContours(resolved)
}

func expandOneStrokeSubpath(sp strokeSubpath, radius float64, capStyle, joinStyle string) ([][]vec2, error) {
	pts := dedupSubpathPoints(sp.pts, sp.closed)
	if len(pts) == 0 {
		return nil, nil
	}
	if len(pts) == 1 || (sp.closed && len(pts) < 3) {
		p := pts[0]
		switch capStyle {
		case StrokeCapRound:
			return [][]vec2{makeCircleContour(p, radius, expandRoundSteps)}, nil
		case StrokeCapSquare:
			return [][]vec2{{
				{p.x - radius, p.y - radius},
				{p.x + radius, p.y - radius},
				{p.x + radius, p.y + radius},
				{p.x - radius, p.y + radius},
			}}, nil
		default:
			return nil, nil
		}
	}

	if sp.closed {
		outerPP, okOuter, err := offsetClosedContour(pts, radius, joinStyle)
		if err != nil {
			return nil, err
		}
		if !okOuter || len(outerPP) < 3 {
			return nil, nil
		}
		outer := pathPointsToVec2(outerPP)
		if vec2SignedArea(outer) < 0 {
			slices.Reverse(outer)
		}
		result := [][]vec2{outer}
		innerPP, okInner, err := offsetClosedContour(pts, -radius, joinStyle)
		if err != nil {
			return nil, err
		}
		if okInner && len(innerPP) >= 3 {
			inner := pathPointsToVec2(innerPP)
			// Hole must have opposite (negative/CCW in Y-down) winding for nonzero fill.
			if vec2SignedArea(inner) > 0 {
				slices.Reverse(inner)
			}
			result = append(result, inner)
		}
		return result, nil
	}

	// Open subpath: build left side forward + end cap + right side backward + start cap.
	leftPP, err := offsetOpenContour(pts, radius, joinStyle)
	if err != nil {
		return nil, err
	}
	revPts := slices.Clone(pts)
	slices.Reverse(revPts)
	rightPP, err := offsetOpenContour(revPts, radius, joinStyle)
	if err != nil {
		return nil, err
	}
	if len(leftPP) < 2 || len(rightPP) < 2 {
		return nil, nil
	}

	left := pathPointsToVec2(leftPP)
	right := pathPointsToVec2(rightPP)

	firstDir := unitDirVec2(pts[0], pts[1])
	lastDir := unitDirVec2(pts[len(pts)-2], pts[len(pts)-1])
	startPt := pts[0]
	endPt := pts[len(pts)-1]

	var ring []vec2
	pushRing := func(v vec2) {
		if len(ring) == 0 || distVec2(ring[len(ring)-1], v) > 1e-5 {
			ring = append(ring, v)
		}
	}

	// Left side forward (optionally shifted for square caps at ends).
	switch capStyle {
	case StrokeCapSquare:
		// Start extension will be emitted by start cap; push shifted left start.
		pushRing(left[0].sub(firstDir.mul(radius)))
		for _, v := range left[1 : len(left)-1] {
			pushRing(v)
		}
		pushRing(left[len(left)-1].add(lastDir.mul(radius)))
		// End square cap connects to shifted right[0].
		pushRing(right[0].add(lastDir.mul(radius)))
		for _, v := range right[1 : len(right)-1] {
			pushRing(v)
		}
		pushRing(right[len(right)-1].sub(firstDir.mul(radius)))
	case StrokeCapRound:
		for _, v := range left {
			pushRing(v)
		}
		// Semicircular end cap around endPt from left[end] -> right[0] sweeping CW (+pi in Y-down).
		appendCapArc(&ring, endPt, left[len(left)-1], right[0], radius)
		for _, v := range right {
			pushRing(v)
		}
		// Semicircular start cap around startPt from right[end] -> left[0] sweeping CW (+pi in Y-down).
		appendCapArc(&ring, startPt, right[len(right)-1], left[0], radius)
	default: // StrokeCapButt
		for _, v := range left {
			pushRing(v)
		}
		for _, v := range right {
			pushRing(v)
		}
	}

	if len(ring) > 1 && distVec2(ring[len(ring)-1], ring[0]) <= 1e-5 {
		ring = ring[:len(ring)-1]
	}
	if len(ring) < 3 || math.Abs(vec2SignedArea(ring)) <= expandMinContourArea {
		return nil, nil
	}
	return [][]vec2{ring}, nil
}

func appendCapArc(ring *[]vec2, center, from, to vec2, radius float64) {
	a1 := math.Atan2(from.y-center.y, from.x-center.x)
	a2 := math.Atan2(to.y-center.y, to.x-center.x)
	da := a2 - a1
	// Sweep forward in CW (+angle in Y-down) by ~pi.
	for da <= 0 {
		da += 2 * math.Pi
	}
	if da > 1.5*math.Pi {
		da -= 2 * math.Pi
	}
	steps := max(6, expandRoundSteps/2)
	for i := 1; i < steps; i++ {
		ang := a1 + da*float64(i)/float64(steps)
		pt := vec2{center.x + radius*math.Cos(ang), center.y + radius*math.Sin(ang)}
		if len(*ring) == 0 || distVec2((*ring)[len(*ring)-1], pt) > 1e-5 {
			*ring = append(*ring, pt)
		}
	}
}

func makeCircleContour(center vec2, radius float64, steps int) []vec2 {
	out := make([]vec2, steps)
	for i := range steps {
		ang := 2 * math.Pi * float64(i) / float64(steps)
		out[i] = vec2{center.x + radius*math.Cos(ang), center.y + radius*math.Sin(ang)}
	}
	return out
}

func unitDirVec2(a, b vec2) vec2 {
	d := b.sub(a)
	l := math.Hypot(d.x, d.y)
	if l <= 1e-9 {
		return vec2{1, 0}
	}
	return d.mul(1.0 / l)
}

func pathPointsToVec2(pts []PathPoint) []vec2 {
	out := make([]vec2, len(pts))
	for i, p := range pts {
		out[i] = vec2{float64(p.X), float64(p.Y)}
	}
	return out
}

// dissolveOrKeepContours merges overlapping/self-intersecting nonzero contours into
// clean simple outer and hole contours using planar arrangement decomposition.
func dissolveOrKeepContours(contours [][]vec2) [][]vec2 {
	var segs []boolSeg
	for _, c := range contours {
		if len(c) < 3 {
			continue
		}
		for i := range c {
			s := makeBoolSeg(c[i], c[(i+1)%len(c)])
			if distVec2(s.a, s.b) > 1e-7 {
				segs = append(segs, s)
			}
		}
	}
	if len(segs) == 0 || len(segs) > maxDissolveSegments {
		return contours
	}

	const splitEps = 1e-6
	splits := make([][]float64, len(segs))
	hasSplit := false
	for i := range segs {
		for j := i + 1; j < len(segs); j++ {
			t1, t2 := segSplitParams(segs[i], segs[j], splitEps)
			if len(t1) > 0 {
				splits[i] = append(splits[i], t1...)
				hasSplit = true
			}
			if len(t2) > 0 {
				splits[j] = append(splits[j], t2...)
				hasSplit = true
			}
		}
	}
	// Fast path: if no edges intersect and we only have 1 contour (or 2 nested donut contours),
	// keep directly without running face-classification.
	if !hasSplit && len(contours) <= 2 {
		return contours
	}

	vp := newVertexPool(expandCollinearSnapEps)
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

	edgeSegs := make([]boolSeg, len(atomicEdges))
	for i, e := range atomicEdges {
		edgeSegs[i] = makeBoolSeg(vp.pts[e.u], vp.pts[e.v])
	}

	type dirEdge struct{ u, v int }
	var kept []dirEdge
	for i, e := range atomicEdges {
		es := edgeSegs[i]
		p, q := es.a, es.b
		d := q.sub(p)
		L := math.Hypot(d.x, d.y)
		if L <= 1e-6 {
			continue
		}
		mid := vec2{0.5 * (p.x + q.x), 0.5 * (p.y + q.y)}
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
		inLeft := pointInContoursNonZero(mid.add(n.mul(probe)), contours)
		inRight := pointInContoursNonZero(mid.sub(n.mul(probe)), contours)
		if inLeft == inRight {
			continue
		}
		if inLeft {
			kept = append(kept, dirEdge{e.u, e.v})
		} else {
			kept = append(kept, dirEdge{e.v, e.u})
		}
	}
	if len(kept) == 0 {
		return nil
	}

	outAdj := make(map[int][]int, len(kept))
	for i, e := range kept {
		outAdj[e.u] = append(outAdj[e.u], i)
	}
	used := make([]bool, len(kept))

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

	var result [][]vec2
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
		if len(loop) >= 3 && math.Abs(vec2SignedArea(loop)) > expandMinContourArea {
			result = append(result, loop)
		}
	}

	sort.Slice(result, func(i, j int) bool {
		ai := math.Abs(vec2SignedArea(result[i]))
		aj := math.Abs(vec2SignedArea(result[j]))
		if math.Abs(ai-aj) > 1e-4 {
			return ai > aj
		}
		pi, pj := result[i][0], result[j][0]
		if pi.y != pj.y {
			return pi.y < pj.y
		}
		return pi.x < pj.x
	})
	return result
}

func formatClosedContours(contours [][]vec2) (string, error) {
	var out strings.Builder
	for ci, contour := range contours {
		if len(contour) < 3 {
			continue
		}
		if ci > 0 && out.Len() > 0 {
			out.WriteByte(' ')
		}
		for i, p := range contour {
			if !validPathPoint(p.x, p.y) {
				return "", fmt.Errorf("expanded stroke coordinates exceed ±%d px", PathCoordinateLimit)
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
	if out.Len() == 0 {
		return "", fmt.Errorf("expanded stroke produced empty path")
	}
	return out.String(), nil
}
