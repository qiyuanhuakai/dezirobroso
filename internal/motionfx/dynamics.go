// Package motionfx implements a pure-Go "12 Principles of 2D Animation"
// secondary motion, hierarchical follow-through/overlap, area-preserving
// squash & stretch, and velocity-driven smear engine.
package motionfx

import (
	"errors"
	"math"
)

// DynamicsParams parameterizes the classic second-order spring-damper system:
//
//	y + k1*y' + k2*y'' = x + k3*x'
//
// where:
//   - F > 0 is the natural frequency in Hz (speed of response).
//   - Zeta >= 0 is the damping ratio (<1 underdamped overshoot/bounce,
//     1 critically damped, >1 overdamped smooth settle).
//   - R is the initial response (<0 automatic Anticipation counter-motion,
//     0 smooth start, >0 immediate/reactive response, >1 overshoot).
type DynamicsParams struct {
	F    float64 `json:"f"`
	Zeta float64 `json:"zeta"`
	R    float64 `json:"r"`
}

// Built-in animation dynamics presets tuned for 2D character secondary motion.
var (
	// PresetSnappy provides a fast, crisp response with slight snap.
	PresetSnappy = DynamicsParams{F: 4.5, Zeta: 0.75, R: 1.5}

	// PresetBouncy provides a lively underdamped overshoot and settle.
	PresetBouncy = DynamicsParams{F: 2.8, Zeta: 0.35, R: 1.0}

	// PresetHeavy provides a weighty, deliberate, nearly critically damped settle.
	PresetHeavy = DynamicsParams{F: 1.4, Zeta: 0.90, R: 0.0}

	// PresetAnticipated uses negative R to create automatic Disney anticipation
	// (initial counter-motion dip before accelerating toward the target).
	PresetAnticipated = DynamicsParams{F: 2.4, Zeta: 0.60, R: -2.0}

	// PresetHairSoft provides flowing, lightly damped secondary follow-through
	// suitable for hair strands, ribbons, and cloth tails.
	PresetHairSoft = DynamicsParams{F: 2.0, Zeta: 0.45, R: 0.0}
)

// Validate checks that DynamicsParams has finite values with F > 0 and Zeta >= 0.
func (p DynamicsParams) Validate() error {
	if math.IsNaN(p.F) || math.IsInf(p.F, 0) || p.F <= 0 {
		return errors.New("motionfx: dynamics frequency F must be finite and > 0")
	}
	if math.IsNaN(p.Zeta) || math.IsInf(p.Zeta, 0) || p.Zeta < 0 {
		return errors.New("motionfx: dynamics damping ratio Zeta must be finite and >= 0")
	}
	if math.IsNaN(p.R) || math.IsInf(p.R, 0) {
		return errors.New("motionfx: dynamics initial response R must be finite")
	}
	return nil
}

func sanitizeDynamicsParams(p DynamicsParams) DynamicsParams {
	if math.IsNaN(p.F) || math.IsInf(p.F, 0) || p.F <= 0 {
		p.F = 1.0
	}
	if math.IsNaN(p.Zeta) || math.IsInf(p.Zeta, 0) || p.Zeta < 0 {
		p.Zeta = 0.0
	}
	if math.IsNaN(p.R) || math.IsInf(p.R, 0) {
		p.R = 0.0
	}
	return p
}

// Spring1D is a stateful second-order spring-damper filter for scalar values.
// It uses pole-matched stability clamping so arbitrary frame intervals (15–240+
// fps or coarse dt spikes) remain unconditionally stable without exploding.
type Spring1D struct {
	params DynamicsParams

	// Precomputed continuous-time coefficients.
	w  float64 // 2 * pi * F
	z  float64 // Zeta
	d  float64 // w * sqrt(|z^2 - 1|)
	k1 float64 // z / (pi * F)
	k2 float64 // 1 / (2 * pi * F)^2
	k3 float64 // R * z / (2 * pi * F)

	// State variables.
	xp float64 // previous input
	y  float64 // current output position
	yd float64 // current output velocity
}

// NewSpring1D constructs a Spring1D initialized at rest at x0.
func NewSpring1D(x0 float64, params DynamicsParams) *Spring1D {
	if math.IsNaN(x0) || math.IsInf(x0, 0) {
		x0 = 0
	}
	s := &Spring1D{
		xp: x0,
		y:  x0,
		yd: 0,
	}
	s.SetParams(params)
	return s
}

// SetParams updates the dynamics parameters while preserving current state.
func (s *Spring1D) SetParams(params DynamicsParams) {
	p := sanitizeDynamicsParams(params)
	s.params = p
	s.w = 2.0 * math.Pi * p.F
	s.z = p.Zeta
	s.d = s.w * math.Sqrt(math.Abs(p.Zeta*p.Zeta-1.0))
	s.k1 = p.Zeta / (math.Pi * p.F)
	s.k2 = 1.0 / (s.w * s.w)
	s.k3 = p.R * p.Zeta / s.w
}

// Params returns the active sanitized dynamics parameters.
func (s *Spring1D) Params() DynamicsParams {
	return s.params
}

// Reset snaps the filter position and previous input to x0 with zero velocity.
func (s *Spring1D) Reset(x0 float64) {
	if math.IsNaN(x0) || math.IsInf(x0, 0) {
		x0 = 0
	}
	s.xp = x0
	s.y = x0
	s.yd = 0
}

// Value returns the current filtered output position.
func (s *Spring1D) Value() float64 {
	return s.y
}

// Velocity returns the current filtered output velocity.
func (s *Spring1D) Velocity() float64 {
	return s.yd
}

// Update advances the spring by dt seconds toward target x, estimating input
// velocity via finite difference (x - x_prev) / dt.
func (s *Spring1D) Update(dt, x float64) float64 {
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) || math.IsNaN(x) || math.IsInf(x, 0) {
		return s.y
	}
	xd := (x - s.xp) / dt
	s.xp = x
	return s.step(dt, x, xd)
}

// UpdateWithVelocity advances the spring by dt seconds toward target x with an
// explicit analytic input velocity xd.
func (s *Spring1D) UpdateWithVelocity(dt, x, xd float64) float64 {
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) ||
		math.IsNaN(x) || math.IsInf(x, 0) ||
		math.IsNaN(xd) || math.IsInf(xd, 0) {
		return s.y
	}
	s.xp = x
	return s.step(dt, x, xd)
}

func (s *Spring1D) step(dt, x, xd float64) float64 {
	k1Stable, k2Stable := s.stableCoefficients(dt)

	// Semi-implicit Euler integration using pole-matched / clamped k1, k2.
	s.y += dt * s.yd
	s.yd += dt * (x + s.k3*xd - s.y - k1Stable*s.yd) / k2Stable
	return s.y
}

// stableCoefficients computes unconditionally stable discrete coefficients for
// step size dt using pole matching for large dt and stability clamping
// k2Stable = max(k2, dt*dt/2 + dt*k1/2, dt*k1) for small/degenerate steps.
func (s *Spring1D) stableCoefficients(dt float64) (k1Stable, k2Stable float64) {
	// Stability lower bound ensuring Jury stability of semi-implicit Euler:
	//   k2Stable >= max(k2, dt*dt/2 + dt*k1/2, dt*k1).
	clampK2 := math.Max(s.k2, math.Max(dt*dt*0.5+dt*s.k1*0.5, dt*s.k1))

	// For small steps (or near-zero w*dt where 1 + beta - alpha would suffer
	// catastrophic cancellation), use direct stability-clamped coefficients.
	if s.w*dt < math.Max(s.z, 0.05) {
		return s.k1, clampK2
	}

	// Pole-matched discrete coefficients matching exact continuous poles
	// exp((-z*w +- i*d) * dt).
	t1 := math.Exp(-s.z * s.w * dt)
	beta := t1 * t1

	var alpha float64
	if s.z <= 1.0 {
		alpha = 2.0 * t1 * math.Cos(dt*s.d)
	} else {
		// Overflow-safe form of 2 * exp(-z*w*dt) * cosh(d*dt):
		//   exp(-(z*w - d)*dt) + exp(-(z*w + d)*dt)
		// Using z*w - d = w / (z + sqrt(z^2 - 1)) avoids cancellation for large z.
		aMinusB := s.w / (s.z + math.Sqrt(s.z*s.z-1.0))
		alpha = math.Exp(-aMinusB*dt) + math.Exp(-(s.z*s.w+s.d)*dt)
	}

	denom := 1.0 + beta - alpha
	if denom <= 1e-6 || math.IsNaN(denom) || math.IsInf(denom, 0) {
		return s.k1, clampK2
	}

	t2 := dt / denom
	k1Stable = (1.0 - beta) * t2
	k2Stable = dt * t2
	return k1Stable, k2Stable
}

// Spring2D is a stateful second-order spring-damper filter for 2D vectors.
type Spring2D struct {
	sx *Spring1D
	sy *Spring1D
}

// NewSpring2D constructs a Spring2D initialized at rest at x0.
func NewSpring2D(x0 [2]float64, params DynamicsParams) *Spring2D {
	return &Spring2D{
		sx: NewSpring1D(x0[0], params),
		sy: NewSpring1D(x0[1], params),
	}
}

// SetParams updates the dynamics parameters for both axes while preserving state.
func (s *Spring2D) SetParams(params DynamicsParams) {
	s.sx.SetParams(params)
	s.sy.SetParams(params)
}

// Params returns the active sanitized dynamics parameters.
func (s *Spring2D) Params() DynamicsParams {
	return s.sx.Params()
}

// Reset snaps both axes to x0 with zero velocity.
func (s *Spring2D) Reset(x0 [2]float64) {
	s.sx.Reset(x0[0])
	s.sy.Reset(x0[1])
}

// Value returns the current filtered 2D position.
func (s *Spring2D) Value() [2]float64 {
	return [2]float64{s.sx.Value(), s.sy.Value()}
}

// Velocity returns the current filtered 2D velocity.
func (s *Spring2D) Velocity() [2]float64 {
	return [2]float64{s.sx.Velocity(), s.sy.Velocity()}
}

// Update advances both axes by dt seconds toward 2D target x.
func (s *Spring2D) Update(dt float64, x [2]float64) [2]float64 {
	return [2]float64{
		s.sx.Update(dt, x[0]),
		s.sy.Update(dt, x[1]),
	}
}

// UpdateWithVelocity advances both axes by dt seconds toward x with explicit velocity xd.
func (s *Spring2D) UpdateWithVelocity(dt float64, x, xd [2]float64) [2]float64 {
	return [2]float64{
		s.sx.UpdateWithVelocity(dt, x[0], xd[0]),
		s.sy.UpdateWithVelocity(dt, x[1], xd[1]),
	}
}

// FilterTrack processes an offline scalar animation curve (times, values)
// through a second-order spring-damper filter. Useful for baking secondary
// motion directly into animation keyframes.
//
// If len(times) and len(values) differ, the shorter length is processed.
// Non-positive time deltas leave the filter state unchanged at that sample.
func FilterTrack(times, values []float64, params DynamicsParams) []float64 {
	n := len(values)
	if len(times) < n {
		n = len(times)
	}
	if n == 0 {
		return nil
	}

	out := make([]float64, n)
	sp := NewSpring1D(values[0], params)
	out[0] = sp.Value()

	for i := 1; i < n; i++ {
		dt := times[i] - times[i-1]
		out[i] = sp.Update(dt, values[i])
	}
	return out
}
