package pilot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"image"
	"math"
	"strings"
	"testing"
)

func buildV041TestRevision(t *testing.T, width, height int, shapes map[string]Shape, layers []Layer) Revision {
	t.Helper()
	rev := Revision{
		ID:      "r001",
		Width:   width,
		Height:  height,
		Profile: RenderProfile,
		Brief:   Brief{Title: "v041-basics", Prompt: "test basic primitives"},
	}
	rebuilt, err := rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	if err := rebuilt.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return rebuilt
}

func assertZeroPixelDiff(t *testing.T, label string, a, b *image.NRGBA) {
	t.Helper()
	if a.Bounds() != b.Bounds() {
		t.Fatalf("%s: bounds mismatch %v vs %v", label, a.Bounds(), b.Bounds())
	}
	diffs := 0
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			diffs++
		}
	}
	if diffs != 0 {
		t.Fatalf("%s: expected 0 pixel diff, got %d differing channel bytes", label, diffs)
	}
}

func TestV041BlendEraseMarkAndLayerScoping(t *testing.T) {
	ctx := context.Background()
	half := uint16(32768)
	rev := buildV041TestRevision(t, 64, 64, nil, []Layer{
		{
			ID:   "bg",
			Name: "Background",
			Marks: []Mark{
				{ID: "bg-fill", Stage: Base, Path: "M 0 0 L 64 0 L 64 64 L 0 64 Z", Color: "#2266cc"},
			},
		},
		{
			ID:   "fg",
			Name: "Foreground",
			Marks: []Mark{
				{ID: "fg-fill", Stage: Base, Path: "M 8 8 L 56 8 L 56 56 L 8 56 Z", Color: "#ee3322"},
				// Full-strength mark eraser punches a hole in fg ONLY, revealing blue bg beneath!
				{ID: "fg-erase", Stage: Base, Path: "M 16 16 L 32 16 L 32 32 L 16 32 Z", Color: "", BlendMode: BlendErase},
				// Half-strength mark eraser softens fg over [36..48, 16..32].
				{ID: "fg-soft-erase", Stage: Base, Path: "M 36 16 L 48 16 L 48 32 L 36 32 Z", Color: "#000000", BlendMode: BlendErase, Opacity: &half},
			},
		},
		{
			ID:        "global-eraser",
			Name:      "Global Eraser",
			BlendMode: BlendErase,
			Marks: []Mark{
				// Layer-level eraser punches through ALL layers below (fg AND bg)!
				{ID: "punch-all", Stage: Base, Path: "M 20 40 L 44 40 L 44 52 L 20 52 Z", Color: "#ffffff"},
			},
		},
	})

	img, err := RenderContext(ctx, rev, "full", "")
	if err != nil {
		t.Fatalf("RenderContext: %v", err)
	}

	// Untouched foreground pixel: solid red (#ee3322).
	if got := img.NRGBAAt(12, 12); got.R != 0xee || got.G != 0x33 || got.B != 0x22 || got.A != 255 {
		t.Fatalf("untouched fg pixel = %+v, want red #ee3322", got)
	}
	// Mark-level erased pixel: fg erased, bg (#2266cc) untouched!
	if got := img.NRGBAAt(24, 24); got.R != 0x22 || got.G != 0x66 || got.B != 0xcc || got.A != 255 {
		t.Fatalf("mark-erased pixel = %+v, want blue bg #2266cc", got)
	}
	// Soft mark-erased pixel: ~50% red over blue -> mixed purple with A=255.
	soft := img.NRGBAAt(42, 24)
	if soft.A != 255 || soft.R < 0x70 || soft.R > 0xa0 || soft.B < 0x60 || soft.B > 0x90 {
		t.Fatalf("soft-erased pixel = %+v, expected blended red+blue", soft)
	}
	// Layer-level erased pixel: punched all the way to transparent!
	if got := img.NRGBAAt(30, 46); got.A != 0 {
		t.Fatalf("layer-erased pixel = %+v, want transparent A=0", got)
	}

	// Progressive replay at t=1.0 must have 0-pixel-diff!
	frameFull := ProgressiveFrameFromRevision(rev, 1, 1.0)
	progFull, err := RenderProgressive(ctx, frameFull)
	if err != nil {
		t.Fatalf("RenderProgressive t=1: %v", err)
	}
	assertZeroPixelDiff(t, "blend-erase progressive t=1.0", img, progFull)

	// Intermediate progress must render cleanly.
	if _, err := RenderProgressive(ctx, ProgressiveFrameFromRevision(rev, 1, 0.5)); err != nil {
		t.Fatalf("RenderProgressive t=0.5: %v", err)
	}

	// ORA export must map BlendErase layer to svg:dst-out.
	var oraBuf bytes.Buffer
	if err := WriteORAContext(ctx, &oraBuf, rev); err != nil {
		t.Fatalf("WriteORAContext: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(oraBuf.Bytes()), int64(oraBuf.Len()))
	if err != nil {
		t.Fatalf("open ORA zip: %v", err)
	}
	foundDstOut := false
	for _, f := range zr.File {
		if f.Name == "stack.xml" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			var doc oraImage
			if err := xml.NewDecoder(rc).Decode(&doc); err != nil {
				t.Fatal(err)
			}
			rc.Close()
			for _, item := range doc.Stacks[0].Items {
				if item.Name == "Global Eraser" && item.CompositeOp == "svg:dst-out" {
					foundDstOut = true
				}
			}
		}
	}
	if !foundDstOut {
		t.Fatal("ORA stack.xml missing composite-op=\"svg:dst-out\" for erase layer")
	}

	// SVG export: strict-vector must require hybrid; hybrid must succeed and rasterize erase layers.
	var strictBuf bytes.Buffer
	if _, err := WriteSVG(ctx, &strictBuf, rev, "", SVGStrictVector); err == nil || !strings.Contains(err.Error(), "E_SVG_RASTER_REQUIRED") {
		t.Fatalf("strict SVG expected E_SVG_RASTER_REQUIRED, got %v", err)
	}
	var hybridBuf bytes.Buffer
	svgRep, err := WriteSVG(ctx, &hybridBuf, rev, "", SVGHybrid)
	if err != nil {
		t.Fatalf("hybrid SVG failed: %v", err)
	}
	if len(svgRep.RasterizedParts) < 2 {
		t.Fatalf("hybrid SVG expected >=2 rasterized erase layers, got %+v", svgRep.RasterizedParts)
	}
}

func TestV041LayerHiddenVisibility(t *testing.T) {
	ctx := context.Background()
	rev := buildV041TestRevision(t, 48, 48, nil, []Layer{
		{
			ID:   "visible-base",
			Name: "Visible Base",
			Marks: []Mark{
				{ID: "base-rect", Stage: Base, Path: "M 0 0 L 48 0 L 48 48 L 0 48 Z", Color: "#33aa44"},
			},
		},
		{
			ID:     "hidden-top",
			Name:   "Hidden Top",
			Hidden: true,
			Marks: []Mark{
				{ID: "top-rect", Stage: Base, Path: "M 10 10 L 38 10 L 38 38 L 10 38 Z", Color: "#ff2200"},
			},
		},
	})

	// Default full composite skips hidden layer.
	full, err := RenderContext(ctx, rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := full.NRGBAAt(24, 24); got.R != 0x33 || got.G != 0xaa || got.B != 0x44 || got.A != 255 {
		t.Fatalf("default composite showed hidden layer: %+v", got)
	}

	// Explicit -layer ID still renders hidden layer.
	isolated, err := RenderContext(ctx, rev, "full", "hidden-top")
	if err != nil {
		t.Fatal(err)
	}
	if got := isolated.NRGBAAt(24, 24); got.R != 0xff || got.G != 0x22 || got.B != 0x00 || got.A != 255 {
		t.Fatalf("explicit hidden layer render failed: %+v", got)
	}

	// Progressive replay skips hidden layer and matches default composite 0-diff.
	prog, err := RenderProgressive(ctx, ProgressiveFrameFromRevision(rev, 1, 1.0))
	if err != nil {
		t.Fatal(err)
	}
	assertZeroPixelDiff(t, "hidden layer progressive t=1.0", full, prog)

	// Pick skips hidden layer.
	picks, err := PickDrawingPixels(ctx, rev, []image.Point{{X: 24, Y: 24}}, PixelPickOptions{
		Mode: "full", Scale: 1, Limit: 8, IncludeOccluded: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(picks[0].Hits) != 1 || picks[0].Hits[0].Object.ID != "base-rect" {
		t.Fatalf("pick should skip hidden layer, got %+v", picks[0].Hits)
	}

	// ORA preserves visibility="hidden".
	var oraBuf bytes.Buffer
	if err := WriteORAContext(ctx, &oraBuf, rev); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(oraBuf.Bytes()), int64(oraBuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	foundHiddenORA := false
	for _, f := range zr.File {
		if f.Name == "stack.xml" {
			rc, _ := f.Open()
			var doc oraImage
			_ = xml.NewDecoder(rc).Decode(&doc)
			rc.Close()
			for _, item := range doc.Stacks[0].Items {
				if item.Name == "Hidden Top" && item.Visibility == "hidden" {
					foundHiddenORA = true
				}
			}
		}
	}
	if !foundHiddenORA {
		t.Fatal("ORA stack.xml did not mark Hidden Top visibility=\"hidden\"")
	}

	// PSD preserves Hidden: true (flag 0x02).
	var psdBuf bytes.Buffer
	psdRep, err := WritePSD(ctx, &psdBuf, rev)
	if err != nil {
		t.Fatal(err)
	}
	foundHiddenPSD := false
	for _, l := range psdRep.Layers {
		if l.LayerID == "hidden-top" && l.Hidden {
			foundHiddenPSD = true
		}
	}
	if !foundHiddenPSD {
		t.Fatalf("PSD report missing Hidden=true for hidden-top: %+v", psdRep.Layers)
	}

	// SVG hides hidden layer in full export.
	var svgBuf bytes.Buffer
	if _, err := WriteSVG(ctx, &svgBuf, rev, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(svgBuf.String(), `display:none`) {
		t.Fatal("SVG export missing display:none for hidden layer")
	}
}

func TestV041SVGArcCommandAndPrimitives(t *testing.T) {
	ctx := context.Background()

	// Circle constructed from two SVG A semicircular arcs centered at (32,32) radius 20.
	arcCircle := "M 12 32 A 20 20 0 1 0 52 32 A 20 20 0 1 0 12 32 Z"
	editable, err := ParseEditablePath(arcCircle)
	if err != nil {
		t.Fatalf("ParseEditablePath(arc): %v", err)
	}
	if len(editable) < 4 {
		t.Fatalf("expected cubic segments from arc conversion, got %d", len(editable))
	}
	// Verify transforms work seamlessly on A-command paths.
	if _, err := TranslatePath(arcCircle, 4, -2); err != nil {
		t.Fatalf("TranslatePath(arc): %v", err)
	}
	if _, err := ScalePath(arcCircle, PathPoint{32, 32}, 1.2, 0.8); err != nil {
		t.Fatalf("ScalePath(arc): %v", err)
	}
	if _, err := RotatePath(arcCircle, PathPoint{32, 32}, 30); err != nil {
		t.Fatalf("RotatePath(arc): %v", err)
	}
	if _, err := FlipPath(arcCircle, "horizontal", PathPoint{32, 32}); err != nil {
		t.Fatalf("FlipPath(arc): %v", err)
	}
	if _, err := OffsetPath(arcCircle, 3, "round"); err != nil {
		t.Fatalf("OffsetPath(arc): %v", err)
	}

	// Invalid arc flags rejected.
	if _, err := parseContours("M 0 0 A 10 10 0 2 0 20 0 Z", false); err == nil {
		t.Fatal("expected error for invalid large-arc-flag=2")
	}

	// All 5 PrimitiveShape kinds compile automatically when Path == "".
	shapes := map[string]Shape{
		"p-rect":    {Primitive: &PrimitiveShape{Kind: PrimitiveRect, X: 4, Y: 4, Width: 20, Height: 16, RX: 4, RY: 4}},
		"p-circle":  {Primitive: &PrimitiveShape{Kind: PrimitiveCircle, X: 48, Y: 16, Radius: 10}},
		"p-ellipse": {Primitive: &PrimitiveShape{Kind: PrimitiveEllipse, X: 18, Y: 44, RX: 12, RY: 7, Angle: 25}},
		"p-poly":    {Primitive: &PrimitiveShape{Kind: PrimitivePolygon, X: 48, Y: 44, Radius: 10, Sides: 6}},
		"p-star":    {Primitive: &PrimitiveShape{Kind: PrimitiveStar, X: 80, Y: 32, Radius: 14, InnerRadius: 6, Sides: 5, Angle: 10}},
	}
	rev := buildV041TestRevision(t, 100, 64, shapes, []Layer{
		{
			ID:   "shapes",
			Name: "Shapes",
			Marks: []Mark{
				{ID: "m-rect", Stage: Base, Source: "p-rect", Color: "#dd4444"},
				{ID: "m-circle", Stage: Base, Source: "p-circle", Color: "#44dd44"},
				{ID: "m-ellipse", Stage: Base, Source: "p-ellipse", Color: "#4444dd"},
				{ID: "m-poly", Stage: Base, Source: "p-poly", Color: "#dddd44"},
				{ID: "m-star", Stage: Base, Source: "p-star", Color: "#dd44dd"},
				{ID: "m-arc", Stage: Lineart, Path: arcCircle, Color: "#111111", Stroke: 2},
			},
		},
	})

	// Determinism check: compiling again yields identical paths.
	for id, sh := range rev.Shapes {
		if sh.Path == "" {
			t.Fatalf("shape %q did not compile Path", id)
		}
		again, err := sh.Primitive.CompilePath()
		if err != nil || again != sh.Path {
			t.Fatalf("primitive %q non-deterministic: %v", id, err)
		}
	}

	img, err := RenderContext(ctx, rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	// Spot-check centers of each compiled primitive!
	if img.NRGBAAt(14, 12).A != 255 {
		t.Fatal("rect center should be opaque")
	}
	if img.NRGBAAt(48, 16).A != 255 {
		t.Fatal("circle center should be opaque")
	}
	if img.NRGBAAt(18, 44).A != 255 {
		t.Fatal("ellipse center should be opaque")
	}
	if img.NRGBAAt(48, 44).A != 255 {
		t.Fatal("polygon center should be opaque")
	}
	if img.NRGBAAt(80, 32).A != 255 {
		t.Fatal("star center should be opaque")
	}

	// Progressive t=1.0 zero-pixel-diff and SVG strict-vector support.
	prog, err := RenderProgressive(ctx, ProgressiveFrameFromRevision(rev, 1, 1.0))
	if err != nil {
		t.Fatal(err)
	}
	assertZeroPixelDiff(t, "primitives + arc progressive t=1.0", img, prog)
	var svgBuf bytes.Buffer
	if _, err := WriteSVG(ctx, &svgBuf, rev, "", SVGStrictVector); err != nil {
		t.Fatalf("WriteSVG strict-vector with primitives+arc: %v", err)
	}

	// Validation bounds checks.
	badPrims := []PrimitiveShape{
		{Kind: "triangle"},
		{Kind: PrimitivePolygon, X: 10, Y: 10, Radius: 10, Sides: 2},
		{Kind: PrimitivePolygon, X: 10, Y: 10, Radius: 10, Sides: 65},
		{Kind: PrimitiveStar, X: 10, Y: 10, Radius: 10, InnerRadius: 10, Sides: 5},
		{Kind: PrimitiveCircle, X: 10, Y: 10, Radius: 0},
		{Kind: PrimitiveRect, X: 10, Y: 10, Width: -5, Height: 10},
	}
	for i, bp := range badPrims {
		if err := bp.Validate(); err == nil {
			t.Fatalf("bad primitive %d (%+v) should fail validation", i, bp)
		}
	}
}

func TestV041PressureOpacityAndProgressiveZeroDiff(t *testing.T) {
	ctx := context.Background()

	// Verify backward compatibility: OpacityPressure=false yields no spans and identical binding.
	plain := PressureStroke{
		Brush: PressureBrush, CoordinateSpace: "document", PressureMode: "explicit",
		Sampling: PressureSampling, MaxWidth: 12,
		Samples: []PressureSample{{10, 32, 0.2}, {110, 32, 1.0}},
	}
	plainPath, plainSpans, err := plain.outlineWithSpans()
	if err != nil {
		t.Fatal(err)
	}
	if len(plainSpans) != 0 {
		t.Fatalf("plain pressure stroke should have 0 spans, got %d", len(plainSpans))
	}
	b1, _ := plain.binding(plainPath)
	b2, _ := plain.bindingWithSpans(plainPath, plainSpans)
	if b1 != b2 {
		t.Fatalf("backward-compat binding mismatch: %s vs %s", b1, b2)
	}

	// Variable opacity pressure stroke from low pressure (x=16, p=0.2) to high pressure (x=112, p=1.0).
	rev := buildV041TestRevision(t, 128, 64, nil, []Layer{
		{
			ID:   "ink",
			Name: "Ink",
			Marks: []Mark{
				{
					ID:    "pressure-op",
					Stage: Lineart,
					Color: "#112233",
					Pressure: &PressureStroke{
						Brush:           PressureBrush,
						CoordinateSpace: "document",
						PressureMode:    "explicit",
						Sampling:        PressureSampling,
						MaxWidth:        16,
						OpacityPressure: true,
						OpacityMin:      0.1,
						OpacityCurve:    1.0,
						Samples: []PressureSample{
							{16, 32, 0.2},
							{64, 32, 0.6},
							{112, 32, 1.0},
						},
					},
				},
			},
		},
	})

	if len(rev.Frozen[0].PressureSpans) < 5 {
		t.Fatalf("expected multiple quantized PressureSpans, got %d", len(rev.Frozen[0].PressureSpans))
	}

	img, err := RenderContext(ctx, rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	aLow := img.NRGBAAt(16, 32).A
	aMid := img.NRGBAAt(64, 32).A
	aHigh := img.NRGBAAt(112, 32).A
	// Expected opacity ~ 0.1 + 0.9*p: at p=0.2 -> 0.28 (~71), p=0.6 -> 0.64 (~163), p=1.0 -> 1.0 (255).
	if !(aLow > 50 && aLow < 95 && aMid > 140 && aMid < 185 && aHigh == 255) {
		t.Fatalf("unexpected pressure-opacity ramp: low=%d mid=%d high=%d", aLow, aMid, aHigh)
	}
	// Monotonic non-beading check along the centerline from x=16 to x=112.
	prevA := aLow
	for x := 17; x <= 112; x++ {
		cur := img.NRGBAAt(x, 32).A
		if int(cur) < int(prevA)-2 {
			t.Fatalf("non-monotonic/beading alpha drop at x=%d: prev=%d cur=%d", x, prevA, cur)
		}
		prevA = cur
	}

	// Progressive t=1.0 MUST be 0-pixel-diff!
	prog1, err := RenderProgressive(ctx, ProgressiveFrameFromRevision(rev, 1, 1.0))
	if err != nil {
		t.Fatal(err)
	}
	assertZeroPixelDiff(t, "pressure-opacity progressive t=1.0", img, prog1)

	// Partial progress t=0.5 should paint left half and leave x=112 transparent.
	progHalf, err := RenderProgressive(ctx, ProgressiveFrameFromRevision(rev, 1, 0.5))
	if err != nil {
		t.Fatal(err)
	}
	if progHalf.NRGBAAt(16, 32).A == 0 || progHalf.NRGBAAt(112, 32).A != 0 {
		t.Fatalf("partial pressure-opacity progress wrong: startA=%d endA=%d", progHalf.NRGBAAt(16, 32).A, progHalf.NRGBAAt(112, 32).A)
	}

	// Pick alpha reflects pressure opacity accurately.
	picks, err := PickDrawingPixels(ctx, rev, []image.Point{{16, 32}, {112, 32}}, PixelPickOptions{
		Mode: "full", Scale: 1, Limit: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(picks[0].Hits) != 1 || len(picks[1].Hits) != 1 || picks[0].Hits[0].AlphaQ16 >= picks[1].Hits[0].AlphaQ16 {
		t.Fatalf("pick alpha should reflect opacity ramp: low=%+v high=%+v", picks[0].Hits, picks[1].Hits)
	}
}

func TestV041FlipPathAndOffsetPath(t *testing.T) {
	// FlipPath horizontal & vertical round-trip.
	orig := "M 10 20 L 30 20 C 35 25 35 35 30 40 L 10 40 Z"
	flippedH, err := FlipPath(orig, "horizontal", PathPoint{50, 50})
	if err != nil {
		t.Fatal(err)
	}
	epH, err := ParseEditablePath(flippedH)
	if err != nil {
		t.Fatal(err)
	}
	// M (10,20) mirrored across x=50 -> (90,20).
	if epH[0].Points[0].X != 90 || epH[0].Points[0].Y != 20 {
		t.Fatalf("horizontal flip M = %+v, want (90,20)", epH[0].Points[0])
	}
	backH, err := FlipPath(flippedH, "x", PathPoint{50, 50})
	if err != nil {
		t.Fatal(err)
	}
	epOrig, _ := ParseEditablePath(orig)
	epBack, _ := ParseEditablePath(backH)
	if epOrig.String() != epBack.String() {
		t.Fatalf("double horizontal flip mismatch: %q vs %q", epOrig.String(), epBack.String())
	}

	flippedV, err := FlipPath(orig, "vertical", PathPoint{50, 50})
	if err != nil {
		t.Fatal(err)
	}
	epV, _ := ParseEditablePath(flippedV)
	// M (10,20) mirrored across y=50 -> (10,80).
	if epV[0].Points[0].X != 10 || epV[0].Points[0].Y != 80 {
		t.Fatalf("vertical flip M = %+v, want (10,80)", epV[0].Points[0])
	}

	// OffsetPath on closed square [20..40, 20..40] (20x20, area 400).
	sq := "M 20 20 L 40 20 L 40 40 L 20 40 Z"
	expanded, err := OffsetPath(sq, 5, "miter")
	if err != nil {
		t.Fatalf("OffsetPath expand miter: %v", err)
	}
	segsExp, err := parsePath(expanded)
	if err != nil {
		t.Fatal(err)
	}
	contoursExp, _ := flattenContours(segsExp)
	// Miter expand by +5 turns 20x20 into 30x30 (area 900).
	if area := math.Abs(polygonSignedArea(contoursExp[0].points)); math.Abs(area-900) > 1.0 {
		t.Fatalf("miter expand area = %v, want 900", area)
	}

	inset, err := OffsetPath(sq, -4, "miter")
	if err != nil {
		t.Fatalf("OffsetPath inset miter: %v", err)
	}
	segsIn, _ := parsePath(inset)
	contoursIn, _ := flattenContours(segsIn)
	// Miter inset by -4 turns 20x20 into 12x12 (area 144).
	if area := math.Abs(polygonSignedArea(contoursIn[0].points)); math.Abs(area-144) > 1.0 {
		t.Fatalf("miter inset area = %v, want 144", area)
	}

	// Bevel & round joins on expand.
	for _, join := range []string{"bevel", "round"} {
		out, err := OffsetPath(sq, 5, join)
		if err != nil {
			t.Fatalf("OffsetPath %s: %v", join, err)
		}
		if _, err := parsePath(out); err != nil {
			t.Fatalf("OffsetPath %s produced invalid closed path: %v", join, err)
		}
	}

	// Excessive inset that collapses square must return error.
	if _, err := OffsetPath(sq, -15, "miter"); err == nil {
		t.Fatal("expected error when inset collapses contour")
	}

	// Open polyline parallel offset.
	open := "M 10 20 L 50 20"
	openOff, err := OffsetPath(open, 5, "round")
	if err != nil {
		t.Fatalf("OffsetPath open: %v", err)
	}
	epOpen, err := ParseEditablePath(openOff)
	if err != nil || len(epOpen) != 2 || epOpen[0].Kind != "M" || epOpen[1].Kind != "L" {
		t.Fatalf("unexpected open offset path: %q (%v)", openOff, err)
	}
	// Left normal of +X in Y-down is (0, -1) -> y shifts from 20 to 15.
	if math.Abs(float64(epOpen[0].Points[0].Y-15)) > 0.01 {
		t.Fatalf("open offset Y = %v, want 15", epOpen[0].Points[0].Y)
	}
}

func TestV041PickSampleColor(t *testing.T) {
	ctx := context.Background()
	rev := buildV041TestRevision(t, 40, 40, nil, []Layer{
		{
			ID:   "blocks",
			Name: "Blocks",
			Marks: []Mark{
				// Left half red (#ff0000), right half blue (#0000ff), bottom transparent.
				{ID: "left", Stage: Base, Path: "M 0 0 L 20 0 L 20 20 L 0 20 Z", Color: "#ff0000"},
				{ID: "right", Stage: Base, Path: "M 20 0 L 40 0 L 40 20 L 20 20 Z", Color: "#0000ff"},
			},
		},
	})

	// Radius 0 exact pixel sampling.
	picks, err := PickDrawingPixels(ctx, rev, []image.Point{{10, 10}, {30, 10}, {10, 30}}, PixelPickOptions{
		Mode: "full", Scale: 1, Limit: 4, SampleColor: true, SampleRadius: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if picks[0].Color == nil || picks[0].Color.Hex != "#ff0000" || picks[0].Color.RGBA != [4]uint8{255, 0, 0, 255} {
		t.Fatalf("left exact color = %+v, want #ff0000", picks[0].Color)
	}
	if picks[1].Color == nil || picks[1].Color.Hex != "#0000ff" || picks[1].Color.RGBA != [4]uint8{0, 0, 255, 255} {
		t.Fatalf("right exact color = %+v, want #0000ff", picks[1].Color)
	}
	if picks[2].Color == nil || picks[2].Color.RGBA != [4]uint8{0, 0, 0, 0} {
		t.Fatalf("transparent exact color = %+v, want [0 0 0 0]", picks[2].Color)
	}

	// Radius 2 on boundary pixel (20, 10): 3x5 blue cols (x=20,21,22) and 2x5 red cols (x=18,19).
	// Exact pixel at (20,10) is blue (#0000ff); mean across 5x5 is 2/5 red (102), 3/5 blue (153), A=255.
	meanPicks, err := PickDrawingPixels(ctx, rev, []image.Point{{20, 10}}, PixelPickOptions{
		Mode: "full", Scale: 1, Limit: 4, SampleColor: true, SampleRadius: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := meanPicks[0].Color
	if c == nil || c.Hex != "#0000ff" || c.MeanRGBA[0] != 102 || c.MeanRGBA[1] != 0 || c.MeanRGBA[2] != 153 || c.MeanRGBA[3] != 255 {
		t.Fatalf("boundary mean color = %+v, want exact=#0000ff mean=[102 0 153 255]", c)
	}

	// SampleRadius out of bounds rejected.
	if _, err := PickDrawingPixels(ctx, rev, []image.Point{{10, 10}}, PixelPickOptions{
		Mode: "full", Scale: 1, Limit: 4, SampleColor: true, SampleRadius: 17,
	}); err == nil {
		t.Fatal("expected error for SampleRadius > 16")
	}
}
