package pilot

import (
	"context"
	"image"
	"image/color"
	"testing"
)

func TestReviewContourWithMovingBody(t *testing.T) {
	p := PixelAnimation{Size: image.Pt(8, 8), Layers: []string{"身体", "肩"}}
	for i := 0; i < 4; i++ {
		y := 2 + i
		anchor := image.NewNRGBA(image.Rect(1, y, 2, y+1))
		anchor.Set(1, y, color.White)
		shape := image.NewNRGBA(image.Rect(2, y, 5, y+2))
		shape.Set(2, y, color.White)
		shape.Set(3, y, color.White)
		if i == 2 {
			shape.Set(3, y+1, color.White)
		}
		if i == 3 {
			shape.Set(3, y, color.Transparent)
			shape.Set(2, y+1, color.White)
		}
		p.Frames = append(p.Frames, PixelFrame{cels: []*image.NRGBA{anchor, shape}})
	}
	rule := PixelReviewRule{Mode: "contour", Reference: 1, Rect: []int{2, 2, 5, 4}, Sample: []int{2, 2}, Anchor: "身体"}
	report, err := p.ReviewPixels(context.Background(), rule)
	if err != nil || len(report.Issues) != 2 || report.Issues[0].Frame != 3 || report.Issues[1].Frame != 4 {
		t.Fatalf("contour: %+v %v", report, err)
	}
	rule.Mode = "area"
	report, err = p.ReviewPixels(context.Background(), rule)
	if err != nil || len(report.Issues) != 1 || report.Issues[0].Frame != 3 {
		t.Fatalf("area: %+v %v", report, err)
	}
	rule.Sample = []int{7, 7}
	if _, err = p.ReviewPixels(context.Background(), rule); err == nil {
		t.Fatal("accepted outside sample")
	}
}
