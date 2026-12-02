package pilot

import (
	"bytes"
	"strings"
	"testing"
)

func TestMotionPSDPreflightUsesTriangleCoverage(t *testing.T) {
	const part = "50cb0e99-01f8-5fb3-bfda-3b5248490eb3"
	makeRevision := func(path string) Revision {
		t.Helper()
		rev, err := New().Revisions[0].RebuildDrawing(nil, []Layer{{ID: "hair", Marks: []Mark{{
			ID: "curl", Stage: Base, Path: path, Color: "#666677",
		}}}})
		if err != nil {
			t.Fatal(err)
		}
		rev.MotionParts = []MotionPart{{ID: part, Name: "前卷", Marks: []string{"curl"}, ExportEnabled: true}}
		return rev
	}
	before := makeRevision("M 20 20 L 25 20 L 25 25 L 20 25 Z")
	after := makeRevision("M 20 20 L 25 20 L 25 27 L 20 27 Z")
	dump := `{"canvas_size":[512.0,560.0],"neutral_pose":true,"meshes":[{"id":"ArtMesh4","vertices_xy":[20,20,25,20,20,25],"triangle_indices":[0,1,2]}]}`
	mapping := `{"` + part + `":["ArtMesh4"]}`
	mesh, err := ReadCubismMeshBaseline(strings.NewReader(dump), strings.NewReader(mapping))
	if err != nil {
		t.Fatal(err)
	}
	var plain, checked bytes.Buffer
	if _, err := WriteMotionPSD(t.Context(), &plain, after, &before); err != nil {
		t.Fatal(err)
	}
	report, err := WriteMotionPSDWithMeshCoverage(t.Context(), &checked, after, &before, mesh)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain.Bytes(), checked.Bytes()) {
		t.Fatal("coverage changed the PSD bytes")
	}
	got := report.Motion.MeshCoverage.Parts[0]
	if got.BaselineOutside != (PixelDiff{10, [4]int{21, 21, 4, 4}}) ||
		got.ExportOutside != (PixelDiff{20, [4]int{20, 21, 5, 6}}) ||
		got.AddedOutside != (PixelDiff{10, [4]int{20, 25, 5, 2}}) {
		t.Fatalf("incorrect triangle coverage: %+v", got)
	}
	if _, err := ReadCubismMeshBaseline(strings.NewReader(strings.ReplaceAll(dump, "true", "false")), strings.NewReader(mapping)); err == nil {
		t.Fatal("a non-neutral Cubism dump was accepted")
	}
	if _, err := ReadCubismMeshBaseline(strings.NewReader(dump), strings.NewReader(`{"`+part+`":["unknown"]}`)); err == nil {
		t.Fatal("a mapping to a missing ArtMesh was accepted")
	}
}
