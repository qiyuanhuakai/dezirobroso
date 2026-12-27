package mcpserver

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func initMCPSyncTestProject(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "proj")
	proj := pilot.New()
	base := proj.Revisions[0]
	base.Width, base.Height = 256, 256
	base.Brief.Title = "MCPSyncTest"
	base.Brief.Anchors = nil
	base.Brief.Guides = nil
	rev, err := base.RebuildDrawing(
		map[string]pilot.Shape{
			"torso": {Path: "M 90 60 L 166 60 L 166 190 L 90 190 Z"},
			"arm":   {Path: "M 160 70 L 200 70 L 200 180 L 160 180 Z"},
		},
		[]pilot.Layer{
			{
				ID:   "torso",
				Name: "torso",
				Marks: []pilot.Mark{
					{ID: "torso-fill", Stage: pilot.Base, Source: "torso", Color: "#f0c8b0"},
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
		{ID: "11111111-1111-4111-8111-111111111111", Name: "torso", ExportEnabled: true, Marks: []string{"torso-fill"}},
		{ID: "22222222-2222-4222-8222-222222222222", Name: "arm", ExportEnabled: true, Marks: []string{"arm-fill"}},
	}
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return dir
}

func TestMCPSyncFromINPAndAutoSplitCommits(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	ws := &Workspace{Root: root, Artifacts: filepath.Join(root, "artifacts")}
	if err := os.MkdirAll(ws.Artifacts, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ws)
	projDir := initMCPSyncTestProject(t, root)

	// 1. Export a modified .inp with one extra part and test reverse sync via consolidated tool.
	_, snaps, err := (workspace.Store{Dir: projDir}).ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var inpBuf bytes.Buffer
	if _, err := pilot.WriteInochi(ctx, &inpBuf, snaps[0].Revision, pilot.InochiRig{}); err != nil {
		t.Fatal(err)
	}
	inpPath := filepath.Join(root, "model.inp")
	if err := os.WriteFile(inpPath, inpBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Add a new split layer directly via CommitSplitLayers on a second project to generate a fresh split INP.
	splitProj := initMCPSyncTestProject(t, filepath.Join(root, "split_src"))
	extraImg := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			extraImg.SetNRGBA(x, y, color.NRGBA{R: 120, G: 200, B: 220, A: 255})
		}
	}
	if _, err := workspace.CommitSplitLayers(ctx, splitProj, []workspace.SplitLayerSpec{
		{ID: "arm_cuff_split", Name: "arm_cuff_split", Image: extraImg, CanvasRect: image.Rect(160, 150, 184, 174), MotionPartID: "arm_cuff_split"},
	}, workspace.CommitSplitOptions{Summary: "add cuff split", UpdateMotionParts: true}); err != nil {
		t.Fatal(err)
	}
	_, sSnaps, err := (workspace.Store{Dir: splitProj}).ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var splitBuf bytes.Buffer
	if _, err := pilot.WriteInochi(ctx, &splitBuf, sSnaps[0].Revision, pilot.InochiRig{}); err != nil {
		t.Fatal(err)
	}
	splitINP := filepath.Join(root, "split.inp")
	if err := os.WriteFile(splitINP, splitBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	res := mustCall(t, srv, "workbench_sync_inochi_texture", map[string]any{
		"direction": "to_project",
		"artifact":  splitINP,
		"project":   projDir,
		"mode":      "merge",
	})
	if res["status"] != "ok" || res["revision_id"] != "r002" {
		t.Fatalf("unexpected sync result: %+v", res)
	}

	// Legacy alias dry-run check.
	aliasRes := mustCall(t, srv, "workbench_sync_inp_to_project", map[string]any{
		"artifact": splitINP,
		"project":  projDir,
		"mode":     "merge",
		"dry_run":  true,
	})
	if aliasRes["status"] != "ok" || aliasRes["revision_id"] != "r002" {
		t.Fatalf("unexpected legacy alias result: %+v", aliasRes)
	}

	// 2. Test workbench_compile_rig_part(part_type="joint_capsule", commit=true, vector_mode="raster").
	jcRes := mustCall(t, srv, "workbench_compile_rig_part", map[string]any{
		"part_type":   "joint_capsule",
		"project":     projDir,
		"part_id":     "arm",
		"kind":        "elbow",
		"vector_mode": "raster",
		"commit":      true,
	})
	if jcRes["status"] != "ok" || jcRes["project_commit"] == nil {
		t.Fatalf("expected project_commit from joint_capsule: %+v", jcRes)
	}

	// 3. Test workbench_part_inpaint(project=..., part_id=..., commit=true, vector_mode="raster").
	// Note: "arm" was just replaced & disabled by joint_capsule, so use "arm_proximal".
	ipRes := mustCall(t, srv, "workbench_part_inpaint", map[string]any{
		"project":          projDir,
		"part_id":          "torso",
		"occluder_part_id": "arm_proximal",
		"vector_mode":      "raster",
		"commit":           true,
	})
	if ipRes["status"] != "ok" || ipRes["project_commit"] == nil {
		t.Fatalf("expected project_commit from part_inpaint: %+v", ipRes)
	}
	_, finalSnaps, err := (workspace.Store{Dir: projDir}).ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if finalSnaps[0].Revision.ID != "r004" {
		t.Fatalf("expected revision r004 after sync + joint_capsule + part_inpaint, got %s", finalSnaps[0].Revision.ID)
	}
	// Verify untouched torso vector layer is still intact as vector mark.
	foundTorsoVector := false
	for _, l := range finalSnaps[0].Revision.Layers {
		if l.ID == "torso" && len(l.Marks) == 1 && l.Marks[0].Source == "torso" && l.Marks[0].Image == nil {
			foundTorsoVector = true
			break
		}
	}
	if !foundTorsoVector {
		t.Fatalf("expected original torso vector layer preserved intact")
	}
}
