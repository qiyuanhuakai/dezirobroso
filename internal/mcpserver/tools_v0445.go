package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/cornersynth"
	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/partinpaint"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/rigmirror"
	"dezirobroso/internal/rigreview"
)

func loadPNGNRGBA(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode PNG %q: %w", path, err)
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba, nil
	}
	b := img.Bounds()
	dst := image.NewNRGBA(b)
	draw.Draw(dst, b, img, b.Min, draw.Src)
	return dst, nil
}

func savePNGNRGBA(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// ---------------------------------------------------------------------------
// Consolidated Core & Ref/Layer Prep Dispatchers
// ---------------------------------------------------------------------------

func (s *Server) handleInitConsolidated(args map[string]any) (map[string]any, error) {
	mode, _, err := optString(args, "mode", "")
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(mode, "reference_ink") {
		return s.handleInitReferenceInk(args)
	}
	return s.handleInit(args)
}

func (s *Server) handlePreviewEditConsolidated(args map[string]any) (map[string]any, error) {
	dryRun, _, err := optBool(args, "dry_run", false)
	if err != nil {
		return nil, err
	}
	if dryRun {
		return s.handlePlanEdit(args)
	}
	return s.handlePreviewEdit(args)
}

func (s *Server) handleRefAuditConsolidated(args map[string]any) (map[string]any, error) {
	mode, _, err := optString(args, "mode", "fast")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "fast":
		return s.handleRefAudit(args)
	case "likeness":
		return s.handleReviewLikeness(args)
	case "proposal":
		return s.handleDiagnoseReference(args)
	case "region":
		return s.handleDiagnoseRegion(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_ref_audit mode %q (expected fast|likeness|proposal|region)", mode)
	}
}

func (s *Server) handleORAConsolidated(args map[string]any) (map[string]any, error) {
	action, _, err := optString(args, "action", "inspect")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "", "inspect":
		return s.handleInspectORA(args)
	case "split":
		return s.handleSplitORALayer(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_ora action %q (expected inspect|split)", action)
	}
}

// ---------------------------------------------------------------------------
// Consolidated Inochi Core Dispatchers
// ---------------------------------------------------------------------------

func (s *Server) handleRenderInochiConsolidated(args map[string]any) (map[string]any, error) {
	postfx, hasPostFX, err := optBool(args, "postfx", false)
	if err != nil {
		return nil, err
	}
	_, hasZSort, err := optMap(args, "zsort_overrides")
	if err != nil {
		return nil, err
	}
	if (hasPostFX && postfx) || hasZSort {
		return s.handleRenderDZI6PostFX(args)
	}
	return s.handleRenderInochi(args)
}

func (s *Server) handleAutoRigInochiConsolidated(args map[string]any) (map[string]any, error) {
	tier, _, err := optString(args, "tier", "")
	if err != nil {
		return nil, err
	}
	normTier := strings.ToLower(strings.TrimSpace(tier))
	projArg, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	if normTier != "" && normTier != "standard" && strings.TrimSpace(projArg) != "" {
		revArg, _, err := optString(args, "revision", "")
		if err != nil {
			return nil, err
		}
		commitRig, _, err := optBool(args, "commit", true)
		if err != nil {
			return nil, err
		}
		projPath, err := s.Workspace.Path(projArg)
		if err != nil {
			return nil, err
		}
		head, snap, err := s.readProjectRevision(projPath, revArg)
		if err != nil {
			return nil, err
		}
		outRig, tierReport, err := pilot.AutoRigTiered(context.Background(), snap.Revision, pilot.TieredAutoRigOptions{
			Tier: normTier,
		})
		if err != nil {
			return nil, err
		}
		proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commitRig)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":          "ok",
			"mode":            "project_auto_rig_tiered",
			"project":         projPath,
			"revision_id":     snap.Revision.ID,
			"tier":            normTier,
			"tier_report":     tierReport,
			"parameter_count": len(outRig.Parameters),
			"pendulum_count":  len(outRig.Pendulums),
			"committed":       commitRig,
			"proposal":        proposal,
			"receipt":         committed,
		}, nil
	}
	return s.handleAutoRigInochi(args)
}

// ---------------------------------------------------------------------------
// Consolidated Live2D Compilers Dispatchers
// ---------------------------------------------------------------------------

func (s *Server) handleMeshTool(args map[string]any) (map[string]any, error) {
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ribbon":
		return s.handleGenerateRibbonMesh(args)
	case "adaptive":
		return s.handleAdaptiveRemesh(args)
	case "arap", "bleed":
		return s.handleOptimizeMesh(args)
	case "correspondent":
		return s.handleBuildCorrespondentMesh(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_mesh_tool mode %q (expected ribbon|adaptive|arap|bleed|correspondent)", mode)
	}
}

func (s *Server) handleTurnaroundConsolidated(args map[string]any) (map[string]any, error) {
	action, _, err := optString(args, "action", "compile")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "", "compile":
		return s.handleCompileTurnaround(args)
	case "side_guide":
		return s.handleGenerateSideGuide(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_compile_turnaround action %q (expected compile|side_guide)", action)
	}
}

func (s *Server) handleCompileShading(args map[string]any) (map[string]any, error) {
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "normal_map":
		sub := copyMap(args)
		if nm, ok := sub["normal_mode"]; ok {
			sub["mode"] = nm
		} else {
			sub["mode"] = "composite"
		}
		return s.handleGenerateNormalMap(sub)
	case "cast_shadow":
		return s.handleCompileCastShadows(args)
	case "fold_shading":
		return s.handleCompileFoldShading(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_compile_shading mode %q (expected normal_map|cast_shadow|fold_shading)", mode)
	}
}

func (s *Server) handleCompileRigPart(args map[string]any) (map[string]any, error) {
	partType, err := reqString(args, "part_type")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(partType)) {
	case "hand":
		return s.handleBuildHandRig(args)
	case "vbridger_mouth":
		return s.handleCompileVBridgerMouth(args)
	case "jelly_eye":
		return s.handleCompileJellyEye(args)
	case "joint_capsule":
		return s.handleSplitJointCapsule(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_compile_rig_part part_type %q (expected hand|vbridger_mouth|jelly_eye|joint_capsule)", partType)
	}
}

func (s *Server) handlePackOutfitsConsolidated(args map[string]any) (map[string]any, error) {
	mergeRaw, hasMerge, err := optMapSlice(args, "merge_inps")
	if err != nil {
		return nil, err
	}
	compactAtlas, _, err := optBool(args, "compact_atlas", false)
	if err != nil {
		return nil, err
	}
	outINPArg, _, err := optString(args, "out_inp", "")
	if err != nil {
		return nil, err
	}
	if hasMerge && len(mergeRaw) > 0 {
		if strings.TrimSpace(outINPArg) == "" {
			return nil, errors.New("merge_inps requires \"out_inp\"")
		}
		outINP, err := s.Workspace.Path(outINPArg)
		if err != nil {
			return nil, err
		}
		inputs := make([]outfitpacker.NamedINP, 0, len(mergeRaw))
		for i, item := range mergeRaw {
			name, _ := item["name"].(string)
			pathArg, _ := item["path"].(string)
			if strings.TrimSpace(pathArg) == "" {
				pathArg, _ = item["inp"].(string)
			}
			if strings.TrimSpace(name) == "" || strings.TrimSpace(pathArg) == "" {
				return nil, fmt.Errorf("merge_inps[%d] requires \"name\" and \"path\"", i)
			}
			p, err := s.Workspace.Path(pathArg)
			if err != nil {
				return nil, err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, outfitpacker.NamedINP{Name: strings.TrimSpace(name), Data: data})
		}
		def := outfitpacker.DefaultOptions()
		if sp, _, err := optString(args, "switch_param_name", def.SwitchParamName); err == nil {
			def.SwitchParamName = sp
		}
		if dd, _, err := optBool(args, "deduplicate_by_hash", def.DeduplicateByHash); err == nil {
			def.DeduplicateByHash = dd
		}
		report, err := pilot.MergeOutfitsINPFiles(inputs, outINP, def)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":  "ok",
			"out_inp": outINP,
			"report":  report,
		}, nil
	}
	if compactAtlas {
		inpArg, err := reqString(args, "inp")
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(outINPArg) == "" {
			return nil, errors.New("compact_atlas requires \"out_inp\"")
		}
		inPath, err := s.Workspace.Path(inpArg)
		if err != nil {
			return nil, err
		}
		outPath, err := s.Workspace.Path(outINPArg)
		if err != nil {
			return nil, err
		}
		maxSize, _, err := optInt(args, "atlas_size", 2048)
		if err != nil {
			return nil, err
		}
		padPx, _, err := optInt(args, "atlas_pad", 2)
		if err != nil {
			return nil, err
		}
		report, err := pilot.CompactINPAtlasesFile(inPath, outPath, outfitpacker.AtlasOptions{
			MaxAtlasSize: maxSize,
			PaddingPx:    padPx,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":  "ok",
			"out_inp": outPath,
			"atlas":   report,
		}, nil
	}
	return s.handlePackOutfits(args)
}

// ---------------------------------------------------------------------------
// New v0.4.45 Dedicated Handlers
// ---------------------------------------------------------------------------

func (s *Server) handlePartInpaint(args map[string]any) (map[string]any, error) {
	inputPNG, _, err := optString(args, "input_png", "")
	if err != nil {
		return nil, err
	}
	projArg, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	if (strings.TrimSpace(inputPNG) != "") == (strings.TrimSpace(projArg) != "") {
		return nil, errors.New("supply exactly one of \"input_png\" or \"project\"")
	}
	def := partinpaint.DefaultOptions()
	expandPx, _, err := optInt(args, "expand_px", def.ExpandPx)
	if err != nil {
		return nil, err
	}
	excludeDark, _, err := optBool(args, "exclude_dark", def.ExcludeDarkLineart)
	if err != nil {
		return nil, err
	}
	opts := def
	opts.ExpandPx = expandPx
	opts.ExcludeDarkLineart = excludeDark

	var res *partinpaint.InpaintResult
	if strings.TrimSpace(inputPNG) != "" {
		inPath, err := s.Workspace.Path(inputPNG)
		if err != nil {
			return nil, err
		}
		baseImg, err := loadPNGNRGBA(inPath)
		if err != nil {
			return nil, err
		}
		occArg, _, err := optString(args, "occluder_png", "")
		if err != nil {
			return nil, err
		}
		var occImg *image.NRGBA
		if strings.TrimSpace(occArg) != "" {
			occPath, err := s.Workspace.Path(occArg)
			if err != nil {
				return nil, err
			}
			occImg, err = loadPNGNRGBA(occPath)
			if err != nil {
				return nil, err
			}
		}
		res, err = partinpaint.InpaintOccluded(baseImg, occImg, opts)
		if err != nil {
			return nil, err
		}
	} else {
		partID, err := reqString(args, "part_id")
		if err != nil {
			return nil, err
		}
		occPartID, _, err := optString(args, "occluder_part_id", "")
		if err != nil {
			return nil, err
		}
		revArg, _, err := optString(args, "revision", "")
		if err != nil {
			return nil, err
		}
		projPath, err := s.Workspace.Path(projArg)
		if err != nil {
			return nil, err
		}
		_, snap, err := s.readProjectRevision(projPath, revArg)
		if err != nil {
			return nil, err
		}
		res, err = pilot.InpaintPartOnRevision(context.Background(), snap.Revision, pilot.PartInpaintRigOptions{
			PartID:         partID,
			OccluderPartID: occPartID,
			Inpaint:        opts,
		})
		if err != nil {
			return nil, err
		}
	}

	outDir, err := s.Workspace.Output("part-inpaint")
	if err != nil {
		return nil, err
	}
	outPath := filepath.Join(outDir, "inpainted.png")
	if outArg, _, err := optString(args, "out", ""); err == nil && strings.TrimSpace(outArg) != "" {
		outPath, err = s.Workspace.Path(outArg)
		if err != nil {
			return nil, err
		}
	}
	if err := savePNGNRGBA(outPath, res.Filled); err != nil {
		return nil, err
	}
	overlayPath := ""
	if res.Overlay != nil {
		overlayPath = filepath.Join(outDir, "overlay.png")
		if ovArg, _, err := optString(args, "out_overlay", ""); err == nil && strings.TrimSpace(ovArg) != "" {
			overlayPath, err = s.Workspace.Path(ovArg)
			if err != nil {
				return nil, err
			}
		}
		if err := savePNGNRGBA(overlayPath, res.Overlay); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"status":        "ok",
		"out":           outPath,
		"out_overlay":   overlayPath,
		"filled_pixels": res.FilledPixels,
		"expand_px":     res.ExpandPx,
		"bounds":        []int{res.Bounds.Min.X, res.Bounds.Min.Y, res.Bounds.Max.X, res.Bounds.Max.Y},
	}, nil
}

func (s *Server) handleRigMirror(args map[string]any) (map[string]any, error) {
	projArg, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revArg, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	def := rigmirror.DefaultOptions()
	dirStr, _, err := optString(args, "direction", string(def.Direction))
	if err != nil {
		return nil, err
	}
	detune, _, err := optFloat(args, "detune_ratio", def.DetuneRatio)
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commitRig, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(projArg)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revArg)
	if err != nil {
		return nil, err
	}
	rig, err := s.loadRigForMCP(rigArg, snap.Revision)
	if err != nil {
		return nil, err
	}
	outRig, report, err := pilot.MirrorRigSymmetry(context.Background(), snap.Revision, rig, pilot.RigMirrorOptions{
		Direction:       rigmirror.Direction(dirStr),
		DetuneRatio:     detune,
		MirrorDeforms:   true,
		MirrorChannels:  true,
		MirrorPendulums: true,
	})
	if err != nil {
		return nil, err
	}
	outRigPath := ""
	if strings.TrimSpace(outRigArg) != "" {
		outRigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
		if err := writeJSONFile(outRigPath, outRig); err != nil {
			return nil, err
		}
	}
	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commitRig)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"status":      "ok",
		"project":     projPath,
		"revision_id": snap.Revision.ID,
		"direction":   dirStr,
		"out_rig":     outRigPath,
		"committed":   commitRig,
		"proposal":    proposal,
		"receipt":     committed,
		"report":      report,
	}, nil
}

func (s *Server) handleCornerSynth(args map[string]any) (map[string]any, error) {
	projArg, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revArg, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	params, _, err := optStringSlice(args, "params")
	if err != nil {
		return nil, err
	}
	def := cornersynth.DefaultOptions()
	damping, _, err := optFloat(args, "damping", def.CornerDamping)
	if err != nil {
		return nil, err
	}
	preserve, _, err := optBool(args, "preserve_existing", def.PreserveExisting)
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commitRig, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(projArg)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revArg)
	if err != nil {
		return nil, err
	}
	rig, err := s.loadRigForMCP(rigArg, snap.Revision)
	if err != nil {
		return nil, err
	}
	sOpts := def
	sOpts.CornerDamping = damping
	sOpts.PreserveExisting = preserve

	outRig, report, err := pilot.SynthesizeRigCorners(context.Background(), snap.Revision, rig, pilot.CornerSynthRigOptions{
		Params: params,
		Synth:  sOpts,
	})
	if err != nil {
		return nil, err
	}
	outRigPath := ""
	if strings.TrimSpace(outRigArg) != "" {
		outRigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
		if err := writeJSONFile(outRigPath, outRig); err != nil {
			return nil, err
		}
	}
	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commitRig)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"status":      "ok",
		"project":     projPath,
		"revision_id": snap.Revision.ID,
		"out_rig":     outRigPath,
		"committed":   commitRig,
		"proposal":    proposal,
		"receipt":     committed,
		"report":      report,
	}, nil
}

// ---------------------------------------------------------------------------
// Consolidated Audit, Motion QA & Optional Profiles
// ---------------------------------------------------------------------------

func (s *Server) handleAuditRig(args map[string]any) (map[string]any, error) {
	checks, _, err := optStringSlice(args, "checks")
	if err != nil {
		return nil, err
	}
	if len(checks) == 0 {
		checks = []string{"structural"}
	}
	results := make(map[string]any, len(checks))
	for _, rawCheck := range checks {
		check := strings.ToLower(strings.TrimSpace(rawCheck))
		switch check {
		case "sdk":
			subArgs := copyMap(args)
			subArgs["sdk"] = true
			res, err := s.handleAuditInochiRig(subArgs)
			if err != nil {
				return nil, err
			}
			results["sdk"] = res
		case "structural":
			res, err := s.handleAuditInochiRig(args)
			if err != nil {
				return nil, err
			}
			results["structural"] = res
		case "verify":
			res, err := s.handleVerifyInochi(args)
			if err != nil {
				return nil, err
			}
			results["verify"] = res
		case "capture":
			res, err := s.handleCheckInochiCapture(args)
			if err != nil {
				return nil, err
			}
			results["capture"] = res
		case "transition":
			res, err := s.handleTransitionAudit(args)
			if err != nil {
				return nil, err
			}
			results["transition"] = res
		case "collision":
			res, err := s.handleAuditCollisions(args)
			if err != nil {
				return nil, err
			}
			results["collision"] = res
		case "tier":
			res, err := s.handleAuditCommercialTier(args)
			if err != nil {
				return nil, err
			}
			results["tier"] = res
		case "split_parity":
			beforeArg, err := reqString(args, "parity_before")
			if err != nil {
				return nil, err
			}
			afterArg, _, err := optString(args, "artifact", "")
			if err != nil {
				return nil, err
			}
			if afterArg == "" {
				afterArg, err = reqString(args, "after")
				if err != nil {
					return nil, err
				}
			}
			beforePath, err := s.Workspace.Path(beforeArg)
			if err != nil {
				return nil, err
			}
			afterPath, err := s.Workspace.Path(afterArg)
			if err != nil {
				return nil, err
			}
			rep, err := rigreview.AuditSplitParity(beforePath, afterPath, rigreview.SplitParityOptions{})
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["split_parity"] = m
			} else {
				results["split_parity"] = rep
			}
		case "combo_stress":
			artArg, err := reqString(args, "artifact")
			if err != nil {
				return nil, err
			}
			artPath, err := s.Workspace.Path(artArg)
			if err != nil {
				return nil, err
			}
			maxCombos, _, _ := optInt(args, "max_combos", 32)
			minArea, _, _ := optFloat(args, "min_area", 0.02)
			maxDisp, _, _ := optFloat(args, "max_disp", 180.0)
			rep, err := rigreview.AuditComboStress(artPath, rigreview.ComboStressOptions{
				MaxCombos:         maxCombos,
				MinAreaRatio:      minArea,
				MaxCombinedDispPx: maxDisp,
			})
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["combo_stress"] = m
			} else {
				results["combo_stress"] = rep
			}
		default:
			return nil, fmt.Errorf("unsupported workbench_audit_rig check %q", check)
		}
	}
	return map[string]any{
		"status":  "ok",
		"checks":  checks,
		"results": results,
	}, nil
}

func (s *Server) handleTestMotion(args map[string]any) (map[string]any, error) {
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "sweep":
		return s.handleSweepInochi(args)
	case "wind_tunnel":
		return s.handleRunWindTunnel(args)
	case "review_frames":
		return s.handleReviewMotion(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_test_motion mode %q (expected sweep|wind_tunnel|review_frames)", mode)
	}
}

func (s *Server) handlePaintingReplay(args map[string]any) (map[string]any, error) {
	action, err := reqString(args, "action")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "timeline":
		return s.handleReplayTimeline(args)
	case "frame":
		return s.handleReplayFrame(args)
	case "export":
		return s.handleReplayExport(args)
	case "soundtrack":
		return s.handleSoundtrack(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_painting_replay action %q (expected timeline|frame|export|soundtrack)", action)
	}
}

func (s *Server) handlePixelStudio(args map[string]any) (map[string]any, error) {
	action, err := reqString(args, "action")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "import":
		return s.handleImportPixel(args)
	case "edit":
		return s.handleEditPixel(args)
	case "replace_frame":
		return s.handleReplacePixelFrame(args)
	case "animation":
		return s.handlePixelAnimation(args)
	case "export":
		return s.handleExportPixel(args)
	case "compare":
		return s.handleComparePixelFrames(args)
	case "review":
		return s.handlePixelReview(args)
	case "compile":
		return s.handleCompilePixel(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_pixel_studio action %q (expected import|edit|replace_frame|animation|export|compare|review|compile)", action)
	}
}

func (s *Server) handlePetPackage(args map[string]any) (map[string]any, error) {
	action, err := reqString(args, "action")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "import_pet":
		return s.handleImportPet(args)
	case "edit_pet_rig":
		return s.handleEditPetRig(args)
	case "prepare_live_cloth":
		return s.handlePrepareLiveCloth(args)
	case "stroke_vfx":
		return s.handleStrokeVFX(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_pet_package action %q (expected import_pet|edit_pet_rig|prepare_live_cloth|stroke_vfx)", action)
	}
}

func copyMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}
