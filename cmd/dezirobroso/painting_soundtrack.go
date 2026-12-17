package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"dezirobroso/internal/soundtrack"
	"dezirobroso/internal/timeline"
)

func runPaintingSoundtrack(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("usage:\n  dezirobroso painting-soundtrack synth [flags]\n  dezirobroso painting-soundtrack mux [flags]")
		return nil
	}
	switch args[0] {
	case "synth":
		return runPaintingSoundtrackSynth(args[1:])
	case "mux":
		return runPaintingSoundtrackMux(args[1:])
	default:
		return fmt.Errorf("E_SCHEMA: unknown painting-soundtrack subcommand %q (expected synth or mux)", args[0])
	}
}

// runPaintingSoundtrackSynth composes a deterministic soundtrack aligned to a painting timeline.
func runPaintingSoundtrackSynth(args []string) error {
	fs := flag.NewFlagSet("painting-soundtrack synth", flag.ContinueOnError)
	var timelineFile, out, style, key string
	var sampleRate int
	var seed int64
	var gain, brushGain, tempo float64
	var minor, brush, overwrite bool

	fs.StringVar(&timelineFile, "timeline", "", "path to painting-timeline.json (required)")
	fs.StringVar(&out, "out", "", "output .wav file (required)")
	fs.StringVar(&style, "style", soundtrack.StyleAmbient, "ambient or sketch")
	fs.StringVar(&key, "key", "D", "root note (C, C#, D, Eb, E, F, F#, G, Ab, A, Bb, B)")
	fs.BoolVar(&minor, "minor", false, "use a minor key")
	fs.Int64Var(&seed, "seed", 7, "deterministic seed")
	fs.Float64Var(&gain, "gain", soundtrack.DefaultGain, "master gain in [0, 2]")
	fs.BoolVar(&brush, "brush", true, "add brush foley on painting strokes")
	fs.Float64Var(&brushGain, "brush-gain", soundtrack.DefaultBrushGain, "brush foley gain in [0, 2]")
	fs.Float64Var(&tempo, "tempo", soundtrack.DefaultTempo, "arpeggio notes per minute")
	fs.IntVar(&sampleRate, "sample-rate", soundtrack.DefaultSampleRate, "sample rate in [22050, 96000]")
	fs.BoolVar(&overwrite, "overwrite", false, "allow overwriting an existing output file")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("E_SCHEMA: painting-soundtrack synth takes no positional arguments")
	}
	if timelineFile == "" {
		return errors.New("E_SCHEMA: painting-soundtrack synth requires -timeline FILE")
	}
	if out == "" {
		return errors.New("E_SCHEMA: painting-soundtrack synth requires -out FILE.wav")
	}

	tl, err := timeline.LoadTimeline(timelineFile)
	if err != nil {
		return err
	}
	track, report, err := soundtrack.Synthesize(soundtrack.FromTimeline(tl), soundtrack.Options{
		SampleRate: sampleRate,
		Style:      style,
		Key:        key,
		Minor:      minor,
		Seed:       seed,
		Gain:       gain,
		Brush:      brush,
		BrushGain:  brushGain,
		Tempo:      tempo,
	})
	if err != nil {
		return err
	}
	if err := soundtrack.WriteWAV(out, track, overwrite); err != nil {
		return err
	}
	return printJSON(struct {
		Status     string                    `json:"status"`
		File       string                    `json:"file"`
		Timeline   string                    `json:"timeline"`
		Soundtrack soundtrack.Report         `json:"soundtrack"`
	}{
		Status:     "ok",
		File:       out,
		Timeline:   timelineFile,
		Soundtrack: report,
	})
}

// runPaintingSoundtrackMux muxes any audio file into an exported replay video.
func runPaintingSoundtrackMux(args []string) error {
	fs := flag.NewFlagSet("painting-soundtrack mux", flag.ContinueOnError)
	var video, audio, out string
	var gain float64
	var fadeIn, fadeOut time.Duration
	var overwrite bool

	fs.StringVar(&video, "video", "", "input .mp4 exported by painting-replay (required)")
	fs.StringVar(&audio, "audio", "", "audio file to mux, e.g. a synthesized .wav or your own track (required)")
	fs.StringVar(&out, "out", "", "output .mp4 with audio (required)")
	fs.Float64Var(&gain, "gain", 0, "audio gain in [0, 4] (0 keeps the source level)")
	fs.DurationVar(&fadeIn, "fade-in", 0, "audio fade-in duration")
	fs.DurationVar(&fadeOut, "fade-out", 0, "audio fade-out duration")
	fs.BoolVar(&overwrite, "overwrite", false, "allow overwriting an existing output file")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("E_SCHEMA: painting-soundtrack mux takes no positional arguments")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := soundtrack.Mux(ctx, soundtrack.MuxOptions{
		Video:     video,
		Audio:     audio,
		Out:       out,
		Gain:      gain,
		FadeIn:    fadeIn,
		FadeOut:   fadeOut,
		Overwrite: overwrite,
	}); err != nil {
		return err
	}
	return printJSON(struct {
		Status string `json:"status"`
		File   string `json:"file"`
		Video  string `json:"video"`
		Audio  string `json:"audio"`
	}{"ok", out, video, audio})
}