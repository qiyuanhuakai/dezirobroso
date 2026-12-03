package main

import (
	"fmt"
	"image"
	"slices"
	"strconv"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/ui"
)

type animationReview struct {
	mode, part, joint, anchor, minVisible, tolerance string
	picking                                          bool
	step, reference                                  int
	first, sample                                    image.Point
	rect                                             image.Rectangle
	doc                                              ui.Rect
	scale                                            float32
	report                                           *pilot.PixelReviewResult
}

func newAnimationReview(layers []string) *animationReview {
	r := &animationReview{mode: "固定轮廓", anchor: "（固定画布）", minVisible: "1", tolerance: "12"}
	if len(layers) > 0 {
		r.part = layers[0]
		r.joint = layers[len(layers)-1]
	}
	return r
}

func (r *animationReview) pick(ev ui.InputEvent, frame int) bool {
	if ev.Kind != ui.InputPointerDown || ev.Button != 0 || r.scale <= 0 {
		return false
	}
	dx, dy := ev.X-r.doc.X, ev.Y-r.doc.Y
	if dx < 0 || dy < 0 || dx >= r.doc.W || dy >= r.doc.H {
		return false
	}
	pt := image.Pt(int(dx/r.scale), int(dy/r.scale))
	if r.reference != frame+1 {
		r.step = 0
		r.reference = frame + 1
	}
	switch r.step {
	case 0:
		r.first = pt
		r.rect = image.Rectangle{}
		r.step = 1
	case 1:
		r.rect = image.Rect(r.first.X, r.first.Y, pt.X, pt.Y)
		r.rect.Max = r.rect.Max.Add(image.Pt(1, 1))
		r.step = 2
	case 2:
		if pt.In(r.rect) {
			r.sample = pt
			r.picking = false
		}
	}
	return true
}

func (r *animationReview) draw(p *ui.Painter, doc ui.Rect, scale float32, frame int) {
	r.doc, r.scale = doc, scale
	if r.mode == "图层连接" || r.reference != frame+1 {
		return
	}
	box := r.rect
	if r.step == 1 {
		box = image.Rectangle{Min: r.first, Max: r.first.Add(image.Pt(1, 1))}
	}
	if !box.Empty() {
		p.StrokeDashed(ui.Rect{X: doc.X + float32(box.Min.X)*scale, Y: doc.Y + float32(box.Min.Y)*scale, W: float32(box.Dx()) * scale, H: float32(box.Dy()) * scale}, ui.Hex("#ffe4a1"), 0, 2)
	}
}

func (s *studio) animationReviewPanel(c *ui.Context, v *studioAnimation, disabled bool) {
	r := v.review
	if button(c, "close-review", "返回动画", false).Disabled(disabled).Clicked() {
		v.review = nil
		s.message = ""
		return
	}
	modes := []string{"固定轮廓", "仅比较面积", "图层连接"}
	previous := r.mode
	ui.Select(c.Key("review-mode"), &r.mode, modes).WidthPercent(100).Label("检查方式").Disabled(disabled)
	if previous != r.mode {
		r.report = nil
		if r.picking {
			r.rect = image.Rectangle{}
			r.step = 0
		}
		r.picking = false
	}
	contact := r.mode == modes[2]
	if contact {
		caption(c, "活动部件 / 与它交叠的图层")
		ui.Select(c.Key("review-part"), &r.part, v.animation.Layers).WidthPercent(100).Label("活动部件").Disabled(disabled)
		ui.Select(c.Key("review-joint"), &r.joint, v.animation.Layers).WidthPercent(100).Label("连接图层").Disabled(disabled)
		caption(c, "活动部件最少露出格数")
		ui.TextInput(c.Key("review-visible"), &r.minVisible).Label("可见格数").WidthPercent(100).Disabled(disabled)
	} else {
		if button(c, "review-pick", "在当前帧框选并取色", false).Disabled(disabled).Clicked() {
			v.pause()
			r.step = 0
			r.rect = image.Rectangle{}
			r.reference = v.frame + 1
			r.picking = true
			r.report = nil
		}
		if r.picking {
			caption(c, []string{"点击选区的一个角", "点击对角（包含该格）", "点击框内要跟踪的颜色"}[r.step])
		} else if !r.rect.Empty() {
			caption(c, fmt.Sprintf("参照第 %d 帧 · %d × %d 格", r.reference, r.rect.Dx(), r.rect.Dy()))
		}
		caption(c, "随哪个图层的边界平移")
		choices := append([]string{"（固定画布）"}, v.animation.Layers...)
		ui.Select(c.Key("review-anchor"), &r.anchor, choices).WidthPercent(100).Label("对齐层").Disabled(disabled)
		caption(c, "取色容差（每个 RGB 通道 0–255）")
		ui.TextInput(c.Key("review-tolerance"), &r.tolerance).Label("取色容差").WidthPercent(100).Disabled(disabled)
	}
	if button(c, "run-pixel-review", "检查全部原稿帧", true).Disabled(disabled || !contact && (r.rect.Empty() || r.picking)).Clicked() {
		v.pause()
		s.message = ""
		r.report = nil
		rule := pilot.PixelReviewRule{Reference: r.reference, Rect: []int{r.rect.Min.X, r.rect.Min.Y, r.rect.Max.X, r.rect.Max.Y}, Sample: []int{r.sample.X, r.sample.Y}}
		var err error
		if contact {
			rule.Mode = "contact"
			rule.Part = r.part
			rule.Joint = r.joint
			rule.MinVisible, err = strconv.Atoi(r.minVisible)
		} else {
			rule.Mode = "contour"
			if r.mode == modes[1] {
				rule.Mode = "area"
			}
			if r.anchor != "（固定画布）" {
				rule.Anchor = r.anchor
			}
			rule.Tolerance, err = strconv.Atoi(r.tolerance)
		}
		if err != nil {
			s.message = "请输入整数。"
		} else {
			ctx := s.startRasterOperation()
			go func() {
				out, err := v.animation.ReviewPixels(ctx, rule)
				s.window.Update(func() {
					if s.finishRasterOperation(err) && s.animation == v && v.review == r {
						r.report = &out
					}
				})
			}()
		}
	}
	if s.message != "" {
		caption(c, s.message).Wrap()
	}
	if r.report == nil {
		return
	}
	caption(c, fmt.Sprintf("上次检查 %d 帧，%d 帧需复核", r.report.Frames, len(r.report.Issues)))
	ui.Scroll(c.Key("review-issues")).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
		ui.Column(c).Gap(4).AlignItems(ui.Stretch).Children(func() {
			for _, item := range r.report.Issues {
				if button(c, fmt.Sprintf("review-frame-%d", item.Frame), fmt.Sprintf("查看第 %d 帧", item.Frame), v.frame == item.Frame-1).Disabled(disabled).Clicked() {
					frame := item.Frame - 1
					if !slices.Contains(v.order, frame) {
						for i, a := range v.animation.Actions {
							if a.From <= frame && frame <= a.To {
								v.selectAction(i)
								break
							}
						}
					}
					if slot := slices.Index(v.order, frame); slot >= 0 {
						v.selectSlot(slot)
					}
				}
				caption(c, item.Reason).Wrap()
			}
		})
	})
}
