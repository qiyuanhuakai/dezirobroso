package pilot

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func symPtrF64(v float64) *float64 { return &v }

func TestSymmetrySpecCloneEqualValidate(t *testing.T) {
	var nilSpec *SymmetrySpec
	if nilSpec.Clone() != nil || !nilSpec.Equal(nil) || nilSpec.Validate() != nil {
		t.Fatalf("nil SymmetrySpec methods failed")
	}

	s := &SymmetrySpec{
		Kind:  SymmetryHorizontal,
		AxisX: symPtrF64(128),
		AxisY: symPtrF64(64),
		Angle: 15,
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("valid horizontal symmetry failed validation: %v", err)
	}
	cp := s.Clone()
	if !s.Equal(cp) {
		t.Fatalf("Clone should equal original")
	}
	*cp.AxisX = 200
	if s.Equal(cp) || *s.AxisX != 128 {
		t.Fatalf("Clone did not deep-copy AxisX")
	}

	invalid := []*SymmetrySpec{
		{Kind: "diagonal"},
		{Kind: SymmetryHorizontal, Folds: 4},
		{Kind: SymmetryRadial, Folds: 1},
		{Kind: SymmetryRadial, Folds: 25},
		{Kind: SymmetryVertical, Angle: 400},
		{Kind: SymmetryVertical, AxisX: symPtrF64(math.NaN())},
	}
	for i, spec := range invalid {
		if err := spec.Validate(); err == nil {
			t.Fatalf("case %d (%+v): expected validation error", i, spec)
		}
	}
}

func TestSymmetryTransformMethod(t *testing.T) {
	s := &SymmetrySpec{
		Kind:  SymmetryHorizontal,
		AxisX: symPtrF64(50),
		AxisY: symPtrF64(80),
		Angle: 20,
	}
	moved := s.Transform(func(x, y float64) (float64, float64) {
		return x + 10, y - 20
	}, 1, 15, "")
	if *moved.AxisX != 60 || *moved.AxisY != 60 || math.Abs(moved.Angle-35) > 1e-9 {
		t.Fatalf("unexpected transformed symmetry: %+v (axis=%g,%g)", moved, *moved.AxisX, *moved.AxisY)
	}

	flipped := s.Transform(nil, 1, 0, "horizontal")
	if math.Abs(flipped.Angle-(-20)) > 1e-9 {
		t.Fatalf("expected flipped angle -20, got %g", flipped.Angle)
	}
}

func TestSymmetryCopiesHorizontalVerticalAndAngled(t *testing.T) {
	// Default canvas-center horizontal symmetry.
	h := &SymmetrySpec{Kind: SymmetryHorizontal}
	copies := h.Copies(100, 80)
	if len(copies) != 1 {
		t.Fatalf("expected 1 copy for horizontal symmetry, got %d", len(copies))
	}
	cp := copies[0]
	if !cp.IsReflected || cp.FlipAxis != "horizontal" || cp.RotDeg != 0 {
		t.Fatalf("unexpected horizontal copy metadata: %+v", cp)
	}
	mx, my := cp.Fn(20, 30)
	if math.Abs(mx-80) > 1e-9 || math.Abs(my-30) > 1e-9 {
		t.Fatalf("expected (20,30) -> (80,30), got (%g,%g)", mx, my)
	}
	bx, by := cp.Fn(mx, my)
	if math.Abs(bx-20) > 1e-9 || math.Abs(by-30) > 1e-9 {
		t.Fatalf("horizontal reflection is not an involution: (%g,%g)", bx, by)
	}

	// Angled horizontal symmetry: mirror line rotated 45° clockwise through (50, 50).
	angled := &SymmetrySpec{Kind: SymmetryHorizontal, AxisX: symPtrF64(50), AxisY: symPtrF64(50), Angle: 45}
	ac := angled.Copies(100, 100)[0]
	if math.Abs(ac.RotDeg-90) > 1e-9 {
		t.Fatalf("expected RotDeg=90 for 45° rotated mirror, got %g", ac.RotDeg)
	}
	// Point (60, 50) reflected across 45° line (-sin45, cos45) has normal (cos45, sin45) -> (50, 40).
	ax, ay := ac.Fn(60, 50)
	if math.Abs(ax-50) > 1e-9 || math.Abs(ay-40) > 1e-9 {
		t.Fatalf("expected (60,50) -> (50,40), got (%g,%g)", ax, ay)
	}
	abx, aby := ac.Fn(ax, ay)
	if math.Abs(abx-60) > 1e-9 || math.Abs(aby-50) > 1e-9 {
		t.Fatalf("angled reflection is not an involution: (%g,%g)", abx, aby)
	}

	// Vertical symmetry across y=40.
	v := &SymmetrySpec{Kind: SymmetryVertical, AxisY: symPtrF64(40)}
	vc := v.Copies(100, 80)[0]
	if !vc.IsReflected || vc.FlipAxis != "vertical" {
		t.Fatalf("unexpected vertical metadata: %+v", vc)
	}
	vx, vy := vc.Fn(25, 10)
	if math.Abs(vx-25) > 1e-9 || math.Abs(vy-70) > 1e-9 {
		t.Fatalf("expected (25,10) -> (25,70), got (%g,%g)", vx, vy)
	}
}

func TestSymmetryCopiesRadial(t *testing.T) {
	r := &SymmetrySpec{
		Kind:  SymmetryRadial,
		AxisX: symPtrF64(50),
		AxisY: symPtrF64(50),
		Folds: 6,
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	copies := r.Copies(100, 100)
	if len(copies) != 5 {
		t.Fatalf("expected 5 copies for 6-fold radial symmetry, got %d", len(copies))
	}
	px, py := 80.0, 50.0 // radius 30 from center
	for i, cp := range copies {
		if cp.IsReflected || cp.FlipAxis != "" {
			t.Fatalf("radial copy %d should not be reflected", i)
		}
		wantDeg := float64(i+1) * 60.0
		if math.Abs(cp.RotDeg-wantDeg) > 1e-9 {
			t.Fatalf("copy %d: expected RotDeg=%g, got %g", i, wantDeg, cp.RotDeg)
		}
		nx, ny := cp.Fn(px, py)
		rad := math.Hypot(nx-50, ny-50)
		if math.Abs(rad-30) > 1e-9 {
			t.Fatalf("copy %d: expected radius 30, got %g", i, rad)
		}
		ix, iy := cp.inverse(nx, ny)
		if math.Abs(ix-px) > 1e-9 || math.Abs(iy-py) > 1e-9 {
			t.Fatalf("copy %d: inverse round-trip failed: (%g,%g)", i, ix, iy)
		}
	}
}

func TestSymmetryApplyRGBA64AndBuffer(t *testing.T) {
	const w, h = 40, 40
	src := image.NewRGBA64(image.Rect(0, 0, w, h))
	red := color.RGBA64{R: 65535, G: 0, B: 0, A: 65535}
	// Paint a 4x4 red block at [4..7] x [6..9].
	for y := 6; y < 10; y++ {
		for x := 4; x < 8; x++ {
			src.SetRGBA64(x, y, red)
		}
	}

	// Horizontal mirror across center x=20: block [4..7] mirrors to [32..35].
	hSpec := &SymmetrySpec{Kind: SymmetryHorizontal}
	mirroredCopy := hSpec.Copies(w, h)[0].ApplyRGBA64(src)
	if mirroredCopy.RGBA64At(5, 7).A != 0 {
		t.Fatalf("single reflected copy should not contain original block at (5,7)")
	}
	if mirroredCopy.RGBA64At(34, 7) != red {
		t.Fatalf("expected reflected copy at (34,7) to be pure red, got %+v", mirroredCopy.RGBA64At(34, 7))
	}

	// ApplySymmetryToBuffer preserves original AND adds mirrored copy.
	combined := ApplySymmetryToBuffer(src, hSpec, w, h, 1)
	if combined.RGBA64At(5, 7) != red || combined.RGBA64At(34, 7) != red {
		t.Fatalf("expected both original (5,7) and mirrored (34,7) to be red")
	}

	// 4-fold radial symmetry at scale=2.
	src2 := image.NewRGBA64(image.Rect(0, 0, w*2, h*2))
	for y := 12; y < 20; y++ {
		for x := 8; x < 16; x++ {
			src2.SetRGBA64(x, y, red)
		}
	}
	rSpec := &SymmetrySpec{Kind: SymmetryRadial, Folds: 4}
	radialOut := ApplySymmetryToBuffer(src2, rSpec, w, h, 2)
	// Original center in pixel space ~ (12, 16), doc ~ (6, 8), relative to center (20, 20) = (-14, -12).
	// 90° CW -> (20+12, 20-14) = (32, 6) -> px (64, 12).
	// 180° -> (34, 32) -> px (68, 64).
	// 270° -> (8, 34) -> px (16, 68).
	checks := [][2]int{{12, 16}, {64, 12}, {68, 64}, {16, 68}}
	for _, pt := range checks {
		got := radialOut.RGBA64At(pt[0], pt[1])
		if got.A < 60000 || got.R < 60000 {
			t.Fatalf("4-fold radial scale=2 missing copy at (%d,%d): got %+v", pt[0], pt[1], got)
		}
	}
}
