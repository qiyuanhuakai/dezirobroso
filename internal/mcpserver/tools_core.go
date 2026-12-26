package mcpserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/refdiag"
)

// =========================================================================
// 1. Core Workspace & Drawing Editing (11 tools)
// =========================================================================

func (s *Server) handleCapabilities(_ map[string]any) (map[string]any, error) {
	engine, err := s.Workspace.Run("capabilities")
	if err != nil {
		return nil, err
	}
	if profiles, ok := engine["psd_profiles"].([]any); ok {
		filtered := make([]any, 0, len(profiles))
		for _, p := range profiles {
			if str, _ := p.(string); str != "cubism-rgba8-v0" {
				filtered = append(filtered, p)
			}
		}
		engine["psd_profiles"] = filtered
	}
	delete(engine, "motion_psd_cubism_mesh_coverage")
	_, nijiliveErr := inochi.RuntimePathFor(inochi.BackendNijilive)
	nijiliveAvail := nijiliveErr == nil || fileExists(s.Workspace.siblingBinary("dezirobroso-nijilive"))
	return map[string]any{
		"workspace":                   s.Workspace.Root,
		"artifacts":                   s.Workspace.Artifacts,
		"animation_backend":           "inochi2d",
		"inochi_renderer_available":   fileExists(s.Workspace.siblingBinary("dezirobroso-inochi")),
		"nijilive_renderer_available": nijiliveAvail,
		"engine":                      engine,
		"inochi_toolkit_available":    true,
		"live_cloth_driver_available": fileExists(s.Workspace.siblingBinary("dezirobroso-cloth")),
		"auto_normal_map":             true,
		"rig_transfer":                true,
		"pixel_compile":               true,
		"mesh_opt":                    true,
		"stroke_vfx":                  true,
		"motion_fx":                   true,
		"head_turn_25d":               true,
		"cast_shadows":                true,
		"prosody_choreograph":         true,
		"motion_retarget":             true,
		"collision_2d":                true,
		"turnaround_compile":          true,
		"side_guide":                  true,
		"correspondent_mesh":          true,
		"dzi6_postfx":                 true,
		"adaptive_remesh":             true,
		"rig_doctor":                  true,
		"ribbon_mesh":                 true,
		"physics_preset":              true,
		"wind_tunnel":                 true,
		"fold_shading":                true,
		"perspective_grid":            true,
		"path_fillet_smooth":          true,
		"ribbon_brush":                true,
		"color_balance_selective_lut": true,
		"uv_brush_texture":            true,
		"anime_atmosphere_fx":         true,
		"halftone_ramp":               true,
		"art_brush":                   true,
		"path_blend":                  true,
		"speech_bubble":               true,
		"rich_text_spans":             true,
		"resize_canvas":               true,
		"palette_audit":               true,
		"hand_rig":                    true,
		"vbridger_mouth":              true,
		"jelly_eye":                   true,
		"joint_cap":                   true,
		"outfit_packer":               true,
		"tier_audit":                  true,
		"split_parity":                true,
		"combo_stress":                true,
		"rig_mirror":                  true,
		"corner_synth":                true,
		"part_inpaint":                true,
		"structural_audit":            true,
		"outfit_merge_inp":            true,
		"mcp_profiles":                true,
		"grip_kit":                    true,
		"prop_ik":                     true,
		"leg_ik":                      true,
		"contact_seam_audit":          true,
		"anatomical_rom_guard":        true,
		"grasp_taxonomy":              true,
		"ballistic_jump":              true,
		"hand_chirality_solver":       true,
		"prop_penetration_audit":      true,
		"prop_rig_blueprint":          true,
		"hand_scale_parity_audit":     true,
		"hand_synth":                  true,
		"prop_kit_slicer":             true,
		"auto_skin_weights":           true,
		"advanced_ik_solver":          true,
		"full_trs_bake":               true,
		"fullbody_ik":                 true,
		"pixel_compiler_v2":           true,
		"pet_dual_mode_ik":            true,
		"sleeve_map_solver":           true,
		"dzi7_skip_readback":          true,
		"direct_video_render":         true,
		"inp_sync_to_project":         true,
		"auto_split_project_commit":   true,
	}, nil
}

func (s *Server) handleInit(args map[string]any) (map[string]any, error) {
	sourcePlan, err := reqString(args, "source_plan")
	if err != nil {
		return nil, err
	}
	preview, _, err := optBool(args, "preview", false)
	if err != nil {
		return nil, err
	}
	planPath, err := s.Workspace.Path(sourcePlan)
	if err != nil {
		return nil, err
	}
	planDoc, err := readJSONFile(planPath)
	if err != nil {
		return nil, err
	}
	isStudy := false
	if brief, ok := planDoc["brief"].(map[string]any); ok {
		if ps, ok := brief["paint_study"]; ok && ps != nil {
			switch v := ps.(type) {
			case map[string]any:
				isStudy = len(v) > 0
			case bool:
				isStudy = v
			default:
				isStudy = true
			}
		}
	}
	action := "drawing"
	if isStudy {
		action = "paint-study"
	}
	out, err := s.Workspace.Output(action)
	if err != nil {
		return nil, err
	}
	project := filepath.Join(out, "project")
	result, err := s.Workspace.Run("init", "-plan", planPath, project)
	if err != nil {
		return nil, err
	}
	resp := mergeMaps(map[string]any{"project": project}, result)
	if isStudy || preview {
		name := "preview.png"
		if isStudy {
			name = "lineart.png"
		}
		rendered, err := s.Workspace.Run("export", "-format", "png", "-rev", "r001", "-out", filepath.Join(out, name), project)
		if err != nil {
			return nil, err
		}
		resp["preview_path"] = rendered["path"]
		if isStudy {
			resp["stage"] = "lineart"
		}
	}
	return resp, nil
}

func (s *Server) handleInitReferenceInk(args map[string]any) (map[string]any, error) {
	reference, err := reqString(args, "reference")
	if err != nil {
		return nil, err
	}
	guides, err := reqMap(args, "guides")
	if err != nil {
		return nil, err
	}
	source, err := s.Workspace.Path(reference)
	if err != nil {
		return nil, err
	}
	data, err := readLimited(source, 16<<20)
	if err != nil {
		if strings.Contains(err.Error(), "exceeds") {
			return nil, errors.New("The reference image exceeds 16 MiB")
		}
		return nil, err
	}
	out, err := s.Workspace.Output("reference-ink")
	if err != nil {
		return nil, err
	}
	planPath := filepath.Join(out, "plan.json")
	tmpDir, err := os.MkdirTemp(out, "extract-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	samplePath := filepath.Join(tmpDir, "reference")
	guidePath := filepath.Join(tmpDir, "guide.json")
	if err := os.WriteFile(samplePath, data, 0o644); err != nil {
		return nil, err
	}
	if err := writeJSONFile(guidePath, guides); err != nil {
		return nil, err
	}
	if _, err := refdiag.ExtractReferenceInk(samplePath, guidePath, planPath); err != nil {
		return nil, err
	}
	plan, err := readJSONFile(planPath)
	if err != nil {
		return nil, err
	}
	project := filepath.Join(out, "project")
	result, err := s.Workspace.Run("init", "-plan", planPath, project)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	provenance := map[string]any{
		"reference":        source,
		"reference_sha256": hex.EncodeToString(sum[:]),
		"guides":           guides,
		"project":          project,
		"revision":         result["current_revision"],
	}
	reportPath := filepath.Join(out, "reference-ink.json")
	if err := writeJSONFile(reportPath, provenance); err != nil {
		return nil, err
	}
	layers, _ := plan["layers"].([]any)
	return mergeMaps(map[string]any{}, result, map[string]any{
		"project":     project,
		"plan":        planPath,
		"provenance":  reportPath,
		"canvas_px":   plan["canvas"],
		"layer_count": len(layers),
		"method":      "reference_extraction",
	}), nil
}

func readLimited(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, maxBytes+1)
	n := 0
	for {
		k, rerr := f.Read(buf[n:])
		n += k
		if int64(n) > maxBytes {
			return nil, fmt.Errorf("The file exceeds %d bytes", maxBytes)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return nil, rerr
		}
		if k == 0 {
			break
		}
	}
	return buf[:n], nil
}

func (s *Server) handleForkDrawing(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	source, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("drawing-fork")
	if err != nil {
		return nil, err
	}
	target := filepath.Join(out, "project")
	flags := append([]string{"fork"}, withRevision(revision)...)
	flags = append(flags, source, target)
	result, err := s.Workspace.Run(flags...)
	if err != nil {
		return nil, err
	}
	report := filepath.Join(out, "origin.json")
	record := mergeMaps(map[string]any{"project": target, "source_project": source}, result)
	if err := writeJSONFile(report, record); err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{"report": report}, record), nil
}

func (s *Server) handleInspect(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	includeGeo, _, err := optBool(args, "include_geometry", false)
	if err != nil {
		return nil, err
	}
	includeCov, _, err := optBool(args, "include_motion_coverage", false)
	if err != nil {
		return nil, err
	}
	expectedOmit, hasOmit, err := optStringSlice(args, "expected_omission_layers")
	if err != nil {
		return nil, err
	}
	includeValue, _, err := optBool(args, "include_value_check", false)
	if err != nil {
		return nil, err
	}
	includeSil, _, err := optBool(args, "include_silhouette", false)
	if err != nil {
		return nil, err
	}
	valueOut, _, err := optString(args, "value_out", "")
	if err != nil {
		return nil, err
	}
	silOut, _, err := optString(args, "silhouette_out", "")
	if err != nil {
		return nil, err
	}
	dualBgOut, _, err := optString(args, "dual_bg_out", "")
	if err != nil {
		return nil, err
	}
	silLayers, hasSilLayers, err := optStringSlice(args, "silhouette_layers")
	if err != nil {
		return nil, err
	}
	includePalette, _, err := optBool(args, "include_palette_audit", false)
	if err != nil {
		return nil, err
	}
	paletteOut, _, err := optString(args, "palette_out", "")
	if err != nil {
		return nil, err
	}
	paletteMaxSwatches, hasPaletteMax, err := optInt(args, "palette_max_swatches", 0)
	if err != nil {
		return nil, err
	}
	path, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	wfFlags := append([]string{"inspect", "-scope", "workflow"}, withRevision(revision)...)
	wfFlags = append(wfFlags, path)
	drawing, err := s.Workspace.Run(wfFlags...)
	if err != nil {
		return nil, err
	}
	revID := asStr(drawing["revision_id"])
	motion, err := s.Workspace.Run("inspect", "-scope", "motion", "-rev", revID, path)
	if err != nil {
		return nil, err
	}
	if !jsonEqual(motion["revision"], drawing["revision"]) {
		return nil, errors.New("Workflow and motion map came from different snapshots")
	}
	result := mergeMaps(
		fieldsMap(drawing, "project_id", "revision_id", "revision", "layout", "canvas", "status",
			"render_profile", "export_ready", "stages", "paint_study", "paint_study_stage"),
		fieldsMap(motion, "motion_parts", "inochi_rig"),
	)
	if includeGeo {
		geo, err := s.Workspace.Run("inspect", "-scope", "geometry", "-rev", revID, path)
		if err != nil {
			return nil, err
		}
		result["geometry"] = geo
	}
	if includeCov || hasOmit {
		pinned, err := s.Workspace.Run("inspect", "-scope", "motion-coverage", "-rev", revID, path)
		if err != nil {
			return nil, err
		}
		expected := map[string]struct{}{}
		for _, id := range expectedOmit {
			expected[id] = struct{}{}
		}
		known := map[string]struct{}{}
		rawLayers, _ := pinned["layers"].([]any)
		for _, item := range rawLayers {
			if lm, ok := item.(map[string]any); ok {
				known[asStr(lm["id"])] = struct{}{}
			}
		}
		var unknown []string
		for id := range expected {
			if _, ok := known[id]; !ok {
				unknown = append(unknown, id)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			return nil, fmt.Errorf("Unknown expected omission layers: %s", strings.Join(unknown, ", "))
		}
		affectedIDs := []string{}
		missingCount := 0
		disabledCount := 0
		for _, item := range rawLayers {
			lm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id := asStr(lm["id"])
			if _, ok := expected[id]; ok {
				continue
			}
			unassigned, _ := lm["unassigned_mark_ids"].([]any)
			disabled, _ := lm["disabled_marks"].([]any)
			if len(unassigned) > 0 || len(disabled) > 0 {
				affectedIDs = append(affectedIDs, id)
				missingCount += len(unassigned)
				disabledCount += len(disabled)
			}
		}
		enabledParts, _ := asInt(pinned["enabled_part_count"])
		status := "review_needed"
		if enabledParts > 0 && len(affectedIDs) == 0 {
			status = "coverage_complete"
		}
		expectedSorted := make([]string, 0, len(expected))
		for id := range expected {
			expectedSorted = append(expectedSorted, id)
		}
		sort.Strings(expectedSorted)
		coverage := mergeMaps(map[string]any{}, pinned, map[string]any{
			"status":                           status,
			"affected_layer_ids":               affectedIDs,
			"unexpected_unassigned_mark_count": missingCount,
			"unexpected_disabled_mark_count":   disabledCount,
			"expected_omission_layers":         expectedSorted,
		})
		outDir, err := s.Workspace.Output("motion-coverage")
		if err != nil {
			return nil, err
		}
		reportFile := filepath.Join(outDir, "coverage.json")
		if err := writeJSONFile(reportFile, coverage); err != nil {
			return nil, err
		}
		result["motion_coverage"] = mergeMaps(map[string]any{"report": reportFile}, coverage)
	}
	if includeValue || valueOut != "" {
		flags := []string{"inspect", "-scope", "value", "-rev", revID}
		if valueOut != "" {
			resolvedOut, err := s.Workspace.Path(valueOut)
			if err != nil {
				return nil, err
			}
			flags = append(flags, "-out", resolvedOut)
		}
		flags = append(flags, path)
		valRep, err := s.Workspace.Run(flags...)
		if err != nil {
			return nil, err
		}
		result["value_check"] = valRep
	}
	if includeSil || silOut != "" || dualBgOut != "" || hasSilLayers {
		flags := []string{"inspect", "-scope", "silhouette", "-rev", revID}
		if silOut != "" {
			resolvedOut, err := s.Workspace.Path(silOut)
			if err != nil {
				return nil, err
			}
			flags = append(flags, "-out", resolvedOut)
		}
		if dualBgOut != "" {
			resolvedDual, err := s.Workspace.Path(dualBgOut)
			if err != nil {
				return nil, err
			}
			flags = append(flags, "-dual-bg-out", resolvedDual)
		}
		if len(silLayers) > 0 {
			flags = append(flags, "-layers", strings.Join(silLayers, ","))
		}
		flags = append(flags, path)
		silRep, err := s.Workspace.Run(flags...)
		if err != nil {
			return nil, err
		}
		result["silhouette"] = silRep
	}
	if includePalette || paletteOut != "" {
		flags := []string{"inspect", "-scope", "palette", "-rev", revID}
		if paletteOut != "" {
			resolvedOut, err := s.Workspace.Path(paletteOut)
			if err != nil {
				return nil, err
			}
			flags = append(flags, "-out", resolvedOut)
		}
		if hasPaletteMax && paletteMaxSwatches > 0 {
			flags = append(flags, "-max-swatches", strconv.Itoa(paletteMaxSwatches))
		}
		flags = append(flags, path)
		palRep, err := s.Workspace.Run(flags...)
		if err != nil {
			return nil, err
		}
		result["palette_audit"] = palRep
	}
	return result, nil
}

func (s *Server) handlePick(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	rawPoints, ok := args["points"]
	if !ok || rawPoints == nil {
		return nil, errors.New("missing required parameter \"points\"")
	}
	var points [][2]int
	switch t := rawPoints.(type) {
	case [][2]int:
		points = t
	case [][]int:
		points = make([][2]int, len(t))
		for i, item := range t {
			pt, err := parseInt2(item, fmt.Sprintf("points[%d]", i))
			if err != nil {
				return nil, err
			}
			points[i] = pt
		}
	case []any:
		points = make([][2]int, len(t))
		for i, item := range t {
			pt, err := parseInt2(item, fmt.Sprintf("points[%d]", i))
			if err != nil {
				return nil, err
			}
			points[i] = pt
		}
	default:
		return nil, errors.New("points must be a list of [x, y] pairs")
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	proposal, _, err := optString(args, "proposal", "")
	if err != nil {
		return nil, err
	}
	mode, _, err := optString(args, "mode", "full")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "full", "lineart", "base") {
		return nil, fmt.Errorf("Unsupported pick mode: %q", mode)
	}
	scale, _, err := optInt(args, "scale", 1)
	if err != nil {
		return nil, err
	}
	limit, _, err := optInt(args, "limit", 8)
	if err != nil {
		return nil, err
	}
	includeOccluded, _, err := optBool(args, "include_occluded", false)
	if err != nil {
		return nil, err
	}
	sampleColor, _, err := optBool(args, "sample_color", false)
	if err != nil {
		return nil, err
	}
	sampleRadius := 0
	if rawSR, present := args["sample_radius"]; present && rawSR != nil {
		if _, isBool := rawSR.(bool); isBool {
			return nil, errors.New("sample_radius must be an integer between 0 and 16")
		}
		v, ok := asInt(rawSR)
		if !ok || v < 0 || v > 16 {
			return nil, errors.New("sample_radius must be an integer between 0 and 16")
		}
		sampleRadius = v
	}
	if revision != "" && proposal != "" {
		return nil, errors.New("Choose either a saved revision or a proposal")
	}
	if sampleRadius > 0 && !sampleColor {
		return nil, errors.New("sample_color must be True when sample_radius > 0")
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	flags := []string{"pick"}
	if proposal != "" {
		propPath, err := s.Workspace.Path(proposal)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-proposal", propPath)
	} else {
		flags = append(flags, withRevision(revision)...)
	}
	outDir, err := s.Workspace.Output("pick")
	if err != nil {
		return nil, err
	}
	queryFile := filepath.Join(outDir, "points.json")
	if err := writeJSONFile(queryFile, points); err != nil {
		return nil, err
	}
	flags = append(flags, "-points", queryFile, "-mode", mode, "-scale", strconv.Itoa(scale), "-limit", strconv.Itoa(limit))
	if includeOccluded {
		flags = append(flags, "-include-occluded")
	}
	if sampleColor {
		flags = append(flags, "-sample-color", "-sample-radius", strconv.Itoa(sampleRadius))
	}
	flags = append(flags, projPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) handlePlanEdit(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	request, err := reqMap(args, "request")
	if err != nil {
		return nil, err
	}
	path, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("edit-plan")
	if err != nil {
		return nil, err
	}
	docPath := filepath.Join(out, "request.json")
	if err := writeJSONFile(docPath, request); err != nil {
		return nil, err
	}
	result, err := s.Workspace.Run("plan", "-timeout", "3m", "-request", docPath, path)
	if err != nil {
		var engErr *EngineError
		if errors.As(err, &engErr) && asStr(engErr.Diagnostic["code"]) == "E_WRITE_SCOPE" {
			if _, hasScope := engErr.Diagnostic["write_scope"]; hasScope {
				result = engErr.Diagnostic
				err = nil
			}
		}
		if err != nil {
			return nil, err
		}
	}
	report := filepath.Join(out, "plan-report.json")
	if err := writeJSONFile(report, result); err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{"report": report}, result), nil
}

func (s *Server) handlePreviewEdit(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	request, err := reqMap(args, "request")
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("edit")
	if err != nil {
		return nil, err
	}
	docPath := filepath.Join(out, "request.json")
	if err := writeJSONFile(docPath, request); err != nil {
		return nil, err
	}
	result, err := s.Workspace.Run("preview", "-timeout", "3m", "-request", docPath, "-out", filepath.Join(out, "candidate"), projPath)
	if err != nil {
		return nil, err
	}
	report := filepath.Join(out, "preview-report.json")
	if err := writeJSONFile(report, result); err != nil {
		return nil, err
	}
	return mergeMaps(
		map[string]any{"report": report},
		fieldsMap(result, "status", "base", "candidate_digest", "actual_write_ids", "edit",
			"proposal_path", "preview_path", "pixel_guard"),
	), nil
}

func (s *Server) handleCommit(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	proposal, err := reqString(args, "proposal")
	if err != nil {
		return nil, err
	}
	propPath, err := s.Workspace.Path(proposal)
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	return s.Workspace.Run("commit", "-timeout", "3m", "-proposal", propPath, projPath)
}

func (s *Server) handleRestoreRevision(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	projectID, err := reqString(args, "project_id")
	if err != nil {
		return nil, err
	}
	base, err := reqMap(args, "base")
	if err != nil {
		return nil, err
	}
	source, err := reqMap(args, "source")
	if err != nil {
		return nil, err
	}
	requestID, err := reqString(args, "request_id")
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("restore")
	if err != nil {
		return nil, err
	}
	docPath := filepath.Join(outDir, "request.json")
	if err := writeJSONFile(docPath, map[string]any{
		"protocol_version": "0.1",
		"project_id":       projectID,
		"request_id":       requestID,
		"base":             base,
		"source":           source,
	}); err != nil {
		return nil, err
	}
	return s.Workspace.Run("restore", "-request", docPath, projPath)
}

func (s *Server) handleExportDrawing(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	format, _, err := optString(args, "format", "png")
	if err != nil {
		return nil, err
	}
	if !validateEnum(format, "png", "ora", "psd", "svg") {
		return nil, fmt.Errorf("Unsupported drawing export format: %q", format)
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	scale, _, err := optInt(args, "scale", 1)
	if err != nil {
		return nil, err
	}
	layer, hasLayer, err := optString(args, "layer", "")
	if err != nil {
		return nil, err
	}
	rigPreset, hasRigPreset, err := optString(args, "rig_preset", "")
	if err != nil {
		return nil, err
	}
	variant, hasVariant, err := optStringMap(args, "variant")
	if err != nil {
		return nil, err
	}
	mode, _, err := optString(args, "mode", "full")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "full", "lineart", "base", "layout") {
		return nil, fmt.Errorf("Unsupported render mode: %q", mode)
	}
	svgProfile, hasSVGProfile, err := optString(args, "svg_profile", "")
	if err != nil {
		return nil, err
	}
	if hasSVGProfile && !validateEnum(svgProfile, "strict-vector", "hybrid") {
		return nil, fmt.Errorf("Unsupported svg_profile: %q", svgProfile)
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	if hasLayer && hasVariant {
		return nil, errors.New("Choose either layer or variant, not both")
	}
	if hasVariant && len(variant) == 0 {
		return nil, errors.New("variant must contain at least one GROUP=NAME entry")
	}
	if hasLayer && format != "png" && format != "svg" {
		return nil, errors.New("Choose PNG or SVG to export an individual layer")
	}
	if hasSVGProfile && format != "svg" {
		return nil, errors.New("svg_profile applies only to SVG export")
	}
	if mode != "full" {
		if format != "png" || hasVariant {
			return nil, errors.New("Non-full render mode applies only to PNG exports without variant selection")
		}
		out, err := s.Workspace.Output("drawing-render")
		if err != nil {
			return nil, err
		}
		outPNG := filepath.Join(out, "drawing-"+mode+".png")
		flags := []string{"render", "-mode", mode, "-scale", strconv.Itoa(scale)}
		flags = append(flags, withRevision(revision)...)
		if hasLayer {
			flags = append(flags, "-layer", layer)
		}
		flags = append(flags, projPath, outPNG)
		if err := s.Workspace.RunRaw(flags...); err != nil {
			return nil, err
		}
		resp := map[string]any{"path": outPNG, "mode": mode, "raster_scale": scale}
		if hasLayer && layer != "" {
			resp["layer_id"] = layer
		}
		return resp, nil
	}

	out, err := s.Workspace.Output("drawing-export")
	if err != nil {
		return nil, err
	}
	flags := []string{"export", "-format", format, "-scale", strconv.Itoa(scale), "-timeout", "3m"}
	flags = append(flags, withRevision(revision)...)
	if hasLayer {
		flags = append(flags, "-layer", layer)
	}
	if hasRigPreset && rigPreset != "" {
		flags = append(flags, "-rig-preset", rigPreset)
	}
	if hasVariant && len(variant) > 0 {
		keys := sortedMapKeys(variant)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = k + "=" + variant[k]
		}
		flags = append(flags, "-variant", strings.Join(parts, ","))
	}
	if hasSVGProfile {
		flags = append(flags, "-profile", svgProfile)
	}
	flags = append(flags, "-out", filepath.Join(out, "drawing."+format), projPath)
	result, err := s.Workspace.Run(flags...)
	if err != nil {
		return nil, err
	}
	report := filepath.Join(out, "export.json")
	if err := writeJSONFile(report, result); err != nil {
		return nil, err
	}
	return mergeMaps(
		map[string]any{"report": report},
		fieldsMap(result, "path", "profile", "revision", "revision_id", "blob_sha256",
			"raster_scale", "output_px", "layer_id", "rig_preset", "variants"),
	), nil
}

// =========================================================================
// 2. Reference Alignment, Diagnostics & Audits (6 tools)
// =========================================================================

func (s *Server) handleRefAudit(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	reference, err := reqString(args, "reference")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	layers, hasLayers, err := optStringSlice(args, "layers")
	if err != nil {
		return nil, err
	}
	propose, _, err := optBool(args, "propose_calibration", false)
	if err != nil {
		return nil, err
	}
	maxDelta, _, err := optFloat(args, "max_delta", 18.0)
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	refPath, err := s.Workspace.Path(reference)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("ref-audit")
	if err != nil {
		return nil, err
	}
	flags := []string{"ref-audit", "-ref", refPath}
	flags = append(flags, withRevision(revision)...)
	flags = append(flags, "-out", out, "-max-delta", strconv.FormatFloat(maxDelta, 'f', -1, 64))
	if hasLayers {
		cleaned := make([]string, 0, len(layers))
		for _, item := range layers {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" || strings.Contains(item, ",") {
				return nil, fmt.Errorf("Invalid layer ID in layer filter: %q", item)
			}
			cleaned = append(cleaned, trimmed)
		}
		if len(cleaned) > 0 {
			flags = append(flags, "-layers", strings.Join(cleaned, ","))
		}
	}
	proposalReq := filepath.Join(out, "calibration-request.json")
	if propose {
		flags = append(flags, "-propose", proposalReq)
	}
	flags = append(flags, projPath)
	result, err := s.Workspace.Run(flags...)
	if err != nil {
		return nil, err
	}
	if propose && fileExists(proposalReq) {
		result["proposal_request"] = proposalReq
	}
	return result, nil
}

func (s *Server) handleVariant(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	action, _, err := optString(args, "action", "audit")
	if err != nil {
		return nil, err
	}
	if !validateEnum(action, "list", "sheet", "audit") {
		return nil, fmt.Errorf("Unsupported variant action: %q", action)
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	group, _, err := optString(args, "group", "")
	if err != nil {
		return nil, err
	}
	scale, _, err := optInt(args, "scale", 1)
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	if action == "list" {
		if group != "" {
			return nil, errors.New("group filter applies only to sheet and audit actions")
		}
		flags := append([]string{"variant", "list"}, withRevision(revision)...)
		flags = append(flags, projPath)
		return s.Workspace.Run(flags...)
	}
	flags := append([]string{"variant", action}, withRevision(revision)...)
	if group != "" {
		flags = append(flags, "-group", group)
	}
	out, err := s.Workspace.Output("variant-" + action)
	if err != nil {
		return nil, err
	}
	if action == "sheet" {
		sheet := filepath.Join(out, "variant-sheet.png")
		flags = append(flags, "-scale", strconv.Itoa(scale), "-out", sheet, projPath)
		return s.Workspace.Run(flags...)
	}
	flags = append(flags, "-out", out, projPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) handleAlignReference(args map[string]any) (map[string]any, error) {
	reference, err := reqString(args, "reference")
	if err != nil {
		return nil, err
	}
	alignedTo, err := reqString(args, "aligned_to")
	if err != nil {
		return nil, err
	}
	rawLandmarks, err := reqMap(args, "landmarks")
	if err != nil {
		return nil, err
	}
	anchors := make(map[string]refdiag.Landmark, len(rawLandmarks))
	for name, val := range rawLandmarks {
		m, ok := val.(map[string]any)
		if !ok || len(m) != 2 {
			return nil, fmt.Errorf("Landmark %q needs a name, canvas_xy and source_xy", name)
		}
		if _, okC := m["canvas_xy"]; !okC {
			return nil, fmt.Errorf("Landmark %q needs a name, canvas_xy and source_xy", name)
		}
		if _, okS := m["source_xy"]; !okS {
			return nil, fmt.Errorf("Landmark %q needs a name, canvas_xy and source_xy", name)
		}
		cxy, err := parseFloat2(m["canvas_xy"], name+" canvas_xy")
		if err != nil {
			return nil, err
		}
		sxy, err := parseFloat2(m["source_xy"], name+" source_xy")
		if err != nil {
			return nil, err
		}
		anchors[name] = refdiag.Landmark{CanvasXY: cxy, SourceXY: sxy}
	}
	sampleScale, _, err := optInt(args, "sample_scale", 1)
	if err != nil {
		return nil, err
	}
	if err := refdiag.ValidateSampleScale(sampleScale); err != nil {
		return nil, err
	}
	opts := refdiag.RegistrationOptions{SampleScale: sampleScale}
	if rawSrc, ok := args["source_artwork_box"]; ok && rawSrc != nil {
		b, err := parseInt4(rawSrc, "source_artwork_box")
		if err != nil {
			return nil, err
		}
		box := refdiag.Box(b)
		opts.SourceArtworkBox = &box
	}
	if rawCan, ok := args["canvas_box"]; ok && rawCan != nil {
		b, err := parseInt4(rawCan, "canvas_box")
		if err != nil {
			return nil, err
		}
		box := refdiag.Box(b)
		opts.CanvasBox = &box
	}
	refPath, err := s.Workspace.Path(reference)
	if err != nil {
		return nil, err
	}
	alignedPath, err := s.Workspace.Path(alignedTo)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("reference-registration")
	if err != nil {
		return nil, err
	}
	res, err := refdiag.RegisterReference(refPath, alignedPath, anchors, out, opts)
	if err != nil {
		return nil, err
	}
	return structToMap(res)
}

func parseRegionsBoxes(raw map[string]any) (map[string]refdiag.Box, []string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	out := make(map[string]refdiag.Box, len(raw))
	order := sortedMapKeys(raw)
	for _, k := range order {
		b, err := parseInt4(raw[k], "regions."+k)
		if err != nil {
			return nil, nil, err
		}
		out[k] = refdiag.Box(b)
	}
	return out, order, nil
}

func (s *Server) handleReviewLikeness(args map[string]any) (map[string]any, error) {
	reference, err := reqString(args, "reference")
	if err != nil {
		return nil, err
	}
	draft, err := reqString(args, "draft")
	if err != nil {
		return nil, err
	}
	rawRegions, err := reqMap(args, "regions")
	if err != nil {
		return nil, err
	}
	regions, order, err := parseRegionsBoxes(rawRegions)
	if err != nil {
		return nil, err
	}
	previous, hasPrev, err := optString(args, "previous", "")
	if err != nil {
		return nil, err
	}
	lineTol, _, err := optFloat(args, "line_tolerance_px", 2.0)
	if err != nil {
		return nil, err
	}
	if !(lineTol > 0 && lineTol <= 12) {
		return nil, errors.New("Use a line tolerance in (0, 12] and a detail scale in [0.5, 4]")
	}
	refPath, err := s.Workspace.Path(reference)
	if err != nil {
		return nil, err
	}
	draftPath, err := s.Workspace.Path(draft)
	if err != nil {
		return nil, err
	}
	opts := refdiag.LikenessOptions{
		LineTolerancePx: lineTol,
		RegionOrder:     order,
	}
	if hasPrev && previous != "" {
		prevPath, err := s.Workspace.Path(previous)
		if err != nil {
			return nil, err
		}
		opts.PreviousPath = prevPath
	}
	out, err := s.Workspace.Output("likeness-review")
	if err != nil {
		return nil, err
	}
	if _, err := refdiag.ReviewLikeness(refPath, draftPath, out, regions, opts); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(out, "likeness.json")
	report, err := readJSONFile(reportPath)
	if err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{"report": reportPath}, report), nil
}

func (s *Server) refdiagRunner() refdiag.EngineRunner {
	return func(_ string, args ...string) (map[string]any, error) {
		return s.Workspace.Run(args...)
	}
}

func (s *Server) handleDiagnoseReference(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	reference, err := reqString(args, "reference")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	proposal, _, err := optString(args, "proposal", "")
	if err != nil {
		return nil, err
	}
	regions, hasRegions, err := optMap(args, "regions")
	if err != nil {
		return nil, err
	}
	colorProbes, hasProbes, err := optMap(args, "color_probes")
	if err != nil {
		return nil, err
	}
	alphaMode, _, err := optString(args, "alpha_mode", "composite")
	if err != nil {
		return nil, err
	}
	if !validateEnum(alphaMode, "composite", "stored-rgb") {
		return nil, fmt.Errorf("Unsupported alpha_mode: %q", alphaMode)
	}
	focus, _, err := optString(args, "focus", "")
	if err != nil {
		return nil, err
	}
	focusMask, hasFocusMask, err := optString(args, "focus_mask", "")
	if err != nil {
		return nil, err
	}
	styleRegions, hasStyleRegions, err := optMap(args, "style_regions")
	if err != nil {
		return nil, err
	}
	lineDetail, _, err := optBool(args, "line_detail", false)
	if err != nil {
		return nil, err
	}
	if revision != "" && proposal != "" {
		return nil, errors.New("Choose either a saved revision or a frozen proposal")
	}
	if proposal != "" && (hasStyleRegions && len(styleRegions) > 0 || lineDetail) {
		return nil, errors.New("style_regions and line_detail apply only to saved revisions, not proposals")
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	imgPath, err := s.Workspace.Path(reference)
	if err != nil {
		return nil, err
	}
	var resolvedMask string
	if hasFocusMask {
		resolvedMask, err = s.Workspace.Path(focusMask)
		if err != nil {
			return nil, err
		}
	}

	writeSharedOpts := func(out string, opts *refdiag.DiagnoseOptions) error {
		if hasRegions && regions != nil {
			p := filepath.Join(out, "regions.json")
			if err := writeJSONFile(p, regions); err != nil {
				return err
			}
			opts.RegionsPath = p
		}
		if hasProbes && colorProbes != nil {
			p := filepath.Join(out, "color-probes.json")
			if err := writeJSONFile(p, colorProbes); err != nil {
				return err
			}
			opts.ColorProbesPath = p
		}
		opts.FocusRegion = focus
		opts.FocusMaskPath = resolvedMask
		opts.AlphaMode = alphaMode
		opts.Previews = 1
		opts.Engine = s.Workspace.Engine
		opts.Runner = s.refdiagRunner()
		return nil
	}

	if proposal != "" {
		frozen, err := s.Workspace.Path(proposal)
		if err != nil {
			return nil, err
		}
		candidate, err := s.Workspace.Path(filepath.Join(filepath.Dir(frozen), "preview.png"))
		if err != nil {
			return nil, err
		}
		observation, err := s.Workspace.Path(filepath.Join(filepath.Dir(frozen), "observation.json"))
		if err != nil {
			return nil, err
		}
		observed, err := readJSONFile(observation)
		if err != nil {
			return nil, err
		}
		base, _ := observed["base"].(map[string]any)
		num, okNum := asInt(base["number"])
		if !okNum || num < 1 {
			return nil, errors.New("The preview observation is missing its base revision")
		}
		out, err := s.Workspace.Output("preview-review")
		if err != nil {
			return nil, err
		}
		baseline := filepath.Join(out, "baseline.png")
		rendered, err := s.Workspace.Run("export", "-format", "png", "-timeout", "3m", "-rev", fmt.Sprintf("r%03d", num), "-out", baseline, projPath)
		if err != nil {
			return nil, err
		}
		if !jsonEqual(rendered["revision"], base) {
			return nil, errors.New("The preview observation belongs to a different base revision")
		}
		opts := refdiag.DiagnoseOptions{
			ReferencePath:          imgPath,
			DraftPath:              candidate,
			OutDir:                 out,
			BaselinePath:           baseline,
			BaselineProject:        projPath,
			BaselineRev:            asStr(rendered["revision_id"]),
			DraftProposal:          frozen,
			PreviewObservationPath: observation,
		}
		if err := writeSharedOpts(out, &opts); err != nil {
			return nil, err
		}
		if _, err := refdiag.DiagnoseReference(opts); err != nil {
			return nil, err
		}
		reportPath := filepath.Join(out, "diagnostics.json")
		report, err := readJSONFile(reportPath)
		if err != nil {
			return nil, err
		}
		comparison, _ := report["comparison"].(map[string]any)
		linking, _ := report["project_linking"].(map[string]any)
		sources, _ := linking["sources"].(map[string]any)
		draftSrc, okDraft := sources["draft"].(map[string]any)
		if !okDraft {
			return nil, errors.New("The diagnostics report is missing verified proposal project linking")
		}
		projID := draftSrc["project_id"]
		actualWriteIDs := draftSrc["actual_write_ids"]
		changeImages := map[string]string{}
		if overlays, ok := comparison["overlays"].(map[string]any); ok {
			for kind, ov := range overlays {
				if om, ok := ov.(map[string]any); ok {
					changeImages[kind] = filepath.Join(out, asStr(om["file"]))
				}
			}
		}
		probeSummary := map[string]any{}
		if cp, ok := report["color_probes"].(map[string]any); ok {
			if pm, ok := cp["probes"].(map[string]any); ok {
				for name, pv := range pm {
					if m, ok := pv.(map[string]any); ok {
						probeSummary[name] = fieldsMap(m, "box_xyxy", "baseline", "draft", "draft_minus_baseline")
					}
				}
			}
		}
		resp := mergeMaps(map[string]any{
			"report":           reportPath,
			"proposal":         frozen,
			"preview_image":    candidate,
			"base_image":       baseline,
			"project_id":       projID,
			"actual_write_ids": actualWriteIDs,
			"change_images":    changeImages,
			"color_probes":     probeSummary,
		}, fieldsMap(comparison, "preview", "whole_image", "focus", "edit_scope"))
		if errMap, ok := comparison["edit_error_map"].(map[string]any); ok && errMap != nil {
			resp["edit_error_image"] = filepath.Join(out, asStr(errMap["file"]))
			previews := map[string]string{}
			if pm, ok := errMap["previews"].(map[string]any); ok {
				for name, cv := range pm {
					if cm, ok := cv.(map[string]any); ok {
						previews[name] = filepath.Join(out, asStr(cm["file"]))
					}
				}
			}
			resp["edit_error_previews"] = previews
		}
		return resp, nil
	}

	out, err := s.Workspace.Output("reference")
	if err != nil {
		return nil, err
	}
	draft := filepath.Join(out, "draft.png")
	expFlags := append([]string{"export", "-format", "png", "-timeout", "3m"}, withRevision(revision)...)
	expFlags = append(expFlags, "-out", draft, projPath)
	rendered, err := s.Workspace.Run(expFlags...)
	if err != nil {
		return nil, err
	}
	opts := refdiag.DiagnoseOptions{
		ReferencePath: imgPath,
		DraftPath:     draft,
		OutDir:        out,
		DraftProject:  projPath,
		DraftRev:      asStr(rendered["revision_id"]),
		LineDetail:    lineDetail,
	}
	if err := writeSharedOpts(out, &opts); err != nil {
		return nil, err
	}
	if hasStyleRegions && len(styleRegions) > 0 {
		sp := filepath.Join(out, "style-regions.json")
		if err := writeJSONFile(sp, styleRegions); err != nil {
			return nil, err
		}
		opts.StyleRegionsPath = sp
	}
	if _, err := refdiag.DiagnoseReference(opts); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(out, "diagnostics.json")
	report, err := readJSONFile(reportPath)
	if err != nil {
		return nil, err
	}
	linking, _ := report["project_linking"].(map[string]any)
	sources, _ := linking["sources"].(map[string]any)
	draftSrc, okDraft := sources["draft"].(map[string]any)
	if !okDraft || !jsonEqual(draftSrc["revision"], rendered["revision"]) || draftSrc["project_id"] != rendered["project_id"] {
		return nil, errors.New("The diagnostics describe a different project revision")
	}
	probeSummary := map[string]any{}
	if cp, ok := report["color_probes"].(map[string]any); ok {
		if pm, ok := cp["probes"].(map[string]any); ok {
			for name, pv := range pm {
				if m, ok := pv.(map[string]any); ok {
					probeSummary[name] = fieldsMap(m, "box_xyxy", "draft")
				}
			}
		}
	}
	resp := map[string]any{
		"report":              reportPath,
		"draft":               draft,
		"revision":            rendered["revision"],
		"appearance":          filepath.Join(out, "appearance.png"),
		"contours":            filepath.Join(out, "contours.png"),
		"contour_hotspots":    firstN(report["contour_hotspots"], 3),
		"appearance_hotspots": firstN(report["appearance_hotspots"], 3),
		"color_probes":        probeSummary,
	}
	if hasStyleRegions && len(styleRegions) > 0 {
		resp["style_samples"] = report["style_samples"]
	}
	if lineDetail {
		ld, _ := report["line_detail"].(map[string]any)
		resp["line_detail"] = mergeMaps(map[string]any{}, ld, map[string]any{
			"overlay":  filepath.Join(out, asStr(ld["overlay"])),
			"hotspots": firstN(report["line_detail_hotspots"], 3),
		})
	}
	return resp, nil
}

func firstN(v any, n int) []any {
	list, _ := v.([]any)
	if len(list) <= n {
		if list == nil {
			return []any{}
		}
		return list
	}
	return list[:n]
}

func (s *Server) handleDiagnoseRegion(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	reference, err := reqString(args, "reference")
	if err != nil {
		return nil, err
	}
	boxArr, err := parseInt4(args["canvas_box"], "canvas_box")
	if err != nil {
		return nil, err
	}
	canvasBox := refdiag.Box(boxArr)
	kind, _, err := optString(args, "kind", "line")
	if err != nil {
		return nil, err
	}
	if kind != "line" && kind != "style" {
		return nil, fmt.Errorf("Unsupported region diagnostic kind: %q", kind)
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rawRegions, _, err := optMap(args, "regions")
	if err != nil {
		return nil, err
	}
	regions, _, err := parseRegionsBoxes(rawRegions)
	if err != nil {
		return nil, err
	}
	background, _, err := optString(args, "background", "#ffffff")
	if err != nil {
		return nil, err
	}
	sampleScale, _, err := optInt(args, "sample_scale", 1)
	if err != nil {
		return nil, err
	}
	if err := refdiag.ValidateSampleScale(sampleScale); err != nil {
		return nil, err
	}
	bg, err := refdiag.ParseColor(background)
	if err != nil {
		return nil, err
	}
	baselineProject, hasBaseProj, err := optString(args, "baseline_project", "")
	if err != nil {
		return nil, err
	}
	baselineRevision, hasBaseRev, err := optString(args, "baseline_revision", "")
	if err != nil {
		return nil, err
	}
	renderMode, _, err := optString(args, "render_mode", "full")
	if err != nil {
		return nil, err
	}
	if !validateEnum(renderMode, "full", "lineart") {
		return nil, fmt.Errorf("Unsupported render_mode: %q", renderMode)
	}
	focusMaskPath, hasFocusMask, err := optString(args, "focus_mask", "")
	if err != nil {
		return nil, err
	}
	linkExtraLines, _, err := optBool(args, "link_extra_lines", false)
	if err != nil {
		return nil, err
	}
	centerline, _, err := optBool(args, "centerline", false)
	if err != nil {
		return nil, err
	}
	auditPaintOcc, _, err := optBool(args, "audit_paint_occlusion", false)
	if err != nil {
		return nil, err
	}
	supportingRef, hasSupporting, err := optString(args, "supporting_reference", "")
	if err != nil {
		return nil, err
	}
	comparePaintStages, _, err := optBool(args, "compare_paint_stages", false)
	if err != nil {
		return nil, err
	}
	rawGuided, hasGuided, err := optMap(args, "guided_paths")
	if err != nil {
		return nil, err
	}
	linkGuidedLines, _, err := optBool(args, "link_guided_lines", false)
	if err != nil {
		return nil, err
	}
	nearbyRadius, hasNearby, err := optInt(args, "nearby_radius_canvas_px", 0)
	if err != nil {
		return nil, err
	}
	if kind == "line" && hasNearby {
		if nearbyRadius < 1 || nearbyRadius > 6 {
			return nil, errors.New("nearby_radius_canvas_px must be an integer from 1 to 6")
		}
		if nearbyRadius*sampleScale <= refdiag.LineMatchRadius {
			return nil, errors.New("The nearby line radius must exceed the standard match radius at this sample scale")
		}
	}

	target, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	refPath, err := s.Workspace.Path(reference)
	if err != nil {
		return nil, err
	}

	if kind == "style" {
		source, info, err := refdiag.ReadRGBA(refPath)
		if err != nil {
			return nil, err
		}
		names := regions
		if len(names) == 0 {
			names = map[string]refdiag.Box{"reference area": canvasBox}
		}
		if len(names) > 24 {
			return nil, errors.New("Give at most 24 named material samples")
		}
		refRGB := refdiag.ComparisonRGB(source, bg, "composite")
		out, err := s.Workspace.Output("style-region")
		if err != nil {
			return nil, err
		}
		renderStyle := func(name, savedRev, srcProj string) (*refdiag.RGB, map[string]any, error) {
			p := filepath.Join(out, name+".png")
			flags := []string{"export", "-format", "png", "-timeout", "3m", "-scale", strconv.Itoa(sampleScale)}
			flags = append(flags, withRevision(savedRev)...)
			flags = append(flags, "-out", p, srcProj)
			res, err := s.Workspace.Run(flags...)
			if err != nil {
				return nil, nil, err
			}
			rgba, _, err := refdiag.ReadRGBA(p)
			if err != nil {
				return nil, nil, err
			}
			return refdiag.ComparisonRGB(rgba, bg, "composite"), snapshotIdentity(res), nil
		}
		draftRGB, identity, err := renderStyle("draft", revision, target)
		if err != nil {
			return nil, err
		}
		var baselineRGB *refdiag.RGB
		var baselineID any
		if (hasBaseProj && baselineProject != "") || (hasBaseRev && baselineRevision != "") {
			orig := target
			if hasBaseProj && baselineProject != "" {
				orig, err = s.Workspace.Path(baselineProject)
				if err != nil {
					return nil, err
				}
			}
			baselineRGB, baselineID, err = renderStyle("baseline", baselineRevision, orig)
			if err != nil {
				return nil, err
			}
		}
		style, err := refdiag.DiagnoseStyleRegion(refRGB, draftRGB, canvasBox, names, baselineRGB, sampleScale)
		if err != nil {
			return nil, err
		}
		refInfo, _ := structToMap(info)
		refInfo["size_px"] = []int{source.W, source.H}
		result := mergeMaps(map[string]any{}, identity, map[string]any{
			"reference":       refInfo,
			"canvas_box_xyxy": []int{canvasBox[0], canvasBox[1], canvasBox[2], canvasBox[3]},
			"baseline":        baselineID,
			"background_rgb":  []int{int(bg[0]), int(bg[1]), int(bg[2])},
			"style_samples":   style,
		})
		report := filepath.Join(out, "diagnostics.json")
		if err := writeJSONFile(report, result); err != nil {
			return nil, err
		}
		return mergeMaps(map[string]any{"report": report}, result), nil
	}

	// kind == "line"
	if linkGuidedLines && !hasGuided {
		return nil, errors.New("Supply guided_paths to look up their line marks")
	}
	comparePaintStages = comparePaintStages || hasGuided
	if auditPaintOcc && renderMode != "lineart" {
		return nil, errors.New("Set render_mode to lineart for a paint occlusion review")
	}
	if comparePaintStages && renderMode != "full" {
		return nil, errors.New("Set render_mode to full to compare lineart and painting")
	}
	source, sourceInfo, err := refdiag.ReadRGBA(refPath)
	if err != nil {
		return nil, err
	}
	var supporting *refdiag.RGBA
	var supportingInfo *refdiag.FileRecord
	if hasSupporting && supportingRef != "" {
		sp, err := s.Workspace.Path(supportingRef)
		if err != nil {
			return nil, err
		}
		supImg, infoVal, err := refdiag.ReadRGBA(sp)
		if err != nil {
			return nil, err
		}
		if supImg.W != source.W || supImg.H != source.H {
			return nil, errors.New("The supporting reference must cover the same canvas box and sample scale")
		}
		supporting = supImg
		supportingInfo = &infoVal
	}
	var selection *refdiag.Gray
	var maskInfo *refdiag.FocusMaskInfo
	if hasFocusMask && focusMaskPath != "" {
		mp, err := s.Workspace.Path(focusMaskPath)
		if err != nil {
			return nil, err
		}
		sel, mi, err := refdiag.ReadFocusMask(mp, source.W, source.H)
		if err != nil {
			return nil, err
		}
		selection = sel
		maskInfo = &mi
	}
	out, err := s.Workspace.Output("line-region")
	if err != nil {
		return nil, err
	}
	draftPath := filepath.Join(out, "draft.png")
	var scaleArgs []string
	if sampleScale != 1 {
		scaleArgs = []string{"-scale", strconv.Itoa(sampleScale)}
	}
	renderRegion := func(srcPath, version, dest string) (map[string]any, error) {
		if renderMode == "lineart" {
			wfFlags := append([]string{"inspect", "-scope", "workflow"}, withRevision(version)...)
			wfFlags = append(wfFlags, srcPath)
			id, err := s.Workspace.Run(wfFlags...)
			if err != nil {
				return nil, err
			}
			rFlags := append([]string{"render", "-mode", "lineart"}, scaleArgs...)
			rFlags = append(rFlags, "-rev", asStr(id["revision_id"]), srcPath, dest)
			if err := s.Workspace.RunRaw(rFlags...); err != nil {
				return nil, err
			}
			return id, nil
		}
		eFlags := append([]string{"export", "-format", "png", "-timeout", "3m"}, scaleArgs...)
		eFlags = append(eFlags, withRevision(version)...)
		eFlags = append(eFlags, "-out", dest, srcPath)
		return s.Workspace.Run(eFlags...)
	}
	rendered, err := renderRegion(target, revision, draftPath)
	if err != nil {
		return nil, err
	}
	draftRGBA, _, err := refdiag.ReadRGBA(draftPath)
	if err != nil {
		return nil, err
	}
	refRGB := refdiag.ComparisonRGB(source, bg, "composite")
	var supportingRGB *refdiag.RGB
	if supporting != nil {
		supportingRGB = refdiag.ComparisonRGB(supporting, bg, "composite")
	}
	draftRGB := refdiag.ComparisonRGB(draftRGBA, bg, "composite")

	var baselinePath string
	var baselineRGB *refdiag.RGB
	var baselineRendered map[string]any
	if (hasBaseProj && baselineProject != "") || (hasBaseRev && baselineRevision != "") {
		baselinePath = filepath.Join(out, "baseline.png")
		orig := target
		if hasBaseProj && baselineProject != "" {
			orig, err = s.Workspace.Path(baselineProject)
			if err != nil {
				return nil, err
			}
		}
		baselineRendered, err = renderRegion(orig, baselineRevision, baselinePath)
		if err != nil {
			return nil, err
		}
		bRGBA, _, err := refdiag.ReadRGBA(baselinePath)
		if err != nil {
			return nil, err
		}
		baselineRGB = refdiag.ComparisonRGB(bRGBA, bg, "composite")
	}

	var lineartPath string
	var lineartRGB *refdiag.RGB
	if comparePaintStages {
		lineartPath = filepath.Join(out, "lineart.png")
		selectedRev := asStr(rendered["revision_id"])
		rFlags := append([]string{"render", "-mode", "lineart"}, scaleArgs...)
		rFlags = append(rFlags, "-rev", selectedRev, target, lineartPath)
		if err := s.Workspace.RunRaw(rFlags...); err != nil {
			return nil, err
		}
		observed, err := s.Workspace.Run("inspect", "-scope", "workflow", "-rev", selectedRev, target)
		if err != nil {
			return nil, err
		}
		if !jsonEqual(snapshotIdentity(observed), snapshotIdentity(rendered)) {
			return nil, errors.New("The saved revision changed between painting and lineart renders")
		}
		lRGBA, _, err := refdiag.ReadRGBA(lineartPath)
		if err != nil {
			return nil, err
		}
		lineartRGB = refdiag.ComparisonRGB(lRGBA, bg, "composite")
	}

	linkLines := linkExtraLines || auditPaintOcc
	batchLimit := 0
	if linkLines || linkGuidedLines {
		caps, err := s.Workspace.Run("capabilities")
		if err != nil {
			return nil, err
		}
		bl, ok := asInt(caps["pixel_pick_max_points"])
		if !ok || bl < 1 {
			return nil, errors.New("the engine does not support batch pixel lookup")
		}
		batchLimit = bl
	}

	renderedID := snapshotIdentity(rendered)
	var pickErr error
	pickExtra := func(points [][2]int) map[[2]int]*refdiag.PickHit {
		hits, err := s.Workspace.pickHits(target, renderedID, points, batchLimit, renderMode, sampleScale)
		if err != nil {
			if pickErr == nil {
				pickErr = err
			}
			return map[[2]int]*refdiag.PickHit{}
		}
		return hits
	}
	pickFullStack := func(points [][2]int) map[[2]int]refdiag.PickStackRecord {
		stacks, err := s.Workspace.pickStacks(target, renderedID, points, batchLimit, "full", sampleScale, 32, true)
		if err != nil {
			if pickErr == nil {
				pickErr = err
			}
			return map[[2]int]refdiag.PickStackRecord{}
		}
		return stacks
	}

	dlOpts := refdiag.DiagnoseLineRegionOptions{
		FocusMask:            selection,
		SampleScale:          sampleScale,
		Centerline:           centerline,
		SupportingReference:  supportingRGB,
		Lineart:              lineartRGB,
		NearbyRadiusCanvasPx: nearbyRadius,
		Baseline:             baselineRGB,
	}
	if linkLines {
		dlOpts.ExtraLinePicker = pickExtra
	}
	if auditPaintOcc {
		dlOpts.PaintStackPicker = pickFullStack
	}
	if regions == nil {
		regions = map[string]refdiag.Box{}
	}
	detail, cropImg, diffImg, err := refdiag.DiagnoseLineRegion(refRGB, draftRGB, canvasBox, regions, dlOpts)
	if err != nil {
		return nil, err
	}
	if pickErr != nil {
		return nil, pickErr
	}
	overlayPath := filepath.Join(out, "line-detail.png")
	if err := refdiag.WritePNG(overlayPath, diffImg.ToImage()); err != nil {
		return nil, err
	}
	comparisonPath := filepath.Join(out, "comparison.png")
	panels := []refdiag.PreviewPanel{{Label: "Reference", Image: refRGB}}
	sampledBox := refdiag.Box{
		canvasBox[0] * sampleScale,
		canvasBox[1] * sampleScale,
		canvasBox[2] * sampleScale,
		canvasBox[3] * sampleScale,
	}
	if supportingRGB != nil {
		panels = append(panels, refdiag.PreviewPanel{Label: "Supporting reference", Image: supportingRGB})
	}
	if lineartRGB != nil {
		panels = append(panels, refdiag.PreviewPanel{Label: "Lineart", Image: lineartRGB.Crop(sampledBox)})
	}
	if baselineRGB != nil {
		panels = append(panels, refdiag.PreviewPanel{Label: "Baseline", Image: baselineRGB.Crop(sampledBox)})
	}
	panels = append(panels,
		refdiag.PreviewPanel{Label: "Draft", Image: cropImg},
		refdiag.PreviewPanel{Label: "Diff", Image: diffImg},
	)
	if _, err := refdiag.WriteHotspotPreview(comparisonPath, refdiag.Box{0, 0, cropImg.W, cropImg.H}, panels, 1, nil); err != nil {
		return nil, err
	}

	srcInfoMap, _ := structToMap(sourceInfo)
	srcInfoMap["size_px"] = []int{source.W, source.H}
	result := mergeMaps(
		fieldsMap(rendered, "project_id", "revision", "revision_id"),
		map[string]any{
			"reference":       srcInfoMap,
			"canvas_box_xyxy": []int{canvasBox[0], canvasBox[1], canvasBox[2], canvasBox[3]},
			"background_rgb":  []int{int(bg[0]), int(bg[1]), int(bg[2])},
			"render_mode":     renderMode,
			"line_detail":     detail,
			"draft":           draftPath,
			"overlay":         overlayPath,
			"comparison":      comparisonPath,
		},
	)
	if maskInfo != nil {
		result["focus_mask"] = maskInfo
	}
	if supportingInfo != nil && supporting != nil {
		supMap, _ := structToMap(supportingInfo)
		supMap["size_px"] = []int{supporting.W, supporting.H}
		result["supporting_reference"] = supMap
	}
	if lineartPath != "" {
		result["lineart"] = lineartPath
	}
	if baselineRendered != nil {
		result["baseline"] = mergeMaps(
			fieldsMap(baselineRendered, "project_id", "revision", "revision_id"),
			map[string]any{"draft": baselinePath},
		)
	}
	if hasGuided && rawGuided != nil {
		guides := make(map[string][][2]float64, len(rawGuided))
		for name, val := range rawGuided {
			switch list := val.(type) {
			case [][2]float64:
				guides[name] = list
			case [][]float64:
				pts := make([][2]float64, len(list))
				for i, item := range list {
					pt, err := parseFloat2(item, fmt.Sprintf("guided_paths[%q][%d]", name, i))
					if err != nil {
						return nil, err
					}
					pts[i] = pt
				}
				guides[name] = pts
			case []any:
				pts := make([][2]float64, len(list))
				for i, item := range list {
					pt, err := parseFloat2(item, fmt.Sprintf("guided_paths[%q][%d]", name, i))
					if err != nil {
						return nil, err
					}
					pts[i] = pt
				}
				guides[name] = pts
			default:
				return nil, fmt.Errorf("guided_paths[%q] must be a list of [x, y] pairs", name)
			}
		}
		var guideSamples map[string][][2]int
		if linkGuidedLines {
			guideSamples = map[string][][2]int{}
		}
		gpReport, pathImg, err := refdiag.CompareGuidedPaths(refRGB, lineartRGB.Crop(sampledBox), cropImg, canvasBox, sampleScale, guides, refdiag.GuidedPathsOptions{
			SupportingReference: supportingRGB,
			FocusMask:           selection,
			LineartOnlySamples:  guideSamples,
		})
		if err != nil {
			return nil, err
		}
		gpMap, err := structToMap(gpReport)
		if err != nil {
			return nil, err
		}
		if guideSamples != nil {
			ptSet := map[[2]int]struct{}{}
			for _, samples := range guideSamples {
				for _, pt := range samples {
					ptSet[pt] = struct{}{}
				}
			}
			points := make([][2]int, 0, len(ptSet))
			for pt := range ptSet {
				points = append(points, pt)
			}
			sort.Slice(points, func(i, j int) bool {
				if points[i][0] != points[j][0] {
					return points[i][0] < points[j][0]
				}
				return points[i][1] < points[j][1]
			})
			ink := map[[2]int]refdiag.PickStackRecord{}
			paint := map[[2]int]refdiag.PickStackRecord{}
			if len(points) > 0 {
				ink, err = s.Workspace.pickStacks(target, renderedID, points, batchLimit, "lineart", sampleScale, 1, false)
				if err != nil {
					return nil, err
				}
				paint = pickFullStack(points)
				if pickErr != nil {
					return nil, pickErr
				}
			}
			visibility := refdiag.ReviewGuidedLineVisibility(guideSamples, ink, paint, sampleScale)
			if pathsMap, ok := gpMap["paths"].(map[string]any); ok {
				for name, rev := range visibility {
					if pm, ok := pathsMap[name].(map[string]any); ok {
						pm["lineart_only_visibility"] = rev
					}
				}
			}
		}
		pathOverlay := filepath.Join(out, "guided-paths.png")
		if err := refdiag.WritePNG(pathOverlay, pathImg.ToImage()); err != nil {
			return nil, err
		}
		gpMap["overlay"] = pathOverlay
		result["guided_paths"] = gpMap
	}
	reportPath := filepath.Join(out, "diagnostics.json")
	if err := writeJSONFile(reportPath, result); err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{"report": reportPath}, result), nil
}

// =========================================================================
// 3. OpenRaster Tools (2 tools)
// =========================================================================

func (s *Server) handleInspectORA(args map[string]any) (map[string]any, error) {
	source, err := reqString(args, "source")
	if err != nil {
		return nil, err
	}
	p, err := s.Workspace.Path(source)
	if err != nil {
		return nil, err
	}
	return s.Workspace.Run("ora-layers", p)
}

func (s *Server) handleSplitORALayer(args map[string]any) (map[string]any, error) {
	source, err := reqString(args, "source")
	if err != nil {
		return nil, err
	}
	layer, err := reqInt(args, "layer")
	if err != nil {
		return nil, err
	}
	name, _, err := optString(args, "name", "选区")
	if err != nil {
		return nil, err
	}
	rawRect, hasRect := args["rect"]
	if rawRect == nil {
		hasRect = false
	}
	mask, hasMask, err := optString(args, "mask", "")
	if err != nil {
		return nil, err
	}
	rawPoly, hasPoly := args["polygon"]
	if rawPoly == nil {
		hasPoly = false
	}
	count := 0
	if hasRect {
		count++
	}
	if hasMask {
		count++
	}
	if hasPoly {
		count++
	}
	if count != 1 {
		return nil, errors.New("Supply exactly one selection rectangle, PNG mask or polygon")
	}
	srcPath, err := s.Workspace.Path(source)
	if err != nil {
		return nil, err
	}
	outDir, err := s.Workspace.Output("ora-split")
	if err != nil {
		return nil, err
	}
	outORA := filepath.Join(outDir, "drawing.ora")
	var selFlags []string
	switch {
	case hasRect:
		r, err := parseInt4(rawRect, "rect")
		if err != nil {
			return nil, err
		}
		selFlags = []string{"-rect", joinCSVInts(r[:])}
	case hasMask:
		mp, err := s.Workspace.Path(mask)
		if err != nil {
			return nil, err
		}
		selFlags = []string{"-mask", mp}
	case hasPoly:
		var polyPts [][2]int
		switch ptList := rawPoly.(type) {
		case [][2]int:
			polyPts = ptList
		case [][]int:
			polyPts = make([][2]int, len(ptList))
			for i, item := range ptList {
				pt, err := parseInt2(item, fmt.Sprintf("polygon[%d]", i))
				if err != nil {
					return nil, err
				}
				polyPts[i] = pt
			}
		case []any:
			polyPts = make([][2]int, len(ptList))
			for i, item := range ptList {
				pt, err := parseInt2(item, fmt.Sprintf("polygon[%d]", i))
				if err != nil {
					return nil, err
				}
				polyPts[i] = pt
			}
		default:
			return nil, errors.New("polygon must be a list of [x, y] integer pairs")
		}
		polyFile := filepath.Join(outDir, "polygon.json")
		if err := writeJSONFile(polyFile, polyPts); err != nil {
			return nil, err
		}
		selFlags = []string{"-polygon", polyFile}
	}
	flags := []string{"ora-split", "-layer", strconv.Itoa(layer), "-name", name}
	flags = append(flags, selFlags...)
	if projArg, _, err := optString(args, "project", ""); err != nil {
		return nil, err
	} else if strings.TrimSpace(projArg) != "" {
		projPath, err := s.Workspace.Path(projArg)
		if err != nil {
			return nil, err
		}
		commit, _, err := optBool(args, "commit", false)
		if err != nil {
			return nil, err
		}
		if commit {
			flags = append(flags, "-project", projPath, "-commit")
			if grp, _, err := optString(args, "group", ""); err != nil {
				return nil, err
			} else if strings.TrimSpace(grp) != "" {
				flags = append(flags, "-group", grp)
			}
		}
	}
	flags = append(flags, "-out", outORA, srcPath)
	return s.Workspace.Run(flags...)
}

func structToMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}
