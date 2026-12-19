package soundtrack

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"dezirobroso/internal/timeline"
)

func testScore() Score {
	return Score{
		TotalMS: 4000,
		Sections: []Section{
			{ID: "lineart", Kind: KindPaint, StartMS: 0, EndMS: 1500},
			{ID: "base_fills", Kind: KindPaint, StartMS: 1500, EndMS: 2500},
			{ID: "reveal", Kind: KindReveal, StartMS: 2500, EndMS: 3000},
			{ID: "layer_explode", Kind: KindExplode, StartMS: 3000, EndMS: 4000},
			{ID: "explode_start", Kind: KindExplodeStart, StartMS: 3000, EndMS: 3300},
			{ID: "explode_peak", Kind: KindExplodePeak, StartMS: 3300, EndMS: 3700},
			{ID: "explode_reassemble", Kind: KindExplodeReassemble, StartMS: 3700, EndMS: 4000},
		},
		Strokes: []Stroke{
			{StartMS: 100, EndMS: 400, Weight: 0.5},
			{StartMS: 900, EndMS: 1600, Weight: 1.0},
		},
	}
}

func TestSynthesizeIsDeterministicAndBounded(t *testing.T) {
	score := testScore()
	a, repA, err := Synthesize(score, Options{Seed: 7, Brush: true})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	b, _, err := Synthesize(score, Options{Seed: 7, Brush: true})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if !slices.Equal(a.Left, b.Left) || !slices.Equal(a.Right, b.Right) {
		t.Fatal("the same seed must produce an identical soundtrack")
	}
	c, _, err := Synthesize(score, Options{Seed: 8, Brush: true})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if slices.Equal(a.Left, c.Left) {
		t.Fatal("different seeds must produce different soundtracks")
	}
	if repA.DurationMS < score.TotalMS {
		t.Fatalf("duration %dms is shorter than the score %dms", repA.DurationMS, score.TotalMS)
	}
	if repA.Peak <= 0 || repA.Peak > 1 {
		t.Fatalf("peak %v out of range", repA.Peak)
	}
	if repA.RMS <= 0 {
		t.Fatal("soundtrack is silent")
	}
	if repA.Strokes != len(score.Strokes) {
		t.Fatalf("strokes = %d, want %d", repA.Strokes, len(score.Strokes))
	}
	if len(repA.Sections) != len(score.Sections) {
		t.Fatalf("sections = %d, want %d", len(repA.Sections), len(score.Sections))
	}
	if repA.Sections[0].Chord == "" {
		t.Fatal("paint sections must report their chord")
	}
}

func TestSynthesizeRejectsInvalidOptions(t *testing.T) {
	score := testScore()
	cases := []Options{
		{Style: "jazz"},
		{Key: "H"},
		{Gain: 5},
		{SampleRate: 8000},
		{Tempo: 500},
	}
	for i, o := range cases {
		if _, _, err := Synthesize(score, o); err == nil {
			t.Fatalf("case %d: expected an error for %+v", i, o)
		}
	}
	if _, _, err := Synthesize(Score{}, Options{}); err == nil {
		t.Fatal("expected an error for an empty score")
	}
}

func TestWriteWAVHeaderAndSize(t *testing.T) {
	track, _, err := Synthesize(testScore(), Options{SampleRate: 22050})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	path := filepath.Join(t.TempDir(), "music.wav")
	if err := WriteWAV(path, track, false); err != nil {
		t.Fatalf("WriteWAV: %v", err)
	}
	if err := WriteWAV(path, track, false); err == nil {
		t.Fatal("expected an error when overwriting without permission")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatalf("unexpected WAV header: %q", data[0:12])
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != 22050 {
		t.Fatalf("sample rate = %d, want 22050", got)
	}
	if want := 44 + len(track.Left)*4; len(data) != want {
		t.Fatalf("file size = %d, want %d", len(data), want)
	}
}

func TestFromTimelineMapsStagesExplodeAndStrokes(t *testing.T) {
	tl := timeline.Timeline{
		Format:          timeline.Format,
		Mode:            timeline.ModeComposed,
		SourceRevision:  "r001",
		Canvas:          [2]int{800, 600},
		TotalDurationMS: 8000,
		Stages: []timeline.TimelineStage{
			{ID: "lineart", Label: "线稿", StartMS: 0, EndMS: 3000},
			{ID: "reveal", Label: "成稿", StartMS: 3000, EndMS: 5000},
			{ID: timeline.StageLayerExplode, Label: "拆层爆炸", StartMS: 5000, EndMS: 8000},
		},
		Events: []timeline.TimelineEvent{
			{ID: "e1", Kind: timeline.EventMarkDraw, StageID: "lineart", MarkID: "m1", StartMS: 0, EndMS: 400},
			{ID: "e2", Kind: timeline.EventGuideHide, StageID: "reveal", StartMS: 3000, EndMS: 3400},
		},
		Explode: &timeline.ExplodeConfig{DurationMS: 3000, Style: timeline.ExplodeStyleIsometric},
	}
	score := FromTimeline(tl)
	if len(score.Strokes) != 1 {
		t.Fatalf("expected 1 stroke (guide_hide is not a stroke), got %d", len(score.Strokes))
	}
	kinds := map[string]bool{}
	for _, s := range score.Sections {
		kinds[s.Kind] = true
	}
	for _, want := range []string{KindPaint, KindReveal, KindExplode, KindExplodeStart, KindExplodePeak, KindExplodeReassemble} {
		if !kinds[want] {
			t.Fatalf("missing section kind %q in %+v", want, score.Sections)
		}
	}
	if score.Strokes[0].Stage != "lineart" {
		t.Fatalf("stroke stage = %q, want lineart", score.Strokes[0].Stage)
	}
}

func TestFromTimelineUsesSweepPhaseRatios(t *testing.T) {
	tl := timeline.Timeline{
		Format:          timeline.Format,
		Mode:            timeline.ModeComposed,
		SourceRevision:  "r001",
		Canvas:          [2]int{800, 600},
		TotalDurationMS: 20000,
		Stages: []timeline.TimelineStage{
			{ID: "lineart", Label: "线稿", StartMS: 0, EndMS: 10000},
			{ID: timeline.StageLayerExplode, Label: "拆层爆炸", StartMS: 10000, EndMS: 20000},
		},
		Explode: &timeline.ExplodeConfig{
			DurationMS:  10000,
			Style:       timeline.ExplodeStyleSweep,
			HoldFinalMS: 1000,
		},
	}
	score := FromTimeline(tl)
	var peakMS, reassembleMS int64
	for _, s := range score.Sections {
		if s.Kind == KindExplodePeak {
			peakMS = s.StartMS
		}
		if s.Kind == KindExplodeReassemble {
			reassembleMS = s.StartMS
		}
	}
	// active = 9000ms; sweep reassemble ratios are 0.14 and 0.84 -> 11260 and 17560.
	if peakMS != 11260 {
		t.Fatalf("sweep peakMS = %d, want 11260", peakMS)
	}
	if reassembleMS != 17560 {
		t.Fatalf("sweep reassembleMS = %d, want 17560", reassembleMS)
	}
}

func TestSynthesizeFoleyStyleIsDeterministicAndStageAware(t *testing.T) {
	score := testScore()
	score.Strokes = []Stroke{
		{StartMS: 100, EndMS: 450, Stage: "lineart", Weight: 0.6},
		{StartMS: 1600, EndMS: 2200, Stage: "base_fills", Weight: 0.9},
		{StartMS: 2300, EndMS: 2450, Stage: "highlights", Weight: 0.4},
	}
	a, rep, err := Synthesize(score, Options{Style: StyleFoley, Seed: 13, Brush: true})
	if err != nil {
		t.Fatalf("Synthesize foley: %v", err)
	}
	b, _, err := Synthesize(score, Options{Style: StyleFoley, Seed: 13, Brush: true})
	if err != nil {
		t.Fatalf("Synthesize foley repeat: %v", err)
	}
	if !slices.Equal(a.Left, b.Left) || !slices.Equal(a.Right, b.Right) {
		t.Fatal("foley synthesis must be deterministic for the same seed")
	}
	if rep.Style != StyleFoley {
		t.Fatalf("style = %q, want %q", rep.Style, StyleFoley)
	}
	if rep.Peak <= 0 || rep.Peak > 1 || rep.RMS <= 0 {
		t.Fatalf("unexpected foley level peak=%v rms=%v", rep.Peak, rep.RMS)
	}
	if DefaultFoleyBrushGain > 0.12 {
		t.Fatalf("DefaultFoleyBrushGain = %v, want <= 0.12 so brush strokes sit gently beneath BGM", DefaultFoleyBrushGain)
	}
	// Verify brush strokes during the painting phase stay gently beneath the explode impact peak.
	paintSamples := int(2.5 * float64(a.SampleRate))
	if paintSamples > len(a.Left) {
		paintSamples = len(a.Left)
	}
	var paintPeak float64
	for i := 0; i < paintSamples; i++ {
		if v := math.Abs(float64(a.Left[i])); v > paintPeak {
			paintPeak = v
		}
		if v := math.Abs(float64(a.Right[i])); v > paintPeak {
			paintPeak = v
		}
	}
	if paintPeak >= rep.Peak*0.5 {
		t.Fatalf("painting brush peak %v should stay gently below half of explode impact peak %v", paintPeak, rep.Peak)
	}
	foundImpact := false
	for _, s := range rep.Sections {
		if s.Kind == KindExplodePeak && s.Chord == "sub_impact" {
			foundImpact = true
		}
	}
	if !foundImpact {
		t.Fatalf("expected foley explode_peak section to report sub_impact, got %+v", rep.Sections)
	}
}

func TestMixValidationAndFFmpegLayering(t *testing.T) {
	if err := (MixOptions{}).Validate(); err == nil {
		t.Fatal("expected error for empty MixOptions")
	}
	dir := t.TempDir()
	bgmPath := filepath.Join(dir, "bgm.wav")
	foleyPath := filepath.Join(dir, "foley.wav")
	outPath := filepath.Join(dir, "hybrid.wav")

	bgmTrack, _, err := Synthesize(testScore(), Options{Style: StyleAmbient, SampleRate: 22050, Seed: 3})
	if err != nil {
		t.Fatalf("synth bgm: %v", err)
	}
	foleyTrack, _, err := Synthesize(testScore(), Options{Style: StyleFoley, SampleRate: 22050, Seed: 7, Brush: true})
	if err != nil {
		t.Fatalf("synth foley: %v", err)
	}
	if err := WriteWAV(bgmPath, bgmTrack, true); err != nil {
		t.Fatalf("write bgm: %v", err)
	}
	if err := WriteWAV(foleyPath, foleyTrack, true); err != nil {
		t.Fatalf("write foley: %v", err)
	}

	if err := (MixOptions{BGM: bgmPath, Overlay: foleyPath, Out: outPath, Duck: 1.5}).Validate(); err == nil {
		t.Fatal("expected validation error for duck > 1")
	}
	if err := (MixOptions{BGM: bgmPath, Overlay: foleyPath, Out: bgmPath}).Validate(); err == nil {
		t.Fatal("expected validation error when out == bgm")
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	rep, err := Mix(context.Background(), MixOptions{
		BGM:         bgmPath,
		Overlay:     foleyPath,
		Out:         outPath,
		BGMGain:     0.75,
		OverlayGain: 0.95,
		BGMOffset:   200 * time.Millisecond,
		BGMLoop:     true,
		Duck:        0.35,
		FadeIn:      150 * time.Millisecond,
		FadeOut:     300 * time.Millisecond,
		Normalize:   true,
		TargetLUFS:  -14,
		SampleRate:  22050,
		Overwrite:   true,
	})
	if err != nil {
		t.Fatalf("Mix: %v", err)
	}
	fi, err := os.Stat(outPath)
	if err != nil || fi.Size() <= 1024 {
		t.Fatalf("mixed output invalid: %v, %v", fi, err)
	}
	if rep.DurationSec <= 0 || !rep.Normalized || rep.TargetLUFS != -14 {
		t.Fatalf("unexpected mix report: %+v", rep)
	}
}