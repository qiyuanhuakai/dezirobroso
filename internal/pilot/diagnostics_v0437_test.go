package pilot

import (
	"image"
	"image/color"
	"math"
	"reflect"
	"testing"
)

func makeStripedNRGBA(w, h int, bands []struct {
	weight float64
	col    color.NRGBA
}) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var total float64
	for _, b := range bands {
		total += b.weight
	}
	curX := 0
	acc := 0.0
	for i, b := range bands {
		acc += b.weight
		nextX := int(math.Round(acc / total * float64(w)))
		if i == len(bands)-1 {
			nextX = w
		}
		for y := range h {
			for x := curX; x < nextX; x++ {
				img.SetNRGBA(x, y, b.col)
			}
		}
		curX = nextX
	}
	return img
}

func TestPaletteHarmonyDeterminismAndEdgeCases(t *testing.T) {
	// Nil / empty / fully transparent images.
	rNil := AnalyzePaletteHarmony(nil, 0)
	if rNil.OpaquePixels != 0 || len(rNil.Notes) == 0 {
		t.Fatalf("expected empty report for nil image, got %+v", rNil)
	}
	trans := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	rTrans := AnalyzePaletteHarmony(trans, 6)
	if rTrans.OpaquePixels != 0 || rTrans.Width != 32 || rTrans.Height != 32 {
		t.Fatalf("expected 0 opaque pixels for transparent image, got %+v", rTrans)
	}

	// Deterministic clustering across repeated invocations and clamping maxSwatches.
	img := makeStripedNRGBA(200, 100, []struct {
		weight float64
		col    color.NRGBA
	}{
		{45, color.NRGBA{40, 80, 160, 255}},   // cool blue (primary)
		{25, color.NRGBA{220, 140, 50, 255}},  // warm amber (secondary)
		{20, color.NRGBA{230, 232, 235, 255}}, // neutral light gray (secondary)
		{10, color.NRGBA{190, 50, 70, 255}},   // warm crimson (accent)
	})

	r1 := AnalyzePaletteHarmony(img, 0) // defaults to 6
	r2 := AnalyzePaletteHarmony(img, 6)
	if !reflect.DeepEqual(r1, r2) {
		t.Fatalf("AnalyzePaletteHarmony not deterministic:\n%#v\nvs\n%#v", r1, r2)
	}
	if r1.OpaquePixels != 200*100 {
		t.Fatalf("OpaquePixels = %d, want 20000", r1.OpaquePixels)
	}
	if len(r1.DominantColors) != 4 {
		t.Fatalf("expected 4 distinct swatches, got %d: %+v", len(r1.DominantColors), r1.DominantColors)
	}
	if r1.DominantColors[0].Role != "primary" || r1.DominantColors[1].Role != "secondary" || r1.DominantColors[3].Role != "accent" {
		t.Fatalf("unexpected swatch roles: %+v", r1.DominantColors)
	}
	sumTemp := r1.WarmPct + r1.CoolPct + r1.NeutralPct
	if math.Abs(sumTemp-100.0) > 1e-6 {
		t.Fatalf("warm+cool+neutral = %g, want 100", sumTemp)
	}
	var sumArea float64
	for _, s := range r1.DominantColors {
		sumArea += s.AreaPct
	}
	if math.Abs(sumArea-100.0) > 0.5 {
		t.Fatalf("swatch AreaPct sum = %g, want ~100", sumArea)
	}

	// Clamping maxSwatches=1 -> 2.
	rClamped := AnalyzePaletteHarmony(img, 1)
	if len(rClamped.DominantColors) > 2 {
		t.Fatalf("expected <= 2 swatches when maxSwatches=1 (clamped to 2), got %d", len(rClamped.DominantColors))
	}
}

func TestPaletteHarmonySchemes(t *testing.T) {
	type band = struct {
		weight float64
		col    color.NRGBA
	}
	cases := []struct {
		name  string
		bands []band
		want  string
	}{
		{
			name: "monochromatic",
			bands: []band{
				{40, color.NRGBA{30, 70, 140, 255}},
				{35, color.NRGBA{70, 120, 200, 255}},
				{25, color.NRGBA{150, 185, 235, 255}},
			},
			want: "monochromatic",
		},
		{
			name: "analogous",
			bands: []band{
				{40, color.NRGBA{210, 60, 40, 255}},  // red-orange
				{35, color.NRGBA{230, 130, 40, 255}}, // orange
				{25, color.NRGBA{235, 200, 60, 255}}, // warm yellow
			},
			want: "analogous",
		},
		{
			name: "complementary",
			bands: []band{
				{55, color.NRGBA{35, 95, 210, 255}},  // blue
				{35, color.NRGBA{235, 165, 45, 255}}, // warm gold/orange complement
				{10, color.NRGBA{235, 235, 235, 255}},
			},
			want: "complementary",
		},
		{
			name: "split-complementary",
			bands: []band{
				{45, color.NRGBA{210, 50, 45, 255}},  // red (~29 deg)
				{30, color.NRGBA{40, 185, 175, 255}}, // teal (~185 deg)
				{25, color.NRGBA{55, 115, 215, 255}}, // blue (~255 deg)
			},
			want: "split-complementary",
		},
		{
			name: "triadic",
			bands: []band{
				{34, color.NRGBA{205, 55, 55, 255}},  // red
				{33, color.NRGBA{55, 185, 75, 255}},  // green
				{33, color.NRGBA{55, 85, 215, 255}},  // blue
			},
			want: "triadic",
		},
		{
			name: "balanced",
			bands: []band{
				{35, color.NRGBA{135, 140, 145, 255}}, // neutral slate
				{20, color.NRGBA{155, 110, 105, 255}}, // muted terracotta
				{15, color.NRGBA{110, 145, 115, 255}}, // muted sage
				{15, color.NRGBA{105, 125, 155, 255}}, // muted steel blue
				{15, color.NRGBA{160, 145, 105, 255}}, // muted ochre
			},
			want: "balanced",
		},
		{
			name: "clashing",
			bands: []band{
				{20, color.NRGBA{255, 0, 0, 255}},   // neon red
				{20, color.NRGBA{0, 255, 0, 255}},   // neon green
				{20, color.NRGBA{0, 0, 255, 255}},   // neon blue
				{20, color.NRGBA{255, 0, 255, 255}}, // neon magenta
				{20, color.NRGBA{255, 255, 0, 255}}, // neon yellow
			},
			want: "clashing",
		},
	}

	for _, tc := range cases {
		img := makeStripedNRGBA(200, 60, tc.bands)
		rep := AnalyzePaletteHarmony(img, 6)
		if rep.HarmonyScheme != tc.want {
			t.Errorf("%s: HarmonyScheme = %q, want %q (swatches=%+v)", tc.name, rep.HarmonyScheme, tc.want, rep.DominantColors)
		}
	}
}

func TestPaletteHarmonySaturationOverload(t *testing.T) {
	overloadImg := makeStripedNRGBA(200, 40, []struct {
		weight float64
		col    color.NRGBA
	}{
		{65, color.NRGBA{255, 20, 20, 255}},   // vivid red (high chroma)
		{35, color.NRGBA{120, 120, 120, 255}}, // neutral gray
	})
	repOver := AnalyzePaletteHarmony(overloadImg, 4)
	if !repOver.SaturationOverload {
		t.Fatalf("expected SaturationOverload=true at 65%% high-chroma, got %+v", repOver)
	}
	if len(repOver.Notes) == 0 {
		t.Fatalf("expected actionable notes when SaturationOverload is true")
	}

	calmImg := makeStripedNRGBA(200, 40, []struct {
		weight float64
		col    color.NRGBA
	}{
		{30, color.NRGBA{255, 20, 20, 255}},
		{70, color.NRGBA{120, 120, 120, 255}},
	})
	repCalm := AnalyzePaletteHarmony(calmImg, 4)
	if repCalm.SaturationOverload {
		t.Fatalf("expected SaturationOverload=false at 30%% high-chroma, got %+v", repCalm)
	}
}

func TestPaletteRenderCard(t *testing.T) {
	img := makeStripedNRGBA(200, 80, []struct {
		weight float64
		col    color.NRGBA
	}{
		{60, color.NRGBA{220, 50, 40, 255}},
		{40, color.NRGBA{40, 100, 210, 255}},
	})
	rep := AnalyzePaletteHarmony(img, 4)
	card := RenderPaletteCard(rep)
	if card.Bounds().Dx() != 640 || card.Bounds().Dy() != 160 {
		t.Fatalf("RenderPaletteCard size = %dx%d, want 640x160", card.Bounds().Dx(), card.Bounds().Dy())
	}

	// Verify card is fully opaque everywhere.
	for y := range 160 {
		for x := range 640 {
			if card.NRGBAAt(x, y).A != 255 {
				t.Fatalf("card pixel (%d,%d) not opaque: a=%d", x, y, card.NRGBAAt(x, y).A)
			}
		}
	}

	// Top proportion bar should show primary swatch on left and secondary swatch on right.
	leftBar := card.NRGBAAt(60, 34)
	rightBar := card.NRGBAAt(560, 34)
	if leftBar.R < 190 || leftBar.B > 70 {
		t.Fatalf("top bar left color = %+v, expected primary warm red", leftBar)
	}
	if rightBar.B < 180 || rightBar.R > 70 {
		t.Fatalf("top bar right color = %+v, expected secondary cool blue", rightBar)
	}

	// Bottom swatch blocks should show primary on left block and secondary on right block.
	leftBlock := card.NRGBAAt(150, 96)
	rightBlock := card.NRGBAAt(480, 96)
	if leftBlock != leftBar {
		t.Fatalf("left swatch block %+v != top bar primary %+v", leftBlock, leftBar)
	}
	if rightBlock != rightBar {
		t.Fatalf("right swatch block %+v != top bar secondary %+v", rightBlock, rightBar)
	}

	// Empty report should render cleanly without panic.
	emptyCard := RenderPaletteCard(PaletteAuditReport{})
	if emptyCard.Bounds().Dx() != 640 || emptyCard.Bounds().Dy() != 160 {
		t.Fatalf("empty card size = %v, want 640x160", emptyCard.Bounds())
	}
}
