package handrig

import (
	"strings"
	"testing"

	"dezirobroso/internal/skeleton"
)

func assertNoStepped(t *testing.T, plan *HandRigPlan) {
	t.Helper()
	for _, p := range plan.Parameters {
		if strings.EqualFold(p.InterpolateMode, "Stepped") {
			t.Fatalf("parameter %q uses forbidden Stepped interpolate mode", p.Name)
		}
		if p.InterpolateMode != interpLinear && p.InterpolateMode != interpNearest {
			t.Fatalf("parameter %q has unexpected interpolate mode %q", p.Name, p.InterpolateMode)
		}
		for _, ch := range p.Channels {
			if strings.EqualFold(ch.InterpolateMode, "Stepped") {
				t.Fatalf("parameter %q channel %s.%s uses forbidden Stepped interpolate mode", p.Name, ch.PartID, ch.Property)
			}
			if ch.InterpolateMode != interpLinear && ch.InterpolateMode != interpNearest {
				t.Fatalf("parameter %q channel %s.%s has unexpected interpolate mode %q", p.Name, ch.PartID, ch.Property, ch.InterpolateMode)
			}
		}
	}
}

func assertValidSkeleton(t *testing.T, bones []skeleton.Bone) {
	t.Helper()
	sk := &skeleton.Skeleton{Name: "hand_test", Bones: bones}
	if err := sk.Validate(); err != nil {
		t.Fatalf("skeleton validation failed: %v", err)
	}
}

func paramByName(plan *HandRigPlan, name string) (ParamBindingSpec, bool) {
	for _, p := range plan.Parameters {
		if p.Name == name {
			return p, true
		}
	}
	return ParamBindingSpec{}, false
}

func TestTierAPetalMicSandwich(t *testing.T) {
	parts := []PartInput{
		{PartID: "p_palm", Name: "right_palm", Bounds: [4]float64{100, 200, 180, 280}, Pivot: [2]float64{140, 270}, Side: SideRight},
		{PartID: "p_grip", Name: "right_grip_front", Bounds: [4]float64{110, 210, 170, 260}, Pivot: [2]float64{140, 235}, Side: SideRight},
		{PartID: "p_mic", Name: "mic_prop_R", Bounds: [4]float64{120, 140, 160, 290}, Pivot: [2]float64{140, 225}, Side: SideRight},
		{PartID: "p_wave", Name: "hand-wave_R", Bounds: [4]float64{100, 195, 185, 280}, Side: SideRight},
		{PartID: "p_fist", Name: "hand_fist_R", Bounds: [4]float64{110, 210, 170, 270}, Side: SideRight},
		{PartID: "p_pinch", Name: "hand_pinch_R", Bounds: [4]float64{110, 210, 170, 270}, Side: SideRight},
		// Opposite-side part should be ignored.
		{PartID: "p_left_palm", Name: "left_palm", Bounds: [4]float64{0, 200, 80, 280}, Side: SideLeft},
	}

	opts := DefaultOptions()
	opts.Side = SideRight

	plan, err := BuildHandRigPlan(parts, opts)
	if err != nil {
		t.Fatalf("BuildHandRigPlan error: %v", err)
	}
	if plan.Tier != TierASocket {
		t.Fatalf("expected tier %q, got %q", TierASocket, plan.Tier)
	}
	if !plan.Socket.SandwichValid {
		t.Fatalf("expected valid HandSocket sandwich, got %+v", plan.Socket)
	}
	if plan.Socket.Name != "HandSocket_R" {
		t.Fatalf("expected HandSocket_R, got %q", plan.Socket.Name)
	}
	if len(plan.Socket.BackPartIDs) == 0 || len(plan.Socket.FrontPartIDs) == 0 || len(plan.Socket.PropPartIDs) != 1 {
		t.Fatalf("unexpected socket layers: %+v", plan.Socket)
	}
	if plan.Socket.PropPartIDs[0] != "p_mic" {
		t.Fatalf("expected prop p_mic, got %v", plan.Socket.PropPartIDs)
	}

	assertValidSkeleton(t, plan.Bones)
	assertNoStepped(t, plan)

	for _, name := range []string{"HandGrip_R", "HandHoldProp_R", "HandGesture_R", "HandFlip_R"} {
		p, ok := paramByName(plan, name)
		if !ok {
			t.Fatalf("missing expected parameter %q", name)
		}
		if !strings.HasPrefix(p.TrackingSource, "hand_right_") {
			t.Fatalf("parameter %q has unexpected tracking source %q", name, p.TrackingSource)
		}
	}
	if g, _ := paramByName(plan, "HandGesture_R"); g.InterpolateMode != interpNearest {
		t.Fatalf("HandGesture_R must use Nearest, got %q", g.InterpolateMode)
	}
	if f, _ := paramByName(plan, "HandFlip_R"); f.InterpolateMode != interpNearest {
		t.Fatalf("HandFlip_R must use Nearest, got %q", f.InterpolateMode)
	}
	if _, leaked := plan.DetectedParts["palm"]; !leaked || plan.DetectedParts["palm"] != "p_palm" {
		t.Fatalf("expected palm=p_palm, got %v", plan.DetectedParts)
	}
}

func makeTierBParts(side Side, overlapY float64) []PartInput {
	parts := []PartInput{
		{PartID: "palm_back", Name: "palm_back", Bounds: [4]float64{100, 200, 180, 280}, Pivot: [2]float64{140, 275}, Side: side},
		{PartID: "palm_inner", Name: "palm_inner", Bounds: [4]float64{100, 200, 180, 280}, Pivot: [2]float64{140, 275}, Side: side},
		{PartID: "thenar", Name: "thenar_pad", Bounds: [4]float64{95, 220, 125, 265}, Side: side},
		{PartID: "prop_wand", Name: "magic_prop", Bounds: [4]float64{120, 120, 150, 270}, Pivot: [2]float64{135, 195}, Side: side},
	}
	for i, f := range AllFingers {
		x0 := 100.0 + float64(i)*18.0
		x1 := x0 + 16.0
		// Prox box: Y [160, 210] (h=50, w=16).
		// Dist box overlaps prox by overlapY pixels.
		distMaxY := 160.0 + overlapY
		distMinY := distMaxY - 40.0
		parts = append(parts,
			PartInput{
				PartID: string(f) + "_p",
				Name:   string(f) + "_prox",
				Bounds: [4]float64{x0, 160, x1, 210},
				Pivot:  [2]float64{(x0 + x1) * 0.5, 205},
				Side:   side,
			},
			PartInput{
				PartID: string(f) + "_d",
				Name:   string(f) + "_dist",
				Bounds: [4]float64{x0, distMinY, x1, distMaxY},
				Pivot:  [2]float64{(x0 + x1) * 0.5, distMaxY - 4},
				Side:   side,
			},
		)
	}
	return parts
}

func TestTierB5FingerFullRig(t *testing.T) {
	// Width is 16px, overlapY=12px => ratio 0.75 >= 0.55 (no warnings).
	parts := makeTierBParts(SideLeft, 12.0)
	opts := DefaultOptions()
	opts.Side = SideLeft
	opts.IncludeFlip = true

	plan, err := BuildHandRigPlan(parts, opts)
	if err != nil {
		t.Fatalf("BuildHandRigPlan error: %v", err)
	}
	if plan.Tier != TierB5Finger {
		t.Fatalf("expected tier %q, got %q", TierB5Finger, plan.Tier)
	}
	if len(plan.Bones) != 11 {
		t.Fatalf("expected 11 FK bones, got %d", len(plan.Bones))
	}
	assertValidSkeleton(t, plan.Bones)
	assertNoStepped(t, plan)

	expectedBones := map[string]bool{
		"Wrist": false,
		"ThumbRoot": false, "ThumbMid": false,
		"IndexRoot": false, "IndexMid": false,
		"MiddleRoot": false, "MiddleMid": false,
		"RingRoot": false, "RingMid": false,
		"PinkyRoot": false, "PinkyMid": false,
	}
	for _, b := range plan.Bones {
		if _, ok := expectedBones[b.Name]; !ok {
			t.Fatalf("unexpected bone %q", b.Name)
		}
		expectedBones[b.Name] = true
	}
	for name, seen := range expectedBones {
		if !seen {
			t.Fatalf("missing expected bone %q", name)
		}
	}

	if !plan.Socket.SandwichValid || plan.Socket.Name != "HandSocket_L" {
		t.Fatalf("unexpected socket: %+v", plan.Socket)
	}
	if len(plan.CapsuleWarnings) != 0 {
		t.Fatalf("expected 0 capsule warnings, got %v", plan.CapsuleWarnings)
	}
	if len(plan.MissingRecommended) != 0 {
		t.Fatalf("expected no missing recommended parts, got %v", plan.MissingRecommended)
	}

	wantParams := []string{
		"ThumbCurl_L", "IndexCurl_L", "MiddleCurl_L", "RingCurl_L", "PinkyCurl_L",
		"FingerSpread_L",
		"HandGrip_L", "HandPinch_L", "HandPoint_L", "HandPeace_L", "HandHoldProp_L", "HandFlip_L",
	}
	for _, name := range wantParams {
		p, ok := paramByName(plan, name)
		if !ok {
			t.Fatalf("missing expected parameter %q", name)
		}
		if !strings.HasPrefix(p.TrackingSource, "hand_left_") {
			t.Fatalf("parameter %q unexpected tracking source %q", name, p.TrackingSource)
		}
	}

	flip, _ := paramByName(plan, "HandFlip_L")
	if flip.InterpolateMode != interpNearest || len(flip.Channels) != 2 {
		t.Fatalf("expected dual-face Nearest HandFlip_L with 2 channels, got %+v", flip)
	}
}

func TestCapsuleWarnings(t *testing.T) {
	// Width is 16px, overlapY=2px => ratio 0.125 < 0.55 => warnings for all 5 fingers.
	parts := makeTierBParts(SideRight, 2.0)
	plan, err := BuildHandRigPlan(parts, DefaultOptions())
	if err != nil {
		t.Fatalf("BuildHandRigPlan error: %v", err)
	}
	if len(plan.CapsuleWarnings) != 5 {
		t.Fatalf("expected 5 capsule warnings, got %d: %v", len(plan.CapsuleWarnings), plan.CapsuleWarnings)
	}
}

func TestZOrderValidation(t *testing.T) {
	parts := []PartInput{
		{PartID: "p_palm", Name: "palm_back", Bounds: [4]float64{0, 0, 50, 50}, Side: SideRight},
		{PartID: "p_grip", Name: "grip_front", Bounds: [4]float64{0, 0, 50, 50}, Side: SideRight},
		{PartID: "p_mic", Name: "mic", Bounds: [4]float64{0, 0, 20, 60}, Side: SideRight},
	}

	// Inverted socket zSort (closer than front grip).
	bad1 := DefaultOptions()
	bad1.SocketZSort = -74.0
	p1, err := BuildHandRigPlan(parts, bad1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p1.Socket.SandwichValid {
		t.Fatalf("expected SandwichValid=false for inverted socket zSort")
	}

	// Inverted thumb zSort (behind front grip).
	bad2 := DefaultOptions()
	bad2.ThumbFrontZSort = -73.0
	p2, err := BuildHandRigPlan(parts, bad2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p2.Socket.SandwichValid {
		t.Fatalf("expected SandwichValid=false for inverted thumb zSort")
	}

	// Missing front grip layer.
	noFront := parts[:1]
	p3, err := BuildHandRigPlan(noFront, DefaultOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p3.Socket.SandwichValid {
		t.Fatalf("expected SandwichValid=false when front layer missing")
	}
}

func TestClassifyCJKParts(t *testing.T) {
	parts := []PartInput{
		{PartID: "c1", Name: "右手背", Side: SideRight},
		{PartID: "c2", Name: "右手心", Side: SideRight},
		{PartID: "c3", Name: "大鱼际", Side: SideRight},
		{PartID: "c4", Name: "拇指近端", Side: SideRight},
		{PartID: "c5", Name: "食指远端", Side: SideRight},
		{PartID: "c6", Name: "麦克风", Side: SideRight},
		{PartID: "c7", Name: "无名指近节", Side: SideRight},
		{PartID: "c8", Name: "小指末节", Side: SideRight},
		{PartID: "c9", Name: "左手掌", Side: SideLeft},
	}
	got := ClassifyHandParts(parts, SideRight)
	want := map[string]string{
		"palm_back":  "c1",
		"palm_inner": "c2",
		"thenar":     "c3",
		"thumb_prox": "c4",
		"index_dist": "c5",
		"prop":       "c6",
		"ring_prox":  "c7",
		"pinky_dist": "c8",
	}
	for role, id := range want {
		if got[role] != id {
			t.Errorf("role %q: want %q, got %q (all=%v)", role, id, got[role], got)
		}
	}
	if got["palm"] == "c9" {
		t.Errorf("left-hand part c9 leaked into right-hand classification")
	}
}

func TestInvalidSideError(t *testing.T) {
	opts := DefaultOptions()
	opts.Side = Side("center")
	if _, err := BuildHandRigPlan(nil, opts); err == nil {
		t.Fatal("expected error for invalid side")
	}
}
