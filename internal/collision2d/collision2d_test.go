package collision2d

import (
	"math"
	"slices"
	"testing"
)

func almostEqual(a, b, eps float64) bool {
	return math.Abs(a-b) <= eps
}

func assertSDFInvariants(t *testing.T, name string, c Collider, pt [2]float64, wantDist float64, wantNormal *[2]float64) {
	t.Helper()
	dist, normal, closest := c.SignedDistance(pt)

	if !almostEqual(dist, wantDist, 1e-9) {
		t.Errorf("%s: SignedDistance(%v) dist = %.9f, want %.9f", name, pt, dist, wantDist)
	}
	nLen := math.Hypot(normal[0], normal[1])
	if !almostEqual(nLen, 1.0, 1e-9) {
		t.Errorf("%s: normal %v length = %.9f, want 1.0", name, normal, nLen)
	}
	if wantNormal != nil {
		if !almostEqual(normal[0], wantNormal[0], 1e-9) || !almostEqual(normal[1], wantNormal[1], 1e-9) {
			t.Errorf("%s: normal = %v, want %v", name, normal, *wantNormal)
		}
	}
	// Invariant: closest == pt - normal*dist (holds for outside, surface, interior, and centerline).
	wantClosest := [2]float64{
		pt[0] - normal[0]*dist,
		pt[1] - normal[1]*dist,
	}
	if !almostEqual(closest[0], wantClosest[0], 1e-9) || !almostEqual(closest[1], wantClosest[1], 1e-9) {
		t.Errorf("%s: closest = %v, want %v", name, closest, wantClosest)
	}
	// Closest point must lie on the zero-level surface (dist == 0).
	surfDist, _, _ := c.SignedDistance(closest)
	if !almostEqual(surfDist, 0, 1e-9) {
		t.Errorf("%s: closest point %v has SDF %.9f, want 0", name, closest, surfDist)
	}
}

func TestCircleSDFAccuracy(t *testing.T) {
	c := Collider{
		ID:     "head",
		Kind:   ColliderCircle,
		Role:   "head",
		A:      [2]float64{100, 50},
		Radius: 30,
		Margin: 5, // effective radius = 35
	}

	// Exterior along +X.
	assertSDFInvariants(t, "circle_exterior", c, [2]float64{150, 50}, 15, &[2]float64{1, 0})
	// Surface along -Y.
	assertSDFInvariants(t, "circle_surface", c, [2]float64{100, 15}, 0, &[2]float64{0, -1})
	// Interior along 3-4-5 diagonal (d = 20, r = 35 -> dist = -15).
	assertSDFInvariants(t, "circle_interior", c, [2]float64{112, 66}, -15, &[2]float64{0.6, 0.8})
	// Exact center (fallback normal must be unit length, dist = -35).
	assertSDFInvariants(t, "circle_center", c, [2]float64{100, 50}, -35, nil)
}

func TestCapsuleSDFAccuracy(t *testing.T) {
	// Horizontal capsule from (0, 0) to (100, 0), radius 10, margin 2 -> effective radius 12.
	horiz := Collider{
		ID:     "shoulder_R",
		Kind:   ColliderCapsule,
		Role:   "shoulder_R",
		A:      [2]float64{0, 0},
		B:      [2]float64{100, 0},
		Radius: 10,
		Margin: 2,
	}

	// Exterior above middle.
	assertSDFInvariants(t, "horiz_exterior", horiz, [2]float64{50, -20}, 8, &[2]float64{0, -1})
	// Surface below middle.
	assertSDFInvariants(t, "horiz_surface", horiz, [2]float64{25, 12}, 0, &[2]float64{0, 1})
	// Interior above middle.
	assertSDFInvariants(t, "horiz_interior", horiz, [2]float64{40, -5}, -7, &[2]float64{0, -1})
	// Exact centerline midpoint: fallback normal must be unit perpendicular (upward [0, -1]).
	assertSDFInvariants(t, "horiz_centerline", horiz, [2]float64{50, 0}, -12, &[2]float64{0, -1})
	// Exact endpoint A on centerline.
	assertSDFInvariants(t, "horiz_endA_center", horiz, [2]float64{0, 0}, -12, &[2]float64{0, -1})
	// Endcap A exterior: (-9, -12) is 15 away from A=(0,0) -> dist = 3.
	assertSDFInvariants(t, "horiz_endcapA", horiz, [2]float64{-9, -12}, 3, &[2]float64{-0.6, -0.8})
	// Endcap B exterior: (116, 12) is 20 away from B=(100,0) -> dist = 8.
	assertSDFInvariants(t, "horiz_endcapB", horiz, [2]float64{116, 12}, 8, &[2]float64{0.8, 0.6})
	// Endcap B interior: (106, 0) is 6 away from B -> dist = -6.
	assertSDFInvariants(t, "horiz_endcapB_in", horiz, [2]float64{106, 0}, -6, &[2]float64{1, 0})

	// Diagonal capsule (3-4-5 direction) to verify rotated perpendicular fallback & projection.
	diag := Collider{
		ID:     "diag",
		Kind:   ColliderCapsule,
		A:      [2]float64{10, 20},
		B:      [2]float64{40, 60}, // vector (30, 40), length 50, unit (0.6, 0.8), upward perp (0.8, -0.6)
		Radius: 15,
	}
	assertSDFInvariants(t, "diag_centerline", diag, [2]float64{25, 40}, -15, &[2]float64{0.8, -0.6})
	// Perpendicular offset of 10 along (-0.8, 0.6) from midpoint (25, 40) -> (17, 46), interior dist = -5.
	assertSDFInvariants(t, "diag_interior", diag, [2]float64{17, 46}, -5, &[2]float64{-0.8, 0.6})

	// Degenerate zero-length capsule should match circle SDF seamlessly.
	degen := Collider{
		ID:     "degen",
		Kind:   ColliderCapsule,
		A:      [2]float64{5, 5},
		B:      [2]float64{5, 5},
		Radius: 10,
	}
	assertSDFInvariants(t, "degen_exterior", degen, [2]float64{15, 5}, 0, &[2]float64{1, 0})
	assertSDFInvariants(t, "degen_center", degen, [2]float64{5, 5}, -10, nil)
}

func TestFieldResolvePointMultiCollider(t *testing.T) {
	// Two overlapping circles forming a crease at x=0.
	field := &Field{
		Colliders: []Collider{
			{ID: "left", Kind: ColliderCircle, A: [2]float64{-12, 0}, Radius: 20},
			{ID: "right", Kind: ColliderCircle, A: [2]float64{12, 0}, Radius: 20},
		},
	}

	// Point inside the overlap crease slightly above Y=0 (y = -2).
	resolved, hitID, pen := field.ResolvePoint([2]float64{0, -2}, 3)
	if hitID == "" {
		t.Fatalf("expected collision hitID, got empty")
	}
	if pen <= 0 {
		t.Fatalf("expected positive penetration, got %.6f", pen)
	}
	// Resolved point must have negligible penetration against BOTH colliders.
	for _, c := range field.Colliders {
		d, _, _ := c.SignedDistance(resolved)
		if rem := 3 - d; rem > 1e-4 {
			t.Errorf("residual penetration into %s after ResolvePoint: %.6f (resolved=%v)", c.ID, rem, resolved)
		}
	}

	// Non-colliding point must pass through unchanged.
	freePt := [2]float64{0, -40}
	out, id, p := field.ResolvePoint(freePt, 3)
	if id != "" || p != 0 || out != freePt {
		t.Errorf("free point unexpectedly modified: out=%v id=%q pen=%.6f", out, id, p)
	}

	// Nil field safety.
	var nilField *Field
	out, id, p = nilField.ResolvePoint(freePt, 3)
	if id != "" || p != 0 || out != freePt {
		t.Errorf("nil field unexpectedly modified point: out=%v id=%q pen=%.6f", out, id, p)
	}
}

func TestChainSolverSlidesAroundTiltedShoulder(t *testing.T) {
	// Tilted right shoulder capsule sloping downward-outward from neck (100, 140) to shoulder tip (190, 195).
	shoulder := Collider{
		ID:     "shoulder_R",
		Kind:   ColliderCapsule,
		Role:   "shoulder_R",
		A:      [2]float64{100, 140},
		B:      [2]float64{190, 195},
		Radius: 24,
	}
	torso := Collider{
		ID:     "torso",
		Kind:   ColliderCapsule,
		Role:   "torso",
		A:      [2]float64{80, 160},
		B:      [2]float64{80, 320},
		Radius: 55,
	}
	field := &Field{Colliders: []Collider{shoulder, torso}}

	// Long hair strand (16 nodes, 18px segments = 270px total length) anchored near the side
	// of the head (130, 40), starting above the tilted shoulder capsule so gravity drops it
	// directly onto the shoulder slope and slides it cleanly outward and down past the tip.
	const numNodes = 16
	const segLen = 18.0
	rest := make([][2]float64, numNodes)
	for i := 0; i < numNodes; i++ {
		rest[i] = [2]float64{130 + float64(i)*7.5, 40 + float64(i)*math.Sqrt(segLen*segLen-7.5*7.5)}
	}

	cfg := ChainConfig{
		RestPoints:     rest,
		ParticleRadius: 4.0,
		Gravity:        [2]float64{0, 980},
		Damping:        1.8,
		Stiffness:      0.25,
		Friction:       0.10,
		Substeps:       4,
		Iterations:     8,
	}
	solver, err := NewChainSolver(cfg)
	if err != nil {
		t.Fatalf("NewChainSolver failed: %v", err)
	}

	// Simulate 2.5 seconds at 60 FPS so the hair drops onto and drapes/slides cleanly around the shoulder.
	const dt = 1.0 / 60.0
	var pts [][2]float64
	for step := 0; step < 150; step++ {
		pts = solver.Step(dt, rest[0], 0, field)
	}

	// 1. Verify final max penetration across every non-root particle is < 1e-3 px.
	maxPen := 0.0
	for i := 1; i < len(pts); i++ {
		for _, c := range field.Colliders {
			dist, _, _ := c.SignedDistance(pts[i])
			pen := cfg.ParticleRadius - dist
			if pen > maxPen {
				maxPen = pen
			}
		}
	}
	if maxPen >= 1e-3 {
		t.Errorf("final max penetration = %.6f px, want < 1e-3 px", maxPen)
	}

	// 2. Verify hair slid outward past the shoulder rather than clipping straight down through x=130.
	tip := pts[len(pts)-1]
	if tip[0] <= 190 {
		t.Errorf("expected hair tip to drape/slide outward around shoulder (x > 190), got tip=%v", tip)
	}
	if tip[1] <= 220 {
		t.Errorf("expected hair tip to hang below shoulder slope (y > 220), got tip=%v", tip)
	}

	// 3. Verify stretch integrity: segment lengths stay within 2% of rest lengths.
	for i := 0; i < len(pts)-1; i++ {
		wantLen := math.Hypot(rest[i+1][0]-rest[i][0], rest[i+1][1]-rest[i][1])
		gotLen := math.Hypot(pts[i+1][0]-pts[i][0], pts[i+1][1]-pts[i][1])
		relErr := math.Abs(gotLen-wantLen) / wantLen
		if relErr > 0.02 {
			t.Errorf("segment %d length %.3f vs rest %.3f (relErr %.4f > 0.02)", i, gotLen, wantLen, relErr)
		}
	}

	// 4. Verify Reset restores exact rest pose.
	solver.Reset()
	resetPts := solver.Points()
	for i := range rest {
		if resetPts[i] != rest[i] {
			t.Fatalf("Reset() point[%d] = %v, want %v", i, resetPts[i], rest[i])
		}
	}

	// 5. Straight-vertical hair starting above the tilted shoulder and lowering onto it
	// slides cleanly outward around the shoulder tip with < 1e-3 px final penetration.
	vertRest := make([][2]float64, 15)
	for i := range vertRest {
		vertRest[i] = [2]float64{145, -140 + float64(i)*18}
	}
	vertSolver, err := NewChainSolver(ChainConfig{
		RestPoints:     vertRest,
		ParticleRadius: 4.0,
		Gravity:        [2]float64{0, 980},
		Damping:        1.5,
		Stiffness:      0.2,
		Friction:       0.08,
	})
	if err != nil {
		t.Fatalf("NewChainSolver(vertical): %v", err)
	}
	var vertPts [][2]float64
	for step := 0; step < 180; step++ {
		tFrac := math.Min(1.0, float64(step+1)/60.0)
		rootY := -140 + 160*tFrac // smoothly lower root from y=-140 to y=20
		vertPts = vertSolver.Step(dt, [2]float64{145, rootY}, 0, field)
	}
	vertMaxPen := 0.0
	for i := 1; i < len(vertPts); i++ {
		for _, c := range field.Colliders {
			dist, _, _ := c.SignedDistance(vertPts[i])
			if pen := 4.0 - dist; pen > vertMaxPen {
				vertMaxPen = pen
			}
		}
	}
	if vertMaxPen >= 1e-3 {
		t.Errorf("vertical hair final max penetration = %.6f px, want < 1e-3 px", vertMaxPen)
	}
	if vertPts[len(vertPts)-1][0] <= 190 {
		t.Errorf("expected vertical hair to slide outward around shoulder (x > 190), got tip=%v", vertPts[len(vertPts)-1])
	}
}

func TestChainSolverFrictionAndValidation(t *testing.T) {
	// Tilted ramp capsule: a slack strand draped across a 35° slope slides further down-ramp (+X)
	// with low friction than with high friction.
	ramp := &Field{
		Colliders: []Collider{
			{ID: "ramp", Kind: ColliderCapsule, A: [2]float64{0, 40}, B: [2]float64{180, 165}, Radius: 18},
		},
	}
	rest := [][2]float64{
		{40, 0},
		{48, 22},
		{58, 42},
		{72, 58},
		{88, 72},
		{104, 86},
	}

	run := func(friction float64) [][2]float64 {
		s, err := NewChainSolver(ChainConfig{
			RestPoints:     rest,
			ParticleRadius: 3,
			Gravity:        [2]float64{0, 800},
			Damping:        0.5,
			Stiffness:      0.1,
			Friction:       friction,
		})
		if err != nil {
			t.Fatalf("NewChainSolver(friction=%.2f): %v", friction, err)
		}
		var out [][2]float64
		for i := 0; i < 40; i++ {
			out = s.Step(1.0/60.0, rest[0], 0, ramp)
		}
		return out
	}

	lowFric := run(0.02)
	highFric := run(0.95)
	// Measure total tangential slide distance from rest along the ramp.
	slideDist := func(pts [][2]float64) float64 {
		tip := pts[len(pts)-1]
		rTip := rest[len(rest)-1]
		return math.Hypot(tip[0]-rTip[0], tip[1]-rTip[1])
	}
	if slideDist(lowFric) <= slideDist(highFric) {
		t.Errorf("expected low-friction slide distance (%.2f) > high-friction slide distance (%.2f) (lowTip=%v, highTip=%v)",
			slideDist(lowFric), slideDist(highFric), lowFric[len(lowFric)-1], highFric[len(highFric)-1])
	}

	// Root angle tilt should deflect a stiff chain without gravity.
	stiffRest := [][2]float64{{0, 0}, {0, 20}, {0, 40}}
	stiffSolver, err := NewChainSolver(ChainConfig{
		RestPoints: stiffRest,
		Stiffness:  0.9,
		Damping:    3.0,
	})
	if err != nil {
		t.Fatalf("NewChainSolver stiff: %v", err)
	}
	var tilted [][2]float64
	for i := 0; i < 60; i++ {
		tilted = stiffSolver.Step(1.0/60.0, [2]float64{10, 5}, 0.5, nil)
	}
	// Rotating (0, 1) by +0.5 rad produces (-sin(0.5), cos(0.5)) -> negative X relative to root (10, 5).
	if tilted[1][0] >= 10 {
		t.Errorf("expected rootAngleRad=+0.5 to tilt particle 1 to x < 10, got %v", tilted[1])
	}

	// Validation error cases.
	if _, err := NewChainSolver(ChainConfig{RestPoints: [][2]float64{{0, 0}}}); err == nil {
		t.Errorf("expected error for <2 rest points")
	}
	if _, err := NewChainSolver(ChainConfig{RestPoints: [][2]float64{{1, 1}, {1, 1}}}); err == nil {
		t.Errorf("expected error for coincident consecutive rest points")
	}
	if _, err := NewChainSolver(ChainConfig{RestPoints: stiffRest, ParticleRadius: -1}); err == nil {
		t.Errorf("expected error for negative ParticleRadius")
	}
}

func TestAutoBodyColliders(t *testing.T) {
	// Case 1: Typical VTuber part bounds ("face", "neck", "torso", "arm_L", "arm_R") without explicit shoulder parts.
	partBounds := map[string][4]float64{
		"part_face":  {412, 100, 612, 300},
		"part_neck":  {482, 290, 542, 360},
		"part_torso": {392, 350, 632, 680},
		"part_arm_l": {320, 365, 400, 640},
		"part_arm_r": {624, 365, 704, 640},
	}
	partRoles := map[string]string{
		"part_face":  "face",
		"part_neck":  "neck",
		"part_torso": "torso",
		"part_arm_l": "arm_L",
		"part_arm_r": "arm_R",
	}

	field := AutoBodyColliders(partBounds, partRoles)
	if field == nil {
		t.Fatalf("AutoBodyColliders returned nil")
	}

	byRole := make(map[string]Collider)
	for _, c := range field.Colliders {
		byRole[c.Role] = c
		if c.Radius <= 0 || math.IsNaN(c.Radius) || math.IsInf(c.Radius, 0) {
			t.Errorf("collider %q has invalid radius %v", c.ID, c.Radius)
		}
		if !isFinite2(c.A) || !isFinite2(c.B) {
			t.Errorf("collider %q has non-finite endpoints A=%v B=%v", c.ID, c.A, c.B)
		}
	}

	wantRoles := []string{"head", "neck", "shoulder_L", "shoulder_R", "torso", "arm_L", "arm_R"}
	for _, r := range wantRoles {
		c, ok := byRole[r]
		if !ok {
			t.Errorf("missing expected collider role %q", r)
			continue
		}
		if r == "head" && c.Kind != ColliderCircle {
			t.Errorf("head collider Kind = %q, want %q", c.Kind, ColliderCircle)
		}
		if r != "head" && c.Kind != ColliderCapsule {
			t.Errorf("%s collider Kind = %q, want %q", r, c.Kind, ColliderCapsule)
		}
	}

	// Verify anatomical ordering: head above neck above torso, shoulder_L left of torso center, shoulder_R right.
	head := byRole["head"]
	neck := byRole["neck"]
	torso := byRole["torso"]
	shL := byRole["shoulder_L"]
	shR := byRole["shoulder_R"]

	if !(head.A[1] < neck.A[1] && neck.B[1] < torso.B[1]) {
		t.Errorf("unexpected vertical order: head=%v neck=(%v,%v) torso=(%v,%v)", head.A, neck.A, neck.B, torso.A, torso.B)
	}
	if !(shL.B[0] < torso.A[0] && shR.B[0] > torso.A[0]) {
		t.Errorf("unexpected shoulder X positions relative to torso center %.1f: L=%v R=%v", torso.A[0], shL.B, shR.B)
	}
	// Shoulders should slope downward outward (B.Y >= A.Y).
	if shL.B[1] < shL.A[1] || shR.B[1] < shR.A[1] {
		t.Errorf("expected shoulders to slope outward-downward: L=(%v->%v) R=(%v->%v)", shL.A, shL.B, shR.A, shR.B)
	}

	// Case 2: Minimal head + torso only should still synthesize head, neck, shoulder_L, shoulder_R, torso.
	minimal := AutoBodyColliders(
		map[string][4]float64{
			"h": {100, 0, 200, 100},
			"t": {80, 120, 220, 320},
		},
		map[string]string{
			"h": "head",
			"t": "torso",
		},
	)
	minRoles := make([]string, 0, len(minimal.Colliders))
	for _, c := range minimal.Colliders {
		minRoles = append(minRoles, c.Role)
	}
	for _, req := range []string{"head", "neck", "shoulder_L", "shoulder_R", "torso"} {
		if !slices.Contains(minRoles, req) {
			t.Errorf("minimal AutoBodyColliders missing synthesized role %q (got %v)", req, minRoles)
		}
	}
}

func TestAuditAndClampSwing(t *testing.T) {
	// Character face/head circle on the left (x=100, y=100, r=45) and shoulder capsule below-left.
	// Side hair hangs vertically from pivot (180, 70) down to (180, 190), clear of both colliders at 0°.
	// Swinging inward (+angle rotates (0, +dy) to (-dy*sin, +dy*cos), moving LEFT into face/shoulder!)
	// Swinging outward (-angle moves RIGHT away from face/shoulder -> unobstructed!).
	field := &Field{
		Colliders: []Collider{
			{ID: "head", Kind: ColliderCircle, Role: "head", A: [2]float64{100, 100}, Radius: 45},
			{ID: "shoulder_R", Kind: ColliderCapsule, Role: "shoulder_R", A: [2]float64{105, 165}, B: [2]float64{145, 185}, Radius: 18},
		},
	}

	samples := [][2]float64{
		{180, 100},
		{180, 130},
		{180, 160},
		{180, 190},
	}

	spec := SwingSpec{
		PartID:               "hair_side_R",
		Pivot:                [2]float64{180, 70},
		SamplePoints:         samples,
		RequestedMaxAngleDeg: 35,
		ParticleRadius:       4,
	}

	res := AuditAndClampSwing(spec, field)
	if res.PartID != "hair_side_R" {
		t.Errorf("PartID = %q, want hair_side_R", res.PartID)
	}
	if !res.Clipped {
		t.Fatalf("expected Clipped == true, got false")
	}
	if res.MaxPenetrationPx <= 0 {
		t.Errorf("expected MaxPenetrationPx > 0, got %.6f", res.MaxPenetrationPx)
	}
	if len(res.CollidingIDs) == 0 {
		t.Errorf("expected non-empty CollidingIDs")
	}
	if !slices.Contains(res.CollidingIDs, "head") && !slices.Contains(res.CollidingIDs, "shoulder_R") {
		t.Errorf("expected head or shoulder_R in CollidingIDs, got %v", res.CollidingIDs)
	}
	if !(res.SafePosAngleDeg > 0 && res.SafePosAngleDeg < spec.RequestedMaxAngleDeg) {
		t.Errorf("expected 0 < SafePosAngleDeg < 35, got %.4f", res.SafePosAngleDeg)
	}
	if !almostEqual(res.SafeNegAngleDeg, spec.RequestedMaxAngleDeg, 1e-9) {
		t.Errorf("expected unobstructed negative side SafeNegAngleDeg = %.2f, got %.4f", spec.RequestedMaxAngleDeg, res.SafeNegAngleDeg)
	}
	if !almostEqual(res.SafeMaxAngleDeg, math.Min(res.SafePosAngleDeg, res.SafeNegAngleDeg), 1e-9) {
		t.Errorf("SafeMaxAngleDeg %.4f != min(Pos=%.4f, Neg=%.4f)", res.SafeMaxAngleDeg, res.SafePosAngleDeg, res.SafeNegAngleDeg)
	}

	// Re-audit with SafeMaxAngleDeg MUST report 0 penetration and Clipped == false!
	clampedSpec := spec
	clampedSpec.RequestedMaxAngleDeg = res.SafeMaxAngleDeg
	reaudit := AuditAndClampSwing(clampedSpec, field)
	if reaudit.Clipped {
		t.Errorf("re-audit with SafeMaxAngleDeg=%.4f unexpectedly clipped (MaxPenetrationPx=%.6f, IDs=%v)",
			res.SafeMaxAngleDeg, reaudit.MaxPenetrationPx, reaudit.CollidingIDs)
	}
	if reaudit.MaxPenetrationPx != 0 {
		t.Errorf("re-audit MaxPenetrationPx = %.9f, want 0", reaudit.MaxPenetrationPx)
	}
	if len(reaudit.CollidingIDs) != 0 {
		t.Errorf("re-audit CollidingIDs = %v, want empty", reaudit.CollidingIDs)
	}

	// Also verify asymmetric safe range [-SafeNegAngleDeg, +SafePosAngleDeg] has 0 penetration at both bounds.
	if pen, _ := evalSwingAngle(spec.Pivot, spec.SamplePoints, res.SafePosAngleDeg, spec.ParticleRadius, field); pen != 0 {
		t.Errorf("penetration at +SafePosAngleDeg (%.4f) = %.9f, want 0", res.SafePosAngleDeg, pen)
	}
	if pen, _ := evalSwingAngle(spec.Pivot, spec.SamplePoints, -res.SafeNegAngleDeg, spec.ParticleRadius, field); pen != 0 {
		t.Errorf("penetration at -SafeNegAngleDeg (%.4f) = %.9f, want 0", res.SafeNegAngleDeg, pen)
	}

	// Unobstructed swing far away from colliders.
	farSpec := SwingSpec{
		PartID:               "far_ribbon",
		Pivot:                [2]float64{500, 100},
		SamplePoints:         [][2]float64{{500, 150}, {500, 200}},
		RequestedMaxAngleDeg: 40,
		ParticleRadius:       5,
	}
	farRes := AuditAndClampSwing(farSpec, field)
	if farRes.Clipped || farRes.MaxPenetrationPx != 0 || farRes.SafeMaxAngleDeg != 40 {
		t.Errorf("unexpected result for unobstructed swing: %+v", farRes)
	}

	// Rest pose already inside collider -> SafeMaxAngleDeg == 0, Clipped == true.
	insideSpec := SwingSpec{
		PartID:               "inside_strand",
		Pivot:                [2]float64{100, 50},
		SamplePoints:         [][2]float64{{100, 100}},
		RequestedMaxAngleDeg: 25,
		ParticleRadius:       2,
	}
	insideRes := AuditAndClampSwing(insideSpec, field)
	if !insideRes.Clipped || insideRes.SafeMaxAngleDeg != 0 || insideRes.SafePosAngleDeg != 0 || insideRes.SafeNegAngleDeg != 0 {
		t.Errorf("expected clipped rest pose to clamp to 0°, got %+v", insideRes)
	}
}
