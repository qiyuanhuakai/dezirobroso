package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
)

const (
	PerspectiveMappingID = "perspective"
	CanvasMappingID      = "canvas"
)

// validateEditRibbonBrush validates RibbonBrush while allowing "$token" palette refs in OutlineColor.
func validateEditRibbonBrush(r *pilot.RibbonBrush) error {
	if r == nil {
		return nil
	}
	cp := r.Clone()
	if strings.HasPrefix(cp.OutlineColor, "$") && len(cp.OutlineColor) > 1 {
		cp.OutlineColor = "#000000"
	}
	return cp.Validate()
}

// validateEditPathBlend validates PathBlendSpec while allowing "$token" palette refs in ColorStart/ColorEnd.
func validateEditPathBlend(b *pilot.PathBlendSpec) error {
	if b == nil {
		return nil
	}
	cp := b.Clone()
	if strings.HasPrefix(cp.ColorStart, "$") && len(cp.ColorStart) > 1 {
		cp.ColorStart = "#000000"
	}
	if strings.HasPrefix(cp.ColorEnd, "$") && len(cp.ColorEnd) > 1 {
		cp.ColorEnd = "#000000"
	}
	return cp.Validate()
}

// validateEditSpeechBubble validates SpeechBubbleSpec while allowing "$token" palette refs in FillColor/OutlineColor.
func validateEditSpeechBubble(b *pilot.SpeechBubbleSpec) error {
	if b == nil {
		return nil
	}
	cp := b.Clone()
	if strings.HasPrefix(cp.FillColor, "$") && len(cp.FillColor) > 1 {
		cp.FillColor = "#ffffff"
	}
	if strings.HasPrefix(cp.OutlineColor, "$") && len(cp.OutlineColor) > 1 {
		cp.OutlineColor = "#000000"
	}
	return cp.Validate()
}

// validateEditTextSpec validates TextSpec while allowing "$token" palette refs in OutlineColor and Spans[i].Color.
func validateEditTextSpec(t *pilot.TextSpec) error {
	if t == nil {
		return nil
	}
	cp := t.Clone()
	if strings.HasPrefix(cp.OutlineColor, "$") && len(cp.OutlineColor) > 1 {
		cp.OutlineColor = "#000000"
	}
	for i := range cp.Spans {
		if strings.HasPrefix(cp.Spans[i].Color, "$") && len(cp.Spans[i].Color) > 1 {
			cp.Spans[i].Color = "#000000"
		}
	}
	return cp.Validate()
}

func validateV0437RequestFields(raw []byte, op string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	switch op {
	case "project_perspective":
		keys := []string{"op", "part_id"}
		for _, k := range []string{"perspective", "plane_projection", "grid_layer_id", "grid_layer_name", "layer_id"} {
			if v, ok := fields[k]; ok {
				if string(v) == "null" {
					return fmt.Errorf("project_perspective %s cannot be null", k)
				}
				keys = append(keys, k)
			}
		}
		for _, k := range []string{"clear_perspective", "destructive"} {
			if v, ok := fields[k]; ok {
				if string(v) != "true" && string(v) != "false" {
					return fmt.Errorf("project_perspective %s must be a boolean", k)
				}
				keys = append(keys, k)
			}
		}
		return requireObjectFields(fields, keys...)

	case "fillet_path":
		keys := []string{"op", "part_id", "radius_px"}
		if v, ok := fields["source_shape"]; ok {
			if string(v) == "null" {
				return errors.New("fillet_path source_shape must be a string")
			}
			keys = append(keys, "source_shape")
		}
		if err := requireObjectFields(fields, keys...); err != nil {
			return err
		}
		if string(fields["radius_px"]) == "null" {
			return errors.New("fillet_path radius_px must be numeric")
		}
		return nil

	case "smooth_path":
		keys := []string{"op", "part_id"}
		if v, ok := fields["source_shape"]; ok {
			if string(v) == "null" {
				return errors.New("smooth_path source_shape must be a string")
			}
			keys = append(keys, "source_shape")
		}
		if v, ok := fields["tolerance_px"]; ok {
			if string(v) == "null" {
				return errors.New("smooth_path tolerance_px must be numeric")
			}
			keys = append(keys, "tolerance_px")
		}
		if v, ok := fields["iterations"]; ok {
			if string(v) == "null" {
				return errors.New("smooth_path iterations must be an integer")
			}
			keys = append(keys, "iterations")
		}
		return requireObjectFields(fields, keys...)

	case "blend_paths":
		keys := []string{"op", "part_id", "path_blend"}
		if v, ok := fields["layer_id"]; ok {
			if string(v) == "null" {
				return errors.New("blend_paths layer_id must be a string")
			}
			keys = append(keys, "layer_id")
		}
		if err := requireObjectFields(fields, keys...); err != nil {
			return err
		}
		if string(fields["path_blend"]) == "null" {
			return errors.New("blend_paths path_blend must be an object")
		}
		return nil

	case "resize_canvas":
		keys := []string{"op", "part_id", "width", "height"}
		if v, ok := fields["anchor"]; ok {
			if string(v) == "null" {
				return errors.New("resize_canvas anchor must be a string")
			}
			keys = append(keys, "anchor")
		}
		for _, k := range []string{"offset_x", "offset_y"} {
			if v, ok := fields[k]; ok {
				if string(v) == "null" {
					return fmt.Errorf("resize_canvas %s must be numeric", k)
				}
				keys = append(keys, k)
			}
		}
		if err := requireObjectFields(fields, keys...); err != nil {
			return err
		}
		if string(fields["width"]) == "null" || string(fields["height"]) == "null" {
			return errors.New("resize_canvas width and height must be integers")
		}
		return nil

	default:
		return fmt.Errorf("E_UNSUPPORTED_OPERATION: %s", op)
	}
}

func validateV0437Op(op EditOperation) error {
	switch op.Op {
	case "project_perspective":
		if op.ClearPerspective && (op.Perspective != nil || op.GridLayerID != "" || op.PlaneProjection != nil) {
			return errors.New("E_SCHEMA: project_perspective clear_perspective cannot be combined with perspective, grid_layer_id, or plane_projection")
		}
		if !op.ClearPerspective && op.Perspective == nil && op.GridLayerID == "" && op.PlaneProjection == nil {
			return errors.New("E_SCHEMA: project_perspective requires at least one of perspective, clear_perspective, grid_layer_id, or plane_projection")
		}
		if op.Perspective != nil {
			if err := op.Perspective.Validate(); err != nil {
				return fmt.Errorf("E_SCHEMA: project_perspective: %w", err)
			}
		}
		if op.GridLayerID != "" && !validID(op.GridLayerID, 128) {
			return errors.New("E_SCHEMA: invalid project_perspective grid_layer_id")
		}
		if op.GridLayerName != "" && !validID(op.GridLayerName, 128) {
			return errors.New("E_SCHEMA: invalid project_perspective grid_layer_name")
		}
		if op.LayerID != "" && !validID(op.LayerID, 128) {
			return errors.New("E_SCHEMA: invalid project_perspective layer_id")
		}
		if op.PlaneProjection != nil {
			switch op.PlaneProjection.Plane {
			case pilot.PlaneGround, pilot.PlaneLeftWall, pilot.PlaneRightWall, pilot.PlaneCeiling:
			default:
				return fmt.Errorf("E_SCHEMA: unsupported project_perspective plane %q", op.PlaneProjection.Plane)
			}
		}
		return nil

	case "fillet_path":
		if op.RadiusPx == nil || math.IsNaN(*op.RadiusPx) || math.IsInf(*op.RadiusPx, 0) || *op.RadiusPx <= 0 || *op.RadiusPx > pilot.PathCoordinateLimit {
			return fmt.Errorf("E_SCHEMA: fillet_path radius_px must be finite and in (0, %d]", pilot.PathCoordinateLimit)
		}
		if op.SourceShape != "" && !validID(op.SourceShape, 128) {
			return errors.New("E_SCHEMA: invalid fillet_path source_shape")
		}
		return nil

	case "smooth_path":
		if op.SourceShape != "" && !validID(op.SourceShape, 128) {
			return errors.New("E_SCHEMA: invalid smooth_path source_shape")
		}
		if op.TolerancePx != nil {
			tol := *op.TolerancePx
			if math.IsNaN(tol) || math.IsInf(tol, 0) || tol < 0 || tol > pilot.PathCoordinateLimit {
				return fmt.Errorf("E_SCHEMA: smooth_path tolerance_px must be finite and in [0, %d]", pilot.PathCoordinateLimit)
			}
		}
		if op.Iterations != nil && (*op.Iterations < 0 || *op.Iterations > pilot.MaxSmoothIterations) {
			return fmt.Errorf("E_SCHEMA: smooth_path iterations must be in [0, %d]", pilot.MaxSmoothIterations)
		}
		return nil

	case "blend_paths":
		if op.PathBlend == nil {
			return errors.New("E_SCHEMA: blend_paths requires path_blend")
		}
		if err := validateEditPathBlend(op.PathBlend); err != nil {
			return fmt.Errorf("E_SCHEMA: blend_paths: %w", err)
		}
		if op.LayerID != "" && !validID(op.LayerID, 128) {
			return errors.New("E_SCHEMA: invalid blend_paths layer_id")
		}
		return nil

	case "resize_canvas":
		if op.CanvasWidth <= 0 || op.CanvasWidth > pilot.MaxCanvasDimension ||
			op.CanvasHeight <= 0 || op.CanvasHeight > pilot.MaxCanvasDimension {
			return fmt.Errorf("E_SCHEMA: resize_canvas width and height must be in [1, %d]", pilot.MaxCanvasDimension)
		}
		switch op.Anchor {
		case "", "top-left", "top", "top-right", "left", "center", "right", "bottom-left", "bottom", "bottom-right":
		default:
			return fmt.Errorf("E_SCHEMA: unsupported resize_canvas anchor %q", op.Anchor)
		}
		if op.OffsetX != nil && (math.IsNaN(*op.OffsetX) || math.IsInf(*op.OffsetX, 0) || math.Abs(*op.OffsetX) > pilot.PathCoordinateLimit) {
			return errors.New("E_SCHEMA: resize_canvas offset_x out of range")
		}
		if op.OffsetY != nil && (math.IsNaN(*op.OffsetY) || math.IsInf(*op.OffsetY, 0) || math.Abs(*op.OffsetY) > pilot.PathCoordinateLimit) {
			return errors.New("E_SCHEMA: resize_canvas offset_y out of range")
		}
		return nil
	}
	return nil
}

func (e *editEffects) projectPerspective(before pilot.Revision, op EditOperation) error {
	if op.ClearPerspective {
		e.perspective = nil
		e.perspectiveChanged = true
		return nil
	}
	if op.Perspective != nil {
		e.perspective = op.Perspective.Clone()
		e.perspectiveChanged = true
	}

	spec := e.perspective
	if spec == nil {
		return errors.New("E_SCHEMA: project_perspective requires an active perspective spec")
	}

	curW, curH := e.canvasSize(before)

	if op.GridLayerID != "" {
		gridPath, err := pilot.CompilePerspectiveGridPath(spec, curW, curH)
		if err != nil {
			return fmt.Errorf("E_GEOMETRY: perspective grid: %w", err)
		}
		gridColor := spec.Color
		if gridColor == "" {
			gridColor = "#3b82f6"
		}
		var gridOpacity *uint16
		if spec.Opacity != nil {
			v := *spec.Opacity
			gridOpacity = &v
		}
		gridName := op.GridLayerName
		if gridName == "" {
			gridName = "Perspective Grid"
		}
		markID := op.GridLayerID + "-grid"
		gridMark := pilot.Mark{
			ID:     markID,
			Stage:  pilot.Lineart,
			Path:   gridPath,
			Color:  gridColor,
			Stroke: 1.0,
		}
		existingIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool { return l.ID == op.GridLayerID })
		if existingIdx >= 0 {
			if !e.layers[existingIdx].ReferenceOnly {
				return fmt.Errorf("E_ID: grid_layer_id %q collides with a drawing layer", op.GridLayerID)
			}
			e.layers[existingIdx].Name = gridName
			e.layers[existingIdx].Opacity = gridOpacity
			e.layers[existingIdx].Marks = []pilot.Mark{gridMark}
		} else {
			used := e.usedDrawingIDs()
			if used[op.GridLayerID] || used[markID] {
				return fmt.Errorf("E_ID: perspective grid layer/mark ID %q is already used", op.GridLayerID)
			}
			e.layers = append(e.layers, pilot.Layer{
				ID:            op.GridLayerID,
				Name:          gridName,
				ReferenceOnly: true,
				Opacity:       gridOpacity,
				Marks:         []pilot.Mark{gridMark},
			})
		}
	}

	if op.PlaneProjection != nil {
		quad, err := pilot.ProjectPlaneQuad(spec, *op.PlaneProjection, curW, curH)
		if err != nil {
			return fmt.Errorf("E_GEOMETRY: project_perspective: %w", err)
		}
		warp := &pilot.WarpSpec{Kind: pilot.WarpPerspective, DstQuad: quad}
		if err := warp.Validate(); err != nil {
			return fmt.Errorf("E_GEOMETRY: project_perspective warp: %w", err)
		}

		// Target resolution: explicit layer_id > matching shape part_id > matching layer part_id.
		if op.LayerID != "" {
			subOp := EditOperation{
				Op:          "warp_layer",
				PartID:      op.LayerID,
				Warp:        warp,
				Destructive: op.Destructive,
			}
			curRev := before
			curRev.Width, curRev.Height = curW, curH
			return e.warpLayer(curRev, subOp)
		}
		if sh, ok := e.shapes[op.PartID]; ok && sh.Path != "" {
			if err := e.checkOverrides(before.ID, func(mark pilot.Mark) bool { return mark.UsesShape(op.PartID) }); err != nil {
				return err
			}
			defaultRect := [4]float64{0, 0, float64(curW), float64(curH)}
			warped, err := warp.WarpPath(sh.Path, defaultRect)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: project_perspective shape %q: %w", op.PartID, err)
			}
			sh.Path = warped
			sh.Primitive = nil
			e.shapes[op.PartID] = sh
			return nil
		}
		if slices.ContainsFunc(e.layers, func(l pilot.Layer) bool { return l.ID == op.PartID && !l.ReferenceOnly }) {
			subOp := EditOperation{
				Op:          "warp_layer",
				PartID:      op.PartID,
				Warp:        warp,
				Destructive: op.Destructive,
			}
			curRev := before
			curRev.Width, curRev.Height = curW, curH
			return e.warpLayer(curRev, subOp)
		}
		return fmt.Errorf("E_ID: project_perspective target %q is neither a shape nor a drawing layer", op.PartID)
	}
	return nil
}

func (e *editEffects) filletPath(before pilot.Revision, op EditOperation) error {
	srcID := op.SourceShape
	if srcID == "" {
		srcID = op.PartID
	}
	sh, ok := e.shapes[srcID]
	if !ok || sh.Path == "" {
		return fmt.Errorf("E_ID: shape %q does not exist", srcID)
	}
	if _, existed := e.shapes[op.PartID]; existed {
		if err := e.checkOverrides(before.ID, func(mark pilot.Mark) bool { return mark.UsesShape(op.PartID) }); err != nil {
			return err
		}
	}
	filleted, err := pilot.FilletPath(sh.Path, *op.RadiusPx)
	if err != nil {
		return fmt.Errorf("E_GEOMETRY: fillet_path: %w", err)
	}
	if e.shapes == nil {
		e.shapes = make(map[string]pilot.Shape)
	}
	e.shapes[op.PartID] = pilot.Shape{Path: filleted}
	return nil
}

func (e *editEffects) smoothPath(before pilot.Revision, op EditOperation) error {
	srcID := op.SourceShape
	if srcID == "" {
		srcID = op.PartID
	}
	sh, ok := e.shapes[srcID]
	if !ok || sh.Path == "" {
		return fmt.Errorf("E_ID: shape %q does not exist", srcID)
	}
	if _, existed := e.shapes[op.PartID]; existed {
		if err := e.checkOverrides(before.ID, func(mark pilot.Mark) bool { return mark.UsesShape(op.PartID) }); err != nil {
			return err
		}
	}
	var tol float64
	if op.TolerancePx != nil {
		tol = *op.TolerancePx
	}
	var iters int
	if op.Iterations != nil {
		iters = *op.Iterations
	}
	smoothed, err := pilot.SmoothPath(sh.Path, tol, iters)
	if err != nil {
		return fmt.Errorf("E_GEOMETRY: smooth_path: %w", err)
	}
	if e.shapes == nil {
		e.shapes = make(map[string]pilot.Shape)
	}
	e.shapes[op.PartID] = pilot.Shape{Path: smoothed}
	return nil
}

func (e *editEffects) blendPaths(op EditOperation) error {
	spec := op.PathBlend.Clone()
	if op.LayerID != "" {
		layerIdx := slices.IndexFunc(e.layers, func(l pilot.Layer) bool {
			return l.ID == op.LayerID && !l.ReferenceOnly
		})
		if layerIdx < 0 {
			return fmt.Errorf("E_ID: drawing layer %q does not exist", op.LayerID)
		}
		if e.layers[layerIdx].Locked {
			return fmt.Errorf("E_LAYER_LOCKED: layer %q cannot accept blend_paths mark", op.LayerID)
		}
		color := spec.ColorStart
		if color == "" {
			color = "#000000"
		}
		mark := pilot.Mark{
			ID:        op.PartID,
			Stage:     pilot.Base,
			Color:     color,
			PathBlend: spec,
		}
		if err := reserveMarkIDs(e.usedDrawingIDs(), []pilot.Mark{mark}); err != nil {
			return err
		}
		e.layers[layerIdx].Marks = append(e.layers[layerIdx].Marks, mark)
		return nil
	}

	pathA := spec.PathA
	if spec.ShapeA != "" {
		sh, ok := e.shapes[spec.ShapeA]
		if !ok || sh.Path == "" {
			return fmt.Errorf("E_ID: shape_a %q does not exist", spec.ShapeA)
		}
		pathA = sh.Path
	}
	pathB := spec.PathB
	if spec.ShapeB != "" {
		sh, ok := e.shapes[spec.ShapeB]
		if !ok || sh.Path == "" {
			return fmt.Errorf("E_ID: shape_b %q does not exist", spec.ShapeB)
		}
		pathB = sh.Path
	}
	blended, err := pilot.BlendPaths(pathA, pathB, spec.Steps)
	if err != nil {
		return fmt.Errorf("E_GEOMETRY: blend_paths: %w", err)
	}
	if e.shapes == nil {
		e.shapes = make(map[string]pilot.Shape)
	}
	for i, p := range blended {
		id := fmt.Sprintf("%s_%d", op.PartID, i+1)
		if !validID(id, 128) {
			return fmt.Errorf("E_SCHEMA: blended shape ID %q exceeds 128 characters", id)
		}
		e.shapes[id] = pilot.Shape{Path: p}
	}
	return nil
}

func (e *editEffects) canvasSize(before pilot.Revision) (int, int) {
	if e.canvasResized {
		return e.width, e.height
	}
	return before.Width, before.Height
}

func canvasResizeAnchorOffset(oldW, oldH, newW, newH int, anchor string) (float64, float64) {
	dw := float64(newW - oldW)
	dh := float64(newH - oldH)
	switch anchor {
	case "top-left":
		return 0, 0
	case "top":
		return dw * 0.5, 0
	case "top-right":
		return dw, 0
	case "left":
		return 0, dh * 0.5
	case "right":
		return dw, dh * 0.5
	case "bottom-left":
		return 0, dh
	case "bottom":
		return dw * 0.5, dh
	case "bottom-right":
		return dw, dh
	default: // "" or "center"
		return dw * 0.5, dh * 0.5
	}
}

func translateWarpSpec(w *pilot.WarpSpec, dx, dy float64) *pilot.WarpSpec {
	if w == nil {
		return nil
	}
	cp := w.Clone()
	if cp.SrcRect != nil {
		cp.SrcRect[0] += dx
		cp.SrcRect[1] += dy
	}
	for i := range cp.DstQuad {
		cp.DstQuad[i][0] += dx
		cp.DstQuad[i][1] += dy
	}
	for i := range cp.Points {
		cp.Points[i][0] += dx
		cp.Points[i][1] += dy
	}
	return cp
}

func (e *editEffects) resizeCanvas(before pilot.Revision, op EditOperation) error {
	oldW, oldH := e.canvasSize(before)
	dx, dy := canvasResizeAnchorOffset(oldW, oldH, op.CanvasWidth, op.CanvasHeight, op.Anchor)
	if op.OffsetX != nil {
		dx = *op.OffsetX
	}
	if op.OffsetY != nil {
		dy = *op.OffsetY
	}

	e.width = op.CanvasWidth
	e.height = op.CanvasHeight
	e.canvasResized = true

	if dx == 0 && dy == 0 {
		return nil
	}

	fn := func(x, y float64) (float64, float64) {
		return x + dx, y + dy
	}
	shiftPath := func(p string) (string, error) {
		if p == "" {
			return "", nil
		}
		return pilot.TranslatePath(p, float32(dx), float32(dy))
	}

	// Shift all shapes.
	for _, id := range slices.Sorted(maps.Keys(e.shapes)) {
		sh := e.shapes[id]
		if sh.Path != "" {
			np, err := shiftPath(sh.Path)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: resize_canvas shape %q: %w", id, err)
			}
			sh.Path = np
		}
		if sh.Primitive != nil {
			pr := *sh.Primitive
			pr.X += dx
			pr.Y += dy
			sh.Primitive = &pr
		}
		e.shapes[id] = sh
	}

	// Shift brief guides and anchors.
	if len(e.brief.Guides) > 0 {
		guides := slices.Clone(e.brief.Guides)
		for i := range guides {
			np, err := shiftPath(guides[i].Path)
			if err != nil {
				return fmt.Errorf("E_GEOMETRY: resize_canvas guide[%d]: %w", i, err)
			}
			guides[i].Path = np
		}
		e.brief.Guides = guides
		e.briefChanged = true
	}
	if len(e.brief.Anchors) > 0 {
		anchors := maps.Clone(e.brief.Anchors)
		idx, idy := int(math.Round(dx)), int(math.Round(dy))
		for k, pt := range anchors {
			anchors[k] = [2]int{pt[0] + idx, pt[1] + idy}
		}
		e.brief.Anchors = anchors
		e.briefChanged = true
	}

	// Shift perspective vanishing points & horizon.
	if e.perspective != nil {
		e.perspective = e.perspective.Transform(dx, dy, 1, 1)
		e.perspectiveChanged = true
	}

	// Shift group masks.
	for gi := range e.groups {
		if e.groups[gi].Mask != nil {
			nm := e.groups[gi].Mask.Transform(fn)
			if nm.Kind == pilot.MaskShape && nm.Shape == "" && nm.Path != "" {
				np, err := shiftPath(nm.Path)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas group %q mask: %w", e.groups[gi].ID, err)
				}
				nm.Path = np
			}
			e.groups[gi].Mask = nm
			e.groupsChanged = true
		}
	}

	// Shift every layer's style transforms and marks.
	for li := range e.layers {
		layer := &e.layers[li]
		if layer.Mask != nil {
			nm := layer.Mask.Transform(fn)
			if nm.Kind == pilot.MaskShape && nm.Shape == "" && nm.Path != "" {
				np, err := shiftPath(nm.Path)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas layer %q mask: %w", layer.ID, err)
				}
				nm.Path = np
			}
			layer.Mask = nm
		}
		if layer.Symmetry != nil {
			layer.Symmetry = layer.Symmetry.Transform(fn, 1, 0, "")
		}
		if layer.Warp != nil {
			layer.Warp = translateWarpSpec(layer.Warp, dx, dy)
		}

		for mi := range layer.Marks {
			m := cloneMark(layer.Marks[mi])
			if m.Path != "" {
				np, err := shiftPath(m.Path)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q: %w", m.ID, err)
				}
				m.Path = np
			}
			if m.OverridePath != "" {
				np, err := shiftPath(m.OverridePath)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q override: %w", m.ID, err)
				}
				m.OverridePath = np
			}
			if m.Gradient != nil {
				m.Gradient = pilot.TransformGradient(m.Gradient, fn, 1, 0, "")
			}
			if m.Pressure != nil {
				p := m.Pressure.Clone()
				for si, s := range p.Samples {
					p.Samples[si] = pilot.PressureSample{s[0] + dx, s[1] + dy, s[2]}
				}
				m.Pressure = p
			}
			if m.Hatch != nil {
				nh, err := pilot.TransformHatch(m.Hatch, fn, 1, 0, "")
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q hatch: %w", m.ID, err)
				}
				m.Hatch = nh
			}
			if m.Dry != nil {
				nd, err := pilot.TransformDryBrush(m.Dry, fn, 1, 0, "")
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q dry: %w", m.ID, err)
				}
				m.Dry = nd
			}
			if m.Mask != nil {
				nm := m.Mask.Transform(fn)
				if nm.Kind == pilot.MaskShape && nm.Shape == "" && nm.Path != "" {
					np, err := shiftPath(nm.Path)
					if err != nil {
						return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q mask: %w", m.ID, err)
					}
					nm.Path = np
				}
				m.Mask = nm
			}
			if m.Text != nil {
				nt := m.Text.Clone()
				nt.X += dx
				nt.Y += dy
				if nt.FollowShape == "" && nt.FollowPath != "" {
					np, err := shiftPath(nt.FollowPath)
					if err != nil {
						return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q text follow_path: %w", m.ID, err)
					}
					nt.FollowPath = np
				}
				m.Text = nt
			}
			if m.Image != nil {
				ni := m.Image.Clone()
				ni.X += dx
				ni.Y += dy
				m.Image = ni
			}
			if m.Symbol != nil {
				m.Symbol = pilot.TransformSymbolStamp(m.Symbol, fn, 1, 0, "")
			}
			if m.Smudge != nil {
				ns, err := m.Smudge.Transform(fn, 1)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q smudge: %w", m.ID, err)
				}
				m.Smudge = ns
			}
			if m.Speedlines != nil {
				m.Speedlines = m.Speedlines.Transform(fn, 1, 0, "")
			}
			if m.Pattern != nil {
				m.Pattern = m.Pattern.Transform(fn, 1, 0, "")
			}
			if m.Symmetry != nil {
				m.Symmetry = m.Symmetry.Transform(fn, 1, 0, "")
			}
			if m.Warp != nil {
				m.Warp = translateWarpSpec(m.Warp, dx, dy)
			}
			if m.Ribbon != nil {
				nr, err := m.Ribbon.Transform(fn, 1)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q ribbon: %w", m.ID, err)
				}
				m.Ribbon = nr
			}
			if m.ArtBrush != nil {
				na, err := m.ArtBrush.Transform(fn, 1)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q art_brush: %w", m.ID, err)
				}
				m.ArtBrush = na
			}
			if m.PathBlend != nil {
				nb, err := m.PathBlend.Transform(fn, 1)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q path_blend: %w", m.ID, err)
				}
				m.PathBlend = nb
			}
			if m.Bubble != nil {
				nb, err := m.Bubble.Transform(fn, 1)
				if err != nil {
					return fmt.Errorf("E_GEOMETRY: resize_canvas mark %q speech_bubble: %w", m.ID, err)
				}
				m.Bubble = nb
			}
			layer.Marks[mi] = m
		}
	}
	return nil
}
