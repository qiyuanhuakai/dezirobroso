package timeline

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	if err := (&ExplodeConfig{DurationMS: 3000, MaxLayers: -1}).Validate(); err == nil {
		t.Fatal("expected error for negative max_layers")
	}
	for _, st := range []string{ExplodeStyleSweep, ExplodeStyleShelf} {
		if err := (&ExplodeConfig{DurationMS: 5000, Style: st, MaxLayers: 12}).Validate(); err != nil {
			t.Fatalf("expected valid explode config for %s, got %v", st, err)
		}
	}

	// Sweep cue timings should align with 0.14..0.84 active ratios.
	if err := ApplyExplode(&tl, &ExplodeConfig{DurationMS: 10000, Style: ExplodeStyleSweep, HoldFinalMS: 1000}); err != nil {
		t.Fatalf("ApplyExplode(sweep): %v", err)
	}
	sweepCues := tl.CueSheet()
	var gotPeak, gotReassemble int64
	for _, c := range sweepCues.Cues {
		if c.ID == "explode_peak" {
			gotPeak = c.TimeMS
		}
		if c.ID == "explode_reassemble" {
			gotReassemble = c.TimeMS
		}
	}
	// activeDur = 9000, paintEnd = 8000 -> peak = 8000 + 1260 = 9260, reassemble = 8000 + 7560 = 15560.
	if gotPeak != 9260 || gotReassemble != 15560 {
		t.Fatalf("unexpected sweep cue times: peak=%d reassemble=%d", gotPeak, gotReassemble)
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

func makeSyntheticMultiLayerRevision(n int) pilot.Revision {
	names := []string{
		"rear-left", "rear-right", "rear-interior", "neck", "train",
		"outsole-left", "outsole-right", "leg-left", "leg-right", "chest",
		"sleeve-left", "sleeve-right", "skirt", "middle-skirt", "bodice",
		"face-base", "brow-left", "brow-right", "eye-left", "eye-right",
		"nose", "mouth", "fringe-left", "fringe-right",
	}
	palette := []string{
		"#6d4c41", "#795548", "#5d4037", "#f8d5c2", "#f6c6d4",
		"#8d6e63", "#8d6e63", "#f8d5c2", "#f8d5c2", "#f8d5c2",
		"#f9dbe4", "#f9dbe4", "#f2b8cb", "#f7ccd9", "#eb9cb6",
		"#fae0d0", "#4e342e", "#4e342e", "#3d5afe", "#3d5afe",
		"#d89e8c", "#d86b7a", "#6d4c41", "#6d4c41",
	}
	rev := pilot.Revision{
		ID:      "r001",
		Width:   256,
		Height:  384,
		Profile: pilot.RenderProfile,
	}
	for i := range n {
		id := fmt.Sprintf("layer-%02d", i+1)
		if i < len(names) {
			id = names[i]
		}
		col := palette[i%len(palette)]
		// Give each layer a distinct colored rectangle spanning different canvas regions
		// so every layer is non-empty and visually distinguishable.
		colIdx := i % 4
		rowIdx := (i / 4) % 6
		x0 := 24 + colIdx*50
		y0 := 24 + rowIdx*56
		w, h := 44, 48
		// Make brow/eye/nose/mouth micro-layers smaller to exercise semantic + mass coalescing.
		if i >= 16 && i <= 21 {
			w, h = 16, 12
		}
		path := fmt.Sprintf("M %d %d L %d %d L %d %d L %d %d Z", x0, y0, x0+w, y0, x0+w, y0+h, x0, y0+h)
		markID := id + "-fill"
		rev.Layers = append(rev.Layers, pilot.Layer{
			ID:   id,
			Name: id,
			Marks: []pilot.Mark{{
				ID:    markID,
				Stage: pilot.Base,
				Path:  path,
				Color: col,
			}},
		})
		rev.Frozen = append(rev.Frozen, pilot.Operation{
			ID:    markID,
			Stage: pilot.Base,
			Path:  path,
			Color: col,
		})
	}
	return rev
}

func TestExplodeSweepShelfAndMaxLayersOn24Layers(t *testing.T) {
	rev := makeSyntheticMultiLayerRevision(24)
	proj := &ProjectData{
		Revisions: []pilot.Revision{rev},
		ByID:      map[string]pilot.Revision{rev.ID: rev},
	}
	wantFull, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale(24 layers): %v", err)
	}
	matte := color.NRGBA{R: 0xf7, G: 0xf2, B: 0xe6, A: 255}

	if shelfRowCount(14) != 1 || shelfRowCount(24) != 2 || shelfRowCount(44) != 3 || shelfRowCount(60) != 4 {
		t.Fatalf("unexpected shelfRowCount thresholds: 14=%d 24=%d 44=%d 60=%d",
			shelfRowCount(14), shelfRowCount(24), shelfRowCount(44), shelfRowCount(60))
	}

	// 1. Sweep mode on 24 layers: spacious ribbon, frustum culling, widescreen coverage, 0-diff continuity!
	t.Run("sweep-24-layers", func(t *testing.T) {
		tl, err := Compose(rev, "proj-24", ComposeOptions{
			DurationMS: 2000,
			Explode: &ExplodeConfig{
				DurationMS: 8000,
				Style:      ExplodeStyleSweep,
			},
		})
		if err != nil {
			t.Fatalf("Compose(sweep): %v", err)
		}
		eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
		if err != nil {
			t.Fatalf("NewPlaybackEngine(sweep): %v", err)
		}

		atPaintEnd, _, err := eng.RenderAt(t.Context(), tl.PaintEndMS())
		if err != nil {
			t.Fatalf("RenderAt(PaintEndMS): %v", err)
		}
		mustEqualImages(t, "sweep PaintEndMS", atPaintEnd, wantFull)

		atFinal, _, err := eng.RenderNormalized(t.Context(), 1.0)
		if err != nil {
			t.Fatalf("RenderNormalized(1.0): %v", err)
		}
		mustEqualImages(t, "sweep t=1.0 reassembled", atFinal, wantFull)

		// Verify frustum culling during sweep pan and distinct camera views at start/mid/end.
		startPanMS := tl.PaintEndMS() + 1400
		midPanMS := tl.PaintEndMS() + 3600
		endPanMS := tl.PaintEndMS() + 5600

		evStart := eng.evaluateExplode(startPanMS)
		trStart := eng.computeCardTransforms(evStart, 1280, 720)
		culled := 0
		for _, tr := range trStart {
			if tr.minX >= tr.maxX || tr.minY >= tr.maxY {
				culled++
			}
		}
		if culled == 0 {
			t.Fatalf("expected frustum culling on 24-layer sweep ribbon at 1280x720, got 0 culled cards")
		}
		if len(trStart) >= 2 {
			stepX := trStart[1].cx - trStart[0].cx
			if stepX < 50 {
				t.Fatalf("expected spacious sweep spacing (>=50px at 720p), got %.2fpx", stepX)
			}
		}

		imgStart, _, err := eng.RenderViewportAt(t.Context(), startPanMS, 1280, 720, matte)
		if err != nil {
			t.Fatalf("RenderViewportAt(startPan): %v", err)
		}
		imgMid, _, err := eng.RenderViewportAt(t.Context(), midPanMS, 1280, 720, matte)
		if err != nil {
			t.Fatalf("RenderViewportAt(midPan): %v", err)
		}
		imgEnd, _, err := eng.RenderViewportAt(t.Context(), endPanMS, 1280, 720, matte)
		if err != nil {
			t.Fatalf("RenderViewportAt(endPan): %v", err)
		}
		if bytes.Equal(imgStart.Pix, imgMid.Pix) || bytes.Equal(imgMid.Pix, imgEnd.Pix) {
			t.Fatal("expected sweep camera pan to visibly move across layers")
		}

		// Mid-pan must fill both left and right wings of 1280x720.
		leftWing, rightWing := 0, 0
		for y := range 720 {
			for x := 0; x < 260; x++ {
				if imgMid.NRGBAAt(x, y) != matte {
					leftWing++
				}
			}
			for x := 1020; x < 1280; x++ {
				if imgMid.NRGBAAt(x, y) != matte {
					rightWing++
				}
			}
		}
		if leftWing < 500 || rightWing < 500 {
			t.Fatalf("sweep mid-pan did not fill widescreen viewport (left=%d, right=%d)", leftWing, rightWing)
		}
	})

	// 2. Shelf mode on 24 layers: 2-row 2.5D exhibition wall + 0-diff continuity!
	t.Run("shelf-24-layers", func(t *testing.T) {
		tl, err := Compose(rev, "proj-24", ComposeOptions{
			DurationMS: 2000,
			Explode: &ExplodeConfig{
				DurationMS: 6000,
				Style:      ExplodeStyleShelf,
			},
		})
		if err != nil {
			t.Fatalf("Compose(shelf): %v", err)
		}
		eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
		if err != nil {
			t.Fatalf("NewPlaybackEngine(shelf): %v", err)
		}

		atPaintEnd, _, err := eng.RenderAt(t.Context(), tl.PaintEndMS())
		if err != nil {
			t.Fatalf("RenderAt(PaintEndMS): %v", err)
		}
		mustEqualImages(t, "shelf PaintEndMS", atPaintEnd, wantFull)

		atFinal, _, err := eng.RenderNormalized(t.Context(), 1.0)
		if err != nil {
			t.Fatalf("RenderNormalized(1.0): %v", err)
		}
		mustEqualImages(t, "shelf t=1.0 reassembled", atFinal, wantFull)

		peakMS := tl.PaintEndMS() + 2800
		peakImg, _, err := eng.RenderViewportAt(t.Context(), peakMS, 1280, 720, matte)
		if err != nil {
			t.Fatalf("RenderViewportAt(shelf peak): %v", err)
		}
		trPeak := eng.computeCardTransforms(eng.evaluateExplode(peakMS), 1280, 720)
		if len(trPeak) != 24 {
			t.Fatalf("expected 24 shelf transforms, got %d", len(trPeak))
		}
		upperRow, lowerRow := 0, 0
		for _, tr := range trPeak {
			if tr.cy < 360 {
				upperRow++
			} else {
				lowerRow++
			}
		}
		if upperRow != 12 || lowerRow != 12 {
			t.Fatalf("expected 12 upper and 12 lower shelf cards, got upper=%d lower=%d", upperRow, lowerRow)
		}
		leftWing, rightWing := 0, 0
		for y := range 720 {
			for x := 0; x < 260; x++ {
				if peakImg.NRGBAAt(x, y) != matte {
					leftWing++
				}
			}
			for x := 1020; x < 1280; x++ {
				if peakImg.NRGBAAt(x, y) != matte {
					rightWing++
				}
			}
		}
		if leftWing < 500 || rightWing < 500 {
			t.Fatalf("shelf peak did not fill widescreen viewport (left=%d, right=%d)", leftWing, rightWing)
		}
	})

	// 3. Reassemble=false works cleanly for both sweep and shelf.
	for _, st := range []string{ExplodeStyleSweep, ExplodeStyleShelf} {
		t.Run(st+"-no-reassemble", func(t *testing.T) {
			noReassemble := false
			tl, err := Compose(rev, "proj-24", ComposeOptions{
				DurationMS: 1000,
				Explode: &ExplodeConfig{
					DurationMS: 4000,
					Style:      st,
					Reassemble: &noReassemble,
				},
			})
			if err != nil {
				t.Fatalf("Compose(%s no-reassemble): %v", st, err)
			}
			eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
			if err != nil {
				t.Fatalf("NewPlaybackEngine: %v", err)
			}
			endImg, _, err := eng.RenderNormalized(t.Context(), 1.0)
			if err != nil {
				t.Fatalf("RenderNormalized(1.0): %v", err)
			}
			if bytes.Equal(endImg.Pix, wantFull.Pix) {
				t.Fatalf("expected %s Reassemble=false at t=1.0 to remain exploded", st)
			}
		})
	}

	// 4. MaxLayers=8 coalescing reduces 24 layers to 8 balanced sheets while preserving exact t=1.0 identity!
	t.Run("max-layers-8-coalescing", func(t *testing.T) {
		tl, err := Compose(rev, "proj-24", ComposeOptions{
			DurationMS: 1500,
			Explode: &ExplodeConfig{
				DurationMS: 4000,
				Style:      ExplodeStyleIsometric,
				MaxLayers:  8,
			},
		})
		if err != nil {
			t.Fatalf("Compose(MaxLayers=8): %v", err)
		}
		eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
		if err != nil {
			t.Fatalf("NewPlaybackEngine: %v", err)
		}
		if _, _, err := eng.RenderViewportAt(t.Context(), tl.PaintEndMS()+1800, 1280, 720, matte); err != nil {
			t.Fatalf("RenderViewportAt(coalesced peak): %v", err)
		}
		if len(eng.explodeLayers) != 8 {
			t.Fatalf("expected 8 coalesced sheets, got %d", len(eng.explodeLayers))
		}
		for i, sheet := range eng.explodeLayers {
			if sheet.Bounds.Empty() || sheet.NZPixels == 0 {
				t.Fatalf("coalesced sheet %d (%s) is unexpectedly empty", i, sheet.ID)
			}
		}

		// Exact 0-diff identity at PaintEndMS and t=1.0!
		atPaintEnd, _, err := eng.RenderAt(t.Context(), tl.PaintEndMS())
		if err != nil {
			t.Fatalf("RenderAt(PaintEndMS): %v", err)
		}
		mustEqualImages(t, "coalesced PaintEndMS", atPaintEnd, wantFull)

		atFinal, _, err := eng.RenderNormalized(t.Context(), 1.0)
		if err != nil {
			t.Fatalf("RenderNormalized(1.0): %v", err)
		}
		mustEqualImages(t, "coalesced t=1.0 reassembled", atFinal, wantFull)
	})
}
