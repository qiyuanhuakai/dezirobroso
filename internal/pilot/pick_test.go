package pilot

import (
	"image"
	"reflect"
	"testing"
)

func TestPickPixelPreservesPaintOrderAndHonorsClipping(t *testing.T) {
	const mask = "M 12 11 L 24 11 L 24 19 L 12 19 Z"
	const foreground = "M 16 11 L 22 11 L 22 19 L 16 19 Z"
	target := clipped("target", "mask", "M 10 10 L 30 10 L 30 20 L 10 20 Z", "#0000ff")
	target.Stage = Lineart
	rev, err := New().Revisions[0].RebuildDrawing(map[string]Shape{"mask": {Path: mask}}, []Layer{
		{ID: "target-layer", Name: "Target Drawing", Marks: []Mark{target}},
		{ID: "foreground-layer", Name: "Foreground Drawing", Marks: []Mark{
			paint("foreground", Shade, foreground, "#ff0000"),
		}},
		{ID: "reference", ReferenceOnly: true, Marks: []Mark{
			paint("reference-mark", Base, mask, "#ff00ff"),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	at := image.Pt(18, 12)
	pick, err := PickPixel(ctx, rev, at, 5, false)
	if err != nil || len(pick.Hits) != 1 || pick.Hits[0].Object.ID != "foreground" ||
		pick.Hits[0].AlphaQ16 != 65535 || pick.Truncated {
		t.Fatalf("wrong visible pick: %+v, %v", pick, err)
	}
	scaled := []image.Point{at.Mul(2), image.Pt(55, 25)}
	line, err := PickDrawingPixels(ctx, rev, scaled, PixelPickOptions{Mode: "lineart", Scale: 2, Limit: 1})
	if err != nil || len(line) != 2 || len(line[0].Hits) != 1 || line[0].Hits[0].Object.ID != "target" ||
		line[0].XY != [2]int{36, 24} || len(line[1].Hits) != 0 {
		t.Fatalf("wrong lineart pick at 2x: %+v, %v", line, err)
	}
	pick, err = PickPixel(ctx, rev, at, 5, true)
	if err != nil || len(pick.Hits) != 2 || pick.Hits[0].Object.ID != "foreground" ||
		pick.Hits[1].Object.ID != "target" || !pick.Hits[1].CoveredByOpaque ||
		pick.Hits[1].Object.ClipShape != "mask" || pick.Hits[1].LayerName != "Target Drawing" {
		t.Fatalf("wrong occlusion stack: %+v, %v", pick, err)
	}
	pick, err = PickPixel(ctx, rev, at, 1, true)
	if err != nil || !pick.Truncated || len(pick.Hits) != 1 {
		t.Fatalf("wrong truncation: %+v, %v", pick, err)
	}
	pick, err = PickPixel(ctx, rev, image.Pt(27, 12), 5, true)
	if err != nil || len(pick.Hits) != 0 {
		t.Fatalf("picked a stroke outside its clip: %+v, %v", pick, err)
	}
	points := []image.Point{at, image.Pt(27, 12), image.Pt(14, 12), at}
	for _, include := range []bool{true, false} {
		for _, limit := range []int{1, 5} {
			batch, err := PickPixels(ctx, rev, points, limit, include)
			if err != nil {
				t.Fatal(err)
			}
			for i, point := range points {
				single, err := PickPixel(ctx, rev, point, limit, include)
				if err != nil || !reflect.DeepEqual(batch[i], single) {
					t.Fatalf("batch point %v differs from single pick: %+v vs %+v (%v)", point, batch[i], single, err)
				}
			}
		}
	}
}

func TestPickedAlphaMatchesCanonicalStrokeAndDryGrains(t *testing.T) {
	canvas := image.Pt(520, 40)
	clip := "M 200.2 10 L 207 10 L 207 30 L 200.2 30 Z"
	ops := []Operation{
		{ID: "stroke", Color: "#b070b0", Stroke: 2.5, ClipPath: clip,
			Path: "M 196.1 18 C 200.8 17 204.1 9 208.9 19 L 208.8 23 L 196.1 21 Z"},
		{ID: "dry", Color: "#bb2288", Path: dryEmptyPath, DryBinding: "sample", ClipPath: clip,
			DryGrains: []DryGrain{
				{X: 200*256 + 64, Y: 19*256 + 128, Radius: 232, Opacity: 32000},
				{X: 200*256 + 164, Y: 19*256 + 128, Radius: 216, Opacity: 18000},
			}},
	}
	points := []image.Point{{X: 199, Y: 19}, {X: 200, Y: 19}, {X: 200, Y: 20}, {X: 205, Y: 18}, {X: 209, Y: 18}}
	for _, original := range ops {
		op := original
		op.ID += "-occluded"
		op.OcclusionPaths = []string{
			"M 200.35 18 L 200.58 18 L 200.58 21 L 200.35 21 Z",
			"M 203 16 L 206 16 L 206 20 L 203 20 Z",
		}
		ops = append(ops, op)
	}
	sampler := pixelSampler{canvas: canvas, points: points, done: make([]bool, len(points)), clips: make(map[string][]uint16)}
	alphas := make([]uint16, len(points))
	var pass rasterPass
	for _, op := range ops {
		drawn := image.NewRGBA64(image.Rectangle{Max: canvas})
		if err := pass.drawOperation(t.Context(), drawn, op); err != nil {
			t.Fatal(err)
		}
		if err := sampler.operationAlpha(op, alphas); err != nil {
			t.Fatal(err)
		}
		sawPartial := false
		for i, at := range points {
			want := drawn.RGBA64At(at.X, at.Y).A
			got := alphas[i]
			if got != want {
				t.Fatalf("%s at %v: got %d, want %d", op.ID, at, got, want)
			}
			sawPartial = sawPartial || got > 0 && got < 65535
		}
		if !sawPartial {
			t.Fatalf("fixture did not exercise fractional alpha for %s", op.ID)
		}
	}
}
