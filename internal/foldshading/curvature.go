package foldshading

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// CurvatureMetrics summarizes rigid-invariant bending deformation for a single
// mesh keyform relative to its rest geometry.
type CurvatureMetrics struct {
	VertexCurvature []float64
	MeanCurvature   float64
	P90Curvature    float64
	MaxCurvature    float64
	FoldIntensity   float64    // 0..1
	SignedBend      float64    // -1..1
	TangentShift    [2]float64 // tangential slide vector in px
}

type edgeKey struct {
	a, b int
}

// ComputeFoldCurvature computes rigid-body-invariant edge compression, 1-ring
// Laplacian bending delta, signed bending polarity, and tangential slide vector
// between restVerts and deformedVerts.
func ComputeFoldCurvature(restVerts [][2]float64, tris [][3]int, deformedVerts [][2]float64, sensitivity float64) (*CurvatureMetrics, error) {
	n := len(restVerts)
	if n == 0 {
		return nil, errors.New("foldshading: restVerts is empty")
	}
	if len(deformedVerts) != n {
		return nil, fmt.Errorf("foldshading: vertex count mismatch (rest=%d, deformed=%d)", n, len(deformedVerts))
	}
	if math.IsNaN(sensitivity) || math.IsInf(sensitivity, 0) || sensitivity < 0 {
		return nil, fmt.Errorf("foldshading: invalid sensitivity %v", sensitivity)
	}
	if sensitivity == 0 {
		sensitivity = 1.0
	}

	for i := 0; i < n; i++ {
		if !isFinite2(restVerts[i]) {
			return nil, fmt.Errorf("foldshading: non-finite rest vertex at index %d", i)
		}
		if !isFinite2(deformedVerts[i]) {
			return nil, fmt.Errorf("foldshading: non-finite deformed vertex at index %d", i)
		}
	}

	// Build deduplicated undirected 1-ring adjacency from triangles.
	edgeSet := make(map[edgeKey]struct{}, len(tris)*2)
	neighbors := make([][]int, n)
	addEdge := func(u, v int) {
		if u == v {
			return
		}
		if u > v {
			u, v = v, u
		}
		k := edgeKey{a: u, b: v}
		if _, exists := edgeSet[k]; exists {
			return
		}
		edgeSet[k] = struct{}{}
		neighbors[u] = append(neighbors[u], v)
		neighbors[v] = append(neighbors[v], u)
	}

	for ti, t := range tris {
		for _, idx := range t {
			if idx < 0 || idx >= n {
				return nil, fmt.Errorf("foldshading: triangle %d vertex index %d out of range [0,%d)", ti, idx, n)
			}
		}
		addEdge(t[0], t[1])
		addEdge(t[1], t[2])
		addEdge(t[2], t[0])
	}

	metrics := &CurvatureMetrics{
		VertexCurvature: make([]float64, n),
	}

	if len(edgeSet) == 0 {
		return metrics, nil
	}

	var edgeLenSum float64
	var validEdgeCount int
	for e := range edgeSet {
		l := dist2(restVerts[e.a], restVerts[e.b])
		if l > 1e-12 {
			edgeLenSum += l
			validEdgeCount++
		}
	}
	if validEdgeCount == 0 {
		return metrics, nil
	}
	meanEdge := edgeLenSum / float64(validEdgeCount)

	// Best-fit 2D rigid alignment (Kabsch/Procrustes): deformed ~= R * rest + t.
	cRest := centroid(restVerts)
	cDef := centroid(deformedVerts)

	centeredRest := make([][2]float64, n)
	centeredDef := make([][2]float64, n)
	var dotSum, crossSum float64
	for i := 0; i < n; i++ {
		p := [2]float64{restVerts[i][0] - cRest[0], restVerts[i][1] - cRest[1]}
		q := [2]float64{deformedVerts[i][0] - cDef[0], deformedVerts[i][1] - cDef[1]}
		centeredRest[i] = p
		centeredDef[i] = q
		dotSum += p[0]*q[0] + p[1]*q[1]
		crossSum += p[0]*q[1] - p[1]*q[0]
	}

	cosT, sinT := 1.0, 0.0
	if norm := math.Hypot(dotSum, crossSum); norm > 1e-12 {
		cosT = dotSum / norm
		sinT = crossSum / norm
	}
	rotate := func(v [2]float64) [2]float64 {
		return [2]float64{
			cosT*v[0] - sinT*v[1],
			sinT*v[0] + cosT*v[1],
		}
	}

	// Per-vertex rigid-invariant curvature: edge compression + 1-ring Laplacian delta.
	var curvSum float64
	for v := 0; v < n; v++ {
		nbrs := neighbors[v]
		if len(nbrs) == 0 {
			continue
		}

		var compSum float64
		var compCount int
		var lapRest, lapDef [2]float64

		for _, u := range nbrs {
			dr := [2]float64{restVerts[u][0] - restVerts[v][0], restVerts[u][1] - restVerts[v][1]}
			dd := [2]float64{deformedVerts[u][0] - deformedVerts[v][0], deformedVerts[u][1] - deformedVerts[v][1]}
			lapRest[0] += dr[0]
			lapRest[1] += dr[1]
			lapDef[0] += dd[0]
			lapDef[1] += dd[1]

			lenRest := math.Hypot(dr[0], dr[1])
			if lenRest > 1e-12 {
				lenDef := math.Hypot(dd[0], dd[1])
				comp := 1.0 - lenDef/lenRest
				if comp > 0 {
					compSum += comp
				}
				compCount++
			}
		}

		invDeg := 1.0 / float64(len(nbrs))
		lapRest[0] *= invDeg
		lapRest[1] *= invDeg
		lapDef[0] *= invDeg
		lapDef[1] *= invDeg

		rotLapRest := rotate(lapRest)
		lapDelta := math.Hypot(lapDef[0]-rotLapRest[0], lapDef[1]-rotLapRest[1]) / meanEdge

		var edgeComp float64
		if compCount > 0 {
			edgeComp = compSum / float64(compCount)
		}

		c := (edgeComp + lapDelta) * sensitivity
		metrics.VertexCurvature[v] = c
		curvSum += c
		if c > metrics.MaxCurvature {
			metrics.MaxCurvature = c
		}
	}

	metrics.MeanCurvature = curvSum / float64(n)
	sorted := make([]float64, n)
	copy(sorted, metrics.VertexCurvature)
	sort.Float64s(sorted)
	metrics.P90Curvature = percentileSorted(sorted, 0.90)

	// Combine global mean and localized crease peak into smooth 0..1 intensity.
	foldStat := 0.4*metrics.MeanCurvature + 0.6*metrics.P90Curvature
	metrics.FoldIntensity = clamp01(1.0 - math.Exp(-2.2*foldStat))

	// SignedBend and TangentShift from residual displacement in the rigid-aligned frame.
	axis := principalAxis2D(centeredRest)
	axisRot := rotate(axis)
	transRot := [2]float64{-axisRot[1], axisRot[0]}

	sVals := make([]float64, n)
	resVals := make([][2]float64, n)
	var sMin, sMax, s2Sum float64
	for i := 0; i < n; i++ {
		s := centeredRest[i][0]*axis[0] + centeredRest[i][1]*axis[1]
		sVals[i] = s
		s2Sum += s * s
		if i == 0 || s < sMin {
			sMin = s
		}
		if i == 0 || s > sMax {
			sMax = s
		}

		rp := rotate(centeredRest[i])
		resVals[i] = [2]float64{centeredDef[i][0] - rp[0], centeredDef[i][1] - rp[1]}
	}

	span := sMax - sMin
	meanS2 := s2Sum / float64(n)

	var qDenom, linDenom float64
	var qTransNum float64
	var qVecNum [2]float64
	var linTransNum float64

	for i := 0; i < n; i++ {
		s := sVals[i]
		qc := s*s - meanS2
		r := resVals[i]
		rTrans := r[0]*transRot[0] + r[1]*transRot[1]

		qDenom += qc * qc
		qTransNum += qc * rTrans
		qVecNum[0] += qc * r[0]
		qVecNum[1] += qc * r[1]

		linDenom += s * s
		linTransNum += s * rTrans
	}

	var shift [2]float64
	if qDenom > 1e-12 && span > 1e-12 {
		bendCoeff := qTransNum / qDenom
		metrics.SignedBend = math.Tanh(bendCoeff * span * 2.0)

		scale := 0.25 * span * span / qDenom
		shift[0] += qVecNum[0] * scale
		shift[1] += qVecNum[1] * scale
	}

	if linDenom > 1e-12 && span > 1e-12 {
		shearDisp := 0.5 * span * (linTransNum / linDenom)
		shift[0] += shearDisp * transRot[0]
		shift[1] += shearDisp * transRot[1]
	}

	metrics.TangentShift = shift
	return metrics, nil
}

// principalAxis2D returns the unit major eigenvector of the 2x2 covariance of
// centered points, with deterministic sign orientation.
func principalAxis2D(pts [][2]float64) [2]float64 {
	var cxx, cxy, cyy float64
	for _, p := range pts {
		cxx += p[0] * p[0]
		cxy += p[0] * p[1]
		cyy += p[1] * p[1]
	}

	var axis [2]float64
	if math.Abs(cxy) <= 1e-15 && math.Abs(cxx-cyy) <= 1e-15 {
		axis = [2]float64{0, 1}
	} else {
		theta := 0.5 * math.Atan2(2.0*cxy, cxx-cyy)
		axis = [2]float64{math.Cos(theta), math.Sin(theta)}
	}

	// Canonicalize sign so the axis never flips unpredictably between parts.
	if math.Abs(axis[1]) >= math.Abs(axis[0]) {
		if axis[1] < 0 {
			axis[0], axis[1] = -axis[0], -axis[1]
		}
	} else if axis[0] < 0 {
		axis[0], axis[1] = -axis[0], -axis[1]
	}
	return axis
}

func percentileSorted(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := p * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo]*(1.0-frac) + sorted[hi]*frac
}

func centroid(pts [][2]float64) [2]float64 {
	var sx, sy float64
	for _, p := range pts {
		sx += p[0]
		sy += p[1]
	}
	inv := 1.0 / float64(len(pts))
	return [2]float64{sx * inv, sy * inv}
}

func dist2(a, b [2]float64) float64 {
	return math.Hypot(b[0]-a[0], b[1]-a[1])
}

func isFinite2(v [2]float64) bool {
	return !math.IsNaN(v[0]) && !math.IsInf(v[0], 0) && !math.IsNaN(v[1]) && !math.IsInf(v[1], 0)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
