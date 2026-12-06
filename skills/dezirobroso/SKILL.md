---
name: dezirobroso
description: Use the Dezirobroso workbench CLI or MCP for layered drawing, reference studies, OpenRaster editing, pixel animation, and Inochi2D VTuber model production, mesh diagnostics and capture verification.
---

# Dezirobroso

Use the installed CLI or connected Dezirobroso MCP server. Start with `dezirobroso capabilities` or `workbench_capabilities` to check the available operations, including format and input limits. Read [workflow examples](references/workflows.md) for the matching task.

## Drawing and reference studies

- Inspect the project and revision before planning an edit. Check bounds, visibility and layer order. Use picking to identify the actual source shapes or marks at a point.
- For a reference study, establish scale and registration first. Build composition and structure, then editable linework, base colors and detail passes. Inspect linework at the target resolution before painting. Separate diagnostics for missing structure, stroke character and palette. Use the reference for observation and comparison. Keep its pixels outside the authored composite.
- Give layers a drawing or animation purpose. Keep occluded pieces and their attachment regions editable if the task requires motion. For pixel art, keep the grid and palette stable and group pixels by the parts that move or need independent edits.
- Preview changes against the working revision. Inspect the affected area and its surroundings at working scale. Commit a preview only after it passes the user's quality criteria. Keep source projects and earlier revisions available for comparison.
- Export to a new path and open the result or read it back. For layered files, check order, dimensions and transparency. For animations, check timing, looping, crop and pixel edges.

## Inochi2D livestream rigs

For head turns, unstable tracking or a release review, read [the rig and capture guide](references/inochi-review.md). Use `workbench_audit_inochi_rig` on the exported INP, then `workbench_check_inochi_capture` when a recording receipt exists. Report the tested range, skipped checks and remaining visual uncertainty.

Use Inochi2D for Dezirobroso VTuber requests, including requests phrased as “L2D” or “虚拟主播”. Build from the approved layered art, bind meshes and parameters in the Inochi2D model, and deliver the self-contained `.inp`. Use Inochi Creator for rig editing and Inochi Session for tracking and broadcast playback. State which runtime and tracking input were actually tested.

- Mark attachment points and hidden overlap while drawing the linework and base colors. Keep each connected hair root and visible lock on the same motion chain. Test seams between independently moving pieces with their full planned range of motion.
- Capture the model from the actual runtime on a transparent background at a fixed resolution and crop. Include the neutral pose, both turns, a blink, speech, garment motion, and the return to neutral. Sample combined motions and transitions as well as held poses.
- Compare the neutral face to the drawing at native pixel scale for light fringes along the eyes and lips. Check both an intermediate blink and a closed-eye pose, including while turning, for residual iris or lash pixels where the lids meet the hair.
- For a standing rig driven by head tracking, test both head turns in the full-body framing. Compare the collar and bodice against the previous accepted pose and track the skirt separately from the visible legs and feet. Turn off the independent breeze and record a body movement followed by a hold to check skirt follow-through, settling, and a stable waist attachment.
- Pass those frames in playback order to `workbench_review_motion`. Select the joints and seams under review with `regions`, and use `attachments` to track distinctive patches on both sides of a connection. Inspect the marked evidence and replay frames with intermittent flags or uncertain matches before accepting the rig.

### 像素角色的动作复核

从站姿建立参照。手掌、袖口和上臂饰边分层，补齐遮挡下的布料和头发。对输出的 Aseprite 再执行 `pixel-review -rule RULE.json INPUT`。手腕使用 contact 规则验证交叠及最少可见像素，固定肩形使用 contour 规则比较最终画面，对允许旋转的色块使用 area。身体平移时指定稳定的 anchor 层。记录异常原稿帧号并复看相邻过渡，检查两侧与最极端姿势。完整字段和示例见发行版 README 的「像素动作体检」。
