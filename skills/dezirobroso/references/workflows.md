# Workbench workflows

## Locate the tool

On Windows the installer defaults to `%LOCALAPPDATA%\Programs\Dezirobroso`. Use the full path to `dezirobroso.exe` or open **Dezirobroso CLI** from the Start menu. The installation guide explains MCP setup and gives the source location for CLI builds.

## Editable drawing

Use `init -plan source-plan.json PROJECT` to initialize a directory project. Inspect it using `inspect PROJECT` and `pick -at X,Y PROJECT`. A revision-aware change uses `plan -request request.json PROJECT`, then `preview -request request.json -out CANDIDATE_DIR PROJECT`. After review, use `commit -proposal CANDIDATE_DIR/proposal.json PROJECT`. Inspect the proposed path reported by the preview.

In MCP the corresponding tools include `workbench_inspect`, `workbench_pick`, `workbench_plan_edit`, `workbench_preview_edit` and `workbench_commit`. For reference studies, use `workbench_align_reference` when registration is needed, then choose from `workbench_diagnose_reference`, `workbench_diagnose_line_region` and `workbench_diagnose_style_region`. Review the tool schema to supply the intended image, alignment and patch bounds.

## OpenRaster

Inspect with `ora-layers input.ora`. Use the returned layer ID with `ora-split -layer ID -rect L,T,R,B -out separated.ora input.ora`, or supply `-mask` or `-polygon` for an irregular selection. Read back the layer stack and check the composed pixels. The desktop workbench can open the new ORA directly.

## Pixel animation

Open an Aseprite file in the workbench or inspect and export via CLI. CLI frame indices start at 1 with inclusive ranges.

```text
dezirobroso pixel-animation -format aseprite -all-frames -out animation.aseprite source.aseprite
dezirobroso pixel-animation -format mp4 -frames 1:8 -out clip.mp4 source.aseprite
```

Use `pixel-sequence` to assemble segments from a recipe and `pixel-frame-diff` to inspect intentional changes. Use FFmpeg on PATH for MP4. Preserve the editable Aseprite file or source frame projects as the source of the video.
