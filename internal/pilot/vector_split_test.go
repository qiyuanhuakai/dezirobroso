package pilot

import (
	"context"
	"strings"
	"testing"

	"dezirobroso/internal/jointcap"
)

func makeVectorTestRevision() Revision {
	rev := New().Revisions[0]
	rev.Width = 200
	rev.Height = 200
	rev.Brief.Anchors = nil
	rev.Brief.Guides = nil
	rev.Groups = []LayerGroup{
		{ID: "outfit", Name: "outfit"},
		{ID: "hair", Name: "hair"},
	}
	rev.Shapes = map[string]Shape{
		"leg-shape": {Path: "M 80 30 L 120 30 L 120 170 L 80 170 Z"},
	}
	rev.Layers = []Layer{
		{
			ID:   "face-base",
			Name: "face-base",
			Marks: []Mark{
				{ID: "face-fill", Stage: Base, Path: "M 60 10 L 140 10 L 140 80 L 60 80 Z", Color: "#fbe8dc"},
			},
		},
		{
			ID:   "neck",
			Name: "neck",
			Marks: []Mark{
				{ID: "neck-fill", Stage: Base, Path: "M 85 50 L 115 50 L 115 110 L 85 110 Z", Color: "#f2d2c0"},
			},
		},
		{
			ID:    "left-leg",
			Name:  "left-leg",
			Group: "outfit",
			Marks: []Mark{
				{ID: "leg-base", Stage: Base, Source: "leg-shape", Path: "M 80 30 L 120 30 L 120 170 L 80 170 Z", Color: "#f2d2c0"},
				{ID: "leg-shade", Stage: Shade, Path: "M 80 30 L 96 30 L 96 170 L 80 170 Z", Clip: "leg-shape", Color: "#d8b0a0"},
			},
		},
		{
			ID:    "fringe-center",
			Name:  "fringe-center",
			Group: "hair",
			Marks: []Mark{
				{ID: "fc-1", Stage: Base, Path: "M 30 20 L 170 20 L 170 70 L 30 70 Z", Color: "#6a4c4e"},
			},
		},
		{
			ID:   "dual-items",
			Name: "dual-items",
			Marks: []Mark{
				{ID: "item-l", Stage: Base, Path: "M 10 10 L 40 10 L 40 40 L 10 40 Z", Color: "#ff8899"},
				{ID: "item-r", Stage: Base, Path: "M 120 120 L 160 120 L 160 160 L 120 160 Z", Color: "#8899ff"},
			},
		},
	}
	rev.Frozen = nil
	if err := rev.freezeAll(); err != nil {
		panic(err)
	}
	return rev
}

func assertPureVectorChildren(t *testing.T, res *VectorSplitResult) {
	t.Helper()
	if len(res.Children) == 0 {
		t.Fatalf("expected non-empty children")
	}
	for _, ch := range res.Children {
		if len(ch.Marks) == 0 {
			t.Fatalf("child %q has zero marks", ch.ID)
		}
		for _, m := range ch.Marks {
			if m.Image != nil {
				t.Fatalf("child %q mark %q unexpectedly contains raster Image", ch.ID, m.ID)
			}
		}
	}
}

func TestPlanVectorSplitModes(t *testing.T) {
	ctx := context.Background()
	rev := makeVectorTestRevision()

	// 1. Capsule (mask mode with crease)
	capOpts := jointcap.DefaultOptions()
	capOpts.Kind = jointcap.JointKnee
	capOpts.GenerateCrease = true
	capRes, err := PlanVectorSplit(ctx, rev, VectorSplitOptions{
		Target:   "left-leg",
		Mode:     VectorSplitCapsule,
		ClipMode: VectorClipMask,
		Capsule:  capOpts,
		Names:    []string{"left-leg_thigh", "left-leg_calf", "left-leg_knee_crease"},
	})
	if err != nil {
		t.Fatalf("capsule split: %v", err)
	}
	assertPureVectorChildren(t, capRes)
	if len(capRes.Children) != 3 {
		t.Fatalf("expected 3 children (thigh, calf, crease), got %d", len(capRes.Children))
	}
	if capRes.Children[1].PivotXY == nil {
		t.Fatalf("expected distal child PivotXY to be set")
	}
	if capRes.Children[2].BlendMode != "multiply" {
		t.Fatalf("expected crease multiply blend, got %q", capRes.Children[2].BlendMode)
	}
	if !capRes.Children[2].Alternate {
		t.Fatalf("expected crease child Alternate=true so rest pose stays clean")
	}
	if !capRes.HideSource {
		t.Fatalf("expected HideSource=true for capsule")
	}

	// 2. Strips (clip mode -> strict-vector SVG compatible)
	stripRes, err := PlanVectorSplit(ctx, rev, VectorSplitOptions{
		Target:    "fringe-center",
		Mode:      VectorSplitStrips,
		ClipMode:  VectorClipPath,
		Count:     3,
		Direction: "vertical",
		OverlapPx: 6,
	})
	if err != nil {
		t.Fatalf("strips split: %v", err)
	}
	assertPureVectorChildren(t, stripRes)
	if len(stripRes.Children) != 3 {
		t.Fatalf("expected 3 strips, got %d", len(stripRes.Children))
	}
	for _, ch := range stripRes.Children {
		if ch.Mask != nil {
			t.Fatalf("clip mode should use Mark.Clips, not Layer.Mask")
		}
		if len(ch.Marks[0].Clips) == 0 {
			t.Fatalf("expected clip shape appended on mark")
		}
	}

	// 3. Cutline
	cutRes, err := PlanVectorSplit(ctx, rev, VectorSplitOptions{
		Target:    "left-leg",
		Mode:      VectorSplitCutline,
		ClipMode:  VectorClipMask,
		OverlapPx: 4,
		FeatherPx: 1,
		Cutline:   [][2]float64{{0, 100}, {200, 100}},
	})
	if err != nil {
		t.Fatalf("cutline split: %v", err)
	}
	assertPureVectorChildren(t, cutRes)
	if len(cutRes.Children) != 2 {
		t.Fatalf("expected 2 cutline halves, got %d", len(cutRes.Children))
	}

	// 4. Polygons (boolean mode)
	polyRes, err := PlanVectorSplit(ctx, rev, VectorSplitOptions{
		Target:   "fringe-center",
		Mode:     VectorSplitPolygons,
		ClipMode: VectorClipBoolean,
		Polygons: []VectorPolygonRegion{
			{ID: "fc_l", Path: "M 20 10 L 105 10 L 105 80 L 20 80 Z"},
			{ID: "fc_r", Path: "M 95 10 L 180 10 L 180 80 L 95 80 Z"},
		},
	})
	if err != nil {
		t.Fatalf("polygons split: %v", err)
	}
	assertPureVectorChildren(t, polyRes)
	if len(polyRes.Children) != 2 {
		t.Fatalf("expected 2 polygon regions, got %d", len(polyRes.Children))
	}

	// 5. Components
	compRes, err := PlanVectorSplit(ctx, rev, VectorSplitOptions{
		Target: "dual-items",
		Mode:   VectorSplitComponents,
		GapPx:  2,
	})
	if err != nil {
		t.Fatalf("components split: %v", err)
	}
	assertPureVectorChildren(t, compRes)
	if len(compRes.Children) != 2 {
		t.Fatalf("expected 2 disjoint components, got %d", len(compRes.Children))
	}

	// 6. Underpaint
	upRes, err := PlanVectorSplit(ctx, rev, VectorSplitOptions{
		Target:         "neck",
		Mode:           VectorSplitUnderpaint,
		OccluderTarget: "face-base",
	})
	if err != nil {
		t.Fatalf("underpaint split: %v", err)
	}
	assertPureVectorChildren(t, upRes)
	if !upRes.InsertBeforeSource || upRes.HideSource {
		t.Fatalf("underpaint must insert before source and keep source visible")
	}
	if upRes.FilledPixels <= 0 {
		t.Fatalf("expected filled pixels > 0")
	}

	// 7. Auto blueprint
	batch := BuildAutoVectorSplitBatch(rev, nil, nil)
	var targets []string
	for _, b := range batch {
		targets = append(targets, b.Target+":"+string(b.Mode))
	}
	joined := strings.Join(targets, ",")
	if !strings.Contains(joined, "left-leg:capsule") || !strings.Contains(joined, "fringe-center:strips") {
		t.Fatalf("unexpected auto batch: %s", joined)
	}
}

func TestRenderMotionTextureHonorsLayerMask(t *testing.T) {
	ctx := context.Background()
	rev := New().Revisions[0]
	rev.Width = 100
	rev.Height = 100
	rev.Brief.Anchors = nil
	rev.Brief.Guides = nil
	rev.Shapes = map[string]Shape{
		"top-half": {Path: "M 0 0 L 100 0 L 100 50 L 0 50 Z"},
	}
	rev.Layers = []Layer{
		{
			ID:   "masked",
			Name: "masked",
			Mask: &AlphaMask{Kind: MaskShape, Shape: "top-half"},
			Marks: []Mark{
				{ID: "full-rect", Stage: Base, Path: "M 10 10 L 90 10 L 90 90 L 10 90 Z", Color: "#ff4466"},
			},
		},
	}
	rev.MotionParts = []MotionPart{
		{
			ID:            "11111111-1111-4111-8111-111111111111",
			Name:          "masked",
			ExportEnabled: true,
			Marks:         []string{"full-rect"},
		},
	}
	rev.Frozen = nil
	if err := rev.freezeAll(); err != nil {
		t.Fatalf("freezeAll: %v", err)
	}
	img, info, err := RenderMotionPart(ctx, rev, "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatalf("RenderMotionPart: %v", err)
	}
	if img.NRGBAAt(50, 25).A < 200 {
		t.Fatalf("expected top half pixel opaque, got alpha=%d", img.NRGBAAt(50, 25).A)
	}
	if img.NRGBAAt(50, 75).A != 0 {
		t.Fatalf("expected bottom half pixel masked out (alpha=0), got alpha=%d (bounds=%v)", img.NRGBAAt(50, 75).A, info.Bounds)
	}
}
