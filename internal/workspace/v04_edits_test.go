package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func commitJSONRequest(t *testing.T, store Store, raw string) (Head, pilot.Revision, Receipt) {
	t.Helper()
	req, err := ReadRequest(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadRequest failed: %v\nJSON:\n%s", err, raw)
	}
	prop, err := store.Preview(t.Context(), req)
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	// Round-trip Proposal through JSON to ensure canonical digest & optional null fields survive serialization.
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(prop); err != nil {
		t.Fatalf("encode proposal: %v", err)
	}
	reloaded, err := ReadProposal(&buf)
	if err != nil {
		t.Fatalf("ReadProposal failed: %v", err)
	}
	receipt, _, err := store.Commit(t.Context(), reloaded)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	head, views, err := store.ReadSnapshots(t.Context(), "")
	if err != nil {
		t.Fatalf("ReadSnapshots failed: %v", err)
	}
	return head, views[0].Revision, receipt
}

func TestV04WorkspaceEditsAllNineOpsAndAddLayerStyle(t *testing.T) {
	project := pilot.New()
	baseRev := project.Revisions[0]
	baseRev.Width, baseRev.Height = 128, 128
	baseRev.Brief.Anchors = nil
	baseRev.Brief.Guides = nil
	baseRev.Brief.Palette = map[string]string{
		"skin":   "#f4c8b0",
		"accent": "#cc4455",
	}
	rev, err := baseRev.RebuildDrawing(
		map[string]pilot.Shape{
			"body-shape": {Path: "M 20 20 L 80 20 L 80 80 L 20 80 Z"},
			"clip-box":   {Path: "M 30 30 L 70 30 L 70 70 L 30 70 Z"},
		},
		[]pilot.Layer{
			{
				ID:   "base",
				Name: "Base",
				Marks: []pilot.Mark{
					{ID: "body-fill", Stage: pilot.Base, Source: "body-shape", Color: "$skin"},
					{ID: "cheek", Stage: pilot.Shade, Path: "M 32 40 L 52 40 L 52 60 L 32 60 Z", Clip: "body-shape", Color: "$accent"},
				},
			},
			{
				ID:   "ink",
				Name: "Ink",
				Marks: []pilot.Mark{
					{ID: "outline", Stage: pilot.Lineart, Path: "M 20 20 L 80 20 L 80 80 L 20 80 Z", Color: "#222222", Stroke: 2},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
	store, head := setup(t, project)

	// 1. add_layer with v0.4.0 style fields (blend_mode, opacity_q16, blur_radius_px, clip_to_below, texture) and flat pressure mark.
	head, cur, _ := commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-add-styled-layer",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["fx-layer", "fx-grad", "fx-nib"],
		"ops": [{
			"op": "add_layer",
			"part_id": "fx-layer",
			"layer": {
				"name": "FX Layer",
				"after_layer_id": "base",
				"blend_mode": "multiply",
				"opacity_q16": 40000,
				"blur_radius_px": 2.5,
				"clip_to_below": true,
				"texture": {"kind": "paper-grain", "scale_px": 8, "strength": 0.4, "seed": 5},
				"marks": [
					{
						"id": "fx-grad",
						"stage": "shade",
						"path": "M 20 20 L 80 20 L 80 80 L 20 80 Z",
						"clips": ["clip-box"],
						"color": "",
						"gradient": {
							"kind": "linear",
							"start": [20, 20],
							"end": [80, 80],
							"stops": [
								{"offset": 0, "color": "$accent"},
								{"offset": 1, "color": "#223344"}
							]
						}
					},
					{
						"id": "fx-nib",
						"stage": "lineart",
						"color": "#111111",
						"pressure_stroke": {
							"brush": "pressure-flat.v1",
							"coordinate_space": "document",
							"pressure_mode": "explicit",
							"sampling": "polyline-linear.v1",
							"max_width_px": 12,
							"tip_aspect": 0.25,
							"tip_angle": 30,
							"samples": [[30, 30, 0.5], [70, 70, 1.0]]
						}
					}
				]
			}
		}]
	}`, head.ProjectID, head.Current.Number))
	if len(cur.Layers) != 3 || cur.Layers[1].ID != "fx-layer" ||
		cur.Layers[1].BlendMode != pilot.BlendMultiply ||
		cur.Layers[1].Opacity == nil || *cur.Layers[1].Opacity != 40000 ||
		cur.Layers[1].BlurRadius != 2.5 || !cur.Layers[1].ClipToBelow ||
		cur.Layers[1].Texture == nil || cur.Layers[1].Texture.Kind != pilot.TexturePaperGrain {
		t.Fatalf("add_layer did not preserve v0.4.0 style fields: %+v", cur.Layers[1])
	}

	// 2. rotate_path on paint target.
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-rotate",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["cheek"],
		"ops": [{
			"op": "rotate_path",
			"part_id": "cheek",
			"rotation": {"target": "paint", "origin_x_px": 42, "origin_y_px": 50, "angle_degrees": 90}
		}]
	}`, head.ProjectID, head.Current.Number))
	if cur.Layers[0].Marks[1].Path == "M 32 40 L 52 40 L 52 60 L 32 60 Z" {
		t.Fatal("rotate_path did not update cheek path")
	}

	// 3. set_gradient (set then clear with null), set_blend_mode, set_blur, set_texture (set then clear with null).
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-mark-fx",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["cheek"],
		"ops": [
			{"op": "set_gradient", "part_id": "cheek", "gradient": {"kind": "radial", "start": [42, 50], "radius": 14, "stops": [{"offset": 0, "color": "$accent"}, {"offset": 1, "color": "#ffffff", "opacity_q16": 0}]}},
			{"op": "set_blend_mode", "part_id": "cheek", "blend_mode": "soft-light"},
			{"op": "set_blur", "part_id": "cheek", "blur_radius_px": 4.5},
			{"op": "set_texture", "part_id": "cheek", "texture": {"kind": "noise", "scale_px": 6, "strength": 0.3, "seed": 9}}
		]
	}`, head.ProjectID, head.Current.Number))
	cheek := cur.Layers[0].Marks[1]
	if cheek.Gradient == nil || cheek.Gradient.Kind != pilot.GradientRadial ||
		cheek.BlendMode != pilot.BlendSoftLight || cheek.BlurRadius != 4.5 ||
		cheek.Texture == nil || cheek.Texture.Kind != pilot.TextureNoise {
		t.Fatalf("mark FX ops not applied cleanly: %+v", cheek)
	}

	// Clear gradient & texture via explicit JSON null.
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-mark-clear",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["cheek"],
		"ops": [
			{"op": "set_gradient", "part_id": "cheek", "gradient": null},
			{"op": "set_texture", "part_id": "cheek", "texture": null}
		]
	}`, head.ProjectID, head.Current.Number))
	cheek = cur.Layers[0].Marks[1]
	if cheek.Gradient != nil || cheek.Texture != nil {
		t.Fatalf("expected gradient & texture cleared to nil: %+v", cheek)
	}

	// 4. set_layer_style (update blend/opacity/blur/clip + clear texture via null).
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-layer-style",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["fx-layer"],
		"ops": [{
			"op": "set_layer_style",
			"part_id": "fx-layer",
			"layer_style": {"blend_mode": "screen", "opacity_q16": 50000, "blur_radius_px": 1.0, "clip_to_below": false, "texture": null}
		}]
	}`, head.ProjectID, head.Current.Number))
	fxLayer := cur.Layers[1]
	if fxLayer.BlendMode != pilot.BlendScreen || fxLayer.Opacity == nil || *fxLayer.Opacity != 50000 ||
		fxLayer.BlurRadius != 1.0 || fxLayer.ClipToBelow || fxLayer.Texture != nil {
		t.Fatalf("set_layer_style mismatch: %+v", fxLayer)
	}

	// 5. reorder_layer: move "ink" to front/bottom (after_layer_id = "").
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-reorder-layer",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["ink"],
		"ops": [{"op": "reorder_layer", "part_id": "ink", "after_layer_id": ""}]
	}`, head.ProjectID, head.Current.Number))
	if cur.Layers[0].ID != "ink" || cur.Layers[1].ID != "base" || cur.Layers[2].ID != "fx-layer" {
		t.Fatalf("reorder_layer order wrong: %s, %s, %s", cur.Layers[0].ID, cur.Layers[1].ID, cur.Layers[2].ID)
	}

	// 6. reorder_mark: move "cheek" from "base" into "fx-layer" at index 0 (after_mark_id = "").
	head, cur, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-reorder-mark",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["base", "fx-layer", "cheek"],
		"ops": [{"op": "reorder_mark", "part_id": "cheek", "target_layer_id": "fx-layer", "after_mark_id": ""}]
	}`, head.ProjectID, head.Current.Number))
	if len(cur.Layers[1].Marks) != 1 || cur.Layers[2].Marks[0].ID != "cheek" {
		t.Fatalf("reorder_mark failed: base=%d fx[0]=%s", len(cur.Layers[1].Marks), cur.Layers[2].Marks[0].ID)
	}

	// 7. set_palette_color: first omit dependent marks -> must fail with WriteScopeViolation listing missing marks!
	badPaletteReq, err := ReadRequest(strings.NewReader(fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-palette-missing-deps",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["palette:accent"],
		"ops": [{"op": "set_palette_color", "part_id": "accent", "rgb": [16, 180, 96]}]
	}`, head.ProjectID, head.Current.Number)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Plan(t.Context(), badPaletteReq)
	var scopeErr *WriteScopeViolation
	if !errors.As(err, &scopeErr) || !slices.Contains(scopeErr.MissingIDs, "cheek") || !slices.Contains(scopeErr.MissingIDs, "fx-grad") {
		t.Fatalf("expected WriteScopeViolation naming cheek & fx-grad, got %v", err)
	}

	// Now include palette:accent + both dependent marks ("cheek" solid color and "fx-grad" gradient stop).
	head, cur, receipt := commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-palette-ok",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["palette:accent", "cheek", "fx-grad"],
		"ops": [{"op": "set_palette_color", "part_id": "accent", "rgb": [16, 180, 96]}]
	}`, head.ProjectID, head.Current.Number))
	if cur.Brief.Palette["accent"] != "#10b460" {
		t.Fatalf("palette token not updated: %v", cur.Brief.Palette)
	}
	if !slices.Contains(receipt.ChangedIDs, "palette:accent") ||
		!slices.Contains(receipt.ChangedIDs, "cheek") ||
		!slices.Contains(receipt.ChangedIDs, "fx-grad") {
		t.Fatalf("unexpected palette writes: %v", receipt.ChangedIDs)
	}
	// Verify frozen ops resolved the updated palette hex!
	for _, op := range cur.Frozen {
		if op.ID == "cheek" && op.Color != "#10b460" {
			t.Fatalf("cheek frozen color not recomputed: %q", op.Color)
		}
		if op.ID == "fx-grad" && (op.Gradient == nil || op.Gradient.Stops[0].Color != "#10b460") {
			t.Fatalf("fx-grad frozen stop not recomputed: %+v", op.Gradient)
		}
	}

	// 8. Layer lock protection on all new v0.4.0 ops.
	head, _, _ = commitJSONRequest(t, store, fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-lock-fx",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["fx-layer"],
		"ops": [{"op": "set_layer_lock", "part_id": "fx-layer", "locked": true}]
	}`, head.ProjectID, head.Current.Number))

	lockedChecks := []string{
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l1","project_id":%q,"base_revision":%d,"allowed_write_ids":["fx-layer"],"ops":[{"op":"reorder_layer","part_id":"fx-layer","after_layer_id":""}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l2","project_id":%q,"base_revision":%d,"allowed_write_ids":["fx-layer"],"ops":[{"op":"set_layer_style","part_id":"fx-layer","layer_style":{"blur_radius_px":3}}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l3","project_id":%q,"base_revision":%d,"allowed_write_ids":["cheek","fx-layer","base"],"ops":[{"op":"reorder_mark","part_id":"cheek","target_layer_id":"base","after_mark_id":""}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l4","project_id":%q,"base_revision":%d,"allowed_write_ids":["cheek"],"ops":[{"op":"set_blend_mode","part_id":"cheek","blend_mode":"multiply"}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l5","project_id":%q,"base_revision":%d,"allowed_write_ids":["cheek"],"ops":[{"op":"set_blur","part_id":"cheek","blur_radius_px":2}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l6","project_id":%q,"base_revision":%d,"allowed_write_ids":["cheek"],"ops":[{"op":"set_texture","part_id":"cheek","texture":{"kind":"noise","scale_px":4,"strength":0.2}}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l7","project_id":%q,"base_revision":%d,"allowed_write_ids":["cheek"],"ops":[{"op":"set_gradient","part_id":"cheek","gradient":null}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l8","project_id":%q,"base_revision":%d,"allowed_write_ids":["cheek"],"ops":[{"op":"rotate_path","part_id":"cheek","rotation":{"target":"paint","origin_x_px":40,"origin_y_px":50,"angle_degrees":15}}]}`, head.ProjectID, head.Current.Number),
		fmt.Sprintf(`{"protocol_version":"0.1","request_id":"l9","project_id":%q,"base_revision":%d,"allowed_write_ids":["palette:accent","cheek","fx-grad"],"ops":[{"op":"set_palette_color","part_id":"accent","rgb":[1,2,3]}]}`, head.ProjectID, head.Current.Number),
	}
	for i, raw := range lockedChecks {
		req, err := ReadRequest(strings.NewReader(raw))
		if err != nil {
			t.Fatalf("lockedCheck[%d] parse error: %v", i, err)
		}
		_, err = store.Plan(t.Context(), req)
		expectCode(t, err, "E_LAYER_LOCKED")
	}
}
