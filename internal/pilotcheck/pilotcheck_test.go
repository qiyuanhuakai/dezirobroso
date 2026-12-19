package pilotcheck

import (
	"reflect"
	"strings"
	"testing"
)

func f64p(v float64) *float64 { return &v }

func inkFixture() (map[string]any, map[string]any, []any, []any) {
	samples := []any{[]any{1.0, 2.0, 0.3}, []any{5.0, 2.0, 0.8}}
	guide := []any{[]any{0.0, 0.0}, []any{5.0, 5.0}}
	plan := map[string]any{
		"layers": []any{
			map[string]any{
				"id": "ink",
				"marks": []any{
					map[string]any{"id": "edge", "stage": "lineart", "source": "shape", "stroke": 2.0},
					map[string]any{"id": "detail", "stage": "lineart", "path": "M 1 2 L 5 2", "stroke": 1.0, "opacity_q16": 32000},
					map[string]any{"id": "fold", "stage": "lineart", "pressure_stroke": map[string]any{"max_width_px": 2.0, "samples": samples}},
					map[string]any{"id": "grain", "stage": "lineart", "hatch": map[string]any{"line_width_px": 0.8, "guide": guide}},
					map[string]any{"id": "fill", "stage": "lineart", "source": "shape"},
					map[string]any{"id": "wash", "stage": "shade", "stroke": 1.0},
				},
			},
		},
	}
	identity := map[string]any{"project_id": "drawing", "revision": map[string]any{"number": 5}}
	return plan, identity, samples, guide
}

func TestInkWeightRescalesWithoutRewritingCenterlines(t *testing.T) {
	plan, identity, samples, guide := inkFixture()
	req, err := MakeInkWeightEdit(plan, identity, []InkWeightRule{{Layers: []string{"ink"}, WidthScale: f64p(0.5)}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantIDs := []string{"detail", "edge", "fold", "grain"}
	if !reflect.DeepEqual(req["allowed_write_ids"], wantIDs) {
		t.Fatalf("allowed_write_ids = %v, want %v", req["allowed_write_ids"], wantIDs)
	}
	if req["base_revision"] != 5 {
		t.Fatalf("base_revision = %v, want 5", req["base_revision"])
	}
	ops := make(map[string]map[string]any)
	for _, op := range req["ops"].([]map[string]any) {
		ops[op["part_id"].(string)] = op
	}
	if ops["edge"]["stroke_width_px"] != 1.0 {
		t.Fatalf("edge stroke = %v, want 1", ops["edge"]["stroke_width_px"])
	}
	if ops["detail"]["stroke_width_px"] != 0.5 {
		t.Fatalf("detail stroke = %v, want 0.5", ops["detail"]["stroke_width_px"])
	}
	wantFold := map[string]any{"max_width_px": 1.0, "samples": samples}
	if !jsonEqual(ops["fold"]["pressure_stroke"], wantFold) {
		t.Fatalf("fold = %v, want %v", ops["fold"]["pressure_stroke"], wantFold)
	}
	wantGrain := map[string]any{"line_width_px": 0.4, "guide": guide}
	if !jsonEqual(ops["grain"]["hatch"], wantGrain) {
		t.Fatalf("grain = %v, want %v", ops["grain"]["hatch"], wantGrain)
	}
	origFold := plan["layers"].([]any)[0].(map[string]any)["marks"].([]any)[2].(map[string]any)["pressure_stroke"].(map[string]any)
	if origFold["max_width_px"] != 2.0 {
		t.Fatalf("input plan mutated: max_width_px = %v", origFold["max_width_px"])
	}
}

func TestInkWeightOpacityTargetsOpenPathStrokes(t *testing.T) {
	plan, identity, _, _ := inkFixture()
	req, err := MakeInkWeightEdit(plan, identity, []InkWeightRule{
		{Layers: []string{"ink"}, Kinds: []string{"path_stroke"}, OpacityScale: f64p(0.75)},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(req["allowed_write_ids"], []string{"detail"}) {
		t.Fatalf("allowed_write_ids = %v", req["allowed_write_ids"])
	}
	wantOps := []map[string]any{{"op": "set_opacity", "part_id": "detail", "opacity_q16": 24000}}
	if !reflect.DeepEqual(req["ops"], wantOps) {
		t.Fatalf("ops = %v, want %v", req["ops"], wantOps)
	}
}

func TestInkWeightRejectsOverlappingRules(t *testing.T) {
	plan, identity, _, _ := inkFixture()
	_, err := MakeInkWeightEdit(plan, identity, []InkWeightRule{
		{Layers: []string{"ink"}, Kinds: []string{"path_stroke"}, WidthScale: f64p(0.5)},
		{Layers: []string{"ink"}, OpacityScale: f64p(0.5)},
	})
	if err == nil || !strings.Contains(err.Error(), "more than one rule: detail") {
		t.Fatalf("expected overlapping rule error for detail, got %v", err)
	}
}

func TestLayerTransferConflictingShapeAliases(t *testing.T) {
	base := map[string]any{"project_id": "trial", "revision": map[string]any{"number": 4}}
	oldPath := "M 0 0 L 5 0 L 0 5 Z"
	newPath := "M 0 0 L 8 0 L 0 8 Z"
	target := map[string]any{
		"canvas": []any{32, 32},
		"shapes": map[string]any{"curve": map[string]any{"path": oldPath}},
		"layers": []any{
			map[string]any{"id": "face", "name": "Face", "locked": true, "marks": []any{
				map[string]any{"id": "portrait-outline", "source": "curve"},
			}},
		},
	}
	donor := map[string]any{
		"canvas": []any{32, 32},
		"shapes": map[string]any{"curve": map[string]any{"path": newPath}},
		"layers": []any{
			map[string]any{"id": "mantle", "name": "Mantle", "marks": []any{
				map[string]any{"id": "seam", "source": "curve", "clip": "curve", "override_path": oldPath},
			}},
		},
	}
	origTarget := deepCloneMap(target)
	origDonor := deepCloneMap(donor)
	req, info, err := BuildLayerTransfer(target, donor, base, []string{"mantle"}, []string{}, "face", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ops := req["ops"].([]map[string]any)
	shapeOp, layerOp := ops[0], ops[1]
	alias := info.ShapeAliases["curve"]
	encoded, _ := pyJSONDumps([]any{"curve", map[string]any{"path": newPath}}, false)
	wantAlias := "transfer-shape-" + sha256Hex(encoded)[:24]
	if alias != wantAlias {
		t.Fatalf("alias = %s, want %s", alias, wantAlias)
	}
	wantShapeOp := map[string]any{"op": "add_shape", "part_id": alias, "path": map[string]any{"target": "shape", "value": newPath}}
	if !jsonEqual(shapeOp, wantShapeOp) {
		t.Fatalf("shapeOp = %v, want %v", shapeOp, wantShapeOp)
	}
	wantMarks := []map[string]any{{"id": "seam", "source": alias, "clip": alias, "override_path": oldPath}}
	if !jsonEqual(layerOp["layer"].(map[string]any)["marks"], wantMarks) {
		t.Fatalf("marks = %v, want %v", layerOp["layer"].(map[string]any)["marks"], wantMarks)
	}
	if !jsonEqual(target, origTarget) || !jsonEqual(donor, origDonor) {
		t.Fatalf("input plans were mutated")
	}
	if !jsonEqual(req["allowed_write_ids"], sortedStrings([]string{"mantle", "seam", alias})) {
		t.Fatalf("allowed_write_ids = %v", req["allowed_write_ids"])
	}
}

func TestLayerTransferRejectsUnmappedRemovedAnimatedLayer(t *testing.T) {
	base := map[string]any{"project_id": "trial", "revision": map[string]any{"number": 4}}
	target := map[string]any{
		"canvas": []any{32, 32},
		"shapes": map[string]any{},
		"layers": []any{
			map[string]any{"id": "old", "name": "Flower", "marks": []any{map[string]any{"id": "petal"}}},
		},
		"motion_parts": []any{
			map[string]any{"id": "motion-flower", "name": "Flower movement", "mark_ids": []any{"petal"}},
		},
	}
	donor := map[string]any{
		"canvas": []any{32, 32},
		"shapes": map[string]any{},
		"layers": []any{
			map[string]any{"id": "new", "name": "Comb", "marks": []any{map[string]any{"id": "comb"}}},
		},
	}
	if _, _, err := BuildLayerTransfer(target, donor, base, []string{"new"}, []string{"old"}, "", nil); err == nil || !strings.Contains(err.Error(), "Flower movement") {
		t.Fatalf("expected Flower movement error, got %v", err)
	}
	updated := []map[string]any{{"id": "motion-comb", "name": "Comb movement", "mark_ids": []any{"comb"}}}
	req, _, err := BuildLayerTransfer(target, donor, base, []string{"new"}, []string{"old"}, "", updated)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ops := req["ops"].([]map[string]any)
	if !jsonEqual(ops[len(ops)-1]["motion_parts"], updated) {
		t.Fatalf("motion_parts op mismatch: %v", ops[len(ops)-1])
	}
	allowed := make(map[string]bool)
	for _, id := range req["allowed_write_ids"].([]string) {
		allowed[id] = true
	}
	for _, need := range []string{"motion-parts", "motion-part:motion-flower", "motion-part:motion-comb"} {
		if !allowed[need] {
			t.Fatalf("missing %s in allowed_write_ids: %v", need, req["allowed_write_ids"])
		}
	}
}

func TestStudyReentrySplitAndDeferMotion(t *testing.T) {
	base := map[string]any{
		"id": "panel-base", "name": "Pigment", "locked": true,
		"marks": []any{map[string]any{"id": "preferred-fill", "stage": "base", "source": "outline", "color": "#aa8877", "opacity_q16": 43000}},
	}
	shade := map[string]any{
		"id": "panel-shade", "name": "Shadow",
		"marks": []any{map[string]any{"id": "soft-edge", "stage": "shade", "clip": "outline", "color": "#884433", "opacity_q16": 23000, "path": "M 1 1 L 8 2 Z"}},
	}
	line := map[string]any{"id": "panel-line", "name": "Pencil", "marks": []any{map[string]any{"id": "outline-stroke"}}}
	guide := map[string]any{"id": "guide", "name": "Guide", "reference_only": true, "marks": []any{}}
	motion := []any{map[string]any{"id": "panel", "mark_ids": []any{"preferred-fill", "outline-stroke"}}}
	plan := map[string]any{
		"brief":        map[string]any{"paint_study": map[string]any{"objects": []any{map[string]any{"id": "panel", "region": "outline"}}}},
		"layers":       []any{base, shade, guide, line},
		"shapes":       map[string]any{"outline": map[string]any{"path": "M 0 0 L 4 2 Z"}},
		"motion_parts": motion,
	}
	lineart, passes, deferred, err := SplitStudyPlan(plan)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !jsonEqual(lineart["layers"], []any{guide, line}) {
		t.Fatalf("lineart layers = %v", lineart["layers"])
	}
	if _, has := lineart["motion_parts"]; has {
		t.Fatalf("expected motion_parts deferred")
	}
	if !jsonEqual(deferred, motion) {
		t.Fatalf("deferred = %v, want %v", deferred, motion)
	}
	name, marks, locked, err := SavedPaintLayer(passes["base"]["panel"], "panel", "outline", "base")
	if err != nil || name != "Pigment" || !locked || !jsonEqual(marks, base["marks"]) {
		t.Fatalf("saved base mismatch: %s %v %v", name, locked, err)
	}
	name, marks, locked, err = SavedPaintLayer(passes["shade"]["panel"], "panel", "outline", "shade")
	if err != nil || name != "Shadow" || locked || !jsonEqual(marks, shade["marks"]) {
		t.Fatalf("saved shade mismatch: %s %v %v", name, locked, err)
	}
	review, err := ReviewPaintReplay(passes["shade"]["panel"], plan["shapes"].(map[string]any))
	if err != nil || review["status"] != "matched" {
		t.Fatalf("review = %v err = %v", review, err)
	}
	if _, _, _, err := SavedPaintLayer(shade, "panel", "different-outline", "shade"); err == nil || !strings.Contains(err.Error(), "no longer uses region") {
		t.Fatalf("expected region mismatch error, got %v", err)
	}

	plan["motion_parts"] = []any{map[string]any{"id": "line-only", "mark_ids": []any{"outline-stroke"}}}
	lineart, _, deferred, err = SplitStudyPlan(plan)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !jsonEqual(lineart["motion_parts"], plan["motion_parts"]) || len(deferred) != 0 {
		t.Fatalf("expected line-only motion kept, got deferred=%v", deferred)
	}
}

func TestStudyReentryReplayRebindsOnlyChangedInputs(t *testing.T) {
	outline := map[string]any{"path": "M 0 0 H 20 V 10 H 0 Z"}
	oldPost := map[string]any{"path": "M 4 0 H 7 V 10 H 4 Z"}
	shapes := map[string]any{"outline": outline, "post": map[string]any{"path": "M 3 0 H 7 V 10 H 3 Z"}}
	layer := map[string]any{
		"id": "panel-shade",
		"marks": []any{
			map[string]any{"id": "surface", "clip": "outline", "path": "M 0 0 H 10 V 4 H 0 Z"},
			map[string]any{"id": "shadow", "clip": "outline", "occluded_by": []any{"post"}, "path": "M 0 0 H 8 V 4 H 0 Z"},
		},
	}
	rev, err := ReviewPaintReplay(layer, shapes)
	if err != nil || rev["status"] != "unrecorded" {
		t.Fatalf("expected unrecorded, got %v err=%v", rev, err)
	}
	fpOutline, _ := ShapeFingerprint(outline)
	fpOldPost, _ := ShapeFingerprint(oldPost)
	layer["shape_fingerprints"] = map[string]string{"outline": fpOutline, "post": fpOldPost}
	rev, err = ReviewPaintReplay(layer, shapes)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]any{
		"status":                     "rebound",
		"changed_shape_ids":          []string{"post"},
		"affected_mark_ids":          []string{"shadow"},
		"document_geometry_mark_ids": []string{"shadow"},
	}
	if !jsonEqual(rev, want) {
		t.Fatalf("rev = %v, want %v", rev, want)
	}
	layer["locked"] = true
	if _, err := ReviewPaintReplay(layer, shapes); err == nil || !strings.Contains(err.Error(), "locked") || !strings.Contains(err.Error(), "post") {
		t.Fatalf("expected locked error mentioning post, got %v", err)
	}
	layer["locked"] = false
	layer["marks"].([]any)[1].(map[string]any)["override_path"] = "M 2 0 H 7 V 4 H 2 Z"
	if _, err := ReviewPaintReplay(layer, shapes); err == nil || !strings.Contains(err.Error(), "manual paths") || !strings.Contains(err.Error(), "shadow") {
		t.Fatalf("expected manual paths error mentioning shadow, got %v", err)
	}
	if _, err := ReviewPaintReplay(layer, map[string]any{"outline": outline}); err == nil || !strings.Contains(err.Error(), "missing shapes: post") {
		t.Fatalf("expected missing shapes error, got %v", err)
	}
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
