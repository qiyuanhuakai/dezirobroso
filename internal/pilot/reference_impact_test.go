package pilot

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

func TestReferenceEditImpactUsesChangedRGBAPixels(t *testing.T) {
	bounds := image.Rect(2, 5, 6, 6)
	reference, before, after := image.NewNRGBA(bounds), image.NewNRGBA(bounds), image.NewNRGBA(bounds)
	black, white := color.NRGBA{A: 255}, color.NRGBA{255, 255, 255, 255}
	reference.SetNRGBA(2, 5, white)
	reference.SetNRGBA(3, 5, black)
	reference.SetNRGBA(4, 5, color.NRGBA{161, 139, 146, 255})
	for x := 2; x <= 4; x++ {
		before.SetNRGBA(x, 5, black)
	}
	after.SetNRGBA(2, 5, white)
	after.SetNRGBA(3, 5, white)
	composite, stored, err := MeasureReferenceEdit(t.Context(), reference, before, after, bounds)
	if err != nil {
		t.Fatal(err)
	}
	higher := image.Rect(3, 5, 4, 6)
	if composite.Lower != 2 || composite.Higher != 1 || composite.Equal != 0 || composite.HigherBounds != higher ||
		stored.Lower != 1 || stored.Higher != 1 || stored.Equal != 1 || stored.HigherBounds != higher {
		t.Fatalf("unexpected classification: composite %+v, stored %+v", composite, stored)
	}
	if old, new := composite.MeanErrors(); old != 1211.0/9 || new != 765.0/9 {
		t.Fatalf("unexpected composited error: %g → %g", old, new)
	}
	if old, new := stored.MeanErrors(); old != 1211.0/9 || new != old {
		t.Fatalf("unexpected stored RGB error: %g → %g", old, new)
	}
	review, err := BuildReferenceEditReview(t.Context(), reference, before, after, image.Rect(2, 5, 5, 6), bounds)
	if err != nil || review.Composite != composite || review.StoredRGB != stored {
		t.Fatalf("review disagrees with the impact report: %+v (%v)", review, err)
	}
	worse := color.NRGBA{255, 83, 123, 255}
	better := color.NRGBA{49, 219, 202, 255}
	if review.CompositeOverlay.Bounds() != image.Rect(0, 0, 4, 1) ||
		review.CompositeOverlay.NRGBAAt(1, 0) != worse || review.CompositeOverlay.NRGBAAt(2, 0) != better ||
		review.StoredRGBOverlay.NRGBAAt(2, 0).A != 0 || review.CompositeOverlay.NRGBAAt(3, 0).A != 0 {
		t.Fatal("colored markers did not align with the document crop and selected RGB policy")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := MeasureReferenceEdit(ctx, reference, before, after, bounds); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled reference comparison returned %v", err)
	}
}
