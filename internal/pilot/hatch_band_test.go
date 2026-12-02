package pilot

import (
	"slices"
	"strings"
	"testing"
)

func TestBandHatchFollowsPairedEdgesAndKeepsDensitySlots(t *testing.T) {
	clip := "M 20 30 C 40 30 60 30 80 30 L 104 70 C 84 70 64 70 44 70 Z"
	h := Hatch{Generator: HatchBandGenerator, CoordinateSpace: "document", Subdivisions: 1,
		LineWidth: 2, Band: &HatchBand{Count: 3, Bow: 1.5}}
	coarse, slots, err := h.outlineForClip(clip)
	if err != nil || !slices.Equal(slots, []int{8, 16, 24}) {
		t.Fatalf("invalid outline slots %v: %v", slots, err)
	}
	contour, err := ParseEditablePath(strings.Split(coarse, "\n")[0])
	if err != nil || len(contour) != 5 || contour[1].Kind != "C" {
		t.Fatalf("invalid curved band line: %v", err)
	}
	start, end := contour[0].Points[0], contour[2].Points[0]
	if start.X < 35 || start.X > 36 || start.Y < 29 || start.Y > 30 ||
		end.X < 58 || end.X > 59 || end.Y < 70 || end.Y > 71 {
		t.Fatalf("stroke does not join the expected quarter points: %v %v", start, end)
	}
	if _, err := pathMask(coarse, 0, 120, 90); err != nil {
		t.Fatal(err)
	}
	h.Subdivisions = 4
	fine, finer, err := h.outlineForClip(clip)
	if err != nil || len(finer) != 15 {
		t.Fatalf("invalid fine outline: %v", err)
	}
	fineLines := strings.Split(fine, "\n")
	for i, line := range strings.Split(coarse, "\n") {
		index, ok := slices.BinarySearch(finer, slots[i])
		if !ok || fineLines[index] != line {
			t.Fatalf("shared slot %d drifted", slots[i])
		}
	}
}

func TestBandHatchRejectsBadContoursAndBudget(t *testing.T) {
	h := Hatch{Generator: HatchBandGenerator, CoordinateSpace: "document", Subdivisions: 1,
		LineWidth: 1, Band: &HatchBand{Count: 3}}
	for _, clip := range []string{
		"M 20 30 L 80 30 L 80 70 L 20 70 Z",
		"M 20 30 C 40 30 60 30 80 30 L 80 30 C 60 30 40 30 20 30 Z",
	} {
		if _, _, err := h.outlineForClip(clip); err == nil || !strings.Contains(err.Error(), "E_GEOMETRY") {
			t.Fatalf("bad clip accepted: %v", err)
		}
	}
	h.Band.Count = MaxHatchLines
	h.Subdivisions = 2
	if err := h.ValidateForEditing(); err == nil || !strings.Contains(err.Error(), "E_RESOURCE_LIMIT") {
		t.Fatalf("excessive band accepted: %v", err)
	}
}

func TestBandHatchUsesSeparateAuthoredStationsAndPreservesThemWhenRefined(t *testing.T) {
	clip := "M 0 10 C 20 10 40 10 60 10 L 60 30 C 40 30 20 30 0 30 Z"
	h := Hatch{Generator: HatchBandGenerator, CoordinateSpace: "document", Subdivisions: 1,
		LineWidth: 1, Band: &HatchBand{Stations: []GuidePoint{{.25, .4}, {.68, .8}}}}
	coarse, slots, err := h.outlineForClip(clip)
	if err != nil || !slices.Equal(slots, []int{8, 16}) {
		t.Fatalf("invalid station slots %v: %v", slots, err)
	}
	contour, err := ParseEditablePath(strings.Split(coarse, "\n")[0])
	if err != nil {
		t.Fatal(err)
	}
	start, end := contour[0].Points[0], contour[1].Points[0]
	if start.X < 15 || start.X > 15.5 || end.X < 24 || end.X > 24.5 {
		t.Fatalf("stroke did not join the two authored stations: %v %v", start, end)
	}
	h.Subdivisions = 4
	fine, fineSlots, err := h.outlineForClip(clip)
	if err != nil || len(fineSlots) != 11 {
		t.Fatalf("invalid refinement: %v, %v", fineSlots, err)
	}
	fineLines := strings.Split(fine, "\n")
	for i, stroke := range strings.Split(coarse, "\n") {
		slot, found := slices.BinarySearch(fineSlots, slots[i])
		if !found || stroke != fineLines[slot] {
			t.Fatalf("authored station %d drifted", i)
		}
	}
	h.Band.Stations[1] = GuidePoint{.75, .36}
	if err := h.ValidateForEditing(); err == nil {
		t.Fatal("crossing or reversed stations accepted")
	}
}
