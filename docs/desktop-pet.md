# Dezirobroso 桌宠 · Windows x64 试验版

解压整个目录，双击 dezirobroso-pet.exe，选择本地可信的桌宠运行包（.dzpet）或 Inochi2D 模型（.inp）。也可以把模型拖到程序图标上。保留同目录内的 `dezirobroso-inochi.exe`（默认 `stock-inochi-0.8` 渲染器；若模型使用 `nijilive-ext` 扩展，则按需自动路由至同目录的 `dezirobroso-nijilive.exe`）。示例包中双击 `Start-Shell.cmd` 或 `Start-Tide.cmd` 启动角色。

- 鼠标移动时，模型会尝试看向指针。右键角色可关闭视线跟随。
- 左键轻点打招呼。按住左键并移动超过 4 像素即可拖动，角色随即被拎起：身体离开地面、双腿交替蹬动，窗口在四周留出透明边距，整只角色绕抓取点像钟摆一样跟着指针摆动，停下时回摆。松手后它落地、屈膝缓冲，再站稳。
- 松手后角色会落到所在显示器工作区的下沿，屈膝站稳，然后自己沿着这条线来回走动，走到边缘掉头；轻点会让她原地停几秒。走动时偶尔会闪现到同一高度的另一处。
- 右键菜单的「自主走动」关掉后她不再走动；「松手下落」关掉后她松手就悬浮在原处，只在当前高度横向走动。两个开关按模型文件分别记住。
- 不按鼠标，在帽子或头发上来回移动指针超过窗口宽度的五分之一，会触发抚摸反应；正在播放的反应不会被反复重置。
- 右键角色可让它休息、取消置顶或退出。休息时轻点或抚摸可唤醒，醒来会伸懒腰打哈欠。
- 在命令行运行 `dezirobroso-pet.exe -size 480 "角色.inp"` 可修改窗口高度，默认 360 像素。首次启动位于主屏工作区右下方。滚轮或右键菜单可缩放，退出时按文件路径记忆大小和位置。
- 右键可隐藏到托盘，单击托盘图标恢复。隐藏、锁屏或收到系统挂起消息时停止帧定时器。
- 默认读取系统指针位置、窗口消息和选定的模型文件。无需开启摄像头、截屏、联网或启动 OBS。

## 从分层原画构建《拾贝手记》

在仓库根目录执行以下命令。示例计划对应 `shell-notes.svg` 的 55 个图层，保留闭眼、休息口型、垂手手背、掌心和五指分层。需要进一步细分关节、头发或裙摆时，应在原始矢量工程侧先执行 `dezirobroso vector-split -project PROJECT -auto -commit`（`joint-cap`/`part-inpaint` 默认 `-vector-mode auto` 保持纯矢量），再单向导出 `.dzpet` 或 `.inp`。图层标记 `alternate: true` 后，在默认合成图里隐藏，单独导出该层时可见，模型仍可绑定它。两侧袖子分为上臂和前臂，手腕挂在肘节点下。两段袖子共用肘心，两层描边均在布料下方。指路侧以肩为轴抬臂，背带后段从袖子下方穿过。垂手时露出手背，抬手时手形先收窄，在 Relax 从 0.48 升到 0.56 之间交叉淡入淡出到掌心和五指。Wave 控制各指张角。指路和垂手共用手背与食指，伸指时另外几根手指向掌心收拢。点画面左手或袖口时，Reach 抬臂，Point 连续伸指，整个过程手背朝外。在 Creator 中将 Relax 设为 0.93，再把 Reach、Point 设为 1 可查看完整指路姿势。只有挥手翻腕时才切换掌心。桌宠的 Relax 参数使手臂垂下，Carry 联动另一侧的肘和腕，点击海螺时抬手靠近耳朵。命令从可编辑计划重建模型，直接修改外部 SVG 不会自动改写工程。

```powershell
dezirobroso init -plan examples/shell-notes/plan.json shell-project
dezirobroso export -format dzpet -scale 2 -out shell-notes.dzpet shell-project
dezirobroso export -format inp -allow-controller-loss -scale 2 -out shell-notes.inp shell-project
dezirobroso inochi-render -width 432 -height 540 -timeline examples/shell-notes/poses.json -out poses shell-notes.inp
dezirobroso capture-check shell-notes.inp poses/capture.json examples/shell-notes/poses.json
dezirobroso-pet -selftest shell-notes.dzpet
dezirobroso-pet -demo demo.json shell-notes.dzpet
dezirobroso inochi-render -zoom 0.94 -width 432 -height 480 -timeline demo.json -out frames shell-notes.dzpet
```

打包发布的《拾贝手记》只有一个运行包：`packaging/build-pets.ps1` 用 `packaging/build-turnaround-pet.ps1` 把正面计划（`examples/shell-notes/plan.json`）和侧面计划（`examples/shell-notes/side/plan.json`）编译成同时带正面、左右侧视和攀爬动作的转身模型，并写成 `shell-notes.dzpet`。上面的命令仍然可以单独导出正面模型，用于编辑和检查绑定。

工作台打开工程，在导出面板选择「Inochi2D 模型」后点「预览本版绑定」，可以调整参数和载入姿态序列。选择「桌宠运行包」会使用当前版本保存的绑定（含可选的 2D `Skeleton` 清单，亦可通过 `rig_presets` 保存多套换装/外观绑定并以 `export -rig-preset NAME` 或 MCP `rig_preset` 导出）。CLI 和 MCP 使用同一编译器和 Inochi2D 渲染进程。MCP 的 `workbench_export_inochi` 接受已保存版本或待提交提案 `proposal`，可通过 `target="bundle"|"inp"|"dzpet"` 或 `format="inp"|"zip"|"dzpet"|"spine"|"godot"`、`profile="stock-inochi-0.8"|"inochi2d-0.8"|"nijilive-ext"` 与 `rig_preset` 选择目标格式、规范与绑定预设（可选 `auto_normal_map=true` 与 `normal_profile`/`normal_mode`/`normal_face_mode`，默认以 `composite` 统一外轮廓融合 + `flat` 面部保护并自动过滤隐藏/差分/默认 `opacity=0` 替换件生成无接缝 2.5D 法线贴图）；传入 `render=True` 及 `pose` 或 `timeline` 时返回 `render.first_frame` 和回放记录，只需导出文件时保持 `render=False`。此外，`dezirobroso auto-rig` 与 MCP `workbench_measure_layers` / `workbench_auto_rig_inochi` 支持从 PSD 或工程一键生成绑定（可选 `-arkit52`、`-vbridger`、`-skeleton`）。

八个姿态覆盖默认、斜向注视、转头半眨眼、转头闭眼、单眼招呼、休息、反向摆腕和张口。它们用于检查组合效果，不代表连续动画或所有姿态的覆盖率。

## 绑定与版本

`inspect -scope motion` 可读出 `inochi_rig`。提交 `set_inochi_rig` 时将完整对象放在操作的同名字段 `inochi_rig`，`part_id` 和 `allowed_write_ids` 中的写入目标均为 `inochi-rig`。移除绑定使用 `clear_inochi_rig`。两者沿用 plan、preview、commit 和 restore。旧配置可作为首次设置的输入。外部 `-inochi-rig` 仅覆盖单次 INP 或直播包导出。

- 首次保存为缺少 `id` 的参数填入原名称。改名时保留此 ID，摆锤的 `parameter_id` 按 ID 引用。桌宠按 `pet_role` 分配动作，未设置时回退到参数名。部件、网格和分组沿用各自的 UUID。
- `rest_v1` 按部件 ID 记录原画左上角坐标系的裁切矩形，右下不含。规则网格从左上逐行排列，UV 从 0 到 1，静止顶点由裁切矩形与行列数确定。未指定网格时使用原四角矩形。枢轴与摆锤锚点均为原画绝对像素，导出时减去父枢轴并乘以分辨率倍数。
- 改 RGB 可复用。几何、裁切、透明度或拓扑变化会保守地报 `E_REBIND`。如需在改稿或换装后无损保留旧参数形变、骨骼权重与挂点，可使用 v0.4.20 的 `dezirobroso transfer-rig`（MCP：`workbench_transfer_rig`）自动迁移并重配准 `rest_v1`；需要手工重绑时，也可在同一提案中提交画稿修改和移除 `rest_v1` 的完整绑定来重新配准。参数 keys 描述形状插值，时间采样单独写入 timeline。
- 对大角度形变出现翻折或拉伸的绑定，可用 `dezirobroso mesh-opt -mode arap`（MCP：`workbench_optimize_mesh(mode="arap")`）一键 ARAP 自愈；关节露缝可用 `mesh-opt -mode bleed`（`mode="bleed"`）采样纯底色外扩补肉；如需为桌宠或直播模型加入一拍二/一拍三手绘沸腾线，可用 `stroke-vfx -mode bake-boil`（`workbench_stroke_vfx(mode="bake_boil")`）烘焙步进 `Boil::Phase` 参数与 `"line_boil"` 动画。详见[v0.4.20 跨领域纯 Go 增强文档](v0420-cross-domain-upgrades.md)。
- v0.4.30 提供六项动作与 Live2D 增强工具（详见[v0.4.30 纯 Go 动作与 Live2D 创新文档](v0430-motion-innovations.md)）：`motion-fx`（`workbench_apply_motion_fx`）、`head-turn`（`workbench_synthesize_head_turn`）、`cast-shadow`（`workbench_compile_cast_shadows`）、`prosody`（`workbench_choreograph_prosody`）、`retarget`（`workbench_retarget_motion`）与 `collision-check`（`workbench_audit_collisions`）。多外观绑定可用 `set_rig_preset` / `remove_rig_preset` 管理并以 `export -rig-preset NAME` 导出。
- v0.4.31 进一步新增多视角转身与 `DZI6` 协同工具（详见[v0.4.31 多视角转身绑定与 DZI6 协同文档](v0431-turnaround-and-dzi6.md)）：`turnaround-compile`（`workbench_compile_turnaround`）编排正/侧/镜像侧错峰硬切换（`.inp` 参数绑定自动将 `Stepped` 映射为 `Nearest`）、`side-guide`（`workbench_generate_side_guide`）生成精确对齐 Y 轴的侧面参考图、`correspondent-mesh`（`workbench_build_correspondent_mesh`）建立零翻折同构对应网格、`adaptive-remesh`（`workbench_adaptive_remesh`）按应变热点自适应减面、`rig-doctor`（`workbench_rig_doctor`）一键检测并自动修复四类常见绑定缺陷，以及 `render-postfx`（`workbench_render_dzi6_postfx`）调用 `DZI6` 渲染外轮廓边缘光、高阈值泛光与动态 `zSort`。
- v0.4.35 新增发丝与布料动态增强工具（详见[v0.4.35 发丝与布料动态文档](v0435-hair-cloth-motion.md)）：`ribbon-mesh`（`workbench_generate_ribbon_mesh`）生成沿中轴对齐的无翻折四边带状网格、`physics-preset`（`workbench_apply_physics_preset`）应用 7 套 2–3 级 S 曲线语义材质物理预设与左右 `0.12` 频率失谐、`wind-tunnel`（`workbench_run_wind_tunnel`）执行四类纯 Go 虚拟风洞激励仿真并直出 `1280×360` 8 格诊断接触表，以及 `fold-shading`（`workbench_compile_fold_shading`）以刚体不变曲率编译原生 `Multiply` 折痕阴影与 `Screen`/`AddGlow` 天使环高光滑动（统一 `Linear` 插值）。
- v0.4.40 新增商业级超级绑定六大核心能力（详见[v0.4.40 商业级超级绑定文档](v0440-commercial-super-rig.md)）：`hand-rig`（`workbench_build_hand_rig`）自动生成五指 FK 骨骼与道具挂点、`vbridger-mouth`（`workbench_compile_vbridger_mouth`）编译 VBridger 2D/1D 口型与口腔遮罩、`jelly-eye`（`workbench_compile_jelly_eye`）编译波浪眨眼与异步果冻高光物理、`joint-cap`（`workbench_split_joint_capsule`）执行关节胶囊体拆件补肉、`outfit-packer`（`workbench_pack_outfits`）打包多套装换装切换并按哈希去重，以及 `tier-audit`（`workbench_audit_commercial_tier`）执行商业级交付分级审计。
- v0.4.47–v0.4.65 在 v0.4.45 整合面（40 个统一入口工具）基础上新增 `grip-kit`（握持三明治/抓握原型/手性真值表/`PropRig` 反挂脚手架/`-slice-painted` 自动三明治拆层）、`hand-synth`（3D 固定骨长 FK 形态参照）、`prop-ik`（双臂闭链 IK）、`leg-ik`（2.5D 锁脚蹲跳 IK + 5 阶段弹道跳跃）、`rig-audit` 接触缝/ROM/手-道具穿模/真 Alpha 像素手部尺度与香肠指审计，以及 v0.4.60 桌宠环境光标/窗沿 IK 与高精/像素双模切换（`-pixel-scene` / `-pixel-mode` / 托盘「切换像素省电模式」 / 高负载滞回自动切换）。
- v0.4.45 将 MCP 工具整合为 **40 个统一入口工具**（`--profile all|live2d|pixel`，静默兼容全部 73 个历史工具名，详见[v0.4.45 工具整合与一致性审计文档](v0445-consolidation-and-parity.md)），并新增 `split-parity`、`combo-stress`、`rig-mirror`（`workbench_rig_mirror`）、`corner-synth`（`workbench_corner_synth`）、`part-inpaint`（`workbench_part_inpaint`），升级 `rig-audit`（12 条 `structural_issues` 规则、`-parity-before`、`-combo-stress`）、`outfit-packer`（`-merge-inps`、`-compact-atlas`）与 `auto-rig`（`-tier standard|s|s_plus`）。

## 进阶制作与验证

`examples/tide-light/plan.json` 是第二个示例。水母的触腕和《拾贝手记》的蝴蝶结复用同一套布料工具。运行 `-demo` 会记录 180 帧参数，包含布料残差。使用同版模型按 30 fps 回放。桌宠可通过 `-input take.json` 循环载入显式姿态或 Session 的 angles、weights 记录。有输入的通道优先于待机和招呼，休息动作逐渐接管，布料独占自己的顶点通道。

- `meshes[part_id].topology` 保存平铺的 `xy`、`uv` 和 `indices`。前两者是相对裁切矩形的 0 到 1 坐标对。每三个索引组成一个三角形，XY 的有向面积为负。网格和规则行列只能选择一种。分组的 `parent_id` 可指向其他分组，枢轴仍用画布绝对像素。
- `keys_y` 和可选 `default_y` 增加第二轴。通道值与顶点偏移按 X 外层、Y 内层展开，索引为 `x * len(keys_y) + y`。每个格点均需赋值。双轴参数使用显式通道或形变，不接受一维追踪绑定。
- MCP 的 `workbench_edit_pet_rig(action="mesh", ...)` 对选定三角形做重心细分，并同步插值每个形变键。可镜像网格及形变场或通过 `free_vertices` 指定可动点。保留至少一个固定点。提交前检查提案和真实帧。已有布料控制点时，先移除对应的 `ClothVertex` 参数再改拓扑。
- 实时求解支持工作台导出的平面变换与完整线性关键形状。固定点跟随当前动作和父链，求解步长 1/120 秒。停顿超过 120 毫秒时按当前动画目标重置。独立的 SimplePhysics 节点由 SDK 执行，求解器不反读 SDK 内部物理结果。
- 用 `rig-audit` 检查独立形变。一维检查区间极值，二维按每单元 5 × 5 有限采样，稀疏键不推断。MCP 的 `workbench_sweep_inochi` 另渲染二维单元中心及指定的 `combinations`。仍需查看实际叠加和遮挡。
- 导出报告的 `inochi.compatibility` 按对象列出直接表达和不支持的内容。标准 INP 保留网格、关键形状、摆锤和布料控制点，不执行桌宠动作调度与实时布料求解。含布料时导出 INP 或直播包需显式指定 `-allow-controller-loss`。工作台可勾选「允许仅导出布料控制点」。MCP 使用 `allow_controller_loss=true`。提案预览仅演示控制点和 SDK 物理。
- CLI 的 `inochi-info`、`inochi-render` 和 MyGo 可直接读取 .dzpet 内的 INP。手动调参不自动运行桌宠行为。要查看合成后的动作，可载入桌宠导出的 demo.json。

## 常见实现

| 参考 | 可以观察到的设计 | 对本项目的启发 |
| --- | --- | --- |
| [Live2DViewerEX](https://store.steampowered.com/app/616720/Live2DViewerEX/) | 分开管理模型导入、创意工坊内容与面部追踪 | 独立选择模型，基础陪伴动作不依赖面捕 |
| [Live2DPet](https://github.com/x380kkm/Live2DPet) | Electron 窗口承载角色，支持点击和拖动，也可接入对话 | 把鼠标事件与角色动作分开，用户拖动时避免误触打招呼 |
| [live2d-desktop-pet-electron](https://github.com/fyisgod/live2d-desktop-pet-electron) | 透明窗口配合 Cubism Web SDK，按渲染结果判断鼠标是否碰到模型 | 利用实际渲染的透明度处理发丝、手臂内侧等空隙 |

## 原型的工作方式

工作台沿用 Inochi2D。Go 宿主通过本地管道将参数、时间步及（在 `DZI5`/`DZI6` 协议下的）实时顶点形变覆盖、动态节点变换/`zSort` 覆盖与零冲突后处理配置传给渲染进程——标准 `stock-inochi-0.8` 模型由 `dezirobroso-inochi.exe`（Inochi2D 0.8.7）渲染，`nijilive-ext` 模型自动路由至 `dezirobroso-nijilive.exe`。每个实例只启动一个渲染进程。Windows 端逐帧提交预乘透明度的 BGRA 图像，低于 10/255 的透明度归零。[Windows 分层窗口文档](https://learn.microsoft.com/en-us/windows/win32/winmsg/window-features)说明透明像素可让鼠标消息穿过，整个窗口设为鼠标穿透则会让拖动和右键失效。

窗口以约 33 毫秒的间隔请求刷新，休息时为 100 毫秒。实际帧率取决于模型和显卡。眼神加入平滑过渡，点击反馈约 1.2 秒。窗口位置与模型局部动作分开计算。视线和表情按模型参数的默认值与最大、最小值映射。拖动超过 4 像素才算拎起，轻点不会闪现拎起或落地动作；点击命中测试在窗口有边距时先按摆动角度换算回模型坐标。

| 动作 | 可识别的参数示例 |
| --- | --- |
| 转头、视线 | HeadYaw、HeadPitch、GazeX、GazeY、头部左右、向左看、向右看 |
| 眨眼 | Blink、BlinkLeft、BlinkRight、画面左眼眨眼、画面右眼眨眼 |
| 打招呼 | Smile、Wave、挥手、张口、左肩抬起、右肩抬起 |
| 待机、休息 | Breath、呼吸、HeadRoll、Sleep、休息 |

模型必须事先绑定相应动作。未识别的参数保留原值，双轴参数仅改变第一轴。运行包内的 `manifest.json` 保存模型摘要、动作映射以及可选的 `Controls.Skeleton` 2D 骨骼定义，`model.inp` 保存原生网格、绑定、物理和内嵌贴图。宿主在内存中校验并加载；包含骨骼定义时，可通过 `SkeletonPlayer` 三阶段混合管线（静止参数形变 → FK/IK/DQS 骨骼与路径/RBF/焊接 → 后蒙皮 XPBD 布料）经 `DZI5` 协议实时提交顶点偏移。当前渲染范围限于工作台渲染器支持的 .inp，不支持 .moc3 或 .model3.json。没有针对特定角色的专用绑定，也未实现语音对话。

此外，`internal/pet/` 内置四个纯 Go 直播控制器模块，可独立输出 Inochi2D 参数映射并支持 `ApplyPose`：`MotionSyncProcessor`、`DisplayLightController`、`VBridgerMixer` 以及 `MediaPipeController`。`internal/inochi/` 提供可组合的实时运行时模块：`MotionFXRuntime`、`HairCollisionPlayer`、`ComposeVertexOverrides`（v0.4.30）以及 v0.4.31 的 `DZI6` 客户端（`NodeOverride`、`PostFXConfig`、`SyncLightState`、`SupportsDZI6`、`RenderWithDZI6`），将外轮廓边缘光、高阈值泛光、可选预乘 Alpha FXAA 及动态 `zSort` 与 `DisplayLightController`/`castshadow` 统一协调，零状态泄漏。详见[三层增强与混合骨骼架构说明](inochi2d-3tier-patch-architecture.md)、[v0.4.30 纯 Go 动作与 Live2D 创新文档](v0430-motion-innovations.md)、[v0.4.31 多视角转身绑定与 DZI6 协同文档](v0431-turnaround-and-dzi6.md)、[v0.4.35 发丝与布料动态文档](v0435-hair-cloth-motion.md)、[v0.4.40 商业级超级绑定文档](v0440-commercial-super-rig.md)与[v0.4.45 工具整合与一致性审计文档](v0445-consolidation-and-parity.md)。

## 复验

从命令行传入 `-selftest "角色.inp"` 会在隐藏窗口中渲染模型，检查可见和透明像素的命中结果、拖动阈值、拎起后窗口扩大一倍、松手并站稳后窗口与位置复原、松手后自行落到工作区下沿、休息与唤醒前后的像素差异，然后退出。退出码 0 表示检查通过。测试模型需同时含有透明区域和可见区域。还会模拟 DPI 改变、屏幕移除、挂起与恢复。窗口在缩放时保留脚底或拖动锚点，屏幕移除后回到最近的工作区。模拟消息无法覆盖实体多屏切换、真人交互和具体角色的美术质量。


## 编排动作与组合修正

在绑定的 `actions` 中设置动作 ID、触发条件、秒数和轨道。`idle`、`rest` 与 `hold` 按 `duration` 循环，首尾值须一致。`tap`、`drop`、`stroke`、`wake` 都是一次性触发，各自使用独立的时钟，`fade` 指两端各自的淡入淡出秒数。`tap` 与 `stroke` 可带 `hit_parts`，`stroke` 的部件即抚摸的部位。单个键可作为恒定表情。下面的轨道会在点击时抬腕，再回到待机姿势。

```json
{
  "id": "greet",
  "trigger": "tap",
  "duration": 1.2,
  "priority": 10,
  "fade": 0.12,
  "tracks": [{
    "parameter": "Wrist",
    "axis": 0,
    "mode": "replace",
    "keys": [[0, 0], [0.3, 0.82], [0.65, -0.65], [1.2, 0]]
  }]
}
```

轨道引用稳定参数 ID，键是时间和参数值。每段用平滑三次曲线插值。按优先级从小到大执行，同级按文档顺序执行。`replace` 覆盖，`add` 叠加，`max` 保留较大值。结果受参数范围约束。回放跟踪、实时跟踪依次接管有输入的通道，休息期间淡出。动作和跟踪不能直接控制布料顶点。

| 触发 | 时钟 | 权重 | 用途 |
| --- | --- | --- | --- |
| `idle` | 运行时长 | `1 - rest` | 待机循环 |
| `rest` | 运行时长 | `rest` | 休息循环 |
| `hold` | 被拎起的时长 | 拎起权重，0.18 秒淡入、0.24 秒淡出 | 拖动或下落时的悬挂姿势 |
| `walk` | 走动相位乘以循环长度 | 走动权重，0.2 秒淡入、0.25 秒淡出 | 自主走动的循环姿势，可用 `direction` 区分左右，支撑段可用 `linear` 关闭缓动 |
| `tap` | 最近一次点击 | 两端 `fade` | 点击，可按部件选择 |
| `drop` | 最近一次松手 | 两端 `fade` | 落地 |
| `stroke` | 最近一次抚摸 | 两端 `fade` | 不按键的抚摸，可按部件选择 |
| `wake` | 休息结束 | 两端 `fade` | 睡醒 |
| `blink` | 最近一次闪现 | 两端 `fade` | 闪现到别处时的特效 |

自主移动由 `pet.Wander` 决定：它在角色帧的坐标系里记录位置、高度、地面和左右边界。松手时若高于地面且允许下落就进入下落状态，加速落到地面并回报落地；站稳后等待 1.2 到 3.5 秒再出发，每次走 1.5 到 4 秒，碰到边界立即掉头。关闭下落后它不落回地面，只在松手的高度横向走动；关闭走动后它只下落不迈步。宿主每帧把窗口移到它给出的位置，并在下落时调用 `Mixer.Fall()`、落地时调用 `Mixer.Land()`、走动时调用 `Mixer.WalkPhase(方向, 相位)`。没有编写 `walk` 动作的模型只会下落，不会走动。Windows 宿主实现了这一套，Linux 宿主没有自主移动。

正面构图的角色横着移动，正确的做法是**侧向并步**：前导脚抬起迈出去，后随脚再抬起收回来。`walk` 动作自己声明身体怎么走：`stride` 是每个循环前进的距离（角色高度的几分之一），`travel` 是各相位已经走完的比例，从 `[0,0]` 到 `[1,1]`。`Wander` 按这条曲线移动窗口，所以脚什么时候落地、身体什么时候跟上，都由动作决定；没有 `travel` 的动作匀速前进。拾贝的并步匀速前进（`travel` 为 `[0,0]`→`[0.5,0.5]`→`[1,1]`），支撑脚在整段支撑期相对地面不动，髋部在支撑脚上方左右摆动。

`walk` 动作还可以带 `direction`（1 向右、-1 向左、0 两者）和 `float`（悬浮时使用的动作）。拾贝的 `stroll-right` 与 `stroll-left` 是地面版本，`float-along` 在悬浮时使用：身体轻轻起伏、裙摆和配饰缓慢摆动。潮汐灯的 `glide` 和 `hover` 分别是地面和悬浮版本。

摆腿用骨骼关节，不占用点击反应的踢腿。`skeleton` 清单里的 `thigh_R`/`thigh_L` 与 `shin_R`/`shin_L` 组成两段骨骼，烘焙成 `Skel::Joint2D::<部件 id>` 双轴参数（±60°，轴 0 是大腿、轴 1 是小腿；网格步长由 `joint_step_deg` 决定，默认 15°）。腿和鞋在同一张蒙皮里，鞋的顶点权重压在小腿上，所以小腿末端和鞋永远一起动，不会出现鞋腿分离。腿分组与身体分组同级，`WeightShift` 与 `KneeBend` 的平移通道同时作用在两者上，髋部才会跟着躯干走；只给身体分组加通道的话，躯干一动腿就脱节。`KickL`、`KickR` 仍然直接旋转两条腿分组，踢腿和轻跳反应不受影响。

`stride` 必须和关节幅度一致：支撑脚在支撑期相对身体移动的距离，要等于身体在这段时间前进的距离。拾贝的支撑期扫过约 ±12° 大腿角，对应 `stride` 0.162（角色高度的 16%），一个循环 0.7 秒。改幅度时两者要一起改。这套绑定的脚部位移只有刚体绕髋旋转的约七成，用解析几何算会偏，稳妥的做法是按渲染结果标定脚的位置再反解关节角。

走动时平均每两分钟、最短间隔半分钟，角色会**闪现**到同一高度的另一处（`Wander` 的 `BlinkEvery` 与 `BlinkGap`），落点至少隔一个半窗口宽。闪现瞬间触发 `blink` 动作：拾贝弹出一颗星芒、裙摆扬起并轻轻一蹲；潮汐灯甩一下触手。`blink` 是一次性触发，不带部件选择。

`Mixer.Drive` 把指针速度（窗口宽高的倍数每秒）交给惯性通道：`HairDrift`、`HemSwing`、`CharmSwing`、`Lean` 跟随水平速度并带一点回摆，`FanOut` 在快速下落时扬起。通道正方向朝向画面左侧，所以向右拖动时头发和裙摆向左拖尾。摆动本身由宿主的 `pet.Swing` 完成：它按抓取点旋转整帧图像，Windows 宿主在拎起期间把分层窗口扩大到角色的两倍，透明边距让身体不会在窗口边缘被裁掉，站稳后再缩回原尺寸。Linux 宿主只播放姿势，不旋转窗口。

`correctives` 中的 `{"target":"TurnMouthOpen","x":"HeadYaw","y":"MouthOpen"}` 让两个标量自动驱动一个二维参数。轴的范围和默认值须分别相同。组合修正在跟踪之后、布料之前求值。MyGo 的「桌宠动作」、CLI 和 MCP 可回放同一套动作。

```powershell
dezirobroso inochi-render -width 432 -height 480 -zoom 0.94 -pet-demo take.json -out frames shell-notes.dzpet
dezirobroso-pet -osc 39540 shell-notes.dzpet
dezirobroso pet-import -roles roles.json -out wrapped.dzpet original.inp
```

- `workbench_render_inochi(pet_demo=True, ...)` 返回透明帧和可重放的动作日志。MCP 的网格和形状提案会编译临时桌宠包，审核后再提交。
- `workbench_edit_pet_rig(action="mesh", ...)` 可接收裁切矩形内的归一化轮廓点 `contour`。支持单条简单凹多边形，按旧网格插值新顶点 UV 和所有形状键。轮廓以外的贴图会被裁掉。已有布料控制点须先解除。
- `workbench_edit_pet_rig(action="shape", ...)` 在不同拓扑间复制一个参数的全部形状，可选镜像、目标顶点、局部中心、半径和权重。也可用 `anchor={"0":0.5,"1":0.5}` 把源边中点的位移写到接缝顶点。支持一个三角形上的一至三个顶点。操作写入局部形状键，要求两者共用坐标系。
- 需要实时跟随时用 `workbench_edit_pet_rig(action="attachment", ...)`。给出源部件、饰品和归一化 `point`。工具将坐标转换成点、边或三角形重心权重，创建 `attachments` 及专用双轴平移参数。桌宠在形变和父子变换后，按依赖顺序把源点位移换算到饰品父级，保留初始偏移。每轴位移受 `travel` 限制。变更源网格拓扑前需解除并重建附着。拾贝的胸牌跟随衣领，蝴蝶结跟随前发，之后再解算布料。此步骤不读取 SDK 内部摆锤的最终输出。
- `-osc` 默认关闭。打开后只监听 127.0.0.1 的指定 UDP 端口。兼容 VMC 的 Head 骨骼、Blend/Val 和 OSC bundle，按模型的 Session 输入绑定映射。外部摄像头跟踪器可向该端口发送 VMC。单独的口型输入为 OSC 地址 `/dezirobroso/lip` 和一个 0 到 1 的 float，映射到 `jawOpen`。停发 250 毫秒后，各通道用 300 毫秒交还控制。程序不会自行启动摄像头。
- `pet-import` 或 `workbench_import_pet` 只用于可信的 INP。可选的角色映射示例为 `{"My Eyes":"Blink","My Mouth":"MouthOpen"}`。导入会保留原 INP 字节并用 SDK 检查七个离散姿势是否可见。静态模型可以得到七个相同画面。不会从纹理重建分层矢量原画，也不会自动推断追踪或布料。当前对照版本为 Inochi2D SDK 0.8.7、Creator 0.8.6 和 Session 0.8.7。导入检查只调用 SDK。

## Windows x64 交付

使用 PowerShell 7.3 及以上版本，准备 Go、FFmpeg 和 Inno Setup 6。在仓库根目录运行以下命令，输出目录应尚不存在。

```powershell
./packaging/build-pets.ps1 -Destination out/pets-build
```

脚本构建固定版本的 SDK、CLI 和桌宠宿主，重新编译两个示例并检查网格、窗口、回放一致性，最后生成便携 ZIP 和当前用户安装包。可用 `-RuntimeDir` 指向已有的可信渲染器目录，其中应有 `dezirobroso-inochi.exe` 和 `licenses/inochi2d`。安装版仅包含运行所需文件、示例角色和说明。便携版还包含 MyGo 工作台、命令行工具、计划、工程、INP、原画和检查记录。

## 部位动作与遮罩

点拾贝的帽子或蝴蝶结看她闭眼点头，点手里的海螺看她侧头听。点裙子或腿会左右换重心、交替提踵。点画面左鞋会单脚翘腿，点右鞋会先蹲再轻跳。点脸颊会眯眼笑并飘出爱心，点画面左手或袖子会指路。点背包、挂绳、录音机、耳坠、鬓发或后发，会眨眼并带动发梢和饰品回摆。点潮汐灯的星星看它左右摆动。便携包内的 `reactions.webp` 展示三组反应，角色目录中的 `hat.json`、`bow.json`、`shell.json`、`step.json`、`charm.json`、`kick.json`、`hop.json`、`cheek.json`、`point.json`、`star.json` 可直接回放。

新增的 Lean 控制侧倾，KickL、KickR 分别绕髋部转动整条腿，Hop 控制身体离地，FanOut 控制裙摆、衣角和头发的扬起幅度。Heart、Spark 控制桃心和星芒的位移与缩放，HeartGlow、SparkGlow 独立控制显隐。待机时每 21 秒有一次低头看手和一次侧身看海螺。

`stroll-right` 与 `stroll-left` 在走动时循环播放：前导脚抬起迈出，后随脚抬起收回，落地时屈膝缓冲，重心换到支撑腿，头和眼睛转向行进方向。`picked-up` 在被拎起时循环播放：身体离地、两腿交替蹬动、抬手张嘴、左右张望。`landing` 在松手后屈膝缓冲、闭眼、裙摆和头发回落，再露出笑容。`head-rub` 在抚摸帽子、蝴蝶结或头发时闭眼微笑、头部左右轻摆并飘出桃心。`stretch` 在休息结束后抬手打哈欠再放下。潮汐灯的 `held` 与 `landing` 只用头部侧倾、触手和表情。角色目录中的 `grab.json`、`drop.json`、`rub.json`、`wake.json`、`walk.json` 可直接回放这五段反应。

拾贝的 WeightShift 与 KneeBend 控制腰部重心和屈膝，它们同时平移躯干和两条腿分组，关节角再把脚钉在原处，所以身体下沉和侧移时脚不会跟着滑。HemSwing 只带动腰线以下的格裙与外套下摆，HairDrift 带动刘海、鬓发与后发，CharmSwing 带动耳坠、蝴蝶结、背包、胸牌、飘带和录音机。这些参数可在 Creator 中独立编辑，动作曲线和按部件点击反应保存在桌宠包中。

在 `inochi_rig.actions` 的 tap 动作中加入 `hit_parts` 数组，填写启用的部件 UUID。窗口在轻点时请求 SDK 检查上一帧，从最上层开始按绘制顺序反查遮罩和贴图透明度，取首个 alpha 至少 16/255 的根绘制节点。查询不会更新物理。抚摸时按同样的方式检查，但只在指针移动超过窗口宽度的五分之一且间隔至少 0.3 秒时才查询。命中已绑定部件时使用对应轨道。其他位置、菜单招呼和旧 DZI2 渲染器使用通用 tap。直接打开外部 INP 不具备工程中的点击动作。

`inochi_rig.masks` 按目标 UUID 保存遮罩数组。每项含 `part_id` 和 `mode`。先用 `Mask` 增加覆盖，再用 `DodgeMask` 挖空。允许单独使用挖空。原始动态裁剪先执行。来源须独立启用，不能嵌套、重复或自引用。测试 `TestMaskStack` 检查移动挖空层前后的实际颜色和透明度。

## 模板、检查与导出报告

- `workbench_edit_pet_rig(action="accessory", ...)` 接收支撑件和挂件的语义映射、归一化锚点、强度和镜像选项，返回可编辑绑定提案及动作帧。
- `workbench_edit_pet_rig(action="repair", ...)` 针对单个形状键的网格折叠优先局部修正，必要时减小整组位移。先看左侧原始帧、右侧候选帧以及剩余风险。工具不直接提交，也不改布料控制点。`workbench_restore_revision` 可从指定版本恢复。
- `rig-audit` 审核参数区间。`-timeline` 检查实际采样帧中叠加变形后的局部三角形，包含组合修正和已记录的布料位移。报告不涵盖帧间、父级变换、遮挡和 SDK 内部物理。检查画面时仍需看真实渲染帧。
- `capture-check` 对桌宠包同时核验模型、控制清单和指定输入的摘要。旧记录没有控制摘要时，可使用对应的 INP 检查模型和输入。

```powershell
dezirobroso rig-audit -timeline demo.json shell-notes.dzpet
dezirobroso capture-check shell-notes.dzpet frames/capture.json demo.json
```

导出报告的 `inochi.compatibility` 按对象记录结果。直接表达用 `direct`。矢量绘制烘焙为贴图用 `baked`，记录裁切范围、每轴采样密度、像素数和预乘 RGB8 的最大舍入误差。这个误差只比较栅格化后的像素与预乘结果。标准 INP 中保留二维关键形状但需手动同时驱动两个轴的组合修正为 `lossy`。桌宠实时附着、动作和布料解算等外部播放器不能执行的行为为 `unsupported`。默认阻止丢失控制器的标准导出，显式使用 `-allow-controller-loss` 才继续。

## 验证环境

Windows 上通过 `DEZIROBROSO_PET_PROFILE_MODEL` 指定桌宠包，`DEZIROBROSO_INOCHI_RUNTIME` 指定绝对 SDK 路径，`DEZIROBROSO_PET_PROFILE_TRACE` 指向尚不存在的结果文件。运行 `go test -count=1 -run TestPetResources -v ./cmd/dezirobroso-pet`。测试在独立 Win32 桌面上显示 324×360 分层窗口，每 850 毫秒触发一次招呼，合计测试宿主和 SDK 子进程。待机、互动、隐藏各 4 秒，恢复 1 秒。此开发机三次实测的初步回归预算为可见至少 28 帧/秒、隐藏零帧、可见 CPU 低于单逻辑核的 15%、隐藏低于 1%。拾贝和潮汐灯的阶段结束专用内存分别以 260 MiB 和 190 MiB 为参考上限。更换设备、尺寸或角色后应重新测量。

拾贝标准模型在 Inochi Session 0.8.7 中使用本机 VMC 输入，OBS 33.0.1 从 Spout 接收透明画面。`internal/pilotcheck`（`check_inochi_tracking.go`）在每个姿势等待约 2.5 秒（100 个采样），让摆锤稳定后检查眼睛、口型、头部和复位。只对隔离的测试 OBS 配置使用该检查，它会切换场景。四个方向的视线信号会临时接管相应鼠标轴。

Linux x86_64 实验包用 `bash packaging/build-pets-linux.sh out/pets-x11` 构建。准备 Go、GCC、LDC 1.43.0、DUB、Git、Python 3、X11、Xext、XRender、Xtst、GLX、Mesa、Xvfb 和 xauth。可用 `DZ_TEST_WM=1` 启动 Openbox，安装 xcompmgr 后另测透明合成。测试在独立 Xvfb 上执行。该包未验证原生 Wayland、macOS 或实体 Linux 多屏。

## 导入外部模型

工作台的 Inochi2D 预览可打开可信的 INP 和相同二进制容器的 Creator INX。选择「桌宠输入映射」，为参数指定动作，点「预览动作」后另存新桌宠包。保存前会重新核对文件摘要。绑定编辑需先另存，再用保存的模型制作桌宠。

```powershell
dezirobroso pet-import -roles roles.json -out actor.dzpet actor.inx
dezirobroso-pet -demo take.json actor.dzpet
dezirobroso rig-audit -sdk -timeline take.json actor.dzpet
```

在 `roles.json` 用唯一参数名或 `#UUID` 指定目标。例如 `{"Head:: Yaw-Pitch":"HeadXY","Head:: Roll":"HeadRoll","Eye:: Right:: Blink":"BlinkRight","Eye:: Left:: Blink":"BlinkLeft","Breath":"Breath"}`。两个头部轴分别代表左右和俯仰。闭眼值向最大值变化的模型使用 BlinkLeft 和 BlinkRight，向最小值变化的模型使用 EyeOpenLeft 和 EyeOpenRight。None 关闭按名称匹配。重名参数用报告里的 `control_key` 区分。

`compatibility` 列出贴图槽、部件、遮罩、几何数量、绑定属性、插值类型、参数和扩展名。导入保留原文件字节。未知扩展是否执行取决于 SDK 和宿主。七个采样点只验证可见性，静态模型可以产生相同的帧。

在工作台载入回放后点「审核回放网格」，或运行上面的 `-sdk` 命令，也可以调用 `workbench_audit_inochi_rig(artifact, timeline, sdk=True)`。需要 DZI4–DZI6 渲染器（DZI5/DZI6 支持 `SkeletonPlayer` 实时顶点形变覆盖，DZI6 额外支持动态节点/`zSort` 覆盖与零冲突后处理）。检查器以固定时间步重新播放，读取每个 Part 在 SDK 求值后的局部顶点，包含稀疏键、三次插值、物理驱动产生的局部变形和隐藏部件。静止三角形的有向面积为分母，比例不超过 0.000001 的采样计入风险。静止时已退化的三角形另计。报告按部件汇总受影响的帧数、不同三角形数和最低面积比例。帧号从 1 开始，三角形序号从 0 开始。检查不涵盖世界空间父变换、遮挡可见性或帧间插值。仅有局部翻折记录无法判定画面一定破损。

外部回归使用 [Inochi2D 官方示例](https://github.com/Inochi2D/example-models/tree/cd95dd00ddff63b1f7d2b84a19914c3c70d05945) 的 Aka 和 Midori。设计与绑定均为 seagetch，采用 [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)。`internal/pilotcheck`（`check_pet_external.go`）固定了两个上游 LFS 对象的提交、大小与 SHA-256 摘要，保留原件，发布包不附带这些模型。

回归分别启动两个 SDK 实例，对比原件与重新打开的桌宠包。每份工程对照 180 个连续物理帧、中性姿势和四个头部端点。Linux 可在独立 Xvfb 下执行同一回归。逐像素一致只针对同一环境内原件与导入件，跨显卡和操作系统可能产生像素差异。


### 静止时的视线与面捕

指针静止约三秒后，角色偶尔低头、侧看或抬眼。移动指针、点击、休息与长暂停会重置计时。Windows 便携包内两个角色目录都提供 16 秒的 `idle.webp`、480 帧的 `idle.json` 和逐帧网格检查 `idle-geometry.json`。可用 `dezirobroso inochi-render -pet-idle idle.json -width 324 -height 360 -zoom .94 -out frames shell-notes/shell-notes.dzpet` 生成新样本。

Windows 和 Linux 都可选用 `-osf 11573` 接收 [OpenSeeFace](https://github.com/emilianavt/OpenSeeFace/blob/master/facetracker.py) 发往 127.0.0.1 的数据。跟踪器由用户另行启动。默认不开端口，不调用摄像头。只读取每人 1785 字节的小端格式中 ID 为 0 且三维拟合成功的记录，使用头部四元数、双眼开合和嘴部开合。支持 Session 的 Head、eyeBlinkLeft/Right、jawOpen 及 ftEyeBlinkLeft/Right、ftMouthOpen 绑定。未接入瞳孔数据，视线仍可跟随指针。

例如 `dezirobroso-pet -osf 11573 -osc 39539 shell-notes/shell-notes.dzpet` 同时接收两路输入。实时 OSC 的同名通道优先，停发后逐渐退回面捕，再退回回放或自主动作。两路端口必须不同。面捕已用合成数据包验证，未做真人相机校准。

## 逐帧看换手与袖口

工作台在单模型时间线中暂停，选「导出当前帧前后九格图…」。图上编号与 PNG 序列一致，从 1 开始，绿色标题标出当前帧。靠近起止位置时自动向另一侧补帧，短片只列已有帧。导出使用当前缩放、半身和物理选项，单格 720×780。示例目录中的 strip.png 是第 30 帧附近的缩略对照。

在安装版 examples/shell-notes 的可写副本中执行以下命令。坐标从画面左上角计算，依次为左、上、宽、高。去掉 -crop 可看全身。

```powershell
dezirobroso inochi-render -timeline demo.json -width 432 -height 480 -zoom 0.94 -strip 30 -crop "[60,125,155,210]" -out sleeve.png shell-notes.dzpet
```

MCP 使用 `workbench_render_inochi`，传入 `artifact`、`timeline`、`strip_frame` 和可选的 `crop`、`width`、`height`、`zoom`、`half`、`physics`。结果含 sheet 文件路径、帧编号和摘要。导出从起点重算物理，较长的回放可能耗时。图集上限为 32 兆像素。完整回放仍用 `inochi-render`（或省略 `strip_frame`）导出序列和 `capture.json`，再运行 `capture-check`。
