package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/normalmap"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/pixelcompile"
	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/strokevfx"
	"dezirobroso/internal/workspace"
)

// =========================================================================
// 7. v0.4.20 2.5D Normal Map, Rig Transfer, Pixel Compiler, Mesh Opt & VFX (5 tools)
// =========================================================================

func (s *Server) readProjectRevision(projectPath, revision string) (workspace.Head, workspace.Snapshot, error) {
	ctx := context.Background()
	head, snaps, err := (workspace.Store{Dir: projectPath}).ReadSnapshots(ctx, revision)
	if err != nil {
		return workspace.Head{}, workspace.Snapshot{}, err
	}
	return head, snaps[0], nil
}

func (s *Server) loadRigForMCP(rigArg string, rev pilot.Revision) (*pilot.InochiRig, error) {
	if strings.TrimSpace(rigArg) != "" {
		rp, err := s.Workspace.Path(rigArg)
		if err != nil {
			return nil, err
		}
		f, err := os.Open(rp)
		if err != nil {
			return nil, err
		}
		rig, err := pilot.ReadInochiRig(f)
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
		return &rig, nil
	}
	if rev.Rig != nil {
		r := *rev.Rig
		return &r, nil
	}
	return nil, errors.New("No rig found on revision and no rig path supplied")
}

func (s *Server) previewAndOptionallyCommitRig(
	projPath string,
	head workspace.Head,
	snap workspace.Snapshot,
	rig *pilot.InochiRig,
	commit bool,
) (proposal map[string]any, committed map[string]any, err error) {
	rigBytes, err := json.Marshal(rig)
	if err != nil {
		return nil, nil, err
	}
	var rigMap map[string]any
	if err := json.Unmarshal(rigBytes, &rigMap); err != nil {
		return nil, nil, err
	}

	proposal, err = s.handlePreviewEdit(map[string]any{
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
		return nil, nil, err
	}
	if commit {
		committed, err = s.handleCommit(map[string]any{
			"project":  projPath,
			"proposal": asStr(proposal["proposal_path"]),
		})
		if err != nil {
			return proposal, nil, err
		}
	}
	return proposal, committed, nil
}

func writePNGArtifact(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := pilot.EncodePNG(&buf, img); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func sanitizeMCPFileStem(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "part"
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Tool 47: workbench_generate_normal_map
// ---------------------------------------------------------------------------

func (s *Server) handleGenerateNormalMap(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	profile, _, err := optString(args, "profile", "pillow")
	if err != nil {
		return nil, err
	}
	if !validateEnum(profile, "dome", "pillow", "bevel", "cylinder", "flat", "face_sdf") {
		return nil, fmt.Errorf("Unsupported normal map profile: %q", profile)
	}
	mode, _, err := optString(args, "mode", "composite")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "composite", "per_layer") {
		return nil, fmt.Errorf("Unsupported normal map mode: %q", mode)
	}
	faceMode, _, err := optString(args, "face_mode", "flat")
	if err != nil {
		return nil, err
	}
	if !validateEnum(faceMode, "flat", "sdf_shadow", "rim_only", "dome") {
		return nil, fmt.Errorf("Unsupported face_mode: %q", faceMode)
	}
	lightMode, _, err := optString(args, "light_mode", "anime")
	if err != nil {
		return nil, err
	}
	if !validateEnum(lightMode, "anime", "rim_only", "physical") {
		return nil, fmt.Errorf("Unsupported light_mode: %q", lightMode)
	}
	radius, _, err := optFloat(args, "radius", 0)
	if err != nil {
		return nil, err
	}
	strength, _, err := optFloat(args, "strength", 0)
	if err != nil {
		return nil, err
	}
	doubleShadowGuard, hasDoubleShadowGuard, err := optFloat(args, "double_shadow_guard", -1)
	if err != nil {
		return nil, err
	}
	if hasDoubleShadowGuard && (doubleShadowGuard < 0 || doubleShadowGuard > 1) {
		return nil, errors.New("double_shadow_guard must be in [0, 1]")
	}
	silhouetteWeight, hasSilhouetteWeight, err := optFloat(args, "silhouette_weight", -1)
	if err != nil {
		return nil, err
	}
	if hasSilhouetteWeight && (silhouetteWeight < 0 || silhouetteWeight > 1) {
		return nil, errors.New("silhouette_weight must be in [0, 1]")
	}
	localRelief, hasLocalRelief, err := optFloat(args, "local_relief", -1)
	if err != nil {
		return nil, err
	}
	if hasLocalRelief && (localRelief < 0 || localRelief > 1) {
		return nil, errors.New("local_relief must be in [0, 1]")
	}
	rimStrength, hasRimStrength, err := optFloat(args, "rim_strength", -1)
	if err != nil {
		return nil, err
	}
	if hasRimStrength && rimStrength < 0 {
		return nil, errors.New("rim_strength must be >= 0")
	}
	invertY, _, err := optBool(args, "invert_y", false)
	if err != nil {
		return nil, err
	}
	relight, _, err := optBool(args, "relight", false)
	if err != nil {
		return nil, err
	}
	celSteps, _, err := optInt(args, "cel_steps", 0)
	if err != nil {
		return nil, err
	}
	variant, hasVariant, err := optStringMap(args, "variant")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	includeHidden, _, err := optBool(args, "include_hidden", false)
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
	if hasVariant && len(variant) > 0 {
		rev, err = rev.ApplyVariants(pilot.VariantSelection(variant))
		if err != nil {
			return nil, err
		}
	}

	var rigPtr *pilot.InochiRig
	if strings.TrimSpace(rigArg) != "" {
		rigPtr, err = s.loadRigForMCP(rigArg, rev)
		if err != nil {
			return nil, err
		}
	} else if rev.Rig != nil {
		r := *rev.Rig
		rigPtr = &r
	}

	outDir, err := s.Workspace.Output("normal-map")
	if err != nil {
		return nil, err
	}

	ctx := context.Background()
	compOpts := normalmap.DefaultCompositeOptions()
	compOpts.Mode = normalmap.CompositeMode(mode)
	compOpts.FaceMode = normalmap.FaceMode(faceMode)
	if hasSilhouetteWeight {
		compOpts.SilhouetteWeight = silhouetteWeight
	}
	if hasLocalRelief {
		if localRelief == 0 {
			compOpts.LocalReliefStrength = -1
		} else {
			compOpts.LocalReliefStrength = localRelief
		}
	}
	compOpts.BaseOptions = normalmap.Options{
		Profile:  normalmap.Profile(profile),
		RadiusPx: radius,
		Strength: strength,
		InvertY:  invertY,
	}

	var lightCfg normalmap.LightConfig
	switch normalmap.LightMode(lightMode) {
	case normalmap.LightModeRimOnly:
		lightCfg = normalmap.LightConfig{Mode: normalmap.LightModeRimOnly}
	case normalmap.LightModePhysical:
		lightCfg = normalmap.LightConfig{
			Mode:        normalmap.LightModePhysical,
			RimStrength: 0.28,
			RimPower:    3.0,
		}
	default:
		lightCfg = normalmap.DefaultLightConfig()
	}
	lightCfg.CelSteps = celSteps
	if hasDoubleShadowGuard {
		lightCfg.DoubleShadowGuard = doubleShadowGuard
	}
	if hasRimStrength {
		lightCfg.RimStrength = rimStrength
	}

	revOpts := pilot.NormalMapRevisionOptions{
		Composite:     compOpts,
		Light:         lightCfg,
		IncludeHidden: includeHidden,
		Rig:           rigPtr,
	}

	nmRes, err := pilot.GenerateRevisionCompositeNormals(ctx, &rev, revOpts)
	if err != nil {
		return nil, err
	}
	partIDs := make([]string, 0, len(nmRes.PerPart))
	for id := range nmRes.PerPart {
		partIDs = append(partIDs, id)
	}
	sort.Strings(partIDs)

	partFiles := make(map[string]string, len(partIDs))
	for _, id := range partIDs {
		pngBytes, err := normalmap.EncodePNG(nmRes.PerPart[id].Normal)
		if err != nil {
			return nil, err
		}
		dst := filepath.Join(outDir, sanitizeMCPFileStem(id)+"_normal.png")
		if err := os.WriteFile(dst, pngBytes, 0o644); err != nil {
			return nil, err
		}
		partFiles[id] = dst
	}

	skipped := nmRes.SkippedHiddenParts
	if skipped == nil {
		skipped = []string{}
	}

	resp := map[string]any{
		"status":               "ok",
		"project":              projPath,
		"revision_id":          rev.ID,
		"profile":              profile,
		"mode":                 mode,
		"face_mode":            faceMode,
		"light_mode":           lightMode,
		"out_dir":              outDir,
		"part_count":           len(partFiles),
		"parts":                partFiles,
		"skipped_hidden_parts": skipped,
	}

	if relight {
		rlRes, err := pilot.RelightRevisionPreviewWithOptions(ctx, &rev, revOpts)
		if err != nil {
			return nil, err
		}
		relightPath := filepath.Join(outDir, "relight_preview.png")
		if err := writePNGArtifact(relightPath, rlRes.Image); err != nil {
			return nil, err
		}
		resp["relight_path"] = relightPath
		resp["cel_steps"] = celSteps
		resp["width"] = rlRes.Image.Bounds().Dx()
		resp["height"] = rlRes.Image.Bounds().Dy()
	}

	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 48: workbench_transfer_rig
// ---------------------------------------------------------------------------

func (s *Server) handleTransferRig(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	sourceProject, _, err := optString(args, "source_project", "")
	if err != nil {
		return nil, err
	}
	sourceRevID, _, err := optString(args, "source_revision", "")
	if err != nil {
		return nil, err
	}
	targetRevID, _, err := optString(args, "target_revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	method, _, err := optString(args, "method", rigtransfer.MethodHybrid)
	if err != nil {
		return nil, err
	}
	if !validateEnum(method, rigtransfer.MethodHybrid, rigtransfer.MethodMVC, rigtransfer.MethodRBF) {
		return nil, fmt.Errorf("Unsupported transfer method: %q", method)
	}
	cageSamples, _, err := optInt(args, "cage_samples", 48)
	if err != nil {
		return nil, err
	}
	preserveMag, _, err := optBool(args, "preserve_magnitude", false)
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

	dstProjPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	srcProjPath := dstProjPath
	if strings.TrimSpace(sourceProject) != "" {
		srcProjPath, err = s.Workspace.Path(sourceProject)
		if err != nil {
			return nil, err
		}
	}

	_, oldSnap, err := s.readProjectRevision(srcProjPath, sourceRevID)
	if err != nil {
		return nil, err
	}
	newHead, newSnap, err := s.readProjectRevision(dstProjPath, targetRevID)
	if err != nil {
		return nil, err
	}
	oldRev := oldSnap.Revision
	newRev := newSnap.Revision

	oldRig, err := s.loadRigForMCP(rigArg, oldRev)
	if err != nil {
		return nil, err
	}

	opts := rigtransfer.DefaultOptions()
	opts.Method = method
	opts.CageSamples = cageSamples
	opts.PreserveMagnitude = preserveMag
	opts.RepairFolds = repairFolds

	transferredRig, report, err := pilot.TransferRigToRevision(context.Background(), &oldRev, &newRev, oldRig, opts)
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("rig-transfer")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "transferred-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, transferredRig); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "transfer-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(dstProjPath, newHead, newSnap, transferredRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":          "ok",
		"project":         dstProjPath,
		"source_project":  srcProjPath,
		"source_revision": oldRev.ID,
		"target_revision": newRev.ID,
		"method":          method,
		"rig_path":        rigPath,
		"report_path":     reportPath,
		"proposal_path":   proposal["proposal_path"],
		"committed":       commit,
		"report":          report,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 49: workbench_compile_pixel
// ---------------------------------------------------------------------------

func (s *Server) handleCompilePixel(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	width, err := reqInt(args, "width")
	if err != nil {
		return nil, err
	}
	height, err := reqInt(args, "height")
	if err != nil {
		return nil, err
	}
	if width <= 0 || height <= 0 {
		return nil, errors.New("width and height must be positive")
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	maxColors, _, err := optInt(args, "max_colors", 16)
	if err != nil {
		return nil, err
	}
	cleanOutline, _, err := optBool(args, "clean_outline", true)
	if err != nil {
		return nil, err
	}
	removeOrphans, _, err := optBool(args, "remove_orphans", true)
	if err != nil {
		return nil, err
	}
	autoOutline, _, err := optBool(args, "auto_outline", false)
	if err != nil {
		return nil, err
	}
	dither, _, err := optFloat(args, "dither", 0)
	if err != nil {
		return nil, err
	}
	writeAseprite, _, err := optBool(args, "aseprite", true)
	if err != nil {
		return nil, err
	}
	frames, _, err := optInt(args, "frames", 1)
	if err != nil {
		return nil, err
	}
	actionName, _, err := optString(args, "action_name", "idle")
	if err != nil {
		return nil, err
	}
	durationMS, _, err := optInt(args, "duration_ms", 100)
	if err != nil {
		return nil, err
	}
	resPreset, _, err := optString(args, "res_preset", "")
	if err != nil {
		return nil, err
	}
	temporalStable, _, err := optBool(args, "temporal_stable", false)
	if err != nil {
		return nil, err
	}
	mergeDups, _, err := optBool(args, "merge_dups", false)
	if err != nil {
		return nil, err
	}
	footLayer, _, err := optString(args, "foot_layer", "")
	if err != nil {
		return nil, err
	}
	applyPatchesArg, _, err := optString(args, "apply_patches", "")
	if err != nil {
		return nil, err
	}

	var v2Opts *pixelcompile.V2Options
	if resPreset != "" || temporalStable || mergeDups || footLayer != "" || applyPatchesArg != "" {
		v2Opts = &pixelcompile.V2Options{
			Preset: pixelcompile.ResolutionPreset(strings.ToLower(strings.TrimSpace(resPreset))),
			Temporal: pixelcompile.TemporalOptions{
				AnchorSnapGrid:    temporalStable,
				SupportFootLayer:  footLayer,
				DeduplicateFrames: mergeDups,
			},
		}
		if temporalStable {
			v2Opts.Temporal.Hysteresis = 12.0
		}
		if strings.TrimSpace(applyPatchesArg) != "" {
			patchPath, err := s.Workspace.Path(applyPatchesArg)
			if err != nil {
				return nil, err
			}
			raw, err := os.ReadFile(patchPath)
			if err != nil {
				return nil, err
			}
			var ps pixelcompile.PixelPatchSet
			if err := json.Unmarshal(raw, &ps); err != nil {
				return nil, fmt.Errorf("parse patches JSON: %w", err)
			}
			v2Opts.ApplyPatches = &ps
		}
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

	var rigPtr *pilot.InochiRig
	if strings.TrimSpace(rigArg) != "" {
		rigPtr, err = s.loadRigForMCP(rigArg, rev)
		if err != nil {
			return nil, err
		}
	} else if rev.Rig != nil {
		r := *rev.Rig
		rigPtr = &r
	}

	outDir, err := s.Workspace.Output("pixel-compile")
	if err != nil {
		return nil, err
	}

	opts := pilot.PixelCompileOptions{
		Options: pixelcompile.Options{
			TargetWidth:    width,
			TargetHeight:   height,
			MaxColors:      maxColors,
			CleanOutline:   cleanOutline,
			RemoveOrphans:  removeOrphans,
			AutoOutline:    autoOutline,
			DitherStrength: dither,
		},
		Frames:          frames,
		ActionName:      actionName,
		FrameDurationMS: durationMS,
		WriteAseprite:   writeAseprite,
		UseBriefPalette: true,
		V2:              v2Opts,
	}

	res, err := pilot.CompileRevisionToPixelScene(context.Background(), &rev, rigPtr, outDir, opts)
	if err != nil {
		return nil, err
	}

	out := map[string]any{
		"status":             "ok",
		"project":            projPath,
		"revision_id":        rev.ID,
		"out_dir":            outDir,
		"scene_json_path":    res.SceneJSONPath,
		"aseprite_path":      res.AsepritePath,
		"width":              res.Width,
		"height":             res.Height,
		"frame_count":        res.FrameCount,
		"layer_names":        res.LayerNames,
		"unique_cel_count":   res.UniqueCelCount,
		"palette_size":       res.PaletteSize,
		"contact_violations": res.ContactViolations,
	}
	if res.Stability != nil {
		out["stability"] = res.Stability
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Tool 50: workbench_optimize_mesh
// ---------------------------------------------------------------------------

func (s *Server) handleOptimizeMesh(args map[string]any) (map[string]any, error) {
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "arap", "bleed") {
		return nil, fmt.Errorf("Unsupported optimize_mesh mode: %q (expected arap or bleed)", mode)
	}

	outDir, err := s.Workspace.Output("mesh-opt")
	if err != nil {
		return nil, err
	}

	if mode == "bleed" {
		inputArg, err := reqString(args, "input")
		if err != nil {
			return nil, err
		}
		inPath, err := s.Workspace.Path(inputArg)
		if err != nil {
			return nil, err
		}
		margin, _, err := optInt(args, "margin", 16)
		if err != nil {
			return nil, err
		}
		dirX, _, err := optFloat(args, "dir_x", 0)
		if err != nil {
			return nil, err
		}
		dirY, _, err := optFloat(args, "dir_y", 0)
		if err != nil {
			return nil, err
		}
		cone, _, err := optFloat(args, "cone", 90)
		if err != nil {
			return nil, err
		}
		expand, _, err := optBool(args, "expand", true)
		if err != nil {
			return nil, err
		}
		feather, _, err := optInt(args, "feather", 0)
		if err != nil {
			return nil, err
		}
		sampleDepth, _, err := optInt(args, "sample_depth", 3)
		if err != nil {
			return nil, err
		}

		bleedOpts := meshopt.BleedOptions{
			MarginPx:      margin,
			ConeAngleDeg:  cone,
			ExpandCanvas:  expand,
			FeatherEdgePx: feather,
			SampleDepthPx: sampleDepth,
		}
		if dirX != 0 || dirY != 0 {
			d := [2]float64{dirX, dirY}
			bleedOpts.Direction = &d
		}
		outPath := filepath.Join(outDir, "bleed.png")
		res, err := pilot.SynthesizePartBleedPNG(inPath, outPath, bleedOpts)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":                  "ok",
			"mode":                    "bleed",
			"input":                   inPath,
			"path":                    outPath,
			"width":                   res.Image.Bounds().Dx(),
			"height":                  res.Image.Bounds().Dy(),
			"offset_dx":               res.OffsetDX,
			"offset_dy":               res.OffsetDY,
			"added_pixels":            res.AddedPixels,
			"sampled_interior_pixels": res.SampledInteriorPixels,
		}, nil
	}

	// mode == "arap"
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
	maxStretch, _, err := optFloat(args, "max_stretch", 1.8)
	if err != nil {
		return nil, err
	}
	minAreaRatio, _, err := optFloat(args, "min_area_ratio", 0)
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

	healedRig, report, err := pilot.OptimizeRigARAP(&rev, rig, meshopt.HealOptions{
		MaxStretchRatio: maxStretch,
		MinAreaRatio:    minAreaRatio,
	})
	if err != nil {
		return nil, err
	}

	rigPath := filepath.Join(outDir, "healed-rig.json")
	if err := writeJSONFile(rigPath, healedRig); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "arap-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, healedRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":        "ok",
		"mode":          "arap",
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
// Tool 51: workbench_stroke_vfx
// ---------------------------------------------------------------------------

func (s *Server) handleStrokeVFX(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, "boil", "growth", "bake_boil") {
		return nil, fmt.Errorf("Unsupported stroke_vfx mode: %q (expected boil, growth or bake_boil)", mode)
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	frame, _, err := optInt(args, "frame", 0)
	if err != nil {
		return nil, err
	}
	amplitude, _, err := optFloat(args, "amplitude", 1.2)
	if err != nil {
		return nil, err
	}
	freq, _, err := optFloat(args, "freq", 0.06)
	if err != nil {
		return nil, err
	}
	hold, _, err := optInt(args, "hold", 2)
	if err != nil {
		return nil, err
	}
	cycle, _, err := optInt(args, "cycle", 3)
	if err != nil {
		return nil, err
	}
	seed, _, err := optInt(args, "seed", 1)
	if err != nil {
		return nil, err
	}
	progress, _, err := optFloat(args, "progress", 0.5)
	if err != nil {
		return nil, err
	}
	growthMode, _, err := optString(args, "growth_mode", strokevfx.GrowthModeCascade)
	if err != nil {
		return nil, err
	}
	if !validateEnum(growthMode, strokevfx.GrowthModeSequential, strokevfx.GrowthModeParallel, strokevfx.GrowthModeCascade) {
		return nil, fmt.Errorf("Unsupported growth_mode: %q", growthMode)
	}
	overlap, _, err := optFloat(args, "overlap", 0.35)
	if err != nil {
		return nil, err
	}
	ease, _, err := optString(args, "ease", strokevfx.EaseOut)
	if err != nil {
		return nil, err
	}
	if !validateEnum(ease, strokevfx.EaseLinear, strokevfx.EaseOut, strokevfx.EaseInOut) {
		return nil, fmt.Errorf("Unsupported ease: %q", ease)
	}
	layers, _, err := optStringSlice(args, "layers")
	if err != nil {
		return nil, err
	}
	parts, _, err := optStringSlice(args, "parts")
	if err != nil {
		return nil, err
	}
	scale, _, err := optInt(args, "scale", 1)
	if err != nil {
		return nil, err
	}
	if scale < 1 {
		scale = 1
	}
	rigArg, _, err := optString(args, "rig", "")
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

	outDir, err := s.Workspace.Output("stroke-vfx")
	if err != nil {
		return nil, err
	}

	boilOpts := strokevfx.BoilOptions{
		AmplitudePx:       amplitude,
		Frequency:         freq,
		HoldFrames:        hold,
		CycleFrames:       cycle,
		Seed:              uint64(seed),
		PreserveEndpoints: true,
	}

	ctx := context.Background()
	switch mode {
	case "boil":
		modRev, affected, err := pilot.ApplyLineBoilToRevision(&rev, frame, boilOpts, layers)
		if err != nil {
			return nil, err
		}
		img, err := pilot.RenderDrawingAtScale(ctx, *modRev, "", scale)
		if err != nil {
			return nil, err
		}
		outPath := filepath.Join(outDir, fmt.Sprintf("boil_f%03d.png", frame))
		if err := writePNGArtifact(outPath, img); err != nil {
			return nil, err
		}
		return map[string]any{
			"status":         "ok",
			"mode":           "boil",
			"project":        projPath,
			"revision_id":    rev.ID,
			"frame":          frame,
			"affected_paths": affected,
			"path":           outPath,
			"width":          img.Bounds().Dx(),
			"height":         img.Bounds().Dy(),
		}, nil

	case "growth":
		growthOpts := strokevfx.GrowthOptions{
			Mode:    growthMode,
			Overlap: overlap,
			Ease:    ease,
		}
		modRev, affected, err := pilot.ApplyStrokeGrowthToRevision(&rev, progress, growthOpts, layers)
		if err != nil {
			return nil, err
		}
		img, err := pilot.RenderDrawingAtScale(ctx, *modRev, "", scale)
		if err != nil {
			return nil, err
		}
		outPath := filepath.Join(outDir, "growth_preview.png")
		if err := writePNGArtifact(outPath, img); err != nil {
			return nil, err
		}
		return map[string]any{
			"status":         "ok",
			"mode":           "growth",
			"project":        projPath,
			"revision_id":    rev.ID,
			"progress":       progress,
			"growth_mode":    growthMode,
			"ease":           ease,
			"affected_paths": affected,
			"path":           outPath,
			"width":          img.Bounds().Dx(),
			"height":         img.Bounds().Dy(),
		}, nil

	default: // "bake_boil"
		rig, err := s.loadRigForMCP(rigArg, rev)
		if err != nil {
			return nil, err
		}
		bakedRig, report, err := pilot.BakeLineBoilIntoRig(&rev, rig, boilOpts, parts)
		if err != nil {
			return nil, err
		}
		rigPath := filepath.Join(outDir, "boiled-rig.json")
		if err := writeJSONFile(rigPath, bakedRig); err != nil {
			return nil, err
		}
		reportPath := filepath.Join(outDir, "boil-report.json")
		if err := writeJSONFile(reportPath, report); err != nil {
			return nil, err
		}
		proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, bakedRig, commit)
		if err != nil {
			return nil, err
		}
		resp := map[string]any{
			"status":        "ok",
			"mode":          "bake_boil",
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
}
