package pilot

import (
	"image"
	"image/color"
	"testing"
)

func TestPixelContinuityChecksOriginalTimeAndCutBoundaries(t *testing.T) {
	sprite := func(x, width int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(x, 2, x+width, 4))
		for y := 2; y < 4; y++ {
			for column := x; column < x+width; column++ {
				img.SetNRGBA(column, y, color.NRGBA{R: 210, G: 156, B: 95, A: 255})
			}
		}
		return img
	}
	p := &PixelAnimation{
		Size: image.Pt(32, 16), Layers: []string{"种子"},
		Actions: []PixelAction{{Name: "落种", From: 0, To: 1}, {Name: "发芽", From: 2, To: 4}},
		Frames: []PixelFrame{
			{DurationMS: 100, cels: []*image.NRGBA{sprite(2, 2)}},
			{DurationMS: 80, cels: []*image.NRGBA{sprite(3, 2)}},
			{DurationMS: 30, cels: []*image.NRGBA{sprite(12, 2)}},
			{DurationMS: 90, cels: []*image.NRGBA{sprite(12, 2)}},
			{DurationMS: 30, cels: []*image.NRGBA{sprite(12, 4)}},
		},
	}
	limit := 2.0
	rule := PixelReviewRule{Mode: "continuity", Part: "种子", Metric: "step", Limit: &limit}
	result, err := p.ReviewPixels(t.Context(), rule)
	if err != nil || result.SkippedCuts != 1 || len(result.Issues) != 0 {
		t.Fatalf("separated shots: %+v, %v", result, err)
	}
	rule.IncludeCuts = true
	result, err = p.ReviewPixels(t.Context(), rule)
	if err != nil || len(result.Issues) != 1 {
		t.Fatalf("cross-shot jump: %+v, %v", result, err)
	}
	if issue := result.Issues[0]; issue.Frame != 3 || issue.Before != 2 || issue.TimeMS != 180 {
		t.Fatalf("wrong jump location: %+v", issue)
	}
	rule.Metric, rule.FrameRange, limit = "size", []int{3, 5}, 50
	if result, err := p.ReviewPixels(t.Context(), rule); err != nil || result.Frames != 3 ||
		len(result.Issues) != 1 || result.Issues[0].Frame != 5 {
		t.Fatalf("ranged size review: %+v, %v", result, err)
	}
	rule.Metric, rule.FrameRange, limit = "drift", []int{1, 2}, 0
	if result, err := p.ReviewPixels(t.Context(), rule); err != nil || len(result.Issues) != 1 ||
		result.Issues[0].Frame != 2 || result.Issues[0].Before != 1 {
		t.Fatalf("fixed landing review: %+v, %v", result, err)
	}
	rule.Metric, rule.Part, rule.FrameRange, limit = "change", "", []int{1, 2}, 1.0
	if result, err := p.ReviewPixels(t.Context(), rule); err != nil || len(result.Issues) != 0 {
		t.Fatalf("whole-frame percentage should use canvas area: %+v, %v", result, err)
	}
}
