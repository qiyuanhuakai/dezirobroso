package pilot

import (
	"math"
	"strings"
	"testing"
)

func TestPathBlendSpecLifecyclePaletteTransformAndCompileSteps(t *testing.T) {
	spec := &PathBlendSpec{
		PathA:       "M 10 10 L 50 10 L 50 50 L 10 50 Z",
		PathB:       "M 110 10 L 150 10 L 150 50 L 110 50 Z",
		Steps:       3,
		ColorStart:  "$start",
		ColorEnd:    "$end",
		ColorSpace:  GradientSpacePigment,
		StrokeStart: 2,
		StrokeEnd:   8,
	}
	resolved, err := spec.ResolvePalette(map[string]string{
		"start": "#0000ff",
		"end":   "#ffff00",
	})
	if err != nil {
		t.Fatalf("ResolvePalette failed: %v", err)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := resolved.Clone()
	if !resolved.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	tr, err := resolved.Transform(func(x, y float64) (float64, float64) { return x + 20, y + 10 }, 2.0)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if tr.StrokeStart != 4 || tr.StrokeEnd != 16 {
		t.Fatalf("unexpected transformed stroke widths: %g -> %g", tr.StrokeStart, tr.StrokeEnd)
	}

	steps, err := resolved.CompileSteps()
	if err != nil {
		t.Fatalf("CompileSteps failed: %v", err)
	}
	if len(steps) != 5 {
		t.Fatalf("expected 5 total steps (A + 3 mid + B), got %d", len(steps))
	}
	if steps[0].Color != "#0000ff" || steps[4].Color != "#ffff00" {
		t.Fatalf("endpoint colors mismatch: start=%s end=%s", steps[0].Color, steps[4].Color)
	}
	// Pigment midpoint of blue + yellow should be greenish (G > R and G > B).
	midRGB, err := parseColor(steps[2].Color)
	if err != nil {
		t.Fatalf("invalid midpoint color %q: %v", steps[2].Color, err)
	}
	mr, mg, mb := (midRGB>>16)&255, (midRGB>>8)&255, midRGB&255
	if !(mg > mr+30 && mg > mb+20) {
		t.Fatalf("expected green pigment midpoint color, got %s (RGB=%d,%d,%d)", steps[2].Color, mr, mg, mb)
	}
	if math.Abs(float64(steps[2].Stroke)-5.0) > 1e-4 {
		t.Fatalf("expected midpoint stroke=5, got %g", steps[2].Stroke)
	}

	bad := []*PathBlendSpec{
		{PathA: "", PathB: "M 0 0 L 10 0", Steps: 3},
		{PathA: "M 0 0 L 10 0", PathB: "", Steps: 3},
		{PathA: "M 0 0 L 10 0", PathB: "M 0 10 L 10 10", Steps: 0},
		{PathA: "M 0 0 L 10 0", PathB: "M 0 10 L 10 10", Steps: 65},
		{PathA: "M 0 0 L 10 0", PathB: "M 0 10 L 10 10", Steps: 2, ColorSpace: "cmyk"},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestBlendPathsSmoothInterpolationAndWindingAlignment(t *testing.T) {
	// Closed square at x=[0..40] morphing to reversed-winding square at x=[100..140].
	sqA := "M 0 0 L 40 0 L 40 40 L 0 40 Z"
	sqBReversed := "M 140 40 L 140 0 L 100 0 L 100 40 Z"

	blended, err := BlendPaths(sqA, sqBReversed, 3)
	if err != nil {
		t.Fatalf("BlendPaths failed: %v", err)
	}
	if len(blended) != 3 {
		t.Fatalf("expected 3 blended paths, got %d", len(blended))
	}

	expectedX := [3]float64{25, 50, 75}
	for i, p := range blended {
		if !strings.HasPrefix(p, "M ") || !strings.HasSuffix(p, " Z") {
			t.Fatalf("step %d expected closed path, got %q", i, p)
		}
		b, err := PathBounds(p)
		if err != nil {
			t.Fatalf("step %d PathBounds failed: %v", i, err)
		}
		if math.Abs(b.MinX-expectedX[i]) > 1.5 || math.Abs(b.Width-40) > 2.0 || math.Abs(b.Height-40) > 2.0 {
			t.Fatalf("step %d unexpected bounds (possible twist/phase error): %+v", i, b)
		}
	}

	// Open curved paths blend smoothly too.
	openA := "M 0 0 Q 50 0 100 0"
	openB := "M 0 100 Q 50 140 100 100"
	midOpen, err := BlendPaths(openA, openB, 1)
	if err != nil {
		t.Fatalf("open BlendPaths failed: %v", err)
	}
	if len(midOpen) != 1 || strings.Contains(midOpen[0], "Z") {
		t.Fatalf("expected single open blended path, got %v", midOpen)
	}
	bMid, err := PathBounds(midOpen[0])
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(bMid.MinY-50) > 2.0 || bMid.MaxY <= 55 {
		t.Fatalf("unexpected open midpoint curve bounds: %+v", bMid)
	}
}
