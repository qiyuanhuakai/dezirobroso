# Workbench workflows (v0.4.20)

## Locate the tool

On Windows the installer defaults to `%LOCALAPPDATA%\Programs\Dezirobroso`. Use the full path to `dezirobroso.exe` or open **Dezirobroso CLI** from the Start menu. The installation guide explains MCP setup and gives the source location for CLI builds.

## Editable drawing

Use `init -plan source-plan.json PROJECT` to initialize a directory project. Inspect it using `inspect PROJECT`, `inspect -scope geometry PROJECT` (exact analytical bounds and centroids for canvas, shapes, layers, and marks), and `pick -at X,Y [-sample-color] [-sample-radius 0..16] PROJECT` (eyedropper sampling returns `color.hex`, `color.rgba`, `color.mean_hex`, and `color.mean_rgba` per picked point). Run occlusion-aware reference audits via `ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT` to rank per-layer visible ΔE/IoU, detect occluded color leaks, banded gradients, uncovered hair flat color slabs (`flat_color_slab`), jagged contours, and interior holes, render a 4-panel diagnostic board (`ref-audit-board.png`), and optionally emit an occlusion-safe `plan -request` calibration file. For pose/expression swap layers, assign `variant_group`/`variant_name` via `add_layer` or `set_layer_variant`, export specific combinations with `export -variant GROUP=NAME`, and verify cross-variant consistency (socket IoU, base color/luminance, solidity blob detection, interior detail, and contour travel) with `variant (list|sheet|audit) [-out DIR] PROJECT`. A revision-aware change uses `plan -request request.json PROJECT`, then `preview -request request.json -out CANDIDATE_DIR PROJECT`. After review, use `commit -proposal CANDIDATE_DIR/proposal.json PROJECT`. Inspect the proposed path reported by the preview.

In MCP (51 workbench tools total, including 16 Inochi2D/pet tools and 5 v0.4.20 cross-domain tools), `workbench_capabilities` reports engine limits (including v0.4.20 `auto_normal_map`, `rig_transfer`, `pixel_compile`, `mesh_opt`, `stroke_vfx`, plus v0.4.15 `dry_path_generator`, `gradient_kinds`, `color_spaces`, `mask_kinds`, `boolean_ops`, `layer_groups`, `color_adjust`, `layer_effects`, `hatch_taper_cross`, `symbols`, `text_primitive`, `raster_image_primitive`, and `geometry_inspect`) plus `inochi_renderer_available`, `nijilive_renderer_available`, and `live_cloth_driver_available`. Core drawing tools include `workbench_init` (auto-generates an initial preview for `brief.paint_study` or when `preview=True`), `workbench_inspect` (`include_motion_coverage=True` for motion coverage, `include_geometry=True` for `GeometryReport` bounds/centroids), `workbench_pick` (supports `proposal`, `mode`, `scale`, `include_occluded`, and eyedropper `sample_color=True` / `sample_radius=0..16`), `workbench_plan_edit`, `workbench_preview_edit`, `workbench_commit`, `workbench_restore_revision`, and `workbench_export_drawing` (supports `variant`, `mode`, `svg_profile`). For reference studies, use `workbench_ref_audit` for native occlusion-aware per-layer audit and color calibration proposals, `workbench_align_reference` when registration is needed, `workbench_diagnose_reference` (accepts a saved `revision` or pre-commit `proposal`), and `workbench_diagnose_region` (`kind="line"` for line accuracy or `kind="style"` for value/contrast/material style). Review the tool schema to supply the intended image, alignment and patch bounds.

## Declarative painting primitives

All new fields are optional and 100% deterministic on CPU; omitted fields preserve legacy rendering bit-for-bit:

- **Gradients & color spaces (`Mark.gradient`, `color_space`)**: `{"kind": "linear"|"radial"|"conic"|"mesh", "start": [x, y], "end": [x, y], "radius"?: r, "angle_degrees"?: deg, "stops"?: [{"offset": 0..1, "color": "#RRGGBB"|"$token", "opacity_q16"?: 0..65535}], "points"?: [{"x": x, "y": y, "color": "#RRGGBB"|"$token", "opacity_q16"?: 0..65535, "weight"?: 0.1..16}], "color_space"?: "srgb"|"linear"|"oklab"}` (2–32 monotonic stops for `linear`/`radial`/`conic`; 2–16 weighted Shepard IDW points for `mesh`). `color_space` is also supported on `Brief`, `Layer`, and `LayerGroup` for linear-light or OKLab compositing. `linear`/`radial` sRGB gradients export as SVG `<linearGradient>`/`<radialGradient>`; `conic`, `mesh`, and non-sRGB gradients require `svg_profile="hybrid"`.
- **Blend modes & eraser (`blend_mode` on `Mark`, `Layer`, and `LayerGroup`)**: `"normal"`, `"multiply"`, `"screen"`, `"overlay"`, `"soft-light"`, `"hard-light"`, `"add"`, `"darken"`, `"lighten"`, `"color-dodge"`, `"color-burn"`, `"erase"`. Mark-level `"erase"` forces offscreen layer compositing so it erases only within its own layer (empty `color: ""` is allowed); layer-level `"erase"` punches out layers beneath via `destination-out`. Exported to ORA as `composite-op="svg:dst-out"` and rasterized in SVG `hybrid` profile (`strict-vector` rejects erase with `E_SVG_RASTER_REQUIRED`).
- **Nested layer groups (`groups` / `LayerGroup`)**: `{"id", "name", "parent_id"?, "hidden"?, "locked"?, "opacity_q16"?, "blend_mode"?, "color_space"?, "blur_radius_px"?, "color_adjust"?, "effects"?, "mask"?}` (up to `MaxLayerGroupDepth = 8`; assign `Layer.group = groupID`). Hidden ancestor groups skip child layers in default composite/pick/replay. Exported as nested `<stack>` elements in ORA and nested folder records in PSD.
- **Soft alpha masks, color grading & layer effects (on `Mark`, `Layer`, and `LayerGroup`)**:
  - `mask` (`AlphaMask`): `{"kind": "linear"|"radial"|"shape", "start"?, "end"?, "radius"?, "stops"?: [{"offset": 0..1, "alpha": 0..1}] (2–16), "shape"?, "path"?, "feather_px"?: 0..128, "invert"?}`.
  - `color_adjust` (`ColorAdjust`): `{"hue_deg"?: -180..180, "saturation"?: -1..1, "lightness"?: -1..1, "contrast"?: -1..1, "temperature"?: -1..1}`.
  - `effects` (`[]LayerEffect`, up to 8): `[{"kind": "drop-shadow"|"outer-glow"|"outline", "color": "#RRGGBB"|"$token", "opacity_q16"?: 0..65535, "offset_x_px"?, "offset_y_px"?, "blur_radius_px"?: 0..128, "spread_px"?: 0..64}]`.
  - Fixed deterministic post-process order everywhere (`RenderAtScale`, parallel renderer, and progressive replay): `BlurRadius` → `Texture` → `ColorAdjust` → `Mask` → `Effects` → composite with `Opacity`/`BlendMode`/`ColorSpace`.
  - All three require `svg_profile="hybrid"` (rejected with `E_SVG_RASTER_REQUIRED` in `strict-vector`).
- **Offscreen layer compositing & visibility (`Layer` / `add_layer`)**: `hidden` (`bool`, skipped in default composite/pick/progressive/timeline while still renderable via explicit `-layer ID`), `group`, `color_space`, `blend_mode`, `opacity_q16` (`0`–`65535`), `blur_radius_px` (`0`–`128`), `clip_to_below` (masks by previous non-empty visible layer alpha), `texture`, `color_adjust`, `effects`, and `mask`. Preserved in ORA (`visibility="hidden"`, `composite-op`, `opacity`, `clip-to-below`, nested `<stack>`), PSD (hidden flag `0x02`, blend key, opacity, clipping flag, folder records), and SVG (`display:none`, `mix-blend-mode`, `opacity`, `data-clip-to-below`, `<feGaussianBlur>`).
- **SVG Arc `A`, declarative basic shapes & 2D booleans (`Shape.primitive`, `boolean_path`)**:
  - Path strings support SVG elliptical arc commands `A rx ry x-axis-rotation large-arc-flag sweep-flag x y`, deterministically converted to cubic Bézier segments (W3C F.6.5–F.6.6) so arcs work across fill, stroke, clip, transforms (`translate`/`scale`/`rotate`/`flip`/`offset`), SVG export, and replay.
  - `Shape.primitive`: `{"kind": "rect"|"circle"|"ellipse"|"polygon"|"star", "x"?, "y"?, "width"?, "height"?, "radius"?, "rx"?, "ry"?, "inner_radius"?, "sides"?: 3..64, "angle_degrees"?}` auto-compiles closed `Shape.path` on load/rebuild/`add_shape` (`add_shape` accepts `path` or `primitive`, mutually exclusive; path-mutating ops clear `primitive`).
  - `boolean_path` computes exact planar `union` / `subtract` / `intersect` / `xor` contours between two shapes or inline paths (`E_GEOMETRY` on empty result).
- **Deterministic Gaussian blur (`blur_radius_px` on `Mark`, `Layer`, and `LayerGroup`)**: `0`–`128` px scaled by render scale. On marks, blur runs before clip/occlusion masks so blush and soft shadows stay crisp inside silhouettes.
- **Procedural texture overlays (`texture` on `Mark` and `Layer`)**: `{"kind": "paper-grain"|"noise"|"halftone", "scale_px": 1..128, "strength": 0..1, "seed": uint32}` (zero external assets).
- **Path-following dry brush (`dry-path.v1`) & tapered/cross hatch**:
  - `dry_brush` with `"generator": "dry-path.v1"` adds `path`, `spacing_px`, `spread_px`, `tangent_align`, `pressure_width`, `hue_jitter_deg`, and `value_jitter` (up to `MaxDryGrains = 8192`).
  - `hatch` adds `taper_start` (`0..0.5`), `taper_end` (`0..0.5`), `cross_angle_degrees` (`-180..180`), and `cross_spacing_px` (`2..128`).
- **Symbols, vector text & embedded raster images**:
  - `symbols` (`map[string]Symbol`, each `{"marks": [...]}`) + `Mark.symbol` (`{"symbol_id": id, "instances": [{"x", "y", "scale_x"?, "scale_y"?, "angle_degrees"?, "opacity_q16"?, "tint"?}]}` — up to `MaxSymbolInstances = 512`; no nested symbols). Pure-vector untinted symbols pass `strict-vector` SVG; tinted or raster-containing symbols require `hybrid`.
  - `Mark.text` (`TextSpec`): `{"content", "x", "y", "size_px", "align"?: "left"|"center"|"right", "line_height"?, "letter_spacing_px"?, "font"?: "sans"|"bold"|"mono", "max_width_px"?}` (max 1024 runes). Compiles deterministically to pure vector contours (zero external fonts) and passes `strict-vector` SVG.
  - `Mark.image` (`RasterImageSpec`): `{"data_base64", "x", "y", "width", "height", "angle_degrees"?, "filter"?: "bilinear"|"nearest"}` (max 12 MiB base64, 4096×4096 px). Requires `svg_profile="hybrid"`.
- **Stroke, brush, pressure opacity, fill rule, multi-clip, palette tokens**:
  - `stroke_cap` (`"round"`|`"butt"`|`"square"`), `stroke_join` (`"round"`|`"miter"`|`"bevel"`), `stroke_dash` (up to 16 positive lengths), max stroke width `128` px.
  - Flat calligraphy pressure brush: `pressure.brush = "pressure-flat.v1"` with `tip_aspect` (`0.15`–`1.0`) and `tip_angle` (`-180`–`180`).
  - Pressure-to-opacity (`pressure_stroke`): `opacity_pressure: true`, `opacity_min` (`0`–`1`), `opacity_curve` (`0.25`–`4.0`, `0` defaults to `1.0`), rendered into a single max-coverage alpha buffer for smooth, zero-bead variable-opacity strokes.
  - `fill_rule`: `"nonzero"` (default) or `"evenodd"`.
  - Multi-shape intersection clipping: `Mark.clips` (array of up to 8 shape IDs, intersected with `clip` and `occluded_by`).
  - Named palette tokens: define `brief.palette` (`{"skin_base": "#f8dec8", ...}`) and reference `"$skin_base"` in `Mark.color`, `GradientStop.color`, `MeshPoint.color`, `LayerEffect.color`, or `SymbolInstance.tint`.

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

Added in **v0.4.15** (10 new edit ops; all use `part_id` as the primary identifier):

- `transform_layer`: `part_id` (layer ID), `transform: {"tx"?, "ty"?, "scale_x"?, "scale_y"?, "angle_degrees"?, "origin_x"?, "origin_y"?, "flip"?: "horizontal"|"vertical"|"x"|"y", "include_shapes"?}` — defaults origin to the layer's centroid from `InspectGeometry`; transforms paths, gradients, pressure strokes, hatch, dry brush, masks, text, raster images, symbols, and effects, detaching shared shapes into inline paths unless `include_shapes` is true and exclusive to the layer.
- `boolean_path`: `part_id` (output shape ID), `boolean: {"op": "union"|"subtract"|"intersect"|"xor", "shape_a", "shape_b"}` (shape IDs or inline paths starting with `M`/`m`).
- `add_group`: `part_id` (group ID), `group` (`LayerGroup` object; if `group.id` is set it must match `part_id`; errors on duplicate ID).
- `remove_group`: `part_id` (group ID; errors if missing or still referenced by child groups or layers).
- `set_group_style`: `part_id` (group ID), `group_style: {"name"?, "parent_id"?, "hidden"?, "locked"?, "opacity_q16"?, "blend_mode"?, "color_space"?, "blur_radius_px"?, "color_adjust"?, "clear_color_adjust"?, "effects"?, "clear_effects"?, "mask"?, "clear_mask"?}`.
- `set_layer_group`: `part_id` (layer ID), `group_id` (`""` ungroups the layer; non-empty must exist in `groups`).
- `set_color_adjust`: `part_id` (group, layer, or mark ID), `target`? (`"group"|"layer"|"mark"`, auto-detected when omitted), `color_adjust` (`ColorAdjust` object, or `null` to clear).
- `set_effects`: `part_id` (group, layer, or mark ID), `target`? (`"group"|"layer"|"mark"`, auto-detected when omitted), `effects` (`[]LayerEffect`, or `null`/`[]` to clear).
- `add_symbol`: `part_id` (symbol ID), `symbol: {"marks": [...]}` (adds or updates `symbols[part_id]`; nested symbols disallowed).
- `remove_symbol`: `part_id` (symbol ID; errors if missing or still referenced by any mark).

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
  - `dezirobroso export -format inp|zip|dzpet|spine|godot [-profile stock-inochi-0.8|inochi2d-0.8|nijilive-ext] [-auto-normal] [-normal-profile dome|pillow|bevel|cylinder] [-normal-strength F] -out FILE_OR_DIR PROJECT`
  - Default `-format inp` uses `stock-inochi-0.8` (100% compatible with official Inochi2D v0.8.7 / Inochi Creator / Inochi Session, automatically baking `InochiRig.Skeleton` joints/IK via `internal/skeleton`); `-auto-normal` synthesizes 2.5D normal maps into `TEX_SECT` slot 2 (`textures[2]`); `-profile nijilive-ext` emits native `PathDeformer`/`GridDeformer`/`welded` fields and routes to the on-demand `dezirobroso-nijilive` sidecar (`nijilive_renderer_available` in `workbench_capabilities`).
  - `-format spine` exports Spine 4.1 JSON + `.atlas` + packed atlas PNG + `images/*.png` (compatible with Spine 4.x and MIT Bone-2D); `-format godot` exports a Godot 4 `.tscn` (`Skeleton2D` + `Bone2D` + `Polygon2D`) + `textures/*.png`.
  - MCP equivalent: `workbench_export_inochi(project, format="inp"|"zip"|"dzpet"|"spine"|"godot", profile="stock-inochi-0.8"|"inochi2d-0.8"|"nijilive-ext", auto_normal_map=..., normal_profile=..., normal_strength=..., ...)`.

## v0.4.20 cross-domain workflows (Normal Map, Rig Transfer, Pixel Compile, Mesh Opt & Stroke VFX)

- **2.5D normal map & cel/rim relight (`normal-map`)**:
  - `dezirobroso normal-map -project DIR_OR_PLAN [-rev ID] [-profile dome|pillow|bevel|cylinder] [-radius N] [-strength F] [-invert-y] [-relight] [-cel-steps N] -out DIR_OR_PNG`
  - MCP: `workbench_generate_normal_map(project, revision?, profile?, radius?, strength?, invert_y?, relight?, cel_steps?)`.
- **Lossless art-to-rig transfer (`transfer-rig`)**:
  - `dezirobroso transfer-rig -old DIR_OR_PLAN [-old-rev ID] -new DIR_OR_PLAN [-new-rev ID] [-rig FILE.json] [-method hybrid|mvc|rbf] [-cage-samples N] [-preserve-magnitude] [-repair-folds=true] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_transfer_rig(project, source_project?, source_revision?, target_revision?, rig?, method?, cage_samples?, preserve_magnitude?, repair_folds?, out_rig?, commit?)`.
- **Semantic vector/skeleton to clean pixel scene (`pixel-compile`)**:
  - `dezirobroso pixel-compile -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] -width N -height N -out DIR [-max-colors N] [-clean-outline=true] [-remove-orphans=true] [-auto-outline] [-dither F] [-aseprite=true] [-frames N] [-action NAME] [-duration-ms N]`
  - MCP: `workbench_compile_pixel(project, width, height, revision?, rig?, max_colors?, clean_outline?, remove_orphans?, auto_outline?, dither?, aseprite?, frames?, action_name?, duration_ms?)`.
- **2D ARAP mesh healer & occlusion bleed (`mesh-opt`)**:
  - ARAP heal: `dezirobroso mesh-opt -mode arap -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-max-stretch F] [-min-area-ratio F] [-out-rig FILE.json] [-apply]`
  - Occlusion bleed: `dezirobroso mesh-opt -mode bleed -in PART.png -out BLEED.png [-margin N] [-dir-x F -dir-y F] [-cone F] [-expand=true] [-feather N] [-sample-depth N]`
  - MCP: `workbench_optimize_mesh(mode="arap"|"bleed", project?, revision?, rig?, max_stretch?, min_area_ratio?, commit?, input?, margin?, dir_x?, dir_y?, cone?, expand?, feather?, sample_depth?)`.
- **Hand-drawn Line Boil & arc-length Stroke-Growth VFX (`stroke-vfx`)**:
  - Boil frame: `dezirobroso stroke-vfx -mode boil -project DIR_OR_PLAN [-rev ID] [-frame N] [-amplitude F] [-freq F] [-hold N] [-cycle N] [-seed N] [-layers ID,...] [-scale N] -out preview.png`
  - Growth frame: `dezirobroso stroke-vfx -mode growth -project DIR_OR_PLAN [-rev ID] [-progress F] [-growth-mode sequential|parallel|cascade] [-overlap F] [-ease linear|ease_out|ease_in_out] [-layers ID,...] [-scale N] -out preview.png`
  - Bake rig boil: `dezirobroso stroke-vfx -mode bake-boil -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-amplitude F] [-freq F] [-hold N] [-cycle N] [-seed N] [-parts ID,...] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_stroke_vfx(project, mode="boil"|"growth"|"bake_boil", revision?, frame?, amplitude?, freq?, hold?, cycle?, seed?, progress?, growth_mode?, overlap?, ease?, layers?, parts?, scale?, rig?, commit?)`.

## OpenRaster

Inspect with `ora-layers input.ora`. Use the returned layer ID with `ora-split -layer ID -rect L,T,R,B -out separated.ora input.ora`, or supply `-mask` or `-polygon` for an irregular selection. Read back the layer stack and check the composed pixels. The desktop workbench can open the new ORA directly.

## Painting replay

Workspace `init`, `commit`, and `restore` automatically record painting history under `timeline/history.jsonl`. Omit `-duration` to let the composer derive the length from the artwork (every stroke keeps a readable window and no stage runs more than `-max-concurrency` strokes in flight, default 1.8); pass `-duration` only to pin a fixed runtime. Generate an editable timeline JSON (and optional stage cue sheet) with `painting-timeline generate -mode composed|history|revision [-duration 15s] [-max-concurrency 1.8] [-guides=true] [-layer ID1,ID2] [-explode 8s -explode-style isometric|horizontal|cascade -explode-reassemble=true] [-cues-out cues.json] -out timeline.json PROJECT`, or inspect raw/compiled history via `painting-timeline history [-raw] [-from r001 -to r005] [-explode 8s] PROJECT`.

Render a single scrub frame with `painting-replay -progress 0.5 [-timeline timeline.json] [-resolution 1080p] -out frame.png PROJECT` (or `-at 4s`; verify `-progress 1.0` matches `export -format png`), and export an H.264 MP4 video (requires FFmpeg on `PATH`) with `painting-replay [-mode composed | -timeline timeline.json] [-explode 8s -explode-style isometric] [-duration 15s] [-fps 30] [-resolution native|720p|1080p|4k|WxH] [-scale 2] [-matte '#fffcf3'] -out replay.mp4 PROJECT`.

In MCP, use `workbench_replay_timeline` (supports `mode="composed"|"revision"|"history"`, `raw_history=True` for raw history logs, `phase_durations`, `phase_merges`, `auto_compress`, `max_concurrency`, and `include_cues`), `workbench_replay_frame`, `workbench_replay_export` (supports optional `music`, `music_gain`, and an appended Inochi2D motion preview via `motion`, `motion_take`, `motion_duration`, `motion_loop`, `motion_canvas`, `motion_physics`, `motion_blend`), and `workbench_soundtrack` (`action="synth"` or `"mux"`). All replay tools accept optional `cursor`, `cursor_style`, `cursor_scale`, `cursor_trail`, `include_variants`, `explode`, `explode_style`, `explode_max_layers`, `explode_reassemble`, and `explode_frames`.
