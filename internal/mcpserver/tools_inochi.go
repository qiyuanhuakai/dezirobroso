package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pettool"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/refdiag"
	"dezirobroso/internal/workspace"
)

// =========================================================================
// 6. Inochi2D & Desktop Pet (16 tools)
// =========================================================================

func (s *Server) handleInspectInochi(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	includeNodes, _, err := optBool(args, "include_nodes", false)
	if err != nil {
		return nil, err
	}
	nodePtr, err := optIntPtr(args, "node")
	if err != nil {
		return nil, err
	}
	path, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	if nodePtr != nil {
		return s.Workspace.Run("inochi-edit", "-node", strconv.Itoa(*nodePtr), path)
	}
	info, err := s.Workspace.Run("inochi-info", path)
	if err != nil {
		return nil, err
	}
	if includeNodes {
		nodesInfo, err := s.Workspace.Run("inochi-edit", path)
		if err != nil {
			return nil, err
		}
		if nodesInfo["model_sha256"] != info["model_sha256"] {
			return nil, errors.New("The model changed between metadata and node tree inspection")
		}
		nodes := nodesInfo["nodes"]
		if nodes == nil {
			nodes = []any{}
		}
		info["nodes"] = nodes
	}
	return info, nil
}

func (s *Server) handleRenderInochi(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	var pose map[string][]float64
	hasPose := false
	if rawPose, ok := args["pose"]; ok && rawPose != nil {
		pose, err = parsePoseMap(rawPose, "pose")
		if err != nil {
			return nil, err
		}
		hasPose = true
	}
	timeline, hasTimeline, err := optString(args, "timeline", "")
	if err != nil {
		return nil, err
	}
	compare, hasCompare, err := optString(args, "compare", "")
	if err != nil {
		return nil, err
	}
	width, _, err := optInt(args, "width", 1280)
	if err != nil {
		return nil, err
	}
	height, _, err := optInt(args, "height", 1440)
	if err != nil {
		return nil, err
	}
	zoom, _, err := optFloat(args, "zoom", 1.0)
	if err != nil {
		return nil, err
	}
	half, _, err := optBool(args, "half", false)
	if err != nil {
		return nil, err
	}
	physics, _, err := optBool(args, "physics", true)
	if err != nil {
		return nil, err
	}
	petDemo, _, err := optBool(args, "pet_demo", false)
	if err != nil {
		return nil, err
	}
	stripFramePtr, err := optIntPtr(args, "strip_frame")
	if err != nil {
		return nil, err
	}
	crop, hasCrop, err := optIntSlice(args, "crop")
	if err != nil {
		return nil, err
	}
	video, _, err := optBool(args, "video", false)
	if err != nil {
		return nil, err
	}
	background, hasBG, err := optString(args, "background", "")
	if err != nil {
		return nil, err
	}
	codec, hasCodec, err := optString(args, "codec", "auto")
	if err != nil {
		return nil, err
	}
	crf, hasCRF, err := optInt(args, "crf", 18)
	if err != nil {
		return nil, err
	}

	if !(1 <= width && width <= 4096 && 1 <= height && height <= 4096 && 0 < zoom && zoom <= 64) {
		return nil, errors.New("Expected 1..4096 dimensions and zoom in (0, 64]")
	}
	artPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}

	if stripFramePtr != nil {
		if *stripFramePtr < 1 || !hasTimeline || timeline == "" {
			return nil, errors.New("strip_frame requires a positive frame number and a timeline")
		}
		if hasPose || hasCompare || petDemo {
			return nil, errors.New("strip_frame cannot be combined with pose, compare, or pet_demo")
		}
		tlPath, err := s.Workspace.Path(timeline)
		if err != nil {
			return nil, err
		}
		flags := []string{
			"inochi-render",
			"-strip", strconv.Itoa(*stripFramePtr),
			"-width", strconv.Itoa(width),
			"-height", strconv.Itoa(height),
			"-zoom", strconv.FormatFloat(zoom, 'f', -1, 64),
			"-timeline", tlPath,
		}
		if hasCrop {
			cropBytes, _ := json.Marshal(crop)
			flags = append(flags, "-crop", string(cropBytes))
		}
		if half {
			flags = append(flags, "-half")
		}
		if !physics {
			flags = append(flags, "-no-physics")
		}
		outDir, err := s.Workspace.Output("inochi-strip")
		if err != nil {
			return nil, err
		}
		outFile := filepath.Join(outDir, "strip.png")
		flags = append(flags, "-out", outFile, artPath)
		return s.Workspace.Run(flags...)
	}

	if hasCrop && !video {
		return nil, errors.New("crop applies only when strip_frame or video is set")
	}
	if hasPose && hasTimeline {
		return nil, errors.New("Choose pose or timeline")
	}
	if hasPose {
		for _, pair := range pose {
			if len(pair) != 2 {
				return nil, errors.New("Expected [x, y] per parameter")
			}
		}
	}
	flags := []string{"inochi-render", "-width", strconv.Itoa(width), "-height", strconv.Itoa(height)}
	if zoom != 1.0 && !petDemo {
		flags = append(flags, "-zoom", strconv.FormatFloat(zoom, 'f', -1, 64))
	}
	if half {
		flags = append(flags, "-half")
	}
	if !physics {
		flags = append(flags, "-no-physics")
	}
	if hasTimeline && timeline != "" {
		tlPath, err := s.Workspace.Path(timeline)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-timeline", tlPath)
	} else if hasPose {
		pb, err := json.Marshal(pose)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-pose", string(pb))
	}
	if hasCompare && compare != "" {
		cmpPath, err := s.Workspace.Path(compare)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-compare", cmpPath)
	}
	outBase, err := s.Workspace.Output("inochi-render")
	if err != nil {
		return nil, err
	}
	demoPath := filepath.Join(outBase, "demo.json")
	if petDemo {
		if hasTimeline || hasPose || hasCompare {
			return nil, errors.New("The desktop demo requires a single .dzpet without other inputs")
		}
		flags = append(flags, "-pet-demo", demoPath, "-zoom", "0.94")
	}
	if video {
		if hasCrop {
			cropBytes, _ := json.Marshal(crop)
			flags = append(flags, "-crop", string(cropBytes))
		}
		ext := ".mp4"
		normCodec := strings.ToLower(strings.TrimSpace(codec))
		normBG := strings.ToLower(strings.TrimSpace(background))
		if normCodec == "vp9" || normCodec == "libvpx-vp9" || normBG == "transparent" || normBG == "none" {
			ext = ".webm"
		}
		outVideo := filepath.Join(outBase, "render"+ext)
		if hasBG && strings.TrimSpace(background) != "" {
			flags = append(flags, "-bg", background)
		}
		if hasCodec && strings.TrimSpace(codec) != "" {
			flags = append(flags, "-codec", codec)
		}
		if hasCRF {
			flags = append(flags, "-crf", strconv.Itoa(crf))
		}
		flags = append(flags, "-video", outVideo, artPath)
		result, err := s.Workspace.Run(flags...)
		if err != nil {
			return nil, err
		}
		if petDemo {
			result["timeline"] = demoPath
		}
		return result, nil
	}
	framesDir := filepath.Join(outBase, "frames")
	flags = append(flags, "-out", framesDir, artPath)
	result, err := s.Workspace.Run(flags...)
	if err != nil {
		return nil, err
	}
	if petDemo {
		result["timeline"] = demoPath
	}
	return mergeMaps(map[string]any{}, result, map[string]any{
		"first_frame": filepath.Join(framesDir, "000001.png"),
		"receipt":     filepath.Join(framesDir, "capture.json"),
	}), nil
}

func (s *Server) handleExportInochi(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	target, _, err := optString(args, "target", "bundle")
	if err != nil {
		return nil, err
	}
	if !validateEnum(target, "bundle", "inp", "dzpet") {
		return nil, fmt.Errorf("Unsupported Inochi export target: %q", target)
	}
	formatArg, hasFormat, err := optString(args, "format", "")
	if err != nil {
		return nil, err
	}
	if hasFormat && formatArg != "" && !validateEnum(formatArg, "inp", "zip", "dzpet", "spine", "godot") {
		return nil, fmt.Errorf("Unsupported Inochi export format: %q", formatArg)
	}
	profile, hasProfile, err := optString(args, "profile", "")
	if err != nil {
		return nil, err
	}
	if hasProfile && profile != "" && !validateEnum(profile, "stock-inochi-0.8", "inochi2d-0.8", "nijilive-ext") {
		return nil, fmt.Errorf("Unsupported Inochi export profile: %q", profile)
	}

	effFormat := formatArg
	if effFormat == "" {
		fmtMap := map[string]string{"bundle": "zip", "inp": "inp", "dzpet": "dzpet"}
		effFormat = fmtMap[target]
	}

	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	proposal, _, err := optString(args, "proposal", "")
	if err != nil {
		return nil, err
	}
	rig, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	rigPreset, hasRigPreset, err := optString(args, "rig_preset", "")
	if err != nil {
		return nil, err
	}
	scale, _, err := optInt(args, "scale", 1)
	if err != nil {
		return nil, err
	}
	stageZoom, _, err := optInt(args, "stage_zoom", 1)
	if err != nil {
		return nil, err
	}
	allowLoss, _, err := optBool(args, "allow_controller_loss", false)
	if err != nil {
		return nil, err
	}
	autoNormalMap, _, err := optBool(args, "auto_normal_map", false)
	if err != nil {
		return nil, err
	}
	normalProfile, hasNormalProfile, err := optString(args, "normal_profile", "")
	if err != nil {
		return nil, err
	}
	if hasNormalProfile && normalProfile != "" && !validateEnum(normalProfile, "dome", "pillow", "bevel", "cylinder", "flat", "face_sdf") {
		return nil, fmt.Errorf("Unsupported normal_profile: %q", normalProfile)
	}
	normalStrength, hasNormalStrength, err := optFloat(args, "normal_strength", 0)
	if err != nil {
		return nil, err
	}
	normalMode, hasNormalMode, err := optString(args, "normal_mode", "")
	if err != nil {
		return nil, err
	}
	if hasNormalMode && normalMode != "" && !validateEnum(normalMode, "composite", "per_layer") {
		return nil, fmt.Errorf("Unsupported normal_mode: %q", normalMode)
	}
	normalFaceMode, hasNormalFaceMode, err := optString(args, "normal_face_mode", "")
	if err != nil {
		return nil, err
	}
	if hasNormalFaceMode && normalFaceMode != "" && !validateEnum(normalFaceMode, "flat", "sdf_shadow", "rim_only", "dome") {
		return nil, fmt.Errorf("Unsupported normal_face_mode: %q", normalFaceMode)
	}
	render, _, err := optBool(args, "render", false)
	if err != nil {
		return nil, err
	}
	width, _, err := optInt(args, "width", 640)
	if err != nil {
		return nil, err
	}
	height, _, err := optInt(args, "height", 800)
	if err != nil {
		return nil, err
	}
	if revision != "" && proposal != "" {
		return nil, errors.New("Choose either a saved revision or a frozen proposal")
	}
	if render && effFormat != "inp" && effFormat != "dzpet" {
		return nil, errors.New("render applies only to target/format 'inp' or 'dzpet'")
	}
	if hasProfile && profile != "" && effFormat != "inp" {
		return nil, errors.New("profile applies only to format='inp'")
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	fileMap := map[string]string{
		"zip":   "model.zip",
		"inp":   "model.inp",
		"dzpet": "character.dzpet",
		"spine": "spine",
		"godot": "godot",
	}
	outAction := "inochi"
	switch effFormat {
	case "dzpet":
		outAction = "desktop-pet"
	case "spine":
		outAction = "spine-export"
	case "godot":
		outAction = "godot-export"
	}
	out, err := s.Workspace.Output(outAction)
	if err != nil {
		return nil, err
	}

	flags := []string{"export", "-format", effFormat, "-timeout", "3m"}
	if effFormat == "inp" || effFormat == "zip" || effFormat == "dzpet" {
		flags = append(flags, "-scale", strconv.Itoa(scale))
	}
	if effFormat == "inp" || effFormat == "zip" {
		flags = append(flags, "-inochi-stage-zoom", strconv.Itoa(stageZoom))
	}
	if hasProfile && profile != "" && effFormat == "inp" {
		flags = append(flags, "-profile", profile)
	}
	if proposal != "" {
		pp, err := s.Workspace.Path(proposal)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-proposal", pp)
		if effFormat == "inp" {
			allowLoss = true
		}
	} else {
		flags = append(flags, withRevision(revision)...)
	}
	if rig != "" {
		rp, err := s.Workspace.Path(rig)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-inochi-rig", rp)
	}
	if hasRigPreset && rigPreset != "" {
		flags = append(flags, "-rig-preset", rigPreset)
	}
	if allowLoss && (effFormat == "inp" || effFormat == "zip") {
		flags = append(flags, "-allow-controller-loss")
	}
	if autoNormalMap && (effFormat == "inp" || effFormat == "zip" || effFormat == "dzpet") {
		flags = append(flags, "-auto-normal")
		if hasNormalProfile && normalProfile != "" {
			flags = append(flags, "-normal-profile", normalProfile)
		}
		if hasNormalStrength && normalStrength > 0 {
			flags = append(flags, "-normal-strength", strconv.FormatFloat(normalStrength, 'f', -1, 64))
		}
		if hasNormalMode && normalMode != "" {
			flags = append(flags, "-normal-mode", normalMode)
		}
		if hasNormalFaceMode && normalFaceMode != "" {
			flags = append(flags, "-normal-face-mode", normalFaceMode)
		}
	}
	flags = append(flags, "-out", filepath.Join(out, fileMap[effFormat]), projPath)
	result, err := s.Workspace.Run(flags...)
	if err != nil {
		return nil, err
	}
	report := filepath.Join(out, "export.json")
	if err := writeJSONFile(report, result); err != nil {
		return nil, err
	}
	resp := mergeMaps(
		map[string]any{"report": report, "format": effFormat},
		fieldsMap(result, "path", "profile", "project_id", "base", "candidate_digest",
			"revision", "revision_id", "blob_sha256", "rig_preset"),
	)
	if ino, ok := result["inochi"].(map[string]any); ok {
		mergeMaps(resp, fieldsMap(ino, "canvas_px", "raster_scale", "stage_zoom",
			"parameter_count", "tracking_binding_count"))
	}
	if render && (effFormat == "inp" || effFormat == "dzpet") {
		renderArgs := map[string]any{
			"artifact": asStr(result["path"]),
			"width":    width,
			"height":   height,
		}
		if p, ok := args["pose"]; ok && p != nil {
			renderArgs["pose"] = p
		}
		if tl, ok := args["timeline"]; ok && tl != nil {
			renderArgs["timeline"] = tl
		}
		preview, err := s.handleRenderInochi(renderArgs)
		if err != nil {
			return nil, err
		}
		resp["render"] = preview
	}
	return resp, nil
}

func (s *Server) handleImportPet(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	roles, hasRoles, err := optStringMap(args, "roles")
	if err != nil {
		return nil, err
	}
	artPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("pet-import")
	if err != nil {
		return nil, err
	}
	flags := []string{"pet-import"}
	if hasRoles && roles != nil {
		rolesFile := filepath.Join(out, "roles.json")
		if err := writeJSONFile(rolesFile, roles); err != nil {
			return nil, err
		}
		flags = append(flags, "-roles", rolesFile)
	}
	flags = append(flags, "-out", filepath.Join(out, "model.dzpet"), artPath)
	result, err := s.Workspace.Run(flags...)
	if err != nil {
		return nil, err
	}
	report := filepath.Join(out, "report.json")
	if err := writeJSONFile(report, result); err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{}, result, map[string]any{"report": report}), nil
}

func (s *Server) handleEditInochi(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	modelSHA, err := reqString(args, "model_sha256")
	if err != nil {
		return nil, err
	}
	changes, hasChanges, err := optMapSlice(args, "changes")
	if err != nil {
		return nil, err
	}
	if !hasChanges {
		return nil, errors.New("missing required parameter \"changes\"")
	}
	srcPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("inochi-edit")
	if err != nil {
		return nil, err
	}
	reqPath := filepath.Join(out, "changes.json")
	if err := writeJSONFile(reqPath, map[string]any{"model_sha256": modelSHA, "changes": changes}); err != nil {
		return nil, err
	}
	candidate := filepath.Join(out, "model.inp")
	result, err := s.Workspace.Run("inochi-edit", "-recipe", reqPath, "-out", candidate, srcPath)
	if err != nil {
		return nil, err
	}
	audit, err := s.Workspace.Run("rig-audit", candidate)
	if err != nil {
		return nil, err
	}
	auditPath := filepath.Join(out, "audit.json")
	if err := writeJSONFile(auditPath, audit); err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{}, result, map[string]any{
		"recipe":               reqPath,
		"audit":                auditPath,
		"at_risk_intervals":    audit["at_risk_intervals"],
		"unsupported_bindings": audit["unsupported_bindings"],
	}), nil
}

func (s *Server) handleSyncINPToProject(args map[string]any) (map[string]any, error) {
	cp := make(map[string]any, len(args)+1)
	for k, v := range args {
		cp[k] = v
	}
	cp["direction"] = "to_project"
	return s.handleSyncInochiTexture(cp)
}

func (s *Server) handleSyncInochiTexture(args map[string]any) (map[string]any, error) {
	direction, _, err := optString(args, "direction", "to_inp")
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(strings.TrimSpace(direction), "to_project") {
		artifact, err := reqString(args, "artifact")
		if err != nil {
			return nil, err
		}
		projArg, err := reqString(args, "project")
		if err != nil {
			return nil, err
		}
		artPath, err := s.Workspace.Path(artifact)
		if err != nil {
			return nil, err
		}
		projPath, err := s.Workspace.Path(projArg)
		if err != nil {
			return nil, err
		}
		mode, _, err := optString(args, "mode", "merge")
		if err != nil {
			return nil, err
		}
		scale, _, err := optInt(args, "scale", 0)
		if err != nil {
			return nil, err
		}
		stageZoom, _, err := optFloat(args, "stage_zoom", 0)
		if err != nil {
			return nil, err
		}
		parts, _, err := optStringSlice(args, "parts")
		if err != nil {
			return nil, err
		}
		exclude, _, err := optStringSlice(args, "exclude")
		if err != nil {
			return nil, err
		}
		hideReplaced, _, err := optStringSlice(args, "hide_replaced")
		if err != nil {
			return nil, err
		}
		autoHideParents, _, err := optBool(args, "auto_hide_parents", false)
		if err != nil {
			return nil, err
		}
		group, _, err := optString(args, "group", "")
		if err != nil {
			return nil, err
		}
		anchorGroup, _, err := optString(args, "anchor_group", "")
		if err != nil {
			return nil, err
		}
		createGroup, _, err := optBool(args, "create_group", false)
		if err != nil {
			return nil, err
		}
		idPrefix, _, err := optString(args, "id_prefix", "")
		if err != nil {
			return nil, err
		}
		rigPreset, _, err := optString(args, "rig_preset", "")
		if err != nil {
			return nil, err
		}
		var updateMP *bool
		if _, ok := args["update_motion_parts"]; ok && args["update_motion_parts"] != nil {
			v, _, err := optBool(args, "update_motion_parts", false)
			if err != nil {
				return nil, err
			}
			updateMP = &v
		}
		includeEmpty, _, err := optBool(args, "include_empty", false)
		if err != nil {
			return nil, err
		}
		dryRun, _, err := optBool(args, "dry_run", false)
		if err != nil {
			return nil, err
		}
		rep, err := workspace.SyncFromINP(context.Background(), projPath, workspace.SyncFromINPOptions{
			INPPath:           artPath,
			Scale:             scale,
			StageZoom:         stageZoom,
			Mode:              mode,
			OnlyParts:         parts,
			ExcludeParts:      exclude,
			HideReplaced:      hideReplaced,
			AutoHideParents:   autoHideParents,
			GroupID:           group,
			CreateGroup:       createGroup,
			AnchorGroup:       anchorGroup,
			IDPrefix:          idPrefix,
			RigPreset:         rigPreset,
			UpdateMotionParts: updateMP,
			IncludeEmpty:      includeEmpty,
			DryRun:            dryRun,
		})
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(rep)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	modelSHA, err := reqString(args, "model_sha256")
	if err != nil {
		return nil, err
	}
	node, err := reqInt(args, "node")
	if err != nil {
		return nil, err
	}
	source, err := reqString(args, "source")
	if err != nil {
		return nil, err
	}
	group, _, err := optString(args, "group", "")
	if err != nil {
		return nil, err
	}
	canvasWidth, _, err := optInt(args, "canvas_width", 0)
	if err != nil {
		return nil, err
	}
	srcPath, err := s.Workspace.Path(source)
	if err != nil {
		return nil, err
	}
	artPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	flags := []string{"inochi-sync", "-base", modelSHA, "-node", strconv.Itoa(node), "-source", srcPath}
	if group != "" {
		flags = append(flags, "-group", group)
	}
	if canvasWidth != 0 {
		flags = append(flags, "-canvas-width", strconv.Itoa(canvasWidth))
	}
	if rawCrop, ok := args["crop"]; ok && rawCrop != nil {
		c, err := parseInt4(rawCrop, "crop")
		if err != nil {
			return nil, err
		}
		cb, _ := json.Marshal(c)
		flags = append(flags, "-crop", string(cb))
	}
	outDir, err := s.Workspace.Output("inochi-sync")
	if err != nil {
		return nil, err
	}
	outFile := filepath.Join(outDir, "model.inp")
	flags = append(flags, "-out", outFile, artPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) previewPetRig(project string, state map[string]any, rig pettool.Rig, pose map[string][]float64) (map[string]any, error) {
	revObj, _ := state["revision"].(map[string]any)
	baseNum, _ := asInt(revObj["number"])
	proposal, err := s.handlePreviewEdit(map[string]any{
		"project": project,
		"request": map[string]any{
			"protocol_version":  "0.1",
			"project_id":        state["project_id"],
			"request_id":        randomHex16(),
			"base_revision":     baseNum,
			"allowed_write_ids": []string{"inochi-rig"},
			"ops": []map[string]any{
				{"op": "set_inochi_rig", "part_id": "inochi-rig", "inochi_rig": rig},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	out, err := s.Workspace.Output("pet-proposal")
	if err != nil {
		return nil, err
	}
	propPath, err := s.Workspace.Path(asStr(proposal["proposal_path"]))
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	pkg, err := s.Workspace.Run("export", "-format", "dzpet", "-proposal", propPath, "-timeout", "3m", "-out", filepath.Join(out, "preview.dzpet"), projPath)
	if err != nil {
		return nil, err
	}
	reportPath := filepath.Join(out, "export.json")
	if err := writeJSONFile(reportPath, pkg); err != nil {
		return nil, err
	}
	renderArgs := map[string]any{"artifact": asStr(pkg["path"]), "width": 640, "height": 800}
	if pose != nil {
		poseAny := make(map[string]any, len(pose))
		for k, v := range pose {
			poseAny[k] = v
		}
		renderArgs["pose"] = poseAny
	}
	render, err := s.handleRenderInochi(renderArgs)
	if err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{}, proposal, map[string]any{
		"preview": map[string]any{
			"path":   pkg["path"],
			"render": render,
			"report": reportPath,
		},
	}), nil
}

func (s *Server) handleEditPetRig(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	action, err := reqString(args, "action")
	if err != nil {
		return nil, err
	}
	if !validateEnum(action, "mesh", "attachment", "shape", "accessory", "repair") {
		return nil, fmt.Errorf("Unsupported pet rig action: %q", action)
	}
	state, err := s.handleInspect(map[string]any{"project": project})
	if err != nil {
		return nil, err
	}
	enabled := map[string]bool{}
	if mpList, ok := state["motion_parts"].([]any); ok {
		for _, item := range mpList {
			if pm, ok := item.(map[string]any); ok {
				if en, _ := pm["export_enabled"].(bool); en {
					enabled[asStr(pm["id"])] = true
				}
			}
		}
	}
	rigObj, _ := state["inochi_rig"].(map[string]any)
	if len(rigObj) == 0 {
		return nil, errors.New("Save a project rig first")
	}

	var pose map[string][]float64
	if rawPose, ok := args["pose"]; ok && rawPose != nil {
		pose, err = parsePoseMap(rawPose, "pose")
		if err != nil {
			return nil, err
		}
	}
	mirror, _, err := optBool(args, "mirror", false)
	if err != nil {
		return nil, err
	}
	travel, _, err := optFloat(args, "travel", 5.0)
	if err != nil {
		return nil, err
	}
	radius, _, err := optFloat(args, "radius", 1.0)
	if err != nil {
		return nil, err
	}
	strength, hasStrength, err := optFloat(args, "strength", 1.0)
	if err != nil {
		return nil, err
	}
	minRatio, _, err := optFloat(args, "minimum_ratio", 0.08)
	if err != nil {
		return nil, err
	}

	switch action {
	case "mesh":
		partID, _, err := optString(args, "part_id", "")
		if err != nil {
			return nil, err
		}
		if partID == "" || !enabled[partID] {
			return nil, errors.New("Select an enabled motion part")
		}
		source := pettool.Rig(rigObj)
		if rawContour, ok := args["contour"]; ok && rawContour != nil {
			var pts [][2]float64
			switch list := rawContour.(type) {
			case [][2]float64:
				pts = list
			case [][]float64:
				pts = make([][2]float64, len(list))
				for i, item := range list {
					pt, err := parseFloat2(item, fmt.Sprintf("contour[%d]", i))
					if err != nil {
						return nil, err
					}
					pts[i] = pt
				}
			case []any:
				pts = make([][2]float64, len(list))
				for i, item := range list {
					pt, err := parseFloat2(item, fmt.Sprintf("contour[%d]", i))
					if err != nil {
						return nil, err
					}
					pts[i] = pt
				}
			default:
				return nil, errors.New("contour must be a list of [x, y] pairs")
			}
			source, err = pettool.ContourMesh(source, partID, pts)
			if err != nil {
				return nil, err
			}
		}
		triangles, _, err := optIntSlice(args, "triangles")
		if err != nil {
			return nil, err
		}
		freeVerts, _, err := optIntSlice(args, "free_vertices")
		if err != nil {
			return nil, err
		}
		rig, err := pettool.EditMesh(source, partID, triangles, mirror, freeVerts, travel)
		if err != nil {
			return nil, err
		}
		return s.previewPetRig(project, state, rig, pose)

	case "attachment":
		sourcePart, _, err := optString(args, "source_part", "")
		if err != nil {
			return nil, err
		}
		targetPart, _, err := optString(args, "target_part", "")
		if err != nil {
			return nil, err
		}
		rawPoint, hasPoint := args["point"]
		if sourcePart == "" || targetPart == "" || !enabled[sourcePart] || !enabled[targetPart] || !hasPoint || rawPoint == nil {
			return nil, errors.New("Select two enabled parts and an attachment point")
		}
		pt, err := parseFloat2(rawPoint, "point")
		if err != nil {
			return nil, err
		}
		rig, err := pettool.AttachPart(rigObj, sourcePart, targetPart, pt, travel)
		if err != nil {
			return nil, err
		}
		return s.previewPetRig(project, state, rig, pose)

	case "shape":
		parameter, _, err := optString(args, "parameter", "")
		if err != nil {
			return nil, err
		}
		sourcePart, _, err := optString(args, "source_part", "")
		if err != nil {
			return nil, err
		}
		targetPart, _, err := optString(args, "target_part", "")
		if err != nil {
			return nil, err
		}
		if parameter == "" || sourcePart == "" || targetPart == "" || !enabled[sourcePart] || !enabled[targetPart] {
			return nil, errors.New("Select parameter and two enabled motion parts")
		}
		var anchorSamples []pettool.Sample
		if rawAnchor, ok := args["anchor"]; ok && rawAnchor != nil {
			am, ok := rawAnchor.(map[string]any)
			if !ok {
				return nil, errors.New("anchor for shape transfer must map vertex indices to weights")
			}
			for _, k := range sortedMapKeys(am) {
				idx, err := strconv.Atoi(k)
				if err != nil {
					return nil, errors.New("anchor for shape transfer must map vertex indices to weights")
				}
				w, ok := asFloat(am[k])
				if !ok {
					return nil, errors.New("anchor for shape transfer must map vertex indices to weights")
				}
				anchorSamples = append(anchorSamples, pettool.Sample{Vertex: idx, Weight: w})
			}
		}
		vertices, _, err := optIntSlice(args, "vertices")
		if err != nil {
			return nil, err
		}
		var centerPtr *[2]float64
		if rawCenter, ok := args["center"]; ok && rawCenter != nil {
			c, err := parseFloat2(rawCenter, "center")
			if err != nil {
				return nil, err
			}
			centerPtr = &c
		}
		rig, err := pettool.TransferShape(rigObj, parameter, sourcePart, targetPart, pettool.TransferOptions{
			Mirror:   mirror,
			Anchor:   anchorSamples,
			Vertices: vertices,
			Center:   centerPtr,
			Radius:   radius,
			Strength: strength,
		})
		if err != nil {
			return nil, err
		}
		if pose == nil {
			if pList, ok := rig["parameters"].([]any); ok {
				for _, item := range pList {
					if pm, ok := item.(map[string]any); ok && asStr(pm["id"]) == parameter {
						kx := 1.0
						if ks, ok := pm["keys"].([]any); ok && len(ks) > 0 {
							if v, ok := asFloat(ks[len(ks)-1]); ok {
								kx = v
							}
						}
						ky := 0.0
						if kys, ok := pm["keys_y"].([]any); ok && len(kys) > 0 {
							if v, ok := asFloat(kys[len(kys)-1]); ok {
								ky = v
							}
						}
						pose = map[string][]float64{asStr(pm["name"]): {kx, ky}}
						break
					}
				}
			}
		}
		return s.previewPetRig(project, state, rig, pose)

	case "accessory":
		parts, _, err := optStringMap(args, "parts")
		if err != nil {
			return nil, err
		}
		allEnabled := len(parts) > 0
		for _, v := range parts {
			if !enabled[v] {
				allEnabled = false
				break
			}
		}
		rawAnchor, okAnchor := args["anchor"]
		_, isAnyList := rawAnchor.([]any)
		_, isFloatList := rawAnchor.([]float64)
		if !allEnabled || !okAnchor || (!isAnyList && !isFloatList) {
			return nil, errors.New("Provide enabled support/ornament parts and normalized anchor [x, y]")
		}
		anchorPt, err := parseFloat2(rawAnchor, "anchor")
		if err != nil {
			return nil, err
		}
		accStrength := 0.08
		if hasStrength {
			accStrength = strength
		}
		rig, assignment, err := pettool.AccessoryTemplate(rigObj, parts, anchorPt, pettool.AccessoryOptions{
			Strength: accStrength,
			Mirror:   mirror,
		})
		if err != nil {
			return nil, err
		}
		proposal, err := s.previewPetRig(project, state, rig, map[string][]float64{assignment.Parameter: {1, 0}})
		if err != nil {
			return nil, err
		}
		prevMap, _ := proposal["preview"].(map[string]any)
		motion, err := s.handleRenderInochi(map[string]any{
			"artifact": asStr(prevMap["path"]),
			"pet_demo": true,
			"width":    360,
			"height":   400,
		})
		if err != nil {
			return nil, err
		}
		return mergeMaps(map[string]any{}, proposal, map[string]any{
			"assignment": assignment,
			"motion":     motion,
		}), nil

	default: // "repair"
		out, err := s.Workspace.Output("pet-repair")
		if err != nil {
			return nil, err
		}
		projPath, err := s.Workspace.Path(project)
		if err != nil {
			return nil, err
		}
		rev := asStr(state["revision_id"])
		beforeINP := filepath.Join(out, "before.inp")
		base, err := s.Workspace.Run("export", "-format", "inp", "-allow-controller-loss", "-rev", rev, "-out", beforeINP, projPath)
		if err != nil {
			return nil, err
		}
		before, err := s.Workspace.Run("rig-audit", beforeINP)
		if err != nil {
			return nil, err
		}
		beforeJSON := filepath.Join(out, "before.json")
		if err := writeJSONFile(beforeJSON, before); err != nil {
			return nil, err
		}
		if before["model_sha256"] != base["blob_sha256"] || !jsonEqual(base["revision"], state["revision"]) {
			return nil, errors.New("The audit does not match the requested revision")
		}
		ids := map[int]string{}
		if ino, ok := base["inochi"].(map[string]any); ok {
			if pList, ok := ino["parts"].([]any); ok {
				for _, item := range pList {
					if pm, ok := item.(map[string]any); ok {
						if nid, ok := asInt(pm["node_id"]); ok {
							ids[nid] = asStr(pm["part_id"])
						}
					}
				}
			}
		}
		beforeBytes, err := json.Marshal(before)
		if err != nil {
			return nil, err
		}
		var auditReport pettool.AuditReport
		if err := json.Unmarshal(beforeBytes, &auditReport); err != nil {
			return nil, err
		}
		rig, changes, skipped, frames, err := pettool.RepairFolds(rigObj, auditReport, ids, minRatio)
		if err != nil {
			return nil, err
		}
		result := map[string]any{
			"before":       beforeJSON,
			"risks_before": before["at_risk_intervals"],
			"unsupported":  before["unsupported_bindings"],
			"changes":      changes,
			"skipped":      skipped,
			"scope":        before["scope"],
			"base":         state["revision"],
		}
		if len(changes) == 0 {
			return mergeMaps(map[string]any{"status": "no_candidate"}, result), nil
		}
		firstPose := map[string][]float64{}
		for k, v := range frames[0].Pose {
			firstPose[k] = []float64{v[0], v[1]}
		}
		proposal, err := s.previewPetRig(project, state, rig, firstPose)
		if err != nil {
			return nil, err
		}
		propPath, err := s.Workspace.Path(asStr(proposal["proposal_path"]))
		if err != nil {
			return nil, err
		}
		afterINP := filepath.Join(out, "after.inp")
		if _, err := s.Workspace.Run("export", "-format", "inp", "-allow-controller-loss", "-proposal", propPath, "-out", afterINP, projPath); err != nil {
			return nil, err
		}
		after, err := s.Workspace.Run("rig-audit", afterINP)
		if err != nil {
			return nil, err
		}
		afterJSON := filepath.Join(out, "after.json")
		if err := writeJSONFile(afterJSON, after); err != nil {
			return nil, err
		}
		risksAfter, _ := asInt(after["at_risk_intervals"])
		risksBefore, _ := asInt(before["at_risk_intervals"])
		if risksAfter >= risksBefore || !jsonEqual(after["unsupported_bindings"], before["unsupported_bindings"]) || !jsonEqual(after["checked_bindings"], before["checked_bindings"]) {
			return nil, errors.New("Recheck failed to confirm improvement with equal coverage")
		}
		original, err := s.handleExportInochi(map[string]any{"project": project, "target": "dzpet", "revision": rev})
		if err != nil {
			return nil, err
		}
		findingsPath := filepath.Join(out, "findings.json")
		if err := writeJSONFile(findingsPath, map[string]any{"fps": 30, "frames": frames}); err != nil {
			return nil, err
		}
		prevMap, _ := proposal["preview"].(map[string]any)
		pair, err := s.handleRenderInochi(map[string]any{
			"artifact": asStr(original["path"]),
			"timeline": findingsPath,
			"compare":  asStr(prevMap["path"]),
			"width":    480,
			"height":   540,
			"physics":  false,
		})
		if err != nil {
			return nil, err
		}
		return mergeMaps(map[string]any{}, proposal, result, map[string]any{
			"after":       afterJSON,
			"risks_after": after["at_risk_intervals"],
			"comparison":  pair,
			"timeline":    findingsPath,
		}), nil
	}
}

func (s *Server) handlePrepareLiveCloth(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	sourceBundle, err := reqString(args, "source_bundle")
	if err != nil {
		return nil, err
	}
	rig, err := reqString(args, "rig")
	if err != nil {
		return nil, err
	}
	pieces, hasPieces, err := optMapSlice(args, "pieces")
	if err != nil {
		return nil, err
	}
	if !hasPieces || len(pieces) == 0 {
		return nil, errors.New("Specify at least one cloth piece")
	}
	driver := s.Workspace.siblingBinary("dezirobroso-cloth")
	if !fileExists(driver) {
		return nil, errors.New("Install the cloth driver next to the workbench engine")
	}
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	bundlePath, err := s.Workspace.Path(sourceBundle)
	if err != nil {
		return nil, err
	}
	rigPath, err := s.Workspace.Path(rig)
	if err != nil {
		return nil, err
	}
	caps, err := s.Workspace.Run("capabilities")
	if err != nil {
		return nil, err
	}
	maxModel, _ := asInt(caps["inp_output_limit_bytes"])
	outDir, err := s.Workspace.Output("live-cloth")
	if err != nil {
		return nil, err
	}
	return inoverify.PrepareLiveCloth(inoverify.PrepareLiveClothOptions{
		Project:       projPath,
		SourceBundle:  bundlePath,
		RigPath:       rigPath,
		DriverPath:    driver,
		OutputDir:     outDir,
		Pieces:        pieces,
		MaxModelBytes: int64(maxModel),
		Run: func(a ...string) (map[string]any, error) {
			return s.Workspace.Run(a...)
		},
		Export: func(proj, rigFile, rev string, scale, stageZoom int) (map[string]any, error) {
			return s.handleExportInochi(map[string]any{
				"project":    proj,
				"target":     "bundle",
				"rig":        rigFile,
				"revision":   rev,
				"scale":      scale,
				"stage_zoom": stageZoom,
			})
		},
	})
}

func (s *Server) handleAuditInochiRig(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	timeline, hasTimeline, err := optString(args, "timeline", "")
	if err != nil {
		return nil, err
	}
	sdk, _, err := optBool(args, "sdk", false)
	if err != nil {
		return nil, err
	}
	artPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	flags := []string{"rig-audit"}
	if hasTimeline && timeline != "" {
		tlPath, err := s.Workspace.Path(timeline)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-timeline", tlPath)
	}
	if sdk {
		if !hasTimeline || timeline == "" {
			return nil, errors.New("Provide a timeline for the SDK audit")
		}
		flags = append(flags, "-sdk")
	}
	flags = append(flags, artPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) handleTransitionAudit(args map[string]any) (map[string]any, error) {
	artifact, hasArtifact, err := optString(args, "artifact", "")
	if err != nil {
		return nil, err
	}
	timeline, hasTimeline, err := optString(args, "timeline", "")
	if err != nil {
		return nil, err
	}
	framesDir, hasFrames, err := optString(args, "frames_dir", "")
	if err != nil {
		return nil, err
	}
	width, _, err := optInt(args, "width", 1024)
	if err != nil {
		return nil, err
	}
	height, _, err := optInt(args, "height", 1536)
	if err != nil {
		return nil, err
	}
	zoom, _, err := optFloat(args, "zoom", 1.0)
	if err != nil {
		return nil, err
	}

	out, err := s.Workspace.Output("transition-audit")
	if err != nil {
		return nil, err
	}
	flags := []string{"transition-audit", "-out", out}
	if rawCrop, ok := args["crop"]; ok && rawCrop != nil {
		c, err := parseInt4(rawCrop, "crop")
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-crop", joinCSVInts(c[:]))
	}
	if hasFrames && framesDir != "" {
		if (hasArtifact && artifact != "") || (hasTimeline && timeline != "") {
			return nil, errors.New("Supply either frames_dir, or artifact with timeline, not both")
		}
		fp, err := s.Workspace.Path(framesDir)
		if err != nil {
			return nil, err
		}
		flags = append(flags, "-frames", fp)
		return s.Workspace.Run(flags...)
	}
	if !hasArtifact || artifact == "" || !hasTimeline || timeline == "" {
		return nil, errors.New("Supply either frames_dir, or artifact with timeline")
	}
	tlPath, err := s.Workspace.Path(timeline)
	if err != nil {
		return nil, err
	}
	artPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	flags = append(flags, "-timeline", tlPath, "-width", strconv.Itoa(width), "-height", strconv.Itoa(height), "-zoom", strconv.FormatFloat(zoom, 'f', -1, 64), artPath)
	return s.Workspace.Run(flags...)
}

func (s *Server) handleCheckInochiCapture(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	receipt, err := reqString(args, "receipt")
	if err != nil {
		return nil, err
	}
	timeline, hasTimeline, err := optString(args, "timeline", "")
	if err != nil {
		return nil, err
	}
	artPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	recPath, err := s.Workspace.Path(receipt)
	if err != nil {
		return nil, err
	}
	flags := []string{"capture-check", artPath, recPath}
	if hasTimeline && timeline != "" {
		tlPath, err := s.Workspace.Path(timeline)
		if err != nil {
			return nil, err
		}
		flags = append(flags, tlPath)
	}
	return s.Workspace.Run(flags...)
}

func (s *Server) handleVerifyInochi(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	sourceProject, hasSrcProj, err := optString(args, "source_project", "")
	if err != nil {
		return nil, err
	}
	artPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	var srcProjPath string
	var scratchRoot string
	if hasSrcProj && sourceProject != "" {
		srcProjPath, err = s.Workspace.Path(sourceProject)
		if err != nil {
			return nil, err
		}
		scratchRoot, err = s.Workspace.Output("inochi-source-check")
		if err != nil {
			return nil, err
		}
	}
	var maxModel int64
	if strings.EqualFold(filepath.Ext(artPath), ".zip") {
		caps, err := s.Workspace.Run("capabilities")
		if err != nil {
			return nil, err
		}
		if m, ok := asInt(caps["inp_output_limit_bytes"]); ok && m > 0 {
			maxModel = int64(m)
		}
	}
	result, err := inoverify.VerifyStreamBundle(inoverify.VerifyBundleOptions{
		Path:          artPath,
		SourceProject: srcProjPath,
		DriverPath:    s.Workspace.siblingBinary("dezirobroso-cloth"),
		MaxModelBytes: maxModel,
		ScratchRoot:   scratchRoot,
		Run: func(a ...string) (map[string]any, error) {
			return s.Workspace.Run(a...)
		},
	})
	if err != nil {
		return nil, err
	}
	if scratchRoot != "" {
		if sourceCheck, ok := result["source_check"].(map[string]any); ok && sourceCheck != nil {
			reportPath := filepath.Join(scratchRoot, "source-check.json")
			if err := writeJSONFile(reportPath, sourceCheck); err != nil {
				return nil, err
			}
			result["source_check"] = mergeMaps(map[string]any{"report": reportPath}, sourceCheck)
		}
	}
	return result, nil
}

func (s *Server) parseMotionAttachments(rawAtt map[string]any) (map[string]refdiag.AttachmentSpec, error) {
	if len(rawAtt) == 0 {
		return nil, nil
	}
	attachments := make(map[string]refdiag.AttachmentSpec, len(rawAtt))
	for name, val := range rawAtt {
		am, ok := val.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("attachment %q must be an object", name)
		}
		drv, err := parseInt4(am["driver"], name+".driver")
		if err != nil {
			return nil, err
		}
		fol, err := parseInt4(am["follower"], name+".follower")
		if err != nil {
			return nil, err
		}
		searchPx := 24
		if v, ok := am["search_px"]; ok && v != nil {
			if _, isBool := v.(bool); isBool {
				return nil, errors.New("Attachment search must be between 3 and 192 px")
			}
			sp, ok := asInt(v)
			if !ok || sp < 3 || sp > 192 {
				return nil, errors.New("Attachment search must be between 3 and 192 px")
			}
			searchPx = sp
		}
		attachments[name] = refdiag.AttachmentSpec{
			Driver:   refdiag.Box(drv),
			Follower: refdiag.Box(fol),
			SearchPx: searchPx,
		}
	}
	return attachments, nil
}

func (s *Server) reviewMotionOrdered(
	neutral string,
	orderedPoses []refdiag.NamedFramePath,
	regions map[string]refdiag.Box,
	attachments map[string]refdiag.AttachmentSpec,
	marginPx, alphaFloor int,
) (map[string]any, error) {
	if marginPx < 1 || marginPx > 256 || alphaFloor < 1 || alphaFloor > 250 {
		return nil, errors.New("Use an interior margin of 1–256 px and an alpha floor of 1–250")
	}
	baseline, err := s.Workspace.Path(neutral)
	if err != nil {
		return nil, err
	}
	resolvedPoses := make([]refdiag.NamedFramePath, 0, len(orderedPoses))
	for _, item := range orderedPoses {
		p, err := s.Workspace.Path(item.Path)
		if err != nil {
			return nil, err
		}
		resolvedPoses = append(resolvedPoses, refdiag.NamedFramePath{Name: item.Name, Path: p})
	}
	out, err := s.Workspace.Output("motion-review")
	if err != nil {
		return nil, err
	}
	if _, err := refdiag.ReviewMotion(baseline, resolvedPoses, out, refdiag.MotionOptions{
		Regions:     regions,
		Attachments: attachments,
		MarginPx:    marginPx,
		AlphaFloor:  alphaFloor,
	}); err != nil {
		return nil, err
	}
	return readJSONFile(filepath.Join(out, "motion-review.json"))
}

func (s *Server) handleReviewMotion(args map[string]any) (map[string]any, error) {
	neutral, err := reqString(args, "neutral")
	if err != nil {
		return nil, err
	}
	posesMap, hasPoses, err := optStringMap(args, "poses")
	if err != nil {
		return nil, err
	}
	if !hasPoses {
		return nil, errors.New("missing required parameter \"poses\"")
	}
	rawRegions, err := reqMap(args, "regions")
	if err != nil {
		return nil, err
	}
	regions, _, err := parseRegionsBoxes(rawRegions)
	if err != nil {
		return nil, err
	}
	rawAtt, _, err := optMap(args, "attachments")
	if err != nil {
		return nil, err
	}
	marginPx, _, err := optInt(args, "margin_px", 16)
	if err != nil {
		return nil, err
	}
	alphaFloor, _, err := optInt(args, "alpha_floor", 240)
	if err != nil {
		return nil, err
	}
	attachments, err := s.parseMotionAttachments(rawAtt)
	if err != nil {
		return nil, err
	}
	poseNames := sortedMapKeys(posesMap)
	orderedPoses := make([]refdiag.NamedFramePath, 0, len(poseNames))
	for _, name := range poseNames {
		orderedPoses = append(orderedPoses, refdiag.NamedFramePath{Name: name, Path: posesMap[name]})
	}
	return s.reviewMotionOrdered(neutral, orderedPoses, regions, attachments, marginPx, alphaFloor)
}

func (s *Server) handleSweepInochi(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	parameters, hasParams, err := optStringSlice(args, "parameters")
	if err != nil {
		return nil, err
	}
	if !hasParams || len(parameters) < 1 || len(parameters) > 6 {
		return nil, errors.New("Choose 1..6 unique parameter names")
	}
	seen := map[string]bool{}
	for _, p := range parameters {
		if seen[p] {
			return nil, errors.New("Choose 1..6 unique parameter names")
		}
		seen[p] = true
	}
	rawRegions, err := reqMap(args, "regions")
	if err != nil {
		return nil, err
	}
	rawAtt, _, err := optMap(args, "attachments")
	if err != nil {
		return nil, err
	}
	width, _, err := optInt(args, "width", 720)
	if err != nil {
		return nil, err
	}
	height, _, err := optInt(args, "height", 780)
	if err != nil {
		return nil, err
	}
	half, _, err := optBool(args, "half", true)
	if err != nil {
		return nil, err
	}
	rawCombs, _, err := optMapSlice(args, "combinations")
	if err != nil {
		return nil, err
	}

	info, err := s.handleInspectInochi(map[string]any{"artifact": artifact})
	if err != nil {
		return nil, err
	}
	infoParams, _ := info["param"].([]any)
	frames := []map[string]any{{"pose": map[string]any{}}}
	labels := []map[string]any{}

	for _, name := range parameters {
		var matches []map[string]any
		for _, item := range infoParams {
			if pm, ok := item.(map[string]any); ok && asStr(pm["name"]) == name {
				matches = append(matches, pm)
			}
		}
		if len(matches) != 1 {
			return nil, fmt.Errorf("Missing or ambiguous parameter %s", name)
		}
		p := matches[0]
		isVec2, _ := p["is_vec2"].(bool)
		defaults, err := parseFloat2(p["defaults"], name+".defaults")
		if err != nil {
			return nil, err
		}
		pMin, err := parseFloat2(p["min"], name+".min")
		if err != nil {
			return nil, err
		}
		pMax, err := parseFloat2(p["max"], name+".max")
		if err != nil {
			return nil, err
		}
		axisCount := 1
		if isVec2 {
			axisCount = 2
		}
		for axis := 0; axis < axisCount; axis++ {
			for _, side := range [2][2]float64{pMin, pMax} {
				target := side[axis]
				if target == defaults[axis] {
					continue
				}
				for _, step := range [4]float64{0.5, 1.0, 0.5, 0.0} {
					pt := []float64{defaults[0], defaults[1]}
					pt[axis] += step * (target - defaults[axis])
					frames = append(frames, map[string]any{"pose": map[string]any{name: pt}})
					labels = append(labels, map[string]any{"parameter": name, "axis": axis, "value": pt[axis]})
				}
			}
		}
		if isVec2 {
			rawAxes, _ := p["axis_points"].([]any)
			if len(rawAxes) != 2 {
				return nil, fmt.Errorf("Missing 2D key grid for %s", name)
			}
			var axes [2][]float64
			for k := 0; k < 2; k++ {
				list, _ := rawAxes[k].([]any)
				if len(list) < 2 {
					return nil, fmt.Errorf("Missing 2D key grid for %s", name)
				}
				axes[k] = make([]float64, len(list))
				for i, item := range list {
					f, ok := asFloat(item)
					if !ok {
						return nil, fmt.Errorf("Missing 2D key grid for %s", name)
					}
					axes[k][i] = f
				}
			}
			if (len(axes[0])-1)*(len(axes[1])-1) > 128 {
				return nil, errors.New("More than 128 cells, use an explicit timeline")
			}
			for i := 0; i+1 < len(axes[0]); i++ {
				for j := 0; j+1 < len(axes[1]); j++ {
					vx := (axes[0][i] + axes[0][i+1]) / 2
					vy := (axes[1][j] + axes[1][j+1]) / 2
					pt := []float64{
						pMin[0] + vx*(pMax[0]-pMin[0]),
						pMin[1] + vy*(pMax[1]-pMin[1]),
					}
					frames = append(frames, map[string]any{"pose": map[string]any{name: pt}})
					labels = append(labels, map[string]any{"parameter": name, "cell": []int{i, j}, "center": pt})
				}
			}
		}
	}

	if len(rawCombs) > 64 {
		return nil, errors.New("Choose at most 64 combinations")
	}
	for _, rawComb := range rawCombs {
		parsed, err := parsePoseMap(rawComb, "combinations")
		if err != nil || len(parsed) == 0 {
			return nil, errors.New("Expected nonempty poses with [x,y] pairs")
		}
		for _, val := range parsed {
			if len(val) != 2 {
				return nil, errors.New("Expected nonempty poses with [x,y] pairs")
			}
		}
		frames = append(frames, map[string]any{"pose": rawComb})
		labels = append(labels, map[string]any{"combination": rawComb})
	}
	if len(labels) == 0 {
		return nil, errors.New("Selected parameters have no travel")
	}
	if width*height*len(frames) > 64_000_000 {
		return nil, errors.New("Reduce resolution or scan fewer parameters (64 MP total)")
	}
	root, err := s.Workspace.Output("inochi-sweep")
	if err != nil {
		return nil, err
	}
	timelinePath := filepath.Join(root, "timeline.json")
	if err := writeJSONFile(timelinePath, map[string]any{"fps": 30, "frames": frames}); err != nil {
		return nil, err
	}
	render, err := s.handleRenderInochi(map[string]any{
		"artifact": artifact,
		"timeline": timelinePath,
		"width":    width,
		"height":   height,
		"half":     half,
		"physics":  false,
	})
	if err != nil {
		return nil, err
	}
	if render["model_sha256"] != info["model_sha256"] {
		return nil, errors.New("The model changed during the scan")
	}
	directory := asStr(render["directory"])
	orderedPoses := make([]refdiag.NamedFramePath, 0, len(frames)-1)
	track := map[string]any{}
	for i := 2; i <= len(frames); i++ {
		key := fmt.Sprintf("pose-%03d", i)
		orderedPoses = append(orderedPoses, refdiag.NamedFramePath{
			Name: key,
			Path: filepath.Join(directory, fmt.Sprintf("%06d.png", i)),
		})
		track[key] = labels[i-2]
	}
	posesFile := filepath.Join(root, "poses.json")
	if err := writeJSONFile(posesFile, track); err != nil {
		return nil, err
	}
	regions, _, err := parseRegionsBoxes(rawRegions)
	if err != nil {
		return nil, err
	}
	attachments, err := s.parseMotionAttachments(rawAtt)
	if err != nil {
		return nil, err
	}
	review, err := s.reviewMotionOrdered(asStr(render["first_frame"]), orderedPoses, regions, attachments, 16, 240)
	if err != nil {
		return nil, err
	}
	reviewFile := filepath.Join(root, "review.json")
	if err := writeJSONFile(reviewFile, review); err != nil {
		return nil, err
	}
	cellCenters := 0
	for _, x := range labels {
		if _, ok := x["cell"]; ok {
			cellCenters++
		}
	}
	// Preserve deterministic key ordering in poses.json/review.json output.
	_ = sort.Strings
	return map[string]any{
		"render":   render,
		"poses":    posesFile,
		"review":   reviewFile,
		"evidence": review["evidence"],
		"timeline": timelinePath,
		"samples":  len(frames),
		"coverage": map[string]any{
			"cell_centers": cellCenters,
			"combinations": len(rawCombs),
			"exhaustive":   false,
		},
	}, nil
}

func parseAutoRigRoleOverrides(args map[string]any) (map[string]autorig.Role, error) {
	raw, has, err := optStringMap(args, "role_overrides")
	if err != nil || !has || len(raw) == 0 {
		return nil, err
	}
	out := make(map[string]autorig.Role, len(raw))
	for k, v := range raw {
		role := autorig.Role(strings.TrimSpace(v))
		if !role.IsValid() {
			return nil, fmt.Errorf("Unknown autorig role %q for layer %q", v, k)
		}
		out[k] = role
	}
	return out, nil
}

func (s *Server) handleMeasureLayers(args map[string]any) (map[string]any, error) {
	psdPath, _, err := optString(args, "psd_path", "")
	if err != nil {
		return nil, err
	}
	project, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	alphaThreshold, _, err := optInt(args, "alpha_threshold", 8)
	if err != nil {
		return nil, err
	}
	if alphaThreshold < 0 || alphaThreshold > 255 {
		return nil, errors.New("alpha_threshold must be in [0, 255]")
	}
	roleOverrides, err := parseAutoRigRoleOverrides(args)
	if err != nil {
		return nil, err
	}
	if (psdPath == "" && project == "") || (psdPath != "" && project != "") {
		return nil, errors.New("Provide exactly one of psd_path or project")
	}

	opts := autorig.MeasureOptions{
		AlphaThreshold: uint8(alphaThreshold),
		RoleOverrides:  roleOverrides,
	}

	var report *autorig.MeasureReport
	sourceKind := "psd"
	if psdPath != "" {
		resolved, err := s.Workspace.Path(psdPath)
		if err != nil {
			return nil, err
		}
		report, err = pilot.MeasurePSD(resolved, opts)
		if err != nil {
			return nil, err
		}
	} else {
		sourceKind = "project"
		projPath, err := s.Workspace.Path(project)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(projPath)
		if err != nil {
			return nil, err
		}
		ctx := context.Background()
		var rev pilot.Revision
		if info.IsDir() {
			_, snaps, err := (workspace.Store{Dir: projPath}).ReadSnapshots(ctx, revision)
			if err != nil {
				return nil, err
			}
			rev = snaps[0].Revision
		} else {
			proj, err := pilot.Load(projPath)
			if err != nil {
				return nil, err
			}
			rev, err = proj.Find(revision)
			if err != nil {
				return nil, err
			}
		}
		inputs := make([]autorig.LayerInput, 0, len(rev.MotionParts))
		for i, part := range rev.MotionParts {
			if !part.ExportEnabled {
				continue
			}
			img, _, err := pilot.RenderMotionPartAtScale(ctx, rev, part.ID, 1)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, autorig.LayerInput{
				ID:      part.ID,
				Name:    part.Name,
				Image:   img,
				OffsetX: 0,
				OffsetY: 0,
				Opacity: 1.0,
				ZOrder:  i,
			})
		}
		if len(inputs) == 0 {
			return nil, errors.New("Project has no enabled motion parts to measure")
		}
		opts.CanvasWidth = rev.Width
		opts.CanvasHeight = rev.Height
		report, err = autorig.MeasureLayers(inputs, opts)
		if err != nil {
			return nil, err
		}
	}

	outDir, err := s.Workspace.Output("measure-layers")
	if err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "measure-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	// Marshal through JSON so nested structs render cleanly as map/slice primitives.
	raw, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	var reportMap map[string]any
	if err := json.Unmarshal(raw, &reportMap); err != nil {
		return nil, err
	}
	return mergeMaps(map[string]any{
		"source_kind":   sourceKind,
		"report":        reportPath,
		"layer_count":   len(report.Layers),
		"warning_count": len(report.Warnings),
	}, reportMap), nil
}

func (s *Server) handleAutoRigInochi(args map[string]any) (map[string]any, error) {
	psdPath, _, err := optString(args, "psd_path", "")
	if err != nil {
		return nil, err
	}
	project, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	enableARKit52, _, err := optBool(args, "enable_arkit52", false)
	if err != nil {
		return nil, err
	}
	enableVBridger, _, err := optBool(args, "enable_vbridger", false)
	if err != nil {
		return nil, err
	}
	enableSkeleton, _, err := optBool(args, "enable_skeleton", false)
	if err != nil {
		return nil, err
	}
	disablePhysics, _, err := optBool(args, "disable_physics", false)
	if err != nil {
		return nil, err
	}
	meshMode, _, err := optString(args, "mesh_mode", "")
	if err != nil {
		return nil, err
	}
	if meshMode != "" && meshMode != string(autorig.MeshModeGrid) {
		return nil, fmt.Errorf("Unsupported mesh_mode: %q (expected \"\" or \"grid\")", meshMode)
	}
	commit, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}
	roleOverrides, err := parseAutoRigRoleOverrides(args)
	if err != nil {
		return nil, err
	}
	if (psdPath == "" && project == "") || (psdPath != "" && project != "") {
		return nil, errors.New("Provide exactly one of psd_path or project")
	}

	rigOpts := autorig.RigOptions{
		MeshMode:       autorig.MeshMode(meshMode),
		DisablePhysics: disablePhysics,
		EnableARKit52:  enableARKit52,
		EnableVBridger: enableVBridger,
		EnableSkeleton: enableSkeleton,
		RoleOverrides:  roleOverrides,
	}

	outDir, err := s.Workspace.Output("auto-rig")
	if err != nil {
		return nil, err
	}

	if psdPath != "" {
		resolvedPSD, err := s.Workspace.Path(psdPath)
		if err != nil {
			return nil, err
		}
		outINP := filepath.Join(outDir, "model.inp")
		plan, report, err := pilot.AutoRigPSDToINP(resolvedPSD, outINP, rigOpts)
		if err != nil {
			return nil, err
		}
		planPath := filepath.Join(outDir, "rig-plan.json")
		if err := writeJSONFile(planPath, plan); err != nil {
			return nil, err
		}
		measurePath := filepath.Join(outDir, "measure-report.json")
		if err := writeJSONFile(measurePath, report); err != nil {
			return nil, err
		}
		inpBytes, err := os.ReadFile(outINP)
		if err != nil {
			return nil, err
		}
		verifyReport, err := inoverify.VerifyINPBytes(inpBytes)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":              "ok",
			"mode":                "psd_to_inp",
			"path":                outINP,
			"plan_path":           planPath,
			"measure_path":        measurePath,
			"canvas_width":        report.CanvasWidth,
			"canvas_height":       report.CanvasHeight,
			"part_count":          len(plan.Parts),
			"group_count":         len(plan.Groups),
			"parameter_count":     len(plan.Parameters),
			"pendulum_count":      len(plan.Pendulums),
			"skeleton_bone_count": len(plan.Skeleton),
			"warnings":            report.Warnings,
			"verify":              verifyReport,
		}, nil
	}

	// Open project mode: run AutoRigRevision + transactional set_inochi_rig.
	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	head, snaps, err := (workspace.Store{Dir: projPath}).ReadSnapshots(ctx, revision)
	if err != nil {
		return nil, err
	}
	snap := snaps[0]
	rev := snap.Revision

	rig, report, err := pilot.AutoRigRevision(&rev, rigOpts)
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "inochi-rig.json")
	if err := writeJSONFile(rigPath, rig); err != nil {
		return nil, err
	}
	measurePath := filepath.Join(outDir, "measure-report.json")
	if err := writeJSONFile(measurePath, report); err != nil {
		return nil, err
	}

	// Convert rig struct to generic map for handlePreviewEdit JSON payload.
	rigBytes, err := json.Marshal(rig)
	if err != nil {
		return nil, err
	}
	var rigMap map[string]any
	if err := json.Unmarshal(rigBytes, &rigMap); err != nil {
		return nil, err
	}

	proposal, err := s.handlePreviewEdit(map[string]any{
		"project": projPath,
		"request": map[string]any{
			"protocol_version":  "0.1",
			"project_id":        head.ProjectID,
			"request_id":        randomHex16(),
			"base_revision":     snap.Ref.Number,
			"allowed_write_ids": []string{workspace.RigMappingID},
			"ops": []map[string]any{
				{"op": "set_inochi_rig", "part_id": workspace.RigMappingID, "inochi_rig": rigMap},
			},
		},
	})
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":          "ok",
		"mode":            "project_auto_rig",
		"project":         projPath,
		"rig_path":        rigPath,
		"measure_path":    measurePath,
		"proposal_path":   proposal["proposal_path"],
		"committed":       false,
		"parameter_count": len(rig.Parameters),
		"group_count":     len(rig.Groups),
		"pendulum_count":  len(rig.Pendulums),
		"has_skeleton":    rig.Skeleton != nil,
		"warnings":        report.Warnings,
	}
	if commit {
		committed, err := s.handleCommit(map[string]any{
			"project":  projPath,
			"proposal": asStr(proposal["proposal_path"]),
		})
		if err != nil {
			return nil, err
		}
		resp["committed"] = true
		resp["commit"] = committed
	}
	return resp, nil
}
