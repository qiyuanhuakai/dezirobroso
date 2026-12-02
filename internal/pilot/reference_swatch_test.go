package pilot

import (
	"image"
	"image/color"
	"testing"
)

func TestReferenceSwatchUsesAlignedPixelsAndAlphaPolicy(t *testing.T) {
	bounds := image.Rect(10, 20, 16, 26)
	area := image.Rect(11, 22, 15, 23)
	reference, draft := image.NewNRGBA(bounds), image.NewNRGBA(bounds)
	yellow := color.NRGBA{R: 240, G: 200, B: 100, A: 255}
	near := color.NRGBA{R: 254, G: 200, B: 100, A: 255}
	hidden := color.NRGBA{R: 240, G: 200, B: 100}
	for i, samples := range [][2]color.NRGBA{{yellow, {}}, {near, yellow}, {hidden, hidden}, {{}, yellow}} {
		reference.SetNRGBA(11+i, 22, samples[0])
		draft.SetNRGBA(11+i, 22, samples[1])
	}
	for _, stored := range []bool{false, true} {
		result, err := CompareReferenceSwatch(reference, draft, area, area.Min, 14, stored)
		if err != nil {
			t.Fatal(err)
		}
		count := 2
		if stored {
			count++
		}
		if result.RGB != yellow || result.ReferenceMatches != count || result.DraftMatches != count || result.Shared != count-1 {
			t.Fatalf("wrong color match with storedRGB=%v: %+v", stored, result)
		}
		if result.Overlay.Bounds() != image.Rect(0, 0, 4, 1) || result.Overlay.NRGBAAt(0, 0) != (color.NRGBA{R: 49, G: 219, B: 202, A: 255}) ||
			result.Overlay.NRGBAAt(3, 0) != (color.NRGBA{R: 255, G: 83, B: 123, A: 255}) || result.Overlay.NRGBAAt(1, 0).A != 0 {
			t.Fatal("swatch overlay did not align missing, extra and shared pixels")
		}
	}
	if _, err := CompareReferenceSwatch(reference, draft, area, image.Pt(16, 23), 14, false); err == nil {
		t.Fatal("swatch accepted an out-of-area sample")
	}
}
