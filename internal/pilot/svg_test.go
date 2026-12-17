package pilot

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestSVGHybridEmbedsMaskedDryPaintInDrawingOrder(t *testing.T) {
	rev := New().Revisions[0]
	const clip = "M 24 24 L 38 24 L 38 38 L 24 38 Z"
	brush := DryBrush{
		Generator: DryGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 77123, GrainsPerStamp: 40, Diameter: 1.4, Opacity: 21000,
		Centers: []DryCenter{{ID: "center", X: 25, Y: 29, Spread: 6}},
	}
	const layerName = "绘画 < & >"
	layers := []Layer{
		{ID: "paint", Name: layerName, Marks: []Mark{
			clipped("swatch", "clip", "M 10 10 L 50 10 L 50 50 L 10 50 Z", "#aa6040"),
			{ID: "grains", Stage: Shade, Color: "#224438", Clip: "clip", Dry: &brush},
			{ID: "dot", Stage: Lineart, Color: "#222222", Path: "M 28 30 Z", Stroke: 2},
		}},
		{ID: "reference", Name: "Reference", ReferenceOnly: true, Marks: []Mark{
			{ID: "debug", Stage: Shade, Color: "#224438", Dry: &brush},
		}},
	}
	rev, err := rev.RebuildDrawing(map[string]Shape{"clip": {Path: clip}}, layers)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if _, err := WriteSVG(t.Context(), &output, rev, "", SVGStrictVector); err == nil ||
		!strings.Contains(err.Error(), "E_SVG_RASTER_REQUIRED") || output.Len() != 0 {
		t.Fatalf("strict export did not reject before writing: %v, %d bytes", err, output.Len())
	}
	if _, err := WriteSVG(t.Context(), &output, rev, "reference", SVGHybrid); err == nil || !strings.Contains(err.Error(), "E_EXPORT_SCOPE") {
		t.Fatalf("hybrid accepted an isolated reference layer: %v", err)
	}
	report, err := WriteSVG(t.Context(), &output, rev, "", SVGHybrid)
	if err != nil {
		t.Fatal(err)
	}
	var svg struct {
		Groups []struct {
			ID    string `xml:"data-layer-id,attr"`
			Label string `xml:"aria-label,attr"`
			Marks []struct {
				XMLName xml.Name
				ID      string `xml:"data-mark-id,attr"`
				Path    string `xml:"d,attr"`
				Clip    string `xml:"clip-path,attr"`
				X       int    `xml:"x,attr"`
				Y       int    `xml:"y,attr"`
				W       int    `xml:"width,attr"`
				H       int    `xml:"height,attr"`
				Href    string `xml:"http://www.w3.org/1999/xlink href,attr"`
			} `xml:",any"`
		} `xml:"g"`
	}
	if err := xml.Unmarshal(output.Bytes(), &svg); err != nil {
		t.Fatal(err)
	}
	if len(svg.Groups) != 1 || svg.Groups[0].ID != "paint" || svg.Groups[0].Label != layerName {
		t.Fatalf("reference layer leaked or the layer label changed: %+v", svg.Groups)
	}
	marks := svg.Groups[0].Marks
	if len(marks) != 3 || marks[0].ID != "swatch" || marks[0].Clip != "url(#clip-1)" ||
		marks[1].ID != "grains" || marks[1].XMLName.Local != "image" || marks[1].Clip != "" ||
		marks[2].ID != "dot" || !strings.Contains(marks[2].Path, " L ") {
		t.Fatal("vector, masked stamp or zero-length stroke geometry was lost or reordered")
	}
	imageMark := marks[1]
	if len(report.RasterizedParts) != 1 || report.VectorCount != 2 {
		t.Fatalf("unexpected export report: %+v", report)
	}
	part := report.RasterizedParts[0]
	if !part.Embedded || part.LayerID != "paint" || part.MarkID != "grains" ||
		part.Bounds != [4]int{imageMark.X, imageMark.Y, imageMark.W, imageMark.H} ||
		imageMark.X < 24 || imageMark.Y < 24 || imageMark.W < 1 || imageMark.H < 1 {
		t.Fatalf("wrong clipped stamp placement: %+v", part)
	}
	encoded, ok := strings.CutPrefix(imageMark.Href, "data:image/png;base64,")
	if !ok {
		t.Fatal("raster operation does not embed a PNG")
	}
	pixels, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := png.Decode(bytes.NewReader(pixels))
	if err != nil {
		t.Fatal(err)
	}
	observed, err := Observe(t.Context(), rev, Scope{Kind: "mark", ID: "grains"})
	if err != nil {
		t.Fatal(err)
	}
	if embedded.Bounds() != image.Rect(0, 0, imageMark.W, imageMark.H) || observed.Bounds.Min != image.Pt(imageMark.X, imageMark.Y) {
		t.Fatal("raster payload did not retain its crop and offset")
	}
	for y := range imageMark.H {
		for x := range imageMark.W {
			r, g, b, a := embedded.At(x, y).RGBA()
			fr, fg, fb, fa := observed.Isolated.NRGBAAt(x+imageMark.X, y+imageMark.Y).RGBA()
			if r != fr || g != fg || b != fb || a != fa {
				t.Fatalf("embedded paint differs at sample %d,%d", x, y)
			}
		}
	}
	var repeated bytes.Buffer
	if _, err := WriteSVG(t.Context(), &repeated, rev, "", SVGHybrid); err != nil || !bytes.Equal(output.Bytes(), repeated.Bytes()) {
		t.Fatalf("SVG did not reproduce byte for byte: %v", err)
	}

	brush.GrainsPerStamp = 0
	rev, err = rev.RebuildDrawing(rev.Shapes, rev.Layers)
	if err != nil {
		t.Fatal(err)
	}
	output.Reset()
	report, err = WriteSVG(t.Context(), &output, rev, "", SVGStrictVector)
	if err != nil || len(report.RasterizedParts) != 0 || bytes.Contains(output.Bytes(), []byte("data:image/png")) {
		t.Fatalf("disabled material still required raster export: %+v, %v", report, err)
	}
}

func TestSVGUsesNativeStrokesForNonZeroLengthCurves(t *testing.T) {
	half := uint16(32768)
	rev, err := New().Revisions[0].RebuildDrawing(nil, []Layer{{
		ID: "ink",
		Marks: []Mark{{
			ID:      "curve",
			Stage:   Lineart,
			Path:    "M 10 20 C 30 10 50 40 70 20",
			Color:   "#4a3538",
			Stroke:  1.5,
			Opacity: &half,
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := WriteSVG(t.Context(), &out, rev, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, `fill="none"`) ||
		!strings.Contains(text, `stroke="#4a3538"`) ||
		!strings.Contains(text, `stroke-width="1.5"`) ||
		!strings.Contains(text, `stroke-linecap="round"`) ||
		!strings.Contains(text, `stroke-linejoin="round"`) ||
		!strings.Contains(text, `stroke-opacity="0.5000076295109483"`) ||
		!strings.Contains(text, `d="M 10 20 C 30 10 50 40 70 20"`) {
		t.Fatalf("expected compact native SVG stroke, got:\n%s", text)
	}
}
