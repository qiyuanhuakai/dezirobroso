package pilot

import (
	"bytes"
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
)

func TestOcclusionAcrossCrowdedDrawing(t *testing.T) {
	shapes := make(map[string]Shape)
	mark := Mark{ID: "deck", Stage: Lineart, Path: "M 0 10 L 160 10 L 160 18 L 0 18 Z", Color: "#584332"}
	var hidden, visible []image.Point
	for i := range MaxOccludingShapes {
		id := fmt.Sprintf("figure-%d", i+1)
		x := i * 4
		shapes[id] = Shape{Path: fmt.Sprintf("M %d 8 L %d 8 L %d 20 L %d 20 Z", x, x+2, x+2, x)}
		mark.OccludedBy = append(mark.OccludedBy, id)
		hidden = append(hidden, image.Pt(x+1, 14))
		visible = append(visible, image.Pt(x+3, 14))
	}
	layers := []Layer{{ID: "deck-lines", Marks: []Mark{mark}}}
	rev, err := New().Revisions[0].RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	check := func(rev Revision, hidden, visible []image.Point) {
		t.Helper()
		img, err := RenderContext(t.Context(), rev, "lineart", "")
		if err != nil {
			t.Fatal(err)
		}
		points := append(slices.Clone(hidden), visible...)
		found, err := PickDrawingPixels(t.Context(), rev, points, PixelPickOptions{Mode: "lineart", Limit: 2, Scale: 1})
		if err != nil {
			t.Fatal(err)
		}
		for i, pt := range points {
			want := i >= len(hidden)
			if (img.NRGBAAt(pt.X, pt.Y).A != 0) != want || (len(found[i].Hits) != 0) != want {
				t.Fatalf("render and pick disagree with expected visibility at %v", pt)
			}
		}
	}
	check(rev, hidden, visible)
	last := mark.OccludedBy[len(mark.OccludedBy)-1]
	if !slices.Equal(rev.ShapeWriteIDs()[last], []string{last, "deck"}) {
		t.Fatal("last occluder must participate in dependency tracking")
	}
	// Move only the last figure. The stroke becomes visible at its old
	// location and is hidden at the new one.
	shapes[last] = Shape{Path: "M 145 8 L 147 8 L 147 20 L 145 20 Z"}
	moved, err := rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	movedHidden := slices.Clone(hidden)
	movedHidden[len(movedHidden)-1] = image.Pt(146, 14)
	check(moved, movedHidden, append(visible, hidden[len(hidden)-1]))
	var svg bytes.Buffer
	if _, err := WriteSVG(t.Context(), &svg, moved, "deck-lines", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	if strings.Count(svg.String(), `fill="#000000"`) != MaxOccludingShapes {
		t.Fatal("strict SVG dropped a figure mask")
	}
	shapes["extra-figure"] = shapes[last]
	layers[0].Marks[0].OccludedBy = append(mark.OccludedBy, "extra-figure")
	if _, err := moved.RebuildDrawing(shapes, layers); err == nil {
		t.Fatal("mask list longer than the documented limit was accepted")
	}
}

func TestOcclusionUsesUnionAndExportsVectorMask(t *testing.T) {
	const cable = "M 1 12 L 28 12 L 28 18 L 1 18 Z"
	shapes := map[string]Shape{
		"window": {Path: "M 4 10 L 26 10 L 26 20 L 4 20 Z"},
		"arm":    {Path: "M 8 10 L 15 10 L 15 20 L 8 20 Z"},
		"cuff":   {Path: "M 12 10 L 19 10 L 19 20 L 12 20 Z"},
	}
	mark := Mark{ID: "cable", Stage: Lineart, Path: cable, Color: "#82544e",
		Clip: "window", OccludedBy: []string{"arm", "cuff"}}
	layers := []Layer{{ID: "rigging", Marks: []Mark{mark}}}
	rev, err := New().Revisions[0].RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	img, err := RenderContext(t.Context(), rev, "full", "rigging")
	if err != nil {
		t.Fatal(err)
	}
	points := []image.Point{image.Pt(2, 15), image.Pt(5, 15), image.Pt(9, 15), image.Pt(13, 15), image.Pt(17, 15), image.Pt(23, 15)}
	picks, err := PickPixels(t.Context(), rev, points, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	for i, at := range points {
		visible := i == 1 || i == 5
		if (img.NRGBAAt(at.X, at.Y).A != 0) != visible || (len(picks[i].Hits) != 0) != visible {
			t.Fatalf("render and pick disagree with expected visibility at %v", at)
		}
	}
	if !slices.Equal(rev.ShapeWriteIDs()["cuff"], []string{"cuff", "cable"}) {
		t.Fatal("cable does not declare a dependency on the cuff")
	}
	var svg bytes.Buffer
	report, err := WriteSVG(t.Context(), &svg, rev, "rigging", SVGStrictVector)
	if err != nil || report.VectorCount != 1 || len(report.RasterizedParts) != 0 ||
		!strings.Contains(svg.String(), `mask="url(#occlusion-1)"`) ||
		strings.Count(svg.String(), `fill="#000000"`) != 2 {
		t.Fatalf("unexpected strict vector export: %+v, %v, %s", report, err, svg.String())
	}
	layers[0].Marks[0].OccludedBy = []string{"arm", "arm"}
	if _, err := rev.RebuildDrawing(shapes, layers); err == nil {
		t.Fatal("repeated occluder accepted")
	}
}
