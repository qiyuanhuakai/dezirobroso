package windtunnel

import (
	"math"
	"testing"

	"dezirobroso/internal/collision2d"
)

func hasFinding(findings []Finding, code string) bool {
	for _, f := range findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func TestListAndSampleAllImpulses(t *testing.T) {
	impulses := ListImpulses()
	if len(impulses) != 4 {
		t.Fatalf("expected 4 impulses, got %d", len(impulses))
	}

	want := map[ImpulseKind]bool{
		ImpulseHeadFlickStop: false,
		ImpulseJumpLand:      false,
		ImpulseGustPulse:     false,
		ImpulseSteadyBreeze:  false,
	}
	for _, kind := range impulses {
		if _, ok := want[kind]; !ok {
			t.Fatalf("unexpected impulse kind %q", kind)
		}
		want[kind] = true

		sawActive := false
		sawMotion := false
		for i := 0; i <= 100; i++ {
			ts := float64(i) * 0.02
			s := SampleImpulse(kind, ts, 1.0)
			if s.ExcitationActive {
				sawActive = true
			}
			if math.Hypot(s.RootOffset[0], s.RootOffset[1]) > 0.1 ||
				math.Abs(s.RootAngleRad) > 0.01 ||
				math.Hypot(s.Wind[0], s.Wind[1]) > 1.0 {
				sawMotion = true
			}
		}
		if !sawActive {
			t.Errorf("impulse %q never reported ExcitationActive", kind)
		}
		if !sawMotion {
			t.Errorf("impulse %q produced zero excitation", kind)
		}

		// Verify Simulate accepts every listed impulse.
		rep, err := Simulate(SimulationRequest{
			Impulse:     kind,
			DurationSec: 2.0,
			FPS:         30,
			Amplitude:   1.0,
			Pendulums: []PendulumInput{{
				ID:            "hair_main",
				PartID:        "hair_main",
				Anchor:        [2]float64{200, 100},
				LengthPx:      120,
				Frequency:     1.4,
				AngleDamping:  0.65,
				LengthDamping: 0.70,
				Gravity:       1.0,
				Gain:          1.0,
			}},
		})
		if err != nil {
			t.Fatalf("Simulate(%q) failed: %v", kind, err)
		}
		if rep.FrameCount != 60 {
			t.Errorf("Simulate(%q): expected 60 frames, got %d", kind, rep.FrameCount)
		}
		if len(rep.Waveform) != rep.FrameCount {
			t.Errorf("Simulate(%q): waveform length %d != FrameCount %d", kind, len(rep.Waveform), rep.FrameCount)
		}
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("missing impulse %q from ListImpulses", k)
		}
	}
}

func TestSimulateUnknownImpulseError(t *testing.T) {
	_, err := Simulate(SimulationRequest{Impulse: ImpulseKind("hurricane")})
	if err == nil {
		t.Fatalf("expected error for unknown impulse kind")
	}
}

func TestUnderdampedPendulumFlagsOscillationAndSlowSettling(t *testing.T) {
	rep, err := Simulate(SimulationRequest{
		Impulse:     ImpulseHeadFlickStop,
		DurationSec: 2.0,
		FPS:         30,
		Amplitude:   1.0,
		Pendulums: []PendulumInput{{
			ID:            "bouncy_hair",
			PartID:        "bouncy_hair",
			Anchor:        [2]float64{200, 100},
			LengthPx:      130,
			Frequency:     2.2,
			AngleDamping:  0.04,
			LengthDamping: 0.05,
			Gravity:       1.0,
			Gain:          1.0,
		}},
	})
	if err != nil {
		t.Fatalf("Simulate failed: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected underdamped pendulum to fail diagnostics, got Passed=true")
	}
	if !hasFinding(rep.Findings, FindingExcessiveOscillation) {
		t.Errorf("expected %s finding, got %+v", FindingExcessiveOscillation, rep.Findings)
	}
	if !hasFinding(rep.Findings, FindingSlowSettling) {
		t.Errorf("expected %s finding, got %+v", FindingSlowSettling, rep.Findings)
	}
	if rep.MaxReboundCount <= 4 {
		t.Errorf("expected MaxReboundCount > 4, got %d", rep.MaxReboundCount)
	}
	if rep.MaxSettlingTimeSec <= 1.2 {
		t.Errorf("expected MaxSettlingTimeSec > 1.2, got %.3f", rep.MaxSettlingTimeSec)
	}
}

func TestWellDampedPendulumPassesCleanly(t *testing.T) {
	rep, err := Simulate(SimulationRequest{
		Impulse:     ImpulseHeadFlickStop,
		DurationSec: 2.0,
		FPS:         30,
		Amplitude:   1.0,
		Pendulums: []PendulumInput{{
			ID:            "silky_hair",
			PartID:        "silky_hair",
			Anchor:        [2]float64{200, 100},
			LengthPx:      130,
			Frequency:     1.6,
			AngleDamping:  0.70,
			LengthDamping: 0.75,
			Gravity:       1.0,
			Gain:          1.0,
		}},
	})
	if err != nil {
		t.Fatalf("Simulate failed: %v", err)
	}
	if !rep.Passed {
		t.Fatalf("expected well-damped pendulum to pass, got findings: %+v", rep.Findings)
	}
	if len(rep.Findings) != 0 {
		t.Errorf("expected zero findings, got %+v", rep.Findings)
	}
	if rep.MaxTipBendDeg < 5.0 {
		t.Errorf("expected noticeable tip bend >= 5 deg, got %.2f", rep.MaxTipBendDeg)
	}
	if rep.MaxSettlingTimeSec > 1.0 {
		t.Errorf("expected fast settling <= 1.0s, got %.2f", rep.MaxSettlingTimeSec)
	}
}

func TestDivergingPendulumFlagsUnstable(t *testing.T) {
	rep, err := Simulate(SimulationRequest{
		Impulse:     ImpulseHeadFlickStop,
		DurationSec: 2.0,
		FPS:         30,
		Amplitude:   1.0,
		Pendulums: []PendulumInput{{
			ID:           "bad_gain",
			PartID:       "bad_gain",
			Anchor:       [2]float64{200, 100},
			LengthPx:     120,
			Frequency:    2.0,
			AngleDamping: -0.8,
			Gravity:      1.0,
			Gain:         1.0,
		}},
	})
	if err != nil {
		t.Fatalf("Simulate failed: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected unstable pendulum to fail")
	}
	if !hasFinding(rep.Findings, FindingUnstableDivergence) {
		t.Errorf("expected %s, got %+v", FindingUnstableDivergence, rep.Findings)
	}
}

func TestCollidingChainTriggersShoulderClipping(t *testing.T) {
	field := &collision2d.Field{
		Colliders: []collision2d.Collider{{
			ID:     "shoulder_R",
			Kind:   collision2d.ColliderCapsule,
			Role:   "shoulder_R",
			A:      [2]float64{215, 220},
			B:      [2]float64{290, 240},
			Radius: 28,
		}},
	}
	rep, err := Simulate(SimulationRequest{
		Impulse:     ImpulseGustPulse,
		DurationSec: 2.0,
		FPS:         30,
		Amplitude:   1.0,
		Colliders:   field,
		Chains: []ChainInput{{
			PartID: "side_hair_R",
			Config: collision2d.ChainConfig{
				RestPoints: [][2]float64{
					{200, 100},
					{200, 145},
					{200, 190},
					{200, 235},
					{200, 280},
				},
				ParticleRadius: 6,
				Gravity:        [2]float64{0, 980},
				Damping:        2.8,
				Stiffness:      0.35,
				Friction:       0.25,
			},
		}},
	})
	if err != nil {
		t.Fatalf("Simulate failed: %v", err)
	}
	if rep.MaxShoulderPenetrationPx <= 1.0 {
		t.Fatalf("expected pre-resolution penetration > 1.0 px, got %.3f", rep.MaxShoulderPenetrationPx)
	}
	if !hasFinding(rep.Findings, FindingShoulderClipping) {
		t.Errorf("expected %s finding, got %+v", FindingShoulderClipping, rep.Findings)
	}
	if rep.Passed {
		t.Errorf("expected colliding chain report Passed=false")
	}
}

func TestRenderDiagnosticStripDimensionsAndContent(t *testing.T) {
	field := &collision2d.Field{
		Colliders: []collision2d.Collider{
			{
				ID:     "head",
				Kind:   collision2d.ColliderCircle,
				Role:   "head",
				A:      [2]float64{200, 120},
				Radius: 48,
			},
			{
				ID:     "shoulder_R",
				Kind:   collision2d.ColliderCapsule,
				Role:   "shoulder_R",
				A:      [2]float64{220, 220},
				B:      [2]float64{285, 240},
				Radius: 24,
			},
		},
	}

	rep, err := Simulate(SimulationRequest{
		Impulse:     ImpulseHeadFlickStop,
		DurationSec: 2.0,
		FPS:         30,
		Amplitude:   1.0,
		Colliders:   field,
		Chains: []ChainInput{{
			PartID: "hair_back",
			Config: collision2d.ChainConfig{
				RestPoints: [][2]float64{
					{200, 90},
					{200, 140},
					{200, 190},
					{200, 240},
				},
				ParticleRadius: 5,
				Gravity:        [2]float64{0, 980},
				Damping:        3.2,
				Stiffness:      0.4,
				Friction:       0.2,
			},
		}},
		Pendulums: []PendulumInput{{
			ID:           "bangs",
			PartID:       "bangs",
			Anchor:       [2]float64{200, 95},
			LengthPx:     90,
			Frequency:    1.6,
			AngleDamping: 0.72,
			Gravity:      1.0,
			Gain:         1.0,
		}},
	})
	if err != nil {
		t.Fatalf("Simulate failed: %v", err)
	}

	// Default dimensions (1280x360).
	img, err := RenderDiagnosticStrip(rep, field, StripOptions{})
	if err != nil {
		t.Fatalf("RenderDiagnosticStrip(default) failed: %v", err)
	}
	if img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 360 {
		t.Fatalf("expected default 1280x360, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
	}

	// Check image is non-blank (contains multiple distinct colors).
	seen := make(map[uint32]struct{})
	for y := 0; y < img.Bounds().Dy(); y += 2 {
		for x := 0; x < img.Bounds().Dx(); x += 2 {
			c := img.NRGBAAt(x, y)
			key := uint32(c.R)<<24 | uint32(c.G)<<16 | uint32(c.B)<<8 | uint32(c.A)
			seen[key] = struct{}{}
		}
	}
	if len(seen) < 8 {
		t.Fatalf("rendered strip looks blank/uniform: only %d distinct colors", len(seen))
	}

	// Custom dimensions.
	custom, err := RenderDiagnosticStrip(rep, field, StripOptions{
		Width:  960,
		Height: 280,
		Panels: 6,
		Title:  "TEST STRIP",
	})
	if err != nil {
		t.Fatalf("RenderDiagnosticStrip(custom) failed: %v", err)
	}
	if custom.Bounds().Dx() != 960 || custom.Bounds().Dy() != 280 {
		t.Fatalf("expected custom 960x280, got %dx%d", custom.Bounds().Dx(), custom.Bounds().Dy())
	}

	// Nil colliders and empty frames should also render cleanly.
	emptyImg, err := RenderDiagnosticStrip(&Report{Impulse: ImpulseGustPulse, DurationSec: 2.0, FPS: 30, Passed: true}, nil, StripOptions{})
	if err != nil {
		t.Fatalf("RenderDiagnosticStrip(empty) failed: %v", err)
	}
	if emptyImg.Bounds().Dx() != 1280 || emptyImg.Bounds().Dy() != 360 {
		t.Fatalf("expected default 1280x360 for empty report, got %dx%d", emptyImg.Bounds().Dx(), emptyImg.Bounds().Dy())
	}
}
