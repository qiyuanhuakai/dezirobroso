# MyGo Render 绘画视频动态图形配方

用 **MyGo Render**（`github.com/egoist/mygo` 的 `render` 插件）把绘画视频的片头、色卡、线稿↔完稿对比划像、章节标牌和画廊装裱片尾写成纯 Go 程序，由 GPU 矢量渲染并编码为无损/高码率 MP4，再交给 GoCut 与 Dezirobroso 回放母带总装。

> 模板工程参考仓库内 `out/_mygo-render-skill/template`（或 `github.com/egoist/mygo` 的 `examples/render`）。所有文字与参数必须由代码直接读取 Dezirobroso 工程文件（`project.json`、`timeline.json`、`cues.json`），**严禁手写编造数字**。

---

## 一、从 Dezirobroso 工程读取真实元数据

在你的 MyGo Render 视频程序里，先写一个轻量加载器，把作品名、画布尺寸、配色令牌 `brief.palette`、图层数、笔触数与时间线阶段一次性读进来：

```go
type ArtworkMeta struct {
	Title      string
	Subtitle   string
	CanvasW    int
	CanvasH    int
	LayerCount int
	MarkCount  int
	Palette    []PaletteSwatch // 来自 project.json 的 brief.palette
}

type PaletteSwatch struct {
	Name string
	Hex  string
}
```

读取来源：
- `PROJECT/project.json`（或最新版本 `PROJECT/revisions/<current>.json`）：`canvas`、`layers`（过滤 `hidden` / `reference_only` 统计有效绘制层数与总 `marks` 数）、`brief.palette`（提取前 5–7 个命名主色作为色卡）。
- `assets/cues.json`：读取各阶段标签与时长，用于章节编号与尾声数据展板。
- 图像素材：`assets/lineart.png`（纯线稿，2×）、`assets/final.png`（成稿，2×），用 `ui.ImageFile(path)` 载入并保持同画布坐标系。

---

## 二、五套高复用动态图形片段配方

每个片段都可以作为独立 `render.Composition`（或同一程序用 `-clip hook|palette|compare|slate|outro` 切换）渲染为 `1920×1080`（横屏）或 `1080×1920`（竖屏）、`60 fps` MP4，再导入 GoCut 拼装。

### 配方 1 · 黄金 3 秒开场 Hook 卡（`gfx-hook.mp4`，3.0s）

- **设计目标**：前 0.3s 直接抓住注意力，拒绝白纸开场。
- **视觉构成**：
  - 背景：与绘画母带一致的暖纸底 `#f7f2e6`（或暗夜画作配深墨底 `#111318`），避免切换时色温割裂。
  - 主视觉：`final.png` 全幅高光裁切区，通过 `s.Pose` 在 `0..3.0s` 内做柔和缩放 `1.28 → 1.12` + 微幅平移，利用 `s.ClipInset` 在 `0..0.45s` 用 `outExpo` 丝滑揭幕。
  - 排版（`editorial` 风格）：左上或左下叠加半透明磨砂标签或简洁细线题名（`v.head` 从遮罩升起），附一行克制副标：`1200×900 · 24 LAYERS · 518 STROKES`（全部来自 `ArtworkMeta`）。
- **核心代码片段**：
```go
func hookView(f *render.Frame, meta ArtworkMeta, finalImg string) ui.View {
	return ui.Stack(
		ui.Box().Style(s.Bg(paperBg)),
		ui.ImageFile(finalImg).Style(
			s.Fit(s.FitCover),
			s.Dynamic(func() s.Attr {
				t := f.Seconds()
				p := clamp01(t / 3.0)
				reveal := outExpo(clamp01(t / 0.45))
				return s.All(
					s.ClipInset(s.Inset{Bottom: 1.0 - reveal + 0.001}), // 避免全零被忽略
					s.Pose(s.Transform{
						Scale:   1.28 - 0.16*inOutCubic(p),
						OffsetY: -24 + 24*inOutCubic(p),
						OriginX: s.Frac(0.5),
						OriginY: s.Frac(0.42),
					}),
				)
			}),
		),
		// 底部渐变暗角/暖纸条保证标题清晰可读
		titleOverlay(f, meta.Title, fmt.Sprintf("%dx%d · %d LAYERS · %d STROKES",
			meta.CanvasW, meta.CanvasH, meta.LayerCount, meta.MarkCount)),
	)
}
```

### 配方 2 · 动态调色板色卡（`gfx-palette.mp4`，2.5s）

- **设计目标**：插在「线稿结束 → 底色开始」之间，既给观众视觉喘息，又用极高设计感展示作品的色彩系统。
- **视觉构成**：
  - 暖纸底上横向排布 `5–7` 张修长色卡，每张卡片错峰 `0.09s`（`outExpo` 向上弹起展开），底部用等宽字体 `Geist Mono` 显示 `brief.palette` 令牌名与 `#RRGGBB` 十六进制色值。
  - 顶部极简页眉：`02 / COLOR PALETTE`。
  - 结尾 `2.15..2.5s` 整组色卡轻快向右收拢，完美衔接 GoCut 的 `wipe-right` 进入上色阶段。
- **数据来源**：直接遍历 `meta.Palette[:min(len(meta.Palette), 7)]`；若工程未定义 `brief.palette`，则从 `final.png` 统计主色（或显式传入色值数组）。

### 配方 3 · 线稿 ↔ 完稿弹性划像对比（`gfx-compare.mp4`，2.5s）

- **设计目标**：放在完稿定格与 2.5D 拆层爆炸之间，制造最经典的「草稿/线稿一秒变成品」视觉爽点。
- **视觉构成**：
  - 底层居中放 `lineart.png`（严格与 `replay-master.mp4` 同等缩放比例和居中位置，保证切进来无跳位！）。
  - 顶层在**完全相同的几何框**里放 `final.png`，绑定 `s.ClipInset(s.Inset{Right: 1.0 - w + 0.001})`，其中 `w` 按时间曲线先 `0.0 → 1.0`（`0.25..1.45s`，`inOutCubic`），略停顿后再轻轻微回弹或全幅锁定。
  - 随 `w` 同步移动一条 `2px` 细光分割线 + 顶部小徽标 `LINEART | FINAL`，高级感瞬间拉满。
- **关键对齐规则**：
  - `lineart.png` 与 `final.png` 必须由同一版本的 `dezirobroso render -mode lineart -scale 2` 与 `export -format png -scale 2` 导出，像素宽高 100% 相同，划像时线稿与成稿才不会有哪怕 0.5px 错位！

### 配方 4 · 极简章节标牌（`gfx-slate.mp4`，1.5–1.8s，用于 90s+ 中长片）

- **设计目标**：大型作品多幕切换时给观众清晰的阶段预期（`01 LINEART` / `02 COLOR & LIGHT` / `03 2.5D BREAKDOWN` / `04 LIVE MOTION`）。
- **风格**：采用 `editorial` 纸面 + 一条从左到右抽出的主题强调细线 + 大号序号 + 中英文短标，绝不使用厚重阴影、发光或喧宾夺主的杂色。

### 配方 5 · 画廊装裱片尾（`gfx-outro.mp4`，3.5–4.5s）

- **设计目标**：让作品以「可收藏艺术品」的姿态收尾，提升点赞/收藏意愿。
- **视觉构成**：
  - 左侧（横屏）或上方（竖屏）：`final.png` 装入暖白细卡纸画框（带轻柔落影与极细内衬边），做微弱 3D 缓慢归正（`Perspective: 2400`，`RotateY: -6° → 0°`）。
  - 右侧（横屏）或下方（竖屏）：美术馆展签式排版——作品名、创作参数清单（画布分辨率、有效图层数、总笔触数、是否含 Inochi2D 动态部件/参数）、底部一行工具与署名。

---

## 三、MyGo Render 1.0 API 必守避坑清单

1. **`View` 只执行一次，动画必须走绑定**：所有随时间变化的属性写在 `s.Dynamic`、`ui.Text(func() string { ... })` 和 `ui.Show` 里；禁止使用 `ui.Animate`、`time.Now()` 或在 `View` 构建时做静态 `if/switch`。
2. **变换与裁剪边界值**：
   - `s.Pose` 内部永远按「位移 → 旋转 → 缩放」顺序执行；`Scale: 0` 会被视作 `1`，隐藏元素请用 `Scale: 0.0001` 或 `Opacity: 0` / `ui.Show`。
   - `s.ClipInset` 四个字段全为 `0` 时表示「不裁剪」，完全裁掉时给其中一边 `+ 0.001`。
3. **中文字体排版**：
   - Windows 上注册系统字体（如 `Microsoft YaHei UI` / `Source Han Sans SC` / `Noto Serif SC`），中文 run 保持 **零字距（`tracking = 0`）**，英文/数字与中文分开设置字体以避免混排基线错位。
4. **Windows GPU 与并行度**：
   - 混合显卡笔记本给渲染二进制配置高性能 GPU 偏好（`HKCU\Software\Microsoft\DirectX\UserGpuPreferences`），避免回退到核显。
   - 高分辨率渲染用 `-j 8` 一类的保守并发数，避免高并发显存溢出。
5. **先看联系表再整段导出**：
   - 渲染前先出关键帧静帧验收构图与文字留白：
     ```powershell
     .\bin\gfx.exe -clip palette -blur 0 -stills 0,30,60,110,145 -o out/stills
     ffmpeg -y -loglevel error -i out/stills/f_%04d.png -vf "scale=480:-1,tile=5x1" out/sheet.jpg
     ```
   - 渲染完再用 `ffprobe` 校验帧率（须与 GoCut 工程 FPS 一致，如 `60 fps`）和像素格式（`yuv420p`）。
