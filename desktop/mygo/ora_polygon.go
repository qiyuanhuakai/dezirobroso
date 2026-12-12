package main

import (
	"image"

	"dezirobroso/internal/pilot"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type rasterPolygonSelection struct {
	vertices []image.Point
	choosing bool
}

func (p *rasterPolygonSelection) complete() bool {
	return !p.choosing && len(p.vertices) >= 3
}

func (p *rasterPolygonSelection) handleInput(canvas ui.Rect, bounds image.Rectangle, zoom float32, pan ui.Point, ev ui.PointerEvent) bool {
	if !p.choosing || ev.Kind != ui.PointerPress || ev.Button != 0 {
		return false
	}
	doc, scale := documentRect(ui.Rect{W: canvas.W, H: canvas.H}, bounds, zoom, pan)
	if scale <= 0 || ev.X < doc.X || ev.X > doc.X+doc.W || ev.Y < doc.Y || ev.Y > doc.Y+doc.H {
		return false
	}
	vertex := (regionDrag{doc: doc, scale: scale}).documentPoint(ev.X, ev.Y, bounds)
	if count := len(p.vertices); count < pilot.MaxRasterPolygonVertices && (count == 0 || p.vertices[count-1] != vertex) {
		p.vertices = append(p.vertices, vertex)
	}
	return true
}

func (p *rasterPolygonSelection) tools(s *studio, disabled bool) {
	caption("点击画布加点，再闭合轮廓")
	n := len(p.vertices)
	s.button("ora-undo-vertex", "撤回上一点", false).Disabled(disabled || n == 0).OnClick(func() {
		defer s.refresh()
		p.vertices = p.vertices[:n-1]
	})
	s.button("ora-close-polygon", "闭合轮廓", false).Disabled(disabled || len(p.vertices) < 3).OnClick(func() {
		defer s.refresh()
		p.choosing = false
	})
}

func (p *rasterPolygonSelection) draw(painter *ui.Painter, doc ui.Rect, scale float32) {
	if len(p.vertices) == 0 {
		return
	}
	var path ui.Path
	ink := s.Hex("#ffe4a1")
	for i, vertex := range p.vertices {
		x, y := doc.X+float32(vertex.X)*scale, doc.Y+float32(vertex.Y)*scale
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	if p.complete() {
		path.Close()
	}
	if len(p.vertices) > 1 {
		painter.StrokePath(&path, 1.6, ink)
	}
	for _, vertex := range p.vertices {
		x, y := doc.X+float32(vertex.X)*scale, doc.Y+float32(vertex.Y)*scale
		rect := ui.Rect{X: x - 3, Y: y - 3, W: 6, H: 6}
		painter.Fill(rect, painter.Theme().Background, 3)
		painter.Border(rect, ink, 1.2, 3)
	}
}
