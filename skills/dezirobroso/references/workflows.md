# Workbench workflows

## Locate the tool

On Windows the installer defaults to `%LOCALAPPDATA%\Programs\Dezirobroso`. Use the full path to `dezirobroso.exe` or open **Dezirobroso CLI** from the Start menu. The installation guide explains MCP setup and gives the source location for CLI builds.

## Editable drawing

Use `init -plan source-plan.json PROJECT` to initialize a directory project. Inspect it using `inspect PROJECT` and `pick -at X,Y PROJECT`. Run occlusion-aware reference audits via `ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT` to rank per-layer visible ΔE/IoU, detect occluded color leaks, banded gradients, jagged contours, and interior holes, render a 4-panel diagnostic board (`ref-audit-board.png`), and optionally emit an occlusion-safe `plan -request` calibration file. For pose/expression swap layers, assign `variant_group`/`variant_name` via `add_layer` or `set_layer_variant`, export specific combinations with `export -variant GROUP=NAME`, and verify cross-variant consistency (socket IoU, base color/luminance, solidity blob detection, interior detail, and contour travel) with `variant (list|sheet|audit) [-out DIR] PROJECT`. A revision-aware change uses `plan -request request.json PROJECT`, then `preview -request request.json -out CANDIDATE_DIR PROJECT`. After review, use `commit -proposal CANDIDATE_DIR/proposal.json PROJECT`. Inspect the proposed path reported by the preview.

In MCP the corresponding tools include `workbench_init` (auto-generates an initial preview for `brief.paint_study` or when `preview=True`), `workbench_inspect` (`include_motion_coverage=True` for motion coverage), `workbench_pick` (supports `proposal`, `mode`, `scale`, `include_occluded`), `workbench_plan_edit`, `workbench_preview_edit`, `workbench_commit`, `workbench_restore_revision`, and `workbench_export_drawing` (supports `variant`, `mode`, `svg_profile`). For reference studies, use `workbench_ref_audit` for native occlusion-aware per-layer audit and color calibration proposals, `workbench_align_reference` when registration is needed, `workbench_diagnose_reference` (accepts a saved `revision` or pre-commit `proposal`), and `workbench_diagnose_region` (`kind="line"` for line accuracy or `kind="style"` for value/contrast/material style). Review the tool schema to supply the intended image, alignment and patch bounds.

## Declarative painting primitives (v0.4.0)

All new fields are optional and 100% deterministic on CPU; omitted fields preserve legacy rendering bit-for-bit:

- **Gradients (`Mark.gradient`)**: `{"kind": "linear"|"radial", "start": [x, y], "end": [x, y], "radius": r, "stops": [{"offset": 0..1, "color": "#RRGGBB"|"$token", "opacity_q16": 0..65535}]}` (2–32 monotonic stops; exported to SVG `<linearGradient>`/`<radialGradient>`).
- **Blend modes (`blend_mode` on `Mark` and `Layer`)**: `"normal"`, `"multiply"`, `"screen"`, `"overlay"`, `"soft-light"`, `"hard-light"`, `"add"`, `"darken"`, `"lighten"`, `"color-dodge"`, `"color-burn"`.
- **Offscreen layer compositing (`Layer` / `add_layer`)**: `blend_mode`, `opacity_q16` (`0`–`65535`), `blur_radius_px` (`0`–`128`), `clip_to_below` (masks by previous non-empty visible layer alpha), and `texture`. Preserved in ORA (`composite-op`, `opacity`, `clip-to-below`), PSD (blend key, opacity, clipping flag), and SVG (`mix-blend-mode`, `opacity`, `data-clip-to-below`, `<feGaussianBlur>`).
- **Deterministic Gaussian blur (`blur_radius_px` on `Mark` and `Layer`)**: `0`–`128` px scaled by render scale. On marks, blur runs before clip/occlusion masks so blush and soft shadows stay crisp inside silhouettes.
- **Procedural texture overlays (`texture` on `Mark` and `Layer`)**: `{"kind": "paper-grain"|"noise"|"halftone", "scale_px": 1..128, "strength": 0..1, "seed": uint32}` (zero external assets).
- **Stroke, brush, fill rule, multi-clip, palette tokens**:
  - `stroke_cap` (`"round"`|`"butt"`|`"square"`), `stroke_join` (`"round"`|`"miter"`|`"bevel"`), `stroke_dash` (up to 16 positive lengths), max stroke width `128` px.
  - Flat calligraphy pressure brush: `pressure.brush = "pressure-flat.v1"` with `tip_aspect` (`0.15`–`1.0`) and `tip_angle` (`-180`–`180`).
  - `fill_rule`: `"nonzero"` (default) or `"evenodd"`.
  - Multi-shape intersection clipping: `Mark.clips` (array of up to 8 shape IDs, intersected with `clip` and `occluded_by`).
  - Named palette tokens: define `brief.palette` (`{"skin_base": "#f8dec8", ...}`) and reference `"$skin_base"` in `Mark.color` or `GradientStop.color`.

## Workspace edit operations (v0.4.0)

In addition to existing geometry, paint, and variant ops, `plan` / `preview` / `commit` (and `workbench_plan_edit` / `workbench_preview_edit`) support:

- `rotate_path`: `part_id`, `rotation: {"target": "shape"|"paint", "origin_x_px": x, "origin_y_px": y, "angle_degrees": deg}`
- `reorder_layer`: `part_id` (layer ID), `after_layer_id` (`""` to move to bottom, or an existing layer ID)
- `reorder_mark`: `part_id` (mark ID), `target_layer_id`, `after_mark_id` (`""` for first in layer, or an existing mark ID)
- `set_gradient`: `part_id` (mark ID), `gradient` (gradient object, or `null` to clear)
- `set_blend_mode`: `part_id` (mark ID), `blend_mode`
- `set_blur`: `part_id` (mark ID), `blur_radius_px`
- `set_texture`: `part_id` (mark ID), `texture` (texture object, or `null` to clear)
- `set_layer_style`: `part_id` (layer ID), `layer_style: {"blend_mode"?, "opacity_q16"?, "blur_radius_px"?, "clip_to_below"?, "texture"?}` (all fields also accepted by `add_layer`)
- `set_palette_color`: `part_id` (palette token name), `rgb: [r, g, b]` — updates `brief.palette[token]` and recomputes all marks/gradients referencing `"$"+token` (include `"palette:<token>"` and dependent mark IDs in `allowed_write_ids`)

## Layer variants & variant audit

Assign `variant_group` and `variant_name` on swap layers (e.g., `left-hand`: `default`, `wave`, `fist`) via `add_layer` or `set_layer_variant`. Export specific variant combinations with `export -format png|svg|ora -variant GROUP=NAME,... -out FILE PROJECT` (SVG exports include `data-variant-group` and `data-variant-name` attributes).

Inspect and audit variants before rigging:

- `dezirobroso variant list [-rev ID] PROJECT` — list all variant groups and member layers.
- `dezirobroso variant sheet [-rev ID] [-group GROUP] [-scale N] -out sheet.png PROJECT` — render a side-by-side variant contact sheet.
- `dezirobroso variant audit [-rev ID] [-group GROUP] [-out DIR] PROJECT` — audit every non-default variant against `default` for socket IoU/shift, width/area ratio, lineart-excluded base RGB & luminance delta, convex-hull `solidity` (blob detector), `interior_detail`, and `contour_dist_p90_px`, writing `variant-audit.json` and 4-column `variant-audit-board.png`.

In MCP, use `workbench_variant(project, action="list"|"sheet"|"audit", revision=..., group=..., scale=...)` and `workbench_export_drawing(..., variant={GROUP: NAME})`.

## OpenRaster

Inspect with `ora-layers input.ora`. Use the returned layer ID with `ora-split -layer ID -rect L,T,R,B -out separated.ora input.ora`, or supply `-mask` or `-polygon` for an irregular selection. Read back the layer stack and check the composed pixels. The desktop workbench can open the new ORA directly.

## Painting replay

Workspace `init`, `commit`, and `restore` automatically record painting history under `timeline/history.jsonl`. Generate an editable timeline JSON (and optional stage cue sheet) with `painting-timeline generate -mode composed|history|revision [-duration 15s] [-guides=true] [-layer ID1,ID2] [-explode 8s -explode-style isometric|horizontal|cascade -explode-reassemble=true] [-cues-out cues.json] -out timeline.json PROJECT`, or inspect raw/compiled history via `painting-timeline history [-raw] [-from r001 -to r005] [-explode 8s] PROJECT`.

Render a single scrub frame with `painting-replay -progress 0.5 [-timeline timeline.json] [-resolution 1080p] -out frame.png PROJECT` (or `-at 4s`; verify `-progress 1.0` matches `export -format png`), and export an H.264 MP4 video (requires FFmpeg on `PATH`) with `painting-replay [-mode composed | -timeline timeline.json] [-explode 8s -explode-style isometric] [-duration 15s] [-fps 30] [-resolution native|720p|1080p|4k|WxH] [-scale 2] [-matte '#fffcf3'] -out replay.mp4 PROJECT`.

In MCP, use `workbench_replay_timeline` (supports `mode="composed"|"revision"|"history"`, `raw_history=True` for raw history logs, `phase_durations`, `phase_merges`, `auto_compress`, and `include_cues`), `workbench_replay_frame`, `workbench_replay_export` (supports optional `music` and `music_gain`), and `workbench_soundtrack` (`action="synth"` or `"mux"`). All replay tools accept optional `cursor`, `cursor_style`, `cursor_scale`, `cursor_trail`, `include_variants`, `explode`, `explode_style`, `explode_max_layers`, `explode_reassemble`, and `explode_frames`.
