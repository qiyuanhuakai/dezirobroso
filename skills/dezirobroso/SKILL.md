---
name: dezirobroso
description: 使用 Dezirobroso 管理绘画工程、临摹参考、诊断线稿与风格、编辑分层原稿、拆分 OpenRaster（ORA），以及生成绘画回放时间线与导出过程视频。也用于查找工作台功能和选择专项流程。
---

# 分层绘画与参考临摹

通过 `dezirobroso capabilities` 或 `workbench_capabilities` 核对当前版本的能力和输入限制。工程操作、参考诊断、绘画回放和 ORA 命令见[操作示例](references/workflows.md)。

## 从参考到可编辑原稿

1. 检查工程版本、图层顺序、可见性和边界。用拾取工具确认该位置实际由哪些笔画或形状构成。
2. 对齐原图与画布，按构图、结构、线稿、底色、细节依次推进。临摹时把参考图留在对照视图中，可用 `dezirobroso ref-audit -ref REFERENCE.png -out DIR [-propose req.json] PROJECT` 按图层可见区域审计 ΔE / IoU、排查遮挡泄露与锯齿/镂空缺陷并生成遮挡安全的调色提案，检查交付合成图是否混入参考像素。
3. 上色前按目标输出尺寸检查线稿。分别诊断缺失的结构、笔触疏密与粗细、配色和阴影。复杂区域先局部复查，再回到全图确认风格一致。
4. 按独立编辑或运动需求分层。要活动的部件需补画遮挡区，保留连接处的重叠；需要手势/表情等换图差分时，使用 `set_layer_variant` 归组并用 `dezirobroso variant (list|sheet|audit)` 核对接口贴合、色调质感、凸包团块实心度与内部结构线一致性，再用 `export -variant GROUP=NAME` 导出目标差分。核对当前版本和候选预览，检查修改区域及周围接缝，再提交已通过检查的改动。
5. 保留原稿和旧版本。导出到新路径，读回图层顺序、画布尺寸、透明度，并比较合成结果。

## 绘画回放

1. `init`、`commit` 与 `restore` 会自动向工程的 `timeline/history.jsonl` 追加操作记录，不改变原稿像素或版本哈希。
2. 按需选择回放模式：`composed` 按「辅助线 → 焦点优先线稿 → 底色 → 阴影 → 高光完稿」编排单版绘画过程；`history` 还原真实编辑与删改历史；`revision` 逐版对比演进。
3. 可先生成并按需调整 `painting-timeline.json`（可附带阶段 cue 表，以及 `-explode` 画完后 2.5D 拆层爆炸尾声），抽帧核对关键进度，确认完稿帧与最终成稿像素一致，再导出 MP4（需要 PATH 中有 FFmpeg）。
4. 节奏不理想时用 `-phase-duration id=8s` 钉住某个步骤的时长、`-phase-merge a+b` 把相邻步骤合成一个阶段、`-auto-compress` 自动压缩不显眼的步骤；`generate` 的 JSON 摘要会回显每阶段时长。
5. 需要配乐时用 `painting-soundtrack synth` 按同一份时间线合成（改时间线必须重新合成），或 `painting-replay -music FILE` 导出后直接混流。

## 专项任务

安装了配套入口时，可回放绘画过程与 2.5D 拆层爆炸视频使用 `$dezirobroso-replay`。按时间线合成配乐、混入外部音轨或带配乐导出使用 `$dezirobroso-soundtrack`。像素网格、Aseprite 和逐帧动画使用 `$dezirobroso-pixel`。L2D、虚拟主播或直播模型使用 `$dezirobroso-inochi`，按 Inochi2D 流程交付内含贴图的 `.inp`。跨任务时保留同一原稿版本和部件名称。仅安装本入口时，可从能力列表查询相应命令。
