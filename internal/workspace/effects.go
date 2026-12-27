package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"

	"dezirobroso/internal/pilot"
)

type editEffects struct {
	width              int
	height             int
	canvasResized      bool
	brief              pilot.Brief
	briefChanged       bool
	perspective        *pilot.PerspectiveSpec
	perspectiveChanged bool
	shapes             map[string]pilot.Shape
	groups             []pilot.LayerGroup
	groupsChanged      bool
	symbols            map[string]pilot.Symbol
	symbolsChanged     bool
	layers             []pilot.Layer
	palette            map[string]string
	paletteChanged     bool
	rig                *pilot.InochiRig
	rigPresets         map[string]pilot.InochiRigPreset
	rigPresetsChanged  bool
	motionParts        []pilot.MotionPart
	fringeLength       int
	removedLayers      map[string]bool
	removedShapes      map[string]bool
	reorderedLayers    map[string]bool
	reorderedMarks     map[string]bool
}

func requestedEffects(ctx context.Context, before pilot.Revision, request Request) (editEffects, error) {
	e := editEffects{
		width:       before.Width,
		height:      before.Height,
		brief:       before.Brief,
		perspective: before.Perspective.Clone(),
		shapes:      maps.Clone(before.Shapes),
		groups:      cloneGroups(before.Groups),
		symbols:     cloneSymbols(before.Symbols),
		layers:      slices.Clone(before.Layers),
		rig:         before.Rig,
		rigPresets:  pilot.CloneInochiRigPresets(before.RigPresets),
		motionParts: before.MotionParts,
	}
	for i := range e.layers {
		e.layers[i].Marks = slices.Clone(e.layers[i].Marks)
	}
	for _, op := range request.Ops {
		var err error
		switch op.Op {
		case "set_material_rgb":
			err = e.setMaterial(op)
		case "set_stroke_width":
			err = e.setStrokeWidth(op)
		case "set_opacity":
			err = e.setOpacity(op)
		case "set_occlusion":
			err = e.setOcclusion(op)
		case "edit_path_length":
			err = e.stretch(op, before.ID)
		case "set_path":
			err = e.rewritePath(op.PartID, op.Path.Target, before.ID, func(string) (string, error) {
				return op.Path.Value, nil
			})
		case "translate_path":
			move := op.Translation
			err = e.rewritePath(op.PartID, move.Target, before.ID, func(path string) (string, error) {
				return pilot.TranslatePath(path, move.DX, move.DY)
			})
		case "scale_path":
			scale := op.Scaling
			origin := pilot.PathPoint{X: scale.OriginX, Y: scale.OriginY}
			err = e.rewritePath(op.PartID, scale.Target, before.ID, func(path string) (string, error) {
				return pilot.ScalePath(path, origin, scale.ScaleX, scale.ScaleY)
			})
		case "rotate_path":
			rot := op.Rotation
			origin := pilot.PathPoint{X: rot.OriginX, Y: rot.OriginY}
			err = e.rewritePath(op.PartID, rot.Target, before.ID, func(path string) (string, error) {
				return pilot.RotatePath(path, origin, rot.Angle)
			})
		case "flip_path":
			fl := op.Flip
			origin := pilot.PathPoint{X: fl.OriginX, Y: fl.OriginY}
			err = e.rewritePath(op.PartID, fl.Target, before.ID, func(path string) (string, error) {
				return pilot.FlipPath(path, fl.Axis, origin)
			})
			if err == nil && fl.Target == "paint" {
				for i := range e.layers {
					for j := range e.layers[i].Marks {
						m := &e.layers[i].Marks[j]
						if m.ID == op.PartID && m.Gradient != nil {
							m.Gradient = m.Gradient.Clone()
							sx, sy := transformPoint2D(m.Gradient.Start[0], m.Gradient.Start[1], 0, 0, fl.Axis, fl.OriginX, fl.OriginY)
							m.Gradient.Start = [2]float64{sx, sy}
							if m.Gradient.Kind == pilot.GradientLinear {
								ex, ey := transformPoint2D(m.Gradient.End[0], m.Gradient.End[1], 0, 0, fl.Axis, fl.OriginX, fl.OriginY)
								m.Gradient.End = [2]float64{ex, ey}
							}
						}
					}
				}
			}
		case "offset_path":
			off := op.Offset
			err = e.rewritePath(op.PartID, off.Target, before.ID, func(path string) (string, error) {
				return pilot.OffsetPath(path, off.Delta, off.Join)
			})
		case "duplicate_mark":
			err = e.duplicateMark(op, before.Width, before.Height)
		case "duplicate_layer":
			err = e.duplicateLayer(op, before.Width, before.Height)
		case "rename_layer":
			err = e.renameLayer(op)
		case "set_layer_hidden":
			err = e.setLayerHidden(op)
		case "reorder_layer":
			err = e.reorderLayer(op)
		case "reorder_mark":
			err = e.reorderMark(op)
		case "set_gradient":
			err = e.setGradient(op)
		case "set_blend_mode":
			err = e.setBlendMode(op)
		case "set_blur":
			err = e.setBlur(op)
		case "set_texture":
			err = e.setTexture(op)
		case "set_layer_style":
			err = e.setLayerStyle(op)
		case "set_palette_color":
			err = e.setPaletteColor(before.Brief.Palette, op)
		case "add_shape":
			err = e.addShape(op)
		case "remove_shape":
			err = e.removeShape(op.PartID)
		case "set_pressure_stroke":
			err = e.setPressureStroke(op, before.ID)
		case "set_hatch":
			err = e.setHatch(op, before.ID)
		case "set_dry_brush", "reseed":
			err = e.editDryBrush(op, before.ID)
		case "add_layer":
			err = e.addLayer(op)
		case "add_marks":
			err = e.addMarks(op)
		case "remove_mark":
			err = e.removeMark(op.PartID)
		case "remove_layer":
			err = e.removeLayer(op.PartID)
		case "set_layer_lock":
			err = e.setLayerLock(op)
		case "set_layer_variant":
			err = e.setLayerVariant(op)
		case "set_inochi_rig", "clear_inochi_rig":
			e.rig = op.Rig
		case "set_rig_preset":
			if e.rigPresets == nil {
				e.rigPresets = make(map[string]pilot.InochiRigPreset)
			}
			e.rigPresets[op.PresetID] = *op.RigPreset
			e.rigPresetsChanged = true
		case "remove_rig_preset":
			if _, ok := e.rigPresets[op.PresetID]; !ok {
				err = fmt.Errorf("E_ID: rig preset %q does not exist", op.PresetID)
			} else {
				delete(e.rigPresets, op.PresetID)
				if len(e.rigPresets) == 0 {
					e.rigPresets = nil
				}
				e.rigPresetsChanged = true
			}
		case "set_motion_parts":
			err = nil
			e.motionParts = copyMotionParts(*op.MotionParts)
		case "transform_layer":
			err = e.transformLayer(before, op)
		case "boolean_path":
			err = e.booleanPath(op)
		case "add_group":
			err = e.addGroup(op)
		case "remove_group":
			err = e.removeGroup(op.PartID)
		case "set_group_style":
			err = e.setGroupStyle(op)
		case "set_layer_group":
			err = e.setLayerGroup(op)
		case "set_color_adjust":
			err = e.setColorAdjust(op)
		case "set_effects":
			err = e.setEffects(op)
		case "add_symbol":
			err = e.addSymbol(op)
		case "remove_symbol":
			err = e.removeSymbol(op.PartID)
		case "flood_fill":
			err = e.floodFill(ctx, before, op)
		case "expand_stroke":
			err = e.expandStroke(op)
		case "warp_layer":
			err = e.warpLayer(before, op)
		case "split_symmetry":
			err = e.splitSymmetry(before, op)
		case "set_lineart_tint":
			err = e.setLineartTint(op)
		case "project_perspective":
			err = e.projectPerspective(before, op)
		case "fillet_path":
			err = e.filletPath(before, op)
		case "smooth_path":
			err = e.smoothPath(before, op)
		case "blend_paths":
			err = e.blendPaths(op)
		case "resize_canvas":
			err = e.resizeCanvas(before, op)
		}
		if err != nil {
			return editEffects{}, err
		}
	}
	if (e.rig != nil && e.rig != before.Rig) || e.rigPresetsChanged {
		baseForRebuild := before
		if e.canvasResized {
			baseForRebuild.Width = e.width
			baseForRebuild.Height = e.height
		}
		if e.briefChanged {
			baseForRebuild.Brief = e.brief
		}
		if e.paletteChanged {
			baseForRebuild.Brief.Palette = e.palette
		}
		if e.perspectiveChanged {
			baseForRebuild.Perspective = e.perspective.Clone()
		}
		if e.groupsChanged {
			baseForRebuild.Groups = e.groups
		}
		if e.symbolsChanged {
			baseForRebuild.Symbols = e.symbols
		}
		rev, err := baseForRebuild.RebuildDrawing(e.shapes, e.layers)
		if err != nil {
			return editEffects{}, err
		}
		rev.MotionParts = e.motionParts
		if e.rig != nil && e.rig != before.Rig {
			e.rig, err = rev.BindInochiRig(ctx, *e.rig)
			if err != nil {
				return editEffects{}, err
			}
		}
		rev.Rig = e.rig
		if e.rigPresetsChanged && len(e.rigPresets) > 0 {
			rev.RigPresets = e.rigPresets
			for _, pid := range slices.Sorted(maps.Keys(e.rigPresets)) {
				bound, err := rev.BindRigPreset(ctx, pid, e.rigPresets[pid])
				if err != nil {
					return editEffects{}, err
				}
				e.rigPresets[pid] = bound
				rev.RigPresets[pid] = bound
			}
		}
	}
	return e, nil
}

func (e editEffects) setLayerLock(op EditOperation) error {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ID == op.PartID && !layer.ReferenceOnly {
			layer.Locked = *op.Locked
			return nil
		}
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
}

func (e editEffects) renameLayer(op EditOperation) error {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ID == op.PartID && !layer.ReferenceOnly {
			if layer.Locked {
				return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot be renamed", op.PartID)
			}
			layer.Name = *op.Name
			return nil
		}
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
}

func (e editEffects) setLayerHidden(op EditOperation) error {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ID == op.PartID && !layer.ReferenceOnly {
			if layer.Locked {
				return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change visibility", op.PartID)
			}
			layer.Hidden = *op.Hidden
			return nil
		}
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
}

func cloneMark(src pilot.Mark) pilot.Mark {
	dst := src
	dst.Clips = slices.Clone(src.Clips)
	dst.OccludedBy = slices.Clone(src.OccludedBy)
	dst.StrokeDash = slices.Clone(src.StrokeDash)
	if src.Opacity != nil {
		v := *src.Opacity
		dst.Opacity = &v
	}
	dst.Gradient = src.Gradient.Clone()
	dst.Texture = src.Texture.Clone()
	dst.Pressure = src.Pressure.Clone()
	if src.Hatch != nil {
		h := *src.Hatch
		h.Guide = slices.Clone(src.Hatch.Guide)
		if src.Hatch.Band != nil {
			b := *src.Hatch.Band
			b.Stations = slices.Clone(src.Hatch.Band.Stations)
			h.Band = &b
		}
		if src.Hatch.CrossAngle != nil {
			a := *src.Hatch.CrossAngle
			h.CrossAngle = &a
		}
		dst.Hatch = &h
	}
	dst.Dry = src.Dry.Clone()
	dst.Mask = src.Mask.Clone()
	dst.ColorAdjust = src.ColorAdjust.Clone()
	dst.Effects = pilot.CloneLayerEffects(src.Effects)
	dst.Symbol = src.Symbol.Clone()
	dst.Text = src.Text.Clone()
	dst.Image = src.Image.Clone()
	dst.Smudge = src.Smudge.Clone()
	dst.Pattern = src.Pattern.Clone()
	dst.Speedlines = src.Speedlines.Clone()
	dst.Symmetry = src.Symmetry.Clone()
	dst.Warp = src.Warp.Clone()
	dst.Ribbon = src.Ribbon.Clone()
	dst.ArtBrush = src.ArtBrush.Clone()
	dst.PathBlend = src.PathBlend.Clone()
	dst.Bubble = src.Bubble.Clone()
	return dst
}

func normalizeAngle180(deg float64) float64 {
	for deg > 180 {
		deg -= 360
	}
	for deg < -180 {
		deg += 360
	}
	return deg
}

func flipAngle(deg float64, axis string) float64 {
	switch axis {
	case "horizontal", "x":
		return normalizeAngle180(180 - deg)
	case "vertical", "y":
		return normalizeAngle180(-deg)
	default:
		return deg
	}
}

func transformPoint2D(x, y float64, dx, dy float32, flipAxis string, ox, oy float32) (float64, float64) {
	switch flipAxis {
	case "horizontal", "x":
		x = 2*float64(ox) - x
	case "vertical", "y":
		y = 2*float64(oy) - y
	}
	return x + float64(dx), y + float64(dy)
}

func transformPath(value string, dx, dy float32, flipAxis string, ox, oy float32) (string, error) {
	var err error
	if flipAxis != "" {
		value, err = pilot.FlipPath(value, flipAxis, pilot.PathPoint{X: ox, Y: oy})
		if err != nil {
			return "", err
		}
	}
	if dx != 0 || dy != 0 {
		value, err = pilot.TranslatePath(value, dx, dy)
		if err != nil {
			return "", err
		}
	}
	return value, nil
}

func transformMarkGeometry(m *pilot.Mark, shapes map[string]pilot.Shape, dx, dy float32, flipAxis string, ox, oy float32) error {
	if flipAxis == "" && dx == 0 && dy == 0 {
		return nil
	}
	if m.Source != "" {
		base, ok := shapes[m.Source]
		if !ok || base.Path == "" {
			return fmt.Errorf("E_GEOMETRY: mark %q references missing source shape %q", m.ID, m.Source)
		}
		transformed, err := transformPath(base.Path, dx, dy, flipAxis, ox, oy)
		if err != nil {
			return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
		}
		m.Path = transformed
		m.Source = ""
	} else if m.Path != "" {
		transformed, err := transformPath(m.Path, dx, dy, flipAxis, ox, oy)
		if err != nil {
			return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
		}
		m.Path = transformed
	}
	if m.OverridePath != "" {
		transformed, err := transformPath(m.OverridePath, dx, dy, flipAxis, ox, oy)
		if err != nil {
			return fmt.Errorf("E_GEOMETRY: mark %q override: %w", m.ID, err)
		}
		m.OverridePath = transformed
	}
	if m.Pressure != nil {
		for i, s := range m.Pressure.Samples {
			nx, ny := transformPoint2D(s[0], s[1], dx, dy, flipAxis, ox, oy)
			m.Pressure.Samples[i] = pilot.PressureSample{nx, ny, s[2]}
		}
		if m.Pressure.Brush == pilot.PressureFlatBrush && flipAxis != "" {
			m.Pressure.TipAngle = flipAngle(m.Pressure.TipAngle, flipAxis)
		}
		if err := m.Pressure.ValidateForEditing(); err != nil {
			return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
		}
	}
	if m.Hatch != nil {
		for i, pt := range m.Hatch.Guide {
			nx, ny := transformPoint2D(pt[0], pt[1], dx, dy, flipAxis, ox, oy)
			m.Hatch.Guide[i] = [2]float64{nx, ny}
		}
		if flipAxis != "" && len(m.Hatch.Guide) > 0 {
			m.Hatch.Angle = flipAngle(m.Hatch.Angle, flipAxis)
		}
		if err := m.Hatch.ValidateForEditing(); err != nil {
			return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
		}
	}
	if m.Dry != nil {
		for i, c := range m.Dry.Centers {
			nx, ny := transformPoint2D(c.X, c.Y, dx, dy, flipAxis, ox, oy)
			m.Dry.Centers[i].X, m.Dry.Centers[i].Y = nx, ny
		}
		if m.Dry.FiberAngle != nil && flipAxis != "" {
			a := flipAngle(*m.Dry.FiberAngle, flipAxis)
			m.Dry.FiberAngle = &a
		}
		if err := m.Dry.ValidateForEditing(); err != nil {
			return fmt.Errorf("E_GEOMETRY: mark %q: %w", m.ID, err)
		}
	}
	if m.Gradient != nil {
		sx, sy := transformPoint2D(m.Gradient.Start[0], m.Gradient.Start[1], dx, dy, flipAxis, ox, oy)
		m.Gradient.Start = [2]float64{sx, sy}
		if m.Gradient.Kind == pilot.GradientLinear {
			ex, ey := transformPoint2D(m.Gradient.End[0], m.Gradient.End[1], dx, dy, flipAxis, ox, oy)
			m.Gradient.End = [2]float64{ex, ey}
		}
	}
	return nil
}

func (e *editEffects) duplicateMark(op EditOperation, canvasW, canvasH int) error {
	srcLayerIdx, srcMarkIdx := -1, -1
	for i := range e.layers {
		if e.layers[i].ReferenceOnly {
			continue
		}
		if j := slices.IndexFunc(e.layers[i].Marks, func(m pilot.Mark) bool { return m.ID == op.PartID }); j >= 0 {
			srcLayerIdx, srcMarkIdx = i, j
			break
		}
	}
	if srcLayerIdx < 0 {
		return fmt.Errorf("E_ID: paint operation %q does not exist", op.PartID)
	}
	dup := op.Duplicate
	used := e.usedDrawingIDs()
	if used[dup.NewID] {
		return fmt.Errorf("E_ID: paint ID %q is already used", dup.NewID)
	}
	dstLayerIdx := srcLayerIdx
	if dup.TargetLayerID != "" {
		dstLayerIdx = slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == dup.TargetLayerID && !l.ReferenceOnly })
		if dstLayerIdx < 0 {
			return fmt.Errorf("E_ID: drawing layer %q does not exist", dup.TargetLayerID)
		}
	}
	if e.layers[dstLayerIdx].Locked {
		return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot accept duplicated paint", e.layers[dstLayerIdx].ID)
	}
	ox, oy := float32(canvasW)/2, float32(canvasH)/2
	if dup.OriginX != nil {
		ox = *dup.OriginX
	}
	if dup.OriginY != nil {
		oy = *dup.OriginY
	}
	cloned := cloneMark(e.layers[srcLayerIdx].Marks[srcMarkIdx])
	cloned.ID = dup.NewID
	if err := transformMarkGeometry(&cloned, e.shapes, dup.DX, dup.DY, dup.FlipAxis, ox, oy); err != nil {
		return err
	}
	var insertIdx int
	if dup.AfterMarkID != nil {
		afterID := *dup.AfterMarkID
		if afterID == "" {
			insertIdx = 0
		} else {
			at := slices.IndexFunc(e.layers[dstLayerIdx].Marks, func(m pilot.Mark) bool { return m.ID == afterID })
			if at < 0 {
				return fmt.Errorf("E_ID: anchor mark %q does not exist in layer %q", afterID, e.layers[dstLayerIdx].ID)
			}
			insertIdx = at + 1
		}
	} else if dstLayerIdx == srcLayerIdx {
		insertIdx = srcMarkIdx + 1
	} else {
		insertIdx = len(e.layers[dstLayerIdx].Marks)
	}
	e.layers[dstLayerIdx].Marks = slices.Insert(e.layers[dstLayerIdx].Marks, insertIdx, cloned)
	return nil
}

func (e *editEffects) duplicateLayer(op EditOperation, canvasW, canvasH int) error {
	srcIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == op.PartID && !l.ReferenceOnly })
	if srcIdx < 0 {
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
	}
	dup := op.DuplicateLayer
	used := e.usedDrawingIDs()
	if used[dup.NewID] {
		return fmt.Errorf("E_ID: layer ID %q is already used", dup.NewID)
	}
	used[dup.NewID] = true
	prefix := dup.IDPrefix
	if prefix == "" {
		prefix = dup.NewID + "-"
	}
	ox, oy := float32(canvasW)/2, float32(canvasH)/2
	if dup.OriginX != nil {
		ox = *dup.OriginX
	}
	if dup.OriginY != nil {
		oy = *dup.OriginY
	}
	src := e.layers[srcIdx]
	clonedMarks := make([]pilot.Mark, len(src.Marks))
	for i, m := range src.Marks {
		cm := cloneMark(m)
		newMarkID := prefix + m.ID
		if !validID(newMarkID, 128) {
			return fmt.Errorf("E_SCHEMA: duplicated mark ID %q is invalid or too long", newMarkID)
		}
		if used[newMarkID] {
			return fmt.Errorf("E_ID: paint ID %q is already used", newMarkID)
		}
		used[newMarkID] = true
		cm.ID = newMarkID
		if err := transformMarkGeometry(&cm, e.shapes, dup.DX, dup.DY, dup.FlipAxis, ox, oy); err != nil {
			return err
		}
		clonedMarks[i] = cm
	}
	var layerOpacity *uint16
	if src.Opacity != nil {
		v := *src.Opacity
		layerOpacity = &v
	}
	newLayer := pilot.Layer{
		ID:          dup.NewID,
		Name:        dup.Name,
		Hidden:      src.Hidden,
		Alternate:   src.Alternate,
		BlendMode:   src.BlendMode,
		Opacity:     layerOpacity,
		BlurRadius:  src.BlurRadius,
		ClipToBelow: src.ClipToBelow,
		Texture:     src.Texture.Clone(),
		Marks:       clonedMarks,
	}
	insertIdx := srcIdx + 1
	if dup.AfterLayerID != nil {
		afterID := *dup.AfterLayerID
		if afterID == "" {
			insertIdx = 0
		} else {
			at := slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == afterID })
			if at < 0 {
				return fmt.Errorf("E_ID: preceding layer %q does not exist", afterID)
			}
			insertIdx = at + 1
		}
	}
	e.layers = slices.Insert(e.layers, insertIdx, newLayer)
	return nil
}

func (e editEffects) setLayerVariant(op EditOperation) error {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ID == op.PartID && !layer.ReferenceOnly {
			if layer.Locked {
				return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change variant metadata", op.PartID)
			}
			layer.Alternate = op.Variant.Alternate
			layer.VariantGroup = op.Variant.VariantGroup
			layer.VariantName = op.Variant.VariantName
			return nil
		}
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
}

func (e editEffects) setLayerStyle(op EditOperation) error {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ID == op.PartID && !layer.ReferenceOnly {
			if layer.Locked {
				return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change style", op.PartID)
			}
			st := op.LayerStyle
			if st.BlendMode != nil {
				layer.BlendMode = *st.BlendMode
			}
			if st.Opacity != nil {
				v := *st.Opacity
				if v == 65535 {
					layer.Opacity = nil
				} else {
					layer.Opacity = &v
				}
			}
			if st.BlurRadius != nil {
				layer.BlurRadius = *st.BlurRadius
			}
			if st.ClipToBelow != nil {
				layer.ClipToBelow = *st.ClipToBelow
			}
			if st.Texture.Set {
				layer.Texture = st.Texture.Value.Clone()
			}
			if st.Group != nil {
				if *st.Group != "" {
					found := false
					for _, g := range e.groups {
						if g.ID == *st.Group {
							found = true
							break
						}
					}
					if !found {
						return fmt.Errorf("E_ID: group %q does not exist", *st.Group)
					}
				}
				layer.Group = *st.Group
			}
			if st.ColorSpace != nil {
				layer.ColorSpace = *st.ColorSpace
			}
			if st.ColorAdjust.Set {
				if st.ColorAdjust.Value == nil || st.ColorAdjust.Value.IsZero() {
					layer.ColorAdjust = nil
				} else {
					layer.ColorAdjust = st.ColorAdjust.Value.Clone()
				}
			}
			if st.Effects.Set {
				layer.Effects = pilot.CloneLayerEffects(st.Effects.Value)
			}
			if st.Mask.Set {
				layer.Mask = st.Mask.Value.Clone()
			}
			if st.LineartTint.Set {
				if st.LineartTint.Value == nil || st.LineartTint.Value.IsZero() {
					layer.LineartTint = nil
				} else {
					layer.LineartTint = st.LineartTint.Value.Clone()
				}
			}
			if st.Symmetry.Set {
				layer.Symmetry = st.Symmetry.Value.Clone()
			}
			if st.Warp.Set {
				layer.Warp = st.Warp.Value.Clone()
			}
			return nil
		}
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
}

func (e *editEffects) reorderLayer(op EditOperation) error {
	srcIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == op.PartID && !l.ReferenceOnly })
	if srcIdx < 0 {
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
	}
	if e.layers[srcIdx].Locked {
		return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot be reordered", op.PartID)
	}
	afterID := *op.AfterLayerID
	if afterID != "" && !slices.ContainsFunc(e.layers, func(l pilot.Layer) bool { return l.ID == afterID }) {
		return fmt.Errorf("E_ID: target layer %q does not exist", afterID)
	}
	moved := e.layers[srcIdx]
	e.layers = slices.Delete(e.layers, srcIdx, srcIdx+1)
	insertIdx := 0
	if afterID != "" {
		insertIdx = slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == afterID }) + 1
	}
	e.layers = slices.Insert(e.layers, insertIdx, moved)
	if insertIdx != srcIdx {
		if e.reorderedLayers == nil {
			e.reorderedLayers = make(map[string]bool)
		}
		e.reorderedLayers[op.PartID] = true
	}
	return nil
}

func (e *editEffects) reorderMark(op EditOperation) error {
	srcLayerIdx, srcMarkIdx := -1, -1
	for i := range e.layers {
		if e.layers[i].ReferenceOnly {
			continue
		}
		if j := slices.IndexFunc(e.layers[i].Marks, func(m pilot.Mark) bool { return m.ID == op.PartID }); j >= 0 {
			srcLayerIdx, srcMarkIdx = i, j
			break
		}
	}
	if srcLayerIdx < 0 {
		return fmt.Errorf("E_ID: paint operation %q does not exist", op.PartID)
	}
	if e.layers[srcLayerIdx].Locked {
		return fmt.Errorf("E_LAYER_LOCKED: layer %q protects paint %q", e.layers[srcLayerIdx].ID, op.PartID)
	}
	dstLayerIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == op.TargetLayerID && !l.ReferenceOnly })
	if dstLayerIdx < 0 {
		return fmt.Errorf("E_ID: drawing layer %q does not exist", op.TargetLayerID)
	}
	if e.layers[dstLayerIdx].Locked {
		return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot accept reordered paint", op.TargetLayerID)
	}
	afterID := *op.AfterMarkID
	if afterID != "" && !slices.ContainsFunc(e.layers[dstLayerIdx].Marks, func(m pilot.Mark) bool { return m.ID == afterID }) {
		return fmt.Errorf("E_ID: anchor mark %q does not exist in layer %q", afterID, op.TargetLayerID)
	}
	moved := e.layers[srcLayerIdx].Marks[srcMarkIdx]
	e.layers[srcLayerIdx].Marks = slices.Delete(e.layers[srcLayerIdx].Marks, srcMarkIdx, srcMarkIdx+1)
	insertIdx := 0
	if afterID != "" {
		insertIdx = slices.IndexFunc(e.layers[dstLayerIdx].Marks, func(m pilot.Mark) bool { return m.ID == afterID }) + 1
	}
	e.layers[dstLayerIdx].Marks = slices.Insert(e.layers[dstLayerIdx].Marks, insertIdx, moved)
	if srcLayerIdx != dstLayerIdx || insertIdx != srcMarkIdx {
		if e.reorderedMarks == nil {
			e.reorderedMarks = make(map[string]bool)
		}
		e.reorderedMarks[op.PartID] = true
	}
	return nil
}

func (e editEffects) findEditablePaint(id string) (*pilot.Layer, *pilot.Mark, error) {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ReferenceOnly {
			continue
		}
		for j := range layer.Marks {
			if layer.Marks[j].ID == id {
				if layer.Locked {
					return nil, nil, fmt.Errorf("E_LAYER_LOCKED: layer %q protects paint %q", layer.ID, id)
				}
				return layer, &layer.Marks[j], nil
			}
		}
	}
	return nil, nil, fmt.Errorf("E_ID: paint operation %q does not exist", id)
}

func (e editEffects) setGradient(op EditOperation) error {
	_, mark, err := e.findEditablePaint(op.PartID)
	if err != nil {
		return err
	}
	mark.Gradient = op.Gradient.Value.Clone()
	return nil
}

func (e editEffects) setBlendMode(op EditOperation) error {
	_, mark, err := e.findEditablePaint(op.PartID)
	if err != nil {
		return err
	}
	mark.BlendMode = *op.BlendMode
	return nil
}

func (e editEffects) setBlur(op EditOperation) error {
	_, mark, err := e.findEditablePaint(op.PartID)
	if err != nil {
		return err
	}
	mark.BlurRadius = *op.BlurRadius
	return nil
}

func (e editEffects) setTexture(op EditOperation) error {
	_, mark, err := e.findEditablePaint(op.PartID)
	if err != nil {
		return err
	}
	mark.Texture = op.Texture.Value.Clone()
	return nil
}

func (e *editEffects) setPaletteColor(basePalette map[string]string, op EditOperation) error {
	if !e.paletteChanged {
		e.palette = maps.Clone(basePalette)
		if e.palette == nil {
			e.palette = make(map[string]string)
		}
		e.paletteChanged = true
	}
	e.palette[op.PartID] = op.hexColor()
	return nil
}

func (e *editEffects) removeLayer(id string) error {
	for i, layer := range e.layers {
		if layer.ID != id || layer.ReferenceOnly {
			continue
		}
		if layer.Locked {
			return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot be removed", id)
		}
		if e.removedLayers == nil {
			e.removedLayers = make(map[string]bool)
		}
		e.removedLayers[id] = true
		e.layers = slices.Delete(e.layers, i, i+1)
		return nil
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", id)
}

func copyMotionParts(source []pilot.MotionPart) []pilot.MotionPart {
	if len(source) == 0 {
		return nil
	}
	parts := slices.Clone(source)
	for i := range parts {
		part := &parts[i]
		part.Marks = slices.Clone(part.Marks)
		part.InternalClips = slices.Clone(part.InternalClips)
		if len(part.InternalClips) == 0 {
			part.InternalClips = nil
		}
		if part.Clip != nil {
			clip := *part.Clip
			part.Clip = &clip
		}
	}
	return parts
}

func (e editEffects) findPaint(id string) *pilot.Mark {
	for i := range e.layers {
		for j := range e.layers[i].Marks {
			mark := &e.layers[i].Marks[j]
			if mark.ID == id {
				return mark
			}
		}
	}
	return nil
}

func (e editEffects) setMaterial(op EditOperation) error {
	mark := e.findPaint(op.PartID)
	if mark == nil || mark.Stage != pilot.Stage(op.Slot) {
		return fmt.Errorf("E_ID: %q is not a paint operation in stage %q", op.PartID, op.Slot)
	}
	mark.Color = op.hexColor()
	return nil
}

func (e editEffects) setStrokeWidth(op EditOperation) error {
	mark := e.findPaint(op.PartID)
	if mark == nil || !mark.HasUniformStroke() {
		return fmt.Errorf("E_ID: %q is not a uniform stroke", op.PartID)
	}
	mark.Stroke = *op.StrokeWidth
	return nil
}

func (e editEffects) setOpacity(op EditOperation) error {
	mark := e.findPaint(op.PartID)
	if mark == nil || mark.Dry != nil {
		return fmt.Errorf("E_ID: %q is not a vector paint operation", op.PartID)
	}
	opacity := *op.Opacity
	if opacity == 65535 {
		mark.Opacity = nil
	} else {
		mark.Opacity = &opacity
	}
	return nil
}

func (e editEffects) setOcclusion(op EditOperation) error {
	mark := e.findPaint(op.PartID)
	if mark == nil {
		return fmt.Errorf("E_ID: paint operation %q does not exist", op.PartID)
	}
	// An empty list is omitted from the stored mark and reads back as nil.
	mark.OccludedBy = append([]string(nil), (*op.OccludedBy)...)
	return nil
}

func (e *editEffects) stretch(op EditOperation, base string) error {
	original := e.shapes[pilot.FringeShape]
	if original.Rule != op.Generator || original.Length < pilot.FringeMinLength || original.Length > pilot.FringeMaxLength {
		return fmt.Errorf("E_UNSUPPORTED_GENERATOR: %s is unavailable for the saved geometry", op.Generator)
	}
	length := e.fringeLength
	if length == 0 {
		length = original.Length
	}
	next := int(math.Round(float64(length) * *op.Factor))
	if next < pilot.FringeMinLength || next > pilot.FringeMaxLength {
		return fmt.Errorf("E_PARAMETER_RANGE: requested length %d is outside [%d, %d]", next, pilot.FringeMinLength, pilot.FringeMaxLength)
	}
	if next != length {
		if err := e.checkOverrides(base, pilot.Mark.DependsOnFringe); err != nil {
			return err
		}
	}
	e.fringeLength = next
	return nil
}

func (e editEffects) rewritePath(id, target, base string, change func(string) (string, error)) error {
	if target == "paint" {
		mark := e.findPaint(id)
		if mark == nil {
			return fmt.Errorf("E_ID: paint %q does not exist", id)
		}
		if mark.Source != "" {
			return fmt.Errorf("E_GEOMETRY: paint %q uses shape %q", id, mark.Source)
		}
		if mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil {
			return fmt.Errorf("E_GEOMETRY: paint %q has a drawing recipe", id)
		}
		path, err := change(mark.Path)
		if err != nil {
			return fmt.Errorf("E_GEOMETRY: paint %q: %w", id, err)
		}
		if path != mark.Path && mark.OverridePath != "" {
			return overrideConflict(mark.ID, base)
		}
		mark.Path = path
		return nil
	}
	old, exists := e.shapes[id]
	if !exists {
		return fmt.Errorf("E_ID: shape %q does not exist", id)
	}
	if !pilot.IsFreeformShape(e.shapes, id) {
		return fmt.Errorf("E_GEOMETRY: shape %q belongs to a versioned generator", id)
	}
	path, err := change(old.Path)
	if err != nil {
		return fmt.Errorf("E_GEOMETRY: shape %q: %w", id, err)
	}
	if path != old.Path {
		if err := e.checkOverrides(base, func(mark pilot.Mark) bool {
			return mark.UsesShape(id)
		}); err != nil {
			return err
		}
		old.Primitive = nil
	}
	old.Path = path
	e.shapes[id] = old
	return nil
}

func (e editEffects) editDryBrush(op EditOperation, base string) error {
	mark := e.findPaint(op.PartID)
	if mark == nil || mark.Dry == nil {
		return fmt.Errorf("E_ID: %q is not a dry brush operation", op.PartID)
	}
	old := mark.Dry
	if !old.Available() {
		return fmt.Errorf("E_UNSUPPORTED_GENERATOR: dry brush %q is unavailable", op.PartID)
	}
	recipe := *old
	if op.Op == "reseed" {
		if old.Epoch != *op.ExpectedEpoch {
			return fmt.Errorf("E_EPOCH_CONFLICT: dry brush %q has epoch %d", op.PartID, old.Epoch)
		}
		recipe.Epoch = *op.NewEpoch
	} else {
		recipe = *op.Dry
		if old.Seed != recipe.Seed || old.Epoch != recipe.Epoch || old.Random != recipe.Random || old.Generator != recipe.Generator {
			return errors.New("E_RANDOM_OWNER: set_dry_brush preserves the saved seed, epoch and versions")
		}
	}
	if mark.OverridePath != "" && !reflect.DeepEqual(old, &recipe) {
		return overrideConflict(mark.ID, base)
	}
	recipe.Centers = slices.Clone(recipe.Centers)
	mark.Dry = &recipe
	return nil
}

func (e *editEffects) addShape(op EditOperation) error {
	if _, exists := e.shapes[op.PartID]; exists || e.findPaint(op.PartID) != nil {
		return fmt.Errorf("E_ID: shape ID %q is already used", op.PartID)
	}
	for _, layer := range e.layers {
		if layer.ID == op.PartID {
			return fmt.Errorf("E_ID: shape ID %q is already used", op.PartID)
		}
	}
	if e.shapes == nil {
		e.shapes = make(map[string]pilot.Shape)
	}
	if op.Primitive != nil {
		compiled, err := op.Primitive.CompilePath()
		if err != nil {
			return fmt.Errorf("E_GEOMETRY: %w", err)
		}
		e.shapes[op.PartID] = pilot.Shape{Path: compiled, Primitive: op.Primitive.Clone()}
		return nil
	}
	e.shapes[op.PartID] = pilot.Shape{Path: op.Path.Value}
	return nil
}

func (e *editEffects) removeShape(id string) error {
	if _, exists := e.shapes[id]; !exists {
		return fmt.Errorf("E_ID: shape %q does not exist", id)
	}
	if !pilot.IsFreeformShape(e.shapes, id) {
		return fmt.Errorf("E_GEOMETRY: shape %q belongs to a versioned generator", id)
	}
	delete(e.shapes, id)
	if e.removedShapes == nil {
		e.removedShapes = make(map[string]bool)
	}
	e.removedShapes[id] = true
	return nil
}

func (e editEffects) setHatch(op EditOperation, base string) error {
	mark := e.findPaint(op.PartID)
	if mark == nil || mark.Hatch == nil {
		return fmt.Errorf("E_ID: %q is not a hatch operation", op.PartID)
	}
	if !mark.Hatch.Available() || mark.Hatch.Generator != op.Hatch.Generator {
		return fmt.Errorf("E_UNSUPPORTED_GENERATOR: hatch %q cannot change its saved generator version", op.PartID)
	}
	if mark.OverridePath != "" && !reflect.DeepEqual(mark.Hatch, op.Hatch) {
		return overrideConflict(mark.ID, base)
	}
	recipe := *op.Hatch
	recipe.Guide = slices.Clone(recipe.Guide)
	if recipe.Band != nil {
		band := *recipe.Band
		band.Stations = slices.Clone(band.Stations)
		recipe.Band = &band
	}
	mark.Hatch = &recipe
	return nil
}

func (e editEffects) setPressureStroke(op EditOperation, base string) error {
	mark := e.findPaint(op.PartID)
	if mark == nil || mark.Pressure == nil {
		return fmt.Errorf("E_ID: %q is not a pressure stroke", op.PartID)
	}
	if !mark.Pressure.Available() || op.Pressure.Brush != mark.Pressure.Brush || op.Pressure.Sampling != mark.Pressure.Sampling {
		return fmt.Errorf("E_UNSUPPORTED_GENERATOR: pressure stroke %q cannot change its saved brush version", op.PartID)
	}
	if mark.OverridePath != "" && !reflect.DeepEqual(mark.Pressure, op.Pressure) {
		return overrideConflict(mark.ID, base)
	}
	mark.Pressure = op.Pressure.Clone()
	return nil
}

func (e editEffects) usedDrawingIDs() map[string]bool {
	used := make(map[string]bool)
	for id := range e.shapes {
		used[id] = true
	}
	for _, layer := range e.layers {
		used[layer.ID] = true
		for _, mark := range layer.Marks {
			used[mark.ID] = true
		}
	}
	return used
}

func reserveMarkIDs(used map[string]bool, marks []pilot.Mark) error {
	for _, mark := range marks {
		if used[mark.ID] {
			return fmt.Errorf("E_ID: paint ID %q is already used", mark.ID)
		}
		used[mark.ID] = true
	}
	return nil
}

func (e *editEffects) addLayer(op EditOperation) error {
	at := slices.IndexFunc(e.layers, func(layer pilot.Layer) bool { return layer.ID == op.Layer.AfterLayerID })
	if at < 0 && op.Layer.AfterLayerID != "" {
		return fmt.Errorf("E_ID: preceding layer %q does not exist", op.Layer.AfterLayerID)
	}
	used := e.usedDrawingIDs()
	if used[op.PartID] {
		return fmt.Errorf("E_ID: layer ID %q is already used", op.PartID)
	}
	used[op.PartID] = true
	if err := reserveMarkIDs(used, op.Layer.Marks); err != nil {
		return err
	}
	var layerOpacity *uint16
	if op.Layer.Opacity != nil && *op.Layer.Opacity != 65535 {
		v := *op.Layer.Opacity
		layerOpacity = &v
	}
	e.layers = slices.Insert(e.layers, at+1, pilot.Layer{
		ID: op.PartID, Name: op.Layer.Name, Locked: op.Layer.Locked, Hidden: op.Layer.Hidden,
		Alternate: op.Layer.Alternate, VariantGroup: op.Layer.VariantGroup, VariantName: op.Layer.VariantName,
		BlendMode: op.Layer.BlendMode, Opacity: layerOpacity, BlurRadius: op.Layer.BlurRadius,
		ClipToBelow: op.Layer.ClipToBelow, Texture: op.Layer.Texture.Clone(),
		Group: op.Layer.Group, ColorSpace: op.Layer.ColorSpace,
		ColorAdjust: op.Layer.ColorAdjust.Clone(), Effects: pilot.CloneLayerEffects(op.Layer.Effects),
		Mask: op.Layer.Mask.Clone(), LineartTint: op.Layer.LineartTint.Clone(),
		Symmetry: op.Layer.Symmetry.Clone(), Warp: op.Layer.Warp.Clone(),
		Marks: slices.Clone(op.Layer.Marks),
	})
	return nil
}

func (e editEffects) addMarks(op EditOperation) error {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ID != op.PartID || layer.ReferenceOnly {
			continue
		}
		if layer.Locked {
			return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot accept new paint", layer.ID)
		}
		if err := reserveMarkIDs(e.usedDrawingIDs(), op.Marks); err != nil {
			return err
		}
		layer.Marks = append(layer.Marks, op.Marks...)
		return nil
	}
	return fmt.Errorf("E_ID: drawing layer %q does not exist", op.PartID)
}

func (e editEffects) removeMark(id string) error {
	for i := range e.layers {
		layer := &e.layers[i]
		if layer.ReferenceOnly {
			continue
		}
		if at := slices.IndexFunc(layer.Marks, func(mark pilot.Mark) bool { return mark.ID == id }); at >= 0 {
			if layer.Locked {
				return fmt.Errorf("E_LAYER_LOCKED: layer %q protects paint %q", layer.ID, id)
			}
			layer.Marks = slices.Delete(layer.Marks, at, at+1)
			return nil
		}
	}
	return fmt.Errorf("E_ID: paint operation %q does not exist", id)
}

func (e editEffects) checkOverrides(base string, affected func(pilot.Mark) bool) error {
	for _, layer := range e.layers {
		for _, mark := range layer.Marks {
			if mark.OverridePath != "" && affected(mark) {
				return overrideConflict(mark.ID, base)
			}
		}
	}
	return nil
}

func overrideConflict(id, base string) error {
	return fmt.Errorf("E_OVERRIDE_CONFLICT: %s retains a manual path on revision %s", id, base)
}

type transition struct {
	writes []string
	edit   *pilot.Edit
}

// WriteScopeViolation reports the exact candidate writes that exceeded the
// request's allowlist.
type WriteScopeViolation struct {
	RequiredIDs []string              `json:"required_write_ids"`
	MissingIDs  []string              `json:"missing_write_ids"`
	Base        *RevisionRef          `json:"base,omitempty"`
	StageImpact *pilot.WorkflowImpact `json:"stage_impact,omitempty"`
}

func (v *WriteScopeViolation) Error() string {
	return fmt.Sprintf("E_WRITE_SCOPE: add the dependent write IDs %q", v.MissingIDs)
}

// auditCandidate checks the entire snapshot against the requested source
// changes. It never runs a generator. Issued preview records bind the exact
// output of the fringe generator to its versioned request.
func layerStyleEqual(a, b pilot.Layer) bool {
	opA, opB := uint16(65535), uint16(65535)
	if a.Opacity != nil {
		opA = *a.Opacity
	}
	if b.Opacity != nil {
		opB = *b.Opacity
	}
	return a.BlendMode == b.BlendMode && opA == opB && a.BlurRadius == b.BlurRadius &&
		a.ClipToBelow == b.ClipToBelow && a.Texture.Equal(b.Texture) &&
		a.Group == b.Group && a.ColorSpace == b.ColorSpace &&
		a.ColorAdjust.Equal(b.ColorAdjust) && pilot.LayerEffectsEqual(a.Effects, b.Effects) &&
		a.Mask.Equal(b.Mask) && a.LineartTint.Equal(b.LineartTint) &&
		a.Symmetry.Equal(b.Symmetry) && a.Warp.Equal(b.Warp)
}

func auditCandidate(before pilot.Revision, req Request, after pilot.Revision, effects editEffects) (transition, error) {
	t := transition{writes: make([]string, 0)}
	wantW, wantH := before.Width, before.Height
	if effects.canvasResized {
		wantW, wantH = effects.width, effects.height
	}
	wantBrief := before.Brief
	if effects.briefChanged {
		wantBrief = effects.brief
	}
	if effects.paletteChanged {
		wantBrief.Palette = effects.palette
	}
	wantPerspective := before.Perspective
	if effects.perspectiveChanged {
		wantPerspective = effects.perspective
	}
	if after.ID != revisionID(req.BaseRevision+1) || after.Parent != before.ID ||
		after.Width != wantW || after.Height != wantH || after.Profile != before.Profile ||
		!reflect.DeepEqual(after.Brief, wantBrief) ||
		!after.Perspective.Equal(wantPerspective) ||
		len(after.Shapes) != len(effects.shapes) ||
		!groupsMatch(after.Groups, effects.groups, after.Shapes, after.Brief.Palette) ||
		!symbolsEqual(after.Symbols, effects.symbols) ||
		!reflect.DeepEqual(after.Rig, effects.rig) || !reflect.DeepEqual(after.RigPresets, effects.rigPresets) || !layersMatch(after.Layers, effects.layers, after.Shapes, after.Brief.Palette) || !reflect.DeepEqual(after.MotionParts, effects.motionParts) {
		return t, errors.New("E_WRITE_SCOPE: candidate changes metadata or drawing structure outside the request")
	}
	if err := after.Validate(); err != nil {
		if errors.Is(err, pilot.ErrMotionMapping) {
			return t, err
		}
		return t, fmt.Errorf("E_PROPOSAL_INVALID: %w", err)
	}
	if err := pilot.CheckPaintStudyTransition(before, after); err != nil {
		return t, err
	}
	oldLength := before.Shapes[pilot.FringeShape].Length
	stretched := effects.fringeLength != 0 && effects.fringeLength != oldLength
	summary := pilot.Edit{}
	if stretched {
		summary = pilot.Edit{Request: "stretch fringe", Shape: pilot.FringeShape, OldLength: oldLength, NewLength: effects.fringeLength}
	}
	for _, id := range slices.Sorted(maps.Keys(effects.shapes)) {
		want := effects.shapes[id]
		item, ok := after.Shapes[id]
		if !ok {
			return t, fmt.Errorf("E_WRITE_SCOPE: candidate removed shape %q", id)
		}
		if stretched && (id == pilot.FringeShape || id == pilot.FringeShadeShape) {
			if id == pilot.FringeShape {
				want.Length = effects.fringeLength
			}
			if item.Rule != want.Rule || item.Length != want.Length || item.Path == want.Path {
				return t, fmt.Errorf("E_PROPOSAL_INVALID: inconsistent stretch result for %q", id)
			}
		} else {
			if !item.Equal(want) {
				return t, fmt.Errorf("E_WRITE_SCOPE: candidate shape %q differs from the request", id)
			}
			if !want.Equal(before.Shapes[id]) {
				summary.PathIDs = append(summary.PathIDs, id)
			}
		}
		if !item.Equal(before.Shapes[id]) {
			t.writes = append(t.writes, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(before.Shapes)) {
		if _, ok := after.Shapes[id]; ok {
			continue
		}
		if !effects.removedShapes[id] {
			return t, fmt.Errorf("E_WRITE_SCOPE: candidate removed shape %q outside the request", id)
		}
		t.writes = append(t.writes, id)
		summary.PathIDs = append(summary.PathIDs, id)
		if summary.Request == "" {
			summary.Request = "remove shape"
		}
	}
	if before.Width != after.Width || before.Height != after.Height ||
		!reflect.DeepEqual(before.Brief.Guides, after.Brief.Guides) ||
		!reflect.DeepEqual(before.Brief.Anchors, after.Brief.Anchors) {
		if !slices.Contains(t.writes, CanvasMappingID) {
			t.writes = append(t.writes, CanvasMappingID)
		}
		if summary.Request == "" {
			summary.Request = "resize canvas"
		}
	}
	if !before.Perspective.Equal(after.Perspective) {
		if !slices.Contains(t.writes, PerspectiveMappingID) {
			t.writes = append(t.writes, PerspectiveMappingID)
		}
		if summary.Request == "" {
			summary.Request = "edit perspective"
		}
	}
	if effects.paletteChanged {
		tokens := make(map[string]bool, len(before.Brief.Palette)+len(after.Brief.Palette))
		for k := range before.Brief.Palette {
			tokens[k] = true
		}
		for k := range after.Brief.Palette {
			tokens[k] = true
		}
		for _, tok := range slices.Sorted(maps.Keys(tokens)) {
			if before.Brief.Palette[tok] != after.Brief.Palette[tok] {
				t.writes = append(t.writes, "palette:"+tok)
				if summary.Request == "" {
					summary.Request = "edit palette"
				}
			}
		}
	}
	if !groupsMatch(after.Groups, before.Groups, after.Shapes, after.Brief.Palette) {
		oldG := make(map[string]pilot.LayerGroup, len(before.Groups))
		newG := make(map[string]pilot.LayerGroup, len(after.Groups))
		for _, g := range before.Groups {
			oldG[g.ID] = g
		}
		for _, g := range after.Groups {
			newG[g.ID] = g
		}
		allG := make(map[string]bool, len(oldG)+len(newG))
		for id := range oldG {
			allG[id] = true
		}
		for id := range newG {
			allG[id] = true
		}
		for _, id := range slices.Sorted(maps.Keys(allG)) {
			ga, okA := oldG[id]
			gb, okB := newG[id]
			if okA != okB || !ga.Equal(gb) {
				if !slices.Contains(t.writes, id) {
					t.writes = append(t.writes, id)
				}
				if summary.Request == "" {
					summary.Request = "edit layer groups"
				}
			}
		}
	}
	if !symbolsEqual(after.Symbols, before.Symbols) {
		allS := make(map[string]bool, len(before.Symbols)+len(after.Symbols))
		for id := range before.Symbols {
			allS[id] = true
		}
		for id := range after.Symbols {
			allS[id] = true
		}
		for _, id := range slices.Sorted(maps.Keys(allS)) {
			sa, okA := before.Symbols[id]
			sb, okB := after.Symbols[id]
			if okA != okB || !symbolsEqual(map[string]pilot.Symbol{id: sa}, map[string]pilot.Symbol{id: sb}) {
				if !slices.Contains(t.writes, id) {
					t.writes = append(t.writes, id)
				}
				if summary.Request == "" {
					summary.Request = "edit symbols"
				}
			}
		}
	}
	oldLayers := make(map[string]pilot.Layer, len(before.Layers))
	oldLayerOrder := make([]string, 0, len(before.Layers))
	oldOperations := make(map[string]pilot.Operation, len(before.Frozen))
	oldPaint := make(map[string]pilot.Mark, len(before.Frozen))
	oldOwners := make(map[string]string, len(before.Frozen))
	newLayers := make(map[string]bool, len(after.Layers))
	newLayerOrder := make([]string, 0, len(after.Layers))
	retainedMarks := make(map[string]bool, len(after.Frozen))
	for _, layer := range before.Layers {
		oldLayers[layer.ID] = layer
		oldLayerOrder = append(oldLayerOrder, layer.ID)
		for _, mark := range layer.Marks {
			oldPaint[mark.ID] = mark
			oldOwners[mark.ID] = layer.ID
		}
	}
	for _, op := range before.Frozen {
		oldOperations[op.ID] = op
	}
	index := 0
	for _, layer := range after.Layers {
		newLayers[layer.ID] = true
		newLayerOrder = append(newLayerOrder, layer.ID)
		oldLayer, existed := oldLayers[layer.ID]
		if !existed {
			summary.AddedLayers = append(summary.AddedLayers, layer.ID)
			t.writes = append(t.writes, layer.ID)
		} else {
			if oldLayer.Locked && !effects.canvasResized && (!layerStyleEqual(oldLayer, layer) || oldLayer.Name != layer.Name || oldLayer.Hidden != layer.Hidden) {
				return t, fmt.Errorf("E_LAYER_LOCKED: layer %q cannot change style or metadata", layer.ID)
			}
			if oldLayer.Locked != layer.Locked {
				summary.Request = "edit layer locks"
				t.writes = append(t.writes, layer.ID)
			} else if oldLayer.Alternate != layer.Alternate || oldLayer.VariantGroup != layer.VariantGroup || oldLayer.VariantName != layer.VariantName {
				summary.Request = "edit layer variants"
				t.writes = append(t.writes, layer.ID)
			} else if oldLayer.Hidden != layer.Hidden {
				if summary.Request == "" {
					summary.Request = "edit layer visibility"
				}
				t.writes = append(t.writes, layer.ID)
			} else if oldLayer.Name != layer.Name {
				if summary.Request == "" {
					summary.Request = "rename layer"
				}
				t.writes = append(t.writes, layer.ID)
			} else if !layerStyleEqual(oldLayer, layer) {
				if summary.Request == "" {
					summary.Request = "edit layer style"
				}
				t.writes = append(t.writes, layer.ID)
			} else if effects.removedLayers[layer.ID] || !slices.EqualFunc(oldLayer.Marks, layer.Marks,
				func(a, b pilot.Mark) bool { return a.ID == b.ID }) {
				summary.Request = "edit drawing geometry"
				t.writes = append(t.writes, layer.ID)
			}
		}
		for _, mark := range layer.Marks {
			retainedMarks[mark.ID] = true
			oldOp, existed := oldOperations[mark.ID]
			op := after.Frozen[index]
			oldMark := oldPaint[mark.ID]
			if oldLayer.Locked && !effects.canvasResized && (!oldOp.Equal(op) || !reflect.DeepEqual(oldMark, mark) ||
				slices.ContainsFunc(oldMark.ShapeInputs(), func(id string) bool {
					return !before.Shapes[id].Equal(after.Shapes[id])
				})) {
				return t, fmt.Errorf("E_LAYER_LOCKED: layer %q protects paint %q", layer.ID, mark.ID)
			}
			if (!oldOp.Equal(op) || oldOwners[mark.ID] != layer.ID || effects.reorderedMarks[mark.ID]) && !slices.Contains(t.writes, mark.ID) {
				t.writes = append(t.writes, mark.ID)
			}
			if existed {
				if oldMark.Path != mark.Path {
					summary.PathIDs = append(summary.PathIDs, mark.ID)
				}
				widthChanged := oldOp.Stroke != op.Stroke
				if widthChanged || !reflect.DeepEqual(oldMark.Pressure, mark.Pressure) {
					summary.StrokeIDs = append(summary.StrokeIDs, mark.ID)
				}
				if !reflect.DeepEqual(oldMark.Hatch, mark.Hatch) {
					summary.HatchIDs = append(summary.HatchIDs, mark.ID)
				}
				if !reflect.DeepEqual(oldMark.Dry, mark.Dry) {
					summary.DryIDs = append(summary.DryIDs, mark.ID)
				}
				if widthChanged || (stretched && mark.DependsOnFringe()) || oldOp.Path != op.Path || oldOp.ClipPath != op.ClipPath ||
					!slices.Equal(oldOp.ClipPaths, op.ClipPaths) || !slices.Equal(oldOp.OcclusionPaths, op.OcclusionPaths) ||
					oldOp.PressureBinding != op.PressureBinding || oldOp.HatchBinding != op.HatchBinding || oldOp.DryBinding != op.DryBinding {
					summary.Recomputed = append(summary.Recomputed, mark.ID)
				}
			}
			index++
		}
	}
	if !slices.Equal(oldLayerOrder, newLayerOrder) {
		for _, id := range slices.Sorted(maps.Keys(effects.reorderedLayers)) {
			if !slices.Contains(t.writes, id) {
				t.writes = append(t.writes, id)
			}
		}
		summary.Request = "edit drawing geometry"
	}
	for _, layer := range before.Layers {
		if !newLayers[layer.ID] {
			if layer.Locked {
				return t, fmt.Errorf("E_LAYER_LOCKED: layer %q cannot be removed", layer.ID)
			}
			summary.RemovedLayers = append(summary.RemovedLayers, layer.ID)
			t.writes = append(t.writes, layer.ID)
		}
		for _, mark := range layer.Marks {
			if !retainedMarks[mark.ID] {
				t.writes = append(t.writes, mark.ID)
			}
		}
	}
	if len(summary.PathIDs)+len(summary.AddedLayers)+len(summary.RemovedLayers)+len(summary.StrokeIDs)+len(summary.HatchIDs)+len(summary.DryIDs) != 0 {
		summary.Request = "edit drawing geometry"
	}
	if !reflect.DeepEqual(before.Rig, after.Rig) || !reflect.DeepEqual(before.RigPresets, after.RigPresets) {
		summary.RigChanged = true
		if summary.Request == "" {
			summary.Request = "edit Inochi rig"
		}
		t.writes = append(t.writes, RigMappingID)
	}
	summary.MotionPartIDs, summary.MotionOrderChanged = motionChanges(before.MotionParts, after.MotionParts)
	if len(summary.MotionPartIDs) != 0 || summary.MotionOrderChanged {
		if summary.Request == "" {
			summary.Request = "edit motion mapping"
		}
		t.writes = append(t.writes, MotionMappingID)
		for _, id := range summary.MotionPartIDs {
			t.writes = append(t.writes, "motion-part:"+id)
		}
	}
	if summary.Request != "" {
		t.edit = &summary
	}
	allowed := make(map[string]bool, len(req.AllowedWriteIDs))
	for _, id := range req.AllowedWriteIDs {
		allowed[id] = true
	}
	var missing []string
	for _, id := range t.writes {
		if !allowed[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) != 0 {
		return t, &WriteScopeViolation{RequiredIDs: t.writes, MissingIDs: missing}
	}
	return t, nil
}

func motionChanges(before, after []pilot.MotionPart) ([]string, bool) {
	oldParts, newParts := make(map[string]pilot.MotionPart), make(map[string]pilot.MotionPart)
	oldOrder, newOrder := make([]string, 0, len(before)), make([]string, 0, len(after))
	for _, part := range before {
		oldParts[part.ID], oldOrder = part, append(oldOrder, part.ID)
	}
	for _, part := range after {
		newParts[part.ID], newOrder = part, append(newOrder, part.ID)
	}
	changed := make(map[string]bool)
	for id, part := range oldParts {
		if !reflect.DeepEqual(part, newParts[id]) {
			changed[id] = true
		}
	}
	for id := range newParts {
		if _, found := oldParts[id]; !found {
			changed[id] = true
		}
	}
	return slices.Sorted(maps.Keys(changed)), !slices.Equal(oldOrder, newOrder)
}
