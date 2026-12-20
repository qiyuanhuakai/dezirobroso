package pilot

import (
	"context"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
)

func floodDrawRectOutline(img *image.NRGBA, x0, y0, x1, y1, thickness int, c color.NRGBA) {
	for t := range thickness {
		for x := x0; x <= x1; x++ {
			img.SetNRGBA(x, y0+t, c)
			img.SetNRGBA(x, y1-t, c)
		}
		for y := y0; y <= y1; y++ {
			img.SetNRGBA(x0+t, y, c)
			img.SetNRGBA(x1-t, y, c)
		}
	}
}

func TestFloodFillClosedBox(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	black := color.NRGBA{0, 0, 0, 255}
	// Outer border at [10..50] x [10..50], thickness 2 -> interior is [12..48] x [12..48] (37x37 = 1369 px).
	floodDrawRectOutline(img, 10, 10, 50, 50, 2, black)

	res, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{
		SeedX: 30,
		SeedY: 30,
	})
	if err != nil {
		t.Fatalf("FloodFillFromImage failed: %v", err)
	}
	if res.TouchedBorder {
		t.Fatalf("expected TouchedBorder=false")
	}
	if res.PixelCount != 37*37 {
		t.Fatalf("expected pixel_count=%d, got %d", 37*37, res.PixelCount)
	}
	if res.Bounds.Empty || res.Bounds.MinX != 12 || res.Bounds.MinY != 12 || res.Bounds.MaxX != 49 || res.Bounds.MaxY != 49 {
		t.Fatalf("unexpected bounds: %+v", res.Bounds)
	}
	if !strings.HasPrefix(res.Path, "M ") || !strings.HasSuffix(res.Path, " Z") {
		t.Fatalf("expected closed SVG path M...Z, got %q", res.Path)
	}
	if _, err := parsePath(res.Path); err != nil {
		t.Fatalf("returned SVG path failed parsePath: %v (path=%q)", err, res.Path)
	}

	// Verify rasterized SVG path fills the interior centroid and stays outside the outer region.
	canvas := image.NewRGBA64(image.Rect(0, 0, 64, 64))
	var pass rasterPass
	if err := pass.drawOperation(context.Background(), canvas, Operation{Path: res.Path, Color: "#ff0000"}); err != nil {
		t.Fatalf("failed rasterizing traced path: %v", err)
	}
	if canvas.RGBA64At(30, 30).A < 60000 {
		t.Fatalf("expected traced path to fill center pixel (30,30)")
	}
	if canvas.RGBA64At(5, 5).A != 0 {
		t.Fatalf("expected outside pixel (5,5) to remain transparent")
	}
}

func TestFloodFillGapClosing(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 80, 80))
	black := color.NRGBA{0, 0, 0, 255}
	floodDrawRectOutline(img, 12, 12, 68, 68, 2, black)

	// Cut a 4px gap in the right wall (y = 38..41).
	for y := 38; y <= 41; y++ {
		img.SetNRGBA(67, y, color.NRGBA{})
		img.SetNRGBA(68, y, color.NRGBA{})
	}

	// Without gap closing, flood escapes to canvas border -> E_FLOOD_OPEN_REGION.
	resOpen, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{
		SeedX:      40,
		SeedY:      40,
		GapClosePx: 0,
	})
	if err == nil || !strings.Contains(err.Error(), "E_FLOOD_OPEN_REGION") {
		t.Fatalf("expected E_FLOOD_OPEN_REGION without gap closing, got err=%v", err)
	}
	if !resOpen.TouchedBorder {
		t.Fatalf("expected TouchedBorder=true when escaping through gap")
	}

	// With GapClosePx=3 (bridges up to 6px gap), flood stays sealed inside!
	resClosed, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{
		SeedX:      40,
		SeedY:      40,
		GapClosePx: 3,
	})
	if err != nil {
		t.Fatalf("expected gap_close_px=3 to seal 4px gap, got err: %v", err)
	}
	if resClosed.TouchedBorder {
		t.Fatalf("expected sealed region not to touch border")
	}
	if resClosed.PixelCount < 2000 || resClosed.PixelCount > 3200 {
		t.Fatalf("unexpected sealed region pixel count %d", resClosed.PixelCount)
	}
	if _, err := parsePath(resClosed.Path); err != nil {
		t.Fatalf("sealed path failed parsePath: %v", err)
	}
}

func TestFloodFillAllowBorder(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	// Single vertical barrier at x=20 separating left and right halves.
	for y := range 40 {
		img.SetNRGBA(20, y, color.NRGBA{0, 0, 0, 255})
	}

	res, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{
		SeedX:       5,
		SeedY:       20,
		AllowBorder: true,
	})
	if err != nil {
		t.Fatalf("expected AllowBorder=true to succeed, got %v", err)
	}
	if !res.TouchedBorder {
		t.Fatalf("expected TouchedBorder=true")
	}
	if res.PixelCount != 20*40 {
		t.Fatalf("expected left half pixel count %d, got %d", 20*40, res.PixelCount)
	}
	if _, err := parsePath(res.Path); err != nil {
		t.Fatalf("path failed parsePath: %v", err)
	}
}

func TestFloodFillWithHole(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 80, 80))
	black := color.NRGBA{0, 0, 0, 255}
	// Outer wall [8..72] x [8..72]
	floodDrawRectOutline(img, 8, 8, 72, 72, 2, black)
	// Solid inner island obstacle [30..50] x [30..50]
	for y := 30; y <= 50; y++ {
		for x := 30; x <= 50; x++ {
			img.SetNRGBA(x, y, black)
		}
	}

	res, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{
		SeedX: 18,
		SeedY: 18,
	})
	if err != nil {
		t.Fatalf("FloodFillFromImage with hole failed: %v", err)
	}
	// Expect 2 closed subpaths (outer + hole).
	if count := strings.Count(res.Path, "Z"); count != 2 {
		t.Fatalf("expected 2 closed subpaths (outer + hole), got %d in %q", count, res.Path)
	}

	// Rasterize with nonzero rule and verify ring is filled while hole center stays empty!
	canvas := image.NewRGBA64(image.Rect(0, 0, 80, 80))
	var pass rasterPass
	if err := pass.drawOperation(context.Background(), canvas, Operation{
		Path:     res.Path,
		Color:    "#2288ff",
		FillRule: FillRuleNonZero,
	}); err != nil {
		t.Fatalf("drawOperation failed: %v", err)
	}
	nrgba, err := toStraightAlpha(context.Background(), canvas)
	if err != nil {
		t.Fatalf("toStraightAlpha failed: %v", err)
	}
	if nrgba.NRGBAAt(18, 18).A < 250 {
		t.Fatalf("expected ring interior (18,18) to be filled, got alpha=%d", nrgba.NRGBAAt(18, 18).A)
	}
	if nrgba.NRGBAAt(40, 40).A != 0 {
		t.Fatalf("expected hole center (40,40) to stay empty, got alpha=%d", nrgba.NRGBAAt(40, 40).A)
	}
}

func TestFloodFillExpandAndContract(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	floodDrawRectOutline(img, 10, 10, 50, 50, 3, color.NRGBA{0, 0, 0, 255})

	base, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{SeedX: 30, SeedY: 30})
	if err != nil {
		t.Fatalf("base flood failed: %v", err)
	}
	expanded, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{SeedX: 30, SeedY: 30, ExpandPx: 2})
	if err != nil {
		t.Fatalf("expanded flood failed: %v", err)
	}
	contracted, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{SeedX: 30, SeedY: 30, ExpandPx: -2})
	if err != nil {
		t.Fatalf("contracted flood failed: %v", err)
	}

	if expanded.PixelCount <= base.PixelCount {
		t.Fatalf("expected expanded count (%d) > base (%d)", expanded.PixelCount, base.PixelCount)
	}
	if contracted.PixelCount >= base.PixelCount {
		t.Fatalf("expected contracted count (%d) < base (%d)", contracted.PixelCount, base.PixelCount)
	}
	if expanded.Bounds.Width <= base.Bounds.Width || contracted.Bounds.Width >= base.Bounds.Width {
		t.Fatalf("expected bounds width contracted < base < expanded, got %g, %g, %g",
			contracted.Bounds.Width, base.Bounds.Width, expanded.Bounds.Width)
	}
}

func TestFloodFillColorToleranceOpaque(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 60, 60))
	white := color.NRGBA{250, 250, 250, 255}
	for y := range 60 {
		for x := range 60 {
			img.SetNRGBA(x, y, white)
		}
	}
	floodDrawRectOutline(img, 10, 10, 49, 49, 2, color.NRGBA{15, 15, 15, 255})

	// Clicking opaque pixel with ColorTolerance=0 reports E_FLOOD_SEED_BLOCKED.
	if _, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{
		SeedX: 30,
		SeedY: 30,
	}); err == nil || !strings.Contains(err.Error(), "E_FLOOD_SEED_BLOCKED") {
		t.Fatalf("expected E_FLOOD_SEED_BLOCKED on opaque seed with color_tolerance=0, got %v", err)
	}

	// With ColorTolerance=25, fills the white interior bounded by the black outline.
	res, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{
		SeedX:          30,
		SeedY:          30,
		ColorTolerance: 25,
	})
	if err != nil {
		t.Fatalf("opaque color-tolerance flood fill failed: %v", err)
	}
	if res.PixelCount != 36*36 {
		t.Fatalf("expected 36x36=%d pixels, got %d", 36*36, res.PixelCount)
	}
}

func TestFloodFillFromRevision(t *testing.T) {
	plan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{128, 128},
		Brief: Brief{
			Title:   "flood fill test",
			Prompt:  "test lineart flood fill",
			Anchors: map[string][2]int{"center": {64, 64}},
		},
		Shapes: map[string]Shape{
			"box": {Path: "M 24 24 L 104 24 L 104 104 L 24 104 Z"},
		},
		Layers: []Layer{
			{
				ID:            "ref_lineart",
				Name:          "Reference Lineart",
				ReferenceOnly: true,
				Marks: []Mark{
					{ID: "outline", Stage: Lineart, Source: "box", Color: "#111111", Stroke: 4},
				},
			},
			{
				ID:   "paint",
				Name: "Paint",
				Marks: []Mark{
					{ID: "dot", Stage: Base, Path: "M 2 2 L 6 2 L 6 6 L 2 6 Z", Color: "#ff0000"},
				},
			},
		},
	}
	proj, err := plan.Compile()
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	rev := proj.Revisions[0]

	res, err := FloodFillFromRevision(context.Background(), rev, FloodFillOptions{
		SeedX:        64,
		SeedY:        64,
		SourceLayers: []string{"ref_lineart"},
		ExpandPx:     1,
	})
	if err != nil {
		t.Fatalf("FloodFillFromRevision failed: %v", err)
	}
	if res.TouchedBorder {
		t.Fatalf("expected sealed interior inside ref_lineart box")
	}
	if math.Abs(res.Bounds.Centroid[0]-64) > 2 || math.Abs(res.Bounds.Centroid[1]-64) > 2 {
		t.Fatalf("expected centroid near (64,64), got %v", res.Bounds.Centroid)
	}
	if _, err := parsePath(res.Path); err != nil {
		t.Fatalf("revision flood path invalid: %v", err)
	}
}

func TestFloodFillValidation(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	if _, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{SeedX: -1, SeedY: 5}); err == nil {
		t.Fatalf("expected error for out-of-bounds seed")
	}
	if _, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{SeedX: 5, SeedY: 5, GapClosePx: 17}); err == nil {
		t.Fatalf("expected error for gap_close_px > 16")
	}
	if _, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{SeedX: 5, SeedY: 5, ExpandPx: 9}); err == nil {
		t.Fatalf("expected error for expand_px > 8")
	}
	if _, err := FloodFillFromImage(context.Background(), img, FloodFillOptions{SeedX: 5, SeedY: 5, ExpandPx: -5}); err == nil {
		t.Fatalf("expected error for expand_px < -4")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := FloodFillFromImage(ctx, img, FloodFillOptions{SeedX: 5, SeedY: 5}); err == nil {
		t.Fatalf("expected error on cancelled context")
	}
}
