package timeline

import (
	"bytes"
	"encoding/json"
	"image/color"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
)

func TestExplodeSchemaApplyAndCues(t *testing.T) {
	rev := pilot.New().Revisions[0]
	tl, err := Compose(rev, "proj-exp", ComposeOptions{
		DurationMS: 8000,
		Explode: &ExplodeConfig{
			DurationMS: 6000,
			Style:      ExplodeStyleIsometric,
		},
	})
	if err != nil {
		t.Fatalf("Compose with Explode: %v", err)
	}
	if tl.PaintEndMS() != 8000 || tl.TotalDurationMS != 14000 {
		t.Fatalf("expected paintEnd=8000 total=14000, got %d / %d", tl.PaintEndMS(), tl.TotalDurationMS)
	}
	if !tl.Explode.Enabled() || tl.Explode.ResolvedStyle() != ExplodeStyleIsometric {
		t.Fatalf("unexpected explode config: %+v", tl.Explode)
	}
	lastStage := tl.Stages[len(tl.Stages)-1]
	if lastStage.ID != StageLayerExplode || lastStage.StartMS != 8000 || lastStage.EndMS != 14000 {
		t.Fatalf("unexpected last stage: %+v", lastStage)
	}

	// Idempotent ApplyExplode update
	if err := ApplyExplode(&tl, &ExplodeConfig{DurationMS: 4000, Style: ExplodeStyleCascade}); err != nil {
		t.Fatalf("ApplyExplode update: %v", err)
	}
	if tl.PaintEndMS() != 8000 || tl.TotalDurationMS != 12000 || tl.Explode.Style != ExplodeStyleCascade {
		t.Fatalf("ApplyExplode update failed: paintEnd=%d total=%d explode=%+v", tl.PaintEndMS(), tl.TotalDurationMS, tl.Explode)
	}

	cues := tl.CueSheet()
	var cueIDs []string
	for _, c := range cues.Cues {
		cueIDs = append(cueIDs, c.ID)
	}
	for _, want := range []string{StageLayerExplode, "explode_start", "explode_peak", "explode_reassemble"} {
		if !slices.Contains(cueIDs, want) {
			t.Fatalf("missing expected explode cue %q in %v", want, cueIDs)
		}
	}

	// Disabling explode restores painting-only duration cleanly
	if err := ApplyExplode(&tl, nil); err != nil {
		t.Fatalf("ApplyExplode(nil): %v", err)
	}
	if tl.Explode != nil || tl.TotalDurationMS != 8000 {
		t.Fatalf("expected explode removed and total=8000, got explode=%+v total=%d", tl.Explode, tl.TotalDurationMS)
	}

	// Validation errors
	if err := (&ExplodeConfig{DurationMS: 3000, Style: "bogus"}).Validate(); err == nil {
		t.Fatal("expected error for bogus explode style")
	}
	if err := (&ExplodeConfig{DurationMS: 3000, TiltDeg: math.NaN()}).Validate(); err == nil {
		t.Fatal("expected error for NaN tilt_deg")
	}
	if err := (&ExplodeConfig{DurationMS: 3000, Spread: math.NaN()}).Validate(); err == nil {
		t.Fatal("expected error for NaN spread")
	}
	if err := (&ExplodeConfig{DurationMS: -100}).Validate(); err == nil {
		t.Fatal("expected error for negative duration")
	}
}

func TestExplodeContinuityStylesAndWidescreenFanOut(t *testing.T) {
	p := pilot.New()
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	wantFull, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale: %v", err)
	}

	// 1. Test all 3 styles with Reassemble=true: seamless continuity at PaintEndMS and t=1.0,
	// and real full-viewport widescreen fan-out at explode peak!
	for _, style := range []string{ExplodeStyleIsometric, ExplodeStyleHorizontal, ExplodeStyleCascade} {
		t.Run(style, func(t *testing.T) {
			tl, err := Compose(rev, "", ComposeOptions{
				DurationMS: 4000,
				Explode:    &ExplodeConfig{DurationMS: 6000, Style: style},
			})
			if err != nil {
				t.Fatalf("Compose(%s): %v", style, err)
			}
			eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
			if err != nil {
				t.Fatalf("NewPlaybackEngine: %v", err)
			}

			// Exact pixel identity at PaintEndMS (explode start, expand=0) AND at t=1.0 (reassembled final hold)!
			atPaintEnd, _, err := eng.RenderAt(t.Context(), tl.PaintEndMS())
			if err != nil {
				t.Fatalf("RenderAt(PaintEndMS): %v", err)
			}
			mustEqualImages(t, style+" PaintEndMS", atPaintEnd, wantFull)

			atFinal, infoFinal, err := eng.RenderNormalized(t.Context(), 1.0)
			if err != nil {
				t.Fatalf("RenderNormalized(1.0): %v", err)
			}
			if infoFinal.StageID != StageLayerExplode {
				t.Fatalf("expected final stage %q, got %q", StageLayerExplode, infoFinal.StageID)
			}
			mustEqualImages(t, style+" t=1.0 reassembled", atFinal, wantFull)

			// Peak explode frame in native canvas must visually diverge from intact artwork.
			peakMS := tl.PaintEndMS() + 2600
			peakNative, peakInfo, err := eng.RenderAt(t.Context(), peakMS)
			if err != nil {
				t.Fatalf("RenderAt(peak): %v", err)
			}
			if peakInfo.StageID != StageLayerExplode {
				t.Fatalf("expected peak stage %q, got %q", StageLayerExplode, peakInfo.StageID)
			}
			if bytes.Equal(peakNative.Pix, wantFull.Pix) {
				t.Fatalf("%s peak native frame did not diverge from intact painting", style)
			}

			// Full widescreen 1280x720 viewport fan-out check:
			// Intact 512x560 portrait fitted into 1280x720 occupies center ~658px (x in [311, 969]).
			// Exploded layers MUST fan out into the left (< 260) and right (> 1020) wings!
			matte := color.NRGBA{R: 0xf7, G: 0xf2, B: 0xe6, A: 255}
			peakWide, _, err := eng.RenderViewportAt(t.Context(), peakMS, 1280, 720, matte)
			if err != nil {
				t.Fatalf("RenderViewportAt(peak, 1280x720): %v", err)
			}
			leftWingPainted, rightWingPainted := 0, 0
			for y := range 720 {
				for x := 0; x < 260; x++ {
					if peakWide.NRGBAAt(x, y) != matte {
						leftWingPainted++
					}
				}
				for x := 1020; x < 1280; x++ {
					if peakWide.NRGBAAt(x, y) != matte {
						rightWingPainted++
					}
				}
			}
			if leftWingPainted < 500 || rightWingPainted < 500 {
				t.Fatalf("%s widescreen explode did not fan out across full 1280x720 viewport (left=%d, right=%d)",
					style, leftWingPainted, rightWingPainted)
			}
		})
	}

	// 2. Non-reassembling + CardFrame=false + LayerFilter (single layer) edge cases.
	noReassemble := false
	noFrame := false
	tlSingle, err := Compose(rev, "", ComposeOptions{
		DurationMS:  2000,
		LayerFilter: []string{"face"},
		Explode: &ExplodeConfig{
			DurationMS: 3000,
			Style:      ExplodeStyleIsometric,
			Reassemble: &noReassemble,
			CardFrame:  &noFrame,
		},
	})
	if err != nil {
		t.Fatalf("Compose(single-layer explode): %v", err)
	}
	engSingle, err := NewPlaybackEngine(proj, tlSingle, PlaybackOptions{Scale: 1, LayerFilter: []string{"face"}})
	if err != nil {
		t.Fatalf("NewPlaybackEngine(single-layer): %v", err)
	}
	imgSingleEnd, _, err := engSingle.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatalf("RenderNormalized(single-layer 1.0): %v", err)
	}
	wantFace, err := pilot.RenderAtScale(t.Context(), rev, "full", "face", 1)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(imgSingleEnd.Pix, wantFace.Pix) {
		t.Fatal("expected Reassemble=false single-layer t=1.0 to remain tilted/exploded")
	}
}

func TestExplodeVideoExportFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found in PATH; skipping MP4 encoding test")
	}
	p := pilot.New()
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "", ComposeOptions{
		DurationMS:  1500,
		HoldFinalMS: 200,
		Explode:     &ExplodeConfig{DurationMS: 1500, Style: ExplodeStyleIsometric},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	outMP4 := filepath.Join(t.TempDir(), "explode-720p.mp4")
	rep, err := ExportVideo(t.Context(), eng, VideoExportOptions{
		Out:        outMP4,
		FPS:        12,
		Resolution: "720p",
		Scale:      1,
	})
	if err != nil {
		t.Fatalf("ExportVideo with explode: %v", err)
	}
	if rep.Status != "ok" || rep.Size != [2]int{1280, 720} || rep.DurationMS != 3000 || rep.Frames != 36 {
		t.Fatalf("unexpected explode export report: %+v", rep)
	}
	if info, err := os.Stat(outMP4); err != nil || info.Size() < 1000 {
		t.Fatalf("unexpected explode MP4 stats: info=%v err=%v", info, err)
	}
	if ffprobe, err := exec.LookPath("ffprobe"); err == nil {
		out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0",
			"-show_entries", "stream=codec_name,pix_fmt,width,height", "-of", "json", outMP4).Output()
		if err != nil {
			t.Fatalf("ffprobe: %v", err)
		}
		var probe struct {
			Streams []struct {
				CodecName string `json:"codec_name"`
				PixFmt    string `json:"pix_fmt"`
				Width     int    `json:"width"`
				Height    int    `json:"height"`
			} `json:"streams"`
		}
		if err := json.Unmarshal(out, &probe); err != nil || len(probe.Streams) != 1 {
			t.Fatalf("ffprobe parse: %v", err)
		}
		s := probe.Streams[0]
		if s.CodecName != "h264" || s.PixFmt != "yuv420p" || s.Width != 1280 || s.Height != 720 {
			t.Fatalf("unexpected stream metadata: %+v", s)
		}
	}
	_ = time.Second
}
