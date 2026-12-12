package main

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/ui"
)

func TestStudioORAOutlineUsesCanvasVertices(t *testing.T) {
	var source bytes.Buffer
	archive := zip.NewWriter(&source)
	for path, value := range map[string]string{
		"mimetype":  "image/openraster",
		"stack.xml": `<image w="8" h="8"><stack><layer name="发饰" src="data/raster.png"/></stack></image>`,
	} {
		part, err := archive.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	pixels := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	draw.Draw(pixels, pixels.Bounds(), image.NewUniform(color.NRGBA{R: 237, G: 130, B: 163, A: 255}), image.Point{}, draw.Src)
	payload, err := archive.Create("data/raster.png")
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(payload, pixels); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	doc, err := pilot.ReadORA(bytes.NewReader(source.Bytes()), int64(source.Len()))
	if err != nil {
		t.Fatal(err)
	}
	studio := newStudio()
	view := &studioRaster{path: "发饰.ora", document: doc, layers: doc.Layers(), bitmap: ui.NewBitmap(pixels), zoom: 1}
	studio.raster = view
	tester := ui.NewTester(studio.view, 1100, 720)
	for _, button := range []string{"发饰", "沿轮廓选取"} {
		if err := tester.Click(button); err != nil {
			t.Fatal(err)
		}
	}
	canvas, ok := tester.Find("ORA 画布")
	if !ok {
		t.Fatal("missing bitmap canvas")
	}
	viewport, scale := documentRect(canvas, doc.Bounds(), view.zoom, view.pan)
	points := []image.Point{{1, 1}, {6, 1}, {5, 5}, {2, 6}}
	for _, location := range points {
		tester.ClickAt(ui.Point{X: viewport.X + float32(location.X)*scale, Y: viewport.Y + float32(location.Y)*scale})
	}
	if err := tester.Click("撤回上一点"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("闭合轮廓"); err != nil {
		t.Fatal(err)
	}
	if !view.polygon.complete() || !slices.Equal(view.polygon.vertices, points[:3]) {
		t.Fatalf("the UI did not close the expected canvas outline: %+v", view.polygon)
	}
	if err := tester.Click("框选拆层范围"); err != nil {
		t.Fatal(err)
	}
	if view.polygon.complete() || !view.region.choosing {
		t.Fatal("switching to the rectangle tool left the old polygon active")
	}
}
