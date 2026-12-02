package workspace

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestUniformStrokeWidthReplaysAClippedSharedOutline(t *testing.T) {
	project := pilot.New()
	const drawingPath = "M 12 12 L 42 12 L 42 35 L 12 35 Z"
	const clipPath = "M 10 10 L 29 10 L 29 40 L 10 40 Z"
	before, err := project.Revisions[0].RebuildDrawing(
		map[string]pilot.Shape{"shared": {Path: drawingPath}, "clip": {Path: clipPath}},
		[]pilot.Layer{{ID: "drawing", Marks: []pilot.Mark{
			{ID: "fill", Stage: pilot.Base, Source: "shared", Color: "#a85a63"},
			{ID: "outline", Stage: pilot.Lineart, Source: "shared", Clip: "clip", Color: "#431f25", Stroke: 1.25},
		}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = before
	store, head := setup(t, project)
	width := float32(3.5)
	op := EditOperation{Op: "set_stroke_width", PartID: "outline", StrokeWidth: &width}
	req := geometryRequest(head, []string{"outline"}, op)
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	req, err = ReadRequest(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	_, err = store.Plan(ctx, geometryRequest(head, []string{"fill"}, op))
	expectCode(t, err, "E_WRITE_SCOPE")
	plan, err := store.Plan(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.Commit(ctx, plan)
	expectCode(t, err, "E_PREVIEW_REQUIRED")

	proposal := preview(t, store, req)
	after := proposal.Candidate
	wantOutline := before.Frozen[1]
	wantOutline.Stroke = width
	if !slices.Equal(proposal.ChangedIDs, []string{"outline"}) ||
		!reflect.DeepEqual(before.Shapes, after.Shapes) ||
		!before.Frozen[0].Equal(after.Frozen[0]) || !wantOutline.Equal(after.Frozen[1]) ||
		after.Edit == nil || !slices.Equal(after.Edit.Recomputed, []string{"outline"}) {
		t.Fatalf("width edit changed source geometry, mask, or neighboring paint: %+v", proposal.ChangedIDs)
	}
	object, err := after.ScopeObject(pilot.Scope{Kind: "mark", ID: "outline"})
	if err != nil || object.StrokeWidth != width || !slices.Contains(object.EditOps, "set_stroke_width") {
		t.Fatalf("width missing from observation: %+v %v", object, err)
	}
	_, diff := pilot.CompareImages(renderSnapshot(t, before, ""), renderSnapshot(t, after, ""))
	if diff.Changed == 0 || diff.Bounds[0]+diff.Bounds[2] > 29 {
		t.Fatalf("visible changes missing or outside the clip: %+v", diff)
	}
	if _, _, err := store.Commit(ctx, proposal); err != nil {
		t.Fatal(err)
	}
	_, reopened, err := store.Read()
	if err != nil || !reflect.DeepEqual(reopened.Revisions[1], after) {
		t.Fatalf("width edit did not replay after reopen: %v", err)
	}

	current, err := store.head()
	if err != nil {
		t.Fatal(err)
	}
	op.PartID = "fill"
	_, err = store.Plan(ctx, geometryRequest(current, []string{"fill"}, op))
	expectCode(t, err, "E_ID")
}
