package pilot

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestWarpSpecCloneEqualValidate(t *testing.T) {
	var nilWarp *WarpSpec
	if nilWarp.Clone() != nil || !nilWarp.Equal(nil) || nilWarp.Validate() != nil {
		t.Fatalf("nil WarpSpec methods failed")
	}

	rect := [4]float64{0, 0, 100, 100}
	w := &WarpSpec{
		Kind:    WarpPerspective,
		SrcRect: &rect,
		DstQuad: [][2]float64{{10, 5}, {90, 5}, {100, 95}, {0, 95}},
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("valid perspective warp failed: %v", err)
	}
	cp := w.Clone()
	if !w.Equal(cp) {
		t.Fatalf("Clone should equal original")
	}
	cp.DstQuad[0][0] = 25
	cp.SrcRect[2] = 50
	if w.Equal(cp) || w.DstQuad[0][0] != 10 || w.SrcRect[2] != 100 {
		t.Fatalf("Clone did not deep-copy SrcRect or DstQuad")
	}

	invalid := []*WarpSpec{
		{Kind: "mesh"},
		{Kind: WarpPerspective, DstQuad: [][2]float64{{0, 0}, {10, 0}, {10, 10}}},                                 // only 3 corners
		{Kind: WarpPerspective, DstQuad: [][2]float64{{0, 0}, {100, 100}, {100, 0}, {0, 100}}},                   // self-intersecting bowtie
		{Kind: WarpPerspective, DstQuad: [][2]float64{{0, 0}, {50, 0}, {100, 0}, {50, 50}}},                      // collinear 3 corners
		{Kind: WarpPerspective, DstQuad: [][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}}, Cols: 2, Rows: 2}, // mixed lattice fields
		{Kind: WarpLattice, Cols: 1, Rows: 2, Points: [][2]float64{{0, 0}, {0, 10}}},
		{Kind: WarpLattice, Cols: 9, Rows: 2, Points: make([][2]float64, 18)},
		{Kind: WarpLattice, Cols: 3, Rows: 3, Points: make([][2]float64, 8)},
		{Kind: WarpLattice, SrcRect: &[4]float64{0, 0, -10, 50}, Cols: 2, Rows: 2, Points: make([][2]float64, 4)},
	}
	for i, spec := range invalid {
		if err := spec.Validate(); err == nil {
			t.Fatalf("invalid case %d (%+v): expected error", i, spec)
		}
	}
}

func TestWarpPerspectiveForwardInversePathAndBuffer(t *testing.T) {
	defaultRect := [4]float64{0, 0, 100, 100}
	dstQuad := [][2]float64{{20, 10}, {80, 10}, {95, 90}, {5, 90}}
	w := &WarpSpec{
		Kind:    WarpPerspective,
		DstQuad: dstQuad,
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	// Exact corner mapping.
	srcCorners := [][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}}
	for i, sc := range srcCorners {
		dx, dy := w.Forward(sc[0], sc[1], defaultRect)
		if math.Abs(dx-dstQuad[i][0]) > 1e-7 || math.Abs(dy-dstQuad[i][1]) > 1e-7 {
			t.Fatalf("corner %d: expected %v, got (%g,%g)", i, dstQuad[i], dx, dy)
		}
	}

	// Round-trip Forward -> Inverse across interior grid.
	for gy := 10.0; gy <= 90.0; gy += 20.0 {
		for gx := 10.0; gx <= 90.0; gx += 20.0 {
			dx, dy := w.Forward(gx, gy, defaultRect)
			sx, sy, ok := w.Inverse(dx, dy, defaultRect)
			if !ok {
				t.Fatalf("Inverse failed for Forward(%g,%g)=(%g,%g)", gx, gy, dx, dy)
			}
			if math.Abs(sx-gx) > 1e-6 || math.Abs(sy-gy) > 1e-6 {
				t.Fatalf("round-trip mismatch for (%g,%g): got (%g,%g)", gx, gy, sx, sy)
			}
		}
	}

	// WarpPath produces a valid closed SVG path matching the trapezoid corners.
	warpedPath, err := w.WarpPath("M 0 0 L 100 0 L 100 100 L 0 100 Z", defaultRect)
	if err != nil {
		t.Fatalf("WarpPath failed: %v", err)
	}
	if _, err := parsePath(warpedPath); err != nil {
		t.Fatalf("warped perspective path invalid: %v (%q)", err, warpedPath)
	}

	// WarpRGBA64 maps a solid filled canvas cleanly into the trapezoid.
	src := image.NewRGBA64(image.Rect(0, 0, 100, 100))
	fill := color.RGBA64{R: 20000, G: 40000, B: 60000, A: 65535}
	for y := range 100 {
		for x := range 100 {
			src.SetRGBA64(x, y, fill)
		}
	}
	dst, err := w.WarpRGBA64(context.Background(), src, defaultRect, 1)
	if err != nil {
		t.Fatalf("WarpRGBA64 failed: %v", err)
	}
	// Center (50, 50) is inside the trapezoid -> solid fill.
	if got := dst.RGBA64At(50, 50); got.A < 64000 || got.B < 58000 {
		t.Fatalf("expected filled center (50,50), got %+v", got)
	}
	// Top-left corner (5, 15) is outside the narrowed top edge [20..80] -> transparent.
	if got := dst.RGBA64At(5, 15); got.A != 0 {
		t.Fatalf("expected outside top-left (5,15) to be transparent, got %+v", got)
	}
	// Bottom-left interior (15, 85) is inside the widened bottom edge [5..95] -> filled.
	if got := dst.RGBA64At(15, 85); got.A < 60000 {
		t.Fatalf("expected bottom-left interior (15,85) to be filled, got %+v", got)
	}
}

func makeUniformLattice(cols, rows int, rect [4]float64) *WarpSpec {
	pts := make([][2]float64, cols*rows)
	for r := range rows {
		v := float64(r) / float64(rows-1)
		for c := range cols {
			u := float64(c) / float64(cols-1)
			pts[r*cols+c] = [2]float64{rect[0] + u*rect[2], rect[1] + v*rect[3]}
		}
	}
	return &WarpSpec{Kind: WarpLattice, Cols: cols, Rows: rows, Points: pts}
}

func TestWarpLatticeIdentityPrecision(t *testing.T) {
	rect := [4]float64{10, 20, 100, 80}
	for _, n := range []int{2, 3, 4} {
		w := makeUniformLattice(n, n, rect)
		if err := w.Validate(); err != nil {
			t.Fatalf("%dx%d uniform lattice failed validation: %v", n, n, err)
		}
		for _, u := range []float64{0, 0.17, 0.5, 0.83, 1.0} {
			for _, v := range []float64{0, 0.23, 0.5, 0.77, 1.0} {
				x := rect[0] + u*rect[2]
				y := rect[1] + v*rect[3]
				dx, dy := w.Forward(x, y, rect)
				if math.Abs(dx-x) > 1e-10 || math.Abs(dy-y) > 1e-10 {
					t.Fatalf("%dx%d identity Forward(%g,%g) = (%g,%g)", n, n, x, y, dx, dy)
				}
				sx, sy, ok := w.Inverse(x, y, rect)
				if !ok || math.Abs(sx-x) > 1e-6 || math.Abs(sy-y) > 1e-6 {
					t.Fatalf("%dx%d identity Inverse(%g,%g) = (%g,%g,%v)", n, n, x, y, sx, sy, ok)
				}
			}
		}
	}
}

func TestWarpLatticeDeformedInversePathAndBuffer(t *testing.T) {
	rect := [4]float64{0, 0, 100, 100}
	w := makeUniformLattice(3, 3, rect)
	// Deform center knot (1,1) and top-middle knot (0,1) to produce a smooth non-linear arch/pinch.
	w.Points[1*3+1] = [2]float64{62, 42}
	w.Points[0*3+1] = [2]float64{50, 16}
	w.Points[2*3+1] = [2]float64{50, 92}

	if err := w.Validate(); err != nil {
		t.Fatalf("deformed lattice Validate failed: %v", err)
	}

	// Exact interpolation at every control knot.
	for r := range 3 {
		for c := range 3 {
			sx := float64(c) * 50
			sy := float64(r) * 50
			dx, dy := w.Forward(sx, sy, rect)
			want := w.Points[r*3+c]
			if math.Abs(dx-want[0]) > 1e-9 || math.Abs(dy-want[1]) > 1e-9 {
				t.Fatalf("knot (%d,%d): expected %v, got (%g,%g)", r, c, want, dx, dy)
			}
		}
	}

	// Newton-Raphson Inverse recovers Forward points accurately across interior.
	for y := 8.0; y <= 92.0; y += 14.0 {
		for x := 8.0; x <= 92.0; x += 14.0 {
			dx, dy := w.Forward(x, y, rect)
			sx, sy, ok := w.Inverse(dx, dy, rect)
			if !ok {
				t.Fatalf("lattice Inverse failed at Forward(%g,%g)=(%g,%g)", x, y, dx, dy)
			}
			if math.Abs(sx-x) > 1e-3 || math.Abs(sy-y) > 1e-3 {
				t.Fatalf("lattice round-trip mismatch at (%g,%g): got (%g,%g)", x, y, sx, sy)
			}
		}
	}

	// Far outside point returns ok=false.
	if _, _, ok := w.Inverse(-40, -40, rect); ok {
		t.Fatalf("expected Inverse(-40,-40) to return ok=false")
	}

	// WarpPath bends the horizontal midline into multiple smooth segments passing near (62, 42).
	warpedLine, err := w.WarpPath("M 0 50 L 100 50", rect)
	if err != nil {
		t.Fatalf("WarpPath on lattice failed: %v", err)
	}
	parsed, err := ParseEditablePath(warpedLine)
	if err != nil {
		t.Fatalf("ParseEditablePath failed: %v", err)
	}
	if len(parsed) <= 2 {
		t.Fatalf("expected deformed lattice to subdivide straight midline, got %d commands (%q)", len(parsed), warpedLine)
	}

	// WarpRGBA64 maps a centered dot at (50, 50) to its warped destination near (62, 42).
	src := image.NewRGBA64(image.Rect(0, 0, 100, 100))
	dot := color.RGBA64{R: 65535, G: 32000, B: 0, A: 65535}
	for y := 47; y <= 53; y++ {
		for x := 47; x <= 53; x++ {
			src.SetRGBA64(x, y, dot)
		}
	}
	dst, err := w.WarpRGBA64(context.Background(), src, rect, 1)
	if err != nil {
		t.Fatalf("lattice WarpRGBA64 failed: %v", err)
	}
	if got := dst.RGBA64At(62, 42); got.A < 55000 || got.R < 55000 {
		t.Fatalf("expected warped dot at (62,42), got %+v", got)
	}
	if got := dst.RGBA64At(50, 50); got.A > 5000 {
		t.Fatalf("expected original center (50,50) to have moved away, got %+v", got)
	}

	// Verify premultiplied invariant across entire output buffer.
	for y := range 100 {
		for x := range 100 {
			c := dst.RGBA64At(x, y)
			if c.R > c.A || c.G > c.A || c.B > c.A {
				t.Fatalf("premultiplied invariant violated at (%d,%d): %+v", x, y, c)
			}
		}
	}

	// Context cancellation respected.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.WarpRGBA64(ctx, src, rect, 1); err == nil {
		t.Fatalf("expected error on cancelled context")
	}
}
