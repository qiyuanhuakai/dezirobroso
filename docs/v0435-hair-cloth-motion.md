# Dezirobroso v0.4.35 · 发丝与布料流线网格、语义物理预设、虚拟风洞与折痕动态明暗文档

本文档记录 `v0.4.35` 新增的四大纯 Go（`CGO_ENABLED=0`）发丝与布料动态增强能力、对应 API、`pilot` 入口、CLI 命令与 4 个新增 MCP 工具（总工具数 `63 → 67`，`ServerVersion = "0.4.35"`）。所有导出 `.inp` 与参数绑定均严格兼容官方 Inochi2D v0.8.7（`stock-inochi-0.8`），不引入任何自定义着色器或破坏性协议扩展。

能力标志（`workbench_capabilities` 顶层与 `engine` 均返回 `true`）：

- `ribbon_mesh`
- `physics_preset`
- `wind_tunnel`
- `fold_shading`

---

## 1. 流线型中轴带状网格生成（`internal/ribbonmesh/`）

从发丝、飘带、裙褶、衣袖和尾巴等细长部件的 Alpha 轮廓中提取中轴脊线，生成沿流向对齐的规则四边带状三角网格，并自动保证几何无翻折、拓扑与官方 `InochiTopology` 兼容：

- **中轴提取与流向配置（`medial.go`）**：
  - `RootMode`：`RootModeAuto`（`"auto"`，默认取最上方端点 `-Y`）、`RootModeTop`（`"top"`）、`RootModeBottom`（`"bottom"`）、`RootModeLeft`（`"left"`）、`RootModeRight`（`"right"`）、`RootModeAnchor`（`"anchor"`，取最接近 `Options.RootAnchor` 的端点）。
  - `DefaultOptions()`：`SpineSegments = 8`（范围 `3..64`）、`CrossCols = 3`（范围 `2..9`）、`TipDensityBias = 1.5`（范围 `0.25..4.0`，向末端加密分段）、`MarginPx = 2.0`、`AlphaThreshold = 16`、`WeightPower = 1.35`、`BoneCount = 4`（设为 `0` 关闭骨骼与蒙皮权重生成）。
- **带状网格与双绕序输出（`strip.go`）**：
  - `GenerateRibbonMesh(img, opts) (*RibbonMeshResult, error)`：沿脊线法向执行带曲率斜接限位（miter limit）的不对称半宽裁剪与安全收缩，避免弯曲内侧四边形翻折；同步输出数学坐标 CCW 绕序 `Tris` 与屏幕 Y 向下 `InochiTopology` 负面积绕序 `Indices`（上限 `4096` 顶点 / `8192` 三角形），并附带单调 `RootWeights`、可选脊柱骨骼链 `Bones` 与平滑 LBS 蒙皮权重 `Skin`。
- **`pilot` 入口（`internal/pilot/v0435_hair_cloth.go`）**：
  - `GenerateRibbonMeshForRig(ctx, rev, rig, opts)`：自动选取发丝/布料/飘带/裙摆/衣袖/尾巴目标部件，生成并通过 `InochiTopology` 校验后，调用 `rigtransfer.TransferPart` 无损重采样既有参数形变；可选合并唯一命名的脊柱骨骼与蒙皮权重至 `outRig.Skeleton`，最后刷新 `rest_v1`。
- **CLI / MCP**：
  - CLI：`dezirobroso ribbon-mesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-segments N] [-cols N] [-tip-bias F] [-root auto|top|bottom|left|right|anchor] [-skeleton] [-bones N] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`
  - MCP：`workbench_generate_ribbon_mesh` — 必填 `project`；可选 `revision`、`rig`、`parts`、`spine_segments`（8）、`cross_cols`（3）、`tip_density_bias`（1.5）、`root_mode`（`"auto"`）、`attach_skeleton`（false）、`bone_count`（4）、`role_overrides`、`out_rig`、`commit`（true）。

---

## 2. 语义动漫材质物理预设（`internal/physicspreset/`）

提供 7 套校准后的 2D 动漫材质物理预设，以 2–3 级根→中→梢（`root`/`mid`/`tip`）S 曲线级联摆锤搭配左右不对称频偏（失谐）与配套 XPBD `collision2d.ChainConfig` 参数，避免成对双马尾/鬓发完全同频同步摆动的机械感：

- **内置 7 套预设（`presets.go`）**：

| 预设 ID | 名称 | 级数 | 模型 / 映射 | 适用部位与特征 | XPBD 链节点 |
| --- | --- | --- | --- | --- | --- |
| `fine_hair` | Fine Hair | 2 | `Pendulum` / `AngleLength` | 刘海、碎发与短鬓发；高频利落、轻阻尼 | 4 |
| `long_hair` | Long Hair | 3 | `Pendulum` / `AngleLength` | 长后发、双马尾与高马尾；流畅 3 级 S 曲线 | 6 |
| `heavy_braid` | Heavy Braid | 3 | `Pendulum` / `AngleLength` | 粗辫；低频、强重力、稳重阻尼 | 5 |
| `silk_ribbon` | Silk Ribbon | 3 | `Pendulum` / `AngleLength` | 丝带、蝴蝶结与围巾；末端滞后显著、轻盈飘动 | 7 |
| `pleated_skirt` | Pleated Skirt | 3 | `Pendulum` / `AngleLength` | 百褶裙；腰部硬根、中末端适度展开 | 4 |
| `heavy_cloak` | Heavy Cloak | 3 | `Pendulum` / `AngleLength` | 厚重斗篷/披风；慢速大摆幅、强阻尼与高重力 | 5 |
| `fluffy_tail` | Fluffy Tail | 3 | `SpringPendulum` / `XY` | 蓬松尾巴；弹性挤压与二维跟随 | 5 |

- **左右失谐与级联规划（`builder.go`）**：
  - `DefaultDetuneRatio = 0.12`（范围 `0..0.25`）：自动匹配左右对称部件对施加确定性不对称频率失谐，并可通过 `DisableDetune` 关闭。
  - `BuildMultiStagePlan(parts, presetName, opts) (*PhysicsPlan, error)`：支持 `StageCount`（`1..3`，`0` 取预设默认）、`GravityScale`、`FrequencyScale`、`DampingScale`、`GainScale`，同时输出 `Pendulums`（各级 `SimplePhysics` 节点参数与权重区间）和配套 `Chains`（`collision2d.ChainConfig`）。
- **`pilot` 入口**：
  - `ApplyPhysicsPresetToRig(ctx, rev, rig, opts)`：写入 `PhysicsPreset::` 级联参数、根部钉住（pinned-root）分层摆动形变与 `SimplePhysics` 节点。
- **CLI / MCP**：
  - CLI：`dezirobroso physics-preset [-list] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] -preset NAME [-parts ID,...] [-stages N] [-detune F] [-disable-detune] [-gravity-scale F] [-frequency-scale F] [-damping-scale F] [-gain-scale F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]]`
  - MCP：`workbench_apply_physics_preset` — 可选 `list_only`（false）、`project`、`revision`、`rig`、`preset`、`parts`、`stage_count`（0）、`detune_ratio`（0）、`disable_detune`（false）、`gravity_scale`（0）、`frequency_scale`（0）、`damping_scale`（0）、`gain_scale`（0）、`role_overrides`、`out_rig`、`commit`（true）。

---

## 3. 纯 Go 虚拟风洞与冲击仿真审计（`internal/windtunnel/`）

在不启动 OpenGL 渲染窗口的前提下，以纯 Go 对摆锤链与 `collision2d` XPBD 发/布料链执行标准化激励仿真，量化回稳时间、过冲反弹、根部漂移与肩部穿模，并直出暗色工作室风格接触表 PNG：

- **4 种标准激励曲线（`impulses.go`）**：
  - `head_flick_stop`：快速横向甩头并在 `0.25 s` 急停，检验发丝过冲与收束。
  - `jump_land`：起跳→落地冲击过冲→屈膝缓冲，检验裙摆/长发纵向弹性。
  - `gust_pulse`：短时阵风脉冲，检验中末端滞后与抗发散稳定性。
  - `steady_breeze`：持续微风，检验自然飘动幅度与肩部碰撞摩擦。
- **6 项诊断码与默认阈值（`simulate.go`）**：
  - `EXCESSIVE_OSCILLATION`：反弹过零次数超过 `4`。
  - `SLOW_SETTLING`：收敛至峰值幅度 `5%` 以内的回稳时间超过 `1.2 s`。
  - `ROOT_DETACH`：根部锚点漂移超过 `2.0 px`。
  - `SHOULDER_CLIPPING`：与碰撞场（头/颈/肩/躯干）最大穿透深度超过 `1.0 px`。
  - `STIFF_BOARD`：最大末端位移 `< 2.0 px` 或最大弯折角 `< 1.5°`（僵硬如木板）。
  - `UNSTABLE_DIVERGENCE`：数值发散或角速度失控。
- **纯 Go 8 格诊断接触表（`sheet.go`）**：
  - `RenderDiagnosticStrip(report, colliders, opts)`：默认输出 `1280×360`、8 个关键时刻子图的深色 PNG（含标题与 `PASS`/`WARN`/`FAIL` 徽章、碰撞体轮廓、静止参考线与变形曲线、红点穿模标记以及底部振荡波形条）。
- **`pilot` 入口**：
  - `RunWindTunnelOnRevision(ctx, rev, rig, opts)`：从绑定与修订自动提取摆锤、XPBD 链（可叠加指定 `preset`）与碰撞场，返回 `*windtunnel.Report` 与接触表 `*image.NRGBA`。
- **CLI / MCP**：
  - CLI：`dezirobroso wind-tunnel -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-impulse head_flick_stop|jump_land|gust_pulse|steady_breeze] [-duration F] [-fps F] [-amplitude F] [-preset NAME] [-roles LAYER=ROLE,...] [-out-sheet FILE.png] [-out-json FILE.json]`
  - MCP：`workbench_run_wind_tunnel` — 必填 `project`；可选 `revision`、`rig`、`impulse`（`"gust_pulse"`）、`duration_sec`（0）、`fps`（0）、`amplitude`（0）、`preset`、`parts`、`role_overrides`、`out_sheet`、`out_json`。

---

## 4. 刚体不变折痕动态明暗与天使环高光滑动（`internal/foldshading/`）

基于 2D Kabsch/Procrustes 刚体对齐计算网格真实弯折曲率，确保角色整体平移或旋转时不会误触发假折痕阴影；仅使用官方 Inochi2D v0.8.7 原生混合模式与遮罩编译，参数绑定严格使用 `"Linear"` 插值：

- **2D 刚体不变曲率分析（`curvature.go`）**：
  - `ComputeFoldCurvature(restVerts, tris, deformedVerts, sensitivity)`：先通过 2D Kabsch/Procrustes 求解最优刚体旋转与平移对齐，再结合边压缩率与 1-ring Laplacian 残差计算每顶点曲率、`FoldIntensity`（`0..1`）、有符号弯折极性 `SignedBend`（`-1..1`）及切向滑动向量 `TangentShift`。纯刚体平移/旋转下 **`FoldIntensity < 1e-4`**。
- **官方 v0.8.7 兼容样式与线性通道编译（`shading.go`）**：
  - **折痕阴影**：自动配对或通过 `shadow_map` 指定的伴随阴影层设为原生 `BlendMode: "Multiply"` + 目标部件安全 `Mask`，并按关键帧 `FoldIntensity` 输出 `opacity` 通道（默认 `ShadowBaseOpacity = 0.05`、`ShadowMaxOpacity = 0.65`、暖冷暗紫偏色 `ShadowTint = [0.38, 0.30, 0.44]`）。
  - **天使环高光滑动**：伴随高光层设为原生 `BlendMode: "Screen"`（默认）或 `"AddGlow"` + 目标部件 `Mask`，按 `TangentShift` 编译 `translate_x` / `translate_y` 滑动通道（默认 `HighlightSlideGain = 0.50`、`MaxSlidePx = 18.0`）。
  - **插值约束**：所有生成参数通道的 `InterpolateMode` 固定为 `"Linear"`，**绝不在参数绑定上写入 `"Stepped"`**。
- **`pilot` 入口**：
  - `CompileFoldShadingIntoRig(ctx, rev, rig, opts)`：自动按图层命名配对阴影/高光伴随层（或采用显式 `ShadowMap`/`HighlightMap`），建立避免循环/嵌套冲突的安全遮罩并写入 `PartStyles` 与线性参数通道。
- **CLI / MCP**：
  - CLI：`dezirobroso fold-shading -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-shadow-map PART=SHADOW,...] [-highlight-map PART=HL,...] [-shadow-base F] [-shadow-max F] [-highlight-blend Screen|AddGlow] [-slide-gain F] [-max-slide F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`
  - MCP：`workbench_compile_fold_shading` — 必填 `project`；可选 `revision`、`rig`、`parts`、`shadow_map`、`highlight_map`、`shadow_base_opacity`（0.05）、`shadow_max_opacity`（0.65）、`highlight_blend_mode`（`"Screen"`）、`highlight_slide_gain`（0.5）、`max_slide_px`（18.0）、`role_overrides`、`out_rig`、`commit`（true）。
