package inochi

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func testCombinedModel(t *testing.T, mode string) *Model {
	t.Helper()
	binding := func(id int, name string) string {
		return fmt.Sprintf(`{"uuid":%d,"name":"%s","min":[0,0],"max":[1,0],"axis_points":[[0,1],[0]],"bindings":[{"node":7,"param_name":"deform","interpolate_mode":"%s","isSet":[[true],[true]],"values":[[[[0,0],[0,0],[0,0]]],[[[0,0],[-0.6,0],[0,0]]]]}]}`, id, name, mode)
	}
	json := fmt.Sprintf(`{"nodes":{"type":"Part","uuid":7,"name":"seam","mesh":{"verts":[0,0,1,0,0,1],"indices":[0,1,2]}},"param":[%s,%s]}`, binding(1, "a"), binding(2, "b"))
	b := binary.BigEndian.AppendUint32([]byte("TRNSRTS\x00"), uint32(len(json)))
	b = append(b, json...)
	b = append(b, "TEX_SECT\x00\x00\x00\x00"...)
	m, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func TestCombinedPoseFold(t *testing.T) {
	m := testCombinedModel(t, "Linear")
	keys, err := m.Audit()
	if err != nil || keys.Risks != 0 || keys.Checked != 2 {
		t.Fatal(keys, err)
	}
	timeline := Timeline{FPS: 30, Frames: []Sample{{Pose: Pose{"a": {1, 0}}}, {Pose: Pose{"#1": {1, 0}, "b": {1, 0}}}}}
	report, err := m.AuditPoses(timeline)
	if err != nil || report.Risks != 1 || report.Triangles != 2 || report.Worst == nil || report.Worst.Frame != 2 || math.Abs(report.Worst.Ratio+.2) > 1e-6 {
		t.Fatal(report, err)
	}
	if _, err = testCombinedModel(t, "Cubic").AuditPoses(timeline); err == nil {
		t.Fatal("reported unsupported interpolation as linear")
	}
}
