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

	// Wave 2 biomechanics CLI tests:
	// 1. grip-kit -list-grasps (no -inp required)
	graspsJSON := filepath.Join(dir, "grasps.json")
	if err := run([]string{"grip-kit", "-list-grasps", "-out-json", graspsJSON}); err != nil {
		t.Fatalf("grip-kit -list-grasps: %v", err)
	}
	var grasps []map[string]any
	if raw, err := os.ReadFile(graspsJSON); err != nil || json.Unmarshal(raw, &grasps) != nil || len(grasps) != 6 {
		t.Fatalf("expected 6 grasp archetypes in %s, got %d (err=%v)", graspsJSON, len(grasps), err)
	}

	// 2. grip-kit -grasp auto
	gripAutoJSON := filepath.Join(dir, "grip_auto.json")
	if err := run([]string{"grip-kit", "-inp", inPath, "-side", "left", "-prop", "prop_gamepad_back_body", "-grasp", "auto", "-out-json", gripAutoJSON}); err != nil {
		t.Fatalf("grip-kit -grasp auto: %v", err)
	}
	var gripAutoDoc map[string]any
	if raw, err := os.ReadFile(gripAutoJSON); err != nil || json.Unmarshal(raw, &gripAutoDoc) != nil {
		t.Fatalf("failed reading %s: %v", gripAutoJSON, err)
	}
	gs, ok := gripAutoDoc["grasp_spec"].(map[string]any)
	if !ok || gs["kind"] != "two_hand_rim" {
		t.Fatalf("expected grasp_spec.kind=two_hand_rim, got %#v", gripAutoDoc["grasp_spec"])
	}

	// 3. leg-ik -jump-style cheerful_jump -out-timeline (without rewriting -out-inp)
	jumpTLPath := filepath.Join(dir, "jump_tl.json")
	jumpReportPath := filepath.Join(dir, "jump_report.json")
	if err := run([]string{"leg-ik", "-inp", legInPath, "-jump-style", "cheerful_jump", "-jump-fps", "30", "-out-timeline", jumpTLPath, "-out-json", jumpReportPath}); err != nil {
		t.Fatalf("leg-ik -jump-style: %v", err)
	}
	if fi, err := os.Stat(jumpTLPath); err != nil || fi.Size() == 0 {
		t.Fatalf("missing or empty %s: %v", jumpTLPath, err)
	}
	var jumpRep map[string]any
	if raw, err := os.ReadFile(jumpReportPath); err != nil || json.Unmarshal(raw, &jumpRep) != nil {
		t.Fatalf("failed reading %s: %v", jumpReportPath, err)
	}
	if jumpRep["ballistic_audit"] == nil {
		t.Fatalf("missing ballistic_audit in %s", jumpReportPath)
	}

	// 4. rig-audit -contact-audit -rom-audit -contact-strip
	auditInPath := filepath.Join(dir, "audit_in.inp")
	auditDoc := map[string]any{
		"meta": map[string]any{"name": "cli-audit-test", "version": "0.8.7"},
		"nodes": map[string]any{
			"uuid": 1, "name": "Root", "type": "Node",
			"transform": map[string]any{"trans": []float64{0, 0, 0}},
			"children": []any{
				map[string]any{
					"uuid": 2, "name": "calf_L", "type": "Part", "enabled": true, "opacity": 1.0,
					"transform": map[string]any{"trans": []float64{0, 0, 0}},
					"textures":  []int{0},
					"mesh": map[string]any{
						"verts":   []float64{-10, 0, 10, 0, 10, 40, -10, 40},
						"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
						"indices": []int{0, 1, 2, 0, 2, 3},
					},
				},
				map[string]any{
					"uuid": 3, "name": "shoe_L", "type": "Part", "enabled": true, "opacity": 1.0,
					"transform": map[string]any{"trans": []float64{0, 35, 0}},
					"textures":  []int{0},
					"mesh": map[string]any{
						"verts":   []float64{-12, 0, 12, 0, 12, 16, -12, 16},
						"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
						"indices": []int{0, 1, 2, 0, 2, 3},
					},
				},
			},
		},
		"param": []any{},
	}
	auditRaw, err := json.Marshal(auditDoc)
	if err != nil {
		t.Fatal(err)
	}
	var auditBuf bytes.Buffer
	auditBuf.WriteString("TRNSRTS\x00")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(auditRaw)))
	auditBuf.Write(lenBuf[:])
	auditBuf.Write(auditRaw)
	auditBuf.WriteString("TEX_SECT\x00\x00\x00\x00")
	if err := os.WriteFile(auditInPath, auditBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	stripPNG := filepath.Join(dir, "contact_strip.png")
	if err := run([]string{"rig-audit", "-contact-audit", "-rom-audit", "-contact-strip", stripPNG, auditInPath}); err != nil {
		t.Fatalf("rig-audit biomech: %v", err)
	}
	if fi, err := os.Stat(stripPNG); err != nil || fi.Size() == 0 {
		t.Fatalf("missing or empty %s: %v", stripPNG, err)
	}

	// Chirality topology + PropRig blueprint standalone (no -inp required)
	topoJSON := filepath.Join(dir, "topo.json")
	if err := run([]string{"grip-kit", "-prop", "prop_gamepad_back_body", "-grasp", "two_hand_rim", "-prop-facing", "screen_facing_user", "-topology", "-prop-rig-blueprint", "-out-json", topoJSON}); err != nil {
		t.Fatalf("grip-kit -topology -prop-rig-blueprint: %v", err)
	}
	var topoDoc map[string]any
	if raw, err := os.ReadFile(topoJSON); err != nil || json.Unmarshal(raw, &topoDoc) != nil {
		t.Fatalf("failed reading %s: %v", topoJSON, err)
	}
	if topoDoc["topology"] == nil || topoDoc["prop_rig_blueprint"] == nil {
		t.Fatalf("missing topology or prop_rig_blueprint in %s", topoJSON)
	}

	// rig-audit -hand-scale -prop-penetration -penetration-map
	penInPath := filepath.Join(dir, "pen_in.inp")
	penDoc := map[string]any{
		"meta": map[string]any{"name": "cli-pen-test", "version": "0.8.7"},
		"nodes": map[string]any{
			"uuid": 1, "name": "Root", "type": "Node",
			"children": []any{
				map[string]any{
					"uuid": 10, "name": "prop_gamepad_back_body", "type": "Part", "zsort": -72.5, "opacity": 1.0,
					"mesh": map[string]any{"verts": []float64{-100, -50, 100, -50, 100, 50, -100, 50}, "indices": []int{0, 1, 2, 0, 2, 3}},
				},
				map[string]any{
					"uuid": 11, "name": "common_L_hand_palm_back", "type": "Part", "zsort": -71.0, "opacity": 1.0,
					"mesh": map[string]any{"verts": []float64{110, -25, 140, -25, 140, 25, 110, 25}, "indices": []int{0, 1, 2, 0, 2, 3}},
				},
				map[string]any{
					"uuid": 12, "name": "prop_ulnar_L", "type": "Part", "zsort": -73.5, "opacity": 1.0,
					"mesh": map[string]any{"verts": []float64{65, -20, 105, -20, 105, 20, 65, 20}, "indices": []int{0, 1, 2, 0, 2, 3}},
				},
			},
		},
		"param": []any{},
	}
	penRaw, err := json.Marshal(penDoc)
	if err != nil {
		t.Fatal(err)
	}
	var penBuf bytes.Buffer
	penBuf.WriteString("TRNSRTS\x00")
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(penRaw)))
	penBuf.Write(lenBuf[:])
	penBuf.Write(penRaw)
	penBuf.WriteString("TEX_SECT\x00\x00\x00\x00")
	if err := os.WriteFile(penInPath, penBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	penPNG := filepath.Join(dir, "pen_map.png")
	if err := run([]string{"rig-audit", "-hand-scale", "-prop-penetration", "-prop-node", "prop_gamepad_back_body", "-prop-facing", "screen_facing_user", "-penetration-map", penPNG, penInPath}); err != nil {
		t.Fatalf("rig-audit -hand-scale -prop-penetration: %v", err)
	}
	if fi, err := os.Stat(penPNG); err != nil || fi.Size() == 0 {
		t.Fatalf("missing or empty %s: %v", penPNG, err)
	}
}
