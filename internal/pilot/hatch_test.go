package pilot

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestHatchLatticePreservesSharedSlots(t *testing.T) {
	h := hatchFixture()
	coarse, slots, err := h.outline()
	if err != nil {
		t.Fatal(err)
	}
	h.Subdivisions = 8
	fine, finer, err := h.outline()
	if err != nil || len(finer) <= len(slots) {
		t.Fatalf("density did not add lines: %v", err)
	}
	lines := strings.Split(fine, "\n")
	for i, line := range strings.Split(coarse, "\n") {
		k, present := slices.BinarySearch(finer, slots[i])
		if !present || lines[k] != line {
			t.Fatalf("shared hatch slot %d changed", slots[i])
		}
	}
	if _, err := pathMask(fine, 0, Width, Height); err != nil {
		t.Fatal(err)
	}
	h.Subdivisions = 1
	replay, old, err := h.outline()
	if err != nil || replay != coarse || !slices.Equal(old, slots) {
		t.Fatalf("restoring density did not restore the old lattice: %v", err)
	}
}

func TestHatchGuideRejectsDegenerateAndOverBudgetInput(t *testing.T) {
	h := hatchFixture()
	h.Guide = []GuidePoint{{30, 30}, {30, 30}}
	if _, _, err := h.outline(); err == nil {
		t.Fatal("zero length guide was accepted")
	}
	h.Guide = []GuidePoint{{0, 0}, {1000, 1000}}
	h.Subdivisions, h.BaseSpacing = 8, 2
	if _, _, err := h.outline(); err == nil || !strings.Contains(err.Error(), "E_RESOURCE_LIMIT") {
		t.Fatalf("large hatch returned %v", err)
	}
}

func TestHatchWithRetiredGeneratorKeepsFrozenGeometry(t *testing.T) {
	p := New()
	rev := p.Revisions[0]
	h := hatchFixture()
	layer := Layer{ID: "hatch-layer", Name: "Hatch", Marks: []Mark{
		{ID: "fabric-hatch", Color: "#91a99e", Stage: Shade, Clip: "coat", Hatch: &h},
	}}
	rev, err := rev.RebuildDrawing(rev.Shapes, append(rev.Layers, layer))
	if err != nil {
		t.Fatal(err)
	}
	im := renderTest(t, rev)
	last := len(rev.Frozen) - 1
	before := rev.Frozen[last]
	h.Generator = "hatch-retired.v0"
	rev.Frozen[last].HatchBinding, err = h.binding(before.Path, before.HatchSlots, before.ClipPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(im.Pix, renderTest(t, rev).Pix) {
		t.Fatal("retired hatch did not replay")
	}
	shapes := maps.Clone(rev.Shapes)
	shapes["coat"] = Shape{Path: "M 110 470 L 156 470 L 156 520 L 110 520 Z"}
	after, err := rev.RebuildDrawing(shapes, rev.Layers)
	if err != nil {
		t.Fatal(err)
	}
	actual := after.Frozen[last]
	if actual.Path != before.Path || !slices.Equal(actual.HatchSlots, before.HatchSlots) ||
		actual.HatchBinding != rev.Frozen[last].HatchBinding || actual.ClipPath != shapes["coat"].Path {
		t.Fatal("mask update did not preserve the frozen hatch")
	}
}

func hatchFixture() Hatch {
	return Hatch{Generator: HatchGenerator, CoordinateSpace: "document", Guide: []GuidePoint{
		{100, 500}, {122, 493}, {122, 493}, {156, 490}, {169, 493},
	}, BaseSpacing: 12, Subdivisions: 1, Angle: -65, LineLength: 24, LineWidth: 1.5}
}
