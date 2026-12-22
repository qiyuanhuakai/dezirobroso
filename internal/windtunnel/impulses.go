// Package windtunnel provides a pure-Go virtual wind-tunnel and impulse simulator
// with quantitative physics diagnostics and contact-sheet PNG rendering.
package windtunnel

import "math"

// ImpulseKind identifies a standard wind-tunnel or kinematic excitation profile.
type ImpulseKind string

const (
	ImpulseHeadFlickStop ImpulseKind = "head_flick_stop"
	ImpulseJumpLand      ImpulseKind = "jump_land"
	ImpulseGustPulse     ImpulseKind = "gust_pulse"
	ImpulseSteadyBreeze  ImpulseKind = "steady_breeze"
)

// ImpulseSample describes the kinematic root state and aerodynamic wind field at time t.
type ImpulseSample struct {
	TimeSec          float64    `json:"time_sec"`
	RootOffset       [2]float64 `json:"root_offset"`
	RootAngleRad     float64    `json:"root_angle_rad"`
	Wind             [2]float64 `json:"wind"`
	ExcitationActive bool       `json:"excitation_active"`
}

// ListImpulses returns all supported standard impulse profiles in deterministic order.
func ListImpulses() []ImpulseKind {
	return []ImpulseKind{
		ImpulseHeadFlickStop,
		ImpulseJumpLand,
		ImpulseGustPulse,
		ImpulseSteadyBreeze,
	}
}

func isValidImpulse(kind ImpulseKind) bool {
	switch kind {
	case ImpulseHeadFlickStop, ImpulseJumpLand, ImpulseGustPulse, ImpulseSteadyBreeze:
		return true
	default:
		return false
	}
}

// SampleImpulse evaluates the specified impulse profile at time tSec scaled by amplitude.
// Screen coordinates are assumed (+X right, +Y down).
func SampleImpulse(kind ImpulseKind, tSec, amplitude float64) ImpulseSample {
	s := ImpulseSample{TimeSec: tSec}
	if math.IsNaN(tSec) || math.IsInf(tSec, 0) || tSec < 0 {
		return s
	}
	if math.IsNaN(amplitude) || math.IsInf(amplitude, 0) {
		amplitude = 0
	}

	switch kind {
	case ImpulseHeadFlickStop:
		// Crisp lateral head flick over [0.05, 0.25]s followed by a dead stop.
		const t0, t1 = 0.05, 0.25
		u := clamp01((tSec - t0) / (t1 - t0))
		p := smootherStep(u)
		s.RootOffset = [2]float64{48.0 * amplitude * p, 0}
		s.RootAngleRad = 0.26 * amplitude * p
		s.ExcitationActive = tSec >= t0 && tSec <= t1

	case ImpulseJumpLand:
		// Upward jump, downward landing impact overshoot, and knee-cushion recovery.
		const t0, t1, t2, t3 = 0.05, 0.22, 0.36, 0.45
		var y, x, ang float64
		switch {
		case tSec < t0:
			y, x, ang = 0, 0, 0
		case tSec < t1:
			u := smootherStep((tSec - t0) / (t1 - t0))
			y = -55.0 * amplitude * u
			x = 6.0 * amplitude * math.Sin(math.Pi*u)
			ang = 0.06 * amplitude * math.Sin(math.Pi*u)
		case tSec < t2:
			u := smootherStep((tSec - t1) / (t2 - t1))
			y = amplitude * (-55.0 + 69.0*u)
			x = -8.0 * amplitude * math.Sin(math.Pi*u)
			ang = -0.09 * amplitude * math.Sin(math.Pi*u)
		case tSec < t3:
			u := smootherStep((tSec - t2) / (t3 - t2))
			y = 14.0 * amplitude * (1.0 - u)
			x = 0
			ang = 0
		default:
			y, x, ang = 0, 0, 0
		}
		s.RootOffset = [2]float64{x, y}
		s.RootAngleRad = ang
		s.ExcitationActive = tSec >= t0 && tSec <= t3

	case ImpulseGustPulse:
		// Strong bell-shaped horizontal wind gust with slight upward billow.
		const t0, t1 = 0.05, 0.50
		if tSec >= t0 && tSec <= t1 {
			u := (tSec - t0) / (t1 - t0)
			// Raised cosine squared gives smooth C1 onset and release.
			env := math.Sin(math.Pi * u)
			env *= env
			s.Wind = [2]float64{
				1800.0 * amplitude * env,
				-220.0 * amplitude * env,
			}
			s.ExcitationActive = true
		}

	case ImpulseSteadyBreeze:
		// Smooth ramp-in over [0.0, 0.30]s to a sustained gentle breeze with subtle turbulence.
		const tRamp = 0.30
		env := smootherStep(clamp01(tSec / tRamp))
		turbX := 110.0 * math.Sin(2.0*math.Pi*1.4*tSec)
		turbY := -45.0 * (0.5 + 0.5*math.Sin(2.0*math.Pi*0.9*tSec))
		s.Wind = [2]float64{
			amplitude * env * (880.0 + turbX),
			amplitude * env * turbY,
		}
		s.ExcitationActive = tSec >= 0 && tSec <= tRamp
	}

	return s
}

func smootherStep(u float64) float64 {
	u = clamp01(u)
	return u * u * u * (u*(u*6.0-15.0) + 10.0)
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
