package pilot

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestWorkflowReportsSharedStaleDependencies(t *testing.T) {
	rev := New().Revisions[0]
	before := rev
	shapes := maps.Clone(rev.Shapes)
	shapes["left-eye"] = Shape{Path: "M 195 258 L 230 258 L 230 268 L 195 268 Z"}
	rev.Shapes = shapes
	workflow := rev.Workflow()
	if workflow.Status != "stale" || workflow.ExportReady {
		t.Fatalf("old frozen eye was marked exportable: %+v", workflow)
	}
	for _, stage := range workflow.Stages {
		want := map[string]string{"layout": "accepted", "lineart": "stale", "base": "stale", "shade": "stale", "review": "draft"}
		if stage.Status != want[stage.ID] {
			t.Fatalf("wrong workflow stage status: %+v", stage)
		}
	}
	if err := rev.CheckRender("full", "left-eye"); err == nil || !strings.Contains(err.Error(), "E_STALE") {
		t.Fatalf("selected stale eye unexpectedly validated: %v", err)
	}
	if err := rev.CheckRender("full", "right-eye"); err != nil {
		t.Fatalf("independent eye could not be exported: %v", err)
	}
	if _, err := Render(rev, "layout", ""); err != nil {
		t.Fatalf("layout depends on stale paint: %v", err)
	}
	pending, err := InspectWorkflowImpact(before, rev)
	if err != nil {
		t.Fatal(err)
	}
	fixed, err := rev.RebuildDrawing(rev.Shapes, rev.Layers)
	if err != nil {
		t.Fatal(err)
	}
	workflow = fixed.Workflow()
	if !workflow.ExportReady || workflow.Status != "accepted" {
		t.Fatalf("rebound eye was marked stale: %+v", workflow)
	}
	regenerated, err := InspectWorkflowImpact(before, fixed)
	if err != nil {
		t.Fatal(err)
	}
	if regenerated.LayoutChanged || regenerated.LayerStackChanged ||
		!slices.Contains(regenerated.UnchangedLayers, "right-eye") ||
		slices.Contains(regenerated.UnchangedLayers, "left-eye") ||
		!slices.Equal(regenerated.Shapes, []WorkflowShapeImpact{{ID: "left-eye", Change: "updated", PathChanged: true}}) {
		t.Fatalf("incorrect shape or layer impact: %+v", regenerated)
	}
	for i, stage := range regenerated.Stages {
		if len(stage.Marks) == 0 || len(pending.Stages[i].Marks) != len(stage.Marks) {
			t.Fatalf("expected dependent marks in stage %s", stage.ID)
		}
		for j, mark := range stage.Marks {
			waiting := pending.Stages[i].Marks[j]
			if waiting.ID != mark.ID || waiting.FrozenChanged || !mark.FrozenChanged {
				t.Fatalf("expected input change before matching frozen update: pending %+v, updated %+v", waiting, mark)
			}
			if !slices.Contains(mark.Reasons, "source_shape") && !slices.Contains(mark.Reasons, "clip_shape") {
				t.Fatalf("missing changed shape dependency: %+v", mark)
			}
		}
	}
}
