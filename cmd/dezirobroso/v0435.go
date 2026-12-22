package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"dezirobroso/internal/foldshading"
	"dezirobroso/internal/physicspreset"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/ribbonmesh"
	"dezirobroso/internal/windtunnel"
	"dezirobroso/internal/workspace"
)

func resolveMotionPartID(raw string, rev pilot.Revision) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, mp := range rev.MotionParts {
		if mp.ID == raw {
			return mp.ID
		}
	}
	for _, mp := range rev.MotionParts {
		if mp.Name == raw {
			return mp.ID
		}
	}
	return raw
}

func resolveMotionPartIDs(raws []string, rev pilot.Revision) []string {
	if len(raws) == 0 {
		return nil
	}
	out := make([]string, 0, len(raws))
	for _, r := range raws {
		if id := resolveMotionPartID(r, rev); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func parsePartPairMapCSV(raw string, rev pilot.Revision, flagName string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	out := make(map[string]string)
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, v, ok := strings.Cut(item, "=")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return nil, fmt.Errorf("E_SCHEMA: invalid %s entry %q (expected PART=LAYER)", flagName, item)
		}
		out[resolveMotionPartID(k, rev)] = resolveMotionPartID(v, rev)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// 1. ribbon-mesh
// ---------------------------------------------------------------------------

func runRibbonMesh(args []string) error {
	fs := flag.NewFlagSet("ribbon-mesh", flag.ContinueOnError)
	var projectPath, revID, rigPath, partsCSV, rootMode, rolesCSV, outRigPath string
	var segments, cols, bones int
	var tipBias float64
	var attachSkeleton, applyRig bool

	defMesh := ribbonmesh.DefaultOptions()
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&partsCSV, "parts", "", "comma-separated part IDs or names to process (default auto-detect hair/cloth)")
	fs.IntVar(&segments, "segments", defMesh.SpineSegments, "medial-axis spine segment count (3..64)")
	fs.IntVar(&cols, "cols", defMesh.CrossCols, "cross-ribbon vertex column count (2..9)")
	fs.Float64Var(&tipBias, "tip-bias", defMesh.TipDensityBias, "tip subdivision density bias (0.25..4.0)")
	fs.StringVar(&rootMode, "root", string(defMesh.RootMode), "root orientation: auto, top, bottom, left, right or anchor")
	fs.BoolVar(&attachSkeleton, "skeleton", false, "generate spine bones and smooth skin weights on the rig")
	fs.IntVar(&bones, "bones", defMesh.BoneCount, "spine bone count when -skeleton is enabled")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit generated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: ribbon-mesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-segments N] [-cols N] [-tip-bias F] [-root auto|top|bottom|left|right|anchor] [-skeleton] [-bones N] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: ribbon-mesh requires -project")
	}
	rootMode = strings.ToLower(strings.TrimSpace(rootMode))
	switch ribbonmesh.RootMode(rootMode) {
	case ribbonmesh.RootModeAuto, ribbonmesh.RootModeTop, ribbonmesh.RootModeBottom,
		ribbonmesh.RootModeLeft, ribbonmesh.RootModeRight, ribbonmesh.RootModeAnchor:
	default:
		return fmt.Errorf("E_SCHEMA: invalid -root %q (expected auto|top|bottom|left|right|anchor)", rootMode)
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if applyRig && !isDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace project")
	}
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" || rev.Rig != nil {
		rig, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	}
	roleOverrides, err := parseRoleOverridesCSV(rolesCSV, rev)
	if err != nil {
		return err
	}

	meshOpts := defMesh
	meshOpts.SpineSegments = segments
	meshOpts.CrossCols = cols
	meshOpts.TipDensityBias = tipBias
	meshOpts.RootMode = ribbonmesh.RootMode(rootMode)
	meshOpts.BoneCount = bones

	outRig, report, err := pilot.GenerateRibbonMeshForRig(ctx, rev, rig, pilot.RibbonMeshRigOptions{
		PartIDs:        resolveMotionPartIDs(parseCSVList(partsCSV), rev),
		RoleOverrides:  roleOverrides,
		Mesh:           meshOpts,
		AttachSkeleton: attachSkeleton,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, outRig); err != nil {
			return err
		}
	}
	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, outRig)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status         string                     `json:"status"`
		Project        string                     `json:"project"`
		RevisionID     string                     `json:"revision_id"`
		OutRig         string                     `json:"out_rig,omitempty"`
		Applied        bool                       `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt         `json:"applied_receipt,omitempty"`
		Report         *pilot.RibbonMeshRigReport `json:"report"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Report:         report,
	})
}

// ---------------------------------------------------------------------------
// 2. physics-preset
// ---------------------------------------------------------------------------

func runPhysicsPreset(args []string) error {
	fs := flag.NewFlagSet("physics-preset", flag.ContinueOnError)
	var listOnly, disableDetune, applyRig bool
	var projectPath, revID, rigPath, presetName, partsCSV, rolesCSV, outRigPath string
	var stages int
	var detune, gravityScale, frequencyScale, dampingScale, gainScale float64

	fs.BoolVar(&listOnly, "list", false, "list all built-in semantic material physics presets")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&presetName, "preset", "", "material physics preset name (e.g. long_hair, fine_hair, silk_ribbon)")
	fs.StringVar(&partsCSV, "parts", "", "comma-separated part IDs or names to process (default auto-detect hair/cloth)")
	fs.IntVar(&stages, "stages", 0, "pendulum cascade stage count (0=preset default, 1..3)")
	fs.Float64Var(&detune, "detune", 0, "bilateral L/R frequency detune ratio (0=preset default, 0..0.25)")
	fs.BoolVar(&disableDetune, "disable-detune", false, "disable bilateral L/R frequency detuning")
	fs.Float64Var(&gravityScale, "gravity-scale", 0, "gravity multiplier (0=1.0)")
	fs.Float64Var(&frequencyScale, "frequency-scale", 0, "natural frequency multiplier (0=1.0)")
	fs.Float64Var(&dampingScale, "damping-scale", 0, "damping multiplier (0=1.0)")
	fs.Float64Var(&gainScale, "gain-scale", 0, "output gain multiplier (0=1.0)")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit generated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: physics-preset [-list] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] -preset NAME [-parts ID,...] [-stages N] [-detune F] [-disable-detune] [-gravity-scale F] [-frequency-scale F] [-damping-scale F] [-gain-scale F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]]")
	}
	if listOnly {
		presets := physicspreset.ListPresets()
		return printJSON(struct {
			Status  string                         `json:"status"`
			Count   int                            `json:"count"`
			Presets []physicspreset.MaterialPreset `json:"presets"`
		}{
			Status:  "ok",
			Count:   len(presets),
			Presets: presets,
		})
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: physics-preset requires -project (or -list)")
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if applyRig && !isDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace project")
	}
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" || rev.Rig != nil {
		rig, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	}
	roleOverrides, err := parseRoleOverridesCSV(rolesCSV, rev)
	if err != nil {
		return err
	}

	outRig, plan, err := pilot.ApplyPhysicsPresetToRig(ctx, rev, rig, pilot.PhysicsPresetRigOptions{
		PartIDs:       resolveMotionPartIDs(parseCSVList(partsCSV), rev),
		RoleOverrides: roleOverrides,
		Preset:        strings.TrimSpace(presetName),
		Plan: physicspreset.PlanOptions{
			StageCount:     stages,
			DetuneRatio:    detune,
			DisableDetune:  disableDetune,
			GravityScale:   gravityScale,
			FrequencyScale: frequencyScale,
			DampingScale:   dampingScale,
			GainScale:      gainScale,
		},
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, outRig); err != nil {
			return err
		}
	}
	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, outRig)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status         string                     `json:"status"`
		Project        string                     `json:"project"`
		RevisionID     string                     `json:"revision_id"`
		Preset         physicspreset.PresetID     `json:"preset"`
		PendulumCount  int                        `json:"pendulum_count"`
		ChainCount     int                        `json:"chain_count"`
		DetunedPairs   int                        `json:"detuned_pairs"`
		OutRig         string                     `json:"out_rig,omitempty"`
		Applied        bool                       `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt         `json:"applied_receipt,omitempty"`
		Plan           *physicspreset.PhysicsPlan `json:"plan"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		Preset:         plan.Preset.ID,
		PendulumCount:  len(plan.Pendulums),
		ChainCount:     len(plan.Chains),
		DetunedPairs:   plan.DetunedPairs,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Plan:           plan,
	})
}

// ---------------------------------------------------------------------------
// 3. wind-tunnel
// ---------------------------------------------------------------------------

func runWindTunnel(args []string) error {
	fs := flag.NewFlagSet("wind-tunnel", flag.ContinueOnError)
	var projectPath, revID, rigPath, impulse, presetName, rolesCSV, outSheetPath, outJSONPath string
	var duration, fps, amplitude float64

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&impulse, "impulse", string(windtunnel.ImpulseGustPulse), "impulse profile: head_flick_stop, jump_land, gust_pulse or steady_breeze")
	fs.Float64Var(&duration, "duration", 0, "simulation duration in seconds (0=default)")
	fs.Float64Var(&fps, "fps", 0, "simulation sample rate in FPS (0=default)")
	fs.Float64Var(&amplitude, "amplitude", 0, "impulse excitation amplitude multiplier (0=default)")
	fs.StringVar(&presetName, "preset", "", "optional material physics preset override for XPBD chains")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outSheetPath, "out-sheet", "", "optional output diagnostic contact sheet PNG path")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output wind-tunnel report JSON path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: wind-tunnel -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-impulse head_flick_stop|jump_land|gust_pulse|steady_breeze] [-duration F] [-fps F] [-amplitude F] [-preset NAME] [-roles LAYER=ROLE,...] [-out-sheet FILE.png] [-out-json FILE.json]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: wind-tunnel requires -project")
	}
	impulse = strings.ToLower(strings.TrimSpace(impulse))
	switch windtunnel.ImpulseKind(impulse) {
	case windtunnel.ImpulseHeadFlickStop, windtunnel.ImpulseJumpLand,
		windtunnel.ImpulseGustPulse, windtunnel.ImpulseSteadyBreeze:
	default:
		return fmt.Errorf("E_SCHEMA: invalid -impulse %q (expected head_flick_stop|jump_land|gust_pulse|steady_breeze)", impulse)
	}

	ctx := context.Background()
	rev, _, _, _, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" || rev.Rig != nil {
		rig, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	}
	roleOverrides, err := parseRoleOverridesCSV(rolesCSV, rev)
	if err != nil {
		return err
	}

	report, stripImg, err := pilot.RunWindTunnelOnRevision(ctx, rev, rig, pilot.WindTunnelRigOptions{
		Impulse:       windtunnel.ImpulseKind(impulse),
		DurationSec:   duration,
		FPS:           fps,
		Amplitude:     amplitude,
		Preset:        strings.TrimSpace(presetName),
		RoleOverrides: roleOverrides,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outSheetPath) != "" {
		if err := writePNGImageFile(outSheetPath, stripImg); err != nil {
			return err
		}
	}
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}

	return printJSON(struct {
		Status     string                 `json:"status"`
		Project    string                 `json:"project"`
		RevisionID string                 `json:"revision_id"`
		Impulse    windtunnel.ImpulseKind `json:"impulse"`
		Passed     bool                   `json:"passed"`
		OutSheet   string                 `json:"out_sheet,omitempty"`
		OutJSON    string                 `json:"out_json,omitempty"`
		Report     *windtunnel.Report     `json:"report"`
	}{
		Status:     "ok",
		Project:    projectPath,
		RevisionID: rev.ID,
		Impulse:    report.Impulse,
		Passed:     report.Passed,
		OutSheet:   outSheetPath,
		OutJSON:    outJSONPath,
		Report:     report,
	})
}

// ---------------------------------------------------------------------------
// 4. fold-shading
// ---------------------------------------------------------------------------

func runFoldShading(args []string) error {
	fs := flag.NewFlagSet("fold-shading", flag.ContinueOnError)
	var projectPath, revID, rigPath, partsCSV, shadowMapCSV, highlightMapCSV string
	var highlightBlend, rolesCSV, outRigPath string
	var shadowBase, shadowMax, slideGain, maxSlide float64
	var applyRig bool

	defShading := foldshading.DefaultOptions()
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&partsCSV, "parts", "", "comma-separated part IDs or names to process (default deformed hair/cloth parts)")
	fs.StringVar(&shadowMapCSV, "shadow-map", "", "comma-separated PART=SHADOW explicit shadow companion overrides")
	fs.StringVar(&highlightMapCSV, "highlight-map", "", "comma-separated PART=HL explicit highlight companion overrides")
	fs.Float64Var(&shadowBase, "shadow-base", defShading.ShadowBaseOpacity, "base opacity for fold shadow layers [0, 1]")
	fs.Float64Var(&shadowMax, "shadow-max", defShading.ShadowMaxOpacity, "maximum opacity for fold shadow layers [0, 1]")
	fs.StringVar(&highlightBlend, "highlight-blend", defShading.HighlightBlendMode, "highlight blend mode: Screen or AddGlow")
	fs.Float64Var(&slideGain, "slide-gain", defShading.HighlightSlideGain, "highlight specular slide gain")
	fs.Float64Var(&maxSlide, "max-slide", defShading.MaxSlidePx, "maximum highlight slide offset in pixels")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit compiled rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: fold-shading -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-shadow-map PART=SHADOW,...] [-highlight-map PART=HL,...] [-shadow-base F] [-shadow-max F] [-highlight-blend Screen|AddGlow] [-slide-gain F] [-max-slide F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: fold-shading requires -project")
	}
	switch strings.TrimSpace(highlightBlend) {
	case "Screen", "AddGlow":
	default:
		return fmt.Errorf("E_SCHEMA: invalid -highlight-blend %q (expected Screen or AddGlow)", highlightBlend)
	}

	ctx := context.Background()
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
	roleOverrides, err := parseRoleOverridesCSV(rolesCSV, rev)
	if err != nil {
		return err
	}
	shadowMap, err := parsePartPairMapCSV(shadowMapCSV, rev, "-shadow-map")
	if err != nil {
		return err
	}
	highlightMap, err := parsePartPairMapCSV(highlightMapCSV, rev, "-highlight-map")
	if err != nil {
		return err
	}

	shadingOpts := defShading
	shadingOpts.ShadowBaseOpacity = shadowBase
	shadingOpts.ShadowMaxOpacity = shadowMax
	shadingOpts.HighlightBlendMode = strings.TrimSpace(highlightBlend)
	shadingOpts.HighlightSlideGain = slideGain
	shadingOpts.MaxSlidePx = maxSlide

	outRig, plan, err := pilot.CompileFoldShadingIntoRig(ctx, rev, rig, pilot.FoldShadingRigOptions{
		PartIDs:       resolveMotionPartIDs(parseCSVList(partsCSV), rev),
		ShadowMap:     shadowMap,
		HighlightMap:  highlightMap,
		RoleOverrides: roleOverrides,
		Shading:       shadingOpts,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, outRig); err != nil {
			return err
		}
	}
	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, outRig)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status         string                       `json:"status"`
		Project        string                       `json:"project"`
		RevisionID     string                       `json:"revision_id"`
		OutRig         string                       `json:"out_rig,omitempty"`
		Applied        bool                         `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt           `json:"applied_receipt,omitempty"`
		Plan           *foldshading.FoldShadingPlan `json:"plan"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Plan:           plan,
	})
}
