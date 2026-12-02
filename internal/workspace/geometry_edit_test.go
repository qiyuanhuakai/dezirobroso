package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

const eyePath = "M 188 264 C 195 252 206 250 215 253 C 225 254 235 258 242 265 C 235 271 224 275 215 274 C 204 274 194 271 188 264 Z"
const detailPath = "M 338 469 L 356 466 L 360 478 L 341 483 Z"

func TestFreeformShapeRebuildsClipsAndReopens(t *testing.T) {
	p := pilot.New()
	before := p.Revisions[0]
	store, head := setup(t, p)
	op := EditOperation{Op: "set_path", PartID: "left-eye", Path: &PathEdit{Target: "shape", Value: eyePath}}
	req := geometryRequest(head, []string{"left-eye"}, op)
	_, err := store.Plan(t.Context(), req)
	expectCode(t, err, "E_WRITE_SCOPE")
	req.AllowedWriteIDs = before.ShapeWriteIDs()["left-eye"]
	candidate := preview(t, store, req)
	if !slices.Equal(candidate.ChangedIDs, req.AllowedWriteIDs) ||
		!slices.Equal(candidate.Candidate.Edit.PathIDs, []string{"left-eye"}) {
		t.Fatalf("unexpected geometry writes: %v", candidate.ChangedIDs)
	}
	for _, frozen := range candidate.Candidate.Frozen {
		if frozen.ID == "left-eye-iris" && frozen.ClipPath != eyePath {
			t.Fatal("iris did not receive the new clipping shape")
		}
	}
	if _, _, err := store.Commit(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	_, reopened, err := store.Read()
	if err != nil || !reflect.DeepEqual(reopened.Revisions[1], candidate.Candidate) {
		t.Fatalf("could not replay accepted shape: %v", err)
	}
	if bytes.Equal(renderSnapshot(t, before, "").Pix, renderSnapshot(t, reopened.Revisions[1], "").Pix) {
		t.Fatal("closed shape edit did not change pixels")
	}
}

func TestShapeEditCanDeclareHundredsOfDependentStrokes(t *testing.T) {
	const bound = "M 0 0 L 10 0 L 10 10 L 0 10 Z"
	const revised = "M 1 0 L 15 0 L 15 10 L 1 10 Z"
	paint := make([]pilot.Mark, 300)
	for i := range paint {
		paint[i] = pilot.Mark{
			ID: fmt.Sprintf("strand-%d", i), Stage: pilot.Lineart, Color: "#50372f",
			Path: "M 0 2 L 20 2", Stroke: 1, OccludedBy: []string{"figure"},
		}
	}
	wire, err := json.Marshal(pilot.Plan{
		Format: pilot.PlanFormat, Canvas: [2]int{32, 24},
		Brief:  pilot.Brief{Title: "Figure and strands", Prompt: "Shared foreground shape"},
		Shapes: map[string]pilot.Shape{"figure": {Path: bound}},
		Layers: []pilot.Layer{{ID: "strands", Name: "Strands", Marks: paint}},
	})
	if err != nil {
		t.Fatal(err)
	}
	project, err := pilot.ReadPlan(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	store, head := setup(t, project)
	all := project.Revisions[0].ShapeWriteIDs()["figure"]
	op := EditOperation{Op: "set_path", PartID: "figure", Path: &PathEdit{Target: "shape", Value: revised}}
	req := geometryRequest(head, all[:len(all)-1], op)
	_, err = store.Plan(t.Context(), req)
	expectCode(t, err, "E_WRITE_SCOPE")
	var scope *WriteScopeViolation
	if !errors.As(err, &scope) || !slices.Equal(scope.RequiredIDs, all) || !slices.Equal(scope.MissingIDs, all[len(all)-1:]) ||
		scope.Base == nil || *scope.Base != head.Current || scope.StageImpact == nil || len(scope.StageImpact.Stages[0].Marks) != len(paint) {
		t.Fatalf("expected the full write set and missing strand, got %v", err)
	}
	req.AllowedWriteIDs = all
	candidate := preview(t, store, req)
	if len(candidate.ChangedIDs) != len(paint)+1 {
		t.Fatalf("shape and all strand bindings must be scoped, got %d", len(candidate.ChangedIDs))
	}
	for _, frozen := range candidate.Candidate.Frozen {
		if !slices.Equal(frozen.OcclusionPaths, []string{revised}) {
			t.Fatalf("strand %q kept the prior occlusion", frozen.ID)
		}
	}
	if _, _, err := store.Commit(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
}

func TestAddingLayerSupportsLaterPaintOperationsInBatch(t *testing.T) {
	store, head := setup(t, pilot.New())
	add := EditOperation{Op: "add_layer", PartID: "tide-pin", Layer: &LayerAddition{
		Name: "潮汐胸针", AfterLayerID: "collar", Marks: []pilot.Mark{
			{ID: "pin-surface", Stage: pilot.Base, Color: "#000000", Path: detailPath},
		},
	}}
	repath := EditOperation{Op: "set_path", PartID: "pin-surface",
		Path: &PathEdit{Target: "paint", Value: "M 336 471 L 355 467 L 357 479 L 340 485 Z"}}
	recolor := EditOperation{Op: "set_material_rgb", PartID: "pin-surface", Slot: "base", RGB: []int{106, 155, 141}}
	req := geometryRequest(head, []string{"tide-pin", "pin-surface"}, add, repath, recolor)
	wire, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	req, err = ReadRequest(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	p := preview(t, store, req)
	last := p.Candidate.Layers[len(p.Candidate.Layers)-1]
	if last.ID != "tide-pin" || last.Marks[0].Path != repath.Path.Value || last.Marks[0].Color != "#6a9b8d" {
		t.Fatalf("batch or insertion order mismatch: %+v", last)
	}
	_, _, err = store.Commit(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
}

func TestShapeEditRefreezesOccludingMask(t *testing.T) {
	store, head := setup(t, pilot.New())
	cable := pilot.Mark{ID: "cable", Stage: pilot.Lineart, Color: "#882020",
		Path: "M 160 262 L 270 262", Stroke: 2}
	add := EditOperation{Op: "add_layer", PartID: "rigging", Layer: &LayerAddition{
		Name: "Rigging", AfterLayerID: "collar", Marks: []pilot.Mark{cable},
	}}
	request := geometryRequest(head, []string{"rigging", "cable"}, add)
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	request, err = ReadRequest(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), preview(t, store, request)); err != nil {
		t.Fatal(err)
	}
	head, project, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	masks := []string{"left-eye"}
	mask := geometryRequest(head, []string{"cable"}, EditOperation{
		Op: "set_occlusion", PartID: "cable", OccludedBy: &masks,
	})
	mask.RequestID = "occlude-existing-cable"
	raw, err = json.Marshal(mask)
	if err != nil {
		t.Fatal(err)
	}
	mask, err = ReadRequest(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	masked := preview(t, store, mask)
	if !slices.Equal(masked.ChangedIDs, []string{"cable"}) {
		t.Fatalf("occlusion edit changed unrelated data: %v", masked.ChangedIDs)
	}
	if _, _, err := store.Commit(t.Context(), masked); err != nil {
		t.Fatal(err)
	}
	head, project, err = store.Read()
	if err != nil {
		t.Fatal(err)
	}
	before := project.Revisions[2]
	ids := before.ShapeWriteIDs()["left-eye"]
	if !slices.Contains(ids, "cable") {
		t.Fatal("write scope does not include the occluded stroke")
	}
	edit := geometryRequest(head, ids, EditOperation{Op: "set_path", PartID: "left-eye",
		Path: &PathEdit{Target: "shape", Value: eyePath}})
	edit.RequestID = "move-cable-occluder"
	p := preview(t, store, edit)
	if !slices.Contains(p.ChangedIDs, "cable") || !slices.Contains(p.Candidate.Edit.Recomputed, "cable") {
		t.Fatal("mask change did not update the cable")
	}
	for _, op := range p.Candidate.Frozen {
		if op.ID == "cable" && (!slices.Equal(op.OcclusionPaths, []string{eyePath}) || op.Path != cable.Path) {
			t.Fatalf("unexpected cable operation: %+v", op)
		}
	}

	none := []string{}
	clear := geometryRequest(head, []string{"cable"}, EditOperation{
		Op: "set_occlusion", PartID: "cable", OccludedBy: &none,
	})
	clear.RequestID = "restore-complete-cable"
	cleared := preview(t, store, clear)
	for _, op := range cleared.Candidate.Frozen {
		if op.ID == "cable" && (len(op.OcclusionPaths) != 0 || op.Path != cable.Path) {
			t.Fatalf("unmasking changed the cable geometry: %+v", op)
		}
	}
	raw, err = json.Marshal(cleared)
	if err != nil {
		t.Fatal(err)
	}
	cleared, err = ReadProposal(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), cleared); err != nil {
		t.Fatalf("could not commit the saved unmasking preview: %v", err)
	}
}

func TestFreeformGeometryPreservesManualPaint(t *testing.T) {
	p := pilot.New()
	if err := p.RetouchShade("left-eye-light", "M 205 257 L 212 257 L 212 262 L 205 262 Z"); err != nil {
		t.Fatal(err)
	}
	store, head := setup(t, p)
	before := p.Revisions[1]
	operations := []EditOperation{
		{Op: "set_path", PartID: "left-eye", Path: &PathEdit{Target: "shape", Value: eyePath}},
		{Op: "translate_path", PartID: "left-eye", Translation: &PathTranslation{Target: "shape", DX: 2, DY: 1}},
	}
	for _, op := range operations {
		_, err := store.Preview(t.Context(), geometryRequest(head, before.ShapeWriteIDs()["left-eye"], op))
		expectCode(t, err, "E_OVERRIDE_CONFLICT")
	}
	current, after, err := store.Read()
	if err != nil || current != head || !reflect.DeepEqual(after.Revisions[1], before) {
		t.Fatalf("manual paint changed: %v", err)
	}
}

func TestTranslatePathsMovesSharedGeometryAndIndependentPaint(t *testing.T) {
	const shared = "M 12 12 Q 25 8 42 12 C 45 16 44 29 42 35 L 12 35 Z"
	const movedShared = "M 15.5 10.75 Q 28.5 6.75 45.5 10.75 C 48.5 14.75 47.5 27.75 45.5 33.75 L 15.5 33.75 Z"
	const brow = "M 80 50 Q 87 46 92 50 L 80 52 Z"
	const movedBrow = "M 78 51 Q 85 47 90 51 L 78 53 Z"
	project := pilot.New()
	before, err := project.Revisions[0].RebuildDrawing(map[string]pilot.Shape{"shared": {Path: shared}},
		[]pilot.Layer{{ID: "drawing", Marks: []pilot.Mark{
			{ID: "fill", Stage: pilot.Base, Source: "shared", Color: "#a85a63"},
			{ID: "outline", Stage: pilot.Lineart, Source: "shared", Color: "#431f25", Stroke: 1.25},
			{ID: "shade", Stage: pilot.Shade, Path: shared, Clip: "shared", Color: "#ba6470"},
			{ID: "brow", Stage: pilot.Lineart, Path: brow, Color: "#2f200f"},
		}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = before
	store, head := setup(t, project)
	moveShape := EditOperation{Op: "translate_path", PartID: "shared",
		Translation: &PathTranslation{Target: "shape", DX: 3.5, DY: -1.25}}
	movePaint := EditOperation{Op: "translate_path", PartID: "brow",
		Translation: &PathTranslation{Target: "paint", DX: -2, DY: 1}}
	writes := []string{"shared", "fill", "outline", "shade", "brow"}
	req := geometryRequest(head, writes, moveShape, movePaint)
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	invalid := bytes.Replace(data, []byte(`"dx_px":3.5`), []byte(`"dx_px":null`), 1)
	_, err = ReadRequest(bytes.NewReader(invalid))
	expectCode(t, err, "E_SCHEMA")
	req, err = ReadRequest(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	_, err = store.Plan(ctx, geometryRequest(head, []string{"shared"}, moveShape))
	expectCode(t, err, "E_WRITE_SCOPE")
	invalidMove := movePaint
	invalidMove.Translation = &PathTranslation{Target: "paint", DX: pilot.PathCoordinateLimit}
	_, err = store.Plan(ctx, geometryRequest(head, []string{"brow"}, invalidMove))
	expectCode(t, err, "E_GEOMETRY")

	candidate := preview(t, store, req)
	after := candidate.Candidate
	if !slices.Equal(candidate.ChangedIDs, writes) ||
		after.Shapes["shared"].Path != movedShared ||
		after.Frozen[0].Path != movedShared || after.Frozen[1].Path != movedShared ||
		after.Frozen[2].Path != shared || after.Frozen[2].ClipPath != movedShared ||
		after.Frozen[3].Path != movedBrow {
		t.Fatalf("incorrect translated dependencies: %+v", candidate.ChangedIDs)
	}
	if _, _, err := store.Commit(ctx, candidate); err != nil {
		t.Fatal(err)
	}
	_, reopened, err := store.Read()
	if err != nil || !reflect.DeepEqual(reopened.Revisions[1], after) {
		t.Fatalf("translated candidate failed replay: %v", err)
	}
}

func TestScalePathUsesDocumentOriginAndUpdatesShapeDependents(t *testing.T) {
	const path = "M 10 20 Q 14 17 18 20 C 20 22 20 26 18 26 L 10 26 Z"
	const scaled = "M 8 20 Q 14 18.5 20 20 C 23 21 23 23 20 23 L 8 23 Z"
	project := pilot.New()
	rev, err := project.Revisions[0].RebuildDrawing(map[string]pilot.Shape{"surface": {Path: path}},
		[]pilot.Layer{{ID: "drawing", Marks: []pilot.Mark{
			{ID: "fill", Stage: pilot.Base, Source: "surface", Color: "#827799"},
			{ID: "outline", Stage: pilot.Lineart, Source: "surface", Color: "#363151", Stroke: 1.25},
			{ID: "shine", Stage: pilot.Shade, Path: path, Clip: "surface", Color: "#bfaad2"},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
	store, head := setup(t, project)
	scale := PathScaling{Target: "shape", OriginX: 14, OriginY: 20, ScaleX: 1.5, ScaleY: .5}
	op := EditOperation{Op: "scale_path", PartID: "surface", Scaling: &scale}
	writes := []string{"surface", "fill", "outline", "shine"}
	req := geometryRequest(head, writes, op)
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Replace(data, []byte(`"origin_x_px":14`), []byte(`"origin_x_px":null`), 1)
	_, err = ReadRequest(bytes.NewReader(bad))
	expectCode(t, err, "E_SCHEMA")
	req, err = ReadRequest(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Plan(t.Context(), geometryRequest(head, []string{"surface"}, op))
	expectCode(t, err, "E_WRITE_SCOPE")
	invalid := scale
	invalid.ScaleY = 0
	badOp := op
	badOp.Scaling = &invalid
	_, err = store.Plan(t.Context(), geometryRequest(head, writes, badOp))
	expectCode(t, err, "E_GEOMETRY")

	p := preview(t, store, req)
	got := p.Candidate
	if !slices.Equal(p.ChangedIDs, writes) || got.Shapes["surface"].Path != scaled ||
		got.Frozen[0].Path != scaled || got.Frozen[1].Path != scaled ||
		got.Layers[0].Marks[1].Stroke != 1.25 || got.Frozen[2].Path != path || got.Frozen[2].ClipPath != scaled {
		t.Fatalf("incorrect scaled geometry or dependencies: %+v", p.ChangedIDs)
	}
	if _, _, err := store.Commit(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	_, reopened, err := store.Read()
	if err != nil || !reflect.DeepEqual(reopened.Revisions[1], got) {
		t.Fatalf("scaled candidate failed replay: %v", err)
	}
}

func geometryRequest(head Head, allowed []string, ops ...EditOperation) Request {
	return Request{ProtocolVersion: "0.1", RequestID: "geometry-demo", ProjectID: head.ProjectID,
		BaseRevision: head.Current.Number, AllowedWriteIDs: allowed, Ops: ops}
}
