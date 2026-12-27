# Workbench workflows (v0.4.65)

## Locate the tool

On Windows the installer defaults to `%LOCALAPPDATA%\Programs\Dezirobroso`. Use the full path to `dezirobroso.exe` or open **Dezirobroso CLI** from the Start menu. The installation guide explains MCP setup and gives the source location for CLI builds.

## Editable drawing

Use `init -plan source-plan.json PROJECT` to initialize a directory project. Inspect it using:
- `inspect PROJECT` — revision summary, layers, and palette.
- `inspect -scope geometry PROJECT` — exact analytical bounds and centroids for canvas, shapes, layers, and marks (`GeometryReport`).
- `inspect -scope value [-out value.png] PROJECT` — Rec.709 luminance statistics (`mean_luma`, `std_luma`, `min_luma`, `max_luma`, `dark_pct`, `mid_pct`, `light_pct`, normalized `histogram_16`, `value_separation_ok`, `notes`) and optional grayscale luminance map PNG.
- `inspect -scope silhouette [-out sil.png] [-dual-bg-out dual.png] [-layers ID,...] PROJECT` — silhouette coverage/compactness (`coverage_pct`, `bounds`, `perimeter_px`, `compactness`) and alpha-edge halo audit (`edge_audit`: `semi_transparent_pixels`, `dark_bg_halo_risk_pixels`, `light_bg_halo_risk_pixels`, `clean_alpha_ok`), with optional silhouette mask PNG and `2*W × H` black/white dual-background comparison PNG.
- `inspect -scope palette [-out palette-card.png] [-max-swatches N] PROJECT` — deterministic OKLab k-means++ dominant palette harmony & saturation overload audit (`PaletteAuditReport`: `dominant_colors` with `hex`/`area_pct`/`oklab_l`/`oklab_c`/`hue_deg`/`temperature`/`role`, `warm_pct`, `cool_pct`, `neutral_pct`, `high_saturation_pct`, `mean_chroma`, `harmony_scheme`, `saturation_overload`, `notes`; `max-swatches` defaults to `6`, clamped `2..12`) with optional `640×160` swatch card PNG.
- `pick -at X,Y [-sample-color] [-sample-radius 0..16] PROJECT` — eyedropper sampling returning `color.hex`, `color.rgba`, `color.mean_hex`, and `color.mean_rgba` per picked point.

Run occlusion-aware reference audits via `ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT` to rank per-layer visible ΔE/IoU, detect occluded color leaks, banded gradients, uncovered hair flat color slabs (`flat_color_slab`), jagged contours, and interior holes, render a 4-panel diagnostic board (`ref-audit-board.png`), and optionally emit an occlusion-safe `plan -request` calibration file. For pose/expression swap layers, assign `variant_group`/`variant_name` via `add_layer` or `set_layer_variant`, export specific combinations with `export -variant GROUP=NAME`, and verify cross-variant consistency (socket IoU, base color/luminance, solidity blob detection, interior detail, and contour travel) with `variant (list|sheet|audit) [-out DIR] PROJECT`. A revision-aware change uses `plan -request request.json PROJECT`, then `preview -request request.json -out CANDIDATE_DIR PROJECT`. After review, use `commit -proposal CANDIDATE_DIR/proposal.json PROJECT`. Inspect the proposed path reported by the preview.

In MCP (**40 consolidated workbench tools** total: `--profile all`: 40 / `--profile live2d`: 37 / `--profile pixel`: 10; all 73 legacy tool names remain callable via `legacyHandlers`), `workbench_capabilities` reports engine limits (including **v0.4.45** `split_parity`, `combo_stress`, `rig_mirror`, `corner_synth`, `part_inpaint`, `structural_audit`, `outfit_merge_inp`, `mcp_profiles`; v0.4.40 `hand_rig`, `vbridger_mouth`, `jelly_eye`, `joint_cap`, `outfit_packer`, `tier_audit`; v0.4.37 `perspective_grid`, `path_fillet_smooth`, `ribbon_brush`, `color_balance_selective_lut`, `uv_brush_texture`, `anime_atmosphere_fx`, `halftone_ramp`, `art_brush`, `path_blend`, `speech_bubble`, `rich_text_spans`, `resize_canvas`, `palette_audit`; v0.4.35 `ribbon_mesh`, `physics_preset`, `wind_tunnel`, `fold_shading`; v0.4.31 `turnaround_compile`, `side_guide`, `correspondent_mesh`, `dzi6_postfx`, `adaptive_remesh`, `rig_doctor`; v0.4.30 `motion_fx`, `head_turn_25d`, `cast_shadows`, `prosody_choreograph`, `motion_retarget`, `collision_2d`, `multi_rig_presets`; v0.4.25 `clip_to_below_chaining`, `lineart_tint`, `gradient_map_curves_levels`, `smudge_brush`, `pattern_fill`, `speedlines`, `expand_stroke`, `custom_stamp_tips`, `gradient_along_stroke`, `cjk_vertical_path_text`, `reference_flood_fill`, `symmetry`, `perspective_lattice_warp`, `value_silhouette_diagnostics`; v0.4.20 `auto_normal_map`, `rig_transfer`, `pixel_compile`, `mesh_opt`, `stroke_vfx`; and v0.4.15 flags) plus `inochi_renderer_available`, `nijilive_renderer_available`, and `live_cloth_driver_available`. Key consolidated entry points added in v0.4.45 include `workbench_audit_rig`, `workbench_test_motion`, `workbench_compile_rig_part`, `workbench_mesh_tool`, `workbench_compile_shading`, `workbench_rig_mirror`, `workbench_corner_synth`, `workbench_part_inpaint`, `workbench_ora`, `workbench_painting_replay`, `workbench_pixel_studio`, and `workbench_pet_package`. Core drawing tools include `workbench_init` (auto-generates an initial preview for `brief.paint_study` or when `preview=True`), `workbench_inspect` (`include_motion_coverage=True`, `include_geometry=True` for `GeometryReport`, `include_value_check=True` with optional `value_out`, `include_silhouette=True` with optional `silhouette_out`, `dual_bg_out`, `silhouette_layers`, and v0.4.37 `include_palette_audit=True` with optional `palette_out`, `palette_max_swatches`), `workbench_pick` (supports `proposal`, `mode`, `scale`, `include_occluded`, and eyedropper `sample_color=True` / `sample_radius=0..16`), `workbench_plan_edit`, `workbench_preview_edit`, `workbench_commit`, `workbench_restore_revision`, and `workbench_export_drawing` (supports `variant`, `rig_preset`, `mode`, `svg_profile`). For reference studies, use `workbench_ref_audit` for native occlusion-aware per-layer audit and color calibration proposals, `workbench_align_reference` when registration is needed, `workbench_diagnose_reference` (accepts a saved `revision` or pre-commit `proposal`), and `workbench_diagnose_region` (`kind="line"` for line accuracy or `kind="style"` for value/contrast/material style). Review the tool schema to supply the intended image, alignment and patch bounds.

## Declarative painting primitives

All new fields are optional and 100% deterministic on CPU; omitted fields preserve legacy rendering bit-for-bit:

- **Gradients & color spaces (`Mark.gradient`, `color_space`)**: `{"kind": "linear"|"radial"|"conic"|"mesh", "start": [x, y], "end": [x, y], "radius"?: r, "angle_degrees"?: deg, "stops"?: [{"offset": 0..1, "color": "#RRGGBB"|"$token", "opacity_q16"?: 0..65535}], "points"?: [{"x": x, "y": y, "color": "#RRGGBB"|"$token", "opacity_q16"?: 0..65535, "weight"?: 0.1..16}], "color_space"?: "srgb"|"linear"|"oklab"|"pigment", "along_stroke"?: bool}` (2–32 monotonic stops for `linear`/`radial`/`conic`; 2–16 weighted Shepard IDW points for `mesh`; `along_stroke` maps stop offset along `pressure_stroke` arc length and is disallowed on `mesh`). `color_space` is also supported on `Brief`, `Layer`, and `LayerGroup` — including v0.4.25 subtractive Kubelka-Munk `"pigment"` mixing (Blue+Yellow → vivid green, Red+Yellow → rich orange). `linear`/`radial` sRGB spatial gradients export as SVG `<linearGradient>`/`<radialGradient>`; `conic`, `mesh`, `along_stroke`, and non-sRGB gradients require `svg_profile="hybrid"`.
- **Blend modes & eraser (`blend_mode` on `Mark`, `Layer`, and `LayerGroup`)**: 16 modes total — `"normal"`, `"multiply"`, `"screen"`, `"overlay"`, `"soft-light"`, `"hard-light"`, `"add"`, `"darken"`, `"lighten"`, `"color-dodge"`, `"color-burn"`, `"erase"`, plus v0.4.25 non-separable W3C HSL modes `"hue"`, `"saturation"`, `"color"`, and `"luminosity"`. Mark-level `"erase"` forces offscreen layer compositing so it erases only within its own layer (empty `color: ""` is allowed); layer-level `"erase"` punches out layers beneath via `destination-out`. All 4 HSL modes export natively to ORA (`svg:hue`/`saturation`/`color`/`luminosity`), PSD (`hue `/`sat `/`colr`/`lum `), and SVG CSS `mix-blend-mode`; `"erase"` exports to ORA as `composite-op="svg:dst-out"` and requires `svg_profile="hybrid"`.
- **Nested layer groups (`groups` / `LayerGroup`)**: `{"id", "name", "parent_id"?, "hidden"?, "locked"?, "opacity_q16"?, "blend_mode"?, "color_space"?, "blur_radius_px"?, "color_adjust"?, "effects"?, "mask"?, "lineart_tint"?, "symmetry"?, "warp"?}` (up to `MaxLayerGroupDepth = 8`; assign `Layer.group = groupID`). Hidden ancestor groups skip child layers in default composite/pick/replay. Exported as nested `<stack>` elements in ORA and nested folder records in PSD.
- **Soft alpha masks, advanced color grading, auto-tinted lineart & 16 layer effects (on `Mark`, `Layer`, and `LayerGroup`)**:
  - `mask` (`AlphaMask`): `{"kind": "linear"|"radial"|"shape", "start"?, "end"?, "radius"?, "stops"?: [{"offset": 0..1, "alpha": 0..1}] (2–16), "shape"?, "path"?, "feather_px"?: 0..128, "invert"?}`.
  - `color_adjust` (`ColorAdjust`): `{"hue_deg"?: -180..180, "saturation"?: -1..1, "lightness"?: -1..1, "contrast"?: -1..1, "temperature"?: -1..1, "gradient_map"?: [GradientStop] (2–16, supports "$token"), "gradient_map_strength"?: 0..1 (default 1.0), "gradient_map_space"?: "srgb"|"linear"|"oklab"|"pigment" (default "oklab"), "curves"?: {"master"?, "red"?, "green"?, "blue"?: [{"x": 0..1, "y": 0..1}] (2–16 ascending x)}, "levels"?: {"in_black"?: 0..1, "in_white"?: 0..1, "gamma"?: 0.1..10, "out_black"?: 0..1, "out_white"?: 0..1}, "color_balance"?: {"shadows"?: [r, g, b], "midtones"?: [r, g, b], "highlights"?: [r, g, b], "preserve_luminosity"?: bool (default true)} (offsets in [-1, 1]), "selective_color"?: [{"target": "reds"|"yellows"|"greens"|"cyans"|"blues"|"magentas"|"neutrals"|"whites"|"blacks"|"custom", "hue_center_deg"?: -360..360, "hue_range_deg"?: 0..180 (default 45), "hue_shift_deg"?: -180..180, "saturation"?: -1..1, "lightness"?: -1..1, "cyan"?: -1..1, "magenta"?: -1..1, "yellow"?: -1..1}] (max 12), "lut_3d"?: {"file"?: "path.cube", "inline_cube"?: "...", "strength"?: 0..1 (default 1.0)}}` (Adobe `.cube` 3D 2–65 tetrahedral interpolation or 1D 2–4096 linear; `file` and `inline_cube` mutually exclusive). Internal order: `Levels → Curves → ColorBalance → SelectiveColor → Temperature/HSL/Contrast → GradientMap → LUT3D`.
  - `lineart_tint` (`LineartTintSpec`, on `Layer` and `LayerGroup`): `{"sample_radius_px"?: 0..64 (default 4), "darken"?: 0..1, "saturation_boost"?: -1..1, "hue_shift_deg"?: -180..180, "strength"?: 0..1}` — automatically tints lineart by sampling the blurred underneath fill buffer while preserving lineart alpha.
  - `effects` (`[]LayerEffect`, up to 8): 16 kinds — `"drop-shadow"`, `"outer-glow"`, `"outline"`, `"inner-shadow"`, `"inner-glow"` (require `color`), v0.4.25 filters `"bloom"`, `"light-wrap"` (samples underneath canvas for backlight rim wrap), `"motion-blur"`, `"radial-blur"` (`mode`: `"zoom"`|`"spin"`), `"chromatic-aberration"` (`mode`: `"radial"`|`"linear"`), `"wet-edge"` (`color` optional), plus **v0.4.37 anime atmosphere/lens/halftone filters**: `"god-rays"` (`mode`: `""|"bright"|"emit"|"occlude"`, `decay`: `0.5..0.99` default `0.94`, `threshold`, `strength`, `invert`, optional tint `color`), `"bokeh-blur"` (`sides`: `0` or `5..8`, `highlight_gain`: `0..8`, `angle_degrees`, `blur_radius_px`), `"vignette"` (`strength`, `spread_px`, `blur_radius_px`, optional `color`), `"film-grain"` (`mode`: `"mono"|"color"`, `spread_px`: `1..8`, `seed`, `strength`), and `"halftone-ramp"` (`mode`: `"dots"|"lines"|"diamonds"`, `spread_px`: `2..64` default `8`, `angle_degrees` default `45`, optional `color`, `strength`, `invert`). Fields: `{"kind", "color"?: "#RRGGBB"|"$token", "opacity_q16"?: 0..65535, "offset_x_px"?, "offset_y_px"?, "blur_radius_px"?: 0..128, "spread_px"?: 0..64, "threshold"?: 0..1, "angle_degrees"?: -360..360, "center_x"?, "center_y"?, "mode"?, "strength"?: 0..1, "sides"?: 0|5..8, "highlight_gain"?: 0..8, "seed"?: uint32, "decay"?: 0.5..0.99, "invert"?: bool}`.
  - Fixed deterministic post-process order everywhere (`RenderAtScale`, parallel renderer, and progressive replay): `BlurRadius` → `Texture` → `ColorAdjust` → `LineartTint` → `Symmetry` → `Warp` → `Mask` → `Effects` → `ClipToBelow` (chained to nearest preceding non-`clip_to_below` base) → composite with `Opacity`/`BlendMode`/`ColorSpace`.
  - `mask`, `color_adjust`, `lineart_tint`, `symmetry`, `warp`, and `effects` require `svg_profile="hybrid"` (rejected with `E_SVG_RASTER_REQUIRED` in `strict-vector`).
- **Offscreen layer compositing & visibility (`Layer` / `add_layer`)**: `hidden` (`bool`, skipped in default composite/pick/progressive/timeline while still renderable via explicit `-layer ID`), `group`, `color_space`, `blend_mode`, `opacity_q16` (`0`–`65535`), `blur_radius_px` (`0`–`128`), `clip_to_below` (v0.4.25 supports chained clipping mask stacks sharing the nearest preceding non-clipped base layer alpha), `texture`, `color_adjust`, `effects`, `mask`, `lineart_tint`, `symmetry`, and `warp`. Preserved in ORA (`visibility="hidden"`, `composite-op`, `opacity`, `clip-to-below`, nested `<stack>`), PSD (hidden flag `0x02`, blend key, opacity, clipping flag, folder records), and SVG (`display:none`, `mix-blend-mode`, `opacity`, `data-clip-to-below`, `<feGaussianBlur>`).
- **SVG Arc `A`, declarative basic shapes & 2D booleans (`Shape.primitive`, `boolean_path`)**:
  - Path strings support SVG elliptical arc commands `A rx ry x-axis-rotation large-arc-flag sweep-flag x y`, deterministically converted to cubic Bézier segments (W3C F.6.5–F.6.6) so arcs work across fill, stroke, clip, transforms (`translate`/`scale`/`rotate`/`flip`/`offset`), SVG export, and replay.
  - `Shape.primitive`: `{"kind": "rect"|"circle"|"ellipse"|"polygon"|"star", "x"?, "y"?, "width"?, "height"?, "radius"?, "rx"?, "ry"?, "inner_radius"?, "sides"?: 3..64, "angle_degrees"?}` auto-compiles closed `Shape.path` on load/rebuild/`add_shape` (`add_shape` accepts `path` or `primitive`, mutually exclusive; path-mutating ops clear `primitive`).
  - `boolean_path` computes exact planar `union` / `subtract` / `intersect` / `xor` contours between two shapes or inline paths (`E_GEOMETRY` on empty result).
- **Deterministic Gaussian blur (`blur_radius_px` on `Mark`, `Layer`, and `LayerGroup`)**: `0`–`128` px scaled by render scale. On marks, blur runs before clip/occlusion masks so blush and soft shadows stay crisp inside silhouettes.
- **Procedural texture overlays (`texture` on `Mark`, `pressure_stroke`, and `Layer`)**: `{"kind": "paper-grain"|"noise"|"halftone", "scale_px": 1..128, "strength": 0..1, "seed": uint32}` (zero external assets).
- **Wet smudge brush, seamless patterns (with directional screentone ramp), manga speedlines, dry-brush stamp tips, tapered/cross hatch & v0.4.37 vector/dry-media brushes**:
  - `Mark.smudge` (`SmudgeBrush`): `{"path", "radius_px": 0.5..256, "strength": (0..1], "spacing_px"?: 0.5..128, "hardness"?: 0..1, "charge"?: 0..1, "pressure_width"?: [0.05..1.5] (2–64)}` — deterministic circular pickup wet-drag brush (uses `Mark.color` when `charge > 0`; supports progressive scrubbing in replay; requires `svg_profile="hybrid"`).
  - `Mark.pattern` (`PatternFill`, also supported on `pressure_stroke`): `{"kind": "dots"|"stripes"|"checker"|"crosshatch"|"screentone"|"symbol"|"image", "tile_width_px": 1..1024, "tile_height_px": 1..1024, "scale"?: 0.05..32, "angle_degrees"?: -360..360, "offset_x_px"?, "offset_y_px"?, "foreground"?: "#RRGGBB"|"$token", "background"?: "#RRGGBB"|"$token", "density"?: 0..1, "ramp_start"?: 0..1, "ramp_end"?: 0..1, "ramp_span_px"?, "ramp_angle_degrees"?: -360..360, "symbol_id"?, "image"?: RasterImageSpec}` (v0.4.37 directional screentone ramp defaults `ramp_span_px` to `4 * tile_height_px`; requires `svg_profile="hybrid"`).
  - `Mark.speedlines` (`SpeedlinesSpec`): `{"kind": "focus"|"parallel", "center_x"?, "center_y"?, "inner_radius_px"?, "outer_radius_px"?, "angle_degrees"?: -360..360, "width_px"?, "height_px"?, "count": 4..512, "min_width_px"?: 0.25..128, "max_width_px"?: 0.25..128, "taper"?: 0..1, "jitter"?: 0..1, "seed"?}` — compiles to closed CW tapered vector polygons (`strict-vector` SVG compatible).
  - `Mark.ribbon` (`RibbonBrush`, v0.4.37): `{"path", "width_px": 0.25..256, "outline_width_px"?: 0..64, "outline_color"?: "#RRGGBB"|"$token", "outline_cap"?, "outline_join"?, "taper_start"?: 0..1, "taper_end"?: 0..1, "pressure_width"?: [0..2] (2–64), "double_line"?: bool}` — tapered closed ribbon fill+outline or parallel double-line strokes (`strict-vector` SVG compatible).
  - `Mark.art_brush` (`ArtBrushSpec`, v0.4.37): `{"path", "symbol_id", "mode"?: "stretch"|"repeat" (default "stretch"), "width_px"?: 0.5..512, "flip_normal"?: bool, "pressure_width"?: [0..2] (2–64)}` — continuously bends reusable vector symbol contours along path Frenet frame (`strict-vector` SVG compatible for pure-vector symbols).
  - `Mark.path_blend` (`PathBlendSpec`, v0.4.37): `{"path_a"?, "shape_a"?, "path_b"?, "shape_b"?, "steps": 1..64, "color_start"?: "#RRGGBB"|"$token", "color_end"?: "#RRGGBB"|"$token", "color_space"?: "srgb"|"linear"|"oklab"|"pigment", "stroke_start"?: 0..128, "stroke_end"?: 0..128}` — arc-length resampled + winding/phase-aligned vector morph blend (`strict-vector` SVG compatible).
  - `dry_brush` with `"generator": "dry-path.v1"` adds `path`, `spacing_px`, `spread_px`, `tangent_align`, `pressure_width`, `hue_jitter_deg`, and `value_jitter` (up to `MaxDryGrains = 8192`), plus v0.4.25 custom stamp tips `stamp_symbol` or `stamp_image` (mutually exclusive; requires `svg_profile="hybrid"`).
  - `hatch` adds `taper_start` (`0..0.5`), `taper_end` (`0..0.5`), `cross_angle_degrees` (`-180..180`), and `cross_spacing_px` (`2..128`).
- **Perspective guides, live symmetry & perspective/lattice warp**:
  - `Plan.perspective` / `Revision.perspective` (`PerspectiveSpec`, v0.4.37): `{"kind": "1pt"|"2pt"|"3pt", "horizon_y": float, "vp1": [x, y], "vp2"?: [x, y], "vp3"?: [x, y], "grid_divisions"?: 2..128 (default 12), "color"?: "#RRGGBB", "opacity_q16"?: 0..65535}`. Project planes (`ground`/`left-wall`/`right-wall`/`ceiling`) or generate a reference grid layer via `project_perspective`.
  - `symmetry` (`SymmetrySpec`, on `Mark`, `Layer`, and `LayerGroup`): `{"kind": "horizontal"|"vertical"|"radial", "axis_x"?, "axis_y"?, "angle_degrees"?: -360..360, "folds"?: 2..24 (radial)}` — mirrors/rotates live across canvas or custom axis; materialize independent left/right layers with `split_symmetry`.
  - `warp` (`WarpSpec`, on `Mark`, `Layer`, and `LayerGroup`): `{"kind": "perspective"|"lattice", "src_rect"?: [x, y, w, h], "dst_quad"?: [[x, y]×4] (strictly convex, for perspective), "cols"?: 2..8, "rows"?: 2..8, "points"?: [[x, y]×(cols*rows)] (for bicubic Catmull-Rom lattice)}`.
- **Symbols, manga speech bubbles, CJK/vertical/path/rich-span vector text & embedded raster images**:
  - `symbols` (`map[string]Symbol`, each `{"marks": [...]}`) + `Mark.symbol` (`{"symbol_id": id, "instances": [{"x", "y", "scale_x"?, "scale_y"?, "angle_degrees"?, "opacity_q16"?, "tint"?}]}` — up to `MaxSymbolInstances = 512`; no nested symbols). Pure-vector untinted symbols pass `strict-vector` SVG; tinted or raster-containing symbols require `hybrid`.
  - `Mark.speech_bubble` (`SpeechBubbleSpec`, v0.4.37): `{"kind": "oval"|"rounded"|"cloud"|"shout"|"flash", "x", "y", "width", "height" (both 0 auto-fits coexisting Mark.text bounds), "tail_x"?, "tail_y"?, "tail_width_px"?: 2..256, "spikes"?: 4..64, "padding_px"?: 0..256, "fill_color"?: "#RRGGBB"|"$token", "outline_color"?: "#RRGGBB"|"$token", "outline_width_px"?: 0..64, "seed"?: uint32}` — smooth `BooleanPath` union speech tail (or 3 descending thought circles for `"cloud"`), coexists with `Mark.text` (rendered behind text), and exports natively in `strict-vector` SVG.
  - `Mark.text` (`TextSpec`): `{"content", "spans"?: [{"content", "color"?: "#RRGGBB"|"$token", "size_px"?, "font"?, "font_file"?, "offset_y_px"?, "skew_x_deg"?: -45..45}], "x", "y", "size_px", "align"?: "left"|"center"|"right", "line_height"?, "letter_spacing_px"?, "font"?: "sans"|"bold"|"mono"|"cjk-sans"|"cjk-serif", "font_file"?: "path/to/font.ttf|.ttc", "vertical"?: bool, "follow_path"?: "M ...", "follow_shape"?: shapeID, "max_width_px"?, "skew_x_deg"?: -45..45, "outline_color"?: "#RRGGBB"|"$token", "outline_width_px"?: 0..32}` (max 1024 runes). Compiles deterministically to pure closed Bézier vector contours (including CJK system/local `.ttf`/`.ttc` fonts, vertical top-to-bottom right-to-left columns, curved path text, inline multi-style `spans`, italic skew, and pure-vector outline behind fill) and passes `strict-vector` SVG.
  - `Mark.image` (`RasterImageSpec`): `{"data_base64", "x", "y", "width", "height", "angle_degrees"?, "filter"?: "bilinear"|"nearest"}` (max 12 MiB base64, 4096×4096 px). Requires `svg_profile="hybrid"`.
- **Stroke, brush, pressure opacity & UV dry-media tooth, fill rule, multi-clip, palette tokens**:
  - `stroke_cap` (`"round"`|`"butt"`|`"square"`), `stroke_join` (`"round"`|`"miter"`|`"bevel"`), `stroke_dash` (up to 16 positive lengths), max stroke width `128` px.
  - Flat calligraphy pressure brush: `pressure.brush = "pressure-flat.v1"` with `tip_aspect` (`0.15`–`1.0`) and `tip_angle` (`-180`–`180`).
  - Pressure-to-opacity & along-stroke UV brush tooth (`pressure_stroke`): `opacity_pressure: true`, `opacity_min` (`0`–`1`), `opacity_curve` (`0.25`–`4.0`, `0` defaults to `1.0`), rendered into a single max-coverage alpha buffer for smooth, zero-bead variable-opacity strokes; also supports `gradient` (with `along_stroke`), `pattern`, `texture`, and v0.4.37 `brush_texture`: `{"kind": "pencil"|"charcoal"|"dry-bristle"|"crayon"|"chalk", "grain_scale_px"?: 0.5..64, "tooth_strength"?: 0..1, "bristle_count"?: 2..64, "streak_fade"?: 0..1, "seed"?: uint32}` (requires `svg_profile="hybrid"`).
  - `fill_rule`: `"nonzero"` (default) or `"evenodd"`.
  - Multi-shape intersection clipping: `Mark.clips` (array of up to 8 shape IDs, intersected with `clip` and `occluded_by`).
  - Named palette tokens: define `brief.palette` (`{"skin_base": "#f8dec8", ...}`) and reference `"$skin_base"` in `Mark.color`, `GradientStop.color`, `MeshPoint.color`, `ColorAdjust.gradient_map`, `PatternFill.foreground`/`background`, `LayerEffect.color`, `SymbolInstance.tint`, `RibbonBrush.outline_color`, `PathBlendSpec.color_start`/`color_end`, `SpeechBubbleSpec.fill_color`/`outline_color`, `TextSpec.outline_color`, or `TextSpan.color`.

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

Added in **v0.4.25** (5 new atomic edit ops; `set_layer_style`, `add_layer`, `set_group_style`, `add_mark`, and `transform_layer` also support all v0.4.25 fields):

- `flood_fill`: `part_id` (output shape ID), `flood_fill: {"seed_x", "seed_y", "source_layers"?: [...], "gap_close_px"?: 0..16, "alpha_threshold"?: 0..255, "color_tolerance"?: 0..512, "expand_px"?: -4..8, "simplify_tolerance"?, "allow_border"?: bool}`, plus optional `layer_id` and `fill_mark` (mark fields) to also append a fill mark referencing `source: part_id`. Traces closed SVG contours (outer CW + holes CCW) into `shapes[part_id]`.
- `expand_stroke`: `part_id` (output shape ID), `expand_stroke: {"source_shape"?, "path"?, "stroke_width"?, "stroke_cap"?, "stroke_join"?, "stroke_dash"?, "pressure_stroke"?, "layer_id"?, "mark_index"?}` — expands a uniform/dashed stroke or pressure stroke into a dissolved closed SVG outline stored in `shapes[part_id]` (directly usable by `boolean_path`, fills, and clips).
- `warp_layer`: `part_id` (layer ID), `warp` (`WarpSpec`), `destructive`? (`bool`), `clear_warp`? (`bool`) — when `clear_warp` is true clears `Layer.warp`; when `destructive` is true warps mark paths, gradients, pressure strokes, hatch, dry brush, masks, smudge, speedlines, and symbols directly in place (safely materializing shared shapes); otherwise sets non-destructive `Layer.warp`.
- `split_symmetry`: `part_id` (source layer ID), `symmetry`? (`SymmetrySpec`, defaults to `source.symmetry` when omitted), `target_layer_id` (new layer ID), `target_layer_name`?, `clear_source_symmetry`? (`bool`) — materializes the mirrored copy into a new independent layer (transforming paths, gradients, pressure, hatch, dry brush, masks, text, images, symbols, smudge, speedlines, and patterns — ideal for splitting left/right parts cleanly for Inochi2D `.inp` models).
- `set_lineart_tint`: `part_id` (layer or group ID), `target`? (`""|"layer"|"group"`, auto-detected when omitted), `lineart_tint` (`LineartTintSpec`, or `null`/zero to clear).

Added in **v0.4.30** (multi-outfit rig presets):

- `set_rig_preset`: `part_id` (preset ID), `rig_preset` (`InochiRigPreset` object: `name`, `description`, `default`, `active_groups`, `hidden_groups`, `visible_layers`, `hidden_layers`, `variants`, `motion_parts`, `inherit_rig`, `inochi_rig`).
- `remove_rig_preset`: `part_id` (preset ID to remove from `rig_presets`).
- Export any saved preset directly with `dezirobroso export -rig-preset NAME ...` or MCP `rig_preset` on `workbench_export_drawing` / `workbench_export_inochi`.

Added in **v0.4.37** (5 new atomic edit ops; `add_mark`, `transform_layer`, `warp_layer`, and `split_symmetry` also support all v0.4.37 fields):

- `project_perspective`: `part_id` (target shape/layer ID or `"perspective"`), optional `perspective` (`PerspectiveSpec`), `clear_perspective` (`bool`, mutually exclusive with setting/grid/projection), `grid_layer_id` / `grid_layer_name` (adds/updates a `reference_only` perspective grid layer), `plane_projection` (`{"plane": "ground"|"left-wall"|"right-wall"|"ceiling", "origin_x"?, "origin_y"?, "width_px"?, "depth_px"?, "height_px"?}`), `layer_id` (explicit target layer), `destructive` (`bool`) — sets `Plan.perspective`, emits a canvas-clipped reference grid, and/or projects a layer or shape onto a strictly convex 4-corner perspective quad via `WarpPerspective`.
- `fillet_path`: `part_id` (target shape ID), `source_shape`? (defaults to `part_id`), `radius_px` (`> 0`) — rounds open/closed polygon/curve corners into exact tangent circular arcs with `0.49 * min(lenPrev, lenNext)` pullback clamp and writes to `shapes[part_id]`.
- `smooth_path`: `part_id` (target shape ID), `source_shape`? (defaults to `part_id`), `tolerance_px`? (`>= 0`), `iterations`? (`0..4`) — applies Douglas-Peucker simplification + Chaikin subdivision (`0..4`) + $C^1$ centripetal Catmull-Rom cubic Bézier fitting (`C` commands), preserving open/closed topology and writing to `shapes[part_id]`.
- `blend_paths`: `part_id` (base shape prefix or mark ID), `path_blend` (`PathBlendSpec`), `layer_id`? (when set, appends a mark with `path_blend` on `layer_id`; when omitted, stores the `steps` intermediate morphed contours as `shapes["<part_id>_1"]..shapes["<part_id>_N"]`).
- `resize_canvas`: `part_id` (e.g. `"canvas"`), `width` (`1..4096`), `height` (`1..4096`), `anchor`? (`"top-left"|"top"|"top-right"|"left"|"center"|"right"|"bottom-left"|"bottom"|"bottom-right"`, default `"center"`), `offset_x`?, `offset_y`? — safely resizes/crops/extends the canvas and shifts all shapes, primitives, guides, anchors, perspective horizon/VPs, group/layer/mark masks, symmetry axes, warps, and marks.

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
  - `dezirobroso auto-rig -project DIR_OR_PLAN [-rev ID] [-tier standard|s|s_plus] [-measure-only] [-out-rig FILE.json] [-apply] [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]` — measure or generate an `InochiRig` for an existing project (`-apply` transactionally commits `set_inochi_rig` on directory projects; v0.4.45 adds `-tier standard|s|s_plus`).
  - MCP equivalents: `workbench_measure_layers` (`psd_path` or `project`, `revision`, `role_overrides`, `alpha_threshold`) and `workbench_auto_rig_inochi` (`psd_path` or `project`, `revision`, `enable_arkit52`, `enable_vbridger`, `enable_skeleton`, `disable_physics`, `mesh_mode`, `role_overrides`, `commit`).
- **Multi-format rig export & profiles (`export`)**:
  - `dezirobroso export -format inp|zip|dzpet|spine|godot [-profile stock-inochi-0.8|inochi2d-0.8|nijilive-ext] [-rig-preset NAME] [-auto-normal] [-normal-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome] [-normal-strength F] -out FILE_OR_DIR PROJECT`
  - Default `-format inp` uses `stock-inochi-0.8` (100% compatible with official Inochi2D v0.8.7 / Inochi Creator / Inochi Session, automatically baking `InochiRig.Skeleton` joints/IK via `internal/skeleton`); `-auto-normal` synthesizes seam-free, face-safe 2.5D normal maps into `TEX_SECT` slot 2 (`textures[2]`) using unified `composite` silhouette fusion (default `pillow` + `face_mode=flat`) while automatically excluding hidden/alternate/default-`opacity=0` swap parts from the main silhouette (swap parts receive standalone role-aware normals); `-profile nijilive-ext` emits native `PathDeformer`/`GridDeformer`/`welded` fields and routes to the on-demand `dezirobroso-nijilive` sidecar (`nijilive_renderer_available` in `workbench_capabilities`).
  - `-format spine` exports Spine 4.1 JSON + `.atlas` + packed atlas PNG + `images/*.png` (compatible with Spine 4.x and MIT Bone-2D); `-format godot` exports a Godot 4 `.tscn` (`Skeleton2D` + `Bone2D` + `Polygon2D`) + `textures/*.png`.
  - MCP equivalent: `workbench_export_inochi(project, format="inp"|"zip"|"dzpet"|"spine"|"godot", profile="stock-inochi-0.8"|"inochi2d-0.8"|"nijilive-ext", rig_preset=..., auto_normal_map=..., normal_profile=..., normal_mode=..., normal_face_mode=..., normal_strength=..., ...)`.

## v0.4.20 cross-domain workflows (Normal Map, Rig Transfer, Pixel Compile, Mesh Opt & Stroke VFX)

- **2.5D normal map & anime-safe relight (`normal-map`)**:
  - `dezirobroso normal-map -project DIR_OR_PLAN [-rev ID] [-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-light-mode anime|rim_only|physical] [-double-shadow-guard F] [-silhouette-weight F] [-local-relief F] [-rim-strength F] [-radius N] [-strength F] [-invert-y] [-relight] [-cel-steps N] [-variant GROUP=NAME,...] [-rig FILE.json] [-include-hidden] -out DIR_OR_PNG`
  - Defaults are tuned for painted anime artwork: `light_mode="anime"` (warm ambient `[0.84, 0.80, 0.82]`, warm peach shadow tint, `double_shadow_guard=0.75` to avoid muddying painted shadows; alternatives `rim_only`, `physical`), `mode="composite"` (unified outer silhouette SDF fusion eliminating per-layer balloon seams; alternative `per_layer`), `face_mode="flat"` (Genshin/NPR frontal interior + eye/iris/mouth/blush protection + subtle outer cheek/jaw rim; alternatives `sdf_shadow`, `rim_only`, `dome`), and `profile="pillow"`. Automatically skips hidden layers/groups, `alternate` swap variants, and rig default-`opacity=0` swap parts (reporting `skipped_hidden_parts`); use `-variant GROUP=NAME,...` to preview a specific swap or `-include-hidden` to include all parts.
  - MCP: `workbench_generate_normal_map(project, revision?, profile?, mode?, face_mode?, light_mode?, double_shadow_guard?, silhouette_weight?, local_relief?, rim_strength?, radius?, strength?, invert_y?, relight?, cel_steps?, variant?, rig?, include_hidden?)` (returns `mode`, `face_mode`, `light_mode`, `skipped_hidden_parts`).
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

## v0.4.30 motion, dynamic shadows & anti-clipping workflows

- **12-Principles secondary dynamics & hierarchical overlap (`motion-fx`)**:
  - `dezirobroso motion-fx -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-preset snappy|bouncy|heavy|anticipated|hair_soft] [-f F] [-zeta F] [-r F] [-delay F] [-gain F] [-fps F] [-anims a,b] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_apply_motion_fx(project, revision?, rig?, preset?, f?, zeta?, r?, overlap_delay_sec?, overlap_gain?, fps?, animations?, out_rig?, commit?)` (`preset` defaults to `hair_soft`, `overlap_gain` defaults to `1.12`, `commit` defaults to `true`).
- **2.5D head-turn coupled grid synthesis (`head-turn`)**:
  - `dezirobroso head-turn -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-max-yaw F] [-max-pitch F] [-max-roll F] [-cols N] [-rows N] [-include-roll] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]` (automatically refreshes `rest_v1` via `BindInochiRig`).
  - MCP: `workbench_synthesize_head_turn(project, revision?, rig?, max_yaw_deg?, max_pitch_deg?, max_roll_deg?, perspective_dist?, grid_cols?, grid_rows?, include_roll?, param_name_2d?, zsort_param_name?, role_overrides?, reference_poses?, out_rig?, commit?)` (defaults: `35`/`25`/`15`, `perspective_dist=6`, `3×3`, `param_name_2d="Head::YawPitch"`, `zsort_param_name="Head::Yaw"`).
- **Dynamic anime cast shadows (`cast-shadow`)**:
  - `dezirobroso cast-shadow -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-auto=true] [-blur N] [-opacity F] [-light-x F -light-y F] [-preview OUT.png] [-out-rig FILE.json] [-apply]`
  - Emits stock Inochi2D v0.8.7 `Multiply` + receiver `Mask` shadow parts (`hair_front`/`hair_side` → `face`, `head` → `neck`, `neck` → `torso`) with optional `Light::X`/`Light::Y` shift bindings.
  - MCP: `workbench_compile_cast_shadows(project, revision?, rig?, auto?, rules?, blur_radius_px?, opacity?, light_x?, light_y?, preview?, out_rig?, commit?)` (defaults: `auto=true`, `preview=true`, `commit=true`).
- **Acoustic prosody-to-performance choreographer (`prosody`)**:
  - `dezirobroso prosody -wav IN.wav -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-anim NAME] [-mode auto|speech|music] [-fps F] [-expressiveness F] [-seed N] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_choreograph_prosody(project, wav, revision?, rig?, animation_name?, mode?, fps?, expressiveness?, seed?, out_rig?, commit?)` (defaults: `mode="auto"`, `fps=30`, `expressiveness=1.0`, `seed=1`, `commit=true`).
- **Cross-character 2D motion retargeting (`retarget`)**:
  - `dezirobroso retarget [-list-presets] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] (-preset NAME | -ir FILE.json) [-out-rig FILE.json] [-apply]]`
  - Built-in normalized presets: `idle_breath`, `wave_hello`, `heart_hands`, `happy_jump`, `shy_fidget`, `nod_agree`, `startled`, `walk_cycle`.
  - MCP: `workbench_retarget_motion(project?, list_presets?, revision?, rig?, preset?, ir?, ir_path?, sample_fps?, enforce_foot_locks?, out_rig?, commit?)` (defaults: `sample_fps=30`, `enforce_foot_locks=true`, `commit=true`).
- **2D hair/sleeve collision audit & pendulum amplitude clamp (`collision-check`)**:
  - `dezirobroso collision-check -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-clamp] [-radius F] [-swing-deg F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_audit_collisions(project, revision?, rig?, clamp?, particle_radius_px?, default_swing_deg?, role_overrides?, out_rig?, commit?)` (defaults: `clamp=false`, `particle_radius_px=4.0`, `default_swing_deg=45.0`, `commit` defaults to `clamp` when omitted).

## v0.4.31 multi-view turnaround, `DZI6` post-FX & auto-repair workflows

- **Multi-view turnaround rig compiler (`turnaround-compile`)**:
  - `dezirobroso turnaround-compile -front DIR_OR_PLAN [-front-rev ID] [-side DIR_OR_PLAN] [-side-rev ID] [-front-rig FILE.json] [-side-rig FILE.json] [-handoff-yaw F] [-spread F] [-mirror-left=true] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-out-inp FILE.inp] [-apply]`
  - Compiles `FrontRig`, `SideRightRig`, and optional mirrored `SideLeftRig` (`scale_x = -1`) `Composite` groups with staggered discrete cutovers on `Turnaround::Yaw` (emitted as `Nearest` on stock Inochi2D v0.8.7 `.inp` parameter bindings, never `Stepped`), shared continuous parameter bus, and ghosting audit.
  - MCP: `workbench_compile_turnaround(front_project, front_revision?, side_project?, side_revision?, front_rig?, side_rig?, handoff_yaw_deg?, stagger_spread_deg?, mirror_right_for_left?, align_at_handoff?, arap_relax?, yaw_param_name?, role_overrides?, out_rig?, out_inp?, write_inp?, commit?)` (defaults: `handoff_yaw_deg=45`, `stagger_spread_deg=6`, `mirror_right_for_left=true`, `align_at_handoff=true`, `arap_relax=true`, `yaw_param_name="Turnaround::Yaw"`, `write_inp=false`, `commit=false`).
- **Side-view anatomical projection guide (`side-guide`)**:
  - `dezirobroso side-guide -project DIR_OR_PLAN [-rev ID] [-facing right|left] [-roles LAYER=ROLE,...] [-out-png FILE.png] [-out-json FILE.json]`
  - MCP: `workbench_generate_side_guide(project, revision?, facing?, role_overrides?, out_png?, out_json?)` (`facing`: `"right"|"left"`).
- **Isomorphic correspondent mesh & view morph (`correspondent-mesh`)**:
  - `dezirobroso correspondent-mesh -src DIR_OR_PLAN [-src-rev ID] -dst DIR_OR_PLAN [-dst-rev ID] -src-part ID -dst-part ID [-morph-t F] [-width N] [-height N] [-cage-samples N] [-out-json FILE.json] [-out-preview FILE.png]`
  - MCP: `workbench_build_correspondent_mesh(src_project, dst_project, src_part, dst_part, src_revision?, dst_revision?, morph_t?, width?, height?, cage_samples?, out_json?, out_preview?)` (defaults: `morph_t=0.5`, `width=256`, `height=256`, `cage_samples=48`).
- **Strain-hotspot adaptive remesher (`adaptive-remesh`)**:
  - `dezirobroso adaptive-remesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-target-ratio F] [-parts ID,...] [-repair-folds=true] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_adaptive_remesh(project, revision?, rig?, target_ratio?, min_spacing_px?, max_spacing_px?, hotspot_percentile?, parts?, repair_folds?, out_rig?, commit?)` (defaults: `target_ratio=0.65`, `hotspot_percentile=0.75`, `repair_folds=true`, `commit=true`).
- **Unified rig sweep & auto-repair orchestrator (`rig-doctor`)**:
  - `dezirobroso rig-doctor -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-fix=true] [-heal-arap=true] [-clamp-collisions=true] [-bleed] [-bleed-margin N] [-fix-ghosting=true] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_rig_doctor(project, revision?, rig?, fix?, heal_arap?, clamp_collisions?, synthesize_bleed?, bleed_margin_px?, fix_ghosting?, max_stretch?, min_area_ratio?, out_rig?, commit?)` (defaults: `fix=true`, `heal_arap=true`, `clamp_collisions=true`, `synthesize_bleed=false`, `bleed_margin_px=8`, `fix_ghosting=true`, `max_stretch=2.2`, `min_area_ratio=0.05`, `commit=true`).
- **`DZI6` zero-conflict post-FX & dynamic `zSort` renderer (`render-postfx`)**:
  - `dezirobroso render-postfx -model IN.inp -out OUT.png [-width N] [-height N] [-rim-strength F] [-rim-width F] [-light-x F] [-light-y F] [-rim-color #RRGGBB] [-bloom-strength F] [-bloom-threshold F] [-bloom-radius F] [-fxaa F] [-zsort UUID=VAL,...]`
  - Coordinates via `inochi.SyncLightState` with `DisplayLightController` tint hints, `castshadow` Multiply+Mask shadows, and `DZI6` outer-silhouette-only Rim Light / high-threshold Bloom / opt-in premultiplied-alpha FXAA (zero shader conflict, never darkens face skin).
  - MCP: `workbench_render_dzi6_postfx(artifact, width?, height?, zoom?, fit?, rim_strength?, rim_width_px?, light_x?, light_y?, rim_color?, bloom_strength?, bloom_threshold?, bloom_radius_px?, fxaa_strength?, zsort_overrides?, out_png?)` (defaults: `width=512`, `height=512`, `zoom=1.0`, `fit=true`, `rim_strength=0`, `rim_width_px=2.0`, `light_x=0.7071`, `light_y=-0.7071`, `rim_color="#FFF5E6"`, `bloom_strength=0`, `bloom_threshold=0.92`, `bloom_radius_px=4.0`, `fxaa_strength=0`).

## v0.4.35 hair/cloth ribbon mesh, physics presets, wind-tunnel & fold shading

Recommended pipeline: `ribbon-mesh` → `physics-preset` → `fold-shading` → `wind-tunnel` → `rig-doctor` → export `.inp`.

- **Flow-aligned ribbon mesh generator (`ribbon-mesh`)**:
  - `dezirobroso ribbon-mesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-segments N] [-cols N] [-tip-bias F] [-root auto|top|bottom|left|right|anchor] [-skeleton] [-bones N] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`
  - Generates flow-aligned quad-strip meshes along hair, ribbon, cloth, skirt, sleeve, or tail parts, resamples existing parameter deformations, and optionally attaches spine bones and smooth skin weights.
  - MCP: `workbench_generate_ribbon_mesh(project, revision?, rig?, parts?, spine_segments?, cross_cols?, tip_density_bias?, root_mode?, attach_skeleton?, bone_count?, role_overrides?, out_rig?, commit?)` (defaults: `spine_segments=8`, `cross_cols=3`, `tip_density_bias=1.5`, `root_mode="auto"`, `attach_skeleton=false`, `bone_count=4`, `commit=true`).
- **Semantic material physics presets (`physics-preset`)**:
  - `dezirobroso physics-preset [-list] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] -preset fine_hair|long_hair|heavy_braid|silk_ribbon|pleated_skirt|heavy_cloak|fluffy_tail [-parts ID,...] [-stages N] [-detune F] [-disable-detune] [-gravity-scale F] [-frequency-scale F] [-damping-scale F] [-gain-scale F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]]`
  - Lists built-in semantic material physics presets or applies a multi-stage S-curve pendulum cascade with automatic bilateral L/R frequency detuning and pinned-root sway deformations.
  - MCP: `workbench_apply_physics_preset(project?, list_only?, revision?, rig?, preset?, parts?, stage_count?, detune_ratio?, disable_detune?, gravity_scale?, frequency_scale?, damping_scale?, gain_scale?, role_overrides?, out_rig?, commit?)` (defaults: `list_only=false`, `commit=true`).
- **Virtual wind-tunnel impulse validation (`wind-tunnel`)**:
  - `dezirobroso wind-tunnel -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-impulse head_flick_stop|jump_land|gust_pulse|steady_breeze] [-duration F] [-fps F] [-amplitude F] [-preset NAME] [-roles LAYER=ROLE,...] [-out-sheet FILE.png] [-out-json FILE.json]`
  - Runs a pure-Go impulse simulation against pendulums and XPBD hair/cloth chains, reporting settling/rebound/drift/penetration metrics, findings, contact sheet PNG, and JSON report.
  - MCP: `workbench_run_wind_tunnel(project, revision?, rig?, impulse?, duration_sec?, fps?, amplitude?, preset?, parts?, role_overrides?, out_sheet?, out_json?)` (default `impulse="gust_pulse"`).
- **Curvature-driven fold shading compiler (`fold-shading`)**:
  - `dezirobroso fold-shading -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-shadow-map PART=SHADOW,...] [-highlight-map PART=HL,...] [-shadow-base F] [-shadow-max F] [-highlight-blend Screen|AddGlow] [-slide-gain F] [-max-slide F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`
  - Analyzes mesh keyform curvature, auto-pairs companion shadow/highlight layers, and compiles stock Inochi2D v0.8.7 `Multiply`/`Screen`/`AddGlow` styles, `Mask` links, and `Linear` opacity/slide channels.
  - MCP: `workbench_compile_fold_shading(project, revision?, rig?, parts?, shadow_map?, highlight_map?, shadow_base_opacity?, shadow_max_opacity?, highlight_blend_mode?, highlight_slide_gain?, max_slide_px?, role_overrides?, out_rig?, commit?)` (defaults: `shadow_base_opacity=0.05`, `shadow_max_opacity=0.65`, `highlight_blend_mode="Screen"`, `highlight_slide_gain=0.5`, `max_slide_px=18.0`, `commit=true`).

## v0.4.40 commercial S+ rig upgrade tools

S+ commercial upgrade checklist: `tier-audit` → `joint-cap` → `hand-rig` → `vbridger-mouth` → `jelly-eye` → `outfit-packer` → `ribbon-mesh` / `physics-preset` / `fold-shading` / `wind-tunnel` → `rig-doctor` → export `.inp`.

- **Articulated hand rig builder (`hand-rig`)**:
  - `dezirobroso hand-rig -project DIR_OR_PLAN [-side left|right|both] [-flip] [-socket-z F] [-max-curl F] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_build_hand_rig`
- **VBridger mouth mesh compiler (`vbridger-mouth`)**:
  - `dezirobroso vbridger-mouth -project DIR_OR_PLAN [-cols N] [-rows N] [-max-open F] [-vbridger=true] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_compile_vbridger_mouth`
- **Jelly eye wave & jiggle compiler (`jelly-eye`)**:
  - `dezirobroso jelly-eye -project DIR_OR_PLAN [-wave-lag F] [-jelly-freq F] [-jelly-damping F] [-detune F] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_compile_jelly_eye`
- **Joint capsule splitter (`joint-cap`)**:
  - `dezirobroso joint-cap (-in PART.png | -project DIR_OR_PLAN -part ID) [-kind elbow|knee|wrist|shoulder|finger] [-cx F] [-cy F] [-radius F] [-overlap F] [-bleed] [-crease=true] -out-dir DIR`
  - MCP: `workbench_split_joint_capsule`
- **Multi-outfit packer & hash deduplicator (`outfit-packer`)**:
  - `dezirobroso outfit-packer (-outfits NAME=DIR_OR_PLAN,... | -inp FILE.inp [-compact-atlas -out-inp OUT.inp [-atlas-size N] [-atlas-pad N]] | -merge-inps NAME=A.inp,NAME2=B.inp -out-inp MERGED.inp) [-switch-param NAME] [-dedup-hash=true] [-out-json FILE.json]`
  - MCP: `workbench_pack_outfits`
- **Commercial S+ tier auditor (`tier-audit`)**:
  - `dezirobroso tier-audit (-inp FILE.inp | -project DIR_OR_PLAN) [-out-json FILE.json] [-out-md FILE.md]`
  - MCP: `workbench_audit_commercial_tier`

## v0.4.45 consolidated MCP surface, parity/stress gates, mirroring, corner synthesis & inpainting

- **Split parity checker (`split-parity`)**:
  - `dezirobroso split-parity -before BEFORE.inp -after AFTER.inp [-before-png A.png -after-png B.png] [-out-json FILE.json]`
  - Also available inline via `dezirobroso rig-audit -parity-before FILE.inp MODEL.inp`.
- **Multi-axis extreme combo stress test (`combo-stress`)**:
  - `dezirobroso combo-stress -model IN.inp [-max-combos N] [-min-area F] [-max-disp F] [-out-json FILE.json] [-out-timeline FILE.json]`
  - Also available inline via `dezirobroso rig-audit -combo-stress MODEL.inp`.
- **Bilateral rig symmetry mirror (`rig-mirror`)**:
  - `dezirobroso rig-mirror -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-dir left_to_right|right_to_left] [-detune F] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_rig_mirror`
- **2D parameter corner synthesizer (`corner-synth`)**:
  - `dezirobroso corner-synth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-params P1,P2] [-damping F] [-preserve-existing] [-out-rig FILE.json] [-apply]`
  - MCP: `workbench_corner_synth`
- **Occluded part region inpainter (`part-inpaint`)**:
  - `dezirobroso part-inpaint (-in BASE.png [-occluder MASK.png] | -project DIR_OR_PLAN [-rev ID] -part ID [-occluder-part ID]) [-expand N] [-no-exclude-dark] -out FILE.png [-out-overlay FILE.png]`
  - MCP: `workbench_part_inpaint`
- **Consolidated MCP entry points & profiles** (`--profile all`: 40 / `--profile live2d`: 37 / `--profile pixel`: 10; all 73 legacy names kept via `legacyHandlers`):
  - `workbench_audit_rig` (unified rig/tier/collision/transition/capture/split-parity/combo-stress/structural audits)
  - `workbench_test_motion` (`mode="sweep"|"wind_tunnel"|"review_frames"`)
  - `workbench_compile_rig_part` (`part_type="hand"|"vbridger_mouth"|"jelly_eye"|"joint_capsule"|"grip_kit"|"prop_ik"|"leg_ik"`; legacy aliases: `workbench_build_grip_kit`, `workbench_solve_prop_ik`, `workbench_solve_leg_ik`)
  - `workbench_mesh_tool` (`mode="ribbon"|"adaptive"|"arap"|"bleed"|"correspondent"`)
  - `workbench_compile_shading` (`mode="normal_map"|"cast_shadow"|"fold_shading"`)
  - `workbench_rig_mirror`, `workbench_corner_synth`, `workbench_part_inpaint`
  - `workbench_ora` (`action="inspect"|"split"`), `workbench_painting_replay` (`action="timeline"|"frame"|"export"|"soundtrack"`), `workbench_pixel_studio` (`action="import"|"edit"|"replace_frame"|"animation"|"export"|"compare"|"review"|"compile"`), `workbench_pet_package` (`action="import_pet"|"edit_pet_rig"|"prepare_live_cloth"|"stroke_vfx"`)
- **12 `rigreview` structural rules**: `runtime_compat_stepped`, `runtime_compat_transform_name`, `runtime_compat_zero_opacity`, `mouth_double_layer`, `prop_swap_incomplete`, `crouch_foot_lift`, `crouch_shoe_squash`, `leg_bow_rotation`, `skirt_updraft_thigh_exposure`, `unmasked_undershadow`, `sleeve_wind_clip`, `hair_root_detachment`.
- **Grip & closed-chain IK tools** (capability flags `grip_kit`, `prop_ik`, `leg_ik`):
  - `grip-kit`: `dezirobroso grip-kit -inp IN.inp [-side left|right|both] [-param NAME] [-prop NODE] [-fix-opacity=true] [-lift-zsort=true] [-fix-squash=true] [-out-inp OUT.inp] [-out-json FILE.json]`
  - `prop-ik`: `dezirobroso prop-ik -inp IN.inp -prop NODE [-mode dual_arm|one_hand] [-preset gamepad_play|sword_flourish|mic_sway|cup_sip|two_hand_slash] [-traj FILE.json] [-grip-l X,Y] [-grip-r X,Y] [-amp F] [-param NAME] [-out-inp OUT.inp] [-out-json FILE.json]`
  - `leg-ik`: `dezirobroso leg-ik -inp IN.inp [-mode crouch|jump|both] [-crouch-param NAME] [-jump-param NAME] [-drop F] [-jump-height F] [-max-bow F] [-shadow-node NODE] [-out-inp OUT.inp] [-out-json FILE.json]`

## OpenRaster

Inspect with `ora-layers input.ora`. Use the returned layer ID with `ora-split -layer ID -rect L,T,R,B -out separated.ora input.ora`, or supply `-mask` or `-polygon` for an irregular selection. Read back the layer stack and check the composed pixels. The desktop workbench can open the new ORA directly.

## Painting replay

Workspace `init`, `commit`, and `restore` automatically record painting history under `timeline/history.jsonl`. Omit `-duration` to let the composer derive the length from the artwork (every stroke keeps a readable window and no stage runs more than `-max-concurrency` strokes in flight, default 1.8); pass `-duration` only to pin a fixed runtime. Generate an editable timeline JSON (and optional stage cue sheet) with `painting-timeline generate -mode composed|history|revision [-duration 15s] [-max-concurrency 1.8] [-guides=true] [-layer ID1,ID2] [-explode 8s -explode-style isometric|horizontal|cascade -explode-reassemble=true] [-cues-out cues.json] -out timeline.json PROJECT`, or inspect raw/compiled history via `painting-timeline history [-raw] [-from r001 -to r005] [-explode 8s] PROJECT`.

Render a single scrub frame with `painting-replay -progress 0.5 [-timeline timeline.json] [-resolution 1080p] -out frame.png PROJECT` (or `-at 4s`; verify `-progress 1.0` matches `export -format png`), and export an H.264 MP4 video (requires FFmpeg on `PATH`) with `painting-replay [-mode composed | -timeline timeline.json] [-explode 8s -explode-style isometric] [-duration 15s] [-fps 30] [-resolution native|720p|1080p|4k|WxH] [-scale 2] [-matte '#fffcf3'] -out replay.mp4 PROJECT`.

In MCP, use `workbench_replay_timeline` (supports `mode="composed"|"revision"|"history"`, `raw_history=True` for raw history logs, `phase_durations`, `phase_merges`, `auto_compress`, `max_concurrency`, and `include_cues`), `workbench_replay_frame`, `workbench_replay_export` (supports optional `music`, `music_gain`, and an appended Inochi2D motion preview via `motion`, `motion_take`, `motion_duration`, `motion_loop`, `motion_canvas`, `motion_physics`, `motion_blend`), and `workbench_soundtrack` (`action="synth"` or `"mux"`). All replay tools accept optional `cursor`, `cursor_style`, `cursor_scale`, `cursor_trail`, `include_variants`, `explode`, `explode_style`, `explode_max_layers`, `explode_reassemble`, and `explode_frames`.

## 2D 骨骼与闭链 IK 工作流（v0.4.47–v0.4.65）

涉及手部握持、单/双手道具、蹲下屈膝与跳跃动画时，优先调用纯 Go 骨骼与闭链 IK 烘焙工具，而非手凑纯 Live2D 网格形变或 FK：

```powershell
# 0a. 握持手 3D 固定骨长 FK + SDF 形态与手性参照（Option A，勿直接充当最终精绘贴图）
dezirobroso hand-synth -preset gamepad_play -out-dir out-hand3d -out-board board.png

# 0b. 将 1:1 尺度标定后精绘的握持原画自动切分为 PropRig 透明三明治图层（Option B）
dezirobroso grip-kit -slice-painted gamepad.png -slice-mode gamepad_back -slice-out-dir prop-kits/gamepad -slice-board slice_gamepad_verify.png

# 0c. v0.4.60 自动多骨骼柔性权重场（含热力图）与全身联合 IK 求解/全骨骼 TRS 烘焙
dezirobroso mesh-opt -mode auto-weights -skel skel.json -max-influences 4 -smooth-iters 3 -bone torso -heatmap hm.png -out-json aw.json
dezirobroso fullbody-ik -skel skel.json -crouch-reach 30,50 -fps 30 -out-json fb.json -out-clip fb_clip.json
dezirobroso grip-kit -slice-painted mic.png -slice-mode mic_front -slice-out-dir prop-kits/mic -slice-board slice_mic_verify.png
dezirobroso grip-kit -slice-painted sword.png -slice-mode sword_thumb_front -slice-out-dir prop-kits/sword -slice-board slice_sword_verify.png

# 1. 修复手部三明治卡槽（base opacity=1.0、停用指尖 2D 压扁、抬升 Wrist zSort）
dezirobroso grip-kit -inp model.inp -side both -fix-opacity=true -lift-zsort=true -fix-squash=true -out-inp model-grip.inp

# 2. 双手道具闭链 2-Bone IK（道具为主控节点，左右握把锚点相对于道具静止位置）
dezirobroso prop-ik -inp model-grip.inp -prop prop_gamepad_back_body -mode dual_arm -preset gamepad_play -grip-l -98,14 -grip-r 98,14 -amp 0.85 -out-inp model-propik.inp

# 3. 单手挂载道具正向 + 2-Bone IK（挂于 HandSocket_L/R 下，自动识别左右臂且不重复写道具位移）
dezirobroso prop-ik -inp model-propik.inp -prop prop_sword_only -mode one_hand -preset sword_flourish -param SwordIK -out-inp model-swordik.inp

# 4. 解耦双脚钉地 2.5D 下蹲（BodyCrouch）与四阶段抛物线跳跃（BodyJump），联动地面阴影
dezirobroso leg-ik -inp model-swordik.inp -mode both -drop 120 -jump-height 160 -max-bow 0.06 -shadow-node ground_shadow -out-inp model-final.inp
```

MCP 统一入口为 `workbench_compile_rig_part(part_type="grip_kit"|"prop_ik"|"leg_ik", ...)`（传 `slice_painted` / `slice_mode` / `slice_out_dir` / `slice_board` 可直接调用独立三明治拆层器；保留旧别名 `workbench_build_grip_kit`、`workbench_solve_prop_ik`、`workbench_solve_leg_ik`）。

## 上游矢量自动拆层（单一真相源，推荐）

原始矢量工程是 `.inp`、`.dzpet` 桌宠、分层绘画展示和动态视频的唯一真相源。所有拆层与补肉应优先在矢量工程侧完成（100% 保留可编辑矢量 `Marks` 与 `Shapes`，零 `Mark.Image`），再单向导出至下游目标：

```powershell
# 1. 自动识别腿/单件臂/头发/刘海/裙摆生成纯矢量拆层计划并预览
dezirobroso vector-split -project PROJECT -auto -dry-run
# 确认无误后原子提交
dezirobroso vector-split -project PROJECT -auto -commit

# 2. 按模式精细拆层（capsule / strips / cutline / polygons / components / underpaint）
dezirobroso vector-split -project PROJECT -layer LAYER_ID -mode strips -count 4 -direction vertical -clip-mode mask -commit
dezirobroso vector-split -project PROJECT -layer neck -mode underpaint -occluder face-base -commit

# 3. joint-cap / part-inpaint 默认 -vector-mode auto，矢量层直接提交纯矢量结果
dezirobroso joint-cap -project PROJECT -part LAYER_ID -kind knee -commit [-keep-source-visible] [-group ID]
dezirobroso part-inpaint -project PROJECT -part LAYER_ID [-occluder-part OCC] -commit [-replace-source] [-group ID]

# 4. 位图/ORA 拆层与外部纯位图 .inp 反向导入（禁止对原生矢量工程反向灌回位图）
dezirobroso grip-kit -slice-painted art.png -slice-mode gamepad_back -project PROJECT -commit [-prefix PFX] [-anchor-part ID | -canvas-rect X,Y,W,H] [-group ID] [-alternate=true]
dezirobroso ora-split -layer 1 -rect 10,10,120,120 -name split_part -project PROJECT -commit [-group ID] -out split.ora input.ora
dezirobroso sync-from-inp -inp external.inp -project RASTER_PROJECT [-mode merge|overwrite|replace_all] [-dry-run]
```

MCP 对应入口：
- `workbench_compile_rig_part(part_type="vector_split", project=..., auto_plan=true | layer_id=... + split_mode=..., commit=true)`（旧别名 `workbench_vector_split`）。
- `workbench_compile_rig_part(part_type="joint_capsule", project=..., vector_mode="auto", commit=true, ...)`。
- `workbench_part_inpaint(project=..., part_id=..., vector_mode="auto", commit=true, ...)`。
- `workbench_sync_inochi_texture(direction="to_project", ...)`（仅用于外部第三方 `.inp` 或纯位图工程）。
