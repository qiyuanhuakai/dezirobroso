package workspace

import (
	"bytes"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestAddLayerWithSavedLock(t *testing.T) {
	store, head := setup(t, pilot.New())
	mark := pilot.Mark{ID: "saved-wash", Stage: pilot.Shade, Color: "#a68960", Path: "M 25 25 L 43 25 L 42 42 Z"}
	edit := EditOperation{Op: "add_layer", PartID: "saved-paint", Layer: &LayerAddition{
		Name: "Saved wash", Locked: true, Marks: []pilot.Mark{mark},
	}}
	raw, err := json.Marshal(geometryRequest(head, []string{"saved-paint", mark.ID}, edit))
	if err != nil {
		t.Fatal(err)
	}
	request, err := ReadRequest(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), preview(t, store, request)); err != nil {
		t.Fatal(err)
	}
	head, saved, err := store.ReadSnapshots(t.Context(), "r002")
	if err != nil {
		t.Fatal(err)
	}
	if layer := saved[0].Revision.Layers[0]; layer.ID != "saved-paint" || !layer.Locked {
		t.Fatalf("layer creation did not preserve the lock: %+v", layer)
	}
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{"saved-paint", mark.ID},
		EditOperation{Op: "remove_mark", PartID: mark.ID}))
	expectCode(t, err, "E_LAYER_LOCKED")
}

func TestAddMarksPreservesExistingPaint(t *testing.T) {
	project := pilot.New()
	outline := pilot.Mark{ID: "hand-outline", Stage: pilot.Lineart, Color: "#604836", Stroke: 1, Path: "M 30 32 Q 33 27 40 34"}
	wash := pilot.Mark{ID: "hand-wash", Stage: pilot.Shade, Color: "#a68960", Path: "M 25 25 L 43 25 L 42 42 Z"}
	detail := pilot.Mark{ID: "finger-crease", Stage: pilot.Lineart, Color: "#604836", Stroke: 0.7, Path: "M 32 33 Q 34 31 36 34"}
	before, err := project.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "hand-shade", Name: "Wash", Locked: true, Marks: []pilot.Mark{wash}},
		{ID: "hand-line", Name: "Outline", Marks: []pilot.Mark{outline}},
	})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = before
	store, head := setup(t, project)
	add := EditOperation{Op: "add_marks", PartID: "hand-line", Marks: []pilot.Mark{detail}}
	req := geometryRequest(head, []string{"hand-line"}, add)
	_, err = store.Preview(t.Context(), req)
	expectCode(t, err, "E_WRITE_SCOPE")
	req.AllowedWriteIDs = append(req.AllowedWriteIDs, detail.ID)
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	req, err = ReadRequest(bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	proposal := preview(t, store, req)
	candidate := proposal.Candidate
	if !slices.Equal(proposal.ChangedIDs, req.AllowedWriteIDs) ||
		!reflect.DeepEqual(candidate.Layers[0], before.Layers[0]) ||
		!reflect.DeepEqual(candidate.Frozen[:2], before.Frozen) ||
		!reflect.DeepEqual(candidate.Layers[1].Marks, []pilot.Mark{outline, detail}) {
		t.Fatalf("adding the detail changed existing paint or write scope: %v", proposal.ChangedIDs)
	}
	add.PartID = "hand-shade"
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{add.PartID, detail.ID}, add))
	expectCode(t, err, "E_LAYER_LOCKED")
	add.PartID = "hand-line"
	add.Marks = []pilot.Mark{outline}
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{add.PartID, outline.ID}, add))
	expectCode(t, err, "E_ID")
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	head, snapshots, err := store.ReadSnapshots(t.Context(), "r002")
	if err != nil || !reflect.DeepEqual(snapshots[0].Revision, candidate) {
		t.Fatalf("saved detail differs from the preview: %v", err)
	}
	remove := EditOperation{Op: "remove_mark", PartID: detail.ID}
	replacement := detail
	replacement.ID = "cuff-return"
	add.PartID, add.Marks = "hand-line", []pilot.Mark{replacement}
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{detail.ID}, remove))
	expectCode(t, err, "E_WRITE_SCOPE")
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{"hand-shade", wash.ID},
		EditOperation{Op: "remove_mark", PartID: wash.ID}))
	expectCode(t, err, "E_LAYER_LOCKED")
	req = geometryRequest(head, []string{"hand-line", detail.ID, replacement.ID}, remove, add)
	req.RequestID = "replace-crease"
	changed := preview(t, store, req)
	if !slices.Equal(changed.ChangedIDs, []string{"hand-line", replacement.ID, detail.ID}) ||
		!reflect.DeepEqual(changed.Candidate.Layers[1].Marks, []pilot.Mark{outline, replacement}) ||
		!reflect.DeepEqual(changed.Candidate.Frozen[:2], before.Frozen) {
		t.Fatalf("same-count replacement changed unrelated data or omitted write IDs: %v", changed.ChangedIDs)
	}
	if _, _, err := store.Commit(t.Context(), changed); err != nil {
		t.Fatal(err)
	}
}

func TestLayerRemovalIncludesDeletedAndReparentedPaint(t *testing.T) {
	project := pilot.New()
	base := pilot.Mark{ID: "scarf-fill", Stage: pilot.Base, Color: "#334466", Path: "M 30 30 L 62 30 L 62 60 Z"}
	fold := pilot.Mark{ID: "scarf-fold", Stage: pilot.Shade, Color: "#223355", Path: "M 31 31 L 48 32 L 48 39 Z"}
	face := pilot.Mark{ID: "face-fill", Stage: pilot.Base, Color: "#d8aca0", Path: "M 100 100 L 115 100 L 115 120 Z"}
	revision, err := project.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "face", Name: "Face", Locked: true, Marks: []pilot.Mark{face}},
		{ID: "scarf", Name: "Scarf", Marks: []pilot.Mark{base, fold}},
	})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = revision
	store, head := setup(t, project)
	request := geometryRequest(head, []string{"scarf", "cape"}, EditOperation{Op: "remove_layer", PartID: "scarf"},
		EditOperation{Op: "add_layer", PartID: "cape", Layer: &LayerAddition{Name: "Cape", Marks: []pilot.Mark{base}}})
	_, err = store.Preview(t.Context(), request)
	expectCode(t, err, "E_WRITE_SCOPE")
	request.AllowedWriteIDs = append(request.AllowedWriteIDs, base.ID)
	_, err = store.Preview(t.Context(), request)
	expectCode(t, err, "E_WRITE_SCOPE")
	request.AllowedWriteIDs = append(request.AllowedWriteIDs, fold.ID)
	frozen := preview(t, store, request)
	if !slices.Equal(frozen.Candidate.Edit.RemovedLayers, []string{"scarf"}) ||
		!slices.Equal(frozen.Candidate.Edit.AddedLayers, []string{"cape"}) || frozen.Candidate.Layers[0].ID != "cape" ||
		!slices.Contains(frozen.ChangedIDs, base.ID) || !slices.Contains(frozen.ChangedIDs, fold.ID) {
		t.Fatalf("unexpected replacement scope: %+v; writes %v", frozen.Candidate.Edit, frozen.ChangedIDs)
	}
	if _, _, err := store.Commit(t.Context(), frozen); err != nil {
		t.Fatal(err)
	}
	_, snapshots, err := store.ReadSnapshots(t.Context(), "r001", "r002")
	if err != nil || !reflect.DeepEqual(snapshots[0].Revision.Layers, revision.Layers) ||
		!reflect.DeepEqual(snapshots[1].Revision, frozen.Candidate) {
		t.Fatalf("could not read original and replaced snapshots: %v", err)
	}
}

func TestStructuralProposalPublishesFrozenResult(t *testing.T) {
	store, head := setup(t, pilot.New())
	_, p, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	before := p.Revisions[0]
	req := lengthRequest(head, before, 0.49)
	req.AllowedWriteIDs = []string{pilot.FringeShape}
	_, err = store.Plan(t.Context(), req)
	expectCode(t, err, "E_WRITE_SCOPE")

	req.AllowedWriteIDs = before.FringeWriteIDs()
	plan, err := store.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.Commit(t.Context(), plan)
	expectCode(t, err, "E_PREVIEW_REQUIRED")
	if _, err := os.Stat(filepath.Join(store.Dir, "cache")); !os.IsNotExist(err) {
		t.Fatalf("plan created preview storage: %v", err)
	}
	frozen := preview(t, store, req)
	if plan.CandidateDigest != frozen.CandidateDigest ||
		!slices.Equal(frozen.ChangedIDs, before.FringeWriteIDs()) ||
		frozen.Candidate.Edit.NewLength != 28 || len(frozen.Candidate.Edit.Recomputed) != 8 {
		t.Fatalf("unexpected structural effect: %+v; writes %v", frozen.Candidate.Edit, frozen.ChangedIDs)
	}
	if frozen.Candidate.Shapes[pilot.FringeShadeShape].Path == before.Shapes[pilot.FringeShadeShape].Path {
		t.Fatal("shade guide did not follow the stretch")
	}
	if got, err := store.head(); err != nil || got != head {
		t.Fatalf("preview changed the head: %v", err)
	}

	oldImage := renderSnapshot(t, before, "")
	candidateImage := renderSnapshot(t, frozen.Candidate, "")
	oldFringe := renderSnapshot(t, before, pilot.FringeShape)
	newFringe := renderSnapshot(t, frozen.Candidate, pilot.FringeShape)
	changed := 0
	for y := range pilot.Height {
		for x := range pilot.Width {
			if oldImage.NRGBAAt(x, y) == candidateImage.NRGBAAt(x, y) {
				continue
			}
			changed++
			if oldFringe.NRGBAAt(x, y).A == 0 && newFringe.NRGBAAt(x, y).A == 0 {
				t.Fatalf("change escapes visible fringe at (%d,%d)", x, y)
			}
		}
	}
	if changed == 0 {
		t.Fatal("structural edit did not change the rendering")
	}

	receipt, replayed, err := store.Commit(t.Context(), frozen)
	if err != nil || replayed || receipt.Revision != 2 {
		t.Fatalf("failed structural commit: %+v %t %v", receipt, replayed, err)
	}
	cache := filepath.Join(store.Dir, previewDir)
	records, err := os.ReadDir(cache)
	if err != nil || len(records) != 1 {
		t.Fatalf("unexpected preview storage: %v, %v", records, err)
	}
	if err := os.Remove(filepath.Join(cache, records[0].Name())); err != nil {
		t.Fatal(err)
	}
	_, reopened, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reopened.Revisions[1], frozen.Candidate) ||
		!bytes.Equal(candidateImage.Pix, renderSnapshot(t, reopened.Revisions[1], "").Pix) {
		t.Fatal("published snapshot differs from its preview after cache clear")
	}
	if !bytes.Equal(oldImage.Pix, renderSnapshot(t, reopened.Revisions[0], "").Pix) {
		t.Fatal("historical snapshot drift")
	}
	retry, replayed, err := store.Commit(t.Context(), frozen)
	if err != nil || !replayed || !reflect.DeepEqual(receipt, retry) {
		t.Fatalf("missing durable retry receipt: %+v %t %v", retry, replayed, err)
	}
}

func TestRehashingGeometryDoesNotReplaceIssuedPreview(t *testing.T) {
	store, head := setup(t, pilot.New())
	before := pilot.New().Revisions[0]
	proposal := preview(t, store, lengthRequest(head, before, 0.49))
	shape := proposal.Candidate.Shapes[pilot.FringeShape]
	shape.Path = strings.Replace(shape.Path, "M 135 148", "M 135 149", 1)
	proposal.Candidate.Shapes[pilot.FringeShape] = shape
	index := 0
	for _, layer := range proposal.Candidate.Layers {
		for _, mark := range layer.Marks {
			if mark.Source == pilot.FringeShape {
				proposal.Candidate.Frozen[index].Path = shape.Path
			}
			if mark.Clip == pilot.FringeShape {
				proposal.Candidate.Frozen[index].ClipPath = shape.Path
			}
			index++
		}
	}
	_, proposal.CandidateDigest, _ = proposalDigests(proposal.Request, proposal.Candidate)
	_, _, err := store.Commit(t.Context(), proposal)
	expectCode(t, err, "E_PREVIEW_REQUIRED")
}

func TestStructuralConflictAndGeneratorFallback(t *testing.T) {
	t.Run("retouch", func(t *testing.T) {
		p := pilot.New()
		if err := p.RetouchShade("fringe-tip-shadow", "M 270 189 Q 300 205 352 231 L 335 244 L 270 222 Z"); err != nil {
			t.Fatal(err)
		}
		store, head := setup(t, p)
		current := p.Revisions[1]
		_, err := store.Preview(t.Context(), lengthRequest(head, current, 0.49))
		expectCode(t, err, "E_OVERRIDE_CONFLICT")
		got, reopened, err := store.Read()
		if err != nil || got != head || !reflect.DeepEqual(reopened.Revisions[1], current) {
			t.Fatalf("conflict changed the accepted content: %v", err)
		}
	})
	t.Run("missing generator", func(t *testing.T) {
		p := pilot.New()
		rev := p.Revisions[0]
		before := renderSnapshot(t, rev, "")
		shape := rev.Shapes[pilot.FringeShape]
		shape.Rule = "fringe.retired"
		rev.Shapes[pilot.FringeShape] = shape
		store, head := setup(t, p)
		_, loaded, err := store.Read()
		if err != nil || !bytes.Equal(renderSnapshot(t, loaded.Revisions[0], "").Pix, before.Pix) {
			t.Fatalf("missing generator prevented frozen replay: %v", err)
		}
		_, err = store.Preview(t.Context(), lengthRequest(head, rev, 0.49))
		expectCode(t, err, "E_UNSUPPORTED_GENERATOR")
	})
}

func lengthRequest(head Head, rev pilot.Revision, factor float64) Request {
	return Request{
		ProtocolVersion: "0.1", RequestID: "length-demo", ProjectID: head.ProjectID,
		BaseRevision: head.Current.Number, AllowedWriteIDs: rev.FringeWriteIDs(),
		Ops: []EditOperation{{Op: "edit_path_length", PartID: pilot.FringeShape, Generator: pilot.FringeGenerator, Mode: "stretch", Factor: &factor}},
	}
}

func renderSnapshot(t *testing.T, rev pilot.Revision, layer string) *image.NRGBA {
	t.Helper()
	img, err := pilot.Render(rev, "full", layer)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestRemoveShapeRejectsInUseAndPrunesUnused(t *testing.T) {
	project := pilot.New()
	shapes := map[string]pilot.Shape{
		"s-keep":  {Path: "M 10 10 L 30 10 L 30 30 L 10 30 Z"},
		"s-prune": {Path: "M 40 40 L 60 40 L 60 60 L 40 60 Z"},
	}
	rev, err := project.Revisions[0].RebuildDrawing(shapes, []pilot.Layer{
		{ID: "keep", Name: "Keep", Marks: []pilot.Mark{{ID: "m-keep", Stage: pilot.Base, Source: "s-keep", Color: "#445566"}}},
		{ID: "temp", Name: "Temp", Marks: []pilot.Mark{{ID: "m-temp", Stage: pilot.Base, Source: "s-prune", Color: "#aa5544"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
	store, head := setup(t, project)

	// Deleting a shape still referenced by a surviving mark must fail.
	inUseReq := geometryRequest(head, []string{"s-prune"}, EditOperation{Op: "remove_shape", PartID: "s-prune"})
	if _, err := store.Preview(t.Context(), inUseReq); err == nil {
		t.Fatal("expected remove_shape on in-use shape to fail")
	}

	// Deleting a missing shape must return E_ID.
	missingReq := geometryRequest(head, []string{"s-missing"}, EditOperation{Op: "remove_shape", PartID: "s-missing"})
	_, err = store.Preview(t.Context(), missingReq)
	expectCode(t, err, "E_ID")

	// Removing the referencing layer and shape in the same transaction succeeds.
	pruneReq := geometryRequest(head, []string{"temp", "m-temp", "s-prune"},
		EditOperation{Op: "remove_layer", PartID: "temp"},
		EditOperation{Op: "remove_shape", PartID: "s-prune"},
	)
	frozen := preview(t, store, pruneReq)
	if _, exists := frozen.Candidate.Shapes["s-prune"]; exists {
		t.Fatal("expected s-prune to be removed")
	}
	if _, exists := frozen.Candidate.Shapes["s-keep"]; !exists {
		t.Fatal("expected s-keep to remain")
	}
	if !slices.Contains(frozen.ChangedIDs, "s-prune") {
		t.Fatalf("expected s-prune in ChangedIDs, got %v", frozen.ChangedIDs)
	}
	if _, _, err := store.Commit(t.Context(), frozen); err != nil {
		t.Fatal(err)
	}
}
