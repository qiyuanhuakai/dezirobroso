package pilot

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrMotionMapping = errors.New("E_MOTION_MAPPING")

// MotionPart maps drawing operations to a single independently moving texture.
// MotionParts are saved in their intended bottom-to-top order.
type MotionPart struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	ExportEnabled bool        `json:"export_enabled"`
	Marks         []string    `json:"mark_ids"`
	InternalClips []string    `json:"internal_clips,omitempty"`
	Clip          *MotionClip `json:"dynamic_clip,omitempty"`
}

type MotionClip struct {
	TargetPartID string `json:"target_part_id"`
	ShapeID      string `json:"shape_id"`
}

type motionDrawing struct {
	part    MotionPart
	indices []int
}

type motionLayout struct {
	drawings   []motionDrawing
	disabled   []string
	unassigned []string
	layerCount int
}

type MotionCoverage struct {
	EnabledPartCount int                   `json:"enabled_part_count"`
	DisabledParts    []string              `json:"disabled_part_ids"`
	Unassigned       []string              `json:"unassigned_mark_ids"`
	Layers           []MotionLayerCoverage `json:"layers"`
}

type MotionLayerCoverage struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	ReferenceOnly bool                 `json:"reference_only,omitempty"`
	MarkCount     int                  `json:"mark_count"`
	Exported      int                  `json:"exported_mark_count"`
	Unassigned    []string             `json:"unassigned_mark_ids,omitempty"`
	Disabled      []DisabledMotionMark `json:"disabled_marks,omitempty"`
}

type DisabledMotionMark struct {
	MarkID   string `json:"mark_id"`
	PartID   string `json:"part_id"`
	PartName string `json:"part_name"`
}

// InspectMotionCoverage describes omission using the same layout as INP export.
func (rev Revision) InspectMotionCoverage() (MotionCoverage, error) {
	layout, err := rev.resolveMotion()
	if err != nil {
		return MotionCoverage{}, err
	}
	report := MotionCoverage{
		EnabledPartCount: len(layout.drawings),
		DisabledParts:    append([]string{}, layout.disabled...),
		Unassigned:       append([]string{}, layout.unassigned...),
		Layers:           make([]MotionLayerCoverage, 0, len(rev.Layers)),
	}
	unassigned := make(map[string]bool, len(layout.unassigned))
	for _, id := range layout.unassigned {
		unassigned[id] = true
	}
	disabled := make(map[string]DisabledMotionMark)
	for _, part := range rev.MotionParts {
		if !part.ExportEnabled {
			for _, id := range part.Marks {
				disabled[id] = DisabledMotionMark{MarkID: id, PartID: part.ID, PartName: part.Name}
			}
		}
	}
	for _, layer := range rev.Layers {
		layerReport := MotionLayerCoverage{ID: layer.ID, Name: layer.Name, ReferenceOnly: layer.ReferenceOnly, MarkCount: len(layer.Marks)}
		if !layer.ReferenceOnly {
			for _, mark := range layer.Marks {
				if unassigned[mark.ID] {
					layerReport.Unassigned = append(layerReport.Unassigned, mark.ID)
				} else if omission, ok := disabled[mark.ID]; ok {
					layerReport.Disabled = append(layerReport.Disabled, omission)
				} else {
					layerReport.Exported++
				}
			}
		}
		report.Layers = append(report.Layers, layerReport)
	}
	return report, nil
}

func (rev Revision) resolveMotion() (motionLayout, error) {
	type input struct {
		mark      Mark
		index     int
		reference bool
	}
	available := make(map[string]input)
	var result motionLayout
	var markOrder []string
	for _, layer := range rev.Layers {
		if !layer.ReferenceOnly {
			result.layerCount++
		}
		for _, mark := range layer.Marks {
			available[mark.ID] = input{mark, len(markOrder), layer.ReferenceOnly}
			markOrder = append(markOrder, mark.ID)
		}
	}

	names, owners := make(map[string]bool), make(map[string]string)
	parts := make(map[string]MotionPart)
	for _, part := range rev.MotionParts {
		if !validMotionID(part.ID) || parts[part.ID].ID != "" {
			return result, motionError(part.ID, "needs a unique lowercase UUID")
		}
		var target MotionPart
		if part.Clip != nil {
			target = parts[part.Clip.TargetPartID]
		}
		parts[part.ID] = part
		if part.ExportEnabled && (strings.TrimSpace(part.Name) == "" || strings.ContainsRune(part.Name, 0) || names[part.Name]) {
			return result, motionError(part.ID, "needs a nonempty, unique export name")
		}
		if part.ExportEnabled && len(part.Marks) == 0 {
			return result, motionError(part.ID, "needs at least one drawing operation")
		}
		for _, id := range part.InternalClips {
			if rev.Shapes[id].Path == "" {
				return result, motionError(part.ID, "internal mask %q is missing", id)
			}
		}
		if part.ExportEnabled {
			names[part.Name] = true
			if part.Clip != nil {
				if !target.ExportEnabled || target.Clip != nil || rev.Shapes[part.Clip.ShapeID].Path == "" {
					return result, motionError(part.ID, "dynamic mask needs an earlier, enabled, independently rendered target and a shape")
				}
				var targetFill bool
				for _, id := range target.Marks {
					mark := available[id].mark
					shapeID := part.Clip.ShapeID
					isFill := mark.Source == shapeID && mark.Clip == "" && len(mark.OccludedBy) == 0 &&
						mark.Stroke == 0 && mark.OverridePath == ""
					if !isFill && mark.Clip != shapeID {
						return result, motionError(part.ID, "target paint %q can extend outside the dynamic shape", id)
					}
					targetFill = targetFill || isFill
				}
				if !targetFill {
					return result, motionError(part.ID, "target needs a full fill of the dynamic mask shape")
				}
			}
		}

		drawing := motionDrawing{part: part}
		for _, id := range part.Marks {
			item, ok := available[id]
			if !ok || owners[id] != "" || (part.ExportEnabled && item.reference) {
				return result, motionError(part.ID, "drawing %q is unknown, already assigned or reference-only", id)
			}
			owners[id] = part.ID
			if part.ExportEnabled {
				if part.Clip != nil {
					if item.mark.Clip != part.Clip.ShapeID {
						return result, motionError(part.ID, "drawing %q does not use the declared dynamic shape", id)
					}
				} else if item.mark.Clip != "" && !slices.Contains(part.InternalClips, item.mark.Clip) {
					return result, motionError(part.ID, "drawing %q has an undeclared mask %q", id, item.mark.Clip)
				}
				drawing.indices = append(drawing.indices, item.index)
			}
		}
		if part.ExportEnabled {
			slices.Sort(drawing.indices)
			result.drawings = append(result.drawings, drawing)
		} else {
			result.disabled = append(result.disabled, part.ID)
		}
	}
	for _, id := range markOrder {
		if owners[id] == "" && !available[id].reference {
			result.unassigned = append(result.unassigned, id)
		}
	}
	return result, nil
}

func validMotionID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, ch := range id {
		switch i {
		case 8, 13, 18, 23:
			if ch != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdef", ch) {
				return false
			}
		}
	}
	return strings.Trim(id, "0-") != ""
}

func motionError(id, message string, args ...any) error {
	return fmt.Errorf("%w: part %q: %s", ErrMotionMapping, id, fmt.Sprintf(message, args...))
}
