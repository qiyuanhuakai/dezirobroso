package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"dezirobroso/internal/motionpreview"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/soundtrack"
	"dezirobroso/internal/timeline"
	"dezirobroso/internal/workspace"
)

func runPaintingTimeline(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("usage:\n  dezirobroso painting-timeline generate [flags] PROJECT\n  dezirobroso painting-timeline history [flags] PROJECT")
		return nil
	}
	sub := args[0]
	switch sub {
	case "generate":
		return runPaintingTimelineGenerate(args[1:])
	case "history":
		return runPaintingTimelineHistory(args[1:])
	default:
		return fmt.Errorf("E_SCHEMA: unknown painting-timeline subcommand %q (expected generate or history)", sub)
	}
}

func runPaintingTimelineGenerate(args []string) error {
	fs := flag.NewFlagSet("painting-timeline generate", flag.ContinueOnError)
	var mode, revID, fromRev, toRev, layerSpec, out, cuesOut, explodeStyle, cursorStyle string
	var layerPanelTheme, layerPanelTitle string
	var duration, holdFinal, explodeDur time.Duration
	var explodeMaxLayers, layerPanelWidth int
	var overlap, cursorScale, maxConcurrency float64
	var guides, includeVariants, overwrite, explodeReassemble, explodeFrames, cursorEnabled, cursorTrail, layerPanelEnabled bool
	var phaseFlags phaseFlagValues
	var groupVariantFlags rawStringListFlag
	timeout := 30 * time.Second

	fs.StringVar(&mode, "mode", timeline.ModeComposed, "composed, revision or history")
	fs.StringVar(&revID, "rev", "", "target revision for composed mode (default current)")
	fs.StringVar(&fromRev, "from", "", "start revision for revision or history mode")
	fs.StringVar(&toRev, "to", "", "end revision for revision or history mode")
	fs.DurationVar(&duration, "duration", 0, "target timeline duration (0 = derive it from the artwork so no stage is starved)")
	fs.Float64Var(&maxConcurrency, "max-concurrency", timeline.DefaultMaxConcurrency, "strokes allowed in flight at once when the duration is derived (>= 1)")
	fs.DurationVar(&holdFinal, "hold-final", 1500*time.Millisecond, "final reveal hold duration")
	fs.Float64Var(&overlap, "overlap", timeline.DefaultOverlap, "stroke overlap ratio in [0, 0.5]")
	fs.BoolVar(&guides, "guides", true, "include construction guides early and hide at reveal")
	fs.BoolVar(&includeVariants, "include-variants", false, "draw alternate variant/pose layers in a dedicated variants stage and include them in 2.5D explode")
	fs.StringVar(&layerSpec, "layer", "", "comma-separated layer IDs filter")
	fs.BoolVar(&cursorEnabled, "cursor", false, "render a live painting brush cursor tracking the active stroke tip")
	fs.StringVar(&cursorStyle, "cursor-style", timeline.CursorStyleBrush, "brush, pen or ring")
	fs.Float64Var(&cursorScale, "cursor-scale", timeline.DefaultCursorScale, "cursor size scale in [0.4, 3.0]")
	fs.BoolVar(&cursorTrail, "cursor-trail", true, "draw a subtle fading pigment trail behind the moving cursor")
	fs.DurationVar(&explodeDur, "explode", 0, "optional post-painting 2.5D exploded-layer outro duration (e.g. 10s)")
	fs.StringVar(&explodeStyle, "explode-style", timeline.ExplodeStyleIsometric, "isometric, horizontal, cascade, sweep or shelf")
	fs.BoolVar(&explodeReassemble, "explode-reassemble", true, "reassemble exploded layers back into the finished painting")
	fs.BoolVar(&explodeFrames, "explode-frames", true, "render delicate cel card frames and soft shadows during explode")
	fs.IntVar(&explodeMaxLayers, "explode-max-layers", 0, "coalesce exploded layers into at most N balanced sheets (0 = all visible layers)")
	fs.BoolVar(&layerPanelEnabled, "layer-panel", false, "render a live right-side layer stack panel showing active and all layers")
	fs.IntVar(&layerPanelWidth, "layer-panel-width", 0, "right-side layer panel width in pixels (0 = auto)")
	fs.StringVar(&layerPanelTheme, "layer-panel-theme", "", "right-side layer panel theme: light or dark")
	fs.StringVar(&layerPanelTitle, "layer-panel-title", "", "optional title shown in the right-side layer panel header")
	fs.Var(&groupVariantFlags, "group-variant", "promote hidden layer groups into a named variant slot: NAME[=LABEL]|show=g1,g2[|hide=g3,g4] (repeatable)")
	fs.StringVar(&out, "out", "", "optional output painting-timeline.json file")
	fs.StringVar(&cuesOut, "cues-out", "", "optional output cue-sheet JSON file for audio/promo sync")
	fs.BoolVar(&overwrite, "overwrite", false, "allow overwriting existing output files")
	fs.DurationVar(&timeout, "timeout", timeout, "time limit")
	registerPhaseFlags(fs, &phaseFlags)

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("E_SCHEMA: painting-timeline generate expects 1 positional argument (PROJECT)")
	}
	if timeout <= 0 {
		return errors.New("E_SCHEMA: timeout must be positive")
	}
	visited := visitedFlags(fs)
	if visited["overlap"] && (overlap < 0 || overlap > 0.5) {
		return errors.New("E_SCHEMA: -overlap must be in [0, 0.5]")
	}
	if visited["duration"] && duration <= 0 {
		return errors.New("E_SCHEMA: -duration must be positive")
	}
	if visited["hold-final"] && holdFinal < 0 {
		return errors.New("E_SCHEMA: -hold-final must be non-negative")
	}
	phaseTiming, err := phaseFlags.timing()
	if err != nil {
		return err
	}
	groupVariants, err := parseGroupVariantFlags(groupVariantFlags)
	if err != nil {
		return err
	}
	if len(groupVariants) > 0 {
		includeVariants = true
	}
	cursorCfg, err := buildCursorConfig(cursorEnabled, cursorStyle, cursorScale, cursorTrail)
	if err != nil {
		return err
	}
	explodeCfg, err := buildExplodeConfig(explodeDur, explodeStyle, explodeReassemble, explodeFrames, explodeMaxLayers)
	if err != nil {
		return err
	}
	layerPanelCfg, err := buildLayerPanelConfig(layerPanelEnabled, layerPanelWidth, layerPanelTheme, layerPanelTitle)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var proj *timeline.ProjectData
	if mode == timeline.ModeComposed {
		proj, err = timeline.LoadProjectRevisions(ctx, fs.Arg(0), revID)
	} else {
		proj, err = timeline.LoadProject(ctx, fs.Arg(0))
	}
	if err != nil {
		return err
	}
	layers := splitLayerList(layerSpec)

	var holdMS int64
	if visited["hold-final"] {
		if holdFinal == 0 {
			holdMS = -1 // explicit zero hold
		} else {
			holdMS = holdFinal.Milliseconds()
		}
	}
	ov := overlap
	if visited["overlap"] && overlap == 0 {
		ov = -1 // explicit strict sequential (0 overlap)
	}
	guidesOpt := guides

	var tl timeline.Timeline
	switch mode {
	case timeline.ModeComposed:
		rev, err := proj.FindRevision(revID)
		if err != nil {
			return err
		}
		tl, err = timeline.Compose(rev, proj.ProjectID, timeline.ComposeOptions{
			RevisionID:      rev.ID,
			DurationMS:      duration.Milliseconds(),
			IncludeGuides:   &guidesOpt,
			IncludeVariants: includeVariants,
			HoldFinalMS:     holdMS,
			Overlap:         ov,
			LayerFilter:     layers,
			Cursor:          cursorCfg,
			Explode:         explodeCfg,
			LayerPanel:      layerPanelCfg,
			GroupVariants:   groupVariants,
			VariantSwaps:    proj.VariantSwaps,
			VariantShows:    proj.VariantShows,
			VariantLabels:   proj.VariantLabels,
			VariantOrder:    proj.VariantOrder,
			PhaseTiming:     phaseTiming,
			MaxConcurrency:  maxConcurrency,
		})
		if err != nil {
			return err
		}
	case timeline.ModeRevision:
		var durMS int64
		if visited["duration"] {
			durMS = duration.Milliseconds()
		}
		tl, err = timeline.BuildFromRevisions(proj, timeline.HistoryOptions{
			FromRevision:    fromRev,
			ToRevision:      toRev,
			DurationMS:      durMS,
			IncludeGuides:   &guidesOpt,
			IncludeVariants: includeVariants,
			HoldFinalMS:     holdMS,
			LayerFilter:     layers,
			Cursor:          cursorCfg,
			Explode:         explodeCfg,
		})
		if err != nil {
			return err
		}
	case timeline.ModeHistory:
		var durMS int64
		if visited["duration"] {
			durMS = duration.Milliseconds()
		}
		tl, err = timeline.BuildFromHistory(proj, timeline.HistoryOptions{
			FromRevision:    fromRev,
			ToRevision:      toRev,
			DurationMS:      durMS,
			IncludeGuides:   &guidesOpt,
			IncludeVariants: includeVariants,
			HoldFinalMS:     holdMS,
			LayerFilter:     layers,
			Cursor:          cursorCfg,
			Explode:         explodeCfg,
		})
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("E_SCHEMA: unsupported timeline mode %q (expected composed, revision or history)", mode)
	}
	if layerPanelCfg.Active() && !tl.LayerPanel.Active() {
		if err := timeline.ApplyLayerPanel(&tl, layerPanelCfg); err != nil {
			return err
		}
	}

	if cuesOut != "" {
		if err := saveJSONFile(cuesOut, tl.CueSheet(), overwrite); err != nil {
			return err
		}
	}

	if out == "" {
		return printJSON(tl)
	}
	if err := timeline.SaveTimeline(out, tl, overwrite); err != nil {
		return err
	}
	return printJSON(struct {
		Status          string               `json:"status"`
		Format          string               `json:"format"`
		Mode            string               `json:"mode"`
		Path            string               `json:"path"`
		CuesPath        string               `json:"cues_path,omitempty"`
		SourceRevision  string               `json:"source_revision"`
		TotalDurationMS int64                `json:"total_duration_ms"`
		Stages          int                  `json:"stage_count"`
		Events          int                  `json:"event_count"`
		DurationSource  string               `json:"duration_source"`
		StageTable      []timeline.StagePace `json:"stages,omitempty"`
	}{
		Status:          "ok",
		Format:          tl.Format,
		Mode:            tl.Mode,
		Path:            out,
		CuesPath:        cuesOut,
		SourceRevision:  tl.SourceRevision,
		TotalDurationMS: tl.TotalDurationMS,
		Stages:          len(tl.Stages),
		Events:          len(tl.Events),
		DurationSource:  durationSource(visited["duration"]),
		StageTable:      tl.StagePaces(),
	})
}

func runPaintingTimelineHistory(args []string) error {
	fs := flag.NewFlagSet("painting-timeline history", flag.ContinueOnError)
	var fromRev, toRev, layerSpec, out, explodeStyle, cursorStyle string
	var duration, explodeDur time.Duration
	var explodeMaxLayers int
	var cursorScale float64
	var raw, guides, includeVariants, overwrite, explodeReassemble, explodeFrames, cursorEnabled, cursorTrail bool
	timeout := 30 * time.Second

	fs.BoolVar(&raw, "raw", false, "emit raw recorded history journal and revision summary")
	fs.StringVar(&fromRev, "from", "", "start revision")
	fs.StringVar(&toRev, "to", "", "end revision")
	fs.DurationVar(&duration, "duration", 0, "target timeline duration (0 = auto)")
	fs.BoolVar(&guides, "guides", true, "include construction guides")
	fs.BoolVar(&includeVariants, "include-variants", false, "include alternate variant/pose layers in 2.5D explode")
	fs.StringVar(&layerSpec, "layer", "", "comma-separated layer IDs filter")
	fs.BoolVar(&cursorEnabled, "cursor", false, "render a live painting brush cursor tracking the active stroke tip")
	fs.StringVar(&cursorStyle, "cursor-style", timeline.CursorStyleBrush, "brush, pen or ring")
	fs.Float64Var(&cursorScale, "cursor-scale", timeline.DefaultCursorScale, "cursor size scale in [0.4, 3.0]")
	fs.BoolVar(&cursorTrail, "cursor-trail", true, "draw a subtle fading pigment trail behind the moving cursor")
	fs.DurationVar(&explodeDur, "explode", 0, "optional post-painting 2.5D exploded-layer outro duration")
	fs.StringVar(&explodeStyle, "explode-style", timeline.ExplodeStyleIsometric, "isometric, horizontal, cascade, sweep or shelf")
	fs.BoolVar(&explodeReassemble, "explode-reassemble", true, "reassemble exploded layers back into the finished painting")
	fs.BoolVar(&explodeFrames, "explode-frames", true, "render delicate cel card frames and soft shadows during explode")
	fs.IntVar(&explodeMaxLayers, "explode-max-layers", 0, "coalesce exploded layers into at most N balanced sheets (0 = all visible layers)")
	fs.StringVar(&out, "out", "", "optional output JSON file")
	fs.BoolVar(&overwrite, "overwrite", false, "allow overwriting existing output file")
	fs.DurationVar(&timeout, "timeout", timeout, "time limit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("E_SCHEMA: painting-timeline history expects 1 positional argument (PROJECT)")
	}
	if timeout <= 0 {
		return errors.New("E_SCHEMA: timeout must be positive")
	}
	visited := visitedFlags(fs)
	if visited["duration"] && duration < 0 {
		return errors.New("E_SCHEMA: -duration must be non-negative")
	}
	cursorCfg, err := buildCursorConfig(cursorEnabled, cursorStyle, cursorScale, cursorTrail)
	if err != nil {
		return err
	}
	explodeCfg, err := buildExplodeConfig(explodeDur, explodeStyle, explodeReassemble, explodeFrames, explodeMaxLayers)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	proj, err := timeline.LoadProject(ctx, fs.Arg(0))
	if err != nil {
		return err
	}

	if raw {
		type revSummary struct {
			ID     string      `json:"id"`
			Parent string      `json:"parent,omitempty"`
			Layers int         `json:"layer_count"`
			Marks  int         `json:"mark_count"`
			Edit   *pilot.Edit `json:"edit,omitempty"`
		}
		revs := make([]revSummary, len(proj.Revisions))
		for i, r := range proj.Revisions {
			revs[i] = revSummary{
				ID:     r.ID,
				Parent: r.Parent,
				Layers: len(r.Layers),
				Marks:  len(r.Frozen),
				Edit:   r.Edit,
			}
		}
		payload := struct {
			ProjectID      string                    `json:"project_id,omitempty"`
			RevisionCount  int                       `json:"revision_count"`
			HasJournal     bool                      `json:"has_journal"`
			Revisions      []revSummary              `json:"revisions"`
			HistoryRecords []workspace.HistoryRecord `json:"history_records,omitempty"`
		}{
			ProjectID:      proj.ProjectID,
			RevisionCount:  len(proj.Revisions),
			HasJournal:     len(proj.History) > 0,
			Revisions:      revs,
			HistoryRecords: proj.History,
		}
		if out == "" {
			return printJSON(payload)
		}
		if err := saveJSONFile(out, payload, overwrite); err != nil {
			return err
		}
		return printJSON(struct {
			Status        string `json:"status"`
			Path          string `json:"path"`
			RevisionCount int    `json:"revision_count"`
			RecordCount   int    `json:"record_count"`
		}{"ok", out, len(proj.Revisions), len(proj.History)})
	}

	guidesOpt := guides
	tl, err := timeline.BuildFromHistory(proj, timeline.HistoryOptions{
		FromRevision:    fromRev,
		ToRevision:      toRev,
		DurationMS:      duration.Milliseconds(),
		IncludeGuides:   &guidesOpt,
		IncludeVariants: includeVariants,
		LayerFilter:     splitLayerList(layerSpec),
		Cursor:          cursorCfg,
		Explode:         explodeCfg,
	})
	if err != nil {
		return err
	}
	if out == "" {
		return printJSON(tl)
	}
	if err := timeline.SaveTimeline(out, tl, overwrite); err != nil {
		return err
	}
	return printJSON(struct {
		Status          string `json:"status"`
		Format          string `json:"format"`
		Mode            string `json:"mode"`
		Path            string `json:"path"`
		SourceRevision  string `json:"source_revision"`
		TotalDurationMS int64  `json:"total_duration_ms"`
		Stages          int    `json:"stage_count"`
		Events          int    `json:"event_count"`
	}{"ok", tl.Format, tl.Mode, out, tl.SourceRevision, tl.TotalDurationMS, len(tl.Stages), len(tl.Events)})
}

func runPaintingReplay(args []string) error {
	fs := flag.NewFlagSet("painting-replay", flag.ContinueOnError)
	var mode, timelineFile, revID, fromRev, toRev, layerSpec, resolution, matte, out, explodeStyle, cursorStyle string
	var layerPanelTheme, layerPanelTitle string
	var duration, atTime, explodeDur time.Duration
	var fps, scale, crf, explodeMaxLayers, layerPanelWidth int
	var progress, musicGain, cursorScale, maxConcurrency float64
	var music, hwEncode, gpuMode string
	var guides, includeVariants, overwrite, explodeReassemble, explodeFrames, cursorEnabled, cursorTrail, layerPanelEnabled bool
	var motionModel, motionTake, motionCanvas string
	var motionDuration, motionBlend time.Duration
	var motionLoop int
	var motionPhysics bool
	var phaseFlags phaseFlagValues
	timeout := 5 * time.Minute

	fs.StringVar(&mode, "mode", timeline.ModeComposed, "composed, revision or history (ignored when -timeline is set)")
	fs.StringVar(&timelineFile, "timeline", "", "optional path to an existing painting-timeline.json")
	fs.StringVar(&revID, "rev", "", "target revision for composed mode")
	fs.StringVar(&fromRev, "from", "", "start revision for revision or history mode")
	fs.StringVar(&toRev, "to", "", "end revision for revision or history mode")
	fs.StringVar(&layerSpec, "layer", "", "comma-separated layer IDs filter")
	fs.BoolVar(&guides, "guides", true, "override construction guide visibility")
	fs.BoolVar(&includeVariants, "include-variants", false, "draw alternate variant/pose layers in a dedicated variants stage and include them in 2.5D explode")
	fs.BoolVar(&cursorEnabled, "cursor", false, "render a live painting brush cursor tracking the active stroke tip")
	fs.StringVar(&cursorStyle, "cursor-style", timeline.CursorStyleBrush, "brush, pen or ring")
	fs.Float64Var(&cursorScale, "cursor-scale", timeline.DefaultCursorScale, "cursor size scale in [0.4, 3.0]")
	fs.BoolVar(&cursorTrail, "cursor-trail", true, "draw a subtle fading pigment trail behind the moving cursor")
	fs.DurationVar(&duration, "duration", 0, "output video duration (0 = use timeline duration); for an auto-generated timeline it also seeds the painting duration (0 = derive it from the artwork)")
	fs.Float64Var(&maxConcurrency, "max-concurrency", timeline.DefaultMaxConcurrency, "strokes allowed in flight at once when the painting duration is derived (>= 1)")
	fs.DurationVar(&explodeDur, "explode", 0, "optional post-painting 2.5D exploded-layer outro duration (e.g. 10s)")
	fs.StringVar(&explodeStyle, "explode-style", timeline.ExplodeStyleIsometric, "isometric, horizontal, cascade, sweep or shelf")
	fs.BoolVar(&explodeReassemble, "explode-reassemble", true, "reassemble exploded layers back into the finished painting")
	fs.BoolVar(&explodeFrames, "explode-frames", true, "render delicate cel card frames and soft shadows during explode")
	fs.IntVar(&explodeMaxLayers, "explode-max-layers", 0, "coalesce exploded layers into at most N balanced sheets (0 = all visible layers)")
	fs.BoolVar(&layerPanelEnabled, "layer-panel", false, "render a live right-side layer stack panel showing active and all layers")
	fs.IntVar(&layerPanelWidth, "layer-panel-width", 0, "right-side layer panel width in pixels (0 = auto)")
	fs.StringVar(&layerPanelTheme, "layer-panel-theme", "", "right-side layer panel theme: light or dark")
	fs.StringVar(&layerPanelTitle, "layer-panel-title", "", "optional title shown in the right-side layer panel header")
	fs.IntVar(&fps, "fps", timeline.DefaultFPS, "frames per second (1..120)")
	fs.StringVar(&resolution, "resolution", "native", "native, 720p, 1080p, 4k or WxH")
	fs.IntVar(&scale, "scale", 0, "raster scale 1..4 (0 = auto)")
	fs.StringVar(&matte, "matte", "", "background matte #RRGGBB (default #fffcf3 for MP4, transparent for PNG)")
	fs.IntVar(&crf, "crf", timeline.DefaultCRF, "H.264 CRF quality (0..51)")
	fs.StringVar(&hwEncode, "hw-encode", timeline.HardwareEncodeAuto, "hardware H.264 encoding: auto (NVENC/QSV/AMF if working, else libx264), on (require hardware) or off (libx264); default honors "+timeline.HardwareEncodeEnv)
	fs.StringVar(&gpuMode, "gpu", "auto", "GPU layer-effect acceleration: auto, on or off (default honors "+gpuRenderModeEnv+")")
	fs.DurationVar(&atTime, "at", 0, "render single PNG frame at timestamp")
	fs.Float64Var(&progress, "progress", 0, "render single PNG frame at normalized progress in [0, 1]")
	fs.StringVar(&out, "out", "", "output .mp4 (or .png with -at / -progress)")
	fs.StringVar(&music, "music", "", "optional audio file to mux into the exported video (e.g. painting-soundtrack synth output)")
	fs.Float64Var(&musicGain, "music-gain", 0, "audio gain in [0, 4] when -music is set (0 keeps the source level)")
	fs.StringVar(&motionModel, "motion", "", "append an Inochi2D motion preview after the painting and explode frames (path to MODEL.inp or PET.dzpet)")
	fs.StringVar(&motionTake, "motion-take", "", "inochi timeline JSON driving the motion preview")
	fs.DurationVar(&motionDuration, "motion-duration", 0, "motion preview duration (0 = play the take -motion-loop times)")
	fs.IntVar(&motionLoop, "motion-loop", 1, "repeat the take N times when -motion-duration is not set")
	fs.StringVar(&motionCanvas, "motion-canvas", "", "model-space canvas WxH that must fill the viewport (default: the model bounds)")
	fs.BoolVar(&motionPhysics, "motion-physics", false, "enable Inochi2D physics drivers during the motion preview (off keeps the preview reproducible from the take)")
	fs.DurationVar(&motionBlend, "motion-blend", 500*time.Millisecond, "ease the pose in from the model default and crossfade from the last painting frame over this long")
	fs.BoolVar(&overwrite, "overwrite", false, "allow overwriting existing output file")
	fs.DurationVar(&timeout, "timeout", timeout, "time limit")
	registerPhaseFlags(fs, &phaseFlags)

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("E_SCHEMA: painting-replay expects 1 positional argument (PROJECT)")
	}
	if out == "" {
		return errors.New("E_SCHEMA: painting-replay requires -out FILE")
	}
	if timeout <= 0 {
		return errors.New("E_SCHEMA: timeout must be positive")
	}
	visited := visitedFlags(fs)
	if music != "" && (visited["at"] || visited["progress"]) {
		return errors.New("E_SCHEMA: -music requires a video export (remove -at / -progress)")
	}
	if visited["at"] && visited["progress"] {
		return errors.New("E_SCHEMA: choose either -at or -progress, not both")
	}
	if visited["at"] && atTime < 0 {
		return errors.New("E_SCHEMA: -at must be non-negative")
	}
	if visited["progress"] && (progress < 0 || progress > 1) {
		return errors.New("E_SCHEMA: -progress must be in [0, 1]")
	}
	if visited["duration"] && duration <= 0 {
		return errors.New("E_SCHEMA: -duration must be positive")
	}
	hwEncode = strings.ToLower(strings.TrimSpace(hwEncode))
	if !slices.Contains(timeline.HardwareEncodeModes(), hwEncode) {
		return fmt.Errorf("E_SCHEMA: -hw-encode must be auto, on or off, got %q", hwEncode)
	}
	if !visited["hw-encode"] && os.Getenv(timeline.HardwareEncodeEnv) != "" {
		hwEncode = "" // let the environment override the CLI default
	}
	if visited["gpu"] {
		if err := setGPURenderMode(gpuMode); err != nil {
			return err
		}
	}
	phaseTiming, err := phaseFlags.timing()
	if err != nil {
		return err
	}
	cursorCfg, err := buildCursorConfig(cursorEnabled, cursorStyle, cursorScale, cursorTrail)
	if err != nil {
		return err
	}
	explodeCfg, err := buildExplodeConfig(explodeDur, explodeStyle, explodeReassemble, explodeFrames, explodeMaxLayers)
	if err != nil {
		return err
	}
	layerPanelCfg, err := buildLayerPanelConfig(layerPanelEnabled, layerPanelWidth, layerPanelTheme, layerPanelTitle)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	layers := splitLayerList(layerSpec)

	var proj *timeline.ProjectData
	var tl timeline.Timeline
	if timelineFile != "" {
		if phaseFlags.visited(fs) {
			return errors.New("E_SCHEMA: phase timing flags require an auto-generated timeline (omit -timeline)")
		}
		tl, err = timeline.LoadTimeline(timelineFile)
		if err != nil {
			return err
		}
		if tl.Mode == timeline.ModeComposed && tl.BaseRevision == "" && tl.RevisionRange == nil {
			proj, err = timeline.LoadProjectRevisions(ctx, fs.Arg(0), tl.SourceRevision)
		} else {
			proj, err = timeline.LoadProject(ctx, fs.Arg(0))
		}
		if err != nil {
			return err
		}
		if visited["include-variants"] {
			tl.IncludeVariants = includeVariants
		}
		if visited["cursor"] {
			if err := timeline.ApplyCursor(&tl, cursorCfg); err != nil {
				return err
			}
		} else if tl.Cursor.Active() && (visited["cursor-style"] || visited["cursor-scale"] || visited["cursor-trail"]) {
			cp := *tl.Cursor
			if visited["cursor-style"] {
				cp.Style = cursorStyle
			}
			if visited["cursor-scale"] {
				cp.Scale = cursorScale
			}
			if visited["cursor-trail"] {
				v := cursorTrail
				cp.ShowTrail = &v
			}
			if err := timeline.ApplyCursor(&tl, &cp); err != nil {
				return err
			}
		}
		if visited["explode"] {
			if err := timeline.ApplyExplode(&tl, explodeCfg); err != nil {
				return err
			}
		} else if tl.Explode.Enabled() && (visited["explode-style"] || visited["explode-reassemble"] || visited["explode-frames"] || visited["explode-max-layers"]) {
			cp := *tl.Explode
			if visited["explode-style"] {
				cp.Style = explodeStyle
			}
			if visited["explode-reassemble"] {
				v := explodeReassemble
				cp.Reassemble = &v
			}
			if visited["explode-frames"] {
				v := explodeFrames
				cp.CardFrame = &v
			}
			if visited["explode-max-layers"] {
				cp.MaxLayers = explodeMaxLayers
			}
			if err := timeline.ApplyExplode(&tl, &cp); err != nil {
				return err
			}
		}
		if visited["layer-panel"] {
			if err := timeline.ApplyLayerPanel(&tl, layerPanelCfg); err != nil {
				return err
			}
		} else if tl.LayerPanel.Active() && (visited["layer-panel-width"] || visited["layer-panel-theme"] || visited["layer-panel-title"]) {
			cp := *tl.LayerPanel
			if visited["layer-panel-width"] {
				cp.WidthPx = layerPanelWidth
			}
			if visited["layer-panel-theme"] {
				cp.Theme = layerPanelTheme
			}
			if visited["layer-panel-title"] {
				cp.Title = layerPanelTitle
			}
			if err := timeline.ApplyLayerPanel(&tl, &cp); err != nil {
				return err
			}
		}
	} else {
		if mode == timeline.ModeComposed {
			proj, err = timeline.LoadProjectRevisions(ctx, fs.Arg(0), revID)
		} else {
			proj, err = timeline.LoadProject(ctx, fs.Arg(0))
		}
		if err != nil {
			return err
		}
		var guidesOpt *bool
		if visited["guides"] {
			g := guides
			guidesOpt = &g
		}
		genDurMS := duration.Milliseconds()
		switch mode {
		case timeline.ModeComposed:
			rev, err := proj.FindRevision(revID)
			if err != nil {
				return err
			}
			tl, err = timeline.Compose(rev, proj.ProjectID, timeline.ComposeOptions{
				RevisionID:      rev.ID,
				DurationMS:      genDurMS,
				IncludeGuides:   guidesOpt,
				IncludeVariants: includeVariants,
				LayerFilter:     layers,
				Cursor:          cursorCfg,
				Explode:         explodeCfg,
				LayerPanel:      layerPanelCfg,
				VariantSwaps:    proj.VariantSwaps,
				VariantShows:    proj.VariantShows,
				VariantLabels:   proj.VariantLabels,
				VariantOrder:    proj.VariantOrder,
				PhaseTiming:     phaseTiming,
				MaxConcurrency:  maxConcurrency,
			})
			if err != nil {
				return err
			}
		case timeline.ModeRevision:
			tl, err = timeline.BuildFromRevisions(proj, timeline.HistoryOptions{
				FromRevision:    fromRev,
				ToRevision:      toRev,
				DurationMS:      genDurMS,
				IncludeGuides:   guidesOpt,
				IncludeVariants: includeVariants,
				LayerFilter:     layers,
				Cursor:          cursorCfg,
				Explode:         explodeCfg,
			})
			if err != nil {
				return err
			}
		case timeline.ModeHistory:
			tl, err = timeline.BuildFromHistory(proj, timeline.HistoryOptions{
				FromRevision:    fromRev,
				ToRevision:      toRev,
				DurationMS:      genDurMS,
				IncludeGuides:   guidesOpt,
				IncludeVariants: includeVariants,
				LayerFilter:     layers,
				Cursor:          cursorCfg,
				Explode:         explodeCfg,
			})
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("E_SCHEMA: unsupported replay mode %q", mode)
		}
		if layerPanelCfg.Active() && !tl.LayerPanel.Active() {
			if err := timeline.ApplyLayerPanel(&tl, layerPanelCfg); err != nil {
				return err
			}
		}
	}

	var showGuides *bool
	if visited["guides"] {
		g := guides
		showGuides = &g
	}
	renderScale := scale
	if renderScale == 0 {
		renderScale = 1
	}

	singleFrame := visited["at"] || visited["progress"]
	if singleFrame && motionModel != "" {
		return errors.New("E_SCHEMA: -motion needs a video export; it cannot be combined with -at or -progress")
	}
	if singleFrame {
		if !strings.EqualFold(filepath.Ext(out), ".png") {
			return errors.New("E_SCHEMA: single-frame render (-at or -progress) requires a .png output path")
		}
		engine, err := timeline.NewPlaybackEngine(proj, tl, timeline.PlaybackOptions{
			Scale:       renderScale,
			LayerFilter: layers,
			ShowGuides:  showGuides,
		})
		if err != nil {
			return err
		}
		var img *image.NRGBA
		var info timeline.FrameInfo
		resNorm := strings.ToLower(strings.TrimSpace(resolution))
		useViewport := (visited["resolution"] && resNorm != "" && resNorm != "native") || tl.LayerPanel.Active()
		if useViewport {
			cw, ch := engine.CanvasSize()
			resSpec := resolution
			if (resNorm == "" || resNorm == "native") && tl.LayerPanel.Active() {
				resSpec = "1080p"
			}
			vpW, vpH, err := timeline.ParseResolution(resSpec, cw, ch)
			if err != nil {
				return err
			}
			var matteColor color.NRGBA
			matteSpec := matte
			if matteSpec == "" && tl.LayerPanel.Active() {
				matteSpec = timeline.DefaultMatteColor
			}
			if matteSpec != "" {
				matteColor, err = parseMatteNRGBA(matteSpec)
				if err != nil {
					return err
				}
			}
			sampleMS := atTime.Milliseconds()
			if visited["progress"] {
				sampleMS = int64(float64(tl.TotalDurationMS)*progress + 0.5)
				if progress >= 1.0 {
					sampleMS = tl.TotalDurationMS
				}
			}
			img, info, err = engine.RenderViewportAt(ctx, sampleMS, vpW, vpH, matteColor)
			if err != nil {
				return err
			}
		} else {
			if visited["at"] {
				img, info, err = engine.RenderAt(ctx, atTime.Milliseconds())
			} else {
				img, info, err = engine.RenderNormalized(ctx, progress)
			}
			if err != nil {
				return err
			}
			if matte != "" {
				img, err = flattenPNGOverMatte(img, matte)
				if err != nil {
					return err
				}
			}
		}
		var encoded bytes.Buffer
		if err := pilot.EncodePNG(&encoded, img); err != nil {
			return err
		}
		if err := saveBytesFile(out, encoded.Bytes(), overwrite); err != nil {
			return err
		}
		return printJSON(struct {
			Status     string             `json:"status"`
			File       string             `json:"file"`
			SHA256     string             `json:"blob_sha256"`
			Mode       string             `json:"mode"`
			RevisionID string             `json:"revision_id"`
			Size       [2]int             `json:"size"`
			Frame      timeline.FrameInfo `json:"frame"`
		}{
			Status:     "ok",
			File:       out,
			SHA256:     fmt.Sprintf("%x", sha256.Sum256(encoded.Bytes())),
			Mode:       tl.Mode,
			RevisionID: tl.SourceRevision,
			Size:       [2]int{img.Bounds().Dx(), img.Bounds().Dy()},
			Frame:      info,
		})
	}

	engine, err := timeline.NewPlaybackEngine(proj, tl, timeline.PlaybackOptions{
		Scale:       renderScale,
		LayerFilter: layers,
		ShowGuides:  showGuides,
	})
	if err != nil {
		return err
	}
	// When -duration was given together with -explode on an auto-generated timeline,
	// tl.TotalDurationMS already includes paintDuration + explodeDuration; don't compress it back!
	exportDur := duration
	if timelineFile == "" && explodeCfg != nil {
		exportDur = 0
	}
	var motionPost *timeline.PostSegment
	if motionModel != "" {
		matteRGB, err := timeline.ParseMatteRGB(matte)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: matte color: %w", err)
		}
		canvasW, canvasH := 0, 0
		if motionCanvas != "" {
			if canvasW, canvasH, err = motionpreview.ParseCanvasSpec(motionCanvas); err != nil {
				return err
			}
		}
		if motionPost, err = motionpreview.Build(ctx, motionpreview.Options{
			Model: motionModel, Take: motionTake, Duration: motionDuration, Loop: motionLoop,
			Physics: motionPhysics, CanvasW: canvasW, CanvasH: canvasH,
			Blend: motionpreview.BlendFrames(motionBlend, fps), FPS: fps, MatteRGB: matteRGB,
		}); err != nil {
			return err
		}
	}
	report, err := timeline.ExportVideo(ctx, engine, timeline.VideoExportOptions{
		Out:            out,
		Duration:       exportDur,
		FPS:            fps,
		Resolution:     resolution,
		Scale:          scale,
		MatteColor:     matte,
		CRF:            crf,
		Overwrite:      overwrite,
		HardwareEncode: hwEncode,
		Post:           motionPost,
	})
	if err != nil {
		return err
	}
	if music == "" {
		return printJSON(report)
	}
	if err := muxMusicInto(ctx, out, music, musicGain); err != nil {
		return err
	}
	if data, readErr := os.ReadFile(out); readErr == nil {
		report.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return printJSON(struct {
		timeline.VideoExportReport
		Music     string  `json:"music"`
		MusicGain float64 `json:"music_gain,omitempty"`
	}{report, music, musicGain})
}

// muxMusicInto muxes an audio track into an exported replay video in place.
func muxMusicInto(ctx context.Context, videoPath, musicPath string, gain float64) error {
	tmp := filepath.Join(filepath.Dir(videoPath), "."+filepath.Base(videoPath)+".music.mp4")
	defer os.Remove(tmp)
	if err := soundtrack.Mux(ctx, soundtrack.MuxOptions{
		Video:     videoPath,
		Audio:     musicPath,
		Out:       tmp,
		Gain:      gain,
		Overwrite: true,
	}); err != nil {
		return err
	}
	return os.Rename(tmp, videoPath)
}

func visitedFlags(fs *flag.FlagSet) map[string]bool {
	m := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { m[f.Name] = true })
	return m
}

// stringListFlag collects repeated and/or comma-separated flag values.
type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }

func (s *stringListFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			*s = append(*s, trimmed)
		}
	}
	return nil
}

// mergeListFlag collects repeated phase-merge groups; ';' separates groups inside one occurrence.
type mergeListFlag []string

func (m *mergeListFlag) String() string { return strings.Join(*m, ";") }

func (m *mergeListFlag) Set(v string) error {
	for _, part := range strings.Split(v, ";") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			*m = append(*m, trimmed)
		}
	}
	return nil
}

type rawStringListFlag []string

func (f *rawStringListFlag) String() string { return strings.Join(*f, "; ") }
func (f *rawStringListFlag) Set(val string) error {
	if s := strings.TrimSpace(val); s != "" {
		*f = append(*f, s)
	}
	return nil
}

func parseGroupVariantFlags(specs []string) ([]timeline.GroupVariant, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := make([]timeline.GroupVariant, 0, len(specs))
	for _, spec := range specs {
		parts := strings.Split(spec, "|")
		header := strings.TrimSpace(parts[0])
		if header == "" {
			return nil, fmt.Errorf("E_SCHEMA: -group-variant expects NAME[=LABEL]|show=g1,g2[|hide=g3,g4], got %q", spec)
		}
		name, label, hasLabel := strings.Cut(header, "=")
		name = strings.TrimSpace(name)
		label = strings.TrimSpace(label)
		if name == "" {
			return nil, fmt.Errorf("E_SCHEMA: -group-variant missing slot name in %q", spec)
		}
		if !hasLabel {
			label = ""
		}
		gv := timeline.GroupVariant{Name: name, Label: label}
		for _, part := range parts[1:] {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key, val, ok := strings.Cut(part, "=")
			if !ok {
				return nil, fmt.Errorf("E_SCHEMA: -group-variant expects key=value segment in %q, got %q", spec, part)
			}
			switch strings.TrimSpace(key) {
			case "show":
				gv.ShowGroups = splitLayerList(val)
			case "hide":
				gv.HideGroups = splitLayerList(val)
			default:
				return nil, fmt.Errorf("E_SCHEMA: -group-variant unknown segment %q in %q (use show= or hide=)", key, spec)
			}
		}
		if len(gv.ShowGroups) == 0 {
			return nil, fmt.Errorf("E_SCHEMA: -group-variant %q requires show=g1,g2", spec)
		}
		out = append(out, gv)
	}
	return out, nil
}

// phaseFlagValues holds the manual step-timing flags shared by painting-timeline and painting-replay.
type phaseFlagValues struct {
	durations    stringListFlag
	merges       mergeListFlag
	autoCompress bool
	scale        float64
	opacity      float64
	ratio        float64
}

const phaseFlagUsage = "step ids: guides, structure, lineart, base_fills, shadows, textures, highlights, variants, reveal"

func registerPhaseFlags(fs *flag.FlagSet, v *phaseFlagValues) {
	fs.Var(&v.durations, "phase-duration", "pin a step length, e.g. -phase-duration lineart=8s -phase-duration highlights=10% (repeatable; "+phaseFlagUsage+")")
	fs.Var(&v.merges, "phase-merge", "compress adjacent steps into one stage, e.g. -phase-merge textures+highlights (repeatable; ';' separates groups)")
	fs.BoolVar(&v.autoCompress, "auto-compress", false, "auto-detect inconspicuous steps (mostly low-opacity marks) and compress them")
	fs.Float64Var(&v.scale, "compress-scale", timeline.DefaultCompressScale, "time scale in (0, 1] applied to compressed step groups")
	fs.Float64Var(&v.opacity, "compress-opacity", timeline.DefaultCompressOpacity, "marks below this opacity in [0, 1] count as inconspicuous")
	fs.Float64Var(&v.ratio, "compress-ratio", timeline.DefaultCompressRatio, "a step is compressed once this share in [0, 1] of its weight is inconspicuous")
}

func (v *phaseFlagValues) visited(fs *flag.FlagSet) bool {
	seen := visitedFlags(fs)
	return seen["phase-duration"] || seen["phase-merge"] || seen["auto-compress"] ||
		seen["compress-scale"] || seen["compress-opacity"] || seen["compress-ratio"]
}

func (v *phaseFlagValues) timing() (timeline.PhaseTiming, error) {
	pt := timeline.PhaseTiming{
		AutoCompress:    v.autoCompress,
		CompressScale:   v.scale,
		CompressOpacity: v.opacity,
		CompressRatio:   v.ratio,
	}
	if !(v.scale > 0 && v.scale <= 1) {
		return pt, errors.New("E_SCHEMA: -compress-scale must be in (0, 1]")
	}
	if !(v.opacity > 0 && v.opacity <= 1) {
		return pt, errors.New("E_SCHEMA: -compress-opacity must be in (0, 1]")
	}
	if !(v.ratio > 0 && v.ratio <= 1) {
		return pt, errors.New("E_SCHEMA: -compress-ratio must be in (0, 1]")
	}

	for _, spec := range v.durations {
		id, raw, ok := strings.Cut(spec, "=")
		id = strings.TrimSpace(id)
		raw = strings.TrimSpace(raw)
		if !ok || id == "" || raw == "" {
			return pt, fmt.Errorf("E_SCHEMA: -phase-duration expects id=VALUE, got %q", spec)
		}
		if strings.HasSuffix(raw, "%") {
			pct, err := strconv.ParseFloat(strings.TrimSuffix(raw, "%"), 64)
			if err != nil || !(pct > 0 && pct <= 100) {
				return pt, fmt.Errorf("E_SCHEMA: -phase-duration %q: percentage must be in (0, 100]", spec)
			}
			if pt.Shares == nil {
				pt.Shares = make(map[string]float64)
			}
			if _, dup := pt.Shares[id]; dup {
				return pt, fmt.Errorf("E_SCHEMA: -phase-duration: phase %q pinned twice", id)
			}
			pt.Shares[id] = pct / 100
			continue
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return pt, fmt.Errorf("E_SCHEMA: -phase-duration %q: expected a positive duration (8s, 1500ms) or percentage (25%%)", spec)
		}
		if pt.Durations == nil {
			pt.Durations = make(map[string]int64)
		}
		if _, dup := pt.Durations[id]; dup {
			return pt, fmt.Errorf("E_SCHEMA: -phase-duration: phase %q pinned twice", id)
		}
		pt.Durations[id] = d.Milliseconds()
	}

	for _, spec := range v.merges {
		fields := strings.FieldsFunc(spec, func(r rune) bool { return r == '+' || r == ',' })
		ids := make([]string, 0, len(fields))
		for _, f := range fields {
			if id := strings.TrimSpace(f); id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) < 2 {
			return pt, fmt.Errorf("E_SCHEMA: -phase-merge expects at least 2 phases joined by '+', got %q", spec)
		}
		pt.Merge = append(pt.Merge, ids)
	}
	return pt, nil
}

// durationSource labels whether the timeline length came from the artwork or from a pin.
func durationSource(pinned bool) string {
	if pinned {
		return "pinned"
	}
	return "auto"
}

func splitLayerList(spec string) []string {
	if strings.TrimSpace(spec) == "" {
		return nil
	}
	parts := strings.Split(spec, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func saveJSONFile(path string, v any, overwrite bool) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return saveBytesFile(path, append(data, '\n'), overwrite)
}

func saveBytesFile(path string, data []byte, overwrite bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE
	if overwrite {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		if !overwrite {
			_ = os.Remove(path)
		}
		return err
	}
	return nil
}

func buildCursorConfig(enabled bool, style string, scale float64, trail bool) (*timeline.CursorConfig, error) {
	tr := trail
	cfg := &timeline.CursorConfig{
		Enabled:   enabled,
		Style:     style,
		Scale:     scale,
		ShowTrail: &tr,
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}
	return cfg, nil
}

func buildExplodeConfig(dur time.Duration, style string, reassemble, frames bool, maxLayers int) (*timeline.ExplodeConfig, error) {
	if dur < 0 {
		return nil, errors.New("E_SCHEMA: -explode must be non-negative")
	}
	if maxLayers < 0 {
		return nil, errors.New("E_SCHEMA: -explode-max-layers must be non-negative")
	}
	if dur == 0 {
		return nil, nil
	}
	r := reassemble
	f := frames
	cfg := &timeline.ExplodeConfig{
		DurationMS: dur.Milliseconds(),
		Style:      style,
		Reassemble: &r,
		CardFrame:  &f,
		MaxLayers:  maxLayers,
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func buildLayerPanelConfig(enabled bool, width int, theme, title string) (*timeline.LayerPanelConfig, error) {
	if !enabled {
		return nil, nil
	}
	cfg := &timeline.LayerPanelConfig{
		Enabled: true,
		WidthPx: width,
		Theme:   theme,
		Title:   title,
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func parseMatteNRGBA(hex string) (color.NRGBA, error) {
	if len(hex) != 7 || hex[0] != '#' {
		return color.NRGBA{}, fmt.Errorf("E_SCHEMA: expected #RRGGBB matte color, got %q", hex)
	}
	rgb, err := strconv.ParseUint(hex[1:], 16, 24)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("E_SCHEMA: invalid matte color %q", hex)
	}
	return color.NRGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8 & 255), B: uint8(rgb & 255), A: 255}, nil
}

func flattenPNGOverMatte(src *image.NRGBA, hex string) (*image.NRGBA, error) {
	if len(hex) != 7 || hex[0] != '#' {
		return nil, fmt.Errorf("E_SCHEMA: expected #RRGGBB matte color, got %q", hex)
	}
	rgb, err := strconv.ParseUint(hex[1:], 16, 24)
	if err != nil {
		return nil, fmt.Errorf("E_SCHEMA: invalid matte color %q", hex)
	}
	mR, mG, mB := uint32(rgb>>16), uint32(rgb>>8&255), uint32(rgb&255)
	dst := image.NewNRGBA(src.Bounds())
	for y := src.Rect.Min.Y; y < src.Rect.Max.Y; y++ {
		for x := src.Rect.Min.X; x < src.Rect.Max.X; x++ {
			c := src.NRGBAAt(x, y)
			a := uint32(c.A)
			inv := 255 - a
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8((uint32(c.R)*a + mR*inv + 127) / 255),
				G: uint8((uint32(c.G)*a + mG*inv + 127) / 255),
				B: uint8((uint32(c.B)*a + mB*inv + 127) / 255),
				A: 255,
			})
		}
	}
	return dst, nil
}
