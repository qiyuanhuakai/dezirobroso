package inochi

import (
	"image"
	"image/color"
	"testing"
)

func drawBox(img *image.NRGBA, x0, y0, x1, y1 int, col color.NRGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, col)
		}
	}
}

func TestTransitionAuditCatchesPopAndDoubleContour(t *testing.T) {
	w, h := 120, 120
	crop := image.Rect(0, 0, w, h)

	// 1. Smooth sliding bar -> should PASS with low pop_ratio & edge_inflation ~1.0!
	smooth := make([]*image.NRGBA, 12)
	for i := range smooth {
		im := image.NewNRGBA(crop)
		drawBox(im, 20+i*4, 30, 50+i*4, 90, color.NRGBA{240, 210, 200, 255})
		smooth[i] = im
	}
	repSmooth, err := AuditTransitionImages(smooth, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	if repSmooth.Status != "pass" {
		t.Fatalf("expected smooth slide to PASS, got %s (pop=%.2f, infl=%.2f, findings=%+v)",
			repSmooth.Status, repSmooth.PopRatio, repSmooth.PeakEdgeInflation, repSmooth.Findings)
	}

	// 2. Double-contour crossfade (two offset bars visible simultaneously at midpoint!) -> must catch DOUBLE_CONTOUR!
	ghost := make([]*image.NRGBA, 11)
	for i := range ghost {
		im := image.NewNRGBA(crop)
		if i <= 6 {
			drawBox(im, 15, 30, 45, 90, color.NRGBA{240, 210, 200, 255})
		}
		if i >= 4 {
			drawBox(im, 70, 30, 100, 90, color.NRGBA{240, 210, 200, 255})
		}
		ghost[i] = im
	}
	repGhost, err := AuditTransitionImages(ghost, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	if repGhost.Status == "pass" || repGhost.PeakEdgeInflation < 1.5 {
		t.Fatalf("expected double-contour crossfade to FAIL with edge inflation >1.5, got status=%s infl=%.2f",
			repGhost.Status, repGhost.PeakEdgeInflation)
	}
}
