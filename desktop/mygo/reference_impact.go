package main

import (
	"fmt"
	"image"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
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

func (s *studio) localReferenceCanvas(review *localReferenceReview) {
	bitmaps := review.composite
	if s.reference.ignoreAlpha {
		bitmaps = review.stored
	}
	labels := [4]string{"原图局部", "修改前局部", "候选局部", "误差变化"}
	bounds := image.Rectangle{Max: review.crop.Size()}
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)), style.Padding(12, 12), style.Gap(9)).Children(func() {
		for start := 0; start < len(labels); start += 2 {
			ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)), style.Gap(9), style.Align(style.Stretch)).Children(func() {
				for i := start; i < start+2; i++ {
					label, bitmap, isDiff := labels[i], bitmaps[i], i == 3
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Radius(7), style.Background(style.Palette.Surface), style.Padding(6, 8)).Children(func() {
						caption(label)
						ui.Box().Key("local-preview-"+label).Label(label+"图像").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).
							Draw(func(p *ui.Painter, r ui.Rect) {
								doc, scale := documentRect(r, bounds, 1, ui.Point{})
								if scale <= 0 {
									return
								}
								p.Fill(doc, style.Hex("#a18b92"), 0)
								if isDiff {
									p.Image(bitmaps[2], doc, ui.FillBox)
									p.Fill(doc, style.RGBA(24, 26, 32, .58), 0)
								}
								p.Image(bitmap, doc, ui.FillBox)
							})
					})
				}
			})
		}
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text("青色 · 更接近原图").Style(style.FontSize(12), style.TextColor(s.feedbackInk("#096962", "#31dbca")))
			ui.Text("红色 · 更偏离原图").Style(style.FontSize(12), style.TextColor(s.feedbackInk("#ac254b", "#ff537b")))
			ui.Spacer()
			caption(fmt.Sprintf("%d × %d px", bounds.Dx(), bounds.Dy()))
		})
	})
}

func (s *studio) referenceImpactPanel(edit *studioEdit) {
	impact := s.activeReferenceImpact(edit)
	if impact == nil {
		return
	}
	before, after := impact.MeanErrors()
	mode := "同底色合成"
	if s.reference.ignoreAlpha {
		mode = "忽略透明度"
	}
	caption("参考图 · " + s.reference.name).Style(style.Wrap(true))
	property("改动处平均色差", fmt.Sprintf("%.3f → %.3f", before, after))
	caption(fmt.Sprintf("%s · %d 个像素\n更接近 %d · 更偏离 %d · 持平 %d",
		mode, edit.candidate.diff.Changed, impact.Lower, impact.Higher, impact.Equal)).Style(style.Wrap(true))
	if impact.Higher == 0 {
		return
	}
	s.button("locate-higher-error", "定位误差升高区域", false).OnClick(func() {
		defer s.refresh()
		edit.referenceFocus, edit.showDiff = true, true
		edit.showLocal = false
		s.focusHotspot(impact.HigherBounds)
	})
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
		W: float32(area.Dx()) * scale, H: float32(area.Dy()) * scale}, style.Hex("#ff879b"), 0, 2)
}
