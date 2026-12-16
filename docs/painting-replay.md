# Dezirobroso 绘画回放与 2.5D 拆层爆炸

Dezirobroso 内置原生**可回放绘画（Replayable Painting）**引擎：无需录制屏幕或额外维护视频工程，直接基于分层原稿的矢量/笔压/排线/干笔图元与工作区历史日志，实时预览并导出高质量绘画过程视频与**画完后 2.5D 拆层爆炸（Layer Explode）**尾声。

## 核心能力与架构

整个回放管线完全独立于像素动画模块，按严格无环依赖分层：

| 层级 | 模块 | 职责 |
| --- | --- | --- |
| 渐进渲染 | `internal/pilot/progressive.go` | 按 `[0, 1]` 进度绘制每条 `Mark` 与 `Guide`（均匀描边、笔压曲线弧长推进、排线逐条、干笔粒子、软边方向扫刷、遮罩裁剪），同时严格保持自底向上的图层合成顺序，并内置二级会话缓存。 |
| 历史记录 | `internal/workspace/timeline_history.go` | 在 `Init`、`Commit`、`Restore` 时原子追加 `<project>/timeline/history.jsonl`，不改动 `project.json`、`revisions/` 或像素哈希；尾行损坏时自动修复，缺失时优雅回退到版本链差分。 |
| 时间线与拆层 | `internal/timeline/` | `painting-timeline.json`（`dezirobroso-painting-timeline-v1`）编排器（焦点优先落笔、连笔近邻流向、自适应阶段配额、长短笔速率分配）、历史/版本构建器、`PlaybackEngine`、全视口 2.5D 拆层爆炸渲染器与流式 RGBA→FFmpeg MP4 导出器。 |
| 多端入口 | `cmd/dezirobroso/painting_timeline.go`<br>`desktop/mygo/painting_replay.go`<br>`pilot/agent_workbench.py` | CLI 子命令（`painting-timeline`、`painting-replay`）、桌面工作台「绘画回放」面板与本地 MCP 工具集（`workbench_replay_*`）。 |

### 三种回放模式

1. **`composed`（编排回放）**：针对单个保存版本自动编排接近画师作画直觉的落笔顺序——构图辅助线 → 脸/眼/发/衣/臂手/道具/背景的焦点优先线稿 → 底色 → 阴影与纹理 → 高光与氛围 → 辅助线淡出完稿。
2. **`history`（真实历史）**：读取 `timeline/history.jsonl` 回放真实的增笔、修改、删笔（如清理草稿线）与版本恢复过程。
3. **`revision`（版本演进）**：按工作区保存的版本号序列（如 `r001` → `r008`）逐版过渡展示阶段性成果。

### 2.5D 拆层爆炸尾声（`-explode`）

开启 `-explode` 后，视频在完稿画面短暂定格，随后无缝展开为 2.5D 悬浮图层栈：

- 支持三种风格：`isometric`（等轴 2.5D，默认）、`horizontal`（水平扇展）、`cascade`（斜向层叠）。
- **全视口宽屏扇展**：输出 `1920×1080` 等宽屏视频时，绘画阶段居中贴合原画，拆层阶段直接利用整个宽屏画幅横向展开，不裁剪在原画窄框内。
- **四段式节奏**：平滑展开 → 赛璐珞波浪巡检（逐层轻抬并点亮细框高光）→ 合拢复原（`-explode-reassemble=true`）→ 完稿定格。
- **零像素偏差保证**：完稿定格与合拢复原后的 `t=1.0` 画面与 `dezirobroso export -format png` 逐像素完全一致。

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

# 4. 导出 1080p 30fps H.264 MP4
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 `
  -matte '#f7f2e6' -crf 16 -out replay.mp4 PROJECT
```

## 桌面工作台与 MCP

- **桌面工作台**：打开绘画工程后，点击顶栏 **绘画回放**（或在启动命令行传入 `-replay`）进入回放面板，返回画稿无需重新加载工程。面板提供：
  - 底部进度滑杆、播放/暂停、逐笔步进（`上一笔`/`下一笔`）、倍速选择（`0.5×`–`8×`）与实时时间码。
  - 右侧「阶段」（含 `拆层爆炸` 一键跳至峰值预览）、「图层」（自由勾选过滤与重置）与「时间线」（构图辅助线、总时长、重叠比例、「画完后拆层爆炸」风格/时长/合拢复原、载入与保存 `painting-timeline.json`）。
  - 异步独立引擎导出 MP4（支持原画 / 720p / 1080p 预设与随时取消）。
- **MCP 工具**：
  - `workbench_replay_timeline`：生成时间线与可选 Cue 表。
  - `workbench_replay_history`：读取原始历史日志（`raw=True`）或编译历史时间线。
  - `workbench_replay_frame`：按 `progress` 或 `at` 渲染单帧 PNG（支持 `resolution` 宽屏拆层检查）。
  - `workbench_replay_export`：导出 MP4 视频。
- **Agent Skill**：制作完整过程展示视频与规避常见美术/工程问题，使用 [`$dezirobroso-replay`](../skills/dezirobroso-replay/SKILL.md)。

## 开发与创作中总结的典型问题

1. **线色错位与图层拆分误区**：填充与描边未共用控制点容易露白；把 `*-paint` 和 `*-line` 拆成不同图层会导致 2.5D 拆层出现无面色块和空壳线框。应保持每个语义部件自包含三阶段笔画。
2. **多图层 2.5D 叠加发灰**：早期在卡面内叠阴影与固定强度玻璃光会让 15+ 层叠加变雾。改为仅卡外投影、按层数反比衰减磨砂高光后，20 层展开依然通透锐利。
3. **落笔节奏失衡**：早期按均匀时长切分并截断短笔，造成碎笔拖沓、主轮廓过快，且手臂/手部被误归入背景优先级。引入自适应阶段配额、弧长比例变速和臂手语义分组后，整体观感接近真人作画。
4. **工程并发与编码边界**：FFmpeg 读取 `pipe:0` 时禁止传入 `-nostdin`；后台 MP4 导出必须实例化隔离的 `PlaybackEngine` 并正确清理取消状态；桌面面板中显式 `0` 重叠需映射为 `-1` 避免回退到默认重叠值。
