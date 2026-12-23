package pilot

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/gripkit"
	"dezirobroso/internal/legik"
	"dezirobroso/internal/propik"
)

func buildV0446TestINP(t *testing.T, doc map[string]any, tail []byte) []byte {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	var buf bytes.Buffer
	buf.WriteString("TRNSRTS\x00")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(raw)))
	buf.Write(lenBuf[:])
	buf.Write(raw)
	buf.Write(tail)
	return buf.Bytes()
}

func makeV0446FixtureDoc() map[string]any {
	return map[string]any{
		"meta": map[string]any{"name": "v0446-test", "version": "0.8.7"},
		"nodes": map[string]any{
			"uuid":      1,
			"name":      "Root",
			"type":      "Node",
			"transform": map[string]any{"trans": []float64{0, 0, 0}},
			"children": []any{
				map[string]any{"uuid": 2, "name": "TorsoRoot", "type": "Node", "transform": map[string]any{"trans": []float64{0, 120, 0}}},
				map[string]any{"uuid": 3, "name": "GroundShadow", "type": "Part", "transform": map[string]any{"trans": []float64{0, 600, 0}}},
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
									"opacity":   1.0,
									"zsort":     -16.0,
									"transform": map[string]any{"trans": []float64{55, 45, 0}},
									"children": []any{
										map[string]any{"uuid": 13, "name": "palm_back_L", "type": "Part", "opacity": 0.0, "zsort": -10.0},
										map[string]any{"uuid": 14, "name": "HandSocket_L", "type": "Node", "opacity": 0.0, "zsort": -72.5},
										map[string]any{"uuid": 15, "name": "grip_front_L", "type": "Part", "opacity": 1.0, "zsort": -60.0},
									},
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
									"opacity":   1.0,
									"zsort":     -16.0,
									"transform": map[string]any{"trans": []float64{-55, 45, 0}},
									"children": []any{
										map[string]any{"uuid": 23, "name": "palm_back_R", "type": "Part", "opacity": 1.0, "zsort": -71.0},
										map[string]any{
											"uuid":    24,
											"name":    "HandSocket_R",
											"type":    "Node",
											"opacity": 1.0,
											"zsort":   -72.5,
											"children": []any{
												map[string]any{"uuid": 25, "name": "PropHolder_R", "type": "Part", "opacity": 1.0, "zsort": -72.5},
											},
										},
										map[string]any{"uuid": 26, "name": "grip_front_R", "type": "Part", "opacity": 1.0, "zsort": -73.5},
									},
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
				map[string]any{
					"uuid":      40,
					"name":      "Hip_L",
					"type":      "Node",
					"transform": map[string]any{"trans": []float64{-65, 220, 0}},
					"children": []any{
						map[string]any{
							"uuid":      41,
							"name":      "Knee_L",
							"type":      "Node",
							"transform": map[string]any{"trans": []float64{-4, 190, 0}},
							"children": []any{
								map[string]any{"uuid": 42, "name": "Ankle_L", "type": "Node", "transform": map[string]any{"trans": []float64{2, 185, 0}}},
							},
						},
					},
				},
				map[string]any{
					"uuid":      50,
					"name":      "Hip_R",
					"type":      "Node",
					"transform": map[string]any{"trans": []float64{65, 220, 0}},
					"children": []any{
						map[string]any{
							"uuid":      51,
							"name":      "Knee_R",
							"type":      "Node",
							"transform": map[string]any{"trans": []float64{4, 190, 0}},
							"children": []any{
								map[string]any{"uuid": 52, "name": "Ankle_R", "type": "Node", "transform": map[string]any{"trans": []float64{-2, 185, 0}}},
							},
						},
					},
				},
			},
		},
		"param": []any{},
	}
}

func TestV0446PilotWrappers(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in.inp")
	tail := []byte("TEX_SECT\x00\x00\x00\x00EXT_SECT\x00\x00\x00\x00")
	if err := os.WriteFile(inPath, buildV0446TestINP(t, makeV0446FixtureDoc(), tail), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. AuditAndFixGripKitINP (both audit-only and write out)
	auditOnly, err := AuditAndFixGripKitINP(inPath, "", gripkit.DefaultOptions())
	if err != nil {
		t.Fatalf("AuditAndFixGripKitINP audit-only: %v", err)
	}
	if auditOnly.FixedZeroOpacity == 0 {
		t.Fatalf("expected zero-opacity fixes, got %+v", auditOnly)
	}
	gripOut := filepath.Join(dir, "grip.inp")
	fixed, err := AuditAndFixGripKitINP(inPath, gripOut, gripkit.DefaultOptions())
	if err != nil {
		t.Fatalf("AuditAndFixGripKitINP write: %v", err)
	}
	if fixed.FixedZSortNodes == 0 {
		t.Fatalf("expected zsort fixes, got %+v", fixed)
	}
	if data, err := os.ReadFile(gripOut); err != nil || !bytes.HasSuffix(data, tail) {
		t.Fatalf("grip.inp missing or trailing bytes altered: err=%v", err)
	}

	// 2. BakePropIKINP
	kfs, mode, err := propik.PresetTrajectory("gamepad_play", 1.0)
	if err != nil {
		t.Fatalf("PresetTrajectory: %v", err)
	}
	propOut := filepath.Join(dir, "prop.inp")
	propRep, err := BakePropIKINP(inPath, propOut, propik.SolveRequest{
		Mode:      mode,
		ParamName: "Prop::Gamepad",
		Prop:      propik.PropSpec{PropNode: "Gamepad"},
		Keyframes: kfs,
	})
	if err != nil {
		t.Fatalf("BakePropIKINP: %v", err)
	}
	if len(propRep.Frames) == 0 || !propRep.ZeroSlipVerified {
		t.Fatalf("unexpected prop report: %+v", propRep)
	}
	if data, err := os.ReadFile(propOut); err != nil || !bytes.HasSuffix(data, tail) {
		t.Fatalf("prop.inp missing or trailing bytes altered: err=%v", err)
	}

	// 3. BakeLegIKINP (legik expects root node under "puppet")
	legDoc := makeV0446FixtureDoc()
	legDoc["puppet"] = legDoc["nodes"]
	delete(legDoc, "nodes")
	legInPath := filepath.Join(dir, "leg_in.inp")
	if err := os.WriteFile(legInPath, buildV0446TestINP(t, legDoc, tail), 0o644); err != nil {
		t.Fatal(err)
	}
	legOut := filepath.Join(dir, "leg.inp")
	legRep, err := BakeLegIKINP(legInPath, legOut, "both", legik.DefaultCrouchOptions(), legik.DefaultJumpOptions())
	if err != nil {
		t.Fatalf("BakeLegIKINP: %v", err)
	}
	if len(legRep.CrouchFrames) == 0 || len(legRep.JumpFrames) == 0 {
		t.Fatalf("unexpected leg report: %+v", legRep)
	}
	if data, err := os.ReadFile(legOut); err != nil || !bytes.HasSuffix(data, tail) {
		t.Fatalf("leg.inp missing or trailing bytes altered: err=%v", err)
	}
}
