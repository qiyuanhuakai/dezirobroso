package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"dezirobroso/internal/castshadow"
	"dezirobroso/internal/headturn"
	"dezirobroso/internal/motionfx"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/retarget"
	"dezirobroso/internal/workspace"
)

func parseRoleOverridesCSV(raw string, rev pilot.Revision) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	nameToIDs := make(map[string][]string, len(rev.MotionParts))
	for _, mp := range rev.MotionParts {
		if mp.Name != "" {
			nameToIDs[mp.Name] = append(nameToIDs[mp.Name], mp.ID)
		}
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
			return nil, fmt.Errorf("E_SCHEMA: invalid -roles entry %q (expected LAYER=ROLE)", item)
		}
		out[k] = v
		for _, pid := range nameToIDs[k] {
			out[pid] = v
		}
	}
	return out, nil
}

func presetDynamicsDefaults(preset string) motionfx.DynamicsParams {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "snappy":
		return motionfx.PresetSnappy
	case "bouncy":
		return motionfx.PresetBouncy
	case "heavy":
		return motionfx.PresetHeavy
	case "anticipated":
		return motionfx.PresetAnticipated
	default:
		return motionfx.PresetHairSoft
	}
}

// ---------------------------------------------------------------------------
// 1. motion-fx
// ---------------------------------------------------------------------------

func runMotionFX(args []string) error {
	fs := flag.NewFlagSet("motion-fx", flag.ContinueOnError)
	var projectPath, revID, rigPath, preset, animsCSV, outRigPath string
	var freq, zeta, resp, delaySec, gain, fps float64
	var applyRig bool

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&preset, "preset", "hair_soft", "dynamics preset: snappy, bouncy, heavy, anticipated or hair_soft")
	fs.Float64Var(&freq, "f", 0, "natural frequency in Hz (overrides preset)")
	fs.Float64Var(&zeta, "zeta", 0, "damping ratio (>=0; overrides preset)")
	fs.Float64Var(&resp, "r", 0, "initial response (<0 anticipation, >1 overshoot; overrides preset)")
	fs.Float64Var(&delaySec, "delay", 0, "hierarchical follow-through phase delay per chain depth in seconds")
	fs.Float64Var(&gain, "gain", 1.12, "hierarchical follow-through amplitude multiplier per depth")
	fs.Float64Var(&fps, "fps", 0, "evaluation rate in Hz (0 = animation timestep)")
	fs.StringVar(&animsCSV, "anims", "", "comma-separated animation names to filter (default all)")
	fs.StringVar(&outRigPath, "out-rig", "", "output modified InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit modified rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: motion-fx -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-preset snappy|bouncy|heavy|anticipated|hair_soft] [-f F] [-zeta F] [-r F] [-delay F] [-gain F] [-fps F] [-anims a,b] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: motion-fx requires -project")
	}

	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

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

	opts := pilot.MotionFXRigOptions{
		Preset:          preset,
		OverlapDelaySec: delaySec,
		OverlapGain:     gain,
		AnimationFilter: parseCSVList(animsCSV),
		FPS:             fps,
	}
	if setFlags["f"] || setFlags["zeta"] || setFlags["r"] {
		dyn := presetDynamicsDefaults(preset)
		if setFlags["f"] {
			dyn.F = freq
		}
		if setFlags["zeta"] {
			dyn.Zeta = zeta
		}
		if setFlags["r"] {
			dyn.R = resp
		}
		opts.Dynamics = &dyn
	}

	outRig, report, err := pilot.ApplyMotionFXToRig(rig, opts)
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
		Status         string                `json:"status"`
		Project        string                `json:"project"`
		RevisionID     string                `json:"revision_id"`
		OutRig         string                `json:"out_rig,omitempty"`
		Applied        bool                  `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt    `json:"applied_receipt,omitempty"`
		Report         *pilot.MotionFXReport `json:"report"`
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
// 2. head-turn
// ---------------------------------------------------------------------------

func runHeadTurn(args []string) error {
	fs := flag.NewFlagSet("head-turn", flag.ContinueOnError)
	var projectPath, revID, rigPath, rolesCSV, outRigPath string
	var maxYaw, maxPitch, maxRoll float64
	var cols, rows int
	var includeRoll, applyRig bool

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.Float64Var(&maxYaw, "max-yaw", 35, "maximum horizontal head turn angle in degrees")
	fs.Float64Var(&maxPitch, "max-pitch", 25, "maximum vertical head tilt angle in degrees")
	fs.Float64Var(&maxRoll, "max-roll", 15, "maximum in-plane head roll angle in degrees")
	fs.IntVar(&cols, "cols", 3, "2D yaw grid columns (e.g. 3 or 5)")
	fs.IntVar(&rows, "rows", 3, "2D pitch grid rows (e.g. 3 or 5)")
	fs.BoolVar(&includeRoll, "include-roll", false, "also synthesize 1D Head::Roll mesh deformation parameter")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outRigPath, "out-rig", "", "output synthesized InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit synthesized rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: head-turn -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-max-yaw F] [-max-pitch F] [-max-roll F] [-cols N] [-rows N] [-include-roll] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: head-turn requires -project")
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

	opts := pilot.HeadTurnRigOptions{
		MaxYawDeg:     maxYaw,
		MaxPitchDeg:   maxPitch,
		MaxRollDeg:    maxRoll,
		GridCols:      cols,
		GridRows:      rows,
		IncludeRoll:   includeRoll,
		RoleOverrides: roleOverrides,
	}

	outRig, turnRes, err := pilot.SynthesizeHeadTurnRig(ctx, &rev, rig, opts)
	if err != nil {
		return err
	}
	// Refresh rest_v1 registration because head-turn synthesis may attach new mesh grids.
	outRig.Rest = nil
	if bound, berr := rev.BindInochiRig(ctx, *outRig); berr == nil {
		outRig = bound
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

	zSortParts := make([]string, 0, len(turnRes.ZSortTracks))
	for pid := range turnRes.ZSortTracks {
		zSortParts = append(zSortParts, pid)
	}
	sort.Strings(zSortParts)

	return printJSON(struct {
		Status          string                                `json:"status"`
		Project         string                                `json:"project"`
		RevisionID      string                                `json:"revision_id"`
		GridCols        int                                   `json:"grid_cols"`
		GridRows        int                                   `json:"grid_rows"`
		IncludeRoll     bool                                  `json:"include_roll"`
		PartCount       int                                   `json:"part_count"`
		YawKeys         []float64                             `json:"yaw_keys"`
		PitchKeys       []float64                             `json:"pitch_keys"`
		ZSortParts      []string                              `json:"zsort_parts"`
		Foreshorten     map[string]headturn.ForeshortenReport `json:"foreshorten"`
		ResolvedOptions headturn.TurnOptions                  `json:"resolved_options"`
		OutRig          string                                `json:"out_rig,omitempty"`
		Applied         bool                                  `json:"applied,omitempty"`
		AppliedReceipt  *workspace.Receipt                    `json:"applied_receipt,omitempty"`
	}{
		Status:          "ok",
		Project:         projectPath,
		RevisionID:      rev.ID,
		GridCols:        len(turnRes.YawKeys),
		GridRows:        len(turnRes.PitchKeys),
		IncludeRoll:     includeRoll,
		PartCount:       len(turnRes.DeformGrids),
		YawKeys:         turnRes.YawKeys,
		PitchKeys:       turnRes.PitchKeys,
		ZSortParts:      zSortParts,
		Foreshorten:     turnRes.Foreshorten,
		ResolvedOptions: turnRes.ResolvedOptions,
		OutRig:          outRigPath,
		Applied:         applyRig,
		AppliedReceipt:  appliedReceipt,
	})
}

// ---------------------------------------------------------------------------
// 3. cast-shadow
// ---------------------------------------------------------------------------

func runCastShadow(args []string) error {
	fs := flag.NewFlagSet("cast-shadow", flag.ContinueOnError)
	var projectPath, revID, rigPath, previewPath, outRigPath string
	var autoShadows, applyRig bool
	var blurRadius int
	var opacity, lightX, lightY float64

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.BoolVar(&autoShadows, "auto", true, "enable automatic anime cast-shadow discovery on INP export")
	fs.IntVar(&blurRadius, "blur", -1, "override Gaussian shadow blur radius in pixels (>=0)")
	fs.Float64Var(&opacity, "opacity", -1, "override cast shadow opacity in [0, 1]")
	fs.Float64Var(&lightX, "light-x", 0, "normalized Light::X direction for preview in [-1, 1]")
	fs.Float64Var(&lightY, "light-y", 0, "normalized Light::Y direction for preview in [-1, 1]")
	fs.StringVar(&previewPath, "preview", "", "optional output composite cast-shadow preview PNG path")
	fs.StringVar(&outRigPath, "out-rig", "", "output updated InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit updated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: cast-shadow -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-auto=true] [-blur N] [-opacity F] [-light-x F -light-y F] [-preview OUT.png] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: cast-shadow requires -project")
	}

	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	if setFlags["blur"] && blurRadius < 0 {
		return errors.New("E_SCHEMA: -blur must be >= 0")
	}
	if setFlags["opacity"] && (opacity < 0 || opacity > 1) {
		return errors.New("E_SCHEMA: -opacity must be in [0, 1]")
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
	} else if strings.TrimSpace(outRigPath) != "" || applyRig {
		rig = &pilot.InochiRig{}
	}

	if rig != nil {
		rig.AutoCastShadows = autoShadows
	}

	// Discover / render preview rules and apply optional -blur / -opacity overrides.
	previewImg, rules, err := pilot.PreviewCastShadows(ctx, &rev, rig, nil, [2]float64{lightX, lightY})
	if err != nil {
		return err
	}

	if setFlags["blur"] || setFlags["opacity"] {
		for i := range rules {
			if setFlags["blur"] {
				rules[i].BlurRadiusPx = blurRadius
			}
			if setFlags["opacity"] {
				rules[i].Opacity = opacity
			}
		}
		if rig != nil {
			rigRules := make([]pilot.InochiCastShadowRule, len(rules))
			for i, r := range rules {
				rigRules[i] = pilot.InochiCastShadowRuleFromCastRule(r)
			}
			rig.CastShadows = rigRules
		}
		if strings.TrimSpace(previewPath) != "" {
			previewImg, rules, err = pilot.PreviewCastShadows(ctx, &rev, rig, rules, [2]float64{lightX, lightY})
			if err != nil {
				return err
			}
		}
	}

	var width, height int
	if strings.TrimSpace(previewPath) != "" {
		if err := writePNGImageFile(previewPath, previewImg); err != nil {
			return err
		}
		width = previewImg.Bounds().Dx()
		height = previewImg.Bounds().Dy()
	}

	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, rig); err != nil {
			return err
		}
	}
	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, rig)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status          string                `json:"status"`
		Project         string                `json:"project"`
		RevisionID      string                `json:"revision_id"`
		AutoCastShadows bool                  `json:"auto_cast_shadows"`
		RuleCount       int                   `json:"rule_count"`
		Rules           []castshadow.CastRule `json:"rules"`
		LightShift      [2]float64            `json:"light_shift"`
		Preview         string                `json:"preview,omitempty"`
		Width           int                   `json:"width,omitempty"`
		Height          int                   `json:"height,omitempty"`
		OutRig          string                `json:"out_rig,omitempty"`
		Applied         bool                  `json:"applied,omitempty"`
		AppliedReceipt  *workspace.Receipt    `json:"applied_receipt,omitempty"`
	}{
		Status:          "ok",
		Project:         projectPath,
		RevisionID:      rev.ID,
		AutoCastShadows: autoShadows,
		RuleCount:       len(rules),
		Rules:           rules,
		LightShift:      [2]float64{lightX, lightY},
		Preview:         previewPath,
		Width:           width,
		Height:          height,
		OutRig:          outRigPath,
		Applied:         applyRig,
		AppliedReceipt:  appliedReceipt,
	})
}

// ---------------------------------------------------------------------------
// 4. prosody
// ---------------------------------------------------------------------------

func runProsody(args []string) error {
	fs := flag.NewFlagSet("prosody", flag.ContinueOnError)
	var wavPath, projectPath, revID, rigPath, animName, mode, outRigPath string
	var fps, expressiveness float64
	var seed uint64
	var applyRig bool

	fs.StringVar(&wavPath, "wav", "", "input WAV audio file (PCM 8/16/24/32-bit or IEEE float32)")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&animName, "anim", "", "target animation name in rig (default Prosody::<wav>)")
	fs.StringVar(&mode, "mode", prosody.ModeAuto, "choreography mode: auto, speech or music")
	fs.Float64Var(&fps, "fps", 30, "output keyframe sample rate in Hz")
	fs.Float64Var(&expressiveness, "expressiveness", 1.0, "motion amplitude multiplier")
	fs.Uint64Var(&seed, "seed", 1, "deterministic seed for organic blinks and micro-saccades")
	fs.StringVar(&outRigPath, "out-rig", "", "output updated InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit updated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: prosody -wav IN.wav -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-anim NAME] [-mode auto|speech|music] [-fps F] [-expressiveness F] [-seed N] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(wavPath) == "" || strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: prosody requires -wav and -project")
	}
	switch mode {
	case prosody.ModeAuto, prosody.ModeSpeech, prosody.ModeMusic:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported prosody -mode %q (expected auto, speech or music)", mode)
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

	outRig, perf, err := pilot.ChoreographWAVIntoRig(wavPath, rig, animName, prosody.ChoreographOptions{
		Mode:           mode,
		FPS:            fps,
		Expressiveness: expressiveness,
		Seed:           seed,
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

	chNames := make([]string, 0, len(perf.Channels))
	for k := range perf.Channels {
		chNames = append(chNames, k)
	}
	sort.Strings(chNames)

	resolvedAnimName := animName
	if len(outRig.Animations) > 0 {
		resolvedAnimName = outRig.Animations[len(outRig.Animations)-1].Name
		if strings.TrimSpace(animName) != "" {
			resolvedAnimName = strings.TrimSpace(animName)
		}
	}

	return printJSON(struct {
		Status          string             `json:"status"`
		Project         string             `json:"project"`
		RevisionID      string             `json:"revision_id"`
		WAV             string             `json:"wav"`
		AnimationName   string             `json:"animation_name"`
		Mode            string             `json:"mode"`
		ResolvedMode    string             `json:"resolved_mode"`
		DurationSec     float64            `json:"duration_sec"`
		FPS             float64            `json:"fps"`
		EstimatedBPM    float64            `json:"estimated_bpm"`
		MusicConfidence float64            `json:"music_confidence"`
		ChannelCount    int                `json:"channel_count"`
		Channels        []string           `json:"channels"`
		OutRig          string             `json:"out_rig,omitempty"`
		Applied         bool               `json:"applied,omitempty"`
		AppliedReceipt  *workspace.Receipt `json:"applied_receipt,omitempty"`
	}{
		Status:          "ok",
		Project:         projectPath,
		RevisionID:      rev.ID,
		WAV:             wavPath,
		AnimationName:   resolvedAnimName,
		Mode:            perf.Mode,
		ResolvedMode:    perf.ResolvedMode,
		DurationSec:     perf.DurationSec,
		FPS:             perf.FPS,
		EstimatedBPM:    perf.EstimatedBPM,
		MusicConfidence: perf.MusicConfidence,
		ChannelCount:    len(chNames),
		Channels:        chNames,
		OutRig:          outRigPath,
		Applied:         applyRig,
		AppliedReceipt:  appliedReceipt,
	})
}

// ---------------------------------------------------------------------------
// 5. retarget
// ---------------------------------------------------------------------------

func runRetarget(args []string) error {
	fs := flag.NewFlagSet("retarget", flag.ContinueOnError)
	var listPresets, applyRig bool
	var projectPath, revID, rigPath, presetName, irPath, outRigPath string

	fs.BoolVar(&listPresets, "list-presets", false, "list built-in normalized motion presets and exit")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&presetName, "preset", "", "built-in normalized motion preset name")
	fs.StringVar(&irPath, "ir", "", "custom MotionClipIR JSON file")
	fs.StringVar(&outRigPath, "out-rig", "", "output updated InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit updated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: retarget [-list-presets] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] (-preset NAME | -ir FILE.json) [-out-rig FILE.json] [-apply]]")
	}

	if listPresets {
		type presetMeta struct {
			Name          string  `json:"name"`
			Duration      float64 `json:"duration"`
			Loop          bool    `json:"loop"`
			BoneTracks    int     `json:"bone_tracks"`
			IKTracks      int     `json:"ik_tracks"`
			FootLocks     int     `json:"foot_locks"`
			ParamTrackCnt int     `json:"param_tracks"`
		}
		builtins := retarget.BuiltinPresets()
		details := make([]presetMeta, len(builtins))
		names := make([]string, len(builtins))
		for i, p := range builtins {
			names[i] = p.Name
			details[i] = presetMeta{
				Name:          p.Name,
				Duration:      p.Duration,
				Loop:          p.Loop,
				BoneTracks:    len(p.BoneTracks),
				IKTracks:      len(p.IKTracks),
				FootLocks:     len(p.FootLocks),
				ParamTrackCnt: len(p.ParamTracks),
			}
		}
		return printJSON(struct {
			Status  string       `json:"status"`
			Presets []string     `json:"presets"`
			Details []presetMeta `json:"details"`
		}{
			Status:  "ok",
			Presets: names,
			Details: details,
		})
	}

	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: retarget requires -project (or -list-presets)")
	}
	hasPreset := strings.TrimSpace(presetName) != ""
	hasIR := strings.TrimSpace(irPath) != ""
	if hasPreset == hasIR {
		return errors.New("E_SCHEMA: retarget requires exactly one of -preset or -ir")
	}

	var customIR *retarget.MotionClipIR
	if hasIR {
		raw, err := os.ReadFile(irPath)
		if err != nil {
			return err
		}
		var ir retarget.MotionClipIR
		if err := json.Unmarshal(raw, &ir); err != nil {
			return fmt.Errorf("E_SCHEMA: parse -ir JSON: %w", err)
		}
		customIR = &ir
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

	outRig, res, err := pilot.RetargetPresetIntoRig(&rev, rig, presetName, customIR, retarget.RetargetOptions{})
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
		Status              string               `json:"status"`
		Project             string               `json:"project"`
		RevisionID          string               `json:"revision_id"`
		ClipName            string               `json:"clip_name"`
		MappedRoles         []retarget.BoneRole  `json:"mapped_roles"`
		UnmappedRoles       []retarget.BoneRole  `json:"unmapped_roles,omitempty"`
		ClampedIKCount      int                  `json:"clamped_ik_count"`
		FootLockAdjustments int                  `json:"foot_lock_adjustments"`
		Metrics             *retarget.RigMetrics `json:"metrics"`
		OutRig              string               `json:"out_rig,omitempty"`
		Applied             bool                 `json:"applied,omitempty"`
		AppliedReceipt      *workspace.Receipt   `json:"applied_receipt,omitempty"`
	}{
		Status:              "ok",
		Project:             projectPath,
		RevisionID:          rev.ID,
		ClipName:            res.Clip.Name,
		MappedRoles:         res.MappedRoles,
		UnmappedRoles:       res.UnmappedRoles,
		ClampedIKCount:      res.ClampedIKCount,
		FootLockAdjustments: res.FootLockAdjustments,
		Metrics:             res.Metrics,
		OutRig:              outRigPath,
		Applied:             applyRig,
		AppliedReceipt:      appliedReceipt,
	})
}

// ---------------------------------------------------------------------------
// 6. collision-check
// ---------------------------------------------------------------------------

func runCollisionCheck(args []string) error {
	fs := flag.NewFlagSet("collision-check", flag.ContinueOnError)
	var projectPath, revID, rigPath, rolesCSV, outRigPath string
	var clamp, applyRig bool
	var radius, swingDeg float64

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.BoolVar(&clamp, "clamp", false, "clamp colliding pendulums to safe collision-free gains")
	fs.Float64Var(&radius, "radius", 4.0, "hair/pendulum particle collision radius in pixels")
	fs.Float64Var(&swingDeg, "swing-deg", 45.0, "fallback requested max swing angle in degrees")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outRigPath, "out-rig", "", "output updated InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit clamped rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: collision-check -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-clamp] [-radius F] [-swing-deg F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: collision-check requires -project")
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

	outRig, report, err := pilot.AuditAndClampCollisions(ctx, &rev, rig, pilot.CollisionAuditOptions{
		Clamp:            clamp,
		RoleOverrides:    roleOverrides,
		ParticleRadiusPx: radius,
		DefaultSwingDeg:  swingDeg,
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
		Status         string                    `json:"status"`
		Project        string                    `json:"project"`
		RevisionID     string                    `json:"revision_id"`
		Clamp          bool                      `json:"clamp"`
		OutRig         string                    `json:"out_rig,omitempty"`
		Applied        bool                      `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt        `json:"applied_receipt,omitempty"`
		Report         *pilot.CollisionRigReport `json:"report"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		Clamp:          clamp,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Report:         report,
	})
}
