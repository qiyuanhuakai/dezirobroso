---
name: dezirobroso-inochi
description: 用 Dezirobroso（v0.4.65）制作或修复 Inochi2D 虚拟主播（L2D）直播模型，支持对称拆分（split_symmetry）、自动色线（lineart_tint）、画布安全缩放（resize_canvas）与 OKLab 配色和谐度审计（inspect -scope palette）原画前置、双底色剪影边缘体检、多套装绑定预设（rig_presets / -rig-preset）、1:1 握持尺度标定/3D FK 形态参照/纯 Go PropRig 三明治自动拆层（hand-synth、grip-kit -slice-painted、hand_sausage_fingers 轮廓门禁）、v0.4.60 自动多骨骼柔性权重/进阶 IK/全骨骼 TRS 与 IK2D 烘焙/全身联合 IK（mesh-opt -mode auto-weights、fullbody-ik）、v0.4.45 拆分一致性/组合极值压测/双边镜像/四角合成/遮挡补画与 16 项结构规则审计（split-parity、combo-stress、rig-mirror、corner-synth、part-inpaint、rig-audit -parity-before/-combo-stress、outfit-packer -merge-inps/-compact-atlas、auto-rig -tier standard|s|s_plus）、商业 S+ 升级工具（hand-rig、vbridger-mouth、jelly-eye、joint-cap、outfit-packer、tier-audit）、头发/布料带状网格（ribbon-mesh）、语义物理预设（physics-preset）、虚拟风洞脉冲验证（wind-tunnel）、褶皱曲率动态光影（fold-shading）、多视角转身绑定（turnaround-compile）、侧面解剖投影参考（side-guide）、同构对应网格（correspondent-mesh）、应变热点自适应重构（adaptive-remesh）、全自动扫查自愈（rig-doctor）、DZI6 动态 zSort 与零冲突后效（render-postfx）、PSD/工程自动绑定、2.5D 伪三维转头网格综合、二次元动态投影编译、二阶弹簧次级运动、声学韵律直出表演、跨角色动作重定向、2D 碰撞防穿模钳制、2.5D 自动法线贴图、MVC+RBF 换稿无损热迁移、ARAP 网格自愈与关节自动补肉、手绘沸腾线烘焙、统一 2D 骨骼引擎、商业级三层眼神与瞳孔追踪、Spine/Godot 多目标导出、双后端路由、.dzpet 桌宠、手势切换和连帧图，以及 INP 网格、参数与物理绑定、面捕回放、转头和肢体接缝验收。
---

# Inochi2D 虚拟主播（v0.4.65）

从已认可的分层原稿或 8-bit 分层 PSD 制作原生网格、参数绑定、2D 骨骼与物理节点，默认交付 100% 兼容官方 v0.8.7（`stock-inochi-0.8`）的内含贴图 `.inp`，也可从同一工程多目标导出 `.dzpet`、Spine 4.x / MIT Bone-2D 或 Godot 4 `Skeleton2D`。用 Inochi Creator 调整绑定，用 Inochi Session 验证直播回放。通过 `dezirobroso capabilities` 或 `workbench_capabilities` 确认可用操作、**40 项整合 MCP 工具**（`--profile all`: 40 / `--profile live2d`: 37 / `--profile pixel`: 10；全部 73 项旧版工具名仍可通过 `legacyHandlers` 调用，新整合入口含 `workbench_audit_rig`、`workbench_test_motion`、`workbench_compile_rig_part`、`workbench_mesh_tool`、`workbench_compile_shading`、`workbench_rig_mirror`、`workbench_corner_synth`、`workbench_part_inpaint`、`workbench_ora`、`workbench_painting_replay`、`workbench_pixel_studio`、`workbench_pet_package`，对应能力标志 `motion_fx`、`head_turn_25d`、`cast_shadows`、`prosody_choreograph`、`motion_retarget`、`collision_2d`、`multi_rig_presets`、`turnaround_compile`、`side_guide`、`correspondent_mesh`、`dzi6_postfx`、`adaptive_remesh`、`rig_doctor`、`ribbon_mesh`、`physics_preset`、`wind_tunnel`、`fold_shading`、`hand_rig`、`vbridger_mouth`、`jelly_eye`、`joint_cap`、`outfit_packer`、`tier_audit`、`split_parity`、`combo_stress`、`rig_mirror`、`corner_synth`、`part_inpaint`、`structural_audit`、`outfit_merge_inp`、`mcp_profiles`、`hand_synth`、`prop_kit_slicer` 以及 **v0.4.60 新增标志** `auto_skin_weights`、`advanced_ik_solver`、`full_trs_bake`、`fullbody_ik`、`pixel_compiler_v2`、`pet_dual_mode_ik` 等）及渲染宿主可用性（含 `nijilive_renderer_available`）。已有模型可直接从检查环节开始。

## 核心架构铁律：优先使用 2D 骨骼与闭链 IK，不要只靠纯 Live2D 网格/FK 硬凑

Dezirobroso 内置完整的纯 Go **2D 骨骼引擎（`internal/skeleton`：FK、2-Bone / FABRIK IK、LBS / 保体积 `SkinDQS`、`PathDeformer`、RBF 桥）** 与 **闭链 IK 烘焙器（`grip-kit`、`prop-ik`、`leg-ik`、`retarget`）**，求解后自动烘焙为 100% 兼容官方 Inochi2D v0.8.7 的原生 `.inp` 参数绑定与动画轨。**严禁只用纯 Live2D 平面形变或手凑 FK 去硬模拟复杂肢体与道具交互。**

- **严禁的反模式**：
  - 将道具与整条前臂焊死在一张贴图上（如 `prop_sword_forearm`、`spring-right-forearm-mic`），或重绘橡皮管式弯曲假前臂；
  - 用 2D 平面旋转 `r.z` + 指尖压扁 `s.y` 硬凑立体握拳（导致手指变成火柴棍或被压扁的纸条）；
  - 用纯 FK 手动对表拉左右臂去追逐悬空双手道具（如手柄，一做动画立刻滑动脱手）；
  - 用上百条扁平 `deform` 硬拉全身网格做下蹲，或把“双脚钉地下蹲”和“离地腾空跳跃”耦合在同一根 1D 滑杆里；
  - 把需要显隐切换的手/道具/挂点基础 `opacity` 设为 `0.0`（在 Multiplicative 模式下锁死不可见）。
- **必须采用的骨骼 + IK 标准流程**：
  1. **单手道具 → `grip-kit` 三明治卡槽 + `prop-ik -mode one_hand`**：使用 `Wrist` 下统一的 `grip_palm_back` (`z=-71.0`) < `HandSocket` (`z=-72.5`, 挂载纯道具图) < `grip_fingers_front` (`z=-73.5`) < `grip_thumb_front` (`z=-74.0`)；全部节点基础 `opacity=1.0`，由参数曲线显隐；道具随手腕正向联动，`prop-ik` 自动解算 `ArmRoot/Elbow/Wrist` 角度。
  2. **双手共持道具 → `prop-ik -mode dual_arm` 闭链 2-Bone IK**：道具为主控节点，左右握把锚点（`-grip-l` / `-grip-r`）随道具刚体变换，由 2-Bone IK 自动反解左右双臂骨骼并烘焙为 `Linear` 参数轨，验收 **`zero_slip_verified = true`**（`max_grip_error_px < 0.5px`、`clamped_frames = 0`）。
  3. **下蹲 / 屈膝 / 跳跃 → `leg-ik -mode both` 解耦求解**：彻底拆开 `BodyCrouch`（`PelvisTY` 主控、双脚钉地 2.5D `+Z` 压缩、精确反压扁补偿 `Ankle.s.y = 1/(Hip.s.y * Knee.s.y)`）与四阶段抛物线 `BodyJump`（蓄力蹲→腾空→缓冲落地→回正），联动 `ground_shadow` 缩放淡出，验收 **`foot_pinned_verified = true`**。
  4. **层级安全提醒**：`ArmRoot` / `Hip` 若位于 `TorsoRoot` 下，只应由最顶层父节点承担 `PelvisTY`，子关节保持相对偏移（防止双倍下沉）。

## Tier 1：官方 Inochi2D v0.8.7 原生能力全量解锁

默认导出配置 `stock-inochi-0.8`（别名 `inochi2d-0.8`）严格遵循官方 v0.8.7 Schema，以下特性均原生生效且 100% 兼容 Inochi Creator 与 Inochi Session 0.8：

- **参数合成与插值模式**：参数支持 `merge_mode`（`Additive` / `Weighted` / `Multiplicative` / `Forced`）与 `interpolate_mode`（`Linear` / `Cubic` / `Nearest`，支持按单条通道或形变绑定覆盖；注意原生官方 Inochi2D v0.8.7 运行时仅接受 `Linear`/`Cubic`/`Nearest`，离散切图与动态层级切换请写 `Nearest` 切勿写 `Stepped`）。
- **部件材质、19 种混合模式与 2.5D 自动法线贴图**：通过 `part_styles`（`InochiPartStyle`）配置全部 19 种官方 `BlendMode`、`Opacity`、`Tint`、`ScreenTint`、`EmissionStrength`、`AlphaThreshold`，以及打包进 `TEX_SECT` 槽位 1 / 2 的自发光贴图 `EmissivePNG` 与法线/凹凸贴图 `BumpPNG`。支持 `InochiPartStyle.auto_normal`（`enabled`/`profile`/`mode`/`face_mode`/`silhouette_weight`/`local_relief_strength`/`radius_px`/`strength`/`invert_y`/`stroke_angle_deg`/`anisotropy`/`depth_bias`/`blur_passes`）与全局导出开关 `dezirobroso export -format inp -auto-normal [-normal-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome] [-normal-strength F]`（MCP `workbench_export_inochi(..., auto_normal_map=True, normal_profile=..., normal_mode=..., normal_face_mode=...)`）：默认以 `mode=composite` 统一外轮廓融合（消除臂↔袖等部件接缝的气球黑边）、`profile=pillow` 与 `face_mode=flat`（保护脸/眼/虹膜/腮红/口免受球面梯度畸变）生成无接缝法线写入 `textures[2]`（显式 `BumpPNG` 优先），并自动将隐藏层/组、`alternate` 差分与默认 `opacity=0` 替换件移出主剪影（替换件单独生成角色感知法线）。另可用 `dezirobroso normal-map -project PROJECT [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-relight] [-light-mode anime|rim_only|physical] [-double-shadow-guard F] [-silhouette-weight F] [-local-relief F] [-rim-strength F] [-cel-steps N] [-variant GROUP=NAME,...] [-rig rig.json] [-include-hidden] -out DIR_OR_PNG`（MCP `workbench_generate_normal_map`）导出分部件法线或预览二次元保色 2.5D 重打光（默认 `light_mode=anime` 暖环境 `[0.84, 0.80, 0.82]` + `double_shadow_guard=0.75`，自动跳过隐藏与默认关闭的替换件并回报 `skipped_hidden_parts`）。
- **扩展动态通道**：除基础平移/缩放/旋转/不透明度外，新增参数绑定通道 `tint_r/g/b`（`tint.r/g/b`）、`screen_tint_r/g/b`（`screenTint.r/g/b`）、`emission_strength`（`emissionStrength`）、`alpha_threshold`（`alphaThreshold`）、`z_sort`（`zSort`）、3D 倾斜 `rotate_x/y`（`transform.r.x/y`）与 `translate_z`（`transform.t.z`）。
- **容器与网格分组**：`InochiGroup.Kind` 支持 `Node`、`Composite` 与 `MeshGroup`，支持组级 `BlendMode`、`Opacity`、`Tint`、`ScreenTint`、`Masks`、`Grid`、`Topology` 与 `DynamicDeformation`，绑定可按组 ID 或唯一组名定位目标。
- **完整 `SimplePhysics`**：`InochiPendulum` 支持 `Model`（`Pendulum` / `SpringPendulum`）、`MapMode`（`AngleLength` / `LengthAngle` / `XY` / `YX`）、`Gravity`、`Frequency`、`LengthDamping`、`OutputScale` 与 `LocalOnly`。
- **原生动画、动态投影与 ARKit-52 追踪**：`InochiRig.Animations` 校验并输出顶层 `.inp` `"animations"` 对象；`InochiRig.AutoCastShadows` / `InochiRig.CastShadows` 在导出时编译为 100% 官方 v0.8.7 原生 `Multiply` + 接收部位 `Mask` 投影部件并联动 `Light::X`/`Light::Y`；`InochiTracking` 支持 `DampenLevel`、`Axis`、`InMin/InMax/OutMin/OutMax`、`Invert`，内置 `pilot.ARKit52TrackingPresets()` 覆盖全部 52 项标准 ARKit 混合形状。

## Tier 2：自动绑定、统一 2D 骨骼引擎与多目标导出

- **图层量测与一键自动绑定（`auto-rig`）**：纯 Go 支持 8-bit RGB/灰度分层 PSD 与现有工程 `MotionPart`，自动执行多语种（中/日/英/Live2D/`iki`）语义角色识别、Alpha 紧包围盒与体检告警（`missing_required_role`/`iris_outside_eye`/`cropped_at_canvas_edge`/`eye_asymmetry` 等）以及 Alpha 轮廓约束 Delaunay 三角剖分（CDT）构网：
  ```powershell
  # 仅量测与体检（PSD 或现有工程）
  dezirobroso auto-rig -psd character.psd -measure-only [-roles LAYER=ROLE,...]
  dezirobroso auto-rig -project PROJECT [-rev ID] -measure-only [-roles LAYER=ROLE,...]

  # PSD 一步直出已校验的 .inp（支持 ARKit-52、VBridger、2D 骨骼、禁物理、改用规则网格）
  dezirobroso auto-rig -psd character.psd -out model.inp [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]

  # 对现有目录工程/plan 生成 InochiRig JSON，并可用 -apply 事务性写入 set_inochi_rig（v0.4.45 支持 -tier standard|s|s_plus）
  dezirobroso auto-rig -project PROJECT [-rev ID] [-tier standard|s|s_plus] [-out-rig rig.json] [-apply] [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]
  ```
  MCP 对应工具为 `workbench_measure_layers`（传入 `psd_path` 或 `project`，可选 `revision`、`role_overrides`、`alpha_threshold`）与 `workbench_auto_rig_inochi`（传入 `psd_path` 或 `project`，可选 `enable_arkit52`、`enable_vbridger`、`enable_skeleton`、`disable_physics`、`mesh_mode=""|"grid"`、`role_overrides`、`commit`）。
- **内置纯 Go 2D 骨骼引擎（`internal/skeleton`）**：无需外部脚本计算，内置 FK、2-Bone / FABRIK IK、LBS 与保体积二维对偶四元数蒙皮（`SkinDQS`）、曲线形变器（`PathDeformer`）、跨部件接缝焊接（`WeldConstraint`）以及薄板样条/多二次曲面/高斯核 **RBF 桥（`RBFBridges` / `CompileRBF`）**。在 `stock-inochi-0.8` 下由 `pilot.CompileSkeletonIntoRig` 自动执行 `BakeJoint1D` / `BakeJoint2D`（DQS 柔性关节烘焙为标准形变绑定）与 `BakeClipToFKAngles`（IK 轨迹解缠烘焙为原生 `.inp` `"animations"`）；在 `nijilive-ext` 下直接输出原生 `PathDeformer`、`GridDeformer` 与 `welded` 字段。
- **单工程多目标导出**：同一套分层原稿、网格与 `InochiRig.Skeleton` 可按 `-format` 导出五类目标：
  - `inp` / `zip`：官方 `.inp` 或直播流包（`-profile stock-inochi-0.8` 默认，或 `-profile nijilive-ext`）。
  - `dzpet`：带控制器与可选 `Skeleton` 清单的桌宠包。
  - `spine`：输出 Spine 4.1 `<name>.json` + `<name>.atlas` + 打包图集与 `images/*.png`（兼容 Spine 4.x 与 MIT 开源 **Bone-2D**；若集成官方 Spine Runtimes 需具备 Esoteric 许可，纯开源商用可选 MIT Bone-2D）。
  - `godot`：输出 Godot 4 `<name>.tscn`（原生 MIT `Skeleton2D` + `Bone2D` + `Polygon2D` + 可选 `SkeletonModificationStack2D` / `AnimationPlayer`）与 `textures/*.png`。
  MCP 使用 `workbench_export_inochi(project, format="inp"|"zip"|"dzpet"|"spine"|"godot", profile="stock-inochi-0.8"|"inochi2d-0.8"|"nijilive-ext", ...)`。

- **矢量换稿/换装无损绑定迁移（`transfer-rig`）**：修稿、换新衣袖或重构矢量部件拓扑后，无需推倒重绑；运行 `dezirobroso transfer-rig -old OLD_PROJECT [-old-rev ID] -new NEW_PROJECT [-new-rev ID] [-rig old-rig.json] [-method hybrid|mvc|rbf] [-repair-folds=true] [-out-rig new-rig.json] [-apply]`（MCP `workbench_transfer_rig`），基于均值坐标（MVC）+ 薄板样条 RBF 自动对齐轮廓，将全部参数形变（经安全局部雅可比推进）、`Skeleton.Skin` 蒙皮权重与 `Attachment` 锚点无损迁移至新版网格并自动修复翻折。
- **2D ARAP 网格自愈与关节自动补肉（`mesh-opt`）**：
  - 网格翻折或局部过拉伸自愈：`dezirobroso mesh-opt -mode arap -project PROJECT [-rev ID] [-rig rig.json] [-max-stretch 1.8] [-out-rig healed.json] [-apply]`（MCP `workbench_optimize_mesh(mode="arap", ...)`），对所有参数关键形态执行保面积 2D ARAP 局域-全局求解。
  - 关节/转头隐藏区自动补肉：`dezirobroso mesh-opt -mode bleed -in part.png -out bleed.png [-margin 16] [-dir-x F -dir-y F] [-cone 90] [-expand=true]`（MCP `workbench_optimize_mesh(mode="bleed", ...)`），按内缩采样深度与亮度阈值避开深色描边，将干净内部底色沿指定方向或全向自然延展。
- **手绘沸腾线烘焙（`stroke-vfx -mode bake-boil`）**：运行 `dezirobroso stroke-vfx -mode bake-boil -project PROJECT [-rev ID] [-rig rig.json] [-amplitude 1.2] [-hold 2] [-cycle 3] [-parts id1,id2] [-out-rig boiled.json] [-apply]`（MCP `workbench_stroke_vfx(mode="bake_boil", ...)`），为指定部件烘焙一拍二/一拍三阶梯式 `Boil::Phase` 形变绑定与 `.inp` 原生 `"line_boil"` 循环动画。

## v0.4.30 六大动作/防穿模创新引擎与多套装预设

全部六项引擎纯 Go 确定性运行（`CGO_ENABLED=0`），产出 100% 兼容官方 `stock-inochi-0.8`：

- **二阶弹簧次级运动与层级跟随（`motion-fx` / `workbench_apply_motion_fx`）**：`dezirobroso motion-fx -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-preset snappy|bouncy|heavy|anticipated|hair_soft] [-f F] [-zeta F] [-r F] [-delay F] [-gain F] [-fps F] [-anims a,b] [-out-rig FILE.json] [-apply]`，对 `.inp` `"animations"` 轨道施加预备动作（`R < 0`）、欠阻尼回弹与父子链跟随延迟。
- **2.5D 伪三维转头网格综合（`head-turn` / `workbench_synthesize_head_turn`）**：`dezirobroso head-turn -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-max-yaw F] [-max-pitch F] [-max-roll F] [-cols N] [-rows N] [-include-roll] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`，基于部件语义深度自动生成耦合 2D `Head::YawPitch`（3×3 或 5×5）网格形变、远耳近大远小透视（通过 `FAIL_EAR_YAW_NO_FORESHORTEN`）与 `zSort` 遮挡翻转，并自动刷新 `rest_v1`。
- **二次元动态投影编译（`cast-shadow` / `workbench_compile_cast_shadows`）**：`dezirobroso cast-shadow -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-auto=true] [-blur N] [-opacity F] [-light-x F -light-y F] [-preview OUT.png] [-out-rig FILE.json] [-apply]`，自动发现刘海→脸、头→颈、颈→胸投影规则，编译原生暖色 `Multiply` + `Mask` 部件并可输出光源偏移预览 PNG。
- **声学韵律直出多通道表演（`prosody` / `workbench_choreograph_prosody`）**：`dezirobroso prosody -wav IN.wav -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-anim NAME] [-mode auto|speech|music] [-fps F] [-expressiveness F] [-seed N] [-out-rig FILE.json] [-apply]`，从单/多声道 WAV 提取 YIN 基频、重音峰值、换气停顿与 BPM 节拍，一步写入 13 通道 `.inp` 表演动画。
- **跨角色 2D 动作重定向与动作库（`retarget` / `workbench_retarget_motion`）**：`dezirobroso retarget [-list-presets] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] (-preset NAME | -ir FILE.json) [-out-rig FILE.json] [-apply]]`，内置 8 套比例无关动作（`idle_breath`、`wave_hello`、`heart_hands`、`happy_jump`、`shy_fidget`、`nod_agree`、`startled`、`walk_cycle`），按目标骨骼躯干/臂/腿长缩放 IK 目标、执行锁脚并自动烘焙为 FK 角度轨道。
- **2D 胶囊/圆防穿模碰撞体检与安全摆幅钳制（`collision-check` / `workbench_audit_collisions`）**：`dezirobroso collision-check -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-clamp] [-radius F] [-swing-deg F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`，自动从头部/颈部/左右肩/躯干/手臂包围盒合成碰撞场，以 1° 步长扫描所有 `SimplePhysics` 摆件并报告穿模深度与碰撞体 ID，加 `-clamp` 自动缩放摆件增益至零穿模安全角。
- **单工程多套装绑定预设（`rig_presets`）**：在同一工程内用工作区编辑操作 `set_rig_preset` / `remove_rig_preset` 管理多套服装与配件组合（`active_groups`/`hidden_groups`/`visible_layers`/`hidden_layers`/`variants`/`inherit_rig`/`inochi_rig`），导出时直接传 `-rig-preset NAME`（MCP `rig_preset`），无需复制多份工程。

## v0.4.31 多视角转身绑定、自适应重构、`rig-doctor` 与 `DZI6` 零冲突后效

- **多视角转身绑定编译（`turnaround-compile` / `workbench_compile_turnaround`）**：`dezirobroso turnaround-compile -front DIR_OR_PLAN [-front-rev ID] [-side DIR_OR_PLAN] [-side-rev ID] [-front-rig FILE.json] [-side-rig FILE.json] [-handoff-yaw F] [-spread F] [-mirror-left=true] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-out-inp FILE.inp] [-apply]`，自动组合 `FrontRig` / `SideRightRig` / 镜像 `SideLeftRig`（`scale_x=-1`）`Composite` 容器、错峰离散切图（`Turnaround::Yaw`，写入 stock Inochi2D v0.8.7 `.inp` 参数绑定时自动映射 `Stepped → Nearest` 避免断言崩溃）与跨视角共享参数总线，内置重影审计。
- **侧视解剖投影参考图（`side-guide` / `workbench_generate_side_guide`）**：`dezirobroso side-guide -project DIR_OR_PLAN [-rev ID] [-facing right|left] [-roles LAYER=ROLE,...] [-out-png FILE.png] [-out-json FILE.json]`，按正面解剖 Y 线生成 `crown/brow/eye/nose/mouth/chin/shoulder/waist/hem/ground` 基准线、2.5D 侧视块面与 `$token` 色板参考。
- **同构对应网格与连续 View Morph（`correspondent-mesh` / `workbench_build_correspondent_mesh`）**：`dezirobroso correspondent-mesh -src DIR_OR_PLAN [-src-rev ID] -dst DIR_OR_PLAN [-dst-rev ID] -src-part ID -dst-part ID [-morph-t F] [-width N] [-height N] [-cage-samples N] [-out-json FILE.json] [-out-preview FILE.png]`，生成顶点/三角拓扑完全一致且零翻折（`DstFolds == 0`）的跨视角网格对及任意 `t ∈ [0,1]` Morph 预览帧。
- **应变热点自适应重构网格（`adaptive-remesh` / `workbench_adaptive_remesh`）**：`dezirobroso adaptive-remesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-target-ratio F] [-parts ID,...] [-repair-folds=true] [-out-rig FILE.json] [-apply]`，依 Green-Lagrange 应变与权重梯度在关节/表情热点加密、刚性区精简，并通过 `rigtransfer` 无损迁移形变与蒙皮。
- **统一多角度扫查与一键自愈（`rig-doctor` / `workbench_rig_doctor`）**：`dezirobroso rig-doctor -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-fix=true] [-heal-arap=true] [-clamp-collisions=true] [-bleed] [-bleed-margin N] [-fix-ghosting=true] [-out-rig FILE.json] [-apply]`，一次性扫查并自动修复翻折/过拉伸网格（含两两极端组合姿态）、碰撞穿模摆件、转身重影交叉淡化及可选关节自动补肉。
- **零冲突光照协同（`LightState` 总线）**：统一由 `inochi.SyncLightState` 对齐三层互不打架的光效：① `DisplayLightController` 整体环境 `tint`/`screenTint` 染色、② `castshadow` 刘海→脸/头→颈/颈→胸 `Multiply` + `Mask` 动态阴影（联动 `Light::X`/`Light::Y`）、③ `DZI6` 仅外轮廓边缘光（Rim Light，绝不压暗面部肤色）/ 高阈值辉光（Bloom `>= 0.92`）/ 可选预乘 Alpha FXAA（默认 `0` 保像素锐利）。

## v0.4.35 头发/布料带状网格、语义物理预设、风洞验证与褶皱光影

推荐流程：`ribbon-mesh` → `physics-preset` → `fold-shading` → `wind-tunnel` → `rig-doctor` → 导出 `.inp`。

- **沿流向带状网格（`ribbon-mesh` / `workbench_generate_ribbon_mesh`）**：`dezirobroso ribbon-mesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-segments N] [-cols N] [-tip-bias F] [-root auto|top|bottom|left|right|anchor] [-skeleton] [-bones N] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`，为发束、丝带、裙摆、衣袖与尾巴生成顺流向四边形带状网格并重采样现有参数形变，可选附加脊柱骨骼与平滑蒙皮权重。
- **语义材质物理预设（`physics-preset` / `workbench_apply_physics_preset`）**：`dezirobroso physics-preset [-list] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] -preset fine_hair|long_hair|heavy_braid|silk_ribbon|pleated_skirt|heavy_cloak|fluffy_tail [-parts ID,...] [-stages N] [-detune F] [-disable-detune] [-gravity-scale F] [-frequency-scale F] [-damping-scale F] [-gain-scale F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]]`，内置 7 套语义材质预设，自动生成多级 S 曲线摆锤级联、左右频率失谐与根部固定摆动形变。
- **虚拟风洞脉冲验证（`wind-tunnel` / `workbench_run_wind_tunnel`）**：`dezirobroso wind-tunnel -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-impulse head_flick_stop|jump_land|gust_pulse|steady_breeze] [-duration F] [-fps F] [-amplitude F] [-preset NAME] [-roles LAYER=ROLE,...] [-out-sheet FILE.png] [-out-json FILE.json]`，纯 Go 驱动摆锤与 XPBD 发束/布料链做脉冲仿真，回报收敛/回弹/漂移/穿模指标、诊断联系表 PNG 与 JSON 报告。
- **褶皱曲率动态光影（`fold-shading` / `workbench_compile_fold_shading`）**：`dezirobroso fold-shading -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-shadow-map PART=SHADOW,...] [-highlight-map PART=HL,...] [-shadow-base F] [-shadow-max F] [-highlight-blend Screen|AddGlow] [-slide-gain F] [-max-slide F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`，依关键形态曲率自动配对阴影/高光伴随层，编译官方 v0.8.7 原生 `Multiply`/`Screen`/`AddGlow`、`Mask` 与 `Linear` 透明度/高光滑动通道。

## v0.4.40 商业 S+ 绑定升级（手部、VBridger 口型、果冻眼、关节胶囊、换装打包与商业评级）

S+ 商业升级推荐清单：`tier-audit` → `joint-cap` → `hand-rig` → `vbridger-mouth` → `jelly-eye` → `outfit-packer` → `ribbon-mesh` / `physics-preset` / `fold-shading` / `wind-tunnel` → `rig-doctor` → 导出 `.inp`。

- **手部骨骼与五指弯曲绑定（`hand-rig` / `workbench_build_hand_rig`）**：`dezirobroso hand-rig -project DIR_OR_PLAN [-side left|right|both] [-flip] [-socket-z F] [-max-curl F] [-out-rig FILE.json] [-apply]`，构建腕/掌/五指层级、插槽 `zSort` 与弯曲控制。
- **VBridger 口型网格编译（`vbridger-mouth` / `workbench_compile_vbridger_mouth`）**：`dezirobroso vbridger-mouth -project DIR_OR_PLAN [-cols N] [-rows N] [-max-open F] [-vbridger=true] [-out-rig FILE.json] [-apply]`，编译高密度口部形变网格与 VBridger 细分表情参数。
- **果冻眼波浪与颤动编译（`jelly-eye` / `workbench_compile_jelly_eye`）**：`dezirobroso jelly-eye -project DIR_OR_PLAN [-wave-lag F] [-jelly-freq F] [-jelly-damping F] [-detune F] [-out-rig FILE.json] [-apply]`，生成瞳孔/虹膜/高光波浪相位滞后与失谐果冻物理颤动。
- **关节胶囊拆分（`joint-cap` / `workbench_split_joint_capsule`）**：`dezirobroso joint-cap (-in PART.png | -project DIR_OR_PLAN -part ID) [-kind elbow|knee|wrist|shoulder|finger] [-cx F] [-cy F] [-radius F] [-overlap F] [-bleed] [-crease=true] -out-dir DIR`，拆分重叠圆弧端盖、可选避描边补肉并生成内侧折痕遮罩。
- **多服装打包与哈希去重（`outfit-packer` / `workbench_pack_outfits`）**：`dezirobroso outfit-packer (-outfits NAME=DIR_OR_PLAN,... | -inp FILE.inp [-compact-atlas -out-inp OUT.inp [-atlas-size N] [-atlas-pad N]] | -merge-inps NAME=A.inp,NAME2=B.inp -out-inp MERGED.inp) [-switch-param NAME] [-dedup-hash=true] [-out-json FILE.json]`，将多套服装整合/合并到单切换参数、按贴图哈希去重并可选 MaxRects 图集紧凑打包。
- **商业 S+ 评级审计（`tier-audit` / `workbench_audit_commercial_tier`）**：`dezirobroso tier-audit (-inp FILE.inp | -project DIR_OR_PLAN) [-out-json FILE.json] [-out-md FILE.md]`，输出商业 S+ 评级报告与待补强清单。

## v0.4.45 质量门禁、双边镜像、四角合成与遮挡补画

- **拆分一致性检查（`split-parity` / `rig-audit -parity-before`）**：`dezirobroso split-parity -before BEFORE.inp -after AFTER.inp [-before-png A.png -after-png B.png] [-out-json FILE.json]`，也可通过 `dezirobroso rig-audit -parity-before FILE.inp MODEL.inp` 或 MCP `workbench_audit_rig` 执行。
- **组合极值压测（`combo-stress` / `rig-audit -combo-stress`）**：`dezirobroso combo-stress -model IN.inp [-max-combos N] [-min-area F] [-max-disp F] [-out-json FILE.json] [-out-timeline FILE.json]`，也可通过 `dezirobroso rig-audit -combo-stress MODEL.inp` 执行。
- **双边对称镜像（`rig-mirror` / `workbench_rig_mirror`）**：`dezirobroso rig-mirror -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-dir left_to_right|right_to_left] [-detune F] [-out-rig FILE.json] [-apply]`，镜像形变、通道与摆锤并注入失谐比例。
- **二维参数四角合成（`corner-synth` / `workbench_corner_synth`）**：`dezirobroso corner-synth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-params P1,P2] [-damping F] [-preserve-existing] [-out-rig FILE.json] [-apply]`。
- **遮挡区域补画（`part-inpaint` / `workbench_part_inpaint`）**：`dezirobroso part-inpaint (-in BASE.png [-occluder MASK.png] | -project DIR_OR_PLAN [-rev ID] -part ID [-occluder-part ID]) [-expand N] [-no-exclude-dark] -out FILE.png [-out-overlay FILE.png]`。
- **12 项 `rigreview` 结构规则**：`runtime_compat_stepped`、`runtime_compat_transform_name`、`runtime_compat_zero_opacity`、`mouth_double_layer`、`prop_swap_incomplete`、`crouch_foot_lift`、`crouch_shoe_squash`、`leg_bow_rotation`、`skirt_updraft_thigh_exposure`、`unmasked_undershadow`、`sleeve_wind_clip`、`hair_root_detachment`。
- **整合 MCP 入口**：`workbench_audit_rig`、`workbench_test_motion`、`workbench_compile_rig_part`、`workbench_mesh_tool`、`workbench_compile_shading`、`workbench_rig_mirror`、`workbench_corner_synth`、`workbench_part_inpaint`、`workbench_pet_package`。
- **握持与闭链 IK 命令（能力标志 `grip_kit`、`prop_ik`、`leg_ik`）**：
  - `grip-kit`：`dezirobroso grip-kit -inp IN.inp [-side left|right|both] [-param NAME] [-prop NODE] [-fix-opacity=true] [-lift-zsort=true] [-fix-squash=true] [-out-inp OUT.inp] [-out-json FILE.json]`（修复基础 `opacity=0` 陷阱、停用指尖 2D 压扁绑定、抬升 `Wrist` 子树 `zSort` 并诊断焊死前臂道具）。
  - `prop-ik`：`dezirobroso prop-ik -inp IN.inp -prop NODE [-mode dual_arm|one_hand] [-preset gamepad_play|sword_flourish|mic_sway|cup_sip|two_hand_slash] [-traj FILE.json] [-grip-l X,Y] [-grip-r X,Y] [-amp F] [-param NAME] [-out-inp OUT.inp] [-out-json FILE.json]`（单手正向 / 双手闭链 2-Bone IK 求解并烘焙至原生 `.inp` 参数）。
  - `leg-ik`：`dezirobroso leg-ik -inp IN.inp [-mode crouch|jump|both] [-crouch-param NAME] [-jump-param NAME] [-drop F] [-jump-height F] [-max-bow F] [-shadow-node NODE] [-out-inp OUT.inp] [-out-json FILE.json]`（解耦 `BodyCrouch` 与四阶段抛物线 `BodyJump`，执行双脚钉地、鞋底反压扁补偿与膝部防外翻限制）。
  - MCP：`workbench_compile_rig_part(part_type="grip_kit"|"prop_ik"|"leg_ik", ...)`（保留旧别名 `workbench_build_grip_kit`、`workbench_solve_prop_ik`、`workbench_solve_leg_ik`）。
- **生物力学三重守卫（能力标志 `contact_seam_audit`、`anatomical_rom_guard`、`grasp_taxonomy`、`ballistic_jump`）**：
  - **接缝与 ROM 审计**：`dezirobroso rig-audit -contact-audit -rom-audit -contact-strip strip.png MODEL.inp`（MCP `workbench_audit_rig(checks=["contact","rom"], contact_strip="strip.png")`），检测接缝分离/过薄/漂移与肘/腕/指/膝/头解剖超限并输出 4× 放大条带图。
  - **6 类握持原型分类**：`dezirobroso grip-kit -list-grasps` 枚举全部 6 类原型；`grip-kit -inp IN.inp -prop NODE -grasp auto` 自动匹配道具握持姿势与三明治层序提示（MCP `workbench_compile_rig_part(part_type="grip_kit", list_grasps=true | grasp="auto")`）。
  - **5 阶段抛物线弹道跳跃**：`dezirobroso leg-ik -inp IN.inp -jump-style excited_hop|cheerful_jump|ballet_leap|heavy_land [-jump-fps N] [-jump-duration F] -out-timeline jump.json`（MCP `workbench_compile_rig_part(part_type="leg_ik", jump_style=..., out_timeline=...)`），可只生成时间线而不改写 `.inp`，内置 `ballistic_audit` 校验速度比、滞空比、发丝滞后与接地漂移。
- **手性朝向、双轨 `PropRig` 道具专用手与真像素手部尺度守卫（能力标志 `hand_chirality_solver`、`prop_penetration_audit`、`prop_rig_blueprint`、`hand_scale_parity_audit`）**：
  - **手性真值表与反挂蓝图**：`dezirobroso grip-kit -prop prop_gamepad_back_body -grasp two_hand_rim -prop-facing screen_facing_user|display_to_camera -topology -prop-rig-blueprint`（无需 `-inp` 即可查看 3 通道 `thumb`/`index`/`ulnar_fingers` 前后层序、左右手镜像包裹方向、`DodgeMask` 与 `PropRig_<PropID>` 蓝图；加 `-inp IN.inp -out-inp OUT.inp -inject-prop-rig` 可注入脚手架节点）。
  - **手-道具穿模/错层审计**：`dezirobroso rig-audit -prop-penetration -prop-node NODE -prop-facing screen_facing_user -penetration-map pen.png MODEL.inp`（MCP `workbench_audit_rig(checks=["prop_penetration"], ...)`），检测 `wrong_z_occlusion`、`hand_prop_penetration`（道具真 Alpha 边界核心禁区侵入）与 `wrong_wrap_direction`。
  - **真 Alpha 像素手部尺度守恒审计**：`dezirobroso rig-audit -hand-scale MODEL.inp`（MCP `workbench_audit_rig(checks=["hand_scale"])`），直接解析 `TEX_SECT` PNG 非透明像素包围盒对比自然手 `common_L/R_hand_palm_back`，防止透明留白画布隐藏缩水替换手（`hand_swap_shrunk` / `hand_transparent_padding_trap` / `hand_empty_alpha_part`）并给出 `recommended_scale_factor`，同时内置 **`hand_sausage_fingers`** 轮廓门禁拦截“香肠指/梳子指”。
- **v0.4.55 握持手 1:1 尺度标定、3D FK 形态参考与纯 Go 三明治自动拆层（能力标志 `hand_synth`、`prop_kit_slicer`）**：
  - **严禁靠纯代码硬画 2D 动漫握持手**（极易产出香肠指/梳子指，会被 `rig-audit -hand-scale` 的 `hand_sausage_fingers` 拦截）。
  - **Option A（形态与手性参照）**：`dezirobroso hand-synth -preset gamepad_play|mic_hold|sword_hold [-side left|right|both] [-prop-png FILE] [-palette-png FILE] -out-dir DIR -out-board board.png`（纯 Go 3D 固定骨长 FK + SDF 光线步进，用于校验指长比例、手性、前后遮挡与比例；**勿直接充当最终二次元精绘贴图**）。
  - **Option B（商业动漫最终交付工作流）**：
    1. 先从 `.inp` 提取角色自然态手掌与道具的 **1:1 同屏尺度标定图**，核对道具杆径/握把与自然手腕/掌宽比例匹配（如偏细需先放大道具）；
    2. 依正确解剖前后遮挡精绘完整握持插画（手柄背视 `gamepad_back`：四指在前、拇指藏后；身前话筒 `mic_front`：四指在前、拇指藏后；身外侧单手剑 `sword_thumb_front`：拇指在护手下前方、四指从后绕到对侧露指尖）；
    3. 运行 `dezirobroso grip-kit -slice-painted ART.png -slice-mode gamepad_back|mic_front|sword_thumb_front -slice-out-dir OUT_DIR -slice-board verify.png`（或 MCP `workbench_compile_rig_part(part_type="grip_kit", slice_painted=..., slice_mode=..., slice_out_dir=..., slice_board=...)`）自动导出 `cutout.png`、`hand_back.png`（含暖白高光保护、无暗棕糊边的内部色扩散及手柄掌心凸包补全）、`prop_body.png`、`hand_front.png`（手柄自动分出 `hand_front_L/R.png`）、`composite_verify.png` 及五联验证图。
- **v0.4.60 多骨骼柔性权重、进阶 IK、全骨骼 TRS/IK2D 烘焙与全身联合 IK**（能力标志 `auto_skin_weights`、`advanced_ik_solver`、`full_trs_bake`、`fullbody_ik`）：
  - **自动多骨骼柔性权重**：`dezirobroso mesh-opt -mode auto-weights -skel SKEL.json [-max-influences 4] [-smooth-iters 3] [-bone NAME] [-heatmap hm.png] [-out-json aw.json]`（MCP `workbench_mesh_tool(mode="auto_weights", ...)`），默认 `AutoRig` 已自动生成多骨骼局部权重场。
  - **全身联合 IK 求解与烘焙**：`dezirobroso fullbody-ik -skel SKEL.json [-req REQ.json | -crouch-reach X,Y] [-fps 30] [-out-json report.json] [-out-clip clip.json]`（MCP `workbench_compile_rig_part(part_type="fullbody_ik", ...)`），联合解算双脚锁定、重心平衡、下蹲伸手与视线追踪，并支持 `Skel::IK2D::*` 自适应 2D 参数烘焙与全骨骼 TRS / 骨盆根运动动画烘焙。

## Tier 3：双后端路由与 `DZI6` 动态 `zSort` / 实时顶点覆盖

- **双后端自动路由**：`internal/inochi` 依据模型实际使用的节点/字段自动判定 `RuntimeProfile` 与 `Backend`：
  - `stock-inochi-0.8`（默认）→ `dezirobroso-inochi.exe`（未修改的上游官方 Inochi2D v0.8.7）。
  - `nijilive-ext`（含 `PathDeformer` / `GridDeformer` / `DynamicComposite` / `DepthBone` / `welded` / `param-link` 等扩展特征）→ 按需路由至独立 sidecar `dezirobroso-nijilive.exe`（通过 `workbench_capabilities` 的 `nijilive_renderer_available` 查询是否就绪）。若缺少 sidecar，明确返回 `ErrNijiliveNotInstalled`，**绝不静默降级**到 `inochi2d-0.8`。
- **`DZI6` 协议（兼容 `DZI2`..`DZI6`）**：在 `DZI5` `FLAG_DEFORM_OVERRIDES = 16`（`Renderer.RenderWithDeforms`）基础上新增 **`FLAG_NODE_OVERRIDES = 32`**（按 `uuid` 瞬时覆写节点平移/旋转/缩放/`zSort`，在 `puppet.update()` 前应用并在绘制后 `scope(exit)` 完整还原，零帧间状态泄漏）与 **`FLAG_POST_FX = 64`**（48 字节 `PostFXConfig`：外轮廓边缘光、高阈值辉光与可选预乘 FXAA，直接作用于视口像素且零 GL 着色器冲突）。Go 端通过 `Renderer.SupportsDZI6()` 与 `Renderer.RenderWithDZI6` 调用，CLI 用 `dezirobroso render-postfx -model IN.inp -out OUT.png [-width N] [-height N] [-rim-strength F] [-rim-width F] [-light-x F] [-light-y F] [-rim-color #RRGGBB] [-bloom-strength F] [-bloom-threshold F] [-bloom-radius F] [-fxaa F] [-zsort UUID=VAL,...]`（MCP `workbench_render_dzi6_postfx`）。**注意**：`VertexOverride` 在部件局部空间求值并先于父节点骨骼旋转应用，严禁把世界空间身体位移（如 `hipDrop`/`leanX`）以局部偏移形式注入已旋转的 `ArmRoot`/`Elbow`/`Wrist` 子部件（否则会产生随重心振动的肘部滑移）；可用 `Model.CheckOverridesForRotatedJoints` 在渲染前自动检测风险。

## 桌宠动作与换手

- 有现成 .dzpet 时用 `workbench_render_inochi(pet_demo=True)` 保存时间线。INP 可通过 `workbench_import_pet` 指定驱动，再用 `workbench_inspect_inochi` 检查参数。交付桌宠使用 `workbench_export_inochi(target="dzpet")`，另存可编辑 INP（`target="inp"`）时说明桌宠动作控制器需要桌宠包。
- 先看全身，再用 `workbench_render_inochi(strip_frame=..., crop=...)` 检查同一时间线。`strip_frame` 从 1 起，`crop` 为渲染像素 `[左,上,宽,高]`，宽高与 `zoom` 必须匹配原渲染。桌宠演示用 `zoom=0.94`。检查抬手和收手两个方向，核对肩缝、肘心、袖底与衣摆之间的空隙、袖口遮挡和指根位置。
- 上下袖共用肘心，外描边放在两段填色下方，阴影沿布料边缘收窄。手背和掌心需要换图时，在手形较窄的侧转姿态切换，五指与掌心同时显隐，确认垂手时手背朝外。只在手势确实需要时采用换图。
- 结合 `workbench_audit_inochi_rig(sdk=True)` 检查组合动作。网格正常仍可能有断线或阴影穿帮。网格、附着、形状迁移、挂件摆动和局部修复统一使用 `workbench_edit_pet_rig`（`action="mesh"|"attachment"|"shape"|"accessory"|"repair"`），先预览再提交。图集只用于定位，完整回放另验。

## 建模与导出

- **原画对称拆分、自动色线、安全扩画布与剪影/配色体检（v0.4.25–v0.4.37）**：绘制正面立绘的左右眼、眉、耳、发束、双袖等对称部件时，可先用 `symmetry`（`horizontal`）高效起稿，在绑定 `.inp` 前通过工作区编辑操作 `split_symmetry`（`clear_source_symmetry: true`）将镜像副本物化为独立的左右图层，确保 Inochi2D 左右眨眼、非对称转头透视与物理摆动各自拥有独立网格与贴图；需要与底色融合的柔和色线时，可在图层或图层组上配置 `lineart_tint`（`set_lineart_tint`：`sample_radius_px`/`darken`/`saturation_boost`/`hue_shift_deg`/`strength`），自动采样下方填色生成一致色线并完整保留线稿 Alpha；长发、宽袖或道具接近画布边缘时，可用 v0.4.37 的 `resize_canvas`（九宫格 `anchor` 或 `offset_x`/`offset_y`）无损安全扩展画布留出物理摆动边距；导出 `.inp` 前建议运行 `dezirobroso inspect -scope silhouette -dual-bg-out dual-bg.png PROJECT` 与 `dezirobroso inspect -scope palette -out palette-card.png PROJECT`（MCP `workbench_inspect(..., include_silhouette=True, dual_bg_out=..., include_palette_audit=True, palette_out=...)`）核对 `edge_audit.clean_alpha_ok` 与配色冷暖/饱和度平衡，提前消除直播透明推流在深色/浅色场景下的边缘白边杂边。
- 在原稿上标明挂点，补全遮挡区域。确认发根和对应发束处于同一运动链。独立活动的部件检查全行程接缝。
- 用 `workbench_export_inochi(proposal=..., target="inp"|"bundle"|"dzpet", rig_preset=..., render=True)` 从待提交方案导出并预览试模；保存版本后同样用 `workbench_export_inochi` 按 `format` 导出单模型（`inp`，可选 `profile="stock-inochi-0.8"|"nijilive-ext"` 与 `rig_preset`）、直播包（`zip`/`bundle`）、桌宠包（`dzpet`）、Spine 4.x（`spine`）或 Godot 4（`godot`）。CLI 示例：`dezirobroso export -format inp [-profile stock-inochi-0.8|nijilive-ext] [-rig-preset NAME] -inochi-rig rig.json -out model.inp PROJECT`，以及 `-format spine -out spine-dir` / `-format godot -out godot-dir`。
- 用 `workbench_verify_inochi` 读回模型；直播包可同时传入 `source_project` 与保存版本核对贴图和动态遮罩。实时布料用 `workbench_prepare_live_cloth`（通过 `pieces` 指定一个或多个启用运动部件）。

## 网格形变与取景

- **部件贴图包围盒用 `inspect` 取，不要导出探测文件**：`dezirobroso inspect -scope motion-bounds [-scale N] PROJECT` 会栅格化每个启用的运动部件，同时给出 `texture_bounds_xywh`（栅格像素，与导出报告一致）和换算好的 `model_bounds_xywh`（模型像素）。网格形变的偏移按顶点**绝对模型坐标**采样，而顶点位置由部件贴图包围盒决定，所以生成形变前必须先有这张表。
- **顶点排列**：`index = row*Columns + col`（行主序），`顶点绝对模型坐标 = bounds.Min + u*bounds.Dx()`（`u = col/(Columns-1)`）。网格覆盖的是部件贴图包围盒，不是画布。
- **取景用 `-fit`**：`dezirobroso inochi-render -fit -width W -height H` 按模型包围盒精确铺满视口，去掉默认的 3.5% 安全边距，与同画布的静态成图逐像素对位。不给 `-fit` 时渲染器始终留边距，必须自己算 zoom 并做亚像素裁切。
- **部件必须是静态绘制顺序里的连续区间**：Inochi 按整块绘制每个部件，区间交错会改变遮挡。把同一运动单元拆成若干连续段，各段共用组级支点与同一组参数。
- **一个参数内每个部件只能有一条 deformation**；部件可以同时挂通道与不同参数的形变。

## 工作台内置 SDK

先用 `workbench_inspect_inochi` 获取摘要、范围、跟踪映射；传入 `include_nodes=True` 先列部件，再传 `node=UUID` 读取该部件的网格和关键形态。仅在当前 MCP 提供这些工具时使用。

- `workbench_render_inochi` 传入参数名到 [x,y] 的映射或时间线文件。时间线含 fps 和 frames，每帧可用 pose，或 angles 与 weights。用 compare 指定同源对照模型。
- `workbench_sweep_inochi` 按名称扫描 1–6 个参数。提供画面坐标中的 regions 或连接点，按 poses.json 找出异常姿势。单轴扫描关闭物理，之后再复核组合动作。
- `workbench_edit_inochi` 按摘要另存修订稿。deform 修改要使用原始偏移、参数 UUID、从零开始的 key 和 vertex。若出现翻折，依据报告缩小该处改动或重新布线。
- `workbench_sync_inochi_texture` 默认 `direction="to_inp"` 按配准裁切替换专用 PNG 贴图（用自包含 SVG 时需要 resvg 和原始画布宽度）；`direction="to_project"`（CLI：`dezirobroso sync-from-inp` / `inochi-sync -to-project`，旧别名 `workbench_sync_inp_to_project`）**仅适用于外部第三方 `.inp` 或纯位图工程**——因为 `.inp` 只存烘焙 PNG 位图不含贝塞尔路径，**严禁对原生矢量绘制工程反向灌回位图**。
- **上游矢量优先拆层原则（单一真相源）**：所有拆层与补肉（肘膝腕肩指胶囊切分、后发/刘海分束、百褶裙分片、多组件拆层、遮挡补肉）**必须优先在原始矢量工程侧直接完成**，再单向导出至 `.inp`、`.dzpet` 桌宠、分层绘画展示与动态视频：
  - `dezirobroso vector-split -project DIR (-auto | -batch FILE.json | -layer ID -mode capsule|strips|cutline|polygons|components|underpaint) [-clip-mode auto|mask|clip|boolean] [-commit] [-dry-run]`（MCP：`workbench_compile_rig_part(part_type="vector_split", ...)`），100% 保持原生可编辑矢量 `Marks`/`Shapes`（零 `Mark.Image`）；`.inp` 导出已原生支持 `Layer.Mask` 柔边裁切。
  - `joint-cap -project DIR -part ID -commit` 与 `part-inpaint -project DIR -part ID -commit` 默认 **`-vector-mode auto`**（MCP `vector_mode="auto"`）：检测到源层为矢量层时自动走纯矢量胶囊/纯矢量 `*_underpaint` 写回，不把矢量层栅格化；仅纯位图工程或显式 `-vector-mode raster` 时写回 PNG 位图层。

## 换图差分与平滑过渡

- **差分原画先过静态审计**：同一部件的多手势/多表情差分优先在 Dezirobroso 工程中用 `variant_group` / `variant_name` 管理，绑定前先通过 `dezirobroso variant audit -out DIR PROJECT`（或 MCP 的 `workbench_variant(action="audit")`）（接口贴合、纯底色差、凸包团块实心度 `solidity`、内部结构线 `interior_detail`、轮廓位移 `contour_dist_p90_px` 均达标）。
- **裸臂与布料泡泡袖分治弯曲**：裸臂应保持大臂与小臂平直骨骼，仅在肘部窄区做解剖学折弯并保留 `Multiply` 柔化内侧折痕（避免橡皮管 U 形弯），腕部使用 `SkinDQS` 连续蒙皮或与臂身同半径的同心圆帽衔接手部；透视前伸须仅沿骨轴方向缩短骨长并保持节点 `transform.s.x/y ≈ 1.0`（避免父子 `ArmRoot × Elbow` 累乘缩放导致小臂、手掌与道具变细）；露肩礼服在 `ArmRoot` 平移时须让 `chest-skin` 锁骨区 1.00× 同步随动以消除肩顶阶梯缺口；丝绸/泡泡袖等连续布料不得拆成刚性机械肘关节，主袖与反折内衬（`cuff-reverse`）必须同挂 `ArmRoot` 并以保体积 `PathDeformer` 共享连续曲线形变（同时避免对已大角度弯折的袖身叠加静止空间次级摇摆变形，防止膨胀-收缩泵感）。
- **手持道具动态遮挡、发饰锚点与深度规范**：有袖衣装静止态前发（`long-lock`）应位于前袖之前；若袖身在持麦/举手时需越过垂发，可在同一连续 `PathDeformer` 网格与 `ArmRoot` 下按羽化 Alpha 拆出肩部泡泡袖常驻前发之后（零接缝且垂发不被肩袖切断），仅令小臂袖身借助 Tier-1 可动画 `zSort`（`interpolate_mode: "Nearest"`，如默认 `+30 → 抬手 0`）瞬切至前发之前；持麦手与道具应分层为「反折内衬 → 腕底/掌背（袖内）→ 前袖口 → 完整道具/麦克风（袖前，防袖口切穿麦杆）→ 握持手指（麦前）」真三维夹层；刚性发夹底座（`pin-main`/`pin-sub`）须精准锚定至 `temple`/`crown` 夹持点且不参与物理摆动（仅令下方丝带/流苏随 `Pendulum` 物理摆动）；手臂局部参数对 `ArmRoot` 的肩部平移应控制在 `<= 12px`、肘关节单轴旋转控制在 `<= 135°`。
- **商业级宝石眼与三层瞳孔追踪**：眼睛建议拆分为「眼白蒙版 `sclera` → 宝石渐变虹膜 `iris`（含上睑柔影、底部反光月牙、放射晶丝）→ 独立悬浮深色瞳孔 `eye-pupil` → 独立多点高光 `eye-hi` → 睫毛 `lashes`」五层，全员受 `sclera` 模板遮罩裁切并精确继承 `HeadYaw`/`HeadPitch`/`HeadRoll`；**切记 Inochi2D 模板遮罩按源贴图 Alpha 而非源 `opacity` 裁切，因此眨眼与 `笑眼` 关闭 `iris` 时必须同步将 `eye-pupil` 与 `eye-hi` 的 `opacity` 归零（防闭眼残瞳 `FAIL_EYE_SUBPART_BLINK_LEAK`）**；四个视线参数按真实 ARKit 峰值标定 `inRange`（如 `eyeLookUpLeft: [0.025, 0.44]`、`eyeLookDownLeft: [0.025, 0.72]`、`eyeLookIn/Out: [0.04, 0.80]`），为虹膜/瞳孔/高光配置 `1.00× / 1.18× / 1.24×` 三层 3D 深度视差并联动上睫毛微抬/微垂，同时挂接独立 `SimplePhysics`（`Pendulum` 节点如 `EyeHiPhys`）驱动高光与瞳孔微颤水润感。
- **后发整体柔动与 3D 球面转头/耳朵**：后发内外层应共享主摆动相位（层间相对剪切 `<= 18px`）以消除纸片滑动分层感；`HeadYaw` 须为左右耳配置非对称近大远小透视（远侧耳绕贴颊轴横向压缩 `>= 18%` 并内收至颧骨后方，近耳微展前移）。
- **Inochi2D 透明度与双极参数铁律**：Inochi2D 的 `opacity` 参数绑定为**乘法关系**，差分 `Part` 自身的基础 `opacity` 必须保持 `1.0`（设为 `0.0` 会导致永远不可见），由参数曲线在静止态归零。三态手势（如 `fist <-> default <-> wave`）采用双极参数 `[-1..0..+1]`，避免 `0..1..2` 经过中间态时闪过第三种手势。
- **内置地标对应 RBF 形变桥 + 宽幅不透明叠化**：单靠几帧硬切或通用扇形形变极易产生跳变峰与双手指重影。v0.4.10 已在 `internal/skeleton` 内置薄板样条 / 多二次曲面 / 高斯核 RBF 解算器（`RBFBridges` / `CompileRBF`）及 DQS 柔性关节烘焙（`BakeJoint1D` / `BakeJoint2D`），无需借助外部脚本离线计算即可直接以手腕固定锚点 + 各指尖对应地标构造双向 RBF 形变桥，让 `default` 与目标手势在过渡段轨迹重合；将目标层 `zsort` 置前，采用 Porter-Duff 宽幅不透明叠化（旧层保持 `1.0` 直到目标层覆盖充分后再淡出，全程 `max(alpha_old, alpha_new) ≈ 1.0`），最后用 `dezirobroso transition-audit`（或 MCP 的 `workbench_transition_audit`）实测验收。

## 验收与排查

检查网格、处理异常或验收交付时读[修复方法和回放记录格式](references/inochi-review.md)。用 `workbench_audit_inochi_rig`（或 `dezirobroso rig-audit -sdk -timeline FILE MODEL.inp`）检查 INP（含三角形翻折、物理夹紧卡顿 `FAIL_PHYSICS_CLAMP_PLATEAU`、后发层间剪切 `FAIL_HAIR_LAYER_SHEAR`、发夹式弯肘 `FAIL_HAIRPIN_ELBOW_OVERLAP`、裸臂非均匀缩放扯裂圆肘 `FAIL_BARE_ELBOW_NONUNIFORM_SCALE`、露肩肩帽捏变形与层级反转 `FAIL_UPPER_ARM_SHOULDER_CAP_PINCH` / `FAIL_BARE_UPPER_ARM_IN_FRONT_OF_CHEST`、肩部大幅错位与全身/局部锁骨跟随滞后 `FAIL_SHOULDER_DETACH_SHIFT` / `FAIL_SHOULDER_CLAVICLE_MISMATCH`、臂链累乘缩放变细 `FAIL_LIMB_SCALE_SHRINK`、布料袖硬拆关节/袖口脱节/静止前袖压发 `FAIL_SLEEVE_JOINT_SPLIT` / `FAIL_CUFF_PARENT_MISMATCH` / `FAIL_CUFF_BEHIND_HAND_SWAP` / `FAIL_REST_SLEEVE_OCCLUDES_HAIR`、后发内衬盖过外帘 `FAIL_BACK_HAIR_ZORDER_INVERTED`、发夹物理滑动与转头滞后 `FAIL_HAIRPIN_PHYSICS_SLIDE` / `FAIL_HAIRPIN_YAW_LAG`、道具与承载臂被前发遮挡 `FAIL_PROP_OCCLUDED_BY_HAIR` / `FAIL_LIMB_OCCLUDED_BY_HAIR` 以及转头耳朵无透视压缩 `FAIL_EAR_YAW_NO_FORESHORTEN`）；有换图/手势差分过渡时用 `workbench_transition_audit`（或 `dezirobroso transition-audit -timeline FILE -width 1024 -height 1536 -zoom 1.0 -crop x,y,w,h -out DIR MODEL.inp`）审计帧间跳变峰 `pop_ratio`、双影边缘膨胀 `peak_edge_inflation`、最小透明度 `min_alpha_ratio` 并肉眼复核 8 帧 `transition-strip.png`。有回放记录时用 `workbench_check_inochi_capture` 核对文件与跳帧。

- 固定输入、取景和分辨率，从实际播放器获取透明帧。用同一段动作对照旧版和新版。检查静止、左右转头、眨眼、说话、衣物运动和回正，覆盖中间帧与组合动作。
- 原尺寸对照眼唇边缘，叠加转头、半闭眼与闭眼检查虹膜和睫毛残线。站姿还要用全身镜头核对领口、胸衣、腿脚和裙摆，关闭独立风力后检查急停回摆与腰部连接。
- 按播放顺序把透明帧传给 `workbench_review_motion`。用 `regions` 指定接缝，用 `attachments` 跟踪连接两侧。复看间歇性告警和低置信匹配，报告实际使用的播放器、输入、测试范围、跳过项和待确认的观感。
