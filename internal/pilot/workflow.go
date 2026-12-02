package pilot

import (
	"maps"
	"slices"
)

type Workflow struct {
	Status          string          `json:"status"`
	StatusReason    string          `json:"status_reason,omitempty"`
	ExportReady     bool            `json:"export_ready"`
	ExportIssue     string          `json:"export_issue,omitempty"`
	LockedLayers    []string        `json:"locked_layer_ids,omitempty"`
	Layout          LayoutSummary   `json:"layout"`
	Stages          []WorkflowStage `json:"stages"`
	PaintStudy      *PaintStudy     `json:"paint_study,omitempty"`
	PaintStudyStage Stage           `json:"paint_study_stage,omitempty"`
}

type LayoutSummary struct {
	Title      string            `json:"title"`
	Prompt     string            `json:"prompt"`
	Anchors    map[string][2]int `json:"anchors,omitempty"`
	GuideCount int               `json:"guide_count"`
}

type WorkflowStage struct {
	ID            string          `json:"id"`
	Status        string          `json:"status"`
	InputRevision string          `json:"input_revision,omitempty"`
	PreviewMode   string          `json:"preview_mode,omitempty"`
	PreviewIssue  string          `json:"preview_issue,omitempty"`
	ShapeIDs      []string        `json:"shape_ids,omitempty"`
	Marks         []WorkflowMark  `json:"marks,omitempty"`
	Issues        []WorkflowIssue `json:"issues,omitempty"`
}

type WorkflowMark struct {
	ID             string   `json:"id"`
	LayerID        string   `json:"layer_id"`
	Color          string   `json:"color"`
	SourceShape    string   `json:"source_shape,omitempty"`
	ClipShape      string   `json:"clip_shape,omitempty"`
	OccludedBy     []string `json:"occluded_by,omitempty"`
	RecipeVersion  string   `json:"recipe_version,omitempty"`
	ManualOverride bool     `json:"manual_override,omitempty"`
}

type WorkflowIssue struct {
	ObjectID string `json:"object_id,omitempty"`
	Reason   string `json:"reason"`
}

// Workflow reports the real source and paint inputs of this immutable snapshot.
// Preview readiness is cumulative, while stage status describes its own inputs.
func (rev Revision) Workflow() Workflow {
	status, reason := rev.Status()
	workflow := Workflow{
		Status: status, StatusReason: reason,
		Layout: LayoutSummary{rev.Brief.Title, rev.Brief.Prompt, rev.Brief.Anchors, len(rev.Brief.Guides)},
		Stages: []WorkflowStage{
			{ID: "layout", Status: "draft", InputRevision: rev.ID, PreviewMode: "layout"},
			{ID: string(Lineart), Status: "draft", InputRevision: rev.ID, PreviewMode: "lineart"},
			{ID: string(Base), Status: "draft", InputRevision: rev.ID, PreviewMode: "base"},
			{ID: string(Shade), Status: "draft", InputRevision: rev.ID, PreviewMode: "full"},
			{ID: "review", Status: "draft"},
		},
	}
	layout, lineart, base, shade, review := &workflow.Stages[0], &workflow.Stages[1], &workflow.Stages[2], &workflow.Stages[3], &workflow.Stages[4]
	if rev.Brief.PaintStudy != nil {
		workflow.PaintStudy = rev.Brief.PaintStudy
		workflow.PaintStudyStage = rev.studyStage()
	}
	if len(rev.Brief.Guides) != 0 || len(rev.Brief.Anchors) != 0 {
		layout.Status = "accepted"
	}
	if err := rev.CheckRender("layout", ""); err != nil {
		layout.addIssue("", err.Error())
		layout.PreviewIssue = err.Error()
	}

	lineart.ShapeIDs = slices.Sorted(maps.Keys(rev.Shapes))
	markStages := map[Stage]*WorkflowStage{Lineart: lineart, Base: base, Shade: shade}
	shapeInputs := map[Stage]map[string]bool{Base: {}, Shade: {}}
	for _, id := range lineart.ShapeIDs {
		if id == "" {
			lineart.addIssue("", "shape ID is required")
		}
		if _, err := parsePath(rev.Shapes[id].Path); err != nil {
			lineart.addIssue(id, err.Error())
		}
	}
	indexErr := rev.checkDrawingIndex()
	index := 0
	for _, layer := range rev.Layers {
		if layer.Locked {
			workflow.LockedLayers = append(workflow.LockedLayers, layer.ID)
		}
		for _, mark := range layer.Marks {
			stage := markStages[mark.Stage]
			if !layer.ReferenceOnly && stage != nil {
				stage.Marks = append(stage.Marks, workflowMark(layer.ID, mark))
				if inputs := shapeInputs[mark.Stage]; inputs != nil {
					for _, id := range mark.ShapeInputs() {
						if id != "" {
							inputs[id] = true
						}
					}
				}
				if indexErr == nil {
					if err := rev.checkOperation(mark, rev.Frozen[index]); err != nil {
						stage.addIssue(mark.ID, err.Error())
					}
				}
			}
			index++
		}
	}
	for kind, inputs := range shapeInputs {
		markStages[kind].ShapeIDs = slices.Sorted(maps.Keys(inputs))
	}
	for _, stage := range []*WorkflowStage{lineart, base, shade} {
		if indexErr != nil {
			stage.addIssue("", indexErr.Error())
		}
		if stage.Status == "draft" && (len(stage.Marks) != 0 || len(stage.ShapeIDs) != 0) {
			stage.Status = "accepted"
		}
		if err := rev.CheckRender(stage.PreviewMode, ""); err != nil {
			stage.PreviewIssue = err.Error()
		}
	}
	workflow.ExportIssue = shade.PreviewIssue
	workflow.ExportReady = workflow.ExportIssue == ""
	if rev.Edit != nil {
		review.InputRevision = rev.Parent
		review.Status = "accepted"
		if !workflow.ExportReady {
			review.addIssue("", workflow.ExportIssue)
		}
	}
	return workflow
}

func (stage *WorkflowStage) addIssue(id, reason string) {
	stage.Status = "stale"
	stage.Issues = append(stage.Issues, WorkflowIssue{ObjectID: id, Reason: reason})
}

func workflowMark(layerID string, mark Mark) WorkflowMark {
	result := WorkflowMark{ID: mark.ID, LayerID: layerID, Color: mark.Color, SourceShape: mark.Source,
		ClipShape: mark.Clip, OccludedBy: slices.Clone(mark.OccludedBy), ManualOverride: mark.OverridePath != ""}
	switch {
	case mark.Pressure != nil:
		result.RecipeVersion = mark.Pressure.Brush
	case mark.Hatch != nil:
		result.RecipeVersion = mark.Hatch.Generator
	case mark.Dry != nil:
		result.RecipeVersion = mark.Dry.Generator
	}
	return result
}
