package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func TestMCPVectorSplitAndAutoRouting(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "vecproj")

	proj := pilot.New()
	base := proj.Revisions[0]
	base.Width, base.Height = 200, 200
	base.Brief.Title = "mcp-vec"
	base.Brief.Anchors = nil
	base.Brief.Guides = nil
	base.Groups = []pilot.LayerGroup{
		{ID: "hair", Name: "hair"},
		{ID: "outfit", Name: "outfit"},
	}
	initRev, err := base.RebuildDrawing(
		map[string]pilot.Shape{},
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
					{ID: "leg-m", Stage: pilot.Base, Path: "M 80 30 L 120 30 L 120 170 L 80 170 Z", Color: "#f2d2c0"},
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
	if _, err := (workspace.Store{Dir: projDir}).Init(proj); err != nil {
		t.Fatalf("Init: %v", err)
	}

	ws := &Workspace{Root: tmp, Artifacts: filepath.Join(tmp, "artifacts")}
	if err := os.MkdirAll(ws.Artifacts, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	srv := NewServer(ws)

	// 1. Verify strict 40-tool cap.
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("expected strictly 40 registered MCP tools, got %d", got)
	}

	// 2. vector_split strips via workbench_compile_rig_part.
	resp, err := srv.handleCompileRigPart(map[string]any{
		"part_type":  "vector_split",
		"project":    projDir,
		"layer_id":   "fringe-center",
		"split_mode": "strips",
		"clip_mode":  "clip",
		"count":      3,
		"commit":     true,
	})
	if err != nil {
		t.Fatalf("vector_split strips: %v", err)
	}
	if allVec, _ := resp["all_vector"].(bool); !allVec {
		t.Fatalf("expected all_vector=true, got %+v", resp)
	}

	// 3. joint_capsule commit=true defaults to vector_mode="auto" -> vector_commit.
	jcResp, err := srv.handleCompileRigPart(map[string]any{
		"part_type": "joint_capsule",
		"project":   projDir,
		"part_id":   "left-leg",
		"kind":      "knee",
		"commit":    true,
	})
	if err != nil {
		t.Fatalf("joint_capsule auto vector: %v", err)
	}
	if _, ok := jcResp["vector_commit"]; !ok {
		t.Fatalf("expected vector_commit on pure vector project, got %+v", jcResp)
	}

	// 4. part_inpaint commit=true defaults to vector_mode="auto" -> vector_commit.
	piResp, err := srv.handlePartInpaint(map[string]any{
		"project":          projDir,
		"part_id":          "neck",
		"occluder_part_id": "face-base",
		"commit":           true,
	})
	if err != nil {
		t.Fatalf("part_inpaint auto vector: %v", err)
	}
	if _, ok := piResp["vector_commit"]; !ok {
		t.Fatalf("expected vector_commit on pure vector project, got %+v", piResp)
	}

	// 5. Confirm zero raster marks exist in final revision.
	store := workspace.Store{Dir: projDir}
	_, snaps, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatalf("ReadSnapshots: %v", err)
	}
	rev := snaps[len(snaps)-1].Revision
	for _, l := range rev.Layers {
		for _, m := range l.Marks {
			if m.Image != nil {
				t.Fatalf("unexpected raster Image mark on %s/%s", l.ID, m.ID)
			}
		}
	}
}
