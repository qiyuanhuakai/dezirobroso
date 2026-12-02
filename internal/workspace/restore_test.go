package workspace

import (
	"context"
	"errors"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestRestoreAppendsExactAssetsAndCanBeRetried(t *testing.T) {
	project := pilot.New()
	if err := project.RetouchShade("fringe-tip-shadow", "M 270 189 Q 300 205 352 231 L 335 244 L 270 222 Z"); err != nil {
		t.Fatal(err)
	}
	store, head := setup(t, project)
	earlier := head.Current
	change := preview(t, store, request(head, "recolor", 70))
	if _, _, err := store.Commit(t.Context(), change); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	before, _, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	req := RestoreRequest{ProtocolVersion: protocolVersion, RequestID: "restore-recolor",
		ProjectID: head.ProjectID, Base: before.Current, Source: earlier}
	wrong := req
	wrong.Source.Blob = before.Current.Blob
	_, _, err = store.Restore(ctx, wrong)
	expectCode(t, err, "E_REVISION_CONFLICT")
	wrong = req
	wrong.RequestID = change.Request.RequestID
	_, _, err = store.Restore(ctx, wrong)
	expectCode(t, err, "E_IDEMPOTENCY_CONFLICT")

	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	store.checkpoint = func(stage string) {
		if stage == "before_replace" {
			cancel()
		}
	}
	if _, _, err := store.Restore(cancelled, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled restore returned %v", err)
	}
	store.checkpoint = nil
	if got, err := store.head(); err != nil || got != before {
		t.Fatalf("cancelled restore changed the head: %+v %v", got, err)
	}

	receipt, replayed, err := store.Restore(ctx, req)
	if err != nil || replayed || receipt != (RestoreReceipt{Request: req, Revision: 4}) {
		t.Fatalf("unexpected restore receipt: %+v %t %v", receipt, replayed, err)
	}
	reopened := Store{Dir: store.Dir}
	after, snapshots, err := reopened.ReadSnapshots(ctx, "r002", "r003", "r004")
	if err != nil {
		t.Fatal(err)
	}
	source, mistaken, restored := snapshots[0], snapshots[1], snapshots[2]
	if source.Ref != earlier || mistaken.Ref != before.Current || restored.Ref != after.Current ||
		restored.Parent == nil || *restored.Parent != mistaken.Ref ||
		restored.Restore == nil || *restored.Restore != receipt ||
		source.SourceBlob != restored.SourceBlob || source.FrozenBlob != restored.FrozenBlob {
		t.Fatal("restore changed historical references or failed to reuse the source assets")
	}
	srcRecord, err := reopened.record(after.ProjectID, source.Ref)
	if err != nil {
		t.Fatal(err)
	}
	newRecord, err := reopened.record(after.ProjectID, restored.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if srcRecord.Overrides == "" || srcRecord.Overrides != newRecord.Overrides ||
		srcRecord.Generators != newRecord.Generators || newRecord.Edit != nil || newRecord.Receipt != nil {
		t.Fatal("manual overrides or generator locks changed, or the old edit was attributed to the restore")
	}
	again, replayed, err := reopened.Restore(ctx, req)
	if err != nil || !replayed || again != receipt {
		t.Fatalf("retry added a second restore: %+v %t %v", again, replayed, err)
	}
	stale := req
	stale.RequestID = "another-restore"
	_, _, err = reopened.Restore(ctx, stale)
	expectCode(t, err, "E_REVISION_CONFLICT")
	collision := preview(t, reopened, request(after, req.RequestID, 72))
	_, _, err = reopened.Commit(ctx, collision)
	expectCode(t, err, "E_IDEMPOTENCY_CONFLICT")
}
