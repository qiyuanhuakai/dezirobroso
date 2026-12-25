package skeleton

import (
	"math"
	"testing"
)

func TestAutoWeightsMultiBoneAndHeatmap(t *testing.T) {
	s := &Skeleton{
		Name: "arm",
		Bones: []Bone{
			{Name: "upper", X: 0, Y: 0, Length: 100},
			{Name: "forearm", Parent: "upper", X: 100, Y: 0, Length: 100},
		},
	}
	// Build a 9x3 strip mesh spanning both upper and forearm.
	var verts [][2]float64
	var tris []int
	cols, rows := 9, 3
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			x := float64(c) * 25.0
			y := (float64(r) - 1.0) * 15.0
			verts = append(verts, [2]float64{x, y})
		}
	}
	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			a := r*cols + c
			b := a + 1
			d := (r+1)*cols + c
			e := d + 1
			tris = append(tris, a, b, e, a, e, d)
		}
	}

	skin, rep, err := ComputeAutoWeights(s, verts, tris, AutoWeightOptions{
		MaxInfluences:        4,
		HeatSmoothIterations: 3,
	})
	if err != nil {
		t.Fatalf("ComputeAutoWeights: %v", err)
	}
	if rep.MultiBoneVertices == 0 {
		t.Fatalf("expected multi-bone blended vertices, got %+v", rep)
	}
	if len(skin.Vertices) != len(verts) {
		t.Fatalf("vertex count mismatch: %d != %d", len(skin.Vertices), len(verts))
	}
	// Ensure weights are normalized.
	for vi, inf := range skin.Vertices {
		var sum float64
		for _, bw := range inf.Weights {
			sum += bw.Weight
		}
		if math.Abs(sum-1.0) > 1e-3 {
			t.Fatalf("vertex %d weights sum to %g", vi, sum)
		}
	}
	// Verify heatmap PNG renders non-empty pixels.
	hm := RenderWeightHeatmapPNG(verts, tris, skin, "upper", 128, 64)
	if hm.Bounds().Dx() != 128 || hm.Bounds().Dy() != 64 {
		t.Fatalf("unexpected heatmap bounds: %v", hm.Bounds())
	}
	if px := hm.NRGBAAt(16, 32); px.A != 255 {
		t.Fatalf("unexpected transparent heatmap pixel: %+v", px)
	}
}

func TestOneBoneSoftStretchROMAndBoneSwitches(t *testing.T) {
	minR, maxR := -45.0, 45.0
	s := &Skeleton{
		Name: "adv_ik",
		Bones: []Bone{
			{Name: "aim", X: 0, Y: 0, Length: 100, MinRotDeg: &minR, MaxRotDeg: &maxR},
			{Name: "upper", X: 0, Y: 0, Length: 100},
			{Name: "lower", Parent: "upper", X: 100, Y: 0, Length: 100, MinRotDeg: Float64(0), MaxRotDeg: Float64(130)},
			{Name: "pin", X: 20, Y: 20, Length: 0, IsPin: true},
		},
		IK: []IKConstraint{
			{Name: "aim_ik", Bones: []string{"aim"}, Solver: IKSolverOneBone, Mix: 1.0, Priority: 0, Stretch: true, MaxStretch: 1.35},
			{Name: "arm_ik", Bones: []string{"upper", "lower"}, Solver: IKSolverTwoBone, Mix: 1.0, Priority: 1, Softness: 25, Stretch: true, MaxStretch: 1.25},
		},
		BoneSwitches: []BoneSwitchSpec{
			{
				Name:  "view_switch",
				Param: "ViewMode",
				Options: []BoneSwitchOption{
					{MinVal: 0, MaxVal: 0.49, ActiveIK: []string{"aim_ik"}},
					{MinVal: 0.5, MaxVal: 1.0, ActiveIK: []string{"arm_ik"}},
				},
			},
		},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// 1-bone Aim IK clamps to +45 deg and stretches toward far target.
	pose, _ := EvalBindPose(s)
	if err := SolveIKWithParams(s, pose, map[string][2]float64{
		"aim_ik": {0, 200},   // +90 deg requested -> clamped to +45 deg
		"arm_ik": {280, 0},   // would stretch arm, but disabled at ViewMode=0
	}, map[string]float64{"ViewMode": 0}); err != nil {
		t.Fatalf("SolveIKWithParams: %v", err)
	}
	if math.Abs(pose.Bones["aim"].Local.RotationDeg-45.0) > 1e-3 {
		t.Fatalf("expected aim clamped to 45 deg, got %g", pose.Bones["aim"].Local.RotationDeg)
	}
	if pose.Bones["aim"].Local.ScaleX <= 1.01 {
		t.Fatalf("expected aim Stretch ScaleX > 1.01, got %g", pose.Bones["aim"].Local.ScaleX)
	}
	if pose.Bones["upper"].Local.ScaleX != 1.0 {
		t.Fatalf("expected disabled arm_ik untouched, got upper ScaleX=%g", pose.Bones["upper"].Local.ScaleX)
	}

	// ViewMode=1 enables arm_ik (with Softness + Stretch).
	pose2, _ := EvalBindPose(s)
	if err := SolveIKWithParams(s, pose2, map[string][2]float64{
		"arm_ik": {260, 0},
	}, map[string]float64{"ViewMode": 1}); err != nil {
		t.Fatalf("SolveIKWithParams mode 1: %v", err)
	}
	if pose2.Bones["upper"].Local.ScaleX <= 1.05 {
		t.Fatalf("expected arm_ik stretch > 1.05, got %g", pose2.Bones["upper"].Local.ScaleX)
	}
}

func TestBakeIKParam2DAdaptiveAndAudit(t *testing.T) {
	s := &Skeleton{
		Name: "bake_arm",
		Bones: []Bone{
			{Name: "upper", X: 0, Y: 0, Length: 60},
			{Name: "lower", Parent: "upper", X: 60, Y: 0, Length: 60},
		},
		IK: []IKConstraint{
			{Name: "arm_ik", Bones: []string{"upper", "lower"}, Solver: IKSolverTwoBone, Mix: 1.0},
		},
	}
	verts := [][2]float64{{0, -5}, {60, -5}, {120, -5}, {120, 5}, {60, 5}, {0, 5}}
	skin := PartSkin{Vertices: []VertexInfluence{
		{Weights: []BoneWeight{{Bone: "upper", Weight: 1}}},
		{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "lower", Weight: 0.5}}},
		{Weights: []BoneWeight{{Bone: "lower", Weight: 1}}},
		{Weights: []BoneWeight{{Bone: "lower", Weight: 1}}},
		{Weights: []BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "lower", Weight: 0.5}}},
		{Weights: []BoneWeight{{Bone: "upper", Weight: 1}}},
	}}
	baked, err := BakeIKParam2D(verts, skin, s, "arm_ik", [2]float64{60, -40}, [2]float64{110, 40}, 3, 3, SkinDQS, BakeAdaptiveOptions{
		MaxErrorPx:      3.0,
		MaxSubdivRounds: 3,
		KeyBudget:       256,
	})
	if err != nil {
		t.Fatalf("BakeIKParam2D: %v", err)
	}
	if baked.ErrorReport.SampledKeyCount < 9 || baked.ErrorReport.SampledKeyCount > MaxBakedKeysPerPart {
		t.Fatalf("unexpected sampled key count: %+v", baked.ErrorReport)
	}
	t.Logf("BakeIKParam2D report: %+v", baked.ErrorReport)
}

func TestFullBodyIKCrouchReachAndBakeClip(t *testing.T) {
	s := &Skeleton{
		Name: "humanoid",
		Bones: []Bone{
			{Name: "pelvis", X: 0, Y: 0, Length: 0},
			{Name: "thigh_L", Parent: "pelvis", X: -20, Y: 0, RotationDeg: 90, Length: 80},
			{Name: "shin_L", Parent: "thigh_L", X: 80, Y: 0, RotationDeg: 0, Length: 80},
			{Name: "thigh_R", Parent: "pelvis", X: 20, Y: 0, RotationDeg: 90, Length: 80},
			{Name: "shin_R", Parent: "thigh_R", X: 80, Y: 0, RotationDeg: 0, Length: 80},
			{Name: "torso", Parent: "pelvis", X: 0, Y: 0, RotationDeg: -90, Length: 100},
			{Name: "head", Parent: "torso", X: 100, Y: 0, RotationDeg: 0, Length: 40},
			{Name: "arm_R", Parent: "torso", X: 90, Y: 15, RotationDeg: 180, Length: 60},
			{Name: "fore_R", Parent: "arm_R", X: 60, Y: 0, RotationDeg: 0, Length: 60},
		},
		IK: []IKConstraint{
			{Name: "leg_L", Bones: []string{"thigh_L", "shin_L"}, Solver: IKSolverTwoBone, Mix: 1.0, BendPositive: true},
			{Name: "leg_R", Bones: []string{"thigh_R", "shin_R"}, Solver: IKSolverTwoBone, Mix: 1.0, BendPositive: false},
			{Name: "hand_R", Bones: []string{"arm_R", "fore_R"}, Solver: IKSolverTwoBone, Mix: 1.0, BendPositive: false},
		},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate humanoid: %v", err)
	}
	gaze := [2]float64{120, 60}
	kfs := []FullBodyIKKeyframe{
		{
			Time: 0.0,
			Request: FullBodyIKRequest{
				PelvisBone: "pelvis",
				FootLocks: []FootContactTarget{
					{IKName: "leg_L", Target: [2]float64{-20, 160}},
					{IKName: "leg_R", Target: [2]float64{20, 160}},
				},
				BalanceCoM: true,
			},
		},
		{
			Time: 0.5,
			Request: FullBodyIKRequest{
				PelvisBone: "pelvis",
				FootLocks: []FootContactTarget{
					{IKName: "leg_L", Target: [2]float64{-20, 160}},
					{IKName: "leg_R", Target: [2]float64{20, 160}},
				},
				HandTargets: []EffectorTarget{
					{IKName: "hand_R", Target: [2]float64{75, 95}},
				},
				HeadBone:   "head",
				GazeTarget: &gaze,
				BalanceCoM: true,
			},
		},
	}
	clip, baked, reps, err := BakeFullBodyIKClip(s, "crouch_pick", 30, kfs)
	if err != nil {
		t.Fatalf("BakeFullBodyIKClip: %v", err)
	}
	if clip.Duration != 0.5 || baked.FrameCount != 16 {
		t.Fatalf("unexpected clip/baked metadata: dur=%g frames=%d", clip.Duration, baked.FrameCount)
	}
	reachRep := reps[1]
	if reachRep.PelvisDelta[1] <= 1.0 {
		t.Fatalf("expected pelvis to crouch downward (>1px), got %+v", reachRep.PelvisDelta)
	}
	if reachRep.MaxFootDriftPx > 2.0 {
		t.Fatalf("expected feet pinned (<=2px), got %+v", reachRep)
	}
	if !reachRep.CoMBalanced {
		t.Fatalf("expected CoM balanced, got %+v", reachRep)
	}
	t.Logf("FullBodyIK crouch_pick report: %+v", reachRep)
}
