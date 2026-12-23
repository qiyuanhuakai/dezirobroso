package gripkit

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

func buildSyntheticINP(t *testing.T, doc map[string]any, trailing []byte) []byte {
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
	buf.Write(trailing)
	return buf.Bytes()
}

func makeAllDefectsDoc() map[string]any {
	return map[string]any{
		"meta": map[string]any{"name": "gripkit-test"},
		"nodes": map[string]any{
			"uuid": json.Number("100"),
			"name": "Root",
			"type": "Node",
			"children": []any{
				map[string]any{
					"uuid": json.Number("200"),
					"name": "Elbow_R",
					"type": "Node",
					"children": []any{
						// Defect 3: FOREARM_WELDED_PROP
						map[string]any{
							"uuid":    json.Number("201"),
							"name":    "prop_forearm_mic_R",
							"type":    "Part",
							"opacity": 1.0,
							"zsort":   -20.0,
						},
						map[string]any{
							"uuid":    json.Number("300"),
							"name":    "Wrist_R",
							"type":    "Node",
							"opacity": 1.0,
							"zsort":   -16.7,
							"children": []any{
								// Defect 2: ZSORT_INVERSION (palm_back behind socket by >5, grip_front >= socket, thumb_front > grip_front)
								map[string]any{
									"uuid":    json.Number("301"),
									"name":    "palm_back_R",
									"type":    "Part",
									"opacity": 0.0, // Defect 1: ZERO_OPACITY_TRAP
									"zsort":   -10.0,
								},
								map[string]any{
									"uuid":    json.Number("302"),
									"name":    "finger_index_R",
									"type":    "Part",
									"opacity": 1.0,
									"zsort":   -12.0,
								},
								map[string]any{
									"uuid":    json.Number("303"),
									"name":    "HandSocket_R",
									"type":    "Node",
									"opacity": 0.0, // Defect 1: ZERO_OPACITY_TRAP
									"zsort":   -72.5,
									// Defect 4: empty HandSocket_R (only placeholder)
									"children": []any{
										map[string]any{
											"uuid": json.Number("304"),
											"name": "hand_socket_placeholder_R",
											"type": "Node",
										},
									},
								},
								map[string]any{
									"uuid":    json.Number("305"),
									"name":    "grip_front_R",
									"type":    "Part",
									"opacity": 0.0005, // Defect 1: ZERO_OPACITY_TRAP
									"zsort":   -70.0,
								},
								map[string]any{
									"uuid":    json.Number("306"),
									"name":    "thumb_front_R",
									"type":    "Part",
									"opacity": 1.0,
									"zsort":   -68.0,
								},
								map[string]any{
									"uuid":    json.Number("307"),
									"name":    "finger_Mid_R",
									"type":    "Part",
									"opacity": 1.0,
									"zsort":   -15.0,
								},
							},
						},
					},
				},
			},
		},
		"param": []any{
			// Defect 6: WRIST_ZSORT_BEHIND_TORSO (no zSort binding on Wrist_R)
			// Defect 4 (also): targets prop_forearm_mic_R outside HandSocket
			map[string]any{
				"uuid":        json.Number("4000000001"),
				"name":        "Prop::Mic",
				"axis_points": []any{[]any{0.0, 1.0}, []any{0.0}},
				"bindings": []any{
					map[string]any{
						"node":             json.Number("201"),
						"param_name":       "opacity",
						"values":           []any{[]any{0.0}, []any{1.0}},
						"isSet":            []any{[]any{true}, []any{true}},
						"interpolate_mode": "Linear",
					},
				},
			},
			// Defect 5: HAND_GRIP_2D_SQUASH
			map[string]any{
				"uuid":        json.Number("4000000002"),
				"name":        "HandGrip_R",
				"axis_points": []any{[]any{0.0, 1.0}, []any{0.0}},
				"bindings": []any{
					map[string]any{
						"node":             json.Number("307"),
						"param_name":       "transform.s.y",
						"values":           []any{[]any{1.0}, []any{0.4}},
						"isSet":            []any{[]any{true}, []any{true}},
						"interpolate_mode": "Linear",
					},
					map[string]any{
						"node":             json.Number("302"),
						"param_name":       "transform.r.z",
						"values":           []any{[]any{0.0}, []any{0.8}},
						"isSet":            []any{[]any{true}, []any{true}},
						"interpolate_mode": "Linear",
					},
				},
			},
		},
	}
}

func TestAuditAndFixAllSixDefects(t *testing.T) {
	trailing := append([]byte("TEX_SECT\x00\x00\x00\x00"), []byte("EXT_SECT\x01\x02\x03\xfe\xff")...)
	in := buildSyntheticINP(t, makeAllDefectsDoc(), trailing)

	opts := DefaultOptions()
	opts.Side = SideRight

	out, report, err := AuditAndFixINPBytes(in, opts)
	if err != nil {
		t.Fatalf("AuditAndFixINPBytes failed: %v", err)
	}

	// Verify all 6 defect codes were detected.
	seen := make(map[string]int)
	for _, d := range report.Diagnostics {
		seen[d.Code]++
	}
	for _, code := range []string{
		CodeZeroOpacityTrap,
		CodeZSortInversion,
		CodeForearmWeldedProp,
		CodeSocketEmptyDetached,
		CodeWristZSortBehindTorso,
		CodeHandGrip2DSquash,
	} {
		if seen[code] == 0 {
			t.Errorf("expected diagnostic %s to be detected, got diagnostics: %+v", code, report.Diagnostics)
		}
	}

	if !report.SandwichValid {
		t.Errorf("expected SandwichValid == true after fixes, got false")
	}
	if report.FixedZeroOpacity <= 0 {
		t.Errorf("expected FixedZeroOpacity > 0, got %d", report.FixedZeroOpacity)
	}
	if report.FixedZSortNodes <= 0 {
		t.Errorf("expected FixedZSortNodes > 0, got %d", report.FixedZSortNodes)
	}
	if report.RemovedFingerSquash <= 0 {
		t.Errorf("expected RemovedFingerSquash > 0, got %d", report.RemovedFingerSquash)
	}
	if report.ZSortChannelsAdded <= 0 {
		t.Errorf("expected ZSortChannelsAdded > 0, got %d", report.ZSortChannelsAdded)
	}

	// Verify trailing TEX_SECT + EXT_SECT preserved byte-for-byte.
	jsonBytes, outTrailing, err := parseINP(out)
	if err != nil {
		t.Fatalf("parseINP(out) failed: %v", err)
	}
	if !bytes.Equal(outTrailing, trailing) {
		t.Fatalf("trailing bytes mismatch:\n got: %x\nwant: %x", outTrailing, trailing)
	}

	// Verify high-bit uint32 UUIDs were preserved without float64 loss and no "Stepped" mode emitted.
	if !bytes.Contains(jsonBytes, []byte("4000000001")) || !bytes.Contains(jsonBytes, []byte("4000000002")) {
		t.Errorf("expected uint32 UUIDs 4000000001/4000000002 preserved verbatim in JSON")
	}
	if strings.Contains(string(jsonBytes), `"Stepped"`) {
		t.Errorf("output must never emit Stepped interpolate_mode")
	}

	// Re-audit patched bytes and confirm SandwichValid and zero remaining fixable defects.
	_, reReport, err := AuditAndFixINPBytes(out, opts)
	if err != nil {
		t.Fatalf("re-audit failed: %v", err)
	}
	if !reReport.SandwichValid {
		t.Errorf("expected re-audit SandwichValid == true, got false")
	}
	if reReport.FixedZeroOpacity != 0 {
		t.Errorf("expected 0 zero-opacity fixes on re-audit, got %d", reReport.FixedZeroOpacity)
	}
	if reReport.FixedZSortNodes != 0 {
		t.Errorf("expected 0 zsort fixes on re-audit, got %d", reReport.FixedZSortNodes)
	}
	if reReport.RemovedFingerSquash != 0 {
		t.Errorf("expected 0 squash removals on re-audit, got %d", reReport.RemovedFingerSquash)
	}
	if reReport.ZSortChannelsAdded != 0 {
		t.Errorf("expected 0 zsort channels added on re-audit, got %d", reReport.ZSortChannelsAdded)
	}
}

func TestAuditNoAutoFixLeavesSandwichInvalid(t *testing.T) {
	in := buildSyntheticINP(t, makeAllDefectsDoc(), []byte("TEX_SECT\x00\x00\x00\x00"))
	opts := DefaultOptions()
	opts.Side = SideRight
	opts.AutoFixZeroOpacity = false
	opts.AutoLiftWristZSort = false
	opts.DisableFingerSquash = false

	_, report, err := AuditAndFixINPBytes(in, opts)
	if err != nil {
		t.Fatalf("AuditAndFixINPBytes failed: %v", err)
	}
	if report.SandwichValid {
		t.Errorf("expected SandwichValid == false when AutoFixZeroOpacity is false")
	}
	if report.FixedZeroOpacity != 0 {
		t.Errorf("expected FixedZeroOpacity == 0, got %d", report.FixedZeroOpacity)
	}
	if report.RemovedFingerSquash != 0 {
		t.Errorf("expected RemovedFingerSquash == 0, got %d", report.RemovedFingerSquash)
	}
	if report.ZSortChannelsAdded != 0 {
		t.Errorf("expected ZSortChannelsAdded == 0, got %d", report.ZSortChannelsAdded)
	}
}

func TestInvalidINPHeader(t *testing.T) {
	if _, _, err := AuditAndFixINPBytes([]byte("BADHEADER123456"), DefaultOptions()); err == nil {
		t.Fatal("expected error for invalid INP header")
	}
}
