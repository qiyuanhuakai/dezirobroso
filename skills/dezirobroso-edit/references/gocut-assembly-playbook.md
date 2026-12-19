# GoCut 绘画视频总装、运镜、双轨混音与导出手册

本手册基于 **GoCut CLI / MCP**（见全局 `$gocut` skill 与 `gocut schema`），把 Dezirobroso 过程母带、MyGo Render 动态包装片、外部纯音乐 BGM 与程序化 `foley.wav` 精准装配为成片。

> 铁律：**先 inspect / analyze，再 peek 看画面，再一次原子化 `gocut apply`，最后 `peek frame --safe-zones` 验收与 `export --normalize`。** 若 GoCut 桌面窗口正打开该 `.gocut` 工程，所有命令会自动通过本地 IPC 实时推送到窗口，用户可随时预览或 `⌘Z` 撤销。

---

## 一、建立工程、导入素材与节拍分析

### 1. 准备素材清单
- `assets/gfx-hook.mp4`（MyGo 开场 Hook，3.0s）
- `assets/replay-master.mp4`（Dezirobroso 无声高清母带，60fps）
- `assets/gfx-palette.mp4`（MyGo 色卡展开，2.5s）
- `assets/gfx-compare.mp4`（MyGo 线稿↔完稿划像，2.5s）
- `assets/gfx-outro.mp4`（MyGo 画廊装裱片尾，4.0s）
- `assets/bgm.mp3`（选定的纯音乐情绪主轨）
- `assets/foley.wav`（`dezirobroso painting-soundtrack synth -style foley` 产出的无调性拟音/拆层音效轨）
- `assets/cues.json`（Dezirobroso 输出的阶段毫秒时间表）

### 2. 导入媒体并分析纯音乐节拍
```powershell
# 1. 创建/初始化工程，设定画幅与帧率并导入全部媒体（注意：GoCut CLI 参数必须写在 .gocut 路径之前，新建工程加 -create）
gocut apply -create -stdin showcase.gocut <<'EOF'
{
  "label": "Import painting assets and music",
  "ops": [
    { "op": "project.settings", "name": "SkyWhale-Showcase", "aspect": "16:9", "fps": 30 },
    { "op": "media.add", "path": "assets/motion-16x9.mp4", "insert": true, "in": "0s", "out": "10s" },
    { "op": "media.add", "path": "assets/replay-with-foley.mp4", "insert": false },
    { "op": "media.add", "path": "assets/gfx/gfx-16x9-bridge.mp4", "insert": false },
    { "op": "media.add", "path": "assets/gfx/gfx-16x9-palette.mp4", "insert": false },
    { "op": "media.add", "path": "assets/gfx/gfx-16x9-compare.mp4", "insert": false },
    { "op": "media.add", "path": "assets/gfx/gfx-16x9-outro.mp4", "insert": false },
    { "op": "music.set", "path": "assets/bgm-16x9.mp3", "volumeDB": -1.5, "fadeIn": "600ms", "fadeOut": "2.8s", "duck": false, "detectBeats": true, "showBeats": true }
  ]
}
EOF

# 2. 查看 media ID（m1, m3...）、节拍列表与响度
gocut inspect showcase.gocut
gocut analyze -beats -loudness showcase.gocut

# 3. 生成主回放母带联系表，一眼确认每个阶段画面与焦点坐标
gocut peek media -grid 4x3 -out check/replay-sheet.jpg showcase.gocut m3
```

---

## 二、把 `cues.json` 与纯音乐节拍精准对齐

这是决定成片「有没有灵魂」最关键的一步：

1. **读 `assets/cues.json`**，记下母带内部四个关键切点（单位秒）：
   - `T_lineart_end`：`lineart` 结束时刻（用于在此插入 `gfx-palette.mp4`）
   - `T_render_start`：`shadows` 或 `highlights` 起始时刻（用于放慢节奏并推入细节特写）
   - `T_reveal`：`reveal` 完稿时刻（用于在此插入 `gfx-compare.mp4`）
   - `T_explode_start` / `T_explode_peak`：`2.5D` 拆层起飞与展开峰值时刻
2. **用 GoCut 节拍网格选定高潮落点**：
   - 从 `gocut analyze --beats` 的输出找出纯音乐副歌起势 / 重拍所在 `beat:K`（比如 `beat:48`）。
   - 让成片时间线上的 `explode_peak` 精准落在 `beat:K`（微调前面 `lineart` / `base_fills` 片段的 `speed` 倍速，如从 `2.2` 调到 `2.35`，即可在毫厘之间对齐重拍，无需破坏拆层段本身 `1.0×` 速度！）。
   - 也可以反向用 `dezirobroso painting-soundtrack mix -bgm-offset` 裁剪 BGM 开头，使副歌自然落在目标时间点。

---

## 三、原子化剪辑批处理模板（切片 + 变速 + 运镜 + 标尺 + 转场 + 字幕）

假设 `gocut inspect` 报告的媒体 ID 为：`m1=gfx-hook`, `m2=replay-master`, `m3=gfx-palette`, `m4=gfx-compare`, `m5=gfx-outro`, `m6=foley.wav`。

> **重要技巧（变速与 `foley.wav` 保持音画同步）**：
> 当你把 `replay-master.mp4` 按阶段切成 3 段并分别变速（例如线稿 `2.5×`、底色 `2.0×`、阴影高光 `1.0×`、拆层 `1.0×`）时，**必须把 `foley.wav` 对应时间段一并切分并设置相同的 `speed`**（或提前用 `painting-soundtrack mux` 把 `foley.wav` 临时封装进 `replay-master-foley.mp4`，这样 GoCut 对视频切片和变速时，内嵌的程序化拟音会自动同步变速且永不错位！之后若需独立调 `foley` 音量，直接对各切片执行 `clip.detach_audio` 或调整各段 `volumeDB` 即可）。
> **强烈推荐这个「先 mux 拟音轨进母带，再进 GoCut 剪辑与叠纯音乐」的技巧！** 既 100% 防音画漂移，又保留在 GoCut 中与纯音乐完全独立的双轨混音控制权！

```powershell
# 推荐前置一步：把程序化 foley.wav 封装为母带的伴音流（零重编码视频，1秒完成）
dezirobroso painting-soundtrack mux -video assets/replay-master.mp4 -audio assets/foley.wav `
  -overwrite -out assets/replay-master-with-foley.mp4
```

随后把 `assets/replay-master-with-foley.mp4` 作为 `m2` 导入 GoCut，并用一次原子化 `gocut apply` 完成粗剪、标尺、变速、转场与标题：

```json
{
  "label": "Assemble 5-act painting showcase with speed pacing and transitions",
  "ops": [
    { "op": "clip.insert", "media": "m2", "index": 1, "in": "0s", "out": "24.0s" },
    { "op": "clip.insert", "media": "m3", "index": 2 },
    { "op": "clip.insert", "media": "m2", "index": 3, "in": "24.0s", "out": "42.0s" },
    { "op": "clip.insert", "media": "m2", "index": 4, "in": "42.0s", "out": "58.0s" },
    { "op": "clip.insert", "media": "m4", "index": 5 },
    { "op": "clip.insert", "media": "m2", "index": 6, "in": "58.0s", "out": "72.0s" },
    { "op": "clip.insert", "media": "m5", "index": 7 }
  ]
}
```

接着执行 `gocut inspect showcase.gocut` 获取每个切片的精确 `clipId`（如 `c1`..`c8`）及其时间线起止点，再做第二批原子化精剪（变速、转场、关键帧推拉摇移、微光效与章节标）：

```json
{
  "label": "Apply pacing, focal camera keyframes, subtle glow, and chapter badges",
  "ops": [
    { "op": "marker.add", "at": "cut:c2.start", "label": "01 Lineart", "color": "#4f8cff" },
    { "op": "marker.add", "at": "cut:c4.start", "label": "02 Color", "color": "#39b56a" },
    { "op": "marker.add", "at": "cut:c5.start", "label": "03 Render Focus", "color": "#f59e0b" },
    { "op": "marker.add", "at": "cut:c7.start", "label": "04 2.5D Explode", "color": "#ec4899" },

    { "op": "clip.update", "id": "c2", "speed": 2.4, "volumeDB": -4.0, "transition": "whip", "transitionDur": "250ms" },
    { "op": "clip.update", "id": "c3", "transition": "wipe-right", "transitionDur": "300ms" },
    { "op": "clip.update", "id": "c4", "speed": 1.8, "volumeDB": -3.5, "transition": "dissolve", "transitionDur": "250ms" },
    { "op": "clip.update", "id": "c5", "speed": 1.0, "volumeDB": -3.0 },
    { "op": "clip.update", "id": "c6", "transition": "dissolve", "transitionDur": "250ms" },
    { "op": "clip.update", "id": "c7", "speed": 1.0, "volumeDB": 1.5 },
    { "op": "clip.update", "id": "c8", "transition": "dissolve", "transitionDur": "400ms" },

    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.start+0.5s", "param": "scale", "value": 100, "ease": "smooth" } },
    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.start+0.5s", "param": "y", "value": 0, "ease": "smooth" } },
    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.start+1.8s", "param": "scale", "value": 134, "ease": "smooth" } },
    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.start+1.8s", "param": "y", "value": 0.11, "ease": "smooth" } },
    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.end-2.0s", "param": "scale", "value": 134, "ease": "smooth" } },
    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.end-2.0s", "param": "y", "value": 0.11, "ease": "smooth" } },
    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.end-0.6s", "param": "scale", "value": 100, "ease": "smooth" } },
    { "op": "clip.keyframe", "id": "c5", "keyframe": { "at": "cut:c5.end-0.6s", "param": "y", "value": 0.0, "ease": "smooth" } },

    { "op": "effect.add", "effect": "lightleak", "start": "cut:c7.start+2.8s", "dur": "0.9s", "intensity": 0.18 },

    { "op": "caption.add", "text": "01 / 构图与线稿", "start": "cut:c2.start+0.3s", "dur": "2.4s", "style": "boxed", "size": 0.72, "y": 0.90, "anim": "lib:letter-fade" },
    { "op": "caption.add", "text": "02 / 底色与光影", "start": "cut:c4.start+0.3s", "dur": "2.4s", "style": "boxed", "size": 0.72, "y": 0.90, "anim": "lib:letter-fade" },
    { "op": "caption.add", "text": "03 / 局部细节刻画", "start": "cut:c5.start+0.3s", "dur": "2.4s", "style": "boxed", "size": 0.72, "y": 0.90, "anim": "lib:letter-fade" },
    { "op": "caption.add", "text": "04 / 2.5D 拆层解析", "start": "cut:c7.start+0.3s", "dur": "2.6s", "style": "boxed", "size": 0.72, "y": 0.90, "anim": "lib:letter-fade" }
  ]
}
```

> **实测避坑（GoCut 参数单位与混音细节）**：
> - `clip.keyframe` 的 `scale` 单位是 **百分比**（`100` = 原尺寸，`150` = 1.5× 放大；绝不能写 `1.5` 否则会缩成 1.5% 小点！）；同时必须在推镜起止点都补齐 `x`/`y` 锚点防止缓慢漂移。
> - `caption.add` 的 `size` / `secondarySize` 是 **倍率**（默认 `1.0`，范围 `0.5–3.0`；标题推荐 `1.10–1.15`、副标 `0.65`、章节角标 `0.72–0.78`）。
> - `music.set` 默认开启面向人声解说的 `duck: true`，叠加连续画笔 `foley` 时请显式设 `"duck": false`，避免纯音乐在整段绘画过程中被持续压低。

> - **满幅对称推镜技巧（4:3 画稿放进 16:9 宽屏留白母带）**：保持水平 `x: 0`、推到 `scale: 134` 恰好让 4:3 画稿横向铺满 1920px，再配合 `y`（如 `±0.11–0.14`）上下取景，既能彻底消除单侧不对称留白边，又能确保活跃画笔完整留在视野内。
> - **笔触音量宁轻勿吵**：绘画切片 `volumeDB` 保持 `-4.0 ~ -2.5 dB`（绝不给绘画段加正增益 `+3 dB`），让笔触沙沙声像轻柔的纸面耳语托在纯音乐下方；仅在 2.5D 拆层段给 `+1.0 ~ +2.0 dB` 凸显 `air_riser` 与 `sub_impact`。

---

## 四、双轨音频平衡指南（纯音乐 + 程序化 `foley.wav`）

| 音轨角色 | 建议电平 / 做法 | 听感目标 |
| --- | --- | --- |
| **纯音乐主轨（`music`）** | `volumeDB: -1.5 ~ -1.0`，`duck: false`，`fadeIn: 400–600ms`，`fadeOut: 2.0–2.8s` | 决定全片情绪与节奏骨架，饱满连贯不被笔触打断 |
| **程序化拟音/节点轨（内嵌于 `m2` 或独立 `A1` 轨）** | 绘画全过程切片 `volumeDB: -4.0 ~ -2.5`（加速段偏 `-4 dB`、原速段偏 `-3 dB`）；拆层高潮段 `+1.0 ~ +2.0 dB` | 笔触声像工作室远处轻柔触感，绝不喧宾夺主；拆层 `air_riser` 与 `sub_impact` 清晰穿透音乐 |
| **转场补强音效（GoCut `sound.add`）** | `whoosh` / `swoosh-fast` 仅放在 2–3 个大幕切换点，`volumeDB: -14 ~ -10` | 增强剪切流畅度，不显廉价 |
| **总出口响度** | 导出开启 `--normalize`（目标 `−14 LUFS`） | B站 / YouTube / 抖音回放音量一致、零削波 |

---

## 五、安全区抽帧验收、检查点分支与双画幅导出

### 1. 关键帧视觉验收（必须执行）
```powershell
gocut checkpoint save showcase.gocut v1-16x9-final
gocut peek frame -at 1.5s       -safe-zones -out check/01-opening.png showcase.gocut
gocut peek frame -at cut:c3.mid -safe-zones -out check/02-palette.png showcase.gocut
gocut peek frame -at cut:c5.mid -safe-zones -out check/03-closeup.png showcase.gocut
gocut peek frame -at cut:c6.mid -safe-zones -out check/04-compare.png showcase.gocut
gocut peek frame -at cut:c7.mid -safe-zones -out check/05-explode.png showcase.gocut
gocut peek frame -at cut:c8.mid -safe-zones -out check/06-outro.png   showcase.gocut
```
打开 6 张检查图确认：推镜特写没有裁坏主体、没有露出黑边、章节标题不压住人脸/画笔光标、拆层卡面清晰完整。

### 2. 导出 16:9 横屏详展版
```powershell
gocut export -preset anywhere -normalize -out dist/showcase-16x9.mp4 showcase.gocut
```

### 3. 竖屏 9:16 快剪版要点
建议为竖屏快剪版建立独立的 `showcase-9x16.gocut`：
- 绘画过程段先用 FFmpeg 把 `4:3` 有效画幅裁出并放大到 `1080px` 满屏宽贴在 `#f7f2e6` `1080×1920` 上（手机满宽呈现），2.5D 拆层段保留完整 `16:9` 宽幅贴在 `1080×1920` 中央防裁切；
- 配合竖屏版 MyGo 包装片段（`1080×1920`）与 `y: 0.21–0.22` 顶部安全区标题；
- 经 `gocut peek frame -safe-zones` 核对避开右侧互动栏与底部 20% 文案区后导出：
```powershell
gocut export -preset social -normalize -out dist/showcase-9x16.mp4 showcase-9x16.gocut
```
