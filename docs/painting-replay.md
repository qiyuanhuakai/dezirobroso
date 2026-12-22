# Dezirobroso 绘画回放与 2.5D 拆层爆炸

Dezirobroso 内置原生**可回放绘画（Replayable Painting）**引擎：无需录制屏幕或额外维护视频工程，直接基于分层原稿的矢量/笔压/排线/干笔图元与工作区历史日志，实时预览并导出高质量绘画过程视频与**画完后 2.5D 拆层爆炸（Layer Explode）**尾声。

## 核心能力与架构

整个回放管线完全独立于像素动画模块，按严格无环依赖分层：

| 层级 | 模块 | 职责 |
| --- | --- | --- |
| 渐进渲染 | `internal/pilot/progressive.go` | 按 `[0, 1]` 进度绘制每条 `Mark` 与 `Guide`（均匀/虚线描边、圆形与扁头笔压曲线弧长推进及沿弧长渐变 `along_stroke`/图案/质感与 v0.4.37 沿笔触 UV 干媒介肌理 `brush_texture` 叠加、常规与收尖/交叉排线逐条、干笔粒子/沿路径 `dry-path.v1`/自定义印章笔尖 `stamp_symbol`/`stamp_image`、湿画涂抹 `smudge` 渐进混涂、无缝图案 `pattern` 含方向性渐变网点 `ramp_start`/`ramp_end`、漫画速度线 `speedlines`、v0.4.37 缎带/双线画笔 `ribbon`、沿路径弯曲艺术笔刷 `art_brush`、多步路径融合 `path_blend`、漫画对白气泡 `speech_bubble`、线性/径向/圆锥/自由网格渐变、16 种混合模式含 4 种非分离 HSL、`srgb`/`linear`/`oklab`/`pigment` 色彩空间混合、预裁切高斯模糊、程序化质感、非破坏性 `ColorAdjust` 调色含 `gradient_map`/`curves`/`levels` 及 v0.4.37 `color_balance`/`selective_color`/`lut_3d`、自动色线 `lineart_tint`、实时 `symmetry` 对称与 `perspective`/`lattice` `warp` 变形、柔边/渐变/羽化/反向 `AlphaMask`、全部 16 种 `Effects` 含 v0.4.25 8 种及 v0.4.37 新增 `god-rays`/`bokeh-blur`/`vignette`/`film-grain`/`halftone-ramp`、多形状交集裁剪、嵌套 `LayerGroup` 离屏栈合成与级联 `clip_to_below`，以及 `Symbol` 多实例、CJK/本地字体/竖排/路径与 v0.4.37 富文本 `text.spans`/斜切/矢量外描边 `Text` 与嵌入位图 `Image`），与 `RenderAtScale` 严格保持标准化后处理管线与自底向上合成顺序及 `t=1.0`（1×/2× 缩放）零像素偏差；对依赖下方画布的层（`lineart_tint`、`light-wrap`、`smudge`）自动传入实时 `underneath` 快照并绕过过期缓存，同时内置多核并行合成、完成层效果缓存与 Windows 零 CGO D3D11 GPU 高斯模糊加速（`-gpu auto|on|off`）。 |
| 历史记录 | `internal/workspace/timeline_history.go` | 在 `Init`、`Commit`、`Restore` 时原子追加 `<project>/timeline/history.jsonl`，不改动 `project.json`、`revisions/` 或像素哈希；尾行损坏时自动修复，缺失时优雅回退到版本链差分。 |
| 时间线与拆层 | `internal/timeline/` | `painting-timeline.json`（`dezirobroso-painting-timeline-v1`）编排器（焦点优先落笔、连笔近邻流向、自适应阶段配额、长短笔速率分配）、历史/版本构建器、`PlaybackEngine`、全视口 2.5D 拆层爆炸渲染器与流式 RGBA→FFmpeg MP4 导出器。 |
| 多端入口 | `cmd/dezirobroso/painting_timeline.go`<br>`desktop/mygo/painting_replay.go`<br>`cmd/dezirobroso-mcp` / `internal/mcpserver` | CLI 子命令（`painting-timeline`、`painting-replay`、`painting-soundtrack`）、桌面工作台「绘画回放」面板与本地 MCP 工具（`workbench_replay_timeline`、`workbench_replay_frame`、`workbench_replay_export`、`workbench_soundtrack`）。 |

### 三种回放模式

1. **`composed`（编排回放）**：针对单个保存版本自动编排接近画师作画直觉的落笔顺序——构图辅助线 → 脸/眼/发/衣/臂手/道具/背景的焦点优先线稿 → 底色 → 阴影与纹理 → 高光与氛围 → 辅助线淡出完稿。
2. **`history`（真实历史）**：读取 `timeline/history.jsonl` 回放真实的增笔、修改、删笔（如清理草稿线）与版本恢复过程。
3. **`revision`（版本演进）**：按工作区保存的版本号序列（如 `r001` → `r008`）逐版过渡展示阶段性成果。

### 2.5D 拆层爆炸尾声（`-explode`）

开启 `-explode` 后，视频在完稿画面短暂定格，随后无缝展开为 2.5D 悬浮图层栈：

- 支持五种风格：
  - `isometric`（等轴 2.5D，默认）、`horizontal`（水平扇展）、`cascade`（斜向层叠）：适合常规 6–20 层作品。
  - `sweep`（长卷扫视）：面向 20–100+ 层大型工程，保持大卡高度与宽松间距，在 `0.14..0.84`（70% 纯扫视窗口）内虚拟镜头从容平移掠过全部原层（50+ 层建议 `-explode 30s`–`36s`，约 `2 层/秒`）并自动视锥剔除屏外卡。
  - `shelf`（多排展墙）：自动按层数分 2–4 排错落陈列，单帧即可纵览所有图层。
- **连续语义合并（`-explode-max-layers N`）**：当大工程包含大量极小微层（如独立眉/眼/鼻/口）时，可设置 `-explode-max-layers 16` 或 `18`，按自底向上连续合并为 `≤N` 张卡，严格保持合成顺序与 `t=1.0` 逐像素一致。
- **4×4 超采样实时画笔光标（`-cursor`）与差分换图回放（`-include-variants`）**：开启 `-cursor` 后（支持 `-cursor-style brush|pen|ring`、`-cursor-scale`、`-cursor-trail`），渲染器采用 4×4 超采样（16× MSAA）SDF 沿活跃笔尖实时叠加高清光标（`35ms` 紧凑贴合、凹多边形按最宽实心区间前沿追踪）并在完稿前平滑淡出；开启 `-include-variants` 后，非空 `Alternate` 差分图层会在专属 `variants`（差分绘制）阶段按 `VariantName` 互斥替换展示，并在 2.5D 拆层中作为淡薰衣草珍珠边独立卡浮现、合拢时平滑淡出，完稿与 `t=1.0` 始终保持逐像素一致。
- **全视口宽屏扇展**：输出 `1920×1080` 等宽屏视频时，绘画阶段居中贴合原画，拆层阶段直接利用整个宽屏画幅横向展开，不裁剪在原画窄框内。
- **四段式节奏**：平滑展开 → 赛璐珞波浪巡检（逐层轻抬并点亮细框高光）→ 合拢复原（`-explode-reassemble=true`）→ 完稿定格。
- **零像素偏差保证（含 v0.4.25 与 v0.4.37 全特性对齐）**：完稿定格与合拢复原后的 `t=1.0` 画面与 `dezirobroso export -format png` 逐像素完全一致（覆盖 1× 与 2× 缩放及 v0.4.25/v0.4.37 全部新特性：沿笔触 UV 干媒介 `brush_texture` 含单笔渐进拉动、缎带/双线画笔 `ribbon`、曲线弯曲 `art_brush`、多步融合 `path_blend`、漫画气泡 `speech_bubble`、富文本 `text.spans`/斜切/矢量描边、`color_balance`/`selective_color`/`lut_3d` 调色、全部 16 种图层特效含 `god-rays`/`bokeh-blur`/`vignette`/`film-grain`/`halftone-ramp`、方向性网点渐变 `pattern` ramp、渐进式 `smudge` 涂抹拖曳、`lineart_tint` 自动色线、`warp` 变形、`symmetry` 对称、`speedlines` 速度线、级联 `clip_to_below`、HSL 混合模式、`pigment` 颜料混色与 `gradient_map`/`curves`/`levels` 调色）。
- **动态预览尾声（`-motion`）**：拆层合拢后直接接上一段 Inochi2D 动态预览，写进同一条 H.264 码流、同一个编码器，不需要二次编码再 concat。`-motion MODEL.inp|PET.dzpet` 指定模型，`-motion-take take.json` 指定姿态时间线，`-motion-duration`（0 = 按 take 播 `-motion-loop` 次）、`-motion-canvas WxH`（模型空间里必须铺满视口的画布，默认用模型自身包围盒；预览只渲染并合成这块画布矩形，矩形外保持底色，所以部件摆动或缩放越界时不会漫进宽屏两侧的留白）、`-motion-physics`（默认关，保证预览只由 take 决定、可复现）。`-motion-blend`（默认 500ms）同时把姿态从模型默认姿态缓入 take，并从最后一帧绘画交叉淡化过去 —— 绘画与动态由两套光栅器出图，不混合就会在接缝处看到一帧跳变。`-motion` 不能与 `-at` / `-progress` 同用；报告里会回显 `post_frames`。同一套参数在 MCP `workbench_replay_export`（`motion` / `motion_take` / `motion_duration` / `motion_loop` / `motion_canvas` / `motion_physics` / `motion_blend`）和工作台「回放 → 时间线 → 拆层后接 Inochi2D 动态预览」面板里同样可用，三处共用 `internal/motionpreview` 一份实现。

### 默认时长：按画面内容自动推算

省略 `-duration` 时，编排器不再把总时长当固定预算硬塞，而是**按画面内容推导时长**：

- 每一笔按复杂度保留可读时窗（碎笔约 `160ms`，中等笔触 `260–360ms`，长主轮廓最长约 `680ms`）；
- 每个阶段按「笔画时窗总和 ÷ 并发上限」定时长，`-max-concurrency` 默认 `1.8`（同时在飞的笔画数），超过这个数观众就看不清在画什么；
- 辅助线保持轻快（按拥挤阶段的时窗算），不会因为自动推算而拖慢开场；
- 绝对时长钉（`-phase-duration id=8s`）仍然优先；百分比钉（`-phase-duration id=25%`）必须配合显式 `-duration`，否则报错。

总时长向上取整到整秒，并夹在 `15s`–`600s` 之间。`generate` 的 JSON 摘要会回显 `duration_source`（`auto` / `pinned`）与每个阶段的 `concurrency`，可以直接看出哪一段太挤。

固定 `-duration` 的旧行为保持不变：它仍然把整幅画塞进给定预算，笔画多就自动变快——这正是「新增很多笔之后后半段看不清」的成因。

## CLI 使用示例

导出 MP4 需要系统中已安装 [FFmpeg](https://ffmpeg.org/download.html) 且位于 `PATH` 中。

```powershell
# 1. 生成可编辑时间线 JSON 与阶段 Cue 表（带 10 秒 2.5D 拆层爆炸）
dezirobroso painting-timeline generate -mode composed -duration 40s -hold-final 2s -overlap 0.18 `
  -explode 10s -explode-style isometric -explode-reassemble=true `
  -out timeline.json -cues-out cues.json PROJECT

# 2. 查看真实历史日志，或编译历史模式时间线
dezirobroso painting-timeline history -raw PROJECT
dezirobroso painting-timeline history -from r001 -to r008 -duration 24s -out history-timeline.json PROJECT

# 3. 抽取单帧 PNG 检查进度、拆层效果或完稿一致性
dezirobroso painting-replay -timeline timeline.json -progress 1.0 -scale 2 -out verify-final.png PROJECT
dezirobroso painting-replay -timeline timeline.json -at 45s -resolution 1080p -matte '#f7f2e6' -out explode-peak.png PROJECT

# 4. 导出 1080p 30fps H.264 MP4（默认 -gpu auto / -hw-encode auto 自动启用 D3D11 GPU 模糊与 NVENC/QSV/AMF 硬件编码并无缝回退）
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 `
  -gpu auto -hw-encode auto -matte '#f7f2e6' -crf 16 -out replay.mp4 PROJECT

# 5. 拆层合拢后接 Inochi2D 动态预览（-motion-blend 默认 500ms 做姿态缓入 + 交叉淡化）
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 `
  -matte '#f7f2e6' -crf 16 -motion model-2x.inp -motion-take take.json -motion-duration 10s `
  -overwrite -out replay-motion.mp4 PROJECT
```

## 配乐与导演剪辑（`painting-soundtrack` + `$dezirobroso-edit`）

给导出的回放视频配上与时间线同步的声音，支持**程序化无调性拟音轨（`foley`）叠加外部纯音乐（`mix`）**以及独立纯合成（`ambient`/`sketch`）：

```powershell
# 1. 推荐：合成无调性物理拟音/拆层冲击轨，并与外部纯音乐双轨叠加（支持偏移对点、侧链闪避与 -14 LUFS 标准化）
dezirobroso painting-soundtrack synth -timeline timeline.json -style foley -out foley.wav -overwrite
dezirobroso painting-soundtrack mix -bgm piano-bgm.mp3 -overlay foley.wav `
  -bgm-gain 0.78 -overlay-gain 1.0 -bgm-offset 14.5s -bgm-loop -duck 0.35 `
  -fade-in 400ms -fade-out 2s -normalize -target-lufs -14 -out hybrid.wav -overwrite

# 2. 或按阶段与拆层节点合成独立确定性配乐（纯 Go 合成，无外部素材）
dezirobroso painting-soundtrack synth -timeline timeline.json -out music.wav -overwrite

# 3. 导出时直接混入，或事后用 mux 混入任意音轨
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 -music hybrid.wav -out showcase.mp4 PROJECT
dezirobroso painting-soundtrack mux -video showcase.mp4 -audio hybrid.wav -out showcase-music.mp4 -fade-out 2s -overwrite
```

- **`foley` 风格（专为叠加纯音乐设计）**：不含任何冲突和弦或旋律，按绘画阶段区分物理质感（线稿铅笔沙沙声、铺色水彩暖扫、高光点彩微亮）、阶段柔纸翻页、`reveal` 空气绽放，以及 `explode_start` 气浪上扬、`explode_peak` 次低音冲击与 `explode_reassemble` 磁吸锁定音；配合 `mix` 子命令或 GoCut 多轨混音即可兼得真实纯音乐的情绪张力与毫秒级笔触/拆层触感。
- **`ambient` / `sketch` 风格**：每个绘画阶段一个和弦（pad 渐强 + 起始钟音 + 稀疏琶音），`reveal` 回到主和弦，`explode_start` 上行 riser，`explode_peak` 宽和弦冲击，`explode_reassemble` 下行五声音阶；每一笔叠加极轻笔触噪声（`-brush`）。同一时间线 + 同一种子必得同一条配乐。
- MCP 中可直接调用 `workbench_soundtrack(action="synth"|"mix"|"mux", ...)` 或 `workbench_replay_export(..., music=..., music_gain=...)`。完整配乐参数与验收清单见 [`$dezirobroso-soundtrack`](../skills/dezirobroso-soundtrack/SKILL.md)；若需将过程母带升级为带黄金 3 秒 Hook、色卡过场、线稿↔完稿划像、关键帧推拉特写与多平台导出的完整成片，请接入 [`$dezirobroso-edit`](../skills/dezirobroso-edit/SKILL.md)（MyGo Render + GoCut 工作流）。

## 手动配置步骤时长与压缩不显眼步骤

`composed` 模式默认按「美术基础权重 35% + 笔触密度需求 65%」自动分配每个步骤的时长。当某个步骤观众看不出在画什么（典型如大量 1–2% 不透明度的柔光环、星云光晕）时，可以手动接管：

| 参数 | 作用 |
| --- | --- |
| `-phase-duration id=8s` | 钉住某一步骤的绝对时长（可重复；支持 `8s` / `1500ms` / `25%` 占绘画预算比例）。未钉住的步骤按原算法瓜分剩余预算。 |
| `-phase-merge a+b` | 把相邻步骤压成一个阶段（同一调度窗口、同一 stage id，如 `textures+highlights`）；可重复，`;` 可在一次出现里分隔多组。 |
| `-auto-compress` | 自动识别「不显眼步骤」（低不透明度笔画占该步骤权重 ≥ `-compress-ratio`）并把相邻的不显眼步骤压缩在一起。 |
| `-compress-scale` | 压缩组的时间需求缩放系数，默认 `0.4`。 |
| `-compress-opacity` | 低于该不透明度（`[0, 1]`，默认 `0.12`）的笔画算作不显眼。 |
| `-compress-ratio` | 步骤内不显眼笔画权重占比达到该值（默认 `0.5`，即过半）即判定为不显眼步骤。 |

步骤 id：`guides`、`structure`、`lineart`、`base_fills`、`shadows`、`textures`、`highlights`、`reveal`（`reveal` 表示「辅助线淡出 + 成图定格」整段，只接受绝对时长）。

```powershell
# 高光阶段只给 4 秒，并把排线与高光压成一个阶段
dezirobroso painting-timeline generate -mode composed -duration 50s -hold-final 2s `
  -phase-duration highlights=4s -phase-merge textures+highlights `
  -out timeline.json PROJECT

# 不指定具体步骤，让工具自己找出看不出来的步骤并压缩
dezirobroso painting-timeline generate -mode composed -duration 50s -auto-compress `
  -out timeline.json PROJECT
```

约束与行为：

- 钉住的时长总和超过绘画预算会直接报错（`E_SCHEMA`），不会静默截断；请调大 `-duration` 或缩短钉住值。
- 钉住值用不完的预算会留给最后的成图定格，总时长不变。
- 钉住或合并一个当前版本里没有事件的步骤会报错，避免静默无效。
- 合并组必须是合成顺序上相邻的步骤；同一阶段被多个键同时钉住会报歧义错误。
- 合并组本身可以用它的 id 钉住，例如 `-phase-merge textures+highlights -phase-duration "textures+highlights=6s"`；用组内任一步骤 id 钉住也等价。
- `painting-replay` 在不带 `-timeline`（现场生成时间线）时支持同一组参数；带 `-timeline` 时使用这些参数会报错。
- `generate` 的 JSON 摘要新增 `stages` 字段（每阶段的起止、时长与事件数），便于核对分配结果。

## 桌面工作台与 MCP

- **桌面工作台**：打开绘画工程后，点击顶栏 **绘画回放**（或在启动命令行传入 `-replay`）进入回放面板，返回画稿无需重新加载工程。面板提供：
  - 底部进度滑杆、播放/暂停、逐笔步进（`上一笔`/`下一笔`）、倍速选择（`0.5×`–`8×`）与实时时间码。
  - 右侧「阶段」（含 `差分绘制` 与 `拆层爆炸` 一键跳转）、「图层」（自由勾选过滤与重置）与「时间线」（构图辅助线、包含差分换图层、总时长、重叠比例、实时画笔光标开关/风格/拖尾、「画完后拆层爆炸」五种风格/时长/合并层数/合拢复原、载入与保存 `painting-timeline.json`）。
  - 异步独立引擎导出 MP4（支持原画 / 720p / 1080p 预设与随时取消）。
- **MCP 工具**：
  - `workbench_replay_timeline`：生成时间线与可选 Cue 表（支持 `mode="composed"|"revision"|"history"`、`raw_history=True` 读取原始历史日志，以及 `phase_durations`、`phase_merges`、`auto_compress`、`cursor`、`include_variants`、`explode` 等参数）。
  - `workbench_replay_frame`：按 `progress` 或 `at` 渲染单帧 PNG（支持 `resolution` 宽屏拆层检查）。
  - `workbench_replay_export`：导出 MP4 视频（支持 `music`、`music_gain` 导出时直接混入配乐）。
  - `workbench_soundtrack`：按时间线合成确定性配乐或无调性拟音 WAV（`action="synth"`，`style="ambient"|"sketch"|"foley"`）、将外部纯音乐与程序化音轨双轨叠加（`action="mix"`），或把音频混入已有 MP4（`action="mux"`）。
- **Agent Skill**：制作过程母带与 2.5D 拆层使用 [`$dezirobroso-replay`](../skills/dezirobroso-replay/SKILL.md)；混合配乐使用 [`$dezirobroso-soundtrack`](../skills/dezirobroso-soundtrack/SKILL.md)；结合 MyGo Render 与 GoCut 做导演剪辑、动态包装与双画幅发布使用 [`$dezirobroso-edit`](../skills/dezirobroso-edit/SKILL.md)。

## 开发与创作中总结的典型问题

1. **线色错位与图层拆分误区**：填充与描边未共用控制点容易露白；把 `*-paint` 和 `*-line` 拆成不同图层会导致 2.5D 拆层出现无面色块和空壳线框。应保持每个语义部件自包含三阶段笔画。
2. **多图层 2.5D 叠加发灰**：早期在卡面内叠阴影与固定强度玻璃光会让 15+ 层叠加变雾。改为仅卡外投影、按层数反比衰减磨砂高光后，20 层展开依然通透锐利。
3. **落笔节奏失衡**：早期按均匀时长切分并截断短笔，造成碎笔拖沓、主轮廓过快，且手臂/手部被误归入背景优先级。引入自适应阶段配额、弧长比例变速和臂手语义分组后，整体观感接近真人作画。
4. **工程并发与编码边界**：FFmpeg 读取 `pipe:0` 时禁止传入 `-nostdin`；后台 MP4 导出必须实例化隔离的 `PlaybackEngine` 并正确清理取消状态；桌面面板中显式 `0` 重叠需映射为 `-1` 避免回退到默认重叠值。
