package rigreview

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"testing"

	"dezirobroso/internal/gripkit"
)

func buildRectPart(uuid uint32, name string, x0, y0, x1, y1, zsort float64) map[string]any {
	return map[string]any{
		"uuid":    uuid,
		"name":    name,
		"type":    "Part",
		"zsort":   zsort,
		"opacity": 1.0,
		"transform": map[string]any{
			"trans": []float64{0, 0, 0},
			"rot":   []float64{0, 0, 0},
			"scale": []float64{1, 1},
		},
		"mesh": map[string]any{
			"verts":   []float64{x0, y0, x1, y0, x1, y1, x0, y1},
			"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
			"indices": []int{0, 1, 2, 0, 2, 3},
		},
	}
}

func packTestINP(t *testing.T, children []any) []byte {
	t.Helper()
	doc := map[string]any{
		"nodes": map[string]any{
			"uuid":     1,
			"name":     "Root",
			"type":     "Node",
			"children": children,
		},
		"param": []any{},
	}
	jb, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal test inp: %v", err)
	}
	out := make([]byte, 0, 12+len(jb))
	out = append(out, "TRNSRTS\x00"...)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(jb)))
	out = append(out, lenBuf[:]...)
	out = append(out, jb...)
	return out
}

func TestHandPropPenetrationCleanAndMap(t *testing.T) {
	// Prop occupies x in [-100, 100], y in [-50, 50]; rims are x <= -56 and x >= 56.
	// Screen_facing_user: thumb behind (-71.5), ulnar on outer rims (-73.5) wrapping inward.
	// Left hand (screen_right, +X): palm at x=120, ulnar at [65..105] (wraps left, -X).
	// Right hand (screen_left, -X): palm at x=-120, ulnar at [-105..-65] (wraps right, +X).
	inp := packTestINP(t, []any{
		buildRectPart(10, "prop_gamepad_back_body", -100, -50, 100, 50, -72.5),
		buildRectPart(11, "palm_back_L", 110, -25, 140, 25, -71.0),
		buildRectPart(12, "prop_thumb_L", 70, -15, 95, 15, -71.5),
		buildRectPart(13, "prop_ulnar_L", 65, -20, 105, 20, -73.5),
		buildRectPart(14, "palm_back_R", -140, -25, -110, 25, -71.0),
		buildRectPart(15, "prop_thumb_R", -95, -15, -70, 15, -71.5),
		buildRectPart(16, "prop_ulnar_R", -105, -20, -65, 20, -73.5),
	})

	opts := DefaultPropPenetrationOptions()
	opts.PropNode = "prop_gamepad_back_body"
	opts.Grasp = gripkit.GraspTwoHandRim
	opts.PropFacing = gripkit.PropScreenFacingUser
	rep, err := AuditHandPropPenetrationReader(bytes.NewReader(inp), opts)
	if err != nil {
		t.Fatalf("AuditHandPropPenetrationReader: %v", err)
	}
	if !rep.Passed || len(rep.Findings) != 0 {
		t.Fatalf("expected clean pass with 0 findings, got passed=%v findings=%+v", rep.Passed, rep.Findings)
	}

	pngBytes, err := RenderPropPenetrationMapBytes(inp, rep, opts)
	if err != nil {
		t.Fatalf("RenderPropPenetrationMapBytes: %v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if cfg.Width != 512 || cfg.Height != 512 {
		t.Fatalf("expected 512x512 png, got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestHandPropPenetrationWrongZOcclusion(t *testing.T) {
	// thumb_L incorrectly in front (-74.0 < -72.5) during screen_facing_user.
	inp := packTestINP(t, []any{
		buildRectPart(10, "prop_gamepad_back_body", -100, -50, 100, 50, -72.5),
		buildRectPart(11, "palm_back_L", 110, -25, 140, 25, -71.0),
		buildRectPart(12, "prop_thumb_L", 70, -15, 95, 15, -74.0),
	})
	opts := DefaultPropPenetrationOptions()
	opts.PropNode = "prop_gamepad_back_body"
	opts.Grasp = gripkit.GraspTwoHandRim
	opts.PropFacing = gripkit.PropScreenFacingUser
	rep, err := AuditHandPropPenetrationReader(bytes.NewReader(inp), opts)
	if err != nil {
		t.Fatalf("AuditHandPropPenetrationReader: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected failure for wrong_z_occlusion")
	}
	found := false
	for _, f := range rep.Findings {
		if f.Rule == "wrong_z_occlusion" && f.Channel == "thumb" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected wrong_z_occlusion on thumb, got %+v", rep.Findings)
	}
}

func TestHandPropPenetrationCoreIntrusion(t *testing.T) {
	// ulnar_L pierces directly across the central core [-56, 56].
	inp := packTestINP(t, []any{
		buildRectPart(10, "prop_gamepad_back_body", -100, -50, 100, 50, -72.5),
		buildRectPart(11, "palm_back_L", 110, -25, 140, 25, -71.0),
		buildRectPart(13, "prop_ulnar_L", -10, -15, 45, 15, -73.5),
	})
	opts := DefaultPropPenetrationOptions()
	opts.PropNode = "prop_gamepad_back_body"
	opts.Grasp = gripkit.GraspTwoHandRim
	opts.PropFacing = gripkit.PropScreenFacingUser
	rep, err := AuditHandPropPenetrationReader(bytes.NewReader(inp), opts)
	if err != nil {
		t.Fatalf("AuditHandPropPenetrationReader: %v", err)
	}
	found := false
	for _, f := range rep.Findings {
		if f.Rule == "hand_prop_penetration" && f.CoreIntrusionRatio > opts.MaxCoreIntrusionRatio {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected hand_prop_penetration finding, got %+v", rep.Findings)
	}
}

func TestHandPropPenetrationWrongWrapDirection(t *testing.T) {
	// Left hand (screen_right) expects right_to_left, but ulnar_L sits to the RIGHT of palm_L (wraps left_to_right).
	inp := packTestINP(t, []any{
		buildRectPart(10, "prop_gamepad_back_body", -100, -50, 100, 50, -72.5),
		buildRectPart(11, "palm_back_L", 60, -25, 80, 25, -71.0),
		buildRectPart(13, "prop_ulnar_L", 90, -20, 130, 20, -73.5),
	})
	opts := DefaultPropPenetrationOptions()
	opts.PropNode = "prop_gamepad_back_body"
	opts.Grasp = gripkit.GraspTwoHandRim
	opts.PropFacing = gripkit.PropScreenFacingUser
	rep, err := AuditHandPropPenetrationReader(bytes.NewReader(inp), opts)
	if err != nil {
		t.Fatalf("AuditHandPropPenetrationReader: %v", err)
	}
	found := false
	for _, f := range rep.Findings {
		if f.Rule == "wrong_wrap_direction" && f.Side == "L" && f.ActualWrapDir == "left_to_right" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected wrong_wrap_direction on L, got %+v", rep.Findings)
	}
}
