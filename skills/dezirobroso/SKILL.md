---
name: dezirobroso
description: 使用 Dezirobroso 管理绘画工程、临摹参考、诊断线稿与风格、编辑分层原稿、拆分 OpenRaster（ORA），以及生成绘画回放时间线与导出过程视频。也用于查找工作台功能和选择专项流程。
---

# 分层绘画与参考临摹

通过 `dezirobroso capabilities` 或 `workbench_capabilities` 核对当前版本的能力和输入限制。工程操作、参考诊断、绘画回放和 ORA 命令见[操作示例](references/workflows.md)。

## 从参考到可编辑原稿

1. 检查工程版本、图层顺序、可见性和边界。用拾取工具确认该位置实际由哪些笔画或形状构成。
2. 对齐原图与画布，按构图、结构、线稿、底色、细节依次推进。临摹时把参考图留在对照视图中，可用 `dezirobroso ref-audit -ref REFERENCE.png -out DIR [-propose req.json] PROJECT`（或 MCP 的 `workbench_ref_audit`）按图层可见区域审计 ΔE / IoU、排查遮挡泄露与锯齿/镂空缺陷并生成遮挡安全的调色提案，检查交付合成图是否混入参考像素。
3. 上色前按目标输出尺寸检查线稿。分别诊断缺失的结构、笔触疏密与粗细、配色和阴影。复杂区域先局部复查，再回到全图确认风格一致。
4. 按独立编辑或运动需求分层。要活动的部件需补画遮挡区，保留连接处的重叠。核对当前版本和候选预览，检查修改区域及周围接缝，再提交已通过检查的改动。
5. 保留原稿和旧版本。导出到新路径，读回图层顺序、画布尺寸、透明度，并比较合成结果。

## 绘画原语与图层合成（v0.4.0）

- **渐变与调色板令牌**：用 `Mark.gradient`（`linear`/`radial`，2–32 停靠点）绘制顺滑明暗与辉光，替代手工多层色带；在 `brief.palette` 定义主色令牌并在笔画/渐变中引用 `"$token"`，全局换色时通过 `set_palette_color` 一次同步全部关联笔画。
- **混合模式与图层样式**：笔画与图层均支持 11 种混合模式（`normal`/`multiply`/`screen`/`overlay`/`soft-light`/`hard-light`/`add`/`darken`/`lighten`/`color-dodge`/`color-burn`）；阴影层优先用 `multiply`，高光/氛围层用 `screen`/`add`/`overlay`。需要整组统一透明度、模糊或剪贴到下层轮廓时，在图层设置 `opacity_q16`、`blur_radius_px`、`clip_to_below`、`texture`（或用 `set_layer_style` 调整），导出 ORA/PSD/SVG 自动保留。
- **预裁切柔边与程序化质感**：腮红、环境反射与柔影用 `Mark.blur_radius_px`（0–128 px），模糊在裁剪与遮挡掩码之前生效，边缘紧贴轮廓不溢色；需要画纸肌理或网点阴影时用确定性 `texture`（`paper-grain`/`noise`/`halftone`）。
- **笔触、镂空与多裁剪**：描边支持 `stroke_cap`、`stroke_join`、`stroke_dash` 与最高 `128 px` 线宽；书法与丝带笔触可用扁头压感画笔 `pressure-flat.v1`（`tip_aspect`、`tip_angle`）；带孔洞轮廓用 `fill_rule: "evenodd"`，复杂交集区域用 `clips`（最多 8 个形状求交）。
- **结构与样式修订**：直接通过声明式编辑操作调整已有元素，包括 `rotate_path`、`reorder_layer`、`reorder_mark`、`set_gradient`、`set_blend_mode`、`set_blur`、`set_texture`、`set_layer_style` 和 `set_palette_color`（详细字段见[操作示例](references/workflows.md)）。

## 原生换图差分与一致性审计

1. 需要多手势、多表情或配件替换时，在同一工程内用 `add_layer` 或 `set_layer_variant` 为备选层标记 `variant_group` 与 `variant_name`（默认形态为 `default`），不要另建副本工程。导出 SVG 时自动写入 `data-variant-group` / `data-variant-name`，可用 `dezirobroso export -format png|svg|ora -variant GROUP=NAME,... -out FILE PROJECT` 导出任意差分组合。
2. 新绘差分后先用 `dezirobroso variant list PROJECT` 与 `dezirobroso variant sheet -out sheet.png PROJECT` 总览，再用 `dezirobroso variant audit -out DIR PROJECT`（或 MCP 的 `workbench_variant`）做量化审计：
   - **接口与比例**：核对腕口/颈口等衔接区的 `socket_iou`、`socket_edge_shift_px` 与活跃区宽/面积比，避免换图后粗细突变或脱节。
   - **质感与肤色**：核对剔除线稿后的纯底色差 `base_color_delta_rgb`、明度中位数与阴影面积比，确保与原画底色、赛璐珞明暗层次一致。
   - **形态真实度与过渡友好度**：检查凸包实心度 `solidity`（防范握拳等紧缩手型画成无凹凸的团块/馒头）、内部结构线密度 `interior_detail`（防范缺少指缝与折痕）以及 `contour_dist_p90_px`（控制轮廓位移幅度以便后续无缝过渡），并复核四列诊断图 `variant-audit-board.png`。

## 绘画回放

1. `init`、`commit` 与 `restore` 会自动向工程的 `timeline/history.jsonl` 追加操作记录，不改变原稿像素或版本哈希。
2. 按需选择回放模式：`composed` 按「辅助线 → 焦点优先线稿 → 底色 → 阴影 → 高光完稿」编排单版绘画过程；`history` 还原真实编辑与删改历史；`revision` 逐版对比演进。
3. 可先生成并按需调整 `painting-timeline.json`（可附带阶段 cue 表，以及 `-explode` 画完后 2.5D 拆层爆炸尾声），抽帧核对关键进度，确认完稿帧与最终成稿像素一致，再导出 MP4（需要 PATH 中有 FFmpeg）。
4. 节奏不理想时用 `-phase-duration id=8s` 钉住某个步骤的时长、`-phase-merge a+b` 把相邻步骤合成一个阶段、`-auto-compress` 自动压缩不显眼的步骤；`generate` 的 JSON 摘要会回显每阶段时长。
5. 需要配乐时用 `painting-soundtrack synth`（或 MCP 的 `workbench_soundtrack`）按同一份时间线合成（改时间线必须重新合成），或 `painting-replay -music FILE`（MCP `workbench_replay_export(..., music=...)`）导出后直接混流。

## 专项任务

安装了配套入口时，可回放绘画过程与 2.5D 拆层爆炸视频使用 `$dezirobroso-replay`。按时间线合成配乐、混入外部音轨或带配乐导出使用 `$dezirobroso-soundtrack`。像素网格、Aseprite 和逐帧动画使用 `$dezirobroso-pixel`。L2D、虚拟主播或直播模型使用 `$dezirobroso-inochi`，按 Inochi2D 流程交付内含贴图的 `.inp`。跨任务时保留同一原稿版本和部件名称。仅安装本入口时，可从能力列表查询相应命令。
