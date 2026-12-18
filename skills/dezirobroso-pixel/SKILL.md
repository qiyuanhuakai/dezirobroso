---
name: dezirobroso-pixel
description: 用 Dezirobroso 绘制或分层像素画，编辑 Aseprite、逐帧角色动作与分镜，检查动作连续性，导出精灵图或像素动画视频。
---

# 像素画与逐帧动画

用 `dezirobroso capabilities` 或 `workbench_capabilities` 确认格式与帧数限制。Windows 可从开始菜单打开 Dezirobroso CLI。

## 原稿与动作

- 先确认原生网格、调色板和像素边界。参考图有光晕或放大插值时，在轮廓、眼睛和花饰处核对格点。只拆分需要独立编辑、移动或改变遮挡的部分。
- 用 `workbench_import_pixel`（`kind="frame"` 配合 `frame` 取出待改帧，或 `kind="grid"|"png"|"ora"|"reference"` 导入原稿/参考）建立或导入像素工程；用 `workbench_edit_pixel`（`action="paint"` 涂改格点，`action="split_layer"` 拆分选区到新图层）预览改动并检查合成结果，改完帧后可用 `workbench_replace_pixel_frame` 写回动画副本。手掌、袖口分开时补齐遮挡下的布料和头发。
- 用 `workbench_pixel_animation`（`action="build"` 从保存的姿势工程组合时间表，`action="join"` 按段落拼接为 Aseprite）组织动作；用 `workbench_export_pixel` 导出 `aseprite`、`spritesheet`、`mp4` 或逻辑网格 `grid`，用 `workbench_compare_pixel_frames` 对比两帧变化。各姿势使用相同的网格和有序图层名，注明每帧的 `duration_ms` 和动作的循环设置。检查起势、极值、回落和循环交界。行走时核对落脚点与场景位移。
- 分镜以场景落脚点对齐。推近时检查角色和道具的相对大小，逐帧复看跨镜头的位置跳变。

## 输出与复核

```powershell
dezirobroso pixel-animation -format aseprite -all-frames -out animation.aseprite source.aseprite
dezirobroso pixel-animation -format mp4 -frames 1:8 -out clip.mp4 source.aseprite
dezirobroso pixel-review -rule wrist.json animation.aseprite
```

帧号从 1 开始，区间包含两端。MP4 需要 PATH 中有 FFmpeg。用 `pixel-sequence` 按配方拼接，用 `pixel-frame-diff` 定位变化。保留可编辑源文件，读回输出检查时长、裁切、像素边缘和循环。

按实际层名修改手腕规则 `{"mode":"contact","part":"左手","joint":"左袖","min_visible":10}`（MCP 对应 `workbench_pixel_review(source, rule)`）。固定肩形用 `contour` 对照站姿，允许变形的色块用 `area`。整体平移时用稳定的 `anchor` 图层对齐。用 `continuity` 检查道具漂移，跨分镜时设置 `include_cuts`。发现异常时命令会返回非零状态，读取 JSON 中的原稿帧号，复看左右两侧和相邻过渡帧。
