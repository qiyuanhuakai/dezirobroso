package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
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
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/strokevfx"
	"dezirobroso/internal/workspace"
)

func loadProjectOrPlanRevision(
	ctx context.Context,
	projectPath, revID string,
) (rev pilot.Revision, head workspace.Head, snap workspace.Snapshot, isDir bool, err error) {
	info, err := os.Stat(projectPath)
	if err != nil {
		return pilot.Revision{}, workspace.Head{}, workspace.Snapshot{}, false, err
	}
	if info.IsDir() {
		store := workspace.Store{Dir: projectPath}
		var snaps []workspace.Snapshot
		head, snaps, err = store.ReadSnapshots(ctx, revID)
		if err != nil {
			return pilot.Revision{}, workspace.Head{}, workspace.Snapshot{}, true, err
		}
		snap = snaps[0]
		return snap.Revision, head, snap, true, nil
	}
	proj, err := pilot.Load(projectPath)
	if err != nil {
		return pilot.Revision{}, workspace.Head{}, workspace.Snapshot{}, false, err
	}
	rev, err = proj.Find(revID)
	if err != nil {
		return pilot.Revision{}, workspace.Head{}, workspace.Snapshot{}, false, fmt.Errorf("E_REVISION: %w", err)
	}
	return rev, workspace.Head{}, workspace.Snapshot{}, false, nil
}

func loadRigOrFromRev(rigPath string, rev pilot.Revision) (*pilot.InochiRig, error) {
	if strings.TrimSpace(rigPath) != "" {
		f, err := os.Open(rigPath)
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
	return nil, errors.New("E_INOCHI_RIG: no rig found on revision and no -rig file supplied")
}

func writeRigJSONFile(path string, rig *pilot.InochiRig) error {
	raw, err := json.MarshalIndent(rig, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func writePNGImageFile(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := pilot.EncodePNG(&buf, img); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func applyRigToWorkspace(
	ctx context.Context,
	projectDir string,
	head workspace.Head,
	snap workspace.Snapshot,
	rig *pilot.InochiRig,
) (*workspace.Receipt, error) {
	store := workspace.Store{Dir: projectDir}
	req := workspace.Request{
		ProtocolVersion: "0.1",
		RequestID:       autoRigRequestID(),
		ProjectID:       head.ProjectID,
		BaseRevision:    snap.Ref.Number,
		AllowedWriteIDs: []string{workspace.RigMappingID},
		Ops: []workspace.EditOperation{{
			Op:     "set_inochi_rig",
			PartID: workspace.RigMappingID,
			Rig:    rig,
		}},
	}
	proposal, err := store.Preview(ctx, req)
	if err != nil {
		return nil, err
	}
	receipt, _, err := store.Commit(ctx, proposal)
	if err != nil {
		return nil, err
	}
	return &receipt, nil
}

func parseCSVList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func sanitizePartFilename(id string) string {
	var b strings.Builder
	for _, r := range id {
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
// 1. normal-map
// ---------------------------------------------------------------------------

func runNormalMap(args []string) error {
	fs := flag.NewFlagSet("normal-map", flag.ContinueOnError)
	var projectPath, revID, profile, mode, faceMode, lightMode, variantSpec, rigPath, outPath string
	var radius, strength, doubleShadowGuard, silhouetteWeight, localRelief, rimStrength float64
	var invertY, relight, includeHidden bool
	var celSteps int

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&profile, "profile", "pillow", "2.5D profile: dome, pillow, bevel, cylinder, flat or face_sdf")
	fs.Float64Var(&radius, "radius", 0, "max SDF ramp radius in pixels (0 = auto)")
	fs.Float64Var(&strength, "strength", 0, "normal map XY slope strength multiplier (0 = engine default 0.55)")
	fs.BoolVar(&invertY, "invert-y", false, "invert green channel for DirectX (+Y down)")
	fs.StringVar(&mode, "mode", "composite", "normal synthesis mode: composite or per_layer")
	fs.StringVar(&faceMode, "face-mode", "flat", "anime face NPR mode: flat, sdf_shadow, rim_only or dome")
	fs.StringVar(&lightMode, "light-mode", "anime", "relighting model: anime, rim_only or physical")
	fs.Float64Var(&doubleShadowGuard, "double-shadow-guard", -1, "anime double-shadow luminance guard in [0, 1] (-1 = mode default 0.75)")
	fs.Float64Var(&silhouetteWeight, "silhouette-weight", -1, "unified silhouette normal blend weight in [0, 1] (-1 = default 0.72)")
	fs.Float64Var(&localRelief, "local-relief", -1, "seam-attenuated local depth relief in [0, 1] (-1 = default 0.35)")
	fs.Float64Var(&rimStrength, "rim-strength", -1, "silhouette rim light intensity (-1 = default 0.28)")
	fs.BoolVar(&relight, "relight", false, "render a 2.5D anime/cel/rim-light relit preview PNG")
	fs.IntVar(&celSteps, "cel-steps", 0, "quantized cel shading steps when -relight is set (0 = smooth)")
	fs.StringVar(&variantSpec, "variant", "", "comma-separated swap variants as GROUP=NAME,...")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default uses saved project inochi-rig)")
	fs.BoolVar(&includeHidden, "include-hidden", false, "include hidden, alternate, and resting-off swap parts")
	fs.StringVar(&outPath, "out", "", "output directory (normal maps) or PNG file (-relight)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: normal-map -project DIR_OR_PLAN [-rev ID] [-profile dome|pillow|bevel|cylinder|flat|face_sdf] [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-light-mode anime|rim_only|physical] [-radius N] [-strength F] [-double-shadow-guard F] [-silhouette-weight F] [-local-relief F] [-rim-strength F] [-variant GROUP=NAME,...] [-rig FILE.json] [-include-hidden] [-relight] [-cel-steps N] -out DIR_OR_PNG")
	}
	if strings.TrimSpace(projectPath) == "" || strings.TrimSpace(outPath) == "" {
		return errors.New("E_SCHEMA: normal-map requires -project and -out")
	}
	switch normalmap.Profile(profile) {
	case normalmap.ProfileDome, normalmap.ProfilePillow, normalmap.ProfileBevel, normalmap.ProfileCylinder, normalmap.ProfileFlat, normalmap.ProfileFaceSDF:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported normal-map -profile %q", profile)
	}
	switch normalmap.CompositeMode(mode) {
	case normalmap.CompositeModeUnified, normalmap.CompositeModePerLayer:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported normal-map -mode %q (expected composite or per_layer)", mode)
	}
	switch normalmap.FaceMode(faceMode) {
	case normalmap.FaceModeFlat, normalmap.FaceModeSDFShadow, normalmap.FaceModeRimOnly, normalmap.FaceModeDome:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported normal-map -face-mode %q (expected flat, sdf_shadow, rim_only or dome)", faceMode)
	}
	switch normalmap.LightMode(lightMode) {
	case normalmap.LightModeAnime, normalmap.LightModeRimOnly, normalmap.LightModePhysical:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported normal-map -light-mode %q (expected anime, rim_only or physical)", lightMode)
	}
	if doubleShadowGuard != -1 && (doubleShadowGuard < 0 || doubleShadowGuard > 1) {
		return errors.New("E_SCHEMA: -double-shadow-guard must be in [0, 1]")
	}
	if silhouetteWeight != -1 && (silhouetteWeight < 0 || silhouetteWeight > 1) {
		return errors.New("E_SCHEMA: -silhouette-weight must be in [0, 1]")
	}
	if localRelief != -1 && (localRelief < 0 || localRelief > 1) {
		return errors.New("E_SCHEMA: -local-relief must be in [0, 1]")
	}
	if rimStrength != -1 && rimStrength < 0 {
		return errors.New("E_SCHEMA: -rim-strength must be >= 0")
	}

	ctx := context.Background()
	rev, _, _, _, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(variantSpec) != "" {
		sel, err := pilot.ParseVariantSelection(variantSpec)
		if err != nil {
			return err
		}
		rev, err = rev.ApplyVariants(sel)
		if err != nil {
			return err
		}
	}
	var rigPtr *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" {
		rigPtr, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	} else if rev.Rig != nil {
		r := *rev.Rig
		rigPtr = &r
	}

	compOpts := normalmap.DefaultCompositeOptions()
	compOpts.Mode = normalmap.CompositeMode(mode)
	compOpts.FaceMode = normalmap.FaceMode(faceMode)
	if silhouetteWeight >= 0 {
		compOpts.SilhouetteWeight = silhouetteWeight
	}
	if localRelief >= 0 {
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
	if doubleShadowGuard >= 0 {
		lightCfg.DoubleShadowGuard = doubleShadowGuard
	}
	if rimStrength >= 0 {
		lightCfg.RimStrength = rimStrength
	}

	revOpts := pilot.NormalMapRevisionOptions{
		Composite:     compOpts,
		Light:         lightCfg,
		IncludeHidden: includeHidden,
		Rig:           rigPtr,
	}

	if relight {
		rlRes, err := pilot.RelightRevisionPreviewWithOptions(ctx, &rev, revOpts)
		if err != nil {
			return err
		}
		if err := writePNGImageFile(outPath, rlRes.Image); err != nil {
			return err
		}
		return printJSON(struct {
			Status             string   `json:"status"`
			Action             string   `json:"action"`
			Relight            bool     `json:"relight"`
			Mode               string   `json:"mode"`
			FaceMode           string   `json:"face_mode"`
			LightMode          string   `json:"light_mode"`
			Project            string   `json:"project"`
			RevisionID         string   `json:"revision_id"`
			Profile            string   `json:"profile"`
			CelSteps           int      `json:"cel_steps"`
			Out                string   `json:"out"`
			Width              int      `json:"width"`
			Height             int      `json:"height"`
			SkippedHiddenParts []string `json:"skipped_hidden_parts"`
		}{
			Status:             "ok",
			Action:             "relight",
			Relight:            true,
			Mode:               mode,
			FaceMode:           faceMode,
			LightMode:          lightMode,
			Project:            projectPath,
			RevisionID:         rev.ID,
			Profile:            profile,
			CelSteps:           celSteps,
			Out:                outPath,
			Width:              rlRes.Image.Bounds().Dx(),
			Height:             rlRes.Image.Bounds().Dy(),
			SkippedHiddenParts: nonNilStrings(rlRes.SkippedHiddenParts),
		})
	}

	nmRes, err := pilot.GenerateRevisionCompositeNormals(ctx, &rev, revOpts)
	if err != nil {
		return err
	}
	partIDs := make([]string, 0, len(nmRes.PerPart))
	for id := range nmRes.PerPart {
		partIDs = append(partIDs, id)
	}
	sort.Strings(partIDs)

	written := make(map[string]string, len(partIDs))
	singlePNG := strings.EqualFold(filepath.Ext(outPath), ".png") && len(partIDs) == 1
	if !singlePNG {
		if err := os.MkdirAll(outPath, 0o755); err != nil {
			return err
		}
	}
	for _, id := range partIDs {
		res := nmRes.PerPart[id]
		pngBytes, err := normalmap.EncodePNG(res.Normal)
		if err != nil {
			return err
		}
		dstFile := outPath
		if !singlePNG {
			dstFile = filepath.Join(outPath, sanitizePartFilename(id)+"_normal.png")
		} else if err := os.MkdirAll(filepath.Dir(dstFile), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dstFile, pngBytes, 0o644); err != nil {
			return err
		}
		written[id] = dstFile
	}

	return printJSON(struct {
		Status             string            `json:"status"`
		Action             string            `json:"action"`
		Mode               string            `json:"mode"`
		FaceMode           string            `json:"face_mode"`
		LightMode          string            `json:"light_mode"`
		Project            string            `json:"project"`
		RevisionID         string            `json:"revision_id"`
		Profile            string            `json:"profile"`
		Out                string            `json:"out"`
		PartCount          int               `json:"part_count"`
		Parts              map[string]string `json:"parts"`
		SkippedHiddenParts []string          `json:"skipped_hidden_parts"`
	}{
		Status:             "ok",
		Action:             "normal_map",
		Mode:               mode,
		FaceMode:           faceMode,
		LightMode:          lightMode,
		Project:            projectPath,
		RevisionID:         rev.ID,
		Profile:            profile,
		Out:                outPath,
		PartCount:          len(written),
		Parts:              written,
		SkippedHiddenParts: nonNilStrings(nmRes.SkippedHiddenParts),
	})
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// ---------------------------------------------------------------------------
// 2. transfer-rig
// ---------------------------------------------------------------------------

func runTransferRig(args []string) error {
	fs := flag.NewFlagSet("transfer-rig", flag.ContinueOnError)
	var oldPath, oldRevID, newPath, newRevID, rigPath, method, outRigPath string
	var cageSamples int
	var preserveMag, repairFolds, applyRig bool

	fs.StringVar(&oldPath, "old", "", "source project directory or plan JSON")
	fs.StringVar(&oldRevID, "old-rev", "", "source revision ID (default current)")
	fs.StringVar(&newPath, "new", "", "target project directory or plan JSON")
	fs.StringVar(&newRevID, "new-rev", "", "target revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional source InochiRig JSON file (default from -old revision)")
	fs.StringVar(&method, "method", rigtransfer.MethodHybrid, "warp method: hybrid, mvc or rbf")
	fs.IntVar(&cageSamples, "cage-samples", 48, "uniformly resampled boundary cage vertices")
	fs.BoolVar(&preserveMag, "preserve-magnitude", false, "preserve source delta pixel magnitude instead of local Jacobian scaling")
	fs.BoolVar(&repairFolds, "repair-folds", true, "repair inverted or collapsed triangles after transfer")
	fs.StringVar(&outRigPath, "out-rig", "", "output transferred InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit transferred rig to -new directory project via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: transfer-rig -old DIR_OR_PLAN [-old-rev ID] -new DIR_OR_PLAN [-new-rev ID] [-rig FILE.json] [-method hybrid|mvc|rbf] [-repair-folds=true] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(oldPath) == "" || strings.TrimSpace(newPath) == "" {
		return errors.New("E_SCHEMA: transfer-rig requires -old and -new")
	}

	ctx := context.Background()
	oldRev, _, _, _, err := loadProjectOrPlanRevision(ctx, oldPath, oldRevID)
	if err != nil {
		return err
	}
	newRev, newHead, newSnap, newIsDir, err := loadProjectOrPlanRevision(ctx, newPath, newRevID)
	if err != nil {
		return err
	}
	if applyRig && !newIsDir {
		return errors.New("E_SCHEMA: -apply requires -new to be a directory workspace project")
	}

	oldRig, err := loadRigOrFromRev(rigPath, oldRev)
	if err != nil {
		return err
	}

	opts := rigtransfer.DefaultOptions()
	opts.Method = method
	opts.CageSamples = cageSamples
	opts.PreserveMagnitude = preserveMag
	opts.RepairFolds = repairFolds

	transferredRig, report, err := pilot.TransferRigToRevision(ctx, &oldRev, &newRev, oldRig, opts)
	if err != nil {
		return err
	}

	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, transferredRig); err != nil {
			return err
		}
	}

	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, newPath, newHead, newSnap, transferredRig)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status         string                   `json:"status"`
		Old            string                   `json:"old"`
		OldRevisionID  string                   `json:"old_revision_id"`
		New            string                   `json:"new"`
		NewRevisionID  string                   `json:"new_revision_id"`
		Method         string                   `json:"method"`
		OutRig         string                   `json:"out_rig,omitempty"`
		Applied        bool                     `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt       `json:"applied_receipt,omitempty"`
		Report         *rigtransfer.BatchReport `json:"report"`
	}{
		Status:         "ok",
		Old:            oldPath,
		OldRevisionID:  oldRev.ID,
		New:            newPath,
		NewRevisionID:  newRev.ID,
		Method:         method,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Report:         report,
	})
}

// ---------------------------------------------------------------------------
// 3. pixel-compile
// ---------------------------------------------------------------------------

func runPixelCompile(args []string) error {
	fs := flag.NewFlagSet("pixel-compile", flag.ContinueOnError)
	var projectPath, revID, rigPath, outDir, actionName string
	var width, height, maxColors, frames, durationMS int
	var cleanOutline, removeOrphans, autoOutline, writeAseprite, temporalStable, mergeDups bool
	var resPreset, footLayer, applyPatchesPath string
	var dither float64

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file for multi-frame rig animation sampling")
	fs.IntVar(&width, "width", 0, "target pixel canvas width")
	fs.IntVar(&height, "height", 0, "target pixel canvas height")
	fs.StringVar(&outDir, "out", "", "output directory for dezirobroso-pixel-scene-v1")
	fs.IntVar(&maxColors, "max-colors", 16, "maximum palette colors when auto-extracting")
	fs.BoolVar(&cleanOutline, "clean-outline", true, "remove 1px L-corner jaggies while preserving connectivity")
	fs.BoolVar(&removeOrphans, "remove-orphans", true, "remove isolated 1px speckles while preserving tiny features")
	fs.BoolVar(&autoOutline, "auto-outline", false, "synthesize 1px 4-connected outline per layer")
	fs.Float64Var(&dither, "dither", 0, "Bayer ordered dithering strength in [0, 1]")
	fs.BoolVar(&writeAseprite, "aseprite", true, "also write a layered .aseprite file in -out")
	fs.IntVar(&frames, "frames", 1, "number of animation frames to compile")
	fs.StringVar(&actionName, "action", "idle", "action name in scene.json")
	fs.IntVar(&durationMS, "duration-ms", 100, "per-frame duration in milliseconds")
	fs.StringVar(&resPreset, "res-preset", "", "V2 semantic adaptive preset: auto|32|64|128")
	fs.BoolVar(&temporalStable, "temporal-stable", false, "enable V2 temporal hysteresis anti-flicker stabilization")
	fs.BoolVar(&mergeDups, "merge-dups", false, "enable V2 consecutive identical frame merging")
	fs.StringVar(&footLayer, "foot-layer", "", "optional V2 support foot layer name to lock vertically")
	fs.StringVar(&applyPatchesPath, "apply-patches", "", "optional V2 PixelPatchSet JSON to preserve human edits")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: pixel-compile -project DIR_OR_PLAN [-rev ID] -width N -height N -out DIR [-max-colors N] [-clean-outline=true] [-remove-orphans=true] [-auto-outline] [-dither F] [-aseprite=true] [-frames N]")
	}
	if strings.TrimSpace(projectPath) == "" || strings.TrimSpace(outDir) == "" {
		return errors.New("E_SCHEMA: pixel-compile requires -project and -out")
	}
	if width <= 0 || height <= 0 {
		return errors.New("E_SCHEMA: pixel-compile requires positive -width and -height")
	}

	ctx := context.Background()
	rev, _, _, _, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	var rigPtr *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" {
		rigPtr, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	} else if rev.Rig != nil {
		r := *rev.Rig
		rigPtr = &r
	}

	var v2Opts *pixelcompile.V2Options
	if resPreset != "" || temporalStable || mergeDups || footLayer != "" || applyPatchesPath != "" {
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
		if strings.TrimSpace(applyPatchesPath) != "" {
			raw, err := os.ReadFile(applyPatchesPath)
			if err != nil {
				return err
			}
			var ps pixelcompile.PixelPatchSet
			if err := json.Unmarshal(raw, &ps); err != nil {
				return fmt.Errorf("E_SCHEMA: parse patches JSON: %w", err)
			}
			v2Opts.ApplyPatches = &ps
		}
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

	res, err := pilot.CompileRevisionToPixelScene(ctx, &rev, rigPtr, outDir, opts)
	if err != nil {
		return err
	}

	return printJSON(struct {
		Status            string                              `json:"status"`
		Project           string                              `json:"project"`
		RevisionID        string                              `json:"revision_id"`
		SceneJSONPath     string                              `json:"scene_json_path"`
		AsepritePath      string                              `json:"aseprite_path,omitempty"`
		Width             int                                 `json:"width"`
		Height            int                                 `json:"height"`
		FrameCount        int                                 `json:"frame_count"`
		LayerNames        []string                            `json:"layer_names"`
		UniqueCelCount    int                                 `json:"unique_cel_count"`
		PaletteSize       int                                 `json:"palette_size"`
		ContactViolations []pixelcompile.ContactViolation     `json:"contact_violations,omitempty"`
		Stability         *pixelcompile.TemporalStabilityReport `json:"stability,omitempty"`
	}{
		Status:            "ok",
		Project:           projectPath,
		RevisionID:        rev.ID,
		SceneJSONPath:     res.SceneJSONPath,
		AsepritePath:      res.AsepritePath,
		Width:             res.Width,
		Height:            res.Height,
		FrameCount:        res.FrameCount,
		LayerNames:        res.LayerNames,
		UniqueCelCount:    res.UniqueCelCount,
		PaletteSize:       res.PaletteSize,
		ContactViolations: res.ContactViolations,
		Stability:         res.Stability,
	})
}

// ---------------------------------------------------------------------------
// 4. mesh-opt
// ---------------------------------------------------------------------------

func runMeshOpt(args []string) error {
	fs := flag.NewFlagSet("mesh-opt", flag.ContinueOnError)
	var mode, projectPath, revID, rigPath, outRigPath, inPNG, outPNG, skelPath, heatmapOut, weightBone, outJSONPath string
	var maxStretch, minAreaRatio, dirX, dirY, coneDeg float64
	var marginPx, featherPx, sampleDepth, maxInfluences, smoothIters int
	var applyRig, expandCanvas bool

	fs.StringVar(&mode, "mode", "", "optimization mode: arap, bleed or auto-weights")
	fs.StringVar(&skelPath, "skel", "", "input skeleton JSON (-mode auto-weights)")
	fs.IntVar(&maxInfluences, "max-influences", 4, "max influencing bones per vertex (-mode auto-weights)")
	fs.IntVar(&smoothIters, "smooth-iters", 3, "heat-diffusion smoothing passes (-mode auto-weights)")
	fs.StringVar(&weightBone, "bone", "", "target bone name for -heatmap (-mode auto-weights)")
	fs.StringVar(&heatmapOut, "heatmap", "", "optional weight heatmap PNG output (-mode auto-weights)")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path (-mode auto-weights)")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON (-mode arap)")
	fs.StringVar(&revID, "rev", "", "revision ID (-mode arap, default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (-mode arap)")
	fs.Float64Var(&maxStretch, "max-stretch", 1.8, "maximum allowed principal stretch ratio (-mode arap)")
	fs.Float64Var(&minAreaRatio, "min-area-ratio", 0, "minimum signed-area ratio before fold repair triggers (-mode arap)")
	fs.StringVar(&outRigPath, "out-rig", "", "output healed InochiRig JSON path (-mode arap)")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit healed rig via set_inochi_rig (-mode arap)")

	fs.StringVar(&inPNG, "in", "", "input transparent part PNG (-mode bleed)")
	fs.StringVar(&outPNG, "out", "", "output bleed PNG (-mode bleed)")
	fs.IntVar(&marginPx, "margin", 16, "outward occlusion bleed margin in pixels (-mode bleed)")
	fs.Float64Var(&dirX, "dir-x", 0, "optional directional bleed X component (-mode bleed)")
	fs.Float64Var(&dirY, "dir-y", 0, "optional directional bleed Y component (-mode bleed)")
	fs.Float64Var(&coneDeg, "cone", 90, "directional cone width in degrees (-mode bleed)")
	fs.BoolVar(&expandCanvas, "expand", true, "expand canvas bounds to avoid clipping bleed (-mode bleed)")
	fs.IntVar(&featherPx, "feather", 0, "outer bleed edge alpha feather in pixels (-mode bleed)")
	fs.IntVar(&sampleDepth, "sample-depth", 3, "inward fill sampling depth in pixels to avoid dark outlines (-mode bleed)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: mesh-opt -mode arap|bleed ...")
	}

	ctx := context.Background()
	switch mode {
	case "arap":
		if strings.TrimSpace(projectPath) == "" {
			return errors.New("E_SCHEMA: mesh-opt -mode arap requires -project")
		}
		rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
		if err != nil {
			return err
		}
		if applyRig && !isDir {
			return errors.New("E_SCHEMA: -apply requires a directory workspace project")
		}
		rig, err := loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
		healed, report, err := pilot.OptimizeRigARAP(&rev, rig, meshopt.HealOptions{
			MaxStretchRatio: maxStretch,
			MinAreaRatio:    minAreaRatio,
		})
		if err != nil {
			return err
		}
		if strings.TrimSpace(outRigPath) != "" {
			if err := writeRigJSONFile(outRigPath, healed); err != nil {
				return err
			}
		}
		var appliedReceipt *workspace.Receipt
		if applyRig {
			receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, healed)
			if err != nil {
				return err
			}
			appliedReceipt = receipt
		}
		return printJSON(struct {
			Status         string               `json:"status"`
			Mode           string               `json:"mode"`
			Project        string               `json:"project"`
			RevisionID     string               `json:"revision_id"`
			OutRig         string               `json:"out_rig,omitempty"`
			Applied        bool                 `json:"applied,omitempty"`
			AppliedReceipt *workspace.Receipt   `json:"applied_receipt,omitempty"`
			Report         *pilot.ARAPRigReport `json:"report"`
		}{
			Status:         "ok",
			Mode:           "arap",
			Project:        projectPath,
			RevisionID:     rev.ID,
			OutRig:         outRigPath,
			Applied:        applyRig,
			AppliedReceipt: appliedReceipt,
			Report:         report,
		})

	case "bleed":
		if strings.TrimSpace(inPNG) == "" || strings.TrimSpace(outPNG) == "" {
			return errors.New("E_SCHEMA: mesh-opt -mode bleed requires -in and -out")
		}
		bleedOpts := meshopt.BleedOptions{
			MarginPx:      marginPx,
			ConeAngleDeg:  coneDeg,
			SampleDepthPx: sampleDepth,
			FeatherEdgePx: featherPx,
			ExpandCanvas:  expandCanvas,
		}
		if dirX != 0 || dirY != 0 {
			dir := [2]float64{dirX, dirY}
			bleedOpts.Direction = &dir
		}
		res, err := pilot.SynthesizePartBleedPNG(inPNG, outPNG, bleedOpts)
		if err != nil {
			return err
		}
		return printJSON(struct {
			Status                string `json:"status"`
			Mode                  string `json:"mode"`
			In                    string `json:"in"`
			Out                   string `json:"out"`
			Width                 int    `json:"width"`
			Height                int    `json:"height"`
			OffsetDX              int    `json:"offset_dx"`
			OffsetDY              int    `json:"offset_dy"`
			AddedPixels           int    `json:"added_pixels"`
			SampledInteriorPixels int    `json:"sampled_interior_pixels"`
		}{
			Status:                "ok",
			Mode:                  "bleed",
			In:                    inPNG,
			Out:                   outPNG,
			Width:                 res.Image.Bounds().Dx(),
			Height:                res.Image.Bounds().Dy(),
			OffsetDX:              res.OffsetDX,
			OffsetDY:              res.OffsetDY,
			AddedPixels:           res.AddedPixels,
			SampledInteriorPixels: res.SampledInteriorPixels,
		})

	case "auto-weights":
		if strings.TrimSpace(skelPath) == "" {
			return errors.New("E_SCHEMA: mesh-opt -mode auto-weights requires -skel")
		}
		raw, err := os.ReadFile(skelPath)
		if err != nil {
			return err
		}
		var skel skeleton.Skeleton
		if err := json.Unmarshal(raw, &skel); err != nil {
			return fmt.Errorf("E_SCHEMA: parse skeleton JSON: %w", err)
		}
		if len(skel.Bones) == 0 {
			return errors.New("E_SCHEMA: skeleton has no bones")
		}
		// Build a bounding strip mesh covering all bones so standalone auto-weights works cleanly.
		bp, err := skeleton.EvalBindPose(&skel)
		if err != nil {
			return err
		}
		var minX, minY, maxX, maxY float64
		first := true
		for _, bw := range bp.Bones {
			for _, pt := range [][2]float64{bw.Origin, bw.Tip} {
				if first {
					minX, maxX, minY, maxY = pt[0], pt[0], pt[1], pt[1]
					first = false
				} else {
					minX, maxX = min(minX, pt[0]), max(maxX, pt[0])
					minY, maxY = min(minY, pt[1]), max(maxY, pt[1])
				}
			}
		}
		pad := 24.0
		minX -= pad
		minY -= pad
		maxX += pad
		maxY += pad
		const cols, rows = 8, 8
		var verts [][2]float64
		var tris []int
		for r := 0; r < rows; r++ {
			v := float64(r) / float64(rows-1)
			for c := 0; c < cols; c++ {
				u := float64(c) / float64(cols-1)
				verts = append(verts, [2]float64{minX + u*(maxX-minX), minY + v*(maxY-minY)})
			}
		}
		for r := 0; r < rows-1; r++ {
			for c := 0; c < cols-1; c++ {
				a := r*cols + c
				b := a + 1
				d := (r+1)*cols + c
				e := d + 1
				tris = append(tris, a, b, e, a, e, d)
			}
		}
		skin, rep, err := skeleton.ComputeAutoWeights(&skel, verts, tris, skeleton.AutoWeightOptions{
			MaxInfluences:        maxInfluences,
			HeatSmoothIterations: smoothIters,
		})
		if err != nil {
			return err
		}
		out := map[string]any{
			"status": "ok",
			"mode":   "auto-weights",
			"report": rep,
			"skin":   skin,
		}
		if strings.TrimSpace(heatmapOut) != "" {
			bn := weightBone
			if bn == "" {
				bn = skel.Bones[0].Name
			}
			hm := skeleton.RenderWeightHeatmapPNG(verts, tris, skin, bn, 256, 256)
			if err := writePNGImageFile(heatmapOut, hm); err != nil {
				return err
			}
			out["heatmap"] = heatmapOut
		}
		if strings.TrimSpace(outJSONPath) != "" {
			if err := writeJSONFileCLI(outJSONPath, out); err != nil {
				return err
			}
		}
		return printJSON(out)

	default:
		return fmt.Errorf("E_SCHEMA: mesh-opt requires -mode arap, bleed or auto-weights (got %q)", mode)
	}
}

// ---------------------------------------------------------------------------
// 5. stroke-vfx
// ---------------------------------------------------------------------------

func runStrokeVFX(args []string) error {
	fs := flag.NewFlagSet("stroke-vfx", flag.ContinueOnError)
	var mode, projectPath, revID, rigPath, outPath, outRigPath string
	var layersCSV, partsCSV, growthMode, ease string
	var frame, holdFrames, cycleFrames, scale int
	var amplitude, freq, progress, overlap float64
	var seed uint64
	var applyRig bool

	fs.StringVar(&mode, "mode", "", "VFX mode: boil, growth or bake-boil")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.IntVar(&frame, "frame", 0, "frame index for -mode boil")
	fs.Float64Var(&amplitude, "amplitude", 1.2, "line boil displacement amplitude in pixels")
	fs.Float64Var(&freq, "freq", 0.06, "spatial boil frequency")
	fs.IntVar(&holdFrames, "hold", 2, "cel frame stepping (2 = On Twos, 3 = On Threes)")
	fs.IntVar(&cycleFrames, "cycle", 3, "distinct hand-drawn phases per boil loop")
	fs.Uint64Var(&seed, "seed", 1, "deterministic boil seed")
	fs.Float64Var(&progress, "progress", 0.5, "global reveal progress in [0, 1] for -mode growth")
	fs.StringVar(&growthMode, "growth-mode", strokevfx.GrowthModeCascade, "stroke growth choreography: sequential, parallel or cascade")
	fs.Float64Var(&overlap, "overlap", 0.35, "cascade overlap in [0, 0.9] for -mode growth")
	fs.StringVar(&ease, "ease", strokevfx.EaseOut, "easing curve for -mode growth: linear, ease_out or ease_in_out")
	fs.StringVar(&layersCSV, "layers", "", "comma-separated layer ID filter for boil/growth")
	fs.StringVar(&partsCSV, "parts", "", "comma-separated part ID filter for bake-boil")
	fs.IntVar(&scale, "scale", 1, "render scale for boil/growth PNG output")
	fs.StringVar(&outPath, "out", "", "output preview PNG path for boil/growth")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file for bake-boil")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path for bake-boil")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit boiled rig via set_inochi_rig for bake-boil")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: stroke-vfx -mode boil|growth|bake-boil -project DIR_OR_PLAN [-rev ID] ...")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: stroke-vfx requires -project")
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}

	boilOpts := strokevfx.BoilOptions{
		AmplitudePx:       amplitude,
		Frequency:         freq,
		HoldFrames:        holdFrames,
		CycleFrames:       cycleFrames,
		Seed:              seed,
		PreserveEndpoints: true,
	}

	switch mode {
	case "boil":
		if strings.TrimSpace(outPath) == "" {
			return errors.New("E_SCHEMA: stroke-vfx -mode boil requires -out FILE.png")
		}
		if scale < 1 {
			scale = 1
		}
		modRev, affected, err := pilot.ApplyLineBoilToRevision(&rev, frame, boilOpts, parseCSVList(layersCSV))
		if err != nil {
			return err
		}
		img, err := pilot.RenderDrawingAtScale(ctx, *modRev, "", scale)
		if err != nil {
			return err
		}
		if err := writePNGImageFile(outPath, img); err != nil {
			return err
		}
		return printJSON(struct {
			Status        string `json:"status"`
			Mode          string `json:"mode"`
			Project       string `json:"project"`
			RevisionID    string `json:"revision_id"`
			Frame         int    `json:"frame"`
			AffectedPaths int    `json:"affected_paths"`
			Out           string `json:"out"`
			Width         int    `json:"width"`
			Height        int    `json:"height"`
		}{
			Status:        "ok",
			Mode:          "boil",
			Project:       projectPath,
			RevisionID:    rev.ID,
			Frame:         frame,
			AffectedPaths: affected,
			Out:           outPath,
			Width:         img.Bounds().Dx(),
			Height:        img.Bounds().Dy(),
		})

	case "growth":
		if strings.TrimSpace(outPath) == "" {
			return errors.New("E_SCHEMA: stroke-vfx -mode growth requires -out FILE.png")
		}
		if scale < 1 {
			scale = 1
		}
		growthOpts := strokevfx.GrowthOptions{
			Mode:    growthMode,
			Overlap: overlap,
			Ease:    ease,
		}
		modRev, affected, err := pilot.ApplyStrokeGrowthToRevision(&rev, progress, growthOpts, parseCSVList(layersCSV))
		if err != nil {
			return err
		}
		img, err := pilot.RenderDrawingAtScale(ctx, *modRev, "", scale)
		if err != nil {
			return err
		}
		if err := writePNGImageFile(outPath, img); err != nil {
			return err
		}
		return printJSON(struct {
			Status        string  `json:"status"`
			Mode          string  `json:"mode"`
			Project       string  `json:"project"`
			RevisionID    string  `json:"revision_id"`
			Progress      float64 `json:"progress"`
			GrowthMode    string  `json:"growth_mode"`
			Ease          string  `json:"ease"`
			AffectedPaths int     `json:"affected_paths"`
			Out           string  `json:"out"`
			Width         int     `json:"width"`
			Height        int     `json:"height"`
		}{
			Status:        "ok",
			Mode:          "growth",
			Project:       projectPath,
			RevisionID:    rev.ID,
			Progress:      progress,
			GrowthMode:    growthMode,
			Ease:          ease,
			AffectedPaths: affected,
			Out:           outPath,
			Width:         img.Bounds().Dx(),
			Height:        img.Bounds().Dy(),
		})

	case "bake-boil":
		if applyRig && !isDir {
			return errors.New("E_SCHEMA: -apply requires a directory workspace project")
		}
		rig, err := loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
		bakedRig, report, err := pilot.BakeLineBoilIntoRig(&rev, rig, boilOpts, parseCSVList(partsCSV))
		if err != nil {
			return err
		}
		if strings.TrimSpace(outRigPath) != "" {
			if err := writeRigJSONFile(outRigPath, bakedRig); err != nil {
				return err
			}
		}
		var appliedReceipt *workspace.Receipt
		if applyRig {
			receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, bakedRig)
			if err != nil {
				return err
			}
			appliedReceipt = receipt
		}
		return printJSON(struct {
			Status         string               `json:"status"`
			Mode           string               `json:"mode"`
			Project        string               `json:"project"`
			RevisionID     string               `json:"revision_id"`
			OutRig         string               `json:"out_rig,omitempty"`
			Applied        bool                 `json:"applied,omitempty"`
			AppliedReceipt *workspace.Receipt   `json:"applied_receipt,omitempty"`
			Report         *pilot.BoilRigReport `json:"report"`
		}{
			Status:         "ok",
			Mode:           "bake-boil",
			Project:        projectPath,
			RevisionID:     rev.ID,
			OutRig:         outRigPath,
			Applied:        applyRig,
			AppliedReceipt: appliedReceipt,
			Report:         report,
		})

	default:
		return fmt.Errorf("E_SCHEMA: stroke-vfx requires -mode boil, growth or bake-boil (got %q)", mode)
	}
}
