package main

import (
	"fmt"
	"image"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/ui"
)

type editReferenceImpact struct {
	source               *image.NRGBA
	crop                 image.Rectangle
	review               pilot.ReferenceEditReview
	images, storedImages [3]*image.NRGBA
}

type localReferenceReview struct {
	crop              image.Rectangle
	composite, stored [4]*ui.Bitmap
}

func newLocalReferenceReview(ref *editReferenceImpact, before, after *ui.Bitmap) *localReferenceReview {
	local := &localReferenceReview{crop: ref.crop, composite: [4]*ui.Bitmap{
		ui.NewBitmap(ref.images[0]), before, after, ui.NewBitmap(ref.review.CompositeOverlay),
	}}
	local.stored = local.composite
	for i, pixels := range ref.storedImages {
		if pixels != ref.images[i] {
			local.stored[i] = ui.NewBitmap(pixels)
		}
	}
	local.stored[3] = ui.NewBitmap(ref.review.StoredRGBOverlay)
	return local
}

func (s *studio) activeReferenceImpact(edit *studioEdit) *pilot.ReferenceEditImpact {
	if edit.candidate == nil || edit.candidate.reference == nil {
		return nil
	}
	result := edit.candidate.reference
	ref := s.activeReference()
	if ref == nil || ref.pixels != result.source {
		return nil
	}
	if ref.ignoreAlpha {
		return &result.review.StoredRGB
	}
	return &result.review.Composite
}

func (s *studio) localReferenceCanvas(c *ui.Context, review *localReferenceReview) {
	bitmaps := review.composite
	if s.reference.ignoreAlpha {
		bitmaps = review.stored
	}
	labels := [4]string{"原图局部", "修改前局部", "候选局部", "误差变化"}
	bounds := image.Rectangle{Max: review.crop.Size()}
	ui.Column(c).Grow(1).MinHeight(0).WidthPercent(100).Padding(12, 12).Gap(9).Children(func() {
		for start := 0; start < len(labels); start += 2 {
			ui.Row(c).Grow(1).MinHeight(0).WidthPercent(100).Gap(9).AlignItems(ui.Stretch).Children(func() {
				for i := start; i < start+2; i++ {
					label, bitmap, isDiff := labels[i], bitmaps[i], i == 3
					ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Radius(7).Background(c.Theme().Surface).Padding(6, 8).Children(func() {
						caption(c, label)
						ui.Box(c.Key("local-preview-" + label)).Label(label + "图像").Grow(1).MinHeight(0).WidthPercent(100).
							Draw(func(p *ui.Painter, r ui.Rect) {
								doc, scale := documentRect(r, bounds, 1, ui.Point{})
								if scale <= 0 {
									return
								}
								p.Fill(doc, ui.Hex("#a18b92"), 0)
								if isDiff {
									p.Image(bitmaps[2], doc, ui.FillBox)
									p.Fill(doc, ui.RGBA(24, 26, 32, .58), 0)
								}
								p.Image(bitmap, doc, ui.FillBox)
							})
					})
				}
			})
		}
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "青色 · 更接近原图").FontSize(12).TextColor(feedbackInk(c, "#096962", "#31dbca"))
			ui.Text(c, "红色 · 更偏离原图").FontSize(12).TextColor(feedbackInk(c, "#ac254b", "#ff537b"))
			ui.Spacer(c)
			caption(c, fmt.Sprintf("%d × %d px", bounds.Dx(), bounds.Dy()))
		})
	})
}

func (s *studio) referenceImpactPanel(c *ui.Context, edit *studioEdit) {
	impact := s.activeReferenceImpact(edit)
	if impact == nil {
		return
	}
	before, after := impact.MeanErrors()
	mode := "同底色合成"
	if s.reference.ignoreAlpha {
		mode = "忽略透明度"
	}
	caption(c, "参考图 · "+s.reference.name).Wrap()
	property(c, "改动处平均色差", fmt.Sprintf("%.3f → %.3f", before, after))
	caption(c, fmt.Sprintf("%s · %d 个像素\n更接近 %d · 更偏离 %d · 持平 %d",
		mode, edit.candidate.diff.Changed, impact.Lower, impact.Higher, impact.Equal)).Wrap()
	if impact.Higher == 0 {
		return
	}
	if button(c, "locate-higher-error", "定位误差升高区域", false).Clicked() {
		edit.referenceFocus, edit.showDiff = true, true
		edit.showLocal = false
		s.focusHotspot(impact.HigherBounds)
	}
}

func (s *studio) drawReferenceImpact(p *ui.Painter, doc ui.Rect, scale float32, edit *studioEdit) {
	if !edit.referenceFocus || !edit.showDiff {
		return
	}
	impact := s.activeReferenceImpact(edit)
	if impact == nil || impact.Higher == 0 {
		return
	}
	area := impact.HigherBounds
	p.StrokeDashed(ui.Rect{X: doc.X + float32(area.Min.X)*scale, Y: doc.Y + float32(area.Min.Y)*scale,
		W: float32(area.Dx()) * scale, H: float32(area.Dy()) * scale}, ui.Hex("#ff879b"), 0, 2)
}
