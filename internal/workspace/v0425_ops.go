package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
)

// OptionalLineartTint preserves explicit JSON null (to clear lineart_tint) vs omission.
type OptionalLineartTint struct {
	Set   bool
	Value *pilot.LineartTintSpec
}

func (o OptionalLineartTint) IsZero() bool { return !o.Set }

func (o *OptionalLineartTint) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var spec pilot.LineartTintSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		return err
	}
	o.Value = &spec
	return nil
}

func (o OptionalLineartTint) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// OptionalSymmetry preserves explicit JSON null (to clear symmetry) vs omission.
type OptionalSymmetry struct {
	Set   bool
	Value *pilot.SymmetrySpec
}

func (o OptionalSymmetry) IsZero() bool { return !o.Set }

func (o *OptionalSymmetry) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var spec pilot.SymmetrySpec
	if err := json.Unmarshal(data, &spec); err != nil {
		return err
	}
	o.Value = &spec
	return nil
}

func (o OptionalSymmetry) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// OptionalWarp preserves explicit JSON null (to clear warp) vs omission.
type OptionalWarp struct {
	Set   bool
	Value *pilot.WarpSpec
}

func (o OptionalWarp) IsZero() bool { return !o.Set }

func (o *OptionalWarp) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(bytes.TrimSpace(data)) == "null" {
		o.Value = nil
		return nil
	}
	var spec pilot.WarpSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		return err
	}
	o.Value = &spec
	return nil
}

func (o OptionalWarp) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// ExpandStrokeSpec defines the input source for the expand_stroke edit op.
type ExpandStrokeSpec struct {
	SourceShape    string                `json:"source_shape,omitempty"`
	Path           string                `json:"path,omitempty"`
	StrokeWidth    float32               `json:"stroke_width,omitempty"`
	StrokeCap      string                `json:"stroke_cap,omitempty"`
	StrokeJoin     string                `json:"stroke_join,omitempty"`
	StrokeDash     []float32             `json:"stroke_dash,omitempty"`
	PressureStroke *pilot.PressureStroke `json:"pressure_stroke,omitempty"`
	LayerID        string                `json:"layer_id,omitempty"`
	MarkIndex      *int                  `json:"mark_index,omitempty"`
}

// validateEditColorAdjust validates ColorAdjust while allowing "$token" palette refs in GradientMap.
func validateEditColorAdjust(c *pilot.ColorAdjust) error {
	if c == nil {
		return nil
	}
	cp := c.Clone()
	for i := range cp.GradientMap {
		if strings.HasPrefix(cp.GradientMap[i].Color, "$") && len(cp.GradientMap[i].Color) > 1 {
			cp.GradientMap[i].Color = "#000000"
		}
	}
	return cp.Validate()
}

// validateEditPatternFill validates PatternFill while allowing "$token" palette refs in Foreground/Background.
func validateEditPatternFill(p *pilot.PatternFill) error {
	if p == nil {
		return nil
	}
	cp := p.Clone()
	if strings.HasPrefix(cp.Foreground, "$") && len(cp.Foreground) > 1 {
		cp.Foreground = "#000000"
	}
	if strings.HasPrefix(cp.Background, "$") && len(cp.Background) > 1 {
		cp.Background = "#ffffff"
	}
	return cp.Validate()
}

func validateV0425RequestFields(raw []byte, op string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	switch op {
	case "flood_fill":
		keys := []string{"op", "part_id", "flood_fill"}
		if _, ok := fields["layer_id"]; ok {
			if string(fields["layer_id"]) == "null" {
				return errors.New("flood_fill layer_id must be a string")
			}
			keys = append(keys, "layer_id")
		}
		if fm, ok := fields["fill_mark"]; ok {
			if string(fm) == "null" {
				return errors.New("flood_fill fill_mark must be an object")
			}
			wrapped := append(append([]byte{'['}, fm...), ']')
			if err := markFields(wrapped); err != nil {
				return err
			}
			keys = append(keys, "fill_mark")
		}
		if err := requireObjectFields(fields, keys...); err != nil {
			return err
		}
		if string(fields["flood_fill"]) == "null" {
			return errors.New("flood_fill options must be an object")
		}
		return nil

	case "expand_stroke":
		if err := requireObjectFields(fields, "op", "part_id", "expand_stroke"); err != nil {
			return err
		}
		if string(fields["expand_stroke"]) == "null" {
			return errors.New("expand_stroke must be an object")
		}
		var spec map[string]json.RawMessage
		if err := json.Unmarshal(fields["expand_stroke"], &spec); err != nil {
			return err
		}
		if len(spec) == 0 {
			return errors.New("expand_stroke must be a non-empty object")
		}
		for k, v := range spec {
			switch k {
			case "source_shape", "path", "stroke_width", "stroke_cap", "stroke_join", "stroke_dash",
				"pressure_stroke", "layer_id", "mark_index":
				if string(v) == "null" {
					return fmt.Errorf("expand_stroke %s cannot be null", k)
				}
			default:
				return fmt.Errorf("unexpected expand_stroke field %q", k)
			}
		}
		return nil

	case "warp_layer":
		keys := []string{"op", "part_id"}
		if w, ok := fields["warp"]; ok {
			if string(w) == "null" {
				return errors.New("warp_layer warp cannot be null (use clear_warp: true)")
			}
			keys = append(keys, "warp")
		}
		if d, ok := fields["destructive"]; ok {
			if string(d) != "true" && string(d) != "false" {
				return errors.New("warp_layer destructive must be a boolean")
			}
			keys = append(keys, "destructive")
		}
		if cw, ok := fields["clear_warp"]; ok {
			if string(cw) != "true" && string(cw) != "false" {
				return errors.New("warp_layer clear_warp must be a boolean")
			}
			keys = append(keys, "clear_warp")
		}
		return requireObjectFields(fields, keys...)

	case "split_symmetry":
		keys := []string{"op", "part_id", "target_layer_id"}
		if s, ok := fields["symmetry"]; ok {
			if string(s) == "null" {
				return errors.New("split_symmetry symmetry cannot be null")
			}
			keys = append(keys, "symmetry")
		}
		if n, ok := fields["target_layer_name"]; ok {
			if string(n) == "null" {
				return errors.New("split_symmetry target_layer_name must be a string")
			}
			keys = append(keys, "target_layer_name")
		}
		if c, ok := fields["clear_source_symmetry"]; ok {
			if string(c) != "true" && string(c) != "false" {
				return errors.New("split_symmetry clear_source_symmetry must be a boolean")
			}
			keys = append(keys, "clear_source_symmetry")
		}
		if err := requireObjectFields(fields, keys...); err != nil {
			return err
		}
		if string(fields["target_layer_id"]) == "null" {
			return errors.New("split_symmetry target_layer_id must be a string")
		}
		return nil

	case "set_lineart_tint":
		keys := []string{"op", "part_id", "lineart_tint"}
		if t, ok := fields["target"]; ok {
			if string(t) == "null" {
				return errors.New("set_lineart_tint target must be a string")
			}
			keys = append(keys, "target")
		}
		return requireObjectFields(fields, keys...)

	default:
		return fmt.Errorf("E_UNSUPPORTED_OPERATION: %s", op)
	}
}

func validateV0425Op(op EditOperation) error {
	switch op.Op {
	case "flood_fill":
		if op.FloodFill == nil {
			return errors.New("E_SCHEMA: flood_fill requires flood_fill options")
		}
		if math.IsNaN(op.FloodFill.SeedX) || math.IsInf(op.FloodFill.SeedX, 0) ||
			math.IsNaN(op.FloodFill.SeedY) || math.IsInf(op.FloodFill.SeedY, 0) {
			return errors.New("E_SCHEMA: flood_fill seed coordinates must be finite")
		}
		if op.FloodFill.GapClosePx < 0 || op.FloodFill.GapClosePx > pilot.MaxFloodGapClosePx {
			return fmt.Errorf("E_SCHEMA: flood_fill gap_close_px must be in [0, %d]", pilot.MaxFloodGapClosePx)
		}
		if op.FloodFill.ExpandPx < pilot.MinFloodExpandPx || op.FloodFill.ExpandPx > pilot.MaxFloodExpandPx {
			return fmt.Errorf("E_SCHEMA: flood_fill expand_px must be in [%d, %d]", pilot.MinFloodExpandPx, pilot.MaxFloodExpandPx)
		}
		if (op.LayerID != "") != (op.FillMark != nil) {
			return errors.New("E_SCHEMA: flood_fill layer_id and fill_mark must both be provided or both omitted")
		}
		if op.FillMark != nil {
			if !validID(op.LayerID, 128) {
				return errors.New("E_SCHEMA: invalid flood_fill layer_id")
			}
			m := cloneMark(*op.FillMark)
			if m.Source == "" {
				m.Source = op.PartID
			}
			if m.Stage == "" {
				m.Stage = pilot.Base
			}
			if m.Source != op.PartID || m.Path != "" {
				return errors.New("E_SCHEMA: flood_fill fill_mark must reference part_id via source (and omit path)")
			}
			return validateAddedMarks([]pilot.Mark{m})
		}
		return nil

	case "expand_stroke":
		if op.ExpandStroke == nil {
			return errors.New("E_SCHEMA: expand_stroke requires expand_stroke spec")
		}
		s := op.ExpandStroke
		hasLayer := s.LayerID != ""
		hasPress := s.PressureStroke != nil
		hasPathOrShape := s.SourceShape != "" || s.Path != ""
		modes := 0
		if hasLayer {
			modes++
		}
		if hasPress {
			modes++
		}
		if hasPathOrShape {
			modes++
		}
		if modes != 1 {
			return errors.New("E_SCHEMA: expand_stroke requires exactly one of layer_id, pressure_stroke, or source_shape/path")
		}
		if s.SourceShape != "" && s.Path != "" {
			return errors.New("E_SCHEMA: expand_stroke cannot set both source_shape and path")
		}
		if hasLayer {
			if !validID(s.LayerID, 128) {
				return errors.New("E_SCHEMA: invalid expand_stroke layer_id")
			}
			if s.MarkIndex != nil && *s.MarkIndex < 0 {
				return errors.New("E_SCHEMA: expand_stroke mark_index must be >= 0")
			}
		}
		if hasPress {
			if err := s.PressureStroke.ValidateForEditing(); err != nil {
				return protocolError(err)
			}
		}
		if hasPathOrShape {
			if !(s.StrokeWidth > 0 && s.StrokeWidth <= pilot.MaxStrokeWidth) {
				return fmt.Errorf("E_SCHEMA: expand_stroke stroke_width must be in (0, %d]", pilot.MaxStrokeWidth)
			}
		}
		if err := pilot.ValidateStrokeStyle(s.StrokeCap, s.StrokeJoin, s.StrokeDash); err != nil {
			return fmt.Errorf("E_SCHEMA: expand_stroke: %w", err)
		}
		return nil

	case "warp_layer":
		if op.ClearWarp {
			if op.Warp != nil || op.Destructive {
				return errors.New("E_SCHEMA: warp_layer with clear_warp cannot also set warp or destructive")
			}
			return nil
		}
		if op.Warp == nil {
			return errors.New("E_SCHEMA: warp_layer requires warp or clear_warp=true")
		}
		if err := op.Warp.Validate(); err != nil {
			return fmt.Errorf("E_SCHEMA: warp_layer: %w", err)
		}
		return nil

	case "split_symmetry":
		if !validID(op.TargetLayerID, 128) {
			return errors.New("E_SCHEMA: split_symmetry requires a valid target_layer_id")
		}
		if op.TargetLayerName != "" && !validID(op.TargetLayerName, 128) {
			return errors.New("E_SCHEMA: invalid split_symmetry target_layer_name")
		}
		if op.Symmetry != nil {
			if err := op.Symmetry.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: split_symmetry: %w", err)
			}
		}
		return nil

	case "set_lineart_tint":
		if !op.LineartTint.Set {
			return errors.New("E_SCHEMA: set_lineart_tint requires lineart_tint")
		}
		switch op.Target {
		case "", "layer", "group":
		default:
			return fmt.Errorf("E_SCHEMA: invalid set_lineart_tint target %q", op.Target)
		}
		if op.LineartTint.Value != nil {
			if err := op.LineartTint.Value.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		return nil
	}
	return nil
}

func (e *editEffects) buildCurrentRevision(before pilot.Revision) (pilot.Revision, error) {
	base := before
	if e.canvasResized {
		base.Width = e.width
		base.Height = e.height
	}
	if e.briefChanged {
		base.Brief = e.brief
	}
	if e.paletteChanged {
		base.Brief.Palette = e.palette
	}
	if e.perspectiveChanged {
		base.Perspective = e.perspective.Clone()
	}
	if e.groupsChanged {
		base.Groups = e.groups
	}
	if e.symbolsChanged {
		base.Symbols = e.symbols
	}
	return base.RebuildDrawing(e.shapes, e.layers)
}

func (e *editEffects) floodFill(ctx context.Context, before pilot.Revision, op EditOperation) error {
	curRev, err := e.buildCurrentRevision(before)
	if err != nil {
		return fmt.Errorf("E_GEOMETRY: flood_fill snapshot: %w", err)
	}
	res, err := pilot.FloodFillFromRevision(ctx, curRev, *op.FloodFill)
	if err != nil {
		return err
	}
	if e.shapes == nil {
		e.shapes = make(map[string]pilot.Shape)
	}
	e.shapes[op.PartID] = pilot.Shape{Path: res.Path}

	if op.FillMark != nil {
		layerIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool {
			return l.ID == op.LayerID && !l.ReferenceOnly
		})
		if layerIdx < 0 {
			return fmt.Errorf("E_ID: drawing layer %q does not exist", op.LayerID)
		}
		if e.layers[layerIdx].Locked {
			return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot accept flood_fill mark", op.LayerID)
		}
		m := cloneMark(*op.FillMark)
		m.Source = op.PartID
		if m.Stage == "" {
			m.Stage = pilot.Base
		}
		if err := reserveMarkIDs(e.usedDrawingIDs(), []pilot.Mark{m}); err != nil {
			return err
		}
		e.layers[layerIdx].Marks = append(e.layers[layerIdx].Marks, m)
	}
	return nil
}

func (e *editEffects) expandStroke(op EditOperation) error {
	spec := op.ExpandStroke
	var expanded string
	var err error

	switch {
	case spec.LayerID != "":
		layerIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == spec.LayerID })
		if layerIdx < 0 {
			return fmt.Errorf("E_ID: layer %q does not exist", spec.LayerID)
		}
		markIdx := 0
		if spec.MarkIndex != nil {
			markIdx = *spec.MarkIndex
		}
		if markIdx < 0 || markIdx >= len(e.layers[layerIdx].Marks) {
			return fmt.Errorf("E_ID: layer %q has no mark at index %d", spec.LayerID, markIdx)
		}
		m := e.layers[layerIdx].Marks[markIdx]
		if m.Pressure != nil {
			expanded, err = pilot.ExpandPressureStrokePath(m.Pressure)
		} else {
			pathData := m.Path
			if m.Source != "" {
				sh, ok := e.shapes[m.Source]
				if !ok || sh.Path == "" {
					return fmt.Errorf("E_ID: shape %q does not exist", m.Source)
				}
				pathData = sh.Path
			}
			if pathData == "" {
				return fmt.Errorf("E_GEOMETRY: mark %q has no path to expand", m.ID)
			}
			w := m.Stroke
			if spec.StrokeWidth > 0 {
				w = spec.StrokeWidth
			}
			if w <= 0 {
				return fmt.Errorf("E_GEOMETRY: mark %q has stroke width 0; specify expand_stroke.stroke_width", m.ID)
			}
			capStyle := m.StrokeCap
			if spec.StrokeCap != "" {
				capStyle = spec.StrokeCap
			}
			joinStyle := m.StrokeJoin
			if spec.StrokeJoin != "" {
				joinStyle = spec.StrokeJoin
			}
			dash := m.StrokeDash
			if len(spec.StrokeDash) > 0 {
				dash = spec.StrokeDash
			}
			expanded, err = pilot.ExpandStrokePath(pathData, w, capStyle, joinStyle, dash)
		}

	case spec.PressureStroke != nil:
		expanded, err = pilot.ExpandPressureStrokePath(spec.PressureStroke)

	default:
		pathData := spec.Path
		if spec.SourceShape != "" {
			sh, ok := e.shapes[spec.SourceShape]
			if !ok || sh.Path == "" {
				return fmt.Errorf("E_ID: shape %q does not exist", spec.SourceShape)
			}
			pathData = sh.Path
		}
		expanded, err = pilot.ExpandStrokePath(pathData, spec.StrokeWidth, spec.StrokeCap, spec.StrokeJoin, spec.StrokeDash)
	}

	if err != nil {
		return fmt.Errorf("E_GEOMETRY: expand_stroke: %w", err)
	}
	if e.shapes == nil {
		e.shapes = make(map[string]pilot.Shape)
	}
	e.shapes[op.PartID] = pilot.Shape{Path: expanded}
	return nil
}

func (e *editEffects) warpLayer(before pilot.Revision, op EditOperation) error {
	layerIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool {
		return l.ID == op.PartID && !l.ReferenceOnly
	})
	if layerIdx < 0 {
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
	}
	layer := &e.layers[layerIdx]
	if layer.Locked {
		return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot be warped", op.PartID)
	}
	if op.ClearWarp {
		layer.Warp = nil
		return nil
	}
	if !op.Destructive {
		layer.Warp = op.Warp.Clone()
		return nil
	}

	defaultRect := [4]float64{0, 0, float64(before.Width), float64(before.Height)}
	w := op.Warp
	warpFn := func(x, y float64) (float64, float64) {
		return w.Forward(x, y, defaultRect)
	}
	warpPathFn := func(p string) (string, error) {
		if p == "" {
			return "", nil
		}
		return w.WarpPath(p, defaultRect)
	}

	for mi := range layer.Marks {
		m := cloneMark(layer.Marks[mi])
		if err := warpMarkInPlace(&m, e.shapes, warpFn, warpPathFn); err != nil {
			return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
		}
		layer.Marks[mi] = m
	}
	layer.Warp = nil
	return nil
}

func warpMarkInPlace(
	m *pilot.Mark,
	shapes map[string]pilot.Shape,
	warpFn func(x, y float64) (float64, float64),
	warpPathFn func(string) (string, error),
) error {
	if m.Source != "" {
		sh, ok := shapes[m.Source]
		if !ok || sh.Path == "" {
			return fmt.Errorf("missing source shape %q", m.Source)
		}
		wp, err := warpPathFn(sh.Path)
		if err != nil {
			return err
		}
		m.Path = wp
		m.Source = ""
	} else if m.Path != "" {
		wp, err := warpPathFn(m.Path)
		if err != nil {
			return err
		}
		m.Path = wp
	}
	if m.OverridePath != "" {
		wp, err := warpPathFn(m.OverridePath)
		if err != nil {
			return fmt.Errorf("override: %w", err)
		}
		m.OverridePath = wp
	}
	if m.Gradient != nil {
		m.Gradient = pilot.TransformGradient(m.Gradient, warpFn, 1, 0, "")
	}
	if m.Pressure != nil {
		p := m.Pressure.Clone()
		for si, s := range p.Samples {
			nx, ny := warpFn(s[0], s[1])
			p.Samples[si] = pilot.PressureSample{nx, ny, s[2]}
		}
		m.Pressure = p
	}
	if m.Hatch != nil {
		nh, err := pilot.TransformHatch(m.Hatch, warpFn, 1, 0, "")
		if err != nil {
			return fmt.Errorf("hatch: %w", err)
		}
		m.Hatch = nh
	}
	if m.Dry != nil {
		nd, err := pilot.TransformDryBrush(m.Dry, warpFn, 1, 0, "")
		if err != nil {
			return fmt.Errorf("dry brush: %w", err)
		}
		if m.Dry.Path != "" {
			wp, err := warpPathFn(m.Dry.Path)
			if err != nil {
				return fmt.Errorf("dry brush path: %w", err)
			}
			nd.Path = wp
		}
		m.Dry = nd
	}
	if m.Mask != nil {
		nm := m.Mask.Transform(warpFn)
		if nm.Kind == pilot.MaskShape {
			srcPath := nm.Path
			if nm.Shape != "" {
				if sh, ok := shapes[nm.Shape]; ok && sh.Path != "" {
					srcPath = sh.Path
				}
			}
			if srcPath != "" {
				wp, err := warpPathFn(srcPath)
				if err != nil {
					return fmt.Errorf("mask: %w", err)
				}
				nm.Path = wp
				nm.Shape = ""
			}
		}
		m.Mask = nm
	}
	if m.Smudge != nil {
		ns := m.Smudge.Clone()
		wp, err := warpPathFn(ns.Path)
		if err != nil {
			return fmt.Errorf("smudge: %w", err)
		}
		ns.Path = wp
		m.Smudge = ns
	}
	if m.Speedlines != nil {
		compiled, err := m.Speedlines.CompilePath()
		if err != nil {
			return fmt.Errorf("speedlines: %w", err)
		}
		wp, err := warpPathFn(compiled)
		if err != nil {
			return fmt.Errorf("speedlines warp: %w", err)
		}
		m.Path = wp
		m.Speedlines = nil
	}
	if m.Symbol != nil {
		m.Symbol = pilot.TransformSymbolStamp(m.Symbol, warpFn, 1, 0, "")
	}
	if m.Text != nil {
		nt := m.Text.Clone()
		nt.X, nt.Y = warpFn(nt.X, nt.Y)
		follow := nt.FollowPath
		if nt.FollowShape != "" {
			if sh, ok := shapes[nt.FollowShape]; ok && sh.Path != "" {
				follow = sh.Path
			}
		}
		if follow != "" {
			wp, err := warpPathFn(follow)
			if err != nil {
				return fmt.Errorf("text follow path: %w", err)
			}
			nt.FollowPath = wp
			nt.FollowShape = ""
		}
		m.Text = nt
	}
	if m.Image != nil {
		ni := m.Image.Clone()
		cx, cy := warpFn(ni.X+ni.Width*0.5, ni.Y+ni.Height*0.5)
		ni.X = cx - ni.Width*0.5
		ni.Y = cy - ni.Height*0.5
		m.Image = ni
	}
	if m.Ribbon != nil {
		nr := m.Ribbon.Clone()
		wp, err := warpPathFn(nr.Path)
		if err != nil {
			return fmt.Errorf("ribbon: %w", err)
		}
		nr.Path = wp
		m.Ribbon = nr
	}
	if m.ArtBrush != nil {
		na := m.ArtBrush.Clone()
		wp, err := warpPathFn(na.Path)
		if err != nil {
			return fmt.Errorf("art_brush: %w", err)
		}
		na.Path = wp
		m.ArtBrush = na
	}
	if m.PathBlend != nil {
		nb := m.PathBlend.Clone()
		pa := nb.PathA
		if nb.ShapeA != "" {
			if sh, ok := shapes[nb.ShapeA]; ok && sh.Path != "" {
				pa = sh.Path
				nb.ShapeA = ""
			}
		}
		pb := nb.PathB
		if nb.ShapeB != "" {
			if sh, ok := shapes[nb.ShapeB]; ok && sh.Path != "" {
				pb = sh.Path
				nb.ShapeB = ""
			}
		}
		if pa != "" {
			wp, err := warpPathFn(pa)
			if err != nil {
				return fmt.Errorf("path_blend path_a: %w", err)
			}
			nb.PathA = wp
		}
		if pb != "" {
			wp, err := warpPathFn(pb)
			if err != nil {
				return fmt.Errorf("path_blend path_b: %w", err)
			}
			nb.PathB = wp
		}
		m.PathBlend = nb
	}
	if m.Bubble != nil {
		nb := m.Bubble.Clone()
		nb.X, nb.Y = warpFn(nb.X, nb.Y)
		if nb.TailX != nil && nb.TailY != nil {
			tx, ty := warpFn(*nb.TailX, *nb.TailY)
			*nb.TailX, *nb.TailY = tx, ty
		}
		m.Bubble = nb
	}
	return nil
}

func (e *editEffects) splitSymmetry(before pilot.Revision, op EditOperation) error {
	srcIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool {
		return l.ID == op.PartID && !l.ReferenceOnly
	})
	if srcIdx < 0 {
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
	}
	src := e.layers[srcIdx]
	if op.ClearSourceSymmetry && src.Locked {
		return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot clear symmetry", op.PartID)
	}
	used := e.usedDrawingIDs()
	if used[op.TargetLayerID] {
		return fmt.Errorf("E_ID: layer ID %q is already used", op.TargetLayerID)
	}
	used[op.TargetLayerID] = true

	sym := op.Symmetry
	if sym == nil {
		sym = src.Symmetry
	}
	if sym == nil {
		return fmt.Errorf("E_SCHEMA: split_symmetry requires symmetry on the op or source layer %q", op.PartID)
	}
	if err := sym.Validate(); err != nil {
		return fmt.Errorf("E_SCHEMA: split_symmetry: %w", err)
	}
	copies := sym.Copies(before.Width, before.Height)
	if len(copies) == 0 {
		return errors.New("E_GEOMETRY: split_symmetry produced no mirrored copy")
	}
	cp := copies[0]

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
				nx, ny := cp.Fn(float64(pt.X), float64(pt.Y))
				if math.IsNaN(nx) || math.IsInf(nx, 0) || math.IsNaN(ny) || math.IsInf(ny, 0) ||
					math.Abs(nx) > pilot.PathCoordinateLimit || math.Abs(ny) > pilot.PathCoordinateLimit {
					return "", fmt.Errorf("mirrored path coordinates exceed ±%d px", pilot.PathCoordinateLimit)
				}
				ep[i].Points[j] = pilot.PathPoint{X: float32(nx), Y: float32(ny)}
			}
		}
		return ep.String(), nil
	}

	prefix := op.TargetLayerID + "-"
	mirroredMarks := make([]pilot.Mark, len(src.Marks))
	for i, orig := range src.Marks {
		m := cloneMark(orig)
		newID := prefix + orig.ID
		if !validID(newID, 128) {
			return fmt.Errorf("E_SCHEMA: split mark ID %q is invalid or too long", newID)
		}
		if used[newID] {
			return fmt.Errorf("E_ID: paint ID %q is already used", newID)
		}
		used[newID] = true
		m.ID = newID

		if m.Source != "" {
			sh, ok := e.shapes[m.Source]
			if !ok || sh.Path == "" {
				return fmt.Errorf("E_GEOMETRY: mark %q references missing source shape %q", orig.ID, m.Source)
			}
			mp, err := mapPath(sh.Path)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q: %w", orig.ID, err)
			}
			m.Path = mp
			m.Source = ""
		} else if m.Path != "" {
			mp, err := mapPath(m.Path)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q: %w", orig.ID, err)
			}
			m.Path = mp
		}
		if m.OverridePath != "" {
			mp, err := mapPath(m.OverridePath)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q override: %w", orig.ID, err)
			}
			m.OverridePath = mp
		}
		if m.Gradient != nil {
			m.Gradient = pilot.TransformGradient(m.Gradient, cp.Fn, 1, cp.RotDeg, cp.FlipAxis)
		}
		if m.Pressure != nil {
			p := m.Pressure.Clone()
			for si, s := range p.Samples {
				nx, ny := cp.Fn(s[0], s[1])
				p.Samples[si] = pilot.PressureSample{nx, ny, s[2]}
			}
			if p.Brush == pilot.PressureFlatBrush {
				ang := p.TipAngle
				if cp.FlipAxis != "" {
					ang = flipAngle(ang, cp.FlipAxis)
				}
				if cp.RotDeg != 0 {
					ang = normalizeAngle180(ang + cp.RotDeg)
				}
				p.TipAngle = ang
			}
			m.Pressure = p
		}
		if m.Hatch != nil {
			nh, err := pilot.TransformHatch(m.Hatch, cp.Fn, 1, cp.RotDeg, cp.FlipAxis)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q hatch: %w", orig.ID, err)
			}
			m.Hatch = nh
		}
		if m.Dry != nil {
			nd, err := pilot.TransformDryBrush(m.Dry, cp.Fn, 1, cp.RotDeg, cp.FlipAxis)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q dry brush: %w", orig.ID, err)
			}
			m.Dry = nd
		}
		if m.Mask != nil {
			nm := m.Mask.Transform(cp.Fn)
			if nm.Kind == pilot.MaskShape && nm.Shape != "" {
				if sh, ok := e.shapes[nm.Shape]; ok && sh.Path != "" {
					mp, err := mapPath(sh.Path)
					if err != nil {
						return fmt.Errorf("E_GEOMETRY: mark %q mask: %w", orig.ID, err)
					}
					nm.Path = mp
					nm.Shape = ""
				}
			}
			m.Mask = nm
		}
		if m.Text != nil {
			nt := m.Text.Clone()
			nt.X, nt.Y = cp.Fn(nt.X, nt.Y)
			follow := nt.FollowPath
			if nt.FollowShape != "" {
				if sh, ok := e.shapes[nt.FollowShape]; ok && sh.Path != "" {
					follow = sh.Path
				}
			}
			if follow != "" {
				mp, err := mapPath(follow)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: mark %q text follow: %w", orig.ID, err)
				}
				nt.FollowPath = mp
				nt.FollowShape = ""
			}
			m.Text = nt
		}
		if m.Image != nil {
			ni := m.Image.Clone()
			cx, cy := cp.Fn(ni.X+ni.Width*0.5, ni.Y+ni.Height*0.5)
			ni.X = cx - ni.Width*0.5
			ni.Y = cy - ni.Height*0.5
			ang := ni.Angle
			if cp.FlipAxis != "" {
				ang = -ang
			}
			if cp.RotDeg != 0 {
				ang = normalizeAngle180(ang + cp.RotDeg)
			}
			ni.Angle = ang
			m.Image = ni
		}
		if m.Symbol != nil {
			m.Symbol = pilot.TransformSymbolStamp(m.Symbol, cp.Fn, 1, cp.RotDeg, cp.FlipAxis)
		}
		if m.Smudge != nil {
			ns, err := m.Smudge.Transform(cp.Fn, 1)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q smudge: %w", orig.ID, err)
			}
			m.Smudge = ns
		}
		if m.Speedlines != nil {
			m.Speedlines = m.Speedlines.Transform(cp.Fn, 1, cp.RotDeg, cp.FlipAxis)
		}
		if m.Pattern != nil {
			m.Pattern = m.Pattern.Transform(cp.Fn, 1, cp.RotDeg, cp.FlipAxis)
		}
		if m.Ribbon != nil {
			nr, err := m.Ribbon.Transform(cp.Fn, 1)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q ribbon: %w", orig.ID, err)
			}
			m.Ribbon = nr
		}
		if m.ArtBrush != nil {
			na, err := m.ArtBrush.Transform(cp.Fn, 1)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q art_brush: %w", orig.ID, err)
			}
			m.ArtBrush = na
		}
		if m.PathBlend != nil {
			nb := m.PathBlend.Clone()
			if nb.ShapeA != "" {
				if sh, ok := e.shapes[nb.ShapeA]; ok && sh.Path != "" {
					nb.PathA = sh.Path
					nb.ShapeA = ""
				}
			}
			if nb.ShapeB != "" {
				if sh, ok := e.shapes[nb.ShapeB]; ok && sh.Path != "" {
					nb.PathB = sh.Path
					nb.ShapeB = ""
				}
			}
			nb, err := nb.Transform(cp.Fn, 1)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q path_blend: %w", orig.ID, err)
			}
			m.PathBlend = nb
		}
		if m.Bubble != nil {
			nb, err := m.Bubble.Transform(cp.Fn, 1)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: mark %q speech_bubble: %w", orig.ID, err)
			}
			m.Bubble = nb
		}
		m.Symmetry = nil
		mirroredMarks[i] = m
	}

	var layerOpacity *uint16
	if src.Opacity != nil {
		v := *src.Opacity
		layerOpacity = &v
	}
	targetName := op.TargetLayerName
	if targetName == "" {
		targetName = src.Name + " (Mirrored)"
	}
	var newMask *pilot.AlphaMask
	if src.Mask != nil {
		newMask = src.Mask.Transform(cp.Fn)
		if newMask.Kind == pilot.MaskShape && newMask.Shape != "" {
			if sh, ok := e.shapes[newMask.Shape]; ok && sh.Path != "" {
				mp, err := mapPath(sh.Path)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: layer %q mask: %w", src.ID, err)
				}
				newMask.Path = mp
				newMask.Shape = ""
			}
		}
	}
	newLayer := pilot.Layer{
		ID:           op.TargetLayerID,
		Name:         targetName,
		Hidden:       src.Hidden,
		Alternate:    src.Alternate,
		VariantGroup: src.VariantGroup,
		VariantName:  src.VariantName,
		BlendMode:    src.BlendMode,
		Opacity:      layerOpacity,
		BlurRadius:   src.BlurRadius,
		ClipToBelow:  src.ClipToBelow,
		Texture:      src.Texture.Clone(),
		Group:        src.Group,
		ColorSpace:   src.ColorSpace,
		ColorAdjust:  src.ColorAdjust.Clone(),
		Effects:      pilot.CloneLayerEffects(src.Effects),
		Mask:         newMask,
		LineartTint:  src.LineartTint.Clone(),
		Warp:         src.Warp.Clone(),
		Marks:        mirroredMarks,
	}
	if op.ClearSourceSymmetry {
		e.layers[srcIdx].Symmetry = nil
	}
	e.layers = slices.Insert(e.layers, srcIdx+1, newLayer)
	return nil
}

func (e *editEffects) setLineartTint(op EditOperation) error {
	var val *pilot.LineartTintSpec
	if op.LineartTint.Value != nil && !op.LineartTint.Value.IsZero() {
		val = op.LineartTint.Value.Clone()
	}
	switch op.Target {
	case "group":
		for i := range e.groups {
			if e.groups[i].ID == op.PartID {
				if e.groups[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: group %q cannot change lineart_tint", op.PartID)
				}
				e.groups[i].LineartTint = val
				e.groupsChanged = true
				return nil
			}
		}
		return fmt.Errorf("E_ID: group %q does not exist", op.PartID)

	case "layer":
		for i := range e.layers {
			if e.layers[i].ID == op.PartID && !e.layers[i].ReferenceOnly {
				if e.layers[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change lineart_tint", op.PartID)
				}
				e.layers[i].LineartTint = val
				return nil
			}
		}
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)

	default:
		for i := range e.groups {
			if e.groups[i].ID == op.PartID {
				if e.groups[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: group %q cannot change lineart_tint", op.PartID)
				}
				e.groups[i].LineartTint = val
				e.groupsChanged = true
				return nil
			}
		}
		for i := range e.layers {
			if e.layers[i].ID == op.PartID && !e.layers[i].ReferenceOnly {
				if e.layers[i].Locked {
					return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change lineart_tint", op.PartID)
				}
				e.layers[i].LineartTint = val
				return nil
			}
		}
		return fmt.Errorf("E_ID: drawing layer or group %q does not exist", op.PartID)
	}
}
