# Dezirobroso v0.4.20 跨领域纯 Go 创作与绑定增强

`v0.4.20` 在保持 **100% 纯 Go（`CGO_ENABLED=0`）、零新增外部依赖** 与 **官方 Inochi2D v0.8.7 向后兼容** 的前提下，新增五个独立纯 Go 引擎包并完整接入 `internal/pilot`、CLI（`cmd/dezirobroso`）与原生 MCP 服务（`internal/mcpserver`，工具总数从 `46` 扩充至 `51`）。

`dezirobroso capabilities` 与 MCP `workbench_capabilities` 现同时声明以下五项能力标志：
`auto_normal_map`、`rig_transfer`、`pixel_compile`、`mesh_opt`、`stroke_vfx`。

---

## 1. 2.5D SDF 自动法线/凹凸贴图与重打光（`internal/normalmap`）

从任意带透明通道的 2D 分层原画部件自动推导 2.5D 体积高度场与切线空间法线贴图，并可直接嵌入官方 Inochi2D v0.8.7 `.inp` 的 `TEX_SECT` 贴图槽位 2（`textures[2]`，即 `BumpPNG`），无需手工绘制法线图。

- **核心算法（面向已上色二次元原画默认优化）**：
  - 精确 $O(W \cdot H)$ Felzenszwalb-Huttenlocher 可分离平方欧氏有向距离场（`ComputeSignedDistance`）。
  - 六种 2.5D 高度轮廓：`pillow`（**默认**，平滑鼓包）、`dome`（球面穹顶）、`bevel`（斜角倒边）、`cylinder`（柱面）、`flat`（面部安全：内部精确正面 `(0,0,1)` + 仅外轮廓 `RimWidthPx` 默认 `6px` 微妙边缘倒角）、`face_sdf`（Genshin/NPR 风格水平左右脸面法线过渡 + 外缘倒角，零额头/下巴纵向蛋壳梯度）；支持 `RadiusPx`、`RimWidthPx`、`Strength`（composite 默认 `0.55`）、`InvertY`（OpenGL `+Y up` / DirectX `+Y down`）、笔触方向各向异性（`StrokeAngleRad`/`Anisotropy`）、`DepthBias` 与平滑滤波（`BlurPasses`）。
  - **整体外轮廓融合（`mode=composite`，默认）**：`GenerateComposite` 将角色统一外剪影 SDF（默认权重 `silhouette_weight=0.72`）与接缝处自动衰减的局部起伏（`local_relief=0.35`）融合，彻底消除逐层独立 `dome` 在臂↔袖、躯干↔披肩、颈↔胸等内部接缝处产生的「气球香肠」鼓包与黑边，同时输出无接缝的 `PerLayerNormals` 供 `.inp` `BumpPNG` 导出；另保留 `mode=per_layer` 兼容模式。
  - **面部安全 NPR 保护（`face_mode=flat`，默认）**：按 `autorig.ClassifyLayer` 语义角色自动识别 `face`/`eye_*`/`iris_*`/`blush`/`mouth` 等五官层并生成保护掩膜（`Protection`），使脸心、眼白、虹膜与高光免受球面法线压暗，同时在受光侧脸颊/下颌外轮廓保留干净的方向性边缘光；另支持 `face_mode=sdf_shadow`（水平柔影）、`rim_only`（零内部明暗，仅外缘光）与显式 `dome`。
  - **二次元保色重打光（`light_mode=anime`，默认）**：`DefaultLightConfig()` 与 `RelightWithProtection` 采用高亮度暖环境底色（`AmbientColor=[0.84, 0.80, 0.82]`）、暖桃粉阴影色偏（`ShadowTint=[0.96, 0.84, 0.88]`）、柔和肩部高光滚降、`double_shadow_guard=0.75`（自动识别原画已绘制阴影 `lum < 0.55` 并抑制二次压暗发脏）与仅作用于受光外缘的方向性轮廓光（`RimStrength=0.28`、`RimPower=2.5`）；另提供 `light_mode=rim_only`（100% 保留原画内部色彩，仅加受光外缘光）与经典物理漫反射 `light_mode=physical`。
  - **自动静止态可见性过滤**：`normal-map` / `workbench_generate_normal_map` 与 `export -auto-normal` 默认自动跳过隐藏图层、隐藏图层组、零透明度层、`alternate` 差分替换层以及 `InochiRig` 中默认 `opacity=0` 的替换部件（如举麦替换手、眨眼闭眼层），并在结果中汇报 `skipped_hidden_parts`；需要预览特定差分组合时传入 `-variant GROUP=NAME,...`，需包含全部隐藏部件时显式传入 `-include-hidden`。
- **Inochi2D 集成**：
  - `InochiPartStyle` 支持可选字段 `auto_normal`（`InochiAutoNormal`，含 `mode`、`face_mode`、`silhouette_weight`、`local_relief_strength` 等）；全局导出支持 `InochiWriteOptions.AutoNormalMap`（优先级 `BumpPNG > PartStyle.AutoNormal > Global`）。
  - 导出时对静止可见部件执行全画布 `GenerateComposite` 预通道裁切输出无接缝 `textures[2]`，对静止隐藏替换部件单独生成角色感知法线，完全兼容 `stock-inochi-0.8` 并通过 `inoverify.VerifyINPBytes`。
- **CLI**：
  ```powershell
  # 导出 .inp 时自动生成并嵌入无接缝 + 面部安全 2.5D 法线贴图（默认 pillow + composite + flat）
  dezirobroso export -format inp -auto-normal [-normal-profile pillow|dome|bevel|cylinder|flat|face_sdf] `
    [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome] [-normal-strength F] -out model.inp PROJECT

  # 单独导出各部件无接缝法线贴图或渲染二次元安全 2.5D 重打光预览（自动跳过隐藏/差分/默认隐藏替换件）
  dezirobroso normal-map -project PROJECT [-rev ID] [-profile pillow|dome|bevel|cylinder|flat|face_sdf] `
    [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-silhouette-weight F] [-local-relief F] `
    [-radius N] [-strength F] [-invert-y] [-variant GROUP=NAME,...] [-rig rig.json] [-include-hidden] -out out/normals
  dezirobroso normal-map -project PROJECT [-rev ID] [-relight] [-light-mode anime|rim_only|physical] `
    [-face-mode flat|sdf_shadow|rim_only|dome] [-double-shadow-guard F] [-rim-strength F] [-cel-steps N] `
    [-variant GROUP=NAME,...] [-rig rig.json] [-include-hidden] -out relight.png
  ```
- **MCP**：
  - `workbench_generate_normal_map`（必填：`project`；可选：`revision`、`profile`（含 `flat`/`face_sdf`）、`mode`（`composite|per_layer`）、`face_mode`（`flat|sdf_shadow|rim_only|dome`）、`light_mode`（`anime|rim_only|physical`）、`double_shadow_guard`、`silhouette_weight`、`local_relief`、`rim_strength`、`radius`、`strength`、`invert_y`、`relight`、`cel_steps`、`variant`、`rig`、`include_hidden`；返回 `mode`、`face_mode`、`light_mode`、`skipped_hidden_parts`）。
  - `workbench_export_inochi` 可选参数：`auto_normal_map`（bool）、`normal_profile`（`pillow|dome|bevel|cylinder|flat|face_sdf`）、`normal_mode`（`composite|per_layer`）、`normal_face_mode`（`flat|sdf_shadow|rim_only|dome`）、`normal_strength`（number）。

---

## 2. 无损原画改稿 / 换装绑定迁移（`internal/rigtransfer`）

解决原画改稿、局部微调轮廓或替换服装后因 `E_REBIND` 需要重新手绑网格与关键形态的问题，将旧版 `InochiRig` 的形变场、骨骼蒙皮权重与挂点无损迁移至新版轮廓网格。

- **核心算法**：
  - 基于 Hormann-Floater 精确 2D 均值坐标（**MVC**，`ComputeMVC`/`EvalMVC`）处理任意凸/非凸多边形内部插值，结合归一化 2D 薄板样条径向基函数（**TPS-RBF**，`U(r) = r^2 \ln r`）处理外部平滑外推与显式地标钉住，支持 `hybrid`（默认）、`mvc`、`rbf` 三种模式。
  - 自动执行质心/PCA 朝向/边界相位对齐，并通过局部极分解雅可比推动（或 `PreserveMagnitude` 保持绝对像素幅度）传递参数形变增量，同时迁移 `Skeleton.Skin` 蒙皮权重与 `Attachment` 锚点。
  - 内置三阶段迭代翻折修复（`RepairFolds`，默认开启）与 `rest_v1` 哈希重配准。
- **CLI**：
  ```powershell
  dezirobroso transfer-rig -old OLD_PROJECT [-old-rev ID] -new NEW_PROJECT [-new-rev ID] `
    [-rig old-rig.json] [-method hybrid|mvc|rbf] [-cage-samples 48] [-preserve-magnitude] `
    [-repair-folds=true] [-out-rig new-rig.json] [-apply]
  ```
- **MCP**：
  - `workbench_transfer_rig`（必填：`project`；可选：`source_project`、`source_revision`、`target_revision`、`rig`、`method`、`cage_samples`、`preserve_magnitude`、`repair_folds`、`out_rig`、`commit` 默认 `true`）。

---

## 3. 语义矢量 / 骨骼 → 洁净像素场景编译器（`internal/pixelcompile`）

将高分辨率声明式矢量分层工程或带绑定动画的部件直接编译为配色锁定、无半透明脏边、带连接体检的 `dezirobroso-pixel-scene-v1` 与多层 `.aseprite` 文件。

- **核心算法**：
  - 精确 sRGB ↔ 线性 RGB ↔ **OKLab** 感知色彩空间转换与最近色匹配，避免欧氏 RGB 量化带来的色偏发灰；支持 `brief.palette` 配色令牌或确定性 OKLab 中位切分调色板提取（`ExtractPalette`），并支持可选 2×2 / 4×4 Bayer 有序抖动（`DitherStrength`）。
  - 逐层精确面积覆盖盒滤波下采样 + 硬二值透明度阈值（`AlphaThreshold` 默认 `0.45`，严格输出 `0` 或 `255` Alpha，零半透明脏边）。
  - 像素画专项清理：孤立 1px 噪点清除（`RemoveOrphans`，自动保护面积 `<= 4px` 的精细眼部/高光与 1px 对角线）、可选 4 邻域 1px 描边合成（`AutoOutline`）以及 L 型双厚锯齿角清理（`CleanOutline`，严格保持 8 连通性与实心直角）。
  - 按 `ZOrder` 合成并保留紧裁切单层 cel（记录 `(AtX, AtY)` 偏移），基于 SHA-256 跨帧去重写出 `cels/cel_<hash>.png` 与 `scene.json`，并内置 4/8 邻域 + 前景遮挡 `contacts` 连接体检。
- **CLI**：
  ```powershell
  dezirobroso pixel-compile -project PROJECT [-rev ID] [-rig rig.json] -width 64 -height 64 -out out/pixel-scene `
    [-max-colors 16] [-clean-outline=true] [-remove-orphans=true] [-auto-outline] `
    [-dither 0] [-aseprite=true] [-frames 1] [-action idle] [-duration-ms 100]
  ```
- **MCP**：
  - `workbench_compile_pixel`（必填：`project`、`width`、`height`；可选：`revision`、`rig`、`max_colors`、`clean_outline`、`remove_orphans`、`auto_outline`、`dither`、`aseprite`、`frames`、`action_name`、`duration_ms`）。

---

## 4. 2D ARAP 网格自动修复与关节遮挡补肉（`internal/meshopt`）

面向 Live2D / Inochi2D 常见的大角度形变翻折撕裂与转头/抬臂露缝问题，提供纯 Go 几何优化与贴图外扩补肉工具。

- **ARAP 网格自动修复（`arap` 模式）**：
  - 基于经典 Sorkine-Alexa 2D 局部-全局 **ARAP**（As-Rigid-As-Possible）算法：对称余切权重（正定钳制，兼容钝角三角形）、闭式精确 2×2 $SO(2)$ 纯旋转（$\det=+1$，零镜像翻转）与 Jacobi 预处理共轭梯度（PCG）求解。
  - `OptimizeRigARAP` 遍历 `InochiRig` 中每个形变部件的全部关键形态，自动识别翻折三角形与过度拉伸（`MaxStretchRatio` / `MinAreaRatio`），钉住健康边界点平滑修复并报告修复前后 `BeforeFolds`/`AfterFolds` 与 `BeforeMaxStretch`/`AfterMaxStretch`。
- **自动遮挡补肉（`bleed` 模式）**：
  - 基于精确 $O(W \cdot H)$ 2D 欧氏 Voronoi 距离变换，从轮廓向内采样 `SampleDepthPx` 像素的纯净底色（自动避开深色线稿，绝不拖脏黑边），按全向或指定方向锥（`Direction` + `ConeAngleDeg`）向外延伸 `MarginPx` 像素隐藏补肉，支持边缘羽化（`FeatherEdgePx`）与自动画布扩展（返回精确原点偏移 `OffsetDX`/`OffsetDY` 保持世界坐标零漂移）。
- **CLI**：
  ```powershell
  # ARAP 修复 InochiRig 全部形变关键帧中的翻折与过度拉伸
  dezirobroso mesh-opt -mode arap -project PROJECT [-rev ID] [-rig rig.json] `
    [-max-stretch 1.8] [-min-area-ratio 0] [-out-rig healed-rig.json] [-apply]

  # 部件 PNG 自动遮挡补肉（避开深色描边）
  dezirobroso mesh-opt -mode bleed -in part.png -out part-bleed.png `
    [-margin 16] [-dir-x 0 -dir-y -1] [-cone 90] [-expand=true] [-feather 0] [-sample-depth 3]
  ```
- **MCP**：
  - `workbench_optimize_mesh`（必填：`mode` 取 `"arap"` 或 `"bleed"`；`arap` 需 `project`，可选 `revision`、`rig`、`max_stretch`、`min_area_ratio`、`commit`；`bleed` 需 `input`，可选 `margin`、`dir_x`、`dir_y`、`cone`、`expand`、`feather`、`sample_depth`）。

---

## 5. 手绘沸腾线（Line Boil）与弧长笔触生长特效（`internal/strokevfx`）

为矢量插画、绘画回放与 Inochi2D 模型提供确定性手绘抖动（On Twos / On Threes 步进）与精确弧长笔触揭幕特效。

- **核心算法**：
  - **手绘沸腾线（`boil`）**：确定性相干谐波法向扰动，支持 `HoldFrames`（`2` = 一拍二 / `3` = 一拍三）、`CycleFrames` 循环相位、`PreserveEndpoints`（五次方衰减锁死端点防止关节脱节）与 `ClosedLoop`（闭合轮廓无接缝跳变）。
  - **Inochi2D 沸腾线烘焙（`bake-boil`）**：通过 `BakeLineBoilIntoRig` 为指定部件烘焙 `InterpolateMode: "Stepped"` 的 `Boil::Phase` 形变参数与原生 `.inp` `"animations"` `"line_boil"` 循环轨道，在标准 `stock-inochi-0.8` 渲染器中零开销播放手绘沸腾效果。
  - **弧长笔触生长（`growth`）**：支持 `sequential`（顺序）、`parallel`（并行）与 `cascade`（级联，`Overlap 0..0.9`）三种编排以及 `linear`/`ease_out`/`ease_in_out` 缓动，按精确弧长重采样裁剪矢量路径并支持笔锋收尖。
- **CLI**：
  ```powershell
  # 渲染手绘沸腾线单帧预览（一拍二 / 3 相位循环）
  dezirobroso stroke-vfx -mode boil -project PROJECT [-rev ID] [-frame 0] [-amplitude 1.2] [-freq 0.06] [-hold 2] [-cycle 3] [-seed 1] [-layers ID,...] [-scale 1] -out boil.png

  # 渲染矢量笔触生长进度帧
  dezirobroso stroke-vfx -mode growth -project PROJECT [-rev ID] [-progress 0.5] [-growth-mode sequential|parallel|cascade] [-overlap 0.35] [-ease linear|ease_out|ease_in_out] [-layers ID,...] [-scale 1] -out growth.png

  # 将步进沸腾线烘焙进 InochiRig（生成 Boil::Phase 与 line_boil 动画）
  dezirobroso stroke-vfx -mode bake-boil -project PROJECT [-rev ID] [-rig rig.json] [-amplitude 1.2] [-freq 0.06] [-hold 2] [-cycle 3] [-seed 1] [-parts ID,...] [-out-rig boiled-rig.json] [-apply]
  ```
- **MCP**：
  - `workbench_stroke_vfx`（必填：`project`、`mode` 取 `"boil"` | `"growth"` | `"bake_boil"`；可选：`revision`、`frame`、`amplitude`、`freq`、`hold`、`cycle`、`seed`、`progress`、`growth_mode`、`overlap`、`ease`、`layers`、`parts`、`scale`、`rig`、`commit`）。

---

## 6. CLI 与 MCP 入口总览

| 功能 | 纯 Go 包 | CLI 入口 | MCP 工具（51 项之一） |
| --- | --- | --- | --- |
| 2.5D 法线贴图与重打光 | `internal/normalmap` | `normal-map`、`export -auto-normal` | `workbench_generate_normal_map`、`workbench_export_inochi` |
| 原画改稿绑定迁移 | `internal/rigtransfer` | `transfer-rig` | `workbench_transfer_rig` |
| 矢量/骨骼→像素编译 | `internal/pixelcompile` | `pixel-compile` | `workbench_compile_pixel` |
| ARAP 网格修复 & 补肉 | `internal/meshopt` | `mesh-opt -mode arap\|bleed` | `workbench_optimize_mesh` |
| 沸腾线 & 笔触生长 VFX | `internal/strokevfx` | `stroke-vfx -mode boil\|growth\|bake-boil` | `workbench_stroke_vfx` |
