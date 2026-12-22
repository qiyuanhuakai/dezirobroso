package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func buildMinimalTestINP(t *testing.T, name string, paramName string, dx, dy float32) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 4; y < 28; y++ {
		for x := 4; x < 28; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 210, G: 160, B: 140, A: 255})
		}
	}
	var texBuf bytes.Buffer
	if err := png.Encode(&texBuf, img); err != nil {
		t.Fatal(err)
	}
	texBytes := texBuf.Bytes()

	puppet := map[string]any{
		"meta": map[string]any{"name": name},
		"nodes": map[string]any{
			"uuid": 1, "name": "Root", "type": "Node", "enabled": true,
			"transform": map[string]any{"trans": []float32{0, 0, 0}, "rot": []float32{0, 0, 0}, "scale": []float32{1, 1}},
			"children": []any{
				map[string]any{
					"uuid": 2, "name": name + "_part", "type": "Part", "enabled": true, "zsort": 0.0,
					"transform": map[string]any{"trans": []float32{0, 0, 0}, "rot": []float32{0, 0, 0}, "scale": []float32{1, 1}},
					"textures":  []int{0},
					"mesh": map[string]any{
						"verts":   []float32{-16, -16, 16, -16, 16, 16, -16, 16},
						"uvs":     []float32{0, 0, 1, 0, 1, 1, 0, 1},
						"indices": []int{0, 1, 2, 0, 2, 3},
					},
					"blend_mode": "Normal",
					"opacity":    1.0,
				},
			},
		},
		"param": []any{
			map[string]any{
				"uuid":       10,
				"name":       paramName,
				"is_vec2":    false,
				"min":        []float32{0, 0},
				"max":        []float32{1, 1},
				"defaults":   []float32{0, 0},
				"axis_points": [][]float32{{0, 1}, {0}},
				"bindings": []any{
					map[string]any{
						"node":         2,
						"param_name":   "deform",
						"values":       [][][][]float32{{{{0, 0}, {0, 0}, {0, 0}, {0, 0}}}, {{{dx, dy}, {dx, dy}, {dx, dy}, {dx, dy}}}},
						"isSet":        [][]bool{{true}, {true}},
						"interpolate_mode": "Linear",
					},
				},
			},
		},
	}
	jBytes, err := json.Marshal(puppet)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString("TRNSRTS\x00")
	_ = binary.Write(&out, binary.BigEndian, uint32(len(jBytes)))
	out.Write(jBytes)
	out.WriteString("TEX_SECT")
	_ = binary.Write(&out, binary.BigEndian, uint32(1))
	_ = binary.Write(&out, binary.BigEndian, uint32(len(texBytes)))
	out.WriteByte(0) // PNG
	out.Write(texBytes)
	return out.Bytes()
}

func TestV0445CLISubcommands(t *testing.T) {
	tmp := t.TempDir()

	// 1. Build two minimal .inp models
	inpA := filepath.Join(tmp, "a.inp")
	inpB := filepath.Join(tmp, "b.inp")
	if err := os.WriteFile(inpA, buildMinimalTestINP(t, "baseA", "Head::Yaw", 4, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inpB, buildMinimalTestINP(t, "baseB", "Head::Yaw", 4, 0), 0o644); err != nil {
		t.Fatal(err)
	}

	// split-parity
	parityOut := filepath.Join(tmp, "parity.json")
	if err := run([]string{"split-parity", "-before", inpA, "-after", inpB, "-out-json", parityOut}); err != nil {
		t.Fatalf("split-parity failed: %v", err)
	}
	if _, err := os.Stat(parityOut); err != nil {
		t.Fatalf("missing parity output JSON: %v", err)
	}

	// combo-stress + timeline export
	stressOut := filepath.Join(tmp, "stress.json")
	timelineOut := filepath.Join(tmp, "timeline.json")
	if err := run([]string{"combo-stress", "-model", inpA, "-max-combos", "8", "-out-json", stressOut, "-out-timeline", timelineOut}); err != nil {
		t.Fatalf("combo-stress failed: %v", err)
	}
	if _, err := os.Stat(stressOut); err != nil {
		t.Fatalf("missing stress output JSON: %v", err)
	}
	if _, err := os.Stat(timelineOut); err != nil {
		t.Fatalf("missing stress timeline JSON: %v", err)
	}

	// rig-audit -combo-stress -parity-before
	if err := run([]string{"rig-audit", "-combo-stress", "-parity-before", inpA, inpB}); err != nil {
		t.Fatalf("rig-audit -combo-stress -parity-before failed: %v", err)
	}

	// outfit-packer -merge-inps & -compact-atlas
	mergedINP := filepath.Join(tmp, "merged.inp")
	if err := run([]string{"outfit-packer", "-merge-inps", "Base=" + inpA + ",Alt=" + inpB, "-out-inp", mergedINP}); err != nil {
		t.Fatalf("outfit-packer -merge-inps failed: %v", err)
	}
	if fi, err := os.Stat(mergedINP); err != nil || fi.Size() == 0 {
		t.Fatalf("merged.inp invalid: %v", err)
	}

	compactedINP := filepath.Join(tmp, "compacted.inp")
	if err := run([]string{"outfit-packer", "-inp", mergedINP, "-compact-atlas", "-out-inp", compactedINP, "-atlas-size", "512", "-atlas-pad", "2"}); err != nil {
		t.Fatalf("outfit-packer -compact-atlas failed: %v", err)
	}
	if fi, err := os.Stat(compactedINP); err != nil || fi.Size() == 0 {
		t.Fatalf("compacted.inp invalid: %v", err)
	}

	// part-inpaint (-in mode)
	basePNG := filepath.Join(tmp, "part.png")
	inImg := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := 12; y < 36; y++ {
		for x := 12; x < 36; x++ {
			inImg.SetNRGBA(x, y, color.NRGBA{R: 180, G: 120, B: 100, A: 255})
		}
	}
	if f, err := os.Create(basePNG); err != nil {
		t.Fatal(err)
	} else {
		_ = png.Encode(f, inImg)
		_ = f.Close()
	}
	inpaintOut := filepath.Join(tmp, "inpainted.png")
	inpaintOverlay := filepath.Join(tmp, "inpaint_overlay.png")
	if err := run([]string{"part-inpaint", "-in", basePNG, "-expand", "8", "-out", inpaintOut, "-out-overlay", inpaintOverlay}); err != nil {
		t.Fatalf("part-inpaint failed: %v", err)
	}
	if _, err := os.Stat(inpaintOut); err != nil {
		t.Fatalf("missing inpainted PNG: %v", err)
	}

	// Project-based commands: auto-rig -tier s_plus, rig-mirror, corner-synth
	projDir := makeV0440CLIProject(t, filepath.Join(tmp, "proj"), "base_")
	tieredRigOut := filepath.Join(tmp, "tiered_rig.json")
	if err := run([]string{"auto-rig", "-project", projDir, "-tier", "s_plus", "-out-rig", tieredRigOut, "-apply"}); err != nil {
		t.Fatalf("auto-rig -tier s_plus failed: %v", err)
	}
	if _, err := os.Stat(tieredRigOut); err != nil {
		t.Fatalf("missing tiered rig output: %v", err)
	}

	mirroredRigOut := filepath.Join(tmp, "mirrored_rig.json")
	if err := run([]string{"rig-mirror", "-project", projDir, "-dir", "left_to_right", "-detune", "0.12", "-out-rig", mirroredRigOut}); err != nil {
		t.Fatalf("rig-mirror failed: %v", err)
	}
	if _, err := os.Stat(mirroredRigOut); err != nil {
		t.Fatalf("missing mirrored rig output: %v", err)
	}

	cornerRigOut := filepath.Join(tmp, "corner_rig.json")
	if err := run([]string{"corner-synth", "-project", projDir, "-damping", "0.88", "-out-rig", cornerRigOut}); err != nil {
		t.Fatalf("corner-synth failed: %v", err)
	}
	if _, err := os.Stat(cornerRigOut); err != nil {
		t.Fatalf("missing corner-synth rig output: %v", err)
	}
}
