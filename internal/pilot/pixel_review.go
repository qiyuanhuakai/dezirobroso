package pilot

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"slices"
)

// Rect contains exclusive right/bottom edges. Reference is one-based.
type PixelReviewRule struct {
	Mode        string   `json:"mode"`
	Reference   int      `json:"reference,omitempty"`
	Rect        []int    `json:"rect,omitempty"`
	Sample      []int    `json:"sample,omitempty"`
	Tolerance   int      `json:"tolerance,omitempty"`
	Anchor      string   `json:"anchor,omitempty"`
	Part        string   `json:"part,omitempty"`
	Joint       string   `json:"joint,omitempty"`
	MinVisible  int      `json:"min_visible,omitempty"`
	Metric      string   `json:"metric,omitempty"`
	Limit       *float64 `json:"limit,omitempty"`
	FrameRange  []int    `json:"frame_range,omitempty"`
	IncludeCuts bool     `json:"include_cuts,omitempty"`
}

type PixelReviewIssue struct {
	Frame  int    `json:"frame"`
	Reason string `json:"reason"`
	Before int    `json:"before,omitempty"`
	TimeMS int64  `json:"time_ms,omitempty"`
}

type PixelReviewResult struct {
	Frames      int                `json:"frames"`
	Issues      []PixelReviewIssue `json:"issues"`
	SkippedCuts int                `json:"skipped_cuts,omitempty"`
}

func (p *PixelAnimation) reviewLayer(name string) (int, error) {
	index := slices.Index(p.Layers, name)
	if index < 0 || slices.Contains(p.Layers[index+1:], name) {
		return 0, fmt.Errorf("图层 %q 缺失或重名", name)
	}
	return index, nil
}

// Shape masks use the fully composited, native-resolution frame. Keep both
// area and the longest continuous vertical run so a wider or split shoulder
// is visible in the report even when the total pixel count stays the same.
func reviewMask(img *image.NRGBA, box image.Rectangle, sample color.NRGBA, tolerance int) ([]bool, int, int) {
	mask := make([]bool, 0, box.Dx()*box.Dy())
	area, thick := 0, 0
	for x := box.Min.X; x < box.Max.X; x++ {
		run := 0
		for y := box.Min.Y; y < box.Max.Y; y++ {
			c := img.NRGBAAt(x, y)
			match := c.A != 0 && c.A == sample.A &&
				max(c.R, sample.R)-min(c.R, sample.R) <= uint8(tolerance) &&
				max(c.G, sample.G)-min(c.G, sample.G) <= uint8(tolerance) &&
				max(c.B, sample.B)-min(c.B, sample.B) <= uint8(tolerance)
			mask = append(mask, match)
			if match {
				area++
				run++
				thick = max(thick, run)
			} else {
				run = 0
			}
		}
	}
	return mask, area, thick
}

func (p *PixelAnimation) ReviewPixels(ctx context.Context, rule PixelReviewRule) (PixelReviewResult, error) {
	result := PixelReviewResult{Frames: len(p.Frames), Issues: []PixelReviewIssue{}}
	issue := func(i int, reason string) {
		result.Issues = append(result.Issues, PixelReviewIssue{Frame: i + 1, Reason: reason})
	}
	if rule.Mode == "continuity" {
		return p.reviewContinuity(ctx, rule)
	}
	if rule.Mode == "contact" {
		part, err := p.reviewLayer(rule.Part)
		if err != nil {
			return result, err
		}
		joint, err := p.reviewLayer(rule.Joint)
		if err != nil {
			return result, err
		}
		if part == joint || rule.MinVisible < 1 {
			return result, fmt.Errorf("请选择两个不同的图层，并设置正数可见格数")
		}
		rules := []pixelContact{{Part: rule.Part, Joint: rule.Joint, MinVisible: rule.MinVisible}}
		for i := range p.Frames {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			order, cels, err := p.editableFrameCels(i)
			if err != nil {
				return result, err
			}
			indices := map[string]int{}
			stacked := make([]*image.NRGBA, len(order))
			for slot, layer := range order {
				stacked[slot] = cels[layer]
				indices[p.Layers[layer]] = slot
			}
			if err := checkPixelContacts(rules, indices, stacked); err != nil {
				issue(i, err.Error())
			}
		}
		return result, nil
	}
	if rule.Mode != "contour" && rule.Mode != "area" {
		return result, fmt.Errorf("检查方式须为 contact、contour、area 或 continuity")
	}
	if rule.Reference < 1 || rule.Reference > len(p.Frames) || len(rule.Rect) != 4 || len(rule.Sample) != 2 || rule.Tolerance < 0 || rule.Tolerance > 255 {
		return result, fmt.Errorf("请检查参照帧、像素选区、取色点和色差（0–255）")
	}
	box := image.Rectangle{Min: image.Pt(rule.Rect[0], rule.Rect[1]), Max: image.Pt(rule.Rect[2], rule.Rect[3])}
	bounds := image.Rectangle{Max: p.Size}
	pos := image.Pt(rule.Sample[0], rule.Sample[1])
	if box.Empty() || !box.In(bounds) || !pos.In(box) {
		return result, fmt.Errorf("取色点须位于画布内的有效选区")
	}
	ref := p.FrameImage(rule.Reference - 1)
	sample := ref.NRGBAAt(pos.X, pos.Y)
	if sample.A == 0 {
		return result, fmt.Errorf("请在参照帧上选择有颜色的像素")
	}
	baseline, restArea, restThick := reviewMask(ref, box, sample, rule.Tolerance)
	anchor := -1
	var origin image.Rectangle
	if rule.Anchor != "" {
		var err error
		anchor, err = p.reviewLayer(rule.Anchor)
		if err != nil {
			return result, err
		}
		_, cels, err := p.editableFrameCels(rule.Reference - 1)
		if err != nil {
			return result, err
		}
		if cels[anchor] == nil {
			return result, fmt.Errorf("参照帧对齐层为空")
		}
		origin = alphaBounds(cels[anchor])
		if origin.Empty() {
			return result, fmt.Errorf("参照帧对齐层为空")
		}
	}
	for i := range p.Frames {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		region := box
		if anchor >= 0 {
			_, cels, err := p.editableFrameCels(i)
			if err != nil {
				return result, err
			}
			if cels[anchor] == nil {
				issue(i, "对齐层缺失")
				continue
			}
			b := alphaBounds(cels[anchor])
			if b.Empty() || b.Size() != origin.Size() {
				issue(i, "对齐层边界改变，无法按平移比较")
				continue
			}
			region = box.Add(b.Min.Sub(origin.Min))
			if !region.In(bounds) {
				issue(i, "对齐后的选区超出画布")
				continue
			}
		}
		mask, area, thick := reviewMask(p.FrameImage(i), region, sample, rule.Tolerance)
		if area != restArea || rule.Mode == "contour" && !slices.Equal(mask, baseline) {
			issue(i, fmt.Sprintf("色区变化，面积 %d → %d 格，最大纵向厚度 %d → %d 格", restArea, area, restThick, thick))
		}
	}
	return result, nil
}
