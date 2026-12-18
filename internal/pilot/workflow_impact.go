package pilot

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// WorkflowImpact compares source and frozen drawing data across two revisions.
// Unchanged source data can still be covered by a changed layer in the composite.
type WorkflowImpact struct {
	FromRevision      string                `json:"from_revision"`
	ToRevision        string                `json:"to_revision"`
	LayoutChanged     bool                  `json:"layout_changed"`
	LayerStackChanged bool                  `json:"layer_stack_changed"`
	LayerLocks        []WorkflowLayerLock   `json:"layer_lock_changes,omitempty"`
	Shapes            []WorkflowShapeImpact `json:"shapes,omitempty"`
	Stages            []WorkflowStageImpact `json:"stages"`
	UnchangedLayers   []string              `json:"unchanged_layer_ids,omitempty"`
}

type WorkflowLayerLock struct {
	ID     string `json:"id"`
	Locked bool   `json:"locked"`
}

type WorkflowShapeImpact struct {
	ID          string `json:"id"`
	Change      string `json:"change"`
	PathChanged bool   `json:"path_changed"`
}

type WorkflowStageImpact struct {
	ID             Stage                `json:"id"`
	UnchangedMarks int                  `json:"unchanged_marks"`
	Marks          []WorkflowMarkImpact `json:"marks,omitempty"`
}

type WorkflowMarkImpact struct {
	ID            string   `json:"id"`
	LayerID       string   `json:"layer_id"`
	Change        string   `json:"change"`
	Reasons       []string `json:"reasons,omitempty"`
	PreviousStage Stage    `json:"previous_stage,omitempty"`
	SourceShape   string   `json:"source_shape,omitempty"`
	ClipShape     string   `json:"clip_shape,omitempty"`
	FrozenChanged bool     `json:"frozen_changed"`
}

type workflowPaint struct {
	layerID string
	mark    Mark
	frozen  Operation
}

func InspectWorkflowImpact(before, after Revision) (WorkflowImpact, error) {
	for _, rev := range []Revision{before, after} {
		if err := rev.checkDrawingIndex(); err != nil {
			return WorkflowImpact{}, fmt.Errorf("revision %s: %w", rev.ID, err)
		}
	}
	oldMarks, oldLayers := workflowDrawing(before)
	newMarks, newLayers := workflowDrawing(after)
	impact := WorkflowImpact{
		FromRevision: before.ID, ToRevision: after.ID,
		LayoutChanged:     before.Width != after.Width || before.Height != after.Height || !reflect.DeepEqual(before.Brief, after.Brief),
		LayerStackChanged: !slices.Equal(oldLayers, newLayers),
		Stages:            []WorkflowStageImpact{{ID: Lineart}, {ID: Base}, {ID: Shade}},
	}
	stages := map[Stage]*WorkflowStageImpact{Lineart: &impact.Stages[0], Base: &impact.Stages[1], Shade: &impact.Stages[2]}
	shapes := maps.Clone(before.Shapes)
	if shapes == nil {
		shapes = make(map[string]Shape)
	}
	maps.Copy(shapes, after.Shapes)
	for _, id := range slices.Sorted(maps.Keys(shapes)) {
		old, existed := before.Shapes[id]
		next, present := after.Shapes[id]
		if existed && present && old.Equal(next) {
			continue
		}
		impact.Shapes = append(impact.Shapes, WorkflowShapeImpact{id, workflowChange(existed, present), old.Path != next.Path})
	}
	allMarks := maps.Clone(oldMarks)
	maps.Copy(allMarks, newMarks)
	changedLayers := make(map[string]bool)
	for _, id := range slices.Sorted(maps.Keys(allMarks)) {
		old, existed := oldMarks[id]
		next, present := newMarks[id]
		mark := allMarks[id]
		change := WorkflowMarkImpact{
			ID: id, LayerID: mark.layerID, Change: workflowChange(existed, present),
			SourceShape: mark.mark.Source, ClipShape: mark.mark.Clip, FrozenChanged: !old.frozen.Equal(next.frozen),
		}
		stage := stages[mark.mark.Stage]
		if existed && present {
			change.Reasons = workflowMarkReasons(before.Shapes, after.Shapes, old, next)
			if old.mark.Stage != next.mark.Stage {
				change.PreviousStage = old.mark.Stage
			}
			if len(change.Reasons) == 0 && !change.FrozenChanged && reflect.DeepEqual(old.mark, next.mark) {
				stage.UnchangedMarks++
				continue
			}
		}
		stage.Marks = append(stage.Marks, change)
		changedLayers[old.layerID], changedLayers[next.layerID] = true, true
	}
	oldByID := make(map[string]Layer, len(oldLayers))
	for _, layer := range before.Layers {
		if !layer.ReferenceOnly {
			oldByID[layer.ID] = layer
		}
	}
	for _, layer := range after.Layers {
		if layer.ReferenceOnly {
			continue
		}
		old, existed := oldByID[layer.ID]
		if existed && old.Locked != layer.Locked {
			impact.LayerLocks = append(impact.LayerLocks, WorkflowLayerLock{ID: layer.ID, Locked: layer.Locked})
		}
		if !changedLayers[layer.ID] && reflect.DeepEqual(old, layer) {
			impact.UnchangedLayers = append(impact.UnchangedLayers, layer.ID)
		}
	}
	return impact, nil
}

func workflowDrawing(rev Revision) (map[string]workflowPaint, []string) {
	byID := make(map[string]workflowPaint, len(rev.Frozen))
	var layers []string
	index := 0
	for _, layer := range rev.Layers {
		if !layer.ReferenceOnly {
			layers = append(layers, layer.ID)
			for offset, mark := range layer.Marks {
				byID[mark.ID] = workflowPaint{layer.ID, mark, rev.Frozen[index+offset]}
			}
		}
		index += len(layer.Marks)
	}
	return byID, layers
}

func workflowChange(existed, present bool) string {
	switch {
	case !existed:
		return "added"
	case !present:
		return "removed"
	default:
		return "updated"
	}
}

func workflowMarkReasons(oldShapes, newShapes map[string]Shape, old, next workflowPaint) []string {
	a, b := old.mark, next.mark
	x, y := old.frozen, next.frozen
	var reasons []string
	if a.Source != b.Source || oldShapes[a.Source] != newShapes[b.Source] {
		reasons = append(reasons, "source_shape")
	}
	if a.Clip != b.Clip || oldShapes[a.Clip] != newShapes[b.Clip] {
		reasons = append(reasons, "clip_shape")
	}
	if x.Path != y.Path || a.Path != b.Path || a.OverridePath != b.OverridePath {
		reasons = append(reasons, "geometry")
	}
	if x.ClipPath != y.ClipPath {
		reasons = append(reasons, "clip")
	}
	if !slices.Equal(x.OcclusionPaths, y.OcclusionPaths) || !slices.Equal(a.OccludedBy, b.OccludedBy) {
		reasons = append(reasons, "occlusion")
	}
	if x.Color != y.Color || a.Color != b.Color {
		reasons = append(reasons, "color")
	}
	if x.Stroke != y.Stroke || a.Stroke != b.Stroke {
		reasons = append(reasons, "stroke")
	}
	if !reflect.DeepEqual(a.Pressure, b.Pressure) || !reflect.DeepEqual(a.Hatch, b.Hatch) || !reflect.DeepEqual(a.Dry, b.Dry) ||
		x.PressureBinding != y.PressureBinding || x.HatchBinding != y.HatchBinding || x.DryBinding != y.DryBinding ||
		!slices.Equal(x.HatchSlots, y.HatchSlots) || !slices.Equal(x.DryGrains, y.DryGrains) {
		reasons = append(reasons, "brush")
	}
	if old.layerID != next.layerID {
		reasons = append(reasons, "layer")
	}
	if a.Stage != b.Stage || x.Stage != y.Stage {
		reasons = append(reasons, "stage")
	}
	return reasons
}
