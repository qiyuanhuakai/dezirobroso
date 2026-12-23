package legik

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func sampleLeftLeg() LegChain {
	return LegChain{
		Side:           "L",
		HipNode:        "Hip_L",
		KneeNode:       "Knee_L",
		AnkleNode:      "Ankle_L",
		KneeCreaseNode: "leg_knee_crease_L",
		HipPos:         [2]float64{-65, 220},
		KneeOffset:     [2]float64{-4, 190},
		AnkleOffset:    [2]float64{2, 185},
	}
}

func sampleRightLeg() LegChain {
	return LegChain{
		Side:           "R",
		HipNode:        "Hip_R",
		KneeNode:       "Knee_R",
		AnkleNode:      "Ankle_R",
		KneeCreaseNode: "leg_knee_crease_R",
		HipPos:         [2]float64{65, 220},
		KneeOffset:     [2]float64{4, 190},
		AnkleOffset:    [2]float64{-2, 185},
	}
}

func buildTestINP(t *testing.T, tail []byte) []byte {
	t.Helper()
	doc := map[string]any{
		"meta": map[string]any{"name": "legik-test"},
		"puppet": map[string]any{
			"uuid": 1,
			"name": "Root",
			"children": []any{
				map[string]any{"uuid": 2, "name": "TorsoRoot", "transform": map[string]any{"trans": []float64{0, 120, 0}}},
				map[string]any{"uuid": 3, "name": "Chest", "transform": map[string]any{"trans": []float64{0, 60, 0}}},
				map[string]any{"uuid": 4, "name": "ArmRoot_L", "transform": map[string]any{"trans": []float64{-90, 50, 0}}},
				map[string]any{"uuid": 5, "name": "ArmRoot_R", "transform": map[string]any{"trans": []float64{90, 50, 0}}},
				map[string]any{"uuid": 6, "name": "GroundShadow", "transform": map[string]any{"trans": []float64{0, 600, 0}}},
				map[string]any{"uuid": 7, "name": "leg_knee_crease_L", "transform": map[string]any{"trans": []float64{-69, 410, 0}}},
				map[string]any{"uuid": 8, "name": "leg_knee_crease_R", "transform": map[string]any{"trans": []float64{69, 410, 0}}},
				map[string]any{
					"uuid":      10,
					"name":      "Hip_L",
					"transform": map[string]any{"trans": []float64{-65, 220, 0}},
					"children": []any{
						map[string]any{
							"uuid":      11,
							"name":      "Knee_L",
							"transform": map[string]any{"trans": []float64{-4, 190, 0}},
							"children": []any{
								map[string]any{
									"uuid":      12,
									"name":      "Ankle_L",
									"transform": map[string]any{"trans": []float64{2, 185, 0}},
								},
							},
						},
					},
				},
				map[string]any{
					"uuid":      20,
					"name":      "Hip_R",
					"transform": map[string]any{"trans": []float64{65, 220, 0}},
					"children": []any{
						map[string]any{
							"uuid":      21,
							"name":      "Knee_R",
							"transform": map[string]any{"trans": []float64{4, 190, 0}},
							"children": []any{
								map[string]any{
									"uuid":      22,
									"name":      "Ankle_R",
									"transform": map[string]any{"trans": []float64{-2, 185, 0}},
								},
							},
						},
					},
				},
			},
		},
		"param": []any{},
	}

	j, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal test doc: %v", err)
	}
	var out bytes.Buffer
	out.WriteString("TRNSRTS\x00")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(j)))
	out.Write(lenBuf[:])
	out.Write(j)
	out.Write(tail)
	return out.Bytes()
}

func TestSolveCrouch25D_FootPinnedAndNoBow(t *testing.T) {
	opts := DefaultCrouchOptions()
	for _, leg := range []LegChain{sampleLeftLeg(), sampleRightLeg()} {
		frames, err := SolveCrouch25D(leg, opts)
		if err != nil {
			t.Fatalf("SolveCrouch25D(%s): %v", leg.Side, err)
		}
		if len(frames) != opts.KeyCount {
			t.Fatalf("expected %d frames, got %d", opts.KeyCount, len(frames))
		}
		for i, f := range frames {
			if f.AnkleDriftPx >= 0.05 {
				t.Errorf("%s frame %d drift=%.6f px (>= 0.05)", leg.Side, i, f.AnkleDriftPx)
			}
			if math.Abs(f.NetShoeScaleY-1.0) >= 0.002 {
				t.Errorf("%s frame %d net shoe scale=%.6f", leg.Side, i, f.NetShoeScaleY)
			}
			if math.Abs(f.KneeRZ) > 0.12 {
				t.Errorf("%s frame %d |KneeRZ|=%.6f (> 0.12)", leg.Side, i, math.Abs(f.KneeRZ))
			}
			if rotSum := math.Abs(f.HipRZ + f.KneeRZ + f.AnkleRZ); rotSum > 1e-9 {
				t.Errorf("%s frame %d rotation sum=%.9f (want 0 so shoe stays flat)", leg.Side, i, rotSum)
			}
			if i > 0 && f.HipSY >= f.KneeSY {
				t.Errorf("%s frame %d expected thigh foreshortening (HipSY=%.4f < KneeSY=%.4f)", leg.Side, i, f.HipSY, f.KneeSY)
			}
		}
	}
}

func TestSolveJumpArc_FourPhases(t *testing.T) {
	opts := DefaultJumpOptions()
	frames, err := SolveJumpArc(sampleLeftLeg(), opts)
	if err != nil {
		t.Fatalf("SolveJumpArc: %v", err)
	}
	if len(frames) != 5 {
		t.Fatalf("expected 5 jump frames, got %d", len(frames))
	}
	if frames[0].Phase != "rest" || frames[0].PelvisTY != 0 {
		t.Fatalf("unexpected rest frame: %+v", frames[0])
	}
	if frames[1].Phase != "anticipation_crouch" || frames[1].PelvisTY <= 0 {
		t.Fatalf("expected anticipation PelvisTY > 0, got %+v", frames[1])
	}
	if frames[1].AnkleDriftPx >= 0.05 {
		t.Fatalf("anticipation drift=%.6f px", frames[1].AnkleDriftPx)
	}
	if frames[2].Phase != "apex_airborne" || frames[2].PelvisTY >= 0 {
		t.Fatalf("expected apex PelvisTY < 0, got %+v", frames[2])
	}
	if frames[2].ShadowScale >= 1.0 || frames[2].ShadowOpacity >= 1.0 {
		t.Fatalf("expected ground shadow shrink/fade at apex, got %+v", frames[2])
	}
	if frames[3].Phase != "landing_settle" || frames[3].PelvisTY <= 0 {
		t.Fatalf("expected landing PelvisTY > 0, got %+v", frames[3])
	}
	if frames[3].AnkleDriftPx >= 0.05 {
		t.Fatalf("landing drift=%.6f px", frames[3].AnkleDriftPx)
	}
	if frames[4].Phase != "rest_recovered" || frames[4].PelvisTY != 0 {
		t.Fatalf("unexpected rest_recovered frame: %+v", frames[4])
	}
	for i, f := range frames {
		if math.Abs(f.NetShoeScaleY-1.0) >= 0.002 {
			t.Errorf("jump frame %d net shoe scale=%.6f", i, f.NetShoeScaleY)
		}
		if math.Abs(f.KneeRZ) > 0.12 {
			t.Errorf("jump frame %d |KneeRZ|=%.6f (> 0.12)", i, math.Abs(f.KneeRZ))
		}
	}
}

func TestSolveJumpArc_SymmetricOutwardNoShoeOverlap(t *testing.T) {
	opts := DefaultJumpOptions()
	leftFrames, err := SolveJumpArc(sampleLeftLeg(), opts)
	if err != nil {
		t.Fatalf("SolveJumpArc(L): %v", err)
	}
	rightFrames, err := SolveJumpArc(sampleRightLeg(), opts)
	if err != nil {
		t.Fatalf("SolveJumpArc(R): %v", err)
	}
	if leftFrames[2].HipRZ <= 0 || rightFrames[2].HipRZ >= 0 {
		t.Fatalf("expected outward HipRZ signs L>0 R<0, got L=%.4f R=%.4f", leftFrames[2].HipRZ, rightFrames[2].HipRZ)
	}
	if math.Abs(leftFrames[2].HipRZ+rightFrames[2].HipRZ) > 1e-9 {
		t.Fatalf("expected symmetric HipRZ, got L=%.6f R=%.6f", leftFrames[2].HipRZ, rightFrames[2].HipRZ)
	}
	if math.Abs(leftFrames[2].AnkleRZ+rightFrames[2].AnkleRZ) > 1e-9 {
		t.Fatalf("expected symmetric AnkleRZ, got L=%.6f R=%.6f", leftFrames[2].AnkleRZ, rightFrames[2].AnkleRZ)
	}
}

func TestExtractAndBakeINP_RoundtripPreservesTailAndLinear(t *testing.T) {
	tail := []byte("TEX_SECT\x00\x00\x00\x00EXT_SECT\x00\x00\x00\x01\x00\x00\x00\x04test")
	src := buildTestINP(t, tail)

	left, right, err := ExtractLegsFromINPBytes(src)
	if err != nil {
		t.Fatalf("ExtractLegsFromINPBytes: %v", err)
	}
	if left == nil || right == nil {
		t.Fatalf("expected both legs extracted, got L=%v R=%v", left, right)
	}
	if left.KneeCreaseNode != "leg_knee_crease_L" || right.KneeCreaseNode != "leg_knee_crease_R" {
		t.Fatalf("expected knee crease nodes extracted, got L=%q R=%q", left.KneeCreaseNode, right.KneeCreaseNode)
	}

	jOpts := DefaultJumpOptions()
	jOpts.GroundShadowNode = "GroundShadow"
	baked, report, err := BakeLegIKIntoINPBytes(src, "both", DefaultCrouchOptions(), jOpts)
	if err != nil {
		t.Fatalf("BakeLegIKIntoINPBytes: %v", err)
	}
	if !report.FootPinnedVerified {
		t.Fatalf("expected FootPinnedVerified=true, got report: %+v", report)
	}
	if report.MaxFootDriftPx >= 0.05 {
		t.Errorf("MaxFootDriftPx=%.6f (>= 0.05)", report.MaxFootDriftPx)
	}
	if report.MaxShoeSquashErr >= 0.002 {
		t.Errorf("MaxShoeSquashErr=%.6f (>= 0.002)", report.MaxShoeSquashErr)
	}
	if report.MaxKneeBowRad > 0.12 {
		t.Errorf("MaxKneeBowRad=%.6f (> 0.12)", report.MaxKneeBowRad)
	}

	// Verify tail (TEX_SECT + EXT_SECT) preserved verbatim.
	c, err := parseINPContainer(baked)
	if err != nil {
		t.Fatalf("parseINPContainer(baked): %v", err)
	}
	if !bytes.Equal(c.tailBytes, tail) {
		t.Fatalf("TEX_SECT/EXT_SECT bytes modified on roundtrip")
	}

	// Verify zero Stepped interpolation anywhere in baked JSON.
	if strings.Contains(string(c.jsonBytes), `"Stepped"`) {
		t.Fatalf("baked INP JSON must never contain Stepped interpolation")
	}

	// Verify both parameters and expected bindings exist.
	params, ok := c.doc["param"].([]any)
	if !ok || len(params) != 2 {
		t.Fatalf("expected 2 baked params, got %v", c.doc["param"])
	}
	foundNames := map[string]bool{}
	for _, pRaw := range params {
		pm := pRaw.(map[string]any)
		foundNames[pm["name"].(string)] = true
		bindings := pm["bindings"].([]any)
		if len(bindings) == 0 {
			t.Fatalf("param %q has no bindings", pm["name"])
		}
		for _, bRaw := range bindings {
			bm := bRaw.(map[string]any)
			if bm["interpolate_mode"] != "Linear" {
				t.Errorf("param %q binding %v has interpolate_mode=%v (want Linear)", pm["name"], bm["param_name"], bm["interpolate_mode"])
			}
		}
	}
	if !foundNames["BodyCrouch"] || !foundNames["BodyJump"] {
		t.Fatalf("missing BodyCrouch/BodyJump in baked params: %v", foundNames)
	}
}

func TestBakeLegIKHierarchicalTorsoRootNoDoubleDrop(t *testing.T) {
	doc := map[string]any{
		"meta": map[string]any{"name": "legik-hier-test"},
		"nodes": map[string]any{
			"uuid": 1, "name": "Root",
			"children": []any{
				map[string]any{
					"uuid": 2, "name": "TorsoRoot", "transform": map[string]any{"trans": []float64{0, 0, 0}},
					"children": []any{
						map[string]any{"uuid": 4, "name": "ArmRoot_L", "transform": map[string]any{"trans": []float64{-90, -200, 0}}},
						map[string]any{"uuid": 5, "name": "ArmRoot_R", "transform": map[string]any{"trans": []float64{90, -200, 0}}},
						map[string]any{
							"uuid": 10, "name": "Hip_L", "transform": map[string]any{"trans": []float64{-65, 220, 0}},
							"children": []any{
								map[string]any{
									"uuid": 11, "name": "Knee_L", "transform": map[string]any{"trans": []float64{-4, 190, 0}},
									"children": []any{
										map[string]any{"uuid": 12, "name": "Ankle_L", "transform": map[string]any{"trans": []float64{2, 185, 0}}},
									},
								},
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
	buf.WriteString(trnsrtsMagic)
	var lb [4]byte
	binary.BigEndian.PutUint32(lb[:], uint32(len(jb)))
	buf.Write(lb[:])
	buf.Write(jb)
	buf.WriteString(texSectMagic)
	buf.Write([]byte{0, 0, 0, 0})

	baked, report, err := BakeLegIKIntoINPBytes(buf.Bytes(), "crouch", DefaultCrouchOptions(), DefaultJumpOptions())
	if err != nil {
		t.Fatalf("BakeLegIKIntoINPBytes: %v", err)
	}
	if !report.FootPinnedVerified {
		t.Fatalf("expected FootPinnedVerified=true, got %+v", report)
	}
	c, err := parseINPContainer(baked)
	if err != nil {
		t.Fatal(err)
	}
	pm := c.doc["param"].([]any)[0].(map[string]any)
	for _, bRaw := range pm["bindings"].([]any) {
		bm := bRaw.(map[string]any)
		nid, _ := toUint32(bm["node"])
		pname, _ := bm["param_name"].(string)
		if (nid == 4 || nid == 5) && pname == "transform.t.y" {
			t.Fatalf("ArmRoot under TorsoRoot must NOT receive duplicate transform.t.y binding")
		}
		if nid == 10 && pname == "transform.t.y" {
			vals := bm["values"].([]any)
			last, _ := toFloat64(vals[len(vals)-1].([]any)[0])
			if math.Abs(last) > 1e-6 {
				t.Fatalf("Hip_L under TorsoRoot must have relative t.y=0 (got %.6f)", last)
			}
		}
	}
}
