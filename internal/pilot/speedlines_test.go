package pilot

import (
	"strings"
	"testing"
)

func TestSpeedlinesLifecycleAndValidate(t *testing.T) {
	focus := &SpeedlinesSpec{
		Kind:        SpeedlinesFocus,
		CenterX:     100,
		CenterY:     120,
		InnerRadius: 30,
		OuterRadius: 150,
		Count:       48,
		MinWidth:    1.0,
		MaxWidth:    5.0,
		Taper:       1.0,
		Jitter:      0.4,
		Seed:        77,
	}
	if err := focus.Validate(); err != nil {
		t.Fatalf("focus Validate failed: %v", err)
	}
	cp := focus.Clone()
	if !focus.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	tr := focus.Transform(func(x, y float64) (float64, float64) { return x * 2, y + 10 }, 2.0, 30, "")
	if tr.CenterX != 200 || tr.CenterY != 130 || tr.InnerRadius != 60 || tr.OuterRadius != 300 || tr.Angle != 30 {
		t.Fatalf("unexpected transformed focus speedlines: %+v", tr)
	}
	if focus.Equal(tr) {
		t.Fatal("Transform should not mutate original")
	}

	bad := []*SpeedlinesSpec{
		{Kind: "bogus", Count: 16},
		{Kind: SpeedlinesFocus, Count: MinSpeedlines - 1, InnerRadius: 10, OuterRadius: 50},
		{Kind: SpeedlinesFocus, Count: MaxSpeedlines + 1, InnerRadius: 10, OuterRadius: 50},
		{Kind: SpeedlinesFocus, Count: 16, InnerRadius: 50, OuterRadius: 50},
		{Kind: SpeedlinesFocus, Count: 16, InnerRadius: 10, OuterRadius: 50, MinWidth: 5, MaxWidth: 2},
		{Kind: SpeedlinesFocus, Count: 16, InnerRadius: 10, OuterRadius: 50, Taper: 1.5},
		{Kind: SpeedlinesFocus, Count: 16, InnerRadius: 10, OuterRadius: 50, Jitter: -0.2},
		{Kind: SpeedlinesParallel, Count: 16, Width: 0, Height: 100},
		{Kind: SpeedlinesParallel, Count: 16, Width: 100, Height: 0},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestSpeedlinesCompileFocusAndParallel(t *testing.T) {
	focus := &SpeedlinesSpec{
		Kind:        SpeedlinesFocus,
		CenterX:     100,
		CenterY:     100,
		InnerRadius: 28,
		OuterRadius: 95,
		Count:       36,
		MinWidth:    1.5,
		MaxWidth:    4.5,
		Taper:       1.0,
		Jitter:      0.35,
		Seed:        1234,
	}
	path1, err := focus.CompilePath()
	if err != nil {
		t.Fatalf("focus CompilePath failed: %v", err)
	}
	path2, err := focus.CompilePath()
	if err != nil || path1 != path2 {
		t.Fatal("focus CompilePath must be deterministic")
	}
	if strings.Count(path1, " Z") != focus.Count {
		t.Fatalf("expected %d closed polygons, got %d", focus.Count, strings.Count(path1, " Z"))
	}
	// Must parse cleanly as closed contours and leave the center open (zero alpha at center).
	mask, err := pathMask(path1, 0, 200, 200)
	if err != nil {
		t.Fatalf("focus pathMask failed: %v", err)
	}
	if mask.Alpha16At(100, 100).A >= 256 {
		t.Fatalf("focus center inside InnerRadius should be empty, got A=%d", mask.Alpha16At(100, 100).A)
	}
	if contours, err := flattenClosedContoursFloat(path1); err != nil || pointInContoursNonZero(vec2{100, 100}, contours) {
		t.Fatalf("focus center must be geometrically outside all wedges (err=%v)", err)
	}
	var filled int
	for i := 0; i < len(mask.Pix); i += 2 {
		if mask.Pix[i] != 0 || mask.Pix[i+1] != 0 {
			filled++
		}
	}
	if filled < 500 {
		t.Fatalf("expected substantial focus speedline coverage, got %d pixels", filled)
	}

	// Changing Seed changes the path.
	diffSeed := focus.Clone()
	diffSeed.Seed = 9999
	path3, err := diffSeed.CompilePath()
	if err != nil || path3 == path1 {
		t.Fatal("changing Seed should alter jittered speedlines")
	}

	// Partial taper produces 4-vertex quads (M + 3 L + Z) instead of triangles.
	quadFocus := focus.Clone()
	quadFocus.Taper = 0.5
	quadPath, err := quadFocus.CompilePath()
	if err != nil {
		t.Fatalf("quad focus CompilePath failed: %v", err)
	}
	if _, err := parseContours(quadPath, false); err != nil {
		t.Fatalf("quad focus path failed closed contour parse: %v", err)
	}

	// Parallel speedlines at 45 degrees.
	par := &SpeedlinesSpec{
		Kind:     SpeedlinesParallel,
		CenterX:  100,
		CenterY:  100,
		Angle:    45,
		Width:    140,
		Height:   120,
		Count:    24,
		MinWidth: 1.0,
		MaxWidth: 3.5,
		Taper:    1.0,
		Jitter:   0.5,
		Seed:     55,
	}
	parPath, err := par.CompilePath()
	if err != nil {
		t.Fatalf("parallel CompilePath failed: %v", err)
	}
	if strings.Count(parPath, " Z") != par.Count {
		t.Fatalf("expected %d parallel streaks, got %d", par.Count, strings.Count(parPath, " Z"))
	}
	parMask, err := pathMask(parPath, 0, 200, 200)
	if err != nil {
		t.Fatalf("parallel pathMask failed: %v", err)
	}
	var parFilled int
	for i := 0; i < len(parMask.Pix); i += 2 {
		if parMask.Pix[i] != 0 || parMask.Pix[i+1] != 0 {
			parFilled++
		}
	}
	if parFilled < 300 {
		t.Fatalf("expected visible parallel speedline pixels, got %d", parFilled)
	}
}
