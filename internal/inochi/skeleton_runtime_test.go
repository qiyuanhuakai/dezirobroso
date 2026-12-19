package inochi

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/skeleton"
)

func buildArmTestModel(t *testing.T) *Model {
	t.Helper()
	// Two overlapping arm parts + a ribbon part in a single valid Inochi2D v0.8.7 INP.
	// UpperArm sits at world origin (0,0) spanning x=[0..20], y=[-5..5].
	// Forearm has node transform.trans=[20, 0, 0] and local x=[0..20], y=[-5..5] (world x=[20..40]).
	// Ribbon sits at world (0, 20) spanning x=[0..20], y=[-2..2].
	payload := map[string]any{
		"meta": map[string]any{
			"name":           "ArmSkeletonTest",
			"version":        "1.0-alpha",
			"preservePixels": false,
		},
		"physics": map[string]any{"pixelsPerMeter": 1000.0, "gravity": 9.8},
		"nodes": map[string]any{
			"uuid":       uint32(1),
			"name":       "Root",
			"type":       "Node",
			"enabled":    true,
			"zsort":      0.0,
			"lockToRoot": false,
			"transform":  map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children": []any{
				map[string]any{
					"uuid":           uint32(20),
					"name":           "UpperArm",
					"type":           "Part",
					"enabled":        true,
					"zsort":          0.0,
					"lockToRoot":     false,
					"opacity":        1.0,
					"mask_threshold": 0.5,
					"blend_mode":     "Normal",
					"transform":      map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"textures":       []uint32{0, 4294967295, 4294967295},
					"mesh": map[string]any{
						"verts":   []float64{0, -5, 20, -5, 20, 5, 0, 5},
						"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
						"indices": []int{0, 1, 2, 0, 2, 3},
						"origin":  []float64{0, 0},
					},
				},
				map[string]any{
					"uuid":           uint32(21),
					"name":           "Forearm",
					"type":           "Part",
					"enabled":        true,
					"zsort":          -1.0,
					"lockToRoot":     false,
					"opacity":        1.0,
					"mask_threshold": 0.5,
					"blend_mode":     "Normal",
					"transform":      map[string]any{"trans": []float64{20, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"textures":       []uint32{0, 4294967295, 4294967295},
					"mesh": map[string]any{
						"verts":   []float64{0, -5, 20, -5, 20, 5, 0, 5},
						"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
						"indices": []int{0, 1, 2, 0, 2, 3},
						"origin":  []float64{0, 0},
					},
				},
				map[string]any{
					"uuid":           uint32(22),
					"name":           "Ribbon",
					"type":           "Part",
					"enabled":        true,
					"zsort":          -2.0,
					"lockToRoot":     false,
					"opacity":        1.0,
					"mask_threshold": 0.5,
					"blend_mode":     "Normal",
					"transform":      map[string]any{"trans": []float64{0, 20, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"textures":       []uint32{0, 4294967295, 4294967295},
					"mesh": map[string]any{
						"verts":   []float64{0, -2, 20, -2, 20, 2, 0, 2},
						"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
						"indices": []int{0, 1, 2, 0, 2, 3},
						"origin":  []float64{0, 0},
					},
				},
			},
		},
		"param":      []any{},
		"automation": []any{},
		"animations": map[string]any{},
	}
	m, err := Decode(buildTestINP(t, payload))
	if err != nil {
		t.Fatalf("Decode arm model: %v", err)
	}
	return m
}

func buildArmSkeleton() *skeleton.Skeleton {
	return &skeleton.Skeleton{
		Name: "ArmRig",
		Bones: []skeleton.Bone{
			{Name: "upper", X: 0, Y: 0, RotationDeg: 0, Length: 20},
			{Name: "lower", Parent: "upper", X: 20, Y: 0, RotationDeg: 0, Length: 20},
		},
		Skin: map[string]skeleton.PartSkin{
			"UpperArm": {
				Vertices: []skeleton.VertexInfluence{
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "lower", Weight: 0.5}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 0.5}, {Bone: "lower", Weight: 0.5}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
				},
			},
			"Forearm": {
				Vertices: []skeleton.VertexInfluence{
					{Weights: []skeleton.BoneWeight{{Bone: "lower", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "lower", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "lower", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "lower", Weight: 1.0}}},
				},
			},
		},
		IK: []skeleton.IKConstraint{
			{
				Name:         "arm_ik",
				Bones:        []string{"upper", "lower"},
				TargetX:      40,
				TargetY:      0,
				BendPositive: true,
				Mix:          1.0,
				Solver:       skeleton.IKSolverTwoBone,
			},
		},
		Welds: []skeleton.WeldConstraint{
			{
				Name:      "elbow_seam",
				PartA:     "UpperArm",
				PartB:     "Forearm",
				Stiffness: 1.0,
				Dominance: 0.0,
				Pairs: []skeleton.WeldPair{
					{VertA: 1, VertB: 0}, // upper-right of UpperArm <-> upper-left of Forearm
					{VertA: 2, VertB: 3}, // lower-right of UpperArm <-> lower-left of Forearm
				},
			},
		},
		Clips: []skeleton.Clip{
			{
				Name:     "raise_90",
				Duration: 1.0,
				BoneTracks: map[string][]skeleton.BoneKeyframe{
					"upper": {
						{Time: 0, Transform: skeleton.BoneTransform{RotationDeg: 0}},
						{Time: 1, Transform: skeleton.BoneTransform{RotationDeg: 90}},
					},
				},
				IKTracks: map[string][]skeleton.IKKeyframe{
					"arm_ik": {
						{Time: 0, TargetX: 40, TargetY: 0, Mix: skeleton.Float64(0)},
						{Time: 1, TargetX: 0, TargetY: 40, Mix: skeleton.Float64(0)},
					},
				},
			},
		},
	}
}

func TestSkeletonPlayerRestSpaceParamAndIKDQS(t *testing.T) {
	m := buildArmTestModel(t)
	skel := buildArmSkeleton()

	player, err := NewSkeletonPlayer(m, skel, "")
	if err != nil {
		t.Fatalf("NewSkeletonPlayer: %v", err)
	}
	if player.SkinMode() != skeleton.SkinDQS {
		t.Fatalf("expected default SkinDQS, got %q", player.SkinMode())
	}
	if id, ok := player.PartUUID("UpperArm"); !ok || id != 20 {
		t.Fatalf("UpperArm UUID = (%d, %v), want (20, true)", id, ok)
	}
	if id, ok := player.PartUUID("Forearm"); !ok || id != 21 {
		t.Fatalf("Forearm UUID = (%d, %v), want (21, true)", id, ok)
	}

	// 1. Bind pose (IK target at rest tip (40,0)): all VertexOverride deltas must be ~0.
	ovRest, posedRest, err := player.Step(0, nil, nil, nil)
	if err != nil {
		t.Fatalf("Step rest: %v", err)
	}
	if len(ovRest) != 2 {
		t.Fatalf("expected 2 VertexOverride entries (Forearm, UpperArm), got %d", len(ovRest))
	}
	for _, ov := range ovRest {
		for vi, d := range ov.Deltas {
			if math.Abs(float64(d[0])) > 1e-4 || math.Abs(float64(d[1])) > 1e-4 {
				t.Fatalf("non-zero rest delta on part #%d vert %d: %v", ov.PartUUID, vi, d)
			}
		}
	}
	// Verify Forearm rest world coordinates include its transform.trans (+20, 0).
	if posedRest["Forearm"][1][0] != 40 || posedRest["Forearm"][1][1] != -5 {
		t.Fatalf("unexpected Forearm rest world vert[1]: %v", posedRest["Forearm"][1])
	}

	// 2. Rest-space localParamDeltas composed strictly BEFORE DQS skinning:
	// Rotate upper bone +90 deg via clip (with IK mix=0) and apply local (+4, 0) delta
	// to UpperArm vert 0 (rest=(0,-5)). After +90 deg rotation around origin:
	// (x, y) -> (-y, x), so (0+4, -5) = (4, -5) -> (5, 4)!
	localDeltas := map[string][][2]float64{
		"UpperArm": {{4, 0}, {0, 0}, {0, 0}, {0, 0}},
	}
	tracks := []skeleton.TrackState{{ClipName: "raise_90", Time: 1.0, Weight: 1.0}}
	ovRot, posedRot, err := player.Step(1.0/60.0, tracks, nil, localDeltas)
	if err != nil {
		t.Fatalf("Step clip+localDeltas: %v", err)
	}
	gotV0 := posedRot["UpperArm"][0]
	if math.Abs(gotV0[0]-5.0) > 1e-3 || math.Abs(gotV0[1]-4.0) > 1e-3 {
		t.Fatalf("rest-space param delta not rotated by skinning: got %v, want (5, 4)", gotV0)
	}
	// Corresponding VertexOverride delta must equal posed - rest = (5-0, 4-(-5)) = (5, 9).
	var upperOv *VertexOverride
	for i := range ovRot {
		if ovRot[i].PartUUID == 20 {
			upperOv = &ovRot[i]
		}
	}
	if upperOv == nil {
		t.Fatal("missing VertexOverride for UpperArm #20")
	}
	if math.Abs(float64(upperOv.Deltas[0][0])-5.0) > 1e-3 || math.Abs(float64(upperOv.Deltas[0][1])-9.0) > 1e-3 {
		t.Fatalf("UpperArm override delta[0] = %v, want (5, 9)", upperOv.Deltas[0])
	}

	// 3. Two-bone IK solve to (20, 20) + seam welding across UpperArm & Forearm.
	ovIK, posedIK, err := player.Step(1.0/60.0, nil, map[string][2]float64{"arm_ik": {20, 20}}, nil)
	if err != nil {
		t.Fatalf("Step IK: %v", err)
	}
	tip := player.Pose().Bones["lower"].Tip
	if math.Hypot(tip[0]-20, tip[1]-20) > 1e-2 {
		t.Fatalf("IK tip = %v, want ~(20, 20)", tip)
	}
	// Welded elbow seam vertices must match identically (Stiffness=1.0).
	for _, pair := range skel.Welds[0].Pairs {
		a := posedIK["UpperArm"][pair.VertA]
		b := posedIK["Forearm"][pair.VertB]
		gap := math.Hypot(a[0]-b[0], a[1]-b[1])
		if gap > 1e-6 {
			t.Fatalf("welded seam pair %+v left gap %g (A=%v B=%v)", pair, gap, a, b)
		}
	}
	// Verify every VertexOverride matches posed - restWorld.
	for _, ov := range ovIK {
		key := "UpperArm"
		if ov.PartUUID == 21 {
			key = "Forearm"
		}
		rest := player.RestVertices(key)
		pv := posedIK[key]
		for i := range rest {
			wantDX := float32(pv[i][0] - rest[i][0])
			wantDY := float32(pv[i][1] - rest[i][1])
			if math.Abs(float64(ov.Deltas[i][0]-wantDX)) > 1e-4 || math.Abs(float64(ov.Deltas[i][1]-wantDY)) > 1e-4 {
				t.Fatalf("part %s vert %d override %v != posed-rest (%v,%v)", key, i, ov.Deltas[i], wantDX, wantDY)
			}
		}
	}
	// ClothAnchorTargets helper exposes post-skinned world points for XPBD cloth.
	clothPts := ClothAnchorTargets(posedIK, "Forearm")
	if len(clothPts) != 4 || clothPts[0].X != posedIK["Forearm"][0][0] || clothPts[0].Y != posedIK["Forearm"][0][1] {
		t.Fatalf("unexpected ClothAnchorTargets: %+v", clothPts)
	}
}

func TestSkeletonPlayerPathDeformerAndRBFBridge(t *testing.T) {
	m := buildArmTestModel(t)
	skel := &skeleton.Skeleton{
		Name: "PathAndRBF",
		Bones: []skeleton.Bone{
			{Name: "upper", X: 0, Y: 0, Length: 20},
			{Name: "tip", Parent: "upper", X: 20, Y: 0, Length: 10},
		},
		Skin: map[string]skeleton.PartSkin{
			// Also exercise #UUID part lookup ("#20" -> UpperArm).
			"#20": {
				Vertices: []skeleton.VertexInfluence{
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
				},
			},
		},
		Paths: []skeleton.PathDeformerSpec{
			{
				Name:           "ribbon_curve",
				Part:           "Ribbon",
				Curve:          skeleton.PathCurveCatmullRom,
				ControlPoints:  [][2]float64{{0, 20}, {10, 20}, {20, 20}},
				ControlBones:   []string{"", "upper", "tip"},
				PreserveLength: true,
				Samples:        32,
			},
		},
		RBFBridges: []skeleton.RBFBridgeSpec{
			{
				Name:    "shoulder_corrective",
				Drivers: []string{"upper.rot"},
				Kernel:  skeleton.RBFThinPlate,
				Poses: []skeleton.RBFControlPose{
					{
						Name:   "rest",
						Coords: []float64{0},
						Deltas: map[string][][2]float64{
							"#20": {{0, 0}, {0, 0}, {0, 0}, {0, 0}},
						},
					},
					{
						Name:   "bent_45",
						Coords: []float64{45},
						Deltas: map[string][][2]float64{
							"#20": {{3.0, -2.0}, {0, 0}, {0, 0}, {0, 0}},
						},
					},
				},
			},
		},
		Clips: []skeleton.Clip{
			{
				Name:     "bend_45",
				Duration: 1.0,
				BoneTracks: map[string][]skeleton.BoneKeyframe{
					"upper": {
						{Time: 0, Transform: skeleton.BoneTransform{RotationDeg: 0}},
						{Time: 1, Transform: skeleton.BoneTransform{RotationDeg: 45}},
					},
				},
			},
		},
	}

	player, err := NewSkeletonPlayer(m, skel, skeleton.SkinLBS)
	if err != nil {
		t.Fatalf("NewSkeletonPlayer: %v", err)
	}
	if id, ok := player.PartUUID("#20"); !ok || id != 20 {
		t.Fatalf("#20 PartUUID = (%d, %v), want (20, true)", id, ok)
	}

	// Step at bend_45 t=1.0 -> upper.rot == 45 -> RBF evaluates exact corrective (3, -2) on #20 vert 0,
	// AND PathDeformer bends Ribbon's distal tip (vert 1, originally at (20, 18)) significantly.
	_, posed, err := player.Step(0.016, []skeleton.TrackState{{ClipName: "bend_45", Time: 1.0, Weight: 1.0}}, nil, nil)
	if err != nil {
		t.Fatalf("Step bend_45: %v", err)
	}

	// Expected #20 vert 0: rest=(0,-5) rotated 45 deg around origin -> (5*sin45, -5*cos45), PLUS RBF (3, -2).
	rad := 45.0 * math.Pi / 180.0
	wantX := 5.0*math.Sin(rad) + 3.0
	wantY := -5.0*math.Cos(rad) - 2.0
	gotV0 := posed["#20"][0]
	if math.Abs(gotV0[0]-wantX) > 1e-3 || math.Abs(gotV0[1]-wantY) > 1e-3 {
		t.Fatalf("RBF corrective + skin mismatch on #20[0]: got %v, want (%g, %g)", gotV0, wantX, wantY)
	}

	// Ribbon distal vertex must have moved away from its rest position (20, 18).
	ribbonRest := player.RestVertices("Ribbon")[1]
	ribbonPosed := posed["Ribbon"][1]
	if math.Hypot(ribbonPosed[0]-ribbonRest[0], ribbonPosed[1]-ribbonRest[1]) < 3.0 {
		t.Fatalf("expected PathDeformer to bend Ribbon tip significantly: rest=%v posed=%v", ribbonRest, ribbonPosed)
	}

	// Error cases: negative dt, non-finite IK target, unknown part.
	if _, _, err := player.Step(-0.1, nil, nil, nil); err == nil {
		t.Fatal("expected error for negative dt")
	}
	player.Reset()
	if player.Elapsed() != 0 {
		t.Fatalf("expected elapsed=0 after Reset, got %g", player.Elapsed())
	}
	badSkel := &skeleton.Skeleton{
		Bones: []skeleton.Bone{{Name: "b0", Length: 10}},
		Skin: map[string]skeleton.PartSkin{
			"NonExistentPart": {Vertices: []skeleton.VertexInfluence{{Weights: []skeleton.BoneWeight{{Bone: "b0", Weight: 1}}}}},
		},
	}
	if _, err := NewSkeletonPlayer(m, badSkel, skeleton.SkinDQS); err == nil {
		t.Fatal("expected error when skeleton references unknown model part")
	}
}

func TestSkeletonPlayerLiveDZI5GPU(t *testing.T) {
	bin := os.Getenv("TEST_DZI5_NATIVE_BIN")
	if bin == "" {
		// Auto-discover local build artifact if present.
		candidates := []string{
			filepath.Join("..", "..", "out", "dzi5-build-check", sidecarBinaryName(BackendInochi08)),
			filepath.Join("..", "..", "out", "inochi-sdk", sidecarBinaryName(BackendInochi08)),
		}
		for _, c := range candidates {
			if info, err := os.Stat(c); err == nil && info.Mode().IsRegular() {
				bin = c
				break
			}
		}
	}
	if bin == "" {
		t.Skip("no local DZI5 native sidecar binary available")
	}
	absBin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", absBin)

	m := buildArmTestModel(t)
	skel := buildArmSkeleton()
	player, err := NewSkeletonPlayer(m, skel, skeleton.SkinDQS)
	if err != nil {
		t.Fatalf("NewSkeletonPlayer: %v", err)
	}

	r, err := Start(context.Background(), m)
	if err != nil {
		t.Fatalf("Start native sidecar: %v", err)
	}
	defer r.Close()
	if !r.SupportsDeformOverrides() {
		t.Skipf("sidecar %s speaks DZI%d (< DZI5); rebuild with packaging/build-inochi.ps1", absBin, r.ProtocolVersion)
	}

	baseImg, err := r.Render(Frame{Width: 96, Height: 96, Fit: true, Reset: true, NoPhysics: true})
	if err != nil {
		t.Fatalf("base Render: %v", err)
	}

	overrides, _, err := player.Step(1.0/60.0, nil, map[string][2]float64{"arm_ik": {15, 25}}, nil)
	if err != nil {
		t.Fatalf("player.Step: %v", err)
	}
	posedImg, err := r.RenderWithDeforms(context.Background(), Frame{Width: 96, Height: 96, Fit: true, NoPhysics: true}, overrides)
	if err != nil {
		t.Fatalf("RenderWithDeforms: %v", err)
	}
	if bytes.Equal(baseImg.Pix, posedImg.Pix) {
		t.Fatal("expected DZI5 skeletal IK override to visibly move rendered arm pixels")
	}

	revertedImg, err := r.Render(Frame{Width: 96, Height: 96, Fit: true, NoPhysics: true})
	if err != nil {
		t.Fatalf("reverted Render: %v", err)
	}
	if !bytes.Equal(baseImg.Pix, revertedImg.Pix) {
		t.Fatal("expected frame after skeletal override to revert cleanly to rest pose")
	}
}
