package pilot

import (
	"context"
	"fmt"
	"image"
	"math"
)

// FrameStartMS returns the time before the zero-based source frame, independent
// of the selected action, its direction, or its repeat count.
func (p *PixelAnimation) FrameStartMS(index int) int64 {
	var sum int64
	for _, frame := range p.Frames[:max(0, min(index, len(p.Frames)))] {
		sum += int64(frame.DurationMS)
	}
	return sum
}

type continuityFrame struct {
	image  *image.NRGBA
	bounds image.Rectangle
}

func (p *PixelAnimation) continuityFrame(index, layer int) (continuityFrame, error) {
	if layer < 0 {
		img := p.FrameImage(index)
		return continuityFrame{img, img.Bounds()}, nil
	}
	_, cels, err := p.editableFrameCels(index)
	if err != nil {
		return continuityFrame{}, err
	}
	cel := cels[layer]
	if cel == nil {
		return continuityFrame{}, nil
	}
	return continuityFrame{cel, alphaBounds(cel).Intersect(image.Rectangle{Max: p.Size})}, nil
}

func (p *PixelAnimation) reviewContinuity(ctx context.Context, rule PixelReviewRule) (PixelReviewResult, error) {
	out := PixelReviewResult{Issues: []PixelReviewIssue{}}
	layer := -1
	if rule.Part != "" {
		var err error
		layer, err = p.reviewLayer(rule.Part)
		if err != nil {
			return out, err
		}
	}
	first, last := 0, len(p.Frames)-1
	if rule.FrameRange != nil {
		if len(rule.FrameRange) != 2 || rule.FrameRange[0] < 1 || rule.FrameRange[0] > rule.FrameRange[1] || rule.FrameRange[1] > len(p.Frames) {
			return out, fmt.Errorf("请指定有效的原稿起止帧")
		}
		first, last = rule.FrameRange[0]-1, rule.FrameRange[1]-1
	}
	if last <= first {
		return out, fmt.Errorf("连续性检查需要至少两帧")
	}
	limit := rule.Limit
	if limit == nil || *limit < 0 || math.IsNaN(*limit) || math.IsInf(*limit, 0) {
		return out, fmt.Errorf("请输入大于或等于零的有限阈值")
	}
	switch rule.Metric {
	case "change":
		if *limit > 100 {
			return out, fmt.Errorf("画面变化比例须在 0–100%% 内")
		}
	case "step", "drift", "size":
		if layer < 0 {
			return out, fmt.Errorf("位移、落点和尺寸检查需要选择具体图层")
		}
	default:
		return out, fmt.Errorf("连续性指标须为 change、step、drift 或 size")
	}

	out.Frames = last - first + 1
	starts, ends := make([]bool, len(p.Frames)), make([]bool, len(p.Frames))
	for _, action := range p.Actions {
		starts[action.From], ends[action.To] = true, true
	}
	previous, err := p.continuityFrame(first, layer)
	if err != nil {
		return out, err
	}
	rest, restIndex := previous, first
	elapsed := p.FrameStartMS(first)
	for i := first + 1; i <= last; i++ {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		elapsed += int64(p.Frames[i-1].DurationMS)
		current, err := p.continuityFrame(i, layer)
		if err != nil {
			return out, err
		}
		if !rule.IncludeCuts && ends[i-1] && starts[i] {
			out.SkippedCuts++
			rest, restIndex = current, i
			previous = current
			continue
		}
		baseline, baselineIndex := previous, i-1
		if rule.Metric == "drift" {
			baseline, baselineIndex = rest, restIndex
			if rest.bounds.Empty() && !current.bounds.Empty() {
				rest, restIndex = current, i
			}
		}
		if reason := continuityDifference(baseline, current, rule.Metric, *limit, layer < 0); reason != "" {
			out.Issues = append(out.Issues, PixelReviewIssue{Frame: i + 1, Before: baselineIndex + 1, TimeMS: elapsed, Reason: reason})
		}
		previous = current
	}
	return out, nil
}

func continuityDifference(before, after continuityFrame, metric string, limit float64, composite bool) string {
	if metric == "change" {
		change := changedPercent(before, after, composite)
		if change > limit {
			return fmt.Sprintf("像素变化 %.1f%%，超过 %.1f%%", change, limit)
		}
		return ""
	}
	a, b := before.bounds, after.bounds
	if a.Empty() && b.Empty() {
		return ""
	}
	if a.Empty() {
		return "图层出现"
	}
	if b.Empty() {
		return "图层消失"
	}
	if metric == "size" {
		d := 100 * max(math.Abs(float64(b.Dx())/float64(a.Dx())-1), math.Abs(float64(b.Dy())/float64(a.Dy())-1))
		if d > limit {
			return fmt.Sprintf("图层尺寸 %d×%d → %d×%d 格，最大边变化 %.1f%%", a.Dx(), a.Dy(), b.Dx(), b.Dy(), d)
		}
		return ""
	}
	dx := float64(b.Min.X+b.Max.X-a.Min.X-a.Max.X) / 2
	dy := float64(b.Min.Y+b.Max.Y-a.Min.Y-a.Max.Y) / 2
	if d := math.Hypot(dx, dy); d > limit {
		label := "相邻帧跳位"
		if metric == "drift" {
			label = "相对起始落点漂移"
		}
		return fmt.Sprintf("%s %.1f 格（横向 %+.1f，纵向 %+.1f）", label, d, dx, dy)
	}
	return ""
}

func changedPercent(before, after continuityFrame, composite bool) float64 {
	if before.image == after.image {
		return 0
	}
	if before.image == nil {
		before.image = &image.NRGBA{}
	}
	if after.image == nil {
		after.image = &image.NRGBA{}
	}
	region := before.bounds.Union(after.bounds)
	count, visible := 0, 0
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			a, b := before.image.NRGBAAt(x, y), after.image.NRGBAAt(x, y)
			if a.A == 0 && b.A == 0 {
				continue
			}
			visible++
			if a != b {
				count++
			}
		}
	}
	if composite {
		visible = region.Dx() * region.Dy()
	}
	if visible == 0 {
		return 0
	}
	return 100 * float64(count) / float64(visible)
}
