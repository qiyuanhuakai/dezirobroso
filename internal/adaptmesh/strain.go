// Package adaptmesh implements pure-Go strain-hotspot adaptive remeshing for
// rigged 2D triangle meshes. It computes deformation gradient strain and
// skeletal skin weight transition gradients, places variable-density Steiner
// vertices concentrated in high-strain hotspots, rebuilds a clean CCW Delaunay
// triangulation, and transfers deformations, skin weights, and anchors via
// internal/rigtransfer.
package adaptmesh

import (
	"errors"
	"math"
	"sort"

	"dezirobroso/internal/skeleton"
)

const (
	defaultHotspotPercentile = 0.75
	minHotspotFloorFraction  = 0.15
	strainZeroEps            = 1e-9
)

// StrainReport summarizes per-triangle and per-vertex deformation strain
// combined with skeletal skin weight transition gradients across edges.
type StrainReport struct {
	VertStrain   []float64 `json:"vert_strain"`
	TriStrain    []float64 `json:"tri_strain"`
	MaxStrain    float64   `json:"max_strain"`
	MeanStrain   float64   `json:"mean_strain"`
	HotspotVerts []int     `json:"hotspot_verts"`
}

// ComputeStrainHeatmap computes per-triangle maximum Green-Lagrange deformation
// strain across all parameter keyforms (strictly zero under rigid translation
// and rotation, spiking on bending, stretching, compression, shear, eyelid
// closing, and mouth corners), plus skeletal bone-weight transition gradients
// across triangle edges from skin.
//
// Triangle strains are area-weighted onto vertices, and vertices above the
// default hotspot threshold (75th percentile with a 15% peak noise floor) are
// recorded in HotspotVerts in ascending index order.
func ComputeStrainHeatmap(
	restVerts [][2]float64,
	tris [][3]int,
	paramDeforms map[string][][][2]float64,
	skin *skeleton.PartSkin,
) (*StrainReport, error) {
	return computeStrainHeatmapWithPercentile(restVerts, tris, paramDeforms, skin, defaultHotspotPercentile)
}

func computeStrainHeatmapWithPercentile(
	restVerts [][2]float64,
	tris [][3]int,
	paramDeforms map[string][][][2]float64,
	skin *skeleton.PartSkin,
	hotspotPercentile float64,
) (*StrainReport, error) {
	nVerts := len(restVerts)
	nTris := len(tris)
	if nVerts == 0 {
		return nil, errors.New("adaptmesh: restVerts is empty")
	}
	if nTris == 0 {
		return nil, errors.New("adaptmesh: tris is empty")
	}

	// Validate triangle indices up front and compute rest-space Jacobian inverses.
	type triBasis struct {
		area float64
		inv  [4]float64 // row-major 2x2 inverse of Dm = [p1-p0 | p2-p0]
		ok   bool
	}
	bases := make([]triBasis, nTris)
	for ti, t := range tris {
		a, b, c := t[0], t[1], t[2]
		if a < 0 || a >= nVerts || b < 0 || b >= nVerts || c < 0 || c >= nVerts {
			return nil, errors.New("adaptmesh: triangle index out of bounds")
		}
		p0, p1, p2 := restVerts[a], restVerts[b], restVerts[c]
		dm00 := p1[0] - p0[0]
		dm10 := p1[1] - p0[1]
		dm01 := p2[0] - p0[0]
		dm11 := p2[1] - p0[1]
		det := dm00*dm11 - dm01*dm10
		area := 0.5 * math.Abs(det)
		if math.Abs(det) <= 1e-12 {
			continue
		}
		invDet := 1.0 / det
		bases[ti] = triBasis{
			area: area,
			inv: [4]float64{
				dm11 * invDet, -dm01 * invDet,
				-dm10 * invDet, dm00 * invDet,
			},
			ok: true,
		}
	}

	triStrain := make([]float64, nTris)

	// 1. Per-triangle maximum Green-Lagrange deformation strain across all keyforms.
	if len(paramDeforms) > 0 {
		// Sort parameter names for deterministic iteration order.
		paramNames := make([]string, 0, len(paramDeforms))
		for name := range paramDeforms {
			paramNames = append(paramNames, name)
		}
		sort.Strings(paramNames)

		for ti, t := range tris {
			tb := bases[ti]
			if !tb.ok {
				continue
			}
			a, b, c := t[0], t[1], t[2]
			inv := tb.inv
			maxE := 0.0
			for _, name := range paramNames {
				for _, deltas := range paramDeforms[name] {
					if len(deltas) == 0 {
						continue
					}
					d0 := safeDelta(deltas, a)
					d1 := safeDelta(deltas, b)
					d2 := safeDelta(deltas, c)
					dd00 := d1[0] - d0[0]
					dd10 := d1[1] - d0[1]
					dd01 := d2[0] - d0[0]
					dd11 := d2[1] - d0[1]
					if dd00 == 0 && dd10 == 0 && dd01 == 0 && dd11 == 0 {
						continue
					}

					// Displacement gradient H = Dd * Dm^-1, F = I + H.
					h00 := dd00*inv[0] + dd01*inv[2]
					h01 := dd00*inv[1] + dd01*inv[3]
					h10 := dd10*inv[0] + dd11*inv[2]
					h11 := dd10*inv[1] + dd11*inv[3]
					f00 := 1.0 + h00
					f01 := h01
					f10 := h10
					f11 := 1.0 + h11

					// Green-Lagrange strain tensor E = 0.5 * (F^T * F - I).
					// Strictly zero for rigid rotations and translations.
					e00 := 0.5 * (f00*f00 + f10*f10 - 1.0)
					e11 := 0.5 * (f01*f01 + f11*f11 - 1.0)
					e01 := 0.5 * (f00*f01 + f10*f11)
					frob := math.Sqrt(e00*e00 + 2.0*e01*e01 + e11*e11)
					if frob > maxE && !math.IsNaN(frob) && !math.IsInf(frob, 0) {
						maxE = frob
					}
				}
			}
			triStrain[ti] = maxE
		}
	}

	// 2. Skeletal skin weight transition gradient across triangle edges.
	if skin != nil && len(skin.Vertices) > 0 {
		normWeights := normalizeSkinWeights(skin, nVerts)
		for ti, t := range tris {
			a, b, c := t[0], t[1], t[2]
			gAB := weightTVDist(normWeights[a], normWeights[b])
			gBC := weightTVDist(normWeights[b], normWeights[c])
			gCA := weightTVDist(normWeights[c], normWeights[a])
			gMax := math.Max(gAB, math.Max(gBC, gCA))
			if gMax > 0 {
				triStrain[ti] += gMax
			}
		}
	}

	// 3. Area-weighted accumulation from triangles onto vertices.
	vertSum := make([]float64, nVerts)
	vertArea := make([]float64, nVerts)
	var maxTriStrain float64
	for ti, t := range tris {
		s := triStrain[ti]
		if s > maxTriStrain {
			maxTriStrain = s
		}
		area := bases[ti].area
		if area <= 0 {
			continue
		}
		for _, vi := range t {
			vertSum[vi] += s * area
			vertArea[vi] += area
		}
	}

	vertStrain := make([]float64, nVerts)
	var sumVertStrain, maxVertStrain float64
	for vi := 0; vi < nVerts; vi++ {
		if vertArea[vi] > 0 {
			v := vertSum[vi] / vertArea[vi]
			vertStrain[vi] = v
			sumVertStrain += v
			if v > maxVertStrain {
				maxVertStrain = v
			}
		}
	}
	meanStrain := sumVertStrain / float64(nVerts)
	maxStrain := math.Max(maxTriStrain, maxVertStrain)

	hotspots := selectHotspotVerts(vertStrain, maxVertStrain, hotspotPercentile)

	return &StrainReport{
		VertStrain:   vertStrain,
		TriStrain:    triStrain,
		MaxStrain:    maxStrain,
		MeanStrain:   meanStrain,
		HotspotVerts: hotspots,
	}, nil
}

func safeDelta(deltas [][2]float64, idx int) [2]float64 {
	if idx >= 0 && idx < len(deltas) {
		return deltas[idx]
	}
	return [2]float64{}
}

func normalizeSkinWeights(skin *skeleton.PartSkin, nVerts int) []map[string]float64 {
	out := make([]map[string]float64, nVerts)
	limit := len(skin.Vertices)
	if limit > nVerts {
		limit = nVerts
	}
	for i := 0; i < limit; i++ {
		ws := skin.Vertices[i].Weights
		if len(ws) == 0 {
			continue
		}
		var sum float64
		for _, bw := range ws {
			if bw.Weight > 0 && !math.IsNaN(bw.Weight) && !math.IsInf(bw.Weight, 0) {
				sum += bw.Weight
			}
		}
		if sum <= 1e-12 {
			continue
		}
		m := make(map[string]float64, len(ws))
		inv := 1.0 / sum
		for _, bw := range ws {
			if bw.Weight > 0 && !math.IsNaN(bw.Weight) && !math.IsInf(bw.Weight, 0) {
				m[bw.Bone] += bw.Weight * inv
			}
		}
		out[i] = m
	}
	return out
}

// weightTVDist computes the total variation distance 0.5 * sum_b |w_a(b) - w_b(b)|
// in [0, 1] between two normalized bone-weight distributions.
func weightTVDist(a, b map[string]float64) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	var l1 float64
	for bone, wa := range a {
		l1 += math.Abs(wa - b[bone])
	}
	for bone, wb := range b {
		if _, ok := a[bone]; !ok {
			l1 += math.Abs(wb)
		}
	}
	tv := 0.5 * l1
	if tv > 1.0 {
		return 1.0
	}
	return tv
}

func selectHotspotVerts(vertStrain []float64, maxVertStrain, percentile float64) []int {
	if maxVertStrain <= strainZeroEps || len(vertStrain) == 0 {
		return nil
	}
	if percentile <= 0 || percentile >= 1 {
		percentile = defaultHotspotPercentile
	}
	thresh := math.Max(percentileFloat64(vertStrain, percentile), minHotspotFloorFraction*maxVertStrain)
	if thresh < strainZeroEps {
		thresh = strainZeroEps
	}
	var out []int
	for i, s := range vertStrain {
		if s >= thresh {
			out = append(out, i)
		}
	}
	return out
}

func percentileFloat64(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sorted := make([]float64, len(vals))
	copy(sorted, vals)
	sort.Float64s(sorted)
	if p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[len(sorted)-1]
	}
	pos := p * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	f := pos - float64(lo)
	return sorted[lo]*(1-f) + sorted[hi]*f
}
