package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"dezirobroso/internal/pilot"
)

const protocolVersion = "0.1"
const MaxProposalBytes = 768 << 20
const RigMappingID = "inochi-rig"
const MotionMappingID = "motion-parts"
const MaxRequestOperations = 256
const MaxDeclaredWriteIDs = 1024

type EditOperation struct {
	Op            string                `json:"op"`
	PartID        string                `json:"part_id"`
	Slot          string                `json:"slot,omitempty"`
	RGB           []int                 `json:"rgb,omitempty"`
	StrokeWidth   *float32              `json:"stroke_width_px,omitempty"`
	Opacity       *uint16               `json:"opacity_q16,omitempty"`
	Generator     string                `json:"generator,omitempty"`
	Mode          string                `json:"mode,omitempty"`
	Factor        *float64              `json:"factor,omitempty"`
	Path           *PathEdit             `json:"path,omitempty"`
	Primitive      *pilot.PrimitiveShape `json:"primitive,omitempty"`
	Translation    *PathTranslation      `json:"translation,omitempty"`
	Scaling        *PathScaling          `json:"scaling,omitempty"`
	Rotation       *PathRotation         `json:"rotation,omitempty"`
	Flip           *PathFlip             `json:"flip,omitempty"`
	Offset         *PathOffset           `json:"offset,omitempty"`
	Duplicate      *DuplicateMark        `json:"duplicate,omitempty"`
	DuplicateLayer *DuplicateLayer       `json:"duplicate_layer,omitempty"`
	Name           *string               `json:"name,omitempty"`
	Hidden         *bool                 `json:"hidden,omitempty"`
	AfterLayerID   *string               `json:"after_layer_id,omitempty"`
	TargetLayerID string                `json:"target_layer_id,omitempty"`
	AfterMarkID   *string               `json:"after_mark_id,omitempty"`
	Gradient      OptionalGradient      `json:"gradient,omitzero"`
	BlendMode     *string               `json:"blend_mode,omitempty"`
	BlurRadius    *float32              `json:"blur_radius_px,omitempty"`
	Texture       OptionalTexture       `json:"texture,omitzero"`
	LayerStyle    *LayerStyleEdit       `json:"layer_style,omitempty"`
	Layer         *LayerAddition        `json:"layer,omitempty"`
	Marks         []pilot.Mark          `json:"marks,omitempty"`
	Locked        *bool                 `json:"locked,omitempty"`
	Variant       *LayerVariant         `json:"variant,omitempty"`
	Pressure      *pilot.PressureStroke `json:"pressure_stroke,omitempty"`
	Hatch         *pilot.Hatch          `json:"hatch,omitempty"`
	OccludedBy    *[]string             `json:"occluded_by,omitempty"`
	Dry           *pilot.DryBrush       `json:"dry_brush,omitempty"`
	ExpectedEpoch *uint32               `json:"expected_epoch,omitempty"`
	NewEpoch      *uint32               `json:"new_epoch,omitempty"`
	Rig           *pilot.InochiRig      `json:"inochi_rig,omitempty"`
	PresetID      string                `json:"preset_id,omitempty"`
	RigPreset     *pilot.InochiRigPreset `json:"rig_preset,omitempty"`
	MotionParts    *[]pilot.MotionPart   `json:"motion_parts,omitempty"`
	Transform      *LayerTransform       `json:"transform,omitempty"`
	Boolean        *BooleanOpSpec        `json:"boolean,omitempty"`
	Group          *pilot.LayerGroup     `json:"group,omitempty"`
	GroupStyle     *GroupStyleEdit       `json:"group_style,omitempty"`
	GroupID        *string               `json:"group_id,omitempty"`
	Target         string                `json:"target,omitempty"`
	ColorAdjust         OptionalColorAdjust     `json:"color_adjust,omitzero"`
	Effects             OptionalEffects         `json:"effects,omitzero"`
	Symbol              *pilot.Symbol           `json:"symbol,omitempty"`
	FloodFill           *pilot.FloodFillOptions `json:"flood_fill,omitempty"`
	LayerID             string                  `json:"layer_id,omitempty"`
	FillMark            *pilot.Mark             `json:"fill_mark,omitempty"`
	ExpandStroke        *ExpandStrokeSpec       `json:"expand_stroke,omitempty"`
	Warp                *pilot.WarpSpec         `json:"warp,omitempty"`
	Destructive         bool                    `json:"destructive,omitempty"`
	ClearWarp           bool                    `json:"clear_warp,omitempty"`
	Symmetry            *pilot.SymmetrySpec     `json:"symmetry,omitempty"`
	TargetLayerName     string                    `json:"target_layer_name,omitempty"`
	ClearSourceSymmetry bool                      `json:"clear_source_symmetry,omitempty"`
	LineartTint         OptionalLineartTint       `json:"lineart_tint,omitzero"`
	Perspective         *pilot.PerspectiveSpec    `json:"perspective,omitempty"`
	ClearPerspective    bool                      `json:"clear_perspective,omitempty"`
	PlaneProjection     *pilot.PlaneProjectionSpec `json:"plane_projection,omitempty"`
	GridLayerID         string                    `json:"grid_layer_id,omitempty"`
	GridLayerName       string                    `json:"grid_layer_name,omitempty"`
	SourceShape         string                    `json:"source_shape,omitempty"`
	RadiusPx            *float64                  `json:"radius_px,omitempty"`
	TolerancePx         *float64                  `json:"tolerance_px,omitempty"`
	Iterations          *int                      `json:"iterations,omitempty"`
	PathBlend           *pilot.PathBlendSpec      `json:"path_blend,omitempty"`
	CanvasWidth         int                       `json:"width,omitempty"`
	CanvasHeight        int                       `json:"height,omitempty"`
	Anchor              string                    `json:"anchor,omitempty"`
	OffsetX             *float64                  `json:"offset_x,omitempty"`
	OffsetY             *float64                  `json:"offset_y,omitempty"`
}

type PathEdit struct {
	Target string `json:"target"`
	Value  string `json:"value"`
}

type PathTranslation struct {
	Target string  `json:"target"`
	DX     float32 `json:"dx_px"`
	DY     float32 `json:"dy_px"`
}

type PathScaling struct {
	Target  string  `json:"target"`
	OriginX float32 `json:"origin_x_px"`
	OriginY float32 `json:"origin_y_px"`
	ScaleX  float32 `json:"scale_x"`
	ScaleY  float32 `json:"scale_y"`
}

type PathRotation struct {
	Target  string  `json:"target"`
	OriginX float32 `json:"origin_x_px"`
	OriginY float32 `json:"origin_y_px"`
	Angle   float64 `json:"angle_degrees"`
}

type PathFlip struct {
	Target  string  `json:"target"`
	Axis    string  `json:"axis"`
	OriginX float32 `json:"origin_x_px"`
	OriginY float32 `json:"origin_y_px"`
}

type PathOffset struct {
	Target string  `json:"target"`
	Delta  float64 `json:"delta_px"`
	Join   string  `json:"join,omitempty"`
}

type DuplicateMark struct {
	NewID         string   `json:"new_id"`
	TargetLayerID string   `json:"target_layer_id,omitempty"`
	AfterMarkID   *string  `json:"after_mark_id,omitempty"`
	DX            float32  `json:"dx_px,omitempty"`
	DY            float32  `json:"dy_px,omitempty"`
	FlipAxis      string   `json:"flip_axis,omitempty"`
	OriginX       *float32 `json:"origin_x_px,omitempty"`
	OriginY       *float32 `json:"origin_y_px,omitempty"`
}

type DuplicateLayer struct {
	NewID        string   `json:"new_id"`
	Name         string   `json:"name"`
	AfterLayerID *string  `json:"after_layer_id,omitempty"`
	IDPrefix     string   `json:"id_prefix,omitempty"`
	DX           float32  `json:"dx_px,omitempty"`
	DY           float32  `json:"dy_px,omitempty"`
	FlipAxis     string   `json:"flip_axis,omitempty"`
	OriginX      *float32 `json:"origin_x_px,omitempty"`
	OriginY      *float32 `json:"origin_y_px,omitempty"`
}

// OptionalGradient preserves explicit JSON null (to clear a gradient) vs omission
// across proposal JSON round-trips.
type OptionalGradient struct {
	Set   bool
	Value *pilot.Gradient
}

func (o OptionalGradient) IsZero() bool { return !o.Set }

func (o *OptionalGradient) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var g pilot.Gradient
	if err := json.Unmarshal(data, &g); err != nil {
		return err
	}
	o.Value = &g
	return nil
}

func (o OptionalGradient) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// OptionalTexture preserves explicit JSON null (to clear a texture) vs omission
// across proposal JSON round-trips.
type OptionalTexture struct {
	Set   bool
	Value *pilot.TextureOverlay
}

func (o OptionalTexture) IsZero() bool { return !o.Set }

func (o *OptionalTexture) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var tex pilot.TextureOverlay
	if err := json.Unmarshal(data, &tex); err != nil {
		return err
	}
	o.Value = &tex
	return nil
}

func (o OptionalTexture) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

type LayerStyleEdit struct {
	BlendMode   *string             `json:"blend_mode,omitempty"`
	Opacity     *uint16             `json:"opacity_q16,omitempty"`
	BlurRadius  *float32            `json:"blur_radius_px,omitempty"`
	ClipToBelow *bool               `json:"clip_to_below,omitempty"`
	Texture     OptionalTexture     `json:"texture,omitzero"`
	Group       *string             `json:"group,omitempty"`
	ColorSpace  *string             `json:"color_space,omitempty"`
	ColorAdjust OptionalColorAdjust `json:"color_adjust,omitzero"`
	Effects     OptionalEffects     `json:"effects,omitzero"`
	Mask        OptionalMask        `json:"mask,omitzero"`
	LineartTint OptionalLineartTint `json:"lineart_tint,omitzero"`
	Symmetry    OptionalSymmetry    `json:"symmetry,omitzero"`
	Warp        OptionalWarp        `json:"warp,omitzero"`
}

type LayerAddition struct {
	Name         string                 `json:"name"`
	AfterLayerID string                 `json:"after_layer_id"`
	Locked       bool                   `json:"locked,omitempty"`
	Hidden       bool                   `json:"hidden,omitempty"`
	Alternate    bool                   `json:"alternate,omitempty"`
	VariantGroup string                 `json:"variant_group,omitempty"`
	VariantName  string                 `json:"variant_name,omitempty"`
	BlendMode    string                 `json:"blend_mode,omitempty"`
	Opacity      *uint16                `json:"opacity_q16,omitempty"`
	BlurRadius   float32                `json:"blur_radius_px,omitempty"`
	ClipToBelow  bool                   `json:"clip_to_below,omitempty"`
	Texture      *pilot.TextureOverlay  `json:"texture,omitempty"`
	Group        string                 `json:"group,omitempty"`
	ColorSpace   string                 `json:"color_space,omitempty"`
	ColorAdjust  *pilot.ColorAdjust     `json:"color_adjust,omitempty"`
	Effects      []pilot.LayerEffect    `json:"effects,omitempty"`
	Mask         *pilot.AlphaMask       `json:"mask,omitempty"`
	LineartTint  *pilot.LineartTintSpec `json:"lineart_tint,omitempty"`
	Symmetry     *pilot.SymmetrySpec    `json:"symmetry,omitempty"`
	Warp         *pilot.WarpSpec        `json:"warp,omitempty"`
	Marks        []pilot.Mark           `json:"marks"`
}

type LayerVariant struct {
	Alternate    bool   `json:"alternate,omitempty"`
	VariantGroup string `json:"variant_group,omitempty"`
	VariantName  string `json:"variant_name,omitempty"`
}

type Request struct {
	ProtocolVersion string          `json:"protocol_version"`
	RequestID       string          `json:"request_id"`
	ProjectID       string          `json:"project_id"`
	BaseRevision    int             `json:"base_revision"`
	AllowedWriteIDs []string        `json:"allowed_write_ids"`
	Ops             []EditOperation `json:"ops"`
	PixelGuard      *PixelGuard     `json:"pixel_guard,omitempty"`
}

type Proposal struct {
	Version         int               `json:"version"`
	Request         Request           `json:"request"`
	Base            RevisionRef       `json:"base"`
	RequestDigest   string            `json:"request_digest"`
	CandidateDigest string            `json:"candidate_digest"`
	ChangedIDs      []string          `json:"actual_write_ids"`
	Candidate       pilot.Revision    `json:"candidate"`
	PixelGuard      *PixelGuardReport `json:"pixel_guard,omitempty"`
}

type Receipt struct {
	RequestID       string            `json:"request_id"`
	RequestDigest   string            `json:"request_digest"`
	CandidateDigest string            `json:"candidate_digest"`
	Revision        int               `json:"revision"`
	ChangedIDs      []string          `json:"actual_write_ids"`
	IRDigest        string            `json:"ir_digest"`
	PixelGuard      *PixelGuardReport `json:"pixel_guard,omitempty"`
}

func ReadRequest(r io.Reader) (Request, error) {
	var req Request
	data, err := readLimit(r, 64<<20)
	if err != nil {
		return req, err
	}
	if err := decode(data, &req); err != nil {
		return req, protocolError(err)
	}
	return req, nil
}

func (r *Request) UnmarshalJSON(data []byte) error {
	keys := []string{"protocol_version", "request_id", "project_id", "base_revision", "allowed_write_ids", "ops"}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if guard, present := fields["pixel_guard"]; present {
		if string(guard) == "null" {
			return errors.New("pixel_guard must be an object")
		}
		keys = append(keys, "pixel_guard")
	}
	if err := requireObjectFields(fields, keys...); err != nil {
		return err
	}
	var ops []json.RawMessage
	if err := json.Unmarshal(fields["ops"], &ops); err != nil {
		return err
	}
	for _, raw := range ops {
		var tag struct {
			Op string `json:"op"`
		}
		if err := json.Unmarshal(raw, &tag); err != nil {
			return err
		}
		switch tag.Op {
		case "":
			return errors.New("missing operation type")
		case "edit_path_length":
			if _, err := objectFields(raw, "op", "part_id", "generator", "mode", "factor"); err != nil {
				return err
			}
			continue
		case "set_stroke_width":
			if _, err := objectFields(raw, "op", "part_id", "stroke_width_px"); err != nil {
				return err
			}
			continue
		case "set_opacity":
			if _, err := objectFields(raw, "op", "part_id", "opacity_q16"); err != nil {
				return err
			}
			continue
		case "set_occlusion":
			if _, err := objectFields(raw, "op", "part_id", "occluded_by"); err != nil {
				return err
			}
			continue
		case "set_layer_lock":
			if _, err := objectFields(raw, "op", "part_id", "locked"); err != nil {
				return err
			}
			continue
		case "set_layer_variant":
			fields, err := objectFields(raw, "op", "part_id", "variant")
			if err != nil {
				return err
			}
			if err := variantFields(fields["variant"]); err != nil {
				return err
			}
			continue
		case "remove_layer", "remove_mark", "remove_shape":
			if _, err := objectFields(raw, "op", "part_id"); err != nil {
				return err
			}
			continue
		case "translate_path":
			fields, err := objectFields(raw, "op", "part_id", "translation")
			if err != nil {
				return err
			}
			offset, err := objectFields(fields["translation"], "target", "dx_px", "dy_px")
			if err != nil {
				return err
			}
			if string(offset["dx_px"]) == "null" || string(offset["dy_px"]) == "null" {
				return errors.New("path offsets must be numeric")
			}
			continue
		case "scale_path":
			fields, err := objectFields(raw, "op", "part_id", "scaling")
			if err != nil {
				return err
			}
			keys := []string{"origin_x_px", "origin_y_px", "scale_x", "scale_y"}
			scaling, err := objectFields(fields["scaling"], append([]string{"target"}, keys...)...)
			if err != nil {
				return err
			}
			for _, key := range keys {
				if string(scaling[key]) == "null" {
					return fmt.Errorf("%s must be numeric", key)
				}
			}
			continue
		case "rotate_path":
			fields, err := objectFields(raw, "op", "part_id", "rotation")
			if err != nil {
				return err
			}
			keys := []string{"origin_x_px", "origin_y_px", "angle_degrees"}
			rot, err := objectFields(fields["rotation"], append([]string{"target"}, keys...)...)
			if err != nil {
				return err
			}
			for _, key := range keys {
				if string(rot[key]) == "null" {
					return fmt.Errorf("%s must be numeric", key)
				}
			}
			continue
		case "flip_path":
			fields, err := objectFields(raw, "op", "part_id", "flip")
			if err != nil {
				return err
			}
			fl, err := objectFields(fields["flip"], "target", "axis", "origin_x_px", "origin_y_px")
			if err != nil {
				return err
			}
			for _, key := range []string{"target", "axis", "origin_x_px", "origin_y_px"} {
				if string(fl[key]) == "null" {
					return fmt.Errorf("flip %s cannot be null", key)
				}
			}
			continue
		case "offset_path":
			fields, err := objectFields(raw, "op", "part_id", "offset")
			if err != nil {
				return err
			}
			if err := offsetFields(fields["offset"]); err != nil {
				return err
			}
			continue
		case "duplicate_mark":
			fields, err := objectFields(raw, "op", "part_id", "duplicate")
			if err != nil {
				return err
			}
			if err := duplicateMarkFields(fields["duplicate"]); err != nil {
				return err
			}
			continue
		case "duplicate_layer":
			fields, err := objectFields(raw, "op", "part_id", "duplicate_layer")
			if err != nil {
				return err
			}
			if err := duplicateLayerFields(fields["duplicate_layer"]); err != nil {
				return err
			}
			continue
		case "rename_layer":
			fields, err := objectFields(raw, "op", "part_id", "name")
			if err != nil {
				return err
			}
			if string(fields["name"]) == "null" {
				return errors.New("name must be a string")
			}
			continue
		case "set_layer_hidden":
			fields, err := objectFields(raw, "op", "part_id", "hidden")
			if err != nil {
				return err
			}
			if string(fields["hidden"]) != "true" && string(fields["hidden"]) != "false" {
				return errors.New("hidden must be a boolean")
			}
			continue
		case "reorder_layer":
			fields, err := objectFields(raw, "op", "part_id", "after_layer_id")
			if err != nil {
				return err
			}
			if string(fields["after_layer_id"]) == "null" {
				return errors.New("after_layer_id must be a string")
			}
			continue
		case "reorder_mark":
			fields, err := objectFields(raw, "op", "part_id", "target_layer_id", "after_mark_id")
			if err != nil {
				return err
			}
			if string(fields["target_layer_id"]) == "null" || string(fields["after_mark_id"]) == "null" {
				return errors.New("target_layer_id and after_mark_id must be strings")
			}
			continue
		case "set_gradient":
			fields, err := objectFields(raw, "op", "part_id", "gradient")
			if err != nil {
				return err
			}
			if string(fields["gradient"]) != "null" {
				if err := gradientFields(fields["gradient"]); err != nil {
					return err
				}
			}
			continue
		case "set_blend_mode":
			fields, err := objectFields(raw, "op", "part_id", "blend_mode")
			if err != nil {
				return err
			}
			if string(fields["blend_mode"]) == "null" {
				return errors.New("blend_mode must be a string")
			}
			continue
		case "set_blur":
			fields, err := objectFields(raw, "op", "part_id", "blur_radius_px")
			if err != nil {
				return err
			}
			if string(fields["blur_radius_px"]) == "null" {
				return errors.New("blur_radius_px must be numeric")
			}
			continue
		case "set_texture":
			fields, err := objectFields(raw, "op", "part_id", "texture")
			if err != nil {
				return err
			}
			if string(fields["texture"]) != "null" {
				if err := textureFields(fields["texture"]); err != nil {
					return err
				}
			}
			continue
		case "set_layer_style":
			fields, err := objectFields(raw, "op", "part_id", "layer_style")
			if err != nil {
				return err
			}
			if err := layerStyleFields(fields["layer_style"]); err != nil {
				return err
			}
			continue
		case "set_palette_color":
			fields, err := objectFields(raw, "op", "part_id", "rgb")
			if err != nil {
				return err
			}
			var rgb []*int
			if err := json.Unmarshal(fields["rgb"], &rgb); err != nil {
				return err
			}
			for _, channel := range rgb {
				if channel == nil {
					return errors.New("RGB channels must be integers")
				}
			}
			continue
		case "reseed":
			if _, err := objectFields(raw, "op", "part_id", "expected_epoch", "new_epoch"); err != nil {
				return err
			}
			continue
		case "set_inochi_rig", "clear_inochi_rig":
			keys := []string{"op", "part_id"}
			if tag.Op == "set_inochi_rig" {
				keys = append(keys, "inochi_rig")
			}
			fields, err := objectFields(raw, keys...)
			if err != nil {
				return err
			}
			if tag.Op == "set_inochi_rig" {
				if _, err = pilot.ReadInochiRig(bytes.NewReader(fields["inochi_rig"])); err != nil {
					return err
				}
			}
			continue
		case "set_rig_preset", "remove_rig_preset":
			keys := []string{"op", "part_id", "preset_id"}
			if tag.Op == "set_rig_preset" {
				keys = append(keys, "rig_preset")
			}
			fields, err := objectFields(raw, keys...)
			if err != nil {
				return err
			}
			if tag.Op == "set_rig_preset" {
				if _, err = pilot.ReadInochiRigPreset(bytes.NewReader(fields["rig_preset"])); err != nil {
					return err
				}
			}
			continue
		case "set_motion_parts":
			if err := motionOperationFields(raw); err != nil {
				return err
			}
			continue
		case "set_path", "add_shape", "add_layer", "add_marks", "set_pressure_stroke", "set_hatch", "set_dry_brush":
			if err := geometryOperationFields(raw, tag.Op); err != nil {
				return err
			}
			continue
		case "transform_layer", "boolean_path", "add_group", "remove_group", "set_group_style",
			"set_layer_group", "set_color_adjust", "set_effects", "add_symbol", "remove_symbol":
			if err := validateV0415RequestFields(raw, tag.Op); err != nil {
				return err
			}
			continue
		case "flood_fill", "expand_stroke", "warp_layer", "split_symmetry", "set_lineart_tint":
			if err := validateV0425RequestFields(raw, tag.Op); err != nil {
				return err
			}
			continue
		case "project_perspective", "fillet_path", "smooth_path", "blend_paths", "resize_canvas":
			if err := validateV0437RequestFields(raw, tag.Op); err != nil {
				return err
			}
			continue
		case "set_material_rgb":
		default:
			return fmt.Errorf("E_UNSUPPORTED_OPERATION: %s", tag.Op)
		}
		op, err := objectFields(raw, "op", "part_id", "slot", "rgb")
		if err != nil {
			return err
		}
		var rgb []*int
		if err := json.Unmarshal(op["rgb"], &rgb); err != nil {
			return err
		}
		for _, channel := range rgb {
			if channel == nil {
				return errors.New("RGB channels must be integers")
			}
		}
	}
	type wire Request
	var parsed wire
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*r = Request(parsed)
	return r.validate()
}

func motionOperationFields(data []byte) error {
	fields, err := objectFields(data, "op", "part_id", "motion_parts")
	if err != nil {
		return err
	}
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(fields["motion_parts"], &parts); err != nil {
		return err
	}
	if parts == nil {
		return errors.New("motion_parts must be an array")
	}
	for _, part := range parts {
		for _, required := range []string{"id", "name", "export_enabled", "mark_ids"} {
			if value := part[required]; value == nil || string(value) == "null" {
				return fmt.Errorf("motion part needs explicit %q", required)
			}
		}
		for key, value := range part {
			switch key {
			case "id", "name", "export_enabled", "mark_ids", "internal_clips":
			case "dynamic_clip":
				if _, err := objectFields(value, "target_part_id", "shape_id"); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unexpected motion part field %q", key)
			}
		}
	}
	return nil
}

func geometryOperationFields(raw []byte, op string) error {
	if op == "set_dry_brush" {
		fields, err := objectFields(raw, "op", "part_id", "dry_brush")
		if err != nil {
			return err
		}
		return dryBrushFields(fields["dry_brush"])
	}
	if op == "set_hatch" {
		fields, err := objectFields(raw, "op", "part_id", "hatch")
		if err != nil {
			return err
		}
		return hatchFields(fields["hatch"])
	}
	if op == "set_pressure_stroke" {
		fields, err := objectFields(raw, "op", "part_id", "pressure_stroke")
		if err != nil {
			return err
		}
		return pressureFields(fields["pressure_stroke"])
	}
	if op == "set_path" {
		fields, err := objectFields(raw, "op", "part_id", "path")
		if err != nil {
			return err
		}
		_, err = objectFields(fields["path"], "target", "value")
		return err
	}
	if op == "add_shape" {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		if _, hasPrim := fields["primitive"]; hasPrim {
			if err := requireObjectFields(fields, "op", "part_id", "primitive"); err != nil {
				return err
			}
			return primitiveFields(fields["primitive"])
		}
		if err := requireObjectFields(fields, "op", "part_id", "path"); err != nil {
			return err
		}
		_, err := objectFields(fields["path"], "target", "value")
		return err
	}
	if op == "add_marks" {
		fields, err := objectFields(raw, "op", "part_id", "marks")
		if err != nil {
			return err
		}
		return markFields(fields["marks"])
	}
	fields, err := objectFields(raw, "op", "part_id", "layer")
	if err != nil {
		return err
	}
	var layer map[string]json.RawMessage
	if err := json.Unmarshal(fields["layer"], &layer); err != nil {
		return err
	}
	keys := []string{"name", "after_layer_id", "marks"}
	if locked, present := layer["locked"]; present {
		if string(locked) != "true" && string(locked) != "false" {
			return errors.New("layer locked must be a boolean")
		}
		keys = append(keys, "locked")
	}
	if hidden, present := layer["hidden"]; present {
		if string(hidden) != "true" && string(hidden) != "false" {
			return errors.New("layer hidden must be a boolean")
		}
		keys = append(keys, "hidden")
	}
	if alt, present := layer["alternate"]; present {
		if string(alt) != "true" && string(alt) != "false" {
			return errors.New("layer alternate must be a boolean")
		}
		keys = append(keys, "alternate")
	}
	for _, vk := range []string{"variant_group", "variant_name", "blend_mode"} {
		if v, present := layer[vk]; present {
			if string(v) == "null" {
				return fmt.Errorf("%s must be a string", vk)
			}
			keys = append(keys, vk)
		}
	}
	if opQ16, present := layer["opacity_q16"]; present {
		if string(opQ16) == "null" {
			return errors.New("opacity_q16 must be an integer")
		}
		keys = append(keys, "opacity_q16")
	}
	if blur, present := layer["blur_radius_px"]; present {
		if string(blur) == "null" {
			return errors.New("blur_radius_px must be numeric")
		}
		keys = append(keys, "blur_radius_px")
	}
	if clip, present := layer["clip_to_below"]; present {
		if string(clip) != "true" && string(clip) != "false" {
			return errors.New("clip_to_below must be a boolean")
		}
		keys = append(keys, "clip_to_below")
	}
	if tex, present := layer["texture"]; present {
		if err := textureFields(tex); err != nil {
			return err
		}
		keys = append(keys, "texture")
	}
	for _, opt := range []string{"group", "color_space"} {
		if v, present := layer[opt]; present {
			if string(v) == "null" {
				return fmt.Errorf("%s must be a string", opt)
			}
			keys = append(keys, opt)
		}
	}
	for _, opt := range []string{"color_adjust", "effects", "mask", "lineart_tint", "symmetry", "warp"} {
		if _, present := layer[opt]; present {
			keys = append(keys, opt)
		}
	}
	if err := requireObjectFields(layer, keys...); err != nil {
		return err
	}
	if string(layer["after_layer_id"]) == "null" {
		return errors.New("after_layer_id must be a string")
	}
	return markFields(layer["marks"])
}

func gradientFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("gradient must be an object")
	}
	for key, val := range fields {
		switch key {
		case "kind", "start", "end", "radius", "stops", "angle_degrees", "points", "color_space", "along_stroke":
			if string(val) == "null" {
				return fmt.Errorf("gradient %s cannot be null", key)
			}
		default:
			return fmt.Errorf("unexpected gradient field %q", key)
		}
	}
	var kind string
	_ = json.Unmarshal(fields["kind"], &kind)
	if kind == "" {
		return errors.New("gradient requires kind")
	}
	if kind == pilot.GradientMesh {
		if fields["points"] == nil {
			return errors.New("mesh gradient requires points")
		}
		return nil
	}
	if fields["start"] == nil || fields["stops"] == nil {
		return errors.New("gradient requires kind, start, and stops")
	}
	var stops []map[string]json.RawMessage
	if err := json.Unmarshal(fields["stops"], &stops); err != nil {
		return err
	}
	for _, stop := range stops {
		for key, val := range stop {
			switch key {
			case "offset", "color", "opacity_q16":
				if string(val) == "null" {
					return fmt.Errorf("gradient stop %s cannot be null", key)
				}
			default:
				return fmt.Errorf("unexpected gradient stop field %q", key)
			}
		}
		if stop["offset"] == nil || stop["color"] == nil {
			return errors.New("gradient stop requires offset and color")
		}
	}
	return nil
}

func textureFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("texture must be an object")
	}
	keys := []string{"kind", "scale_px", "strength"}
	if raw, present := fields["seed"]; present {
		if string(raw) == "null" {
			return errors.New("texture seed cannot be null")
		}
		keys = append(keys, "seed")
	}
	if err := requireObjectFields(fields, keys...); err != nil {
		return err
	}
	for _, k := range []string{"kind", "scale_px", "strength"} {
		if string(fields[k]) == "null" {
			return fmt.Errorf("texture %s cannot be null", k)
		}
	}
	return nil
}

func layerStyleFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if len(fields) == 0 {
		return errors.New("layer_style must be a non-empty object")
	}
	for key, val := range fields {
		switch key {
		case "blend_mode":
			if string(val) == "null" {
				return errors.New("layer_style blend_mode must be a string")
			}
		case "opacity_q16":
			if string(val) == "null" {
				return errors.New("layer_style opacity_q16 must be an integer")
			}
		case "blur_radius_px":
			if string(val) == "null" {
				return errors.New("layer_style blur_radius_px must be numeric")
			}
		case "clip_to_below":
			if string(val) != "true" && string(val) != "false" {
				return errors.New("layer_style clip_to_below must be a boolean")
			}
		case "texture":
			if string(val) != "null" {
				if err := textureFields(val); err != nil {
					return err
				}
			}
		case "group", "color_space":
			if string(val) == "null" {
				return fmt.Errorf("layer_style %s must be a string", key)
			}
		case "color_adjust", "effects", "mask", "lineart_tint", "symmetry", "warp":
		default:
			return fmt.Errorf("unexpected layer_style field %q", key)
		}
	}
	return nil
}

func variantFields(data []byte) error {
	var v map[string]json.RawMessage
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v == nil {
		return errors.New("variant must be an object")
	}
	for key, val := range v {
		switch key {
		case "alternate":
			if string(val) != "true" && string(val) != "false" {
				return errors.New("variant alternate must be a boolean")
			}
		case "variant_group", "variant_name":
			if string(val) == "null" {
				return fmt.Errorf("variant %s must be a string", key)
			}
		default:
			return fmt.Errorf("unexpected variant field %q", key)
		}
	}
	return nil
}

func markFields(data []byte) error {
	var marks []map[string]json.RawMessage
	if err := json.Unmarshal(data, &marks); err != nil {
		return err
	}
	for _, mark := range marks {
		for key := range mark {
			switch key {
			case "id", "stage", "source", "clip", "clips", "occluded_by", "path", "color", "stroke",
				"blend_mode", "blur_radius_px", "stroke_cap", "stroke_join", "stroke_dash", "fill_rule":
				if string(mark[key]) == "null" {
					return fmt.Errorf("%s cannot be null", key)
				}
			case "gradient":
				if err := gradientFields(mark[key]); err != nil {
					return err
				}
			case "texture":
				if err := textureFields(mark[key]); err != nil {
					return err
				}
			case "opacity_q16":
				if string(mark[key]) == "null" {
					return errors.New("opacity_q16 must be an integer")
				}
			case "override_path":
				if string(mark[key]) == "null" {
					return errors.New("override_path must be a string")
				}
			case "pressure_stroke":
				if err := pressureFields(mark[key]); err != nil {
					return err
				}
			case "hatch":
				if err := hatchFields(mark[key]); err != nil {
					return err
				}
			case "dry_brush":
				if err := dryBrushFields(mark[key]); err != nil {
					return err
				}
			case "mask", "color_adjust", "effects", "symbol", "text", "image",
				"smudge", "pattern", "speedlines", "symmetry", "warp",
				"ribbon", "art_brush", "path_blend", "speech_bubble":
				if string(mark[key]) == "null" {
					return fmt.Errorf("%s cannot be null", key)
				}
			default:
				return fmt.Errorf("unexpected paint field %q", key)
			}
		}
	}
	return nil
}

func dryBrushFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	keys := []string{"generator", "random_algorithm", "coordinate_space", "seed",
		"random_epoch", "grains_per_stamp", "grain_diameter_px", "opacity_q16"}
	var gen string
	_ = json.Unmarshal(fields["generator"], &gen)
	if gen == pilot.DryPathGenerator {
		if raw, present := fields["centers"]; present {
			if string(raw) == "null" {
				return errors.New("centers cannot be null")
			}
			keys = append(keys, "centers")
		}
	} else {
		keys = append(keys, "centers")
	}
	for _, key := range []string{"fiber_axis", "fiber_aspect_ratio", "fiber_angle_degrees",
		"path", "spacing_px", "spread_px", "tangent_align", "pressure_width", "hue_jitter_deg", "value_jitter",
		"stamp_symbol", "stamp_image"} {
		if raw, present := fields[key]; present {
			if string(raw) == "null" {
				return fmt.Errorf("%s cannot be null", key)
			}
			keys = append(keys, key)
		}
	}
	if err := requireObjectFields(fields, keys...); err != nil {
		return err
	}
	for _, key := range []string{"seed", "random_epoch", "grains_per_stamp"} {
		if string(fields[key]) == "null" {
			return fmt.Errorf("%s must be numeric", key)
		}
	}
	if rawCenters, ok := fields["centers"]; ok {
		var centers []json.RawMessage
		if err := json.Unmarshal(rawCenters, &centers); err != nil {
			return err
		}
		for _, raw := range centers {
			center, err := objectFields(raw, "id", "x", "y", "spread_px")
			if err != nil {
				return err
			}
			if string(center["x"]) == "null" || string(center["y"]) == "null" {
				return errors.New("dry brush center requires numeric x and y")
			}
		}
	}
	return nil
}

func hatchFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	common := []string{"generator", "coordinate_space", "subdivisions", "line_width_px"}
	for _, opt := range []string{"taper_start", "taper_end", "cross_angle_degrees", "cross_spacing_px"} {
		if raw, present := fields[opt]; present {
			if string(raw) == "null" {
				return fmt.Errorf("%s cannot be null", opt)
			}
			common = append(common, opt)
		}
	}
	guide := []string{"guide", "base_spacing_px", "angle_degrees", "line_length_px"}
	if raw, ok := fields["band"]; ok {
		keys := append(common, "band")
		for _, key := range guide {
			if fields[key] != nil {
				keys = append(keys, key)
			}
		}
		if err := requireObjectFields(fields, keys...); err != nil {
			return err
		}
		var band map[string]json.RawMessage
		if err := json.Unmarshal(raw, &band); err != nil {
			return err
		}
		if band["count"] == nil && band["stations"] == nil {
			return errors.New("band hatch needs a count or stations")
		}
		for key, value := range band {
			switch key {
			case "count", "stations", "bow_px":
				if string(value) == "null" {
					return fmt.Errorf("band hatch field %q cannot be null", key)
				}
			default:
				return fmt.Errorf("unexpected band hatch field %q", key)
			}
		}
		return nil
	}
	if err := requireObjectFields(fields, append(common, guide...)...); err != nil {
		return err
	}
	if string(fields["angle_degrees"]) == "null" {
		return errors.New("hatch angle must be numeric")
	}
	return nil
}

func offsetFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	keys := []string{"target", "delta_px"}
	if raw, present := fields["join"]; present {
		if string(raw) == "null" {
			return errors.New("offset join must be a string")
		}
		keys = append(keys, "join")
	}
	if err := requireObjectFields(fields, keys...); err != nil {
		return err
	}
	if string(fields["target"]) == "null" || string(fields["delta_px"]) == "null" {
		return errors.New("offset target and delta_px cannot be null")
	}
	return nil
}

func duplicateMarkFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil || fields["new_id"] == nil || string(fields["new_id"]) == "null" {
		return errors.New("duplicate requires new_id")
	}
	for key, val := range fields {
		switch key {
		case "new_id", "target_layer_id", "after_mark_id", "dx_px", "dy_px", "flip_axis", "origin_x_px", "origin_y_px":
			if string(val) == "null" {
				return fmt.Errorf("duplicate %s cannot be null", key)
			}
		default:
			return fmt.Errorf("unexpected duplicate field %q", key)
		}
	}
	return nil
}

func duplicateLayerFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil || fields["new_id"] == nil || string(fields["new_id"]) == "null" ||
		fields["name"] == nil || string(fields["name"]) == "null" {
		return errors.New("duplicate_layer requires new_id and name")
	}
	for key, val := range fields {
		switch key {
		case "new_id", "name", "after_layer_id", "id_prefix", "dx_px", "dy_px", "flip_axis", "origin_x_px", "origin_y_px":
			if string(val) == "null" {
				return fmt.Errorf("duplicate_layer %s cannot be null", key)
			}
		default:
			return fmt.Errorf("unexpected duplicate_layer field %q", key)
		}
	}
	return nil
}

func primitiveFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil || fields["kind"] == nil || string(fields["kind"]) == "null" {
		return errors.New("primitive requires kind")
	}
	for key, val := range fields {
		switch key {
		case "kind", "x", "y", "width", "height", "radius", "rx", "ry", "inner_radius", "sides", "angle_degrees":
			if string(val) == "null" {
				return fmt.Errorf("primitive %s cannot be null", key)
			}
		default:
			return fmt.Errorf("unexpected primitive field %q", key)
		}
	}
	return nil
}

func pressureFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	keys := []string{"brush", "coordinate_space", "pressure_mode", "sampling", "max_width_px", "samples"}
	for _, opt := range []string{"tip_aspect", "tip_angle", "opacity_min", "opacity_curve"} {
		if raw, present := fields[opt]; present {
			if string(raw) == "null" {
				return fmt.Errorf("%s must be numeric", opt)
			}
			keys = append(keys, opt)
		}
	}
	if raw, present := fields["opacity_pressure"]; present {
		if string(raw) != "true" && string(raw) != "false" {
			return errors.New("opacity_pressure must be a boolean")
		}
		keys = append(keys, "opacity_pressure")
	}
	if raw, present := fields["brush_texture"]; present {
		if string(raw) == "null" {
			return errors.New("brush_texture cannot be null")
		}
		keys = append(keys, "brush_texture")
	}
	return requireObjectFields(fields, keys...)
}

func objectFields(data []byte, keys ...string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	return fields, requireObjectFields(fields, keys...)
}

func requireObjectFields(fields map[string]json.RawMessage, keys ...string) error {
	if len(fields) != len(keys) {
		return errors.New("unexpected or missing JSON object field")
	}
	for _, key := range keys {
		if fields[key] == nil {
			return fmt.Errorf("missing JSON field %q", key)
		}
	}
	return nil
}

func protocolError(err error) error {
	if message := err.Error(); len(message) > 2 && message[:2] == "E_" {
		return err
	}
	return fmt.Errorf("E_SCHEMA: %w", err)
}

func ReadProposal(r io.Reader) (Proposal, error) {
	var p Proposal
	data, err := readLimit(r, MaxProposalBytes)
	if err != nil {
		return p, err
	}
	if err := decode(data, &p); err != nil {
		return p, protocolError(err)
	}
	if p.Version != p.Request.proposalVersion() || !validRef(p.Base) {
		return p, errors.New("E_SCHEMA: invalid proposal version or base")
	}
	return p, p.Request.validate()
}

func readLimit(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errors.New("E_RESOURCE_LIMIT: JSON file too large")
	}
	return data, nil
}

func (r Request) validate() error {
	if r.ProtocolVersion != protocolVersion || !validID(r.RequestID, 96) || !validID(r.ProjectID, 128) ||
		r.BaseRevision < 1 || len(r.AllowedWriteIDs) < 1 || len(r.Ops) < 1 {
		return errors.New("E_SCHEMA: invalid request header or empty write scope")
	}
	if len(r.AllowedWriteIDs) > MaxDeclaredWriteIDs {
		return fmt.Errorf("E_SCHEMA: a request may declare up to %d write IDs", MaxDeclaredWriteIDs)
	}
	if len(r.Ops) > MaxRequestOperations {
		return fmt.Errorf("E_SCHEMA: a request may contain up to %d operations", MaxRequestOperations)
	}
	if err := r.PixelGuard.validate(); err != nil {
		return err
	}
	allowed := make(map[string]bool)
	for _, id := range r.AllowedWriteIDs {
		if !validID(id, 128) || allowed[id] {
			return fmt.Errorf("E_SCHEMA: invalid or repeated allowed ID %q", id)
		}
		allowed[id] = true
	}
	for _, op := range r.Ops {
		if err := op.validate(); err != nil {
			return err
		}
		if (op.Op == "set_layer_lock") != (r.Ops[0].Op == "set_layer_lock") {
			return errors.New("E_SCHEMA: set_layer_lock must be submitted separately from drawing and motion edits")
		}
		if op.Op == "set_palette_color" {
			if !allowed[op.PartID] && !allowed["palette:"+op.PartID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", "palette:"+op.PartID)
			}
		} else if op.Op == "duplicate_mark" {
			if !allowed[op.Duplicate.NewID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", op.Duplicate.NewID)
			}
		} else if op.Op == "duplicate_layer" {
			if !allowed[op.DuplicateLayer.NewID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", op.DuplicateLayer.NewID)
			}
		} else if op.Op == "split_symmetry" {
			if !allowed[op.TargetLayerID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", op.TargetLayerID)
			}
			if op.ClearSourceSymmetry && !allowed[op.PartID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", op.PartID)
			}
		} else if op.Op == "blend_paths" && op.LayerID == "" && op.PathBlend != nil {
			for i := 1; i <= op.PathBlend.Steps; i++ {
				id := fmt.Sprintf("%s_%d", op.PartID, i)
				if !allowed[id] {
					return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", id)
				}
			}
		} else if op.Op == "resize_canvas" {
			if !allowed[CanvasMappingID] && !allowed[op.PartID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", CanvasMappingID)
			}
		} else if op.Op == "project_perspective" {
			if (op.Perspective != nil || op.ClearPerspective) && !allowed[PerspectiveMappingID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", PerspectiveMappingID)
			}
			if op.GridLayerID != "" && !allowed[op.GridLayerID] {
				return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", op.GridLayerID)
			}
			if op.PlaneProjection != nil {
				target := op.LayerID
				if target == "" {
					target = op.PartID
				}
				if !allowed[target] {
					return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", target)
				}
			}
		} else if !allowed[op.PartID] {
			return fmt.Errorf("E_WRITE_SCOPE: %q is outside allowed_write_ids", op.PartID)
		}
	}
	return nil
}

func (op EditOperation) validate() error {
	if !validID(op.PartID, 128) {
		return errors.New("E_SCHEMA: invalid part_id")
	}
	material := op.Slot != "" || (op.RGB != nil && op.Op != "set_palette_color")
	length := op.Generator != "" || op.Mode != "" || op.Factor != nil
	pressure := op.Pressure != nil
	hatch := op.Hatch != nil
	if op.RGB != nil && op.Op != "set_material_rgb" && op.Op != "set_palette_color" {
		return errors.New("E_SCHEMA: rgb requires set_material_rgb or set_palette_color")
	}
	if op.StrokeWidth != nil && op.Op != "set_stroke_width" {
		return errors.New("E_SCHEMA: stroke_width_px requires set_stroke_width")
	}
	if op.Opacity != nil && op.Op != "set_opacity" {
		return errors.New("E_SCHEMA: opacity_q16 requires set_opacity")
	}
	if op.Translation != nil && op.Op != "translate_path" {
		return errors.New("E_SCHEMA: translation requires translate_path")
	}
	if op.Scaling != nil && op.Op != "scale_path" {
		return errors.New("E_SCHEMA: scaling requires scale_path")
	}
	if op.Rotation != nil && op.Op != "rotate_path" {
		return errors.New("E_SCHEMA: rotation requires rotate_path")
	}
	if op.Primitive != nil && op.Op != "add_shape" {
		return errors.New("E_SCHEMA: primitive requires add_shape")
	}
	if op.Flip != nil && op.Op != "flip_path" {
		return errors.New("E_SCHEMA: flip requires flip_path")
	}
	if op.Offset != nil && op.Op != "offset_path" {
		return errors.New("E_SCHEMA: offset requires offset_path")
	}
	if op.Duplicate != nil && op.Op != "duplicate_mark" {
		return errors.New("E_SCHEMA: duplicate requires duplicate_mark")
	}
	if op.DuplicateLayer != nil && op.Op != "duplicate_layer" {
		return errors.New("E_SCHEMA: duplicate_layer requires duplicate_layer")
	}
	if op.Name != nil && op.Op != "rename_layer" {
		return errors.New("E_SCHEMA: name requires rename_layer")
	}
	if op.Hidden != nil && op.Op != "set_layer_hidden" {
		return errors.New("E_SCHEMA: hidden requires set_layer_hidden")
	}
	if op.AfterLayerID != nil && op.Op != "reorder_layer" {
		return errors.New("E_SCHEMA: after_layer_id requires reorder_layer")
	}
	if op.TargetLayerID != "" && op.Op != "reorder_mark" && op.Op != "split_symmetry" {
		return errors.New("E_SCHEMA: target_layer_id requires reorder_mark or split_symmetry")
	}
	if op.AfterMarkID != nil && op.Op != "reorder_mark" {
		return errors.New("E_SCHEMA: after_mark_id requires reorder_mark")
	}
	if op.Gradient.Set && op.Op != "set_gradient" {
		return errors.New("E_SCHEMA: gradient requires set_gradient")
	}
	if op.BlendMode != nil && op.Op != "set_blend_mode" {
		return errors.New("E_SCHEMA: blend_mode requires set_blend_mode")
	}
	if op.BlurRadius != nil && op.Op != "set_blur" {
		return errors.New("E_SCHEMA: blur_radius_px requires set_blur")
	}
	if op.Texture.Set && op.Op != "set_texture" {
		return errors.New("E_SCHEMA: texture requires set_texture")
	}
	if op.LayerStyle != nil && op.Op != "set_layer_style" {
		return errors.New("E_SCHEMA: layer_style requires set_layer_style")
	}
	if (op.Dry != nil && op.Op != "set_dry_brush") ||
		((op.ExpectedEpoch != nil || op.NewEpoch != nil) && op.Op != "reseed") {
		return errors.New("E_SCHEMA: dry brush fields do not match the operation")
	}
	if op.Rig != nil && op.Op != "set_inochi_rig" {
		return errors.New("E_SCHEMA: inochi_rig requires set_inochi_rig")
	}
	if op.RigPreset != nil && op.Op != "set_rig_preset" {
		return errors.New("E_SCHEMA: rig_preset requires set_rig_preset")
	}
	if op.PresetID != "" && op.Op != "set_rig_preset" && op.Op != "remove_rig_preset" {
		return errors.New("E_SCHEMA: preset_id requires set_rig_preset or remove_rig_preset")
	}
	if op.MotionParts != nil && op.Op != "set_motion_parts" {
		return errors.New("E_SCHEMA: motion_parts requires set_motion_parts")
	}
	if op.OccludedBy != nil && op.Op != "set_occlusion" {
		return errors.New("E_SCHEMA: occluded_by requires set_occlusion")
	}
	if op.Locked != nil && op.Op != "set_layer_lock" {
		return errors.New("E_SCHEMA: locked requires set_layer_lock")
	}
	if op.Variant != nil && op.Op != "set_layer_variant" {
		return errors.New("E_SCHEMA: variant requires set_layer_variant")
	}
	if op.Marks != nil && op.Op != "add_marks" {
		return errors.New("E_SCHEMA: marks requires add_marks")
	}
	switch op.Op {
	case "set_layer_lock":
		if op.Locked == nil || material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_layer_lock requires a boolean locked field")
		}
	case "set_layer_variant":
		if op.Variant == nil || material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_layer_variant requires a variant object")
		}
		if (op.Variant.VariantGroup == "") != (op.Variant.VariantName == "") {
			return errors.New("E_SCHEMA: variant_group and variant_name must both be set or both empty")
		}
		if op.Variant.VariantGroup != "" && (!validID(op.Variant.VariantGroup, 128) || !validID(op.Variant.VariantName, 128)) {
			return errors.New("E_SCHEMA: invalid variant_group or variant_name")
		}
	case "remove_layer", "remove_mark", "remove_shape":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return fmt.Errorf("E_SCHEMA: %s requires only a part ID", op.Op)
		}
	case "set_material_rgb":
		switch pilot.Stage(op.Slot) {
		case pilot.Base, pilot.Lineart, pilot.Shade:
		default:
			return fmt.Errorf("E_SCHEMA: expected a base, lineart or shade material slot for %q", op.PartID)
		}
		if len(op.RGB) != 3 || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return fmt.Errorf("E_SCHEMA: expected three RGB channels for %q", op.PartID)
		}
		for _, channel := range op.RGB {
			if channel < 0 || channel > 255 {
				return errors.New("E_SCHEMA: RGB channel outside [0, 255]")
			}
		}
	case "edit_path_length":
		if !validID(op.Generator, 128) || op.Factor == nil || !(*op.Factor > 0 && *op.Factor <= 4) || material || pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: expected a generator and factor in (0, 4]")
		}
		switch op.Mode {
		case "stretch":
		case "trim", "grow":
			return fmt.Errorf("E_UNSUPPORTED_OPERATION: %s does not implement %s", op.Generator, op.Mode)
		default:
			return fmt.Errorf("E_SCHEMA: invalid path length mode %q", op.Mode)
		}
		if op.Generator != pilot.FringeGenerator || op.PartID != pilot.FringeShape {
			return fmt.Errorf("E_UNSUPPORTED_GENERATOR: %s for %s", op.Generator, op.PartID)
		}
	case "set_stroke_width":
		if op.StrokeWidth == nil || !(*op.StrokeWidth > 0 && *op.StrokeWidth <= pilot.MaxStrokeWidth) ||
			material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return fmt.Errorf("E_SCHEMA: set_stroke_width requires stroke_width_px in (0, %d]", pilot.MaxStrokeWidth)
		}
	case "set_opacity":
		if op.Opacity == nil || material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_opacity requires opacity_q16 in [0, 65535]")
		}
	case "set_occlusion":
		if op.OccludedBy == nil || *op.OccludedBy == nil || material || length || pressure || hatch ||
			op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_occlusion requires an occluded_by array")
		}
	case "set_path":
		if material || length || pressure || hatch || op.Path == nil || op.Layer != nil ||
			(op.Path.Target != "shape" && op.Path.Target != "paint") {
			return errors.New("E_SCHEMA: path operation needs a valid target and one path")
		}
		validate := pilot.ValidatePath
		if op.Path.Target == "paint" {
			validate = pilot.ValidateStrokePath
		}
		if err := validate(op.Path.Value); err != nil {
			return fmt.Errorf("E_GEOMETRY: %w", err)
		}
	case "add_shape":
		if material || length || pressure || hatch || op.Layer != nil ||
			(op.Path == nil) == (op.Primitive == nil) {
			return errors.New("E_SCHEMA: add_shape requires either path or primitive")
		}
		if op.Primitive != nil {
			if _, err := op.Primitive.CompilePath(); err != nil {
				return fmt.Errorf("E_GEOMETRY: %w", err)
			}
		} else {
			if op.Path.Target != "shape" {
				return errors.New("E_SCHEMA: add_shape path target must be shape")
			}
			if err := pilot.ValidatePath(op.Path.Value); err != nil {
				return fmt.Errorf("E_GEOMETRY: %w", err)
			}
		}
	case "translate_path":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.Translation == nil || (op.Translation.Target != "shape" && op.Translation.Target != "paint") {
			return errors.New("E_SCHEMA: translate_path requires one translation targeting shape or paint")
		}
	case "scale_path":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.Scaling == nil || (op.Scaling.Target != "shape" && op.Scaling.Target != "paint") {
			return errors.New("E_SCHEMA: scale_path requires one scaling targeting shape or paint")
		}
	case "rotate_path":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.Rotation == nil || (op.Rotation.Target != "shape" && op.Rotation.Target != "paint") {
			return errors.New("E_SCHEMA: rotate_path requires one rotation targeting shape or paint")
		}
		if math.IsNaN(op.Rotation.Angle) || math.IsInf(op.Rotation.Angle, 0) {
			return errors.New("E_SCHEMA: rotate_path angle_degrees must be finite")
		}
	case "flip_path":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.Flip == nil || (op.Flip.Target != "shape" && op.Flip.Target != "paint") {
			return errors.New("E_SCHEMA: flip_path requires flip targeting shape or paint")
		}
		switch op.Flip.Axis {
		case "horizontal", "vertical", "x", "y":
		default:
			return fmt.Errorf("E_SCHEMA: flip_path unsupported axis %q", op.Flip.Axis)
		}
	case "offset_path":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.Offset == nil || (op.Offset.Target != "shape" && op.Offset.Target != "paint") {
			return errors.New("E_SCHEMA: offset_path requires offset targeting shape or paint")
		}
		if math.IsNaN(op.Offset.Delta) || math.IsInf(op.Offset.Delta, 0) || math.Abs(op.Offset.Delta) > pilot.MaxPathOffset {
			return fmt.Errorf("E_SCHEMA: offset_path delta_px must be in [-%d, %d]", pilot.MaxPathOffset, pilot.MaxPathOffset)
		}
		switch op.Offset.Join {
		case "", pilot.StrokeJoinRound, pilot.StrokeJoinMiter, pilot.StrokeJoinBevel:
		default:
			return fmt.Errorf("E_SCHEMA: offset_path unsupported join %q", op.Offset.Join)
		}
	case "duplicate_mark":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.Duplicate == nil || !validID(op.Duplicate.NewID, 128) {
			return errors.New("E_SCHEMA: duplicate_mark requires duplicate with a valid new_id")
		}
		if op.Duplicate.TargetLayerID != "" && !validID(op.Duplicate.TargetLayerID, 128) {
			return errors.New("E_SCHEMA: invalid duplicate_mark target_layer_id")
		}
		if op.Duplicate.AfterMarkID != nil && *op.Duplicate.AfterMarkID != "" && !validID(*op.Duplicate.AfterMarkID, 128) {
			return errors.New("E_SCHEMA: invalid duplicate_mark after_mark_id")
		}
		switch op.Duplicate.FlipAxis {
		case "", "horizontal", "vertical", "x", "y":
		default:
			return fmt.Errorf("E_SCHEMA: duplicate_mark unsupported flip_axis %q", op.Duplicate.FlipAxis)
		}
	case "duplicate_layer":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.DuplicateLayer == nil || !validID(op.DuplicateLayer.NewID, 128) || !validID(op.DuplicateLayer.Name, 128) {
			return errors.New("E_SCHEMA: duplicate_layer requires new_id and name")
		}
		if op.DuplicateLayer.AfterLayerID != nil && *op.DuplicateLayer.AfterLayerID != "" && !validID(*op.DuplicateLayer.AfterLayerID, 128) {
			return errors.New("E_SCHEMA: invalid duplicate_layer after_layer_id")
		}
		if utf8.RuneCountInString(op.DuplicateLayer.IDPrefix) > 64 {
			return errors.New("E_SCHEMA: duplicate_layer id_prefix is too long")
		}
		switch op.DuplicateLayer.FlipAxis {
		case "", "horizontal", "vertical", "x", "y":
		default:
			return fmt.Errorf("E_SCHEMA: duplicate_layer unsupported flip_axis %q", op.DuplicateLayer.FlipAxis)
		}
	case "rename_layer":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.Name == nil || !validID(*op.Name, 128) {
			return errors.New("E_SCHEMA: rename_layer requires a non-empty name")
		}
	case "set_layer_hidden":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil || op.Hidden == nil {
			return errors.New("E_SCHEMA: set_layer_hidden requires a boolean hidden field")
		}
	case "reorder_layer":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil || op.AfterLayerID == nil {
			return errors.New("E_SCHEMA: reorder_layer requires after_layer_id")
		}
		if *op.AfterLayerID != "" && !validID(*op.AfterLayerID, 128) {
			return errors.New("E_SCHEMA: invalid reorder_layer after_layer_id")
		}
		if *op.AfterLayerID == op.PartID {
			return errors.New("E_SCHEMA: reorder_layer cannot place a layer after itself")
		}
	case "reorder_mark":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			!validID(op.TargetLayerID, 128) || op.AfterMarkID == nil {
			return errors.New("E_SCHEMA: reorder_mark requires target_layer_id and after_mark_id")
		}
		if *op.AfterMarkID != "" && !validID(*op.AfterMarkID, 128) {
			return errors.New("E_SCHEMA: invalid reorder_mark after_mark_id")
		}
		if *op.AfterMarkID == op.PartID {
			return errors.New("E_SCHEMA: reorder_mark cannot place a mark after itself")
		}
	case "set_gradient":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil || !op.Gradient.Set {
			return errors.New("E_SCHEMA: set_gradient requires gradient")
		}
		if op.Gradient.Value != nil {
			if err := validateEditGradient(op.Gradient.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
	case "set_blend_mode":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil || op.BlendMode == nil {
			return errors.New("E_SCHEMA: set_blend_mode requires blend_mode")
		}
		if err := pilot.ValidateBlendMode(*op.BlendMode); err != nil {
			return fmt.Errorf("E_SCHEMA: %w", err)
		}
	case "set_blur":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil || op.BlurRadius == nil {
			return errors.New("E_SCHEMA: set_blur requires blur_radius_px")
		}
		if err := pilot.ValidateBlurRadius(*op.BlurRadius); err != nil {
			return fmt.Errorf("E_SCHEMA: %w", err)
		}
	case "set_texture":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil || !op.Texture.Set {
			return errors.New("E_SCHEMA: set_texture requires texture")
		}
		if op.Texture.Value != nil {
			if err := op.Texture.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
	case "set_layer_style":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil || op.LayerStyle == nil {
			return errors.New("E_SCHEMA: set_layer_style requires layer_style")
		}
		st := op.LayerStyle
		if st.BlendMode == nil && st.Opacity == nil && st.BlurRadius == nil && st.ClipToBelow == nil &&
			!st.Texture.Set && st.Group == nil && st.ColorSpace == nil &&
			!st.ColorAdjust.Set && !st.Effects.Set && !st.Mask.Set &&
			!st.LineartTint.Set && !st.Symmetry.Set && !st.Warp.Set {
			return errors.New("E_SCHEMA: set_layer_style requires at least one style field")
		}
		if st.BlendMode != nil {
			if err := pilot.ValidateBlendMode(*st.BlendMode); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.BlurRadius != nil {
			if err := pilot.ValidateBlurRadius(*st.BlurRadius); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.Texture.Set && st.Texture.Value != nil {
			if err := st.Texture.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.Group != nil && *st.Group != "" && !validID(*st.Group, 128) {
			return errors.New("E_SCHEMA: invalid layer_style group")
		}
		if st.ColorSpace != nil {
			if err := pilot.ValidateColorSpace(*st.ColorSpace); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.ColorAdjust.Set && st.ColorAdjust.Value != nil {
			if err := validateEditColorAdjust(st.ColorAdjust.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.Effects.Set {
			if err := validateEditLayerEffects(st.Effects.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.Mask.Set && st.Mask.Value != nil {
			if err := validateEditAlphaMask(st.Mask.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.LineartTint.Set && st.LineartTint.Value != nil {
			if err := st.LineartTint.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.Symmetry.Set && st.Symmetry.Value != nil {
			if err := st.Symmetry.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if st.Warp.Set && st.Warp.Value != nil {
			if err := st.Warp.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
	case "set_palette_color":
		if op.Slot != "" || len(op.RGB) != 3 || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return fmt.Errorf("E_SCHEMA: set_palette_color requires three RGB channels for %q", op.PartID)
		}
		if op.PartID[0] == '$' || op.PartID[0] == '#' || strings.ContainsRune(op.PartID, ' ') {
			return fmt.Errorf("E_SCHEMA: invalid palette token %q", op.PartID)
		}
		for _, channel := range op.RGB {
			if channel < 0 || channel > 255 {
				return errors.New("E_SCHEMA: RGB channel outside [0, 255]")
			}
		}
	case "add_layer":
		if material || length || pressure || hatch || op.Path != nil || op.Layer == nil ||
			!validID(op.Layer.Name, 128) || (op.Layer.AfterLayerID != "" && !validID(op.Layer.AfterLayerID, 128)) ||
			len(op.Layer.Marks) == 0 || len(op.Layer.Marks) > 255 {
			return errors.New("E_SCHEMA: add_layer needs a name, a valid layer position and paint operations")
		}
		if (op.Layer.VariantGroup == "") != (op.Layer.VariantName == "") {
			return errors.New("E_SCHEMA: add_layer variant_group and variant_name must both be set or both empty")
		}
		if op.Layer.VariantGroup != "" && (!validID(op.Layer.VariantGroup, 128) || !validID(op.Layer.VariantName, 128)) {
			return errors.New("E_SCHEMA: invalid add_layer variant_group or variant_name")
		}
		if err := pilot.ValidateBlendMode(op.Layer.BlendMode); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := pilot.ValidateBlurRadius(op.Layer.BlurRadius); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := op.Layer.Texture.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if op.Layer.Group != "" && !validID(op.Layer.Group, 128) {
			return errors.New("E_SCHEMA: invalid add_layer group")
		}
		if err := pilot.ValidateColorSpace(op.Layer.ColorSpace); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := validateEditColorAdjust(op.Layer.ColorAdjust); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := validateEditLayerEffects(op.Layer.Effects); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := validateEditAlphaMask(op.Layer.Mask); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := op.Layer.LineartTint.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := op.Layer.Symmetry.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		if err := op.Layer.Warp.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: add_layer: %w", err)
		}
		return validateAddedMarks(op.Layer.Marks)
	case "add_marks":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			len(op.Marks) == 0 || len(op.Marks) > 255 {
			return errors.New("E_SCHEMA: add_marks requires 1 to 255 paint operations")
		}
		return validateAddedMarks(op.Marks)
	case "set_pressure_stroke":
		if material || length || !pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_pressure_stroke needs exactly one pressure recipe")
		}
		if err := op.Pressure.ValidateForEditing(); err != nil {
			return protocolError(fmt.Errorf("pressure operation %q: %w", op.PartID, err))
		}
	case "set_hatch":
		if material || length || pressure || !hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_hatch needs exactly one hatch recipe")
		}
		if err := op.Hatch.ValidateForEditing(); err != nil {
			return protocolError(err)
		}
	case "set_dry_brush":
		if material || length || pressure || hatch || op.Dry == nil || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_dry_brush needs exactly one dry recipe")
		}
		if err := op.Dry.ValidateForEditing(); err != nil {
			return protocolError(err)
		}
	case "reseed":
		if material || length || pressure || hatch || op.Path != nil || op.Layer != nil ||
			op.ExpectedEpoch == nil || op.NewEpoch == nil || *op.ExpectedEpoch == *op.NewEpoch {
			return errors.New("E_SCHEMA: reseed requires distinct expected_epoch and new_epoch")
		}
	case "set_inochi_rig", "clear_inochi_rig":
		if op.PartID != RigMappingID || (op.Rig != nil) != (op.Op == "set_inochi_rig") || material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: expected inochi-rig and matching rig operation")
		}
	case "set_rig_preset", "remove_rig_preset":
		if op.PartID != RigMappingID || strings.TrimSpace(op.PresetID) == "" || (op.RigPreset != nil) != (op.Op == "set_rig_preset") || material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: expected inochi-rig, preset_id and matching rig_preset operation")
		}
	case "set_motion_parts":
		if op.PartID != MotionMappingID || op.MotionParts == nil || *op.MotionParts == nil ||
			material || length || pressure || hatch || op.Path != nil || op.Layer != nil {
			return errors.New("E_SCHEMA: set_motion_parts needs part_id motion-parts and a mapping array")
		}
		for _, part := range *op.MotionParts {
			if part.Marks == nil {
				return errors.New("E_SCHEMA: motion part needs a mark_ids array")
			}
		}
	case "transform_layer", "boolean_path", "add_group", "remove_group", "set_group_style",
		"set_layer_group", "set_color_adjust", "set_effects", "add_symbol", "remove_symbol":
		return validateV0415Op(op)
	case "flood_fill", "expand_stroke", "warp_layer", "split_symmetry", "set_lineart_tint":
		return validateV0425Op(op)
	case "project_perspective", "fillet_path", "smooth_path", "blend_paths", "resize_canvas":
		return validateV0437Op(op)
	default:
		return fmt.Errorf("E_UNSUPPORTED_OPERATION: %q", op.Op)
	}
	return nil
}

func validateAddedMarks(marks []pilot.Mark) error {
	for _, mark := range marks {
		sources := 0
		if mark.Path != "" {
			sources++
		}
		if mark.Source != "" {
			sources++
		}
		if mark.Pressure != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: pressure paint %q cannot also have a constant stroke", mark.ID)
			}
			if err := mark.Pressure.ValidateForEditing(); err != nil {
				return protocolError(fmt.Errorf("pressure operation %q: %w", mark.ID, err))
			}
		}
		if mark.Hatch != nil {
			sources++
			if mark.Stroke != 0 || mark.Clip == "" {
				return fmt.Errorf("E_SCHEMA: hatch %q needs a shape mask and cannot use a constant stroke", mark.ID)
			}
			if err := mark.Hatch.ValidateForEditing(); err != nil {
				return protocolError(err)
			}
		}
		if mark.Dry != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: dry brush %q cannot use a constant stroke", mark.ID)
			}
			if err := mark.Dry.ValidateForEditing(); err != nil {
				return protocolError(err)
			}
		}
		if mark.Symbol != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: symbol %q cannot use a constant stroke", mark.ID)
			}
			cp := mark.Symbol.Clone()
			for i := range cp.Instances {
				if strings.HasPrefix(cp.Instances[i].Tint, "$") && len(cp.Instances[i].Tint) > 1 {
					cp.Instances[i].Tint = "#000000"
				}
			}
			if err := cp.Validate(); err != nil {
				return protocolError(err)
			}
		}
		if mark.Text != nil {
			sources++
			if err := validateEditTextSpec(mark.Text); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q text: %w", mark.ID, err)
			}
		}
		if mark.Image != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: image %q cannot use a constant stroke", mark.ID)
			}
			if err := mark.Image.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q image: %w", mark.ID, err)
			}
		}
		if mark.Smudge != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: smudge %q cannot use a constant stroke", mark.ID)
			}
			if err := mark.Smudge.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q smudge: %w", mark.ID, err)
			}
		}
		if mark.Speedlines != nil {
			sources++
			if err := mark.Speedlines.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q speedlines: %w", mark.ID, err)
			}
		}
		if mark.Ribbon != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: ribbon %q cannot use a constant stroke", mark.ID)
			}
			if err := validateEditRibbonBrush(mark.Ribbon); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q ribbon: %w", mark.ID, err)
			}
		}
		if mark.ArtBrush != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: art_brush %q cannot use a constant stroke", mark.ID)
			}
			if err := mark.ArtBrush.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q art_brush: %w", mark.ID, err)
			}
		}
		if mark.PathBlend != nil {
			sources++
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: path_blend %q cannot use a constant stroke", mark.ID)
			}
			if err := validateEditPathBlend(mark.PathBlend); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q path_blend: %w", mark.ID, err)
			}
		}
		if mark.Bubble != nil {
			if mark.Text == nil {
				sources++
			}
			if mark.Stroke != 0 {
				return fmt.Errorf("E_SCHEMA: speech_bubble %q cannot use a constant stroke", mark.ID)
			}
			if err := validateEditSpeechBubble(mark.Bubble); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q speech_bubble: %w", mark.ID, err)
			}
		}
		if !validID(mark.ID, 128) || sources != 1 {
			return fmt.Errorf("E_SCHEMA: paint %q needs exactly one geometry source", mark.ID)
		}
		if err := validateEditPatternFill(mark.Pattern); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q pattern: %w", mark.ID, err)
		}
		if err := mark.Symmetry.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q symmetry: %w", mark.ID, err)
		}
		if err := mark.Warp.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q warp: %w", mark.ID, err)
		}
		if err := validateEditAlphaMask(mark.Mask); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q mask: %w", mark.ID, err)
		}
		if err := validateEditColorAdjust(mark.ColorAdjust); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q color_adjust: %w", mark.ID, err)
		}
		if err := validateEditLayerEffects(mark.Effects); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q: %w", mark.ID, err)
		}
		if mark.OverridePath != "" {
			validate := pilot.ValidatePath
			if mark.Stroke > 0 {
				validate = pilot.ValidateStrokePath
			}
			if err := validate(mark.OverridePath); err != nil {
				return fmt.Errorf("E_GEOMETRY: paint %q override: %w", mark.ID, err)
			}
		}
		if mark.Gradient != nil {
			if err := validateEditGradient(mark.Gradient); err != nil {
				return fmt.Errorf("E_SCHEMA: paint %q: %w", mark.ID, err)
			}
		}
		if err := pilot.ValidateBlendMode(mark.BlendMode); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q: %w", mark.ID, err)
		}
		if err := pilot.ValidateBlurRadius(mark.BlurRadius); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q: %w", mark.ID, err)
		}
		if err := mark.Texture.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q: %w", mark.ID, err)
		}
		if err := pilot.ValidateStrokeStyle(mark.StrokeCap, mark.StrokeJoin, mark.StrokeDash); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q: %w", mark.ID, err)
		}
		if err := pilot.ValidateFillRule(mark.FillRule); err != nil {
			return fmt.Errorf("E_SCHEMA: paint %q: %w", mark.ID, err)
		}
	}
	return nil
}

// validateEditGradient validates a Gradient in an edit request while allowing "$token" palette refs.
func validateEditGradient(g *pilot.Gradient) error {
	if g == nil {
		return nil
	}
	cp := g.Clone()
	for i := range cp.Stops {
		if strings.HasPrefix(cp.Stops[i].Color, "$") && len(cp.Stops[i].Color) > 1 {
			cp.Stops[i].Color = "#000000"
		}
	}
	for i := range cp.Points {
		if strings.HasPrefix(cp.Points[i].Color, "$") && len(cp.Points[i].Color) > 1 {
			cp.Points[i].Color = "#000000"
		}
	}
	return cp.Validate()
}

func (r Request) proposalVersion() int {
	if r.PixelGuard != nil {
		return 2
	}
	for _, op := range r.Ops {
		if op.Op != "set_material_rgb" {
			return 2
		}
	}
	return 1
}

func validID(s string, limit int) bool { return s != "" && utf8.RuneCountInString(s) <= limit }

func (op EditOperation) hexColor() string {
	return fmt.Sprintf("#%02x%02x%02x", op.RGB[0], op.RGB[1], op.RGB[2])
}

func (s Store) Preview(ctx context.Context, request Request) (Proposal, error) {
	p, err := s.Plan(ctx, request)
	if err != nil {
		return Proposal{}, err
	}
	if p.Version == 2 {
		if err := ctx.Err(); err != nil {
			return Proposal{}, err
		}
		if err := s.issue(ctx, p); err != nil {
			return Proposal{}, err
		}
	}
	return p, nil
}

func (s Store) Plan(ctx context.Context, request Request) (Proposal, error) {
	if err := request.validate(); err != nil {
		return Proposal{}, err
	}
	head, before, err := s.current(ctx)
	if err != nil {
		return Proposal{}, err
	}
	if err := matchBase(head, request); err != nil {
		return Proposal{}, err
	}
	effects, err := requestedEffects(ctx, before, request)
	if err != nil {
		return Proposal{}, err
	}
	shapes := effects.shapes
	if effects.fringeLength != 0 {
		cage, guide, err := before.StretchFringeGeometry(effects.fringeLength)
		if err != nil {
			return Proposal{}, err
		}
		shapes = maps.Clone(shapes)
		shapes[pilot.FringeShape], shapes[pilot.FringeShadeShape] = cage, guide
	}
	if err := ctx.Err(); err != nil {
		return Proposal{}, err
	}
	baseForRebuild := before
	if effects.canvasResized {
		baseForRebuild.Width = effects.width
		baseForRebuild.Height = effects.height
	}
	if effects.briefChanged {
		baseForRebuild.Brief = effects.brief
	}
	if effects.paletteChanged {
		baseForRebuild.Brief.Palette = effects.palette
	}
	if effects.perspectiveChanged {
		baseForRebuild.Perspective = effects.perspective.Clone()
	}
	if effects.groupsChanged {
		baseForRebuild.Groups = effects.groups
	}
	if effects.symbolsChanged {
		baseForRebuild.Symbols = effects.symbols
	}
	after, err := baseForRebuild.RebuildDrawing(shapes, effects.layers)
	if err != nil {
		return Proposal{}, fmt.Errorf("E_GEOMETRY: %w", err)
	}
	after.ID, after.Parent, after.Edit = revisionID(head.Current.Number+1), before.ID, nil
	after.MotionParts = effects.motionParts
	after.Rig = effects.rig
	after.RigPresets = effects.rigPresets
	delta, err := auditCandidate(before, request, after, effects)
	if err != nil {
		var scope *WriteScopeViolation
		if errors.As(err, &scope) {
			impact, impactErr := pilot.InspectWorkflowImpact(before, after)
			if impactErr != nil {
				return Proposal{}, fmt.Errorf("E_STALE: %w", impactErr)
			}
			scope.Base, scope.StageImpact = &head.Current, &impact
		}
		return Proposal{}, err
	}
	after.Edit = delta.edit
	pixelGuard, err := auditPixelGuard(ctx, request.PixelGuard, before, after)
	if err != nil {
		return Proposal{}, err
	}
	reqHash, candidateHash, err := proposalDigests(request, after)
	if err != nil {
		return Proposal{}, err
	}
	return Proposal{Version: request.proposalVersion(), Request: request, Base: head.Current, Candidate: after,
		RequestDigest: reqHash, CandidateDigest: candidateHash, ChangedIDs: delta.writes, PixelGuard: pixelGuard}, nil
}

func proposalRequestDigest(p Proposal) (string, error) {
	if err := p.Request.validate(); err != nil {
		return "", err
	}
	requestData, err := canonicalJSON(p.Request)
	if err != nil {
		return "", err
	}
	reqHash := digest(requestData)
	if p.Version != p.Request.proposalVersion() || !validRef(p.Base) || p.RequestDigest != reqHash {
		return "", errors.New("E_PROPOSAL_INVALID: version, base or request digest mismatch")
	}
	return reqHash, nil
}

func (s Store) Commit(ctx context.Context, p Proposal) (Receipt, bool, error) {
	reqHash, err := proposalRequestDigest(p)
	if err != nil {
		return Receipt{}, false, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return Receipt{}, false, err
	}
	defer release()
	head, err := s.head()
	if err != nil {
		return Receipt{}, false, err
	}
	if head.ProjectID != p.Request.ProjectID {
		return Receipt{}, false, errors.New("E_PROJECT_ID: request belongs to a different project")
	}
	old, err := s.findRequest(ctx, head, p.Request.RequestID)
	if err != nil {
		return Receipt{}, false, err
	}
	if old != nil {
		if old.Receipt == nil || old.Receipt.RequestDigest != reqHash {
			return Receipt{}, false, errors.New("E_IDEMPOTENCY_CONFLICT: request_id already has different content")
		}
		return *old.Receipt, true, nil
	}
	delta, pixelGuard, err := s.auditProposal(ctx, head, p)
	if err != nil {
		return Receipt{}, false, err
	}
	irData, err := canonicalJSON(struct {
		Version int               `json:"version"`
		Frozen  []pilot.Operation `json:"frozen"`
	}{1, p.Candidate.Frozen})
	if err != nil {
		return Receipt{}, false, err
	}
	receipt := Receipt{RequestID: p.Request.RequestID, RequestDigest: reqHash, CandidateDigest: p.CandidateDigest,
		Revision: head.Current.Number + 1, ChangedIDs: delta.writes, IRDigest: digest(irData), PixelGuard: pixelGuard}
	ref, err := s.stage(ctx, head, p.Candidate, &receipt)
	if err != nil {
		return Receipt{}, false, err
	}
	if err := s.publishRevision(ctx, head, ref); err != nil {
		return Receipt{}, false, err
	}
	s.recordCommitHistory(head, ref, p, receipt, delta.writes)
	return receipt, false, nil
}

// CheckProposal validates a saved candidate against the current head for review.
// Commit independently repeats the checks under the writer lock.
func (s Store) CheckProposal(ctx context.Context, p Proposal) error {
	if _, err := proposalRequestDigest(p); err != nil {
		return err
	}
	head, err := s.readHead(ctx)
	if err != nil {
		return err
	}
	if _, _, err := s.auditProposal(ctx, head, p); err != nil {
		return err
	}
	old, err := s.findRequest(ctx, head, p.Request.RequestID)
	if err != nil {
		return err
	}
	if old != nil {
		return errors.New("E_IDEMPOTENCY_CONFLICT: request_id was already committed")
	}
	current, err := s.readHead(ctx)
	if err != nil {
		return err
	}
	if current.ProjectID != head.ProjectID || current.Current != head.Current {
		return errors.New("E_REVISION_CONFLICT: project head changed during proposal review")
	}
	return nil
}

func (s Store) auditProposal(ctx context.Context, head Head, p Proposal) (transition, *PixelGuardReport, error) {
	if err := matchBase(head, p.Request); err != nil {
		return transition{}, nil, err
	}
	if p.Base != head.Current {
		return transition{}, nil, errors.New("E_REVISION_CONFLICT: proposal base snapshot differs")
	}
	record, err := s.record(head.ProjectID, head.Current)
	if err != nil {
		return transition{}, nil, err
	}
	before, err := s.restore(record)
	if err != nil {
		return transition{}, nil, err
	}
	effects, err := requestedEffects(ctx, before, p.Request)
	if err != nil {
		return transition{}, nil, err
	}
	delta, err := auditCandidate(before, p.Request, p.Candidate, effects)
	if err != nil {
		return transition{}, nil, err
	}
	_, actualHash, err := proposalDigests(p.Request, p.Candidate)
	if err != nil {
		return transition{}, nil, err
	}
	if p.CandidateDigest != actualHash || !slices.Equal(delta.writes, p.ChangedIDs) || !reflect.DeepEqual(delta.edit, p.Candidate.Edit) {
		return transition{}, nil, errors.New("E_PROPOSAL_INVALID: candidate digest or write list mismatch")
	}
	if p.Version == 2 {
		if err := s.verifyIssued(p); err != nil {
			return transition{}, nil, err
		}
	}
	pixelGuard, err := auditPixelGuard(ctx, p.Request.PixelGuard, before, p.Candidate)
	if err != nil {
		return transition{}, nil, err
	}
	if !reflect.DeepEqual(pixelGuard, p.PixelGuard) {
		return transition{}, nil, errors.New("E_PROPOSAL_INVALID: pixel guard report mismatch")
	}
	return delta, pixelGuard, nil
}

func (s Store) publishRevision(ctx context.Context, head Head, ref RevisionRef) error {
	if s.checkpoint != nil {
		s.checkpoint("before_publish")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	head.Current = ref
	if err := s.publish(ctx, head); err != nil {
		return err
	}
	if s.checkpoint != nil {
		s.checkpoint("after_publish")
	}
	return nil
}

func (s Store) current(ctx context.Context) (Head, pilot.Revision, error) {
	head, err := s.readHead(ctx)
	if err != nil {
		return head, pilot.Revision{}, err
	}
	r, err := s.record(head.ProjectID, head.Current)
	if err != nil {
		return head, pilot.Revision{}, err
	}
	rev, err := s.restore(r)
	return head, rev, err
}

func (s Store) findRequest(ctx context.Context, head Head, id string) (*revisionRecord, error) {
	for ref := &head.Current; ref != nil; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := s.record(head.ProjectID, *ref)
		if err != nil {
			return nil, err
		}
		if (record.Receipt != nil && record.Receipt.RequestID == id) ||
			(record.Restore != nil && record.Restore.Request.RequestID == id) {
			return &record, nil
		}
		ref = record.Parent
	}
	return nil, nil
}

func matchBase(head Head, request Request) error {
	if request.ProjectID != head.ProjectID {
		return errors.New("E_PROJECT_ID: request belongs to a different project")
	}
	if request.BaseRevision != head.Current.Number {
		return fmt.Errorf("E_REVISION_CONFLICT: requested %d, current %d", request.BaseRevision, head.Current.Number)
	}
	if request.PixelGuard != nil && request.PixelGuard.BaseRevisionSHA256 != head.Current.Blob {
		return errors.New("E_REVISION_CONFLICT: pixel guard baseline differs from current snapshot")
	}
	return nil
}

func proposalDigests(request Request, candidate pilot.Revision) (string, string, error) {
	req, err := canonicalJSON(request)
	if err != nil {
		return "", "", err
	}
	frozen, err := canonicalJSON(candidate)
	if err != nil {
		return "", "", err
	}
	if len(frozen) > MaxProposalBytes {
		return "", "", errors.New("E_RESOURCE_LIMIT: frozen proposal exceeds maximum size")
	}
	return digest(req), digest(frozen), nil
}
