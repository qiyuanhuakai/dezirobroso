package propik

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

func buildSyntheticINP(t *testing.T, puppet map[string]any, texSect, extSect []byte) []byte {
	t.Helper()
	raw, err := json.Marshal(puppet)
	if err != nil {
		t.Fatalf("marshal puppet: %v", err)
	}
	out := make([]byte, 12+len(raw)+len(texSect)+len(extSect))
	copy(out[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(out[8:12], uint32(len(raw)))
	copy(out[12:12+len(raw)], raw)
	copy(out[12+len(raw):12+len(raw)+len(texSect)], texSect)
	copy(out[12+len(raw)+len(texSect):], extSect)
	return out
}

func samplePuppet() map[string]any {
	return map[string]any{
		"meta": map[string]any{
			"name":    "PropIKTest",
			"version": "0.8.7",
		},
		"nodes": map[string]any{
			"uuid":      1,
			"name":      "Root",
			"type":      "Node",
			"transform": map[string]any{"trans": []float64{0, 0, 0}},
			"children": []any{
				map[string]any{
					"uuid":      10,
					"name":      "ArmRoot_L",
					"type":      "Node",
					"transform": map[string]any{"trans": []float64{-60, -40, 0}},
					"children": []any{
						map[string]any{
							"uuid":      11,
							"name":      "Elbow_L",
							"type":      "Node",
							"transform": map[string]any{"trans": []float64{-45, 65, 0}},
							"children": []any{
								map[string]any{
									"uuid":      12,
									"name":      "Wrist_L",
									"type":      "Node",
									"transform": map[string]any{"trans": []float64{55, 45, 0}},
								},
							},
						},
					},
				},
				map[string]any{
					"uuid":      20,
					"name":      "ArmRoot_R",
					"type":      "Node",
					"transform": map[string]any{"trans": []float64{60, -40, 0}},
					"children": []any{
						map[string]any{
							"uuid":      21,
							"name":      "Elbow_R",
							"type":      "Node",
							"transform": map[string]any{"trans": []float64{45, 65, 0}},
							"children": []any{
								map[string]any{
									"uuid":      22,
									"name":      "Wrist_R",
									"type":      "Node",
									"transform": map[string]any{"trans": []float64{-55, 45, 0}},
								},
							},
						},
					},
				},
				map[string]any{
					"uuid":      30,
					"name":      "Gamepad",
					"type":      "Part",
					"transform": map[string]any{"trans": []float64{0, 70, 0}},
				},
			},
		},
		"param": []any{
			map[string]any{
				"uuid":        100,
				"name":        "ExistingParam",
				"is_vec2":     false,
				"min":         []float64{0, 0},
				"max":         []float64{1, 1},
				"defaults":    []float64{0, 0},
				"axis_points": [][]float64{{0, 1}, {0}},
				"bindings":    []any{},
			},
		},
	}
}

func TestSolveTwoBoneArmFKRoundtrip(t *testing.T) {
	arm := ArmChain{
		Side:           "R",
		ShoulderNode:   "ArmRoot_R",
		ElbowNode:      "Elbow_R",
		WristNode:      "Wrist_R",
		ShoulderPos:    [2]float64{80, -40},
		ElbowOffset:    [2]float64{40, 60},
		WristOffset:    [2]float64{-30, 50},
		BendSign:       1, // cross((40,60), (-30,50)) = 2000 - (-1800) = +3800 > 0
		MaxShoulderRad: DefaultMaxShoulderRad,
		MaxElbowRad:    DefaultMaxElbowRad,
		MaxWristRad:    DefaultMaxWristRad,
	}

	// Rest pose must produce exact zero deltas and zero error.
	restWrist := ForwardKinematicsWrist(arm, 0, 0)
	restForeAngle := math.Atan2(arm.WristOffset[1], arm.WristOffset[0])
	dS, dE, dW, errPx, clamped := SolveTwoBoneArm(arm, restWrist, restForeAngle)
	if clamped {
		t.Fatalf("rest pose unexpectedly clamped")
	}
	if errPx >= 1e-6 {
		t.Fatalf("rest pose error %.8f >= 1e-6", errPx)
	}
	if math.Abs(dS) >= 1e-6 || math.Abs(dE) >= 1e-6 || math.Abs(dW) >= 1e-6 {
		t.Fatalf("rest pose deltas non-zero: dS=%v dE=%v dW=%v", dS, dE, dW)
	}

	// Reachable targets must roundtrip under FK with < 0.01px error.
	targets := [][2]float64{
		{restWrist[0] + 10, restWrist[1] - 15},
		{restWrist[0] - 20, restWrist[1] - 25},
		{restWrist[0] + 25, restWrist[1] + 5},
		{restWrist[0] - 12, restWrist[1] + 12},
	}
	for i, tgt := range targets {
		dS, dE, dW, errPx, clamped := SolveTwoBoneArm(arm, tgt, restForeAngle+0.15)
		if clamped {
			t.Fatalf("target %d (%v) unexpectedly clamped", i, tgt)
		}
		if errPx >= 0.01 {
			t.Fatalf("target %d (%v) FK error %.6f >= 0.01px", i, tgt, errPx)
		}
		if dS < -math.Pi || dS > math.Pi || dE < -math.Pi || dE > math.Pi || dW < -math.Pi || dW > math.Pi {
			t.Fatalf("target %d deltas out of [-pi,pi]: %v %v %v", i, dS, dE, dW)
		}
		fk := ForwardKinematicsWrist(arm, dS, dE)
		gotErr := math.Hypot(fk[0]-tgt[0], fk[1]-tgt[1])
		if gotErr >= 0.01 {
			t.Fatalf("target %d recomputed FK error %.6f >= 0.01px", i, gotErr)
		}
	}
}

func TestSolveTwoBoneArmReachClamping(t *testing.T) {
	arm := ArmChain{
		Side:        "L",
		ShoulderPos: [2]float64{0, 0},
		ElbowOffset: [2]float64{0, 50},
		WristOffset: [2]float64{0, 40},
		BendSign:    1,
	}

	// Beyond max reach (90px)
	_, _, _, errFar, clampedFar := SolveTwoBoneArm(arm, [2]float64{0, 200}, math.Pi/2)
	if !clampedFar {
		t.Fatalf("expected far target to be clamped")
	}
	if errFar <= 100 {
		t.Fatalf("expected large error for unreachable far target, got %.2f", errFar)
	}

	// Inside min reach (10px)
	_, _, _, errNear, clampedNear := SolveTwoBoneArm(arm, [2]float64{0, 1}, math.Pi/2)
	if !clampedNear {
		t.Fatalf("expected near target to be clamped")
	}
	if errNear <= 5 {
		t.Fatalf("expected non-trivial error for too-close target, got %.2f", errNear)
	}
}

func TestPresetTrajectoriesAndSolvePropIK(t *testing.T) {
	inp := buildSyntheticINP(t, samplePuppet(), []byte("TEX_SECT\x00\x00\x00\x00"), nil)
	armL, armR, prop, err := ExtractArmsFromINPBytes(inp, "Gamepad")
	if err != nil {
		t.Fatalf("ExtractArmsFromINPBytes: %v", err)
	}

	presets := []struct {
		name string
		mode Mode
	}{
		{"gamepad_play", ModeDualArm},
		{"sword_flourish", ModeOneHand},
		{"mic_sway", ModeOneHand},
		{"cup_sip", ModeOneHand},
		{"two_hand_slash", ModeDualArm},
	}

	for _, tc := range presets {
		kfs, mode, err := PresetTrajectory(tc.name, 0) // default amplitude 1.0
		if err != nil {
			t.Fatalf("PresetTrajectory(%s): %v", tc.name, err)
		}
		if mode != tc.mode {
			t.Fatalf("preset %s mode=%q, want %q", tc.name, mode, tc.mode)
		}
		if len(kfs) < 3 {
			t.Fatalf("preset %s too few keyframes: %d", tc.name, len(kfs))
		}

		// Amplitude scaling check
		kfs2, _, err := PresetTrajectory(tc.name, 2.0)
		if err != nil {
			t.Fatalf("PresetTrajectory(%s, 2.0): %v", tc.name, err)
		}
		for i := range kfs {
			if math.Abs(kfs2[i].PropOffset[0]-2*kfs[i].PropOffset[0]) > 1e-9 ||
				math.Abs(kfs2[i].PropOffset[1]-2*kfs[i].PropOffset[1]) > 1e-9 ||
				math.Abs(kfs2[i].PropRotDeg-2*kfs[i].PropRotDeg) > 1e-9 {
				t.Fatalf("preset %s frame %d did not scale by 2.0", tc.name, i)
			}
		}

		req := SolveRequest{
			Mode:      mode,
			ParamName: "Test_" + tc.name,
			Prop:      *prop,
			LeftArm:   armL,
			RightArm:  armR,
			Keyframes: kfs,
		}
		report, err := SolvePropIK(req)
		if err != nil {
			t.Fatalf("SolvePropIK(%s): %v", tc.name, err)
		}
		if !report.ZeroSlipVerified {
			t.Fatalf("preset %s failed zero-slip verification: %s", tc.name, report.Summary)
		}
		if report.MaxGripErrorPx >= 0.01 {
			t.Fatalf("preset %s max grip error %.6f >= 0.01px", tc.name, report.MaxGripErrorPx)
		}
	}

	if _, _, err := PresetTrajectory("nonexistent", 1.0); err == nil {
		t.Fatalf("expected error for unknown preset")
	}
}

func TestExtractArmsFromINPBytes(t *testing.T) {
	texSect := []byte("TEX_SECT\x00\x00\x00\x00")
	inp := buildSyntheticINP(t, samplePuppet(), texSect, nil)

	armL, armR, prop, err := ExtractArmsFromINPBytes(inp, "Gamepad")
	if err != nil {
		t.Fatalf("ExtractArmsFromINPBytes: %v", err)
	}
	if armL == nil || armR == nil || prop == nil {
		t.Fatalf("expected armL, armR, and prop to be extracted")
	}
	if armL.ShoulderPos != ([2]float64{-60, -40}) {
		t.Fatalf("unexpected armL shoulder pos: %v", armL.ShoulderPos)
	}
	if armL.ElbowOffset != ([2]float64{-45, 65}) || armL.WristOffset != ([2]float64{55, 45}) {
		t.Fatalf("unexpected armL offsets: %v %v", armL.ElbowOffset, armL.WristOffset)
	}
	if armR.ShoulderPos != ([2]float64{60, -40}) {
		t.Fatalf("unexpected armR shoulder pos: %v", armR.ShoulderPos)
	}
	if prop.RestPos != ([2]float64{0, 70}) {
		t.Fatalf("unexpected prop rest pos: %v", prop.RestPos)
	}
	// Rest wrist L = (-60-45+55, -40+65+45) = (-50, 70); grip anchor L = (-50, 0)
	if prop.GripAnchorL != ([2]float64{-50, 0}) {
		t.Fatalf("unexpected GripAnchorL: %v", prop.GripAnchorL)
	}
	// Rest wrist R = (60+45-55, -40+65+45) = (50, 70); grip anchor R = (50, 0)
	if prop.GripAnchorR != ([2]float64{50, 0}) {
		t.Fatalf("unexpected GripAnchorR: %v", prop.GripAnchorR)
	}
}

func TestBakePropIKIntoINPBytesRoundtrip(t *testing.T) {
	texSect := []byte("TEX_SECT\x00\x00\x00\x01\x00\x00\x00\x03\x00ABC")
	extSect := []byte("EXT_SECT\x00\x00\x00\x01PAYLOAD_EXT")
	inp := buildSyntheticINP(t, samplePuppet(), texSect, extSect)

	kfs, mode, err := PresetTrajectory("gamepad_play", 1.0)
	if err != nil {
		t.Fatalf("PresetTrajectory: %v", err)
	}
	// Reverse order to verify axis_points sorting.
	kfs[1], kfs[3] = kfs[3], kfs[1]

	baked, report, err := BakePropIKIntoINPBytes(inp, SolveRequest{
		Mode:      mode,
		ParamName: "PropIK_Gamepad",
		Prop:      PropSpec{PropNode: "Gamepad"},
		Keyframes: kfs,
	})
	if err != nil {
		t.Fatalf("BakePropIKIntoINPBytes: %v", err)
	}
	if !report.ZeroSlipVerified {
		t.Fatalf("expected zero-slip report, got %s", report.Summary)
	}

	// Verify trailing TEX_SECT and EXT_SECT are preserved byte-for-byte.
	jsonBytes, tail, err := splitINP(baked)
	if err != nil {
		t.Fatalf("splitINP(baked): %v", err)
	}
	wantTail := append(append([]byte{}, texSect...), extSect...)
	if !bytes.Equal(tail, wantTail) {
		t.Fatalf("trailing TEX_SECT/EXT_SECT bytes were modified")
	}

	doc, err := decodeJSONUseNumber(jsonBytes)
	if err != nil {
		t.Fatalf("decodeJSONUseNumber: %v", err)
	}
	params, ok := doc["param"].([]any)
	if !ok || len(params) != 2 {
		t.Fatalf("expected 2 parameters after bake, got %d", len(params))
	}

	var pMap map[string]any
	for _, rawP := range params {
		m := rawP.(map[string]any)
		if m["name"] == "PropIK_Gamepad" {
			pMap = m
			break
		}
	}
	if pMap == nil {
		t.Fatalf("baked parameter PropIK_Gamepad not found")
	}

	bindings, ok := pMap["bindings"].([]any)
	if !ok || len(bindings) != 9 {
		t.Fatalf("expected 9 bindings (3 prop + 3 left arm + 3 right arm), got %d", len(bindings))
	}
	for i, rawB := range bindings {
		bm := rawB.(map[string]any)
		modeStr, _ := bm["interpolate_mode"].(string)
		if modeStr != "Linear" {
			t.Fatalf("binding %d interpolate_mode=%q, want Linear", i, modeStr)
		}
	}

	// Verify axis_points sorted strictly ascending in [0, 1].
	axes := pMap["axis_points"].([]any)
	axisX := axes[0].([]any)
	prev := -1.0
	for i, raw := range axisX {
		v, ok := toFloat64(raw)
		if !ok {
			t.Fatalf("axis_points[0][%d] not numeric", i)
		}
		if v <= prev {
			t.Fatalf("axis_points[0] not strictly increasing: %v <= %v", v, prev)
		}
		prev = v
	}

	// Re-bake same param name should upsert (still 2 params, not 3).
	baked2, _, err := BakePropIKIntoINPBytes(baked, SolveRequest{
		Mode:      mode,
		ParamName: "PropIK_Gamepad",
		Prop:      PropSpec{PropNode: "Gamepad"},
		Keyframes: kfs,
	})
	if err != nil {
		t.Fatalf("second BakePropIKIntoINPBytes: %v", err)
	}
	jsonBytes2, tail2, err := splitINP(baked2)
	if err != nil {
		t.Fatalf("splitINP(baked2): %v", err)
	}
	if !bytes.Equal(tail2, wantTail) {
		t.Fatalf("trailing TEX_SECT/EXT_SECT bytes modified on upsert")
	}
	doc2, err := decodeJSONUseNumber(jsonBytes2)
	if err != nil {
		t.Fatalf("decodeJSONUseNumber(baked2): %v", err)
	}
	if got := len(doc2["param"].([]any)); got != 2 {
		t.Fatalf("expected upsert to keep 2 params, got %d", got)
	}
}

func TestBakePropIKOneHandSocketChildLeftArm(t *testing.T) {
	doc := map[string]any{
		"meta": map[string]any{"name": "propik-socket-L"},
		"nodes": map[string]any{
			"uuid": 1, "name": "Root",
			"children": []any{
				map[string]any{
					"uuid": 10, "name": "ArmRoot_L", "transform": map[string]any{"trans": []float64{-120, -200, 0}},
					"children": []any{
						map[string]any{
							"uuid": 11, "name": "Elbow_L", "transform": map[string]any{"trans": []float64{-30, 140, 0}},
							"children": []any{
								map[string]any{
									"uuid": 12, "name": "Wrist_L", "transform": map[string]any{"trans": []float64{-20, 130, 0}},
									"children": []any{
										map[string]any{
											"uuid": 13, "name": "HandSocket_L", "transform": map[string]any{"trans": []float64{0, 0, 0}},
											"children": []any{
												map[string]any{"uuid": 14, "name": "prop_sword_only", "transform": map[string]any{"trans": []float64{0, 0, 0}}},
											},
										},
									},
								},
							},
						},
					},
				},
				map[string]any{
					"uuid": 20, "name": "ArmRoot_R", "transform": map[string]any{"trans": []float64{120, -200, 0}},
					"children": []any{
						map[string]any{
							"uuid": 21, "name": "Elbow_R", "transform": map[string]any{"trans": []float64{30, 140, 0}},
							"children": []any{
								map[string]any{"uuid": 22, "name": "Wrist_R", "transform": map[string]any{"trans": []float64{20, 130, 0}}},
							},
						},
					},
				},
			},
		},
		"param": []any{},
	}
	jb, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.WriteString("TRNSRTS\x00")
	var lb [4]byte
	binary.BigEndian.PutUint32(lb[:], uint32(len(jb)))
	buf.Write(lb[:])
	buf.Write(jb)
	buf.WriteString("TEX_SECT")
	buf.Write([]byte{0, 0, 0, 0})

	kfs, mode, err := PresetTrajectory("sword_flourish", 0.5)
	if err != nil {
		t.Fatal(err)
	}
	baked, _, err := BakePropIKIntoINPBytes(buf.Bytes(), SolveRequest{
		Mode:      mode,
		ParamName: "SwordIK",
		Prop:      PropSpec{PropNode: "prop_sword_only"},
		Keyframes: kfs,
	})
	if err != nil {
		t.Fatalf("BakePropIKIntoINPBytes: %v", err)
	}
	j2, _, err := splitINP(baked)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := decodeJSONUseNumber(j2)
	if err != nil {
		t.Fatal(err)
	}
	pm := d2["param"].([]any)[0].(map[string]any)
	bindings := pm["bindings"].([]any)
	if len(bindings) != 3 {
		t.Fatalf("expected 3 bindings (Left arm only, no duplicate prop transform), got %d", len(bindings))
	}
	for _, bRaw := range bindings {
		nid, _ := toUint32(bRaw.(map[string]any)["node"])
		if nid != 10 && nid != 11 && nid != 12 {
			t.Fatalf("expected only LeftArm UUIDs (10,11,12), got node %d", nid)
		}
	}
}
