package main

import (
	"math"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type pathPointIndex struct{ command, point int }

type pathHandle struct {
	index  pathPointIndex
	linked *pathPointIndex
	anchor bool
}

type pathDrag struct {
	handle int
	start  ui.Point
	point  pilot.PathPoint
	pan    ui.Point
	scale  float32
}

type pathDraft struct {
	initial  string
	commands pilot.EditablePath
	handles  []pathHandle
	drag     *pathDrag
}

func newPathDraft(source string) (*pathDraft, error) {
	commands, err := pilot.ParseEditablePath(source)
	if err != nil {
		return nil, err
	}
	draft := &pathDraft{initial: commands.String(), commands: commands}
	start := 0
	for i, command := range commands {
		if command.Kind == "M" {
			start = len(draft.handles)
		}
		for j, value := range command.Points {
			index := pathPointIndex{i, j}
			anchor := j == len(command.Points)-1
			// A contour may repeat its start as the final anchor. Move both
			// spellings together so the join does not split during a drag.
			if command.Kind != "M" && anchor && commands[i+1].Kind == "Z" &&
				value == *draft.point(draft.handles[start].index) {
				draft.handles[start].linked = &index
				continue
			}
			draft.handles = append(draft.handles, pathHandle{index: index, anchor: anchor})
		}
	}
	return draft, nil
}

func (d *pathDraft) point(i pathPointIndex) *pilot.PathPoint {
	return &d.commands[i.command].Points[i.point]
}

func (d *pathDraft) setPoint(handle int, value pilot.PathPoint) {
	h := d.handles[handle]
	*d.point(h.index) = value
	if h.linked != nil {
		*d.point(*h.linked) = value
	}
}

func positionOnCanvas(point pilot.PathPoint, doc ui.Rect, scale float32) ui.Point {
	return ui.Point{X: doc.X + point.X*scale, Y: doc.Y + point.Y*scale}
}

func (s *studio) pathInput(draft *pathDraft, canvas ui.Rect, ev ui.PointerEvent) bool {
	if s.edit == nil || s.edit.path != draft || s.edit.candidate != nil || s.edit.pending || s.edit.conflicted {
		return false
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || draft.drag != nil {
			return false
		}
		doc, scale := documentRect(ui.Rect{W: canvas.W, H: canvas.H}, s.frame.image.Bounds(), s.zoom, s.pan)
		if scale <= 0 {
			return false
		}
		drag := &pathDrag{handle: -1, start: ui.Point{X: ev.X, Y: ev.Y}, pan: s.pan, scale: scale}
		best := float32(9 * 9)
		for i, h := range draft.handles {
			original := *draft.point(h.index)
			p := positionOnCanvas(original, doc, scale)
			dx, dy := ev.X-p.X, ev.Y-p.Y
			if distance := dx*dx + dy*dy; distance < best {
				best, drag.handle, drag.point = distance, i, original
			}
		}
		draft.drag = drag
		return true
	case ui.PointerMove, ui.PointerRelease, ui.PointerCancel:
		drag := draft.drag
		if drag == nil || ev.Button != 0 {
			return false
		}
		dx, dy := ev.X-drag.start.X, ev.Y-drag.start.Y
		if ev.Kind == ui.PointerCancel {
			dx, dy = 0, 0
		}
		if drag.handle == -1 {
			s.pan = ui.Point{X: drag.pan.X + dx, Y: drag.pan.Y + dy}
		} else {
			const limit = pilot.PathCoordinateLimit
			x := drag.point.X + float32(math.Round(float64(dx/drag.scale)*10)/10)
			y := drag.point.Y + float32(math.Round(float64(dy/drag.scale)*10)/10)
			draft.setPoint(drag.handle, pilot.PathPoint{X: min(max(x, -limit), limit), Y: min(max(y, -limit), limit)})
			if ev.Kind != ui.PointerCancel && (dx != 0 || dy != 0) {
				s.edit.message = ""
				s.edit.region.outside = pilot.PixelDiff{}
			}
		}
		if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
			draft.drag = nil
		}
		return true
	default:
		return false
	}
}

func (d *pathDraft) draw(p *ui.Painter, doc ui.Rect, scale float32) {
	var outline ui.Path
	var last ui.Point
	control := style.Hex("#80bbdb")
	var centers [3]ui.Point
	for _, command := range d.commands {
		for i, point := range command.Points {
			centers[i] = positionOnCanvas(point, doc, scale)
		}
		a, b, c := centers[0], centers[1], centers[2]
		switch command.Kind {
		case "M":
			outline.MoveTo(a.X, a.Y)
			last = a
		case "L":
			outline.LineTo(a.X, a.Y)
			last = a
		case "Q":
			outline.QuadTo(a.X, a.Y, b.X, b.Y)
			p.Line(last.X, last.Y, a.X, a.Y, 1, control)
			p.Line(a.X, a.Y, b.X, b.Y, 1, control)
			last = b
		case "C":
			outline.CubeTo(a.X, a.Y, b.X, b.Y, c.X, c.Y)
			p.Line(last.X, last.Y, a.X, a.Y, 1, control)
			p.Line(b.X, b.Y, c.X, c.Y, 1, control)
			last = c
		case "Z":
			outline.Close()
		}
	}
	p.StrokePath(&outline, 1.7, p.Theme().Accent)
	for i, handle := range d.handles {
		pt := positionOnCanvas(*d.point(handle.index), doc, scale)
		radius, ink := float32(3.5), control
		if handle.anchor {
			radius, ink = 0, p.Theme().Accent
		}
		dot := ui.Rect{X: pt.X - 4, Y: pt.Y - 4, W: 8, H: 8}
		if d.drag != nil && d.drag.handle == i {
			ink = p.Theme().Text
		}
		p.Fill(dot, p.Theme().Background, radius)
		p.Border(dot, ink, 1.5, radius)
	}
}
