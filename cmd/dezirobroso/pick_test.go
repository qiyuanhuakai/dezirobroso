package main

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func TestPickFrozenProposalWithoutPublishing(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store := workspace.Store{Dir: filepath.Join(dir, "project")}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	const layerID, markID = "candidate-layer", "candidate-mark"
	request := workspace.Request{
		ProtocolVersion: "0.1", RequestID: "pick-frozen", ProjectID: head.ProjectID,
		BaseRevision: head.Current.Number, AllowedWriteIDs: []string{layerID, markID},
		Ops: []workspace.EditOperation{{Op: "add_layer", PartID: layerID, Layer: &workspace.LayerAddition{
			Name: "Candidate", AfterLayerID: "collar", Marks: []pilot.Mark{{
				ID: markID, Stage: pilot.Base, Path: "M 2 3 L 8 3 L 8 9 L 2 9 Z", Color: "#ff0000",
			}},
		}}},
	}
	proposal, err := store.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "proposal.json")
	data, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	rev, identity, err := loadPickRevision(ctx, store, "", path)
	if err != nil {
		t.Fatal(err)
	}
	if identity.Revision != nil || identity.Base == nil || *identity.Base != head.Current ||
		identity.CandidateDigest != proposal.CandidateDigest || identity.CandidateRenderDigest == "" {
		t.Fatalf("incorrect candidate identity: %+v", identity)
	}
	hit, err := pilot.PickPixel(ctx, rev, image.Pt(4, 6), 1, false)
	if err != nil || len(hit.Hits) != 1 || hit.Hits[0].Object.ID != markID {
		t.Fatalf("candidate mark unavailable at its pixel: %+v (%v)", hit, err)
	}
	current, _, err := store.ReadSnapshots(ctx, "")
	if err != nil || current != head {
		t.Fatalf("candidate lookup modified the project: %+v (%v)", current, err)
	}
	if _, _, err := store.Commit(ctx, proposal); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadPickRevision(ctx, store, "", path); err == nil || !strings.Contains(err.Error(), "E_REVISION_CONFLICT") {
		t.Fatalf("expected stale candidate rejection, got %v", err)
	}
}
