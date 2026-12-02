package pilot

import (
	"bytes"
	"encoding/json"
	"image"
	"testing"
)

func TestPortraitCanvasRendersAnchorsAndPaintBelowLegacyHeight(t *testing.T) {
	plan := Plan{
		Format: PlanFormat, Canvas: [2]int{96, 768},
		Brief:  Brief{Title: "Portrait", Prompt: "Tall canvas", Anchors: map[string][2]int{"shoe": {48, 710}}},
		Shapes: map[string]Shape{"shoe": {Path: "M 42 690 L 56 690 L 56 720 L 42 720 Z"}},
		Layers: []Layer{{ID: "shoes", Name: "Shoes", Marks: []Mark{
			{ID: "shoe-base", Stage: Base, Color: "#fac0d7", Source: "shoe"},
		}}},
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	project, err := ReadPlan(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	revision := project.Revisions[0]
	wantBounds := image.Rect(0, 0, 96, 768)
	for _, mode := range []string{"layout", "full", "base", "lineart"} {
		rendered, err := Render(revision, mode, "")
		if err != nil {
			t.Fatal(err)
		}
		if rendered.Bounds() != wantBounds || rendered.NRGBAAt(48, 710).A == 0 {
			t.Fatalf("%s rejected or clipped the portrait canvas", mode)
		}
	}
	mask, err := revision.RasterizeShapeMask("shoe")
	if err != nil {
		t.Fatal(err)
	}
	if mask.Bounds() != wantBounds || mask.Alpha16At(48, 710).A != 65535 {
		t.Fatal("mask did not follow the document height")
	}
}
