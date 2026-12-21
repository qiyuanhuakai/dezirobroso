# Dezirobroso v0.4.31 · 多视角转身绑定、DZI6 动态后处理与一键体检文档

本文档记录 `v0.4.31` 新增的六大纯 Go（`CGO_ENABLED=0`）多视角转身制作与 `DZI6` 协同增强能力、对应 API、`pilot` 入口、CLI 命令与 6 个新增 MCP 工具（总工具数 `57 → 63`）。所有导出 `.inp` 默认严格兼容官方 Inochi2D v0.8.7（`stock-inochi-0.8`）；`DZI6` 渲染协议同时支持 `dezirobroso-inochi.exe` 与 `dezirobroso-nijilive.exe` 双后端并向后兼容 `DZI2`–`DZI5`。

能力标志（`workbench_capabilities` 顶层与 `engine` 均返回 `true`）：

- `turnaround_compile`
- `side_guide`
- `correspondent_mesh`
- `dzi6_postfx`
- `adaptive_remesh`
- `rig_doctor`

---

## 1. 多视角转身绑定编译器（`internal/turnaround/`）

将正面绑定与右侧面绑定编译为无缝衔接的 `FrontRig` / `SideRightRig` / 可选镜像 `SideLeftRig`（`scale_x = -1` 覆盖 `[-90°, -40°]`）组合模型，默认在 `45°` 附近按部位错开执行硬切换（`Stepped` 阶跃，消除半透明重影双影）：

- **错峰切换与重影审计（`handoff.go`）**：
  - `ViewKind`：`ViewFront`（`"front"`）、`ViewSideRight`（`"side_right"`）、`ViewSideLeft`（`"side_left"`）、`ViewBack`（`"back"`）。
  - `StaggeredHandoffSchedule(partRoles, handoffYawDeg, spreadDeg) []HandoffEntry`：默认 `45°` / 展开 `6°` 时依次切换：远眼 `38°` → 鼻子 `42°` → 脸部 `45°` → 嘴部 `48°` → 头发/躯干/手臂 `50°`。
  - `AuditHandoffGhosting(entries, yawSamplesDeg) GhostingAuditReport`：校验每对正侧部件在任意角度满足 `front + side == 1.0` 且无采样同时落入 `(0.15, 0.85)` 重影带。
  - **官方 0.8.7 `.inp` 兼容说明**：`InochiRig` JSON 与 `.inp` `animations` 支持 `"Stepped"`；由于官方 Inochi2D v0.8.7（`binding.d`）的参数绑定仅接受 `Nearest` / `Linear` / `Cubic`，在导出 `.inp` 参数绑定时将 `"Stepped"` 映射为等价硬跳变模式 `"Nearest"`，确保 `dezirobroso-inochi.exe` 与官方 Session 0.8 零崩溃加载。
- **轮廓对齐、镜像与共享参数总线（`turnaround.go`）**：
  - `CompileTurnaround(frontParts, sideRightParts, opts) (*TurnaroundPlan, *TurnaroundReport, error)`：通过 `rigtransfer`（MVC+RBF）与 `meshopt.SolveARAP` 在交界角对齐正侧轮廓、压低 `MaxContourJumpPx` 并保证零翻折；构建 `SharedParamBus` 跨正/侧/镜像侧连续同步眨眼、视线、口型、呼吸与步态，并生成 `MirrorLeftSpec`（水平参数自动反号）。
  - `pilot` 入口：`CompileTurnaroundRig`、`WriteTurnaroundINP`、`DefaultTurnaroundCompileOptions`（支持 `sideRev == nil` 单工程模式；`WriteTurnaroundINP` 产出 `Composite` 分组且通过 `inoverify.VerifyINPBytes` 校验为 `stock-inochi-0.8`）。
- **CLI / MCP**：
  - CLI：`dezirobroso turnaround-compile -front DIR_OR_PLAN [-front-rev ID] [-side DIR_OR_PLAN] [-side-rev ID] [-front-rig FILE.json] [-side-rig FILE.json] [-handoff-yaw F] [-spread F] [-mirror-left=true] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-out-inp FILE.inp] [-apply]`
  - MCP：`workbench_compile_turnaround` — 必填 `front_project`；可选 `front_revision`、`side_project`、`side_revision`、`front_rig`、`side_rig`、`handoff_yaw_deg`（45）、`stagger_spread_deg`（6）、`mirror_right_for_left`（true）、`align_at_handoff`（true）、`arap_relax`（true）、`yaw_param_name`（`"Turnaround::Yaw"`）、`role_overrides`、`out_rig`、`out_inp`、`write_inp`（false）、`commit`（false）。

---

## 2. 侧面解剖投影辅助图生成器（`internal/sideguide/`）

零外部依赖纯 Go stdlib 实现，从正面部件包围盒与语义角色生成精确对齐 Y 轴的 2.5D 侧面绘制参考图，并保留 `$token` 配色令牌：

- **解剖水平线与 2.5D 侧投（`sideguide.go`）**：
  - `Facing`：`FacingRight`（`"right"`，默认）与 `FacingLeft`（`"left"`，关于 `CenterX` 精确镜像）。
  - `LevelLine`：按自上而下顺序输出 10 条精确水平基准线：`crown`、`brow`、`eye`、`nose`、`mouth`、`chin`、`shoulder`、`waist`、`hem`、`ground`。
  - `Generate(input GuideInput) (*GuideResult, error)`：严格保持每个部件的 `SideBounds` 与 `FrontBounds` Y 坐标一致；鼻尖朝朝向方向突出于脸廓之外，远端眼/眉/耳标记 `VisibleInSide: false`（`RecommendedZOrder: -1`），给出从后到前的 `RecommendedLayers` 并完整保留 `$token` 引用（缺失令牌发出告警）。
- **确定性蓝图 PNG 渲染（`guide_image.go`）**：
  - `RenderGuidePNG(result *GuideResult) (*image.NRGBA, error)` 与 `EncodePNG(img *image.NRGBA) ([]byte, error)`：绘制深色网格背景、虚线中轴、半透明角色造型剪影、彩色水平基准线及内置 5×7 点阵标注、朝向徽章与底部 `$token` 色卡条。
  - `pilot` 入口：`GenerateSideGuideForRevision`。
- **CLI / MCP**：
  - CLI：`dezirobroso side-guide -project DIR_OR_PLAN [-rev ID] [-facing right|left] [-roles LAYER=ROLE,...] [-out-png FILE.png] [-out-json FILE.json]`
  - MCP：`workbench_generate_side_guide` — 必填 `project`；可选 `revision`、`facing`（`"right"|"left"`）、`role_overrides`、`out_png`、`out_json`。

---

## 3. 同构对应网格映射与连续视角插值（`internal/corrmesh/`）

在正视图与侧视图之间建立**拓扑完全一致**（顶点数与三角形索引 `Tris` 相同）的双视图对应网格，消除切换跳变并支持连续 `View Morph` 预览：

- **核心 API（`corrmesh.go`, `morph.go`）**：
  - `Landmark`、`Options`（默认 `CageSamples: 48`、`ARAPIterations: 8`）、`CorrespondentMesh`（含 `SrcVerts`/`DstVerts`、共享 `Tris`、`SrcUVs`/`DstUVs`、`SrcBounds`/`DstBounds`、`SrcFolds`/`DstFolds`、`MaxLandmarkErrorPx`、`ARAPEnergy`）。
  - `Build(srcVerts, tris, srcBoundary, dstBoundary, opts) (*CorrespondentMesh, error)`：执行地标对齐分段弧长轮廓匹配 + `rigtransfer` MVC+RBF 内部映射，配合 `meshopt.SolveARAP` 松弛与多阶段解缠（`HealMeshDeform` + 1-ring maximin 面积修复），确保 **`DstFolds == 0`**。
  - `BuildFromImages(srcImg, dstImg, opts) (*CorrespondentMesh, error)`：经 `autorig.GenerateContourMesh` 自动生成 CDT 网格并提取有序轮廓。
  - `EvalViewMorph(pair, t)` 与 `RenderViewMorphPreview(srcImg, dstImg, pair, t, outW, outH)`：纯 Go 零裂缝分片仿射光栅化预览，直出干净 straight-alpha 帧。
  - `pilot` 入口：`BuildCorrespondentMeshForRevisions`（支持 `MotionPart` / `Layer` ID 或名称）。
- **CLI / MCP**：
  - CLI：`dezirobroso correspondent-mesh -src DIR_OR_PLAN [-src-rev ID] -dst DIR_OR_PLAN [-dst-rev ID] -src-part ID -dst-part ID [-morph-t F] [-width N] [-height N] [-cage-samples N] [-out-json FILE.json] [-out-preview FILE.png]`
  - MCP：`workbench_build_correspondent_mesh` — 必填 `src_project`、`dst_project`、`src_part`、`dst_part`；可选 `src_revision`、`dst_revision`、`morph_t`（0.5）、`width`（256）、`height`（256）、`cage_samples`（48）、`out_json`、`out_preview`。

---

## 4. `DZI6` 动态节点覆盖、零冲突后处理与统一 `LightState` 总线

在不修改任何上游 `out/inochi-sdk/stable/` 或 `out/nijilive-sdk/stable/` 源码的前提下，将双原生渲染宿主（`native/inochi/source/app.d` 与 `native/nijilive/source/app.d`）同步升级至 **`DZI6`**（Go 客户端 `internal/inochi/renderer.go` 完整向后兼容 `DZI2`–`DZI6`）：

- **协议扩展**：
  - 保留 `FLAG_DEFORM_OVERRIDES = 16`。
  - 新增 **`FLAG_NODE_OVERRIDES = 32`**：支持单帧动态覆盖任意节点（`NodeMaskTrans=1`、`NodeMaskRot=2`、`NodeMaskScale=4`、`NodeMaskZSort=8`）。渲染前快照原值、`puppet.update()` 前注入覆盖（确保 `renderGraph` 与排序即时生效）、绘制完毕后逆序 `scope(exit)` 恢复原值，后续无覆盖帧零状态泄漏。
  - 新增 **`FLAG_POST_FX = 64`**：定长 48 字节（`12×float32`）`PostFXConfig`，在 `inDumpViewport(pixels)` 读取预乘 RGBA8 像素后直接执行三项零 GL 着色器状态冲突的后处理：
    1. **外轮廓边缘光（Rim Light）**：仅在透明→不透明外轮廓边界依据 alpha 梯度法线做**单向非变暗提亮**（屏幕/加法提亮），绝不压暗面部、眼睛与皮肤内部。
    2. **高阈值泛光（High-Threshold Bloom）**：仅提取亮度高于 `bloomThreshold`（默认 `0.92`）的极亮点做可分离高斯模糊叠加，避免冲淡肤色中间调。
    3. **预乘 Alpha FXAA**：默认 `fxaaStrength = 0`（逐字节直通，保护像素画锐度）；开启后按预乘 Alpha 约束平滑高对比锯齿。
- **Go 客户端与统一光照协调（`internal/inochi/dzi6.go`）**：
  - `NodeOverride`、`PostFXConfig`、`DefaultPostFXConfig()`。
  - `LightState` 与 `SyncLightState(lightDir, lightRGB, rimStrength) LightState`：**统一光照总线**将同一主光方向/色温同步分发给三个互补通道，避免互相打架：
    - `DisplayLightController`（`Tint` / `ScreenTint`）：负责整体环境冷暖色偏；
    - `castshadow`（`Light::X` / `Light::Y`）：负责官方 0.8.7 原生 `Multiply` + `Mask` 暖桃粉投影；
    - `DZI6` `PostFXConfig`：严格限定在角色外轮廓的迎光面提亮边缘光（与 `v0.4.26` 面部安全 `flat` 法线策略一致，绝不产生面部重影发脏）。
  - `(*Renderer).SupportsDZI6() bool`、`(*Renderer).RenderWithDZI6(ctx, frame, deformOverrides, nodeOverrides, postFX)`（若连接旧版 `< DZI6` 二进制则明确报错）。
- **CLI / MCP**：
  - CLI：`dezirobroso render-postfx -model IN.inp -out OUT.png [-width N] [-height N] [-rim-strength F] [-rim-width F] [-light-x F] [-light-y F] [-rim-color #RRGGBB] [-bloom-strength F] [-bloom-threshold F] [-bloom-radius F] [-fxaa F] [-zsort UUID=VAL,...]`
  - MCP：`workbench_render_dzi6_postfx` — 必填 `artifact`；可选 `width`（512）、`height`（512）、`zoom`（1.0）、`fit`（true）、`rim_strength`（0）、`rim_width_px`（2.0）、`light_x`（0.7071）、`light_y`（-0.7071）、`rim_color`（`"#FFF5E6"`）、`bloom_strength`（0）、`bloom_threshold`（0.92）、`bloom_radius_px`（4.0）、`fxaa_strength`（0）、`zsort_overrides`、`out_png`。

---

## 5. 应变热点自适应重划分网格（`internal/adaptmesh/`）

在眼睑、嘴角、肘部与骨骼权重陡变区加密顶点，在刚性平坦区稀疏减点，降低顶点预算同时保持大形变质量：

- **应变与权重梯度热图（`strain.go`）**：`ComputeStrainHeatmap(restVerts, tris, paramDeforms, skin) (*StrainReport, error)` 计算每个三角形在全部关键形变中的最大 Green-Lagrange 应变（刚体平移/旋转严格为零）及边上骨骼权重总变差梯度，输出 `VertStrain`、`TriStrain`、`MaxStrain`、`MeanStrain` 与排序 `HotspotVerts`。
- **变密度重剖分与无损迁移（`delaunay.go`, `remesh.go`）**：`AdaptiveRemeshPart(src, opts) (*RemeshPartResult, error)` / `AdaptiveRemeshAll`（上限 `4096` 顶点 / `8192` 三角形）使用 `rigtransfer.ExtractOrderedBoundary` 保角点边界 + 分密度 Poisson 采样 + 约束 Bowyer-Watson Delaunay 三角剖分，并通过 `rigtransfer.TransferPart` 无损迁移全部形变、`PartSkin` 权重与挂点，输出 `VertexReductionRatio`、`MaxErrorPx` 与 `RepairedFolds`。
- **`pilot` 入口**：`AdaptiveRemeshRig`（自动刷新 `rest_v1`）。
- **CLI / MCP**：
  - CLI：`dezirobroso adaptive-remesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-target-ratio F] [-parts ID,...] [-repair-folds=true] [-out-rig FILE.json] [-apply]`
  - MCP：`workbench_adaptive_remesh` — 必填 `project`；可选 `revision`、`rig`、`target_ratio`（0.65）、`min_spacing_px`（0）、`max_spacing_px`（0）、`hotspot_percentile`（0.75）、`parts`、`repair_folds`（true）、`out_rig`、`commit`（true）。

---

## 6. 统一多角度体检与自动修复编排器（`internal/rigdoctor/`）

一键串联四类常见绑定缺陷的检测与自动修复，输出结构化报告与修复后绑定数据：

- **缺陷码与入口（`doctor.go`, `sheet.go`）**：
  - 缺陷码：`FOLDED_MESH`、`OVERSTRETCHED_MESH`、`PENDULUM_CLIPPING`、`HANDOFF_GHOSTING`、`OCCLUSION_BLEED_APPLIED`。
  - `DefaultDoctorOptions()`：`Fix: true`、`HealARAP: true`、`SynthesizeBleed: false`、`BleedMarginPx: 8`、`ClampCollisions: true`、`FixGhosting: true`、`MaxStretchRatio: 2.2`、`MinAreaRatio: 0.05`。
  - `RunDoctor(input DoctorInput, opts DoctorOptions) (*DoctorReport, *RepairedData, error)`：
    1. 扫描单轴与双参数组合极限姿态翻折/过拉伸（`meshopt.ComputeMeshMetrics`），自动调用 `meshopt.HealMeshDeform`（2D ARAP）；
    2. 自动构造或复用 `collision2d.Field`，审计并用 `collision2d.AuditAndClampSwing` 钳制穿模摆锤至零穿模安全摆角；
    3. 调用 `turnaround.AuditHandoffGhosting` 检查并把宽交叉淡入转为紧致 `Stepped` 硬切换；
    4. 按需（`SynthesizeBleed: true`）对关节/颈/臂部件执行 `meshopt.SynthesizeBleed` 遮挡补肉。
  - `RenderDoctorSummarySheet(before, after, labels) (*image.NRGBA, error)`：生成带棋盘格与标签的并排修复前后对照板。
  - `pilot` 入口：`RunRigDoctorOnRevision`（当 `opts.Fix` 为真时回写治愈后形变、钳制摆锤增益与修复后交接通道）。
- **CLI / MCP**：
  - CLI：`dezirobroso rig-doctor -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-fix=true] [-heal-arap=true] [-clamp-collisions=true] [-bleed] [-bleed-margin N] [-fix-ghosting=true] [-out-rig FILE.json] [-apply]`
  - MCP：`workbench_rig_doctor` — 必填 `project`；可选 `revision`、`rig`、`fix`（true）、`heal_arap`（true）、`clamp_collisions`（true）、`synthesize_bleed`（false）、`bleed_margin_px`（8）、`fix_ghosting`（true）、`max_stretch`（2.2）、`min_area_ratio`（0.05）、`out_rig`、`commit`（true）。
