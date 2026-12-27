---
name: dezirobroso-replay
description: 用 Dezirobroso 制作可回放绘画与 2.5D 拆层爆炸过程视频：规划语义部件分层与色线对齐原稿、管理多版本操作历史、生成编排/历史/版本时间线与 Cue 表、抽帧验收像素一致性，以及导出高清 MP4 回放。
---

# 可回放绘画与 2.5D 拆层爆炸（v0.4.65）

用 Dezirobroso 的渐进笔触渲染与时间线引擎，把同一份分层原稿输出为**从辅助线、焦点优先线稿、底色、阴影、高光完稿到 2.5D 拆层爆炸**的高清绘画过程视频。通过 `dezirobroso capabilities` 或 `workbench_capabilities` 核对 `painting_timeline`、`painting_timeline_explode`、`stroke_vfx`、`auto_normal_map`、v0.4.25 绘画能力标志、v0.4.30 动态预览配套能力（`motion_fx`、`head_turn_25d`、`cast_shadows`、`prosody_choreograph`、`motion_retarget`、`collision_2d`、`multi_rig_presets`）、v0.4.31 多视角与 `DZI6` 能力标志（`turnaround_compile`、`side_guide`、`correspondent_mesh`、`dzi6_postfx`、`adaptive_remesh`、`rig_doctor`）、v0.4.35 头发/布料能力标志（`ribbon_mesh`、`physics_preset`、`wind_tunnel`、`fold_shading`）、v0.4.37 高阶绘画能力标志（`perspective_grid`、`path_fillet_smooth`、`ribbon_brush`、`color_balance_selective_lut`、`uv_brush_texture`、`anime_atmosphere_fx`、`halftone_ramp`、`art_brush`、`path_blend`、`speech_bubble`、`rich_text_spans`、`resize_canvas`、`palette_audit`）、v0.4.40 商业 S+ 绑定能力标志（`hand_rig`、`vbridger_mouth`、`jelly_eye`、`joint_cap`、`outfit_packer`、`tier_audit`）以及 **v0.4.45 8 项能力标志**（`split_parity`、`combo_stress`、`rig_mirror`、`corner_synth`、`part_inpaint`、`structural_audit`、`outfit_merge_inp`、`mcp_profiles`；共 **40 项整合 MCP 工具**，`--profile all`: 40 / `--profile live2d`: 37 / `--profile pixel`: 10，全部 73 项旧版工具名仍可通过 `legacyHandlers` 调用）。详细创作与排错清单见[制作与排错指南](references/production-guide.md)。

## 三种回放模式与 2.5D 拆层尾声

- **`composed`（编排回放）**：面向单版成稿的演出式回放。按「构图辅助线 → 焦点优先线稿（脸/眼/发/衣/臂手/道具/背景，连笔近邻流向）→ 底色 → 阴影 → 质感与高光 → 完稿」自适应分配阶段时长，并按笔画长度控制落笔速率；最终合成顺序严格保持自底向上，原生支持全部 v0.4.15、v0.4.25 与 **v0.4.37 绘画特性**——线性/径向/圆锥/自由网格渐变及压感笔触沿弧长渐变（`along_stroke`）与沿笔触 UV 干媒介肌理（`brush_texture`：`pencil`/`charcoal`/`dry-bristle`/`crayon`/`chalk`，含单笔渐进拉动）、`srgb`/`linear`/`oklab`/`pigment` 色彩空间混合、16 种混合模式（含 `erase` 与 4 种非分离 HSL 模式）、嵌套 `LayerGroup` 图层组离屏栈合成与级联 `clip_to_below`、非破坏性 `ColorAdjust`（含 `gradient_map`/`curves`/`levels` 及 v0.4.37 `color_balance`/`selective_color`/`lut_3d`）、自动色线 `lineart_tint`、实时 `symmetry` 对称与 `perspective`/`lattice` `warp` 变形、全部 16 种 `Effects`（含 `inner-shadow`/`inner-glow`/`bloom`/`light-wrap`/`motion-blur`/`radial-blur`/`chromatic-aberration`/`wet-edge` 及 v0.4.37 新增 `god-rays`/`bokeh-blur`/`vignette`/`film-grain`/`halftone-ramp`）、湿画涂抹 `smudge` 渐进混涂、无缝图案 `pattern`（含方向性渐变网点 `ramp_start`/`ramp_end`/`ramp_span_px`/`ramp_angle_degrees`）、纯矢量漫画速度线 `speedlines`、缎带/双线画笔 `ribbon`、曲线弯曲艺术笔刷 `art_brush`、多步路径融合 `path_blend`、漫画对白气泡 `speech_bubble`、沿路径干刷 `dry-path.v1` 与自定义印章笔尖 `stamp_symbol`/`stamp_image`、收尖/交叉排线、扁头压感笔、多裁剪、`Symbol` 多实例、CJK/本地字体/竖排/路径与富文本 `text.spans`/斜切/外描边矢量 `Text` 与嵌入位图 `Image`，保证完稿 `t=1.0`（1× 与 2× 缩放）与 `export -format png` 逐像素零偏差一致。
- **`history`（真实历史）**：读取工作区 `init`/`commit`/`restore` 自动记录的 `timeline/history.jsonl`，还原真实的增删改与撤回过程（缺少日志时自动回退到版本差分）。
- **`revision`（版本演进）**：按 `r001`→`rNNN` 逐版对比展示阶段推进。
- **2.5D 拆层爆炸（`-explode`）**：完稿后无缝切入全画幅 2.5D 展开，支持五种风格：`isometric` 等轴、`horizontal` 水平扇展、`cascade` 斜向层叠，以及面向多图层大型工程的 **`sweep`（长卷扫视：70% 平滑扫视窗口 `0.14..0.84` + 大卡间距与虚拟运镜逐层巡礼，适合 20–100+ 原层）** 与 **`shelf`（多排展墙：15–54+ 层自动分 2–4 排单帧全览）**；另支持 `-explode-max-layers N` 按自底向上连续语义合并为 `≤N` 张卡、`-explode-frames` 纤细赛璐珞卡框与外投影、`-explode-reassemble` 展示后合拢复原。搭配 `-cues-out` 输出确定性阶段与拆层时间点，供 MyGo Render / 宣传片音频对齐。
- **4×4 超采样实时画笔光标（`-cursor`）与差分换图回放（`-include-variants`）**：`-cursor` 采用 **4×4 超采样（16× MSAA）** 解析 SDF 渲染工作室级画笔指示（`-cursor-style brush|pen|ring`、`-cursor-scale`、`-cursor-trail`），`35ms` 紧凑贴合活跃墨尖（凹多边形自动选取最宽实心区间前沿追踪），完稿前平滑淡出归零保 `t=1.0` 零像素差异；`-include-variants` 在高光后插入专属 `variants`（差分绘制）阶段（按 `VariantName` 互斥切换同组默认层），并在 2.5D 拆层中将差分图层以淡薰衣草珍珠边框作为独立卡展示、合拢时平滑淡出，完稿与 `t=1.0` 仍严格保持零像素差异。

- **动态预览尾声（`-motion`）**：拆层合拢后直接接上一段 Inochi2D 动态预览，写进同一条 H.264 码流、同一个编码器，不需要二次编码再 concat。`-motion MODEL.inp|PET.dzpet` 指定模型（可预先通过 v0.4.30 `head-turn` / `cast-shadow` / `motion-fx` / `prosody` / `retarget` / `collision-check -clamp` 与 `export -rig-preset` 制作带动态投影与丰富表演曲线的 `.inp`/`.dzpet`），`-motion-take take.json` 指定姿态时间线，`-motion-duration`（0 = 按 take 播 `-motion-loop` 次）、`-motion-canvas WxH`（模型空间里必须铺满视口的画布，默认用模型自身包围盒；预览只渲染并合成这块画布矩形，矩形外保持底色，所以部件摆动或缩放越界时不会漫进宽屏两侧的留白）、`-motion-physics`（默认关，保证预览只由 take 决定、可复现）。`-motion-blend`（默认 500ms）同时做两件事：姿态从模型默认姿态缓入 take，并从最后一帧绘画交叉淡化过去 —— 绘画与动态由两套光栅器出图，不混合就会在接缝处看到一帧跳变。`-motion` 不能与 `-at` / `-progress` 同用。同一套参数在 MCP `workbench_replay_export`（`motion` / `motion_take` / `motion_duration` / `motion_loop` / `motion_canvas` / `motion_physics` / `motion_blend`）和工作台「回放 → 时间线 → 拆层后接 Inochi2D 动态预览」面板里同样可用，三处共用 `internal/motionpreview` 一份实现。

- **手绘沸腾线、笔触生长 VFX 与二次元安全 2.5D 法线重打光（v0.4.20）**：做动画片头、手绘感短片或光影展示时，可直接对同一矢量工程叠加 `dezirobroso stroke-vfx -mode boil -project PROJECT -frame N -amplitude 1.2 -hold 2 -cycle 3 -out boil.png`（一拍二/三沸腾线）或 `stroke-vfx -mode growth -project PROJECT -progress 0.5 -growth-mode cascade -ease ease_out -out growth.png`（弧长矢量笔触生长；MCP `workbench_stroke_vfx`），也可通过 `dezirobroso normal-map -project PROJECT -relight [-light-mode anime|rim_only|physical] [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-double-shadow-guard F] [-rim-strength F] [-cel-steps 3] [-variant GROUP=NAME,...] [-rig rig.json] [-include-hidden] -out relight.png`（MCP `workbench_generate_normal_map(relight=True, ...)`）输出二次元保色重打光预览帧（默认 `light_mode=anime` 暖环境 + `double_shadow_guard=0.75` 防重影发脏、`mode=composite` 去气球接缝、`face_mode=flat` 保护五官，且自动跳过隐藏层/`alternate` 差分/默认 `opacity=0` 替换件并回报 `skipped_hidden_parts`）。

## 端到端制作流程

1. **按语义部件分层，不要把线稿与填色拆成两个图层**：每个独立部件（如 `bg-sky`、`back-hair`、`garment`、`left-arm`、`head-face`、`eyes`、`front-hair`、`lantern`、`right-arm`）内部同时包含自己的 `base`、`shade`、`lineart` 笔画；如需面向 `.inp`/桌宠/2.5D 拆层细分关节/发束/裙摆，优先在原始矢量工程侧执行 `dezirobroso vector-split -project PROJECT -auto -commit`（100% 保留原生矢量笔画与遮罩，不破坏绘画回放与 `strict-vector`）。时间线引擎会按 `Stage` 解耦落笔顺序，同时在 2.5D 拆层爆炸中保持每个部件完整有质感。
2. **共享控制点与色线**：填充轮廓与 `PressureStroke`/`Source` 描边共用同一套贝塞尔控制点，避免露白错位；用与色块同色系加深的色线替代纯黑线。
3. **真实多版本提交与双阶段放大复核**：通过 `init` 与 `preview`/`commit` 推进多版工作区，依次完成「纯线稿门禁（`dezirobroso render -mode lineart -scale 2 PROJECT lineart.png`）→ 成稿门禁（`dezirobroso export -format png -scale 2 -out final.png PROJECT`）」及脸部、双手、道具的 3×–4× 局部放大复核。
4. **生成时间线（默认按画面内容自动推算时长）**：省略 `-duration` 时编排器给每一笔保留可读时窗，并把任一阶段同时在飞的笔画压在 `-max-concurrency`（默认 `1.8`）以内，摘要里的 `duration_source` 与每阶段 `concurrency` 可直接核对是否还有哪段太挤；只有要卡固定片长时才显式给 `-duration`（此时笔画多就会自动变快）。手工参考值：约 400–500 事件的精细作品推荐 `50s` 绘画 + `10s` 拆层 = `60s`（`overlap 0.18`、暖纸底 `#f7f2e6`、`-scale 2`）；**40–60+ 层 / 3,000+ 笔触大型全身工程**推荐给线稿充足时长（如 `-phase-duration structure=22s -phase-duration lineart=22s`，共 `40–44s`）、`sweep` 展演给 **`30–36s`**（70% 纯扫视窗口 `0.14..0.84`，约 `2 层/秒`），全片 **`120–144s`**。
5. **严格验收**：抽检关键进度帧确认落笔顺序、遮挡关系与 2.5D 展开清晰度，并验证 `progress=1.0`（或拆层前完稿帧）与 `export -format png` 像素 SHA-256 完全一致。
6. **导演剪辑、包装与混合配乐（告别单调直出）**：把 `painting-replay` 导出的视频视为**高保真过程母带**（若准备进 GoCut 推镜特写与变速卡点，建议导 `60 fps`、`-crf 14`、`-scale 2` 并同步保存 `-cues-out cues.json` 以及 `lineart.png`/`final.png`）。随后用 [`$dezirobroso-soundtrack`](../dezirobroso-soundtrack/SKILL.md) 生成无调性程序化拟音轨（`-style foley`）叠加外部纯音乐，并交给 [`$dezirobroso-edit`](../dezirobroso-edit/SKILL.md) 结合 **MyGo Render**（黄金 3 秒 Hook 片头、色卡展开、线稿↔完稿划像对比、画廊装裱片尾）与 **GoCut**（节拍对齐、快慢变速、关键帧推拉特写与 16:9 / 9:16 双画幅导出）装配为成片。

## 常见问题与避坑要点

- **作画与视觉验收**：
  - 严禁把同一部件拆成「纯色层 + 纯线层」（2.5D 拆层会出现无面色块与空壳线框）；按语义部件线色一体分层，由 `Mark.Stage` 解耦回放顺序。
  - 填充与描边必须共享三次贝塞尔控制点（`0.00px`）并优先用色线；上色前先过 `dezirobroso render -mode lineart` 独立线稿门禁，星星、弯月、花瓣等小装饰须同时具备线稿与着色避免凭空弹出。
  - 合理放宽画幅并在 `Brief.Guides` 先画肩肘腕骨架；袖口边缘垂直于前臂轴线，镜像核对左右手五指可数与同向卷握，用 `occluded_by` 实现真实掌心穿杆，并做多轮 4× 线稿+成色特写复审。
- **时间轴节奏与渲染/导出**：
  - 落笔顺序与自底向上合成顺序严格解耦，交付必验完稿帧与 `t=1.0` 同 `export -format png` 逐像素零差异。
  - 避免节奏忽快忽慢：使用自适应阶段配比、弧长/面积分级速度与 `400–700ms` 的 `guide_hide` 淡出，并按事件量拉宽时长（如 450+ 事件用 `50s` 绘 + `10s` 拆层 = `60s`）。
  - 某个步骤观众看不出在画什么时（典型如大量 1–2% 不透明度的柔光/星云），用 `-phase-duration id=4s` 钉住步骤时长、`-phase-merge a+b` 把相邻步骤压成一个阶段，或用 `-auto-compress` 自动识别并压缩不显眼步骤（阈值 `-compress-opacity` / `-compress-ratio` / `-compress-scale`）；`generate` 的 JSON 摘要会回显每阶段时长便于核对。
  - 多层 2.5D 拆层采用外缘掩码投影（`1 - edgeCov`）、层数反比微光泽与宽屏全视口 `RenderViewportAt`；20–50+ 层大型工程优先用 `-explode-style sweep`（逐层大卡长卷扫视）或 `shelf`（多排单帧展墙），也可加 `-explode-max-layers 16` 合并临近微层。工程侧注意 `history.jsonl` 崩溃修复、异步导出隔离 `PlaybackEngine`、FFmpeg `pipe:0` 禁用 `-nostdin` 与奇数尺寸偶化。
- 完整的 **现象 → 根因 → 规范解法** 排查清单见[制作与排错指南](references/production-guide.md)。

## 常用命令、MCP 与桌面入口

```powershell
# 生成编排时间线 + 2.5D 拆层爆炸 + 阶段 Cue 表
dezirobroso painting-timeline generate -mode composed -duration 50s -hold-final 2s -overlap 0.18 `
  -explode 10s -explode-style isometric -explode-reassemble=true `
  -out timeline.json -cues-out cues.json PROJECT

# 大型多图层工程（如 50+ 层 / 3,000+ 笔触）使用长卷扫视 sweep + 4×4 超采样画笔光标 + 差分换图层（约 120–144s）
dezirobroso painting-timeline generate -mode composed -duration 108s -hold-final 2s -overlap 0.18 `
  -phase-duration structure=22s -phase-duration lineart=22s -phase-duration base_fills=14s `
  -phase-duration shadows=30s -phase-duration highlights=10s -phase-duration variants=8s `
  -cursor -cursor-style brush -cursor-scale 1.05 -cursor-trail=true -include-variants `
  -explode 36s -explode-style sweep -explode-reassemble=true `
  -out timeline-sweep.json -cues-out cues.json PROJECT
dezirobroso painting-timeline generate -mode composed -duration 52s -hold-final 2s `
  -explode 12s -explode-style shelf -explode-max-layers 18 `
  -out timeline-shelf.json PROJECT

# 手动钉住步骤时长 / 把不显眼的步骤压缩在一起（可选）
dezirobroso painting-timeline generate -mode composed -duration 50s -auto-compress `
  -phase-merge textures+highlights -phase-duration "textures+highlights=6s" `
  -out timeline.json PROJECT

# 检查真实历史日志或编译历史时间线
dezirobroso painting-timeline history -raw PROJECT
dezirobroso painting-timeline history -duration 24s -explode 8s -out history-timeline.json PROJECT

# 单帧抽检（支持全宽屏 1080p 拆层预览与完稿像素比对）
dezirobroso painting-replay -timeline timeline.json -progress 1.0 -scale 2 -out verify-final.png PROJECT
dezirobroso painting-replay -timeline timeline.json -at 54s -resolution 1080p -matte '#f7f2e6' -out explode-peak.png PROJECT

# 导出 1080p 30fps H.264 MP4（需 PATH 中有 FFmpeg；支持 -gpu auto|on|off 启用 Windows D3D11 GPU 模糊与 -hw-encode auto|on|off 自动探测 NVENC/QSV/AMF 硬件编码）
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 `
  -gpu auto -hw-encode auto -matte '#f7f2e6' -crf 16 -out showcase.mp4 PROJECT

# 拆层合拢后接 Inochi2D 动态预览（同一条码流；-motion-blend 默认 500ms 做姿态缓入 + 交叉淡化）
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 `
  -matte '#f7f2e6' -crf 16 -motion model-2x.inp -motion-take take.json -motion-duration 10s `
  -overwrite -out showcase.mp4 PROJECT

# 导出后直接混入配乐（-music-gain 可再调音量；不能与 -at / -progress 同用）
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 `
  -matte '#f7f2e6' -crf 16 -music music.wav -overwrite -out showcase-music.mp4 PROJECT
```

- **MCP 工具**：v0.4.45 提供整合入口 `workbench_painting_replay`（`action="timeline"|"frame"|"export"|"soundtrack"`），并保留旧版 `workbench_replay_timeline`（支持 `mode="composed"|"revision"|"history"`、`raw_history=True` 读取原始历史日志、`phase_durations`、`phase_merges`、`auto_compress`、`include_cues`）、`workbench_replay_frame`（支持 `resolution` 单帧抽检）、`workbench_replay_export`（支持 `music`/`music_gain` 直接混入配乐，以及 `motion`/`motion_take`/`motion_duration`/`motion_loop`/`motion_canvas`/`motion_physics`/`motion_blend` 追加 Inochi2D 动态预览；带动态预览时导出时限自动放宽到 15 分钟），以及配乐工具 `workbench_soundtrack`（`action="synth"|"mix"|"mux"`，`style="ambient"|"sketch"|"foley"`）（均通过 `legacyHandlers` 兼容）。三项回放工具均支持 `cursor`、`cursor_style`（`brush`/`pen`/`ring`）、`cursor_scale`、`cursor_trail`、`include_variants`、`explode`、`explode_style`（`isometric`/`horizontal`/`cascade`/`sweep`/`shelf`）、`explode_max_layers`、`explode_reassemble`、`explode_frames`。
- **桌面工作台**：打开工程后点击顶栏「绘画回放」（或启动时传入 `-replay`），可在「阶段 / 图层 / 时间线」侧栏实时拖动进度、单笔步进、开关「显示画笔光标」「包含差分换图层」「画完后拆层爆炸」（含 `长卷扫视`/`多排展墙` 与 `合并层数`）与「拆层后接 Inochi2D 动态预览」（选模型与动作时间线、时长、过渡、画布、物理驱动）并直接导出 MP4。
