package workspace

import (
	"reflect"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestLayerLockProtectsPaintAndSharedGeometry(t *testing.T) {
	project := pilot.New()
	shape := "shared-face-outline"
	original := "M 20 20 L 80 20 L 80 80 L 20 80 Z"
	rev, err := project.Revisions[0].RebuildDrawing(map[string]pilot.Shape{shape: {Path: original}}, []pilot.Layer{
		{ID: "face", Name: "Face", Marks: []pilot.Mark{{ID: "fill", Stage: pilot.Base, Source: shape, Color: "#ffaabb"}}},
		{ID: "hair", Name: "Hair", Marks: []pilot.Mark{{ID: "shadow", Stage: pilot.Shade, Clip: shape, Color: "#665566", Path: original}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
	store, head := setup(t, project)
	lock, unlock := true, false
	lockOp := EditOperation{Op: "set_layer_lock", PartID: "face", Locked: &lock}
	locked := preview(t, store, geometryRequest(head, []string{"face"}, lockOp))
	if !slices.Equal(locked.ChangedIDs, []string{"face"}) || !reflect.DeepEqual(rev.Frozen, locked.Candidate.Frozen) {
		t.Fatal("locking changed drawing data or had the wrong write scope")
	}
	if _, _, err := store.Commit(t.Context(), locked); err != nil {
		t.Fatal(err)
	}
	store = Store{Dir: store.Dir}
	head, views, err := store.ReadSnapshots(t.Context(), "", "r001")
	if err != nil {
		t.Fatal(err)
	}
	current := views[0].Revision
	if !current.Layers[0].Locked || views[1].Revision.Layers[0].Locked {
		t.Fatal("reopening did not preserve per-revision locks")
	}
	for _, scope := range []pilot.Scope{{Kind: "mark", ID: "fill"}, {Kind: "shape", ID: shape}} {
		object, err := current.ScopeObject(scope)
		if err != nil || !object.Locked || len(object.EditOps) != 0 {
			t.Fatalf("unexpected protected object: %+v %v", object, err)
		}
	}
	color := EditOperation{Op: "set_material_rgb", PartID: "fill", Slot: "base", RGB: []int{220, 140, 100}}
	geometry := EditOperation{Op: "translate_path", PartID: shape, Translation: &PathTranslation{Target: "shape", DX: 2}}
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{"fill"}, color))
	expectCode(t, err, "E_LAYER_LOCKED")
	_, err = store.Plan(t.Context(), geometryRequest(head, []string{shape, "fill", "shadow"}, geometry))
	expectCode(t, err, "E_LAYER_LOCKED")
	lockOp.Locked = &unlock
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{"face", "fill"}, lockOp, color))
	expectCode(t, err, "E_SCHEMA")
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{"shadow"},
		EditOperation{Op: "set_material_rgb", PartID: "shadow", Slot: "shade", RGB: []int{90, 60, 40}}))
	if err != nil {
		t.Fatalf("unlocked layer could not be edited: %v", err)
	}
	unlockRequest := geometryRequest(head, []string{"face"}, lockOp)
	unlockRequest.RequestID = "unlock-face"
	unlocked := preview(t, store, unlockRequest)
	if _, _, err := store.Commit(t.Context(), unlocked); err != nil {
		t.Fatal(err)
	}
	head, _, err = store.ReadSnapshots(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	changed := preview(t, store, geometryRequest(head, []string{shape, "fill", "shadow"}, geometry))
	if !slices.Equal(changed.ChangedIDs, []string{shape, "fill", "shadow"}) {
		t.Fatalf("unexpected dependent writes after unlock: %v", changed.ChangedIDs)
	}
}
