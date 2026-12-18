package workspace

import (
	"fmt"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestV041WorkspaceBasicOpsEndToEnd(t *testing.T) {
	project := pilot.New()
	baseRev := project.Revisions[0]
	baseRev.Width, baseRev.Height = 128, 128
	baseRev.Brief.Anchors = nil
	baseRev.Brief.Guides = nil
	rev, err := baseRev.RebuildDrawing(
		map[string]pilot.Shape{
			"box": {Path: "M 20 20 L 50 20 L 50 50 L 20 50 Z"},
		},
		[]pilot.Layer{
			{
				ID:   "base",
				Name: "Base",
				Marks: []pilot.Mark{
					{ID: "box-fill", Stage: pilot.Base, Source: "box", Color: "#4488cc"},
					{ID: "free-mark", Stage: pilot.Base, Path: "M 10 10 L 30 10 L 30 30 L 10 30 Z", Color: "#dd5533"},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
	store, head := setup(t, project)

	// 1. add_shape using primitive (star) + add_layer with hidden: true + erase mark + pressure opacity mark.
	head, cur, _ := commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "v041-add-prim-hidden",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["star-shape", "fx-hidden", "star-fill", "star-erase", "soft-stroke"],
		"ops": [
			{
				"op": "add_shape",
				"part_id": "star-shape",
				"primitive": {
					"kind": "star",
					"x": 90,
					"y": 40,
					"radius": 20,
					"inner_radius": 8,
					"sides": 5
				}
			},
			{
				"op": "add_layer",
				"part_id": "fx-hidden",
				"layer": {
					"name": "Hidden FX",
					"after_layer_id": "base",
					"hidden": true,
					"marks": [
						{"id": "star-fill", "stage": "base", "source": "star-shape", "color": "#ffaa00"},
						{"id": "star-erase", "stage": "base", "path": "M 86 36 L 94 36 L 94 44 L 86 44 Z", "color": "#000000", "blend_mode": "erase"},
						{
							"id": "soft-stroke",
							"stage": "lineart",
							"color": "#222222",
							"pressure_stroke": {
								"brush": "pressure-round.v1",
								"coordinate_space": "document",
								"pressure_mode": "explicit",
								"sampling": "polyline-linear.v1",
								"max_width_px": 10,
								"opacity_pressure": true,
								"opacity_min": 0.2,
								"opacity_curve": 1.2,
								"samples": [[20, 100, 0.2], [100, 100, 1.0]]
							}
						}
					]
				}
			}
		]
	}`, head.ProjectID, head.Current.Number))

	if cur.Shapes["star-shape"].Primitive == nil || cur.Shapes["star-shape"].Path == "" {
		t.Fatalf("star-shape primitive did not compile: %+v", cur.Shapes["star-shape"])
	}
	if !cur.Layers[1].Hidden {
		t.Fatal("fx-hidden should start hidden=true")
	}

	// Render while hidden -> (90, 40) is transparent.
	imgHidden, err := pilot.RenderContext(t.Context(), cur, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if imgHidden.NRGBAAt(90, 30).A != 0 {
		t.Fatal("hidden layer should not appear in full composite")
	}

	// 2. rename_layer + set_layer_hidden (unhide) in one transaction.
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "v041-rename-unhide",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["fx-hidden"],
		"ops": [
			{"op": "rename_layer", "part_id": "fx-hidden", "name": "Visible FX"},
			{"op": "set_layer_hidden", "part_id": "fx-hidden", "hidden": false}
		]
	}`, head.ProjectID, head.Current.Number))

	if cur.Layers[1].Name != "Visible FX" || cur.Layers[1].Hidden {
		t.Fatalf("rename/unhide failed: %+v", cur.Layers[1])
	}
	imgVisible, err := pilot.RenderContext(t.Context(), cur, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if imgVisible.NRGBAAt(90, 30).A == 0 {
		t.Fatal("unhidden star should now render")
	}
	if imgVisible.NRGBAAt(90, 40).A != 0 {
		t.Fatal("erase mark in Visible FX should punch hole at star center (90,40)")
	}

	// 3. flip_path (paint) + offset_path (shape).
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "v041-flip-offset",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["free-mark", "box", "box-fill"],
		"ops": [
			{
				"op": "flip_path",
				"part_id": "free-mark",
				"flip": {"target": "paint", "axis": "horizontal", "origin_x_px": 64, "origin_y_px": 64}
			},
			{
				"op": "offset_path",
				"part_id": "box",
				"offset": {"target": "shape", "delta_px": 5, "join": "miter"}
			}
		]
	}`, head.ProjectID, head.Current.Number))

	// free-mark was [10..30, 10..30], mirrored across x=64 -> [98..118, 10..30].
	imgFlipOff, err := pilot.RenderContext(t.Context(), cur, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if imgFlipOff.NRGBAAt(108, 20).R != 0xdd {
		t.Fatalf("flipped free-mark should cover (108,20), got %+v", imgFlipOff.NRGBAAt(108, 20))
	}
	// box was [20..50, 20..50], expanded by +5 -> [15..55, 15..55], so (17,17) is now blue (#4488cc).
	if imgFlipOff.NRGBAAt(17, 17).B != 0xcc {
		t.Fatalf("offset box-fill should cover (17,17), got %+v", imgFlipOff.NRGBAAt(17, 17))
	}

	// 4. duplicate_mark: clone Source-backed box-fill with horizontal flip (should detach Source cleanly).
	// Notice allowed_write_ids does NOT need source mark "box-fill"!
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "v041-dup-mark",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["base", "box-fill-mirror"],
		"ops": [
			{
				"op": "duplicate_mark",
				"part_id": "box-fill",
				"duplicate": {
					"new_id": "box-fill-mirror",
					"flip_axis": "horizontal",
					"dx_px": 0,
					"dy_px": 50
				}
			}
		]
	}`, head.ProjectID, head.Current.Number))

	var mirrored *pilot.Mark
	for i := range cur.Layers[0].Marks {
		if cur.Layers[0].Marks[i].ID == "box-fill-mirror" {
			mirrored = &cur.Layers[0].Marks[i]
		}
	}
	if mirrored == nil || mirrored.Source != "" || mirrored.Path == "" {
		t.Fatalf("duplicated transformed source mark should detach to Path: %+v", mirrored)
	}
	// Original box [15..55, 15..55] flipped across canvas center x=64 -> [73..113, 15..55], +dy 50 -> [73..113, 65..105].
	imgDupM, err := pilot.RenderContext(t.Context(), cur, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if imgDupM.NRGBAAt(90, 85).B != 0xcc {
		t.Fatalf("mirrored duplicate_mark should cover (90,85), got %+v", imgDupM.NRGBAAt(90, 85))
	}

	// 5. duplicate_layer with custom id_prefix and dx_px/dy_px (does NOT need source layer in allowed_write_ids).
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "v041-dup-layer",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["fx-copy", "cp-star-fill", "cp-star-erase", "cp-soft-stroke"],
		"ops": [
			{
				"op": "duplicate_layer",
				"part_id": "fx-hidden",
				"duplicate_layer": {
					"new_id": "fx-copy",
					"name": "FX Copy",
					"id_prefix": "cp-",
					"dx_px": -40,
					"dy_px": 20
				}
			}
		]
	}`, head.ProjectID, head.Current.Number))

	if len(cur.Layers) != 3 || cur.Layers[2].ID != "fx-copy" || len(cur.Layers[2].Marks) != 3 {
		t.Fatalf("duplicate_layer failed: layers=%d", len(cur.Layers))
	}
	if cur.Layers[2].Marks[0].ID != "cp-star-fill" || cur.Layers[2].Marks[2].Pressure == nil || !cur.Layers[2].Marks[2].Pressure.OpacityPressure {
		t.Fatalf("duplicated layer marks invalid: %+v", cur.Layers[2].Marks)
	}

	// 6. Locked layer rejects rename_layer and set_layer_hidden.
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "v041-lock-layer",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["fx-copy"],
		"ops": [
			{"op": "set_layer_lock", "part_id": "fx-copy", "locked": true}
		]
	}`, head.ProjectID, head.Current.Number))

	for _, badOp := range []string{
		`{"op": "rename_layer", "part_id": "fx-copy", "name": "Nope"}`,
		`{"op": "set_layer_hidden", "part_id": "fx-copy", "hidden": true}`,
	} {
		req, err := ReadRequest(strings.NewReader(fmt.Sprintf(`{
			"protocol_version": "0.1",
			"request_id": "v041-locked-reject",
			"project_id": %q,
			"base_revision": %d,
			"allowed_write_ids": ["fx-copy"],
			"ops": [%s]
		}`, head.ProjectID, head.Current.Number, badOp)))
		if err != nil {
			t.Fatalf("ReadRequest failed: %v", err)
		}
		if _, err := store.Preview(t.Context(), req); err == nil || !strings.Contains(err.Error(), "E_LAYER_LOCKED") {
			t.Fatalf("expected E_LAYER_LOCKED for %s, got %v", badOp, err)
		}
	}
}
