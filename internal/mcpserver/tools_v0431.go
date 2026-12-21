package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dezirobroso/internal/adaptmesh"
	"dezirobroso/internal/corrmesh"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/rigdoctor"
	"dezirobroso/internal/sideguide"
	"dezirobroso/internal/turnaround"
)

// =========================================================================
// 9. v0.4.31 Turnaround, Side Guide, Corrmesh, Adaptmesh, Rig Doctor & DZI6 PostFX (6 tools)
// =========================================================================

func parseHexRGB32MCP(raw string) ([3]float32, error) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(s) != 6 {
		return [3]float32{}, fmt.Errorf("invalid rim_color %q (expected #RRGGBB)", raw)
	}
	r, err := strconv.ParseUint(s[0:2], 16, 8)
	if err != nil {
		return [3]float32{}, fmt.Errorf("invalid rim_color %q: %w", raw, err)
	}
	g, err := strconv.ParseUint(s[2:4], 16, 8)
	if err != nil {
		return [3]float32{}, fmt.Errorf("invalid rim_color %q: %w", raw, err)
	}
	b, err := strconv.ParseUint(s[4:6], 16, 8)
	if err != nil {
		return [3]float32{}, fmt.Errorf("invalid rim_color %q: %w", raw, err)
	}
	return [3]float32{float32(r) / 255.0, float32(g) / 255.0, float32(b) / 255.0}, nil
}

// ---------------------------------------------------------------------------
// Tool 58: workbench_compile_turnaround
// ---------------------------------------------------------------------------

func (s *Server) handleCompileTurnaround(args map[string]any) (map[string]any, error) {
	frontProject, err := reqString(args, "front_project")
	if err != nil {
		return nil, err
	}
	frontRevision, _, err := optString(args, "front_revision", "")
	if err != nil {
		return nil, err
	}
	sideProject, hasSideProject, err := optString(args, "side_project", "")
	if err != nil {
		return nil, err
	}
	sideRevision, _, err := optString(args, "side_revision", "")
	if err != nil {
		return nil, err
	}
	frontRigArg, _, err := optString(args, "front_rig", "")
	if err != nil {
		return nil, err
	}
	sideRigArg, _, err := optString(args, "side_rig", "")
	if err != nil {
		return nil, err
	}
	handoffYaw, _, err := optFloat(args, "handoff_yaw_deg", turnaround.DefaultHandoffYawDeg)
	if err != nil {
		return nil, err
	}
	staggerSpread, _, err := optFloat(args, "stagger_spread_deg", turnaround.DefaultStaggerSpreadDeg)
	if err != nil {
		return nil, err
	}
	mirrorLeft, _, err := optBool(args, "mirror_right_for_left", true)
	if err != nil {
		return nil, err
	}
	alignAtHandoff, _, err := optBool(args, "align_at_handoff", true)
	if err != nil {
		return nil, err
	}
	arapRelax, _, err := optBool(args, "arap_relax", true)
	if err != nil {
		return nil, err
	}
	yawParamName, _, err := optString(args, "yaw_param_name", "Turnaround::Yaw")
	if err != nil {
		return nil, err
	}
	roleOverridesRaw, _, err := optStringMap(args, "role_overrides")
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	outINPArg, _, err := optString(args, "out_inp", "")
	if err != nil {
		return nil, err
	}
	writeINP, _, err := optBool(args, "write_inp", false)
	if err != nil {
		return nil, err
	}
	commit, _, err := optBool(args, "commit", false)
	if err != nil {
		return nil, err
	}

	frontProjPath, err := s.Workspace.Path(frontProject)
	if err != nil {
		return nil, err
	}
	frontHead, frontSnap, err := s.readProjectRevision(frontProjPath, frontRevision)
	if err != nil {
		return nil, err
	}
	frontRev := frontSnap.Revision
	var frontRig *pilot.InochiRig
	if strings.TrimSpace(frontRigArg) != "" || frontRev.Rig != nil {
		frontRig, err = s.loadRigForMCP(frontRigArg, frontRev)
		if err != nil {
			return nil, err
		}
	}

	var sideRevPtr *pilot.Revision
	var sideRig *pilot.InochiRig
	var sideProjPath, sideRevID string
	roleOverrides := expandRoleOverridesForRev(roleOverridesRaw, frontRev)
	if hasSideProject && strings.TrimSpace(sideProject) != "" {
		sideProjPath, err = s.Workspace.Path(sideProject)
		if err != nil {
			return nil, err
		}
		_, sideSnap, err := s.readProjectRevision(sideProjPath, sideRevision)
		if err != nil {
			return nil, err
		}
		sideRev := sideSnap.Revision
		sideRevID = sideRev.ID
		sideRevPtr = &sideRev
		if strings.TrimSpace(sideRigArg) != "" || sideRev.Rig != nil {
			sideRig, err = s.loadRigForMCP(sideRigArg, sideRev)
			if err != nil {
				return nil, err
			}
		}
		for k, v := range expandRoleOverridesForRev(roleOverridesRaw, sideRev) {
			if roleOverrides == nil {
				roleOverrides = make(map[string]string)
			}
			roleOverrides[k] = v
		}
	}

	opts := pilot.DefaultTurnaroundCompileOptions()
	opts.Turnaround.HandoffYawDeg = handoffYaw
	opts.Turnaround.StaggerSpreadDeg = staggerSpread
	opts.Turnaround.MirrorRightForLeft = mirrorLeft
	opts.Turnaround.AlignAtHandoff = alignAtHandoff
	opts.Turnaround.ARAPRelax = arapRelax
	opts.YawParamName = yawParamName
	opts.RoleOverrides = roleOverrides

	outDir, err := s.Workspace.Output("turnaround-compile")
	if err != nil {
		return nil, err
	}

	ctx := context.Background()
	var inpPath string
	var combined *pilot.InochiRig
	var report *turnaround.TurnaroundReport
	var plan *turnaround.TurnaroundPlan
	if writeINP || strings.TrimSpace(outINPArg) != "" {
		inpPath = filepath.Join(outDir, "turnaround.inp")
		if strings.TrimSpace(outINPArg) != "" {
			inpPath, err = s.Workspace.Path(outINPArg)
			if err != nil {
				return nil, err
			}
		}
		combined, report, err = pilot.WriteTurnaroundINP(ctx, inpPath, &frontRev, sideRevPtr, frontRig, sideRig, opts)
	} else {
		combined, report, plan, err = pilot.CompileTurnaroundRig(ctx, &frontRev, sideRevPtr, frontRig, sideRig, opts)
	}
	if err != nil {
		return nil, err
	}

	rigPath := filepath.Join(outDir, "turnaround-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, combined); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "turnaround-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":            "ok",
		"front_project":     frontProjPath,
		"front_revision_id": frontRev.ID,
		"rig_path":          rigPath,
		"report_path":       reportPath,
		"committed":         commit,
		"report":            report,
	}
	if sideProjPath != "" {
		resp["side_project"] = sideProjPath
		resp["side_revision_id"] = sideRevID
	}
	if inpPath != "" {
		resp["inp_path"] = inpPath
	}
	if plan != nil {
		resp["plan"] = plan
	}
	if commit {
		proposal, committed, err := s.previewAndOptionallyCommitRig(frontProjPath, frontHead, frontSnap, combined, true)
		if err != nil {
			return nil, err
		}
		resp["proposal_path"] = proposal["proposal_path"]
		if committed != nil {
			resp["commit"] = committed
		}
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 59: workbench_generate_side_guide
// ---------------------------------------------------------------------------

func (s *Server) handleGenerateSideGuide(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	facing, _, err := optString(args, "facing", string(sideguide.FacingRight))
	if err != nil {
		return nil, err
	}
	if !validateEnum(facing, string(sideguide.FacingRight), string(sideguide.FacingLeft)) {
		return nil, fmt.Errorf("Unsupported facing: %q (expected right or left)", facing)
	}
	roleOverridesRaw, _, err := optStringMap(args, "role_overrides")
	if err != nil {
		return nil, err
	}
	outPNGArg, _, err := optString(args, "out_png", "")
	if err != nil {
		return nil, err
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	_, snap, err := s.readProjectRevision(projPath, revision)
	if err != nil {
		return nil, err
	}
	rev := snap.Revision

	res, guideImg, err := pilot.GenerateSideGuideForRevision(context.Background(), &rev, sideguide.GuideInput{
		Facing:    sideguide.Facing(facing),
		PartRoles: expandRoleOverridesForRev(roleOverridesRaw, rev),
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("side-guide")
	if err != nil {
		return nil, err
	}
	pngPath := filepath.Join(outDir, "side-guide-"+facing+".png")
	if strings.TrimSpace(outPNGArg) != "" {
		pngPath, err = s.Workspace.Path(outPNGArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writePNGArtifact(pngPath, guideImg); err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(outDir, "side-guide-"+facing+".json")
	if strings.TrimSpace(outJSONArg) != "" {
		jsonPath, err = s.Workspace.Path(outJSONArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(jsonPath, res); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":      "ok",
		"project":     projPath,
		"revision_id": rev.ID,
		"facing":      res.Facing,
		"png_path":    pngPath,
		"json_path":   jsonPath,
		"guide":       res,
	}, nil
}

// ---------------------------------------------------------------------------
// Tool 60: workbench_build_correspondent_mesh
// ---------------------------------------------------------------------------

func (s *Server) handleBuildCorrespondentMesh(args map[string]any) (map[string]any, error) {
	srcProject, err := reqString(args, "src_project")
	if err != nil {
		return nil, err
	}
	srcRevision, _, err := optString(args, "src_revision", "")
	if err != nil {
		return nil, err
	}
	dstProject, err := reqString(args, "dst_project")
	if err != nil {
		return nil, err
	}
	dstRevision, _, err := optString(args, "dst_revision", "")
	if err != nil {
		return nil, err
	}
	srcPart, err := reqString(args, "src_part")
	if err != nil {
		return nil, err
	}
	dstPart, err := reqString(args, "dst_part")
	if err != nil {
		return nil, err
	}
	morphT, _, err := optFloat(args, "morph_t", 0.5)
	if err != nil {
		return nil, err
	}
	width, _, err := optInt(args, "width", 256)
	if err != nil {
		return nil, err
	}
	height, _, err := optInt(args, "height", 256)
	if err != nil {
		return nil, err
	}
	cageSamples, _, err := optInt(args, "cage_samples", 48)
	if err != nil {
		return nil, err
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}
	outPreviewArg, _, err := optString(args, "out_preview", "")
	if err != nil {
		return nil, err
	}

	srcProjPath, err := s.Workspace.Path(srcProject)
	if err != nil {
		return nil, err
	}
	dstProjPath, err := s.Workspace.Path(dstProject)
	if err != nil {
		return nil, err
	}
	_, srcSnap, err := s.readProjectRevision(srcProjPath, srcRevision)
	if err != nil {
		return nil, err
	}
	_, dstSnap, err := s.readProjectRevision(dstProjPath, dstRevision)
	if err != nil {
		return nil, err
	}
	srcRev := srcSnap.Revision
	dstRev := dstSnap.Revision

	pair, previewImg, err := pilot.BuildCorrespondentMeshForRevisions(
		context.Background(),
		&srcRev,
		&dstRev,
		srcPart,
		dstPart,
		corrmesh.Options{CageSamples: cageSamples},
		morphT,
		width,
		height,
	)
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("correspondent-mesh")
	if err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(outDir, "correspondent-mesh.json")
	if strings.TrimSpace(outJSONArg) != "" {
		jsonPath, err = s.Workspace.Path(outJSONArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(jsonPath, pair); err != nil {
		return nil, err
	}
	previewPath := filepath.Join(outDir, "morph-preview.png")
	if strings.TrimSpace(outPreviewArg) != "" {
		previewPath, err = s.Workspace.Path(outPreviewArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writePNGArtifact(previewPath, previewImg); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":                "ok",
		"src_project":           srcProjPath,
		"src_revision_id":       srcRev.ID,
		"dst_project":           dstProjPath,
		"dst_revision_id":       dstRev.ID,
		"src_part":              srcPart,
		"dst_part":              dstPart,
		"morph_t":               morphT,
		"vertices":              len(pair.SrcVerts),
		"triangles":             len(pair.Tris),
		"src_folds":             pair.SrcFolds,
		"dst_folds":             pair.DstFolds,
		"max_landmark_error_px": pair.MaxLandmarkErrorPx,
		"arap_energy":           pair.ARAPEnergy,
		"json_path":             jsonPath,
		"preview_path":          previewPath,
	}, nil
}

// ---------------------------------------------------------------------------
// Tool 61: workbench_adaptive_remesh
// ---------------------------------------------------------------------------

func (s *Server) handleAdaptiveRemesh(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	targetRatio, _, err := optFloat(args, "target_ratio", 0.65)
	if err != nil {
		return nil, err
	}
	minSpacing, _, err := optFloat(args, "min_spacing_px", 0)
	if err != nil {
		return nil, err
	}
	maxSpacing, _, err := optFloat(args, "max_spacing_px", 0)
	if err != nil {
		return nil, err
	}
	hotspotPct, _, err := optFloat(args, "hotspot_percentile", 0.75)
	if err != nil {
		return nil, err
	}
	parts, _, err := optStringSlice(args, "parts")
	if err != nil {
		return nil, err
	}
	repairFolds, _, err := optBool(args, "repair_folds", true)
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commit, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revision)
	if err != nil {
		return nil, err
	}
	rev := snap.Revision
	rig, err := s.loadRigForMCP(rigArg, rev)
	if err != nil {
		return nil, err
	}

	opts := adaptmesh.DefaultOptions()
	opts.TargetRatio = targetRatio
	opts.MinSpacingPx = minSpacing
	opts.MaxSpacingPx = maxSpacing
	opts.HotspotPercentile = hotspotPct
	opts.RepairFolds = repairFolds

	outRig, report, err := pilot.AdaptiveRemeshRig(context.Background(), &rev, rig, opts, parts)
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("adaptive-remesh")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "remeshed-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "remesh-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":        "ok",
		"project":       projPath,
		"revision_id":   rev.ID,
		"rig_path":      rigPath,
		"report_path":   reportPath,
		"proposal_path": proposal["proposal_path"],
		"committed":     commit,
		"report":        report,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 62: workbench_rig_doctor
// ---------------------------------------------------------------------------

func (s *Server) handleRigDoctor(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	fix, _, err := optBool(args, "fix", true)
	if err != nil {
		return nil, err
	}
	healARAP, _, err := optBool(args, "heal_arap", true)
	if err != nil {
		return nil, err
	}
	clampCollisions, _, err := optBool(args, "clamp_collisions", true)
	if err != nil {
		return nil, err
	}
	synthesizeBleed, _, err := optBool(args, "synthesize_bleed", false)
	if err != nil {
		return nil, err
	}
	bleedMargin, _, err := optInt(args, "bleed_margin_px", 8)
	if err != nil {
		return nil, err
	}
	fixGhosting, _, err := optBool(args, "fix_ghosting", true)
	if err != nil {
		return nil, err
	}
	maxStretch, _, err := optFloat(args, "max_stretch", 2.2)
	if err != nil {
		return nil, err
	}
	minAreaRatio, _, err := optFloat(args, "min_area_ratio", 0.05)
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commit, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revision)
	if err != nil {
		return nil, err
	}
	rev := snap.Revision
	rig, err := s.loadRigForMCP(rigArg, rev)
	if err != nil {
		return nil, err
	}

	opts := rigdoctor.DefaultDoctorOptions()
	opts.Fix = fix
	opts.HealARAP = healARAP
	opts.ClampCollisions = clampCollisions
	opts.SynthesizeBleed = synthesizeBleed
	opts.BleedMarginPx = bleedMargin
	opts.FixGhosting = fixGhosting
	opts.MaxStretchRatio = maxStretch
	opts.MinAreaRatio = minAreaRatio

	outRig, report, err := pilot.RunRigDoctorOnRevision(context.Background(), &rev, rig, opts)
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("rig-doctor")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "repaired-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "doctor-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":        "ok",
		"project":       projPath,
		"revision_id":   rev.ID,
		"rig_path":      rigPath,
		"report_path":   reportPath,
		"proposal_path": proposal["proposal_path"],
		"committed":     commit,
		"report":        report,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 63: workbench_render_dzi6_postfx
// ---------------------------------------------------------------------------

func (s *Server) handleRenderDZI6PostFX(args map[string]any) (map[string]any, error) {
	artifact, err := reqString(args, "artifact")
	if err != nil {
		return nil, err
	}
	width, _, err := optInt(args, "width", 512)
	if err != nil {
		return nil, err
	}
	height, _, err := optInt(args, "height", 512)
	if err != nil {
		return nil, err
	}
	if width < 1 || height < 1 || width > 4096 || height > 4096 {
		return nil, fmt.Errorf("width and height must be in [1, 4096]")
	}
	zoom, _, err := optFloat(args, "zoom", 1.0)
	if err != nil {
		return nil, err
	}
	fit, _, err := optBool(args, "fit", true)
	if err != nil {
		return nil, err
	}
	rimStrength, _, err := optFloat(args, "rim_strength", 0)
	if err != nil {
		return nil, err
	}
	rimWidth, _, err := optFloat(args, "rim_width_px", 2.0)
	if err != nil {
		return nil, err
	}
	lightX, _, err := optFloat(args, "light_x", 0.7071)
	if err != nil {
		return nil, err
	}
	lightY, _, err := optFloat(args, "light_y", -0.7071)
	if err != nil {
		return nil, err
	}
	rimColorHex, _, err := optString(args, "rim_color", "#FFF5E6")
	if err != nil {
		return nil, err
	}
	bloomStrength, _, err := optFloat(args, "bloom_strength", 0)
	if err != nil {
		return nil, err
	}
	bloomThreshold, _, err := optFloat(args, "bloom_threshold", 0.92)
	if err != nil {
		return nil, err
	}
	bloomRadius, _, err := optFloat(args, "bloom_radius_px", 4.0)
	if err != nil {
		return nil, err
	}
	fxaaStrength, _, err := optFloat(args, "fxaa_strength", 0)
	if err != nil {
		return nil, err
	}
	zsortMap, hasZSort, err := optMap(args, "zsort_overrides")
	if err != nil {
		return nil, err
	}
	outPNGArg, _, err := optString(args, "out_png", "")
	if err != nil {
		return nil, err
	}

	rimRGB, err := parseHexRGB32MCP(rimColorHex)
	if err != nil {
		return nil, err
	}
	var nodeOverrides []inochi.NodeOverride
	if hasZSort {
		for k, v := range zsortMap {
			uuid64, err := strconv.ParseUint(strings.TrimSpace(k), 10, 32)
			if err != nil {
				return nil, fmt.Errorf("invalid zsort_overrides node UUID %q: %w", k, err)
			}
			f, ok := asFloat(v)
			if !ok {
				return nil, fmt.Errorf("zsort_overrides[%q] must be a number", k)
			}
			nodeOverrides = append(nodeOverrides, inochi.NodeOverride{
				UUID:  uint32(uuid64),
				Mask:  inochi.NodeMaskZSort,
				ZSort: float32(f),
			})
		}
	}

	modelPath, err := s.Workspace.Path(artifact)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(modelPath)
	if err != nil {
		return nil, err
	}
	model, err := inochi.Decode(data)
	if err != nil {
		return nil, err
	}

	ctx := context.Background()
	renderer, err := inochi.Start(ctx, model)
	if err != nil {
		return nil, err
	}
	defer renderer.Close()

	ls := inochi.SyncLightState([2]float32{float32(lightX), float32(lightY)}, rimRGB, float32(rimStrength))
	fx := ls.PostFX
	fx.RimWidthPx = float32(rimWidth)
	fx.BloomThreshold = float32(bloomThreshold)
	fx.BloomStrength = float32(bloomStrength)
	fx.BloomRadiusPx = float32(bloomRadius)
	fx.FXAAStrength = float32(fxaaStrength)

	img, err := renderer.RenderWithDZI6(
		ctx,
		inochi.Frame{
			Width:     width,
			Height:    height,
			Zoom:      float32(zoom),
			Fit:       fit,
			Reset:     true,
			NoPhysics: true,
		},
		nil,
		nodeOverrides,
		&fx,
	)
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("dzi6-postfx")
	if err != nil {
		return nil, err
	}
	pngPath := filepath.Join(outDir, "render-postfx.png")
	if strings.TrimSpace(outPNGArg) != "" {
		pngPath, err = s.Workspace.Path(outPNGArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writePNGArtifact(pngPath, img); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":           "ok",
		"artifact":         modelPath,
		"png_path":         pngPath,
		"backend":          string(renderer.Backend()),
		"protocol_version": renderer.ProtocolVersion,
		"width":            width,
		"height":           height,
		"zsort_overrides":  len(nodeOverrides),
		"post_fx":          fx,
		"light_state":      ls,
	}, nil
}
