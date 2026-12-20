package pilot

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestLuminanceAnalyzeAndRender(t *testing.T) {
	// High-contrast 3-band image: 100 dark, 100 mid, 100 light, 100 transparent pixels (20x20).
	img := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	for y := range 20 {
		for x := range 20 {
			switch {
			case y < 5:
				img.SetNRGBA(x, y, color.NRGBA{20, 20, 20, 255}) // dark
			case y < 10:
				img.SetNRGBA(x, y, color.NRGBA{128, 128, 128, 255}) // mid
			case y < 15:
				img.SetNRGBA(x, y, color.NRGBA{240, 240, 240, 255}) // light
			default:
				// transparent background
			}
		}
	}

	rep := AnalyzeLuminance(img)
	if rep.Width != 20 || rep.Height != 20 || rep.OpaquePixels != 300 {
		t.Fatalf("unexpected dimensions/opaque count: %+v", rep)
	}
	if !rep.ValueSeparationOK {
		t.Fatalf("expected ValueSeparationOK=true for high-contrast 3-band image, got %+v", rep)
	}
	if math.Abs(rep.DarkPct-33.3333) > 0.1 || math.Abs(rep.MidPct-33.3333) > 0.1 || math.Abs(rep.LightPct-33.3333) > 0.1 {
		t.Fatalf("expected ~33.3%% per band, got dark=%g mid=%g light=%g", rep.DarkPct, rep.MidPct, rep.LightPct)
	}
	var histSum float64
	for _, b := range rep.Histogram16 {
		histSum += b
	}
	if math.Abs(histSum-1.0) > 1e-9 {
		t.Fatalf("expected Histogram16 to sum to 1.0, got %g", histSum)
	}

	// Flat mid-gray image fails ValueSeparationOK with notes.
	flat := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			flat.SetNRGBA(x, y, color.NRGBA{128, 128, 128, 255})
		}
	}
	flatRep := AnalyzeLuminance(flat)
	if flatRep.ValueSeparationOK || len(flatRep.Notes) == 0 {
		t.Fatalf("expected flat midgray to fail ValueSeparationOK with notes, got %+v", flatRep)
	}

	// RenderLuminanceImage computes exact Rec.709 grayscale while preserving alpha.
	primaries := image.NewNRGBA(image.Rect(0, 0, 4, 1))
	primaries.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})   // 0.2126*255 = 54.21 -> 54
	primaries.SetNRGBA(1, 0, color.NRGBA{0, 255, 0, 200})   // 0.7152*255 = 182.38 -> 182, A=200
	primaries.SetNRGBA(2, 0, color.NRGBA{0, 0, 255, 100})   // 0.0722*255 = 18.41 -> 18, A=100
	primaries.SetNRGBA(3, 0, color.NRGBA{255, 255, 255, 0}) // transparent stays 0

	gray := RenderLuminanceImage(primaries)
	want := []color.NRGBA{
		{54, 54, 54, 255},
		{182, 182, 182, 200},
		{18, 18, 18, 100},
		{0, 0, 0, 0},
	}
	for x, w := range want {
		if got := gray.NRGBAAt(x, 0); got != w {
			t.Fatalf("pixel %d: expected %+v, got %+v", x, w, got)
		}
	}

	// Nil / empty image safety.
	if emptyRep := AnalyzeLuminance(nil); emptyRep.OpaquePixels != 0 || emptyRep.ValueSeparationOK {
		t.Fatalf("unexpected nil image report: %+v", emptyRep)
	}
	if emptyImg := RenderLuminanceImage(nil); !emptyImg.Bounds().Empty() {
		t.Fatalf("expected empty NRGBA for nil input")
	}
}

func TestSilhouetteAnalyzeAndRenders(t *testing.T) {
	// Clean 20x20 dark square inside a 40x40 transparent canvas, with a clean
	// matching-color antialiased 1px border (alpha=120, RGB=(20,20,20)).
	clean := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := 9; y <= 30; y++ {
		for x := 9; x <= 30; x++ {
			if x >= 10 && x < 30 && y >= 10 && y < 30 {
				clean.SetNRGBA(x, y, color.NRGBA{20, 20, 20, 255})
			} else {
				clean.SetNRGBA(x, y, color.NRGBA{20, 20, 20, 120})
			}
		}
	}

	rep := AnalyzeSilhouette(clean)
	if rep.Width != 40 || rep.Height != 40 {
		t.Fatalf("unexpected dimensions: %+v", rep)
	}
	if rep.FilledPixels != 400 {
		t.Fatalf("expected FilledPixels=400, got %d", rep.FilledPixels)
	}
	if math.Abs(rep.CoveragePct-25.0) > 1e-6 {
		t.Fatalf("expected CoveragePct=25, got %g", rep.CoveragePct)
	}
	if rep.Bounds.MinX != 10 || rep.Bounds.MinY != 10 || rep.Bounds.MaxX != 30 || rep.Bounds.MaxY != 30 {
		t.Fatalf("unexpected bounds: %+v", rep.Bounds)
	}
	if rep.PerimeterPx != 80 {
		t.Fatalf("expected PerimeterPx=80 for 20x20 square, got %d", rep.PerimeterPx)
	}
	if math.Abs(rep.Compactness-math.Pi/4.0) > 1e-4 {
		t.Fatalf("expected Compactness≈pi/4 (0.7854), got %g", rep.Compactness)
	}
	if rep.EdgeAudit.SemiTransparentPixels == 0 {
		t.Fatalf("expected non-zero semi-transparent border pixels")
	}
	if !rep.EdgeAudit.CleanAlphaOK || rep.EdgeAudit.DarkBgHaloRiskPixels != 0 || rep.EdgeAudit.LightBgHaloRiskPixels != 0 {
		t.Fatalf("expected clean AA edge to pass CleanAlphaOK with zero halo risks, got %+v", rep.EdgeAudit)
	}

	// Dark square with white matte halo fringe -> DarkBgHaloRiskPixels > 0!
	whiteHalo := image.NewNRGBA(image.Rect(0, 0, 30, 30))
	for y := 9; y <= 20; y++ {
		for x := 9; x <= 20; x++ {
			if x >= 10 && x < 20 && y >= 10 && y < 20 {
				whiteHalo.SetNRGBA(x, y, color.NRGBA{20, 20, 20, 255})
			} else {
				whiteHalo.SetNRGBA(x, y, color.NRGBA{250, 250, 250, 128})
			}
		}
	}
	whRep := AnalyzeSilhouette(whiteHalo)
	if whRep.EdgeAudit.CleanAlphaOK || whRep.EdgeAudit.DarkBgHaloRiskPixels == 0 {
		t.Fatalf("expected white halo around dark shape to trigger DarkBgHaloRiskPixels, got %+v", whRep.EdgeAudit)
	}

	// Bright white square with black premultiplied fringe -> LightBgHaloRiskPixels > 0!
	blackHalo := image.NewNRGBA(image.Rect(0, 0, 30, 30))
	for y := 9; y <= 20; y++ {
		for x := 9; x <= 20; x++ {
			if x >= 10 && x < 20 && y >= 10 && y < 20 {
				blackHalo.SetNRGBA(x, y, color.NRGBA{245, 245, 245, 255})
			} else {
				blackHalo.SetNRGBA(x, y, color.NRGBA{10, 10, 10, 128})
			}
		}
	}
	bhRep := AnalyzeSilhouette(blackHalo)
	if bhRep.EdgeAudit.CleanAlphaOK || bhRep.EdgeAudit.LightBgHaloRiskPixels == 0 {
		t.Fatalf("expected dark halo around bright shape to trigger LightBgHaloRiskPixels, got %+v", bhRep.EdgeAudit)
	}

	// RenderSilhouetteImage: pure black on white with smooth alpha edge.
	sil := RenderSilhouetteImage(whiteHalo)
	if sil.NRGBAAt(0, 0) != (color.NRGBA{255, 255, 255, 255}) {
		t.Fatalf("expected white background in silhouette, got %+v", sil.NRGBAAt(0, 0))
	}
	if sil.NRGBAAt(15, 15) != (color.NRGBA{0, 0, 0, 255}) {
		t.Fatalf("expected pure black interior in silhouette, got %+v", sil.NRGBAAt(15, 15))
	}
	if sil.NRGBAAt(9, 15) != (color.NRGBA{127, 127, 127, 255}) {
		t.Fatalf("expected 50%% gray AA edge in silhouette, got %+v", sil.NRGBAAt(9, 15))
	}

	// RenderDualBackgroundComparison: 2*W x H, left on black, right on white.
	dual := RenderDualBackgroundComparison(whiteHalo)
	if dual.Bounds().Dx() != 60 || dual.Bounds().Dy() != 30 {
		t.Fatalf("expected dual comparison size 60x30, got %v", dual.Bounds())
	}
	// Transparent pixel (0,0): black on left, white on right.
	if dual.NRGBAAt(0, 0) != (color.NRGBA{0, 0, 0, 255}) || dual.NRGBAAt(30, 0) != (color.NRGBA{255, 255, 255, 255}) {
		t.Fatalf("unexpected dual background colors: left=%+v right=%+v", dual.NRGBAAt(0, 0), dual.NRGBAAt(30, 0))
	}
	// Opaque interior (15,15): identical on both halves.
	if dual.NRGBAAt(15, 15) != (color.NRGBA{20, 20, 20, 255}) || dual.NRGBAAt(45, 15) != (color.NRGBA{20, 20, 20, 255}) {
		t.Fatalf("unexpected dual interior colors: left=%+v right=%+v", dual.NRGBAAt(15, 15), dual.NRGBAAt(45, 15))
	}
	// White halo pixel (9,15) pops out brightly (~125) on dark left half!
	haloOnDark := dual.NRGBAAt(9, 15)
	if haloOnDark.R < 120 || haloOnDark.G < 120 || haloOnDark.B < 120 {
		t.Fatalf("expected white halo to be visibly bright on dark left background, got %+v", haloOnDark)
	}
	haloOnLight := dual.NRGBAAt(39, 15)
	if haloOnLight.R < 250 {
		t.Fatalf("expected white halo to blend into white right background, got %+v", haloOnLight)
	}
}
