package main

import (
	"fmt"
	"image"
	"math"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type swatchViewKey struct {
	draft     *image.NRGBA
	point     image.Point
	radius    int
	tolerance uint8
	storedRGB bool
}

type referenceSwatchView struct {
	sampling, picked    bool
	point               image.Point
	radius, tolerance   float64
	key                 swatchViewKey
	area                image.Rectangle
	result              pilot.ReferenceSwatch
	overlay, opaqueCrop *ui.Bitmap
}

func (s *studio) canInspectSwatch(ref *studioReference) bool {
	if ref == nil || s.busy || s.opening || s.referenceLoading || s.pickArmed || s.pickPending ||
		s.restore != nil || s.export != nil || s.frame.request != s.request {
		return false
	}
	return s.edit == nil || (s.edit.candidate != nil && !s.edit.pending && !s.edit.conflicted)
}

func (s *studio) activeSwatch() *referenceSwatchView {
	ref := s.activeReference()
	if !s.canInspectSwatch(ref) || (s.edit != nil && (s.edit.showDiff || s.edit.showLocal)) {
		return nil
	}
	return ref.swatch
}

func (s *studio) swatchControl() {
	ref := s.activeReference()
	if ref == nil {
		return
	}
	active := s.activeSwatch() != nil
	s.button("compare-swatch", "色样对照", active).Disabled(!s.canInspectSwatch(ref)).OnClick(func() {
		defer s.refresh()
		if active {
			ref.swatch = nil
			return
		}
		ref.swatch = &referenceSwatchView{sampling: true, radius: 12, tolerance: 14}
		if s.edit != nil {
			s.edit.showDiff, s.edit.showLocal = false, false
		}
	})

}

func (s *studio) swatchInput(probe *referenceSwatchView, canvas ui.Rect, ev ui.PointerEvent) bool {
	if !probe.sampling || s.activeSwatch() != probe || ev.Kind != ui.PointerPress || ev.Button != 0 {
		return false
	}
	if point, ok := canvasPixel(canvas, s.reference.pixels.Bounds(), s.zoom, s.pan, ev.X, ev.Y); ok {
		probe.point, probe.picked, probe.sampling = point, true, false
	}
	return true
}

func (swatch *referenceSwatchView) measure(ref *studioReference, draft *image.NRGBA) {
	key := swatchViewKey{draft, swatch.point, int(math.Round(swatch.radius)), uint8(math.Round(swatch.tolerance)), ref.ignoreAlpha}
	if !swatch.picked || swatch.key == key {
		return
	}
	x, y, radius := key.point.X, key.point.Y, key.radius
	area := image.Rect(x-radius, y-radius, x+radius+1, y+radius+1).Intersect(ref.pixels.Bounds())
	result, err := pilot.CompareReferenceSwatch(ref.pixels, draft, area, key.point, key.tolerance, key.storedRGB)
	if err != nil {
		swatch.picked, swatch.overlay, swatch.opaqueCrop = false, nil, nil
		return
	}
	swatch.key, swatch.area, swatch.result = key, area, result
	swatch.overlay, swatch.opaqueCrop = ui.NewBitmap(result.Overlay).Pixelated(), nil
	if key.storedRGB {
		swatch.opaqueCrop = ui.NewBitmap(opaquePixels(draft.SubImage(area).(*image.NRGBA)))
	}
}

func (s *studio) swatchInspector(swatch *referenceSwatchView) {
	ui.Text("色样对照").Style(style.FontSize(17), style.FontWeight(style.Bold))
	label := "在原图取色"
	if swatch.sampling {
		label = "取消取色"
		caption("点击原图上的颜色。").Style(style.Wrap(true))
	}
	s.button("sample-swatch", label, swatch.sampling).OnClick(func() { defer s.refresh(); swatch.sampling = !swatch.sampling })
	if swatch.sampling {
		ui.Shortcut(0, ui.KeyEscape, func() { swatch.sampling = false; s.refresh() })
	}

	if swatch.picked && !swatch.sampling {
		result := swatch.result
		property("原图色样", fmt.Sprintf("#%02X%02X%02X", result.RGB.R, result.RGB.G, result.RGB.B))
		property("取样坐标", fmt.Sprintf("%d, %d", swatch.point.X, swatch.point.Y))
		s.liveCaption(func() string { return fmt.Sprintf("每通道容差 %d", int(math.Round(swatch.tolerance))) }).Style(style.Wrap(true))
		s.slider("swatch-tolerance", &swatch.tolerance, 0, 255, "色样容差").Style(style.Width(style.Percent(100)))
		s.liveCaption(func() string { return fmt.Sprintf("检查半径 %d px", int(math.Round(swatch.radius))) }).Style(style.Wrap(true))
		s.slider("swatch-radius", &swatch.radius, 2, 96, "检查半径").Style(style.Width(style.Percent(100)))
		property("颜色重合", fmt.Sprintf("%d / %d 像素", result.Shared,
			result.ReferenceMatches+result.DraftMatches-result.Shared))
		ui.Textf("缺少 %d 像素", result.ReferenceMatches-result.Shared).Style(style.FontSize(12), style.TextColor(s.feedbackInk("#096962", "#31dbca")))
		ui.Textf("多出 %d 像素", result.DraftMatches-result.Shared).Style(style.FontSize(12), style.TextColor(s.feedbackInk("#ac254b", "#ff537b")))
		s.button("locate-swatch", "放大查看色样区域", false).OnClick(func() {
			defer s.refresh()
			s.focusHotspot(swatch.area)
		})
	}
	s.button("close-swatch", "关闭色样对照", false).OnClick(func() {
		defer s.refresh()
		s.reference.swatch = nil
	})
}

func (swatch *referenceSwatchView) draw(p *ui.Painter, ref *studioReference, doc ui.Rect, scale float32, draft *ui.Bitmap) {
	p.Fill(doc, style.Hex("#a18b92"), 0)
	if swatch.sampling {
		bitmap := ref.normal
		if ref.ignoreAlpha {
			bitmap = ref.opaque
		}
		p.Image(bitmap, doc, ui.FillBox)
		return
	}
	p.Image(draft, doc, ui.FillBox)
	if !swatch.picked || swatch.overlay == nil {
		return
	}
	area := swatch.area.Sub(ref.pixels.Bounds().Min)
	local := ui.Rect{X: doc.X + float32(area.Min.X)*scale, Y: doc.Y + float32(area.Min.Y)*scale,
		W: float32(area.Dx()) * scale, H: float32(area.Dy()) * scale}
	if swatch.opaqueCrop != nil {
		p.Image(swatch.opaqueCrop, local, ui.FillBox)
	}
	p.Image(swatch.overlay, local, ui.FillBox)
	p.StrokeDashed(local, p.Theme().Accent, 0, 1)
}
