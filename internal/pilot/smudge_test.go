package pilot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
)

func makeTestPNGDataBase64(t *testing.T, w, h int, fn func(x, y int) color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, fn(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestSmudgeBrushLifecycleAndValidate(t *testing.T) {
	s := &SmudgeBrush{
		Path:          "M 10 20 L 60 20",
		Radius:        8,
		Strength:      0.75,
		Spacing:       2,
		Hardness:      0.3,
		Charge:        0.2,
		PressureWidth: []float64{0.5, 1.0, 0.4},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := s.Clone()
	if !s.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	cp.PressureWidth[0] = 0.9
	if s.Equal(cp) {
		t.Fatal("mutating cloned PressureWidth must not mutate original")
	}

	tr, err := s.Transform(func(x, y float64) (float64, float64) { return x * 2, y + 5 }, 2.0)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if tr.Radius != 16 || tr.Spacing != 4 || tr.Path == s.Path {
		t.Fatalf("unexpected transformed smudge brush: %+v", tr)
	}

	var nilSmudge *SmudgeBrush
	if err := nilSmudge.Validate(); err != nil {
		t.Fatalf("nil Validate should succeed: %v", err)
	}
	if nilSmudge.Clone() != nil || !nilSmudge.Equal(nil) || nilSmudge.Equal(s) {
		t.Fatal("nil Clone/Equal mismatch")
	}
	if out, err := nilSmudge.Transform(nil, 2); out != nil || err != nil {
		t.Fatalf("nil Transform should return nil, nil: got %v, %v", out, err)
	}

	bad := []*SmudgeBrush{
		{Path: "", Radius: 5, Strength: 0.5},
		{Path: "X 1 2", Radius: 5, Strength: 0.5},
		{Path: "M 0 0 L 10 0", Radius: 0, Strength: 0.5},
		{Path: "M 0 0 L 10 0", Radius: 300, Strength: 0.5},
		{Path: "M 0 0 L 10 0", Radius: 5, Strength: 0},
		{Path: "M 0 0 L 10 0", Radius: 5, Strength: 1.5},
		{Path: "M 0 0 L 10 0", Radius: 5, Strength: 0.5, Spacing: 0.1},
		{Path: "M 0 0 L 10 0", Radius: 5, Strength: 0.5, Hardness: -0.1},
		{Path: "M 0 0 L 10 0", Radius: 5, Strength: 0.5, Charge: 1.2},
		{Path: "M 0 0 L 10 0", Radius: 5, Strength: 0.5, PressureWidth: []float64{1.0}},
		{Path: "M 0 0 L 10 0", Radius: 5, Strength: 0.5, PressureWidth: []float64{0.01, 1.0}},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestSmudgeBrushDragsColorDeterministicallyAndScaleInvariant(t *testing.T) {
	makeSplitCanvas := func(scale int) *image.RGBA64 {
		w, h := 64*scale, 32*scale
		img := image.NewRGBA64(image.Rect(0, 0, w, h))
		red := color.RGBA64{R: 65535, G: 0, B: 0, A: 65535}
		blue := color.RGBA64{R: 0, G: 0, B: 65535, A: 65535}
		for y := range h {
			for x := range w {
				if x < 32*scale {
					img.SetRGBA64(x, y, red)
				} else {
					img.SetRGBA64(x, y, blue)
				}
			}
		}
		return img
	}

	smudge := &SmudgeBrush{
		Path:     "M 20 16 L 46 16",
		Radius:   6,
		Strength: 0.85,
		Hardness: 0.25,
	}

	dst1 := makeSplitCanvas(1)
	if err := smudge.ApplySmudge(context.Background(), dst1, nil, color.RGBA64{}, 1.0, 1); err != nil {
		t.Fatalf("ApplySmudge scale=1 failed: %v", err)
	}
	// Red must be dragged across the x=32 boundary into the blue half.
	probe1 := dst1.RGBA64At(36, 16)
	if probe1.R < 15000 {
		t.Fatalf("expected red dragged across boundary at (36,16), got %+v", probe1)
	}
	// Pixels far above the stroke must remain untouched blue.
	untouched := dst1.RGBA64At(36, 2)
	if untouched != (color.RGBA64{R: 0, G: 0, B: 65535, A: 65535}) {
		t.Fatalf("pixel outside smudge radius changed: %+v", untouched)
	}

	// Determinism check: second run must be bit-for-bit identical.
	dst1b := makeSplitCanvas(1)
	if err := smudge.ApplySmudge(context.Background(), dst1b, nil, color.RGBA64{}, 1.0, 1); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dst1.Pix, dst1b.Pix) {
		t.Fatal("ApplySmudge must be deterministic")
	}

	// Scale invariance check: scale=2 sampled at 2x coordinates matches scale=1 closely.
	dst2 := makeSplitCanvas(2)
	if err := smudge.ApplySmudge(context.Background(), dst2, nil, color.RGBA64{}, 1.0, 2); err != nil {
		t.Fatalf("ApplySmudge scale=2 failed: %v", err)
	}
	probe2 := dst2.RGBA64At(36*2, 16*2)
	diffR := math.Abs(float64(probe1.R)-float64(probe2.R)) / 65535.0
	diffB := math.Abs(float64(probe1.B)-float64(probe2.B)) / 65535.0
	if diffR > 0.12 || diffB > 0.12 {
		t.Fatalf("scale=1 (%+v) vs scale=2 (%+v) diverged too far (diffR=%.3f diffB=%.3f)", probe1, probe2, diffR, diffB)
	}

	// Progress check: progress=0.5 stops earlier than progress=1.0.
	dstHalf := makeSplitCanvas(1)
	if err := smudge.ApplySmudge(context.Background(), dstHalf, nil, color.RGBA64{}, 0.3, 1); err != nil {
		t.Fatal(err)
	}
	if dstHalf.RGBA64At(42, 16).R != 0 {
		t.Fatalf("expected progress=0.3 not to reach x=42, got %+v", dstHalf.RGBA64At(42, 16))
	}

	// Clip mask check: pixels outside clip must stay unmodified.
	dstClip := makeSplitCanvas(1)
	clip := image.NewAlpha16(dstClip.Bounds())
	for y := range 32 {
		for x := range 35 {
			clip.SetAlpha16(x, y, color.Alpha16{A: 65535})
		}
	}
	if err := smudge.ApplySmudge(context.Background(), dstClip, clip, color.RGBA64{}, 1.0, 1); err != nil {
		t.Fatal(err)
	}
	if dstClip.RGBA64At(38, 16).R != 0 {
		t.Fatalf("smudge leaked outside clip mask: %+v", dstClip.RGBA64At(38, 16))
	}

	// Charge paint injection on blank canvas deposits green pigment.
	blank := image.NewRGBA64(image.Rect(0, 0, 64, 32))
	charged := smudge.Clone()
	charged.Charge = 0.6
	green := color.RGBA64{R: 0, G: 65535, B: 0, A: 65535}
	if err := charged.ApplySmudge(context.Background(), blank, nil, green, 1.0, 1); err != nil {
		t.Fatal(err)
	}
	if got := blank.RGBA64At(30, 16); got.G < 20000 || got.A < 20000 {
		t.Fatalf("expected charge paint to deposit green on blank canvas, got %+v", got)
	}
}

func TestDryBrushStampTipsLifecycleAndTransform(t *testing.T) {
	pngB64 := makeTestPNGDataBase64(t, 4, 4, func(x, y int) color.NRGBA {
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	})
	base := &DryBrush{
		Generator:       DryPathGenerator,
		Random:          DryRandom,
		CoordinateSpace: "document",
		Seed:            42,
		GrainsPerStamp:  2,
		Diameter:        2.0,
		Opacity:         40000,
		Path:            "M 10 10 L 50 10",
		Spacing:         4,
		StampSymbol:     "leaf-tip",
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("stamp_symbol validate failed: %v", err)
	}
	cp := base.Clone()
	if !base.Equal(cp) {
		t.Fatal("DryBrush Clone should equal original")
	}
	cp.StampSymbol = "other"
	if base.Equal(cp) {
		t.Fatal("mutating StampSymbol should break Equal")
	}

	imgBrush := base.Clone()
	imgBrush.StampSymbol = ""
	imgBrush.StampImage = &RasterImageSpec{DataBase64: pngB64, X: 0, Y: 0, Width: 8, Height: 8}
	if err := imgBrush.Validate(); err != nil {
		t.Fatalf("stamp_image validate failed: %v", err)
	}
	tr, err := TransformDryBrush(imgBrush, func(x, y float64) (float64, float64) { return x + 10, y + 5 }, 1.5, 0, "")
	if err != nil {
		t.Fatalf("TransformDryBrush failed: %v", err)
	}
	if tr.StampImage == nil || tr.StampImage == imgBrush.StampImage || !tr.StampImage.Equal(imgBrush.StampImage) {
		t.Fatal("TransformDryBrush must deep-copy StampImage")
	}

	// Cannot specify both stamp_symbol and stamp_image.
	both := imgBrush.Clone()
	both.StampSymbol = "leaf-tip"
	if err := both.Validate(); err == nil {
		t.Fatal("expected error when both stamp_symbol and stamp_image are set")
	}

	// Legacy DryBrush must not serialize stamp_symbol or stamp_image.
	legacy := DryBrush{
		Generator: DryGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 1, GrainsPerStamp: 1, Diameter: 1.5, Opacity: 10000,
		Centers: []DryCenter{{ID: "c1", X: 10, Y: 10, Spread: 2}},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "stamp_symbol") || strings.Contains(string(raw), "stamp_image") {
		t.Fatalf("legacy DryBrush leaked stamp fields: %s", raw)
	}
}
