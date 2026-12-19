package timeline

import (
	"bytes"
	"encoding/json"
	"image/color"
	"math"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestCursorSchemaValidationAndApply(t *testing.T) {
	rev := pilot.New().Revisions[0]
	tl, err := Compose(rev, "proj-cur", ComposeOptions{
		DurationMS: 6000,
		Cursor: &CursorConfig{
			Enabled: true,
			Style:   CursorStyleBrush,
			Scale:   1.2,
		},
	})
	if err != nil {
		t.Fatalf("Compose with Cursor: %v", err)
	}
	if !tl.Cursor.Active() || tl.Cursor.ResolvedStyle() != CursorStyleBrush || tl.Cursor.ResolvedScale() != 1.2 {
		t.Fatalf("unexpected cursor config: %+v", tl.Cursor)
	}
	if err := ApplyCursor(&tl, &CursorConfig{Enabled: true, Style: CursorStylePen, Scale: 0.9}); err != nil {
		t.Fatalf("ApplyCursor(pen): %v", err)
	}
	if tl.Cursor.Style != CursorStylePen || tl.Cursor.Scale != 0.9 {
		t.Fatalf("unexpected updated cursor: %+v", tl.Cursor)
	}
	if err := ApplyCursor(&tl, nil); err != nil {
		t.Fatalf("ApplyCursor(nil): %v", err)
	}
	if tl.Cursor != nil {
		t.Fatalf("expected nil cursor after disable, got %+v", tl.Cursor)
	}

	// Invalid configs
	if err := (&CursorConfig{Enabled: true, Style: "bogus"}).Validate(); err == nil {
		t.Fatal("expected error for invalid cursor style")
	}
	if err := (&CursorConfig{Enabled: true, Scale: 0.1}).Validate(); err == nil {
		t.Fatal("expected error for cursor scale < 0.4")
	}
	if err := (&CursorConfig{Enabled: true, Scale: 4.5}).Validate(); err == nil {
		t.Fatal("expected error for cursor scale > 3.0")
	}
	if err := (&CursorConfig{Enabled: true, Scale: math.NaN()}).Validate(); err == nil {
		t.Fatal("expected error for NaN cursor scale")
	}
}

func TestCursorRendersNearTipDeterministicAndZeroDiffFinal(t *testing.T) {
	p := pilot.New()
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	wantFull, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale: %v", err)
	}
	matte := color.NRGBA{R: 0xfa, G: 0xf4, B: 0xf6, A: 255}

	// Baseline without cursor for direct mid-stroke pixel comparison.
	tlNoCur, err := Compose(rev, "", ComposeOptions{
		DurationMS:  6000,
		HoldFinalMS: 1000,
		Explode:     &ExplodeConfig{DurationMS: 3000, Style: ExplodeStyleIsometric},
	})
	if err != nil {
		t.Fatalf("Compose baseline: %v", err)
	}
	engBase, err := NewPlaybackEngine(proj, tlNoCur, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine baseline: %v", err)
	}
	midMS := int64(2200)
	baseMidNative, _, err := engBase.RenderAt(t.Context(), midMS)
	if err != nil {
		t.Fatalf("baseline RenderAt(mid): %v", err)
	}
	baseMidVP, _, err := engBase.RenderViewportAt(t.Context(), midMS, 1280, 720, matte)
	if err != nil {
		t.Fatalf("baseline RenderViewportAt(mid): %v", err)
	}

	for _, style := range []string{CursorStyleBrush, CursorStylePen, CursorStyleRing} {
		t.Run(style, func(t *testing.T) {
			tl, err := Compose(rev, "", ComposeOptions{
				DurationMS:  6000,
				HoldFinalMS: 1000,
				Cursor:      &CursorConfig{Enabled: true, Style: style, Scale: 1.0},
				Explode:     &ExplodeConfig{DurationMS: 3000, Style: ExplodeStyleIsometric},
			})
			if err != nil {
				t.Fatalf("Compose(%s): %v", style, err)
			}
			eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
			if err != nil {
				t.Fatalf("NewPlaybackEngine(%s): %v", style, err)
			}

			// 1. Mid-painting native and viewport frames MUST visibly render the cursor near active tip!
			curMidNative, _, err := eng.RenderAt(t.Context(), midMS)
			if err != nil {
				t.Fatalf("RenderAt(mid): %v", err)
			}
			if bytes.Equal(curMidNative.Pix, baseMidNative.Pix) {
				t.Fatalf("%s cursor did not modify mid-painting native frame", style)
			}
			curMidVP, _, err := eng.RenderViewportAt(t.Context(), midMS, 1280, 720, matte)
			if err != nil {
				t.Fatalf("RenderViewportAt(mid): %v", err)
			}
			if bytes.Equal(curMidVP.Pix, baseMidVP.Pix) {
				t.Fatalf("%s cursor did not modify mid-painting 720p viewport frame", style)
			}

			// 2. Random-order scrubbing must produce deterministic bit-identical cursor frames!
			if _, _, err := eng.RenderAt(t.Context(), 4500); err != nil {
				t.Fatal(err)
			}
			if _, _, err := eng.RenderAt(t.Context(), 600); err != nil {
				t.Fatal(err)
			}
			curMidRepeat, _, err := eng.RenderAt(t.Context(), midMS)
			if err != nil {
				t.Fatal(err)
			}
			mustEqualImages(t, style+" deterministic scrub", curMidRepeat, curMidNative)

			// 3. Cursor MUST fade cleanly to alpha=0 by PaintEndMS and t=1.0 -> exact 0-diff!
			if ev := eng.evaluateCursor(tl.PaintEndMS()); ev.visible {
				t.Fatalf("%s cursor still visible at PaintEndMS (%d): %+v", style, tl.PaintEndMS(), ev)
			}
			atPaintEnd, _, err := eng.RenderAt(t.Context(), tl.PaintEndMS())
			if err != nil {
				t.Fatalf("RenderAt(PaintEndMS): %v", err)
			}
			mustEqualImages(t, style+" PaintEndMS 0-diff", atPaintEnd, wantFull)

			atFinal, _, err := eng.RenderNormalized(t.Context(), 1.0)
			if err != nil {
				t.Fatalf("RenderNormalized(1.0): %v", err)
			}
			mustEqualImages(t, style+" t=1.0 0-diff", atFinal, wantFull)
		})
	}
}

func TestIncludeVariantsStageSwappingExplodeAndZeroDiff(t *testing.T) {
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{256, 256},
		Brief:  pilot.Brief{Title: "variant-swap-test", Prompt: "Verify variants painting stage, exclusive swapping, explode cards, and 0-diff"},
		Shapes: map[string]pilot.Shape{
			"body":      {Path: "M 96 48 L 160 48 L 160 208 L 96 208 Z"},
			"hand-def":  {Path: "M 32 130 L 80 130 L 80 178 L 32 178 Z"},
			"hand-wave": {Path: "M 24 44 L 74 44 L 74 96 L 24 96 Z"},
			"hand-fist": {Path: "M 38 188 L 82 188 L 82 232 L 38 232 Z"},
		},
		Layers: []pilot.Layer{
			{
				ID: "body", Name: "身体",
				Marks: []pilot.Mark{
					{ID: "body-fill", Stage: pilot.Base, Source: "body", Color: "#f5d0dc"},
					{ID: "body-line", Stage: pilot.Lineart, Source: "body", Color: "#5a3c48", Stroke: 2.0},
				},
			},
			{
				ID: "left-hand", Name: "左手默认",
				VariantGroup: "left-hand", VariantName: "default",
				Marks: []pilot.Mark{
					{ID: "hand-def-fill", Stage: pilot.Base, Source: "hand-def", Color: "#fce0d0"},
					{ID: "hand-def-line", Stage: pilot.Lineart, Source: "hand-def", Color: "#5a3c48", Stroke: 2.0},
				},
			},
			{
				ID: "left-hand-wave", Name: "左手挥手",
				Alternate: true, VariantGroup: "left-hand", VariantName: "wave",
				Marks: []pilot.Mark{
					{ID: "hand-wave-fill", Stage: pilot.Base, Source: "hand-wave", Color: "#9ad6ff"},
					{ID: "hand-wave-line", Stage: pilot.Lineart, Source: "hand-wave", Color: "#2b5278", Stroke: 2.0},
				},
			},
			{
				ID: "left-hand-fist", Name: "左手握拳",
				Alternate: true, VariantGroup: "left-hand", VariantName: "fist",
				Marks: []pilot.Mark{
					{ID: "hand-fist-fill", Stage: pilot.Base, Source: "hand-fist", Color: "#a8e6a3"},
					{ID: "hand-fist-line", Stage: pilot.Lineart, Source: "hand-fist", Color: "#2f6a34", Stroke: 2.0},
				},
			},
		},
	}

	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	wantFull, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale: %v", err)
	}

	tl, err := Compose(rev, "proj-var", ComposeOptions{
		DurationMS:      10000,
		HoldFinalMS:     1000,
		IncludeVariants: true,
		Cursor:          &CursorConfig{Enabled: true, Style: CursorStyleBrush},
		Explode:         &ExplodeConfig{DurationMS: 4000, Style: ExplodeStyleSweep},
		PhaseTiming: PhaseTiming{
			Durations: map[string]int64{StageVariants: 3000},
		},
	})
	if err != nil {
		t.Fatalf("Compose(IncludeVariants): %v", err)
	}

	// 1. Verify variants stage exists right before reveal and honors -phase-duration variants=3s!
	var stageIDs []string
	var varStage TimelineStage
	for _, st := range tl.Stages {
		stageIDs = append(stageIDs, st.ID)
		if st.ID == StageVariants {
			varStage = st
		}
	}
	varIdx := slices.Index(stageIDs, StageVariants)
	revIdx := slices.Index(stageIDs, "reveal")
	if varIdx < 0 || revIdx < 0 || varIdx != revIdx-1 {
		t.Fatalf("expected %q immediately before reveal, got stages %v", StageVariants, stageIDs)
	}
	if varStage.EndMS-varStage.StartMS != 3000 {
		t.Fatalf("expected pinned variants stage 3000ms, got %dms", varStage.EndMS-varStage.StartMS)
	}

	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	if len(eng.variantSlots) != 2 {
		t.Fatalf("expected 2 variant slots (wave, fist), got %d: %+v", len(eng.variantSlots), eng.variantSlots)
	}

	// 2. During wave slot: wave marks active, default left-hand & fist swapped out!
	waveSlot := eng.variantSlots[0]
	waveMid := (waveSlot.startMS + waveSlot.endMS) / 2
	waveFrame, _, err := eng.Evaluate(waveMid)
	if err != nil {
		t.Fatal(err)
	}
	hasLayer := func(f pilot.ProgressiveFrame, id string) bool {
		return slices.ContainsFunc(f.Entries, func(e pilot.ProgressiveEntry) bool { return e.LayerID == id && e.Progress > 0 })
	}
	if !hasLayer(waveFrame, "left-hand-wave") || hasLayer(waveFrame, "left-hand") || hasLayer(waveFrame, "left-hand-fist") {
		t.Fatalf("during wave slot expected ONLY left-hand-wave visible (wave=%v def=%v fist=%v)",
			hasLayer(waveFrame, "left-hand-wave"), hasLayer(waveFrame, "left-hand"), hasLayer(waveFrame, "left-hand-fist"))
	}

	// 3. During fist slot: fist marks active, wave & default left-hand swapped out!
	fistSlot := eng.variantSlots[1]
	fistMid := (fistSlot.startMS + fistSlot.endMS) / 2
	fistFrame, _, err := eng.Evaluate(fistMid)
	if err != nil {
		t.Fatal(err)
	}
	if !hasLayer(fistFrame, "left-hand-fist") || hasLayer(fistFrame, "left-hand") || hasLayer(fistFrame, "left-hand-wave") {
		t.Fatalf("during fist slot expected ONLY left-hand-fist visible (fist=%v def=%v wave=%v)",
			hasLayer(fistFrame, "left-hand-fist"), hasLayer(fistFrame, "left-hand"), hasLayer(fistFrame, "left-hand-wave"))
	}

	// 4. During layer_explode: all 4 layers (2 base + 2 alternate variants) appear as independent cel cards!
	matte := color.NRGBA{R: 0xfa, G: 0xf4, B: 0xf6, A: 255}
	if _, _, err := eng.RenderViewportAt(t.Context(), tl.PaintEndMS()+2000, 1280, 720, matte); err != nil {
		t.Fatalf("RenderViewportAt(explode): %v", err)
	}
	if len(eng.explodeLayers) != 4 {
		t.Fatalf("expected 4 explode cards (2 base + 2 variants), got %d", len(eng.explodeLayers))
	}
	altCount := 0
	for _, l := range eng.explodeLayers {
		if l.IsAlternate {
			altCount++
		}
	}
	if altCount != 2 {
		t.Fatalf("expected 2 IsAlternate explode cards, got %d", altCount)
	}

	// 5. At PaintEndMS and t=1.0: exact 0-diff pixel-for-pixel match to pilot.RenderAtScale!
	atPaintEnd, _, err := eng.RenderAt(t.Context(), tl.PaintEndMS())
	if err != nil {
		t.Fatalf("RenderAt(PaintEndMS): %v", err)
	}
	mustEqualImages(t, "variants+cursor PaintEndMS 0-diff", atPaintEnd, wantFull)

	atFinal, _, err := eng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatalf("RenderNormalized(1.0): %v", err)
	}
	mustEqualImages(t, "variants+cursor+explode t=1.0 0-diff", atFinal, wantFull)
}

func TestCursorStaysStrictlyInsideCanvasViewport(t *testing.T) {
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{256, 256},
		Brief:  pilot.Brief{Title: "cursor-bounds-test", Prompt: "Verify cursor never draws into widescreen matte outside the canvas"},
		Layers: []pilot.Layer{
			{
				ID: "bleed", Name: "满出血笔触",
				Marks: []pilot.Mark{
					// Crosses from outside left (-80) to outside right (+340)
					{ID: "bleed-line", Stage: pilot.Lineart, Path: "M -80 128 L 340 128", Color: "#2b5278", Stroke: 4.0},
					// Entirely outside the right border of the 256x256 canvas
					{ID: "off-canvas", Stage: pilot.Lineart, Path: "M 280 100 L 340 140", Color: "#c93333", Stroke: 4.0},
					// Near the right border so the angled brush handle would extend past x=256 if unclipped
					{ID: "edge-line", Stage: pilot.Lineart, Path: "M 248 40 L 254 220", Color: "#2b5278", Stroke: 3.0},
				},
			},
		},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl := Timeline{
		Format:          Format,
		Mode:            ModeComposed,
		SourceRevision:  rev.ID,
		Canvas:          [2]int{256, 256},
		TotalDurationMS: 3000,
		HoldFinalMS:     300,
		Cursor:          &CursorConfig{Enabled: true, Style: CursorStyleBrush, Scale: 1.2},
		Stages:          []TimelineStage{{ID: "lineart", Label: "线稿", StartMS: 0, EndMS: 2700}},
		Events: []TimelineEvent{
			{ID: "e1", Kind: EventMarkDraw, StageID: "lineart", LayerID: "bleed", MarkID: "bleed-line", StartMS: 0, EndMS: 1000},
			{ID: "e2", Kind: EventMarkDraw, StageID: "lineart", LayerID: "bleed", MarkID: "off-canvas", StartMS: 1000, EndMS: 1800},
			{ID: "e3", Kind: EventMarkDraw, StageID: "lineart", LayerID: "bleed", MarkID: "edge-line", StartMS: 1800, EndMS: 2600},
		},
	}
	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	matte := color.NRGBA{R: 0xf7, G: 0xf2, B: 0xe6, A: 255}
	const outW, outH = 1280, 720
	// Fitted 256x256 inside 1280x720 occupies x in [280, 1000).
	canvasMinX, canvasMaxX := 280, 1000

	// During the left bleed segment (t=50ms -> x < 0, no prior stroke), cursor must not be visible.
	if ev := eng.evaluateCursor(50); ev.visible {
		t.Fatalf("expected cursor hidden during left bleed segment, got %+v", ev)
	}
	// Sample across all three events and assert:
	// 1. Any visible cursor tip & trail point stays strictly inside [0, 256] x [0, 256].
	// 2. ZERO matte pixels outside [canvasMinX, canvasMaxX) are modified.
	for _, ts := range []int64{50, 250, 500, 950, 1400, 2000, 2300} {
		if ev := eng.evaluateCursor(ts); ev.visible {
			if ev.x < 0 || ev.x > 256 || ev.y < 0 || ev.y > 256 {
				t.Fatalf("at t=%dms, cursor tip (%v,%v) is outside canvas [0,256]", ts, ev.x, ev.y)
			}
			for _, pt := range ev.trail {
				if pt.x < 0 || pt.x > 256 || pt.y < 0 || pt.y > 256 {
					t.Fatalf("at t=%dms, cursor trail point (%v,%v) is outside canvas [0,256]", ts, pt.x, pt.y)
				}
			}
		}
		vp, _, err := eng.RenderViewportAt(t.Context(), ts, outW, outH, matte)
		if err != nil {
			t.Fatalf("RenderViewportAt(%d): %v", ts, err)
		}
		for y := 0; y < outH; y++ {
			for x := 0; x < outW; x++ {
				if x >= canvasMinX && x < canvasMaxX {
					continue
				}
				c := vp.NRGBAAt(x, y)
				if c != matte {
					t.Fatalf("at t=%dms, cursor bled outside canvas into matte at (%d,%d): got %+v, want %+v", ts, x, y, c, matte)
				}
			}
		}
	}
}
