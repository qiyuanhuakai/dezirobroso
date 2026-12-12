package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type scalingDraft struct {
	originX, originY, factorX, factorY string
	choosing                           bool
}

func (edit *studioEdit) choosingScaleOrigin() bool {
	return edit != nil && edit.scaling != nil && edit.scaling.choosing
}

func scaleField(text string, low, high float32) (float32, bool) {
	value, err := strconv.ParseFloat(strings.TrimSpace(text), 32)
	result := float32(value)
	return result, err == nil && result >= low && result <= high
}

func (d *scalingDraft) origin() (pilot.PathPoint, bool) {
	const limit = pilot.PathCoordinateLimit
	x, xOK := scaleField(d.originX, -limit, limit)
	y, yOK := scaleField(d.originY, -limit, limit)
	return pilot.PathPoint{X: x, Y: y}, xOK && yOK
}

func (d *scalingDraft) parameters(kind string) (workspace.PathScaling, error) {
	origin, ok := d.origin()
	if !ok {
		return workspace.PathScaling{}, fmt.Errorf("请在画布上选固定点，或输入 ±%d px 内的坐标。", pilot.PathCoordinateLimit)
	}
	sx, xOK := scaleField(d.factorX, pilot.MinPathScale, pilot.MaxPathScale)
	sy, yOK := scaleField(d.factorY, pilot.MinPathScale, pilot.MaxPathScale)
	if !xOK || !yOK {
		return workspace.PathScaling{}, fmt.Errorf("横向和纵向倍率须在 %g 到 %g 之间。", pilot.MinPathScale, pilot.MaxPathScale)
	}
	if sx == 1 && sy == 1 {
		return workspace.PathScaling{}, errors.New("请输入至少一个不同于 1 的倍率。")
	}
	target := "paint"
	if kind == "shape" {
		target = "shape"
	}
	return workspace.PathScaling{Target: target, OriginX: origin.X, OriginY: origin.Y, ScaleX: sx, ScaleY: sy}, nil
}

func scalingTitle(object pilot.ScopedObject) string {
	if object.Kind == "shape" {
		return "缩放形状"
	}
	return "缩放笔画"
}

func (s *studio) scalingButton(object pilot.ScopedObject) {
	if s.canEdit(object, "scale_path") {
		s.button("scale-path", scalingTitle(object), false).OnClick(func() {
			defer s.refresh()
			s.edit = &studioEdit{base: s.frame, object: object, scaling: &scalingDraft{factorX: "1", factorY: "1"}}
			s.message = ""
		})
	}
}

func (s *studio) scalingTools(edit *studioEdit) {
	draft := edit.scaling
	label := "选固定点"
	if draft.choosing {
		label = "退出选点"
	}
	s.button("pick-scale-origin", label, draft.choosing).Disabled(edit.pending || edit.conflicted || edit.region.choosing).OnClick(func() {
		defer s.refresh()
		draft.choosing = !draft.choosing
	})
	if draft.choosing {
		ui.Shortcut(0, ui.KeyEscape, func() { draft.choosing = false; s.refresh() })
	}
}

func (s *studio) scalingInputs(edit *studioEdit) {
	d := edit.scaling
	disabled := edit.pending || edit.conflicted || edit.region.choosing || d.choosing
	row := func(label, firstLabel, secondLabel string, first, second *string) {
		caption(label)
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			for _, field := range []struct {
				label string
				value *string
			}{{firstLabel, first}, {secondLabel, second}} {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					caption(field.label)
					s.textField(field.label, field.value, field.label+"输入框").Style(style.Width(style.Percent(100))).Style(style.Height(32)).Disabled(disabled).OnChange(func() { edit.region.outside, edit.message = pilot.PixelDiff{}, "" })
				})
			}
		})
	}
	row("固定点（px）", "横坐标", "纵坐标", &d.originX, &d.originY)
	row("缩放倍率", "横向倍率", "纵向倍率", &d.factorX, &d.factorY)
}

func (s *studio) scaleOriginInput(edit *studioEdit, canvas ui.Rect, ev ui.PointerEvent) bool {
	if s.edit != edit || !edit.scaling.choosing || ev.Kind != ui.PointerPress || ev.Button != 0 {
		return false
	}
	doc, scale := documentRect(ui.Rect{W: canvas.W, H: canvas.H}, edit.base.image.Bounds(), s.zoom, s.pan)
	if scale <= 0 || ev.X < doc.X || ev.Y < doc.Y || ev.X >= doc.X+doc.W || ev.Y >= doc.Y+doc.H {
		return true
	}
	coordinate := func(v float32) string {
		return strconv.FormatFloat(math.Round(float64(v)*10)/10, 'f', -1, 64)
	}
	d := edit.scaling
	d.originX, d.originY = coordinate((ev.X-doc.X)/scale), coordinate((ev.Y-doc.Y)/scale)
	d.choosing = false
	edit.region.outside, edit.message = pilot.PixelDiff{}, ""
	return true
}

func drawScaleOrigin(p *ui.Painter, origin pilot.PathPoint, doc ui.Rect, scale float32) {
	pt := positionOnCanvas(origin, doc, scale)
	p.Line(pt.X-7, pt.Y, pt.X+7, pt.Y, 3, p.Theme().Background)
	p.Line(pt.X, pt.Y-7, pt.X, pt.Y+7, 3, p.Theme().Background)
	p.Line(pt.X-7, pt.Y, pt.X+7, pt.Y, 1, p.Theme().Accent)
	p.Line(pt.X, pt.Y-7, pt.X, pt.Y+7, 1, p.Theme().Accent)
}
