package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func setupV0425Store(t *testing.T) (Store, Head) {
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
		"light":  "#fff4e0",
	}
	rev, err := baseRev.RebuildDrawing(
		map[string]pilot.Shape{
			"box-line": {Path: "M 30 30 L 130 30 L 130 130 L 30 130 Z"},
			"arc-curve": {Path: "M 20 80 Q 80 30 140 80 L 140 90 L 20 90 Z"},
			"left-eye": {Path: "M 40 50 L 65 50 L 65 75 L 40 75 Z"},
		},
		[]pilot.Layer{
			{
				ID:   "lineart",
				Name: "Lineart",
				Marks: []pilot.Mark{
					{ID: "box-ink", Stage: pilot.Lineart, Source: "box-line", Color: "#111111", Stroke: 4},
				},
			},
			{
				ID:   "paint",
				Name: "Paint",
				Marks: []pilot.Mark{
					{ID: "eye-l", Stage: pilot.Base, Source: "left-eye", Color: "#cc4455"},
				},
			},
			{
				ID:   "strokes",
				Name: "Strokes",
				Marks: []pilot.Mark{
					{
						ID:    "press-1",
						Stage: pilot.Lineart,
						Color: "#222222",
						Pressure: &pilot.PressureStroke{
							Brush:           pilot.PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        pilot.PressureSampling,
							MaxWidth:        10,
							Samples: []pilot.PressureSample{
								{20, 120, 0.3},
								{80, 110, 0.9},
								{140, 120, 0.3},
							},
						},
					},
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

func TestV0425FloodFillOpAndRollback(t *testing.T) {
	store, head := setupV0425Store(t)
	origRef := head.Current

	// Flood fill inside box-line from (80, 80) and append a fill mark on paint layer.
	raw := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-flood-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["box-fill-shape", "paint", "box-fill-mark"],
		"ops": [
			{
				"op": "flood_fill",
				"part_id": "box-fill-shape",
				"flood_fill": {
					"seed_x": 80,
					"seed_y": 80,
					"source_layers": ["lineart"],
					"gap_close_px": 2,
					"expand_px": 1
				},
				"layer_id": "paint",
				"fill_mark": {
					"id": "box-fill-mark",
					"stage": "base",
					"color": "$skin"
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)

	head, rev, _ := commitJSONRequest(t, store, raw)
	sh, ok := rev.Shapes["box-fill-shape"]
	if !ok || !strings.HasPrefix(sh.Path, "M ") || !strings.HasSuffix(sh.Path, " Z") {
		t.Fatalf("expected closed SVG flood-fill shape, got %+v", sh)
	}
	if _, err := pilot.RenderDrawingAtScale(context.Background(), rev, "", 1); err != nil {
		t.Fatalf("RenderDrawingAtScale after flood_fill failed: %v", err)
	}

	// Roll back to r001 via Restore.
	_, _, err := store.Restore(context.Background(), RestoreRequest{
		ProtocolVersion: protocolVersion,
		RequestID:       "req-flood-rollback",
		ProjectID:       head.ProjectID,
		Base:            head.Current,
		Source:          origRef,
	})
	if err != nil {
		t.Fatalf("Restore after flood_fill failed: %v", err)
	}
	_, snaps, err := store.ReadSnapshots(context.Background(), "")
	if err != nil {
		t.Fatalf("ReadSnapshots: %v", err)
	}
	if _, exists := snaps[0].Revision.Shapes["box-fill-shape"]; exists {
		t.Fatalf("expected box-fill-shape to be rolled back")
	}
}

func TestV0425ExpandStrokeOp(t *testing.T) {
	store, head := setupV0425Store(t)

	raw := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-expand-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["expanded-uniform", "expanded-open", "expanded-pressure"],
		"ops": [
			{
				"op": "expand_stroke",
				"part_id": "expanded-uniform",
				"expand_stroke": {
					"source_shape": "arc-curve",
					"stroke_width": 6,
					"stroke_cap": "round",
					"stroke_join": "round"
				}
			},
			{
				"op": "expand_stroke",
				"part_id": "expanded-open",
				"expand_stroke": {
					"path": "M 20 80 Q 80 30 140 80",
					"stroke_width": 5,
					"stroke_cap": "round"
				}
			},
			{
				"op": "expand_stroke",
				"part_id": "expanded-pressure",
				"expand_stroke": {
					"layer_id": "strokes",
					"mark_index": 0
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)

	_, rev, _ := commitJSONRequest(t, store, raw)
	for _, id := range []string{"expanded-uniform", "expanded-open", "expanded-pressure"} {
		sh, ok := rev.Shapes[id]
		if !ok || !strings.HasSuffix(sh.Path, " Z") {
			t.Fatalf("expected closed expanded stroke shape %q, got %+v", id, sh)
		}
		if err := pilot.ValidatePath(sh.Path); err != nil {
			t.Fatalf("expanded stroke shape %q invalid: %v", id, err)
		}
	}
}

func TestV0425WarpLayerNonDestructiveClearAndDestructive(t *testing.T) {
	store, head := setupV0425Store(t)

	// 1. Non-destructive perspective warp on paint layer.
	raw1 := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-warp-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint"],
		"ops": [
			{
				"op": "warp_layer",
				"part_id": "paint",
				"warp": {
					"kind": "perspective",
					"dst_quad": [[10, 5], [150, 5], [160, 155], [0, 155]]
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ := commitJSONRequest(t, store, raw1)
	if rev.Layers[1].Warp == nil || rev.Layers[1].Warp.Kind != pilot.WarpPerspective {
		t.Fatalf("expected non-destructive Layer.Warp to be set, got %+v", rev.Layers[1].Warp)
	}

	// 2. Clear non-destructive warp.
	raw2 := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-warp-clear",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint"],
		"ops": [
			{"op": "warp_layer", "part_id": "paint", "clear_warp": true}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ = commitJSONRequest(t, store, raw2)
	if rev.Layers[1].Warp != nil {
		t.Fatalf("expected Layer.Warp to be cleared, got %+v", rev.Layers[1].Warp)
	}

	// 3. Destructive lattice warp on paint layer materializes shared shape safely into mark.Path.
	raw3 := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-warp-dest",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint", "eye-l"],
		"ops": [
			{
				"op": "warp_layer",
				"part_id": "paint",
				"destructive": true,
				"warp": {
					"kind": "lattice",
					"cols": 2,
					"rows": 2,
					"points": [[5, 5], [155, 10], [10, 150], [155, 155]]
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)
	_, rev, _ = commitJSONRequest(t, store, raw3)
	if rev.Layers[1].Warp != nil {
		t.Fatalf("expected Layer.Warp nil after destructive bake")
	}
	if rev.Layers[1].Marks[0].Source != "" || rev.Layers[1].Marks[0].Path == "" {
		t.Fatalf("expected destructive warp to materialize mark path, got %+v", rev.Layers[1].Marks[0])
	}
}

func TestV0425SplitSymmetryOp(t *testing.T) {
	store, head := setupV0425Store(t)

	// Enable horizontal symmetry on paint layer via set_layer_style, then split_symmetry with clear_source_symmetry.
	raw1 := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-sym-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint"],
		"ops": [
			{
				"op": "set_layer_style",
				"part_id": "paint",
				"layer_style": {
					"symmetry": {"kind": "horizontal", "axis_x": 80}
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev, _ := commitJSONRequest(t, store, raw1)
	if rev.Layers[1].Symmetry == nil || rev.Layers[1].Symmetry.Kind != pilot.SymmetryHorizontal {
		t.Fatalf("expected Symmetry on paint layer")
	}

	raw2 := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-sym-split",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint", "paint-right", "paint-right-eye-l"],
		"ops": [
			{
				"op": "split_symmetry",
				"part_id": "paint",
				"target_layer_id": "paint-right",
				"target_layer_name": "Paint Right",
				"clear_source_symmetry": true
			}
		]
	}`, head.ProjectID, head.Current.Number)
	_, rev, _ = commitJSONRequest(t, store, raw2)
	if rev.Layers[1].Symmetry != nil {
		t.Fatalf("expected source layer symmetry cleared after split_symmetry")
	}
	if len(rev.Layers) != 4 || rev.Layers[2].ID != "paint-right" {
		t.Fatalf("expected paint-right inserted right after paint, got %d layers", len(rev.Layers))
	}
	geo := pilot.InspectGeometry(rev)
	var leftX, rightX float64
	for _, lb := range geo.Layers {
		if lb.ID == "paint" {
			leftX = lb.Bounds.Centroid[0]
		}
		if lb.ID == "paint-right" {
			rightX = lb.Bounds.Centroid[0]
		}
	}
	if leftX >= 80 || rightX <= 80 || (leftX+rightX-160) > 1.5 || (leftX+rightX-160) < -1.5 {
		t.Fatalf("expected mirrored centroids symmetric across x=80, got left=%g right=%g", leftX, rightX)
	}
}

func TestV0425SetLineartTintAndAllExtendedStylesAndMarks(t *testing.T) {
	store, head := setupV0425Store(t)

	raw := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-v0425-all",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": [
			"grp-fx", "lineart", "paint", "vfx-layer",
			"pat-m", "spd-m", "smg-m", "grad-m", "txt-m"
		],
		"ops": [
			{
				"op": "add_group",
				"part_id": "grp-fx",
				"group": {
					"id": "grp-fx",
					"name": "FX Group",
					"blend_mode": "color",
					"color_space": "pigment",
					"color_adjust": {
						"levels": {"in_black": 0.05, "in_white": 0.95, "gamma": 1.1},
						"curves": {"master": [{"x": 0, "y": 0}, {"x": 0.5, "y": 0.55}, {"x": 1, "y": 1}]},
						"gradient_map": [{"offset": 0, "color": "$shadow"}, {"offset": 1, "color": "$light"}],
						"gradient_map_strength": 0.5,
						"gradient_map_space": "oklab"
					},
					"effects": [
						{"kind": "bloom", "blur_radius_px": 4, "threshold": 0.7, "strength": 0.4},
						{"kind": "wet-edge", "blur_radius_px": 2, "strength": 0.35}
					]
				}
			},
			{
				"op": "set_lineart_tint",
				"part_id": "lineart",
				"target": "layer",
				"lineart_tint": {
					"sample_radius_px": 4,
					"darken": 0.4,
					"saturation_boost": 0.25,
					"strength": 0.85
				}
			},
			{
				"op": "set_lineart_tint",
				"part_id": "grp-fx",
				"target": "group",
				"lineart_tint": {"sample_radius_px": 3, "darken": 0.3, "strength": 0.5}
			},
			{
				"op": "set_layer_style",
				"part_id": "paint",
				"layer_style": {
					"blend_mode": "luminosity",
					"color_space": "pigment",
					"effects": [{"kind": "light-wrap", "blur_radius_px": 3, "strength": 0.4}]
				}
			},
			{
				"op": "add_layer",
				"part_id": "vfx-layer",
				"layer": {
					"name": "VFX Layer",
					"after_layer_id": "paint",
					"blend_mode": "hue",
					"color_space": "pigment",
					"marks": [
						{
							"id": "pat-m",
							"stage": "base",
							"path": "M 10 10 L 50 10 L 50 50 L 10 50 Z",
							"color": "#ffffff",
							"pattern": {
								"kind": "dots",
								"tile_width_px": 8,
								"tile_height_px": 8,
								"foreground": "$accent",
								"background": "$light",
								"density": 0.5
							}
						},
						{
							"id": "spd-m",
							"stage": "lineart",
							"color": "#111111",
							"speedlines": {
								"kind": "focus",
								"center_x": 80,
								"center_y": 80,
								"inner_radius_px": 30,
								"outer_radius_px": 75,
								"count": 12,
								"min_width_px": 1,
								"max_width_px": 3
							}
						},
						{
							"id": "smg-m",
							"stage": "shade",
							"color": "#884422",
							"smudge": {
								"path": "M 20 20 L 45 45",
								"radius_px": 6,
								"strength": 0.6
							}
						},
						{
							"id": "grad-m",
							"stage": "lineart",
							"color": "#000000",
							"pressure_stroke": {
								"brush": "pressure-round.v1",
								"coordinate_space": "document",
								"pressure_mode": "explicit",
								"sampling": "polyline-linear.v1",
								"max_width_px": 8,
								"samples": [[15, 140, 0.5], [80, 145, 1.0], [145, 140, 0.5]]
							},
							"gradient": {
								"kind": "linear",
								"start": [15, 140],
								"end": [145, 140],
								"color_space": "pigment",
								"along_stroke": true,
								"stops": [
									{"offset": 0, "color": "$accent"},
									{"offset": 1, "color": "$light"}
								]
							}
						},
						{
							"id": "txt-m",
							"stage": "lineart",
							"color": "#111111",
							"text": {
								"content": "ABC",
								"x": 20,
								"y": 90,
								"size_px": 14,
								"follow_shape": "arc-curve"
							}
						}
					]
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)

	head, rev, _ := commitJSONRequest(t, store, raw)
	if rev.Layers[0].LineartTint == nil || rev.Layers[0].LineartTint.Strength != 0.85 {
		t.Fatalf("expected lineart_tint on lineart layer, got %+v", rev.Layers[0].LineartTint)
	}
	if rev.Groups[0].LineartTint == nil || rev.Groups[0].LineartTint.Strength != 0.5 {
		t.Fatalf("expected lineart_tint on grp-fx, got %+v", rev.Groups[0].LineartTint)
	}
	if _, err := pilot.RenderDrawingAtScale(context.Background(), rev, "", 1); err != nil {
		t.Fatalf("RenderDrawingAtScale with all v0.4.25 features failed: %v", err)
	}

	// Clear lineart_tint via explicit null.
	rawClear := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-clear-tint",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["lineart"],
		"ops": [
			{"op": "set_lineart_tint", "part_id": "lineart", "target": "layer", "lineart_tint": null}
		]
	}`, head.ProjectID, head.Current.Number)
	_, rev, _ = commitJSONRequest(t, store, rawClear)
	if rev.Layers[0].LineartTint != nil {
		t.Fatalf("expected lineart_tint cleared, got %+v", rev.Layers[0].LineartTint)
	}
}
