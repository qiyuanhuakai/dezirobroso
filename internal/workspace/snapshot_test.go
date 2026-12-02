package workspace

import (
	"maps"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestSelectedSnapshotsDiagnoseStaleHeadAndKeepValidParent(t *testing.T) {
	store, head := setup(t, pilot.New())
	root := head.Current
	record, err := store.record(head.ProjectID, root)
	if err != nil {
		t.Fatal(err)
	}
	var source pilot.Plan
	if err := store.readBlob("sources", record.Source, "", &source); err != nil {
		t.Fatal(err)
	}
	source.Shapes = maps.Clone(source.Shapes)
	source.Shapes["left-eye"] = pilot.Shape{Path: "M 195 258 L 230 258 L 230 268 L 195 268 Z"}
	record.Source, err = store.putBlob(t.Context(), "sources", "", source)
	if err != nil {
		t.Fatal(err)
	}
	// Build a hash-verified negative fixture with outdated frozen paint.
	record.Number, record.Parent = 2, &root
	hash, err := store.putBlob(t.Context(), "revisions", ".json", record)
	if err != nil {
		t.Fatal(err)
	}
	head.Current = RevisionRef{Number: 2, Blob: hash}
	if err := store.publish(t.Context(), head); err != nil {
		t.Fatal(err)
	}
	_, snapshots, err := store.ReadSnapshots(t.Context(), "r001", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshots) != 2 || snapshots[0].Ref != root || snapshots[1].Ref != head.Current ||
		snapshots[1].Parent == nil || *snapshots[1].Parent != root {
		t.Fatalf("unexpected snapshot refs: %+v", snapshots)
	}
	if err := snapshots[0].Revision.CheckRender("full", ""); err != nil {
		t.Fatal(err)
	}
	if err := snapshots[1].Revision.CheckRender("full", ""); err == nil || !strings.Contains(err.Error(), "E_STALE") {
		t.Fatalf("stale head unexpectedly validated: %v", err)
	}

	req := RestoreRequest{ProtocolVersion: protocolVersion, RequestID: "recover-stale-head",
		ProjectID: head.ProjectID, Base: head.Current, Source: root}
	if receipt, _, err := store.Restore(t.Context(), req); err != nil || receipt.Revision != 3 {
		t.Fatalf("could not recover from stale head: %+v %v", receipt, err)
	}
	recoveredHead, recovered, err := store.ReadSnapshots(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := recovered[0].Revision.CheckRender("full", ""); err != nil {
		t.Fatalf("recovered head failed render validation: %v", err)
	}
	req.RequestID, req.Base, req.Source = "restore-stale-source", recoveredHead.Current, head.Current
	_, _, err = store.Restore(t.Context(), req)
	expectCode(t, err, "E_RESTORE_SOURCE")
	if current, err := store.head(); err != nil || current != recoveredHead {
		t.Fatalf("rejected restore changed the accepted revision: %+v %v", current, err)
	}
}
