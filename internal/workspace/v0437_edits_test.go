package workspace

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func setupV0437Store(t *testing.T) (Store, Head) {
	t.Helper()
	project := pilot.New()
	baseRev := project.Revisions[0]
	baseRev.Width, baseRev.Height = 200, 160
	baseRev.Brief.Anchors = map[string][2]int{"center": {100, 80}}
	baseRev.Brief.Guides = []pilot.Guide{{Path: "M 10 80 L 190 80", Stroke: 1}}
	baseRev.Brief.Palette = map[string]string{
		"ink":    "#1a1d24",
		"accent": "#d9465f",
		"paper":  "#fff9ee",
		"sky":    "#3b82f6",
	}
	baseRev.Symbols = map[string]pilot.Symbol{
		"leaf": {
			Marks: []pilot.Mark{
				{ID: "leaf-body", Stage: pilot.Base, Path: "M 0 0 L 20 -6 L 40 0 L 20 6 Z", Color: "#3ca55c"},
			},
		},
	}
	rev, err := baseRev.RebuildDrawing(
		map[string]pilot.Shape{
			"box":    {Path: "M 40 40 L 160 40 L 160 120 L 40 120 Z"},
			"circle": {Path: "M 60 60 L 140 60 L 140 100 L 60 100 Z"},
			"jagged": {Path: "M 20 80 L 40 76 L 60 84 L 80 75 L 100 83 L 120 77 L 140 82 L 160 80 L 160 110 L 20 110 Z"},
		},
		[]pilot.Layer{
			{
				ID:     "bg",
				Name:   "Background",
				Locked: true,
				Marks: []pilot.Mark{
					{ID: "bg-fill", Stage: pilot.Base, Path: "M 10 10 L 190 10 L 190 150 L 10 150 Z", Color: "#f4f6fa"},
				},
			},
			{
				ID:   "paint",
				Name: "Paint",
				Marks: []pilot.Mark{
					{ID: "box-fill", Stage: pilot.Base, Source: "box", Color: "#d9465f"},
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	project.Revisions = []pilot.Revision{rev}
	project.Current = rev.ID

	store := Store{Dir: filepath.Join(t.TempDir(), "proj-v0437")}
	head, err := store.Init(project)
	if err != nil {
		t.Fatalf("store.Init: %v", err)
	}
	return store, head
}

func TestV0437ProjectPerspectiveGridAndRollback(t *testing.T) {
	store, head := setupV0437Store(t)
	origRef := head.Current

	// 1. Set 2pt perspective, generate reference grid layer, and project paint layer onto ground plane.
	raw := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-persp-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["perspective", "persp-grid", "persp-grid-grid", "paint", "box-fill"],
		"ops": [
			{
				"op": "project_perspective",
				"part_id": "perspective",
				"perspective": {
					"kind": "2pt",
					"horizon_y": 60,
					"vp1": [-100, 60],
					"vp2": [300, 60],
					"grid_divisions": 8,
					"color": "#3b82f6"
				},
				"grid_layer_id": "persp-grid",
				"layer_id": "paint",
				"plane_projection": {
					"plane": "ground"
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)

	head, rev, _ := commitJSONRequest(t, store, raw)
	if rev.Perspective == nil || rev.Perspective.Kind != pilot.Perspective2Pt {
		t.Fatalf("expected 2pt perspective on revision, got %+v", rev.Perspective)
	}
	// Verify persistence across full Store.Read() / restoreSnapshot reload.
	_, reloadedProj, err := store.Read()
	if err != nil {
		t.Fatalf("store.Read failed: %v", err)
	}
	reloaded := reloadedProj.Revisions[len(reloadedProj.Revisions)-1]
	if !reloaded.Perspective.Equal(rev.Perspective) {
		t.Fatalf("restoreSnapshot lost Perspective: got %+v, want %+v", reloaded.Perspective, rev.Perspective)
	}
	var foundGrid, foundWarp bool
	for _, l := range reloaded.Layers {
		if l.ID == "persp-grid" && l.ReferenceOnly && len(l.Marks) == 1 && l.Marks[0].Path != "" {
			foundGrid = true
		}
		if l.ID == "paint" && l.Warp != nil && l.Warp.Kind == pilot.WarpPerspective && len(l.Warp.DstQuad) == 4 {
			foundWarp = true
		}
	}
	if !foundGrid || !foundWarp {
		t.Fatalf("expected persp-grid (found=%v) and warped paint layer (found=%v)", foundGrid, foundWarp)
	}

	// 2. Project shape "box" destructively using already-stored perspective.
	rawShape := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-persp-2",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["box", "box-fill"],
		"ops": [
			{
				"op": "project_perspective",
				"part_id": "box",
				"plane_projection": {"plane": "left-wall"}
			}
		]
	}`, head.ProjectID, head.Current.Number)
	head, rev2, _ := commitJSONRequest(t, store, rawShape)
	if rev2.Shapes["box"].Path == rev.Shapes["box"].Path {
		t.Fatalf("expected shape box to be projected in perspective")
	}

	// 3. Rollback to r001 and verify Perspective is cleared cleanly.
	_, _, err = store.Restore(context.Background(), RestoreRequest{
		ProtocolVersion: protocolVersion,
		RequestID:       "req-persp-restore",
		ProjectID:       head.ProjectID,
		Base:            head.Current,
		Source:          origRef,
	})
	if err != nil {
		t.Fatalf("store.Restore failed: %v", err)
	}
	_, snaps, err := store.ReadSnapshots(context.Background(), "")
	if err != nil {
		t.Fatalf("ReadSnapshots failed: %v", err)
	}
	if snaps[0].Revision.Perspective != nil {
		t.Fatalf("expected nil Perspective after rollback, got %+v", snaps[0].Revision.Perspective)
	}
}

func TestV0437FilletAndSmoothPathOps(t *testing.T) {
	store, head := setupV0437Store(t)

	raw := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-fillet-smooth-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["box-rounded", "jagged-smooth"],
		"ops": [
			{
				"op": "fillet_path",
				"part_id": "box-rounded",
				"source_shape": "box",
				"radius_px": 14
			},
			{
				"op": "smooth_path",
				"part_id": "jagged-smooth",
				"source_shape": "jagged",
				"tolerance_px": 2.0,
				"iterations": 1
			}
		]
	}`, head.ProjectID, head.Current.Number)

	_, rev, _ := commitJSONRequest(t, store, raw)
	filleted := rev.Shapes["box-rounded"].Path
	if !strings.Contains(filleted, " C ") || !strings.HasSuffix(filleted, " Z") {
		t.Fatalf("expected closed filleted path with C arcs, got %q", filleted)
	}
	smoothed := rev.Shapes["jagged-smooth"].Path
	if !strings.Contains(smoothed, " C ") || !strings.HasSuffix(smoothed, " Z") {
		t.Fatalf("expected closed smoothed cubic path, got %q", smoothed)
	}
}

func TestV0437BlendPathsOpShapesAndMark(t *testing.T) {
	store, head := setupV0437Store(t)

	raw := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-blend-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["morph_1", "morph_2", "morph_3", "paint", "blend-mark"],
		"ops": [
			{
				"op": "blend_paths",
				"part_id": "morph",
				"path_blend": {
					"shape_a": "box",
					"shape_b": "circle",
					"steps": 3
				}
			},
			{
				"op": "blend_paths",
				"part_id": "blend-mark",
				"layer_id": "paint",
				"path_blend": {
					"shape_a": "box",
					"shape_b": "circle",
					"steps": 2,
					"color_start": "$accent",
					"color_end": "$sky",
					"color_space": "oklab"
				}
			}
		]
	}`, head.ProjectID, head.Current.Number)

	_, rev, _ := commitJSONRequest(t, store, raw)
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("morph_%d", i)
		if rev.Shapes[id].Path == "" {
			t.Fatalf("expected blended shape %q", id)
		}
	}
	if _, err := pilot.RenderContext(context.Background(), rev, "full", ""); err != nil {
		t.Fatalf("RenderContext with blend_paths mark failed: %v", err)
	}
}

func TestV0437ResizeCanvasAndShiftGeometry(t *testing.T) {
	store, head := setupV0437Store(t)

	// First attach a perspective spec so we verify its VPs shift on resize.
	rawPersp := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-resize-persp",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["perspective"],
		"ops": [
			{
				"op": "project_perspective",
				"part_id": "perspective",
				"perspective": {"kind": "1pt", "horizon_y": 70, "vp1": [100, 70]}
			}
		]
	}`, head.ProjectID, head.Current.Number)
	head, _, _ = commitJSONRequest(t, store, rawPersp)

	// Resize from 200x160 -> 300x240 centered (shift dx=+50, dy=+40).
	// Note bg layer is locked, and resize_canvas must shift it cleanly too.
	rawResize := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-resize-1",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["canvas", "perspective", "box", "circle", "jagged", "bg-fill", "box-fill"],
		"ops": [
			{
				"op": "resize_canvas",
				"part_id": "canvas",
				"width": 300,
				"height": 240,
				"anchor": "center"
			}
		]
	}`, head.ProjectID, head.Current.Number)

	_, rev, _ := commitJSONRequest(t, store, rawResize)
	if rev.Width != 300 || rev.Height != 240 {
		t.Fatalf("resized canvas = %dx%d, want 300x240", rev.Width, rev.Height)
	}
	if rev.Brief.Anchors["center"] != ([2]int{150, 120}) {
		t.Fatalf("shifted anchor = %v, want [150 120]", rev.Brief.Anchors["center"])
	}
	if rev.Perspective == nil || math.Abs(rev.Perspective.HorizonY-110) > 1e-6 || rev.Perspective.VP1 != ([2]float64{150, 110}) {
		t.Fatalf("shifted perspective = %+v, want horizon=110 vp1=[150 110]", rev.Perspective)
	}
	if !strings.HasPrefix(rev.Shapes["box"].Path, "M 90 80 ") {
		t.Fatalf("shifted box path = %q, expected prefix 'M 90 80 '", rev.Shapes["box"].Path)
	}
	if _, err := pilot.RenderContext(context.Background(), rev, "full", ""); err != nil {
		t.Fatalf("RenderContext after resize_canvas failed: %v", err)
	}
}

func TestV0437ExtendedMarkFieldsAndLayerTransforms(t *testing.T) {
	store, head := setupV0437Store(t)

	rawAdd := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-v0437-marks",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint", "rib-1", "art-1", "bub-1", "tex-press", "fx-layer", "fx-tone"],
		"ops": [
			{
				"op": "add_marks",
				"part_id": "paint",
				"marks": [
					{
						"id": "rib-1",
						"stage": "lineart",
						"color": "$paper",
						"ribbon": {
							"path": "M 20 30 L 100 35 L 170 25",
							"width_px": 10,
							"outline_width_px": 2,
							"outline_color": "$ink",
							"taper_start": 0.2,
							"taper_end": 0.2
						}
					},
					{
						"id": "art-1",
						"stage": "base",
						"color": "$accent",
						"art_brush": {
							"path": "M 25 130 Q 100 110 175 130",
							"symbol_id": "leaf",
							"mode": "repeat",
							"width_px": 12
						}
					},
					{
						"id": "bub-1",
						"stage": "lineart",
						"color": "$ink",
						"speech_bubble": {
							"kind": "rounded",
							"x": 100,
							"y": 75,
							"width": 0,
							"height": 0,
							"tail_x": 70,
							"tail_y": 115,
							"fill_color": "$paper",
							"outline_color": "$ink",
							"outline_width_px": 2
						},
						"text": {
							"x": 100,
							"y": 75,
							"size_px": 14,
							"align": "center",
							"skew_x_deg": 6,
							"outline_color": "$paper",
							"outline_width_px": 1,
							"spans": [
								{"content": "HI ", "color": "$ink"},
								{"content": "GO!", "color": "$accent"}
							]
						}
					},
					{
						"id": "tex-press",
						"stage": "lineart",
						"color": "$ink",
						"pressure_stroke": {
							"brush": %q,
							"coordinate_space": "document",
							"pressure_mode": "explicit",
							"sampling": %q,
							"max_width_px": 8,
							"samples": [[20, 145, 0.5], [100, 140, 1.0], [180, 145, 0.5]],
							"brush_texture": {
								"kind": "pencil",
								"grain_scale_px": 3,
								"tooth_strength": 0.6,
								"seed": 7
							}
						}
					}
				]
			},
			{
				"op": "add_layer",
				"part_id": "fx-layer",
				"layer": {
					"name": "Atmosphere",
					"after_layer_id": "paint",
					"color_adjust": {
						"color_balance": {"shadows": [0, 0, 0.1], "midtones": [0.05, 0, -0.05], "highlights": [0.1, 0.05, 0]},
						"selective_color": [{"target": "reds", "saturation": 0.1}]
					},
					"effects": [
						{"kind": "god-rays", "strength": 0.3, "decay": 0.92},
						{"kind": "vignette", "strength": 0.25, "spread_px": 16},
						{"kind": "film-grain", "mode": "mono", "strength": 0.15, "seed": 42},
						{"kind": "halftone-ramp", "mode": "dots", "spread_px": 6, "strength": 0.2}
					],
					"marks": [
						{
							"id": "fx-tone",
							"stage": "shade",
							"path": "M 30 30 L 170 30 L 170 130 L 30 130 Z",
							"color": "$ink",
							"pattern": {
								"kind": "screentone",
								"tile_width_px": 8,
								"tile_height_px": 8,
								"foreground": "$ink",
								"density": 0.4,
								"ramp_start": 0.1,
								"ramp_end": 0.8,
								"ramp_span_px": 100,
								"ramp_angle_degrees": 90
							}
						}
					]
				}
			}
		]
	}`, head.ProjectID, head.Current.Number, pilot.PressureBrush, pilot.PressureSampling)

	head, rev, _ := commitJSONRequest(t, store, rawAdd)
	if _, err := pilot.RenderContext(context.Background(), rev, "full", ""); err != nil {
		t.Fatalf("RenderContext with all v0.4.37 marks/effects failed: %v", err)
	}

	// Verify transform_layer translates all new v0.4.37 marks cleanly.
	rawTransform := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-v0437-tf",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint", "box-fill", "rib-1", "art-1", "bub-1", "tex-press"],
		"ops": [
			{
				"op": "transform_layer",
				"part_id": "paint",
				"transform": {"tx": 5, "ty": -4}
			}
		]
	}`, head.ProjectID, head.Current.Number)
	head, revTF, _ := commitJSONRequest(t, store, rawTransform)
	if _, err := pilot.RenderContext(context.Background(), revTF, "full", ""); err != nil {
		t.Fatalf("RenderContext after transform_layer failed: %v", err)
	}

	// Verify split_symmetry mirrors all new v0.4.37 marks cleanly.
	rawSplit := fmt.Sprintf(`{
		"protocol_version": "0.1",
		"request_id": "req-v0437-split",
		"project_id": %q,
		"base_revision": %d,
		"allowed_write_ids": ["paint-mirror", "paint-mirror-box-fill", "paint-mirror-rib-1", "paint-mirror-art-1", "paint-mirror-bub-1", "paint-mirror-tex-press"],
		"ops": [
			{
				"op": "split_symmetry",
				"part_id": "paint",
				"target_layer_id": "paint-mirror",
				"symmetry": {"kind": "horizontal", "axis_x": 100}
			}
		]
	}`, head.ProjectID, head.Current.Number)
	_, revSym, _ := commitJSONRequest(t, store, rawSplit)
	if _, err := pilot.RenderContext(context.Background(), revSym, "full", ""); err != nil {
		t.Fatalf("RenderContext after split_symmetry failed: %v", err)
	}
}
