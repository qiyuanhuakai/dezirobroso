---
name: dezirobroso-soundtrack
description: 为 Dezirobroso 拆层绘制视频配乐——用内置确定性合成器按时间线阶段与拆层节点生成配乐、混入外部音轨、校验音画同步与电平。触发词：配乐、背景音乐、BGM、音轨、soundtrack、给视频加音乐。
---

# 拆层绘制视频配乐

给 `dezirobroso painting-replay` 导出的绘画过程 + 2.5D 拆层爆炸视频配上与画面同步的音乐。配乐完全由工具内合成（纯 Go、无外部素材、无版权风险），也可以换成你自己的音轨。

## 三个入口

| 命令 | MCP 工具 | 用途 |
| --- | --- | --- |
| `painting-soundtrack synth -timeline timeline.json -out music.wav` | `workbench_soundtrack(action="synth", timeline=...)` | 读时间线，合成与阶段、拆层节点对齐的确定性配乐（16-bit PCM 立体声 WAV）。 |
| `painting-soundtrack mux -video in.mp4 -audio music.wav -out out.mp4` | `workbench_soundtrack(action="mux", video=..., audio=...)` | 把任意音频混入已导出的 MP4：视频流原样复制，音频自动裁剪/补齐到视频长度。 |
| `painting-replay ... -music music.wav` | `workbench_replay_export(..., music=..., music_gain=...)` | 导出视频时一键混流，省掉单独 mux。 |

前置条件：PATH 中有 `ffmpeg` 与 `ffprobe`（与导出 MP4 的要求一致）。

## 配乐结构（跟着时间线走）

| 时间线段落 | 音乐处理 |
| --- | --- |
| 每个绘画阶段（`guides` → `highlights`） | 一个和弦（I–vi–IV–V 循环），铺底 pad 随阶段推进渐强，阶段起始敲一记钟音，阶段内稀疏琶音。 |
| `reveal`（辅助线淡出 + 成图） | 回到主和弦 + 钟音，作为收束。 |
| `explode_start`（开始拆层） | 上行 riser（噪声扫频 + 滑音）推向峰值。 |
| `explode_peak`（拆层展开峰值） | 宽和弦冲击 + 高音钟声闪烁。 |
| `explode_reassemble`（合层归位） | 下行五声音阶，落回主音。 |
| 每一笔 `mark_draw` / `guide_draw` | 一段极轻的笔触噪声（`-brush`，默认开，可用 `-brush=false` 关）。 |

换时间线就必须重新合成：配乐是按阶段与拆层节点生成的，改了阶段时长或拆层时长，旧配乐会错位。

## 常用命令

```powershell
# 1. 默认氛围配乐（D 大调、56 BPM、带极轻笔触声）
dezirobroso painting-soundtrack synth -timeline timeline.json -out music.wav -overwrite

# 2. 更轻快、更像速写：更密的琶音 + 更明显的笔触声
dezirobroso painting-soundtrack synth -timeline timeline.json -out music.wav -style sketch -key A -minor -seed 42 -overwrite

# 3. 导出视频时直接带配乐
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 `
  -matte '#f7f2e6' -crf 16 -music music.wav -overwrite -out showcase.mp4 PROJECT

# 4. 或者先导出无声版，再用 mux 混入（可换成自己的音轨）
dezirobroso painting-soundtrack mux -video showcase.mp4 -audio my-track.mp3 -out showcase-music.mp4 `
  -fade-in 300ms -fade-out 2s -overwrite
```

## 参数速查

`synth`：

- `-style ambient|sketch`：默认 `ambient`；`sketch` 琶音密度翻倍、笔触声更明显。
- `-key NOTE`（默认 `D`）、`-minor`：调性与大小调。
- `-seed N`：随机种子，**同种子同时间线必出同一条配乐**（可复现）。
- `-gain F`（默认 0.55）、`-brush-gain F`（默认 0.06）：总音量与笔触声音量。
- `-tempo F`（默认 56）：琶音每分钟音符数，越低越疏。
- `-brush=false`：关掉笔触噪声，只留音乐。
- `-sample-rate N`（默认 44100）。

`mux`：

- `-gain F`：混入时再调音量（0 表示保持原电平）。
- `-fade-in` / `-fade-out`：音频淡入淡出。
- 音频比视频长会被裁到视频长度，比视频短会补静音，输出时长始终等于视频。

## 验收清单

1. `ffprobe -v error -show_entries stream=codec_type,codec_name,duration -of json out.mp4`：必须有 video + audio 两条流，且时长一致。
2. `ffmpeg -hide_banner -i music.wav -af volumedetect -f null -`：看 `mean_volume`（默认参数约 −21 dB，−24 ~ −16 dB 为宜）与 `max_volume`（应低于 −1 dB，避免削波）。
3. 听一遍关键节点：拆层开始有上扬、峰值有冲击、合拢有下行收束。
4. 确认配乐与成片用的是同一份 `painting-timeline.json`。

## 常见问题

- **`-music` 报 E_SCHEMA**：`-music` 只用于视频导出，不能和 `-at` / `-progress` 单帧模式一起用。
- **配乐太满/太吵**：默认音色已调柔（总音量 0.55、琶音 56 BPM、笔触声 0.06 且做了低通）。还嫌吵就继续降 `-gain 0.4`、加 `-tempo 44`，或 `-brush=false` 只留音乐。
- **配乐太单薄**：换 `-style sketch`、提高 `-tempo`、加 `-brush-gain 0.15`，或升 `-gain`。
- **想要真实乐器或 AI 生成的曲子**：先用外部工具生成音频，再 `painting-soundtrack mux -audio`；注意节点对齐——若曲子长度与视频不同，用 `-fade-out` 收尾，或按 `cues.json` 里的 `explode_start` / `explode_peak` 时间点挑曲子。
- **重复合成结果不一致**：检查是否固定了 `-seed`；默认种子为 7。

## 与其他 skill 的关系

先用 [`dezirobroso-replay`](../dezirobroso-replay/SKILL.md) 产出分层原稿、时间线与成片，再用本 skill 配乐。