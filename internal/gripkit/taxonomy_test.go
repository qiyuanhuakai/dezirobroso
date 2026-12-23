package gripkit

import (
	"math"
	"testing"
)

func TestListAndGetGraspArchetypes(t *testing.T) {
	specs := ListGraspArchetypes()
	if len(specs) != 6 {
		t.Fatalf("expected 6 grasp archetypes, got %d", len(specs))
	}

	wantOrder := []GraspKind{
		GraspPowerCylinder,
		GraspTwoHandRim,
		GraspPinchPrecision,
		GraspCradlePalm,
		GraspHookCarry,
		GraspOpenPresent,
	}
	for i, want := range wantOrder {
		if specs[i].Kind != want {
			t.Errorf("index %d: got kind %q, want %q", i, specs[i].Kind, want)
		}
		got, ok := GetGraspSpec(want)
		if !ok {
			t.Errorf("GetGraspSpec(%q) returned ok=false", want)
			continue
		}
		if got.NameEN == "" || got.NameCN == "" || got.SandwichHint == "" {
			t.Errorf("spec %q missing required metadata", want)
		}
		val := ValidateAndClampHandPose(got.FingerCurlsDeg, 0)
		if !val.Valid {
			t.Errorf("default pose for %q failed validation: %v", want, val.Violations)
		}
	}

	if _, ok := GetGraspSpec(GraspKind("nonexistent")); ok {
		t.Errorf("expected nonexistent grasp kind to return false")
	}

	// Verify dual hand flag is set on two_hand_rim.
	rim, _ := GetGraspSpec(GraspTwoHandRim)
	if !rim.RequiresDualHand {
		t.Errorf("expected %q to require dual hand", GraspTwoHandRim)
	}
}

func TestResolvePropAffordance(t *testing.T) {
	tests := []struct {
		prop string
		want GraspKind
	}{
		{"prop_gamepad_back_body", GraspTwoHandRim},
		{"prop_sword_forearm_L", GraspPowerCylinder},
		{"麦克风", GraspPowerCylinder},
		{"茶杯", GraspCradlePalm},
		{"手提袋", GraspHookCarry},
		{"毛笔", GraspPinchPrecision},
		{"lantern_base", GraspCradlePalm},
		{"paper_lantern", GraspHookCarry},
		{"MY_MAGIC_CAST_EFFECT", GraspOpenPresent},
		{"completely_unknown_artifact_xyz", GraspOpenPresent},
		{"", GraspOpenPresent},
	}

	for _, tc := range tests {
		got := ResolvePropAffordance(tc.prop)
		if got.Kind != tc.want {
			t.Errorf("ResolvePropAffordance(%q) = %q, want %q", tc.prop, got.Kind, tc.want)
		}
	}
}

func TestValidateAndClampHandPose(t *testing.T) {
	// Valid anatomical pose
	valid := ValidateAndClampHandPose([5]float64{30, 45, 50, 45, 40}, 15)
	if !valid.Valid || len(valid.Violations) != 0 {
		t.Fatalf("expected valid pose, got valid=%v violations=%v", valid.Valid, valid.Violations)
	}

	// Finger hyperextension + flexion clamp + wrist overtwist
	clamped := ValidateAndClampHandPose([5]float64{-30, 120, 50, 50, 50}, 80)
	if clamped.Valid {
		t.Fatalf("expected invalid pose for out-of-ROM inputs")
	}
	if clamped.ClampedCurlsDeg[0] != MinFingerCurlDeg {
		t.Errorf("thumb curl = %.2f, want %.2f", clamped.ClampedCurlsDeg[0], MinFingerCurlDeg)
	}
	if clamped.ClampedCurlsDeg[1] != MaxFingerCurlDeg {
		t.Errorf("index curl = %.2f, want %.2f", clamped.ClampedCurlsDeg[1], MaxFingerCurlDeg)
	}
	if clamped.ClampedWristDeg != MaxWristAngleDeg {
		t.Errorf("wrist = %.2f, want %.2f", clamped.ClampedWristDeg, MaxWristAngleDeg)
	}
	if len(clamped.Violations) < 3 {
		t.Errorf("expected at least 3 violations, got %d: %v", len(clamped.Violations), clamped.Violations)
	}

	// Tendon coupling: |middle - ring| > 35°
	mr := ValidateAndClampHandPose([5]float64{20, 30, 80, 10, 10}, 0)
	if mr.Valid {
		t.Fatalf("expected invalid pose for middle-ring tendon violation")
	}
	if d := math.Abs(mr.ClampedCurlsDeg[2] - mr.ClampedCurlsDeg[3]); d > MaxTendonCouplingDeg+1e-6 {
		t.Errorf("|middle - ring| = %.2f exceeds %.0f", d, MaxTendonCouplingDeg)
	}

	// Tendon coupling: |ring - pinky| > 35° (also stresses cascaded middle-ring check)
	rp := ValidateAndClampHandPose([5]float64{20, 30, 90, 60, 0}, 0)
	if rp.Valid {
		t.Fatalf("expected invalid pose for ring-pinky tendon violation")
	}
	if d := math.Abs(rp.ClampedCurlsDeg[3] - rp.ClampedCurlsDeg[4]); d > MaxTendonCouplingDeg+1e-6 {
		t.Errorf("|ring - pinky| = %.2f exceeds %.0f", d, MaxTendonCouplingDeg)
	}
	if d := math.Abs(rp.ClampedCurlsDeg[2] - rp.ClampedCurlsDeg[3]); d > MaxTendonCouplingDeg+1e-6 {
		t.Errorf("|middle - ring| after cascade = %.2f exceeds %.0f", d, MaxTendonCouplingDeg)
	}
}
