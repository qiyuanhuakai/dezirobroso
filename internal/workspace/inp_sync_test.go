package workspace

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func makeSyncTestProject(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "proj")
	proj := pilot.New()
	baseRev := proj.Revisions[0]
	baseRev.Width, baseRev.Height = 256, 256
	baseRev.Brief.Title = "SyncTest"
	baseRev.Brief.Anchors = nil
	baseRev.Brief.Guides = nil
	rev, err := baseRev.RebuildDrawing(
		map[string]pilot.Shape{
			"body": {Path: "M 80 60 L 176 60 L 176 200 L 80 200 Z"},
			"arm":  {Path: "M 160 80 L 210 80 L 210 180 L 160 180 Z"},
		},
		[]pilot.Layer{
			{
				ID:   "body",
				Name: "body",
				Marks: []pilot.Mark{
					{ID: "body-fill", Stage: pilot.Base, Source: "body", Color: "#f0c8b0"},
				},
			},
			{
				ID:   "arm",
				Name: "arm",
				Marks: []pilot.Mark{
					{ID: "arm-fill", Stage: pilot.Base, Source: "arm", Color: "#e09080"},
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []pilot.MotionPart{
		{ID: "11111111-1111-4111-8111-111111111111", Name: "body", ExportEnabled: true, Marks: []string{"body-fill"}},
		{ID: "22222222-2222-4222-8222-222222222222", Name: "arm", ExportEnabled: true, Marks: []string{"arm-fill"}},
	}
	proj.Revisions[0] = rev
	if _, err := (Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return dir
}

func makeSolidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestSyncFromINPRoundTripAndMergePreservesVectors(t *testing.T) {
	ctx := context.Background()
	dir := makeSyncTestProject(t)
	store := Store{Dir: dir}
	_, snaps, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots: %v", err)
	}
	rev := snaps[0].Revision

	// Export project at scale=2, stageZoom=2 to verify coordinate inversion.
	var inpBuf bytes.Buffer
	_, err = pilot.WriteInochiWithOptions(ctx, &inpBuf, rev, pilot.InochiRig{}, pilot.InochiWriteOptions{
		Scale:     2,
		StageZoom: 2,
		Profile:   pilot.ProfileStockInochi08,
	})
	if err != nil {
		t.Fatalf("WriteInochiWithOptions: %v", err)
	}
	inpPath := filepath.Join(t.TempDir(), "test_scale2.inp")
	if err := os.WriteFile(inpPath, inpBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write inp: %v", err)
	}

	// Overwrite mode with explicit Scale=2 should map exact bounds back to [80..176, 60..200] within <= 1px.
	dirOverwrite := makeSyncTestProject(t)
	ovReport, err := SyncFromINP(ctx, dirOverwrite, SyncFromINPOptions{
		INPPath: inpPath,
		Scale:   2,
		Mode:    "overwrite",
	})
	if err != nil {
		t.Fatalf("SyncFromINP overwrite: %v", err)
	}
	if ovReport.DetectedStageZoom != 2 || ovReport.DetectedScale != 2 {
		t.Fatalf("detected stageZoom=%v scale=%v, want 2/2", ovReport.DetectedStageZoom, ovReport.DetectedScale)
	}
	_, ovSnaps, err := (Store{Dir: dirOverwrite}).ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots overwrite: %v", err)
	}
	bodyImg := ovSnaps[0].Revision.Layers[0].Marks[0].Image
	if bodyImg == nil {
		t.Fatalf("expected raster mark on overwritten body layer")
	}
	if math.Abs(bodyImg.X-80) > 1.5 || math.Abs(bodyImg.Y-60) > 1.5 ||
		math.Abs(bodyImg.Width-96) > 2 || math.Abs(bodyImg.Height-140) > 2 {
		t.Fatalf("round-trip body rect = (%.2f, %.2f, %.2fx%.2f), want ~(80, 60, 96x140)",
			bodyImg.X, bodyImg.Y, bodyImg.Width, bodyImg.Height)
	}

	// Verify re-exporting synced project to PNG and INP succeeds cleanly.
	if _, err := pilot.RenderAtScale(ctx, ovSnaps[0].Revision, "full", "", 1); err != nil {
		t.Fatalf("RenderAtScale synced: %v", err)
	}
	var reBuf bytes.Buffer
	if _, err := pilot.WriteInochi(ctx, &reBuf, ovSnaps[0].Revision, pilot.InochiRig{}); err != nil {
		t.Fatalf("re-export WriteInochi: %v", err)
	}

	// Test merge mode with an extra split part added via CommitSplitLayers -> export -> sync into a fresh project.
	splitDir := makeSyncTestProject(t)
	proxImg := makeSolidNRGBA(40, 50, color.NRGBA{R: 120, G: 200, B: 140, A: 255})
	distImg := makeSolidNRGBA(40, 50, color.NRGBA{R: 80, G: 150, B: 220, A: 255})
	pivot := [2]float32{185, 130}
	splitRep, err := CommitSplitLayers(ctx, splitDir, []SplitLayerSpec{
		{ID: "arm_proximal", Name: "arm_proximal", Image: proxImg, CanvasRect: image.Rect(160, 80, 200, 130), MotionPartID: "arm_proximal"},
		{ID: "arm_distal", Name: "arm_distal", Image: distImg, CanvasRect: image.Rect(160, 130, 200, 180), MotionPartID: "arm_distal", PivotXY: &pivot},
		{ID: "arm_swap_alt", Name: "arm_swap_alt", Image: distImg, CanvasRect: image.Rect(160, 130, 200, 180), Alternate: true, MotionPartID: "arm_swap_alt"},
	}, CommitSplitOptions{
		Summary:           "split arm capsule",
		SourcePartID:      "arm",
		SourceLayerIDs:    []string{"arm"},
		HideSources:       true,
		UpdateMotionParts: true,
		UpdateRigPivots:   true,
	})
	if err != nil {
		t.Fatalf("CommitSplitLayers: %v", err)
	}
	if len(splitRep.AddedLayers) != 3 || !slices.Equal(splitRep.HiddenSourceLayers, []string{"arm"}) {
		t.Fatalf("unexpected split report: %+v", splitRep)
	}
	_, splitSnaps, err := (Store{Dir: splitDir}).ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots splitDir: %v", err)
	}
	// Check exported PNG of splitDir succeeds and INP exports cleanly.
	splitINP := filepath.Join(t.TempDir(), "split.inp")
	var splitBuf bytes.Buffer
	if _, err := pilot.WriteInochi(ctx, &splitBuf, splitSnaps[0].Revision, pilot.InochiRig{}); err != nil {
		t.Fatalf("WriteInochi split: %v", err)
	}
	if err := os.WriteFile(splitINP, splitBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write split inp: %v", err)
	}

	// Merge split.inp back into original untouched vector project (dir).
	mergeRep, err := SyncFromINP(ctx, dir, SyncFromINPOptions{
		INPPath:         splitINP,
		Mode:            "merge",
		AutoHideParents: true,
	})
	if err != nil {
		t.Fatalf("SyncFromINP merge: %v", err)
	}
	if !slices.Contains(mergeRep.PreservedVectorLayers, "body") {
		t.Fatalf("expected body vector layer preserved, got %+v", mergeRep)
	}
	if !slices.Contains(mergeRep.AddedLayers, "arm_proximal") || !slices.Contains(mergeRep.AddedLayers, "arm_distal") {
		t.Fatalf("expected arm_proximal and arm_distal added, got %+v", mergeRep.AddedLayers)
	}
	if !slices.Contains(mergeRep.HiddenLayers, "arm") {
		t.Fatalf("expected AutoHideParents to hide original arm layer, got %+v", mergeRep.HiddenLayers)
	}
	_, mergedSnaps, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots merged: %v", err)
	}
	// Ensure preserved body layer still uses vector source shape.
	if mergedSnaps[0].Revision.Layers[0].Marks[0].Source != "body" || mergedSnaps[0].Revision.Layers[0].Marks[0].Image != nil {
		t.Fatalf("body layer was not preserved as vector!")
	}
	// Verify dry-run does not advance revision.
	beforeRev := mergedSnaps[0].Revision.ID
	if _, err := SyncFromINP(ctx, dir, SyncFromINPOptions{INPPath: splitINP, Mode: "overwrite", DryRun: true}); err != nil {
		t.Fatalf("SyncFromINP dry-run: %v", err)
	}
	_, afterSnaps, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots after dry-run: %v", err)
	}
	if afterSnaps[0].Revision.ID != beforeRev {
		t.Fatalf("dry-run mutated revision from %s to %s", beforeRev, afterSnaps[0].Revision.ID)
	}
	// Ensure png encoding check works on a real buffer (silences unused import if needed).
	var pbuf bytes.Buffer
	if err := png.Encode(&pbuf, proxImg); err != nil {
		t.Fatal(err)
	}
}

func TestSyncFromINPLeadingBackLayerOrder(t *testing.T) {
	ctx := context.Background()
	makeFaceOnly := func() string {
		dir := filepath.Join(t.TempDir(), "faceproj")
		proj := pilot.New()
		base := proj.Revisions[0]
		base.Width, base.Height = 256, 256
		base.Brief.Title = "OrderTest"
		base.Brief.Anchors = nil
		base.Brief.Guides = nil
		rev, err := base.RebuildDrawing(
			map[string]pilot.Shape{"face": {Path: "M 96 96 L 160 96 L 160 160 L 96 160 Z"}},
			[]pilot.Layer{{ID: "face", Name: "face", Marks: []pilot.Mark{{ID: "face-fill", Stage: pilot.Base, Source: "face", Color: "#f8e0d0"}}}},
		)
		if err != nil {
			t.Fatal(err)
		}
		proj.Revisions[0] = rev
		if _, err := (Store{Dir: dir}).Init(proj); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	// Build a 3-part source INP: back1 (z=20), back2 (z=10), face (z=0), front_bangs (z=-10).
	srcDir := filepath.Join(t.TempDir(), "srcproj")
	proj := pilot.New()
	base := proj.Revisions[0]
	base.Width, base.Height = 256, 256
	base.Brief.Title = "OrderSrc"
	base.Brief.Anchors = nil
	base.Brief.Guides = nil
	rev, err := base.RebuildDrawing(
		map[string]pilot.Shape{
			"back1":       {Path: "M 40 40 L 216 40 L 216 216 L 40 216 Z"},
			"back2":       {Path: "M 50 50 L 206 50 L 206 206 L 50 206 Z"},
			"face":        {Path: "M 96 96 L 160 96 L 160 160 L 96 160 Z"},
			"front_bangs": {Path: "M 96 80 L 160 80 L 160 116 L 96 116 Z"},
		},
		[]pilot.Layer{
			{ID: "back1", Name: "back1", Marks: []pilot.Mark{{ID: "b1", Stage: pilot.Base, Source: "back1", Color: "#403028"}}},
			{ID: "back2", Name: "back2", Marks: []pilot.Mark{{ID: "b2", Stage: pilot.Base, Source: "back2", Color: "#504038"}}},
			{ID: "face", Name: "face", Marks: []pilot.Mark{{ID: "f1", Stage: pilot.Base, Source: "face", Color: "#f8e0d0"}}},
			{ID: "front_bangs", Name: "front_bangs", Marks: []pilot.Mark{{ID: "fb", Stage: pilot.Base, Source: "front_bangs", Color: "#604838"}}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rev.MotionParts = []pilot.MotionPart{
		{ID: "11111111-1111-4111-8111-111111111111", Name: "back1", ExportEnabled: true, Marks: []string{"b1"}},
		{ID: "22222222-2222-4222-8222-222222222222", Name: "back2", ExportEnabled: true, Marks: []string{"b2"}},
		{ID: "33333333-3333-4333-8333-333333333333", Name: "face", ExportEnabled: true, Marks: []string{"f1"}},
		{ID: "44444444-4444-4444-8444-444444444444", Name: "front_bangs", ExportEnabled: true, Marks: []string{"fb"}},
	}
	proj.Revisions[0] = rev
	if _, err := (Store{Dir: srcDir}).Init(proj); err != nil {
		t.Fatal(err)
	}
	var inpBuf bytes.Buffer
	if _, err := pilot.WriteInochi(ctx, &inpBuf, rev, pilot.InochiRig{}); err != nil {
		t.Fatal(err)
	}
	inpPath := filepath.Join(t.TempDir(), "order.inp")
	if err := os.WriteFile(inpPath, inpBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Case 1: full merge
	dir1 := makeFaceOnly()
	if _, err := SyncFromINP(ctx, dir1, SyncFromINPOptions{INPPath: inpPath, Mode: "merge"}); err != nil {
		t.Fatal(err)
	}
	_, s1, err := (Store{Dir: dir1}).ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	got1 := make([]string, len(s1[0].Revision.Layers))
	for i, l := range s1[0].Revision.Layers {
		got1[i] = l.ID
	}
	want1 := []string{"back1", "back2", "face", "front_bangs"}
	if !slices.Equal(got1, want1) {
		t.Fatalf("full merge layer order = %v, want %v", got1, want1)
	}

	// Case 2: OnlyParts filtered to leading back layer must STILL land before "face"!
	dir2 := makeFaceOnly()
	if _, err := SyncFromINP(ctx, dir2, SyncFromINPOptions{INPPath: inpPath, Mode: "merge", OnlyParts: []string{"back1"}}); err != nil {
		t.Fatal(err)
	}
	_, s2, err := (Store{Dir: dir2}).ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	got2 := make([]string, len(s2[0].Revision.Layers))
	for i, l := range s2[0].Revision.Layers {
		got2[i] = l.ID
	}
	want2 := []string{"back1", "face"}
	if !slices.Equal(got2, want2) {
		t.Fatalf("filtered merge layer order = %v, want %v", got2, want2)
	}
}
