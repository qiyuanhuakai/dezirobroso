package workspace

import (
	"context"
	"path/filepath"
	"testing"

	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/pilot"
)

func TestCommitVectorSplitBatchPreservesPureVectors(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "vecproj")
	proj := pilot.New()
	base := proj.Revisions[0]
	base.Width, base.Height = 200, 200
	base.Brief.Title = "vec-test"
	base.Brief.Anchors = nil
	base.Brief.Guides = nil
	base.Groups = []pilot.LayerGroup{
		{ID: "outfit", Name: "outfit"},
		{ID: "hair", Name: "hair"},
	}
	initRev, err := base.RebuildDrawing(
		map[string]pilot.Shape{
			"leg-s": {Path: "M 80 30 L 120 30 L 120 170 L 80 170 Z"},
		},
		[]pilot.Layer{
			{
				ID:   "face-base",
				Name: "face-base",
				Marks: []pilot.Mark{
					{ID: "face-m", Stage: pilot.Base, Path: "M 60 10 L 140 10 L 140 80 L 60 80 Z", Color: "#fbe8dc"},
				},
			},
			{
				ID:   "neck",
				Name: "neck",
				Marks: []pilot.Mark{
					{ID: "neck-m", Stage: pilot.Base, Path: "M 85 50 L 115 50 L 115 110 L 85 110 Z", Color: "#f2d2c0"},
				},
			},
			{
				ID:    "left-leg",
				Name:  "left-leg",
				Group: "outfit",
				Marks: []pilot.Mark{
					{ID: "leg-m", Stage: pilot.Base, Source: "leg-s", Path: "M 80 30 L 120 30 L 120 170 L 80 170 Z", Color: "#f2d2c0"},
				},
			},
			{
				ID:    "fringe-center",
				Name:  "fringe-center",
				Group: "hair",
				Marks: []pilot.Mark{
					{ID: "fc-m", Stage: pilot.Base, Path: "M 30 20 L 170 20 L 170 70 L 30 70 Z", Color: "#6a4c4e"},
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	proj.Revisions[0] = initRev
	store := Store{Dir: dir}
	if _, err := store.Init(proj); err != nil {
		t.Fatalf("Init: %v", err)
	}

	_, snaps, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots: %v", err)
	}
	batch := pilot.BuildAutoVectorSplitBatch(snaps[0].Revision, nil, nil)
	batch = append(batch, pilot.VectorSplitOptions{
		Target:         "neck",
		Mode:           pilot.VectorSplitUnderpaint,
		OccluderTarget: "face-base",
	})

	// Dry run first.
	dryRep, err := CommitVectorSplitBatch(ctx, dir, batch, VectorSplitCommitOptions{DryRun: true})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if !dryRep.DryRun || !dryRep.AllVector || len(dryRep.AddedLayers) == 0 {
		t.Fatalf("unexpected dry run report: %+v", dryRep)
	}

	// Real commit.
	rep, err := CommitVectorSplitBatch(ctx, dir, batch, VectorSplitCommitOptions{Summary: "test auto vector split"})
	if err != nil {
		t.Fatalf("CommitVectorSplitBatch: %v", err)
	}
	if !rep.AllVector || rep.Receipt == nil {
		t.Fatalf("unexpected commit report: %+v", rep)
	}

	_, afterSnaps, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots after: %v", err)
	}
	rev := afterSnaps[len(afterSnaps)-1].Revision
	for _, l := range rev.Layers {
		for _, m := range l.Marks {
			if m.Image != nil {
				t.Fatalf("expected 0 raster marks, found Image on %s/%s", l.ID, m.ID)
			}
		}
	}

	// Verify idempotency: running BuildAutoVectorSplitBatch again finds 0 new splits.
	again := pilot.BuildAutoVectorSplitBatch(rev, nil, nil)
	if len(again) != 0 {
		t.Fatalf("expected 0 remaining auto-splits after commit, got %d (%+v)", len(again), again)
	}

	// Also verify explicit capsule split on a child layer inside the same project keeps vectors.
	capOpts := jointcap.DefaultOptions()
	capOpts.Kind = jointcap.JointElbow
	if _, err := CommitVectorSplit(ctx, dir, pilot.VectorSplitOptions{
		Target:   "left-leg_thigh",
		Mode:     pilot.VectorSplitCapsule,
		ClipMode: pilot.VectorClipPath,
		Capsule:  capOpts,
	}, VectorSplitCommitOptions{Summary: "sub-split"}); err != nil {
		t.Fatalf("sub-split clip mode: %v", err)
	}
}
