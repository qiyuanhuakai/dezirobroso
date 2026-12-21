package collision2d

import (
	"math"
	"slices"
)

// SwingSpec describes a rigid/pendulum hair or accessory part to audit across its swing arc.
type SwingSpec struct {
	PartID               string       `json:"part_id"`
	Pivot                [2]float64   `json:"pivot"`
	SamplePoints         [][2]float64 `json:"sample_points"`
	RequestedMaxAngleDeg float64      `json:"requested_max_angle_deg"`
	ParticleRadius       float64      `json:"particle_radius"`
}

// SwingAuditResult reports clipping diagnostics across [-RequestedMaxAngleDeg, +RequestedMaxAngleDeg]
// along with safe collision-free angular bounds for clamping stock .inp SimplePhysics.
//
// SafePosAngleDeg and SafeNegAngleDeg are non-negative amplitudes in [0, RequestedMaxAngleDeg]
// representing the collision-free half-ranges [0, +SafePosAngleDeg] and [-SafeNegAngleDeg, 0].
// SafeMaxAngleDeg is the symmetric safe amplitude min(SafePosAngleDeg, SafeNegAngleDeg).
type SwingAuditResult struct {
	PartID               string   `json:"part_id"`
	RequestedMaxAngleDeg float64  `json:"requested_max_angle_deg"`
	SafeMaxAngleDeg      float64  `json:"safe_max_angle_deg"`
	SafePosAngleDeg      float64  `json:"safe_pos_angle_deg"`
	SafeNegAngleDeg      float64  `json:"safe_neg_angle_deg"`
	MaxPenetrationPx     float64  `json:"max_penetration_px"`
	CollidingIDs         []string `json:"colliding_ids"`
	Clipped              bool     `json:"clipped"`
}

// AuditAndClampSwing sweeps [-RequestedMaxAngleDeg, +RequestedMaxAngleDeg] in 1-degree steps
// against field, records maximum penetration and all colliding collider IDs, and returns exact
// collision-free SafeMaxAngleDeg (plus asymmetric SafePosAngleDeg and SafeNegAngleDeg).
func AuditAndClampSwing(spec SwingSpec, field *Field) SwingAuditResult {
	req := math.Abs(spec.RequestedMaxAngleDeg)
	if math.IsNaN(req) || math.IsInf(req, 0) {
		req = 0
	}
	res := SwingAuditResult{
		PartID:               spec.PartID,
		RequestedMaxAngleDeg: req,
		SafeMaxAngleDeg:      req,
		SafePosAngleDeg:      req,
		SafeNegAngleDeg:      req,
	}
	if field == nil || len(field.Colliders) == 0 || len(spec.SamplePoints) == 0 {
		return res
	}

	pr := spec.ParticleRadius
	if pr < 0 || math.IsNaN(pr) || math.IsInf(pr, 0) {
		pr = 0
	}

	collidingSet := make(map[string]struct{})
	recordHits := func(pen float64, ids []string) {
		if pen > res.MaxPenetrationPx {
			res.MaxPenetrationPx = pen
		}
		for _, id := range ids {
			collidingSet[id] = struct{}{}
		}
	}

	// Evaluate rest angle 0°.
	restPen, restIDs := evalSwingAngle(spec.Pivot, spec.SamplePoints, 0, pr, field)
	if restPen > 0 {
		recordHits(restPen, restIDs)
	}

	// Build 1° sweep magnitudes: 1, 2, ..., floor(req) plus req if fractional.
	steps := buildSweepMagnitudes(req)

	// Sweep positive direction (+angle) and negative direction (-angle).
	safePos := sweepDirection(spec.Pivot, spec.SamplePoints, pr, field, steps, +1.0, restPen > 0, recordHits)
	safeNeg := sweepDirection(spec.Pivot, spec.SamplePoints, pr, field, steps, -1.0, restPen > 0, recordHits)

	res.SafePosAngleDeg = safePos
	res.SafeNegAngleDeg = safeNeg
	res.SafeMaxAngleDeg = math.Min(safePos, safeNeg)

	if len(collidingSet) > 0 || res.MaxPenetrationPx > 0 {
		res.Clipped = true
		res.CollidingIDs = make([]string, 0, len(collidingSet))
		for id := range collidingSet {
			res.CollidingIDs = append(res.CollidingIDs, id)
		}
		slices.Sort(res.CollidingIDs)
	}

	return res
}

func buildSweepMagnitudes(req float64) []float64 {
	if req <= 0 {
		return nil
	}
	n := int(math.Floor(req))
	steps := make([]float64, 0, n+1)
	for deg := 1; deg <= n; deg++ {
		steps = append(steps, float64(deg))
	}
	if req-float64(n) > 1e-9 {
		steps = append(steps, req)
	}
	return steps
}

func sweepDirection(
	pivot [2]float64,
	samples [][2]float64,
	pr float64,
	field *Field,
	steps []float64,
	sign float64,
	restClipped bool,
	recordHits func(pen float64, ids []string),
) float64 {
	firstHitIdx := -1
	for idx, mag := range steps {
		pen, ids := evalSwingAngle(pivot, samples, sign*mag, pr, field)
		if pen > 0 {
			recordHits(pen, ids)
			if firstHitIdx < 0 {
				firstHitIdx = idx
			}
		}
	}

	if restClipped {
		return 0
	}
	if firstHitIdx < 0 {
		if len(steps) == 0 {
			return 0
		}
		return steps[len(steps)-1]
	}

	// Refine the exact collision-free angle between the last safe 1° step and the first colliding step.
	lo := 0.0
	if firstHitIdx > 0 {
		lo = steps[firstHitIdx-1]
	}
	hi := steps[firstHitIdx]

	const refineIters = 18
	for i := 0; i < refineIters; i++ {
		mid := 0.5 * (lo + hi)
		pen, _ := evalSwingAngle(pivot, samples, sign*mid, pr, field)
		if pen == 0 {
			lo = mid
		} else {
			hi = mid
		}
	}

	// Verify lo is strictly zero-penetration.
	if pen, _ := evalSwingAngle(pivot, samples, sign*lo, pr, field); pen > 0 {
		if firstHitIdx > 0 {
			return steps[firstHitIdx-1]
		}
		return 0
	}
	return lo
}

// evalSwingAngle rotates samples around pivot by angleDeg and evaluates maximum penetration
// (strictly > 0 only when penetrating beyond 1e-9 px tolerance) and colliding collider IDs.
func evalSwingAngle(
	pivot [2]float64,
	samples [][2]float64,
	angleDeg float64,
	pr float64,
	field *Field,
) (maxPen float64, hitIDs []string) {
	rad := angleDeg * math.Pi / 180.0
	cosA, sinA := math.Cos(rad), math.Sin(rad)
	seen := make(map[string]struct{})

	for _, pt := range samples {
		dx := pt[0] - pivot[0]
		dy := pt[1] - pivot[1]
		rot := [2]float64{
			pivot[0] + dx*cosA - dy*sinA,
			pivot[1] + dx*sinA + dy*cosA,
		}
		for _, c := range field.Colliders {
			dist, _, _ := c.SignedDistance(rot)
			pen := pr - dist
			if pen > 1e-9 {
				if pen > maxPen {
					maxPen = pen
				}
				if _, ok := seen[c.ID]; !ok {
					seen[c.ID] = struct{}{}
					hitIDs = append(hitIDs, c.ID)
				}
			}
		}
	}
	return maxPen, hitIDs
}
