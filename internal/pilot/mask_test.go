package pilot

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestAlphaMaskValidateAndLifecycle(t *testing.T) {
	m := &AlphaMask{
		Kind:  MaskLinear,
		Start: [2]float64{0, 0},
		End:   [2]float64{100, 0},
		Stops: []MaskStop{
			{Offset: 0, Alpha: 0},
			{Offset: 0.5, Alpha: 0.5},
			{Offset: 1, Alpha: 1},
		},
		Feather: 2,
		Invert:  false,
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("unexpected validate error: %v", err)
	}
	cp := m.Clone()
	if !m.Equal(cp) {
		t.Fatal("clone should equal original")
	}
	cp.Stops[0].Alpha = 0.25
	if m.Equal(cp) {
		t.Fatal("mutating clone should not affect original")
	}

	tx := m.Transform(func(x, y float64) (float64, float64) { return x + 10, y + 20 })
	if tx.Start != [2]float64{10, 20} || tx.End != [2]float64{110, 20} {
		t.Fatalf("unexpected transformed endpoints: start=%v end=%v", tx.Start, tx.End)
	}

	radial := &AlphaMask{
		Kind:   MaskRadial,
		Start:  [2]float64{50, 50},
		Radius: 20,
		Stops:  []MaskStop{{0, 1}, {1, 0}},
	}
	if err := radial.Validate(); err != nil {
		t.Fatalf("radial validate failed: %v", err)
	}
	rtx := radial.Transform(func(x, y float64) (float64, float64) { return x * 2, y * 2 })
	if math.Abs(rtx.Radius-40) > 1e-6 || rtx.Start != [2]float64{100, 100} {
		t.Fatalf("unexpected transformed radial mask: %+v", rtx)
	}

	shapeMask := &AlphaMask{
		Kind: MaskShape,
		Path: "M 10 10 L 30 10 L 30 30 L 10 30 Z",
	}
	if err := shapeMask.Validate(); err != nil {
		t.Fatalf("shape mask validate failed: %v", err)
	}
	stx := shapeMask.Transform(func(x, y float64) (float64, float64) { return x + 5, y + 5 })
	b, err := PathBounds(stx.Path)
	if err != nil {
		t.Fatalf("transformed shape path invalid: %v", err)
	}
	if b.MinX != 15 || b.MinY != 15 || b.MaxX != 35 || b.MaxY != 35 {
		t.Fatalf("unexpected transformed shape bounds: %+v", b)
	}

	bad := []*AlphaMask{
		{Kind: "bogus"},
		{Kind: MaskLinear, Stops: []MaskStop{{0, 1}}},
		{Kind: MaskLinear, Stops: []MaskStop{{0.8, 1}, {0.2, 0}}},
		{Kind: MaskLinear, Stops: []MaskStop{{0, 1.5}, {1, 0}}},
		{Kind: MaskRadial, Radius: 0, Stops: []MaskStop{{0, 1}, {1, 0}}},
		{Kind: MaskShape},
		{Kind: MaskLinear, Feather: -1, Stops: []MaskStop{{0, 0}, {1, 1}}},
	}
	for i, bm := range bad {
		if err := bm.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, bm)
		}
	}
}

func TestRenderAlphaMaskLinearRadialShapeFeatherInvert(t *testing.T) {
	ctx := context.Background()

	// Linear mask left->right
	lm := &AlphaMask{
		Kind:  MaskLinear,
		Start: [2]float64{0, 0},
		End:   [2]float64{100, 0},
		Stops: []MaskStop{{0, 0}, {1, 1}},
	}
	a1, err := RenderAlphaMask(ctx, lm, image.Pt(100, 20), 1)
	if err != nil {
		t.Fatalf("render linear mask: %v", err)
	}
	aLeft := a1.Alpha16At(0, 10).A
	aMid := a1.Alpha16At(50, 10).A
	aRight := a1.Alpha16At(99, 10).A
	if !(aLeft < aMid && aMid < aRight) {
		t.Fatalf("expected monotonic linear gradient: left=%d mid=%d right=%d", aLeft, aMid, aRight)
	}

	// Invert check
	lmInv := lm.Clone()
	lmInv.Invert = true
	aInv, err := RenderAlphaMask(ctx, lmInv, image.Pt(100, 20), 1)
	if err != nil {
		t.Fatalf("render inverted linear mask: %v", err)
	}
	if aInv.Alpha16At(50, 10).A != 65535-aMid {
		t.Fatalf("invert mismatch: got %d want %d", aInv.Alpha16At(50, 10).A, 65535-aMid)
	}

	// Radial mask
	rm := &AlphaMask{
		Kind:   MaskRadial,
		Start:  [2]float64{25, 25},
		Radius: 20,
		Stops:  []MaskStop{{0, 1}, {1, 0}},
	}
	ra, err := RenderAlphaMask(ctx, rm, image.Pt(50, 50), 1)
	if err != nil {
		t.Fatalf("render radial mask: %v", err)
	}
	if ra.Alpha16At(25, 25).A <= ra.Alpha16At(35, 25).A || ra.Alpha16At(49, 25).A != 0 {
		t.Fatalf("unexpected radial falloff: center=%d mid=%d edge=%d",
			ra.Alpha16At(25, 25).A, ra.Alpha16At(35, 25).A, ra.Alpha16At(49, 25).A)
	}

	// Shape mask with feather
	sm := &AlphaMask{
		Kind:    MaskShape,
		Path:    "M 16 16 L 32 16 L 32 32 L 16 32 Z",
		Feather: 2,
	}
	sa, err := RenderAlphaMask(ctx, sm, image.Pt(48, 48), 1)
	if err != nil {
		t.Fatalf("render shape mask: %v", err)
	}
	if sa.Alpha16At(24, 24).A < 60000 {
		t.Fatalf("expected high center alpha, got %d", sa.Alpha16At(24, 24).A)
	}
	edge := sa.Alpha16At(15, 24).A
	if edge == 0 || edge == 65535 {
		t.Fatalf("expected feathered soft edge outside rect, got %d", edge)
	}
}

func TestApplyAlphaMaskToRGBA64(t *testing.T) {
	dst := image.NewRGBA64(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			dst.SetRGBA64(x, y, color.RGBA64{R: 40000, G: 20000, B: 10000, A: 50000})
		}
	}
	mask := image.NewAlpha16(image.Rect(1, 1, 3, 3))
	mask.SetAlpha16(1, 1, color.Alpha16{A: 65535})
	mask.SetAlpha16(2, 1, color.Alpha16{A: 32768})
	mask.SetAlpha16(1, 2, color.Alpha16{A: 0})
	mask.SetAlpha16(2, 2, color.Alpha16{A: 65535})

	ApplyAlphaMaskToRGBA64(dst, mask)
	if dst.RGBA64At(0, 0).A != 0 {
		t.Fatalf("pixel outside mask.Rect should be cleared, got %v", dst.RGBA64At(0, 0))
	}
	if dst.RGBA64At(1, 1) != (color.RGBA64{R: 40000, G: 20000, B: 10000, A: 50000}) {
		t.Fatalf("full mask pixel should be unchanged, got %v", dst.RGBA64At(1, 1))
	}
	half := dst.RGBA64At(2, 1)
	if half.A < 24900 || half.A > 25100 || half.R > half.A {
		t.Fatalf("half mask pixel unexpected: %+v", half)
	}
	if dst.RGBA64At(1, 2) != (color.RGBA64{}) {
		t.Fatalf("zero mask pixel should be cleared, got %v", dst.RGBA64At(1, 2))
	}
}
