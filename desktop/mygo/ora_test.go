package main

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRasterSelectionUsesNativePixelsAtZoom(t *testing.T) {
	canvas := ui.Rect{X: 130, Y: 40, W: 564, H: 360}
	bounds := image.Rect(0, 0, 63, 85)
	zoom, pan := float32(2), ui.Point{X: 31, Y: -19}
	doc, scale := documentRect(ui.Rect{W: canvas.W, H: canvas.H}, bounds, zoom, pan)
	event := func(ev ui.PointerEvent, x, y float32) ui.PointerEvent {
		ev.X, ev.Y = doc.X+scale*x, doc.Y+scale*y
		return ev
	}
	selection := regionSelection{choosing: true}
	if !selection.handleInput(canvas, bounds, zoom, pan, event(ui.PointerEvent{Kind: ui.PointerPress}, 18, 25)) ||
		!selection.handleInput(canvas, bounds, zoom, pan, event(ui.PointerEvent{Kind: ui.PointerRelease}, 9, 12)) {
		t.Fatal("the fitted preview did not accept the selection gesture")
	}
	if selection.area != image.Rect(9, 12, 18, 25) || selection.choosing {
		t.Fatalf("unexpected completed native selection: %+v", selection)
	}
}
