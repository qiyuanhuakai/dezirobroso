---
name: dezirobroso-pet
description: 用 Dezirobroso 制作桌宠（.dzpet）并调校它的动作与自主行为，以及用项目自带渲染进程录制桌宠演示视频。覆盖动作触发器、绑定与形变经验、宿主行为、演示脚本和验收。
---

# 桌宠与演示视频（v0.4.65）

桌宠是带动作控制器的 `.dzpet`：内含 Inochi2D 模型、参数映射、动作、组合修正与可选 2D 骨骼清单（`Controls.Skeleton`），由 `dezirobroso-pet` 宿主实时驱动。动作、骨骼和自主行为都在 `examples/*/plan.json` 的 `inochi_rig` 里声明，改完用 CLI 重建模型，不需要改宿主。演示视频用同一个渲染进程加一个脚本程序生成，不要另找渲染器。

## 流程

1. **读现状**：`dezirobroso inochi-info MODEL.dzpet` 看参数和动作，`inspect -scope motion` 看绑定。已有模型先跑一遍 `-selftest` 和 `rig-audit`。
2. **改动作或绑定**：如需细化关节、头发或裙摆分层，先在原始矢量工程侧运行 `dezirobroso vector-split -project PROJECT -auto -commit`（保持 100% 可编辑矢量，`.inp`/`.dzpet` 导出原生支持 `Layer.Mask`；不要把 `.inp` 位图反向灌回矢量工程），再编辑 `plan.json`（多套装工程可用 `rig_presets` / `set_rig_preset`），`dezirobroso init -plan plan.json PROJECT` 后可按需叠加 `motion-fx` / `retarget` / `prosody` / `cast-shadow` / `collision-check -clamp`，再 `export -format dzpet [-rig-preset NAME]` 和 `export -format inp -allow-controller-loss [-rig-preset NAME]`，最后 `rig-audit`。
3. **看效果**：写一个小程序用 `pet.NewMixer` + `inochi.Start` 渲染若干帧，逐帧看图；不要只看参数值。
4. **量化检查**：支撑脚是否打滑、鞋腿是否分离，用拾取接口测量，不要凭感觉。
5. **打包**：`./packaging/build-pets.ps1 -Destination out/NEW -RuntimeDir <已有运行时目录>`，它会重跑自检、几何审计和反应回放。

## 动作模型

`internal/petmotion` 的触发器分两类。循环类：`idle`、`rest`、`hold`（被拎起）、`walk`（自主走动）、`climb`（沿屏幕边缘攀爬），首尾键值必须相同；`climb` 和 `walk` 一样可以带 `direction`。一次性类：`tap`、`drop`、`stroke`、`wake`、`blink`，各有独立时钟，`fade` 是两端各自的淡入淡出秒数。`tap` 和 `stroke` 可以带 `hit_parts` 做部件专属反应，`stroke` 的部件就是抚摸的部位。

`walk` 动作可以带三个额外字段：`direction`（1 向右、-1 向左、0 两者）、`float`（悬浮时使用的动作）、`stride`（每个循环前进的距离，占身高的比例）和 `travel`（各相位已走完的比例，从 `[0,0]` 到 `[1,1]`）。没有 `travel` 就是匀速。轨道可以带 `linear` 关闭缓动。

混合器（`internal/pet`）的分工：`Drive` 接收指针位置、速度、休息和拎起状态；`Grab`/`Fall` 进入悬挂姿势，`Land` 播落地，`Let` 结束悬挂但不播落地；`Walk`/`WalkPhase` 驱动走动循环，后者由宿主给相位；`ClimbPhase`/`ClimbPeriod`/`CanClimb` 驱动攀爬循环（模型没有攀爬动作时回退到走路），攀爬时朝向所在的那条边；`Rub` 累积指针移动距离触发抚摸；`Blink` 播放闪现特效。`Wander`（`internal/pet/wander.go`）负责下落、落地、走动、掉头和闪现，`Swing` 负责拎起时整帧绕抓取点摆动。

## 绑定经验

这些是反复试出来的，改绑定前先读一遍。

- **正面构图的角色横着移动，要用侧向并步**（前导脚迈出、后随脚收回），不是面朝行进方向的行走。行走节奏会让腿在画面里前后扫，和身体朝向矛盾。
- **腿的侧向摆动用剪切形变，不要整条腿绕髋部转**。绕髋部转会让鞋跟着倾斜，支撑脚是歪着踩在地上的。剪切是脚和鞋平移、髋部不动，只有腿倾斜，鞋底始终是平的。
- **形变权重要在鞋口处饱和，不能按裁切矩形底部归一化**。腿实际在鞋口处结束，按裁切底部算会让腿的可见末端移动量比鞋少，出现鞋腿分离。左右腿的鞋口高度不同，要分别取。
- **膝盖用绕膝关节的转动**：膝关节以下的网格顶点绕膝盖刚性旋转，膝盖处留一小段过渡；鞋先绕自己的前掌支点转同样的角度，再平移到小腿末端的新位置。
- **`stride` 必须和形变幅度一致**：支撑期脚相对身体移动的距离要等于身体在这段时间前进的距离。改摆腿幅度时两者一起改，幅度用拾取实测。
- **手背和掌心换图**（`Relax` 经过 0.48 附近）时，手指在换图前后保持并拢（`Wave` 为 0），掌心出现后手指才张开。不要为了"让手先收窄"在 `Relax` 上加慢速平台，那会让手臂卡顿，反而把换图衬托得更明显。
- **走动时抬起的脚不能翻折过去**。膝盖通道在峰值处把小腿转了近半圈，抬起的脚会横到另一条腿前面；走动动作里把膝盖峰值压到 0.3 左右，脚只是离地、保持平。支撑期膝盖本来就是 0，所以这样改不影响脚不打滑。
- **静置呼吸要看得见**。`Breath` 的通道幅度太小（胸腔缩放只有 0.7%）时几乎看不出呼吸；把胸腔缩放和挂饰摆动放大，曲线用"吸气快、呼气慢、中间停一下"，不要用正弦。
- **菜单项必须带显式命令 ID**。宿主用位置生成菜单时，插入一项会让后面所有项的命令错位。

## 转身编译（`turnaround-compile`）踩过的坑

正面计划 + 侧面计划编译成一个带正面、左右侧视的模型（`packaging/build-turnaround-pet.ps1`）。这些是实际踩出来的：

- **视图分组必须是普通 `Node`，不能是 `Composite`**。Inochi2D 的拾取把 Composite 当成一个整体，点了哪里都返回分组，部件专属的 `tap`/`stroke` 反应全部失效（只有通用点击）。判断方法：写个小程序 `renderer.Pick` 几个点，看返回的是部件还是分组。
- **侧面蒙皮要有自己的骨骼**。转移过来的蒙皮引用的是正面骨骼，枢轴在正面肢体的位置，侧面肢体绕着一个不存在的关节摆动，膝盖一弯网格就折叠（`rig-audit` 会报倒转三角形）。编译时按「拥有该关节的正面部件 → 对应侧面部件」的包围盒重新定位，生成 `<骨骼>~side`；带蒙皮的侧面部件同时沿用正面对应部件的网格密度。
- **侧面腿的画稿不能按颜色切**。按「框内颜色最接近的部件」切出来的腿会把裙摆和风衣一起带走，腿一摆，原地就露出一个洞。腿要用「从大腿、袜子、鞋上的种子出发、被描线挡住的填充」来切，再把描线本身并回腿里（否则会留下一圈不动的幽灵描线），并在裙摆下面往上补一截大腿色，腿摆动时才不会在裙摆下开口；被另一条腿挡住的部分只补一圈边缘，铺满会变成一块板。鞋并进腿的部件：两个会动的部件之间的接缝一转就露出后面的画稿。
- **侧面可以自带骨骼**。侧面计划写了 `inochi_rig.skeleton` 时，编译器用它的骨骼和蒙皮（骨骼名加 `~side`），不再用从正面转移过来的那一套，髋和膝的枢轴因此落在侧面画稿自己的位置上。
- **停靠默认值不能进最终模型**。编译器只收静止姿态里可见的部件，所以要把替换件参数停在「所有替换件同时可见」的值（例如眨眼停在 0.94 而不是 0.5），打包时再把作者默认值写回，否则宠物静止时会停在半闭眼、半张嘴。
- **没有对应件的部件也要交接通道**。在另一视图里没有配对的部件拿不到 `Turnaround::Yaw` 通道，会在所有视角都可见，变成画面里的碎片。
- **发布只发一个包**。转身模型已经包含正面视图，`build-pets.ps1` 直接把它写成 `<name>.dzpet`，不再单独导出正面；编译模型自己写导出回执，打包自检校验的就是发出去的那个包。

## 宿主行为

Windows 宿主（`cmd/dezirobroso-pet/main_windows.go`）：拖动超过 4 像素才算拎起，轻点不会闪现拎起或落地动作；拎起期间把分层窗口扩大到角色的两倍留出透明边距，站稳后缩回；点击命中测试在窗口有边距时先按摆角换算回模型坐标；闪现时清空两帧再出现。滚轮和菜单的缩放按当前高度的比例给目标尺寸，每帧向目标靠近三分之一，所以是连续缩放而不是一级一级跳；双击切换休息与唤醒（第二次按下不再触发轻点反应），中键打招呼，菜单里可以重置大小。宿主用 `SetWinEventHook` 监听窗口出现、消失和移动，只在有变化时重新枚举窗口，另外每两秒兜底扫一次；窗口的顶边交给 `Wander` 当落脚点：桌宠会被拖到窗口上、落在标题栏上、沿着走、走出边缘掉下去，窗口上移会把它一起抬起来，窗口关掉它就掉下去；盖住整个工作区的窗口不算落脚点。把桌宠拖进窗口里松手，它会躲到那扇窗口后面，从最近的边探头：底边只露一个头（模型里的 `Peek` 参数把身体整层隐藏），左右侧边露出大半个身子；抓它或双击就出来。Linux 宿主只有姿势，没有摆动和自主移动。自主移动的两个开关（走动、下落）按模型文件记住。

## 混合骨骼、直播控制器、2.5D 自动法线、双后端与 `DZI6` 实时次级运动/后效运行时

- **`.dzpet` 骨骼清单与 `DZI6` 多阶段混合运行时**：`.dzpet` 的 `manifest.json` 新增可选 `Controls.Skeleton`（`petpack.OpenWithControls` 读取）。运行时通过 `internal/inochi.SkeletonPlayer` 与向后兼容的 `DZI6` 协议（`FLAG_DEFORM_OVERRIDES = 16`、`FLAG_NODE_OVERRIDES = 32` 动态节点/`zSort` 覆写且帧末还原零泄漏、`FLAG_POST_FX = 64` 零着色器冲突后效，`Renderer.RenderWithDZI6`）按多阶段实时驱动：① 静止空间参数形变（表情/微调）→ ② `internal/skeleton` 骨骼 FK / 2-Bone & FABRIK IK + 保体积 DQS/LBS 蒙皮 + `PathDeformer`/RBF/`Weld` 输出部件顶点覆写 → ③ 通过 `ClothAnchorTargets` 驱动 XPBD 布料，或叠加 v0.4.30 实时次级运动/防穿模解算与 `DZI6` 光效，不修改上游 Inochi2D SDK 源码。
- **零冲突光照协同（`LightState` 总线）**：通过 `inochi.SyncLightState(lightDir, lightRGB, rimStrength)` 统一对齐 `DisplayLightController`（`tint`/`screenTint` 整体环境染色）、`castshadow`（`Multiply` + `Mask` 刘海/头/颈动态投影）与 `DZI6` `PostFXConfig`（仅外轮廓非压暗边缘光、高阈值辉光 `>= 0.92`、默认关闭的可选预乘 FXAA），确保多套光效协同不冲突。
- **v0.4.30 可组合实时运行时（`internal/inochi/motion_runtime.go`）**：
  - **`inochi.MotionFXRuntime`**：封装按参数独立的二阶弹簧滤波器（`SetDynamics(param, params)` / `SetDefaultDynamics(params)`，支持 `R < 0` 预备动作与 `Zeta < 1` 回弹，15–240 fps 稳定）、实时声学韵律流式编舞（`EnableProsody(opts)` / `IngestAudio(samples, sampleRate)` 驱动口型/挑眉/点头/视线/呼吸并通过 `StepParams(dt, targets)` 混合滤波输出至 `Frame.Pose`），以及按部件速度触发的 2D 残影拖尾覆盖（`ApplySmear(partUUID, restVerts, prevVerts, curVerts, opts)` 返回 `VertexOverride` 与幽灵残影偏移）与 `Reset()`。
  - **`inochi.HairCollisionPlayer`**：持有 `collision2d.Field`（支持 `TransformFieldWithPose(base, bindPose, curPose)` 随 `SkeletonPlayer` 骨骼实时更新肩/头/躯干胶囊碰撞体）及多条命名 XPBD 发束/丝带链（`NewHairCollisionPlayer(m, field, chains)` 自动计算平滑段蒙皮权重），每帧通过 `Step(dt, rootTargets, updatedColliders)` 执行带库仑摩擦的防穿模绕行解算并直接输出部件局部 `[]VertexOverride`。
  - **`inochi.ComposeVertexOverrides(layers ...[]VertexOverride)`**：按 `PartUUID` 确定性合并 `SkeletonPlayer` + `HairCollisionPlayer` + `MotionFXRuntime.ApplySmear` 多层顶点覆盖（逐顶点叠加并校验顶点数一致），一步送入 `Renderer.RenderWithDeforms` / `RenderWithDZI6`。
- **v0.4.30–v0.4.45 离线制作与体检**：可用 `dezirobroso retarget -preset wave_hello|happy_jump|walk_cycle|...`（MCP `workbench_retarget_motion`）直接把 8 套规范化动作重定向到任意头身比桌宠骨骼，`prosody`（`workbench_choreograph_prosody`）从语音/音乐 WAV 生成表演轨道，`motion-fx`（`workbench_apply_motion_fx`）润色动作曲线，`collision-check -clamp`（`workbench_audit_collisions`）钳制摆件防穿模，`adaptive-remesh`（`workbench_adaptive_remesh` / `workbench_mesh_tool`）按应变热点重构网格，`rig-doctor`（`workbench_rig_doctor`）一键扫查自愈，以及 `render-postfx`（`workbench_render_dzi6_postfx`）预览 `DZI6` 边缘光/辉光与动态 `zSort` 翻转。头发、丝带与裙摆等次级物理件推荐按 `ribbon-mesh`（`workbench_generate_ribbon_mesh`）→ `physics-preset`（`workbench_apply_physics_preset`）→ `fold-shading`（`workbench_compile_fold_shading` / `workbench_compile_shading`）→ `wind-tunnel`（`workbench_run_wind_tunnel` / `workbench_test_motion`）→ `rig-doctor` 流程完成网格、材质级联与脉冲验证后再导出 `.dzpet`/`.inp`。商业 S+ 升级可按 `tier-audit` → `joint-cap` → `hand-rig` → `vbridger-mouth` → `jelly-eye` → `outfit-packer`（支持 `-merge-inps` / `-compact-atlas`）→ `ribbon-mesh` / `physics-preset` / `fold-shading` / `wind-tunnel` → `rig-doctor` → 导出 `.inp`/`.dzpet` 执行；v0.4.45 新增 **40 项整合 MCP 工具**（`--profile all`: 40 / `--profile live2d`: 37 / `--profile pixel`: 10；旧名由 `legacyHandlers` 兼容，桌宠整合入口为 `workbench_pet_package`）、`auto-rig -tier standard|s|s_plus`、`split-parity`、`combo-stress`、`rig-mirror`（`workbench_rig_mirror`）、`corner-synth`（`workbench_corner_synth`）、`part-inpaint`（`workbench_part_inpaint`）以及 `rig-audit -parity-before/-combo-stress` 与 12 项 `rigreview` 结构规则（`workbench_audit_rig`）。
- **纯 Go 直播控制器模块（`internal/pet/`）**：均支持独立解算参数并通过 `ApplyPose(inochi.Pose)` 叠加驱动：
  - **`MotionSyncProcessor`（`motionsync.go`）**：Hann 窗 Goertzel 共振峰频带 + RMS/ZCR 擦音抑制的音频口型同步，驱动 `MouthOpen`、`MouthForm` 与元音 `VowelA/I/U/E/O`。
  - **`DisplayLightController`（`display_light.go`）**：采样屏幕色彩或色温，经 EMA 平滑与亮度/饱和度限幅输出 Multiply（`tint.r/g/b`）与 Screen（`screenTint.r/g/b`）环境补光参数；搭配 `export -format dzpet|inp -auto-normal [-normal-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome]` 生成的无接缝面部安全 2.5D 法线贴图，或 `dezirobroso normal-map -project PROJECT -relight [-light-mode anime|rim_only|physical] [-face-mode flat|sdf_shadow|rim_only|dome] [-variant GROUP=NAME,...] -out relight.png`（MCP `workbench_generate_normal_map`），可在自动过滤隐藏/差分/默认 `opacity=0` 替换件（如闭眼/挥手换图）的前提下获得二次元保色受光与轮廓光预览。
  - **`VBridgerMixer`（`vbridger.go`）**：支持 52 项 ARKit FACS 混合形状及 JSON / OSC（`#bundle`、`/VMC/Ext/Blend/Val`、`/VBridger/Blend`、`/ARKit/<name>`）解码与非对称交叉口颊眉眼映射。
  - **`MediaPipeController`（`mediapipe_osc.go`）**：解析面部混合形状、左右手 21 关键点与 5 类手势（`open_palm`/`peace`/`fist`/`thumbs_up`/`point`）及 2D IK 目标（`IKHandL`/`IKHandR`/`IKLookAt`），支持平滑目标锁定（`PinTarget`/`PinCurrent`/`SetPinWeight`/`UnpinTarget`）。
- **双后端自动路由**：`internal/inochi` 按模型特性自动选择 `dezirobroso-inochi`（默认 `stock-inochi-0.8`）或按需独立 sidecar `dezirobroso-nijilive`（`nijilive-ext`，需通过 `workbench_capabilities` 的 `nijilive_renderer_available` 确认已安装；缺失时显式报错 `ErrNijiliveNotInstalled`，不静默降级）。

## 演示视频

用项目自己的渲染进程写一个脚本程序（参考 `out/pet-showcase/showcase.go`），不要另找渲染器。

- 虚拟桌面和虚拟鼠标由程序绘制；点击用 `renderer.Pick` 确认命中部件，再调用 `mixer.Tap`。
- **按下要发生在鼠标到位之后**，否则抓取点会算成一个大偏移，角色被拖到离鼠标很远的地方。
- **点击和抚摸期间让角色站着不动**（`wander.Interrupt` + `mixer.Halt`），否则指针跟着角色移动，超过 4 像素会被当成拖动，点击丢失。
- **点击目标部件而不是固定坐标**：上一个反应还在播时部件会移动，按下时在目标部件附近搜索它的像素，把指针对上去。
- **攀爬镜头**：脚本里没有直接触发攀爬的接口，把宠物 `Place` 到边缘、`w.Climb = true`、方向朝外、模式设为 `Walking`，wander 撞到边就会开始爬；循环里要加 `w.Mode == pet.Climbing` 分支驱动 `mixer.ClimbPhase`。
- **闪现要重试**：角色在屏幕中间时合法落点范围很窄，一次随机可能落空，脚本里持续尝试直到成功。
- 字幕用 Go（`image` / 矢量字体渲染）渲染成透明 PNG，再用 ffmpeg 按时间段叠加；时间段末尾留 0.04 秒空隙，避免两段字幕同帧。
- 输出 2560 × 1440、60 fps 时，按 1920 × 1080 的布局整体缩放屏幕坐标、涟漪和字幕字号，鼠标指针放大到两倍。

## 验收

- `go test ./internal/... ./cmd/...`、`dezirobroso-pet -selftest`、`rig-audit` 全绿。
- **双底色边缘杂边、剪影与配色和谐度体检（v0.4.25–v0.4.37）**：桌宠长期悬浮在深色代码编辑器与浅色桌面壁纸之上，半透明边缘杂边极易露白或发灰；导出 `.dzpet` 前先对原稿运行 `dezirobroso inspect -scope silhouette -dual-bg-out dual-bg.png PROJECT` 与 `dezirobroso inspect -scope palette -out palette-card.png PROJECT`（或 MCP `workbench_inspect(project, include_silhouette=True, dual_bg_out="dual-bg.png", include_value_check=True, include_palette_audit=True, palette_out="palette-card.png")`），确认 `edge_audit.clean_alpha_ok == true`、`dark_bg_halo_risk_pixels` 与 `light_bg_halo_risk_pixels` 无明显白边/黑边、且 `palette_audit.saturation_overload == false`，并肉眼核对黑白双底对比图 `dual-bg.png`（必要时加 `-layers ID,...` 抽检单个替换手势层；若抬手/摆尾接近边缘，可先用 `resize_canvas` 安全留边）。
- 支撑脚打滑：在渲染帧里用拾取找到鞋底像素，换算成世界坐标，支撑期内变化应在几个像素以内。
- 鞋腿分离：放大步态帧看袜口和鞋的连接处。
- 换图：对比切换前后两帧的轮廓。
- 演示视频：抽帧看每段画面和字幕对得上；点击日志要显示命中的部件 ID。
