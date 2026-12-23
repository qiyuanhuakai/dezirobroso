package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func writeV0446FixtureINP(t *testing.T, path string, rootKey string) {
	t.Helper()
	doc := map[string]any{
		"meta": map[string]any{"name": "cli-v0446-test", "version": "0.8.7"},
		rootKey: map[string]any{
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
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.WriteString("TRNSRTS\x00")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(raw)))
	buf.Write(lenBuf[:])
	buf.Write(raw)
	buf.WriteString("TEX_SECT\x00\x00\x00\x00")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestV0446CLISubcommands(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in.inp")
	writeV0446FixtureINP(t, inPath, "nodes")
	legInPath := filepath.Join(dir, "leg_in.inp")
	writeV0446FixtureINP(t, legInPath, "puppet")

	gripOut := filepath.Join(dir, "grip.inp")
	gripJSON := filepath.Join(dir, "grip.json")
	if err := run([]string{"grip-kit", "-inp", inPath, "-out-inp", gripOut, "-side", "left", "-out-json", gripJSON}); err != nil {
		t.Fatalf("grip-kit: %v", err)
	}
	for _, p := range []string{gripOut, gripJSON} {
		if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
			t.Fatalf("missing or empty %s: %v", p, err)
		}
	}

	propOut := filepath.Join(dir, "prop.inp")
	propJSON := filepath.Join(dir, "prop.json")
	if err := run([]string{"prop-ik", "-inp", inPath, "-prop", "Gamepad", "-preset", "gamepad_play", "-amp", "1.0", "-out-inp", propOut, "-out-json", propJSON}); err != nil {
		t.Fatalf("prop-ik: %v", err)
	}
	for _, p := range []string{propOut, propJSON} {
		if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
			t.Fatalf("missing or empty %s: %v", p, err)
		}
	}

	legOut := filepath.Join(dir, "leg.inp")
	legJSON := filepath.Join(dir, "leg.json")
	if err := run([]string{"leg-ik", "-inp", legInPath, "-mode", "both", "-shadow-node", "GroundShadow", "-out-inp", legOut, "-out-json", legJSON}); err != nil {
		t.Fatalf("leg-ik: %v", err)
	}
	for _, p := range []string{legOut, legJSON} {
		if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
			t.Fatalf("missing or empty %s: %v", p, err)
		}
	}
}
