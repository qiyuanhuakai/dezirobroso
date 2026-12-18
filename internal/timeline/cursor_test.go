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
