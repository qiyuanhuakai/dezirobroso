package petimport

import (
	"bytes"
	"math"
	"os"
	"testing"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pilot"
)

// Each key alone is safe. Their sum reverses both triangles. Compare the
// independent local calculation with the SDK's actual post-update vertices.
func TestNativeCombinedFold(t *testing.T) {
	if os.Getenv("DEZIROBROSO_TEST_GEOMETRY") == "" {
		t.Skip("set DEZIROBROSO_TEST_GEOMETRY for DZI4 readback tests")
	}
	const id = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	rev, err := pilot.New().Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "band", Marks: []pilot.Mark{
			{ID: "swatch", Stage: pilot.Base, Color: "#aabbcc", Path: "M 10 10 L 110 10 L 110 110 L 10 110 Z"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rev.MotionParts = []pilot.MotionPart{{ID: id, Name: "swatch", ExportEnabled: true, Marks: []string{"swatch"}}}
	rig := pilot.InochiRig{Meshes: map[string]pilot.InochiGrid{id: {Rows: 2, Columns: 2}}}
	for _, name := range []string{"x", "y"} {
		rig.Parameters = append(rig.Parameters, pilot.InochiParameter{
			Name: name, Keys: []float32{0, 1},
			Deformations: []pilot.InochiDeformation{{PartID: id, Offsets: [][][]float32{
				{{0, 0}, {0, 0}, {0, 0}, {0, 0}},
				{{0, 0}, {-72, 0}, {0, 0}, {-72, 0}},
			}}},
		})
	}
	var buf bytes.Buffer
	if _, err = pilot.WriteInochi(t.Context(), &buf, rev, rig); err != nil {
		t.Fatal(err)
	}
	m, err := inochi.Decode(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	take := inochi.Timeline{FPS: 30, Frames: []inochi.Sample{
		{Pose: inochi.Pose{"x": {1, 0}}},
		{Pose: inochi.Pose{"x": {1, 0}, "y": {1, 0}}},
	}}
	local, err := m.AuditPoses(take)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := m.AuditSDK(t.Context(), take)
	if err != nil {
		t.Fatal(err)
	}
	if sdk.Parts != 1 || sdk.Triangles != 4 || sdk.Risks != 2 || sdk.Worst == nil || sdk.Worst.Frame != 2 || local.Worst == nil || math.Abs(sdk.Worst.Ratio-local.Worst.Ratio) > 1e-5 {
		t.Fatalf("local %+v sdk %+v", local, sdk)
	}
	if len(sdk.Affected) != 1 || sdk.Affected[0].First != 2 || sdk.Affected[0].Frames != 1 || sdk.Affected[0].Triangles != 2 || sdk.Affected[0].Samples != 2 {
		t.Fatalf("incorrect frame or triangle counts: %+v", sdk.Affected)
	}
}
