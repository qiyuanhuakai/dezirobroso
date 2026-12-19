package skeleton

import (
	"math"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func makeTwoBoneArm() *Skeleton {
	return &Skeleton{
		Name: "arm",
		Bones: []Bone{
			{Name: "root", X: 0, Y: 0, Length: 0},
			{Name: "upper", Parent: "root", X: 0, Y: 0, Length: 100},
			{Name: "forearm", Parent: "upper", X: 100, Y: 0, Length: 100},
			{Name: "hand", Parent: "forearm", X: 100, Y: 0, Length: 20},
		},
		IK: []IKConstraint{
			{
				Name:         "arm_ik",
				Bones:        []string{"upper", "forearm"},
				TargetX:      100,
				TargetY:      100,
				BendPositive: true,
				Mix:          1.0,
				Solver:       IKSolverTwoBone,
			},
		},
	}
}

func TestSkeletonValidate(t *testing.T) {
	s := makeTwoBoneArm()
	s.Skin = map[string]PartSkin{
		"sleeve": {
			Vertices: []VertexInfluence{
				{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "forearm", Weight: 0.5}}},
				{Weights: []BoneWeight{{Bone: "upper", Weight: 1.0}}},
			},
		},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("expected valid skeleton, got %v", err)
	}

	// Duplicate bone name.
	dup := &Skeleton{Bones: []Bone{{Name: "a"}, {Name: "a"}}}
	if err := dup.Validate(); err == nil {
		t.Fatal("expected error for duplicate bone names")
	}

	// Missing parent.
	missingParent := &Skeleton{Bones: []Bone{{Name: "a", Parent: "ghost"}}}
	if err := missingParent.Validate(); err == nil {
		t.Fatal("expected error for missing parent")
	}

	// Cycle in parent graph.
	cycle := &Skeleton{Bones: []Bone{
		{Name: "a", Parent: "b"},
		{Name: "b", Parent: "a"},
	}}
	if err := cycle.Validate(); err == nil {
		t.Fatal("expected error for cyclic hierarchy")
	}

	// Unnormalized skin weights fail validation, NormalizeWeights fixes them.
	badSkin := makeTwoBoneArm()
	badSkin.Skin = map[string]PartSkin{
		"p": {Vertices: []VertexInfluence{{Weights: []BoneWeight{{Bone: "upper", Weight: 0.3}, {Bone: "forearm", Weight: 0.3}}}}},
	}
	if err := badSkin.Validate(); err == nil {
		t.Fatal("expected error for unnormalized weights")
	}
	badSkin.NormalizeWeights()
	if err := badSkin.Validate(); err != nil {
		t.Fatalf("expected valid after NormalizeWeights, got %v", err)
	}

	// Broken IK chain.
	badIK := makeTwoBoneArm()
	badIK.IK[0].Bones = []string{"root", "forearm"} // skips upper
	if err := badIK.Validate(); err == nil {
		t.Fatal("expected error for broken IK chain")
	}

	// Target bone inside own IK chain.
	selfTarget := makeTwoBoneArm()
	selfTarget.IK[0].Target = "forearm"
	if err := selfTarget.Validate(); err == nil {
		t.Fatal("expected error when IK target is inside chain")
	}
}

func TestEvalFKHierarchyAndInheritance(t *testing.T) {
	s := &Skeleton{
		Bones: []Bone{
			{Name: "root", X: 10, Y: 20, RotationDeg: 0, ScaleX: 2, ScaleY: 2},
			{Name: "child", Parent: "root", X: 50, Y: 0, RotationDeg: 0, Length: 30},
			{Name: "no_rot", Parent: "root", X: 50, Y: 0, RotationDeg: 0, Length: 30, InheritRotation: Bool(false)},
			{Name: "no_scale", Parent: "root", X: 50, Y: 0, RotationDeg: 0, Length: 30, InheritScale: Bool(false)},
		},
	}

	pose, err := EvalFK(s, map[string]BoneTransform{
		"root": {RotationDeg: 90},
	})
	if err != nil {
		t.Fatalf("EvalFK failed: %v", err)
	}

	// Root at (10,20), rot 90 deg, scale 2: local (50,0) -> (10, 20 + 100) = (10, 120).
	child := pose.Bones["child"]
	if !almostEqual(child.Origin[0], 10, 1e-6) || !almostEqual(child.Origin[1], 120, 1e-6) {
		t.Fatalf("child origin = %v, want (10, 120)", child.Origin)
	}
	// Tip of child: length 30 scaled by 2 = 60 along +Y -> (10, 180).
	if !almostEqual(child.Tip[0], 10, 1e-6) || !almostEqual(child.Tip[1], 180, 1e-6) {
		t.Fatalf("child tip = %v, want (10, 180)", child.Tip)
	}

	// no_rot keeps world rot = 0 (points along +X), inherits scale 2 -> tip at (10 + 60, 120).
	noRot := pose.Bones["no_rot"]
	if !almostEqual(noRot.Tip[0], 70, 1e-6) || !almostEqual(noRot.Tip[1], 120, 1e-6) {
		t.Fatalf("no_rot tip = %v, want (70, 120)", noRot.Tip)
	}

	// no_scale inherits rot 90 deg, keeps scale 1 -> tip at (10, 120 + 30) = (10, 150).
	noScale := pose.Bones["no_scale"]
	if !almostEqual(noScale.Tip[0], 10, 1e-6) || !almostEqual(noScale.Tip[1], 150, 1e-6) {
		t.Fatalf("no_scale tip = %v, want (10, 150)", noScale.Tip)
	}

	// Mat2D inversion check.
	inv, err := child.World.Invert()
	if err != nil {
		t.Fatalf("Invert failed: %v", err)
	}
	id := child.World.Mul(inv)
	p := id.TransformPoint([2]float64{37.5, -12.25})
	if !almostEqual(p[0], 37.5, 1e-6) || !almostEqual(p[1], -12.25, 1e-6) {
		t.Fatalf("World*Inv failed round-trip: %v", p)
	}
}

func TestSolveTwoBoneIK(t *testing.T) {
	targets := [][2]float64{
		{100, 100},
		{-80, 120},
		{40, -90},
		{150, 20},
	}
	for _, bend := range []bool{true, false} {
		for _, tgt := range targets {
			s := makeTwoBoneArm()
			s.IK[0].BendPositive = bend
			pose, err := EvalBindPose(s)
			if err != nil {
				t.Fatalf("EvalBindPose: %v", err)
			}
			if err := SolveIK(s, pose, map[string][2]float64{"arm_ik": tgt}); err != nil {
				t.Fatalf("SolveIK: %v", err)
			}
			tip := pose.Bones["forearm"].Tip
			if d := vecDist(tip, tgt); d > 1e-6 {
				t.Fatalf("two-bone IK bend=%t target=%v: tip=%v dist=%g", bend, tgt, tip, d)
			}
			// Hand bone attached to forearm tip must follow automatically.
			handOrig := pose.Bones["hand"].Origin
			if d := vecDist(handOrig, tgt); d > 1e-6 {
				t.Fatalf("child hand origin %v did not follow forearm tip %v", handOrig, tip)
			}
		}
	}

	// Verify opposite bend directions put elbow on opposite sides of target ray.
	sPos := makeTwoBoneArm()
	sPos.IK[0].BendPositive = true
	pPos, _ := EvalBindPose(sPos)
	_ = SolveIK(sPos, pPos, map[string][2]float64{"arm_ik": {100, 100}})

	sNeg := makeTwoBoneArm()
	sNeg.IK[0].BendPositive = false
	pNeg, _ := EvalBindPose(sNeg)
	_ = SolveIK(sNeg, pNeg, map[string][2]float64{"arm_ik": {100, 100}})

	elbowPos := pPos.Bones["forearm"].Origin
	elbowNeg := pNeg.Bones["forearm"].Origin
	if vecDist(elbowPos, elbowNeg) < 50 {
		t.Fatalf("expected distinct elbows for opposite bend directions, got %v and %v", elbowPos, elbowNeg)
	}

	// Verify Mix = 0.5 blends halfway between FK and IK.
	sMix := makeTwoBoneArm()
	sMix.IK[0].Mix = 0.5
	pMix, _ := EvalBindPose(sMix)
	_ = SolveIK(sMix, pMix, map[string][2]float64{"arm_ik": {100, 100}})
	// At FK: forearm local rot = 0. At IK (BendPositive=true): forearm local rot = 90.
	if !almostEqual(pMix.Bones["forearm"].Local.RotationDeg, 45, 1e-5) {
		t.Fatalf("Mix=0.5 forearm rot = %g, want 45", pMix.Bones["forearm"].Local.RotationDeg)
	}

	// Unreachable far target stretches straight to full length 200.
	sFar := makeTwoBoneArm()
	pFar, _ := EvalBindPose(sFar)
	_ = SolveIK(sFar, pFar, map[string][2]float64{"arm_ik": {300, 400}})
	// Direction (0.6, 0.8), length 200 -> (120, 160).
	farTip := pFar.Bones["forearm"].Tip
	if !almostEqual(farTip[0], 120, 1e-5) || !almostEqual(farTip[1], 160, 1e-5) {
		t.Fatalf("far target tip = %v, want (120, 160)", farTip)
	}
}

func TestSolveFABRIK(t *testing.T) {
	s := &Skeleton{
		Name: "tentacle",
		Bones: []Bone{
			{Name: "b0", X: 0, Y: 0, Length: 50},
			{Name: "b1", Parent: "b0", X: 50, Y: 0, Length: 50},
			{Name: "b2", Parent: "b1", X: 50, Y: 0, Length: 50},
			{Name: "b3", Parent: "b2", X: 50, Y: 0, Length: 50},
		},
		IK: []IKConstraint{
			{
				Name:          "chain",
				Bones:         []string{"b0", "b1", "b2", "b3"},
				BendPositive:  true,
				Mix:           1.0,
				Solver:        IKSolverFABRIK,
				MaxIterations: 64,
				Tolerance:     1e-5,
			},
		},
	}

	targets := [][2]float64{
		{80, 110},
		{-60, 90},
		{-100, 0}, // collinear 180-degree flip singularity test
		{20, -140},
	}
	for _, tgt := range targets {
		pose, err := EvalBindPose(s)
		if err != nil {
			t.Fatalf("EvalBindPose: %v", err)
		}
		if err := SolveIK(s, pose, map[string][2]float64{"chain": tgt}); err != nil {
			t.Fatalf("SolveIK FABRIK: %v", err)
		}
		tip := pose.Bones["b3"].Tip
		if d := vecDist(tip, tgt); d > 1e-3 {
			t.Fatalf("FABRIK target=%v: tip=%v dist=%g", tgt, tip, d)
		}
		// Verify segment lengths are preserved strictly.
		for i, name := range []string{"b0", "b1", "b2", "b3"} {
			bw := pose.Bones[name]
			if l := vecDist(bw.Origin, bw.Tip); !almostEqual(l, 50, 1e-5) {
				t.Fatalf("FABRIK bone %d length drifted to %g", i, l)
			}
		}
	}

	// Unreachable target stretches straight to total length 200 along +Y.
	pose, _ := EvalBindPose(s)
	_ = SolveIK(s, pose, map[string][2]float64{"chain": {0, 300}})
	if d := vecDist(pose.Bones["b3"].Tip, [2]float64{0, 200}); d > 1e-4 {
		t.Fatalf("FABRIK unreachable tip = %v, want (0, 200)", pose.Bones["b3"].Tip)
	}
}

func TestSkinDQSvsLBSVolumePreservation(t *testing.T) {
	s := makeTwoBoneArm()
	bindPose, err := EvalBindPose(s)
	if err != nil {
		t.Fatalf("EvalBindPose: %v", err)
	}

	// Elbow sits at (100, 0). Place two vertices 10px above and below the elbow
	// with equal 50/50 weights between upper arm and forearm.
	restVerts := [][2]float64{
		{100, 10},
		{100, -10},
	}
	skin := PartSkin{
		Vertices: []VertexInfluence{
			{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "forearm", Weight: 0.5}}},
			{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "forearm", Weight: 0.5}}},
		},
	}

	for _, bendDeg := range []float64{90, 140} {
		curPose, err := EvalFK(s, map[string]BoneTransform{
			"forearm": {RotationDeg: bendDeg},
		})
		if err != nil {
			t.Fatalf("EvalFK: %v", err)
		}
		lbs := SkinMesh(restVerts, nil, skin, bindPose, curPose, SkinLBS)
		dqs := SkinMesh(restVerts, nil, skin, bindPose, curPose, SkinDQS)

		lbsWidth := vecDist(lbs[0], lbs[1])
		dqsWidth := vecDist(dqs[0], dqs[1])
		restWidth := vecDist(restVerts[0], restVerts[1]) // 20.0

		if lbsWidth >= restWidth*0.75 {
			t.Fatalf("expected LBS to pinch at %g deg, got width %g", bendDeg, lbsWidth)
		}
		if !almostEqual(dqsWidth, restWidth, 1e-6) {
			t.Fatalf("expected DQS to preserve joint width %g at %g deg, got %g", restWidth, bendDeg, dqsWidth)
		}
	}

	// Also verify DQS respects bone scaling accurately.
	scalePose, err := EvalFK(s, map[string]BoneTransform{
		"upper": {RotationDeg: 90, ScaleX: 2.0, ScaleY: 1.0},
	})
	if err != nil {
		t.Fatalf("EvalFK scaled: %v", err)
	}
	v100 := [][2]float64{{50, 0}}
	skinUpper := PartSkin{Vertices: []VertexInfluence{{Weights: []BoneWeight{{Bone: "upper", Weight: 1.0}}}}}
	gotDQS := SkinMesh(v100, nil, skinUpper, bindPose, scalePose, SkinDQS)
	gotLBS := SkinMesh(v100, nil, skinUpper, bindPose, scalePose, SkinLBS)
	if vecDist(gotDQS[0], gotLBS[0]) > 1e-6 || !almostEqual(gotDQS[0][1], 100, 1e-6) {
		t.Fatalf("scaled DQS=%v LBS=%v, want (0, 100)", gotDQS[0], gotLBS[0])
	}
}

func TestSkinRestSpaceParametricComposition(t *testing.T) {
	s := makeTwoBoneArm()
	bindPose, _ := EvalBindPose(s)
	// Rotate upper arm by +90 degrees.
	curPose, _ := EvalFK(s, map[string]BoneTransform{
		"upper": {RotationDeg: 90},
	})

	// Vertex at (50, 0) on upper arm with rest-space parametric delta (0, +10).
	// Rest + delta = (50, 10). Rotating by +90 deg around (0,0) -> (-10, 50).
	rest := [][2]float64{{50, 0}}
	deltas := [][2]float64{{0, 10}}
	skin := PartSkin{Vertices: []VertexInfluence{{Weights: []BoneWeight{{Bone: "upper", Weight: 1.0}}}}}

	for _, mode := range []SkinMode{SkinLBS, SkinDQS} {
		out := SkinMesh(rest, deltas, skin, bindPose, curPose, mode)
		if !almostEqual(out[0][0], -10, 1e-6) || !almostEqual(out[0][1], 50, 1e-6) {
			t.Fatalf("mode=%s rest-space composition = %v, want (-10, 50)", mode, out[0])
		}
	}
}

func TestEvalPathDeformer(t *testing.T) {
	restPath := PathDeformerSpec{
		Name:    "hair",
		Part:    "hair_mesh",
		Curve:   PathCurveCatmullRom,
		Samples: 128,
		ControlPoints: [][2]float64{
			{0, 0}, {50, 0}, {100, 0},
		},
	}
	verts := [][2]float64{
		{0, 10}, {50, 10}, {100, 10},
		{0, -10}, {50, -10}, {100, -10},
	}

	// Identity check.
	same, err := EvalPathDeformer(verts, restPath, restPath)
	if err != nil {
		t.Fatalf("EvalPathDeformer identity: %v", err)
	}
	for i := range verts {
		if d := vecDist(same[i], verts[i]); d > 1e-3 {
			t.Fatalf("identity vertex %d drifted by %g (%v -> %v)", i, d, verts[i], same[i])
		}
	}

	// Bend the curve into a 90-degree vertical line going along +Y:
	// Tangent rotates from (1,0) to (0,1), so normal (-ty,tx) rotates from (0,1) to (-1,0).
	// Vertex (50, +10) should move to approximately (-10, 50)!
	posedPath := restPath
	posedPath.ControlPoints = [][2]float64{
		{0, 0}, {0, 50}, {0, 100},
	}
	bent, err := EvalPathDeformer(verts, restPath, posedPath)
	if err != nil {
		t.Fatalf("EvalPathDeformer bent: %v", err)
	}
	if d := vecDist(bent[1], [2]float64{-10, 50}); d > 0.5 {
		t.Fatalf("bent ribbon mid-top = %v, want ~(-10, 50)", bent[1])
	}
	if d := vecDist(bent[4], [2]float64{10, 50}); d > 0.5 {
		t.Fatalf("bent ribbon mid-bottom = %v, want ~(10, 50)", bent[4])
	}

	// Cubic Bezier curve check.
	restBez := PathDeformerSpec{
		Name:          "ribbon_bez",
		Part:          "ribbon",
		Curve:         PathCurveBezier,
		Samples:       64,
		ControlPoints: [][2]float64{{0, 0}, {33, 0}, {66, 0}, {100, 0}},
	}
	posedBez := restBez
	posedBez.ControlPoints = [][2]float64{{0, 0}, {33, 40}, {66, 40}, {100, 0}}
	bezOut, err := EvalPathDeformer(verts, restBez, posedBez)
	if err != nil {
		t.Fatalf("EvalPathDeformer bezier: %v", err)
	}
	// Midpoint of cubic Bezier at t=0.5 has y = 0.75*40 = 30, plus lateral +10 -> y ~ 40.
	if bezOut[1][1] < 38 || bezOut[1][1] > 42 {
		t.Fatalf("bezier bent mid-top = %v, expected y around 40", bezOut[1])
	}

	// BuildPosedPath with ControlBones + InfluenceWidth falloff.
	s := makeTwoBoneArm()
	bindPose, _ := EvalBindPose(s)
	curPose, _ := EvalFK(s, map[string]BoneTransform{"forearm": {RotationDeg: 90}})
	boneDriven := PathDeformerSpec{
		Name:           "sleeve_path",
		Part:           "sleeve",
		Curve:          PathCurveCatmullRom,
		Samples:        64,
		InfluenceWidth: 15,
		ControlPoints:  [][2]float64{{0, 0}, {100, 0}, {200, 0}},
		ControlBones:   []string{"upper", "forearm", "hand"},
	}
	posedDriven := BuildPosedPath(boneDriven, bindPose, curPose)
	if vecDist(posedDriven.ControlPoints[2], [2]float64{100, 100}) > 1e-5 {
		t.Fatalf("BuildPosedPath tip = %v, want (100, 100)", posedDriven.ControlPoints[2])
	}
	farVert := [][2]float64{{150, 0}, {150, 30}} // 30 > InfluenceWidth=15 -> unaffected
	falloffOut, err := EvalPathDeformer(farVert, boneDriven, posedDriven)
	if err != nil {
		t.Fatalf("EvalPathDeformer falloff: %v", err)
	}
	if vecDist(falloffOut[1], farVert[1]) > 1e-6 {
		t.Fatalf("vertex outside InfluenceWidth moved: %v -> %v", farVert[1], falloffOut[1])
	}
}

func TestApplyWelds(t *testing.T) {
	parts := map[string][][2]float64{
		"torso": {{10, 20}, {100, 0}},
		"arm":   {{14, 24}, {110, 0}},
	}

	// Symmetric full stiffness -> exact midpoint (12, 22).
	ApplyWelds(parts, []WeldConstraint{{
		PartA:     "torso",
		PartB:     "arm",
		Pairs:     []WeldPair{{VertA: 0, VertB: 0}},
		Stiffness: 1.0,
		Dominance: 0.0,
	}})
	if d := vecDist(parts["torso"][0], [2]float64{12, 22}); d > 1e-9 {
		t.Fatalf("torso welded vert = %v, want (12, 22)", parts["torso"][0])
	}
	if d := vecDist(parts["arm"][0], [2]float64{12, 22}); d > 1e-9 {
		t.Fatalf("arm welded vert = %v, want (12, 22)", parts["arm"][0])
	}

	// Dominance = -1 anchors PartA and snaps PartB onto PartA.
	ApplyWelds(parts, []WeldConstraint{{
		PartA:     "torso",
		PartB:     "arm",
		Pairs:     []WeldPair{{VertA: 1, VertB: 1}},
		Stiffness: 1.0,
		Dominance: -1.0,
	}})
	if parts["torso"][1] != ([2]float64{100, 0}) || parts["arm"][1] != ([2]float64{100, 0}) {
		t.Fatalf("anchor weld failed: torso=%v arm=%v", parts["torso"][1], parts["arm"][1])
	}
}

func TestEvalRBFExactReproduction(t *testing.T) {
	poses := []RBFControlPose{
		{Name: "neutral", Coords: []float64{0, 0}, Deltas: map[string][][2]float64{"face": {{0, 0}, {0, 0}}}},
		{Name: "right", Coords: []float64{1, 0}, Deltas: map[string][][2]float64{"face": {{10, 2}, {5, -1}}}},
		{Name: "left", Coords: []float64{-1, 0}, Deltas: map[string][][2]float64{"face": {{-10, 2}, {-5, -1}}}},
		{Name: "up", Coords: []float64{0, 1}, Deltas: map[string][][2]float64{"face": {{0, 12}, {0, 8}}}},
		{Name: "down", Coords: []float64{0, -1}, Deltas: map[string][][2]float64{"face": {{0, -8}, {0, -6}}}},
	}

	for _, kernel := range []RBFKernel{RBFThinPlate, RBFMultiquadric, RBFGaussian} {
		spec := RBFBridgeSpec{
			Name:    "head_bridge",
			Kernel:  kernel,
			Epsilon: 1.0,
			Poses:   poses,
		}
		compiled, err := CompileRBF(spec)
		if err != nil {
			t.Fatalf("CompileRBF(%s): %v", kernel, err)
		}
		for _, p := range poses {
			got, err := compiled.Eval(p.Coords)
			if err != nil {
				t.Fatalf("Eval(%s, %s): %v", kernel, p.Name, err)
			}
			want := p.Deltas["face"]
			for vi := range want {
				if d := vecDist(got["face"][vi], want[vi]); d > 1e-8 {
					t.Fatalf("kernel=%s pose=%s vert=%d: got=%v want=%v (err=%g)",
						kernel, p.Name, vi, got["face"][vi], want[vi], d)
				}
			}
		}

		// Verify TPS partition of unity at an interior query point.
		if kernel == RBFThinPlate {
			ws, err := compiled.Weights([]float64{0.5, 0.5})
			if err != nil {
				t.Fatalf("Weights: %v", err)
			}
			var sum float64
			for _, w := range ws {
				sum += w
			}
			if !almostEqual(sum, 1.0, 1e-9) {
				t.Fatalf("TPS weights sum = %g, want 1.0", sum)
			}
		}
	}

	// Subspace-safe TPS with 2 collinear poses in 2D.
	collinear := RBFBridgeSpec{
		Name:   "two_pose_tps",
		Kernel: RBFThinPlate,
		Poses: []RBFControlPose{
			{Coords: []float64{0, 0}, Deltas: map[string][][2]float64{"m": {{0, 0}}}},
			{Coords: []float64{2, 0}, Deltas: map[string][][2]float64{"m": {{20, 10}}}},
		},
	}
	mid, err := EvalRBF(collinear, []float64{1, 0})
	if err != nil {
		t.Fatalf("collinear TPS Eval failed: %v", err)
	}
	if d := vecDist(mid["m"][0], [2]float64{10, 5}); d > 1e-8 {
		t.Fatalf("collinear TPS midpoint = %v, want (10, 5)", mid["m"][0])
	}
}

func TestEvaluateClipsMixer(t *testing.T) {
	s := makeTwoBoneArm()
	s.Clips = []Clip{
		{
			Name:     "swing",
			Duration: 1.0,
			Loop:     true,
			BoneTracks: map[string][]BoneKeyframe{
				"upper": {
					{Time: 0.0, Transform: BoneTransform{RotationDeg: 0}, Interp: InterpLinear},
					{Time: 1.0, Transform: BoneTransform{RotationDeg: 100}, Interp: InterpLinear},
				},
				"forearm": {
					{Time: 0.0, Transform: BoneTransform{RotationDeg: 10}, Interp: InterpStepped},
					{Time: 1.0, Transform: BoneTransform{RotationDeg: 90}, Interp: InterpStepped},
				},
			},
			IKTracks: map[string][]IKKeyframe{
				"arm_ik": {
					{Time: 0.0, TargetX: 100, TargetY: 0, Interp: InterpCubic},
					{Time: 1.0, TargetX: 100, TargetY: 100, Interp: InterpCubic},
				},
			},
			ParamTracks: map[string][]ParamKeyframe{
				"blink": {
					{Time: 0.0, Value: 0, Interp: InterpLinear},
					{Time: 1.0, Value: 1, Interp: InterpLinear},
				},
			},
		},
		{
			Name:     "twitch",
			Duration: 1.0,
			BoneTracks: map[string][]BoneKeyframe{
				"upper": {
					{Time: 0.0, Transform: BoneTransform{RotationDeg: 20}, Interp: InterpLinear},
					{Time: 1.0, Transform: BoneTransform{RotationDeg: 20}, Interp: InterpLinear},
				},
			},
		},
	}

	// Test looping wraparound (t = 1.5 wraps to 0.5) + additive second layer.
	boneOv, ikTargets := EvaluateClips(s, []TrackState{
		{ClipName: "swing", Time: 1.5, Weight: 1.0, Blend: BlendOverride},
		{ClipName: "twitch", Time: 0.5, Weight: 0.5, Blend: BlendAdditive},
	})

	// swing@0.5 = 50 deg, additive twitch@0.5 * 0.5 = +10 deg -> 60 deg.
	if !almostEqual(boneOv["upper"].RotationDeg, 60, 1e-6) {
		t.Fatalf("mixed upper rot = %g, want 60", boneOv["upper"].RotationDeg)
	}
	// forearm is stepped: holds 10 deg at t=0.5.
	if !almostEqual(boneOv["forearm"].RotationDeg, 10, 1e-6) {
		t.Fatalf("stepped forearm rot = %g, want 10", boneOv["forearm"].RotationDeg)
	}
	// smoothstep cubic at t=0.5 is exact 0.5 -> target (100, 50).
	if d := vecDist(ikTargets["arm_ik"], [2]float64{100, 50}); d > 1e-6 {
		t.Fatalf("cubic IK target = %v, want (100, 50)", ikTargets["arm_ik"])
	}

	// Test cubic Bezier ease-in-out curve endpoints & midpoint.
	full := EvaluateClipsFull(s, []TrackState{{ClipName: "swing", Time: 0.25, Weight: 1.0}})
	if !almostEqual(full.Params["blink"], 0.25, 1e-6) {
		t.Fatalf("param blink@0.25 = %g, want 0.25", full.Params["blink"])
	}
}

func TestBakeJoint1DAnd2D(t *testing.T) {
	s := makeTwoBoneArm()
	restVerts := [][2]float64{{100, 10}, {150, 0}, {100, -10}}
	skin := PartSkin{
		Vertices: []VertexInfluence{
			{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "forearm", Weight: 0.5}}},
			{Weights: []BoneWeight{{Bone: "forearm", Weight: 1.0}}},
			{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "forearm", Weight: 0.5}}},
		},
	}

	keys1D, err := BakeJoint1D(restVerts, skin, s, "forearm", []float64{-90, 0, 90}, SkinDQS)
	if err != nil {
		t.Fatalf("BakeJoint1D: %v", err)
	}
	if len(keys1D) != 3 || len(keys1D[1]) != len(restVerts) {
		t.Fatalf("unexpected 1D bake shape")
	}
	// At 0 deg, all deltas must be zero.
	for vi, d := range keys1D[1] {
		if math.Hypot(d[0], d[1]) > 1e-9 {
			t.Fatalf("1D bake at 0 deg vert %d delta = %v, want (0,0)", vi, d)
		}
	}
	// At +90 deg, forearm vertex (150,0) pivots around (100,0) to (100,50) => delta (-50, +50).
	if !almostEqual(keys1D[2][1][0], -50, 1e-6) || !almostEqual(keys1D[2][1][1], 50, 1e-6) {
		t.Fatalf("1D bake at +90 deg vert 1 delta = %v, want (-50, 50)", keys1D[2][1])
	}

	grid2D, err := BakeJoint2D(restVerts, skin, s, "upper", []float64{-45, 0, 45}, "forearm", []float64{0, 90}, SkinDQS)
	if err != nil {
		t.Fatalf("BakeJoint2D: %v", err)
	}
	if len(grid2D) != 3 || len(grid2D[0]) != 2 || len(grid2D[0][0]) != len(restVerts) {
		t.Fatalf("unexpected 2D bake shape")
	}
	// Verify (upper=0, forearm=90) matches 1D key[2] identically.
	for vi := range restVerts {
		if d := vecDist(grid2D[1][1][vi], keys1D[2][vi]); d > 1e-9 {
			t.Fatalf("2D grid[1][1][%d]=%v != 1D key[2][%d]=%v", vi, grid2D[1][1][vi], vi, keys1D[2][vi])
		}
	}
}

func TestBakeClipToFKAngles(t *testing.T) {
	s := makeTwoBoneArm()
	clip := Clip{
		Name:     "reach",
		Duration: 0.5,
		IKTracks: map[string][]IKKeyframe{
			"arm_ik": {
				{Time: 0.0, TargetX: 160, TargetY: 0, Mix: Float64(1.0), Interp: InterpLinear},
				{Time: 0.5, TargetX: 60, TargetY: 140, Mix: Float64(1.0), Interp: InterpLinear},
			},
		},
	}

	baked, err := BakeClipToFKAngles(s, clip, 20)
	if err != nil {
		t.Fatalf("BakeClipToFKAngles: %v", err)
	}
	if baked.FrameCount != 11 {
		t.Fatalf("FrameCount = %d, want 11", baked.FrameCount)
	}

	// Replay purely using FK (without running SolveIK!) and confirm the
	// forearm tip hits the interpolated IK target on every single baked frame.
	for f := 0; f < baked.FrameCount; f++ {
		tNorm := float64(f) / 10.0
		wantTarget := [2]float64{lerp(160, 60, tNorm), lerp(0, 140, tNorm)}
		ov := make(map[string]BoneTransform)
		for bn, track := range baked.BoneTracks {
			smp := track[f]
			ov[bn] = BoneTransform{
				X:           smp.X,
				Y:           smp.Y,
				RotationDeg: smp.RotationDeg,
				ScaleX:      smp.ScaleX,
				ScaleY:      smp.ScaleY,
				Absolute:    true,
			}
		}
		fkPose, err := EvalFK(s, ov)
		if err != nil {
			t.Fatalf("replay EvalFK frame %d: %v", f, err)
		}
		gotTip := fkPose.Bones["forearm"].Tip
		if d := vecDist(gotTip, wantTarget); d > 1e-4 {
			t.Fatalf("frame %d FK replay tip = %v, want %v (dist=%g)", f, gotTip, wantTarget, d)
		}
	}
}
