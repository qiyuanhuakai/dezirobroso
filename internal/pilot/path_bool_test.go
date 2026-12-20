package pilot

import (
	"errors"
	"fmt"
	"image"
	"math"
	"testing"
)

func circlePath(cx, cy, r float64, segs int) string {
	const kappa = 0.5522847498307936
	if segs <= 4 {
		k := r * kappa
		return fmt.Sprintf(
			"M %g %g C %g %g %g %g %g %g C %g %g %g %g %g %g C %g %g %g %g %g %g C %g %g %g %g %g %g Z",
			cx+r, cy,
			cx+r, cy+k, cx+k, cy+r, cx, cy+r,
			cx-k, cy+r, cx-r, cy+k, cx-r, cy,
			cx-r, cy-k, cx-k, cy-r, cx, cy-r,
			cx+k, cy-r, cx+r, cy-k, cx+r, cy,
		)
	}
	out := ""
	for i := range segs {
		ang := 2 * math.Pi * float64(i) / float64(segs)
		x := cx + r*math.Cos(ang)
		y := cy + r*math.Sin(ang)
		if i == 0 {
			out += fmt.Sprintf("M %g %g", x, y)
		} else {
			out += fmt.Sprintf(" L %g %g", x, y)
		}
	}
	return out + " Z"
}

func assertBooleanMatchesPixelMasks(t *testing.T, pathA, pathB, op string, w, h int) {
	t.Helper()
	gotPath, err := BooleanPath(pathA, pathB, op)
	if err != nil {
		t.Fatalf("BooleanPath(%s) failed: %v", op, err)
	}
	maskA, err := pathMask(pathA, 0, w, h)
	if err != nil {
		t.Fatalf("maskA: %v", err)
	}
	maskB, err := pathMask(pathB, 0, w, h)
	if err != nil {
		t.Fatalf("maskB: %v", err)
	}
	maskGot, err := pathMask(gotPath, 0, w, h)
	if err != nil {
		t.Fatalf("maskGot: %v (path=%s)", err, gotPath)
	}

	var mismatches int
	for y := range h {
		for x := range w {
			inA := maskA.Alpha16At(x, y).A >= 32768
			inB := maskB.Alpha16At(x, y).A >= 32768
			want := boolKeep(inA, inB, op)
			got := maskGot.Alpha16At(x, y).A >= 32768
			if want != got {
				// Ignore exact boundary AA transition pixels (alpha strictly between 10% and 90%).
				aa := maskA.Alpha16At(x, y).A
				ab := maskB.Alpha16At(x, y).A
				ag := maskGot.Alpha16At(x, y).A
				if (aa > 6500 && aa < 59000) || (ab > 6500 && ab < 59000) || (ag > 6500 && ag < 59000) {
					continue
				}
				mismatches++
			}
		}
	}
	if mismatches > 0 {
		t.Fatalf("BooleanPath(%s) had %d pixel mismatches vs reference pixel mask", op, mismatches)
	}
}

func TestBooleanPathOverlappingRectsAllOps(t *testing.T) {
	a := "M 10 10 L 50 10 L 50 50 L 10 50 Z"
	b := "M 30 30 L 70 30 L 70 70 L 30 70 Z"
	for _, op := range []string{BoolUnion, BoolSubtract, BoolIntersect, BoolXOR} {
		assertBooleanMatchesPixelMasks(t, a, b, op, 90, 90)
	}
}

func TestBooleanPathOverlappingCircles(t *testing.T) {
	a := circlePath(40, 50, 25, 4)
	b := circlePath(60, 50, 25, 4)
	for _, op := range []string{BoolUnion, BoolSubtract, BoolIntersect, BoolXOR} {
		assertBooleanMatchesPixelMasks(t, a, b, op, 100, 100)
	}
}

func TestBooleanPathConcentricDonutSubtract(t *testing.T) {
	outer := "M 10 10 L 90 10 L 90 90 L 10 90 Z"
	inner := "M 30 30 L 70 30 L 70 70 L 30 70 Z"
	assertBooleanMatchesPixelMasks(t, outer, inner, BoolSubtract, 100, 100)

	// Center must be empty hole, ring must be filled.
	donut, err := BooleanPath(outer, inner, BoolSubtract)
	if err != nil {
		t.Fatalf("donut subtract failed: %v", err)
	}
	m, err := pathMask(donut, 0, 100, 100)
	if err != nil {
		t.Fatalf("mask donut: %v", err)
	}
	if m.Alpha16At(50, 50).A != 0 {
		t.Fatalf("expected hole at center (50,50), got alpha %d", m.Alpha16At(50, 50).A)
	}
	if m.Alpha16At(20, 50).A != 65535 {
		t.Fatalf("expected filled ring at (20,50), got alpha %d", m.Alpha16At(20, 50).A)
	}
}

func TestBooleanPathConcaveAndAdjacentCollinear(t *testing.T) {
	// L-shape minus inner notch
	lShape := "M 10 10 L 60 10 L 60 30 L 30 30 L 30 60 L 10 60 Z"
	bar := "M 20 20 L 50 20 L 50 50 L 20 50 Z"
	for _, op := range []string{BoolUnion, BoolSubtract, BoolIntersect, BoolXOR} {
		assertBooleanMatchesPixelMasks(t, lShape, bar, op, 80, 80)
	}

	// Touching adjacent rectangles sharing collinear edge x=50
	left := "M 10 10 L 50 10 L 50 50 L 10 50 Z"
	right := "M 50 10 L 90 10 L 90 50 L 50 50 Z"
	assertBooleanMatchesPixelMasks(t, left, right, BoolUnion, 100, 60)
}

func TestBooleanPathDisjointAndEmpty(t *testing.T) {
	a := "M 10 10 L 30 10 L 30 30 L 10 30 Z"
	b := "M 60 10 L 80 10 L 80 30 L 60 30 Z"

	assertBooleanMatchesPixelMasks(t, a, b, BoolUnion, 100, 50)
	assertBooleanMatchesPixelMasks(t, a, b, BoolSubtract, 100, 50)
	assertBooleanMatchesPixelMasks(t, a, b, BoolXOR, 100, 50)

	if _, err := BooleanPath(a, b, BoolIntersect); !errors.Is(err, ErrEmptyBooleanResult) {
		t.Fatalf("expected ErrEmptyBooleanResult for disjoint intersect, got %v", err)
	}
	if _, err := BooleanPath(a, a, BoolSubtract); !errors.Is(err, ErrEmptyBooleanResult) {
		t.Fatalf("expected ErrEmptyBooleanResult for self subtract, got %v", err)
	}
	if _, err := BooleanPath(a, b, "bogus"); err == nil {
		t.Fatal("expected error for unsupported boolean op")
	}

	// Determinism check: repeated calls produce identical path strings.
	p1, err1 := BooleanPath(circlePath(40, 40, 20, 4), circlePath(52, 40, 20, 4), BoolUnion)
	p2, err2 := BooleanPath(circlePath(40, 40, 20, 4), circlePath(52, 40, 20, 4), BoolUnion)
	if err1 != nil || err2 != nil || p1 != p2 {
		t.Fatalf("expected deterministic output: err1=%v err2=%v same=%v", err1, err2, p1 == p2)
	}
	// Verify valid closed image mask render succeeds.
	if _, err := pathMask(p1, 0, image.Pt(100, 100).X, image.Pt(100, 100).Y); err != nil {
		t.Fatalf("failed to rasterize deterministic union: %v", err)
	}
}
