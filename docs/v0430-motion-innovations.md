# Dezirobroso v0.4.30 纯 Go 2D 动作、动态投影与 Live2D 创新引擎

`v0.4.30` 在保持 **100% 纯 Go（`CGO_ENABLED=0`）、零新增外部依赖** 与 **官方 Inochi2D v0.8.7（`stock-inochi-0.8`）完全向后兼容** 的前提下，新增六个独立纯 Go 引擎包并完整接入 `internal/pilot`、`internal/inochi` 实时运行时、CLI（`cmd/dezirobroso`）与原生 MCP 服务（`internal/mcpserver`，工具总数由 `51` 扩充至 `57`），同时引入多装扮/多外观命名绑定预设（`rig_presets`）。

`dezirobroso capabilities` 与 MCP `workbench_capabilities` 现同时声明以下新能力标志：
`motion_fx`、`head_turn_25d`、`cast_shadows`、`prosody_choreograph`、`motion_retarget`、`collision_2d` 及 `multi_rig_presets`。

---

## 1. 2D 动画十二原则次级动力学与拖影引擎（`internal/motionfx` + `inochi.MotionFXRuntime`）

将经典二阶弹簧阻尼动力学（t3ssel8r 方程 $y + k_1\dot{y} + k_2\ddot{y} = x + k_3\dot{x}$）、层级跟随/错拍重叠、保面积挤压拉伸与速度驱动涂抹帧引入纯 Go 离线烘焙与 `.dzpet` / `DZI5` 实时运行时。

- **核心包与导出 API**：
  - `internal/motionfx/dynamics.go`：`DynamicsParams`（`F` 自然频率、`Zeta` 阻尼比、`R` 初始响应，其中 `R < 0` 自动产生 **Anticipation 预备反动**，`Zeta < 1` 产生弹性过冲，极点匹配稳定钳位支持 `15–240 fps` 任意步长不发散）、内置预设 `PresetSnappy` / `PresetBouncy` / `PresetHeavy` / `PresetAnticipated` / `PresetHairSoft`、`Spring1D` / `Spring2D` 与离线轨道滤波 `FilterTrack`。
  - `internal/motionfx/overlap.go`：`ChainNode`、`OverlapOptions`、`ApplyHierarchicalOverlap`（Kahn 拓扑排序骨骼/分组树，逐层传播相位延迟 `DelaySecPerDepth`、幅度增益 `GainPerDepth` 与二阶弹簧滤波，覆盖 `torso → neck → head → bangs → ponytail` 等级联跟随）。
  - `internal/motionfx/smear.go`：`ComputeSquashStretch`（沿速度切线拉伸 $s$、法线压缩 $1/s$，严格满足 $\det(M) = 1.0$ 面积守恒，默认上限 `MaxStretch=1.35`）、`ApplySmearToMesh`（高速运动保留前沿剪影、平滑向 $-\hat{v}$ 拉出有界拖尾并返回 0–4 个重影偏移 `EchoOffsets`）。
  - `internal/pilot/v0430_motion.go`：`ApplyMotionFXToRig(rig, opts)` 对 `InochiRig.Animations` 轨道执行二阶动力学滤波与可选层级重叠。
  - `internal/inochi/motion_runtime.go`：`MotionFXRuntime`（`NewMotionFXRuntime`、`SetDynamics` / `SetDefaultDynamics`、`EnableProsody` / `IngestAudio`、`StepParams`、`ApplySmear`、`Reset`），为 `.dzpet` / `DZI5` 实时管线提供逐帧弹簧滤波、声学韵律融合与速度拖影 `VertexOverride`。
- **CLI**：
  ```powershell
  dezirobroso motion-fx -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] `
    [-preset snappy|bouncy|heavy|anticipated|hair_soft] [-f F] [-zeta F] [-r F] `
    [-delay F] [-gain F] [-fps F] [-anims a,b] [-out-rig FILE.json] [-apply]
  ```
- **MCP**：
  - `workbench_apply_motion_fx`（必填：`project`；可选：`revision`、`rig`、`preset` 默认 `hair_soft`、`f`、`zeta`、`r`、`overlap_delay_sec`、`overlap_gain`、`fps`、`animations`、`out_rig`、`commit` 默认 `true`）。

---

## 2. 2.5D 伪三维多角度转头/转身耦合网格合成器（`internal/headturn`）

基于 2.5D 曲面深度模型与三维欧拉旋转 + 弱透视投影，一键合成 `3×3` 或 `5×5` 精确耦合对角线（左上/右上/左下/右下）的 `Head::Yaw × Head::Pitch` 二维形变网格及 `zSort` 遮挡翻转轨道，从构造上满足远侧耳/颊自然透视缩短（解决 `FAIL_EAR_YAW_NO_FORESHORTEN`）。

- **核心包与导出 API**：
  - `internal/headturn/surface.go`：`SurfaceKind`（`ellipsoid` / `cylinder` / `plane`）、`DepthSpec`、`DefaultDepthForRole(role)`（覆盖 `nose`、`mouth`、`eye_L/R`、`iris_L/R`、`brow_L/R`、`lash_L/R`、`blush`、`face`、`hair_front`、`hair_side_L/R`、`ear_L/R`、`hair_back`、`neck`、`torso`、`accessory`）与 `SurfaceZ`。
  - `internal/headturn/project.go`：`PartMesh`、`ReferencePose`（支持画师手绘侧面/四分之三参考地标经 2D 高斯 RBF 平滑混合）、`TurnOptions`、`TurnGridResult`（`YawKeys`、`PitchKeys`、逐部件耦合 2D 形变网格、`RollDeforms`、`ZSortTracks` 遮挡翻转与 `ForeshortenReport`）、`SynthesizeGrid`。
  - `internal/pilot/v0430_motion.go`：`SynthesizeHeadTurnRig(ctx, rev, rig, opts)` 自动按静止可见部件与 `autorig.ClassifyLayer` 语义角色生成并合并 2D `Head::YawPitch` 形变与 1D `Head::Yaw` `zSort` 轨道，CLI/MCP 自动调用 `BindInochiRig` 刷新 `rest_v1`。
- **CLI**：
  ```powershell
  dezirobroso head-turn -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] `
    [-max-yaw 35] [-max-pitch 25] [-max-roll 15] [-cols 3] [-rows 3] `
    [-include-roll] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]
  ```
- **MCP**：
  - `workbench_synthesize_head_turn`（必填：`project`；可选：`revision`、`rig`、`max_yaw_deg`、`max_pitch_deg`、`max_roll_deg`、`perspective_dist`、`grid_cols`、`grid_rows`、`include_roll`、`param_name_2d` 默认 `Head::YawPitch`、`zsort_param_name` 默认 `Head::Yaw`、`role_overrides`、`reference_poses`、`out_rig`、`commit` 默认 `true`）。

---

## 3. 动态投影与自阴影编译器（`internal/castshadow`）

100% 兼容官方 Inochi2D v0.8.7（零自定义着色器）：使用原生 `BlendMode: "Multiply"` + 原生 `"Mask"` 严格裁剪到受影部件 Alpha，并以暖桃粉/玫瑰色动漫阴影色（默认 `#C88A94`，绝非冷灰/死黑）避免肤色发灰发脏，同时绑定 `Light::X` / `Light::Y` 实现随光照移动的动态投影。

- **核心包与导出 API**：
  - `internal/castshadow/rules.go`：`CastRule`（`Name`、`CasterID`、`ReceiverID`、`ShadowColor` 默认 `#C88A94`、`Opacity` 默认 `0.42`、`OffsetX`/`OffsetY`、`BlurRadiusPx` 默认 `4`、`LightShiftPx` 默认 `12`、`InheritDeforms` 默认 `true`）、`DefaultCastRule`、`ShadowOffset` 与确定性角色自动发现 `DefaultAnimeCastRules(partRoles)`（自动配对 `hair_front → face/head`、`hair_side_L/R → face/head`、`face/head → neck`、`neck/head → torso`）。
  - `internal/castshadow/shadow.go`：`ShadowArtifact`（`Image`、`PNG`、`PadLeft`/`PadTop`、`BlendMode: "Multiply"`、`MaskTargetID`、`ZSortOffset: -0.05`）、`BlurPadPx`（`ceil(2.5 * BlurRadiusPx)` 防边缘裁切）、精确可分离 1D 高斯模糊 `BlurAlphaGaussian`、`SynthesizeShadow` 与纯 Go Multiply+Mask 合成预览 `CompositeShadowPreview`。
  - `internal/pilot/`：`InochiRig` 新增可选 `auto_cast_shadows`（`AutoCastShadows bool`）与 `cast_shadows`（`[]InochiCastShadowRule`），导出 `.inp` 时由 `CompileCastShadowsIntoINP` 自动生成受 `Mask` 裁剪、继承投射者变换/形变并响应 `Light::X`/`Light::Y` 的原生 `Multiply` 阴影部件（产物通过 `inoverify.VerifyINPBytes`，`runtime_profile == "stock-inochi-0.8"`）；`PreviewCastShadows` 输出预览图。
- **CLI**：
  ```powershell
  dezirobroso cast-shadow -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] `
    [-auto=true] [-blur 4] [-opacity 0.42] [-light-x 0 -light-y 0] `
    [-preview shadow-preview.png] [-out-rig FILE.json] [-apply]
  ```
- **MCP**：
  - `workbench_compile_cast_shadows`（必填：`project`；可选：`revision`、`rig`、`auto` 默认 `true`、`rules`、`blur_radius_px`、`opacity`、`light_x`、`light_y`、`preview` 默认 `true`、`out_rig`、`commit` 默认 `true`）。

---

## 4. 声学韵律到全脸表演编排器（`internal/prosody`）

零 ML 权重纯 Go DSP：从语音或音乐 WAV 自动提取基频（YIN F0）、音量包络、频谱质心、重音峰值、呼吸停顿与音乐节拍（60–180 BPM），离线编排为完整多通道 `.inp` `"animations"` 表演轨道，并支持 `.dzpet` 实时流式驱动。

- **核心包与导出 API**：
  - `internal/prosody/analyze.go`：`ReadWAV` / `ReadWAVFile`（支持 PCM 8/16/24/32-bit 与 IEEE float32 多声道自动混单）、`WriteWAV16`、精确 YIN 基频追踪 `EstimatePitchYIN`（CMND + 0.15 阈值 + 抛物线插值）以及 `AnalyzePCM`（纯 Go 基-2 FFT 频谱质心/起始通量、说话人中位基频相对半音、重音峰、停顿检测与自相关 BPM/节拍相位提取）。
  - `internal/prosody/choreograph.go`：`Choreograph(track, opts)` 按 `mode=auto|speech|music` 生成 13 条平滑非机械参数轨道（`Mouth::Open`、`Mouth::Form`、`Brow::YL/YR`、`Head::Pitch/Yaw/Roll`、`Eye::BlinkL/R`、`Eye::GazeX/Y`、`Body::Breath`、`Gesture::Emphasis`：升调挑眉、重音微点头与抑制眨眼、停顿自然深呼吸/眨眼/微扫视、音乐 BPM 摇摆）；另提供实时流式 `NewStreamChoreographer(opts)` 与 `(*StreamChoreographer).Step(samples, sampleRate)`（直接接入 `inochi.MotionFXRuntime`）。
  - `internal/pilot/v0430_motion.go`：`ChoreographWAVIntoRig(wavPath, rig, animName, opts)` 将 WAV 直接编排为通过校验的 `.inp` 动画轨道。
- **CLI**：
  ```powershell
  dezirobroso prosody -wav voice.wav -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] `
    [-anim speech_take] [-mode auto|speech|music] [-fps 30] [-expressiveness 1.0] `
    [-seed 1] [-out-rig FILE.json] [-apply]
  ```
- **MCP**：
  - `workbench_choreograph_prosody`（必填：`project`、`wav`；可选：`revision`、`rig`、`animation_name`、`mode` 默认 `auto`、`fps` 默认 `30`、`expressiveness` 默认 `1.0`、`seed` 默认 `1`、`out_rig`、`commit` 默认 `true`）。

---

## 5. 跨角色 2D 动作重定向与语义手势语法（`internal/retarget`）

用与体型比例无关的标准化语义 `MotionIR` 描述动作，使同一套手势与走跳动作可从二头身 Q 版角色无缝迁移至七头身二次元角色，自动完成肢长缩放、IK 伸直奇点防跳变与落脚锁地（Foot Lock）。

- **核心包与导出 API**：
  - `internal/retarget/ir.go`：20 个标准 `BoneRole`、`MotionClipIR`（相对静止姿态的 `BoneTrackIR`、按 `TorsoHeight`/`ArmLength`/`LegLength` 归一化的 `IKTrackIR`、`FootLockInterval` 落脚锁定区间与 `ParamTracks` 表情轨道）及多语种（EN/简繁中文/日文/Live2D/Spine/Mixamo）骨骼分类器 `ClassifyBoneRole`。
  - `internal/retarget/retarget.go`：`AnalyzeSkeleton`（自动量测目标骨架 `TorsoHeight`、`ArmLengthL/R`、`LegLengthL/R`、`GroundY` 与 Y-up/Y-down 坐标系）与 `RetargetClip`（按目标比例缩放根位移与 IK 目标、严格钳制 IK 目标 `<= 0.98 * (L1 + L2)` 防奇点弹跳、锁定期间自动修正根部 Y 与腿部 IK 保持脚底稳贴 `GroundY`）。
  - `internal/retarget/library.go`：`BuiltinPresets`、`PresetByName`、`PresetNames`，内置 8 套通用动作预设：`idle_breath`、`wave_hello`、`heart_hands`、`happy_jump`、`shy_fidget`、`nod_agree`、`startled`、`walk_cycle`。
  - `internal/pilot/v0430_motion.go`：`RetargetPresetIntoRig(rev, rig, presetName, customIR, opts)` 将预设或自定义 `MotionClipIR` 重定向写入 `rig.Skeleton.Clips`，并经 `skeleton.BakeClipToFKAngles` 与匹配表情轨烘焙为标准 `.inp` `"animations"`。
- **CLI**：
  ```powershell
  # 列出全部 8 个内置语义动作预设
  dezirobroso retarget -list-presets

  # 将内置预设或自定义 MotionIR 重定向到目标工程骨骼并烘焙动画
  dezirobroso retarget -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] `
    (-preset wave_hello | -ir custom.ir.json) [-out-rig FILE.json] [-apply]
  ```
- **MCP**：
  - `workbench_retarget_motion`（可选：`project`、`list_presets` 默认 `false`、`revision`、`rig`、`preset`、`ir`、`ir_path`、`sample_fps` 默认 `30`、`enforce_foot_locks` 默认 `true`、`out_rig`、`commit` 默认 `true`）。

---

## 6. 2D 头发/衣袖防穿模碰撞场与 XPBD 链解算器（`internal/collision2d` + `inochi.HairCollisionPlayer`）

从角色部件包围盒自动生成头/颈/双肩/躯干胶囊与圆碰撞场：在静态 `.inp` 导出阶段审计并钳制 `SimplePhysics` 摆锤安全摆角，避免发丝或袖口穿插肩颈；在实时 `.dzpet` / `DZI5` 阶段通过带库仑摩擦的 XPBD 链解算让长发自然滑绕肩部。

- **核心包与导出 API**：
  - `internal/collision2d/collider.go`：`ColliderKind`（`capsule` / `circle`）、`Collider.SignedDistance`、`Field.ResolvePoint`、`Field.MaxPenetration` 与 `AutoBodyColliders(partBounds, partRoles)`。
  - `internal/collision2d/solver.go`：`ChainConfig`、`ChainSolver`（`NewChainSolver`、`Step`、`Points`、`Reset`：XPBD 拉伸/弯曲约束 + 多子步迭代碰撞投影与切向库仑摩擦，实现 `< 1e-3 px` 零穿模滑绕）。
  - `internal/collision2d/audit.go`：`SwingSpec`、`SwingAuditResult`（`SafeMaxAngleDeg`、`SafePosAngleDeg`、`SafeNegAngleDeg`、`MaxPenetrationPx`、`CollidingIDs`、`Clipped`）与 `AuditAndClampSwing`。
  - `internal/pilot/v0430_motion.go`：`AuditAndClampCollisions(ctx, rev, rig, opts)` 自动扫描工程 `Pendulums` 并按需缩减 `OutputScale` / 增益至零穿模安全摆幅。
  - `internal/inochi/motion_runtime.go`：`HairCollisionPlayer`（`NewHairCollisionPlayer`、`Step`、`TransformFieldWithPose`）与 `ComposeVertexOverrides(layers...)`（按 `PartUUID` 无别名确定性叠加 `SkeletonPlayer` + `HairCollisionPlayer` + `MotionFXRuntime` 拖影顶点覆写，直供 `DZI5` `Renderer.RenderWithDeforms`）。
- **CLI**：
  ```powershell
  dezirobroso collision-check -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] `
    [-clamp] [-radius 4.0] [-swing-deg 45.0] [-roles LAYER=ROLE,...] `
    [-out-rig FILE.json] [-apply]
  ```
- **MCP**：
  - `workbench_audit_collisions`（必填：`project`；可选：`revision`、`rig`、`clamp` 默认 `false`、`particle_radius_px` 默认 `4.0`、`default_swing_deg` 默认 `45.0`、`role_overrides`、`out_rig`、`commit` 未指定时默认跟随 `clamp`）。

---

## 7. 多装扮 / 多外观命名绑定预设（`rig_presets`）

`v0.4.30` 同时纳入多装扮/多外观命名绑定预设支持（能力标志 `multi_rig_presets: true`），允许同一工程在默认 `inochi_rig` 之外保存多套命名覆盖绑定（例如不同服装、发饰或视角构型），无需拆分成多个工程文件：

- **工作区编辑操作**：`set_rig_preset`（写入或更新命名预设）与 `remove_rig_preset`（删除命名预设），均沿用 `plan` / `preview` / `commit` / `restore` 事务版本历史。
- **CLI 导出**：`dezirobroso export -format inp|zip|dzpet|spine|godot -rig-preset NAME -out OUT PROJECT` 按命名预设导出对应外观的模型。
- **MCP 支持**：`workbench_export_drawing` 与 `workbench_export_inochi` 均支持可选参数 `rig_preset`。
