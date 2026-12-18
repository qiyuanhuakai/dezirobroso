package pilot

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrScopeNotFound = errors.New("drawing object not found")

type Scope struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func ParseScope(value string) (Scope, error) {
	kind, id, ok := strings.Cut(value, ":")
	if !ok || id == "" || (kind != "layer" && kind != "shape" && kind != "mark") {
		return Scope{}, errors.New("E_SCHEMA: scope must be layer:ID, shape:ID or mark:ID")
	}
	return Scope{Kind: kind, ID: id}, nil
}

type ShapeUse struct {
	LayerID  string `json:"layer_id"`
	MarkID   string `json:"mark_id"`
	Geometry bool   `json:"geometry,omitempty"`
	Mask     bool   `json:"mask,omitempty"`
	Occludes bool   `json:"occludes,omitempty"`
}

// ScopedObject summarizes a saved object without including expanded paths or samples.
type ScopedObject struct {
	Scope
	Name          string         `json:"name,omitempty"`
	LayerID       string         `json:"layer_id,omitempty"`
	ReferenceOnly bool           `json:"reference_only,omitempty"`
	Locked        bool           `json:"locked,omitempty"`
	Hidden        bool           `json:"hidden,omitempty"`
	Stage         Stage          `json:"stage,omitempty"`
	Color         string         `json:"color,omitempty"`
	Opacity       *uint16        `json:"opacity_q16,omitempty"`
	StrokeWidth   float32        `json:"stroke_width_px,omitempty"`
	SourceShape   string         `json:"source_shape,omitempty"`
	ClipShape     string         `json:"clip_shape,omitempty"`
	OccludedBy    []string       `json:"occluded_by,omitempty"`
	ManualPath    bool           `json:"manual_override,omitempty"`
	MarkIDs       []string       `json:"mark_ids,omitempty"`
	Uses          []ShapeUse     `json:"shape_uses,omitempty"`
	EditOps       []string       `json:"edit_operations,omitempty"`
	WriteIDs      []string       `json:"required_write_ids,omitempty"`
	Parameters    map[string]any `json:"parameters,omitempty"`

	start, end int
}

func (rev Revision) ScopeObject(scope Scope) (ScopedObject, error) {
	object := ScopedObject{Scope: scope}
	if scope.Kind == "shape" {
		shape, exists := rev.Shapes[scope.ID]
		if !exists {
			return object, fmt.Errorf("E_ID: %w: shape %q", ErrScopeNotFound, scope.ID)
		}
		for _, layer := range rev.Layers {
			for _, mark := range layer.Marks {
				if layer.Locked && (mark.UsesShape(scope.ID) || scope.ID == FringeShape && mark.DependsOnFringe()) {
					object.Locked = true
				}
				if mark.UsesShape(scope.ID) {
					object.Uses = append(object.Uses, ShapeUse{
						LayerID: layer.ID, MarkID: mark.ID, Geometry: mark.Source == scope.ID,
						Mask: mark.Clip == scope.ID, Occludes: slices.Contains(mark.OccludedBy, scope.ID),
					})
				}
			}
		}
		if IsFreeformShape(rev.Shapes, scope.ID) {
			object.EditOps = []string{"set_path", "translate_path", "scale_path"}
			object.WriteIDs = []string{scope.ID}
			for _, use := range object.Uses {
				object.WriteIDs = append(object.WriteIDs, use.MarkID)
			}
		}
		if shape.Rule != "" {
			object.Parameters = map[string]any{"generator": shape.Rule, "length_px": shape.Length}
		}
		if scope.ID == FringeShape && rev.HasFringeBinding() {
			object.EditOps = []string{"edit_path_length"}
			object.WriteIDs = rev.FringeWriteIDs()
		}
		if object.Locked {
			object.EditOps, object.WriteIDs = nil, nil
		}
		return object, nil
	}

	offset := 0
	for _, layer := range rev.Layers {
		if scope.Kind == "layer" && layer.ID == scope.ID {
			object.Name, object.ReferenceOnly = layer.Name, layer.ReferenceOnly
			object.Locked, object.Hidden = layer.Locked, layer.Hidden
			if !layer.ReferenceOnly {
				object.EditOps = []string{"set_layer_lock"}
				object.WriteIDs = []string{layer.ID}
				if !layer.Locked {
					object.EditOps = append(object.EditOps, "add_marks")
				}
			}
			object.start, object.end = offset, offset+len(layer.Marks)
			for _, mark := range layer.Marks {
				object.MarkIDs = append(object.MarkIDs, mark.ID)
			}
			return object, nil
		}
		if scope.Kind == "mark" {
			for i, mark := range layer.Marks {
				if mark.ID == scope.ID {
					object.LayerID, object.ReferenceOnly = layer.ID, layer.ReferenceOnly
					object.Locked = layer.Locked
					object.start, object.end = offset+i, offset+i+1
					object.describeMark(mark)
					if layer.Locked {
						object.EditOps, object.WriteIDs = nil, nil
					}
					return object, nil
				}
			}
		}
		offset += len(layer.Marks)
	}
	return object, fmt.Errorf("E_ID: %w: %s %q", ErrScopeNotFound, scope.Kind, scope.ID)
}

func (object *ScopedObject) describeMark(mark Mark) {
	object.Stage, object.Color = mark.Stage, mark.Color
	object.Opacity = mark.Opacity
	object.SourceShape, object.ClipShape = mark.Source, mark.Clip
	object.OccludedBy = slices.Clone(mark.OccludedBy)
	object.ManualPath = mark.OverridePath != ""
	switch mark.Stage {
	case Base, Lineart, Shade:
		object.EditOps = append(object.EditOps, "set_material_rgb", "set_occlusion", "remove_mark")
	}
	if mark.Dry == nil {
		object.EditOps = append(object.EditOps, "set_opacity")
	}
	if mark.HasUniformStroke() {
		object.StrokeWidth = mark.Stroke
		object.EditOps = append(object.EditOps, "set_stroke_width")
	}
	switch {
	case mark.Pressure != nil:
		p := mark.Pressure
		object.Parameters = map[string]any{
			"brush": p.Brush, "sampling": p.Sampling, "coordinate_space": p.CoordinateSpace,
			"pressure_mode": p.PressureMode, "max_width_px": p.MaxWidth, "sample_count": len(p.Samples),
		}
		if p.Available() && !object.ManualPath {
			object.EditOps = append(object.EditOps, "set_pressure_stroke")
		}
	case mark.Hatch != nil:
		h := mark.Hatch
		object.Parameters = map[string]any{
			"generator": h.Generator, "coordinate_space": h.CoordinateSpace,
			"subdivisions": h.Subdivisions, "line_width_px": h.LineWidth,
		}
		if h.Band != nil {
			object.Parameters["band"] = *h.Band
			object.Parameters["guide_region"] = mark.Clip
		} else {
			object.Parameters["guide_point_count"] = len(h.Guide)
			object.Parameters["base_spacing_px"] = h.BaseSpacing
			object.Parameters["angle_degrees"] = h.Angle
			object.Parameters["line_length_px"] = h.LineLength
		}
		if h.Available() && !object.ManualPath {
			object.EditOps = append(object.EditOps, "set_hatch")
		}
	case mark.Dry != nil:
		d := mark.Dry
		object.Parameters = map[string]any{
			"generator": d.Generator, "random_algorithm": d.Random, "coordinate_space": d.CoordinateSpace,
			"seed": d.Seed, "random_epoch": d.Epoch, "center_count": len(d.Centers),
			"grains_per_stamp": d.GrainsPerStamp, "grain_diameter_px": d.Diameter, "opacity_q16": d.Opacity,
		}
		if d.FiberAxis != "" {
			object.Parameters["fiber_axis"] = d.FiberAxis
		}
		if d.FiberAngle != nil {
			object.Parameters["fiber_angle_degrees"] = *d.FiberAngle
		}
		if d.FiberAspect != 0 {
			object.Parameters["fiber_aspect_ratio"] = d.FiberAspect
		}
		if d.Available() && !object.ManualPath {
			object.EditOps = append(object.EditOps, "set_dry_brush", "reseed")
		}
	default:
		if mark.Source == "" && !object.ManualPath {
			object.EditOps = append(object.EditOps, "set_path", "translate_path", "scale_path")
		}
	}
	if len(object.EditOps) > 0 {
		object.WriteIDs = []string{object.ID}
	}
}
