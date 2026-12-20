package workspace

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func setupV0415Store(t *testing.T) (Store, Head) {
	t.Helper()
	project := pilot.New()
	baseRev := project.Revisions[0]
	baseRev.Width, baseRev.Height = 160, 160
	baseRev.Brief.Anchors = nil
	baseRev.Brief.Guides = nil
	baseRev.Brief.Palette = map[string]string{
		"skin":   "#f4c8b0",
		"accent": "#cc4455",
		"shadow": "#202030",
	}
	rev, err := baseRev.RebuildDrawing(
		map[string]pilot.Shape{
			"rect-a": {Path: "M 20 20 L 60 20 L 60 60 L 20 60 Z"},
			"rect-b": {Path: "M 40 40 L 80 40 L 80 80 L 40 80 Z"},
			"shared": {Path: "M 100 20 L 140 20 L 140 60 L 100 60 Z"},
		},
		[]pilot.Layer{
			{
				ID:   "layer-1",
				Name: "Layer One",
				Marks: []pilot.Mark{
					{ID: "m-a", Stage: pilot.Base, Source: "rect-a", Color: "#cc4455"},
					{ID: "m-shared-1", Stage: pilot.Base, Source: "shared", Color: "#4488cc"},
				},
			},
			{
				ID:   "layer-2",
				Name: "Layer Two",
				Marks: []pilot.Mark{
					{ID: "m-shared-2", Stage: pilot.Base, Source: "shared", Color: "#44cc88"},
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	project.Revisions = []pilot.Revision{rev}
	project.Current = rev.ID

	store := Store{Dir: filepath.Join(t.TempDir(), "proj")}
	head, err := store.Init(project)
	if err != nil {
		t.Fatalf("store.Init: %v", err)
	}
	return store, head
}

func TestV0415WorkspaceGroupsSymbolsBooleanTransformAndStyles(t *testing.T) {
	store, head := setupV0415Store(t)

	// 1. add_group (parent + child), set_layer_group, set_group_style
	raw := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-groups-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["grp-root", "grp-child", "layer-1", "layer-2"],
		"ops": [
			{"op": "add_group", "part_id": "grp-root", "group": {"id": "grp-root", "name": "Root", "color_space": "linear"}},
			{"op": "add_group", "part_id": "grp-child", "group": {"id": "grp-child", "name": "Child", "parent_id": "grp-root", "effects": [{"kind": "drop-shadow", "color": "$shadow", "offset_x_px": 2, "offset_y_px": 2, "blur_radius_px": 1}]}},
			{"op": "set_layer_group", "part_id": "layer-1", "group_id": "grp-child"},
			{"op": "set_group_style", "part_id": "grp-root", "group_style": {"opacity_q16": 50000, "blend_mode": "normal"}}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ := commitJSONRequest(t, store, raw)
	if len(rev.Groups) != 2 || rev.Layers[0].Group != "grp-child" {
		t.Fatalf("expected 2 groups and layer-1 in grp-child, got groups=%d group=%q", len(rev.Groups), rev.Layers[0].Group)
	}
	if rev.Groups[1].Effects[0].Color != "#202030" {
		t.Fatalf("expected palette token resolved in group effect, got %q", rev.Groups[1].Effects[0].Color)
	}

	// 2. boolean_path (union, subtract, intersect, xor)
	raw = fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-bool-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["bool-union", "bool-sub", "bool-int", "bool-xor"],
		"ops": [
			{"op": "boolean_path", "part_id": "bool-union", "boolean": {"op": "union", "shape_a": "rect-a", "shape_b": "rect-b"}},
			{"op": "boolean_path", "part_id": "bool-sub", "boolean": {"op": "subtract", "shape_a": "rect-a", "shape_b": "rect-b"}},
			{"op": "boolean_path", "part_id": "bool-int", "boolean": {"op": "intersect", "shape_a": "rect-a", "shape_b": "rect-b"}},
			{"op": "boolean_path", "part_id": "bool-xor", "boolean": {"op": "xor", "shape_a": "M 0 0 L 20 0 L 20 20 L 0 20 Z", "shape_b": "M 10 10 L 30 10 L 30 30 L 10 30 Z"}}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ = commitJSONRequest(t, store, raw)
	for _, id := range []string{"bool-union", "bool-sub", "bool-int", "bool-xor"} {
		if rev.Shapes[id].Path == "" {
			t.Fatalf("boolean shape %q missing path", id)
		}
	}
	intBounds, err := pilot.PathBounds(rev.Shapes["bool-int"].Path)
	if err != nil || math.Abs(intBounds.Width-20) > 1e-3 || math.Abs(intBounds.Height-20) > 1e-3 {
		t.Fatalf("expected intersect 20x20, got %+v err=%v", intBounds, err)
	}

	// 3. set_color_adjust & set_effects on layer, mark, group
	raw = fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-fx-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["grp-root", "layer-1", "m-a"],
		"ops": [
			{"op": "set_color_adjust", "part_id": "layer-1", "target": "layer", "color_adjust": {"hue_deg": 15, "saturation": 0.2}},
			{"op": "set_color_adjust", "part_id": "m-a", "target": "mark", "color_adjust": {"lightness": 0.1}},
			{"op": "set_effects", "part_id": "m-a", "target": "mark", "effects": [{"kind": "outline", "color": "$accent", "spread_px": 2}]},
			{"op": "set_effects", "part_id": "grp-root", "target": "group", "effects": [{"kind": "outer-glow", "color": "#ffffff", "blur_radius_px": 2}]}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ = commitJSONRequest(t, store, raw)
	if rev.Layers[0].ColorAdjust == nil || rev.Layers[0].ColorAdjust.HueShift != 15 {
		t.Fatalf("layer color_adjust not applied: %+v", rev.Layers[0].ColorAdjust)
	}
	if len(rev.Layers[0].Marks[0].Effects) != 1 || rev.Layers[0].Marks[0].Effects[0].Kind != pilot.EffectOutline {
		t.Fatalf("mark effects not applied: %+v", rev.Layers[0].Marks[0].Effects)
	}

	// 4. add_symbol + add_marks using symbol, text, conic gradient, mask, dry-path.v1, hatch taper/cross
	raw = fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-sym-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["sym-star", "layer-1", "m-sym", "m-txt", "m-conic", "m-dry", "m-hatch"],
		"ops": [
			{"op": "add_symbol", "part_id": "sym-star", "symbol": {"marks": [{"id": "s1", "stage": "base", "path": "M -5 -5 L 5 -5 L 5 5 L -5 5 Z", "color": "$accent"}]}},
			{"op": "add_marks", "part_id": "layer-1", "marks": [
				{"id": "m-sym", "stage": "base", "color": "#ffffff", "symbol": {"symbol_id": "sym-star", "instances": [{"x": 30, "y": 30, "scale_x": 1.5, "scale_y": 1.5, "angle_degrees": 45, "tint": "$skin"}]}},
				{"id": "m-txt", "stage": "lineart", "color": "#111111", "text": {"content": "Hi!", "x": 80, "y": 120, "size_px": 20, "align": "center", "font": "bold"}},
				{"id": "m-conic", "stage": "base", "path": "M 90 90 L 140 90 L 140 140 L 90 140 Z", "color": "#ffffff", "gradient": {"kind": "conic", "start": [115, 115], "angle_degrees": 0, "color_space": "oklab", "stops": [{"offset": 0, "color": "#ff0000"}, {"offset": 1, "color": "#0000ff"}]}, "mask": {"kind": "radial", "start": [115, 115], "radius": 25, "stops": [{"offset": 0, "alpha": 1}, {"offset": 1, "alpha": 0}], "feather_px": 1}},
				{"id": "m-dry", "stage": "base", "color": "#333333", "dry_brush": {"generator": "dry-path.v1", "random_algorithm": "sha256-keyed.v1", "coordinate_space": "document", "seed": 1, "random_epoch": 1, "path": "M 10 130 L 60 130", "spacing_px": 5, "spread_px": 2, "grains_per_stamp": 2, "grain_diameter_px": 2, "opacity_q16": 40000, "hue_jitter_deg": 10, "value_jitter": 0.1}},
				{"id": "m-hatch", "stage": "shade", "clip": "rect-a", "color": "#222222", "hatch": {"generator": "guide-hatch.v1", "coordinate_space": "document", "guide": [[20, 20], [60, 20]], "base_spacing_px": 8, "angle_degrees": 45, "line_length_px": 40, "subdivisions": 1, "line_width_px": 1.5, "taper_start": 0.2, "taper_end": 0.2, "cross_angle_degrees": -45, "cross_spacing_px": 10}}
			]}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ = commitJSONRequest(t, store, raw)
	if _, ok := rev.Symbols["sym-star"]; !ok {
		t.Fatal("symbol sym-star missing")
	}

	// Render the full revision to verify end-to-end correctness.
	if _, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1); err != nil {
		t.Fatalf("RenderAtScale after v0.4.15 edits failed: %v", err)
	}

	// 5. remove_symbol must fail while still referenced by m-sym.
	badRemoveSym := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-rem-sym-fail",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["sym-star"],
		"ops": [{"op": "remove_symbol", "part_id": "sym-star"}]
	}`, head.ProjectID, head.Current.Number)
	if req, err := ReadRequest(strings.NewReader(badRemoveSym)); err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	} else if _, err := store.Preview(t.Context(), req); err == nil {
		t.Fatal("expected conflict error removing referenced symbol")
	}

	// 6. transform_layer on layer-1 (default centroid) MUST NOT mutate shared shape used by layer-2!
	origSharedPath := rev.Shapes["shared"].Path
	raw = fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-xform-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["layer-1", "m-a", "m-shared-1", "m-sym", "m-txt", "m-conic", "m-dry", "m-hatch"],
		"ops": [
			{"op": "transform_layer", "part_id": "layer-1", "transform": {"tx": 12, "ty": 8, "scale_x": 1.0, "scale_y": 1.0}}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ = commitJSONRequest(t, store, raw)
	if rev.Shapes["shared"].Path != origSharedPath {
		t.Fatal("transform_layer corrupted shared shape used by layer-2")
	}
	if rev.Layers[0].Marks[1].Source != "" || rev.Layers[0].Marks[1].Path == "" {
		t.Fatalf("expected shared mark to be materialized inline, got %+v", rev.Layers[0].Marks[1])
	}

	// 7. remove_group fails while layer-1 is inside grp-child; works after ungrouping and removing child first.
	badRemGrp := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-rem-grp-fail",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["grp-child"],
		"ops": [{"op": "remove_group", "part_id": "grp-child"}]
	}`, head.ProjectID, head.Current.Number)
	if req, err := ReadRequest(strings.NewReader(badRemGrp)); err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	} else if _, err := store.Preview(t.Context(), req); err == nil {
		t.Fatal("expected conflict error removing non-empty group")
	}

	raw = fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-cleanup-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["layer-1", "grp-child", "grp-root", "m-sym", "sym-star", "m-a"],
		"ops": [
			{"op": "set_layer_group", "part_id": "layer-1", "group_id": ""},
			{"op": "remove_group", "part_id": "grp-child"},
			{"op": "remove_group", "part_id": "grp-root"},
			{"op": "remove_mark", "part_id": "m-sym"},
			{"op": "remove_symbol", "part_id": "sym-star"},
			{"op": "set_color_adjust", "part_id": "m-a", "color_adjust": null},
			{"op": "set_effects", "part_id": "m-a", "effects": []}
		]
	}`, head.ProjectID, head.Current.Number)
	_, rev, _ = commitJSONRequest(t, store, raw)
	if len(rev.Groups) != 0 || len(rev.Symbols) != 0 {
		t.Fatalf("expected groups and symbols cleared, got groups=%d symbols=%d", len(rev.Groups), len(rev.Symbols))
	}
	if rev.Layers[0].Marks[0].ColorAdjust != nil || len(rev.Layers[0].Marks[0].Effects) != 0 {
		t.Fatalf("expected mark color_adjust and effects cleared, got %+v", rev.Layers[0].Marks[0])
	}
}
