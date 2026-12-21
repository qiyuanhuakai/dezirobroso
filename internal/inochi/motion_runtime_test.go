package inochi

import (
	"math"
	"testing"

	"dezirobroso/internal/collision2d"
	"dezirobroso/internal/motionfx"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/skeleton"
)

func TestMotionFXRuntimeDynamicsProsodyAndSmear(t *testing.T) {
	rt := NewMotionFXRuntime()

	// 1. Anticipation (R < 0) + underdamped overshoot (Zeta < 1) across 15–240 fps.
	if err := rt.SetDynamics("Head::Yaw", motionfx.PresetAnticipated); err != nil {
		t.Fatalf("SetDynamics(Head::Yaw): %v", err)
	}
	if err := rt.SetDefaultDynamics(motionfx.PresetBouncy); err != nil {
		t.Fatalf("SetDefaultDynamics: %v", err)
	}

	minYaw := math.Inf(1)
	maxYaw := math.Inf(-1)
	maxPitch := math.Inf(-1)
	for step := 0; step < 120; step++ {
		out := rt.StepParams(1.0/60.0, map[string]float64{
			"Head::Yaw":   1.0,
			"Head::Pitch": 1.0,
		})
		y := out["Head::Yaw"]
		p := out["Head::Pitch"]
		if math.IsNaN(y) || math.IsInf(y, 0) || math.IsNaN(p) || math.IsInf(p, 0) {
			t.Fatalf("step %d produced non-finite value: yaw=%v pitch=%v", step, y, p)
		}
		if y < minYaw {
			minYaw = y
		}
		if y > maxYaw {
			maxYaw = y
		}
		if p > maxPitch {
			maxPitch = p
		}
	}
	if !(minYaw < -1e-3) {
		t.Errorf("expected PresetAnticipated (R<0) counter-motion dip < 0, got minYaw=%.6f", minYaw)
	}
	if !(maxPitch > 1.05) {
		t.Errorf("expected PresetBouncy (Zeta<1) overshoot > 1.05, got maxPitch=%.6f", maxPitch)
	}

	// Verify stability across extreme frame rates (15 fps and 240 fps).
	for _, fps := range []float64{15, 240} {
		rt.Reset()
		for i := 0; i < 30; i++ {
			out := rt.StepParams(1.0/fps, map[string]float64{"Head::Yaw": 1.0, "Head::Pitch": -1.0})
			for k, v := range out {
				if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 10 {
					t.Fatalf("unstable at %.0f fps: %s=%v", fps, k, v)
				}
			}
		}
	}

	// 2. Live audio prosody ingestion driving Mouth::Open and Brow::YL.
	rt.Reset()
	rt.EnableProsody(prosody.ChoreographOptions{
		Mode:           prosody.ModeSpeech,
		Seed:           42,
		Expressiveness: 1.2,
	})

	const sampleRate = 16000
	const chunkSamples = 320 // 20ms hop
	maxMouth := 0.0
	maxBrowAbs := 0.0
	phase := 0.0
	for chunk := 0; chunk < 45; chunk++ {
		pcm := make([]float32, chunkSamples)
		// Rising-pitch voiced speech (180 Hz -> 340 Hz) triggers both Mouth::Open and Brow::YL.
		freq := 180.0 + float64(chunk)*3.5
		for i := range pcm {
			phase += 2.0 * math.Pi * freq / float64(sampleRate)
			// Fundamental + 2nd harmonic for clean YIN voicing + speech envelope.
			s := 0.45*math.Sin(phase) + 0.25*math.Sin(2*phase)
			pcm[i] = float32(s)
		}
		rt.IngestAudio(pcm, sampleRate)
		filtered := rt.StepParams(float64(chunkSamples)/float64(sampleRate), nil)
		if m := filtered[prosody.ChanMouthOpen]; m > maxMouth {
			maxMouth = m
		}
		if b := math.Abs(filtered[prosody.ChanBrowYL]); b > maxBrowAbs {
			maxBrowAbs = b
		}
	}
	if maxMouth <= 0.15 {
		t.Errorf("expected live voiced audio to open Mouth::Open > 0.15, got max=%.4f", maxMouth)
	}
	if maxBrowAbs <= 0.02 {
		t.Errorf("expected rising-pitch live audio to animate Brow::YL > 0.02, got maxAbs=%.4f", maxBrowAbs)
	}

	// Reset must clear active spring & prosody state cleanly.
	rt.Reset()
	afterReset := rt.StepParams(0, map[string]float64{"Head::Yaw": 0})
	if afterReset["Head::Yaw"] != 0 {
		t.Errorf("after Reset, Head::Yaw = %v, want 0", afterReset["Head::Yaw"])
	}

	// 3. Velocity-driven smear VertexOverride + echo offsets.
	restVerts := [][2]float64{{0, -5}, {20, -5}, {20, 5}, {0, 5}}
	prevVerts := [][2]float64{{0, -5}, {20, -5}, {20, 5}, {0, 5}}
	curVerts := [][2]float64{{35, -5}, {55, -5}, {55, 5}, {35, 5}} // +35px/frame rightward burst

	ov, echoes, err := rt.ApplySmear(uint32(22), restVerts, prevVerts, curVerts, motionfx.DefaultSmearOptions())
	if err != nil {
		t.Fatalf("ApplySmear failed: %v", err)
	}
	if ov.PartUUID != 22 || len(ov.Deltas) != len(restVerts) {
		t.Fatalf("unexpected smear override header: uuid=%d len=%d", ov.PartUUID, len(ov.Deltas))
	}
	// Trailing edge vertices (indices 0, 3) should pull backward (-X), while leading edge (1, 2) stays near 0.
	if !(ov.Deltas[0][0] < -1.0 && ov.Deltas[3][0] < -1.0) {
		t.Errorf("expected trailing vertices to smear backward (-X), got deltas=%v", ov.Deltas)
	}
	if math.Abs(float64(ov.Deltas[1][0])) > 1e-3 || math.Abs(float64(ov.Deltas[2][0])) > 1e-3 {
		t.Errorf("expected leading silhouette preserved near 0, got deltas=%v", ov.Deltas)
	}
	if len(echoes) != 2 {
		t.Errorf("expected 2 ghost echo offsets, got %d (%v)", len(echoes), echoes)
	}
}

func buildHairAndArmTestModel(t *testing.T) *Model {
	t.Helper()
	// Hair strip (10 rows x 2 cols = 20 verts) aligned along the hair chain centerline
	// (x = 130 + r*6, y = 20 + r*17, width = 6px) starting above the tilted shoulder,
	// plus UpperArm for SkeletonPlayer + ComposeVertexOverrides integration.
	hairVerts := make([]float64, 0, 20*2)
	hairUVs := make([]float64, 0, 20*2)
	hairIdx := make([]int, 0, 9*6)
	const rows = 10
	for r := 0; r < rows; r++ {
		cx := 130.0 + float64(r)*6.0
		y := 20.0 + float64(r)*17.0
		v := float64(r) / float64(rows-1)
		hairVerts = append(hairVerts, cx-3, y, cx+3, y)
		hairUVs = append(hairUVs, 0, v, 1, v)
		if r < rows-1 {
			i0, i1 := 2*r, 2*r+1
			i2, i3 := 2*(r+1), 2*(r+1)+1
			hairIdx = append(hairIdx, i0, i1, i2, i1, i3, i2)
		}
	}

	payload := map[string]any{
		"meta":    map[string]any{"name": "HairSkeletonTest", "version": "1.0-alpha", "preservePixels": false},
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
					"uuid":           uint32(30),
					"name":           "HairSideR",
					"type":           "Part",
					"enabled":        true,
					"zsort":          -1.0,
					"lockToRoot":     false,
					"opacity":        1.0,
					"mask_threshold": 0.5,
					"blend_mode":     "Normal",
					"transform":      map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"textures":       []uint32{0, 4294967295, 4294967295},
					"mesh": map[string]any{
						"verts":   hairVerts,
						"uvs":     hairUVs,
						"indices": hairIdx,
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
		t.Fatalf("Decode hair+arm model: %v", err)
	}
	return m
}

func TestHairCollisionPlayerAndComposeVertexOverrides(t *testing.T) {
	m := buildHairAndArmTestModel(t)

	// Build a minimal skeleton driving UpperArm so we compose SkeletonPlayer + HairCollisionPlayer + Smear.
	skel := &skeleton.Skeleton{
		Name: "Rig",
		Bones: []skeleton.Bone{
			{Name: "upper", X: 0, Y: 0, RotationDeg: 0, Length: 20},
			{Name: "shoulder_R", X: 100, Y: 140, RotationDeg: 0, Length: 70},
		},
		Skin: map[string]skeleton.PartSkin{
			"UpperArm": {
				Vertices: []skeleton.VertexInfluence{
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
					{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1.0}}},
				},
			},
		},
		Clips: []skeleton.Clip{
			{
				Name:     "wave",
				Duration: 1.0,
				BoneTracks: map[string][]skeleton.BoneKeyframe{
					"upper": {
						{Time: 0, Transform: skeleton.BoneTransform{RotationDeg: 0}},
						{Time: 0.5, Transform: skeleton.BoneTransform{RotationDeg: 30}},
						{Time: 1.0, Transform: skeleton.BoneTransform{RotationDeg: 0}},
					},
				},
			},
		},
	}

	skelPlayer, err := NewSkeletonPlayer(m, skel, skeleton.SkinDQS)
	if err != nil {
		t.Fatalf("NewSkeletonPlayer: %v", err)
	}

	// Tilted shoulder capsule positioned below the hair strand so hair slides cleanly outward over it.
	baseField := &collision2d.Field{
		Colliders: []collision2d.Collider{
			{
				ID:       "shoulder_R",
				Kind:     collision2d.ColliderCapsule,
				Role:     "shoulder_R",
				A:        [2]float64{100, 145},
				B:        [2]float64{185, 195},
				Radius:   22,
				BoneName: "shoulder_R",
			},
		},
	}

	// 10-node hair chain matching the vertical HairSideR mesh centerline (x=130, y=20..182).
	// Start the chain slightly angled above the shoulder so gravity drops it onto the shoulder slope.
	restNodes := make([][2]float64, 10)
	for i := range restNodes {
		restNodes[i] = [2]float64{130 + float64(i)*6.0, 20 + float64(i)*17.0}
	}

	hairPlayer, err := NewHairCollisionPlayer(m, baseField, []HairChainSpec{
		{
			ChainID:  "hair_side_R",
			Part:     "HairSideR",
			BoneName: "head",
			Config: collision2d.ChainConfig{
				RestPoints:     restNodes,
				ParticleRadius: 8.0, // > ribbon half-width (3px) so full deformed mesh clears collider
				Gravity:        [2]float64{0, 980},
				Damping:        1.8,
				Stiffness:      0.25,
				Friction:       0.12,
				Substeps:       4,
				Iterations:     8,
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHairCollisionPlayer: %v", err)
	}

	// Step skeleton + hair together for 1.5s at 60 fps.
	var skelOverrides, hairOverrides []VertexOverride
	for step := 0; step < 90; step++ {
		tSec := float64(step) / 60.0
		skelOverrides, _, err = skelPlayer.Step(1.0/60.0, []skeleton.TrackState{{ClipName: "wave", Time: math.Mod(tSec, 1.0), Weight: 1.0}}, nil, nil)
		if err != nil {
			t.Fatalf("SkeletonPlayer.Step: %v", err)
		}
		posedField := TransformFieldWithPose(baseField, skelPlayer.BindPose(), skelPlayer.Pose())
		hairOverrides, err = hairPlayer.Step(1.0/60.0, map[string]RootPose{
			"hair_side_R": {Pos: restNodes[0], AngleRad: 0},
		}, posedField)
		if err != nil {
			t.Fatalf("HairCollisionPlayer.Step: %v", err)
		}
	}

	if len(hairOverrides) != 1 || hairOverrides[0].PartUUID != 30 || len(hairOverrides[0].Deltas) != 20 {
		t.Fatalf("unexpected hair overrides: %+v", hairOverrides)
	}

	// Verify deformed hair chain nodes and deformed mesh vertices do not penetrate the shoulder collider.
	binding, ok := hairPlayer.Binding("hair_side_R")
	if !ok {
		t.Fatalf("missing hair_side_R binding")
	}
	chainPts := binding.Solver.Points()
	for i := 1; i < len(chainPts); i++ {
		d, _, _ := baseField.Colliders[0].SignedDistance(chainPts[i])
		if pen := 8.0 - d; pen >= 1e-3 {
			t.Errorf("chain node %d penetrates shoulder by %.6f px", i, pen)
		}
	}
	// Verify hair mesh vertices actually moved (draped outward) and stay outside the shoulder surface.
	maxDisp := 0.0
	for vi, restV := range binding.RestVerts {
		d := hairOverrides[0].Deltas[vi]
		disp := math.Hypot(float64(d[0]), float64(d[1]))
		if disp > maxDisp {
			maxDisp = disp
		}
		deformed := [2]float64{restV[0] + float64(d[0]), restV[1] + float64(d[1])}
		if sd, _, _ := baseField.Colliders[0].SignedDistance(deformed); sd < -1e-2 {
			t.Errorf("deformed hair vertex %d (%v) penetrates shoulder collider (sd=%.4f)", vi, deformed, sd)
		}
	}
	if maxDisp < 1.0 {
		t.Errorf("expected visible hair collision displacement >= 1px, got maxDisp=%.4f", maxDisp)
	}

	// Compose SkeletonPlayer (#20) + HairCollisionPlayer (#30) + additive smear on #20.
	smearLayer := []VertexOverride{
		{
			PartUUID: 20,
			Deltas:   [][2]float32{{-2, 1}, {-2, 1}, {0, 0}, {0, 0}},
		},
	}
	composed, err := ComposeVertexOverrides(skelOverrides, hairOverrides, smearLayer)
	if err != nil {
		t.Fatalf("ComposeVertexOverrides: %v", err)
	}
	if len(composed) != 2 {
		t.Fatalf("expected 2 merged parts (#20, #30), got %d", len(composed))
	}
	if composed[0].PartUUID != 20 || composed[1].PartUUID != 30 {
		t.Fatalf("expected deterministic ascending UUID order [20, 30], got [%d, %d]", composed[0].PartUUID, composed[1].PartUUID)
	}
	// Part #20 delta[0] must equal skelOverrides[0].Deltas[0] + smearLayer[0].Deltas[0].
	wantX := skelOverrides[0].Deltas[0][0] + smearLayer[0].Deltas[0][0]
	wantY := skelOverrides[0].Deltas[0][1] + smearLayer[0].Deltas[0][1]
	if math.Abs(float64(composed[0].Deltas[0][0]-wantX)) > 1e-5 || math.Abs(float64(composed[0].Deltas[0][1]-wantY)) > 1e-5 {
		t.Errorf("composed #20 delta[0] = %v, want [%v %v]", composed[0].Deltas[0], wantX, wantY)
	}

	// Vertex length mismatch must return a clean error.
	badLayer := []VertexOverride{{PartUUID: 20, Deltas: [][2]float32{{1, 2}}}}
	if _, err := ComposeVertexOverrides(skelOverrides, badLayer); err == nil {
		t.Errorf("expected error for mismatched vertex count on part #20")
	}
}
