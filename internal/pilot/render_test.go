package pilot

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	upstream "golang.org/x/image/vector"
)

func TestVectorOpacityMatchesRasterPickAndSVG(t *testing.T) {
	const surface = "M 20 20 L 60 20 L 60 60 L 20 60 Z"
	half, transparent := uint16(32768), uint16(0)
	shapes := map[string]Shape{
		"clip": {Path: "M 20 20 L 50 20 L 50 60 L 20 60 Z"},
		"bar":  {Path: "M 34 20 L 40 20 L 40 60 L 34 60 Z"},
	}
	layers := []Layer{{ID: "panel", Marks: []Mark{
		{ID: "base", Stage: Base, Path: surface, Color: "#ffffff"},
		{ID: "wash", Stage: Shade, Path: surface, Color: "#000000", Clip: "clip", OccludedBy: []string{"bar"}, Opacity: &half},
		{ID: "clear", Stage: Shade, Path: surface, Color: "#ff0000", Opacity: &transparent},
	}}}
	rev, err := New().Revisions[0].RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	drawn, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := drawn.NRGBAAt(30, 30); got != (color.NRGBA{127, 127, 127, 255}) {
		t.Fatalf("half-opacity ink over white: %v", got)
	}
	for _, x := range []int{36, 55} {
		if got := drawn.NRGBAAt(x, 30); got != (color.NRGBA{255, 255, 255, 255}) {
			t.Fatalf("wash leaked at x=%d: %v", x, got)
		}
	}
	picked, err := PickPixel(t.Context(), rev, image.Pt(30, 30), 3, false)
	if err != nil || len(picked.Hits) != 2 || picked.Hits[0].Object.ID != "wash" ||
		picked.Hits[0].AlphaQ16 != half || picked.Hits[1].Object.ID != "base" {
		t.Fatalf("wash and underlying base should both be pickable: %+v, %v", picked, err)
	}
	var svg bytes.Buffer
	if _, err := WriteSVG(t.Context(), &svg, rev, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(svg.String(), `fill-opacity="0.5000076295109483"`) ||
		!strings.Contains(svg.String(), `fill-opacity="0"`) {
		t.Fatal("SVG omitted vector opacity")
	}
}

func TestOpenInkPathsRenderWithoutClosingStrokes(t *testing.T) {
	const ink = "M 5 20 L 45 20 L 45 50 M 5 55 Q 15 60 25 55"
	layers := []Layer{{ID: "ink", Marks: []Mark{{ID: "rail", Stage: Base, Path: ink, Color: "#583c28", Stroke: 2}}}}
	revision, err := New().Revisions[0].RebuildDrawing(nil, layers)
	if err != nil {
		t.Fatal(err)
	}
	drawn, err := Render(revision, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if drawn.NRGBAAt(45, 35).A == 0 || drawn.NRGBAAt(25, 35).A != 0 {
		t.Fatal("open ink needs a visible stroke and no diagonal closing edge")
	}
	picked, err := PickPixel(t.Context(), revision, image.Pt(45, 35), 1, false)
	if err != nil || len(picked.Hits) != 1 {
		t.Fatalf("open ink was not pickable: %+v, %v", picked, err)
	}
	if _, err := WriteSVG(t.Context(), &bytes.Buffer{}, revision, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	layers[0].Marks[0].Stroke = 0
	fill, err := New().Revisions[0].RebuildDrawing(nil, layers)
	if err != nil {
		t.Fatal(err)
	}
	if fill.Validate() == nil {
		t.Fatal("an unclosed fill should still be rejected")
	}
}

func TestBrushGeometryAtDocumentEdge(t *testing.T) {
	const edge = BrushCoordinateLimit
	pressure := PressureStroke{
		Brush: PressureBrush, Sampling: PressureSampling, CoordinateSpace: "document", PressureMode: "explicit",
		MaxWidth: maxPressureWidth, Samples: []PressureSample{{edge, edge, 1}},
	}
	path, err := pressure.outline()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parsePath(path); err != nil {
		t.Fatalf("pressure outline over the edge: %v", err)
	}
	pressure.Samples[0][0]++
	if err := pressure.ValidateForEditing(); err == nil {
		t.Fatal("accepted a pressure sample beyond the document coordinate limit")
	}

	hatch := Hatch{
		Generator: HatchGenerator, CoordinateSpace: "document", Guide: []GuidePoint{{edge - 16, edge}, {edge, edge}},
		BaseSpacing: 16, Subdivisions: 1, Angle: 90, LineLength: maxHatchLineLength, LineWidth: maxHatchLineWidth,
	}
	path, _, err = hatch.outline()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parsePath(path); err != nil {
		t.Fatalf("hatch outline over the edge: %v", err)
	}
	hatch.Guide[0][1]++
	if err := hatch.ValidateForEditing(); err == nil {
		t.Fatal("accepted a hatch point beyond the document coordinate limit")
	}

	dry := DryBrush{
		Generator: DryGenerator, Random: DryRandom, CoordinateSpace: "document",
		GrainsPerStamp: 128, Diameter: 3, Opacity: 21000,
		Centers: []DryCenter{{ID: "corner", X: edge, Y: edge, Spread: maxDrySpread}},
	}
	grains, err := dry.freeze("edge-dry")
	if err != nil {
		t.Fatal(err)
	}
	if err := dry.checkFrozen(grains); err != nil {
		t.Fatalf("frozen grains over the edge: %v", err)
	}
	dry.Centers[0].X++
	if err := dry.ValidateForEditing(); err == nil {
		t.Fatal("accepted a dry brush center beyond the document coordinate limit")
	}
}

func TestRasterPassReplacesCoverageAndPreservesCachedClip(t *testing.T) {
	for _, size := range []image.Point{image.Pt(96, 80), image.Pt(96, 513), image.Pt(513, 80), image.Pt(4096, 80)} {
		t.Run(size.String(), func(t *testing.T) {
			const clipPath = "M 10 10 Q 54 3 80 14 L 78 61 L 12 65 Z"
			const fill = "M -6 -4 L 70 2 L 73 74 L -2 73 Z"
			const edge = "M 60.5 42.25 C 65 48 68 42 72.2 50.69 L 63 56 Z"
			var pass rasterPass
			clip := upstreamPathMask(t, clipPath, 0, size)
			for _, op := range []Operation{
				{Path: fill, Color: "#6034A2", ClipPath: clipPath},
				{Path: edge, Stroke: 1.75, Color: "#C17830"},
				{Path: edge, Stroke: 1.75, Color: "#82A244", ClipPath: clipPath},
			} {
				fresh, err := pathMask(op.Path, op.Stroke, size.X, size.Y)
				if err != nil {
					t.Fatal(err)
				}
				canvas := image.NewRGBA64(image.Rectangle{Max: size})
				if err := pass.drawOperation(t.Context(), canvas, op); err != nil {
					t.Fatal(err)
				}
				wantCoverage := upstreamPathMask(t, op.Path, op.Stroke, size)
				if !bytes.Equal(fresh.Pix, wantCoverage.Pix) {
					t.Fatal("16-bit coverage differs from upstream")
				}
				for y := range size.Y {
					for x := range size.X {
						a := clip.Alpha16At(x, y).A
						if got := pass.clips[clipPath].Alpha16At(x, y).A; got != a {
							t.Fatalf("compact clip changed coverage at (%d, %d): got %d, want %d", x, y, got, a)
						}
						want := wantCoverage.Alpha16At(x, y).A
						if op.ClipPath != "" {
							want = mul16(want, a)
						}
						if got := canvas.RGBA64At(x, y).A; got != want {
							t.Fatalf("wrong composite coverage at (%d, %d): got %d, want %d", x, y, got, want)
						}
					}
				}
			}
		})
	}
}

func TestRenderCancellationDiscardsPartialFrame(t *testing.T) {
	rev := New().Revisions[0]
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	visited := 0
	img, err := renderDrawing(ctx, rev, "full", func(_ Layer, index int) bool {
		visited++
		if index == 1 {
			cancel()
		}
		return true
	})
	if !errors.Is(err, context.Canceled) || img != nil || visited != 2 {
		t.Fatalf("expected cancellation before replaying remaining marks, got %v, image=%t after %d marks", err, img != nil, visited)
	}
	img, err = RenderContext(t.Context(), rev, "full", "")
	if err != nil || img == nil {
		t.Fatalf("same snapshot could not be rendered again: %v", err)
	}
}

func TestCompareImagesCancellationDiscardsOverlay(t *testing.T) {
	bounds := image.Rect(0, 0, 16, 16)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	img, diff, err := CompareImagesContext(ctx, image.NewNRGBA(bounds), image.NewNRGBA(bounds))
	if !errors.Is(err, context.Canceled) || img != nil || diff != (PixelDiff{}) {
		t.Fatalf("expected canceled comparison with no overlay, got %v, image=%t, diff=%+v", err, img != nil, diff)
	}
}

func TestCoverageWithExtremeWinding(t *testing.T) {
	size := image.Pt(4, 4)
	path := strings.Repeat("M 0 0 L 3 0 L 3 3 L 0 3 Z ", 8192)
	got, err := pathMask(path, 0, size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	if want := upstreamPathMask(t, path, 0, size); !bytes.Equal(got.Pix, want.Pix) {
		t.Fatalf("coverage differs at fixed-point winding limit: got %x, want %x", got.Pix, want.Pix)
	}
}

func upstreamPathMask(t *testing.T, path string, stroke float32, size image.Point) *image.Alpha16 {
	t.Helper()
	segments, err := parsePath(path)
	if err != nil {
		t.Fatal(err)
	}
	z := upstream.NewRasterizer(size.X, size.Y)
	z.DrawOp = draw.Src
	if stroke > 0 {
		strokeContours(z, segments, stroke/2)
	} else {
		for _, seg := range segments {
			a, b, c := seg.points[0], seg.points[1], seg.points[2]
			switch seg.kind {
			case "M":
				z.MoveTo(a.x, a.y)
			case "L":
				z.LineTo(a.x, a.y)
			case "Q":
				z.QuadTo(a.x, a.y, b.x, b.y)
			case "C":
				z.CubeTo(a.x, a.y, b.x, b.y, c.x, c.y)
			case "Z":
				z.ClosePath()
			}
		}
	}
	mask := image.NewAlpha16(image.Rectangle{Max: size})
	z.Draw(mask, mask.Bounds(), image.NewUniform(color.Opaque), image.Point{})
	return mask
}

func TestCompactClipPreservesFaintPixelsWithoutRetainingScratch(t *testing.T) {
	size := image.Pt(2048, 2048)
	scratch := make([]uint32, size.X*size.Y)
	empty := compactClip(scratch, size)
	if !empty.Bounds().Empty() || len(empty.Pix) != 0 {
		t.Fatal("an invisible clip retained canvas pixels")
	}
	scratch[50*size.X+100] = 1
	scratch[51*size.X+102] = 65535
	clip := compactClip(scratch, size)
	if clip.Bounds() != image.Rect(100, 50, 103, 52) || len(clip.Pix) != 12 {
		t.Fatalf("unexpected retained clip area: %v, %d bytes", clip.Bounds(), len(clip.Pix))
	}
	clear(scratch)
	if clip.Alpha16At(100, 50).A != 1 || clip.Alpha16At(102, 51).A != 65535 || clip.Alpha16At(101, 50).A != 0 {
		t.Fatal("compact clip discarded faint coverage or was overwritten with scratch")
	}
}
