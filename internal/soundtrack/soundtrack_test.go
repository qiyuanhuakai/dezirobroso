package soundtrack

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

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
}