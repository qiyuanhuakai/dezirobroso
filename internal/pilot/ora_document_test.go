package pilot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"testing"
)

func TestOpenRasterLayerEditsAndExport(t *testing.T) {
	ctx := context.Background()
	doc := readTestORA(t, `<?xml version="1.0" encoding="UTF-8"?>
<image version="0.0.6" name="测试" w="3" h="3">
  <stack>
    <layer name="前景" src="data/red.png" x="-1" y="1"/>
    <stack name="组" opacity="0.5">
      <layer name="隐藏" src="data/red.png" visibility="hidden"/>
      <layer name="下层" src="data/blue.png" x="1" y="1"/>
    </stack>
  </stack>
</image>`)
	layers := doc.Layers()
	if len(layers) != 4 || layers[0].Name != "前景" || layers[0].Offset != image.Pt(-1, 1) ||
		!layers[1].Group || layers[1].Opacity != 0.5 || layers[2].Visible || layers[2].Depth != 1 {
		t.Fatalf("layer metadata was lost: %+v", layers)
	}
	checkPixel := func(img image.Image, x, y int, want color.NRGBA) {
		t.Helper()
		if got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA); got != want {
			t.Fatalf("pixel at %d,%d = %v, want %v", x, y, got, want)
		}
	}
	img, err := doc.RenderORA(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	checkPixel(img, 0, 1, color.NRGBA{R: 255, A: 255})
	checkPixel(img, 1, 1, color.NRGBA{B: 255, A: 128})
	checkPixel(img, 0, 0, color.NRGBA{})
	img, err = doc.RenderORA(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	checkPixel(img, 0, 0, color.NRGBA{R: 255, A: 255})
	img, err = doc.SetVisible(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	checkPixel(img, 0, 1, color.NRGBA{})
	if err := doc.SetName(1, "更名后"); err != nil {
		t.Fatal(err)
	}
	var raw, saved bytes.Buffer
	if err := doc.WriteLayerPNG(ctx, &raw, 1); err != nil {
		t.Fatal(err)
	}
	if img, err := png.Decode(&raw); err != nil || img.Bounds().Size() != image.Pt(2, 1) {
		t.Fatalf("extracted layer lost its off-canvas pixels: %v", err)
	}
	if err := doc.WriteORA(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	first := archive.File[0]
	if first.Name != "mimetype" || first.Method != zip.Store || first.Flags&8 != 0 {
		t.Fatalf("invalid OpenRaster MIME entry: %+v", first.FileHeader)
	}
	stackFile, err := archive.Open("stack.xml")
	if err != nil {
		t.Fatal(err)
	}
	var xmlDoc struct {
		Stack struct {
			Attrs []xml.Attr `xml:",any,attr"`
		} `xml:"stack"`
	}
	if err := xml.NewDecoder(stackFile).Decode(&xmlDoc); err != nil || len(xmlDoc.Stack.Attrs) != 0 {
		t.Fatalf("root stack must omit group attributes: %v %+v", err, xmlDoc.Stack.Attrs)
	}
	stackFile.Close()
	thumb, err := archive.Open("Thumbnails/thumbnail.png")
	if err != nil {
		t.Fatal(err)
	}
	config, err := png.DecodeConfig(thumb)
	thumb.Close()
	if err != nil || config.Width != 3 || config.Height != 3 {
		t.Fatalf("small thumbnail was enlarged: %+v, %v", config, err)
	}
	reopened, err := ReadORA(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Layers()[0]; got.Visible || got.Name != "更名后" || got.Offset != image.Pt(-1, 1) {
		t.Fatalf("edited stack did not round-trip: %+v", got)
	}
}

func TestOpenRasterVisibilityFailureKeepsOriginalStack(t *testing.T) {
	doc := readTestORA(t, `<image w="2" h="2"><stack>
<layer name="混合" src="data/red.png" visibility="hidden" composite-op="svg:multiply"/>
<layer src="data/blue.png"/></stack></image>`)
	if _, err := doc.SetVisible(context.Background(), 1, true); err == nil || doc.Layers()[0].Visible {
		t.Fatalf("unavailable blend mode should leave visibility intact, got %v", err)
	}
}

func TestOpenRasterSplitKeepsNestedOpacityOffsetsAndSharedPayload(t *testing.T) {
	ctx := context.Background()
	doc := readTestORA(t, `<image w="4" h="3"><stack>
  <stack name="组" opacity="0.55" isolation="isolate">
    <layer name="遮罩下" src="data/red.png" x="-1" y="1" opacity="0.6"/>
  </stack>
  <layer name="共享贴图" src="data/red.png"/>
</stack></image>`)
	pixels := image.NewNRGBA64(image.Rect(0, 0, 3, 2))
	for y := range 2 {
		for x := range 3 {
			pixels.SetNRGBA64(x, y, color.NRGBA64{R: 45123, G: uint16(4321 + y), B: uint16(x + 102), A: 35171})
		}
	}
	var encoded bytes.Buffer
	if err := EncodePNG(&encoded, pixels); err != nil {
		t.Fatal(err)
	}
	doc.pngs["data/red.png"] = encoded.Bytes()
	before, err := doc.RenderORA(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	mask := image.NewAlpha(doc.Bounds())
	mask.SetAlpha(0, 1, color.Alpha{A: 128})
	mask.SetAlpha(1, 1, color.Alpha{A: 127})
	mask.SetAlpha(1, 2, color.Alpha{A: 255})
	id, err := doc.SplitLayer(ctx, 2, "提取", RasterSelection{Mask: mask})
	if err != nil {
		t.Fatal(err)
	}
	layers := doc.Layers()
	if id != 2 || len(layers) != 4 || layers[1].Name != "提取" || layers[1].Depth != 1 ||
		layers[1].Offset != image.Pt(0, 1) || layers[1].Opacity != .6 || layers[2].Offset != image.Pt(-1, 1) {
		t.Fatalf("unexpected split layers: %+v", layers)
	}
	for layer := 2; layer <= 4; layer++ {
		var data bytes.Buffer
		if err := doc.WriteLayerPNG(ctx, &data, layer); err != nil {
			t.Fatal(err)
		}
		if layer == 4 && !bytes.Equal(data.Bytes(), encoded.Bytes()) {
			t.Fatal("splitting a shared payload changed its other reference")
		}
		if data.Bytes()[24] != 16 || !bytes.Contains(data.Bytes(), []byte("sRGB")) {
			t.Fatal("splitting lost bit depth or color interpretation")
		}
		img, err := png.Decode(&data)
		if err != nil {
			t.Fatal(err)
		}
		switch layer {
		case 2:
			if img.At(0, 0) != pixels.At(1, 0) || img.At(1, 0) != (color.NRGBA64{}) ||
				img.At(1, 1) != pixels.At(2, 1) {
				t.Fatal("hard mask did not move the selected pixels and preserve their precision")
			}
		case 3:
			if img.At(0, 0) != pixels.At(0, 0) || img.At(1, 0) != (color.NRGBA64{}) ||
				img.At(2, 0) != pixels.At(2, 0) {
				t.Fatal("remainder lost pixels outside the selection or the canvas")
			}
		}
	}
	after, err := doc.RenderORA(ctx, 0)
	if err != nil || !bytes.Equal(before.(*image.NRGBA).Pix, after.(*image.NRGBA).Pix) {
		t.Fatalf("splitting changed the composite: %v", err)
	}
	var saved bytes.Buffer
	if err := doc.WriteORA(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	reopened, err := ReadORA(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened.merged = nil
	render, err := reopened.RenderORA(ctx, 0)
	if err != nil || !bytes.Equal(before.(*image.NRGBA).Pix, render.(*image.NRGBA).Pix) {
		t.Fatalf("saved split layers no longer match when recomposited: %v", err)
	}
}

func TestOpenRasterPolygonKeepsDisjointSpansAndComposite(t *testing.T) {
	ctx := t.Context()
	doc := readTestORA(t, `<image w="6" h="5"><stack><stack name="Group" opacity="0.7">
<layer name="Detail" src="data/red.png" x="-1" y="1" opacity="0.8"/>
</stack></stack></image>`)
	original := image.NewNRGBA64(image.Rect(0, 0, 8, 5))
	for y := range 5 {
		for x := range 8 {
			original.SetNRGBA64(x, y, color.NRGBA64{R: 43115, G: uint16(128 * x), B: uint16(y), A: 37020})
		}
	}
	var encoded bytes.Buffer
	if err := EncodePNG(&encoded, original); err != nil {
		t.Fatal(err)
	}
	doc.pngs["data/red.png"] = encoded.Bytes()
	before, err := doc.RenderORA(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	outline := []image.Point{{0, 0}, {6, 0}, {6, 5}, {4, 5}, {4, 2}, {2, 2}, {2, 5}, {0, 5}}
	if _, err := doc.SplitLayer(ctx, 2, "Bad", RasterSelection{Area: doc.Bounds(), Polygon: outline}); err == nil {
		t.Fatal("a polygon combined with another selection should be rejected")
	}
	if id, err := doc.SplitLayer(ctx, 2, "Extracted", RasterSelection{Polygon: outline}); err != nil || id != 2 {
		t.Fatalf("polygon split returned layer %d: %v", id, err)
	}
	layers := doc.Layers()
	if len(layers) != 3 || layers[1].Depth != 1 || layers[1].Opacity != 0.8 || layers[1].Offset != image.Pt(0, 1) {
		t.Fatalf("extracted layer did not retain its placement and group: %+v", layers)
	}
	read := func(id int) image.Image {
		t.Helper()
		var data bytes.Buffer
		if err := doc.WriteLayerPNG(ctx, &data, id); err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(&data)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	selected, remaining := read(2), read(3)
	for y := range 5 {
		for x := range 8 {
			canvas := image.Pt(x-1, y+1)
			inside := canvas.In(doc.Bounds()) && (canvas.Y < 2 || canvas.X < 2 || canvas.X >= 4)
			wantCut, wantRemainder := color.NRGBA64{}, original.NRGBA64At(x, y)
			if inside {
				wantCut, wantRemainder = wantRemainder, wantCut
			}
			if selected.At(canvas.X, y) != wantCut || remaining.At(x, y) != wantRemainder {
				t.Fatalf("wrong selection or reduction at %v", canvas)
			}
		}
	}
	after, err := doc.RenderORA(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	for y := range 5 {
		for x := range 6 {
			if before.At(x, y) != after.At(x, y) {
				t.Fatalf("split changed the composite at %d,%d", x, y)
			}
		}
	}
}

func TestOpenRasterSplitRejectionLeavesDocumentIntact(t *testing.T) {
	doc := readTestORA(t, `<image w="4" h="3"><stack>
  <layer name="混合" src="data/red.png" composite-op="svg:multiply"/>
  <layer name="普通" src="data/blue.png"/>
</stack></image>`)
	area := RasterSelection{Area: image.Rect(0, 0, 2, 1)}
	if _, err := doc.SplitLayer(context.Background(), 1, "选区", area); err == nil {
		t.Fatal("unsupported blending was accepted")
	}
	if _, err := doc.SplitLayer(context.Background(), 2, "空", RasterSelection{Area: image.Rect(3, 2, 4, 3)}); err == nil {
		t.Fatal("empty selection was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.SplitLayer(ctx, 2, "已取消", area); !errors.Is(err, context.Canceled) || len(doc.Layers()) != 2 {
		t.Fatalf("rejected split changed the document: %v", err)
	}
}

func readTestORA(t *testing.T, stack string) *RasterDocument {
	t.Helper()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	if err := writeORAMime(archive); err != nil {
		t.Fatal(err)
	}
	for name, fill := range map[string]color.NRGBA{
		"data/red.png": {R: 255, A: 255}, "data/blue.png": {B: 255, A: 255},
	} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		img.SetNRGBA(0, 0, fill)
		img.SetNRGBA(1, 0, fill)
		if err := png.Encode(entry, img); err != nil {
			t.Fatal(err)
		}
	}
	entry, err := archive.Create("stack.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, stack); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	doc, err := ReadORA(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}
