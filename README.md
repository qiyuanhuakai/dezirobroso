# Dezirobroso

Dezirobroso 是一个面向分层绘画、参考临摹和像素动画的工作台。桌面应用、CLI 和 Agent Skill 共用绘画引擎。

**虚拟主播模型使用 Inochi2D。** 项目中提到的「L2D 虚拟主播」沿用这条制作流程：从分层原稿建立网格和参数绑定，交付内含贴图的 `.inp` 模型。用 Inochi Creator 检查和调整绑定，用 Inochi Session 测试面捕和直播取景。

## 作品示例

### 星海鲸歌 · 分层绘画、2.5D 拆层与 Inochi2D 动态

夜空里一头母鲸带着幼鲸游过灯塔的光束，崖顶有人提灯仰望，海面漂着帆船。原稿采用 `1200 × 900` 矢量画布（2× 导出 `2400 × 1800`），由 `24` 个绘制图层、`518` 个矢量/画笔标记（含 10 条构图辅助线与 27 个配色令牌 `brief.palette`）组成。`composed` 编排回放原片总长 `111` 秒（529 个事件），依次呈现构图辅助线、轮廓结构、细节线稿、底色铺色、明暗阴影、排线与干刷质感、高光与氛围点缀 7 个阶段，成图后展开 `10` 秒等轴 2.5D 拆层爆炸并合层归位（下方为加速循环预览）。

![星海鲸歌分层绘画回放与 2.5D 拆层爆炸预览](docs/examples/sky-whale-painting.webp)

同一份 24 层原画拆分出 `67` 个运动部件并绑定 `45` 个参数（覆盖母鲸与幼鲸的游动与喷泉、极光与星芒闪烁、流星、流云、灯塔光束与海面帆船波动），经 `dezirobroso-inochi` 渲染为 `300` 帧（30 fps，10 秒无缝循环）的 Inochi2D 实时动态画面。

![星海鲸歌 Inochi2D 实时动态循环演示](docs/examples/sky-whale-motion.webp)

### 桃花精灵像素短片

沈红雪追过溪流，把种子带到草根旁种下。全片 60 秒，由 8 个分镜和 750 个原稿帧组成。背景、角色、种子和水纹分层编辑，脚步、溅水与花开的声音跟随画面时序。 [观看 2560 × 1440 有声成片](https://github.com/qiyuanhuakai/dezirobroso/releases/download/v0.2.3/peach-fairy-short.mp4)

![从桃林入场、踏石越溪，到种下种子和花枝复苏的四个镜头](docs/examples/peach-fairy-short.webp)

### 桃花精灵欢呼动作

这段 53 帧动画包含抬手、欢呼和回到站姿。用动作体检核对肩部轮廓和手袖连接，并从异常帧回到原稿修订。

![欢呼动画中不同手臂姿势的抽帧](docs/examples/peach-fairy-motion.webp)

## Windows 安装

从 [GitHub Releases](https://github.com/qiyuanhuakai/dezirobroso/releases) 下载 `dezirobroso-*-windows-x64-setup.exe`，运行安装程序。支持 Windows 10 和 11 的 x64 环境。安装到当前用户，可在 Windows 的「已安装的应用」中卸载。开始菜单包含工作台、CLI 和中文使用说明。

- **工作台**可打开目录工程、OpenRaster（`.ora`）和 Aseprite（`.ase`、`.aseprite`）。支持参考图分屏、局部诊断、笔画编辑、候选审阅、图层导出、绘画回放与 2.5D 拆层预览、像素动画预览和拼接。
- **CLI**支持工程检查、修订、预览与提交，绘画时间线生成、历史回放与 2.5D 拆层视频导出，OpenRaster 图层检查和拆分，PSD/工程一键自动绑定（`auto-rig`，v0.4.45 支持 `-tier standard|s|s_plus`），2.5D 法线生成（`normal-map` / `export -auto-normal`）、无损绑定迁移（`transfer-rig`）、矢量/骨骼转洁净像素场景（`pixel-compile`）、ARAP 网格修复与遮挡补肉（`mesh-opt`）、手绘沸腾线与笔触生长特效（`stroke-vfx`），v0.4.30 动作与动态投影引擎（`motion-fx`、`head-turn`、`cast-shadow`、`prosody`、`retarget`、`collision-check`、`export -rig-preset`），v0.4.31 多视角转身绑定与协同工具（`turnaround-compile`、`side-guide`、`correspondent-mesh`、`adaptive-remesh`、`rig-doctor`、`render-postfx`），v0.4.35 的发丝布料流线网格（`ribbon-mesh`）、语义材质物理预设（`physics-preset`）、纯 Go 虚拟风洞审计（`wind-tunnel`）和折痕动态明暗与高光滑动（`fold-shading`），v0.4.37 的 OKLab 配色和谐度审计（`inspect -scope palette`）与 9 类高级 2D 绘画原语及 5 项原子编辑操作（`project_perspective`、`fillet_path`、`smooth_path`、`blend_paths`、`resize_canvas`），v0.4.40 的商业级超级绑定六大命令（`hand-rig`、`vbridger-mouth`、`jelly-eye`、`joint-cap`、`outfit-packer`、`tier-audit`），以及 v0.4.45 的工具整合与一致性审计五项新命令（`split-parity`、`combo-stress`、`rig-mirror`、`corner-synth`、`part-inpaint`）与升级后的 `rig-audit`（12 条 `structural_issues` 规则、`-parity-before`、`-combo-stress`）和 `outfit-packer`（`-merge-inps`、`-compact-atlas`），支持 PNG、ORA、PSD、SVG、Aseprite、Inochi2D（`.inp` / `.zip` / `.dzpet`）、Spine 4.x 与 Godot 4 `Skeleton2D` 等格式的导出。
- **视频导出**（绘画回放与像素动画 MP4）需要 [FFmpeg](https://ffmpeg.org/download.html) 在 `PATH` 中。
- **Agent Skill**提供参考诊断、分层绘画和动画导出的操作流程。可以直接调用 CLI，也可配置本地 MCP。
- **布料运行器**随应用安装，可用于配套的 Inochi2D 实时布料包。

打开工作台右上角的「设置」，点击预览卡即可切换 **平白**、**液态玻璃**、**亚克力** 和 **云母**。每个主题都能独立切换深浅色，所选外观会在下次启动时恢复。液态玻璃、亚克力和云母各自保存透明度。拖动滑杆可实时预览，点击「恢复默认」只重置当前主题的透明度。

工作台使用 deziro-ui v0.6.3 和 MyGo v1.0.0-beta.11。液态玻璃会模糊设置面板背后的内容。在 Windows 11 22H2 及以上版本，液态玻璃与亚克力使用系统亚克力背景，云母从桌面壁纸取色。系统材质不可用时，工作台使用不透明底色。开启高对比度或减少透明效果时，设置面板也会关闭模糊。

Windows 安装器提供简体中文和英文。在「设置」的「软件更新」中可以查看版本、检查更新或打开 Release 页面。自动更新检查直接通过 GitHub Releases 重定向与 `SHA256SUMS.txt` 获取正式版及校验和（避免匿名 GitHub API 403 限流）。开启「自动下载安装」后，工作台在启动时自动检查、下载并通过 SHA-256 校验安装包，在正常关闭且没有进行中的编辑或导出时安装；也可点击「安装并重新打开」立即安装。

工作台与命令行均支持直接从 GitHub Releases 下载并更新：在「软件更新」中输入框留空（获取最新正式版）或填写版本号 / 官方 Release 链接（如 `v0.4.65`），点击「从 Release 下载」即可下载并校验；命令行支持 `dezirobroso update [-check] [-release vX.Y.Z|URL] [-apply] [-restart]`，例如：

```powershell
dezirobroso update -check
dezirobroso update -release v0.4.65 -apply -restart
```

## 快速开始

打开开始菜单中的 **Dezirobroso CLI**。

```powershell
dezirobroso capabilities
dezirobroso init drawing
dezirobroso export -format ora -out drawing.ora drawing
```

在工作台打开 `drawing` 或 `drawing.ora`。打开已有动画后，可直接在像素动画面板导出，也可以在 CLI 中运行：

```powershell
dezirobroso pixel-animation -format mp4 -all-frames -out animation.mp4 animation.aseprite
```

### 声明式绘画引擎（v0.4.15）

矢量绘画引擎全程采用 100% 确定性零 CGO CPU 渲染，支持以下原语、合成与编辑能力（导出 ORA、PSD、SVG 与绘画回放 `t=1.0` 保持 0 像素偏差一致）：

- **四类渐变、色彩空间与配色令牌**：笔画支持线性（`linear`）、径向（`radial`）、圆锥（`conic`，`angle_degrees`）与自由网格（`mesh`，2–16 个带权重 `points`）渐变；`Brief`、`Layer`、`LayerGroup` 与 `Gradient` 支持 `srgb`、`linear` 与 `oklab` 混合色彩空间（`color_space`）；`brief.palette` 支持命名配色令牌，在笔画、渐变、网格点、图层特效与符号着色中用 `"$token"` 引用并通过 `set_palette_color` 联动更新。
- **12 种混合模式、橡皮擦、嵌套图层组与非破坏性效果**：笔画和图层均支持 `normal`、`multiply`、`screen`、`overlay`、`soft-light`、`hard-light`、`add`、`darken`、`lighten`、`color-dodge`、`color-burn` 及 `erase`（橡皮擦）。支持最多 8 层嵌套的 `groups` / `LayerGroup` 图层组（导出 ORA `<stack>` / PSD 文件夹），以及可挂在标记、图层和图层组上的柔边/渐变/羽化/反向蒙版（`mask`：`linear`/`radial`/`shape`、`feather_px`、`invert`）、非破坏性调色（`color_adjust`：`hue_deg`/`saturation`/`lightness`/`contrast`/`temperature`）和特效（`effects`：`drop-shadow`/`outer-glow`/`outline`，最多 8 项）。固定处理管线顺序为：`BlurRadius` → `Texture` → `ColorAdjust` → `Mask` → `Effects` → `Opacity`/`BlendMode`/`ColorSpace` 合成。图层支持独立隐藏开关（`hidden`）、不透明度（`opacity_q16`）、高斯模糊（`blur_radius_px`）、向下剪贴蒙版（`clip_to_below`）与程序化质感叠加（SVG 在 `strict-vector` 下拒绝需要栅格化的新特性，在 `hybrid` 下就地栅格化）。
- **基础图形、圆弧、路径布尔与确定性滤镜**：路径支持 SVG 椭圆弧命令 `A` 与 2D 路径布尔运算（`boolean_path`：`union`/`subtract`/`intersect`/`xor`）；形状支持声明式 `Shape.primitive`（`rect`/`circle`/`ellipse`/`polygon`/`star`）自动编译闭合路径；笔画与图层支持 `0–128 px` 高斯模糊与零外部素材的程序化质感 `paper-grain`（纸纹）、`noise`（噪点）和 `halftone`（网点）。
- **沿路径干刷、收尖交叉排线、压感、裁剪与吸管取色**：干刷新增沿路径散布生成器 `dry-path.v1`（`path`/`spacing_px`/`spread_px`/`tangent_align`/`pressure_width`/`hue_jitter_deg`/`value_jitter`，上限 `8192` 粒）；排线支持起止收尖（`taper_start`/`taper_end`）与交叉排线（`cross_angle_degrees`/`cross_spacing_px`）；描边支持 `stroke_cap`/`stroke_join`/`stroke_dash` 与最高 `128 px` 线宽；压感画笔支持扁头书法笔 `pressure-flat.v1` 与压感透明度映射（`opacity_pressure`）；填充支持 `evenodd` 与最多 8 个形状交集裁剪（`clips`）；`dezirobroso pick -sample-color [-sample-radius 0..16]` 与 MCP `workbench_pick` 支持吸管采样精确像素与邻域均色。
- **可复用符号、纯 Go 矢量文字与嵌入位图**：工程支持声明式 `symbols` 定义与 `Mark.symbol` 多实例散布（最多 512 实例，支持缩放、旋转、不透明度与 `tint`）；内置纯 Go 矢量文字原语 `Mark.text`（`sans`/`bold`/`mono`，直接编译为闭合贝塞尔路径，`strict-vector` SVG 完整通过）与嵌入 Base64 位图原语 `Mark.image`（`bilinear`/`nearest` 滤波，支持旋转与缩放）。
- **几何边界检查与修订编辑操作**：`dezirobroso inspect -scope geometry` 与 MCP `workbench_inspect(..., include_geometry=True)` 输出画布、形状、图层与标记的精确包围盒及质心（`GeometryReport`）。`plan` / `preview` / `commit` 与 MCP 在原有编辑操作之外新增 10 项 v0.4.15 操作：`transform_layer`（默认以图层质心为原点，自动安全解耦共享形状）、`boolean_path`、`add_group`、`remove_group`、`set_group_style`、`set_layer_group`、`set_color_adjust`、`set_effects`、`add_symbol` 与 `remove_symbol`（原有 `rotate_path`、`flip_path`、`offset_path`、`duplicate_mark`、`duplicate_layer`、`rename_layer`、`set_layer_hidden`、`reorder_layer`、`reorder_mark`、`set_gradient`、`set_blend_mode`、`set_blur`、`set_texture`、`set_layer_style` 与 `set_palette_color` 全部保留）。

### 跨领域纯 Go 创作与绑定增强（v0.4.20）

v0.4.20 新增五个零 CGO 纯 Go 引擎包并统一接入 CLI 与 MCP（`capabilities` 声明 `auto_normal_map`、`rig_transfer`、`pixel_compile`、`mesh_opt`、`stroke_vfx`），详见[v0.4.20 跨领域纯 Go 增强文档](docs/v0420-cross-domain-upgrades.md)：

- **2.5D SDF 自动法线贴图与重打光（`internal/normalmap`）**：`dezirobroso normal-map`（`dome`/`pillow`/`bevel`/`cylinder` 轮廓与 `-relight` 赛璐璐/边缘光预览）与 `export -format inp -auto-normal [-normal-profile ...] [-normal-strength ...]`（自动生成并嵌入标准 Inochi2D v0.8.7 `.inp` `textures[2]` 法线槽位，MCP 对应 `workbench_generate_normal_map` 与 `workbench_export_inochi`）。
- **无损原画改稿 / 换装绑定迁移（`internal/rigtransfer`）**：`dezirobroso transfer-rig`（`workbench_transfer_rig`）基于精确 2D MVC + TPS-RBF 混合变形场将旧版 `InochiRig` 的参数形变、骨骼权重与挂点无损迁移至改稿后的新版轮廓，并自动修复翻折与重配准 `rest_v1`。
- **语义矢量 / 骨骼 → 洁净像素场景编译（`internal/pixelcompile`）**：`dezirobroso pixel-compile`（`workbench_compile_pixel`）以精确盒滤波覆盖、硬二值 Alpha、OKLab 感知调色板锁定（可选 Bayer 有序抖动）、孤立噪点清除与 L 型锯齿角清理输出去重 `dezirobroso-pixel-scene-v1`（`scene.json` + `cels/*.png`）及多层 `.aseprite`，并执行 `contacts` 连接体检。
- **2D ARAP 网格自动修复与关节遮挡补肉（`internal/meshopt`）**：`dezirobroso mesh-opt -mode arap|bleed`（`workbench_optimize_mesh`）支持余切权重 2D ARAP 自动治愈 `InochiRig` 关键帧翻折与过度拉伸，以及避开深色线稿采样纯底色的全向/定向关节遮挡补肉（`bleed`）。
- **手绘沸腾线（Line Boil）与弧长笔触生长 VFX（`internal/strokevfx`）**：`dezirobroso stroke-vfx -mode boil|growth|bake-boil`（`workbench_stroke_vfx`）支持一拍二/一拍三确定性手绘沸腾线、精确弧长顺序/并行/级联笔触生长预览，以及一键烘焙步进 `Boil::Phase` 与原生 `.inp` `"line_boil"` 循环动画。

### 完整 2D 绘画工具套件（v0.4.25）

v0.4.25 在 100% 确定性零 CGO 纯 Go 引擎中补齐商业级 2D 插画、漫画与虚拟主播原画绘制所需的八大绘画工具类别，并保持 ORA / PSD / SVG 导出与绘画回放 `t=1.0` 逐像素零偏差一致：

- **级联剪贴蒙版栈与自动色线（`clip_to_below` / `lineart_tint`）**：多个连续 `clip_to_below` 图层自动共享最近非剪贴底层的 Alpha 蒙版栈；图层与图层组支持 `lineart_tint`（`sample_radius_px`、`darken`、`saturation_boost`、`hue_shift_deg`、`strength`），自动采样下方填色均色生成自然色线并保持原线稿 Alpha。
- **16 种混合模式、Kubelka-Munk 颜料混色与高级调色**：新增 4 种 W3C 非分离 HSL 混合模式（`hue`、`saturation`、`color`、`luminosity`，原生导出 ORA/PSD/SVG）；新增 `pigment` 减色混合色彩空间（12 频段 Kubelka-Munk 物理颜料混色，蓝+黄得鲜绿、红+黄得丰润橙）；`ColorAdjust` 扩展支持渐变映射（`gradient_map`、`gradient_map_strength`、`gradient_map_space`）、Fritsch-Carlson 单调三次曲线（`curves`：`master`/`red`/`green`/`blue`）与色阶（`levels`：`in_black`/`in_white`/`gamma`/`out_black`/`out_white`），内部固定按 `Levels → Curves → Temperature/HSL/Contrast → GradientMap` 执行。
- **8 种 2D 动漫与水彩图层特效（共 11 种）**：在 `drop-shadow`/`outer-glow`/`outline` 基础上新增 `inner-shadow`、`inner-glow`、`bloom`、`light-wrap`（采样下方背景产生逆光边缘包光）、`motion-blur`、`radial-blur`（`zoom`/`spin`）、`chromatic-aberration`（`radial`/`linear`）与 `wet-edge`（水彩干涸深边）。
- **湿画涂抹画笔（`smudge`）**：`Mark.smudge`（`path`、`radius_px`、`strength`、`spacing_px`、`hardness`、`charge`、`pressure_width`）实现确定性循环拾色混涂与随路径混色，并在绘画回放中按进度平滑渐进呈现。
- **无缝图案填充、漫画速度线、自定义印章笔尖、沿路径渐变与扩展描边**：`Mark.pattern` 支持 7 类无缝平铺（`dots`/`stripes`/`checker`/`crosshatch`/`screentone`/`symbol`/`image`）；`Mark.speedlines`（`focus`/`parallel`，纯矢量闭合多边形，`strict-vector` SVG 原生通过）；`dry_brush` 新增自定义印章笔尖（`stamp_symbol`/`stamp_image`）；`pressure_stroke` 支持沿弧长渐变（`gradient.along_stroke`）与图案/质感叠加；新增 `expand_stroke` 将描边/压感笔触转为闭合轮廓供布尔与填充复用。
- **参考线稿闭口油漆桶（`flood_fill`）**：自动识别参考线稿层并执行形态学闭口（`gap_close_px` 0–16 px）与像素扩缩（`expand_px` -4–8 px），通过 Marching Squares + Douglas-Peucker 提取带孔洞的闭合 SVG 轮廓。
- **实时对称与透视/网格自由变形（`symmetry` / `warp`）**：标记、图层与图层组支持 `symmetry`（`horizontal`/`vertical`/`radial` 2–24 折）与 `warp`（`perspective` 四角单应透视与 `lattice` 2×2–8×8 双三次网格笼形变）；配合 `split_symmetry` 一键将镜像复制拆分为独立左右图层（适配 Inochi2D `.inp` 左右独立部件绑定）及 `warp_layer`（非破坏性或破坏性烘焙变形）。
- **CJK / 本地字体加载、竖排与路径文字（`Mark.text`）**：新增 `cjk-sans`/`cjk-serif` 系统字体探测与本地 `.ttf`/`.ttc` 字体文件（`font_file`）、从上到下右起竖排（`vertical`）及沿路径/形状排布（`follow_path`/`follow_shape`），仍直接编译为纯矢量闭合贝塞尔轮廓，100% 兼容 `strict-vector` SVG。
- **明度/剪影/双底色边缘杂边诊断与 5 项新编辑操作**：新增 `dezirobroso inspect -scope value [-out FILE]`（Rec.709 明度分布与 16 阶直方图）与 `inspect -scope silhouette [-out FILE] [-dual-bg-out FILE] [-layers ID,...]`（剪影可读性与黑白双底半透明边缘杂边审计），MCP 通过 `workbench_inspect(..., include_value_check=True, include_silhouette=True)` 调用；工作区新增 5 项原子编辑操作：`flood_fill`、`expand_stroke`、`warp_layer`、`split_symmetry` 与 `set_lineart_tint`。标准化后处理管线顺序为：`BlurRadius` → `Texture` → `ColorAdjust` → `LineartTint` → `Symmetry` → `Warp` → `Mask` → `Effects` → `ClipToBelow`（级联栈）→ `Opacity`/`BlendMode`/`ColorSpace` 合成。

### 2D 动作、动态投影与 Live2D 创新引擎（v0.4.30）

v0.4.30 新增六个纯 Go（`CGO_ENABLED=0`）动作与 Live2D 创新包、实时 `.dzpet`/`DZI5` 运行时组件及多外观命名绑定预设（`capabilities` 声明 `motion_fx`、`head_turn_25d`、`cast_shadows`、`prosody_choreograph`、`motion_retarget`、`collision_2d` 与 `multi_rig_presets`），全部保持官方 Inochi2D v0.8.7（`stock-inochi-0.8`）100% 兼容，详见[v0.4.30 纯 Go 动作与 Live2D 创新文档](docs/v0430-motion-innovations.md)：

- **二阶动力学、层级重叠与拖影（`internal/motionfx` + `inochi.MotionFXRuntime`）**：`dezirobroso motion-fx`（`workbench_apply_motion_fx`）支持预备反动（`R < 0`）、弹性过冲（`Zeta < 1`）与级联相位重叠烘焙；运行时 `MotionFXRuntime` 提供实时参数弹簧滤波、声学韵律融合与保面积挤压拉伸/速度拖影。
- **2.5D 耦合转头网格合成（`internal/headturn`）**：`dezirobroso head-turn`（`workbench_synthesize_head_turn`）基于 2.5D 曲面与弱透视投影生成 `3×3` / `5×5` 精确耦合对角线的 `Head::YawPitch` 形变与 `zSort` 遮挡翻转轨道，支持手绘侧面参考地标 RBF 混合。
- **暖色 Multiply+Mask 动态投影（`internal/castshadow`）**：`dezirobroso cast-shadow`（`workbench_compile_cast_shadows`）自动发现刘海→脸、鬓发→脸、头/脸→颈、颈/头→躯干投影，合成带暖桃粉动漫色偏（`#C88A94`）与无裁切高斯羽化的原生 `Multiply` + `Mask` 部件并绑定 `Light::X`/`Light::Y`（`InochiRig.auto_cast_shadows` / `cast_shadows`）。
- **声学韵律全脸表演编排（`internal/prosody`）**：`dezirobroso prosody`（`workbench_choreograph_prosody`）零 ML 权重纯 Go DSP，提取 WAV 的 YIN 基频、重音、停顿与音乐 BPM，输出 13 通道 `.inp` 表演动画并提供实时流式 `StreamChoreographer`。
- **跨角色 2D 动作重定向与 8 套内置手势（`internal/retarget`）**：`dezirobroso retarget`（`workbench_retarget_motion`）以标准化 `MotionIR` 跨体型比例自适应重定向（含 IK 奇点防弹跳与落脚锁地），内置 `idle_breath`、`wave_hello`、`heart_hands`、`happy_jump`、`shy_fidget`、`nod_agree`、`startled`、`walk_cycle`。
- **2D 发袖防穿模碰撞场与 XPBD 解算（`internal/collision2d` + `inochi.HairCollisionPlayer`）**：`dezirobroso collision-check`（`workbench_audit_collisions`）自动构建头/颈/肩/躯干胶囊碰撞场并可钳制 `SimplePhysics` 摆锤至零穿模安全摆角；运行时 `HairCollisionPlayer` 与 `ComposeVertexOverrides` 将防穿模发链与骨骼/拖影无缝叠加至 `DZI5`。
- **多外观命名绑定预设（`rig_presets`）**：支持工作区原子操作 `set_rig_preset` / `remove_rig_preset` 及 `export -rig-preset NAME`（MCP `workbench_export_inochi` / `workbench_export_drawing` 同步支持 `rig_preset`），便于同一工程管理多套换装/外观绑定。

### 多视角转身绑定与 DZI6 协同增强（v0.4.31）

v0.4.31 新增六个纯 Go（`CGO_ENABLED=0`）多视角转身制作与协同工具，并将双后端原生渲染协议平滑升级至 `DZI6`（向后兼容 `DZI2`–`DZI5`；`capabilities` 声明 `turnaround_compile`、`side_guide`、`correspondent_mesh`、`dzi6_postfx`、`adaptive_remesh`、`rig_doctor`），全部 `.inp` 产物保持官方 Inochi2D v0.8.7（`stock-inochi-0.8`）100% 兼容，详见[v0.4.31 多视角转身绑定与 DZI6 协同文档](docs/v0431-turnaround-and-dzi6.md)：

- **多视角转身绑定编译（`internal/turnaround`）**：`dezirobroso turnaround-compile`（`workbench_compile_turnaround`）以 `FrontRig`/`SideRightRig`/可选镜像 `SideLeftRig`（`scale_x = -1`）与错峰硬切换（`Stepped`，导出 `.inp` 参数绑定自动映射为等价 `Nearest`）消除交界重影，对齐 `45°` 轮廓并通过 `SharedParamBus` 保持眨眼/口型/步态连续。
- **侧面解剖投影辅助图（`internal/sideguide`）**：`dezirobroso side-guide`（`workbench_generate_side_guide`）输出严格对齐正面 Y 坐标的 10 条水平解剖基准线、2.5D 侧视剪影、远近遮挡建议及带 `$token` 色卡条的确定性参考 PNG。
- **同构对应网格与连续视角插值（`internal/corrmesh`）**：`dezirobroso correspondent-mesh`（`workbench_build_correspondent_mesh`）在正/侧两视图间建立拓扑一致且零翻折（`DstFolds == 0`）的对应网格，支持纯 Go 零裂缝分片仿射 `View Morph` 预览。
- **`DZI6` 动态节点覆盖与零冲突后处理（`native/inochi` + `native/nijilive` + `internal/inochi/dzi6.go`）**：`dezirobroso render-postfx`（`workbench_render_dzi6_postfx`）在双后端新增 `FLAG_NODE_OVERRIDES`（动态变换/`zSort` 翻转且帧后无泄漏还原）与 `FLAG_POST_FX`（仅外轮廓非变暗边缘光、高阈值泛光、可选预乘 Alpha FXAA），经统一 `LightState` 总线与 `DisplayLightController` / `castshadow` 无冲突协作。
- **应变热点自适应重划分（`internal/adaptmesh`）**：`dezirobroso adaptive-remesh`（`workbench_adaptive_remesh`）按关键形变应变与权重梯度在热点加密、平坦区减点并经 `rigtransfer` 无损迁移形变/权重/挂点。
- **统一多角度体检与自动修复（`internal/rigdoctor`）**：`dezirobroso rig-doctor`（`workbench_rig_doctor`）串联翻折/过拉伸 ARAP 自愈、摆锤穿模钳制、交接重影转硬切与可选遮挡补肉。

### 发丝布料流线网格、物理预设与折痕明暗（v0.4.35）

v0.4.35 新增四个纯 Go（`CGO_ENABLED=0`）发丝与布料动态增强包（`capabilities` 声明 `ribbon_mesh`、`physics_preset`、`wind_tunnel`、`fold_shading`），全部 `.inp` 产物与参数绑定严格兼容官方 Inochi2D v0.8.7（`stock-inochi-0.8`），详见[v0.4.35 发丝与布料动态文档](docs/v0435-hair-cloth-motion.md)：

- **流线型中轴带状网格（`internal/ribbonmesh`）**：`dezirobroso ribbon-mesh`（`workbench_generate_ribbon_mesh`）自动提取细长发丝/飘带/裙褶/衣袖/尾巴中轴并生成无翻折四边带状三角网格，无损重采样既有形变并可选附加脊柱骨骼与蒙皮权重。
- **7 套语义动漫材质物理预设（`internal/physicspreset`）**：`dezirobroso physics-preset`（`workbench_apply_physics_preset`）内置 `fine_hair`、`long_hair`、`heavy_braid`、`silk_ribbon`、`pleated_skirt`、`heavy_cloak`、`fluffy_tail`（2–3 级 S 曲线级联、默认左右 `0.12` 频率失谐与配套 XPBD `collision2d.ChainConfig`）。
- **纯 Go 虚拟风洞与冲击审计（`internal/windtunnel`）**：`dezirobroso wind-tunnel`（`workbench_run_wind_tunnel`）提供 `head_flick_stop`/`jump_land`/`gust_pulse`/`steady_breeze` 四类激励仿真、6 项诊断码（`EXCESSIVE_OSCILLATION`、`SLOW_SETTLING`、`ROOT_DETACH`、`SHOULDER_CLIPPING`、`STIFF_BOARD`、`UNSTABLE_DIVERGENCE`）及默认 `1280×360` 8 格诊断接触表 PNG。
- **刚体不变折痕明暗与天使环高光滑动（`internal/foldshading`）**：`dezirobroso fold-shading`（`workbench_compile_fold_shading`）以 2D Kabsch/Procrustes 刚体对齐提取真实弯折曲率（纯刚体运动 `FoldIntensity < 1e-4`），编译原生 `Multiply` 遮罩阴影 `opacity` 与 `Screen`/`AddGlow` 遮罩高光切向 `translate_x`/`translate_y` 滑动通道（统一使用 `Linear` 插值）。

### 高级 2D 商业绘画与漫画工具套件（v0.4.37）

v0.4.37 在 100% 确定性零 CGO 纯 Go 绘画引擎中再添九大高阶插画、漫画与质感创作工具及 5 项工作区原子编辑操作（`capabilities` 声明 13 项新标志：`perspective_grid`、`path_fillet_smooth`、`ribbon_brush`、`color_balance_selective_lut`、`uv_brush_texture`、`anime_atmosphere_fx`、`halftone_ramp`、`art_brush`、`path_blend`、`speech_bubble`、`rich_text_spans`、`resize_canvas`、`palette_audit`），保持 ORA / PSD / SVG 导出与绘画回放 `t=1.0`（1×/2×）逐像素零偏差一致：

- **1/2/3 点透视网格与平面投影（`perspective` / `project_perspective`）**：支持在工程根部声明 `perspective`（`1pt`/`2pt`/`3pt`、`horizon_y`、`vp1`/`vp2`/`vp3`、`grid_divisions` 2–128），通过 `project_perspective` 生成裁剪透视参考网格层或将图层/形状精确投影到地面/左墙/右墙/顶棚（`ground`/`left-wall`/`right-wall`/`ceiling`）四角单应透视面。
- **路径圆角、三次贝塞尔平滑与缎带/双线画笔（`fillet_path` / `smooth_path` / `ribbon`）**：`fillet_path` 将折角精确倒圆为相切圆弧；`smooth_path` 通过 Douglas-Peucker + Chaikin（0–4 次）+ $C^1$ 向心 Catmull-Rom 输出平滑三次贝塞尔曲线；`Mark.ribbon` 支持收尖/压感可变宽闭合缎带填色+描边或平行双线画笔（`double_line: true`），原生通过 `strict-vector` SVG。
- **色彩平衡、可选颜色与 Adobe `.cube` 3D/1D LUT（`color_balance` / `selective_color` / `lut_3d`）**：`ColorAdjust` 扩展支持阴影/中间调/高光三区色彩平衡（`preserve_luminosity` 默认开启）、最多 12 条色域/明暗选择性调色规则（`reds`–`magentas`/`neutrals`/`whites`/`blacks`/`custom`），以及支持外置文件或内联文本的 Adobe `.cube` 3D（2–65，精确 6 单形四面体插值）与 1D（2–4096）LUT，内部顺序升级为 `Levels → Curves → ColorBalance → SelectiveColor → Temperature/HSL/Contrast → GradientMap → LUT3D`。
- **沿笔触 UV 干媒介肌理笔刷（`pressure_stroke.brush_texture`）**：内置 5 类干媒介纸纹与纵向刷毛纤维算法（`pencil`、`charcoal`、`dry-bristle`、`crayon`、`chalk`，支持 `grain_scale_px`、`tooth_strength`、`bristle_count`、`streak_fade`、`seed`），结合画布锁定纸纹与沿弧长 UV 刷毛干枯衰减。
- **5 种动漫氛围/镜头/网点图层特效（共 16 种）与渐变网点（`pattern` ramp）**：在原有 11 种特效基础上新增 `god-rays`（体积光束：`bright`/`emit`/`occlude`、`decay`、`invert`）、`bokeh-blur`（多边形散景虚化：`sides` 5–8、`highlight_gain`）、`vignette`（暗角）、`film-grain`（胶片颗粒：`mono`/`color`）与 `halftone-ramp`（明度驱动网点：`dots`/`lines`/`diamonds`）；同时 `Mark.pattern` 支持方向性渐变网点（`ramp_start`/`ramp_end`/`ramp_span_px`/`ramp_angle_degrees`）。
- **沿路径弯曲艺术笔刷（`art_brush`）与多步矢量融合（`path_blend` / `blend_paths`）**：`Mark.art_brush` 将可复用矢量符号沿任意曲线 Frenet 标架连续拉伸（`stretch`）或平铺弯曲（`repeat`，支持 `width_px`/`flip_normal`/`pressure_width`）；`Mark.path_blend` 与编辑操作 `blend_paths` 支持 1–64 步弧长重采样+绕向/相位对齐路径形态融合与色彩空间/线宽插值，二者均为纯矢量原生兼容 `strict-vector` SVG。
- **漫画对白气泡（`speech_bubble`）与富文本多样式段（`text.spans`）**：`Mark.speech_bubble` 内置 `oval`/`rounded`/`cloud`/`shout`/`flash` 五类纯矢量气泡（带平滑并集尖尾或思考圆点，与同标记 `text` 共存时 `width/height=0` 自动适配文字包围盒）；`Mark.text` 新增内联多样式段 `spans`（逐段改色/字号/字体/基线偏移/斜切）、整体斜切 `skew_x_deg`（±45°）及纯矢量外描边 `outline_color`/`outline_width_px`，全部原生通过 `strict-vector` SVG。
- **安全画布缩放/裁切/扩展（`resize_canvas`）与 OKLab 配色和谐度审计（`inspect -scope palette`）**：`resize_canvas` 按九宫格锚点（`top-left`–`bottom-right`，默认 `center`）或显式 `offset_x`/`offset_y` 同步平移所有形状、辅助线、锚点、透视灭点、蒙版、对称/变形与笔画；`dezirobroso inspect -scope palette [-out palette-card.png] [-max-swatches N]`（MCP `workbench_inspect(..., include_palette_audit=True, palette_out=..., palette_max_swatches=...)`）基于确定性 OKLab k-means++ 聚类输出主色卡、冷暖/中性占比、和谐配色方案（`harmony_scheme`）、高饱和过载告警（`saturation_overload`）及可选 `640×160` 色卡图。
- **5 项新增工作区原子编辑操作**：`project_perspective`、`fillet_path`、`smooth_path`、`blend_paths`、`resize_canvas`。

### 商业级超级绑定六大核心能力（v0.4.40）

v0.4.40 新增六个纯 Go（`CGO_ENABLED=0`）商业级 Inochi2D 超级绑定与质检包（`capabilities` 声明 `hand_rig`、`vbridger_mouth`、`jelly_eye`、`joint_cap`、`outfit_packer`、`tier_audit`），全部 `.inp` 产物与参数绑定严格兼容官方 Inochi2D v0.8.7（`stock-inochi-0.8`），详见[v0.4.40 商业级超级绑定文档](docs/v0440-commercial-super-rig.md)：

- **五指 FK 手部绑定与道具挂点（`internal/handrig`）**：`dezirobroso hand-rig`（`workbench_build_hand_rig`）自动识别左右手掌/五指/道具挂点，合并防重名 FK 骨骼链并幂等写入 `HandSocket`、卷曲与手势参数（可选 `-flip`）。
- **VBridger 高表现力口型编译（`internal/vbridgermouth`）**：`dezirobroso vbridger-mouth`（`workbench_compile_vbridger_mouth`）安全绑定口腔遮罩与 `Multiply` 阴影样式，编译 2D `MouthForm×MouthOpen` 与 1D VBridger 扩展轴。
- **商业级果冻眼编译（`internal/jellyeye`）**：`dezirobroso jelly-eye`（`workbench_compile_jelly_eye`）绑定眼白遮罩、`Multiply`/`Screen`/`AddGlow` 样式、波浪眨眼滞后与 `SpringPendulum` `XY` 异步果冻高光物理。
- **关节胶囊体自动拆件与补肉（`internal/jointcap`）**：`dezirobroso joint-cap`（`workbench_split_joint_capsule`）支持 `elbow`/`knee`/`wrist`/`shoulder`/`finger` 五类关节拆件、圆弧重叠余量、底色外扩补肉与折痕层生成。
- **多套装换装打包与哈希去重（`internal/outfitpacker`）**：`dezirobroso outfit-packer`（`workbench_pack_outfits`）将多套服装源或 `.inp` 编译为统一换装切换参数方案并按贴图内容哈希去重。
- **商业级交付分级审计（`internal/tieraudit`）**：`dezirobroso tier-audit`（`workbench_audit_commercial_tier`）对 `.inp` 或工程绑定执行商业级分级审计，可选输出 JSON 与 Markdown 报告。

### 工具整合、一致性审计与商业绑定深化（v0.4.45）

v0.4.45 将 MCP 服务整合为 **40 个统一工具**（`--profile all` = 40、`live2d` = 37、`pixel` = 10，并通过 `legacyHandlers` 静默兼容全部 73 个历史工具名），新增 8 项能力标志（`split_parity`、`combo_stress`、`rig_mirror`、`corner_synth`、`part_inpaint`、`structural_audit`、`outfit_merge_inp`、`mcp_profiles`），深化 v0.4.40 四大编译器（`handrig`、`vbridgermouth`、`jellyeye`、`outfitpacker`），详见[v0.4.45 工具整合与一致性审计文档](docs/v0445-consolidation-and-parity.md)：

- **新增 5 个 CLI 命令**：`split-parity`（拆件前后一致性审计）、`combo-stress`（多参数组合极限压力测试）、`rig-mirror`（左右对称绑定镜像与失谐）、`corner-synth`（2D 参数四角形变自动合成）、`part-inpaint`（被遮挡部件纯底色外扩补肉）。
- **升级 3 个 CLI 命令**：`rig-audit` 新增 12 条 `structural_issues` 规则及 `-parity-before` / `-combo-stress`；`outfit-packer` 新增 `-merge-inps` / `-compact-atlas`；`auto-rig` 新增 `-tier standard|s|s_plus`。
- **握持与闭链 IK 专用命令**：`grip-kit`（通用三明治握持手与 `zSort`/零透明度修复）、`prop-ik`（单/双手道具闭链 2-Bone IK 求解烘焙）、`leg-ik`（双脚钉地 2.5D 屈膝下蹲与四阶段跳跃求解烘焙），统一接入 `workbench_compile_rig_part`（`part_type="grip_kit"|"prop_ik"|"leg_ik"`）。

### 带场景的像素短片

在「打开像素动画」中选择分镜时间表（`*.scene.json`）。动作列表默认播放整部，也能选择单场。场景、角色和粒子可各占独立图层。多个姿势可以引用同一张裁切过的 PNG，并分别设置从画布左上角量起的整数坐标 `at`。背景只需保存一份，可用相同的落脚原点对齐不同角色动作。越出画布的部分在预览和导出时自动裁切。

```json
{"format":"dezirobroso-pixel-scene-v1","size":[256,144],"layers":["背景","角色"],"poses":{"入场":{"背景":{"png":"cels/桃林.png","at":[0,0]},"角色":{"png":"cels/站立.png","at":[92,44]}}},"actions":[{"name":"桃林入口","loop":false,"frames":[{"pose":"入场","duration_ms":80}]}]}
```

分镜时间表支持边长最多 1024 格、32 个图层和 2400 帧。素材路径相对于时间表目录，PNG 可含全透明或全不透明像素。导出的 Aseprite 保留图层、停留时长和分镜标签。分镜时间表导出 MP4 时保留原始画幅，例如 256 × 144 格以整数倍放大为 2560 × 1440。

分镜可用 `"soundtrack":"声音.wav"` 绑定工程目录内的 WAV 音轨。工作台预览时可以静音，整片或连续片段导出 MP4 时会带上对应时段的声音。Aseprite 与 WAV 分别保存。

制作有大幅手势的像素动画时，可以把手掌、袖口分别绘制，让袖口在手腕处盖住一格。时间表 JSON 支持可选的 `contacts` 数组，例如 `[{"part":"左手","joint":"左袖","min_visible":10}]`。工作台打开时间表时会检查每个播放姿势，确认手袖像素相接，且所有前景叠加后手掌仍至少露出指定格数。阈值按角色的原生像素尺寸设置。保留时间表和素材可在改稿后重复检查，导出的 Aseprite 保存画面和时序。

## 像素动作体检

打开像素动画，在右侧选择 **动作体检**。检查默认覆盖全部原稿帧，点击异常帧即可定位。

| 回放中出现的问题 | 制作和复核方式 |
| --- | --- |
| 手腕脱节，掌心穿进袖子或被前景吞掉 | 把手掌和袖口分层，在腕口保留重叠。用「图层连接」指定这两层和掌心最少露出格数。 |
| 收手时蓬袖塌成尖角，袖边留在身体上 | 袖山随上臂，袖口随前臂，给肘部补画被挡住的布料。对齐后用「仅比较面积」复核应稳定的色块，再用相邻帧对照查看转折。 |
| 抬手后肩头变粗，或深色线条切开锁骨 | 用自然站姿作参照，选择「固定轮廓」，点选区两个对角，再点肩部肤色。报告列出面积和最大纵向厚度，像素位置改变也会被标出。 |
| 播到某时刻突然切换背景或变形跳动 | 先在预览下方输入 `46.72` 或 `00:46.72` 定位，再用「分镜连续性 → 整幅画面 → 画面变化」检查附近原稿帧。结果带时间戳，点开可看差异高亮。 |
| 道具飞行时跳位、进近时尺寸突变、落地后缓慢滑走 | 在「分镜连续性」选中道具图层，分别检查「相邻帧跳位」「图层尺寸变化」或「起始落点漂移」。 |

选区应包含部件活动的余量。起跳等整体平移可选择躯干层对齐，工作台按该层可见边界的左上角移动选区，边界尺寸变化会提示复核。用普通混合的平面图层做连接和随层对齐检查。容差表示取样色各 RGB 通道允许的差值，比较在最终合成帧上进行。布料的合理折叠也可能改变色块面积，需结合标出的帧判断。

CLI 可重复使用同一份规则。下面的例子使用原稿第 1 帧、左上角为原点的像素坐标，选区不含右边和下边。

```json
{"mode":"contour","reference":1,"rect":[20,41,29,50],"sample":[25,44],"tolerance":12,"anchor":"发裙与身体"}
```

```powershell
dezirobroso pixel-review -rule shoulder.json animation.aseprite
```

连接规则示例为 `{"mode":"contact","part":"左手","joint":"左袖","min_visible":10}`（MCP 对应 `workbench_pixel_review`）。发现异常时，CLI 输出带原稿帧号的 JSON 报告并以非零状态退出。

「分镜连续性」默认按分镜分别检查。勾选「检查分镜交界」可核对镜头之间的衔接。下例检查从原稿第 447 帧开始到第 563 帧，种子相对起始落点的漂移，允许 0 格。CLI 和工作台使用同一检查逻辑。

```json
{"mode":"continuity","metric":"drift","part":"种子","frame_range":[447,563],"limit":0,"include_cuts":true}
```

`metric` 还可用 `change` 检查像素变化比例、`step` 检查相邻帧中心位移，或 `size` 检查宽度或高度的最大变化比例。`change` 和 `size` 的阈值单位是百分比，`step` 和 `drift` 的单位是原稿像素格。选中图层时，`change` 按两帧可见像素的并集计比例。

## Inochi2D 预览、自动绑定与三层增强

可直接打开或拖入自带贴图的 `.inp`。在工作台内调整参数、预览物理、修改网格和关键形态，或加载同一段面捕数据并排对照两份模型。透明 PNG 序列和回放记录可供 Agent 复核。详见[工作台操作、CLI 示例和格式限制](docs/inochi-studio.md)与[三层增强与混合骨骼架构说明](docs/inochi2d-3tier-patch-architecture.md)。

Windows 安装版默认包含双后端渲染组件：官方 Inochi2D SDK 0.8.7 的 `dezirobroso-inochi.exe`（默认用于 `stock-inochi-0.8`，需 OpenGL 3.2）与独立 sidecar `dezirobroso-nijilive.exe`（按需用于 `nijilive-ext`）。指定 SVG 图层同步需要可在 PATH 找到的 resvg，直接替换等尺寸 PNG 无需额外程序。

v0.4.10 引入纯 Go（`CGO_ENABLED=0`）三层 Inochi2D 增强架构，在保持上游 Inochi2D v0.8.7 100% 兼容的同时补齐自动绑定、骨骼导出与实时扩展能力：

- **Tier 1（官方 Inochi2D v0.8.7 原生能力全量解锁）**：完整支持参数合成 `merge_mode`（`Additive` 等 BlendShape 叠加）、插值模式 `interpolate_mode`（`Cubic` / `Nearest` / `Stepped`）、全部 19 种 `BlendMode`、部件材质与动态通道（`tint`、`screenTint`、`emissionStrength`、`alphaThreshold`、`zSort` 与 3D 倾斜 `rotate_x/y` / `translate_z`）、`Composite` / `MeshGroup` 容器、`SimplePhysics`（`SpringPendulum` 与 `XY`/`YX` 二维物理映射）、原生 `.inp` `"animations"` 轨道及 ARKit-52 追踪预设。
- **Tier 2（`auto-rig` 自动绑定、统一 2D 骨骼与单工程多格式导出）**：内置纯 Go 8-bit RGB/灰度 PSD 解析器、多语种图层角色量测与 Alpha 轮廓 CDT 自动构网；提供 `dezirobroso auto-rig`（支持 `-psd`、`-project`、`-measure-only`、`-arkit52`、`-vbridger`、`-skeleton`、`-no-physics`、`-grid`、`-roles` 等参数）以及内置 2D `Skeleton` 引擎（FK、2-Bone/FABRIK IK、LBS/DQS 蒙皮、`PathDeformer`、接缝焊接 `Welds` 与 `RBF` 桥接）。同一工程可通过 `dezirobroso export -format inp|zip|dzpet|spine|godot [-profile stock-inochi-0.8|nijilive-ext]` 一键导出默认 `stock-inochi-0.8` `.inp`/直播包、桌宠包、Spine 4.1（兼容 Spine 4.x 与 MIT Bone-2D）或 Godot 4 `Skeleton2D` + `Bone2D`。
- **Tier 3（双后端自动路由、`DZI6` 实时顶点/节点覆盖、零冲突后处理与直播控制器）**：按模型特性自动路由双后端——标准 `stock-inochi-0.8` 模型默认调用 `dezirobroso-inochi.exe`（v0.8.7），包含 `nijilive-ext` 扩展（`PathDeformer`/`GridDeformer`/焊接等）的模型按需调用 `dezirobroso-nijilive.exe`（未安装时明确报错，绝不静默降级）。渲染协议升级至向后兼容 `DZI2`–`DZI5` 的 `DZI6`（支持实时顶点覆盖、`Node` 变换/`zSort` 动态覆盖、外轮廓边缘光/高阈值泛光/可选预乘 Alpha FXAA 后处理与统一 `LightState` 总线），驱动 `SkeletonPlayer` 三阶段混合管线（静止参数形变 → IK/DQS 骨骼与路径/RBF/焊接 → 后蒙皮 XPBD 布料），并提供纯 Go 直播控制器模块（`MotionSync` 音频口型、`DisplayLight` 屏幕补光、`VBridgerMixer` ARKit-52 混合与 `MediaPipeController` 手势/IK OSC）。

```powershell
dezirobroso auto-rig -psd character.psd -measure-only
dezirobroso auto-rig -psd character.psd -out character.inp -arkit52 -vbridger -skeleton
dezirobroso export -format spine -out out/spine-export project
dezirobroso export -format godot -out out/godot-export project
```

## Inochi2D 直播验收

在桌面工作台打开工程，进入「导出」并选择 Inochi2D 模型或直播包。用「检查已有 INP 网格」选择单独的 `.inp` 文件。用「核对回放记录」依次选择模型和记录 JSON。两项检查都只读，不会启动摄像头或录制软件。

```powershell
dezirobroso rig-audit model.inp
dezirobroso transition-audit -timeline hand-wave.json -crop 175,690,137,175 -out audit-out model.inp
dezirobroso capture-check model.inp capture.json timeline.json
```

网格报告会列出风险所在的部件、参数、三角形和归一化轴位置。过渡审计 `transition-audit`（MCP 对应 `workbench_transition_audit`）对 SDK 渲染的换图/动作过渡帧序列逐帧检测帧间跳变峰 `pop_ratio`、双影边缘膨胀 `peak_edge_inflation` 与透明度跌落 `min_alpha_ratio`，并生成 8 帧过渡审计条 `transition-strip.png`。回放报告会指出模型或输入摘要不符、样本缺失和跳帧。时间线可选，桌面入口仅检查模型和记录。通过后仍需在 Inochi Session 对照真人回放检查脸型、头发遮挡和肩颈连接。详见[制作与验收指南](skills/dezirobroso-inochi/references/inochi-review.md)。

## 绘画回放与 2.5D 拆层爆炸

工程在 `init`、`commit` 和 `restore` 时会自动向 `timeline/history.jsonl` 记录操作历史，不改动原稿像素与版本摘要。打开工程后点击顶栏 **绘画回放**（或命令行传入 `-replay`）可实时拖拽进度、逐笔步进、按阶段跳转、筛选图层、切换编排/历史/版本模式、开启「画完后拆层爆炸」并直接导出 MP4。

```powershell
dezirobroso painting-timeline generate -mode composed -duration 40s -explode 10s -explode-style isometric -out timeline.json -cues-out cues.json drawing
dezirobroso painting-replay -timeline timeline.json -progress 1.0 -scale 2 -out final-check.png drawing
dezirobroso painting-replay -timeline timeline.json -fps 30 -resolution 1080p -scale 2 -matte '#f7f2e6' -out replay.mp4 drawing
```

支持三种模式：`composed`（焦点优先落笔、连笔流向与自适应节奏）、`history`（还原真实操作历史）和 `revision`（版本演进）。可选 `-cursor` 开启 4×4 超采样（16× MSAA）实时画笔指示光标（`brush`、`pen`、`ring`，完稿前平滑淡出），可选 `-include-variants` 在专属 `variants` 阶段互斥展示差分换图层并在 2.5D 拆层中作为淡薰衣草边框独立卡展出。开启 `-explode` 后，完稿无缝展开为全视口 2.5D 悬浮图层栈（`isometric`、`horizontal`、`cascade`、`sweep`、`shelf`，支持 `-explode-max-layers` 控制大型工程分组上限），支持细框外投影与合拢复原，且完稿帧与 `export -format png` 逐像素一致。引擎采用多核并行渲染/导出（紧致非透明包围盒剔除、缓冲池复用与回放完成层缓存），在 Windows 上通过零 CGO Direct3D 11 计算着色器自动加速大半径高斯模糊（`export` / `painting-replay` 支持 `-gpu auto|on|off` 或 `DEZIROBROSO_GPU`），并支持流水线硬件 H.264 编码（`-hw-encode auto|on|off`，自动探测 `h264_nvenc`/`h264_qsv`/`h264_amf` 并无缝回退 `libx264`）。

省略 `-duration` 时时间线长度按画面内容自动推算（每笔保留可读时窗，任一阶段同时在飞的笔画不超过 `-max-concurrency`，默认 `1.8`）。生成时间线时也可用 `-phase-duration id=8s`、`-phase-merge a+b`、`-auto-compress` 手动钉住步骤时长，或把观众看不出来的步骤压缩在一起。成片可以带配乐：`painting-soundtrack synth` 按时间线合成确定性配乐（纯 Go 合成、无外部素材，默认音色安静），`painting-soundtrack mux` 混入任意外部音轨，`painting-replay -music FILE` 则在导出后直接混流出带配乐的成片。详见[绘画回放与拆层指南](docs/painting-replay.md)。

## Agent Skill 和 MCP

从[仓库的 skills 目录](skills)或含有以下目录的安装包中选择需要的文件夹，分别复制到 `%USERPROFILE%\.codex\skills` 下。每个文件夹都应直接包含 `SKILL.md`，并保留其中的 `references`。重启 Codex 后可以按任务自动选择，也可以显式调用。

| 入口 | 适用任务 |
| --- | --- |
| [`$dezirobroso`](skills/dezirobroso) | 工程编辑、临摹、线稿和风格诊断、ORA 分层 |
| [`$dezirobroso-replay`](skills/dezirobroso-replay) | 可回放绘画时间线、真实历史回放、2.5D 拆层爆炸与高清过程视频制作 |
| [`$dezirobroso-soundtrack`](skills/dezirobroso-soundtrack) | 无调性程序化拟音/节点音轨（`foley`）叠加外部纯音乐（`mix`）、内置合成配乐与混流 |
| [`$dezirobroso-edit`](skills/dezirobroso-edit) | 绘画过程与 2.5D 拆层视频导演剪辑（Dezirobroso + MyGo Render + GoCut 横竖双版成片） |
| [`$dezirobroso-pixel`](skills/dezirobroso-pixel) | 像素画、Aseprite、逐帧动作、分镜检查和视频导出 |
| [`$dezirobroso-inochi`](skills/dezirobroso-inochi) | Inochi2D 绑定、INP 导出、动作修复和直播验收 |
| [`$dezirobroso-promo`](skills/dezirobroso-promo) | 宣传片制作：精灵动作、应用界面演示、MyGo 渲染、配乐音效与成片验收 |
| [`$dezirobroso-pet`](skills/dezirobroso-pet) | 桌宠制作与动作调校、自主行为、演示视频录制和验收 |

八个入口可以独立使用，共用同一套 CLI 和可选 MCP 服务（**40 个整合工具**，支持 `--profile all` = 40 / `--profile live2d` = 37 / `--profile pixel` = 10，并通过 `legacyHandlers` 静默兼容全部 **73 个历史工具名**；详见[v0.4.45 工具整合与一致性审计文档](docs/v0445-consolidation-and-parity.md)）。v0.4.45 在原有能力标志基础上新增 `split_parity`/`combo_stress`/`rig_mirror`/`corner_synth`/`part_inpaint`/`structural_audit`/`outfit_merge_inp`/`mcp_profiles`，并保留全部 v0.4.20–v0.4.40 能力标志（`nijilive_renderer_available`、`auto_normal_map`/`rig_transfer`/`pixel_compile`/`mesh_opt`/`stroke_vfx`、`motion_fx`/`head_turn_25d`/`cast_shadows`/`prosody_choreograph`/`motion_retarget`/`collision_2d`/`multi_rig_presets`、`turnaround_compile`/`side_guide`/`correspondent_mesh`/`dzi6_postfx`/`adaptive_remesh`/`rig_doctor`、`ribbon_mesh`/`physics_preset`/`wind_tunnel`/`fold_shading`、v0.4.37 的 13 项高阶绘画标志 `perspective_grid`/`path_fillet_smooth`/`ribbon_brush`/`color_balance_selective_lut`/`uv_brush_texture`/`anime_atmosphere_fx`/`halftone_ramp`/`art_brush`/`path_blend`/`speech_bubble`/`rich_text_spans`/`resize_canvas`/`palette_audit`，以及 v0.4.40 的 `hand_rig`/`vbridger_mouth`/`jelly_eye`/`joint_cap`/`outfit_packer`/`tier_audit`）。v0.4.55 安装包（`dezirobroso-0.4.55-windows-x64-setup.exe`）在 skills 目录提供这八个技能（在 v0.4.47 `grip-kit`/`prop-ik`/`leg-ik` 基础上新增生物力学三重守卫、手性朝向 3 通道真值表、`PropRig` 道具反挂专用手型包、手-道具穿模审计与真 Alpha 像素手部尺度守恒审计，并在 v0.4.55 新增纯 Go 3D 固定骨长 FK 手部形态参照 `hand-synth`、`grip-kit -slice-painted` 三明治自动拆层器、`hand_sausage_fingers` 轮廓门禁与转身 18° 交叉淡化/侧肢锚定，新增能力标志 `hand_synth`/`prop_kit_slicer`）。**v0.4.65** 聚焦纯矢量上游自动拆层、S+ 商业模型无损往返与单一立绘真源工作流：1）新增纯矢量自动拆层引擎 `vector-split`（MCP：`workbench_compile_rig_part(part_type="vector_split", ...)`，旧别名 `workbench_vector_split`，能力标志 `vector_auto_split`），支持 `capsule`/`strips`/`cutline`/`polygons`/`components`/`underpaint` 六种模式与 `-auto` 语义拆层蓝图，100% 保留可编辑矢量 `Marks` 与 `Shapes`（零 `Mark.Image`）；`.inp` 导出已原生支持 `Layer.Mask`；`joint-cap` 与 `part-inpaint` 默认 `-vector-mode auto` 优先写回纯矢量拆层/补肉，`sync-from-inp` 仅用于外部第三方 `.inp` 或纯位图工程。2）完整 S+ `.inp` 原生往返与单一真源防双叠烘培：支持 `VertsPx`、`CropPx`、显式浮点 `ZSort`、`SimplePhysics` 预注册与参数绑定、`Node` 不透明度、`AllowEmpty`、无环级联遮罩与 `Part` 子组重挂；当 `InochiPartStyle`、`rig.Masks` 或参数 `opacity` 绑定已接管运行时合成时，`renderMotionTexture` 自动跳过图层级对应属性以防止平面 PNG / 绘画时间轴与 `.inp` 导出双重叠加；工作区新增事务化 `remove_shape` 操作（自动拒绝删除仍在被引用的形状或生成器形状），支撑清理死层与冗余形状后的单一真源主工程。3）绘画回放升级：新增 `-group-variant` 多衣装切换（共享隐藏组自动归入首槽绘制并写入后续槽位 `variant_shows`）、右侧实时图层栈 `-layer-panel`、`.inp` 直通绘画时间轴源以及渐进渲染/笔刷增强。**v0.4.62** 新增双向 `.inp` ↔ 绘制工程同步与自动拆层直写工程能力：1）新增 `sync-from-inp` / `inochi-sync -to-project` / `workbench_sync_inochi_texture(direction="to_project")`（旧别名 `workbench_sync_inp_to_project`），自动沿父子层级累加 `zSort`、去除 `Session Stage` 缩放、反预乘直 Alpha PNG、按参数默认值标记 `alternate` 隐藏差分、保留未改动原矢量图层，并通过 `-anchor-group` 支持跨组精准交错排序（能力标志 `inp_sync_to_project`）；2）`joint-cap`、`part-inpaint`、`grip-kit -slice-painted` 与 `ora-split` 全部接入 `-commit` / MCP `commit=true`，共享 `workspace.CommitSplitLayers` 原子提交回绘制工程并维护单一真相源（能力标志 `auto_split_project_commit`）；3）提案上限 `MaxProposalBytes` 提升至 `128 MiB` 以适配 600+ 层商业多套装工程。**v0.4.61** 新增三项核心更新：1）纯 Go 恒宽 Bishop 标架 Elastica MAP 弯袖求解器（`sleeve-solve` / `workbench_compile_rig_part(part_type="sleeve_map")`，含 `hairpin > 120°` 锐角宽弧补偿、真实静止面积障碍校验与 PCG 自适应迭代，能力标志 `sleeve_map_solver`）；2）DZI7 `FLAG_SKIP_READBACK` 物理预热跳过绘制与 `glReadPixels`（`dezirobroso-inochi.exe` / `dezirobroso-nijilive.exe` 升级为 DZI7，兼容 DZI2–DZI6，能力标志 `dzi7_skip_readback`）；3）零中间 PNG 三阶段直通 FFmpeg 视频导出（`inochi-render -video`/`-bg`/`-codec`/`-crf` / `workbench_render_inochi(video=true)`，支持 `h264_nvenc` 自动探测与 `libx264` 回退及透明 `.webm` VP9）与多核 `bufio` 缓冲 PNG 编码池（300 帧 `1280×760` 导出实测 ~93s → 13.22s，纯渲染编码 47.8 FPS，能力标志 `direct_video_render`）。**v0.4.60（规划与长期路线图见 [RoadMap.md](RoadMap.md)）** 新增七项核心能力：1）自动多骨骼柔性权重场（`mesh-opt -mode auto-weights` / `workbench_mesh_tool(mode="auto_weights")` 并接入默认 `AutoRig`）；2）进阶 IK（单骨 IK / Soft IK / Stretch & Compress / 关节 ROM / Pin 骨 / 统一优先级 / Bone Switch）；3）全骨骼 TRS + 骨盆根运动烘焙与 2D 参数空间自适应误差烘焙（`Skel::IK2D::*`）；4）全身联合 IK 求解器（`fullbody-ik` / `workbench_compile_rig_part(part_type="fullbody_ik")`）；5）像素编译器 V2（`pixel-compile` `-res-preset`/`-temporal-stable`/`-merge-dups`/`-foot-layer`/`-apply-patches`）；6）桌宠环境 IK 与高精/像素双模切换（`-pixel-scene`/`-pixel-mode`/托盘切换）；7）工作台可视化骨骼拖拽与顶点权重编辑面板，新增能力标志 `auto_skin_weights`/`advanced_ik_solver`/`full_trs_bake`/`fullbody_ik`/`pixel_compiler_v2`/`pet_dual_mode_ik`。v0.4.51 把桌宠的腿改成真正的两段骨骼：`skeleton` 清单里的 `thigh_*`/`shin_*` 烘焙成 `Skel::Joint2D::<部件 id>` 双轴参数，网格步长由 `joint_step_deg` 决定（默认 15°，上限 12 步），鞋纳入小腿蒙皮所以不再与腿分离，走动动作按渲染标定求解支撑脚角度，脚相对屏幕不再滑动。v0.4.52 修好了原生渲染器的帧时钟——D 语言把 double 默认初始化为 NaN，物理驱动一直拿不到时间步长，耳坠、飘带和头发从来没动过；同时给头发加了 root+tip 两段摆锤链，并新增 `BrowRaise`（抬眉）和 `MouthShape`（圆口/阔口）两个表情参数。绘画回放与 2.5D 拆层视频制作使用 dezirobroso-replay，程序化拟音与纯音乐混合配乐使用 dezirobroso-soundtrack，结合 MyGo Render 与 GoCut 的横竖屏导演剪辑使用 dezirobroso-edit，直播模型制作与验收使用 dezirobroso-inochi，桌宠动作、自主行为和演示视频使用 dezirobroso-pet。

安装版自带纯 Go 原生 MCP 服务（`dezirobroso-mcp\dezirobroso-mcp.exe`，单文件原生可执行程序，无需 Python 运行时）和 Inochi2D 验证组件。把安装目录下 `dezirobroso-mcp\dezirobroso-mcp.exe` 的完整路径设为 MCP 客户端的 stdio 命令，并传入 `--workspace` 和已存在的画稿目录。客户端配置示例中请替换两个路径。

```toml
[mcp_servers.dezirobroso]
command = 'C:\Users\YourName\AppData\Local\Programs\Dezirobroso\dezirobroso-mcp\dezirobroso-mcp.exe'
args = ['--workspace', 'D:\Art']
```

MCP 会自动找到同一安装中的 CLI。升级时，把原有 MCP 服务项更新为上述配置。生成的文件默认写入画稿工作区下的 `out\agent-workbench`。

参考图和画稿已对齐时，`workbench_review_likeness` 可按面部、发束等自定义区域核对。它分别报告外轮廓、笔线方向与位置、共同可见区域的色差，并输出初稿与修订稿对照。填写 `previous` 可同时核对上一版。命令行和 MCP 还提供 `dezirobroso ref-audit -ref REFERENCE.png [-out DIRECTORY] [-propose REQUEST.json] PROJECT`（`workbench_ref_audit`），基于图层遮挡归因统计各层可见像素 ΔE p50/p95 与轮廓 IoU，自动检测被遮挡色块泄露、色带分层、锯齿轮廓与内部镂空缺陷，生成四联诊断图并可输出遮挡安全的 `plan -request` 调色提案。针对需要多手势/表情/配件换图差分的工程，原生支持 `set_layer_variant`、`export -variant GROUP=NAME`（`workbench_export_drawing`）以及 `dezirobroso variant (list|sheet|audit)`（`workbench_variant`：核对接口 IoU、宽/面积比例、纯底色与明度一致性、凸包团块实心度、内部结构线密度与轮廓位移并生成四联对照板）。

### 查看桌宠动作

安装目录的 `examples` 提供「拾贝手记」与「潮汐灯」的可编辑计划、INP、桌宠包、演示时间线和连帧图。「拾贝手记」还附有分层 SVG。把示例复制到可写目录后，打开工作台中的 `.dzpet`，载入同目录的 `demo.json`，暂停在换手或关节转折处，点击「导出当前帧前后九格图…」。CLI 与 MCP 还可以只看指定区域。详见[桌宠制作与回放](docs/desktop-pet.md)。

### 直播稿的创作与验收

1. 线稿和底色阶段先标记每个活动部件的连接处和会被挡住的区域。前发、贴脸发束和出现在颈肩的发梢应对应到同一运动范围。
2. 给相对运动的部件补画稳定的重叠区。需要连续过渡的画面可用共同的变形网格，绘画图层仍可分开编辑。
3. 从实际直播模型截取同画布的透明帧。对照中立、左右转头、闭眼、张口、衣料运动和回正，特别查看相邻部件同时活动的姿态。
4. 把双眼、眼角和唇边以原像素放大，对照画稿和中立帧，查找贴图边缘的白线。再看半闭眼、全闭眼和转头眨眼，确认眼球和旧眼线都被覆盖，刘海与脸部底色之间没有露出局部接缝。
5. 即使主要用于半身直播，也用全身取景单独测试头部面捕。对照上一版的领口、锁骨和胸衣轮廓，同时确认双腿和鞋底保持站姿。把裙摆和可见腿部设为独立检查区，观察腰部接缝、轻摆与停稳。关闭独立的风力输入再录一次，确认裙摆随身体起停。
6. 验收躯干摆动时，跟踪胸廓上的多个标记点，扣除整体平移和旋转，再检查剩余的内部位移。组合测试俯仰、左右转头和侧倾的参数，分别量中央颈部与胸廓网格的伸缩，避免把胸口的变形转移到脖子上。

用 `workbench_review_motion` 检查这些透明帧。它会标出角色内部的窄露底裂缝，也会在补偿动作位移后查找意外暗线。按回放顺序输入多张帧可定位间歇出现的异常。用 `attachments` 指定相邻的发束或饰件，可核对它们在同一动作中是否都发生了位移。选区要有足够的纹理，`margin_px` 用于避开活动的外轮廓。把标记和低置信度匹配放回原始回放复核，尤其要看开口、轮廓和纹理变化明显的位置。

## 源码工具与回归测试

源码中的 [像素动画包](pilot/development/pixel)（纯 Go 实现，`pilot/development/pixel/*.go`）包含桃花精灵的肩袖骨架、行走、起跳、欢呼、分镜和音效。角色动作生成需要与图层布局匹配的 ORA 原稿，原稿未随仓库分发。[布料实验](pilot/development/cloth) 包含帘布模拟和 Inochi2D 飘带动作烘焙工具。

从仓库根目录运行以下命令。回归测试覆盖全部 Go 包（含纯 Go 替代的像素、参考诊断、MCP 服务、桌宠与验证工具），回放脚本会运行 Go 测试和静态检查，并将结果写入新目录。重复运行时请换一个输出目录。

```powershell
go test -count=1 ./internal/... ./cmd/... ./pilot/...
go -C desktop/mygo test -count=1 ./...
./pilot/run.ps1 -OutputDir out/replay-034
```

## 从源码构建

构建机需要 Windows x64、PowerShell 7、Go 1.27.3 和 Inno Setup 6。然后从仓库根目录运行：

```powershell
go test ./...
go -C desktop/mygo test ./...
./packaging/build-windows.ps1 -Version 0.4.65
```

安装程序（`dezirobroso-0.4.65-windows-x64-setup.exe`）和 SHA-256 校验文件写入 `out/releases/v0.4.65`（默认同时构建并打包 `dezirobroso-inochi.exe` 与 `dezirobroso-nijilive.exe`，传入 `-SkipNijilive` 可跳过 sidecar 构建）。`dezirobroso-mcp\dezirobroso-mcp.exe` 直接编译为单文件纯 Go 原生可执行程序，不包含 Python 运行时。安装目录的 `licenses` 包含随应用分发的第三方组件许可。
