package pilot

import (
	"fmt"
	"maps"
	"reflect"
	"strings"
)

// PaintStudy declares the editable subjects in back-to-front painting order.
type PaintStudy struct {
	Objects []PaintStudyObject `json:"objects"`
}

type PaintStudyObject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Region string `json:"region,omitempty"`
}

func (rev Revision) paintExportGroups() map[string]PaintStudyObject {
	if rev.Brief.PaintStudy == nil {
		return nil
	}
	groups := make(map[string]PaintStudyObject, len(rev.Brief.PaintStudy.Objects)*3)
	for _, object := range rev.Brief.PaintStudy.Objects {
		for _, suffix := range []string{"-base", "-shade", "-line"} {
			groups[object.ID+suffix] = object
		}
	}
	return groups
}

func (rev Revision) studyStage() Stage {
	stage := Lineart
	for _, layer := range rev.Layers {
		if layer.ReferenceOnly {
			continue
		}
		for _, mark := range layer.Marks {
			switch mark.Stage {
			case Shade:
				return Shade
			case Base:
				stage = Base
			}
		}
	}
	return stage
}

func (rev Revision) validatePaintStudy() error {
	study := rev.Brief.PaintStudy
	if study == nil {
		return nil
	}
	if len(study.Objects) == 0 {
		return fmt.Errorf("E_PAINT_STUDY: declare at least one painting object")
	}
	layers := make(map[string]Layer, len(rev.Layers))
	var order []string
	for _, layer := range rev.Layers {
		if !layer.ReferenceOnly {
			layers[layer.ID] = layer
			order = append(order, layer.ID)
		}
	}
	stage := rev.studyStage()
	regions, names := map[string]bool{}, map[string]bool{}
	var expected []string
	for _, object := range study.Objects {
		if strings.TrimSpace(object.ID) == "" || strings.TrimSpace(object.Name) == "" || names[object.Name] {
			return fmt.Errorf("E_PAINT_STUDY: object %q needs a distinct name", object.ID)
		}
		names[object.Name] = true
		if object.Region != "" {
			if regions[object.Region] || rev.Shapes[object.Region].Path == "" {
				return fmt.Errorf("E_PAINT_STUDY: object %q needs its own closed region", object.ID)
			}
			regions[object.Region] = true
		}
		if stage != Lineart && object.Region != "" {
			id := object.ID + "-base"
			marks := layers[id].Marks
			if len(marks) != 1 || !studyBaseMark(marks[0], object.Region) {
				return fmt.Errorf("E_PAINT_STUDY: layer %q needs one base fill using saved region %q", id, object.Region)
			}
			expected = append(expected, id)
		}
		if id := object.ID + "-shade"; layers[id].ID != "" {
			shade := layers[id].Marks
			if len(shade) == 0 || stage != Shade || object.Region == "" {
				return fmt.Errorf("E_PAINT_STUDY: layer %q needs shaded marks", id)
			}
			for _, mark := range shade {
				if mark.Stage != Shade || mark.Clip != object.Region {
					return fmt.Errorf("E_PAINT_STUDY: shade %q must be clipped to %q", mark.ID, object.Region)
				}
			}
			expected = append(expected, id)
		}
		id := object.ID + "-line"
		lines := layers[id].Marks
		linked := object.Region == "" && len(lines) > 0
		for _, mark := range lines {
			if mark.Stage != Lineart || mark.OverridePath != "" ||
				!(mark.HasUniformStroke() || mark.Pressure != nil || mark.Hatch != nil) {
				return fmt.Errorf("E_PAINT_STUDY: lineart %q requires an editable stroke", mark.ID)
			}
			linked = linked || (object.Region != "" && (mark.Source == object.Region || mark.Clip == object.Region))
		}
		if !linked {
			return fmt.Errorf("E_PAINT_STUDY: line layer %q needs a stroke, using region %q when specified", id, object.Region)
		}
		expected = append(expected, id)
	}
	if !reflect.DeepEqual(order, expected) {
		return fmt.Errorf("E_PAINT_STUDY: arrange layers in declared object order, with each object's base and shade below its lineart; expected %v", expected)
	}
	return nil
}

func studyBaseMark(mark Mark, region string) bool {
	return mark.Stage == Base && mark.Source == region && mark.Path == "" && mark.Clip == "" &&
		mark.OverridePath == "" && mark.Stroke == 0 && mark.Pressure == nil && mark.Hatch == nil && mark.Dry == nil
}

// CheckPaintStudyTransition preserves the source of each new painting pass.
// Geometry and line revisions are still possible through a separate edit.
func CheckPaintStudyTransition(before, after Revision) error {
	if before.Brief.PaintStudy == nil {
		return nil
	}
	from, to := before.studyStage(), after.studyStage()
	if from == to {
		return nil
	}
	if !(from == Lineart && to == Base || from == Base && to == Shade) {
		return fmt.Errorf("E_PAINT_STUDY: use saved lineart, then base color, then shade; restore a saved revision to go back a stage")
	}
	if !maps.Equal(before.Shapes, after.Shapes) {
		return fmt.Errorf("E_PAINT_STUDY: keep saved shapes during the %s pass; revise geometry in a separate edit", to)
	}
	layers := make(map[string]Layer, len(after.Layers))
	for _, layer := range after.Layers {
		layers[layer.ID] = layer
	}
	for _, old := range before.Layers {
		if !reflect.DeepEqual(old, layers[old.ID]) {
			return fmt.Errorf("E_PAINT_STUDY: keep layer %q during the %s pass; revise it in a separate edit", old.ID, to)
		}
	}
	return nil
}
