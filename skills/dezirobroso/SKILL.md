---
name: dezirobroso
description: Use the Dezirobroso workbench CLI or MCP to create and revise layered drawings, diagnose a reference study, edit OpenRaster layers, or assemble and export pixel animation. Use when the task calls for editable Dezirobroso artwork, reference review, or a supported animation export.
---

# Dezirobroso

Use the installed CLI or connected Dezirobroso MCP server. Start with `dezirobroso capabilities` or `workbench_capabilities` to check the available operations, including format and input limits. Read [workflow examples](references/workflows.md) for the matching task.

## Drawing and reference studies

- Inspect the project and revision before planning an edit. Check bounds, visibility and layer order. Use picking to identify the actual source shapes or marks at a point.
- For a reference study, establish scale and registration first. Build composition and structure, then editable linework, base colors and detail passes. Inspect linework at the target resolution before painting. Separate diagnostics for missing structure, stroke character and palette. Use the reference for observation and comparison. Keep its pixels outside the authored composite.
- Give layers a drawing or animation purpose. Keep occluded pieces and their attachment regions editable if the task requires motion. For pixel art, keep the grid and palette stable and group pixels by the parts that move or need independent edits.
- Preview changes against the working revision. Inspect the affected area and its surroundings at working scale. Commit a preview only after it passes the user's quality criteria. Keep source projects and earlier revisions available for comparison.
- Export to a new path and open the result or read it back. For layered files, check order, dimensions and transparency. For animations, check timing, looping, crop and pixel edges.
