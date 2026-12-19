---
name: dezirobroso-edit
description: 绘画分层过程与 2.5D 拆层视频的导演剪辑、动态包装与混合配乐总装工作流：结合 Dezirobroso（无损回放母带、Inochi2D 动态、Cue/拟音轨）、MyGo Render（代码转矢量动态图形片头/色卡/划像对比/装裱片尾）与 GoCut（节拍分析、关键帧运镜特写、变速曲线、转场调色、双轨混音与横竖双版导出），输出「横屏详展版（16:9，长时长每步清晰）」与「竖屏快剪版（9:16，短时长高密快过）」两类成片。触发词：剪辑、视频包装、运镜、卡点、片头片尾、色卡动画、GoCut、MyGo Render、横屏版、竖屏版、让绘画视频不单调。
---

# 绘画过程视频导演剪辑与包装工作流

单条 `dezirobroso painting-replay` 是**高保真过程母带**，而不是最终发布成片。直接把固定机位、匀速播放、纯合成配乐的回放发出去，观众前几秒看不到成稿魅力、全程缺乏景别变化与情绪起伏，很容易在几秒内划走。

本技能建立 **Dezirobroso（母带与动态）→ MyGo Render（矢量包装）→ GoCut（剪辑总装）** 三段式工作流，只聚焦两类高频发布形态：
1. **横屏详展版（16:9）**：时长不设上限（按画作复杂度自然展开，如 90–180s+），**每一步绘制都清晰可读**，适合 B 站 / YouTube / 作品集深度观赏；
2. **竖屏快剪版（9:16）**：时长较短（约 **35–55s**），高倍速过铺垫、重点特写与高潮卡点紧凑直给，适合抖音 / 小红书 / B 站竖屏 / Shorts。

- 两种形态的结构蓝图、动态图前置策略与运镜变速规范见 [叙事蓝图与节奏规范](references/narrative-blueprints.md)
- 代码驱动的片头、色卡、线稿对比划像与展框片尾模板见 [MyGo Render 动态图形配方](references/mygo-graphics-recipes.md)
- GoCut 多轨剪辑、踩点对齐、关键帧运镜与混音批处理见 [GoCut 总装与导出手册](references/gocut-assembly-playbook.md)

---

## 一、三工具分工

| 环节 | 工具 | 负责产出 |
| --- | --- | --- |
| **1. 过程母带、动态与拟音** | **Dezirobroso** | ① 高清无声回放母带（`replay-master.mp4`，带 `-cursor`、`-explode`，横屏详展省略 `-duration` 让编排器按画面自然推算每步时长）<br>② Inochi2D 动态素材（已有 `.inp` / `motion.mp4` 时，用于**前置充分展示**与**拆层合拢后无缝复活**）<br>③ 确定性时间表与节点（`timeline.json`、`cues.json`）及同坐标静帧（`lineart.png`、`final.png`）<br>④ 阶段同步的无调性程序化拟音轨（`foley.wav`：`painting-soundtrack synth -style foley`） |
| **2. 平面包装与数据可视化** | **MyGo Render**（Go 代码转视频） | ① 动态开场题名卡 / 透明叠标（与前置动态展示衔接）<br>② 自动读取 `brief.palette` 的动态色卡过场<br>③ 同坐标 `lineart.png ↔ final.png` 弹性划像对比<br>④ 极简章节过场与画廊装裱片尾（全部尺寸/图层/笔触数直接读 `project.json`） |
| **3. 剪辑总装与多平台交付** | **GoCut**（CLI / MCP / 桌面） | ① 纯音乐节拍分析（`gocut analyze --beats`）<br>② 切片、变速节奏与卡点衔接<br>③ 关键帧推拉摇移特写（眼部/角色/核心光源/细节）<br>④ 克制转场、微光效与安全区字幕<br>⑤ **纯音乐主轨 + 程序化 `foley.wav` 双轨混音**<br>⑥ 16:9 横屏详展版 + 9:16 竖屏快剪版响度标准化导出 |

---

## 二、核心结构：动态图前置充分展示 + 五幕情绪曲线

Dezirobroso 的分层原稿大量都带有 **Inochi2D 动态版本**。判断工程是否存在动态版本（`.inp` / `motion.mp4`）是剪辑的第一步：

1. **第一幕 · 前置成品展示（Opening Showcase）**：**绝不从白纸开始**。
   - **动态图（有 Inochi2D 动画时，默认优先）**：给足充分时长让观众真正看清「画作是活的」——**横屏详展版给 8–12 秒**（完整播完一轮呼吸/游动/光束循环 + 轻题名入画），**竖屏快剪版给 4–6 秒**（展示最吸睛的动态高光局部与完整动态形态），再平滑切回「从零开始分层绘制」；
   - **静态图（尚无动态版本时）**：用 3–4s MyGo Render 成稿高光局部推镜片头开场。
2. **第二幕 · 构图与线稿（Lineart）**：横屏详展保持 `1.0×–1.3×` 让每笔结构与连笔清晰可见；竖屏快剪拉到 `3×–4.5×` 利落推进。线稿收笔后切入 MyGo Render **动态色卡展开卡（2–3s）** 作为呼吸点。
3. **第三幕 · 铺色、光影与焦点呈现（Color & Render）**：铺底色与全局光影段保持 `scale: 100` 全景让观众随时看清画笔走向；**仅当 `timeline.json` 中某段连续 ≥ 4s 的活跃笔触均收敛在同一局部时**才在绘画段推镜，否则把大特写巡礼留给**成稿定格 / 前置与尾声动态段**，彻底避免画笔飞出被放大区域。横屏详展保持原速让每层变化清晰，竖屏快剪高倍速过铺底、在收尾高光处适度减速。
4. **第四幕 · 线稿↔完稿对比与 2.5D 拆层高潮（Compare & Explode）**：完稿定格 → 插入 2–2.5s MyGo Render **线稿↔完稿弹性划像对比** → 踩中纯音乐重拍进入 **2.5D 拆层爆炸（`explode_start` → `explode_peak` → `explode_reassemble`）**，程序化 `air_riser` + `sub_impact` 配合纯音乐副歌推向全片高潮。
5. **第五幕 · 再次活起来与画廊装裱收尾（Live Payoff & Outro）**：拆层合拢后，动态图无缝回到 **3–6s Inochi2D 动态呼吸**（首尾呼应「从画到活」），最后落版 MyGo Render **画廊装裱片尾（3–4s）**，展示作品名、画幅、图层数、总笔触数（及动态部件/参数数）。

---

## 三、混合配乐方式：程序化音轨叠加纯音乐音轨

采用 **双轨叠层（Hybrid Scoring）**：
- **底层 · 纯音乐情绪主轨（Instrumental BGM）**：按画作题材挑选无版权/已授权纯音乐（如星海/奇幻用空灵钢琴与弦乐氛围、古风用笛箫古筝、日常治愈用轻钢琴/Lo-Fi），负责全片情绪与节奏骨架。
- **表层 · Dezirobroso 无调性程序化音轨（`style="foley"`）**：严格按 `timeline.json` 生成铅笔沙沙声、水彩刷扫声、高光点彩、纸页翻动与拆层气浪/次低音冲击，**零调性冲突**，永不与外部纯音乐打架。
- **防变速漂移铁律**：把 `foley.wav` 用 `dezirobroso painting-soundtrack mux` 零重编码封装进无声回放母带（`replay-master-with-foley.mp4`），再导入 GoCut 切片与变速——程序化拟音自动跟随画面变速永不错位，同时在 GoCut 中与 `music.set` 纯音乐主轨完全独立调节音量！

---

## 四、端到端执行清单

```powershell
# 1. Dezirobroso 产出：同坐标线稿/成稿 + 自动节奏时间线（省略 -duration 保证每步清晰）+ 60fps 母带 + foley.wav
dezirobroso render -mode lineart -scale 2 -out assets/lineart.png PROJECT
dezirobroso export -format png -scale 2 -out assets/final.png PROJECT
dezirobroso painting-timeline generate -mode composed -overlap 0.18 `
  -cursor -cursor-style brush -cursor-scale 1.0 -cursor-trail=true `
  -explode 10s -explode-style isometric -explode-reassemble=true `
  -out assets/timeline.json -cues-out assets/cues.json PROJECT
dezirobroso painting-replay -timeline assets/timeline.json -fps 60 -resolution 1080p -scale 2 `
  -gpu auto -hw-encode auto -matte '#f7f2e6' -crf 14 -overwrite -out assets/replay-master.mp4 PROJECT
dezirobroso painting-soundtrack synth -style foley -timeline assets/timeline.json -seed 7 -out assets/foley.wav -overwrite
dezirobroso painting-soundtrack mux -video assets/replay-master.mp4 -audio assets/foley.wav -overwrite -out assets/replay-with-foley.mp4

# 2. MyGo Render 产出横屏（1920x1080）与竖屏（1080x1920）矢量包装片段：
#    gfx-title / gfx-palette / gfx-compare / gfx-outro（配方见 references/mygo-graphics-recipes.md）

# 3. GoCut 分别装配：
#    - showcase-16x9.gocut（横屏详展版：8-10s 前置动态展示 + 原速清晰每步过程 + 特写 + 对比 + 拆层 + 结尾动态与展框）
#    - showcase-9x16.gocut（竖屏快剪版：4-6s 前置动态展示 + 高倍速过线稿铺底 + 核心特写 + 对比 + 拆层 + 装裱收尾）
gocut analyze -beats -loudness showcase-16x9.gocut
gocut apply -file edit-16x9.json showcase-16x9.gocut
gocut peek frame -at 4s -safe-zones -out check/16x9-opening.png showcase-16x9.gocut
gocut export -preset anywhere -normalize -out dist/showcase-16x9.mp4 showcase-16x9.gocut
```

---

## 五、剪辑审美与交付硬门禁

- **画作原色保真**：全片默认 `look: ""`，严禁叠加破坏画风的 `glitch`/`vhs`/`rgbsplit`；仅允许在 `reveal` / `explode_peak` 处用 0.6–1.0s 极轻 `lightleak`/`glow`（`intensity <= 0.22`）。
- **画笔严守画布内**：确保使用新版 `dezirobroso`（画笔光标与拖尾已严格裁切在画布矩形内，满出血笔触绝不跑到宽屏留白里画空气）。
- **视觉安全区验收**：横竖两版都必须用 `gocut peek frame --safe-zones` 抽检前置动态展示、色卡、局部推镜特写、划像对比、拆层峰值与片尾装裱；竖屏 `9:16` 须避开右侧互动栏与底部文案区。
- **双轨响度与笔触音量克制验收**：`ffprobe` 核对分辨率/帧率/双流时长一致；成片响度落在 `−15 ~ −13 LUFS`，峰值低于 `−1 dBTP`。**笔触拟音必须温柔克制地垫在纯音乐下方**（`foley` 默认 `-brush-gain 0.09`，GoCut 绘画切片设为 `volumeDB: -4.0 ~ -2.5`、纯音乐 `-1.5 ~ -1.0` 且 `duck: false`），仅在 2.5D 拆层段略提至 `+1.0 ~ +2.0 dB` 凸显气浪与次低音冲击，确保旋律连贯不刺耳。
