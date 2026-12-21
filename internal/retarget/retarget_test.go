package retarget

import (
	"math"
	"testing"

	"dezirobroso/internal/skeleton"
)

// makeHumanoidSkeleton builds a full 20-bone 2D humanoid rig with 4 two-bone IK
// constraints (arms & legs) for arbitrary proportions. When yDown is true, the
// skeleton is constructed in Inochi2D screen space (+Y down, GroundY = 0,
// upper body at negative Y); otherwise in Spine Y-up space (+Y up, GroundY = 0).
func makeHumanoidSkeleton(name string, torsoH, armLen, legLen, shoulderW, headLen float64, yDown bool) *skeleton.Skeleton {
	upSign := 1.0
	if yDown {
		upSign = -1.0
	}
	upDeg := 90.0 * upSign
	downDeg := -90.0 * upSign

	spineLen := torsoH * 0.5
	chestLen := torsoH * 0.5
	neckLen := torsoH * 0.12
	upperArmLen := armLen * (18.0 / 35.0)
	forearmLen := armLen - upperArmLen
	handLen := armLen * 0.15
	thighLen := legLen * (18.0 / 35.0)
	shinLen := legLen - thighLen
	footLen := legLen * 0.20

	hipHalf := shoulderW * 0.35
	shHalf := shoulderW * 0.5
	clavLen := shHalf * 0.45
	armAttachOffset := shHalf - clavLen

	// In local parent coordinates of chest (pointing upDeg):
	// parent +X points along upDeg, parent +Y points left (in Y-up) or right (in Y-down).
	// To place shoulder_L at world (-clavLen, chestTop) and shoulder_R at (+clavLen, chestTop):
	// When parent worldRot = +90 (Y-up): local (x, y) -> world (-y, x), so world X = -localY -> localY = -worldX.
	// When parent worldRot = -90 (Y-down): local (x, y) -> world (+y, -x), so world X = +localY -> localY = +worldX.
	// Thus localY = -upSign * worldX!
	shLLocalY := -upSign * (-armAttachOffset)
	shRLocalY := -upSign * (armAttachOffset)

	// Clavicles point outward horizontally: L = 180 deg, R = 0 deg.
	// Relative to chest (upDeg): L delta = 180 - upDeg, R delta = -upDeg.
	clavLRot := wrapAngleDeg(180.0 - upDeg)
	clavRRot := wrapAngleDeg(0.0 - upDeg)

	// Upper arms hang down (world downDeg) from horizontal clavicles (180 deg for L, 0 deg for R).
	uaLRot := wrapAngleDeg(downDeg - 180.0)
	uaRRot := wrapAngleDeg(downDeg - 0.0)

	// Feet point forward (+X = 0 deg) from downward shins (world downDeg).
	footRelRot := wrapAngleDeg(0.0 - downDeg)

	// Bend directions: elbows bend inward naturally, knees bend forward (+X).
	bendArmL := false
	bendArmR := true
	bendLeg := false
	if yDown {
		bendArmL = !bendArmL
		bendArmR = !bendArmR
		bendLeg = !bendLeg
	}

	return &skeleton.Skeleton{
		Name: name,
		Bones: []skeleton.Bone{
			{Name: "root", X: 0, Y: 0, RotationDeg: 0, Length: 0},
			{Name: "pelvis", Parent: "root", X: 0, Y: legLen * upSign, RotationDeg: 0, Length: 0},
			{Name: "spine", Parent: "pelvis", X: 0, Y: 0, RotationDeg: upDeg, Length: spineLen},
			{Name: "chest", Parent: "spine", X: spineLen, Y: 0, RotationDeg: 0, Length: chestLen},
			{Name: "neck", Parent: "chest", X: chestLen, Y: 0, RotationDeg: 0, Length: neckLen},
			{Name: "head", Parent: "neck", X: neckLen, Y: 0, RotationDeg: 0, Length: headLen},

			// Left arm chain
			{Name: "shoulder_L", Parent: "chest", X: chestLen, Y: shLLocalY, RotationDeg: clavLRot, Length: clavLen},
			{Name: "upper_arm_L", Parent: "shoulder_L", X: clavLen, Y: 0, RotationDeg: uaLRot, Length: upperArmLen},
			{Name: "forearm_L", Parent: "upper_arm_L", X: upperArmLen, Y: 0, RotationDeg: 0, Length: forearmLen},
			{Name: "hand_L", Parent: "forearm_L", X: forearmLen, Y: 0, RotationDeg: 0, Length: handLen},

			// Right arm chain
			{Name: "shoulder_R", Parent: "chest", X: chestLen, Y: shRLocalY, RotationDeg: clavRRot, Length: clavLen},
			{Name: "upper_arm_R", Parent: "shoulder_R", X: clavLen, Y: 0, RotationDeg: uaRRot, Length: upperArmLen},
			{Name: "forearm_R", Parent: "upper_arm_R", X: upperArmLen, Y: 0, RotationDeg: 0, Length: forearmLen},
			{Name: "hand_R", Parent: "forearm_R", X: forearmLen, Y: 0, RotationDeg: 0, Length: handLen},

			// Left leg chain
			{Name: "thigh_L", Parent: "pelvis", X: -hipHalf, Y: 0, RotationDeg: downDeg, Length: thighLen},
			{Name: "shin_L", Parent: "thigh_L", X: thighLen, Y: 0, RotationDeg: 0, Length: shinLen},
			{Name: "foot_L", Parent: "shin_L", X: shinLen, Y: 0, RotationDeg: footRelRot, Length: footLen},

			// Right leg chain
			{Name: "thigh_R", Parent: "pelvis", X: hipHalf, Y: 0, RotationDeg: downDeg, Length: thighLen},
			{Name: "shin_R", Parent: "thigh_R", X: thighLen, Y: 0, RotationDeg: 0, Length: shinLen},
			{Name: "foot_R", Parent: "shin_R", X: shinLen, Y: 0, RotationDeg: footRelRot, Length: footLen},
		},
		IK: []skeleton.IKConstraint{
			{Name: "arm_L_ik", Bones: []string{"upper_arm_L", "forearm_L"}, BendPositive: bendArmL, Mix: 1.0, Solver: skeleton.IKSolverTwoBone},
			{Name: "arm_R_ik", Bones: []string{"upper_arm_R", "forearm_R"}, BendPositive: bendArmR, Mix: 1.0, Solver: skeleton.IKSolverTwoBone},
			{Name: "leg_L_ik", Bones: []string{"thigh_L", "shin_L"}, BendPositive: bendLeg, Mix: 1.0, Solver: skeleton.IKSolverTwoBone},
			{Name: "leg_R_ik", Bones: []string{"thigh_R", "shin_R"}, BendPositive: bendLeg, Mix: 1.0, Solver: skeleton.IKSolverTwoBone},
		},
	}
}

// 2-head-tall chibi: TorsoHeight=40, ArmLength=35, LegLength=35.
func makeChibiSkeleton(yDown bool) *skeleton.Skeleton {
	return makeHumanoidSkeleton("chibi_2head", 40, 35, 35, 32, 65, yDown)
}

// 7-head-tall anime character: TorsoHeight=180, ArmLength=170, LegLength=220.
func makeTallAnimeSkeleton(yDown bool) *skeleton.Skeleton {
	return makeHumanoidSkeleton("tall_anime_7head", 180, 170, 220, 96, 85, yDown)
}

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func evalClipPose(t *testing.T, s *skeleton.Skeleton, clip skeleton.Clip, tm float64) (*skeleton.Pose, skeleton.ClipEvalResult) {
	t.Helper()
	work := *s
	work.Clips = []skeleton.Clip{clip}
	eval := skeleton.EvaluateClipsFull(&work, []skeleton.TrackState{{
		ClipName: clip.Name,
		Time:     tm,
		Weight:   1.0,
		Loop:     skeleton.Bool(false),
		Blend:    skeleton.BlendOverride,
	}})
	pose, err := skeleton.EvalFK(s, eval.BoneOverrides)
	if err != nil {
		t.Fatalf("EvalFK at t=%g failed: %v", tm, err)
	}
	if len(s.IK) > 0 && len(clip.IKTracks) > 0 {
		ikSkel := *s
		ikCopy := make([]skeleton.IKConstraint, 0, len(s.IK))
		for _, ik := range s.IK {
			if _, animated := clip.IKTracks[ik.Name]; !animated {
				continue
			}
			if m, ok := eval.IKMix[ik.Name]; ok {
				ik.Mix = m
			}
			if b, ok := eval.IKBend[ik.Name]; ok {
				ik.BendPositive = b
			}
			ikCopy = append(ikCopy, ik)
		}
		ikSkel.IK = ikCopy
		if err := skeleton.SolveIK(&ikSkel, pose, eval.IKTargets); err != nil {
			t.Fatalf("SolveIK at t=%g failed: %v", tm, err)
		}
	}
	return pose, eval
}

func TestClassifyBoneRoleMultiLanguage(t *testing.T) {
	cases := []struct {
		name string
		want BoneRole
	}{
		// English / Spine / Mixamo / Live2D / Biped
		{"root", RoleRoot},
		{"master_origin", RoleRoot},
		{"pelvis", RolePelvis},
		{"Hips", RolePelvis},
		{"spine", RoleSpine},
		{"Spine1", RoleSpine},
		{"torso", RoleSpine},
		{"chest", RoleChest},
		{"Spine2", RoleChest},
		{"upper_body", RoleChest},
		{"neck", RoleNeck},
		{"head", RoleHead},
		{"shoulder_L", RoleShoulderL},
		{"LeftClavicle", RoleShoulderL},
		{"shoulder_R", RoleShoulderR},
		{"upper_arm_L", RoleUpperArmL},
		{"mixamorig:LeftArm", RoleUpperArmL},
		{"ParamArmL", RoleUpperArmL},
		{"upper_arm_R", RoleUpperArmR},
		{"RightUpperArm", RoleUpperArmR},
		{"forearm_L", RoleForearmL},
		{"LeftForeArm", RoleForearmL},
		{"forearm_R", RoleForearmR},
		{"lower_arm_R", RoleForearmR},
		{"hand_L", RoleHandL},
		{"wrist_R", RoleHandR},
		{"thigh_L", RoleThighL},
		{"mixamorig:RightUpLeg", RoleThighR},
		{"shin_L", RoleShinL},
		{"Bip01 R Calf", RoleShinR},
		{"lower_leg_R", RoleShinR},
		{"foot_L", RoleFootL},
		{"LeftFoot", RoleFootL},
		{"ankle_R", RoleFootR},

		// Simplified & Traditional Chinese
		{"根骨", RoleRoot},
		{"根节点", RoleRoot},
		{"骨盆", RolePelvis},
		{"脊椎", RoleSpine},
		{"躯干", RoleSpine},
		{"胸部", RoleChest},
		{"脖子", RoleNeck},
		{"头", RoleHead},
		{"頭部", RoleHead},
		{"左肩", RoleShoulderL},
		{"右锁骨", RoleShoulderR},
		{"左上臂", RoleUpperArmL},
		{"右上臂", RoleUpperArmR},
		{"左前臂", RoleForearmL},
		{"右前臂", RoleForearmR},
		{"左手", RoleHandL},
		{"右手腕", RoleHandR},
		{"左大腿", RoleThighL},
		{"右大腿", RoleThighR},
		{"左小腿", RoleShinL},
		{"右小腿", RoleShinR},
		{"左脚", RoleFootL},
		{"右腳", RoleFootR},

		// Japanese (Kanji, Hiragana, Katakana)
		{"ルート", RoleRoot},
		{"全ての親", RoleRoot},
		{"骨盤", RolePelvis},
		{"背骨", RoleSpine},
		{"胸", RoleChest},
		{"首", RoleNeck},
		{"頭", RoleHead},
		{"あたま", RoleHead},
		{"左肩", RoleShoulderL},
		{"右肩", RoleShoulderR},
		{"左上腕", RoleUpperArmL},
		{"右腕", RoleUpperArmR},
		{"左ひじ", RoleForearmL},
		{"右前腕", RoleForearmR},
		{"左手首", RoleHandL},
		{"右手", RoleHandR},
		{"左太もも", RoleThighL},
		{"右もも", RoleThighR},
		{"左すね", RoleShinL},
		{"右ひざ", RoleShinR},
		{"左足", RoleFootL},
		{"右足首", RoleFootR},

		// Unknown / no false positive side match
		{"accessory_ribbon_01", RoleUnknown},
		{"hair_ahoge", RoleUnknown},
	}

	for _, tc := range cases {
		got := ClassifyBoneRole(tc.name, nil)
		if got != tc.want {
			t.Errorf("ClassifyBoneRole(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}

	// Explicit override takes priority over heuristic classification.
	ov := map[string]BoneRole{"custom_ctrl_01": RoleHead, "head": RoleChest}
	if got := ClassifyBoneRole("custom_ctrl_01", ov); got != RoleHead {
		t.Fatalf("override custom_ctrl_01 = %q, want %q", got, RoleHead)
	}
	if got := ClassifyBoneRole("HEAD", ov); got != RoleChest {
		t.Fatalf("case-insensitive override HEAD = %q, want %q", got, RoleChest)
	}
}

func TestAnalyzeSkeletonChibiAndTall(t *testing.T) {
	chibi := makeChibiSkeleton(false)
	if err := chibi.Validate(); err != nil {
		t.Fatalf("chibi skeleton invalid: %v", err)
	}
	cm, err := AnalyzeSkeleton(chibi, nil)
	if err != nil {
		t.Fatalf("AnalyzeSkeleton(chibi): %v", err)
	}
	if !almostEqual(cm.TorsoHeight, 40, 1e-4) {
		t.Errorf("chibi TorsoHeight = %g, want 40", cm.TorsoHeight)
	}
	if !almostEqual(cm.ArmLengthL, 35, 1e-4) || !almostEqual(cm.ArmLengthR, 35, 1e-4) {
		t.Errorf("chibi ArmLength L/R = %g/%g, want 35/35", cm.ArmLengthL, cm.ArmLengthR)
	}
	if !almostEqual(cm.LegLengthL, 35, 1e-4) || !almostEqual(cm.LegLengthR, 35, 1e-4) {
		t.Errorf("chibi LegLength L/R = %g/%g, want 35/35", cm.LegLengthL, cm.LegLengthR)
	}
	if !almostEqual(cm.GroundY, 0, 1e-4) {
		t.Errorf("chibi GroundY = %g, want 0", cm.GroundY)
	}
	if cm.UpSign != 1.0 {
		t.Errorf("chibi UpSign = %g, want +1", cm.UpSign)
	}
	if len(cm.RoleToBone) != len(AllBoneRoles) {
		t.Errorf("chibi mapped %d roles, want %d", len(cm.RoleToBone), len(AllBoneRoles))
	}

	tall := makeTallAnimeSkeleton(false)
	if err := tall.Validate(); err != nil {
		t.Fatalf("tall skeleton invalid: %v", err)
	}
	tm, err := AnalyzeSkeleton(tall, nil)
	if err != nil {
		t.Fatalf("AnalyzeSkeleton(tall): %v", err)
	}
	if !almostEqual(tm.TorsoHeight, 180, 1e-4) {
		t.Errorf("tall TorsoHeight = %g, want 180", tm.TorsoHeight)
	}
	if !almostEqual(tm.ArmLengthL, 170, 1e-4) || !almostEqual(tm.ArmLengthR, 170, 1e-4) {
		t.Errorf("tall ArmLength L/R = %g/%g, want 170/170", tm.ArmLengthL, tm.ArmLengthR)
	}
	if !almostEqual(tm.LegLengthL, 220, 1e-4) || !almostEqual(tm.LegLengthR, 220, 1e-4) {
		t.Errorf("tall LegLength L/R = %g/%g, want 220/220", tm.LegLengthL, tm.LegLengthR)
	}
	if !almostEqual(tm.GroundY, 0, 1e-4) {
		t.Errorf("tall GroundY = %g, want 0", tm.GroundY)
	}

	// Verify Y-down (Inochi2D screen space) detection.
	tallYDown := makeTallAnimeSkeleton(true)
	if err := tallYDown.Validate(); err != nil {
		t.Fatalf("tall Y-down skeleton invalid: %v", err)
	}
	ydm, err := AnalyzeSkeleton(tallYDown, nil)
	if err != nil {
		t.Fatalf("AnalyzeSkeleton(tallYDown): %v", err)
	}
	if ydm.UpSign != -1.0 {
		t.Errorf("tallYDown UpSign = %g, want -1", ydm.UpSign)
	}
	if !almostEqual(ydm.TorsoHeight, 180, 1e-4) || !almostEqual(ydm.LegLengthL, 220, 1e-4) || !almostEqual(ydm.GroundY, 0, 1e-4) {
		t.Errorf("tallYDown metrics = torso:%g leg:%g ground:%g", ydm.TorsoHeight, ydm.LegLengthL, ydm.GroundY)
	}
}

func TestRetargetAllPresetsChibiAndTall(t *testing.T) {
	presets := BuiltinPresets()
	if len(presets) != 8 {
		t.Fatalf("BuiltinPresets() returned %d presets, want 8", len(presets))
	}

	expectedNames := []string{
		"idle_breath", "wave_hello", "heart_hands", "happy_jump",
		"shy_fidget", "nod_agree", "startled", "walk_cycle",
	}
	for _, name := range expectedNames {
		p, ok := PresetByName(name)
		if !ok || p == nil {
			t.Fatalf("PresetByName(%q) not found", name)
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("preset %q failed IR Validate: %v", name, err)
		}
	}

	rigs := []*skeleton.Skeleton{
		makeChibiSkeleton(false),
		makeTallAnimeSkeleton(false),
		makeChibiSkeleton(true),
		makeTallAnimeSkeleton(true),
	}

	for _, rig := range rigs {
		ikByName := make(map[string]skeleton.IKConstraint, len(rig.IK))
		for _, ik := range rig.IK {
			ikByName[ik.Name] = ik
		}

		for _, preset := range presets {
			res, err := RetargetClip(preset, rig, RetargetOptions{})
			if err != nil {
				t.Fatalf("RetargetClip(%q -> %q) error: %v", preset.Name, rig.Name, err)
			}
			if res.Clip == nil {
				t.Fatalf("RetargetClip(%q -> %q) returned nil clip", preset.Name, rig.Name)
			}
			if len(res.UnmappedRoles) != 0 {
				t.Errorf("RetargetClip(%q -> %q) unexpected unmapped roles: %v", preset.Name, rig.Name, res.UnmappedRoles)
			}

			// Verify skeleton.Validate() passes with the retargeted clip attached.
			rigWithClip := *rig
			rigWithClip.Clips = []skeleton.Clip{*res.Clip}
			if err := rigWithClip.Validate(); err != nil {
				t.Fatalf("skeleton.Validate() failed for (%q -> %q): %v", preset.Name, rig.Name, err)
			}

			// Verify all keyframes are finite and sorted monotonically.
			for bn, keys := range res.Clip.BoneTracks {
				for i, k := range keys {
					if !isFinite(k.Time) || !isFinite(k.Transform.X) || !isFinite(k.Transform.Y) ||
						!isFinite(k.Transform.RotationDeg) || !isFinite(k.Transform.ScaleX) || !isFinite(k.Transform.ScaleY) {
						t.Fatalf("(%q -> %q) bone %q key %d non-finite: %+v", preset.Name, rig.Name, bn, i, k)
					}
					if i > 0 && k.Time < keys[i-1].Time {
						t.Fatalf("(%q -> %q) bone %q key %d out of order: %g < %g", preset.Name, rig.Name, bn, i, k.Time, keys[i-1].Time)
					}
				}
			}
			for ikn, keys := range res.Clip.IKTracks {
				for i, k := range keys {
					if !isFinite(k.Time) || !isFinite(k.TargetX) || !isFinite(k.TargetY) {
						t.Fatalf("(%q -> %q) ik %q key %d non-finite: %+v", preset.Name, rig.Name, ikn, i, k)
					}
					if k.Mix != nil && (!isFinite(*k.Mix) || *k.Mix < 0 || *k.Mix > 1) {
						t.Fatalf("(%q -> %q) ik %q key %d invalid mix %g", preset.Name, rig.Name, ikn, i, *k.Mix)
					}
					if i > 0 && k.Time < keys[i-1].Time {
						t.Fatalf("(%q -> %q) ik %q key %d out of order", preset.Name, rig.Name, ikn, i)
					}
				}
			}
			for pn, keys := range res.ParamTracks {
				for i, k := range keys {
					if !isFinite(k.Time) || !isFinite(k.Value) {
						t.Fatalf("(%q -> %q) param %q key %d non-finite", preset.Name, rig.Name, pn, i)
					}
				}
			}

			// Verify every IK keyframe target is strictly within 0.98 * (L1 + L2)
			// of its chain root at the keyframe's evaluated FK pose.
			for ikn, keys := range res.Clip.IKTracks {
				ik := ikByName[ikn]
				for i, k := range keys {
					eval := skeleton.EvaluateClipsFull(&rigWithClip, []skeleton.TrackState{{
						ClipName: res.Clip.Name,
						Time:     k.Time,
						Weight:   1.0,
						Loop:     skeleton.Bool(false),
						Blend:    skeleton.BlendOverride,
					}})
					fkPose, err := skeleton.EvalFK(rig, eval.BoneOverrides)
					if err != nil {
						t.Fatalf("EvalFK(%q -> %q) t=%g: %v", preset.Name, rig.Name, k.Time, err)
					}
					rootPos := fkPose.Bones[ik.Bones[0]].Origin
					reach := chainTotalLength(fkPose, ik.Bones)
					dist := vecDist(rootPos, [2]float64{k.TargetX, k.TargetY})
					limit := 0.98*reach + 1e-5
					if dist > limit {
						t.Errorf("(%q -> %q) ik %q key %d (t=%g): dist=%g exceeds 0.98*reach=%g",
							preset.Name, rig.Name, ikn, i, k.Time, dist, 0.98*reach)
					}
				}
			}

			// Verify BakeClipToFKAngles succeeds cleanly on every retargeted clip.
			baked, err := skeleton.BakeClipToFKAngles(rig, *res.Clip, 24.0)
			if err != nil {
				t.Fatalf("BakeClipToFKAngles(%q -> %q) failed: %v", preset.Name, rig.Name, err)
			}
			if baked.FrameCount < 2 {
				t.Errorf("BakeClipToFKAngles(%q -> %q) produced too few frames: %d", preset.Name, rig.Name, baked.FrameCount)
			}
		}
	}
}

func TestWalkCycleFootLocksChibiAndTall(t *testing.T) {
	walk, ok := PresetByName("walk_cycle")
	if !ok {
		t.Fatal("walk_cycle preset missing")
	}

	type rigSpec struct {
		label string
		skel  *skeleton.Skeleton
		tol   float64
	}
	specs := []rigSpec{
		{"chibi_yup", makeChibiSkeleton(false), 0.25},
		{"tall_yup", makeTallAnimeSkeleton(false), 0.50},
		{"chibi_ydown", makeChibiSkeleton(true), 0.25},
		{"tall_ydown", makeTallAnimeSkeleton(true), 0.50},
	}

	strideSpans := make(map[string]float64, len(specs))

	for _, sp := range specs {
		res, err := RetargetClip(walk, sp.skel, RetargetOptions{})
		if err != nil {
			t.Fatalf("RetargetClip(walk_cycle -> %s): %v", sp.label, err)
		}
		groundY := res.Metrics.GroundY
		upSign := res.Metrics.UpSign

		minFootLX, maxFootLX := math.Inf(1), math.Inf(-1)
		maxSwingLiftL, maxSwingLiftR := 0.0, 0.0

		// Sample 61 dense timestamps (includes both keyframe & interpolated midpoints).
		const samples = 60
		for i := 0; i <= samples; i++ {
			tm := walk.Duration * float64(i) / float64(samples)
			pose, _ := evalClipPose(t, sp.skel, *res.Clip, tm)

			fL := pose.Bones["foot_L"]
			fR := pose.Bones["foot_R"]

			if fL.Origin[0] < minFootLX {
				minFootLX = fL.Origin[0]
			}
			if fL.Origin[0] > maxFootLX {
				maxFootLX = fL.Origin[0]
			}

			// foot_L locked on [0.0, 0.5].
			if tm >= 0.0 && tm <= 0.5 {
				errOrig := math.Abs(fL.Origin[1] - groundY)
				errTip := math.Abs(fL.Tip[1] - groundY)
				if errOrig > sp.tol || errTip > sp.tol {
					t.Errorf("%s t=%.3f foot_L locked: originY=%g tipY=%g groundY=%g (tol=%g)",
						sp.label, tm, fL.Origin[1], fL.Tip[1], groundY, sp.tol)
				}
			} else {
				lift := (fL.Origin[1] - groundY) * upSign
				if lift > maxSwingLiftL {
					maxSwingLiftL = lift
				}
			}

			// foot_R locked on [0.5, 1.0].
			if tm >= 0.5 && tm <= 1.0 {
				errOrig := math.Abs(fR.Origin[1] - groundY)
				errTip := math.Abs(fR.Tip[1] - groundY)
				if errOrig > sp.tol || errTip > sp.tol {
					t.Errorf("%s t=%.3f foot_R locked: originY=%g tipY=%g groundY=%g (tol=%g)",
						sp.label, tm, fR.Origin[1], fR.Tip[1], groundY, sp.tol)
				}
			} else {
				lift := (fR.Origin[1] - groundY) * upSign
				if lift > maxSwingLiftR {
					maxSwingLiftR = lift
				}
			}
		}

		// Verify swinging feet genuinely lift off the ground during swing phase.
		minExpectedLift := res.Metrics.LegLengthL * 0.05
		if maxSwingLiftL < minExpectedLift || maxSwingLiftR < minExpectedLift {
			t.Errorf("%s swing lift too small: L=%g R=%g (want >= %g)",
				sp.label, maxSwingLiftL, maxSwingLiftR, minExpectedLift)
		}

		strideSpans[sp.label] = maxFootLX - minFootLX
	}

	// Proportion adaptation check: tall anime stride should scale with LegLength
	// (~220 / 35 ≈ 6.29x larger than chibi).
	ratio := strideSpans["tall_yup"] / strideSpans["chibi_yup"]
	wantRatio := 220.0 / 35.0
	if math.Abs(ratio-wantRatio) > 0.5 {
		t.Errorf("tall/chibi stride ratio = %.2f (tall=%.2f, chibi=%.2f), want ~%.2f",
			ratio, strideSpans["tall_yup"], strideSpans["chibi_yup"], wantRatio)
	}
}

func TestSingularityClampAndReachSafety(t *testing.T) {
	chibi := makeChibiSkeleton(false)
	tall := makeTallAnimeSkeleton(false)

	extreme := &MotionClipIR{
		Name:     "extreme_reach",
		Duration: 1.0,
		IKTracks: []IKTrackIR{
			{
				Name:         "far_hand_R",
				EffectorRole: RoleHandR,
				AnchorRole:   RoleUpperArmR,
				ScaleBasis:   ScaleBasisArmR,
				Keys: []IKKeyIR{
					{Time: 0.0, NormX: 5.0, NormY: 5.0, Mix: 1.0},
					{Time: 0.5, NormX: 0.0, NormY: 0.0, Mix: 1.0}, // zero-distance singularity
					{Time: 1.0, NormX: -4.0, NormY: 3.0, Mix: 1.0},
				},
			},
		},
	}

	for _, rig := range []*skeleton.Skeleton{chibi, tall} {
		res, err := RetargetClip(extreme, rig, RetargetOptions{})
		if err != nil {
			t.Fatalf("RetargetClip extreme on %q: %v", rig.Name, err)
		}
		if res.ClampedIKCount == 0 {
			t.Errorf("%q: expected ClampedIKCount > 0 for extreme out-of-reach targets", rig.Name)
		}
		rigWithClip := *rig
		rigWithClip.Clips = []skeleton.Clip{*res.Clip}
		if err := rigWithClip.Validate(); err != nil {
			t.Fatalf("%q Validate failed: %v", rig.Name, err)
		}
		bindPose, _ := skeleton.EvalBindPose(rig)
		rootPos := bindPose.Bones["upper_arm_R"].Origin
		reach := chainTotalLength(bindPose, []string{"upper_arm_R", "forearm_R"})
		for i, k := range res.Clip.IKTracks["arm_R_ik"] {
			d := vecDist(rootPos, [2]float64{k.TargetX, k.TargetY})
			if d > 0.98*reach+1e-5 {
				t.Errorf("%q key %d dist=%g > 0.98*reach=%g", rig.Name, i, d, 0.98*reach)
			}
			if d < 1e-3 {
				t.Errorf("%q key %d collapsed to zero distance: %g", rig.Name, i, d)
			}
		}
	}
}

func TestRetargetPartialAndPureFKAndCJK(t *testing.T) {
	// 1. Upper-body-only VTuber bust (no legs): should report unmapped leg roles
	//    and still produce a valid clip.
	bust := &skeleton.Skeleton{
		Name: "vtuber_bust",
		Bones: []skeleton.Bone{
			{Name: "根骨", X: 0, Y: 0},
			{Name: "脊柱", Parent: "根骨", X: 0, Y: 0, RotationDeg: 90, Length: 60},
			{Name: "胸部", Parent: "脊柱", X: 60, Y: 0, Length: 60},
			{Name: "首", Parent: "胸部", X: 60, Y: 0, Length: 15},
			{Name: "頭", Parent: "首", X: 15, Y: 0, Length: 55},
			{Name: "左上臂", Parent: "胸部", X: 60, Y: 30, RotationDeg: 180, Length: 50},
			{Name: "左前臂", Parent: "左上臂", X: 50, Y: 0, Length: 45},
			{Name: "左手", Parent: "左前臂", X: 45, Y: 0, Length: 12},
			{Name: "右上臂", Parent: "胸部", X: 60, Y: -30, RotationDeg: 180, Length: 50},
			{Name: "右前臂", Parent: "右上臂", X: 50, Y: 0, Length: 45},
			{Name: "右手", Parent: "右前臂", X: 45, Y: 0, Length: 12},
		},
	}

	wave, _ := PresetByName("wave_hello")
	res, err := RetargetClip(wave, bust, RetargetOptions{})
	if err != nil {
		t.Fatalf("RetargetClip(wave_hello -> bust): %v", err)
	}
	if len(res.UnmappedRoles) == 0 {
		t.Error("expected unmapped leg roles on upper-body bust")
	}
	// Because bust has no IKConstraint on s.IK, BakeMissingIKToFK should bake arm IK
	// into FK tracks and NOT emit any unknown IKTracks.
	if len(res.Clip.IKTracks) != 0 {
		t.Errorf("expected no IKTracks on pure-FK bust, got %v", res.Clip.IKTracks)
	}
	if len(res.Clip.BoneTracks["右上臂"]) == 0 || len(res.Clip.BoneTracks["右前臂"]) == 0 {
		t.Error("expected wave_hello right arm IK to bake into FK tracks for 右上臂/右前臂")
	}
	bustCopy := *bust
	bustCopy.Clips = []skeleton.Clip{*res.Clip}
	if err := bustCopy.Validate(); err != nil {
		t.Fatalf("bust Validate failed: %v", err)
	}

	// 2. Full chibi with all IK constraints stripped (pure FK rig): walk_cycle
	//    should bake leg IK cleanly and keep feet near GroundY!
	fkChibi := makeChibiSkeleton(false)
	fkChibi.IK = nil
	walk, _ := PresetByName("walk_cycle")
	fkRes, err := RetargetClip(walk, fkChibi, RetargetOptions{})
	if err != nil {
		t.Fatalf("RetargetClip(walk_cycle -> pure FK chibi): %v", err)
	}
	if len(fkRes.Clip.IKTracks) != 0 {
		t.Fatalf("expected 0 IKTracks on pure-FK skeleton, got %d", len(fkRes.Clip.IKTracks))
	}
	fkCopy := *fkChibi
	fkCopy.Clips = []skeleton.Clip{*fkRes.Clip}
	if err := fkCopy.Validate(); err != nil {
		t.Fatalf("pure-FK chibi Validate failed: %v", err)
	}
	for i := 0; i <= 20; i++ {
		tm := 0.5 * float64(i) / 20.0
		pose, _ := evalClipPose(t, fkChibi, *fkRes.Clip, tm)
		if math.Abs(pose.Bones["foot_L"].Origin[1]-fkRes.Metrics.GroundY) > 0.5 {
			t.Errorf("pure-FK chibi t=%.3f foot_L.Origin[1]=%g, want GroundY=%g",
				tm, pose.Bones["foot_L"].Origin[1], fkRes.Metrics.GroundY)
		}
	}
}

func TestHappyJumpAirborneAndPresetIsolation(t *testing.T) {
	jump, ok := PresetByName("happy_jump")
	if !ok {
		t.Fatal("happy_jump preset missing")
	}

	// Verify both chibi and tall anime keep feet planted in anticipation/landing
	// and cleanly leave GroundY at jump apex.
	for _, rig := range []*skeleton.Skeleton{makeChibiSkeleton(false), makeTallAnimeSkeleton(false)} {
		res, err := RetargetClip(jump, rig, RetargetOptions{})
		if err != nil {
			t.Fatalf("RetargetClip(happy_jump -> %s): %v", rig.Name, err)
		}
		groundY := res.Metrics.GroundY
		upSign := res.Metrics.UpSign

		// Anticipation (t=0.10): planted.
		pPre, _ := evalClipPose(t, rig, *res.Clip, 0.10)
		if math.Abs(pPre.Bones["foot_L"].Origin[1]-groundY) > 0.5 || math.Abs(pPre.Bones["foot_R"].Origin[1]-groundY) > 0.5 {
			t.Errorf("%s happy_jump t=0.10 expected feet planted at GroundY=%g, got L=%g R=%g",
				rig.Name, groundY, pPre.Bones["foot_L"].Origin[1], pPre.Bones["foot_R"].Origin[1])
		}

		// Airborne apex (t=0.58): both feet clearly above ground.
		pApex, _ := evalClipPose(t, rig, *res.Clip, 0.58)
		liftL := (pApex.Bones["foot_L"].Origin[1] - groundY) * upSign
		liftR := (pApex.Bones["foot_R"].Origin[1] - groundY) * upSign
		minLift := res.Metrics.TorsoHeight * 0.25
		if liftL < minLift || liftR < minLift {
			t.Errorf("%s happy_jump apex t=0.58 lift too small: L=%g R=%g (want >= %g)",
				rig.Name, liftL, liftR, minLift)
		}

		// Recovery (t=1.10): planted again.
		pPost, _ := evalClipPose(t, rig, *res.Clip, 1.10)
		if math.Abs(pPost.Bones["foot_L"].Origin[1]-groundY) > 0.5 || math.Abs(pPost.Bones["foot_R"].Origin[1]-groundY) > 0.5 {
			t.Errorf("%s happy_jump t=1.10 expected feet planted at GroundY=%g, got L=%g R=%g",
				rig.Name, groundY, pPost.Bones["foot_L"].Origin[1], pPost.Bones["foot_R"].Origin[1])
		}
	}

	// Verify PresetByName returns isolated copies and Clone preserves structure.
	a, _ := PresetByName("wave_hello")
	cloned := a.Clone()
	a.Name = "mutated"
	a.BoneTracks[0].Keys[0].DeltaRotDeg = 999
	b, _ := PresetByName("wave_hello")
	if b.Name != "wave_hello" || b.BoneTracks[0].Keys[0].DeltaRotDeg == 999 {
		t.Fatal("mutating returned preset corrupted library")
	}
	if cloned.Name != "wave_hello" || cloned.BoneTracks[0].Keys[0].DeltaRotDeg == 999 {
		t.Fatal("mutating source clip corrupted Clone")
	}

	// Verify Validate rejects invalid MotionClipIR definitions.
	if err := (&MotionClipIR{Name: "", Duration: 1}).Validate(); err == nil {
		t.Error("expected error for empty clip name")
	}
	if err := (&MotionClipIR{Name: "bad_dur", Duration: -1}).Validate(); err == nil {
		t.Error("expected error for negative duration")
	}
	if err := (&MotionClipIR{Name: "bad_lock", Duration: 1, FootLocks: []FootLockInterval{{FootRole: RoleHead, StartTime: 0, EndTime: 1}}}).Validate(); err == nil {
		t.Error("expected error for non-foot role in FootLockInterval")
	}
}
