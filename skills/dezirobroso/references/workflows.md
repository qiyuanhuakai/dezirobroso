# Workbench workflows

## Locate the tool

On Windows the installer defaults to `%LOCALAPPDATA%\Programs\Dezirobroso`. Use the full path to `dezirobroso.exe` or open **Dezirobroso CLI** from the Start menu. The installation guide explains MCP setup and gives the source location for CLI builds.

## Editable drawing

Use `init -plan source-plan.json PROJECT` to initialize a directory project. Inspect it using `inspect PROJECT` and `pick -at X,Y PROJECT`. Run occlusion-aware reference audits via `ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT` to rank per-layer visible ΔE/IoU, detect occluded color leaks, banded gradients, jagged contours, and interior holes, render a 4-panel diagnostic board (`ref-audit-board.png`), and optionally emit an occlusion-safe `plan -request` calibration file. For pose/expression swap layers, assign `variant_group`/`variant_name` via `add_layer` or `set_layer_variant`, export specific combinations with `export -variant GROUP=NAME`, and verify cross-variant consistency (socket IoU, base color/luminance, solidity blob detection, interior detail, and contour travel) with `variant (list|sheet|audit) [-out DIR] PROJECT`. A revision-aware change uses `plan -request request.json PROJECT`, then `preview -request request.json -out CANDIDATE_DIR PROJECT`. After review, use `commit -proposal CANDIDATE_DIR/proposal.json PROJECT`. Inspect the proposed path reported by the preview.

In MCP the corresponding tools include `workbench_inspect`, `workbench_pick`, `workbench_plan_edit`, `workbench_preview_edit` and `workbench_commit`. For reference studies, use `workbench_align_reference` when registration is needed, then choose from `workbench_diagnose_reference`, `workbench_diagnose_line_region` and `workbench_diagnose_style_region`. Review the tool schema to supply the intended image, alignment and patch bounds.

## Layer variants & variant audit

Assign `variant_group` and `variant_name` on swap layers (e.g., `left-hand`: `default`, `wave`, `fist`) via `add_layer` or `set_layer_variant`. Export specific variant combinations with `export -format png|svg|ora -variant GROUP=NAME,... -out FILE PROJECT` (SVG exports include `data-variant-group` and `data-variant-name` attributes).

Inspect and audit variants before rigging:

- `dezirobroso variant list [-rev ID] PROJECT` — list all variant groups and member layers.
- `dezirobroso variant sheet [-rev ID] [-group GROUP] [-scale N] -out sheet.png PROJECT` — render a side-by-side variant contact sheet.
- `dezirobroso variant audit [-rev ID] [-group GROUP] [-out DIR] PROJECT` — audit every non-default variant against `default` for socket IoU/shift, width/area ratio, lineart-excluded base RGB & luminance delta, convex-hull `solidity` (blob detector), `interior_detail`, and `contour_dist_p90_px`, writing `variant-audit.json` and 4-column `variant-audit-board.png`.

## OpenRaster

Inspect with `ora-layers input.ora`. Use the returned layer ID with `ora-split -layer ID -rect L,T,R,B -out separated.ora input.ora`, or supply `-mask` or `-polygon` for an irregular selection. Read back the layer stack and check the composed pixels. The desktop workbench can open the new ORA directly.

## Painting replay

Workspace `init`, `commit`, and `restore` automatically record painting history under `timeline/history.jsonl`. Generate an editable timeline JSON (and optional stage cue sheet) with `painting-timeline generate -mode composed|history|revision [-duration 15s] [-guides=true] [-layer ID1,ID2] [-explode 8s -explode-style isometric|horizontal|cascade -explode-reassemble=true] [-cues-out cues.json] -out timeline.json PROJECT`, or inspect raw/compiled history via `painting-timeline history [-raw] [-from r001 -to r005] [-explode 8s] PROJECT`.

Render a single scrub frame with `painting-replay -progress 0.5 [-timeline timeline.json] [-resolution 1080p] -out frame.png PROJECT` (or `-at 4s`; verify `-progress 1.0` matches `export -format png`), and export an H.264 MP4 video (requires FFmpeg on `PATH`) with `painting-replay [-mode composed | -timeline timeline.json] [-explode 8s -explode-style isometric] [-duration 15s] [-fps 30] [-resolution native|720p|1080p|4k|WxH] [-scale 2] [-matte '#fffcf3'] -out replay.mp4 PROJECT`.

In MCP, use `workbench_replay_timeline`, `workbench_replay_history`, `workbench_replay_frame`, and `workbench_replay_export` (all accept optional `explode`, `explode_style`, `explode_reassemble`, and `explode_frames`).
