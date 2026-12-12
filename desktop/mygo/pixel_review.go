package main

import (
	"context"
	"fmt"
	"image"
	"strconv"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type animationReview struct {
	mode, part, joint, anchor, minVisible, tolerance string
	track, metric, limit, firstFrame, lastFrame      string
	includeCuts                                      bool
	hideDifference                                   bool
	before, after                                    int
	picking                                          bool
	step, reference                                  int
	first, sample                                    image.Point
	rect                                             image.Rectangle
	doc                                              ui.Rect
	scale                                            float32
	report                                           *pilot.PixelReviewResult
}

func newAnimationReview(layers []string) *animationReview {
	r := &animationReview{mode: "固定轮廓", anchor: "（固定画布）", minVisible: "1", tolerance: "12",
		track: "整幅画面", metric: "画面变化", limit: "15"}
	if len(layers) > 0 {
		r.part = layers[0]
		r.joint = layers[len(layers)-1]
	}
	return r
}

func (r *animationReview) pick(ev ui.PointerEvent, frame int) bool {
	if ev.Kind != ui.PointerPress || ev.Button != 0 || r.scale <= 0 {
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
	if r.mode == "图层连接" || r.mode == "分镜连续性" || r.reference != frame+1 {
		return
	}
	box := r.rect
	if r.step == 1 {
		box = image.Rectangle{Min: r.first, Max: r.first.Add(image.Pt(1, 1))}
	}
	if !box.Empty() {
		p.StrokeDashed(ui.Rect{X: doc.X + float32(box.Min.X)*scale, Y: doc.Y + float32(box.Min.Y)*scale, W: float32(box.Dx()) * scale, H: float32(box.Dy()) * scale}, style.Hex("#ffe4a1"), 0, 2)
	}
}

func (s *studio) animationReviewPanel(v *studioAnimation, disabled bool) {
	r := v.review
	s.button("close-review", "返回动画", false).Disabled(disabled).OnClick(func() {
		defer s.refresh()
		v.review = nil
		s.message = ""
		return
	})
	modes := []string{"固定轮廓", "仅比较面积", "图层连接", "分镜连续性"}
	previous := r.mode
	s.selectControl(&r.mode, modes, "检查方式", disabled, func() {
		if previous != r.mode {
			r.report = nil
			r.before, r.after = 0, 0
			if r.picking {
				r.rect = image.Rectangle{}
				r.step = 0
			}
			r.picking = false
		}
	}).Style(style.Width(style.Percent(100)))

	contact := r.mode == modes[2]
	continuity := r.mode == modes[3]
	if continuity {
		r.continuityControls(s, v.animation.Layers, disabled)
	} else if contact {
		caption("活动部件 / 与它交叠的图层")
		s.selectControl(&r.part, v.animation.Layers, "活动部件", disabled).Style(style.Width(style.Percent(100)))
		s.selectControl(&r.joint, v.animation.Layers, "连接图层", disabled).Style(style.Width(style.Percent(100)))
		caption("活动部件最少露出格数")
		s.textField("review-visible", &r.minVisible, "可见格数").Style(style.Width(style.Percent(100))).Disabled(disabled)
	} else {
		s.button("review-pick", "在当前帧框选并取色", false).Disabled(disabled).OnClick(func() {
			defer s.refresh()
			v.pause()
			r.step = 0
			r.rect = image.Rectangle{}
			r.reference = v.frame + 1
			r.picking = true
			r.report = nil
		})
		if r.picking {
			caption([]string{"点击选区的一个角", "点击对角（包含该格）", "点击框内要跟踪的颜色"}[r.step])
		} else if !r.rect.Empty() {
			caption(fmt.Sprintf("参照第 %d 帧 · %d × %d 格", r.reference, r.rect.Dx(), r.rect.Dy()))
		}
		caption("随哪个图层的边界平移")
		choices := append([]string{"（固定画布）"}, v.animation.Layers...)
		s.selectControl(&r.anchor, choices, "对齐层", disabled).Style(style.Width(style.Percent(100)))
		caption("取色容差（每个 RGB 通道 0–255）")
		s.textField("review-tolerance", &r.tolerance, "取色容差").Style(style.Width(style.Percent(100))).Disabled(disabled)
	}
	label := "检查全部原稿帧"
	if continuity {
		label = "检查连续性"
	}
	s.button("run-pixel-review", label, true).Disabled(disabled || !continuity && !contact && (r.rect.Empty() || r.picking)).OnClick(func() {
		defer s.refresh()
		v.pause()
		s.message = ""
		r.report = nil
		r.before, r.after = 0, 0
		rule := pilot.PixelReviewRule{Reference: r.reference, Rect: []int{r.rect.Min.X, r.rect.Min.Y, r.rect.Max.X, r.rect.Max.Y}, Sample: []int{r.sample.X, r.sample.Y}}
		var err error
		if continuity {
			rule, err = r.continuityRule(len(v.animation.Frames))
		} else if contact {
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
			if continuity {
				s.message = err.Error()
			} else {
				s.message = "请输入整数。"
			}
		} else if s.window == nil {
			out, err := v.animation.ReviewPixels(context.Background(), rule)
			if err != nil {
				s.message = err.Error()
			} else {
				r.report = &out
			}
		} else {
			ctx := s.startRasterOperation()
			go func() {
				out, err := v.animation.ReviewPixels(ctx, rule)
				s.window.Update(func() {
					defer s.refresh()
					if s.finishRasterOperation(err) && s.animation == v && v.review == r {
						r.report = &out
					}
				})
			}()
		}
	})
	if s.message != "" {
		caption(s.message).Style(style.Wrap(true))
	}
	if r.report == nil {
		return
	}
	caption(fmt.Sprintf("上次检查 %d 帧，%d 帧需复核", r.report.Frames, len(r.report.Issues)))
	if r.report.SkippedCuts > 0 {
		caption(fmt.Sprintf("按镜头检查 · 分镜交界 %d 处", r.report.SkippedCuts))
	}
	if continuity && r.before > 0 {
		s.checkbox("continuity-original", &r.hideDifference, "查看原画").Disabled(disabled)
	}
	s.scroll("review-issues").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Gap(4), style.Align(style.Stretch)).Children(func() {
			for _, item := range r.report.Issues {
				label := fmt.Sprintf("查看第 %d 帧", item.Frame)
				if item.Before > 0 {
					label = fmt.Sprintf("%s · 第 %d 帧", pixelTimecode(item.TimeMS), item.Frame)
				}
				s.button(fmt.Sprintf("review-frame-%d", item.Frame), label, v.frame == item.Frame-1).Disabled(disabled).OnClick(func() {
					defer s.refresh()
					v.gotoSourceFrame(item.Frame - 1)
					r.before, r.after = item.Before, item.Frame
				})
				caption(item.Reason).Style(style.Wrap(true))
			}
		})
	})
}

func (r *animationReview) continuityControls(s *studio, layers []string, disabled bool) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
		s.selectControl(&r.track, append([]string{"整幅画面"}, layers...), "跟踪对象", disabled).Style(style.Width(style.Percent(100)))
		metrics := []string{"画面变化"}
		if r.track != "整幅画面" {
			metrics = append(metrics, "相邻帧跳位", "起始落点漂移", "图层尺寸变化")
		} else if r.metric != "画面变化" {
			r.metric, r.limit = "画面变化", "15"
		}
		last := r.metric
		s.selectControl(&r.metric, metrics, "连续性指标", disabled, func() {
			if r.metric != last {
				r.limit = map[string]string{"画面变化": "15", "相邻帧跳位": "8", "起始落点漂移": "0", "图层尺寸变化": "20"}[r.metric]
			}
		}).Style(style.Width(style.Percent(100)))

		unit := "%"
		if r.metric == "相邻帧跳位" || r.metric == "起始落点漂移" {
			unit = "格"
		}
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			caption("阈值 " + unit)
			s.textField("continuity-limit", &r.limit, "阈值").Style(style.Width(48)).Style(style.Height(32)).Disabled(disabled)
			s.checkbox("continuity-cuts", &r.includeCuts, "检查分镜交界").Style(style.Width(123)).Disabled(disabled)
		})
		caption("原稿起止帧（可留空）")
		ui.Row().Style(style.Gap(6)).Children(func() {
			s.textField("continuity-first", &r.firstFrame, "起始帧").Style(style.Grow(1), style.MinWidth(0), style.Height(32)).Disabled(disabled)
			s.textField("continuity-last", &r.lastFrame, "结束帧").Style(style.Grow(1), style.MinWidth(0), style.Height(32)).Disabled(disabled)
		})
	})
}

func (r *animationReview) continuityRule(frames int) (pilot.PixelReviewRule, error) {
	limit, err := strconv.ParseFloat(r.limit, 64)
	if err != nil {
		return pilot.PixelReviewRule{}, fmt.Errorf("请填写有效的允许变化量")
	}
	metric := map[string]string{"画面变化": "change", "相邻帧跳位": "step", "起始落点漂移": "drift", "图层尺寸变化": "size"}[r.metric]
	rule := pilot.PixelReviewRule{Mode: "continuity", Metric: metric, Limit: &limit, IncludeCuts: r.includeCuts, FrameRange: []int{1, frames}}
	if r.track != "整幅画面" {
		rule.Part = r.track
	}
	for i, field := range []string{r.firstFrame, r.lastFrame} {
		if field != "" {
			rule.FrameRange[i], err = strconv.Atoi(field)
			if err != nil {
				return rule, fmt.Errorf("原稿起止帧须为整数")
			}
		}
	}
	return rule, nil
}
