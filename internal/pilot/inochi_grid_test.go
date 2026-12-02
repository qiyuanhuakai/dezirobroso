package pilot

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func TestInochiGridWritesScaledNativeDeformation(t *testing.T) {
	rev, err := New().Revisions[0].RebuildDrawing(nil, []Layer{{
		ID: "fabric", Marks: []Mark{{ID: "ribbon", Stage: Base, Color: "#c484a4", Path: "M 20 30 L 50 30 L 50 90 L 20 90 Z"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	const id = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	rev.MotionParts = []MotionPart{{ID: id, Name: "Ribbon", ExportEnabled: true, Marks: []string{"ribbon"}}}
	rig := InochiRig{Meshes: map[string]InochiGrid{id: {Columns: 3, Rows: 2}}, Parameters: []InochiParameter{{
		Name: "Ribbon", Keys: []float32{0, 1},
		Deformations: []InochiDeformation{{PartID: id, Offsets: [][][]float32{
			{{0, 0}, {0, 0}, {0, 0}, {0, 0}, {0, 0}, {0, 0}},
			{{0, 0}, {0, 0}, {0, 0}, {2, -1}, {3, -1}, {4, -1}},
		}}},
	}}}
	var output bytes.Buffer
	report, err := WriteInochiAtScale(t.Context(), &output, rev, rig, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	size := binary.BigEndian.Uint32(output.Bytes()[8:12])
	var doc struct {
		Root struct {
			Children []struct {
				ID   uint32     `json:"uuid"`
				Mesh inochiMesh `json:"mesh"`
			} `json:"children"`
		} `json:"nodes"`
		Param []struct {
			Bindings []struct {
				Node   uint32            `json:"node"`
				Name   string            `json:"param_name"`
				Values [][1][][2]float32 `json:"values"`
			} `json:"bindings"`
		} `json:"param"`
	}
	if err := json.Unmarshal(output.Bytes()[12:12+size], &doc); err != nil {
		t.Fatal(err)
	}
	part := doc.Root.Children[0]
	if part.Mesh.UV[2] != .5 || len(part.Mesh.Vertices) != 12 || len(part.Mesh.Indices) != 12 {
		t.Fatalf("invalid rectangular mesh grid: %+v", part.Mesh)
	}
	binding := doc.Param[0].Bindings[0]
	if binding.Node != part.ID || binding.Name != "deform" || binding.Values[1][0][5] != [2]float32{8, -2} ||
		report.Parts[0].Grid == nil || rig.Parameters[0].Deformations[0].Offsets[1][5][0] != 4 {
		t.Fatalf("invalid scaled deformation: %+v", binding)
	}
	rig.Parameters[0].Deformations[0].Offsets[1] = nil
	if _, err := WriteInochiAtScale(t.Context(), &bytes.Buffer{}, rev, rig, 2, 1); err == nil {
		t.Fatal("expected a vertex count mismatch to be rejected")
	}
}
