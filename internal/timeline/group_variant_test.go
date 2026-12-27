package timeline

import (
	"context"
	"testing"

	"dezirobroso/internal/pilot"
)

func makeGroupVariantTestRevision(t *testing.T) pilot.Revision {
	t.Helper()
	mark := func(id string, stage pilot.Stage, color, path string) pilot.Mark {
		return pilot.Mark{
			ID:    id,
			Stage: stage,
			Color: color,
			Path:  path,
		}
	}
	rev := pilot.Revision{
		ID:      "r001",
		Width:   128,
		Height:  128,
		Profile: pilot.RenderProfile,
		Groups: []pilot.LayerGroup{
			{ID: "outfit-spring", Name: "Spring", Hidden: false},
			{ID: "outfit-petal", Name: "Petal", Hidden: true},
		},
		Layers: []pilot.Layer{
			{
				ID:    "base-body",
				Name:  "Body",
				Marks: []pilot.Mark{mark("m-body", pilot.Base, "#f5d8c8", "M 20 20 L 60 20 L 60 100 L 20 100 Z")},
			},
			{
				ID:    "spring-dress",
				Name:  "Spring Dress",
				Group: "outfit-spring",
				Marks: []pilot.Mark{mark("m-spring", pilot.Base, "#f2b8c6", "M 24 40 L 80 40 L 80 96 L 24 96 Z")},
			},
			{
				ID:        "unrelated-alt",
				Name:      "Unrelated Alt",
				Alternate: true,
				Marks:     []pilot.Mark{mark("m-alt", pilot.Lineart, "#222222", "M 10 10 L 30 10 L 30 30 Z")},
			},
			{
				ID:    "petal-dress",
				Name:  "Petal Dress",
				Group: "outfit-petal",
				Marks: []pilot.Mark{
					mark("m-petal-line", pilot.Lineart, "#5a3338", "M 30 36 L 96 36 L 96 108 L 30 108 Z"),
					mark("m-petal-base", pilot.Base, "#e58fb0", "M 30 36 L 96 36 L 96 108 L 30 108 Z"),
				},
			},
			{
				ID:        "petal-detached-alt",
				Name:      "Petal Detached Alt",
				Group:     "outfit-petal",
				Alternate: true,
				Marks:     []pilot.Mark{mark("m-petal-alt", pilot.Base, "#33aa33", "M 0 0 L 20 20 L 0 20 Z")},
			},
		},
	}
	if err := rev.FreezeAll(); err != nil {
		t.Fatalf("FreezeAll: %v", err)
	}
	return rev
}

func TestHiddenGroupExcludedWithoutGroupVariants(t *testing.T) {
	rev := makeGroupVariantTestRevision(t)
	tl, err := Compose(rev, "proj-gv", ComposeOptions{
		RevisionID:      rev.ID,
		DurationMS:      8000,
		IncludeVariants: true,
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	for _, ev := range tl.Events {
		if ev.LayerID == "petal-dress" || ev.LayerID == "petal-detached-alt" {
			t.Fatalf("hidden group layer %q must not be scheduled without GroupVariants", ev.LayerID)
		}
	}
}

func TestGroupVariantsSwapsAndPreservesRevealIdentity(t *testing.T) {
	rev := makeGroupVariantTestRevision(t)
	proj := &ProjectData{
		ProjectID: "proj-gv",
		Revisions: []pilot.Revision{rev},
		ByID:      map[string]pilot.Revision{rev.ID: rev},
	}
	tl, err := Compose(rev, proj.ProjectID, ComposeOptions{
		RevisionID: rev.ID,
		DurationMS: 10000,
		GroupVariants: []GroupVariant{
			{
				Name:       "outfit:petal",
				Label:      "衣装 · 此去人间",
				ShowGroups: []string{"outfit-petal"},
				HideGroups: []string{"outfit-spring"},
			},
		},
		LayerPanel: &LayerPanelConfig{Enabled: true, Theme: "light"},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !tl.IncludeVariants {
		t.Fatalf("expected IncludeVariants to be enabled automatically")
	}

	var variantStart, variantEnd int64
	foundPetal, foundSpring := false, false
	for _, ev := range tl.Events {
		if ev.LayerID == "petal-detached-alt" || ev.LayerID == "unrelated-alt" {
			t.Fatalf("detached/unrelated alt layer %q must be hidden when GroupVariants is active", ev.LayerID)
		}
		if ev.LayerID == "spring-dress" {
			foundSpring = true
		}
		if ev.LayerID == "petal-dress" {
			foundPetal = true
			if ev.StageID != StageVariants {
				t.Fatalf("expected petal-dress in %q stage, got %q", StageVariants, ev.StageID)
			}
			if variantStart == 0 || ev.StartMS < variantStart {
				variantStart = ev.StartMS
			}
			if ev.EndMS > variantEnd {
				variantEnd = ev.EndMS
			}
		}
	}
	if !foundSpring || !foundPetal {
		t.Fatalf("expected both spring-dress (%v) and petal-dress (%v) scheduled", foundSpring, foundPetal)
	}

	// Verify input revision was not mutated.
	if !rev.IsGroupHidden("outfit-petal") {
		t.Fatalf("original revision group visibility was mutated")
	}

	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}

	// During petal variant slot: petal visible, spring hidden.
	midVariant := (variantStart + variantEnd) / 2
	slot := eng.activeVariantSlot(midVariant)
	if slot == nil || slot.variantName != "outfit:petal" {
		t.Fatalf("expected active slot outfit:petal at %dms, got %+v", midVariant, slot)
	}
	if eng.layerVisibleAtSlot("spring-dress", slot) {
		t.Fatalf("expected spring-dress hidden during outfit:petal slot")
	}
	if !eng.layerVisibleAtSlot("petal-dress", slot) {
		t.Fatalf("expected petal-dress visible during outfit:petal slot")
	}

	// Render inside petal slot and at PaintEndMS (Spring intact reveal).
	if _, _, err := eng.RenderAt(context.Background(), midVariant); err != nil {
		t.Fatalf("RenderAt midVariant: %v", err)
	}
	revealSlot := eng.activeVariantSlot(tl.PaintEndMS())
	if revealSlot != nil {
		t.Fatalf("expected nil slot at PaintEndMS, got %+v", revealSlot)
	}
	if eng.layerVisibleAtSlot("petal-dress", revealSlot) {
		t.Fatalf("expected petal-dress hidden at PaintEndMS")
	}
	if !eng.layerVisibleAtSlot("spring-dress", revealSlot) {
		t.Fatalf("expected spring-dress visible at PaintEndMS")
	}
	if _, _, err := eng.RenderAt(context.Background(), tl.PaintEndMS()); err != nil {
		t.Fatalf("RenderAt PaintEndMS: %v", err)
	}

	// Verify LayerPanel pass tag resolves pilot.Mark stage cleanly.
	cache := eng.ensureLayerPanelCache()
	pe := eng.evalPanelStateAt(cache, midVariant, explodeEval{})
	if pe.stageLabel != "衣装 · 此去人间" {
		t.Fatalf("expected stageLabel %q, got %q", "衣装 · 此去人间", pe.stageLabel)
	}
	foundPass := ""
	for _, tag := range pe.passTags {
		if tag != "" {
			foundPass = tag
			break
		}
	}
	if foundPass != "线稿" && foundPass != "底色" {
		t.Fatalf("expected vector pass tag 线稿 or 底色 during petal slot, got %q", foundPass)
	}
}
