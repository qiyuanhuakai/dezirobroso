package pilot

import (
	"image"
	"strings"
	"testing"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/skeleton"
)

func TestSkeletonFromAutoRigMultiBoneWeights(t *testing.T) {
	mesh, err := autorig.GenerateGridMesh(4, 4)
	if err != nil {
		t.Fatal(err)
	}
	plan := &autorig.RigPlan{
		Parts: []autorig.PartPlan{
			{
				ID:        "arm_L",
				Name:      "arm_L",
				TightBBox: image.Rect(100, 100, 220, 260),
				Mesh:      mesh,
			},
		},
		Skeleton: []autorig.SkeletonBone{
			{ID: "b_root", Name: "torso", HeadXY: [2]float32{100, 100}, Length: 80},
			{ID: "b_arm", Name: "upper_arm_L", ParentID: "b_root", HeadXY: [2]float32{140, 130}, Length: 70, BoundPartIDs: []string{"arm_L"}},
			{ID: "b_fore", Name: "forearm_L", ParentID: "b_arm", HeadXY: [2]float32{180, 200}, Length: 60},
		},
	}
	s := skeletonFromAutoRig(plan)
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	skin, ok := s.Skin["arm_L"]
	if !ok {
		t.Fatalf("expected skin for arm_L")
	}
	multi := 0
	for _, v := range skin.Vertices {
		if len(v.Weights) >= 2 {
			multi++
		}
	}
	if multi == 0 {
		t.Fatalf("expected multi-bone soft weights from AutoRig, got all rigid single-bone vertices")
	}
}

func TestCompileSkeletonFullTRSRuleAndIK2DBake(t *testing.T) {
	s := &skeleton.Skeleton{
		Name: "full_trs_test",
		Bones: []skeleton.Bone{
			{Name: "pelvis", X: 128, Y: 128, Length: 40},
			{Name: "arm", Parent: "pelvis", X: 40, Y: 0, Length: 50},
			{Name: "fore", Parent: "arm", X: 50, Y: 0, Length: 50},
		},
		Skin: map[string]skeleton.PartSkin{
			"arm_part": {Vertices: []skeleton.VertexInfluence{
				{Weights: []skeleton.BoneWeight{{Bone: "arm", Weight: 1.0}}},
				{Weights: []skeleton.BoneWeight{{Bone: "arm", Weight: 0.5}, {Bone: "fore", Weight: 0.5}}},
				{Weights: []skeleton.BoneWeight{{Bone: "fore", Weight: 1.0}}},
				{Weights: []skeleton.BoneWeight{{Bone: "pelvis", Weight: 1.0}}},
			}},
		},
		IK: []skeleton.IKConstraint{
			{
				Name:         "arm_ik",
				Bones:        []string{"arm", "fore"},
				Solver:       skeleton.IKSolverTwoBone,
				Mix:          1.0,
				BakeParam2D:  true,
				BakeMin:      [2]float64{200, 100},
				BakeMax:      [2]float64{260, 160},
				BakeGrid:     [2]int{3, 3},
				BakeMaxErrPx: 4.0,
			},
		},
		Clips: []skeleton.Clip{
			{
				Name:     "crouch",
				Duration: 0.2,
				BoneTracks: map[string][]skeleton.BoneKeyframe{
					"pelvis": {
						{Time: 0.0, Transform: skeleton.BoneTransform{X: 0, Y: 0, ScaleX: 1, ScaleY: 1}},
						{Time: 0.2, Transform: skeleton.BoneTransform{X: 12, Y: 28, ScaleX: 1.05, ScaleY: 0.95}},
					},
				},
			},
		},
	}

	rig := InochiRig{Skeleton: s}
	compiled, err := CompileSkeletonIntoRig(
		rig,
		map[string]string{"arm_part": "arm_part"},
		map[string]image.Rectangle{"arm_part": image.Rect(100, 100, 260, 200)},
		[2]int{512, 512},
		"stock-inochi-0.8",
	)
	if err != nil {
		t.Fatalf("CompileSkeletonIntoRig: %v", err)
	}
	foundIK2D := false
	foundTX, foundTY, foundSX, foundSY := false, false, false, false
	for _, p := range compiled.Parameters {
		if strings.HasPrefix(p.Name, "Skel::IK2D::") {
			foundIK2D = true
		}
		if strings.HasPrefix(p.Name, "Skel::TX::pelvis") {
			foundTX = true
		}
		if strings.HasPrefix(p.Name, "Skel::TY::pelvis") {
			foundTY = true
		}
		if strings.HasPrefix(p.Name, "Skel::SX::pelvis") {
			foundSX = true
		}
		if strings.HasPrefix(p.Name, "Skel::SY::pelvis") {
			foundSY = true
		}
	}
	if !foundIK2D {
		t.Fatalf("expected Skel::IK2D parameter in compiled rig")
	}
	if !foundTX || !foundTY || !foundSX || !foundSY {
		t.Fatalf("expected full TRS params for pelvis (TX=%v TY=%v SX=%v SY=%v)", foundTX, foundTY, foundSX, foundSY)
	}
	if len(compiled.Animations) == 0 || len(compiled.Animations[0].Lanes) < 4 {
		t.Fatalf("expected >=4 animation lanes (full TRS) in crouch clip, got %+v", compiled.Animations)
	}
}
