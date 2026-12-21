package motionfx

import (
	"fmt"
	"math"
)

// Mat2D is a 2x2 row-major linear transformation matrix:
//
//	| M00 M01 |
//	| M10 M11 |
type Mat2D struct {
	M00, M01 float64
	M10, M11 float64
}

// IdentityMat2D returns the 2x2 identity matrix.
func IdentityMat2D() Mat2D {
	return Mat2D{M00: 1, M01: 0, M10: 0, M11: 1}
}

// Det returns the determinant of the 2x2 matrix (area scale factor).
func (m Mat2D) Det() float64 {
	return m.M00*m.M11 - m.M01*m.M10
}

// Apply transforms a 2D vector v by the matrix m.
func (m Mat2D) Apply(v [2]float64) [2]float64 {
	return [2]float64{
		m.M00*v[0] + m.M01*v[1],
		m.M10*v[0] + m.M11*v[1],
	}
}

// ApplyAround transforms point p by m around pivot.
func (m Mat2D) ApplyAround(p, pivot [2]float64) [2]float64 {
	rel := [2]float64{p[0] - pivot[0], p[1] - pivot[1]}
	out := m.Apply(rel)
	return [2]float64{out[0] + pivot[0], out[1] + pivot[1]}
}

// SquashOptions configures area-preserving squash & stretch calculation.
type SquashOptions struct {
	Sensitivity    float64 `json:"sensitivity"`     // Stretch added per unit excess speed (default 0.01).
	MaxStretch     float64 `json:"max_stretch"`     // Maximum stretch factor s (default 1.35, clamped to [1.0, 2.0]).
	SpeedThreshold float64 `json:"speed_threshold"` // Speed below which transform is identity (default 0).
}

// DefaultSquashOptions returns SquashOptions populated with recommended defaults.
func DefaultSquashOptions() SquashOptions {
	return SquashOptions{
		Sensitivity:    0.01,
		MaxStretch:     1.35,
		SpeedThreshold: 0.0,
	}
}

func sanitizeSquashOptions(opts SquashOptions) SquashOptions {
	if math.IsNaN(opts.Sensitivity) || math.IsInf(opts.Sensitivity, 0) || opts.Sensitivity <= 0 {
		opts.Sensitivity = 0.01
	}
	if math.IsNaN(opts.MaxStretch) || math.IsInf(opts.MaxStretch, 0) || opts.MaxStretch <= 0 {
		opts.MaxStretch = 1.35
	} else if opts.MaxStretch < 1.0 {
		opts.MaxStretch = 1.0
	} else if opts.MaxStretch > 2.0 {
		opts.MaxStretch = 2.0
	}
	if math.IsNaN(opts.SpeedThreshold) || math.IsInf(opts.SpeedThreshold, 0) || opts.SpeedThreshold < 0 {
		opts.SpeedThreshold = 0.0
	}
	return opts
}

// ComputeSquashStretch computes an area-preserving 2x2 transform M and scalar
// stretch factor s >= 1.0 that stretches along the velocity unit tangent by s
// and compresses along its orthogonal normal by 1/s so det(M) == 1.0 exactly.
func ComputeSquashStretch(vel [2]float64, opts SquashOptions) (Mat2D, float64) {
	opts = sanitizeSquashOptions(opts)

	if math.IsNaN(vel[0]) || math.IsInf(vel[0], 0) || math.IsNaN(vel[1]) || math.IsInf(vel[1], 0) {
		return IdentityMat2D(), 1.0
	}

	speed := math.Hypot(vel[0], vel[1])
	if speed <= opts.SpeedThreshold || speed <= 1e-12 {
		return IdentityMat2D(), 1.0
	}

	excess := speed - opts.SpeedThreshold
	s := 1.0 + opts.Sensitivity*excess
	if s > opts.MaxStretch {
		s = opts.MaxStretch
	}
	if s <= 1.0 {
		return IdentityMat2D(), 1.0
	}

	tx := vel[0] / speed
	ty := vel[1] / speed
	invS := 1.0 / s
	diff := s - invS

	// M = R * diag(s, 1/s) * R^T where R = [tx -ty; ty tx].
	m := Mat2D{
		M00: s*tx*tx + invS*ty*ty,
		M01: diff * tx * ty,
		M10: diff * tx * ty,
		M11: s*ty*ty + invS*tx*tx,
	}
	return m, s
}

// SmearOptions configures velocity-driven 2D smear frame generation.
type SmearOptions struct {
	SpeedThresholdPx float64 `json:"speed_threshold_px"` // Minimum per-frame vertex speed to activate smear (default 8.0).
	TrailFactor      float64 `json:"trail_factor"`       // Scales excess speed into trailing pull distance (default 0.65).
	MaxSmearPx       float64 `json:"max_smear_px"`       // Maximum trailing vertex pull distance in px (default 48.0).
	EchoCount        int     `json:"echo_count"`         // Ghost trail offset count, clamped to [0, 4].
}

// DefaultSmearOptions returns SmearOptions populated with recommended defaults.
func DefaultSmearOptions() SmearOptions {
	return SmearOptions{
		SpeedThresholdPx: 8.0,
		TrailFactor:      0.65,
		MaxSmearPx:       48.0,
		EchoCount:        2,
	}
}

func sanitizeSmearOptions(opts SmearOptions) SmearOptions {
	if math.IsNaN(opts.SpeedThresholdPx) || math.IsInf(opts.SpeedThresholdPx, 0) || opts.SpeedThresholdPx <= 0 {
		opts.SpeedThresholdPx = 8.0
	}
	if math.IsNaN(opts.TrailFactor) || math.IsInf(opts.TrailFactor, 0) || opts.TrailFactor <= 0 {
		opts.TrailFactor = 0.65
	}
	if math.IsNaN(opts.MaxSmearPx) || math.IsInf(opts.MaxSmearPx, 0) || opts.MaxSmearPx <= 0 {
		opts.MaxSmearPx = 48.0
	}
	if opts.EchoCount < 0 {
		opts.EchoCount = 0
	} else if opts.EchoCount > 4 {
		opts.EchoCount = 4
	}
	return opts
}

// SmearResult contains per-vertex trailing smear deltas and ghost trail echo
// offsets computed by ApplySmearToMesh.
type SmearResult struct {
	Deltas      [][2]float64 `json:"deltas"`
	Active      bool         `json:"active"`
	PeakSpeedPx float64      `json:"peak_speed_px"`
	EchoOffsets [][2]float64 `json:"echo_offsets"`
}

// ApplySmearToMesh computes velocity-driven trailing smear displacements for a
// 2D mesh while preserving the leading silhouette.
//
// Vertices whose frame-to-frame speed (|curVerts[i] - prevVerts[i]|) exceeds
// opts.SpeedThresholdPx are pulled smoothly along their reverse velocity -vHat
// proportional to excess speed (capped at opts.MaxSmearPx), weighted from 0 at
// the leading edge to 1 at the trailing edge. Below threshold, ApplySmearToMesh
// returns a clean no-op with zero deltas and Active == false.
func ApplySmearToMesh(restVerts, prevVerts, curVerts [][2]float64, opts SmearOptions) (*SmearResult, error) {
	n := len(curVerts)
	if len(restVerts) != n || len(prevVerts) != n {
		return nil, fmt.Errorf("motionfx: vertex slice length mismatch (rest=%d, prev=%d, cur=%d)", len(restVerts), len(prevVerts), n)
	}

	opts = sanitizeSmearOptions(opts)
	res := &SmearResult{
		Deltas: make([][2]float64, n),
	}
	if n == 0 {
		return res, nil
	}

	vels := make([][2]float64, n)
	speeds := make([]float64, n)

	var (
		peakSpeed    float64
		peakIdx      int
		weightedVel  [2]float64
		curCentroid  [2]float64
		restCentroid [2]float64
	)

	for i := 0; i < n; i++ {
		vx := curVerts[i][0] - prevVerts[i][0]
		vy := curVerts[i][1] - prevVerts[i][1]
		if math.IsNaN(vx) || math.IsInf(vx, 0) || math.IsNaN(vy) || math.IsInf(vy, 0) {
			return nil, fmt.Errorf("motionfx: non-finite vertex coordinate at index %d", i)
		}
		sp := math.Hypot(vx, vy)
		vels[i] = [2]float64{vx, vy}
		speeds[i] = sp

		curCentroid[0] += curVerts[i][0]
		curCentroid[1] += curVerts[i][1]
		restCentroid[0] += restVerts[i][0]
		restCentroid[1] += restVerts[i][1]

		if sp > peakSpeed {
			peakSpeed = sp
			peakIdx = i
		}
		if sp > opts.SpeedThresholdPx {
			excess := sp - opts.SpeedThresholdPx
			weightedVel[0] += vx * excess
			weightedVel[1] += vy * excess
		}
	}

	res.PeakSpeedPx = peakSpeed
	if peakSpeed <= opts.SpeedThresholdPx {
		return res, nil
	}

	res.Active = true
	invN := 1.0 / float64(n)
	curCentroid[0] *= invN
	curCentroid[1] *= invN
	restCentroid[0] *= invN
	restCentroid[1] *= invN

	// Determine dominant motion axis for leading/trailing silhouette projection.
	var domDir [2]float64
	domNorm := math.Hypot(weightedVel[0], weightedVel[1])
	hasDomDir := domNorm > 1e-9
	if hasDomDir {
		domDir = [2]float64{weightedVel[0] / domNorm, weightedVel[1] / domNorm}
	} else if peakSpeed > 1e-9 {
		domDir = [2]float64{vels[peakIdx][0] / peakSpeed, vels[peakIdx][1] / peakSpeed}
	}

	// Compute mesh extent along dominant direction (fall back to restVerts if
	// curVerts is degenerate along domDir).
	pMin := math.Inf(1)
	pMax := math.Inf(-1)
	maxRadius := 0.0
	if hasDomDir {
		for i := 0; i < n; i++ {
			rx := curVerts[i][0] - curCentroid[0]
			ry := curVerts[i][1] - curCentroid[1]
			p := rx*domDir[0] + ry*domDir[1]
			if p < pMin {
				pMin = p
			}
			if p > pMax {
				pMax = p
			}
		}
	}
	span := pMax - pMin
	useRestProj := false
	if hasDomDir && span <= 1e-6 {
		pMin = math.Inf(1)
		pMax = math.Inf(-1)
		for i := 0; i < n; i++ {
			rx := restVerts[i][0] - restCentroid[0]
			ry := restVerts[i][1] - restCentroid[1]
			p := rx*domDir[0] + ry*domDir[1]
			if p < pMin {
				pMin = p
			}
			if p > pMax {
				pMax = p
			}
		}
		span = pMax - pMin
		if span > 1e-6 {
			useRestProj = true
		}
	}
	if !hasDomDir {
		for i := 0; i < n; i++ {
			r := math.Hypot(curVerts[i][0]-curCentroid[0], curVerts[i][1]-curCentroid[1])
			if r > maxRadius {
				maxRadius = r
			}
		}
	}

	// Pull high-speed trailing vertices smoothly along -vHat while leaving the
	// leading silhouette at curVerts untouched.
	for i := 0; i < n; i++ {
		sp := speeds[i]
		if sp <= opts.SpeedThresholdPx || sp <= 1e-12 {
			continue
		}

		vxHat := vels[i][0] / sp
		vyHat := vels[i][1] / sp

		var u float64
		if hasDomDir && span > 1e-6 {
			var p float64
			if useRestProj {
				p = (restVerts[i][0]-restCentroid[0])*domDir[0] + (restVerts[i][1]-restCentroid[1])*domDir[1]
			} else {
				p = (curVerts[i][0]-curCentroid[0])*domDir[0] + (curVerts[i][1]-curCentroid[1])*domDir[1]
			}
			u = (pMax - p) / span
		} else if !hasDomDir && maxRadius > 1e-6 {
			p := (curVerts[i][0]-curCentroid[0])*vxHat + (curVerts[i][1]-curCentroid[1])*vyHat
			u = (maxRadius - p) / (2.0 * maxRadius)
		} else {
			// Single vertex or flat line perpendicular to velocity: smear uniformly.
			u = 1.0
		}

		if u < 0 {
			u = 0
		} else if u > 1 {
			u = 1
		}
		// Smoothstep easing preserves a crisp leading edge and smooth trailing pull.
		trailWeight := u * u * (3.0 - 2.0*u)

		pull := (sp - opts.SpeedThresholdPx) * opts.TrailFactor
		if pull > opts.MaxSmearPx {
			pull = opts.MaxSmearPx
		}
		mag := pull * trailWeight
		res.Deltas[i] = [2]float64{-vxHat * mag, -vyHat * mag}
	}

	// Emit ghost trail echo offsets along the dominant reverse motion direction.
	if opts.EchoCount > 0 && math.Hypot(domDir[0], domDir[1]) > 1e-9 {
		totalTrail := (peakSpeed - opts.SpeedThresholdPx) * opts.TrailFactor
		if totalTrail > opts.MaxSmearPx {
			totalTrail = opts.MaxSmearPx
		}
		res.EchoOffsets = make([][2]float64, opts.EchoCount)
		for k := 1; k <= opts.EchoCount; k++ {
			frac := float64(k) / float64(opts.EchoCount)
			dist := totalTrail * frac
			res.EchoOffsets[k-1] = [2]float64{-domDir[0] * dist, -domDir[1] * dist}
		}
	}

	return res, nil
}
