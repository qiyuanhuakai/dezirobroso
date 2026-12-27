# Inochi2D 制作与验收

## 先定位问题

固定取景、缩放和输入，保存原稿、旧模型、新模型和回放记录。用同一段已有跟踪数据复播。只有用户要求现场采集时才需要相应设备。保持播放器和录制程序的安装路径固定。模型换版只换文件。

| 现象 | 单独复现 | 优先修改 |
| --- | --- | --- |
| 侧转像平移，后脑变扁 | 正面、左右中间角、左右极限角，分别看完整头部和隐藏头发的脸底 | 补全耳后、脸侧和刘海下方的原稿。分开投影头顶、后脑和前发，观察瞳孔中心相对头顶轮廓的位移 |
| 远眼拉长、视线呆滞或眨眼漏线 | 只转头，再叠加四向眼神、半闭和全闭 | 分开眼白、虹膜、独立瞳孔 `eye-pupil`、独立高光 `eye-hi` 与睫毛，全部受眼白蒙版裁切；按 ARKit 真实幅度标定 `eyeLook*` `inRange` 并配置 `1.00× / 1.18× / 1.24×` 三层视差、上睑随动与 `EyeHiPhys` 水润微颤物理，全闭眼时平滑压暗高光透明度 |
| 下巴变尖，嘴在脸上滑 | 用双眼连线消除画面倾斜，扣除正面静止偏移 | 分别看脸颊弧度、同高度两侧间距、唇心与下巴相对横移。按正面瞳距换算后与参考比较，保留原角色脸型 |
| 脖子像硬管或衣领被拉走 | 分开转头、侧倾、点头、耸肩和胸廓倾斜 | 让颈根接住衣领，头部水平转动只带少量颈侧位移。侧倾绕颈根渐变，投影裁切到颈部。高领、低领都要看 |
| 耳朵穿发，手随头发动 | 暂停风和其他通道，分别扫头发、头饰、手臂参数 | 补画被挡部分，检查前发、耳朵、后发的顺序及遮罩。吊饰根部与花簪共用挂点，检查临近图层有无残线 |
| 腿脚漂移，裙摆僵硬 | 全身镜头先关风，移动后急停 | 分开腰、裙摆、腿脚的权重。保持脚底和腿长，鞋与裸脚共用 2-step 膝/踝运动学且裸脚踝段权重在鞋口以上饱和；裙摆单独回摆 |
| 抬臂时泡泡袖分半、露肩顶现缺口或小臂变细 | 单独扫抬臂、屈肘、持麦与挥手 | 裸臂用窄肘区折弯 + `SkinDQS` 腕部衔接，前伸仅沿骨轴缩短骨长并保持节点 `transform.s.x/y ≈ 1.0`（防 `FAIL_LIMB_SCALE_SHRINK`）；露肩 `chest-skin` 锁骨区 1.00× 跟随 `ArmRoot` 平移（防 `FAIL_SHOULDER_CLAVICLE_MISMATCH`）；连续泡泡袖与反折内衬同挂 `ArmRoot` 共享保体积 `PathDeformer` 连续曲线形变 |
| 持麦/举手时前发截断手腕，或静止时袖子压过前发 | 分别看静止态与持麦/举手终态 | 静止态前袖须在 `long-lock` 后方（防 `FAIL_REST_SLEEVE_OCCLUDES_HAIR`）；用 Tier-1 可动画 `zSort`（`interpolate_mode: "Nearest"`，勿写 `Stepped`）在持麦时将袖身与道具瞬切至前发之前，同时保持 `前袖口 < 手部 < 反折内衬` 夹层 |
| 头饰花簪在头发上漂移或转头脱节 | 扫 `HeadYaw` 与物理摆动（查 `FAIL_HAIRPIN_PHYSICS_SLIDE` / `FAIL_HAIRPIN_YAW_LAG`） | 将刚性发夹底座 `pin-main`/`pin-sub` 精确锚定至 `temple`/`crown` 夹持点并移出物理形变，仅保留下方丝带/流苏的 `Pendulum` 物理摆动 |
| 后发运动呈纸片分层感或外缘露平涂色块 | 先跑 `ref-audit`（查 `flat_color_slab`），再扫转头与身体摇摆时间线（查 `FAIL_HAIR_LAYER_SHEAR`） | 后发发束绘制须覆盖 100% 裁剪外轮廓并用支持渐变同步翻转的 `flip_path` 镜像；后发内外层共享 `HairBack` 主相位，`HairRearOuter` 仅留 `<= 10px` 柔摆错相 |
| 转头时耳朵僵平无透视 | 正面、±50%、±100% 五角度抽检 `HeadYaw`（查 `FAIL_EAR_YAW_NO_FORESHORTEN`） | 可先用 `dezirobroso head-turn -project PROJECT -apply`（MCP `workbench_synthesize_head_turn`）综合 2.5D 耦合转头网格；远耳绕贴颊缘横向压缩至 `~0.46x` 并内收至颧骨后方，近耳微展前移，叠加鼻/唇 `+Z` 视差、3/4 远侧颧骨弧度与远眼轻度横向压缩 |
| 长发/垂袖摆动穿入脸颊或肩膀 | 跑 `dezirobroso collision-check -project PROJECT`（MCP `workbench_audit_collisions`） | 加 `-clamp -apply` 将 `SimplePhysics` 摆件增益钳制至零穿模安全角 `SafeMaxAngleDeg`；在实时 `.dzpet` / `DZI5` 宿主中可叠加 `inochi.HairCollisionPlayer` 让长发沿肩部胶囊顺滑绕行 |
| 刘海/头部缺少动态跟随投影或边缘显硬 | 用 `dezirobroso cast-shadow -project PROJECT -preview shadow.png` 预览不同 `Light::X`/`Light::Y` 偏移 | 启用 `AutoCastShadows`（`dezirobroso cast-shadow -project PROJECT -auto=true -apply` / MCP `workbench_compile_cast_shadows`）生成 100% 官方 v0.8.7 兼容的暖桃色 `Multiply` + `Mask` 动态投影部件 |
| 参数动画节奏死板缺乏预备与回弹，或对口型表情单调 | 复播 `.inp` 动画轨道并对比 WAV 语调重音 | 用 `dezirobroso motion-fx -project PROJECT -preset anticipated|bouncy|hair_soft -apply`（MCP `workbench_apply_motion_fx`）叠加二阶弹簧预备/回弹与层级延迟；带配音 WAV 时用 `dezirobroso prosody -wav voice.wav -project PROJECT -apply`（MCP `workbench_choreograph_prosody`）生成 13 通道口型/挑眉/点头/视线/呼吸表演 |
| 手势换图突兀、出现双指重影或手型怪异 | 先跑 `variant audit`，再用 `transition-audit` 扫 24 帧线性过渡 | 先在原稿层修平 `solidity`（消除团块拳）与 `interior_detail`；绑定改用双极参数 `[-1..0..+1]` + 内置 `internal/skeleton` RBF 桥（`RBFBridges` / `CompileRBF`，腕/指尖地标双向对应，或用 `BakeJoint1D`/`BakeJoint2D` 烘焙 DQS 柔性关节）+ 宽幅不透明叠化，复查 `transition-strip.png` |
| AI/代码画出的握持手呈香肠指/梳子指、尺寸缩水、掌心缺块或前臂描边游离 | 跑 `rig-audit -hand-scale`（查 `hand_sausage_fingers` / `hand_swap_shrunk` / `hand_transparent_padding_trap`）并目视检查 `PropRig` 拆层五联板 | 严禁纯代码硬画 2D 动漫握持手：先用 `hand-synth` 核对 3D 固定骨长 FK 与前后遮挡，再提取自然手与道具 1:1 尺度标定图精绘完整握持原画，最后用 `grip-kit -slice-painted`（`gamepad_back` / `mic_front` / `sword_thumb_front`）自动完成暖白高光保护、无棕边扩散、手柄掌心凸包补全与倾斜剑柄中轴拟合拆层 |
| 握持手压扁变形、道具焊死整臂或手腕被袖/衣领吞没 | 跑 `dezirobroso grip-kit -inp model.inp` 检查诊断项 | 改用统一三明治卡槽（`grip_palm_back < HandSocket < grip_fingers_front < grip_thumb_front`）挂载纯道具图（去焊死前臂）；全部基础 `opacity` 保持 `1.0`；由 `grip-kit` 停用指尖 2D 压扁并生成 `Wrist` 联动 `zSort` 抬升通道 |
| 双手持手柄/双持道具滑动脱手，或前臂画成弯曲橡皮管 | 跑 `dezirobroso prop-ik -inp model.inp -prop NODE -mode dual_arm` 检查 `max_grip_error_px` 与 `clamped_frames` | 禁用纯 FK 手动对表和弯曲假前臂；将道具设为主控节点并指定左右握把锚点（`-grip-l`/`-grip-r`），由 2-Bone IK 自动反解左右大臂/肘/腕并烘焙为 `Linear` 参数轨，验收 `zero_slip_verified=true` |
| 下蹲浮脚、鞋底压扁或下蹲与跳跃混在一根滑杆 | 跑 `dezirobroso leg-ik -inp model.inp -mode both -shadow-node ground_shadow` 与 `rig-audit` | 解耦 `BodyCrouch`（双脚钉地 2.5D `+Z` 压缩 + `Ankle.s.y = 1/(Hip.s.y*Knee.s.y)` 反压扁）与四阶段抛物线 `BodyJump`（蓄力蹲→腾空→缓冲→回正），联动 `ground_shadow` 并验收 `foot_pinned_verified=true` |
| 微抖、闪烁或卡顿 | 固定姿势等物理稳定，再做慢转、快转、回正和说话 | 分别核对输入抖动、捕获跳帧、三角形翻折、遮罩与层间切换。记录缺帧时先复录相同输入 |

## 动态链路排查

| 现象 | 根因 | 规范解法 |
| --- | --- | --- |
| 形变网格错位、部件被拉飞 | 用画布尺寸当网格范围，而网格实际覆盖的是部件贴图包围盒 | `dezirobroso inspect -scope motion-bounds -scale N PROJECT` 取 `model_bounds_xywh`，按它铺网格 |
| 动态帧与静态成图整体缩放不一致、四周留边 | 渲染器默认留 3.5% 安全边距 | `inochi-render -fit -width W -height H`，按画布栅格尺寸直接出图，不需要 zoom 校准与亚像素裁切 |
| 部件之间遮挡关系变了 | 运动部件在静态绘制顺序里不是连续区间，而 Inochi 按整块绘制每个部件 | 把同一运动单元拆成若干连续段，各段共用组级支点与同一组参数 |
| 同一参数里后一条形变没生效 | 一个参数内每个部件只允许一条 deformation | 合并成一条 |
| 循环接缝处跳变 | 参数曲线在循环点不连续 | 用线性扫过 + 首尾都归零的通道（如 `opacity` 0→1→0），让循环点不可见 |
| 预览每次渲染结果不同 | Inochi2D 物理驱动跨帧带状态 | 预览关物理（`inochi-render -no-physics`；`painting-replay -motion-physics` 默认关） |
| 打开含高级变形器的 `.inp` 报 `ErrNijiliveNotInstalled` | 模型使用了 `PathDeformer` / `GridDeformer` / `welded` 等 `nijilive-ext` 特性，本地未安装 `dezirobroso-nijilive` sidecar | 检查 `workbench_capabilities` 的 `nijilive_renderer_available` 或按提示构建 sidecar；若需兼容官方 Inochi Session 0.8，请以默认 `-profile stock-inochi-0.8` 导出让 `CompileSkeletonIntoRig` 自动烘焙 |
| 实时骨骼/布料顶点覆写报错，或旋转手臂的肘部随重心滑移振动 | 预编译的 `dezirobroso-inochi` 仍停留在 `DZI4` 协议，或在 `DZI5` 中将世界空间 `hipDrop`/`leanX` 作为部件局部 `VertexOverride` 注入了处于 `ArmRoot`/`Elbow` 旋转父节点下的子部件 | 使用 v0.4.10+ 支持 `DZI5` 的宿主；将全身重心平移放到整个机位/根部，严禁对旋转关节子部件注入世界空间位移，并在渲染前调用 `Model.CheckOverridesForRotatedJoints` 检查 |
| 关键形态出现网格翻折或局部过拉伸 | 人工关键帧推拉过猛或换稿后拓扑变化导致三角翻转/拉伸超标 | 先跑 `dezirobroso mesh-opt -mode arap -project PROJECT [-max-stretch 1.8] -apply`（MCP `workbench_optimize_mesh(mode="arap")`）做 2D ARAP 自动修复，再复查 `rig-audit` |
| 抬臂、转头或耳后露出空白接缝 | 活动部件遮挡边沿未预留延伸底色（或外扩时误把黑描边拖糊） | 用 `dezirobroso mesh-opt -mode bleed -in part.png -out bleed.png -margin 16 [-dir-x F -dir-y F]`（MCP `workbench_optimize_mesh(mode="bleed")`）避开深色描边自动补肉，并按返回的 `offset_dx/offset_dy` 保持世界坐标零漂移 |
| 换稿或换装后旧绑定错位、锚点飞出 | 部件轮廓变宽或顶点数变化导致旧顶点索引失效 | 用 `dezirobroso transfer-rig -old OLD -new NEW -method hybrid -repair-folds=true -apply`（MCP `workbench_transfer_rig`）做 MVC+RBF 无损热迁移并自动重新绑定 `rest_v1` 哈希 |
| 多项缺陷并存（网格翻折 + 碰撞穿模 + 转身重影 + 缺补肉） | 手动逐项修补易遗漏极端组合姿态 | 先跑 `dezirobroso rig-doctor -project PROJECT -fix=false`（MCP `workbench_rig_doctor(..., fix=false)`）全量体检，再加 `-fix=true -heal-arap=true -clamp-collisions=true -fix-ghosting=true [-bleed] -apply` 统一调度修复直至 `clean == true` |
| 多视角转身时出现双影重影、左右镜像反向或官方 v0.8.7 加载崩溃 | 宽幅 `Linear` 交叉淡化落入 `(0.15, 0.85)` 重影带；`SideLeftRig` 缺少 `scale_x=-1`；或在 `.inp` 参数绑定中直接写入了 `"Stepped"`（官方 `binding.d` 仅接受 `Nearest`/`Linear`/`Cubic`） | 用 `dezirobroso turnaround-compile`（MCP `workbench_compile_turnaround`）生成错峰离散切换表（stock 0.8 `.inp` 绑定自动映射 `Stepped → Nearest`）与镜像 `SideLeftRig` 并核对 `AuditHandoffGhosting` 零违规；需补画侧面原稿时先跑 `side-guide` |
| 密集规则网格拖慢实时渲染或关节热点锯齿折痕 | 全图均匀铺密顶点造成刚性区浪费、关节处却分辨率不足 | 运行 `dezirobroso adaptive-remesh -project PROJECT -target-ratio 0.65 -repair-folds=true -apply`（MCP `workbench_adaptive_remesh`）按应变与蒙皮权重梯度自适应加密热点、精简刚性区并保持零翻折与 `rest_v1` 同步 |
| `DZI6` `NodeOverride` `zSort` 翻转无效、影响下一帧或边缘光压暗面部 | 连接了 `< DZI6` 的旧宿主，或在 `puppet.update()` 之后改 `zSort` 未触发排序/未还原基准值；错误地将边缘光叠到内部肤色 | 确认 `Renderer.SupportsDZI6()`（`dezirobroso-inochi` / `dezirobroso-nijilive` 已升至 `DZI6`）；使用 `RenderWithDZI6`（CLI `render-postfx` / MCP `workbench_render_dzi6_postfx`）在 `puppet.update()` 前应用 `zSort` 并在帧末 `scope(exit)` 还原，光效通过 `inochi.SyncLightState` 统一驱动且边缘光仅作用于透明→不透明外轮廓 |
| 长发/丝带/裙摆摆动呈刚体木棍感、左右同步共振或急停漂移不收敛 | 规则矩形网格未沿发束/布料流向布线；单级摆锤缺乏 S 曲线延迟与左右失谐；未经过脉冲响应校验 | 按 `ribbon-mesh` → `physics-preset`（7 套材质预设含多级级联与左右失谐）→ `fold-shading`（曲率伴随阴影/高光）→ `wind-tunnel`（脉冲收敛/回弹/漂移/穿模报告与联系表 PNG）→ `rig-doctor` 流程重构并验证后再导出 `.inp` |
| 商业 S+ 验收缺手部弯曲、VBridger 口型、果冻眼、关节胶囊或多套服装去重 | 未执行 v0.4.40 商业 S+ 绑定升级流程 | 先跑 `tier-audit`（`workbench_audit_commercial_tier`）定位缺项，再按 `tier-audit` → `joint-cap` → `hand-rig` → `vbridger-mouth` → `jelly-eye` → `outfit-packer` → `ribbon-mesh` / `physics-preset` / `fold-shading` / `wind-tunnel` → `rig-doctor` → 导出 `.inp` 逐项补齐并复检 |

## 三项只读检查

### 1. 网格翻折、结构、插值与动态审计（`rig-audit`）

运行 `dezirobroso rig-audit [-sdk -timeline FILE] [-parity-before FILE.inp] [-combo-stress] model.inp`（或无时间线静态扫描 `dezirobroso rig-audit model.inp` / MCP `workbench_audit_rig` 或旧名 `workbench_audit_inochi_rig(artifact="model.inp", sdk=True, timeline=...)`）。v0.4.10 的 `rigreview.AuditReader` 已原生支持 `Cubic`（1D/2D Catmull-Rom）、`Nearest`/`Stepped` 离散关键帧（消除离散切图在线性中点处的误报）、稀疏关键点、`Composite` 与 `MeshGroup`，同时 `inoverify` / `inochi-info` 会回报 `runtime_profile`（`stock-inochi-0.8` 或 `nijilive-ext`）、`required_backend`、`nijilive_features` 及与官方 Inochi Session 0.8 的兼容性告警。v0.4.45 新增 `-parity-before`（拆分一致性，独立命令 `split-parity`）、`-combo-stress`（组合极值压测，独立命令 `combo-stress`）与 12 项 `rigreview` 结构规则。对照 `checked_bindings` 与 `unsupported_bindings`，检查 `at_risk_intervals` / `at_risk_samples` 和最多 32 条 `examples`；启用 `-sdk` 时同时输出 `motion_findings` 与 `swap_findings` 结构诊断（含 `SDKAudit.Backend` 与 `SDKAudit.ProtocolVersion`）：

- **运动轨迹审计（`motion_findings`）**：
  - `FAIL_PHYSICS_CLAMP_PLATEAU`：物理摆件连续多帧撞死在 `±1.0` 限位墙导致卡顿。
  - `FAIL_MOTION_JERK_SPIKE` / `WARN_MOTION_JERK_SPIKE`：二阶加速度突刺（非时间线跳变处出现明显瞬移/抽动）。
  - `FAIL_HAIR_LAYER_SHEAR`：`rear-outer-{side}` 相对 `rear-{side}` 峰值剪切超过 `18px`，导致头发运动出现纸片分层感。
- **结构与遮挡审计（`swap_findings`）**：
  - `FAIL_UNHIDDEN_SIBLING_LIMB` / `FAIL_WIDE_GHOST_CROSSFADE`：换手/换臂未隐藏旧肢体或大位移宽幅半透明叠化产生 X 形双臂重影。
  - `FAIL_HAIRPIN_ELBOW_OVERLAP`：肘/膝关节单轴旋转超过 `140°` 造成折刀式发夹重叠。
  - `FAIL_BARE_ELBOW_NONUNIFORM_SCALE`：双段裸臂的 `ArmRoot`/`Elbow` 节点存在非均匀缩放（`|transform.s.x - transform.s.y| > 0.015`），将圆弧肘关节压成椭圆并在旋转时产生接缝缺口或台阶。
  - `FAIL_SHOULDER_DETACH_SHIFT` / `FAIL_SHOULDER_CLAVICLE_MISMATCH`：手臂局部参数平移肩关节 `ArmRoot` 超过 `12px` 造成肩部方形错位，或露肩 `chest-skin` 锁骨区在手臂局部参数以及躯干全局参数（`Breath`/`呼吸`、`BodyYaw`/`身体左右`、`Chest`/`胸廓`、`HipSway`/`重心`、`BodyY`/`起伏`）下滞后于 `ArmRoot` 超过 `2.5px` 产生肩顶阶梯缺口。
  - `FAIL_UPPER_ARM_SHOULDER_CAP_PINCH` / `FAIL_BARE_UPPER_ARM_IN_FRONT_OF_CHEST`：露肩模型中大臂肩帽区（距 `ArmRoot <= 95` 模型像素）被形变绑定拉扯超过 `6` 模型像素导致肩窝凹陷缺口，或裸大臂静止 `zSort <= chest-skin zSort` 压过胸口皮肤。
  - `FAIL_LIMB_SCALE_SHRINK`：手臂局部参数下同侧 `ArmRoot × Elbow × Wrist` 累乘缩放低于 `0.78×`，导致小臂、手掌与手持道具异常变细。
  - `FAIL_SLEEVE_JOINT_SPLIT` / `FAIL_CUFF_PARENT_MISMATCH` / `FAIL_CUFF_BEHIND_HAND_SWAP` / `FAIL_REST_SLEEVE_OCCLUDES_HAIR`：连续布料袖被硬拆到不同刚性关节、反折内衬与袖身父关节不一致、替换手渲染在前袖口之上，或静止态前袖（计入默认态 `zSort` 偏移）渲染在同侧前发 `long-lock` 之前。
  - `FAIL_BACK_HAIR_ZORDER_INVERTED`：后发填充底块 `rear-interior` 的静止 `zSort` 排在精修后发外帘（`rear-left`/`rear-right`/`rear-outer-*`）之前，导致平涂色块遮盖发丝并出现截断分层。
  - `FAIL_HAIRPIN_PHYSICS_SLIDE` / `FAIL_HAIRPIN_YAW_LAG`：刚性头饰发夹底座（`pin-*`，不含飘带/流苏）在 `SimplePhysics` 参数下发生 `> 0.5px` 滑动，或在 `HeadYaw` 下相对 `temple`/`crown` 锚点滞后超过 `10px`。
  - `FAIL_EYE_SUBPART_BLINK_LEAK`：眨眼或 `笑眼` 将同侧 `iris-*` `opacity` 降至 `0` 时，独立悬浮瞳孔/高光（`eye-pupil-*`/`eye-hi-*`）仍保持 `opacity > 0.05` 导致闭眼残瞳。
  - `FAIL_PROP_OCCLUDED_BY_HAIR` / `FAIL_LIMB_OCCLUDED_BY_HAIR`：按 Inochi2D 有效累加 `zsort` 检测手持道具或同侧承载臂/袖是否被前发（`long-lock`/`temple`/`fringe`）遮挡。
  - `FAIL_EAR_YAW_NO_FORESHORTEN`：`头部左右` 下的耳朵缺少近大远小横向透视压缩（远侧横向跨度 `< 18%` 宽）。
- **16 项 `rigreview` 结构规则（v0.4.45–v0.4.65，`structural_audit`）**：
  - `runtime_compat_stepped`、`runtime_compat_transform_name`、`runtime_compat_zero_opacity`
  - `mouth_double_layer`、`prop_swap_incomplete`、`prop_swap_base_hand_visible`
  - `crouch_foot_lift`、`crouch_shoe_squash`、`leg_bow_rotation`
  - `skirt_updraft_thigh_exposure`、`unmasked_undershadow`、`sleeve_wind_clip`、`hair_root_detachment`
  - `eyefx_visible_when_closed`、`accessory_behind_limb`、`outfit_missing_shoes`

`motion` 按绑定给出局部网格单位的峰值移动和最下排顶点移动。比较 `peak_width_change_pct` 与 `peak_row_span_change_pct`。前者看外框，后者看静止时同一高度的最左、最右顶点在关键姿势里的水平跨度。只在 `horizontal_rows` 大于零时解释后者。网格底排不一定正好位于衣领，用可见标志点复核。不同画风和发型不共用固定比例阈值。

### 2. 换图与动作过渡平滑度检查（`transition-audit`）

针对手势换图、表情差分等连续过渡动画，运行：

```powershell
dezirobroso transition-audit -timeline hand-ramp.json -width 1024 -height 1536 -zoom 1.0 -crop x,y,w,h -out audit-out model.inp
```

或对已渲染的帧目录运行 `dezirobroso transition-audit -frames FRAMES_DIR -crop x,y,w,h -out audit-out`，在 MCP 中则调用 `workbench_transition_audit(artifact="model.inp", timeline="hand-ramp.json", crop=(x, y, w, h))`（或传 `frames_dir`）。报告输出 `smoothness_score` 与三项关键指标，并在 `-out` 目录生成 `transition-audit.json` 与 8 帧等距采样条 `transition-strip.png`：

- `pop_ratio`（`max_step_diff / median_step_diff`）：超过 `2.8×` 触发 `WARN_POP_SPIKE`，超过 `4.0×` 触发 `FAIL_POP_SPIKE`，表示过渡集中在极少数帧内产生突兀跳变。
- `peak_edge_inflation`（过渡期峰值边缘像素 / 端点最大边缘像素）：超过 `1.13×` 触发 `WARN_DOUBLE_CONTOUR`，超过 `1.24×` 触发 `FAIL_DOUBLE_CONTOUR`，表示新旧形态轮廓未对齐而出现双影/重影。
- `min_alpha_ratio`：过渡期最小不透明质量比，跌破 `0.90` 表示叠化出现半透明发虚。

指标全绿后仍须肉眼检查 `transition-strip.png` 中间帧，排查轮廓外侧残影或半透明薄纱感。

### 3. 回放一致性检查（`capture-check`）

运行 `dezirobroso capture-check model.inp capture.json timeline.json` 或调用 `workbench_check_inochi_capture(artifact="model.inp", receipt="capture.json", timeline="timeline.json")`。MCP 路径均在配置的工作区内。录制器应在录制时保存以下字段，用实际输入文件的 SHA-256 和本次录制的计数替换示例值。

```json
{
  "model_sha256": "<model.inp 文件摘要>",
  "timeline_sha256": "<timeline.json 文件摘要>",
  "feed": {"samples": 441},
  "dropped": {"renderSkippedFrames": 0, "outputSkippedFrames": 0}
}
```

检查 `consistent`、`timeline_checked` 和 `issues`。省略时间线时不验证输入摘要。记录只说明文件对应关系和计数，不能证明画面质量或真实时序。用 `workbench_review_motion` 标记透明帧里的接缝和附着点，再看原速视频及中间帧。把模型技术检查、实录结果和用户观感分开报告。
