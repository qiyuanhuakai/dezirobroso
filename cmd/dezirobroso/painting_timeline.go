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
	"strconv"
	"strings"
	"syscall"
	"time"

	"dezirobroso/internal/pilot"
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
	var mode, revID, fromRev, toRev, layerSpec, out, cuesOut, explodeStyle string
	var duration, holdFinal, explodeDur time.Duration
	var overlap float64
	var guides, overwrite, explodeReassemble, explodeFrames bool
	timeout := 30 * time.Second

	fs.StringVar(&mode, "mode", timeline.ModeComposed, "composed, revision or history")
	fs.StringVar(&revID, "rev", "", "target revision for composed mode (default current)")
	fs.StringVar(&fromRev, "from", "", "start revision for revision or history mode")
	fs.StringVar(&toRev, "to", "", "end revision for revision or history mode")
	fs.DurationVar(&duration, "duration", 15*time.Second, "target timeline duration")
	fs.DurationVar(&holdFinal, "hold-final", 1500*time.Millisecond, "final reveal hold duration")
	fs.Float64Var(&overlap, "overlap", timeline.DefaultOverlap, "stroke overlap ratio in [0, 0.5]")
	fs.BoolVar(&guides, "guides", true, "include construction guides early and hide at reveal")
	fs.StringVar(&layerSpec, "layer", "", "comma-separated layer IDs filter")
	fs.DurationVar(&explodeDur, "explode", 0, "optional post-painting 2.5D exploded-layer outro duration (e.g. 10s)")
	fs.StringVar(&explodeStyle, "explode-style", timeline.ExplodeStyleIsometric, "isometric, horizontal or cascade")
	fs.BoolVar(&explodeReassemble, "explode-reassemble", true, "reassemble exploded layers back into the finished painting")
	fs.BoolVar(&explodeFrames, "explode-frames", true, "render delicate cel card frames and soft shadows during explode")
	fs.StringVar(&out, "out", "", "optional output painting-timeline.json file")
	fs.StringVar(&cuesOut, "cues-out", "", "optional output cue-sheet JSON file for audio/promo sync")
	fs.BoolVar(&overwrite, "overwrite", false, "allow overwriting existing output files")
	fs.DurationVar(&timeout, "timeout", timeout, "time limit")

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
	explodeCfg, err := buildExplodeConfig(explodeDur, explodeStyle, explodeReassemble, explodeFrames)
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
			RevisionID:    rev.ID,
			DurationMS:    duration.Milliseconds(),
			IncludeGuides: &guidesOpt,
			HoldFinalMS:   holdMS,
			Overlap:       ov,
			LayerFilter:   layers,
			Explode:       explodeCfg,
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
			FromRevision:  fromRev,
			ToRevision:    toRev,
			DurationMS:    durMS,
			IncludeGuides: &guidesOpt,
			HoldFinalMS:   holdMS,
			LayerFilter:   layers,
			Explode:       explodeCfg,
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
			FromRevision:  fromRev,
			ToRevision:    toRev,
			DurationMS:    durMS,
			IncludeGuides: &guidesOpt,
			HoldFinalMS:   holdMS,
			LayerFilter:   layers,
			Explode:       explodeCfg,
		})
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("E_SCHEMA: unsupported timeline mode %q (expected composed, revision or history)", mode)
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
		Status          string `json:"status"`
		Format          string `json:"format"`
		Mode            string `json:"mode"`
		Path            string `json:"path"`
		CuesPath        string `json:"cues_path,omitempty"`
		SourceRevision  string `json:"source_revision"`
		TotalDurationMS int64  `json:"total_duration_ms"`
		Stages          int    `json:"stage_count"`
		Events          int    `json:"event_count"`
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
	})
}

func runPaintingTimelineHistory(args []string) error {
	fs := flag.NewFlagSet("painting-timeline history", flag.ContinueOnError)
	var fromRev, toRev, layerSpec, out, explodeStyle string
	var duration, explodeDur time.Duration
	var raw, guides, overwrite, explodeReassemble, explodeFrames bool
	timeout := 30 * time.Second

	fs.BoolVar(&raw, "raw", false, "emit raw recorded history journal and revision summary")
	fs.StringVar(&fromRev, "from", "", "start revision")
	fs.StringVar(&toRev, "to", "", "end revision")
	fs.DurationVar(&duration, "duration", 0, "target timeline duration (0 = auto)")
	fs.BoolVar(&guides, "guides", true, "include construction guides")
	fs.StringVar(&layerSpec, "layer", "", "comma-separated layer IDs filter")
	fs.DurationVar(&explodeDur, "explode", 0, "optional post-painting 2.5D exploded-layer outro duration")
	fs.StringVar(&explodeStyle, "explode-style", timeline.ExplodeStyleIsometric, "isometric, horizontal or cascade")
	fs.BoolVar(&explodeReassemble, "explode-reassemble", true, "reassemble exploded layers back into the finished painting")
	fs.BoolVar(&explodeFrames, "explode-frames", true, "render delicate cel card frames and soft shadows during explode")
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
	explodeCfg, err := buildExplodeConfig(explodeDur, explodeStyle, explodeReassemble, explodeFrames)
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
		FromRevision:  fromRev,
		ToRevision:    toRev,
		DurationMS:    duration.Milliseconds(),
		IncludeGuides: &guidesOpt,
		LayerFilter:   splitLayerList(layerSpec),
		Explode:       explodeCfg,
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
	var mode, timelineFile, revID, fromRev, toRev, layerSpec, resolution, matte, out, explodeStyle string
	var duration, atTime, explodeDur time.Duration
	var fps, scale, crf int
	var progress float64
	var guides, overwrite, explodeReassemble, explodeFrames bool
	timeout := 5 * time.Minute

	fs.StringVar(&mode, "mode", timeline.ModeComposed, "composed, revision or history (ignored when -timeline is set)")
	fs.StringVar(&timelineFile, "timeline", "", "optional path to an existing painting-timeline.json")
	fs.StringVar(&revID, "rev", "", "target revision for composed mode")
	fs.StringVar(&fromRev, "from", "", "start revision for revision or history mode")
	fs.StringVar(&toRev, "to", "", "end revision for revision or history mode")
	fs.StringVar(&layerSpec, "layer", "", "comma-separated layer IDs filter")
	fs.BoolVar(&guides, "guides", true, "override construction guide visibility")
	fs.DurationVar(&duration, "duration", 0, "output video duration (0 = use timeline duration)")
	fs.DurationVar(&explodeDur, "explode", 0, "optional post-painting 2.5D exploded-layer outro duration (e.g. 10s)")
	fs.StringVar(&explodeStyle, "explode-style", timeline.ExplodeStyleIsometric, "isometric, horizontal or cascade")
	fs.BoolVar(&explodeReassemble, "explode-reassemble", true, "reassemble exploded layers back into the finished painting")
	fs.BoolVar(&explodeFrames, "explode-frames", true, "render delicate cel card frames and soft shadows during explode")
	fs.IntVar(&fps, "fps", timeline.DefaultFPS, "frames per second (1..120)")
	fs.StringVar(&resolution, "resolution", "native", "native, 720p, 1080p, 4k or WxH")
	fs.IntVar(&scale, "scale", 0, "raster scale 1..4 (0 = auto)")
	fs.StringVar(&matte, "matte", "", "background matte #RRGGBB (default #fffcf3 for MP4, transparent for PNG)")
	fs.IntVar(&crf, "crf", timeline.DefaultCRF, "H.264 CRF quality (0..51)")
	fs.DurationVar(&atTime, "at", 0, "render single PNG frame at timestamp")
	fs.Float64Var(&progress, "progress", 0, "render single PNG frame at normalized progress in [0, 1]")
	fs.StringVar(&out, "out", "", "output .mp4 (or .png with -at / -progress)")
	fs.BoolVar(&overwrite, "overwrite", false, "allow overwriting existing output file")
	fs.DurationVar(&timeout, "timeout", timeout, "time limit")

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
	explodeCfg, err := buildExplodeConfig(explodeDur, explodeStyle, explodeReassemble, explodeFrames)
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
	layers := splitLayerList(layerSpec)

	var tl timeline.Timeline
	if timelineFile != "" {
		tl, err = timeline.LoadTimeline(timelineFile)
		if err != nil {
			return err
		}
		if visited["explode"] {
			if err := timeline.ApplyExplode(&tl, explodeCfg); err != nil {
				return err
			}
		} else if tl.Explode.Enabled() && (visited["explode-style"] || visited["explode-reassemble"] || visited["explode-frames"]) {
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
			if err := timeline.ApplyExplode(&tl, &cp); err != nil {
				return err
			}
		}
	} else {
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
				RevisionID:    rev.ID,
				DurationMS:    genDurMS,
				IncludeGuides: guidesOpt,
				LayerFilter:   layers,
				Explode:       explodeCfg,
			})
			if err != nil {
				return err
			}
		case timeline.ModeRevision:
			tl, err = timeline.BuildFromRevisions(proj, timeline.HistoryOptions{
				FromRevision:  fromRev,
				ToRevision:    toRev,
				DurationMS:    genDurMS,
				IncludeGuides: guidesOpt,
				LayerFilter:   layers,
				Explode:       explodeCfg,
			})
			if err != nil {
				return err
			}
		case timeline.ModeHistory:
			tl, err = timeline.BuildFromHistory(proj, timeline.HistoryOptions{
				FromRevision:  fromRev,
				ToRevision:    toRev,
				DurationMS:    genDurMS,
				IncludeGuides: guidesOpt,
				LayerFilter:   layers,
				Explode:       explodeCfg,
			})
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("E_SCHEMA: unsupported replay mode %q", mode)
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
		useViewport := visited["resolution"] && resNorm != "" && resNorm != "native"
		if useViewport {
			cw, ch := engine.CanvasSize()
			vpW, vpH, err := timeline.ParseResolution(resolution, cw, ch)
			if err != nil {
				return err
			}
			var matteColor color.NRGBA
			if matte != "" {
				matteColor, err = parseMatteNRGBA(matte)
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
	report, err := timeline.ExportVideo(ctx, engine, timeline.VideoExportOptions{
		Out:        out,
		Duration:   exportDur,
		FPS:        fps,
		Resolution: resolution,
		Scale:      scale,
		MatteColor: matte,
		CRF:        crf,
		Overwrite:  overwrite,
	})
	if err != nil {
		return err
	}
	return printJSON(report)
}

func visitedFlags(fs *flag.FlagSet) map[string]bool {
	m := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { m[f.Name] = true })
	return m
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

func buildExplodeConfig(dur time.Duration, style string, reassemble, frames bool) (*timeline.ExplodeConfig, error) {
	if dur < 0 {
		return nil, errors.New("E_SCHEMA: -explode must be non-negative")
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
