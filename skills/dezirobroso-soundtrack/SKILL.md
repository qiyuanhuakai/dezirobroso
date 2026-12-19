---
name: dezirobroso-soundtrack
description: 为 Dezirobroso 拆层绘制视频配乐——支持「程序化拟音/节点音轨（foley）叠加外部纯音乐音轨（mix）」混合配乐、内置确定性合成器（ambient/sketch/foley）、混流进 MP4（mux）以及音画同步与响度验收。触发词：配乐、背景音乐、BGM、音轨、soundtrack、拟音、foley、叠加纯音乐、给视频加音乐。
---

# 拆层绘制视频配乐（含混合双轨配乐）

给 `dezirobroso painting-replay` 导出的绘画过程 + 2.5D 拆层爆炸视频配上声画同步的声音。

相比纯程序化合成（旋律感染力有限）或单贴一首纯音乐（丢失笔触与拆层物理反馈），**推荐采用「程序化音轨叠加纯音乐音轨」混合配乐**：用外部纯音乐承载情绪和旋律骨架，用 Dezirobroso 的无调性 `foley` 程序化音轨提供与每一笔、每个阶段和拆层峰值毫秒对齐的物理触感与冲击力。

## 四个入口

| 命令 | MCP 工具 | 用途 |
| --- | --- | --- |
| `painting-soundtrack synth -timeline timeline.json -style foley\|ambient\|sketch -out track.wav` | `workbench_soundtrack(action="synth", ...)` | 读时间线，合成确定性音轨（16-bit PCM 立体声 WAV）。`foley` 为**无调性纯拟音/节点音效层**，专供叠加任意纯音乐使用，绝不抢调。 |
| `painting-soundtrack mix -bgm music.mp3 -overlay foley.wav -out hybrid.wav` | `workbench_soundtrack(action="mix", ...)` | 把外部纯音乐与程序化音轨叠加为立体声母带，支持独立增益、BGM 偏移对点（`-bgm-offset`）、循环（`-bgm-loop`）、侧链闪避（`-duck`）与 `-14 LUFS` 响度标准化（`-normalize`）。 |
| `painting-soundtrack mux -video in.mp4 -audio audio.wav -out out.mp4` | `workbench_soundtrack(action="mux", ...)` | 把任意音频混入已导出的 MP4：视频流原样复制，音频自动裁剪/补齐到视频长度。 |
| `painting-replay ... -music audio.wav` | `workbench_replay_export(..., music=..., music_gain=...)` | 导出视频时一键混流，省掉单独 mux。 |

前置条件：PATH 中有 `ffmpeg` 与 `ffprobe`（与导出 MP4 的要求一致）。

## 三种合成风格与时间线结构

### 1. `foley`（推荐叠加纯音乐使用：无调性物理拟音 + 电影级节点音效）

| 时间线段落 / 笔画阶段 | 程序化声音处理（零调性冲突） |
| --- | --- |
| `guides` / `structure` / `lineart` 每一笔 | 清脆铅笔/针管笔纸面摩擦颗粒（1.5–3.8 kHz 带通 + 纸纹微调制），随机立体声声像。 |
| `base_fills` / `shadows` 每一笔 | 柔和湿润的水彩/宽笔刷扫声（420–1450 Hz 暖频段）。 |
| `textures` / `highlights` / `variants` 每一笔 | 细腻点彩与高音空气微光质感（2.4–5.4 kHz）。 |
| 绘画阶段切换 | 柔和纸张翻动 / 轻空气掠过（`stageSwish`）。 |
| `reveal`（辅助线淡出 + 成图） | 清脆微快门瞬态 + 温暖立体声空气绽放（`reveal_bloom`）。 |
| `explode_start`（开始拆层） | 无调性带通气浪上扬 + 低频暗涌推向峰值（`air_riser`，自动兼容 `sweep` 与 `isometric` 阶段比例）。 |
| `explode_peak`（拆层展开峰值） | 电影级低频次低音下潜冲击（75→34 Hz，不带旋律音高）+ 赛璐珞卡扇展空气爆发（`sub_impact`）。 |
| `explode_reassemble`（合层归位） | 反向空气回吸 + 合拢瞬间磁吸锁定清脆回弹（`lock_reassemble`）。 |

### 2. `ambient` / `sketch`（零外部素材的独立确定性纯合成配乐）

| 时间线段落 | 音乐处理 |
| --- | --- |
| 每个绘画阶段（`guides` → `highlights`） | 一个和弦（I–vi–IV–V 循环），铺底 pad 随阶段推进渐强，阶段起始敲一记钟音，阶段内稀疏琶音（`sketch` 密度翻倍）。 |
| `reveal`（辅助线淡出 + 成图） | 回到主和弦 + 钟音，作为收束。 |
| `explode_start` / `explode_peak` / `explode_reassemble` | 上行 riser → 宽和弦冲击 + 高音钟声闪烁 → 下行五声音阶落回主音。 |
| 每一笔 `mark_draw` / `guide_draw` | 一段极轻的笔触噪声（`-brush`，默认开，可用 `-brush=false` 关）。 |

> 换时间线就必须重新合成：程序化音轨严格按阶段与拆层节点生成，改了阶段时长或拆层时长，旧音轨会错位。

## 常用命令

```powershell
# 【方案 A · 推荐】纯音乐叠加程序化 foley 拟音轨（Dezirobroso 一键直出母带）
# 1. 按时间线合成无调性物理拟音 + 拆层冲击轨
dezirobroso painting-soundtrack synth -timeline timeline.json -style foley -seed 7 -out foley.wav -overwrite

# 2. 将外部纯音乐与 foley.wav 叠层混音：
#    -bgm-offset 用于把纯音乐副歌/重拍对准 cues.json 里的 explode_peak
#    -duck 0.35 在拆层冲击与关键转折时自动轻微闪避 BGM，让音效穿透又不打断旋律
#    -normalize 将总响度拉齐到平台标准 -14 LUFS
dezirobroso painting-soundtrack mix -bgm piano-bgm.mp3 -overlay foley.wav `
  -bgm-gain 0.78 -overlay-gain 1.0 -bgm-offset 14.5s -bgm-loop -duck 0.35 `
  -fade-in 400ms -fade-out 2s -normalize -target-lufs -14 -out hybrid.wav -overwrite

# 3. 混流进回放 MP4（或在 painting-replay 中直接 -music hybrid.wav）
dezirobroso painting-soundtrack mux -video showcase.mp4 -audio hybrid.wav -out showcase-hybrid.mp4 -overwrite

# 【方案 B · 进 GoCut 变速/多轨精剪（推荐用于正式成片）】
# 先把 foley.wav 零重编码封装进回放母带，再进 GoCut 切片变速（拟音随画面同步变速不漂移），
# 同时在 GoCut 中用 music.set 叠放外部纯音乐并做节拍对齐（详流程见 $dezirobroso-edit）
dezirobroso painting-soundtrack mux -video replay-master.mp4 -audio foley.wav -out replay-master-with-foley.mp4 -overwrite

# 【方案 C · 零外部素材纯合成】
dezirobroso painting-soundtrack synth -timeline timeline.json -style ambient -key D -seed 7 -out music.wav -overwrite
dezirobroso painting-soundtrack synth -timeline timeline.json -style sketch -key A -minor -seed 42 -out sketch.wav -overwrite
```

## 参数速查

`synth`：

- `-style ambient|sketch|foley`：默认 `ambient`；`sketch` 琶音密度翻倍；`foley` 无调性拟音/节点音效层（适合叠加外部纯音乐）。
- `-key NOTE`（默认 `D`）、`-minor`：调性与大小调（仅 `ambient`/`sketch` 使用）。
- `-seed N`：随机种子，**同种子同时间线必出同一条音轨**（可复现）。
- `-gain F`（默认 0.55）、`-brush-gain F`（默认 `0` = 随风格自动取值：`ambient`/`sketch` 为 `0.045`，`foley` 为 `0.09`）。笔触拟音定位为**纯音乐底下的轻柔触感铺垫**（绝不盖过旋律）；如仍偏响可压到 `0.05–0.07` 或在 GoCut 中把绘画切片设为 `volumeDB: -4 ~ -2.5`、拆层切片设为 `+1 ~ +2`。
- `-tempo F`（默认 56）：琶音每分钟音符数。
- `-brush=false`：关掉逐笔拟音（在 `foley` 风格下可用于只保留阶段翻页与拆层起飞/冲击/合拢音效）。
- `-sample-rate N`（默认 44100）。

`mix`：

- `-bgm FILE`（必填）：外部纯音乐主轨（支持 `.mp3`/`.wav`/`.flac`/`.m4a`/`.ogg`）。
- `-overlay FILE`（必填）：时间线对齐的程序化音轨（如 `foley.wav` 或低音量 `ambient.wav`）。
- `-out FILE`（必填）：输出混音文件（`.wav`/`.m4a`/`.aac`/`.mp3`/`.flac`）。
- `-bgm-gain F`（默认 `0.78`）、`-overlay-gain F`（默认 `1.0`）：两轨独立增益 `[0, 4]`。
- `-bgm-offset DUR`：跳过纯音乐前奏或将副歌重拍精确对准 `cues.json` 的 `explode_peak`（计算公式：`bgm_offset = BGM副歌时刻 - cues.explode_peak`）。
- `-bgm-loop`：纯音乐短于视频时无缝循环。
- `-duck F`（`[0, 1]`，默认 `0` 关；推荐 `0.25–0.40`）：侧链闪避强度，在 `overlay` 出现拆层冲击等瞬态峰值时柔和压低纯音乐并自然回弹。
- `-duration DUR`：强制输出总长（默认自动对齐 `-overlay` 时长）。
- `-fade-in` / `-fade-out`：总输出淡入淡出。
- `-normalize` / `-target-lufs F`（默认 `-14`）：EBU R128 响度标准化（未开启时仍自动过柔和软限幅 `alimiter=0.95` 防止双轨相加削波）。

`mux`：

- `-gain F`：混入时再调音量（0 表示保持原电平）。
- `-fade-in` / `-fade-out`：音频淡入淡出。
- 音频比视频长会被裁到视频长度，比视频短会补静音，输出时长始终等于视频。

## 验收清单

1. `ffprobe -v error -show_entries stream=codec_type,codec_name,duration -of json out.mp4`：必须有 video + audio 两条流，且时长一致。
2. `ffmpeg -hide_banner -i hybrid.wav -af volumedetect -f null -`：纯合成默认约 −21 dB；开启 `-normalize -target-lufs -14` 的混合成片 `mean_volume` 约 −16 ~ −13 dB、`max_volume` 低于 −1 dB，零削波。
3. 核对关键节点与听感层次：线稿段能听到克制轻柔的铅笔沙沙声、上色段转为温和笔刷声（音量始终乖乖贴在纯音乐下方，绝不刺耳抢戏）；拆层起飞有气浪上扬、峰值有次低音冲击且与纯音乐重拍契合、合拢有磁吸收束，全程无调性打架。
4. 确认程序化音轨与视频母带使用的是同一份 `painting-timeline.json`；若后续在 GoCut 做了局部变速，确保采用「先 `mux` 拟音进母带再剪辑」以保持同步。

## 与其他 skill 的关系

- 先用 [`dezirobroso-replay`](../dezirobroso-replay/SKILL.md) 产出高保真过程母带、时间线与 `cues.json`；
- 用本 skill 合成 `foley.wav` 并与纯音乐做双轨混合；
- 再用 [`dezirobroso-edit`](../dezirobroso-edit/SKILL.md) 结合 MyGo Render（片头/色卡/划像对比/装裱片尾）与 GoCut（运镜特写/变速卡点/多轨混音）完成最终发布成片。
