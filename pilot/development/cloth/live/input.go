package main

import (
	"math"
	"time"
)

const (
	inputHold     = 350 * time.Millisecond
	inputRelease  = 400 * time.Millisecond
	inputRecovery = 120 * time.Millisecond
)

// Each VMC input expires independently. These values drive the solver only;
// the tracking packets forwarded to Session still carry the original values.
type clothInput struct {
	received  time.Time
	recovered time.Time
	value     float64
	from      float64
}

type clothAnchor struct {
	input clothInput
	roll  float64
}

func (s *clothInput) receive(value float64, at time.Time) {
	if s.received.IsZero() || at.Sub(s.received) > inputHold {
		s.from = s.at(at)
		s.recovered = at
	}
	s.value = value
	s.received = at
}

func (s clothInput) at(now time.Time) float64 {
	if s.received.IsZero() {
		return 0
	}
	recovery := smoothProgress(now.Sub(s.recovered), inputRecovery)
	value := s.from + (s.value-s.from)*recovery
	loss := smoothProgress(now.Sub(s.received)-inputHold, inputRelease)
	return value * (1 - loss)
}

func smoothProgress(elapsed, duration time.Duration) float64 {
	t := max(0, min(1, float64(elapsed)/float64(duration)))
	return t * t * (3 - 2*t)
}

func approach(current, target, maxStep float64) float64 {
	return current + max(-maxStep, min(maxStep, target-current))
}

// Small tracking fluctuations can drive a visible wobble in a long ribbon.
// Smooth those changes and keep the existing rate limit on deliberate tilts.
func advanceClothRoll(current, target float64) float64 {
	const quietError, fullResponseError = .55, 1.0 // degrees
	const quietResponse = .08
	delta := target - current
	blend := min(1, max(0, (math.Abs(delta)-quietError)/(fullResponseError-quietError)))
	response := quietResponse + (1-quietResponse)*blend*blend*(3-2*blend)
	return approach(current, current+delta*response, 1) // one degree per 60 Hz frame
}
