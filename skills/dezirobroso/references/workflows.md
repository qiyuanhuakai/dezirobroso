# Workbench workflows (v0.4.12)

## Locate the tool

On Windows the installer defaults to `%LOCALAPPDATA%\Programs\Dezirobroso`. Use the full path to `dezirobroso.exe` or open **Dezirobroso CLI** from the Start menu. The installation guide explains MCP setup and gives the source location for CLI builds.

## Editable drawing

Use `init -plan source-plan.json PROJECT` to initialize a directory project. Inspect it using `inspect PROJECT` and `pick -at X,Y [-sample-color] [-sample-radius 0..16] PROJECT` (eyedropper sampling returns `color.hex`, `color.rgba`, `color.mean_hex`, and `color.mean_rgba` per picked point). Run occlusion-aware reference audits via `ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT` to rank per-layer visible ΔE/IoU, detect occluded color leaks, banded gradients, uncovered hair flat color slabs (`flat_color_slab`), jagged contours, and interior holes, render a 4-panel diagnostic board (`ref-audit-board.png`), and optionally emit an occlusion-safe `plan -request` calibration file. For pose/expression swap layers, assign `variant_group`/`variant_name` via `add_layer` or `set_layer_variant`, export specific combinations with `export -variant GROUP=NAME`, and verify cross-variant consistency (socket IoU, base color/luminance, solidity blob detection, interior detail, and contour travel) with `variant (list|sheet|audit) [-out DIR] PROJECT`. A revision-aware change uses `plan -request request.json PROJECT`, then `preview -request request.json -out CANDIDATE_DIR PROJECT`. After review, use `commit -proposal CANDIDATE_DIR/proposal.json PROJECT`. Inspect the proposed path reported by the preview.

In MCP (46 workbench tools total, including 16 Inochi2D/pet tools), `workbench_capabilities` reports engine limits plus `inochi_renderer_available`, `nijilive_renderer_available`, and `live_cloth_driver_available`. Core drawing tools include `workbench_init` (auto-generates an initial preview for `brief.paint_study` or when `preview=True`), `workbench_inspect` (`include_motion_coverage=True` for motion coverage), `workbench_pick` (supports `proposal`, `mode`, `scale`, `include_occluded`, and eyedropper `sample_color=True` / `sample_radius=0..16`), `workbench_plan_edit`, `workbench_preview_edit`, `workbench_commit`, `workbench_restore_revision`, and `workbench_export_drawing` (supports `variant`, `mode`, `svg_profile`). For reference studies, use `workbench_ref_audit` for native occlusion-aware per-layer audit and color calibration proposals, `workbench_align_reference` when registration is needed, `workbench_diagnose_reference` (accepts a saved `revision` or pre-commit `proposal`), and `workbench_diagnose_region` (`kind="line"` for line accuracy or `kind="style"` for value/contrast/material style). Review the tool schema to supply the intended image, alignment and patch bounds.

## Declarative painting primitives

All new fields are optional and 100% deterministic on CPU; omitted fields preserve legacy rendering bit-for-bit:

- **Gradients (`Mark.gradient`)**: `{"kind": "linear"|"radial", "start": [x, y], "end": [x, y], "radius": r, "stops": [{"offset": 0..1, "color": "#RRGGBB"|"$token", "opacity_q16": 0..65535}]}` (2–32 monotonic stops; exported to SVG `<linearGradient>`/`<radialGradient>`).
- **Blend modes & eraser (`blend_mode` on `Mark` and `Layer`)**: `"normal"`, `"multiply"`, `"screen"`, `"overlay"`, `"soft-light"`, `"hard-light"`, `"add"`, `"darken"`, `"lighten"`, `"color-dodge"`, `"color-burn"`, `"erase"`. Mark-level `"erase"` forces offscreen layer compositing so it erases only within its own layer (empty `color: ""` is allowed); layer-level `"erase"` punches out layers beneath via `destination-out`. Exported to ORA as `composite-op="svg:dst-out"` and rasterized in SVG `hybrid` profile (`strict-vector` rejects erase with `E_SVG_RASTER_REQUIRED`).
- **Offscreen layer compositing & visibility (`Layer` / `add_layer`)**: `hidden` (`bool`, skipped in default composite/pick/progressive/timeline while still renderable via explicit `-layer ID`), `blend_mode`, `opacity_q16` (`0`–`65535`), `blur_radius_px` (`0`–`128`), `clip_to_below` (masks by previous non-empty visible layer alpha), and `texture`. Preserved in ORA (`visibility="hidden"`, `composite-op`, `opacity`, `clip-to-below`), PSD (hidden flag `0x02`, blend key, opacity, clipping flag), and SVG (`display:none`, `mix-blend-mode`, `opacity`, `data-clip-to-below`, `<feGaussianBlur>`).
- **SVG Arc `A` & declarative basic shapes (`Shape.primitive`)**:
  - Path strings support SVG elliptical arc commands `A rx ry x-axis-rotation large-arc-flag sweep-flag x y`, deterministically converted to cubic Bézier segments (W3C F.6.5–F.6.6) so arcs work across fill, stroke, clip, transforms (`translate`/`scale`/`rotate`/`flip`/`offset`), SVG export, and replay.
  - `Shape.primitive`: `{"kind": "rect"|"circle"|"ellipse"|"polygon"|"star", "x"?, "y"?, "width"?, "height"?, "radius"?, "rx"?, "ry"?, "inner_radius"?, "sides"?: 3..64, "angle_degrees"?}` auto-compiles closed `Shape.path` on load/rebuild/`add_shape` (`add_shape` accepts `path` or `primitive`, mutually exclusive; path-mutating ops clear `primitive`).
- **Deterministic Gaussian blur (`blur_radius_px` on `Mark` and `Layer`)**: `0`–`128` px scaled by render scale. On marks, blur runs before clip/occlusion masks so blush and soft shadows stay crisp inside silhouettes.
- **Procedural texture overlays (`texture` on `Mark` and `Layer`)**: `{"kind": "paper-grain"|"noise"|"halftone", "scale_px": 1..128, "strength": 0..1, "seed": uint32}` (zero external assets).
- **Stroke, brush, pressure opacity, fill rule, multi-clip, palette tokens**:
  - `stroke_cap` (`"round"`|`"butt"`|`"square"`), `stroke_join` (`"round"`|`"miter"`|`"bevel"`), `stroke_dash` (up to 16 positive lengths), max stroke width `128` px.
  - Flat calligraphy pressure brush: `pressure.brush = "pressure-flat.v1"` with `tip_aspect` (`0.15`–`1.0`) and `tip_angle` (`-180`–`180`).
  - Pressure-to-opacity (`pressure_stroke`): `opacity_pressure: true`, `opacity_min` (`0`–`1`), `opacity_curve` (`0.25`–`4.0`, `0` defaults to `1.0`), rendered into a single max-coverage alpha buffer for smooth, zero-bead variable-opacity strokes.
  - `fill_rule`: `"nonzero"` (default) or `"evenodd"`.
  - Multi-shape intersection clipping: `Mark.clips` (array of up to 8 shape IDs, intersected with `clip` and `occluded_by`).
  - Named palette tokens: define `brief.palette` (`{"skin_base": "#f8dec8", ...}`) and reference `"$skin_base"` in `Mark.color` or `GradientStop.color`.

## Workspace edit operations

In addition to existing geometry, paint, and variant ops, `plan` / `preview` / `commit` (and `workbench_plan_edit` / `workbench_preview_edit`) support:

- `rotate_path`: `part_id`, `rotation: {"target": "shape"|"paint", "origin_x_px": x, "origin_y_px": y, "angle_degrees": deg}`
- `flip_path`: `part_id`, `flip: {"target": "shape"|"paint", "axis": "horizontal"|"vertical"|"x"|"y", "origin_x_px": x, "origin_y_px": y}` (on `paint` targets, automatically mirrors linear/radial `Mark.gradient` endpoints around the flip origin as well)
- `offset_path`: `part_id`, `offset: {"target": "shape"|"paint", "delta_px": -256..256, "join"?: "round"|"miter"|"bevel"}` (expand/inset closed contours or parallel-offset open paths; rejects collapsed insets)
- `duplicate_mark`: `part_id` (source mark ID), `duplicate: {"new_id": id, "target_layer_id"?, "after_mark_id"?, "dx_px"?, "dy_px"?, "flip_axis"?, "origin_x_px"?, "origin_y_px"?}` (when transforming, `source`-backed marks detach cleanly into an explicit transformed `path` without touching the original shape; `flip_axis` defaults origin to canvas center; include `new_id` and target layer in `allowed_write_ids`)
- `duplicate_layer`: `part_id` (source layer ID), `duplicate_layer: {"new_id": id, "name": label, "after_layer_id"?, "id_prefix"?, "dx_px"?, "dy_px"?, "flip_axis"?, "origin_x_px"?, "origin_y_px"?}` (`id_prefix` defaults to `new_id + "-"`; include `new_id` and cloned mark IDs in `allowed_write_ids`)
- `rename_layer`: `part_id` (layer ID), `name` (non-empty string; respects `locked`)
- `set_layer_hidden`: `part_id` (layer ID), `hidden` (`bool`; respects `locked`)
- `reorder_layer`: `part_id` (layer ID), `after_layer_id` (`""` to move to bottom, or an existing layer ID)
- `reorder_mark`: `part_id` (mark ID), `target_layer_id`, `after_mark_id` (`""` for first in layer, or an existing mark ID)
- `set_gradient`: `part_id` (mark ID), `gradient` (gradient object, or `null` to clear)
- `set_blend_mode`: `part_id` (mark ID), `blend_mode`
- `set_blur`: `part_id` (mark ID), `blur_radius_px`
- `set_texture`: `part_id` (mark ID), `texture` (texture object, or `null` to clear)
- `set_layer_style`: `part_id` (layer ID), `layer_style: {"blend_mode"?, "opacity_q16"?, "blur_radius_px"?, "clip_to_below"?, "texture"?}` (all fields, plus `hidden`, are also accepted by `add_layer`; `add_shape` also accepts `primitive` in place of `path`)
- `set_palette_color`: `part_id` (palette token name), `rgb: [r, g, b]` — updates `brief.palette[token]` and recomputes all marks/gradients referencing `"$"+token` (include `"palette:<token>"` and dependent mark IDs in `allowed_write_ids`)

## Layer variants & variant audit

Assign `variant_group` and `variant_name` on swap layers (e.g., `left-hand`: `default`, `wave`, `fist`) via `add_layer` or `set_layer_variant`. Export specific variant combinations with `export -format png|svg|ora -variant GROUP=NAME,... -out FILE PROJECT` (SVG exports include `data-variant-group` and `data-variant-name` attributes).

Inspect and audit variants before rigging:

- `dezirobroso variant list [-rev ID] PROJECT` — list all variant groups and member layers.
- `dezirobroso variant sheet [-rev ID] [-group GROUP] [-scale N] -out sheet.png PROJECT` — render a side-by-side variant contact sheet.
- `dezirobroso variant audit [-rev ID] [-group GROUP] [-out DIR] PROJECT` — audit every non-default variant against `default` for socket IoU/shift, width/area ratio, lineart-excluded base RGB & luminance delta, convex-hull `solidity` (blob detector), `interior_detail`, and `contour_dist_p90_px`, writing `variant-audit.json` and 4-column `variant-audit-board.png`.

In MCP, use `workbench_variant(project, action="list"|"sheet"|"audit", revision=..., group=..., scale=...)` and `workbench_export_drawing(..., variant={GROUP: NAME})`.

## Inochi2D auto-rig, multi-format export & dual-backend profiles (v0.4.10)

- **Layer measurement & auto-rig (`auto-rig`)**:
  - `dezirobroso auto-rig -psd FILE.psd -measure-only [-roles LAYER=ROLE,...]` — measure layered 8-bit RGB/Grayscale PSD geometry, multi-language semantic roles, and health warnings.
  - `dezirobroso auto-rig -psd FILE.psd -out FILE.inp [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]` — auto-rig a layered PSD directly to a verified `.inp` using alpha-contour CDT meshes (or regular grids with `-grid`).
  - `dezirobroso auto-rig -project DIR_OR_PLAN [-rev ID] [-measure-only] [-out-rig FILE.json] [-apply] [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]` — measure or generate an `InochiRig` for an existing project (`-apply` transactionally commits `set_inochi_rig` on directory projects).
  - MCP equivalents: `workbench_measure_layers` (`psd_path` or `project`, `revision`, `role_overrides`, `alpha_threshold`) and `workbench_auto_rig_inochi` (`psd_path` or `project`, `revision`, `enable_arkit52`, `enable_vbridger`, `enable_skeleton`, `disable_physics`, `mesh_mode`, `role_overrides`, `commit`).
- **Multi-format rig export & profiles (`export`)**:
  - `dezirobroso export -format inp|zip|dzpet|spine|godot [-profile stock-inochi-0.8|inochi2d-0.8|nijilive-ext] -out FILE_OR_DIR PROJECT`
  - Default `-format inp` uses `stock-inochi-0.8` (100% compatible with official Inochi2D v0.8.7 / Inochi Creator / Inochi Session, automatically baking `InochiRig.Skeleton` joints/IK via `internal/skeleton`); `-profile nijilive-ext` emits native `PathDeformer`/`GridDeformer`/`welded` fields and routes to the on-demand `dezirobroso-nijilive` sidecar (`nijilive_renderer_available` in `workbench_capabilities`).
  - `-format spine` exports Spine 4.1 JSON + `.atlas` + packed atlas PNG + `images/*.png` (compatible with Spine 4.x and MIT Bone-2D); `-format godot` exports a Godot 4 `.tscn` (`Skeleton2D` + `Bone2D` + `Polygon2D`) + `textures/*.png`.
  - MCP equivalent: `workbench_export_inochi(project, format="inp"|"zip"|"dzpet"|"spine"|"godot", profile="stock-inochi-0.8"|"inochi2d-0.8"|"nijilive-ext", ...)`.

## OpenRaster

Inspect with `ora-layers input.ora`. Use the returned layer ID with `ora-split -layer ID -rect L,T,R,B -out separated.ora input.ora`, or supply `-mask` or `-polygon` for an irregular selection. Read back the layer stack and check the composed pixels. The desktop workbench can open the new ORA directly.

## Painting replay

Workspace `init`, `commit`, and `restore` automatically record painting history under `timeline/history.jsonl`. Omit `-duration` to let the composer derive the length from the artwork (every stroke keeps a readable window and no stage runs more than `-max-concurrency` strokes in flight, default 1.8); pass `-duration` only to pin a fixed runtime. Generate an editable timeline JSON (and optional stage cue sheet) with `painting-timeline generate -mode composed|history|revision [-duration 15s] [-max-concurrency 1.8] [-guides=true] [-layer ID1,ID2] [-explode 8s -explode-style isometric|horizontal|cascade -explode-reassemble=true] [-cues-out cues.json] -out timeline.json PROJECT`, or inspect raw/compiled history via `painting-timeline history [-raw] [-from r001 -to r005] [-explode 8s] PROJECT`.

Render a single scrub frame with `painting-replay -progress 0.5 [-timeline timeline.json] [-resolution 1080p] -out frame.png PROJECT` (or `-at 4s`; verify `-progress 1.0` matches `export -format png`), and export an H.264 MP4 video (requires FFmpeg on `PATH`) with `painting-replay [-mode composed | -timeline timeline.json] [-explode 8s -explode-style isometric] [-duration 15s] [-fps 30] [-resolution native|720p|1080p|4k|WxH] [-scale 2] [-matte '#fffcf3'] -out replay.mp4 PROJECT`.

In MCP, use `workbench_replay_timeline` (supports `mode="composed"|"revision"|"history"`, `raw_history=True` for raw history logs, `phase_durations`, `phase_merges`, `auto_compress`, `max_concurrency`, and `include_cues`), `workbench_replay_frame`, `workbench_replay_export` (supports optional `music`, `music_gain`, and an appended Inochi2D motion preview via `motion`, `motion_take`, `motion_duration`, `motion_loop`, `motion_canvas`, `motion_physics`, `motion_blend`), and `workbench_soundtrack` (`action="synth"` or `"mux"`). All replay tools accept optional `cursor`, `cursor_style`, `cursor_scale`, `cursor_trail`, `include_variants`, `explode`, `explode_style`, `explode_max_layers`, `explode_reassemble`, and `explode_frames`.
