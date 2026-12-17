package timeline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"dezirobroso/internal/pilot"
)

// phaseTestRevision builds a small but phase-complete revision: guides, lineart, base fill,
// one shadow, one hatch texture, and a dozen near-invisible glow rings (lowlights).
func phaseTestRevision(t *testing.T) pilot.Revision {
	t.Helper()
	guides := []pilot.Guide{{Path: "M 60 80 L 700 80", Stroke: 1.0}}
	var marks []pilot.Mark
	for i := range 20 {
		x := 60 + (i%5)*120
		y := 120 + (i/5)*120
		marks = append(marks, pilot.Mark{
			ID:     fmt.Sprintf("branch-sweep-%02d", i),
			Stage:  pilot.Lineart,
			Path:   fmt.Sprintf("M %d %d L %d %d", x, y, x+90, y+12),
			Color:  "#2b2028",
			Stroke: 2.0,
		})
	}
	marks = append(marks, pilot.Mark{ID: "body-fill", Stage: pilot.Base, Source: "body", Color: "#3a5678"})
	marks = append(marks, pilot.Mark{
		ID: "body-shadow", Stage: pilot.Shade, Clip: "body",
		Path: "M 180 420 L 580 420 L 580 840 L 180 840 Z", Color: "#22344a",
	})
	for i := range 12 {
		opacity := uint16(900) // ~1.4%: visually negligible
		x := 200 + (i%4)*90
		y := 200 + (i/4)*90
		marks = append(marks, pilot.Mark{
			ID:      fmt.Sprintf("glow-ring-%02d", i),
			Stage:   pilot.Shade,
			Path:    fmt.Sprintf("M %d %d L %d %d L %d %d L %d %d Z", x, y, x+60, y, x+60, y+60, x, y+60),
			Color:   "#ffe8a8",
			Opacity: &opacity,
		})
	}
	marks = append(marks, pilot.Mark{
		ID: "hatch-00", Stage: pilot.Shade, Clip: "body", Color: "#354a5c",
		Hatch: &pilot.Hatch{
			Generator: pilot.HatchGenerator, CoordinateSpace: "document",
			Guide:       []pilot.GuidePoint{{220, 300}, {380, 300}},
			BaseSpacing: 16, Subdivisions: 1, Angle: 45, LineLength: 20, LineWidth: 1.2,
		},
	})
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{768, 960},
		Brief:  pilot.Brief{Title: "phase-test", Prompt: "phase timing test", Guides: guides},
		Shapes: map[string]pilot.Shape{
			"body": {Path: "M 180 120 L 580 120 L 580 840 L 180 840 Z"},
		},
		Layers: []pilot.Layer{{ID: "garment", Name: "衣身", Marks: marks}},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	return p.Revisions[0]
}

func stageDurations(tl Timeline) map[string]int64 {
	out := make(map[string]int64, len(tl.Stages))
	for _, st := range tl.Stages {
		out[st.ID] = st.EndMS - st.StartMS
	}
	return out
}

func TestComposePinnedPhaseDuration(t *testing.T) {
	rev := phaseTestRevision(t)
	tl, err := Compose(rev, "p", ComposeOptions{
		DurationMS:  40000,
		HoldFinalMS: 2000,
		Overlap:     0.18,
		PhaseTiming: PhaseTiming{Durations: map[string]int64{"highlights": 3000}},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if err := tl.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	dur := stageDurations(tl)
	if dur["highlights"] != 3000 {
		t.Fatalf("pinned highlights stage = %dms, want 3000ms", dur["highlights"])
	}
	if tl.TotalDurationMS != 40000 {
		t.Fatalf("total duration = %dms, want 40000ms", tl.TotalDurationMS)
	}
}

func TestComposeMergedPhaseGroup(t *testing.T) {
	rev := phaseTestRevision(t)
	tl, err := Compose(rev, "p", ComposeOptions{
		DurationMS:  40000,
		HoldFinalMS: 2000,
		Overlap:     0.18,
		PhaseTiming: PhaseTiming{Merge: [][]string{{"textures", "highlights"}}},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	dur := stageDurations(tl)
	if _, ok := dur["textures+highlights"]; !ok {
		t.Fatalf("expected merged stage textures+highlights, got %v", dur)
	}
	if _, ok := dur["textures"]; ok {
		t.Fatalf("textures should not remain a separate stage: %v", dur)
	}
	if _, ok := dur["highlights"]; ok {
		t.Fatalf("highlights should not remain a separate stage: %v", dur)
	}
	merged := 0
	for _, ev := range tl.Events {
		if ev.StageID == "textures+highlights" {
			merged++
		}
	}
	if merged != 13 {
		t.Fatalf("merged stage should schedule 12 glow marks + 1 hatch, got %d events", merged)
	}
}

func TestComposeAutoCompressShrinksInconspicuousPhase(t *testing.T) {
	rev := phaseTestRevision(t)
	base, err := Compose(rev, "p", ComposeOptions{DurationMS: 40000, HoldFinalMS: 2000, Overlap: 0.18})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	auto, err := Compose(rev, "p", ComposeOptions{
		DurationMS:  40000,
		HoldFinalMS: 2000,
		Overlap:     0.18,
		PhaseTiming: PhaseTiming{AutoCompress: true},
	})
	if err != nil {
		t.Fatalf("Compose(auto): %v", err)
	}
	baseDur := stageDurations(base)
	autoDur := stageDurations(auto)
	if autoDur["highlights"] >= baseDur["highlights"] {
		t.Fatalf("auto-compress should shrink the inconspicuous highlights stage (%dms -> %dms)", baseDur["highlights"], autoDur["highlights"])
	}
	if auto.TotalDurationMS != base.TotalDurationMS {
		t.Fatalf("auto-compress must keep total duration (%dms vs %dms)", auto.TotalDurationMS, base.TotalDurationMS)
	}
}

func TestComposeRejectsInvalidPhaseTiming(t *testing.T) {
	rev := phaseTestRevision(t)
	cases := []struct {
		name string
		pt   PhaseTiming
	}{
		{"unknown phase", PhaseTiming{Durations: map[string]int64{"nope": 1000}}},
		{"over budget", PhaseTiming{Durations: map[string]int64{"highlights": 60000}}},
		{"non adjacent merge", PhaseTiming{Merge: [][]string{{"base_fills", "highlights"}}}},
		{"inactive phase", PhaseTiming{Durations: map[string]int64{"structure": 1000}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Compose(rev, "p", ComposeOptions{DurationMS: 40000, HoldFinalMS: 2000, PhaseTiming: tc.pt}); err == nil {
				t.Fatalf("expected an error for %s", tc.name)
			}
		})
	}
}

func TestComposePinnedMergedGroup(t *testing.T) {
	rev := phaseTestRevision(t)
	tl, err := Compose(rev, "p", ComposeOptions{
		DurationMS:  40000,
		HoldFinalMS: 2000,
		Overlap:     0.18,
		PhaseTiming: PhaseTiming{
			Merge:     [][]string{{"textures", "highlights"}},
			Durations: map[string]int64{"textures+highlights": 5000},
		},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	dur := stageDurations(tl)
	if dur["textures+highlights"] != 5000 {
		t.Fatalf("pinned merged group = %dms, want 5000ms", dur["textures+highlights"])
	}
	if tl.TotalDurationMS != 40000 {
		t.Fatalf("total duration = %dms, want 40000ms", tl.TotalDurationMS)
	}
}
