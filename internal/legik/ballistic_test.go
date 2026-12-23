package legik

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestListJumpStylesAndPresetsPassAudit(t *testing.T) {
	styles := ListJumpStyles()
	if len(styles) != 4 {
		t.Fatalf("expected 4 jump styles, got %d", len(styles))
	}

	wantPhases := []string{"anticipation", "takeoff", "flight", "impact", "recovery"}

	for _, style := range styles {
		tl, err := GenerateBallisticJump(BallisticOptions{Style: style})
		if err != nil {
			t.Fatalf("style %q: unexpected error: %v", style, err)
		}
		if tl.Style != style {
			t.Errorf("style %q: timeline.Style = %q", style, tl.Style)
		}
		if len(tl.Frames) == 0 {
			t.Fatalf("style %q: no frames generated", style)
		}

		// Verify all 5 phases appear in order.
		seen := map[string]bool{}
		lastPhaseIdx := -1
		flightCount := 0
		for _, f := range tl.Frames {
			seen[f.Phase] = true
			pIdx := -1
			for i, wp := range wantPhases {
				if f.Phase == wp {
					pIdx = i
					break
				}
			}
			if pIdx < 0 {
				t.Errorf("style %q frame %d: unknown phase %q", style, f.Index, f.Phase)
			} else if pIdx < lastPhaseIdx {
				t.Errorf("style %q frame %d: phase %q went backwards", style, f.Index, f.Phase)
			} else {
				lastPhaseIdx = pIdx
			}

			// Exact parabola check during flight: y(u) = -4*H*u*(1-u).
			if f.Phase == "flight" {
				flightCount++
				wantY := -4.0 * tl.HeightPx * f.FlightU * (1.0 - f.FlightU)
				if math.Abs(f.BodyYPx-wantY) > 1e-6 {
					t.Errorf("style %q flight frame %d (u=%.4f): BodyYPx=%.6f, want %.6f",
						style, f.Index, f.FlightU, f.BodyYPx, wantY)
				}
			}
			if f.FootGrounded && f.FootDriftPx >= 0.1 {
				t.Errorf("style %q frame %d: grounded FootDriftPx=%.4f >= 0.1", style, f.Index, f.FootDriftPx)
			}
		}
		for _, wp := range wantPhases {
			if !seen[wp] {
				t.Errorf("style %q: missing phase %q", style, wp)
			}
		}
		if flightCount == 0 {
			t.Errorf("style %q: expected flight frames", style)
		}

		// Audit must pass for all 4 presets out of the box.
		if !tl.Audit.Passed {
			t.Errorf("style %q: audit failed: %+v", style, tl.Audit)
		}
		if tl.Audit.SpeedRatio < 2.5 {
			t.Errorf("style %q: SpeedRatio=%.2f < 2.5", style, tl.Audit.SpeedRatio)
		}
		if tl.Audit.HangTimeRatio < 0.25 {
			t.Errorf("style %q: HangTimeRatio=%.2f < 0.25", style, tl.Audit.HangTimeRatio)
		}
		if tl.Audit.HairLagFrames < 2 {
			t.Errorf("style %q: HairLagFrames=%d < 2", style, tl.Audit.HairLagFrames)
		}
		if tl.Audit.GroundedFootDriftPx >= 0.1 {
			t.Errorf("style %q: GroundedFootDriftPx=%.3f >= 0.1", style, tl.Audit.GroundedFootDriftPx)
		}

		// Verify InochiTimeline never emits "Stepped".
		encoded, err := json.Marshal(tl.InochiTimeline)
		if err != nil {
			t.Fatalf("style %q: marshal InochiTimeline: %v", style, err)
		}
		if strings.Contains(string(encoded), `"Stepped"`) {
			t.Errorf("style %q: InochiTimeline unexpectedly contains Stepped interpolate_mode", style)
		}
		if loop, ok := tl.InochiTimeline["loop"].(bool); !ok || loop {
			t.Errorf("style %q: expected loop=false in InochiTimeline", style)
		}
	}
}

func TestAuditJumpKinematicsFailsOnBadTimeline(t *testing.T) {
	// Synthetic bad timeline:
	// - constant speed (linear triangle wave => SpeedRatio ≈ 1.0 < 2.5)
	// - sharp narrow tip (low HangTimeRatio)
	// - zero hair lag (HairFollow peaks on same frame as apex)
	// - drifting grounded foot (FootDriftPx = 0.8 >= 0.1)
	const nFlight = 11
	const H = 100.0
	frames := make([]BallisticFrame, nFlight)
	for i := 0; i < nFlight; i++ {
		u := float64(i) / float64(nFlight-1)
		// Linear triangle: 0 -> -H -> 0
		tri := 1.0 - math.Abs(2.0*u-1.0)
		// Square it so hang time near apex is even narrower (< 0.25).
		y := -H * tri * tri
		vel := -200.0
		if u > 0.5 {
			vel = 200.0
		}
		frames[i] = BallisticFrame{
			Index:          i,
			TimeSec:        float64(i) / 30.0,
			Phase:          "flight",
			FlightU:        u,
			BodyYPx:        y,
			VelocityYPxSec: vel,
			HairFollow:     -y / H, // zero lag
			FootGrounded:   i == 0,
			FootDriftPx:    0.8,
		}
	}

	tl := &BallisticTimeline{
		Style:       JumpCheerfulJump,
		FPS:         30,
		DurationSec: float64(nFlight-1) / 30.0,
		HeightPx:    H,
		Frames:      frames,
	}

	audit := AuditJumpKinematics(tl)
	if audit.Passed {
		t.Fatalf("expected bad synthetic timeline to fail audit, got passed: %+v", audit)
	}
	if len(audit.Issues) < 4 {
		t.Errorf("expected all 4 audit issues to trigger, got %d: %v", len(audit.Issues), audit.Issues)
	}
}
