package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
)

// OptionalMask preserves explicit JSON null (to clear a mask) vs omission.
type OptionalMask struct {
	Set   bool
	Value *pilot.AlphaMask
}

func (o OptionalMask) IsZero() bool { return !o.Set }

func (o *OptionalMask) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var m pilot.AlphaMask
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	o.Value = &m
	return nil
}

func (o OptionalMask) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// OptionalColorAdjust preserves explicit JSON null (to clear color_adjust) vs omission.
type OptionalColorAdjust struct {
	Set   bool
	Value *pilot.ColorAdjust
}

func (o OptionalColorAdjust) IsZero() bool { return !o.Set }

func (o *OptionalColorAdjust) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var c pilot.ColorAdjust
	if err := json.Unmarshal(data, &c); err != nil {
		return err
	}
	o.Value = &c
	return nil
}

func (o OptionalColorAdjust) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// OptionalEffects preserves explicit JSON null / empty slice (to clear effects) vs omission.
type OptionalEffects struct {
	Set   bool
	Value []pilot.LayerEffect
}

func (o OptionalEffects) IsZero() bool { return !o.Set }

func (o *OptionalEffects) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var effs []pilot.LayerEffect
	if err := json.Unmarshal(data, &effs); err != nil {
		return err
	}
	o.Value = effs
	return nil
}

func (o OptionalEffects) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// LayerTransform specifies a deterministic affine transform applied to an entire layer.
// When OriginX or OriginY is nil, the layer's geometric centroid is used.
type LayerTransform struct {
	TX            float64  `json:"tx,omitempty"`
	TY            float64  `json:"ty,omitempty"`
	ScaleX        float64  `json:"scale_x,omitempty"`
	ScaleY        float64  `json:"scale_y,omitempty"`
	Angle         float64  `json:"angle_degrees,omitempty"`
	OriginX       *float64 `json:"origin_x,omitempty"`
	OriginY       *float64 `json:"origin_y,omitempty"`
	Flip          string   `json:"flip,omitempty"`
	IncludeShapes bool     `json:"include_shapes,omitempty"`
}

func (t LayerTransform) scaleX() float64 {
	if t.ScaleX == 0 {
		return 1
	}
	return t.ScaleX
}

func (t LayerTransform) scaleY() float64 {
	if t.ScaleY == 0 {
		return 1
	}
	return t.ScaleY
}

// BooleanOpSpec defines a 2D boolean path operation between two shapes or inline paths.
type BooleanOpSpec struct {
	Op     string `json:"op"`
	ShapeA string `json:"shape_a"`
	ShapeB string `json:"shape_b"`
}

// GroupStyleEdit updates one or more fields of an existing LayerGroup.
type GroupStyleEdit struct {
	Name             *string             `json:"name,omitempty"`
	ParentID         *string             `json:"parent_id,omitempty"`
	Hidden           *bool               `json:"hidden,omitempty"`
	Locked           *bool               `json:"locked,omitempty"`
	Opacity          *uint16             `json:"opacity_q16,omitempty"`
	BlendMode        *string             `json:"blend_mode,omitempty"`
	ColorSpace       *string             `json:"color_space,omitempty"`
	BlurRadius       *float32            `json:"blur_radius_px,omitempty"`
	ColorAdjust      OptionalColorAdjust `json:"color_adjust,omitzero"`
	ClearColorAdjust bool                `json:"clear_color_adjust,omitempty"`
	Effects          OptionalEffects     `json:"effects,omitzero"`
	ClearEffects     bool                `json:"clear_effects,omitempty"`
	Mask             OptionalMask        `json:"mask,omitzero"`
	ClearMask        bool                `json:"clear_mask,omitempty"`
	LineartTint      OptionalLineartTint `json:"lineart_tint,omitzero"`
	ClearLineartTint bool                `json:"clear_lineart_tint,omitempty"`
	Symmetry         OptionalSymmetry    `json:"symmetry,omitzero"`
	ClearSymmetry    bool                `json:"clear_symmetry,omitempty"`
	Warp             OptionalWarp        `json:"warp,omitzero"`
	ClearWarp        bool                `json:"clear_warp,omitempty"`
}

func (s GroupStyleEdit) hasNonLockChange() bool {
	return s.Name != nil || s.ParentID != nil || s.Hidden != nil || s.Opacity != nil ||
		s.BlendMode != nil || s.ColorSpace != nil || s.BlurRadius != nil ||
		s.ColorAdjust.Set || s.ClearColorAdjust || s.Effects.Set || s.ClearEffects ||
		s.Mask.Set || s.ClearMask || s.LineartTint.Set || s.ClearLineartTint ||
		s.Symmetry.Set || s.ClearSymmetry || s.Warp.Set || s.ClearWarp
}

func validateEditLayerEffects(effects []pilot.LayerEffect) error {
	if len(effects) > pilot.MaxLayerEffects {
		return fmt.Errorf("too many layer effects: %d (max %d)", len(effects), pilot.MaxLayerEffects)
	}
	for i, eff := range effects {
		cp := *eff.Clone()
		if strings.HasPrefix(cp.Color, "$") && len(cp.Color) > 1 {
			cp.Color = "#000000"
		}
		if err := cp.Validate(); err != nil {
			return fmt.Errorf("effect %d: %w", i, err)
		}
	}
	return nil
}

func validateEditAlphaMask(m *pilot.AlphaMask) error {
	if m == nil {
		return nil
	}
	return m.Validate()
}

func validateV0415RequestFields(raw []byte, op string) error {
	switch op {
	case "transform_layer":
		fields, err := objectFields(raw, "op", "part_id", "transform")
		if err != nil {
			return err
		}
		var tf map[string]json.RawMessage
		if err := json.Unmarshal(fields["transform"], &tf); err != nil {
			return err
		}
		if tf == nil {
			return errors.New("transform must be an object")
		}
		for k, v := range tf {
			switch k {
			case "tx", "ty", "scale_x", "scale_y", "angle_degrees", "origin_x", "origin_y", "flip", "include_shapes":
				if string(v) == "null" && k != "origin_x" && k != "origin_y" {
					return fmt.Errorf("transform %s cannot be null", k)
				}
			default:
				return fmt.Errorf("unexpected transform field %q", k)
			}
		}
		return nil
	case "boolean_path":
		fields, err := objectFields(raw, "op", "part_id", "boolean")
		if err != nil {
			return err
		}
		_, err = objectFields(fields["boolean"], "op", "shape_a", "shape_b")
		return err
	case "add_group":
		fields, err := objectFields(raw, "op", "part_id", "group")
		if err != nil {
			return err
		}
		if string(fields["group"]) == "null" {
			return errors.New("group must be an object")
		}
		return nil
	case "remove_group", "remove_symbol":
		_, err := objectFields(raw, "op", "part_id")
		return err
	case "set_group_style":
		fields, err := objectFields(raw, "op", "part_id", "group_style")
		if err != nil {
			return err
		}
		var gs map[string]json.RawMessage
		if err := json.Unmarshal(fields["group_style"], &gs); err != nil {
			return err
		}
		if len(gs) == 0 {
			return errors.New("group_style must be a non-empty object")
		}
		for k := range gs {
			switch k {
			case "name", "parent_id", "hidden", "locked", "opacity_q16", "blend_mode", "color_space",
				"blur_radius_px", "color_adjust", "clear_color_adjust", "effects", "clear_effects", "mask", "clear_mask",
				"lineart_tint", "clear_lineart_tint", "symmetry", "clear_symmetry", "warp", "clear_warp":
			default:
				return fmt.Errorf("unexpected group_style field %q", k)
			}
		}
		return nil
	case "set_layer_group":
		fields, err := objectFields(raw, "op", "part_id", "group_id")
		if err != nil {
			return err
		}
		if string(fields["group_id"]) == "null" {
			return errors.New("group_id must be a string")
		}
		return nil
	case "set_color_adjust":
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		keys := []string{"op", "part_id", "color_adjust"}
		if _, ok := fields["target"]; ok {
			keys = append(keys, "target")
		}
		return requireObjectFields(fields, keys...)
	case "set_effects":
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		keys := []string{"op", "part_id", "effects"}
		if _, ok := fields["target"]; ok {
			keys = append(keys, "target")
		}
		return requireObjectFields(fields, keys...)
	case "add_symbol":
		fields, err := objectFields(raw, "op", "part_id", "symbol")
		if err != nil {
			return err
		}
		if string(fields["symbol"]) == "null" {
			return errors.New("symbol must be an object")
		}
		return nil
	default:
		return fmt.Errorf("E_UNSUPPORTED_OPERATION: %s", op)
	}
}

func validateV0415Op(op EditOperation) error {
	switch op.Op {
	case "transform_layer":
		if op.Transform == nil {
			return errors.New("E_SCHEMA: transform_layer requires transform")
		}
		t := op.Transform
		for _, v := range []float64{t.TX, t.TY, t.ScaleX, t.ScaleY, t.Angle} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return errors.New("E_SCHEMA: transform parameters must be finite")
			}
		}
		if t.OriginX != nil && (math.IsNaN(*t.OriginX) || math.IsInf(*t.OriginX, 0)) {
			return errors.New("E_SCHEMA: transform origin_x must be finite")
		}
		if t.OriginY != nil && (math.IsNaN(*t.OriginY) || math.IsInf(*t.OriginY, 0)) {
			return errors.New("E_SCHEMA: transform origin_y must be finite")
		}
		if t.ScaleX != 0 && (math.Abs(t.ScaleX) < 0.01 || math.Abs(t.ScaleX) > 64) {
			return errors.New("E_SCHEMA: transform scale_x magnitude must be in [0.01, 64]")
		}
		if t.ScaleY != 0 && (math.Abs(t.ScaleY) < 0.01 || math.Abs(t.ScaleY) > 64) {
			return errors.New("E_SCHEMA: transform scale_y magnitude must be in [0.01, 64]")
		}
		switch t.Flip {
		case "", "horizontal", "vertical", "x", "y":
		default:
			return fmt.Errorf("E_SCHEMA: transform unsupported flip %q", t.Flip)
		}
	case "boolean_path":
		if op.Boolean == nil || op.Boolean.ShapeA == "" || op.Boolean.ShapeB == "" {
			return errors.New("E_SCHEMA: boolean_path requires boolean.op, shape_a, and shape_b")
		}
		switch op.Boolean.Op {
		case pilot.BoolUnion, pilot.BoolSubtract, pilot.BoolIntersect, pilot.BoolXOR:
		default:
			return fmt.Errorf("E_SCHEMA: unsupported boolean op %q", op.Boolean.Op)
		}
	case "add_group":
		if op.Group == nil {
			return errors.New("E_SCHEMA: add_group requires group")
		}
		g := op.Group
		if g.ID != "" && g.ID != op.PartID {
			return errors.New("E_SCHEMA: add_group group.id must match part_id")
		}
		if err := pilot.ValidateBlendMode(g.BlendMode); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := pilot.ValidateColorSpace(g.ColorSpace); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := pilot.ValidateBlurRadius(g.BlurRadius); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := validateEditColorAdjust(g.ColorAdjust); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := validateEditLayerEffects(g.Effects); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := validateEditAlphaMask(g.Mask); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := g.LineartTint.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := g.Symmetry.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
		if err := g.Warp.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: add_group: %w", err)
		}
	case "remove_group", "remove_symbol":
	case "set_group_style":
		if op.GroupStyle == nil {
			return errors.New("E_SCHEMA: set_group_style requires group_style")
		}
		gs := op.GroupStyle
		if gs.Name != nil && !validID(*gs.Name, 128) {
			return errors.New("E_SCHEMA: invalid group_style name")
		}
		if gs.ParentID != nil && *gs.ParentID != "" && !validID(*gs.ParentID, 128) {
			return errors.New("E_SCHEMA: invalid group_style parent_id")
		}
		if gs.BlendMode != nil {
			if err := pilot.ValidateBlendMode(*gs.BlendMode); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.ColorSpace != nil {
			if err := pilot.ValidateColorSpace(*gs.ColorSpace); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.BlurRadius != nil {
			if err := pilot.ValidateBlurRadius(*gs.BlurRadius); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.ColorAdjust.Set && gs.ColorAdjust.Value != nil {
			if err := validateEditColorAdjust(gs.ColorAdjust.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.Effects.Set {
			if err := validateEditLayerEffects(gs.Effects.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.Mask.Set && gs.Mask.Value != nil {
			if err := validateEditAlphaMask(gs.Mask.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.LineartTint.Set && gs.LineartTint.Value != nil {
			if err := gs.LineartTint.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.Symmetry.Set && gs.Symmetry.Value != nil {
			if err := gs.Symmetry.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
		if gs.Warp.Set && gs.Warp.Value != nil {
			if err := gs.Warp.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: group_style: %w", err)
			}
		}
	case "set_layer_group":
		if op.GroupID == nil {
			return errors.New("E_SCHEMA: set_layer_group requires group_id")
		}
		if *op.GroupID != "" && !validID(*op.GroupID, 128) {
			return errors.New("E_SCHEMA: invalid group_id")
		}
	case "set_color_adjust":
		if !op.ColorAdjust.Set {
			return errors.New("E_SCHEMA: set_color_adjust requires color_adjust")
		}
		switch op.Target {
		case "", "layer", "mark", "group":
		default:
			return fmt.Errorf("E_SCHEMA: invalid set_color_adjust target %q", op.Target)
		}
		if op.ColorAdjust.Value != nil {
			if err := validateEditColorAdjust(op.ColorAdjust.Value); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
	case "set_effects":
		if !op.Effects.Set {
			return errors.New("E_SCHEMA: set_effects requires effects")
		}
		switch op.Target {
		case "", "layer", "mark", "group":
		default:
			return fmt.Errorf("E_SCHEMA: invalid set_effects target %q", op.Target)
		}
		if err := validateEditLayerEffects(op.Effects.Value); err != nil {
			return fmt.Errorf("E_SCHEMA: %w", err)
		}
	case "add_symbol":
		if op.Symbol == nil || len(op.Symbol.Marks) == 0 {
			return errors.New("E_SCHEMA: add_symbol requires symbol with marks")
		}
		for _, m := range op.Symbol.Marks {
			if m.Symbol != nil {
				return fmt.Errorf("E_SCHEMA: symbol %q mark %q: nested symbols are not supported", op.PartID, m.ID)
			}
		}
		return validateAddedMarks(op.Symbol.Marks)
	}
	return nil
}

func cloneGroups(src []pilot.LayerGroup) []pilot.LayerGroup {
	if len(src) == 0 {
		return nil
	}
	out := make([]pilot.LayerGroup, len(src))
	for i, g := range src {
		out[i] = g.Clone()
	}
	return out
}

func cloneSymbols(src map[string]pilot.Symbol) map[string]pilot.Symbol {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]pilot.Symbol, len(src))
	for id, sym := range src {
		marks := make([]pilot.Mark, len(sym.Marks))
		for i, m := range sym.Marks {
			marks[i] = cloneMark(m)
		}
		out[id] = pilot.Symbol{Marks: marks}
	}
	return out
}

func (e *editEffects) booleanPath(op EditOperation) error {
	spec := op.Boolean
	resolve := func(ref string) (string, error) {
		trimmed := strings.TrimSpace(ref)
		if strings.HasPrefix(trimmed, "M") || strings.HasPrefix(trimmed, "m") {
			return trimmed, nil
		}
		sh, ok := e.shapes[ref]
		if !ok || sh.Path == "" {
			return "", fmt.Errorf("E_ID: shape %q does not exist", ref)
		}
		return sh.Path, nil
	}
	pathA, err := resolve(spec.ShapeA)
	if err != nil {
		return err
	}
	pathB, err := resolve(spec.ShapeB)
	if err != nil {
		return err
	}
	result, err := pilot.BooleanPath(pathA, pathB, spec.Op)
	if err != nil {
		return fmt.Errorf("E_GEOMETRY: %w", err)
	}
	if e.shapes == nil {
		e.shapes = make(map[string]pilot.Shape)
	}
	e.shapes[op.PartID] = pilot.Shape{Path: result}
	return nil
}

func (e *editEffects) addGroup(op EditOperation) error {
	for _, g := range e.groups {
		if g.ID == op.PartID {
			return fmt.Errorf("E_ID: group %q already exists", op.PartID)
		}
	}
	g := op.Group.Clone()
	g.ID = op.PartID
	if g.Name == "" {
		g.Name = op.PartID
	}
	e.groups = append(e.groups, g)
	e.groupsChanged = true
	return nil
}

func (e *editEffects) removeGroup(id string) error {
	idx := -1
	for i, g := range e.groups {
		if g.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("E_ID: group %q does not exist", id)
	}
	if e.groups[idx].Locked {
		return fmt.Errorf("E_LAYER_LOCKED: group %q cannot be removed", id)
	}
	for _, g := range e.groups {
		if g.ParentID == id {
			return fmt.Errorf("E_CONFLICT: group %q still has child group %q", id, g.ID)
		}
	}
	for _, l := range e.layers {
		if l.Group == id {
			return fmt.Errorf("E_CONFLICT: group %q still contains layer %q", id, l.ID)
		}
	}
	e.groups = slices.Delete(e.groups, idx, idx+1)
	e.groupsChanged = true
	return nil
}

func (e *editEffects) setGroupStyle(op EditOperation) error {
	idx := -1
	for i, g := range e.groups {
		if g.ID == op.PartID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("E_ID: group %q does not exist", op.PartID)
	}
	g := &e.groups[idx]
	st := op.GroupStyle
	if g.Locked && st.hasNonLockChange() {
		return fmt.Errorf("E_LAYER_LOCKED: group %q cannot change style", op.PartID)
	}
	if st.Name != nil {
		g.Name = *st.Name
	}
	if st.ParentID != nil {
		g.ParentID = *st.ParentID
	}
	if st.Hidden != nil {
		g.Hidden = *st.Hidden
	}
	if st.Locked != nil {
		g.Locked = *st.Locked
	}
	if st.Opacity != nil {
		v := *st.Opacity
		g.Opacity = &v
	}
	if st.BlendMode != nil {
		g.BlendMode = *st.BlendMode
	}
	if st.ColorSpace != nil {
		g.ColorSpace = *st.ColorSpace
	}
	if st.BlurRadius != nil {
		g.BlurRadius = *st.BlurRadius
	}
	if st.ClearColorAdjust {
		g.ColorAdjust = nil
	} else if st.ColorAdjust.Set {
		if st.ColorAdjust.Value == nil || st.ColorAdjust.Value.IsZero() {
			g.ColorAdjust = nil
		} else {
			g.ColorAdjust = st.ColorAdjust.Value.Clone()
		}
	}
	if st.ClearEffects {
		g.Effects = nil
	} else if st.Effects.Set {
		g.Effects = pilot.CloneLayerEffects(st.Effects.Value)
	}
	if st.ClearMask {
		g.Mask = nil
	} else if st.Mask.Set {
		g.Mask = st.Mask.Value.Clone()
	}
	if st.ClearLineartTint {
		g.LineartTint = nil
	} else if st.LineartTint.Set {
		if st.LineartTint.Value == nil || st.LineartTint.Value.IsZero() {
			g.LineartTint = nil
		} else {
			g.LineartTint = st.LineartTint.Value.Clone()
		}
	}
	if st.ClearSymmetry {
		g.Symmetry = nil
	} else if st.Symmetry.Set {
		g.Symmetry = st.Symmetry.Value.Clone()
	}
	if st.ClearWarp {
		g.Warp = nil
	} else if st.Warp.Set {
		g.Warp = st.Warp.Value.Clone()
	}
	e.groupsChanged = true
	return nil
}

func (e *editEffects) setLayerGroup(op EditOperation) error {
	target := *op.GroupID
	if target != "" {
		found := false
		for _, g := range e.groups {
			if g.ID == target {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("E_ID: group %q does not exist", target)
		}
	}
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ID == op.PartID && !layer.ReferenceOnly {
			if layer.Locked {
				return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change group", op.PartID)
			}
			layer.Group = target
			return nil
		}
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
}

func (e *editEffects) setColorAdjust(op EditOperation) error {
	var val *pilot.ColorAdjust
	if op.ColorAdjust.Value != nil && !op.ColorAdjust.Value.IsZero() {
		val = op.ColorAdjust.Value.Clone()
	}
	tryGroup := func() bool {
		for i := range e.groups {
			if e.groups[i].ID == op.PartID {
				if e.groups[i].Locked {
					return false
				}
				e.groups[i].ColorAdjust = val
				e.groupsChanged = true
				return true
			}
		}
		return false
	}
	switch op.Target {
	case "group":
		for i := range e.groups {
			if e.groups[i].ID == op.PartID {
				if e.groups[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: group %q cannot change color_adjust", op.PartID)
				}
				e.groups[i].ColorAdjust = val
				e.groupsChanged = true
				return nil
			}
		}
		return fmt.Errorf("E_ID: group %q does not exist", op.PartID)
	case "layer":
		for i := range e.layers {
			if e.layers[i].ID == op.PartID && !e.layers[i].ReferenceOnly {
				if e.layers[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change color_adjust", op.PartID)
				}
				e.layers[i].ColorAdjust = val
				return nil
			}
		}
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
	case "mark":
		_, m, err := e.findEditablePaint(op.PartID)
		if err != nil {
			return err
		}
		m.ColorAdjust = val
		return nil
	default:
		if tryGroup() {
			return nil
		}
		for i := range e.groups {
			if e.groups[i].ID == op.PartID && e.groups[i].Locked {
				return fmt.Errorf("E_LAYER_LOCKED: group %q cannot change color_adjust", op.PartID)
			}
		}
		for i := range e.layers {
			if e.layers[i].ID == op.PartID && !e.layers[i].ReferenceOnly {
				if e.layers[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change color_adjust", op.PartID)
				}
				e.layers[i].ColorAdjust = val
				return nil
			}
		}
		_, m, err := e.findEditablePaint(op.PartID)
		if err != nil {
			return err
		}
		m.ColorAdjust = val
		return nil
	}
}

func (e *editEffects) setEffects(op EditOperation) error {
	val := pilot.CloneLayerEffects(op.Effects.Value)
	switch op.Target {
	case "group":
		for i := range e.groups {
			if e.groups[i].ID == op.PartID {
				if e.groups[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: group %q cannot change effects", op.PartID)
				}
				e.groups[i].Effects = val
				e.groupsChanged = true
				return nil
			}
		}
		return fmt.Errorf("E_ID: group %q does not exist", op.PartID)
	case "layer":
		for i := range e.layers {
			if e.layers[i].ID == op.PartID && !e.layers[i].ReferenceOnly {
				if e.layers[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change effects", op.PartID)
				}
				e.layers[i].Effects = val
				return nil
			}
		}
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
	case "mark":
		_, m, err := e.findEditablePaint(op.PartID)
		if err != nil {
			return err
		}
		m.Effects = val
		return nil
	default:
		for i := range e.groups {
			if e.groups[i].ID == op.PartID {
				if e.groups[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: group %q cannot change effects", op.PartID)
				}
				e.groups[i].Effects = val
				e.groupsChanged = true
				return nil
			}
		}
		for i := range e.layers {
			if e.layers[i].ID == op.PartID && !e.layers[i].ReferenceOnly {
				if e.layers[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change effects", op.PartID)
				}
				e.layers[i].Effects = val
				return nil
			}
		}
		_, m, err := e.findEditablePaint(op.PartID)
		if err != nil {
			return err
		}
		m.Effects = val
		return nil
	}
}

func (e *editEffects) addSymbol(op EditOperation) error {
	if e.symbols == nil {
		e.symbols = make(map[string]pilot.Symbol)
	}
	marks := make([]pilot.Mark, len(op.Symbol.Marks))
	for i, m := range op.Symbol.Marks {
		marks[i] = cloneMark(m)
	}
	e.symbols[op.PartID] = pilot.Symbol{Marks: marks}
	e.symbolsChanged = true
	return nil
}

func (e *editEffects) removeSymbol(id string) error {
	if _, ok := e.symbols[id]; !ok {
		return fmt.Errorf("E_ID: symbol %q does not exist", id)
	}
	for _, l := range e.layers {
		for _, m := range l.Marks {
			if m.Symbol != nil && m.Symbol.SymbolID == id {
				return fmt.Errorf("E_CONFLICT: symbol %q is still referenced by mark %q", id, m.ID)
			}
			if m.Dry != nil && m.Dry.StampSymbol == id {
				return fmt.Errorf("E_CONFLICT: symbol %q is still referenced as stamp_symbol by mark %q", id, m.ID)
			}
			if m.Pattern != nil && m.Pattern.Kind == pilot.PatternSymbol && m.Pattern.SymbolID == id {
				return fmt.Errorf("E_CONFLICT: symbol %q is still referenced as pattern symbol by mark %q", id, m.ID)
			}
		}
	}
	delete(e.symbols, id)
	e.symbolsChanged = true
	return nil
}

func (e *editEffects) transformLayer(before pilot.Revision, op EditOperation) error {
	layerIdx := -1
	for i := range e.layers {
		if e.layers[i].ID == op.PartID && !e.layers[i].ReferenceOnly {
			layerIdx = i
			break
		}
	}
	if layerIdx < 0 {
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
	}
	layer := &e.layers[layerIdx]
	if layer.Locked {
		return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot be transformed", op.PartID)
	}

	tf := *op.Transform
	sx, sy := tf.scaleX(), tf.scaleY()
	var ox, oy float64
	if tf.OriginX == nil || tf.OriginY == nil {
		// Compute layer centroid from current revision state.
		curRev := before
		curRev.Shapes = e.shapes
		curRev.Groups = e.groups
		curRev.Symbols = e.symbols
		curRev.Layers = e.layers
		report := pilot.InspectGeometry(curRev)
		for _, lb := range report.Layers {
			if lb.ID == layer.ID && !lb.Bounds.Empty {
				ox, oy = lb.Bounds.Centroid[0], lb.Bounds.Centroid[1]
				break
			}
		}
	}
	if tf.OriginX != nil {
		ox = *tf.OriginX
	}
	if tf.OriginY != nil {
		oy = *tf.OriginY
	}

	sin, cos := math.Sincos(tf.Angle * math.Pi / 180.0)
	flipX, flipY := 1.0, 1.0
	switch tf.Flip {
	case "horizontal", "x":
		flipX = -1.0
	case "vertical", "y":
		flipY = -1.0
	}
	effSX := sx * flipX
	effSY := sy * flipY
	avgScale := 0.5 * (math.Abs(sx) + math.Abs(sy))

	fn := func(x, y float64) (float64, float64) {
		u := (x - ox) * effSX
		v := (y - oy) * effSY
		rx := u*cos - v*sin
		ry := u*sin + v*cos
		return ox + rx + tf.TX, oy + ry + tf.TY
	}
	mapPath := func(p string) (string, error) {
		if p == "" {
			return "", nil
		}
		ep, err := pilot.ParseEditablePath(p)
		if err != nil {
			return "", err
		}
		for i := range ep {
			for j, pt := range ep[i].Points {
				nx, ny := fn(float64(pt.X), float64(pt.Y))
				if math.IsNaN(nx) || math.IsInf(nx, 0) || math.IsNaN(ny) || math.IsInf(ny, 0) ||
					math.Abs(nx) > pilot.PathCoordinateLimit || math.Abs(ny) > pilot.PathCoordinateLimit {
					return "", fmt.Errorf("transformed path coordinates exceed ±%d px", pilot.PathCoordinateLimit)
				}
				ep[i].Points[j] = pilot.PathPoint{X: float32(nx), Y: float32(ny)}
			}
		}
		return ep.String(), nil
	}

	// Determine which shapes are exclusively referenced by this layer.
	sharedShapes := make(map[string]bool)
	for li, other := range e.layers {
		if li == layerIdx {
			continue
		}
		for _, m := range other.Marks {
			for _, sid := range m.ShapeInputs() {
				if sid != "" {
					sharedShapes[sid] = true
				}
			}
		}
	}
	for _, g := range e.groups {
		if g.Mask != nil && g.Mask.Kind == pilot.MaskShape && g.Mask.Shape != "" {
			sharedShapes[g.Mask.Shape] = true
		}
	}
	transformedShapes := make(map[string]bool)

	for mi := range layer.Marks {
		m := cloneMark(layer.Marks[mi])
		if m.Source != "" {
			sh, ok := e.shapes[m.Source]
			if !ok || sh.Path == "" {
				return fmt.Errorf("E_GEOMETRY: mark %q references missing source shape %q", m.ID, m.Source)
			}
			if tf.IncludeShapes && !sharedShapes[m.Source] {
				if !transformedShapes[m.Source] {
					np, err := mapPath(sh.Path)
					if err != nil {
						return fmt.Errorf("E_GEOMETRY: shape %q: %w", m.Source, err)
					}
					sh.Path = np
					sh.Primitive = nil
					e.shapes[m.Source] = sh
					transformedShapes[m.Source] = true
				}
			} else {
				np, err := mapPath(sh.Path)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
				}
				m.Path = np
				m.Source = ""
			}
		} else if m.Path != "" {
			np, err := mapPath(m.Path)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
			}
			m.Path = np
		}
		if m.OverridePath != "" {
			np, err := mapPath(m.OverridePath)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q override: %w", m.ID, err)
			}
			m.OverridePath = np
		}
		if m.Gradient != nil {
			m.Gradient = pilot.TransformGradient(m.Gradient, fn, avgScale, tf.Angle, tf.Flip)
		}
		if m.Pressure != nil {
			p := m.Pressure.Clone()
			for si, s := range p.Samples {
				nx, ny := fn(s[0], s[1])
				p.Samples[si] = pilot.PressureSample{nx, ny, s[2]}
			}
			if avgScale != 1 {
				p.MaxWidth = min(float64(pilot.MaxStrokeWidth), p.MaxWidth*avgScale)
			}
			if p.Brush == pilot.PressureFlatBrush {
				ang := p.TipAngle
				if tf.Flip != "" {
					ang = flipAngle(ang, tf.Flip)
				}
				if tf.Angle != 0 {
					ang = normalizeAngle180(ang + tf.Angle)
				}
				p.TipAngle = ang
			}
			m.Pressure = p
		}
		if m.Hatch != nil {
			nh, err := pilot.TransformHatch(m.Hatch, fn, avgScale, tf.Angle, tf.Flip)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q hatch: %w", m.ID, err)
			}
			m.Hatch = nh
		}
		if m.Dry != nil {
			nd, err := pilot.TransformDryBrush(m.Dry, fn, avgScale, tf.Angle, tf.Flip)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q dry brush: %w", m.ID, err)
			}
			m.Dry = nd
		}
		if m.Mask != nil {
			nm := m.Mask.Transform(fn)
			if nm.Feather > 0 && avgScale != 1 {
				nm.Feather = float32(min(float64(pilot.MaxBlurRadius), float64(nm.Feather)*avgScale))
			}
			if nm.Kind == pilot.MaskShape && nm.Shape != "" && !tf.IncludeShapes {
				if sh, ok := e.shapes[nm.Shape]; ok && sh.Path != "" {
					np, err := mapPath(sh.Path)
					if err != nil {
						return fmt.Errorf("E_GEOMETRY: mark %q mask: %w", m.ID, err)
					}
					nm.Path = np
					nm.Shape = ""
				}
			}
			m.Mask = nm
		}
		if m.Text != nil {
			nt := m.Text.Clone()
			nx, ny := fn(nt.X, nt.Y)
			nt.X, nt.Y = nx, ny
			nt.Size *= math.Abs(sy)
			nt.LetterSpacing *= math.Abs(sx)
			if nt.MaxWidth > 0 {
				nt.MaxWidth *= math.Abs(sx)
			}
			if nt.OutlineWidth > 0 && avgScale != 1 {
				nt.OutlineWidth *= float32(avgScale)
			}
			follow := nt.FollowPath
			if nt.FollowShape != "" && !tf.IncludeShapes {
				if sh, ok := e.shapes[nt.FollowShape]; ok && sh.Path != "" {
					follow = sh.Path
					nt.FollowShape = ""
				}
			}
			if follow != "" {
				np, err := mapPath(follow)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: mark %q text follow_path: %w", m.ID, err)
				}
				nt.FollowPath = np
			}
			m.Text = nt
		}
		if m.Smudge != nil {
			ns, err := m.Smudge.Transform(fn, avgScale)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q smudge: %w", m.ID, err)
			}
			m.Smudge = ns
		}
		if m.Speedlines != nil {
			m.Speedlines = m.Speedlines.Transform(fn, avgScale, tf.Angle, tf.Flip)
		}
		if m.Pattern != nil {
			m.Pattern = m.Pattern.Transform(fn, avgScale, tf.Angle, tf.Flip)
		}
		if m.Symmetry != nil {
			m.Symmetry = m.Symmetry.Transform(fn, avgScale, tf.Angle, tf.Flip)
		}
		if m.Image != nil {
			ni := m.Image.Clone()
			cx, cy := fn(ni.X+ni.Width*0.5, ni.Y+ni.Height*0.5)
			w := ni.Width * math.Abs(sx)
			h := ni.Height * math.Abs(sy)
			ni.X = cx - w*0.5
			ni.Y = cy - h*0.5
			ni.Width = w
			ni.Height = h
			ang := ni.Angle
			if tf.Flip != "" {
				ang = -ang
			}
			if tf.Angle != 0 {
				ang = normalizeAngle180(ang + tf.Angle)
			}
			ni.Angle = ang
			m.Image = ni
		}
		if m.Symbol != nil {
			m.Symbol = pilot.TransformSymbolStamp(m.Symbol, fn, avgScale, tf.Angle, tf.Flip)
		}
		if m.Ribbon != nil {
			nr, err := m.Ribbon.Transform(fn, avgScale)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q ribbon: %w", m.ID, err)
			}
			m.Ribbon = nr
		}
		if m.ArtBrush != nil {
			na, err := m.ArtBrush.Transform(fn, avgScale)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q art_brush: %w", m.ID, err)
			}
			m.ArtBrush = na
		}
		if m.PathBlend != nil {
			nb := m.PathBlend.Clone()
			if nb.ShapeA != "" && !tf.IncludeShapes {
				if sh, ok := e.shapes[nb.ShapeA]; ok && sh.Path != "" {
					nb.PathA = sh.Path
					nb.ShapeA = ""
				}
			}
			if nb.ShapeB != "" && !tf.IncludeShapes {
				if sh, ok := e.shapes[nb.ShapeB]; ok && sh.Path != "" {
					nb.PathB = sh.Path
					nb.ShapeB = ""
				}
			}
			nb, err := nb.Transform(fn, avgScale)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q path_blend: %w", m.ID, err)
			}
			m.PathBlend = nb
		}
		if m.Bubble != nil {
			nb, err := m.Bubble.Transform(fn, avgScale)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q speech_bubble: %w", m.ID, err)
			}
			m.Bubble = nb
		}
		if len(m.Effects) > 0 {
			ne := pilot.CloneLayerEffects(m.Effects)
			for ei := range ne {
				ex := float64(ne[ei].OffsetX) * effSX
				ey := float64(ne[ei].OffsetY) * effSY
				ne[ei].OffsetX = float32(ex*cos - ey*sin)
				ne[ei].OffsetY = float32(ex*sin + ey*cos)
				if ne[ei].BlurRadius > 0 && avgScale != 1 {
					ne[ei].BlurRadius = float32(min(float64(pilot.MaxBlurRadius), float64(ne[ei].BlurRadius)*avgScale))
				}
				if ne[ei].Spread > 0 && avgScale != 1 {
					ne[ei].Spread = float32(min(float64(pilot.MaxEffectSpread), float64(ne[ei].Spread)*avgScale))
				}
			}
			m.Effects = ne
		}
		layer.Marks[mi] = m
	}
	if layer.Symmetry != nil {
		layer.Symmetry = layer.Symmetry.Transform(fn, avgScale, tf.Angle, tf.Flip)
	}
	return nil
}

func resolveGroupForAudit(g pilot.LayerGroup, shapes map[string]pilot.Shape, palette map[string]string) pilot.LayerGroup {
	cp := g.Clone()
	if cp.ColorAdjust != nil {
		if resolved, err := cp.ColorAdjust.ResolvePalette(palette); err == nil {
			cp.ColorAdjust = resolved
		}
	}
	if len(cp.Effects) > 0 {
		if resolved, err := pilot.ResolveLayerEffects(cp.Effects, palette); err == nil {
			cp.Effects = resolved
		}
	}
	if cp.Mask != nil && cp.Mask.Kind == pilot.MaskShape && cp.Mask.Shape != "" {
		if sh, ok := shapes[cp.Mask.Shape]; ok && sh.Path != "" {
			cp.Mask.Path = sh.Path
		}
	}
	return cp
}

func groupsMatch(after, want []pilot.LayerGroup, shapes map[string]pilot.Shape, palette map[string]string) bool {
	if len(after) != len(want) {
		return false
	}
	for i := range want {
		if !after[i].Equal(resolveGroupForAudit(want[i], shapes, palette)) {
			return false
		}
	}
	return true
}

func layerMaskMatches(after, want *pilot.AlphaMask, shapes map[string]pilot.Shape) bool {
	if want == nil || after == nil {
		return after.Equal(want)
	}
	cp := want.Clone()
	if cp.Kind == pilot.MaskShape && cp.Shape != "" {
		if sh, ok := shapes[cp.Shape]; ok && sh.Path != "" {
			cp.Path = sh.Path
		}
	}
	return after.Equal(cp)
}

func layersMatch(after, want []pilot.Layer, shapes map[string]pilot.Shape, palette map[string]string) bool {
	if len(after) != len(want) {
		return false
	}
	for i := range want {
		a, b := after[i], want[i]
		if !layerMaskMatches(a.Mask, b.Mask, shapes) {
			return false
		}
		if b.ColorAdjust != nil {
			if resolved, err := b.ColorAdjust.ResolvePalette(palette); err == nil {
				b.ColorAdjust = resolved
			}
		}
		if len(b.Effects) > 0 {
			if resolved, err := pilot.ResolveLayerEffects(b.Effects, palette); err == nil {
				b.Effects = resolved
			}
		}
		a.Mask, b.Mask = nil, nil
		if a.ID != b.ID || a.Name != b.Name || a.Alternate != b.Alternate || a.Hidden != b.Hidden ||
			a.ReferenceOnly != b.ReferenceOnly || a.Locked != b.Locked ||
			a.VariantGroup != b.VariantGroup || a.VariantName != b.VariantName ||
			!layerStyleEqual(a, b) || len(a.Marks) != len(b.Marks) {
			return false
		}
		for j := range b.Marks {
			if !markStructEqual(a.Marks[j], b.Marks[j]) {
				return false
			}
		}
	}
	return true
}

func markStructEqual(a, b pilot.Mark) bool {
	// Compare marks cleanly including all v0.4.15 and v0.4.25 fields.
	return a.ID == b.ID && a.Stage == b.Stage && a.Source == b.Source &&
		a.Clip == b.Clip && slices.Equal(a.Clips, b.Clips) &&
		slices.Equal(a.OccludedBy, b.OccludedBy) && a.Path == b.Path &&
		a.OverridePath == b.OverridePath && a.Color == b.Color &&
		a.Gradient.Equal(b.Gradient) &&
		optionalU16Eq(a.Opacity, b.Opacity) && a.BlendMode == b.BlendMode &&
		a.BlurRadius == b.BlurRadius && a.Texture.Equal(b.Texture) &&
		a.Stroke == b.Stroke && a.StrokeCap == b.StrokeCap &&
		a.StrokeJoin == b.StrokeJoin && slices.Equal(a.StrokeDash, b.StrokeDash) &&
		a.FillRule == b.FillRule &&
		reflect.DeepEqual(a.Pressure, b.Pressure) &&
		reflect.DeepEqual(a.Hatch, b.Hatch) &&
		a.Dry.Equal(b.Dry) &&
		a.Mask.Equal(b.Mask) && a.ColorAdjust.Equal(b.ColorAdjust) &&
		pilot.LayerEffectsEqual(a.Effects, b.Effects) &&
		a.Symbol.Equal(b.Symbol) && a.Text.Equal(b.Text) && a.Image.Equal(b.Image) &&
		a.Smudge.Equal(b.Smudge) && a.Pattern.Equal(b.Pattern) &&
		a.Speedlines.Equal(b.Speedlines) && a.Symmetry.Equal(b.Symmetry) &&
		a.Warp.Equal(b.Warp) && a.Ribbon.Equal(b.Ribbon) &&
		a.ArtBrush.Equal(b.ArtBrush) && a.PathBlend.Equal(b.PathBlend) &&
		a.Bubble.Equal(b.Bubble)
}

func optionalU16Eq(a, b *uint16) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func symbolsEqual(a, b map[string]pilot.Symbol) bool {
	if len(a) != len(b) {
		return false
	}
	for id, sa := range a {
		sb, ok := b[id]
		if !ok || len(sa.Marks) != len(sb.Marks) {
			return false
		}
		for i := range sa.Marks {
			if !markStructEqual(sa.Marks[i], sb.Marks[i]) {
				return false
			}
		}
	}
	return true
}
