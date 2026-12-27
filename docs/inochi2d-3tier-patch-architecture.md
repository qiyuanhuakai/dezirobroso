# Inochi2D 三层增强与混合骨骼架构说明（v0.4.10–v0.4.65）

本文档记录 `dezirobroso` 对 Inochi2D 工作流的三层（Tier 1 / Tier 2 / Tier 3）纯 Go 增强架构（v0.4.10 起，v0.4.20 扩充 2.5D 自动法线、无损绑定迁移、ARAP 自愈/补肉与步进沸腾线烘焙，v0.4.30 新增二阶动力学/重叠/拖影、2.5D 耦合转头网格、暖色 Multiply+Mask 动态投影、WAV 声学韵律编排、跨体型动作重定向、2D 发袖防穿模碰撞与多外观绑定预设 `rig_presets`，v0.4.31 升级 **`DZI6`** 双后端协议并新增多视角转身绑定、侧面解剖投影辅助图、同构对应网格、应变热点自适应重划分与统一体检修复编排器，v0.4.35 新增流线型中轴带状网格、7 套语义动漫材质物理预设、纯 Go 虚拟风洞与刚体不变折痕动态明暗/天使环高光滑动，v0.4.40 新增五指 FK 手部绑定、VBridger 口型编译、果冻眼、关节胶囊体拆件补肉、多套装换装打包去重与商业级交付分级审计，v0.4.45 整合为 40 个 MCP 工具并新增 `split-parity`/`combo-stress`/`rig-mirror`/`corner-synth`/`part-inpaint`、12 条结构审计规则及四大编译器深化）、关键代码路径、导出兼容策略以及双后端运行机制。详解另见[v0.4.20 跨领域纯 Go 增强文档](v0420-cross-domain-upgrades.md)、[v0.4.30 纯 Go 动作与 Live2D 创新文档](v0430-motion-innovations.md)、[v0.4.31 多视角转身绑定与 DZI6 协同文档](v0431-turnaround-and-dzi6.md)、[v0.4.35 发丝与布料动态文档](v0435-hair-cloth-motion.md)、[v0.4.40 商业级超级绑定文档](v0440-commercial-super-rig.md)与[v0.4.45 工具整合与一致性审计文档](v0445-consolidation-and-parity.md)。

---

## 1. 架构总览（Architecture Overview）

核心设计原则：**所有建模、绑定、骨骼解算、自动构网、导出与直播控制逻辑均驻留在纯 Go（`CGO_ENABLED=0`）业务层，搭配极薄的 `DZI6` 渲染宿主桥接；上游 `Inochi2D/inochi2d` v0.8.7（`out/inochi-sdk/stable/`）、`out/nijilive-sdk/stable/` 及打包脚本保持 100% 未修改。**

选择这一边界的原因：

1. **生态 100% 兼容**：默认导出的 `.inp`（`stock-inochi-0.8`）严格遵守官方 Inochi2D v0.8.7 Schema，可直接用官方 `Inochi Creator` 编辑并在 `Inochi Session 0.8` 中无损直播回放。
2. **零 CGO 与可确定性验证**：`internal/psdimport`、`internal/autorig`、`internal/skeleton`、`internal/pilot`、`internal/pet` 等全部使用纯 Go 实现，便于跨平台构建、无头 CI 回归测试与离线审校。
3. **不侵入上游 SDK 的实时变形注入**：实时混合骨骼/布料渲染仅在薄宿主 `native/inochi/source/app.d` 扩展向后兼容的 `DZI5` 协议，在 `puppet.update()` 与 `puppet.draw()` 之间通过上游公开字段与方法 `part.deformation[i]` + `part.refreshDeform()` 写入顶点偏移，不改一行上游 D 语言源码。
4. **高级扩展按需隔离**：超出 stock v0.8.7 节点白名单的特性（如原生 `PathDeformer`/`GridDeformer`/焊接）标记为 `nijilive-ext`，由 `internal/inochi` 自动路由至独立 sidecar `dezirobroso-nijilive`，绝不污染默认路径或静默降级。

```mermaid
flowchart LR
    subgraph Authoring["Tier 2: 创作、自动绑定与统一骨骼 (Pure Go)"]
        PSD["internal/psdimport\n8-bit RGB/Gray PSD"] --> AutoRig["internal/autorig\n语义角色 + MeasureLayers + CDT 构网"]
        AutoRig --> Pilot["internal/pilot\nInochiRig + Skeleton 编译器"]
        Skel["internal/skeleton\nFK / 2-Bone & FABRIK IK / LBS & DQS\nPath / Weld / RBF / Bakers"] --> Pilot
    end

    subgraph Targets["单工程多目标导出"]
        Pilot --> StockINP["Stock .inp (默认)\nstock-inochi-0.8\nTier 1 全量解锁"]
        Pilot --> NijiINP["扩展 .inp\nnijilive-ext\n原生 Path/Grid/Weld"]
        Pilot --> SpineOut["Spine 4.1 JSON + .atlas\n(Spine / MIT Bone-2D)"]
        Pilot --> GodotOut["Godot 4 .tscn\nSkeleton2D + Bone2D + Polygon2D"]
        Pilot --> DZPet[".dzpet\nmanifest 含 Skeleton"]
    end

    subgraph Runtime["Tier 3: 双后端与实时混合管线"]
        Live["internal/pet\nMotionSync / DisplayLight\nVBridger / MediaPipe OSC"] --> Player["internal/inochi.SkeletonPlayer\nStage 1 Rest Param → Stage 2 IK+DQS → Stage 3 XPBD Cloth"]
        StockINP --> Router["internal/inochi.RuntimePathFor"]
        NijiINP --> Router
        Player -->|DZI5 FLAG_DEFORM_OVERRIDES| InochiHost["dezirobroso-inochi\n(未改动的 Inochi2D 0.8.7)"]
        Router -->|stock-inochi-0.8| InochiHost
        Router -->|nijilive-ext| NijiHost["dezirobroso-nijilive\n(按需独立 sidecar)"]
    end
```

---

## 2. Tier 1：官方 Inochi2D v0.8.7 原生能力全量解锁

Tier 1 完整激活官方 Inochi2D v0.8.7 已内置但旧版管线未暴露的特性，生成物 100% 兼容 `stock-inochi-0.8`。

| 模块 | 路径 | 关键能力与导出符号 |
| --- | --- | --- |
| 参数合成与插值 | `internal/pilot/inochi_rig.go`, `inochi.go` | `InochiParameter.MergeMode`（`Additive` / `Weighted` / `Multiplicative` / `Forced` → `merge_mode`）；`InochiParameter.InterpolateMode` 及按绑定覆盖的 `InochiChannel.InterpolateMode` / `InochiDeformation.InterpolateMode`（`Linear` / `Cubic` / `Nearest` / `Stepped`；导出 `.inp` 参数绑定时 `Stepped` 自动映射为等价硬跳变 `Nearest`，兼容官方 `binding.d`）。 |
| 部件材质与 19 种混合模式 | `internal/pilot/inochi_rig.go`, `inochi.go`, `internal/normalmap/` | `InochiRig.PartStyles`（`part_styles` / `InochiPartStyle`）：支持 `ValidInochiBlendMode` 校验的全部 19 种 v0.8.7 `BlendMode`、`Opacity`、`Tint`、`ScreenTint`、`EmissionStrength`、`AlphaThreshold`，以及 `EmissivePNG` / `BumpPNG`（打包至 `TEX_SECT` 贴图槽位 1 与 2）。支持可选 `AutoNormal`（`auto_normal`，含 `profile`/`mode`/`face_mode`/`silhouette_weight`/`local_relief_strength`）与全局 `InochiWriteOptions.AutoNormalMap`，缺省显式 `BumpPNG` 时自动对静止可见部件执行统一外轮廓融合（默认 `composite` + `pillow` + `face_mode=flat`）生成无接缝且保护面部的 2.5D SDF 法线图写入 `textures[2]`，并自动跳过隐藏/差分/默认 `opacity=0` 替换件以免污染主轮廓（替换件单独生成角色感知法线）。 |
| 扩展动态通道 | `internal/pilot/inochi_rig.go`, `inochi.go` | 新增参数绑定通道：`tint_r/g/b`（`tint.r/g/b`）、`screen_tint_r/g/b`（`screenTint.r/g/b`）、`emission_strength`（`emissionStrength`）、`alpha_threshold`（`alphaThreshold`）、`z_sort`（`zSort`）、3D 倾斜 `rotate_x/y`（`transform.r.x/y`）与 `translate_z`（`transform.t.z`）。 |
| 容器与网格分组 | `internal/pilot/inochi_group.go` | `InochiGroup.Kind` 支持 `Node` / `Composite` / `MeshGroup`（`InochiGroupInfo.Kind` 同步输出）；支持组级 `BlendMode`、`Opacity`、`Tint`、`ScreenTint`、`Masks`、`Grid`、`Topology`、`DynamicDeformation`；通道与形变可通过组 ID 或唯一组名定位目标。 |
| 完整 `SimplePhysics` | `internal/pilot/inochi_physics.go` | `InochiPendulum` 补齐 `Model`（`Pendulum` / `SpringPendulum`）、`MapMode`（`AngleLength` / `LengthAngle` / `XY` / `YX`）、`Gravity`、`Frequency`、`LengthDamping`、`OutputScale`、`LocalOnly`（缺省时完整保留历史默认参数）。 |
| 原生 `.inp` 动画与动态投影 | `internal/pilot/inochi_animation.go`, `v0430_motion.go`, `internal/castshadow/` | `InochiRig.Animations`（`InochiAnimation` / `InochiAnimationLane` / `InochiAnimationFrame`）校验并输出顶层 `.inp` `"animations"` 对象，兼容官方 `animation.d`，`InochiReport.Animations` 记录数量；v0.4.30 新增可选 `AutoCastShadows`（`auto_cast_shadows`）与 `CastShadows`（`cast_shadows`），编译为官方 v0.8.7 原生 `BlendMode: "Multiply"` + `"Mask"` 暖色模糊投影部件（`zSort` 偏移 `-0.05`，继承投射者形变并响应 `Light::X`/`Light::Y`），无需自定义着色器。 |
| ARKit-52 追踪映射 | `internal/pilot/inochi_rig.go` | `InochiTracking` 新增 `DampenLevel`、`Axis`、`InMin/InMax/OutMin/OutMax`、`Invert`；提供 `pilot.ARKit52TrackingPresets()` 覆盖全部 52 项标准 ARKit 混合形状。 |
| Profile 与审校升级 | `internal/pilot/inochi_profile.go`, `internal/rigreview/audit.go` | 定义 `ProfileStockInochi08` 与 `ProfileNijiliveExt = "nijilive-ext"`（`ValidInochiProfile`）；`rigreview.AuditReader` 支持 `Cubic`（1D/2D Catmull-Rom）、`Nearest`/`Stepped` 离散关键帧（消除线性中点误报）、稀疏关键点、`Composite` 与 `MeshGroup`。 |

---

## 3. Tier 2：自动绑定、统一 2D 骨骼引擎与多目标导出

### 3.1 纯 Go PSD 解析（`internal/psdimport/`）

- 核心入口：`ReadPSD(r io.Reader)`、`ReadPSDFile(path string)`、`(*Document).PaintLayers()`、`WriteMinimalPSD(...)`。
- 支持 PSD v1 8-bit RGB（`ColorModeRGB=3`）与灰度（`ColorModeGrayscale=1`）、Raw（0）与 PackBits RLE（1）压缩、负图层计数（`MergedAlpha`）、`luni` Unicode 图层名（回退 Pascal 名）、`lyid` 图层 ID、`lsct`/`lsdk` 嵌套图层组（`Document.Groups`、`Layer.GroupPath`），输出紧包围 `*image.NRGBA` 与画布 `(Left, Top)` 偏移；对 PSB v2 或不支持位深/色彩模式返回明确错误。

### 3.2 确定性自动绑定与 Alpha 轮廓 CDT 构网（`internal/autorig/`）

- **多语种语义角色分类（`roles.go`）**：`ClassifyLayer(name, groupPath, overrides)` 识别 `face`、`eye_L/R`、`iris_L/R`、`lash_L/R`、`brow_L/R`、`mouth`、`nose`、`blush`、`hair_front`、`hair_side_L/R`、`hair_back`、`neck`、`torso`、`arm_L/R`、`accessory` 等规范 `Role`，覆盖英文（`iki` 规范）、Live2D（`Part*`/`ArtMesh*`）、中文与日文图层命名。
- **图层量测与健康检查（`measure.go`）**：`MeasureLayers(layers, opts)` 计算 Alpha 紧包围盒、质心、像素面积、角色建议轴心与左右空间消歧，并输出结构化体检告警（`missing_required_role`、`iris_outside_eye`、`cropped_at_canvas_edge`、`eye_asymmetry`、`empty_layer`、`tiny_layer`）。
- **Alpha 轮廓 CDT 自动构网（`mesh.go`）**：`GenerateContourMesh(img, opts)` 执行精确欧氏外扩与填洞、轮廓追踪、闭环安全 RDP 抽稀、按角色调优的六边形内部 Steiner 点阵、确定性 Bowyer-Watson 约束 Delaunay 三角剖分（CDT）与约束边恢复，输出 CCW 绕序网格（`3..4096` 顶点、`1..8192` 三角形，零翻折/退化/孤立顶点）；另提供 `GenerateGridMesh` 与 `ValidateMesh`。
- **`iki` 风格自动绑定器（`autorig.go`）**：`BuildRigPlan(report, opts)` 构建确定性 UUIDv5 节点树（`body` → `head` → 局部组）、各部件 CDT/规则网格、`iris_L/R → eye_L/R` 模板遮罩、标准头部/眼/口/眉/呼吸参数、可选 `EnableARKit52` 微表情、`Pendulum`/`SpringPendulum` 物理、`SessionBindings`（支持 `EnableVBridger`）与可选 2D `Skeleton`（`EnableSkeleton`），并通过 `(*RigPlan).ToInochiRigJSON()` 序列化。
- **`pilot` 端到端桥接（`internal/pilot/inochi_autorig.go`）**：提供 `MeasurePSD`、`AutoRigPSDToINP`（PSD 一步直出含贴图且通过 `inoverify` / `rigreview` 的 `.inp`）与 `AutoRigRevision`（对现有工程 `MotionPart` 自动生成 `InochiRig`）。

### 3.3 统一纯 Go 2D 骨骼引擎（`internal/skeleton/`）

`internal/skeleton/` 零外部依赖（100% Go stdlib），与 `internal/pilot/` 完全解耦：

- **声明式 Schema（`skeleton.go`）**：`Skeleton` 统一描述 `Bones`（含 `InheritRotation`/`InheritScale`）、`Skin`（`PartSkin` / `VertexInfluence` / `BoneWeight`）、`IK`（`IKSolverTwoBone` / `IKSolverFABRIK`）、`Paths`（`PathDeformerSpec`）、`Welds`（`WeldConstraint`）、`RBFBridges`（`RBFBridgeSpec`）与 `Clips`（骨骼/IK/参数关键帧）；提供 `Validate()`、`TopologicalOrder()`、`NormalizeWeights()`。
- **FK / IK 与多轨道混合（`solve.go`）**：
  - `Mat2D`、`EvalBindPose`、`EvalFK`（严格处理旋转/缩放继承开关）。
  - `SolveIK`：解析法余弦定理 **2-Bone IK**（支持 `BendPositive` 弯曲方向与 `Mix` 混合）与迭代式 **FABRIK**（支持任意 N 骨链、共线 180° 奇点自动破除与段长严格保持）。
  - `EvaluateClips` / `EvaluateClipsFull`：支持 `InterpLinear` / `InterpCubic`（自定义三次 Bezier 或平滑 Hermite）/ `InterpStepped`、循环/钳制，以及 `BlendOverride` / `BlendAdditive` 多轨混合。
- **蒙皮与高级变形器（`skin.go`）**：
  - `SkinMesh(restVerts, localDeltas, skin, bindPose, curPose, mode)`：支持 `SkinLBS` 与保体积二维对偶四元数蒙皮 `SkinDQS`（极分解处理非均匀缩放，肘/膝大角度弯折不塌陷）。**严格遵循“静止空间参数形变（`localDeltas`）→ 骨骼蒙皮”求值顺序**，确保表情/褶皱随肢体自然旋转弯折。
  - `BuildPosedPath` + `EvalPathDeformer`：基于向心 Catmull-Rom 或分段三次 Bezier 弧长查找表的曲线形变（适用于长发、飘带、尾巴），支持 `InfluenceWidth` 平滑衰减。
  - `ApplyWelds`：跨部件接缝顶点焊接，支持 `Stiffness` 与 `Dominance`（对称取中点或锚定主部件）。
  - `CompileRBF` / `EvalRBF`：薄板样条（`RBFThinPlate`，自动计算仿射子空间正交基防止低维共线奇异）、多二次曲面（`RBFMultiquadric`）与高斯核（`RBFGaussian`），在控制姿势点精确复现。
- **Stock `.inp` 烘焙器（`bake.go` 与 `internal/pilot/inochi_skeleton.go`）**：
  - `BakeJoint1D` / `BakeJoint2D`：将 2–3 骨柔性关节的 DQS 蒙皮结果烘焙为标准 1D/2D `DeformationParameterBinding`。
  - `BakeClipToFKAngles`：逐帧解算 FK + IK 并执行连续角度解缠（避免 ±180° 跳变），生成可直接写入原生 `.inp` `"animations"` 的纯 FK 轨迹。
  - `pilot.CompileSkeletonIntoRig` 与 `pilot.WriteInochiWithOptions`：在 `ProfileStockInochi08` 下把 `InochiRig.Skeleton` 全量烘焙进官方兼容 `.inp`（并在 `InochiRig.Compatibility` 汇报）；在 `ProfileNijiliveExt` 下直接输出 `nijilive` 原生 `PathDeformer`、`GridDeformer` 与 `welded` 字段。

### 3.4 单工程多目标导出与运行时许可关系

通过 `internal/pilot/export_skeleton.go`、`internal/workspace/export.go` 与 `internal/petpack/pack.go`，同一套图层原稿、网格与 `InochiRig.Skeleton` 可按 `-format` 导出为五种目标：

| `-format` | 产物与核心实现 | 说明与许可边界 |
| --- | --- | --- |
| `inp` / `zip` | 默认 `stock-inochi-0.8` `.inp`（可选 `-profile nijilive-ext`） | 官方 Inochi2D v0.8.7（BSD-2-Clause）直接可用；`nijilive-ext` 需 `dezirobroso-nijilive` sidecar。 |
| `dzpet` | 桌宠包（`internal/petpack/pack.go`） | `manifest.json` 新增可选 `Controls.Skeleton`（`OpenWithControls` 读取），支持实时混合骨骼驱动。 |
| `spine` | `<name>.json`（Spine 4.1）+ `<name>.atlas` + 打包图集 `.png` + `images/*.png`（`internal/skeleton/export_spine.go`） | 自动完成 Y-down↔Y-up 镜像、加权网格局部坐标换算、内联 IK 目标骨合成与采样 `deform` 轨道。**许可提示**：该 JSON 同时兼容官方 Spine 4.x 与 MIT 开源的 **Bone-2D**；若集成官方 Spine Runtimes 需持有 Esoteric Software Spine 许可，若追求纯开源商用运行时可选用 MIT `Bone-2D`。 |
| `godot` | `<name>.tscn`（Godot 4 `format=3`）+ `textures/*.png`（`internal/skeleton/export_godot.go`） | 输出 `Skeleton2D`、嵌套 `Bone2D`（含 `rest = Transform2D(...)`）、直挂根节点的 `Polygon2D`（`skeleton = NodePath("../Skeleton2D")`、像素坐标 `uv`、`polygons` 与规范化 `bones` 权重）、可选 `SkeletonModificationStack2D`（`TwoBoneIK`/`FABRIK`）及 `AnimationPlayer`。完全基于 Godot MIT 原生 `Skeleton2D` + `Bone2D` 节点，无第三方专有运行时限制。 |

---

## 4. Tier 3：双后端自动路由、`DZI6` 混合运行时与直播控制器

### 4.1 能力分类器与双后端自动路由

- **共享分类器（`internal/inochi/backend.go`, `model.go`, `import_profile.go`, `internal/inoverify/inp.go`）**：
  - `Backend`：`BackendInochi08 = "inochi2d-0.8"`（默认）与 `BackendNijilive = "nijilive"`。
  - `RuntimeProfile`：`RuntimeProfileStockInochi08 = "stock-inochi-0.8"` 与 `RuntimeProfileNijiliveExt = "nijilive-ext"`。
  - Stock v0.8.7 节点白名单：`Node`、`Puppet`、`Part`、`Mask`、`Composite`、`MeshGroup`、`SimplePhysics`、`Camera`。
  - `nijilive-ext` 触发特征：节点 `type` 为 `PathDeformer`、`GridDeformer`、`DynamicComposite`、`DepthBone`、`DepthRigRoot`，或节点/绑定含 `welded` / `weld` / `param-link` 字段。
  - `inochi.Decode` 自动填充 `Model.Backend`、`Model.RuntimeProfile` 与 `Model.NijiliveReasons`；`inoverify.VerifyINPBytes` 与 `inochi.ImportReport` 同步汇报 `runtime_profile`、`required_backend`、`nijilive_features` 及不兼容 Inochi Session 0.8 的明确告警。
- **自动路由与显式失败（`internal/inochi/renderer.go`）**：
  - `RuntimePathFor(backend)` 优先读取环境变量 `DEZIROBROSO_INOCHI_RUNTIME` / `DEZIROBROSO_NIJILIVE_RUNTIME`，否则查找同目录 `dezirobroso-inochi(.exe)` / `dezirobroso-nijilive(.exe)`。
  - `Start(ctx, m)` 按 `m.EffectiveBackend()` 自动拉起对应渲染宿主，并记录 `r.Backend()` 与 `r.ProtocolVersion`（同步写入 `SDKAudit.Backend` / `SDKAudit.ProtocolVersion`）。
  - 若模型要求 `BackendNijilive` 而未安装 sidecar，返回 `ErrNijiliveNotInstalled`（列明 `m.NijiliveReasons` 与构建命令），**绝不静默回退到 `inochi2d-0.8`**。
- **并行 Sidecar 与构建打包**：
  - `native/nijilive/`（`dub.sdl`, `dub.selections.json`, `source/app.d`）镜像 `native/inochi/` 的无头 WGL/GLX 上下文与 `DZI5` stdio 协议，锁定上游 `nijigenerate/nijilive` commit（`0d9589a0e53343f158925adfbd5218d5014aaee0`）。
  - `packaging/build-nijilive.ps1` 复用 `out/inochi-sdk` 的 LDC 压缩包，使用隔离的 `out/nijilive-sdk/stable` 与 `out/nijilive-sdk/dub-cache`，将 BSD-2-Clause 与 DUB 依赖许可归档至 `licenses/nijilive/`。
  - `packaging/build-windows.ps1` 默认开启 `-IncludeNijilive` 同时打包双后端渲染器，并提供 `-SkipNijilive` 开关用于精简构建。

### 4.2 `DZI4` → `DZI5` → `DZI6` 实时顶点/节点覆盖与零冲突后处理

- **向后兼容协议升级（`native/inochi/source/app.d`, `native/nijilive/source/app.d`, `internal/inochi/renderer.go`, `internal/inochi/dzi6.go`）**：
  - 双后端宿主握手头升级为 `"DZI6"`，Go 客户端同时兼容 `"DZI2"`..`"DZI6"`。
  - 保留 `FLAG_DEFORM_OVERRIDES = 16`（`RenderWithDeforms` 实时写入部件顶点偏移）。
  - 新增 `FLAG_NODE_OVERRIDES = 32`：逐帧动态覆盖节点 `trans`/`rot`/`scale`/`zSort`（`puppet.update()` 前注入、`inEndScene()` 后逆序 `scope(exit)` 恢复，零状态泄漏）。
  - 新增 `FLAG_POST_FX = 64`：在 `inDumpViewport(pixels)` 预乘 RGBA8 缓冲区上执行三项零 GL 着色器冲突的后处理——外轮廓单向非变暗边缘光（Rim Light）、高阈值泛光（默认阈值 `0.92`）与可选预乘 Alpha FXAA（默认 `0`）。
  - `SyncLightState` 提供统一 `LightState` 总线协调 `DisplayLightController`、`castshadow` 与 `DZI6` 外轮廓边缘光；`(*Renderer).SupportsDZI6()` 与 `(*Renderer).RenderWithDZI6(...)` 提供强类型调用。
- **三阶段混合实时管线与 v0.4.30 可组合运行时（`internal/inochi/skeleton_runtime.go`, `motion_runtime.go`）**：
  - `NewSkeletonPlayer(m, skel, mode)` 将 `Skeleton` 部件名或 `#UUID` 映射至 `.inp` 中的 `Part` UUID 与静止世界坐标（默认 `skeleton.SkinDQS`），预编译 bind pose 与 RBF 算子。
  - `(*SkeletonPlayer).Step(dt, tracks, ikTargets, localParamDeltas)` 严格按三阶段顺序求值：
    1. **Stage 1（静止空间参数形变）**：将 `localParamDeltas`（如五官表情、头部微调）先叠加在部件静止网格上；
    2. **Stage 2（骨骼 IK/DQS + 路径/RBF/焊接）**：依次执行 `EvaluateClipsFull` → `EvalFK` → `SolveIK` → `SkinMesh`（DQS/LBS）→ `BuildPosedPath` + `EvalPathDeformer` → `CompiledRBF.Eval` → `ApplyWelds`，输出部件局部 `[]VertexOverride`（直供 `DZI5` `RenderWithDeforms`）以及后蒙皮世界顶点；
    3. **Stage 3（后蒙皮 XPBD 布料联动）**：通过 `ClothAnchorTargets(posed, partKey) []cloth.Point` 将后蒙皮世界坐标喂给下游 XPBD 布料解算器，实现衣摆/丝带与骨骼肢体的自然物理耦合。
  - **v0.4.30 实时次级动力学、声学韵律与发袖防穿模（`internal/inochi/motion_runtime.go`）**：`MotionFXRuntime` 封装每参数 `motionfx.Spring1D` 滤波、可选 `prosody.StreamChoreographer` 实时音频流融合与 `ApplySmear` 速度拖影覆写；`HairCollisionPlayer`（配合 `TransformFieldWithPose`）基于 `collision2d` 胶囊/圆碰撞场与库仑摩擦解算 XPBD 发链防穿模并输出部件局部 `[]VertexOverride`；`ComposeVertexOverrides` 按 `PartUUID` 确定性叠加 `SkeletonPlayer`、`HairCollisionPlayer` 与速度拖影覆写后送入 `DZI5` `RenderWithDeforms`。

### 4.3 直播控制器模块（`internal/pet/`）

所有直播控制器均为纯 Go 增量模块，独立输出 Inochi2D 参数映射并支持 `ApplyPose(inochi.Pose)`：

| 模块 | 文件 | 核心功能与导出接口 |
| --- | --- | --- |
| **MotionSync 音频口型** | `internal/pet/motionsync.go` | `MotionSyncProcessor`（`ProcessFloat32` / `ProcessInt16`）：Hann 窗 Goertzel 共振峰频带分析 + RMS 能量 + ZCR 擦音抑制 + 噪声门与非对称起落包络，平滑驱动 `MouthOpen`、`MouthForm` 与元音权重 `VowelA/I/U/E/O`。 |
| **环境屏幕补光** | `internal/pet/display_light.go` | `DisplayLightController`（`UpdateRGB` / `UpdateColorTemp` / `UpdateImage` / `KelvinToRGB`）：采样屏幕色彩或色温，经时间 EMA 平滑、亮度上下限与 HSV 饱和度上限后输出 VTube Studio 风格的 Multiply（`tint.r/g/b`）与 Screen（`screenTint.r/g/b`）环境光参数。 |
| **VBridger / ARKit-52 混合器** | `internal/pet/vbridger.go` | `VBridgerMixer`（`Update` / `UpdateJSON` / `UpdateOSC` / `ToSample`）：支持 52 项 ARKit FACS 混合形状及 JSON / OSC（`#bundle`、`/VMC/Ext/Blend/Val`、`/VBridger/Blend`、`/ARKit/<name>`）解码，经死区/灵敏度/指数曲线、平滑与非对称交叉公式输出口型、颊部与眉眼参数。 |
| **MediaPipe / `nijitrack` OSC** | `internal/pet/mediapipe_osc.go` | `MediaPipeController`（`IngestOSC` / `Step` / `ClassifyHandGesture`）：解析面部混合形状、左右手 21 关键点与 5 类手势（`open_palm`、`peace`、`fist`、`thumbs_up`、`point`）及 2D IK 目标（`IKHandL`、`IKHandR`、`IKLookAt`），提供平滑目标锁定/钉住（`PinTarget`、`PinCurrent`、`SetPinWeight`、`UnpinTarget`）。 |

---

## 5. CLI 与 MCP 入口速查

- **命令行（`cmd/dezirobroso/`）**：
  - `dezirobroso export -format inp|zip|dzpet|spine|godot [-profile stock-inochi-0.8|inochi2d-0.8|nijilive-ext] [-rig-preset NAME] [-auto-normal] [-normal-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome] [-normal-strength F] ...`
  - `dezirobroso auto-rig -psd <file.psd> -measure-only [-roles layer=role,...]`
  - `dezirobroso auto-rig -psd <file.psd> -out <file.inp> [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles layer=role,...]`
  - `dezirobroso auto-rig -project <dir|plan.json> [-rev ID] [-measure-only] [-out-rig rig.json] [-apply] [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles layer=role,...]`
  - v0.4.20 扩展命令：`normal-map`、`transfer-rig`、`pixel-compile`、`mesh-opt -mode arap|bleed`、`stroke-vfx -mode boil|growth|bake-boil`（详见[v0.4.20 跨领域纯 Go 增强文档](v0420-cross-domain-upgrades.md)）。
  - v0.4.30 扩展命令：`motion-fx`、`head-turn`、`cast-shadow`、`prosody`、`retarget`、`collision-check`（详见[v0.4.30 纯 Go 动作与 Live2D 创新文档](v0430-motion-innovations.md)）。
  - v0.4.31 扩展命令：`turnaround-compile`、`side-guide`、`correspondent-mesh`、`adaptive-remesh`、`rig-doctor`、`render-postfx`（详见[v0.4.31 多视角转身绑定与 DZI6 协同文档](v0431-turnaround-and-dzi6.md)）。
  - v0.4.35 扩展命令：`ribbon-mesh`、`physics-preset`、`wind-tunnel`、`fold-shading`（详见[v0.4.35 发丝与布料动态文档](v0435-hair-cloth-motion.md)）。
  - v0.4.40 扩展命令：`hand-rig`、`vbridger-mouth`、`jelly-eye`、`joint-cap`、`outfit-packer`、`tier-audit`（详见[v0.4.40 商业级超级绑定文档](v0440-commercial-super-rig.md)）。
  - v0.4.45 扩展命令：`split-parity`、`combo-stress`、`rig-mirror`、`corner-synth`、`part-inpaint`，并升级 `rig-audit`（12 条 `structural_issues` 规则、`-parity-before`、`-combo-stress`）、`outfit-packer`（`-merge-inps`、`-compact-atlas`）与 `auto-rig`（`-tier standard|s|s_plus`）（详见[v0.4.45 工具整合与一致性审计文档](v0445-consolidation-and-parity.md)）。
- **双后端渲染进程（均支持 `DZI6`）**：
  - 默认后端：`dezirobroso-inochi.exe`（官方 Inochi2D v0.8.7，对应 `stock-inochi-0.8`）。
  - 扩展后端：`dezirobroso-nijilive.exe`（独立 sidecar，对应 `nijilive-ext`，按需路由，未安装时显式返回 `ErrNijiliveNotInstalled`）。
- **MCP 工具（`internal/mcpserver/`，`ServerVersion = "0.4.65"`，共 40 个整合工具：`--profile all` = 40 / `live2d` = 37 / `pixel` = 10，并通过 `legacyHandlers` 静默兼容全部 73 个历史工具名）**：
  - `workbench_capabilities` 环境状态包含 `inochi_renderer_available`、`nijilive_renderer_available`，v0.4.20–v0.4.40 全部能力标志，v0.4.45 标志 `split_parity`/`combo_stress`/`rig_mirror`/`corner_synth`/`part_inpaint`/`structural_audit`/`outfit_merge_inp`/`mcp_profiles`，v0.4.47 标志 `grip_kit`/`prop_ik`/`leg_ik`，v0.4.50 标志 `contact_seam_audit`/`anatomical_rom_guard`/`grasp_taxonomy`/`ballistic_jump`/`hand_chirality_solver`/`prop_penetration_audit`/`prop_rig_blueprint`/`hand_scale_parity_audit`，v0.4.55 标志 `hand_synth`/`prop_kit_slicer`，v0.4.60 标志 `auto_skin_weights`/`advanced_ik_solver`/`full_trs_bake`/`fullbody_ik`/`pixel_compiler_v2`/`pet_dual_mode_ik`，以及 v0.4.61 新增标志 `sleeve_map_solver`/`dzi7_skip_readback`/`direct_video_render`，以及 v0.4.62 新增标志 `inp_sync_to_project`/`auto_split_project_commit`。
  - `workbench_export_inochi` 支持可选 `format`（`inp` / `zip` / `dzpet` / `spine` / `godot`）、`profile`（`stock-inochi-0.8` / `inochi2d-0.8` / `nijilive-ext`）、`rig_preset` 以及 `auto_normal_map` / `normal_profile`（含 `flat`/`face_sdf`）/ `normal_mode`（`composite`/`per_layer`）/ `normal_face_mode`（`flat`/`sdf_shadow`/`rim_only`/`dome`）/ `normal_strength`。
  - `workbench_measure_layers`：量测 PSD（`psd_path`）或当前工程 `MotionPart`（`project`/`revision`）图层的包围盒、质心、角色与体检告警（支持 `role_overrides`、`alpha_threshold`）。
  - `workbench_auto_rig_inochi`：对指定 `psd_path` 一步生成 `.inp`，或对当前工程生成并事务性写入 `InochiRig`（支持 `tier`、`enable_arkit52`、`enable_vbridger`、`enable_skeleton`、`disable_physics`、`mesh_mode`、`role_overrides`、`commit`）。
  - v0.4.45 整合入口与新增工具：`workbench_rig_mirror`、`workbench_corner_synth`、`workbench_part_inpaint`、`workbench_mesh_tool`、`workbench_compile_shading`、`workbench_compile_rig_part`、`workbench_pack_outfits`（支持 `merge_inps`/`compact_atlas`）、`workbench_audit_rig`、`workbench_test_motion`（完整 40 工具分组见[v0.4.45 工具整合与一致性审计文档](v0445-consolidation-and-parity.md)）。
  - 历史别名保留（`legacyHandlers` 静默兼容）：v0.4.20–v0.4.40 的全部 73 个旧工具名仍可通过 `tools/call` 正常调用。
