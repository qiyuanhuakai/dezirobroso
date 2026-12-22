package pilot

import (
	"math"
	"strings"
	"testing"
)

func TestRibbonBrushLifecycleValidatePaletteAndTransform(t *testing.T) {
	rb := &RibbonBrush{
		Path:          "M 20 50 Q 100 10 180 50",
		Width:         16,
		OutlineWidth:  2.5,
		OutlineColor:  "$ink",
		OutlineCap:    StrokeCapRound,
		OutlineJoin:   StrokeJoinRound,
		TaperStart:    0.2,
		TaperEnd:      0.3,
		PressureWidth: []float64{0.5, 1.0, 0.7},
	}
	resolved, err := rb.ResolvePalette(map[string]string{"ink": "#1a1a2e"})
	if err != nil {
		t.Fatalf("ResolvePalette failed: %v", err)
	}
	if resolved.OutlineColor != "#1a1a2e" {
		t.Fatalf("unexpected resolved outline color: %q", resolved.OutlineColor)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := resolved.Clone()
	if !resolved.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	cp.PressureWidth[1] = 1.4
	if resolved.Equal(cp) {
		t.Fatal("Clone must deep-copy PressureWidth")
	}

	tr, err := resolved.Transform(func(x, y float64) (float64, float64) { return x + 10, y + 20 }, 2.0)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if tr.Width != 32 || tr.OutlineWidth != 5 {
		t.Fatalf("unexpected transformed widths: width=%g outline=%g", tr.Width, tr.OutlineWidth)
	}

	bad := []*RibbonBrush{
		{Path: "", Width: 10},
		{Path: "BAD", Width: 10},
		{Path: "M 0 0 L 10 0", Width: 0},
		{Path: "M 0 0 L 10 0", Width: 10, OutlineWidth: -1},
		{Path: "M 0 0 L 10 0", Width: 10, OutlineCap: "pointy"},
		{Path: "M 0 0 L 10 0", Width: 10, TaperStart: 1.5},
		{Path: "M 0 0 L 10 0", Width: 10, PressureWidth: []float64{1.0}},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestRibbonBrushCompileFillAndTaper(t *testing.T) {
	// Tapered horizontal ribbon should be wider in the middle than near its start/end tips.
	rb := &RibbonBrush{
		Path:         "M 20 80 L 220 80",
		Width:        24,
		OutlineWidth: 2,
		TaperStart:   0.3,
		TaperEnd:     0.3,
	}
	fillPath, outlinePath, err := rb.CompilePaths()
	if err != nil {
		t.Fatalf("CompilePaths failed: %v", err)
	}
	if !strings.HasPrefix(fillPath, "M ") || !strings.HasSuffix(fillPath, " Z") {
		t.Fatalf("expected closed fillPath, got %q", fillPath)
	}
	if outlinePath == "" {
		t.Fatal("expected non-empty outlinePath")
	}
	bounds, err := PathBounds(fillPath)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(bounds.Height-24) > 2.0 || bounds.Width < 195 {
		t.Fatalf("unexpected ribbon bounds: %+v", bounds)
	}

	// Rasterize and check middle height (~24px) > tip height near x=25 (~6px).
	mask, err := pathMask(fillPath, 0, 260, 160)
	if err != nil {
		t.Fatal(err)
	}
	colHeight := func(x int) int {
		h := 0
		for y := range 160 {
			if mask.Alpha16At(x, y).A > 32767 {
				h++
			}
		}
		return h
	}
	tipH := colHeight(28)
	midH := colHeight(120)
	if !(midH >= 22 && tipH > 0 && tipH < midH/2) {
		t.Fatalf("expected smooth taper: tipH=%d midH=%d", tipH, midH)
	}

	// Closed ribbon loop (donut ring).
	closedRB := &RibbonBrush{
		Path:  "M 60 60 L 140 60 L 140 140 L 60 140 Z",
		Width: 12,
	}
	cFill, cOut, err := closedRB.CompilePaths()
	if err != nil {
		t.Fatalf("closed CompilePaths failed: %v", err)
	}
	if strings.Count(cFill, " Z") != 2 || strings.Count(cOut, " Z") != 2 {
		t.Fatalf("expected 2 concentric loops (outer+inner) for closed ribbon, got fill=%d out=%d",
			strings.Count(cFill, " Z"), strings.Count(cOut, " Z"))
	}
}

func TestRibbonBrushDoubleLineMode(t *testing.T) {
	rb := &RibbonBrush{
		Path:         "M 20 80 Q 120 20 220 80",
		Width:        14,
		OutlineWidth: 2,
		TaperStart:   0.25,
		TaperEnd:     0.25,
		DoubleLine:   true,
	}
	fillPath, outlinePath, err := rb.CompilePaths()
	if err != nil {
		t.Fatalf("DoubleLine CompilePaths failed: %v", err)
	}
	if fillPath != "" {
		t.Fatalf("expected empty fillPath in DoubleLine mode, got %q", fillPath)
	}
	// Must contain exactly 2 open parallel subpaths (two "M " commands, no " Z").
	if strings.Count(outlinePath, "M ") != 2 {
		t.Fatalf("expected 2 parallel subpaths in DoubleLine outlinePath, got %d", strings.Count(outlinePath, "M "))
	}
	if strings.Contains(outlinePath, "Z") {
		t.Fatalf("expected open parallel edge strokes for open DoubleLine path, got %q", outlinePath)
	}
	if _, err := parseContours(outlinePath, true); err != nil {
		t.Fatalf("DoubleLine outlinePath failed to parse: %v", err)
	}
}
