package main

import (
	"image"
	"math"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type regionSelection struct {
	area     image.Rectangle
	outside  pilot.PixelDiff
	choosing bool
	drag     *regionDrag
}

type regionDrag struct {
	anchor image.Point
	area   image.Rectangle
	doc    ui.Rect
	scale  float32
}

func (s *studio) regionTools(edit *studioEdit) {
	region := &edit.region
	label := "框选允许区"
	if region.choosing {
		label = "退出框选"
	} else if !region.area.Empty() {
		label = "重画允许区"
	}
	s.button("pick-region", label, region.choosing).Disabled(edit.pending || edit.conflicted || edit.choosingScaleOrigin()).OnClick(func() {
		defer s.refresh()
		region.choosing = !region.choosing
		region.drag = nil
	})
	if region.choosing {
		ui.Shortcut(0, ui.KeyEscape, func() { region.choosing, region.drag = false, nil; s.refresh() })
	}
	if !region.area.Empty() {
		s.button("clear-region", "清除范围", false).
			Disabled(edit.pending || edit.conflicted || region.choosing || edit.choosingScaleOrigin()).OnClick(func() {
			defer s.refresh()
			*region = regionSelection{}
			edit.message = ""
		})
	}
}

func (s *studio) regionInput(edit *studioEdit, canvas ui.Rect, ev ui.PointerEvent) bool {
	region := &edit.region
	if s.edit != edit || !region.choosing || edit.pending || edit.conflicted {
		return false
	}
	handled := region.handleInput(canvas, edit.base.image.Bounds(), s.zoom, s.pan, ev)
	if handled && !region.choosing {
		edit.message = ""
	}
	return handled
}

func (region *regionSelection) handleInput(canvas ui.Rect, bounds image.Rectangle, zoom float32, pan ui.Point, ev ui.PointerEvent) bool {
	if !region.choosing || ev.Button != 0 {
		return false
	}
	switch ev.Kind {
	case ui.PointerPress:
		doc, scale := documentRect(ui.Rect{W: canvas.W, H: canvas.H}, bounds, zoom, pan)
		if region.drag != nil || scale <= 0 || ev.X < doc.X || ev.X > doc.X+doc.W || ev.Y < doc.Y || ev.Y > doc.Y+doc.H {
			return false
		}
		drag := &regionDrag{doc: doc, scale: scale}
		drag.anchor = drag.documentPoint(ev.X, ev.Y, bounds)
		region.drag = drag
		return true
	case ui.PointerMove, ui.PointerRelease, ui.PointerCancel:
		drag := region.drag
		if drag == nil {
			return false
		}
		if ev.Kind != ui.PointerCancel {
			point := drag.documentPoint(ev.X, ev.Y, bounds)
			drag.area = image.Rect(drag.anchor.X, drag.anchor.Y, point.X, point.Y)
		}
		if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
			region.drag = nil
			if ev.Kind != ui.PointerCancel && !drag.area.Empty() {
				region.area, region.choosing, region.outside = drag.area, false, pilot.PixelDiff{}
			}
		}
		return true
	default:
		return false
	}
}

func (d regionDrag) documentPoint(x, y float32, bounds image.Rectangle) image.Point {
	px := int(math.Round(float64((x-d.doc.X)/d.scale))) + bounds.Min.X
	py := int(math.Round(float64((y-d.doc.Y)/d.scale))) + bounds.Min.Y
	return image.Pt(min(max(px, bounds.Min.X), bounds.Max.X), min(max(py, bounds.Min.Y), bounds.Max.Y))
}

func (r *regionSelection) draw(p *ui.Painter, doc ui.Rect, scale float32) {
	outline := func(rect image.Rectangle, ink style.Color) {
		p.StrokeDashed(ui.Rect{X: doc.X + float32(rect.Min.X)*scale, Y: doc.Y + float32(rect.Min.Y)*scale,
			W: float32(rect.Dx()) * scale, H: float32(rect.Dy()) * scale}, ink, 0, 2)
	}
	area := r.area
	if r.drag != nil {
		area = r.drag.area
	}
	if !area.Empty() {
		outline(area, style.Hex("#ffe4a1"))
	}
	if r.outside.Changed != 0 && !r.choosing {
		b := r.outside.Bounds
		outline(image.Rect(b[0], b[1], b[0]+b[2], b[1]+b[3]), style.Hex("#ff776f"))
	}
}
