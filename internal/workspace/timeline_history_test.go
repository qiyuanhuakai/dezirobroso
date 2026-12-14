package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
)

func TestTimelineHistoryInitCommitRestoreFlow(t *testing.T) {
	store, head1 := setup(t, pilot.New())

	// 1. Verify Init recorded r001.
	history, err := store.ReadHistory(t.Context())
	if err != nil {
		t.Fatalf("ReadHistory after Init: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("expected 1 init history record, got %d", len(history))
	}
	initRec := history[0]
	if initRec.Seq != 1 || initRec.Kind != "init" || initRec.Revision != 1 ||
		initRec.RevisionBlob != head1.Current.Blob || initRec.ParentRevision != 0 {
		t.Fatalf("unexpected init record: %+v", initRec)
	}
	if _, err := time.Parse(time.RFC3339Nano, initRec.Timestamp); err != nil {
		t.Fatalf("invalid init timestamp %q: %v", initRec.Timestamp, err)
	}
	if len(initRec.Actions) == 0 || initRec.Actions[0].Op != "init_shapes" {
		t.Fatalf("expected init_shapes first action, got %+v", initRec.Actions)
	}

	// 2. Commit r002: add_layer, add_marks, set_material_rgb, translate_path in one transaction.
	req2 := Request{
		ProtocolVersion: protocolVersion,
		RequestID:       "req-r002",
		ProjectID:       head1.ProjectID,
		BaseRevision:    head1.Current.Number,
		AllowedWriteIDs: []string{"accents", "spark-a", "spark-b", "left-eye-iris", "brow-right"},
		Ops: []EditOperation{
			{
				Op: "add_layer", PartID: "accents",
				Layer: &LayerAddition{
					Name: "点缀层", AfterLayerID: "collar",
					Marks: []pilot.Mark{
						{ID: "spark-a", Stage: pilot.Shade, Path: "M 100 100 L 110 100 L 110 110 L 100 110 Z", Color: "#ffffff"},
					},
				},
			},
			{
				Op: "add_marks", PartID: "accents",
				Marks: []pilot.Mark{
					{ID: "spark-b", Stage: pilot.Lineart, Path: "M 120 120 L 140 120", Color: "#233837", Stroke: 2},
				},
			},
			{
				Op: "set_material_rgb", PartID: "left-eye-iris", Slot: string(pilot.Base), RGB: []int{40, 120, 180},
			},
			{
				Op: "translate_path", PartID: "brow-right",
				Translation: &PathTranslation{Target: "paint", DX: 2, DY: -1},
			},
		},
	}
	prop2 := preview(t, store, req2)
	receipt2, replayed, err := store.Commit(t.Context(), prop2)
	if err != nil || replayed || receipt2.Revision != 2 {
		t.Fatalf("commit r002 failed: %+v %t %v", receipt2, replayed, err)
	}
	head2, err := store.head()
	if err != nil {
		t.Fatal(err)
	}

	// 3. Commit r003: remove_mark + translate_path on a freeform shape ("face").
	faceWrites := prop2.Candidate.ShapeWriteIDs()["face"]
	req3 := Request{
		ProtocolVersion: protocolVersion,
		RequestID:       "req-r003",
		ProjectID:       head2.ProjectID,
		BaseRevision:    head2.Current.Number,
		AllowedWriteIDs: append([]string{"accents", "spark-b"}, faceWrites...),
		Ops: []EditOperation{
			{Op: "remove_mark", PartID: "spark-b"},
			{Op: "translate_path", PartID: "face", Translation: &PathTranslation{Target: "shape", DX: 1, DY: 0}},
		},
	}
	prop3 := preview(t, store, req3)
	receipt3, replayed, err := store.Commit(t.Context(), prop3)
	if err != nil || replayed || receipt3.Revision != 3 {
		t.Fatalf("commit r003 failed: %+v %t %v", receipt3, replayed, err)
	}
	head3, err := store.head()
	if err != nil {
		t.Fatal(err)
	}

	// 4. Commit r004: remove_layer ("accents") + idempotent retry.
	req4 := Request{
		ProtocolVersion: protocolVersion,
		RequestID:       "req-r004",
		ProjectID:       head3.ProjectID,
		BaseRevision:    head3.Current.Number,
		AllowedWriteIDs: []string{"accents", "spark-a"},
		Ops: []EditOperation{
			{Op: "remove_layer", PartID: "accents"},
		},
	}
	prop4 := preview(t, store, req4)
	receipt4, replayed, err := store.Commit(t.Context(), prop4)
	if err != nil || replayed || receipt4.Revision != 4 {
		t.Fatalf("commit r004 failed: %+v %t %v", receipt4, replayed, err)
	}
	// Retry same proposal — must be idempotent and not duplicate history.
	if _, replayed, err := store.Commit(t.Context(), prop4); err != nil || !replayed {
		t.Fatalf("idempotent commit retry failed: replayed=%t err=%v", replayed, err)
	}
	head4, err := store.head()
	if err != nil {
		t.Fatal(err)
	}

	// 5. Restore r002 as r005.
	restoreReq := RestoreRequest{
		ProtocolVersion: protocolVersion,
		RequestID:       "req-restore-r005",
		ProjectID:       head4.ProjectID,
		Base:            head4.Current,
		Source:          head2.Current,
	}
	restoreReceipt, replayed, err := store.Restore(t.Context(), restoreReq)
	if err != nil || replayed || restoreReceipt.Revision != 5 {
		t.Fatalf("restore r005 failed: %+v %t %v", restoreReceipt, replayed, err)
	}
	head5, err := store.head()
	if err != nil {
		t.Fatal(err)
	}

	// Verify full recorded history.
	history, err = store.ReadHistory(t.Context())
	if err != nil {
		t.Fatalf("ReadHistory: %v", err)
	}
	if len(history) != 5 {
		t.Fatalf("expected 5 history records, got %d: %+v", len(history), history)
	}

	// Check r002 ordered actions.
	rec2 := history[1]
	if rec2.Seq != 2 || rec2.Kind != "commit" || rec2.Revision != 2 ||
		rec2.RevisionBlob != head2.Current.Blob || rec2.ParentRevision != 1 || rec2.RequestID != "req-r002" {
		t.Fatalf("unexpected r002 record: %+v", rec2)
	}
	wantOps2 := []string{"add_layer", "add_marks", "set_material_rgb", "translate_path"}
	gotOps2 := make([]string, len(rec2.Actions))
	for i, a := range rec2.Actions {
		gotOps2[i] = a.Op
	}
	if !slices.Equal(gotOps2, wantOps2) {
		t.Fatalf("r002 action order = %v, want %v", gotOps2, wantOps2)
	}
	if rec2.Actions[0].LayerID != "accents" || !slices.Equal(rec2.Actions[0].MarkIDs, []string{"spark-a"}) || rec2.Actions[0].Stage != "shade" {
		t.Fatalf("unexpected add_layer action: %+v", rec2.Actions[0])
	}
	if rec2.Actions[1].LayerID != "accents" || !slices.Equal(rec2.Actions[1].MarkIDs, []string{"spark-b"}) || rec2.Actions[1].Stage != "lineart" {
		t.Fatalf("unexpected add_marks action: %+v", rec2.Actions[1])
	}
	if rec2.Actions[2].LayerID != "left-eye" || !slices.Equal(rec2.Actions[2].MarkIDs, []string{"left-eye-iris"}) || rec2.Actions[2].Stage != "base" {
		t.Fatalf("unexpected set_material_rgb action: %+v", rec2.Actions[2])
	}
	if rec2.Actions[3].LayerID != "face" || !slices.Equal(rec2.Actions[3].MarkIDs, []string{"brow-right"}) || rec2.Actions[3].Stage != "lineart" {
		t.Fatalf("unexpected translate_path action: %+v", rec2.Actions[3])
	}

	// Check r003 actions (remove_mark + shape translate_path with dependent marks).
	rec3 := history[2]
	if rec3.Kind != "commit" || rec3.Revision != 3 || len(rec3.Actions) != 2 {
		t.Fatalf("unexpected r003 record: %+v", rec3)
	}
	if rec3.Actions[0].Op != "remove_mark" || !slices.Equal(rec3.Actions[0].MarkIDs, []string{"spark-b"}) {
		t.Fatalf("unexpected remove_mark action: %+v", rec3.Actions[0])
	}
	if rec3.Actions[1].Op != "translate_path" || !slices.Equal(rec3.Actions[1].ShapeIDs, []string{"face"}) || !slices.Contains(rec3.Actions[1].MarkIDs, "face-fill") {
		t.Fatalf("unexpected shape translate_path action: %+v", rec3.Actions[1])
	}

	// Check r004 remove_layer action.
	rec4 := history[3]
	if rec4.Kind != "commit" || rec4.Revision != 4 || len(rec4.Actions) != 1 ||
		rec4.Actions[0].Op != "remove_layer" || rec4.Actions[0].LayerID != "accents" ||
		!slices.Equal(rec4.Actions[0].MarkIDs, []string{"spark-a"}) {
		t.Fatalf("unexpected r004 remove_layer record: %+v", rec4)
	}

	// Check r005 restore record.
	rec5 := history[4]
	if rec5.Seq != 5 || rec5.Kind != "restore" || rec5.Revision != 5 ||
		rec5.RevisionBlob != head5.Current.Blob || rec5.ParentRevision != 4 ||
		rec5.RequestID != "req-restore-r005" || rec5.RestoreSource != 2 ||
		len(rec5.Actions) != 1 || rec5.Actions[0].Op != "restore" || rec5.Actions[0].TargetID != "r002" {
		t.Fatalf("unexpected r005 restore record: %+v", rec5)
	}

	// Verify ReadAllSnapshots returns r001..r005 in ascending order with full integrity.
	gotHead, snaps, err := store.ReadAllSnapshots(t.Context())
	if err != nil {
		t.Fatalf("ReadAllSnapshots: %v", err)
	}
	if gotHead != head5 {
		t.Fatalf("ReadAllSnapshots head = %+v, want %+v", gotHead, head5)
	}
	if len(snaps) != 5 {
		t.Fatalf("expected 5 snapshots, got %d", len(snaps))
	}
	wantRefs := []RevisionRef{head1.Current, head2.Current, head3.Current, head4.Current, head5.Current}
	for i, snap := range snaps {
		wantNum := i + 1
		if snap.Ref != wantRefs[i] || snap.Revision.ID != revisionID(wantNum) {
			t.Fatalf("snapshot[%d] = (%+v, %s), want (%+v, %s)", i, snap.Ref, snap.Revision.ID, wantRefs[i], revisionID(wantNum))
		}
		if i == 0 && snap.Parent != nil {
			t.Fatalf("r001 should have nil parent, got %+v", snap.Parent)
		}
		if i > 0 && (snap.Parent == nil || *snap.Parent != wantRefs[i-1]) {
			t.Fatalf("snapshot[%d] parent = %+v, want %+v", i, snap.Parent, wantRefs[i-1])
		}
	}
	if snaps[4].Restore == nil || snaps[4].Restore.Request.Source != head2.Current {
		t.Fatalf("r005 snapshot missing restore receipt: %+v", snaps[4].Restore)
	}
	if snaps[4].SourceBlob != snaps[1].SourceBlob || snaps[4].FrozenBlob != snaps[1].FrozenBlob {
		t.Fatalf("restored r005 should share blobs with r002")
	}
}

func TestTimelineHistoryMissingAndTruncatedTail(t *testing.T) {
	store, _ := setup(t, pilot.New())

	// Missing history file returns (nil, nil).
	if err := os.Remove(store.historyPath()); err != nil {
		t.Fatal(err)
	}
	records, err := store.ReadHistory(t.Context())
	if err != nil || records != nil {
		t.Fatalf("expected (nil, nil) for missing history, got (%v, %v)", records, err)
	}

	// Write valid records + duplicate (Revision, RequestID) + truncated trailing line.
	content := strings.Join([]string{
		`{"seq":1,"timestamp":"2026-01-01T00:00:00Z","kind":"init","revision":1}`,
		`{"seq":2,"timestamp":"2026-01-01T00:00:01Z","kind":"commit","revision":2,"request_id":"r2"}`,
		`{"seq":3,"timestamp":"2026-01-01T00:00:02Z","kind":"commit","revision":2,"request_id":"r2"}`,
		`{"seq":4,"timestamp":"2026-01-01T00:00:03Z","kind":"commit","revision":3,"request_id":"r3"`, // truncated!
	}, "\n")
	if err := os.WriteFile(store.historyPath(), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	records, err = store.ReadHistory(t.Context())
	if err != nil {
		t.Fatalf("ReadHistory with truncated tail failed: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected 2 deduplicated valid records, got %d: %+v", len(records), records)
	}
	if records[0].Revision != 1 || records[1].Revision != 2 || records[1].RequestID != "r2" {
		t.Fatalf("unexpected records: %+v", records)
	}

	// Appending after a crash-truncated trailing line must repair the tail so the journal stays valid.
	if err := store.AppendHistory(t.Context(), HistoryRecord{
		Kind: "commit", Revision: 3, RequestID: "r3-recovered",
	}); err != nil {
		t.Fatalf("AppendHistory after truncated tail failed: %v", err)
	}
	repaired, err := store.ReadHistory(t.Context())
	if err != nil {
		t.Fatalf("ReadHistory after tail repair failed: %v", err)
	}
	if len(repaired) != 3 || repaired[2].Revision != 3 || repaired[2].RequestID != "r3-recovered" {
		t.Fatalf("unexpected repaired history: %+v", repaired)
	}

	// Also verify appending after a valid line lacking a trailing newline repairs cleanly.
	noNewline := `{"seq":1,"timestamp":"2026-01-01T00:00:00Z","kind":"init","revision":1}`
	if err := os.WriteFile(store.historyPath(), []byte(noNewline), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendHistory(t.Context(), HistoryRecord{
		Kind: "commit", Revision: 2, RequestID: "r2-after-nonl",
	}); err != nil {
		t.Fatalf("AppendHistory after missing newline failed: %v", err)
	}
	repaired, err = store.ReadHistory(t.Context())
	if err != nil || len(repaired) != 2 || repaired[1].RequestID != "r2-after-nonl" {
		t.Fatalf("ReadHistory after missing-newline repair = (%+v, %v)", repaired, err)
	}

	// Corrupt interior line must fail.
	corruptInterior := strings.Join([]string{
		`{"seq":1,"timestamp":"2026-01-01T00:00:00Z","kind":"init","revision":1}`,
		`{not-valid-json`,
		`{"seq":2,"timestamp":"2026-01-01T00:00:01Z","kind":"commit","revision":2,"request_id":"r2"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(store.historyPath(), []byte(corruptInterior), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadHistory(t.Context()); err == nil {
		t.Fatal("expected error for corrupt interior line")
	}
}

func TestTimelineHistoryAppendManualAndDedup(t *testing.T) {
	store, _ := setup(t, pilot.New())

	// Manual events without RequestID are preserved distinctly with monotonic Seq.
	for i := range 2 {
		err := store.AppendHistory(t.Context(), HistoryRecord{
			Kind: "manual",
			Actions: []HistoryAction{{
				Op:       "stroke_preview",
				TargetID: "sketch-line",
			}},
		})
		if err != nil {
			t.Fatalf("AppendHistory manual %d: %v", i, err)
		}
	}

	// Duplicate commit record is ignored idempotently.
	dup := HistoryRecord{Kind: "commit", Revision: 99, RequestID: "dup-req"}
	if err := store.AppendHistory(t.Context(), dup); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendHistory(t.Context(), dup); err != nil {
		t.Fatal(err)
	}

	// Missing Kind returns E_SCHEMA.
	if err := store.AppendHistory(t.Context(), HistoryRecord{}); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for empty kind, got %v", err)
	}

	// Cancelled context is rejected.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.AppendHistory(ctx, HistoryRecord{Kind: "manual"}); err == nil {
		t.Fatal("expected error for cancelled context")
	}

	records, err := store.ReadHistory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// 1 init + 2 manual + 1 deduplicated commit = 4 records.
	if len(records) != 4 {
		t.Fatalf("expected 4 records, got %d: %+v", len(records), records)
	}
	for i, rec := range records {
		if rec.Seq != uint64(i+1) {
			t.Fatalf("record[%d].Seq = %d, want %d", i, rec.Seq, i+1)
		}
	}
}

func TestTimelineHistoryFailedCommitDoesNotRecord(t *testing.T) {
	store, head := setup(t, pilot.New())
	p := preview(t, store, request(head, "forged-req", 70))
	p.Candidate.Brief.Prompt = "tampered"
	_, p.CandidateDigest, _ = proposalDigests(p.Request, p.Candidate)

	if _, _, err := store.Commit(t.Context(), p); err == nil {
		t.Fatal("expected forged commit to fail")
	}
	records, err := store.ReadHistory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Revision != 1 {
		t.Fatalf("failed commit polluted history: %+v", records)
	}
}

func TestReadAllSnapshotsDigestIntegrity(t *testing.T) {
	store, head := setup(t, pilot.New())
	p := preview(t, store, request(head, "ok-req", 70))
	if _, _, err := store.Commit(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	_, snaps, err := store.ReadAllSnapshots(t.Context())
	if err != nil || len(snaps) != 2 {
		t.Fatalf("ReadAllSnapshots failed: len=%d err=%v", len(snaps), err)
	}

	// Corrupt r001's frozen asset blob and ensure ReadAllSnapshots catches it.
	if err := os.WriteFile(filepath.Join(store.Dir, "assets", snaps[0].FrozenBlob), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReadAllSnapshots(t.Context()); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("expected digest mismatch error, got %v", err)
	}
}
