---
name: dezirobroso-inochi
description: 用 Dezirobroso 制作或修复 Inochi2D 虚拟主播（L2D）直播模型，制作与检查 .dzpet 桌宠、手势切换和连帧图，处理 INP 网格、参数与物理绑定、面捕回放、转头和肢体接缝验收。
---

# Inochi2D 虚拟主播

从已认可的分层原稿制作原生网格、参数绑定和物理节点，交付内含贴图的 `.inp`。用 Inochi Creator 调整绑定，用 Inochi Session 验证直播回放。通过 `dezirobroso capabilities` 或 `workbench_capabilities` 确认可用操作。已有模型可直接从检查环节开始。

## 桌宠动作与换手

- 有现成 .dzpet 时用 `workbench_render_inochi(pet_demo=True)` 保存时间线。INP 可通过 `workbench_import_pet` 指定驱动，再用 `workbench_inspect_inochi` 检查参数。交付桌宠使用 `workbench_export_inochi(target="dzpet")`，另存可编辑 INP（`target="inp"`）时说明桌宠动作控制器需要桌宠包。
- 先看全身，再用 `workbench_render_inochi(strip_frame=..., crop=...)` 检查同一时间线。`strip_frame` 从 1 起，`crop` 为渲染像素 `[左,上,宽,高]`，宽高与 `zoom` 必须匹配原渲染。桌宠演示用 `zoom=0.94`。检查抬手和收手两个方向，核对肩缝、肘心、袖底与衣摆之间的空隙、袖口遮挡和指根位置。
- 上下袖共用肘心，外描边放在两段填色下方，阴影沿布料边缘收窄。手背和掌心需要换图时，在手形较窄的侧转姿态切换，五指与掌心同时显隐，确认垂手时手背朝外。只在手势确实需要时采用换图。
- 结合 `workbench_audit_inochi_rig(sdk=True)` 检查组合动作。网格正常仍可能有断线或阴影穿帮。网格、附着、形状迁移、挂件摆动和局部修复统一使用 `workbench_edit_pet_rig`（`action="mesh"|"attachment"|"shape"|"accessory"|"repair"`），先预览再提交。图集只用于定位，完整回放另验。

## 建模与导出

- 在原稿上标明挂点，补全遮挡区域。确认发根和对应发束处于同一运动链。独立活动的部件检查全行程接缝。
- 用 `workbench_export_inochi(proposal=..., target="inp"|"bundle"|"dzpet", render=True)` 从待提交方案导出并预览试模；保存版本后同样用 `workbench_export_inochi` 选择单模型（`target="inp"`）、直播包（`target="bundle"`）或桌宠包（`target="dzpet"`）。CLI 单模型示例为 `dezirobroso export -format inp -inochi-rig rig.json -out model.inp PROJECT`。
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
- `workbench_sync_inochi_texture` 按配准裁切替换专用 PNG 贴图。用自包含 SVG 时需要 resvg 和原始画布宽度。同步后重渲染相同动作，比较修订前后。离线序列的零跳帧不代表实时直播性能。

## 换图差分与平滑过渡

- **差分原画先过静态审计**：同一部件的多手势/多表情差分优先在 Dezirobroso 工程中用 `variant_group` / `variant_name` 管理，绑定前先通过 `dezirobroso variant audit -out DIR PROJECT`（或 MCP 的 `workbench_variant(action="audit")`）（接口贴合、纯底色差、凸包团块实心度 `solidity`、内部结构线 `interior_detail`、轮廓位移 `contour_dist_p90_px` 均达标）。
- **裸臂与布料泡泡袖分治弯曲**：裸臂应保持大臂与小臂平直骨骼，仅在肘部窄区做解剖学折弯并保留内侧折痕与微尖外肘骨（避免橡皮管 U 形弯），腕部使用与臂身同半径的同心圆帽衔接手部；丝绸/泡泡袖等连续布料不得拆成刚性机械肘关节，主袖与反折内衬（`cuff-reverse`）必须同挂 `ArmRoot` 并共享 100% 一致的连续曲线形变。
- **手持道具遮挡、肩部与深度规范**：手持道具/麦克风及同侧承载小臂或袖身的有效累加 `zsort` 必须位于同侧前发（`long-lock`/`fringe`）之前；有袖衣装须保持「前袖口（更负）→ 手部 → 反折内衬」三层夹层，避免手腕贴在袖口外侧；手臂局部参数对 `ArmRoot` 的肩部平移应控制在 `<= 12px`、肘关节单轴旋转控制在 `<= 135°`（防止肩部方形错位凸起与 `> 140°` 的发夹式折刀重叠）。
- **后发整体柔动与 3D 球面转头/耳朵**：后发内外层应共享主摆动相位（层间相对剪切 `<= 18px`）以消除纸片滑动分层感；`HeadYaw` 须为左右耳配置非对称近大远小透视（远侧耳绕贴颊轴横向压缩 `>= 18%` 并内收至颧骨后方，近耳微展前移）。
- **Inochi2D 透明度与双极参数铁律**：Inochi2D 的 `opacity` 参数绑定为**乘法关系**，差分 `Part` 自身的基础 `opacity` 必须保持 `1.0`（设为 `0.0` 会导致永远不可见），由参数曲线在静止态归零。三态手势（如 `fist <-> default <-> wave`）采用双极参数 `[-1..0..+1]`，避免 `0..1..2` 经过中间态时闪过第三种手势。
- **地标对应形变桥 + 宽幅不透明叠化**：单靠几帧硬切或通用扇形形变极易产生跳变峰与双手指重影。应以手腕固定锚点 + 各指尖对应地标构造双向高斯 RBF（或等效对应形变桥），让 `default` 与目标手势在过渡段轨迹重合；将目标层 `zsort` 置前，采用 Porter-Duff 宽幅不透明叠化（旧层保持 `1.0` 直到目标层覆盖充分后再淡出，全程 `max(alpha_old, alpha_new) ≈ 1.0`），最后用 `dezirobroso transition-audit`（或 MCP 的 `workbench_transition_audit`）实测验收。

## 验收与排查

检查网格、处理异常或验收交付时读[修复方法和回放记录格式](references/inochi-review.md)。用 `workbench_audit_inochi_rig`（或 `dezirobroso rig-audit -sdk -timeline FILE MODEL.inp`）检查 INP（含三角形翻折、物理夹紧卡顿 `FAIL_PHYSICS_CLAMP_PLATEAU`、后发层间剪切 `FAIL_HAIR_LAYER_SHEAR`、发夹式弯肘 `FAIL_HAIRPIN_ELBOW_OVERLAP`、肩部大幅错位 `FAIL_SHOULDER_DETACH_SHIFT`、布料袖硬拆关节/袖口脱节 `FAIL_SLEEVE_JOINT_SPLIT` / `FAIL_CUFF_PARENT_MISMATCH` / `FAIL_CUFF_BEHIND_HAND_SWAP`、道具与承载臂被前发遮挡 `FAIL_PROP_OCCLUDED_BY_HAIR` / `FAIL_LIMB_OCCLUDED_BY_HAIR` 以及转头耳朵无透视压缩 `FAIL_EAR_YAW_NO_FORESHORTEN`）；有换图/手势差分过渡时用 `workbench_transition_audit`（或 `dezirobroso transition-audit -timeline FILE -width 1024 -height 1536 -zoom 1.0 -crop x,y,w,h -out DIR MODEL.inp`）审计帧间跳变峰 `pop_ratio`、双影边缘膨胀 `peak_edge_inflation`、最小透明度 `min_alpha_ratio` 并肉眼复核 8 帧 `transition-strip.png`。有回放记录时用 `workbench_check_inochi_capture` 核对文件与跳帧。

- 固定输入、取景和分辨率，从实际播放器获取透明帧。用同一段动作对照旧版和新版。检查静止、左右转头、眨眼、说话、衣物运动和回正，覆盖中间帧与组合动作。
- 原尺寸对照眼唇边缘，叠加转头、半闭眼与闭眼检查虹膜和睫毛残线。站姿还要用全身镜头核对领口、胸衣、腿脚和裙摆，关闭独立风力后检查急停回摆与腰部连接。
- 按播放顺序把透明帧传给 `workbench_review_motion`。用 `regions` 指定接缝，用 `attachments` 跟踪连接两侧。复看间歇性告警和低置信匹配，报告实际使用的播放器、输入、测试范围、跳过项和待确认的观感。
