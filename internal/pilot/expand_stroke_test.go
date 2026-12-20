package pilot

import (
	"math"
	"strings"
	"testing"
)

func countMaskCoverage(t *testing.T, path string, stroke float32, capStyle, joinStyle string, dash []float32, w, h int) ([]uint32, int) {
	t.Helper()
	segs, err := parseContours(path, stroke > 0)
	if err != nil {
		t.Fatalf("parseContours failed: %v", err)
	}
	mask := rasterizeSegments(segs, 0, w, h)
	if stroke > 0 {
		// Re-rasterize with full styled stroke options.
		_ = mask
	}
	var total int
	out := make([]uint32, w*h)
	if stroke > 0 {
		m, err := pathMask(path, stroke, w, h)
		if err != nil {
			t.Fatal(err)
		}
		for y := range h {
			for x := range w {
				a := uint32(m.Alpha16At(x, y).A)
				out[y*w+x] = a
				if a > 32768 {
					total++
				}
			}
		}
		return out, total
	}
	for y := range h {
		for x := range w {
			a := uint32(mask.Alpha16At(x, y).A)
			out[y*w+x] = a
			if a > 32768 {
				total++
			}
		}
	}
	return out, total
}

func TestExpandStrokePathOpenClosedCapsJoinsDashAndBoolean(t *testing.T) {
	// 1. Open horizontal line with butt, square, and round caps.
	line := "M 20 50 L 80 50"
	butt, err := ExpandStrokePath(line, 10, StrokeCapButt, StrokeJoinMiter, nil)
	if err != nil {
		t.Fatalf("butt expand failed: %v", err)
	}
	square, err := ExpandStrokePath(line, 10, StrokeCapSquare, StrokeJoinMiter, nil)
	if err != nil {
		t.Fatalf("square expand failed: %v", err)
	}
	round, err := ExpandStrokePath(line, 10, StrokeCapRound, StrokeJoinRound, nil)
	if err != nil {
		t.Fatalf("round expand failed: %v", err)
	}

	for name, p := range map[string]string{"butt": butt, "square": square, "round": round} {
		if !strings.HasPrefix(p, "M ") || !strings.HasSuffix(p, " Z") {
			t.Fatalf("%s expanded path not closed M ... Z: %s", name, p)
		}
		if _, err := parseContours(p, false); err != nil {
			t.Fatalf("%s expanded path failed closed parse: %v", name, err)
		}
	}

	bButt, _ := PathBounds(butt)
	bSq, _ := PathBounds(square)
	bRd, _ := PathBounds(round)
	if math.Abs(bButt.Width-60) > 0.2 || math.Abs(bButt.Height-10) > 0.2 {
		t.Fatalf("butt bounds unexpected: %+v", bButt)
	}
	if math.Abs(bSq.Width-70) > 0.2 || math.Abs(bSq.Height-10) > 0.2 {
		t.Fatalf("square bounds unexpected: %+v", bSq)
	}
	if math.Abs(bRd.Width-70) > 0.5 || math.Abs(bRd.Height-10) > 0.5 {
		t.Fatalf("round bounds unexpected: %+v", bRd)
	}

	// 2. Closed square ring produces outer contour + inner hole (center is empty!).
	sqPath := "M 25 25 L 75 25 L 75 75 L 25 75 Z"
	ring, err := ExpandStrokePath(sqPath, 10, StrokeCapButt, StrokeJoinMiter, nil)
	if err != nil {
		t.Fatalf("closed ring expand failed: %v", err)
	}
	ringMask, err := pathMask(ring, 0, 100, 100)
	if err != nil {
		t.Fatalf("ring mask failed: %v", err)
	}
	if ringMask.Alpha16At(50, 50).A != 0 {
		t.Fatalf("closed stroke hole should be empty at center, got A=%d", ringMask.Alpha16At(50, 50).A)
	}
	if ringMask.Alpha16At(25, 50).A < 60000 {
		t.Fatalf("closed stroke wall should be solid at (25,50), got A=%d", ringMask.Alpha16At(25, 50).A)
	}

	// 3. Dashed stroke generates multiple closed dash contours with gaps between them.
	dashed, err := ExpandStrokePath("M 10 50 L 90 50", 6, StrokeCapButt, StrokeJoinBevel, []float32{10, 10})
	if err != nil {
		t.Fatalf("dashed expand failed: %v", err)
	}
	if strings.Count(dashed, " Z") < 4 {
		t.Fatalf("expected >=4 dash contours, got %d in %s", strings.Count(dashed, " Z"), dashed)
	}
	dashMask, err := pathMask(dashed, 0, 100, 100)
	if err != nil {
		t.Fatal(err)
	}
	if dashMask.Alpha16At(15, 50).A < 60000 || dashMask.Alpha16At(25, 50).A != 0 {
		t.Fatalf("dash on/off mismatch: on=%d off=%d", dashMask.Alpha16At(15, 50).A, dashMask.Alpha16At(25, 50).A)
	}

	// 4. Self-intersecting X dissolves into clean single outline usable by BooleanPath.
	crossPath := "M 20 20 L 80 80 M 80 20 L 20 80"
	expandedX, err := ExpandStrokePath(crossPath, 8, StrokeCapRound, StrokeJoinRound, nil)
	if err != nil {
		t.Fatalf("cross expand failed: %v", err)
	}
	// Feed into BooleanPath (subtract a center circle from expanded X).
	cutout := "M 42 42 L 58 42 L 58 58 L 42 58 Z"
	subPath, err := BooleanPath(expandedX, cutout, BoolSubtract)
	if err != nil {
		t.Fatalf("BooleanPath(expandedX, cutout, subtract) failed: %v", err)
	}
	subMask, err := pathMask(subPath, 0, 100, 100)
	if err != nil {
		t.Fatal(err)
	}
	if subMask.Alpha16At(50, 50).A >= 256 {
		t.Fatalf("expected cutout center empty after BooleanPath subtract, got A=%d", subMask.Alpha16At(50, 50).A)
	}
	if contours, err := flattenClosedContoursFloat(subPath); err != nil || pointInContoursNonZero(vec2{50, 50}, contours) {
		t.Fatalf("cutout center must be geometrically outside BooleanPath subtract (err=%v)", err)
	}
	if subMask.Alpha16At(25, 25).A < 60000 {
		t.Fatalf("expected arm of X solid after BooleanPath subtract, got A=%d", subMask.Alpha16At(25, 25).A)
	}

	// 5. Validation errors.
	if _, err := ExpandStrokePath(line, 0, "", "", nil); err == nil {
		t.Fatal("expected error for width=0")
	}
	if _, err := ExpandStrokePath(line, 10, "bogus", "", nil); err == nil {
		t.Fatal("expected error for invalid cap")
	}
}

func TestExpandPressureStrokePathRoundFlatAndBoolean(t *testing.T) {
	if _, err := ExpandPressureStrokePath(nil); err == nil {
		t.Fatal("expected error for nil PressureStroke")
	}

	roundStroke := &PressureStroke{
		Brush:           PressureBrush,
		CoordinateSpace: "document",
		PressureMode:    "explicit",
		Sampling:        PressureSampling,
		MaxWidth:        16,
		Samples: []PressureSample{
			{20, 50, 0.2},
			{50, 50, 1.0},
			{80, 50, 0.2},
		},
	}
	expanded, err := ExpandPressureStrokePath(roundStroke)
	if err != nil {
		t.Fatalf("ExpandPressureStrokePath round failed: %v", err)
	}
	if !strings.HasPrefix(expanded, "M ") || !strings.HasSuffix(expanded, " Z") {
		t.Fatalf("expected closed outline M...Z, got: %s", expanded)
	}
	// Dissolved tapered stroke should be ONE clean closed contour (no internal overlapping circles!).
	if count := strings.Count(expanded, " Z"); count != 1 {
		t.Fatalf("expected dissolved pressure stroke to have 1 clean contour, got %d", count)
	}
	// Coverage must closely match the original PressureStroke.outline().
	raw, err := roundStroke.outline()
	if err != nil {
		t.Fatal(err)
	}
	rawCov, rawN := countMaskCoverage(t, raw, 0, "", "", nil, 100, 100)
	expCov, expN := countMaskCoverage(t, expanded, 0, "", "", nil, 100, 100)
	var mismatch int
	for i := range rawCov {
		if (rawCov[i] > 32768) != (expCov[i] > 32768) {
			mismatch++
		}
	}
	if rawN < 100 || mismatch > 8 {
		t.Fatalf("expanded pressure stroke coverage mismatch: raw=%d exp=%d mismatch=%d", rawN, expN, mismatch)
	}

	// Must work cleanly with BooleanPath.
	clipBox := "M 40 30 L 60 30 L 60 70 L 40 70 Z"
	inter, err := BooleanPath(expanded, clipBox, BoolIntersect)
	if err != nil {
		t.Fatalf("BooleanPath intersect with expanded pressure stroke failed: %v", err)
	}
	bInter, err := PathBounds(inter)
	if err != nil || bInter.Width < 15 || bInter.Height < 10 {
		t.Fatalf("unexpected intersect bounds: %+v err=%v", bInter, err)
	}

	// Flat calligraphic nib pressure stroke also expands cleanly.
	flatStroke := &PressureStroke{
		Brush:           PressureFlatBrush,
		CoordinateSpace: "document",
		PressureMode:    "explicit",
		Sampling:        PressureSampling,
		MaxWidth:        14,
		TipAspect:       0.35,
		TipAngle:        30,
		Samples: []PressureSample{
			{20, 30, 0.5},
			{50, 60, 1.0},
			{80, 30, 0.5},
		},
	}
	flatExp, err := ExpandPressureStrokePath(flatStroke)
	if err != nil {
		t.Fatalf("ExpandPressureStrokePath flat failed: %v", err)
	}
	if _, err := parseContours(flatExp, false); err != nil {
		t.Fatalf("flat expanded stroke failed closed parse: %v", err)
	}
}
