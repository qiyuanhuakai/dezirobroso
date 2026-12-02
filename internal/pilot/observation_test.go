package pilot

import (
	"image"
	"slices"
	"testing"
)

func TestObservationUsesPaintOrderAndExcludesReferenceCover(t *testing.T) {
	const mask = "M 12 11 L 24 11 L 24 19 L 12 19 Z"
	const cover = "M 16 11 L 22 11 L 22 19 L 16 19 Z"
	rev := New().Revisions[0]
	rev, err := rev.RebuildDrawing(map[string]Shape{"mask": {Path: mask}}, []Layer{
		{ID: "drawing", Name: "Drawing", Marks: []Mark{
			clipped("target", "mask", "M 10 10 L 30 10 L 30 20 L 10 20 Z", "#0000ff"),
			paint("foreground", Shade, cover, "#ff0000"),
		}},
		{ID: "reference", Name: "Reference", ReferenceOnly: true, Marks: []Mark{
			paint("reference-paint", Base, mask, "#ff00ff"),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := Observe(t.Context(), rev, Scope{Kind: "mark", ID: "target"})
	if err != nil {
		t.Fatal(err)
	}
	o := target.Occlusion
	if target.Bounds != image.Rect(12, 11, 24, 19) || o == nil || o.CoveragePixels != 96 ||
		o.OpaqueOverdraw != 48 || o.TranslucentOverlay != 0 ||
		!slices.Equal(o.CoveringLayers, []LayerCoverage{{LayerID: "drawing", OverlapPixels: 48}}) {
		t.Fatalf("wrong bounds or cover from a later mark: %v %+v", target.Bounds, target.Occlusion)
	}
	if isolated, composite := target.Isolated.NRGBAAt(17, 12), target.Full.NRGBAAt(17, 12); isolated.B != 255 || composite.R != 255 || composite.B != 0 {
		t.Fatalf("wrong isolated or composite pixel: %v %v", isolated, composite)
	}
	layer, err := Observe(t.Context(), rev, Scope{Kind: "layer", ID: "drawing"})
	if err != nil || layer.Occlusion == nil || layer.Occlusion.OpaqueOverdraw != 0 {
		t.Fatalf("layer coverage counted its own marks or reference: %+v, %v", layer.Occlusion, err)
	}
	shape, err := Observe(t.Context(), rev, Scope{Kind: "shape", ID: "mask"})
	if err != nil {
		t.Fatal(err)
	}
	if shape.Occlusion != nil || shape.Bounds != target.Bounds ||
		!slices.Equal(shape.Object.WriteIDs, []string{"mask", "target"}) ||
		!slices.Equal(shape.Object.Uses, []ShapeUse{{LayerID: "drawing", MarkID: "target", Mask: true}}) {
		t.Fatalf("wrong mask bounds or dependencies: %v %+v", shape.Bounds, shape.Object)
	}
}
