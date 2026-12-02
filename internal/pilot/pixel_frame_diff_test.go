package pilot

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func TestPixelFrameComparisonUsesCompositedPixels(t *testing.T) {
	size := image.Pt(4, 3)
	reference, current := image.NewNRGBA(image.Rectangle{Max: size}), image.NewNRGBA(image.Rectangle{Max: size})
	ink := color.NRGBA{R: 91, G: 117, B: 170, A: 255}
	reference.SetNRGBA(1, 0, ink)
	current.SetNRGBA(1, 0, ink)
	reference.SetNRGBA(2, 0, ink)
	current.SetNRGBA(2, 0, color.NRGBA{R: 132, G: 117, B: 170, A: 255})
	reference.SetNRGBA(0, 1, ink)
	current.SetNRGBA(3, 1, ink)
	reference.SetNRGBA(2, 2, color.NRGBA{R: 23})
	current.SetNRGBA(2, 2, color.NRGBA{R: 181})
	animation := &PixelAnimation{Size: size, Frames: []PixelFrame{
		{cels: []*image.NRGBA{reference}}, {cels: []*image.NRGBA{current}},
	}}
	original := animation.FrameImage(1)
	overlay, report, err := animation.CompareFrames(1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if report.Reference != 1 || report.Current != 2 || report.Added != 1 || report.Removed != 1 ||
		report.Changed != 1 || report.Bounds == nil || *report.Bounds != [4]int{0, 0, 4, 2} {
		t.Fatalf("unexpected difference: %+v", report)
	}
	if overlay.NRGBAAt(1, 0) != ink || overlay.NRGBAAt(0, 1).A != 192 || overlay.NRGBAAt(3, 1) == ink ||
		overlay.NRGBAAt(2, 0) == original.NRGBAAt(2, 0) || overlay.NRGBAAt(2, 2).A != 0 {
		t.Fatal("overlay must distinguish differences and preserve unchanged and transparent pixels")
	}
	if !bytes.Equal(animation.FrameImage(1).Pix, original.Pix) {
		t.Fatal("comparing frames changed the exported frame")
	}
	if _, report, err := animation.CompareFrames(2, 2); err != nil || report.Total() != 0 || report.Bounds != nil {
		t.Fatalf("identical frame comparison: %+v, %v", report, err)
	}
	if _, _, err := animation.CompareFrames(0, 2); err == nil {
		t.Fatal("zero is not a source frame number")
	}
}
