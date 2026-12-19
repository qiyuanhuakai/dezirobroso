package timeline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"dezirobroso/internal/pilot"
)

// autoTestRevision builds a revision with a parameterized stroke count so tests can
// check that a content-derived duration follows the artwork.
func autoTestRevision(t *testing.T, strokes int) pilot.Revision {
	t.Helper()
	marks := make([]pilot.Mark, 0, strokes)
	for i := range strokes {
		x := 60 + (i%10)*60
		y := 120 + (i/10)*60
		marks = append(marks, pilot.Mark{
			ID:     fmt.Sprintf("sweep-%03d", i),
			Stage:  pilot.Lineart,
			Path:   fmt.Sprintf("M %d %d L %d %d", x, y, x+50, y+10),
			Color:  "#2b2028",
			Stroke: 2.0,
		})
	}
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{768, 960},
		Brief:  pilot.Brief{Title: "auto-test", Prompt: "auto duration test"},
		Shapes: map[string]pilot.Shape{
			"body": {Path: "M 180 120 L 580 120 L 580 840 L 180 840 Z"},
		},
		Layers: []pilot.Layer{{ID: "garment", Name: "衣身", Marks: marks}},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	return proj.Revisions[0]
}

// A content-derived duration must keep every drawing stage legible: no stage may run
// more strokes in flight than the requested concurrency.
func TestComposeAutoDurationKeepsEveryStageReadable(t *testing.T) {
	rev := phaseTestRevision(t)
	tl, err := Compose(rev, "p", ComposeOptions{HoldFinalMS: 2000, Overlap: 0.18})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if err := tl.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if tl.TotalDurationMS <= 0 || tl.TotalDurationMS%1000 != 0 {
		t.Fatalf("auto duration = %dms, want a positive whole-second length", tl.TotalDurationMS)
	}
	paces := tl.StagePaces()
	if len(paces) == 0 {
		t.Fatal("StagePaces returned no stages")
	}
	checked := 0
	for _, pace := range paces {
		if pace.ID == "reveal" || pace.ID == StageLayerExplode || pace.Events == 0 {
			continue
		}
		checked++
		if pace.Concurrency > DefaultMaxConcurrency+0.2 {
			t.Fatalf("stage %q runs %.2f strokes in flight, want <= %.2f", pace.ID, pace.Concurrency, DefaultMaxConcurrency)
		}
	}
	if checked == 0 {
		t.Fatal("no drawing stage was checked for readability")
	}
}

// Adding artwork must lengthen an auto timeline instead of squeezing the new strokes.
func TestComposeAutoDurationGrowsWithArtwork(t *testing.T) {
	small, err := Compose(autoTestRevision(t, 40), "p", ComposeOptions{HoldFinalMS: 2000})
	if err != nil {
		t.Fatalf("Compose (40 strokes): %v", err)
	}
	large, err := Compose(autoTestRevision(t, 160), "p", ComposeOptions{HoldFinalMS: 2000})
	if err != nil {
		t.Fatalf("Compose (160 strokes): %v", err)
	}
	if large.TotalDurationMS <= small.TotalDurationMS {
		t.Fatalf("more strokes did not lengthen the auto timeline: 40=%dms 160=%dms", small.TotalDurationMS, large.TotalDurationMS)
	}
}

// A pinned duration must still crowd the artwork, proving auto is not just the old default.
func TestComposePinnedDurationStaysCrowded(t *testing.T) {
	rev := autoTestRevision(t, 160)
	pinned, err := Compose(rev, "p", ComposeOptions{DurationMS: 6000, HoldFinalMS: 500})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var worst float64
	for _, pace := range pinned.StagePaces() {
		if pace.Events > 0 && pace.Concurrency > worst {
			worst = pace.Concurrency
		}
	}
	if worst <= DefaultMaxConcurrency {
		t.Fatalf("pinned 6s timeline ran at %.2f strokes in flight, expected the artwork to be squeezed", worst)
	}
}

// Percentage pins only make sense against an explicit budget.
func TestComposeAutoDurationRejectsPercentagePins(t *testing.T) {
	rev := phaseTestRevision(t)
	_, err := Compose(rev, "p", ComposeOptions{
		PhaseTiming: PhaseTiming{Shares: map[string]float64{"lineart": 0.25}},
	})
	if err == nil {
		t.Fatal("expected percentage pins without an explicit duration to fail")
	}
}

// Absolute step pins still win over the derived length.
func TestComposeAutoDurationHonoursPinnedStage(t *testing.T) {
	rev := phaseTestRevision(t)
	tl, err := Compose(rev, "p", ComposeOptions{
		HoldFinalMS: 2000,
		PhaseTiming: PhaseTiming{Durations: map[string]int64{"lineart": 3000}},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if dur := stageDurations(tl)["lineart"]; dur != 3000 {
		t.Fatalf("pinned lineart stage = %dms, want 3000ms", dur)
	}
}
