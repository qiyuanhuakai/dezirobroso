package main

import (
	"context"
	"fmt"
	"image"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type pixelPickJob struct {
	revision pilot.Revision
	at       image.Point
}

func (job pixelPickJob) run(ctx context.Context) (pilot.PixelPick, error) {
	return pilot.PickPixel(ctx, job.revision, job.at, 1, false)
}

func (s *studio) pickControl() {
	if s.request.scope.ID != "" || (s.request.mode != "full" && s.request.mode != "diff") {
		return
	}
	label := "点选笔画"
	if s.pickArmed {
		label = "退出点选"
	}
	ref := s.activeReference()
	s.button("pick-pixel", label, s.pickArmed).Style(style.Width(style.Percent(100))).
		Disabled(s.busy || s.opening || s.outputBusy || s.frame.request != s.request ||
			(ref != nil && ref.mode != referenceDraft)).OnClick(func() {
		defer s.refresh()
		s.pickArmed = !s.pickArmed
		s.message = ""
	})
	if s.pickArmed {
		ui.Shortcut(0, ui.KeyEscape, func() { s.pickArmed = false; s.refresh() })
	}
}

func (s *studio) pickInput(canvas ui.Rect, ev ui.PointerEvent) bool {
	if !s.pickArmed || s.busy || ev.Kind != ui.PointerPress || ev.Button != 0 {
		return false
	}
	if at, ok := canvasPixel(canvas, s.frame.image.Bounds(), s.zoom, s.pan, ev.X, ev.Y); ok {
		s.queuePixelPick(at)
	}
	return true
}

func (s *studio) queuePixelPick(at image.Point) {
	s.pickArmed, s.pickPending, s.busy, s.message = false, true, true, ""
	s.enqueue(renderJob{pick: &pixelPickJob{revision: s.frame.snapshot.Revision, at: at}})
}

func (s *studio) publishPick(generation uint64, result pilot.PixelPick, err error) {
	if s.shut || generation != s.generation || !s.pickPending {
		return
	}
	s.pickPending, s.busy = false, false
	if err != nil {
		s.message = err.Error()
		return
	}
	if len(result.Hits) == 0 {
		s.selectObject(pilot.Scope{})
		s.message = fmt.Sprintf("%d, %d · 此处没有笔画", result.XY[0], result.XY[1])
		return
	}
	object := result.Hits[0].Object
	s.motionTree = false
	s.expanded[object.LayerID] = true
	s.selectObject(object.Scope)
	s.message = fmt.Sprintf("已定位像素 %d, %d", result.XY[0], result.XY[1])
}
