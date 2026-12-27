package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dezirobroso/internal/pilotcheck"
	"dezirobroso/internal/pixeltool"
)

// =========================================================================
// 4. Pixel Art & Frame Animation (7 tools)
// =========================================================================

func (s *Server) initPixelGrid(grid pixeltool.GridDocument, cellSize int) (map[string]any, error) {
	plan, err := pixeltool.PixelPlan(grid, cellSize)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("pixel-art")
	if err != nil {
		return nil, err
	}
	planPath := filepath.Join(out, "plan.json")
	if err := writeJSONFile(planPath, plan); err != nil {
		return nil, err
	}
	project := filepath.Join(out, "project")
	result, err := s.Workspace.Run("init", "-plan", planPath, project)
	if err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{
		"project":   project,
		"plan":      planPath,
		"canvas_px": []int{plan.Canvas[0], plan.Canvas[1]},
	}, result), nil
}

func (s *Server) readPlanSnapshot(projectPath, revision string) (pixeltool.PlanDocument, pixeltool.Identity, map[string]any, error) {
	planMap, idMap, err := pilotcheck.ReadPlanSnapshot(func(args ...string) (map[string]any, error) {
		return s.Workspace.Run(args...)
	}, projectPath, revision)
	if err != nil {
		return pixeltool.PlanDocument{}, pixeltool.Identity{}, nil, err
	}
	planBytes, err := json.Marshal(planMap)
	if err != nil {
		return pixeltool.PlanDocument{}, pixeltool.Identity{}, nil, err
	}
	var plan pixeltool.PlanDocument
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		return pixeltool.PlanDocument{}, pixeltool.Identity{}, nil, err
	}
	idBytes, err := json.Marshal(idMap)
	if err != nil {
		return pixeltool.PlanDocument{}, pixeltool.Identity{}, nil, err
	}
	var identity pixeltool.Identity
	if err := json.Unmarshal(idBytes, &identity); err != nil {
		return pixeltool.PlanDocument{}, pixeltool.Identity{}, nil, err
	}
	return plan, identity, idMap, nil
}

func (s *Server) handleImportPixel(args map[string]any) (map[string]any, error) {
	source, err := reqString(args, "source")
	if err != nil {
		return nil, err
	}
	kind, _, err := optString(args, "kind", "auto")
	if err != nil {
		return nil, err
	}
	cellSize, _, err := optInt(args, "cell_size", 1)
	if err != nil {
		return nil, err
	}
	sourceCellSize, _, err := optInt(args, "source_cell_size", 1)
	if err != nil {
		return nil, err
	}
	framePtr, err := optIntPtr(args, "frame")
	if err != nil {
		return nil, err
	}
	xEdges, hasXEdges, err := optIntSlice(args, "x_edges")
	if err != nil {
		return nil, err
	}
	yEdges, hasYEdges, err := optIntSlice(args, "y_edges")
	if err != nil {
		return nil, err
	}
	colors, _, err := optInt(args, "colors", 56)
	if err != nil {
		return nil, err
	}
	alphaThreshold, _, err := optInt(args, "alpha_threshold", 150)
	if err != nil {
		return nil, err
	}

	path, err := s.Workspace.Path(source)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	resolved := kind
	if resolved == "auto" {
		switch {
		case hasXEdges || hasYEdges:
			resolved = "reference"
		case framePtr != nil || ext == ".ase" || ext == ".aseprite":
			resolved = "frame"
		case ext == ".ora":
			resolved = "ora"
		case ext == ".png":
			resolved = "png"
		default:
			resolved = "grid"
		}
	}
	switch resolved {
	case "grid":
		raw, err := readLimited(path, 1<<20)
		if err != nil {
			if strings.Contains(err.Error(), "exceeds") {
				return nil, errors.New("The palette grid exceeds 1 MiB")
			}
			return nil, err
		}
		raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		var grid pixeltool.GridDocument
		if err := json.Unmarshal(raw, &grid); err != nil {
			return nil, err
		}
		return s.initPixelGrid(grid, cellSize)
	case "png":
		grid, err := pixeltool.PixelPNGGrid(path, sourceCellSize, stem)
		if err != nil {
			return nil, err
		}
		return s.initPixelGrid(grid, cellSize)
	case "ora":
		grid, err := pixeltool.PixelORAGrid(path, sourceCellSize)
		if err != nil {
			return nil, err
		}
		return s.initPixelGrid(grid, cellSize)
	case "reference":
		if len(xEdges) == 0 || len(yEdges) == 0 {
			return nil, errors.New("Supply x_edges and y_edges to sample a pixel reference")
		}
		sampled, err := pixeltool.SamplePixelReference(
			path, xEdges, yEdges, stem,
			pixeltool.WithColors(colors),
			pixeltool.WithAlphaThreshold(alphaThreshold),
		)
		if err != nil {
			return nil, err
		}
		return s.initPixelGrid(sampled, 1)
	case "frame":
		if framePtr == nil {
			return nil, errors.New("Supply a one-based frame number to import an animation frame")
		}
		out, err := s.Workspace.Output("pixel-frame-project")
		if err != nil {
			return nil, err
		}
		project := filepath.Join(out, "project")
		result, err := s.Workspace.Run("pixel-frame-project", "-frame", strconv.Itoa(*framePtr), "-cell-size", strconv.Itoa(cellSize), "-out", project, path)
		if err != nil {
			return nil, err
		}
		return mergeMaps(map[string]any{"project": project, "source": path}, result), nil
	default:
		return nil, fmt.Errorf("Unsupported pixel import kind: %q", resolved)
	}
}

func (s *Server) handleEditPixel(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	layerID, err := reqString(args, "layer_id")
	if err != nil {
		return nil, err
	}
	rawCells, hasCells, err := optMapSlice(args, "cells")
	if err != nil {
		return nil, err
	}
	if !hasCells {
		return nil, errors.New("missing required parameter \"cells\"")
	}
	action, _, err := optString(args, "action", "paint")
	if err != nil {
		return nil, err
	}
	if action != "paint" && action != "split_layer" {
		return nil, fmt.Errorf("Unsupported pixel edit action: %q", action)
	}
	newLayerName, _, err := optString(args, "new_layer_name", "")
	if err != nil {
		return nil, err
	}
	cellSizePtr, err := optIntPtr(args, "cell_size")
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	plan, identity, _, err := s.readPlanSnapshot(projPath, "")
	if err != nil {
		return nil, err
	}

	if action == "split_layer" {
		if newLayerName == "" {
			return nil, errors.New("Supply new_layer_name for split_layer")
		}
		cellsBytes, err := json.Marshal(rawCells)
		if err != nil {
			return nil, err
		}
		var splitCells []pixeltool.SplitCell
		if err := json.Unmarshal(cellsBytes, &splitCells); err != nil {
			return nil, err
		}
		req, grid, extractedID, err := pixeltool.MakePixelLayerSplit(plan, identity, layerID, newLayerName, splitCells, cellSizePtr)
		if err != nil {
			return nil, err
		}
		reqMap, err := structToMap(req)
		if err != nil {
			return nil, err
		}
		preview, err := s.handlePreviewEdit(map[string]any{"project": project, "request": reqMap})
		if err != nil {
			return nil, err
		}
		if pg, ok := preview["pixel_guard"].(map[string]any); ok {
			if ch, ok := pg["changed"].(map[string]any); ok {
				if cp, ok := asInt(ch["changed_pixels"]); ok && cp != 0 {
					return nil, errors.New("The extracted layer changed the visible sprite")
				}
			}
		}
		gridPath := filepath.Join(filepath.Dir(asStr(preview["report"])), "grid.json")
		if err := writeJSONFile(gridPath, grid); err != nil {
			return nil, err
		}
		return mergeMaps(map[string]any{}, preview, map[string]any{
			"grid_path":       gridPath,
			"source_layer_id": layerID,
			"layer_id":        extractedID,
			"extracted_cells": len(splitCells),
		}), nil
	}

	cellsBytes, err := json.Marshal(rawCells)
	if err != nil {
		return nil, err
	}
	var editCells []pixeltool.CellEdit
	if err := json.Unmarshal(cellsBytes, &editCells); err != nil {
		return nil, err
	}
	req, grid, changed, err := pixeltool.MakePixelEdit(plan, identity, layerID, editCells, cellSizePtr)
	if err != nil {
		return nil, err
	}
	reqMap, err := structToMap(req)
	if err != nil {
		return nil, err
	}
	preview, err := s.handlePreviewEdit(map[string]any{"project": project, "request": reqMap})
	if err != nil {
		return nil, err
	}
	gridPath := filepath.Join(filepath.Dir(asStr(preview["report"])), "grid.json")
	if err := writeJSONFile(gridPath, grid); err != nil {
		return nil, err
	}
	changedPairs := make([][2]int, len(changed))
	for i, pt := range changed {
		changedPairs[i] = [2]int{pt.X, pt.Y}
	}
	return mergeMaps(map[string]any{}, preview, map[string]any{
		"grid_path":     gridPath,
		"changed_cells": changedPairs,
		"layer_id":      layerID,
	}), nil
}

func (s *Server) handleReplacePixelFrame(args map[string]any) (map[string]any, error) {
	sourceAnim, err := reqString(args, "source_animation")
	if err != nil {
		return nil, err
	}
	frame, err := reqInt(args, "frame")
	if err != nil {
		return nil, err
	}
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	srcPath, err := s.Workspace.Path(sourceAnim)
	if err != nil {
		return nil, err
	}
	drawPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("pixel-frame-copy")
	if err != nil {
		return nil, err
	}
	outFile := filepath.Join(outDir, "animation.aseprite")
	flags := []string{"pixel-frame-copy", "-frame", strconv.Itoa(frame), "-project", drawPath}
	flags = append(flags, withRevision(revision)...)
	flags = append(flags, "-timeout", "3m", "-out", outFile, srcPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) handlePixelAnimation(args map[string]any) (map[string]any, error) {
	action, _, err := optString(args, "action", "build")
	if err != nil {
		return nil, err
	}
	if action != "build" && action != "join" {
		return nil, fmt.Errorf("Unsupported pixel animation action: %q", action)
	}
	if action == "join" {
		source, _, err := optString(args, "source", "")
		if err != nil {
			return nil, err
		}
		name, _, err := optString(args, "name", "")
		if err != nil {
			return nil, err
		}
		segments, _, err := optMapSlice(args, "segments")
		if err != nil {
			return nil, err
		}
		if source == "" || name == "" || len(segments) == 0 {
			return nil, errors.New("Join requires source, name, and segments")
		}
		srcPath, err := s.Workspace.Path(source)
		if err != nil {
			return nil, err
		}
		folder, err := s.Workspace.Output("pixel-sequence")
		if err != nil {
			return nil, err
		}
		recipe := filepath.Join(folder, "sequence.json")
		if err := writeJSONFile(recipe, map[string]any{"name": name, "segments": segments}); err != nil {
			return nil, err
		}
		return s.Workspace.Run("pixel-sequence", "-timeout", "3m", "-recipe", recipe, "-out", filepath.Join(folder, "sequence.aseprite"), srcPath)
	}

	rawPoses, _, err := optMap(args, "poses")
	if err != nil {
		return nil, err
	}
	rawActions, _, err := optMapSlice(args, "actions")
	if err != nil {
		return nil, err
	}
	if len(rawPoses) == 0 || len(rawActions) == 0 {
		return nil, errors.New("Build requires poses and actions")
	}

	// Map each pose name to a JSON-encoded pose descriptor passed to readPose.
	poseSources := make(map[string]string, len(rawPoses))
	type poseSpec struct {
		Project  string `json:"project"`
		Revision string `json:"revision"`
	}
	specs := make(map[string]poseSpec, len(rawPoses))
	for poseName, val := range rawPoses {
		m, ok := val.(map[string]any)
		if !ok {
			return nil, errors.New("Each pose needs a pixel project and optionally a saved revision")
		}
		for k := range m {
			if k != "project" && k != "revision" {
				return nil, errors.New("Each pose needs a pixel project and optionally a saved revision")
			}
		}
		proj := asStr(m["project"])
		if proj == "" {
			return nil, errors.New("Each pose needs a pixel project and optionally a saved revision")
		}
		rev := asStr(m["revision"])
		specs[poseName] = poseSpec{Project: proj, Revision: rev}
		poseSources[poseName] = poseName
	}

	actBytes, err := json.Marshal(rawActions)
	if err != nil {
		return nil, err
	}
	var actions []pixeltool.Action
	if err := json.Unmarshal(actBytes, &actions); err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("pixel-timeline")
	if err != nil {
		return nil, err
	}
	summary, err := pixeltool.AssembleProjectTimeline(outDir, poseSources, actions, func(key string) (pixeltool.PlanDocument, any, error) {
		spec := specs[key]
		projPath, err := s.Workspace.Path(spec.Project)
		if err != nil {
			return pixeltool.PlanDocument{}, nil, err
		}
		plan, _, idMap, err := s.readPlanSnapshot(projPath, spec.Revision)
		if err != nil {
			return pixeltool.PlanDocument{}, nil, err
		}
		return plan, mergeMaps(map[string]any{"project": projPath}, idMap), nil
	})
	if err != nil {
		return nil, err
	}
	return structToMap(summary)
}

func (s *Server) handleExportPixel(args map[string]any) (map[string]any, error) {
	source, err := reqString(args, "source")
	if err != nil {
		return nil, err
	}
	format, _, err := optString(args, "format", "aseprite")
	if err != nil {
		return nil, err
	}
	if !validateEnum(format, "aseprite", "spritesheet", "mp4", "grid") {
		return nil, fmt.Errorf("Unsupported pixel export format: %q", format)
	}
	revision, hasRev, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	cellSizePtr, err := optIntPtr(args, "cell_size")
	if err != nil {
		return nil, err
	}
	action, hasAction, err := optString(args, "action", "")
	if err != nil {
		return nil, err
	}
	frameTimings, hasTimings, err := optMapSlice(args, "frame_timings")
	if err != nil {
		return nil, err
	}
	allFrames, _, err := optBool(args, "all_frames", false)
	if err != nil {
		return nil, err
	}
	rawFrameRange, hasFrameRange := args["frame_range"]
	if rawFrameRange == nil {
		hasFrameRange = false
	}

	path, err := s.Workspace.Path(source)
	if err != nil {
		return nil, err
	}
	selCount := 0
	if hasAction {
		selCount++
	}
	if allFrames {
		selCount++
	}
	if hasFrameRange {
		selCount++
	}
	if selCount > 0 && format != "mp4" {
		return nil, errors.New("The action, all_frames and frame_range options apply to MP4 export")
	}
	if selCount > 1 {
		return nil, errors.New("Choose one of action, all_frames or frame_range")
	}

	if format == "grid" {
		if hasTimings {
			return nil, errors.New("Frame timing requires an animation source")
		}
		plan, _, idMap, err := s.readPlanSnapshot(path, revision)
		if err != nil {
			return nil, err
		}
		size, layers, err := pixeltool.ReadPixelLayers(plan, cellSizePtr)
		if err != nil {
			return nil, err
		}
		named := make([]pixeltool.NamedCells, len(layers))
		layerMeta := make([]map[string]any, len(layers))
		for i, l := range layers {
			named[i] = pixeltool.NamedCells{Name: l.Name, Cells: l.Cells}
			layerMeta[i] = map[string]any{"id": l.ID, "name": l.Name, "locked": l.Locked}
		}
		grid, err := pixeltool.PaletteDocument(plan.Brief.Title, named)
		if err != nil {
			return nil, err
		}
		outDir, err := s.Workspace.Output("pixel-grid")
		if err != nil {
			return nil, err
		}
		outFile := filepath.Join(outDir, "grid.json")
		if err := writeJSONFile(outFile, grid); err != nil {
			return nil, err
		}
		return mergeMaps(map[string]any{}, idMap, map[string]any{
			"path":      outFile,
			"cell_size": size,
			"grid_size": []int{len(layers[0].Cells[0]), len(layers[0].Cells)},
			"layers":    layerMeta,
		}), nil
	}

	if !dirExists(path) {
		if hasRev && revision != "" {
			return nil, errors.New("A revision requires a saved pixel project")
		}
		filenames := map[string]string{
			"aseprite":    "sprite.aseprite",
			"spritesheet": "sprite.png",
			"mp4":         "animation.mp4",
		}
		outDir, err := s.Workspace.Output("pixel-sprite")
		if err != nil {
			return nil, err
		}
		outFile := filepath.Join(outDir, filenames[format])
		flags := []string{"pixel-animation", "-format", format, "-timeout", "3m"}
		if allFrames {
			flags = append(flags, "-all-frames")
		}
		if hasAction {
			flags = append(flags, "-action", action)
		}
		if hasFrameRange {
			fr, err := parseInt2(rawFrameRange, "frame_range")
			if err != nil {
				return nil, err
			}
			flags = append(flags, "-frames", fmt.Sprintf("%d:%d", fr[0], fr[1]))
		}
		if hasTimings {
			tf := filepath.Join(outDir, "frame-timings.json")
			if err := writeJSONFile(tf, frameTimings); err != nil {
				return nil, err
			}
			flags = append(flags, "-timings", tf)
		}
		flags = append(flags, "-out", outFile, path)
		return s.Workspace.Run(flags...)
	}

	if hasTimings {
		return nil, errors.New("Frame timing requires an animation source")
	}
	if format == "mp4" {
		return nil, errors.New("Open an Aseprite animation or a pixel timeline to export video")
	}
	plan, _, idMap, err := s.readPlanSnapshot(path, revision)
	if err != nil {
		return nil, err
	}
	if format == "aseprite" {
		outDir, err := s.Workspace.Output("pixel-sprite")
		if err != nil {
			return nil, err
		}
		outFile := filepath.Join(outDir, "sprite.aseprite")
		report, err := s.Workspace.Run("export", "-format", format, "-rev", asStr(idMap["revision_id"]), "-out", outFile, path)
		if err != nil {
			return nil, err
		}
		if !jsonEqual(snapshotIdentity(report), idMap) {
			_ = os.Remove(outFile)
			return nil, errors.New("The drawing snapshot changed while exporting the sprite")
		}
		layerNames := make([]string, 0, len(plan.Layers))
		for _, l := range plan.Layers {
			if !l.ReferenceOnly {
				layerNames = append(layerNames, l.Name)
			}
		}
		return mergeMaps(map[string]any{}, idMap, map[string]any{
			"file":    report["path"],
			"size":    report["output_px"],
			"frames":  1,
			"layers":  layerNames,
			"actions": []string{},
		}), nil
	}
	anim, err := pixeltool.AnimationFromPlan(plan)
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("pixel-sprite")
	if err != nil {
		return nil, err
	}
	exp, err := pixeltool.ExportAnimation(anim, outDir, format)
	if err != nil {
		return nil, err
	}
	expMap, err := structToMap(exp)
	if err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{}, idMap, expMap), nil
}

func (s *Server) handleComparePixelFrames(args map[string]any) (map[string]any, error) {
	source, err := reqString(args, "source")
	if err != nil {
		return nil, err
	}
	refFrame, err := reqInt(args, "reference_frame")
	if err != nil {
		return nil, err
	}
	curFrame, err := reqInt(args, "current_frame")
	if err != nil {
		return nil, err
	}
	p, err := s.Workspace.Path(source)
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("pixel-frame-diff")
	if err != nil {
		return nil, err
	}
	outFile := filepath.Join(outDir, "difference.png")
	return s.Workspace.Run("pixel-frame-diff", "-reference", strconv.Itoa(refFrame), "-current", strconv.Itoa(curFrame), "-out", outFile, p)
}

func (s *Server) handlePixelReview(args map[string]any) (map[string]any, error) {
	source, err := reqString(args, "source")
	if err != nil {
		return nil, err
	}
	rule, err := reqMap(args, "rule")
	if err != nil {
		return nil, err
	}
	p, err := s.Workspace.Path(source)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("pixel-review")
	if err != nil {
		return nil, err
	}
	ruleFile := filepath.Join(out, "rule.json")
	if err := writeJSONFile(ruleFile, rule); err != nil {
		return nil, err
	}
	result, err := s.Workspace.Run("pixel-review", "-rule", ruleFile, "-timeout", "3m", p)
	if err != nil {
		var engErr *EngineError
		if errors.As(err, &engErr) && engErr.Diagnostic != nil {
			if _, isList := engErr.Diagnostic["issues"].([]any); isList {
				return mergeMaps(map[string]any{"ok": false}, engErr.Diagnostic), nil
			}
		}
		return nil, err
	}
	return mergeMaps(map[string]any{"ok": true}, result), nil
}

// =========================================================================
// 5. Painting Replay & Soundtrack (4 tools)
// =========================================================================

func parseReplaySharedFlags(args map[string]any) ([]string, error) {
	explode, _, err := optString(args, "explode", "")
	if err != nil {
		return nil, err
	}
	explodeStyle, _, err := optString(args, "explode_style", "")
	if err != nil {
		return nil, err
	}
	explodeReassemble, err := optBoolPtr(args, "explode_reassemble")
	if err != nil {
		return nil, err
	}
	explodeFrames, err := optBoolPtr(args, "explode_frames")
	if err != nil {
		return nil, err
	}
	explodeMaxLayers, _, err := optInt(args, "explode_max_layers", 0)
	if err != nil {
		return nil, err
	}
	ef, err := ExplodeFlags(explode, explodeStyle, explodeReassemble, explodeFrames, explodeMaxLayers)
	if err != nil {
		return nil, err
	}
	cursor, err := optBoolPtr(args, "cursor")
	if err != nil {
		return nil, err
	}
	cursorStyle, _, err := optString(args, "cursor_style", "")
	if err != nil {
		return nil, err
	}
	cursorScale, err := optFloatPtr(args, "cursor_scale")
	if err != nil {
		return nil, err
	}
	cursorTrail, err := optBoolPtr(args, "cursor_trail")
	if err != nil {
		return nil, err
	}
	includeVariants, err := optBoolPtr(args, "include_variants")
	if err != nil {
		return nil, err
	}
	flags := append(ef, CursorVariantFlags(cursor, cursorStyle, cursorScale, cursorTrail, includeVariants)...)
	if lp, err := optBoolPtr(args, "layer_panel"); err != nil {
		return nil, err
	} else if lp != nil {
		flags = append(flags, fmt.Sprintf("-layer-panel=%t", *lp))
	}
	if w, ok, err := optInt(args, "layer_panel_width", 0); err != nil {
		return nil, err
	} else if ok && w > 0 {
		flags = append(flags, "-layer-panel-width", strconv.Itoa(w))
	}
	if th, ok, err := optString(args, "layer_panel_theme", ""); err != nil {
		return nil, err
	} else if ok && th != "" {
		flags = append(flags, "-layer-panel-theme", th)
	}
	if tt, ok, err := optString(args, "layer_panel_title", ""); err != nil {
		return nil, err
	} else if ok && tt != "" {
		flags = append(flags, "-layer-panel-title", tt)
	}
	return flags, nil
}

func (s *Server) handleReplayTimeline(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	mode, _, err := optString(args, "mode", "composed")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "composed", "revision", "history") {
		return nil, fmt.Errorf("Unsupported replay mode: %q", mode)
	}
	rawHistory, _, err := optBool(args, "raw_history", false)
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	if rawHistory {
		out, err := s.Workspace.Output("painting-history")
		if err != nil {
			return nil, err
		}
		outFile := filepath.Join(out, "history.json")
		result, err := s.Workspace.Run("painting-timeline", "history", "-raw", "-out", outFile, projPath)
		if err != nil {
			return nil, err
		}
		saved, err := readJSONFile(outFile)
		if err != nil {
			return nil, err
		}
		return mergeMaps(map[string]any{}, result, fieldsMap(saved, "project_id", "has_journal", "revisions", "history_records")), nil
	}

	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	fromRev, _, err := optString(args, "from_revision", "")
	if err != nil {
		return nil, err
	}
	toRev, _, err := optString(args, "to_revision", "")
	if err != nil {
		return nil, err
	}
	duration, hasDur, err := optString(args, "duration", "")
	if err != nil {
		return nil, err
	}
	holdFinal, hasHold, err := optString(args, "hold_final", "")
	if err != nil {
		return nil, err
	}
	overlap, err := optFloatPtr(args, "overlap")
	if err != nil {
		return nil, err
	}
	guides, _, err := optBool(args, "guides", true)
	if err != nil {
		return nil, err
	}
	layers, _, err := optStringSlice(args, "layers")
	if err != nil {
		return nil, err
	}
	lf, err := LayerFilterFlag(layers)
	if err != nil {
		return nil, err
	}
	includeCues, _, err := optBool(args, "include_cues", false)
	if err != nil {
		return nil, err
	}
	phaseDurations, _, err := optStringMap(args, "phase_durations")
	if err != nil {
		return nil, err
	}
	phaseMerges, _, err := optStringSlice(args, "phase_merges")
	if err != nil {
		return nil, err
	}
	autoCompress, _, err := optBool(args, "auto_compress", false)
	if err != nil {
		return nil, err
	}
	maxConcurrency, err := optFloatPtr(args, "max_concurrency")
	if err != nil {
		return nil, err
	}
	sharedFlags, err := parseReplaySharedFlags(args)
	if err != nil {
		return nil, err
	}

	out, err := s.Workspace.Output("painting-timeline")
	if err != nil {
		return nil, err
	}
	timelinePath := filepath.Join(out, "painting-timeline.json")
	flags := []string{"painting-timeline", "generate", "-mode", mode}
	flags = append(flags, withRevision(revision)...)
	if fromRev != "" {
		flags = append(flags, "-from", fromRev)
	}
	if toRev != "" {
		flags = append(flags, "-to", toRev)
	}
	if hasDur {
		flags = append(flags, "-duration", duration)
	}
	if hasHold {
		flags = append(flags, "-hold-final", holdFinal)
	}
	if overlap != nil {
		flags = append(flags, "-overlap", strconv.FormatFloat(*overlap, 'f', -1, 64))
	}
	flags = append(flags, BoolFlag("guides", guides))
	flags = append(flags, lf...)
	for _, phaseID := range sortedMapKeys(phaseDurations) {
		flags = append(flags, "-phase-duration", phaseID+"="+phaseDurations[phaseID])
	}
	for _, merge := range phaseMerges {
		flags = append(flags, "-phase-merge", merge)
	}
	if autoCompress {
		flags = append(flags, "-auto-compress")
	}
	if maxConcurrency != nil {
		flags = append(flags, "-max-concurrency", strconv.FormatFloat(*maxConcurrency, 'f', -1, 64))
	}
	flags = append(flags, sharedFlags...)
	if includeCues {
		flags = append(flags, "-cues-out", filepath.Join(out, "painting-cues.json"))
	}
	flags = append(flags, "-out", timelinePath, projPath)
	result, err := s.Workspace.Run(flags...)
	if err != nil {
		return nil, err
	}
	saved, err := readJSONFile(timelinePath)
	if err != nil {
		return nil, err
	}
	stages := saved["stages"]
	if stages == nil {
		stages = []any{}
	}
	return mergeMaps(map[string]any{}, result, map[string]any{"stages": stages}), nil
}

func (s *Server) handleReplayFrame(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	progressPtr, err := optFloatPtr(args, "progress")
	if err != nil {
		return nil, err
	}
	at, hasAt, err := optString(args, "at", "")
	if err != nil {
		return nil, err
	}
	if (progressPtr == nil) == (!hasAt) {
		return nil, errors.New("Specify either progress (0..1) or at (e.g. '3s', '1500ms'), not both")
	}
	mode, _, err := optString(args, "mode", "composed")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "composed", "revision", "history") {
		return nil, fmt.Errorf("Unsupported replay mode: %q", mode)
	}
	timeline, hasTimeline, err := optString(args, "timeline", "")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	fromRev, _, err := optString(args, "from_revision", "")
	if err != nil {
		return nil, err
	}
	toRev, _, err := optString(args, "to_revision", "")
	if err != nil {
		return nil, err
	}
	layers, _, err := optStringSlice(args, "layers")
	if err != nil {
		return nil, err
	}
	lf, err := LayerFilterFlag(layers)
	if err != nil {
		return nil, err
	}
	guidesPtr, err := optBoolPtr(args, "guides")
	if err != nil {
		return nil, err
	}
	resolution, _, err := optString(args, "resolution", "")
	if err != nil {
		return nil, err
	}
	scale, _, err := optInt(args, "scale", 1)
	if err != nil {
		return nil, err
	}
	matte, hasMatte, err := optString(args, "matte", "")
	if err != nil {
		return nil, err
	}
	sharedFlags, err := parseReplaySharedFlags(args)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("replay-frame")
	if err != nil {
		return nil, err
	}
	outFile := filepath.Join(outDir, "frame.png")
	flags := []string{"painting-replay"}
	if hasTimeline {
		tp, err := s.Workspace.Path(timeline)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-timeline", tp)
	} else {
		flags = append(flags, "-mode", mode)
	}
	flags = append(flags, withRevision(revision)...)
	if fromRev != "" {
		flags = append(flags, "-from", fromRev)
	}
	if toRev != "" {
		flags = append(flags, "-to", toRev)
	}
	flags = append(flags, lf...)
	if guidesPtr != nil {
		flags = append(flags, BoolFlag("guides", *guidesPtr))
	}
	flags = append(flags, sharedFlags...)
	if resolution != "" {
		flags = append(flags, "-resolution", resolution)
	}
	flags = append(flags, "-scale", strconv.Itoa(scale))
	if hasMatte {
		flags = append(flags, "-matte", matte)
	}
	if progressPtr != nil {
		flags = append(flags, "-progress", strconv.FormatFloat(*progressPtr, 'f', -1, 64))
	} else {
		flags = append(flags, "-at", at)
	}
	flags = append(flags, "-out", outFile, projPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) handleReplayExport(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	mode, _, err := optString(args, "mode", "composed")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "composed", "revision", "history") {
		return nil, fmt.Errorf("Unsupported replay mode: %q", mode)
	}
	timeline, hasTimeline, err := optString(args, "timeline", "")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	fromRev, _, err := optString(args, "from_revision", "")
	if err != nil {
		return nil, err
	}
	toRev, _, err := optString(args, "to_revision", "")
	if err != nil {
		return nil, err
	}
	layers, _, err := optStringSlice(args, "layers")
	if err != nil {
		return nil, err
	}
	lf, err := LayerFilterFlag(layers)
	if err != nil {
		return nil, err
	}
	guidesPtr, err := optBoolPtr(args, "guides")
	if err != nil {
		return nil, err
	}
	duration, hasDur, err := optString(args, "duration", "")
	if err != nil {
		return nil, err
	}
	maxConcurrency, err := optFloatPtr(args, "max_concurrency")
	if err != nil {
		return nil, err
	}
	fps, _, err := optInt(args, "fps", 30)
	if err != nil {
		return nil, err
	}
	resolution, _, err := optString(args, "resolution", "native")
	if err != nil {
		return nil, err
	}
	scale, _, err := optInt(args, "scale", 0)
	if err != nil {
		return nil, err
	}
	matte, hasMatte, err := optString(args, "matte", "")
	if err != nil {
		return nil, err
	}
	crf, _, err := optInt(args, "crf", 15)
	if err != nil {
		return nil, err
	}
	music, hasMusic, err := optString(args, "music", "")
	if err != nil {
		return nil, err
	}
	musicGain, err := optFloatPtr(args, "music_gain")
	if err != nil {
		return nil, err
	}
	motionModel, hasMotion, err := optString(args, "motion", "")
	if err != nil {
		return nil, err
	}
	motionTake, _, err := optString(args, "motion_take", "")
	if err != nil {
		return nil, err
	}
	motionDuration, hasMotionDur, err := optString(args, "motion_duration", "")
	if err != nil {
		return nil, err
	}
	motionLoop, _, err := optInt(args, "motion_loop", 1)
	if err != nil {
		return nil, err
	}
	motionCanvas, _, err := optString(args, "motion_canvas", "")
	if err != nil {
		return nil, err
	}
	motionPhysics, err := optBoolPtr(args, "motion_physics")
	if err != nil {
		return nil, err
	}
	motionBlend, hasMotionBlend, err := optString(args, "motion_blend", "")
	if err != nil {
		return nil, err
	}
	if !hasMotion && (motionTake != "" || hasMotionDur || motionCanvas != "" || hasMotionBlend || motionPhysics != nil) {
		return nil, errors.New("motion preview options require \"motion\" (path to a MODEL.inp or PET.dzpet)")
	}
	sharedFlags, err := parseReplaySharedFlags(args)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("painting-replay")
	if err != nil {
		return nil, err
	}
	outFile := filepath.Join(outDir, "replay.mp4")
	flags := []string{"painting-replay"}
	if hasTimeline {
		tp, err := s.Workspace.Path(timeline)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-timeline", tp)
	} else {
		flags = append(flags, "-mode", mode)
	}
	flags = append(flags, withRevision(revision)...)
	if fromRev != "" {
		flags = append(flags, "-from", fromRev)
	}
	if toRev != "" {
		flags = append(flags, "-to", toRev)
	}
	flags = append(flags, lf...)
	if guidesPtr != nil {
		flags = append(flags, BoolFlag("guides", *guidesPtr))
	}
	flags = append(flags, sharedFlags...)
	if hasDur {
		flags = append(flags, "-duration", duration)
	}
	if maxConcurrency != nil {
		flags = append(flags, "-max-concurrency", strconv.FormatFloat(*maxConcurrency, 'f', -1, 64))
	}
	flags = append(flags, "-fps", strconv.Itoa(fps), "-resolution", resolution)
	if scale != 0 {
		flags = append(flags, "-scale", strconv.Itoa(scale))
	}
	if hasMatte {
		flags = append(flags, "-matte", matte)
	}
	if hasMusic {
		mp, err := s.Workspace.Path(music)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-music", mp)
	}
	if musicGain != nil {
		flags = append(flags, "-music-gain", strconv.FormatFloat(*musicGain, 'f', -1, 64))
	}
	timeout := "3m"
	if hasMotion {
		modelPath, err := s.Workspace.Path(motionModel)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-motion", modelPath)
		if motionTake != "" {
			takePath, err := s.Workspace.Path(motionTake)
			if err != nil {
				return nil, err
			}
			flags = append(flags, "-motion-take", takePath)
		}
		if hasMotionDur {
			flags = append(flags, "-motion-duration", motionDuration)
		}
		if motionLoop != 1 {
			flags = append(flags, "-motion-loop", strconv.Itoa(motionLoop))
		}
		if motionCanvas != "" {
			flags = append(flags, "-motion-canvas", motionCanvas)
		}
		if motionPhysics != nil {
			flags = append(flags, BoolFlag("motion-physics", *motionPhysics))
		}
		if hasMotionBlend {
			flags = append(flags, "-motion-blend", motionBlend)
		}
		// A motion preview renders every frame through the Inochi2D runtime on
		// top of the painting frames, so the default 3m budget is too tight.
		timeout = "15m"
	}
	flags = append(flags, "-crf", strconv.Itoa(crf), "-timeout", timeout, "-out", outFile, projPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) handleSoundtrack(args map[string]any) (map[string]any, error) {
	action, _, err := optString(args, "action", "synth")
	if err != nil {
		return nil, err
	}
	if action != "synth" && action != "mix" && action != "mux" {
		return nil, fmt.Errorf("Unsupported soundtrack action: %q", action)
	}
	if action == "mix" {
		bgm, _, err := optString(args, "bgm", "")
		if err != nil {
			return nil, err
		}
		overlay, _, err := optString(args, "overlay", "")
		if err != nil {
			return nil, err
		}
		if bgm == "" || overlay == "" {
			return nil, errors.New("Mix requires bgm and overlay paths")
		}
		bp, err := s.Workspace.Path(bgm)
		if err != nil {
			return nil, err
		}
		op, err := s.Workspace.Path(overlay)
		if err != nil {
			return nil, err
		}
		outDir, err := s.Workspace.Output("soundtrack-mix")
		if err != nil {
			return nil, err
		}
		outFile := filepath.Join(outDir, "hybrid-soundtrack.wav")
		flags := []string{"painting-soundtrack", "mix", "-bgm", bp, "-overlay", op, "-out", outFile}
		if v, err := optFloatPtr(args, "bgm_gain"); err != nil {
			return nil, err
		} else if v != nil {
			flags = append(flags, "-bgm-gain", strconv.FormatFloat(*v, 'f', -1, 64))
		}
		if v, err := optFloatPtr(args, "overlay_gain"); err != nil {
			return nil, err
		} else if v != nil {
			flags = append(flags, "-overlay-gain", strconv.FormatFloat(*v, 'f', -1, 64))
		}
		if v, ok, err := optString(args, "bgm_offset", ""); err != nil {
			return nil, err
		} else if ok {
			flags = append(flags, "-bgm-offset", v)
		}
		if v, ok, err := optBool(args, "bgm_loop", false); err != nil {
			return nil, err
		} else if ok && v {
			flags = append(flags, "-bgm-loop")
		}
		if v, err := optFloatPtr(args, "duck"); err != nil {
			return nil, err
		} else if v != nil {
			flags = append(flags, "-duck", strconv.FormatFloat(*v, 'f', -1, 64))
		}
		if v, ok, err := optString(args, "duration", ""); err != nil {
			return nil, err
		} else if ok {
			flags = append(flags, "-duration", v)
		}
		if v, ok, err := optString(args, "fade_in", ""); err != nil {
			return nil, err
		} else if ok {
			flags = append(flags, "-fade-in", v)
		}
		if v, ok, err := optString(args, "fade_out", ""); err != nil {
			return nil, err
		} else if ok {
			flags = append(flags, "-fade-out", v)
		}
		if v, ok, err := optBool(args, "normalize", false); err != nil {
			return nil, err
		} else if ok && v {
			flags = append(flags, "-normalize")
		}
		if v, err := optFloatPtr(args, "target_lufs"); err != nil {
			return nil, err
		} else if v != nil {
			flags = append(flags, "-target-lufs", strconv.FormatFloat(*v, 'f', -1, 64))
		}
		return s.Workspace.Run(flags...)
	}
	gain, err := optFloatPtr(args, "gain")
	if err != nil {
		return nil, err
	}
	if action == "mux" {
		video, _, err := optString(args, "video", "")
		if err != nil {
			return nil, err
		}
		audio, _, err := optString(args, "audio", "")
		if err != nil {
			return nil, err
		}
		if video == "" || audio == "" {
			return nil, errors.New("Mux requires video and audio paths")
		}
		vp, err := s.Workspace.Path(video)
		if err != nil {
			return nil, err
		}
		ap, err := s.Workspace.Path(audio)
		if err != nil {
			return nil, err
		}
		outDir, err := s.Workspace.Output("soundtrack-mux")
		if err != nil {
			return nil, err
		}
		outFile := filepath.Join(outDir, "video-music.mp4")
		flags := []string{"painting-soundtrack", "mux", "-video", vp, "-audio", ap, "-out", outFile}
		if gain != nil {
			flags = append(flags, "-gain", strconv.FormatFloat(*gain, 'f', -1, 64))
		}
		if fadeIn, ok, err := optString(args, "fade_in", ""); err != nil {
			return nil, err
		} else if ok {
			flags = append(flags, "-fade-in", fadeIn)
		}
		if fadeOut, ok, err := optString(args, "fade_out", ""); err != nil {
			return nil, err
		} else if ok {
			flags = append(flags, "-fade-out", fadeOut)
		}
		return s.Workspace.Run(flags...)
	}

	timeline, _, err := optString(args, "timeline", "")
	if err != nil {
		return nil, err
	}
	if timeline == "" {
		return nil, errors.New("Synth requires a painting timeline JSON path")
	}
	tp, err := s.Workspace.Path(timeline)
	if err != nil {
		return nil, err
	}
	style, _, err := optString(args, "style", "ambient")
	if err != nil {
		return nil, err
	}
	if !validateEnum(style, "ambient", "sketch", "foley") {
		return nil, fmt.Errorf("Unsupported soundtrack style: %q", style)
	}
	key, _, err := optString(args, "key", "D")
	if err != nil {
		return nil, err
	}
	minor, _, err := optBool(args, "minor", false)
	if err != nil {
		return nil, err
	}
	seed, _, err := optInt(args, "seed", 7)
	if err != nil {
		return nil, err
	}
	brush, _, err := optBool(args, "brush", true)
	if err != nil {
		return nil, err
	}
	brushGain, err := optFloatPtr(args, "brush_gain")
	if err != nil {
		return nil, err
	}
	tempo, err := optFloatPtr(args, "tempo")
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("soundtrack-synth")
	if err != nil {
		return nil, err
	}
	outFile := filepath.Join(outDir, "soundtrack.wav")
	flags := []string{
		"painting-soundtrack", "synth",
		"-timeline", tp, "-out", outFile,
		"-style", style, "-key", key, "-seed", strconv.Itoa(seed),
		BoolFlag("brush", brush),
	}
	if minor {
		flags = append(flags, "-minor")
	}
	if gain != nil {
		flags = append(flags, "-gain", strconv.FormatFloat(*gain, 'f', -1, 64))
	}
	if brushGain != nil {
		flags = append(flags, "-brush-gain", strconv.FormatFloat(*brushGain, 'f', -1, 64))
	}
	if tempo != nil {
		flags = append(flags, "-tempo", strconv.FormatFloat(*tempo, 'f', -1, 64))
	}
	return s.Workspace.Run(flags...)
}
