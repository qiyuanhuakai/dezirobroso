---
name: dezirobroso
description: 使用 Dezirobroso 管理绘画工程、临摹参考、诊断线稿与风格、编辑分层原稿、拆分 OpenRaster（ORA），以及生成绘画回放时间线与导出过程视频。也用于查找工作台功能和选择专项流程。
---

# 分层绘画与参考临摹（v0.4.31）

通过 `dezirobroso capabilities` 或 `workbench_capabilities` 核对当前版本（`v0.4.31`，共 63 项 MCP 工具，含 16 项 Inochi2D/桌宠工具、5 项 v0.4.20 跨域创作升级工具、6 项 v0.4.30 2D 动作/动态投影/防穿模创新工具、6 项 v0.4.31 多视角转身/DZI6/自适应重构/自愈体检工具、`nijilive_renderer_available` 检测、v0.4.25 八大绘画工具能力标志、v0.4.30 能力标志 `motion_fx`、`head_turn_25d`、`cast_shadows`、`prosody_choreograph`、`motion_retarget`、`collision_2d`、`multi_rig_presets`，以及 v0.4.31 能力标志 `turnaround_compile`、`side_guide`、`correspondent_mesh`、`dzi6_postfx`、`adaptive_remesh` 与 `rig_doctor`）的能力和输入限制。工程操作、几何/明度/剪影检查、参考诊断、自动绑定与多目标导出、多套装预设（`rig_presets` / `export -rig-preset`）、v0.4.20 法线/无损换装迁移/像素编译/ARAP 补肉/沸腾线特效、v0.4.25 完整 2D 绘画原语与 5 项新编辑操作、v0.4.30 六大动作与 Live2D 创新工作流、v0.4.31 多视角转身与 `DZI6` 协同增强、绘画回放和 ORA 命令见[操作示例](references/workflows.md)。

## 从参考到可编辑原稿

1. 检查工程版本、图层顺序、可见性与几何/明度/剪影诊断：`dezirobroso inspect -scope geometry`（`workbench_inspect(..., include_geometry=True)`）获取精确包围盒与质心；`dezirobroso inspect -scope value [-out value.png]`（`include_value_check=True`）核对 Rec.709 明暗三段占比与值域分离度；`dezirobroso inspect -scope silhouette [-out sil.png] [-dual-bg-out dual.png] [-layers ID,...]`（`include_silhouette=True`）检查剪影可读性与黑白双底半透明杂边风险。用拾取工具（`dezirobroso pick -sample-color [-sample-radius 0..16]` 或 MCP 的 `workbench_pick(..., sample_color=True, sample_radius=...)`）同时确认该位置由哪些笔画/形状构成，并作为吸管采样精确像素及邻域均色。
2. 对齐原图与画布，按构图、结构、线稿、底色、细节依次推进。临摹时把参考图留在对照视图中，可用 `dezirobroso ref-audit -ref REFERENCE.png -out DIR [-propose req.json] PROJECT`（或 MCP 的 `workbench_ref_audit`）按图层可见区域审计 ΔE / IoU、排查遮挡泄露、后发外缘裸露平涂色块（`flat_color_slab`）与锯齿/镂空缺陷并生成遮挡安全的调色提案，检查交付合成图是否混入参考像素。
3. 上色前按目标输出尺寸检查线稿。分别诊断缺失的结构、笔触疏密与粗细、配色和阴影。复杂区域先局部复查，再回到全图确认风格一致。
4. 按独立编辑或运动需求分层。要活动的部件需补画遮挡区，保留连接处的重叠。核对当前版本和候选预览，检查修改区域及周围接缝，再提交已通过检查的改动。
5. 保留原稿和旧版本。导出到新路径，读回图层顺序、画布尺寸、透明度，并比较合成结果。

## 绘画原语与图层合成

- **四类渐变、色彩空间（含 `pigment`）与调色板令牌**：用 `Mark.gradient`（`linear`/`radial`/`conic`/`mesh`，其中 `conic` 支持 `angle_degrees`，`mesh` 支持 2–16 个带权重 `points`，`pressure_stroke` 支持 `along_stroke: true` 沿弧长渐变）绘制顺滑明暗、色环与多点柔彩；`Brief`、`Layer`、`LayerGroup` 与 `Gradient` 支持 `color_space`（`srgb`/`linear`/`oklab`/`pigment`，其中 `pigment` 采用 Kubelka-Munk 物理减色混色）；在 `brief.palette` 定义主色令牌并在笔画、渐变、网格点、渐变映射、图案前景/背景、图层效果与符号实例 `tint` 中引用 `"$token"`，全局换色时通过 `set_palette_color` 一次同步全部关联元素。
- **16 种混合模式、级联剪贴、自动色线、嵌套图层组、蒙版与 11 种非破坏性效果**：笔画与图层均支持 16 种混合模式（原有 12 种 `normal`/`multiply`/`screen`/`overlay`/`soft-light`/`hard-light`/`add`/`darken`/`lighten`/`color-dodge`/`color-burn`/`erase` + v0.4.25 新增 4 种 W3C 非分离 HSL 模式 `hue`/`saturation`/`color`/`luminosity`）；阴影层优先用 `multiply`，高光/氛围层用 `screen`/`add`/`overlay`，局部换色/明度锁定可用 `hue`/`color`/`luminosity`。连续 `clip_to_below` 图层自动级联共享最近底层蒙版；`Layer`/`LayerGroup` 支持 `lineart_tint`（`sample_radius_px`/`darken`/`saturation_boost`/`hue_shift_deg`/`strength`）按下方填色自动生成和谐色线。支持最多 8 层嵌套的 `groups` / `LayerGroup`（导出 ORA `<stack>` 与 PSD 文件夹，父组隐藏时自动跳过子层），以及可挂在标记、图层和图层组上的柔边/渐变/羽化/反向蒙版（`mask`：`linear`/`radial`/`shape`、`feather_px`、`invert`）、非破坏性调色（`color_adjust`：`levels` → `curves` → `temperature`/`hue_deg`/`saturation`/`lightness`/`contrast` → `gradient_map`/`gradient_map_strength`/`gradient_map_space`）与 11 种效果（`effects`：`drop-shadow`/`outer-glow`/`outline` + v0.4.25 新增 `inner-shadow`/`inner-glow`/`bloom`/`light-wrap`/`motion-blur`/`radial-blur`/`chromatic-aberration`/`wet-edge`，最多 8 项）。固定处理顺序为 `BlurRadius` → `Texture` → `ColorAdjust` → `LineartTint` → `Symmetry` → `Warp` → `Mask` → `Effects` → `ClipToBelow`（级联栈）→ `Opacity`/`BlendMode`/`ColorSpace` 合成。SVG `strict-vector` 仅允许纯矢量（含纯矢量 `Text` 含 CJK/竖排/路径文字、`Speedlines` 速度线与无着色纯矢量 `Symbol`），涉及栅格化特性（`smudge`、`pattern`、`stamp_symbol`/`stamp_image`、`lineart_tint`、`symmetry`、`warp`、`along_stroke`、`conic`/`mesh`/非 `srgb` 渐变、`pigment`/`oklab`/`linear` 色彩空间、`mask`、`color_adjust`、`effects`、`image`、着色或含位图的 `symbol`、`erase`）时返回 `E_SVG_RASTER_REQUIRED`，须改用 `hybrid` 就地栅格化。
- **基础图形、圆弧路径、2D 路径布尔、闭口油漆桶与扩展描边**：路径语法原生支持 SVG 椭圆弧命令 `A rx ry rot large-arc sweep x y`（确定性转为三次贝塞尔）；形状支持声明式 `Shape.primitive`（`rect`/`circle`/`ellipse`/`polygon`/`star`，`sides` 3–64）自动编译为闭合路径；通过 `boolean_path` 支持 `union`/`subtract`/`intersect`/`xor` 2D 路径布尔运算；v0.4.25 新增 `flood_fill`（参考线稿形态学闭口 `gap_close_px` 0–16 px + 扩缩 `expand_px` -4–8 px + Marching Squares 闭合轮廓提取）与 `expand_stroke`（将普通/虚线或压感描边转为闭合多边形轮廓）。
- **预裁切柔边、程序化质感、湿画涂抹、自定义印章干刷、图案/速度线与收尖交叉排线**：腮红、环境反射与柔影用 `blur_radius_px`（0–128 px）；纸纹或网点阴影用确定性 `texture`（`paper-grain`/`noise`/`halftone`）；`Mark.smudge`（`path`/`radius_px`/`strength`/`spacing_px`/`hardness`/`charge`/`pressure_width`）实现确定性湿画混涂；`dry_brush` 支持沿路径散布 `dry-path.v1`（上限 `8192` 粒）及自定义印章笔尖 `stamp_symbol`/`stamp_image`；`Mark.pattern` 支持 7 类无缝平铺（`dots`/`stripes`/`checker`/`crosshatch`/`screentone`/`symbol`/`image`）；`Mark.speedlines`（`focus`/`parallel`）生成纯矢量漫画速度线；排线支持起止收尖（`taper_start`/`taper_end`）与交叉排线（`cross_angle_degrees`/`cross_spacing_px`）。
- **笔触、压感透明度、镂空、多裁剪、实时对称与透视/网格变形**：描边支持 `stroke_cap`、`stroke_join`、`stroke_dash` 与最高 `128 px` 线宽；书法与丝带笔触可用扁头压感画笔 `pressure-flat.v1`；`pressure_stroke` 支持压感透明度映射（`opacity_pressure`/`opacity_min`/`opacity_curve`）、沿弧长渐变（`gradient.along_stroke`）及 `pattern`/`texture` 叠加；带孔洞轮廓用 `fill_rule: "evenodd"`，复杂交集区域用 `clips`（最多 8 个形状求交）；标记/图层/图层组支持实时 `symmetry`（`horizontal`/`vertical`/`radial` 2–24 折，并用 `split_symmetry` 拆分独立左右层适配 Inochi2D `.inp`）与 `warp`（`perspective` 四角透视与 `lattice` 2×2–8×8 双三次网格变形，并用 `warp_layer` 设置或破坏性烘焙）。
- **可复用符号、CJK/竖排/路径纯 Go 矢量文字与嵌入位图**：通过 `symbols` 与 `Mark.symbol` 定义和散布多实例符号（最多 512 实例，支持缩放、旋转、不透明度与 `tint`）；`Mark.text` 支持内置字体 `sans`/`bold`/`mono`、系统字体 `cjk-sans`/`cjk-serif` 与本地 `.ttf`/`.ttc` 路径（`font_file`），支持竖排（`vertical: true`）与沿路径/形状弯曲排布（`follow_path`/`follow_shape`），全部编译为闭合贝塞尔路径并原生通过 `strict-vector` SVG；`Mark.image` 支持嵌入 Base64 位图（`bilinear`/`nearest` 滤波、旋转与缩放）。
- **结构与样式修订**：`plan` / `preview` / `commit` 与 MCP 支持全部原有操作、v0.4.15 10 项操作（`transform_layer`、`boolean_path`、`add_group`、`remove_group`、`set_group_style`、`set_layer_group`、`set_color_adjust`、`set_effects`、`add_symbol`、`remove_symbol`）以及 **v0.4.25 新增 5 项原子编辑操作**：`flood_fill`、`expand_stroke`、`warp_layer`、`split_symmetry` 与 `set_lineart_tint`（详细字段见[操作示例](references/workflows.md)）。

## 原生换图差分与一致性审计

1. 需要多手势、多表情或配件替换时，在同一工程内用 `add_layer` 或 `set_layer_variant` 为备选层标记 `variant_group` 与 `variant_name`（默认形态为 `default`），不要另建副本工程。导出 SVG 时自动写入 `data-variant-group` / `data-variant-name`，可用 `dezirobroso export -format png|svg|ora -variant GROUP=NAME,... -out FILE PROJECT` 导出任意差分组合。
2. 新绘差分后先用 `dezirobroso variant list PROJECT` 与 `dezirobroso variant sheet -out sheet.png PROJECT` 总览，再用 `dezirobroso variant audit -out DIR PROJECT`（或 MCP 的 `workbench_variant`）做量化审计：
   - **接口与比例**：核对腕口/颈口等衔接区的 `socket_iou`、`socket_edge_shift_px` 与活跃区宽/面积比，避免换图后粗细突变或脱节。
   - **质感与肤色**：核对剔除线稿后的纯底色差 `base_color_delta_rgb`、明度中位数与阴影面积比，确保与原画底色、赛璐珞明暗层次一致。
   - **形态真实度与过渡友好度**：检查凸包实心度 `solidity`（防范握拳等紧缩手型画成无凹凸的团块/馒头）、内部结构线密度 `interior_detail`（防范缺少指缝与折痕）以及 `contour_dist_p90_px`（控制轮廓位移幅度以便后续无缝过渡），并复核四列诊断图 `variant-audit-board.png`。

## 绘画回放

1. `init`、`commit` 与 `restore` 会自动向工程的 `timeline/history.jsonl` 追加操作记录，不改变原稿像素或版本哈希。
2. 按需选择回放模式：`composed` 按「辅助线 → 焦点优先线稿 → 底色 → 阴影 → 高光完稿」编排单版绘画过程；`history` 还原真实编辑与删改历史；`revision` 逐版对比演进。
3. 可先生成并按需调整 `painting-timeline.json`（可附带阶段 cue 表，以及 `-explode` 画完后 2.5D 拆层爆炸尾声），抽帧核对关键进度，确认完稿帧与最终成稿像素一致，再导出 MP4（需要 PATH 中有 FFmpeg）。
4. 节奏不理想时用 `-phase-duration id=8s` 钉住某个步骤的时长、`-phase-merge a+b` 把相邻步骤合成一个阶段、`-auto-compress` 自动压缩不显眼的步骤；`generate` 的 JSON 摘要会回显每阶段时长。
5. 需要配乐时用 `painting-soundtrack synth`（或 MCP 的 `workbench_soundtrack`）按同一份时间线合成（改时间线必须重新合成），或 `painting-replay -music FILE`（MCP `workbench_replay_export(..., music=...)`）导出后直接混流。

## v0.4.20 跨域创作升级

- **2.5D 法线/凹凸贴图与二次元安全重打光预览**：`dezirobroso normal-map -project DIR_OR_PLAN [-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-relight] [-light-mode anime|rim_only|physical] [-double-shadow-guard F] [-silhouette-weight F] [-local-relief F] [-rim-strength F] [-cel-steps N] [-variant GROUP=NAME,...] [-rig FILE.json] [-include-hidden] -out DIR_OR_PNG`（MCP `workbench_generate_normal_map`），以及 `export -format inp -auto-normal [-normal-profile P] [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome] [-normal-strength F]`（MCP `workbench_export_inochi(..., auto_normal_map=True)`）直接生成并嵌入 `.inp` `TEX_SECT` 槽位 2（`BumpPNG`）。默认针对已上色二次元原画优化：`light_mode=anime`（暖环境 `[0.84, 0.80, 0.82]`、暖桃阴影与 `double_shadow_guard=0.75` 防二次压暗发脏）、`mode=composite`（整体外轮廓融合消除气球接缝）、`face_mode=flat`（正面平坦保护脸/眼/虹膜/腮红/口 + 受光侧轮廓光），并自动跳过隐藏层/组、`alternate` 差分与默认 `opacity=0` 替换件（回报 `skipped_hidden_parts`）。
- **矢量换稿/换装无损绑定迁移**：`dezirobroso transfer-rig -old OLD -new NEW [-method hybrid|mvc|rbf] [-repair-folds=true] [-out-rig FILE.json] [-apply]`（MCP `workbench_transfer_rig`），通过 MVC + 薄板样条 RBF 将旧版网格形变、骨骼权重与布料锚点无损迁移至新版拓扑或加宽衣袖。
- **语义矢量/骨骼直出纯净像素场景**：`dezirobroso pixel-compile -project DIR_OR_PLAN -width N -height N -out DIR [-max-colors N] [-clean-outline=true] [-remove-orphans=true] [-auto-outline] [-dither F] [-aseprite=true] [-frames N]`（MCP `workbench_compile_pixel`），以 OKLab 锁色输出 `dezirobroso-pixel-scene-v1` 与分层 `.aseprite`。
- **2D ARAP 网格自愈与关节自动补肉**：`dezirobroso mesh-opt -mode arap|bleed ...`（MCP `workbench_optimize_mesh`），支持一键 ARAP 消除翻折与过拉伸，以及避开深色描边的方向性/全向遮挡补肉。
- **手绘沸腾线（一拍二/三）与矢量笔触生长 VFX**：`dezirobroso stroke-vfx -mode boil|growth|bake-boil -project DIR_OR_PLAN ...`（MCP `workbench_stroke_vfx`），既可渲染沸腾线与笔触生长预览帧，也可将阶梯式 `Boil::Phase` 与 `line_boil` 循环直接烘焙进 `InochiRig`。

## v0.4.30 2D 动作、动态投影与 Live2D 创新引擎

- **二阶弹簧次级运动与层级跟随（`motion-fx`）**：`dezirobroso motion-fx -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-preset snappy|bouncy|heavy|anticipated|hair_soft] [-f F] [-zeta F] [-r F] [-delay F] [-gain F] [-fps F] [-anims a,b] [-out-rig FILE.json] [-apply]`（MCP `workbench_apply_motion_fx`），为 `.inp` 动画曲线叠加预备动作（`R < 0`）、欠阻尼回弹与层级跟随延迟。
- **2.5D 伪三维转头网格综合（`head-turn`）**：`dezirobroso head-turn -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-max-yaw F] [-max-pitch F] [-max-roll F] [-cols N] [-rows N] [-include-roll] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`（MCP `workbench_synthesize_head_turn`），自动生成耦合二维 `Head::YawPitch`（3×3/5×5）形变网格、近大远小耳部透视与 `zSort` 遮挡翻转轨道。
- **二次元动态自阴影/投影编译（`cast-shadow`）**：`dezirobroso cast-shadow -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-auto=true] [-blur N] [-opacity F] [-light-x F -light-y F] [-preview OUT.png] [-out-rig FILE.json] [-apply]`（MCP `workbench_compile_cast_shadows`），自动构建刘海→脸、头→颈、颈→胸暖色正片叠底（`Multiply` + 原生 `Mask`）动态投影，100% 兼容官方 Inochi2D v0.8.7。
- **声学韵律直出多通道表演（`prosody`）**：`dezirobroso prosody -wav IN.wav -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-anim NAME] [-mode auto|speech|music] [-fps F] [-expressiveness F] [-seed N] [-out-rig FILE.json] [-apply]`（MCP `workbench_choreograph_prosody`），从 WAV 自动提取 YIN 基频、重音峰值、呼吸停顿与节拍 BPM，一步生成 13 通道口型/挑眉/点头/眨眼/视线/呼吸动画。
- **跨比例 2D 动作重定向与内置动作库（`retarget`）**：`dezirobroso retarget [-list-presets] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] (-preset NAME | -ir FILE.json) [-out-rig FILE.json] [-apply]]`（MCP `workbench_retarget_motion`），内置 8 套规范化动作预设并自动缩放 IK 臂/腿长与锁脚。
- **2D 防穿模碰撞体检与摆幅钳制（`collision-check`）**：`dezirobroso collision-check -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-clamp] [-radius F] [-swing-deg F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]`（MCP `workbench_audit_collisions`），按部位包围盒自动构建头/颈/肩/躯干胶囊碰撞场，量化审计摆件穿模并在启用 `-clamp` 时自动钳制物理增益至零穿模安全角。
- **单工程多套装绑定预设（`rig_presets`）**：在同一工程内通过 `set_rig_preset` / `remove_rig_preset` 维护多套服装/造型预设（控制图层组/差分可见性与继承式 `InochiRig`），导出时用 `export -rig-preset NAME`（MCP `rig_preset` 参数）直接切换输出。

## v0.4.31 多视角转身绑定、`DZI6` 零冲突后效与自愈体检

- **多视角转身绑定编译（`turnaround-compile`）**：`dezirobroso turnaround-compile -front DIR_OR_PLAN [-front-rev ID] [-side DIR_OR_PLAN] [-side-rev ID] [-front-rig FILE.json] [-side-rig FILE.json] [-handoff-yaw F] [-spread F] [-mirror-left=true] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-out-inp FILE.inp] [-apply]`（MCP `workbench_compile_turnaround`），组合正面/右侧面并镜像 `SideLeftRig`（`scale_x=-1`），生成错峰离散切换表（stock 0.8 `.inp` 参数绑定自动映射 `Stepped → Nearest` 避免运行时断言）与跨视角共享参数总线，执行重影审计。
- **侧面解剖投影参考图（`side-guide`）**：`dezirobroso side-guide -project DIR_OR_PLAN [-rev ID] [-facing right|left] [-roles LAYER=ROLE,...] [-out-png FILE.png] [-out-json FILE.json]`（MCP `workbench_generate_side_guide`），输出严格对齐正面解剖 Y 高度的 2.5D 侧视轮廓块面、水平基准线与 `$token` 色板参考图。
- **同构对应网格与连续视角 Morph（`correspondent-mesh`）**：`dezirobroso correspondent-mesh -src DIR_OR_PLAN [-src-rev ID] -dst DIR_OR_PLAN [-dst-rev ID] -src-part ID -dst-part ID [-morph-t F] [-width N] [-height N] [-cage-samples N] [-out-json FILE.json] [-out-preview FILE.png]`（MCP `workbench_build_correspondent_mesh`），通过 MVC+RBF 与 ARAP 构造拓扑完全一致、零翻折的跨视角网格对并渲染连续 View Morph 预览帧。
- **应变热点自适应重构网格（`adaptive-remesh`）**：`dezirobroso adaptive-remesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-target-ratio F] [-parts ID,...] [-repair-folds=true] [-out-rig FILE.json] [-apply]`（MCP `workbench_adaptive_remesh`），按形变 Green-Lagrange 应变与骨骼权重梯度加密关键区、稀疏刚性区，并通过 `rigtransfer` 无损迁移形变与蒙皮。
- **多角度全自动扫查与自愈（`rig-doctor`）**：`dezirobroso rig-doctor -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-fix=true] [-heal-arap=true] [-clamp-collisions=true] [-bleed] [-bleed-margin N] [-fix-ghosting=true] [-out-rig FILE.json] [-apply]`（MCP `workbench_rig_doctor`），统一调度 ARAP 翻折/过拉伸修复、碰撞摆幅钳制、转身重影修复与可选关节自动补肉。
- **`DZI6` 零冲突后效与动态 `zSort` 渲染（`render-postfx`）**：`dezirobroso render-postfx -model IN.inp -out OUT.png [-width N] [-height N] [-rim-strength F] [-rim-width F] [-light-x F] [-light-y F] [-rim-color #RRGGBB] [-bloom-strength F] [-bloom-threshold F] [-bloom-radius F] [-fxaa F] [-zsort UUID=VAL,...]`（MCP `workbench_render_dzi6_postfx`），双后端（`dezirobroso-inochi` / `dezirobroso-nijilive`）统一升级至 `DZI6`，通过 `LightState` 总线协同 `DisplayLightController` 环境染色、`castshadow` 正片叠底遮罩投影与 `DZI6` 仅外轮廓边缘光 / 高阈值辉光 / 可选 FXAA（零着色器冲突、不压暗面部肤色）。

## 专项任务

安装了配套入口时，可回放绘画过程与 2.5D 拆层爆炸视频母带使用 `$dezirobroso-replay`。结合 MyGo Render（矢量动态片头/色卡/划像对比/装裱片尾）与 GoCut（节拍卡点、运镜特写、变速与多轨剪辑导出）制作高质量展示成片使用 `$dezirobroso-edit`。按时间线合成程序化配乐/无调性拟音轨（`foley`）、与外部纯音乐双轨混合（`mix`）或带配乐导出使用 `$dezirobroso-soundtrack`。像素网格、Aseprite 和逐帧动画使用 `$dezirobroso-pixel`。L2D、虚拟主播或直播模型使用 `$dezirobroso-inochi`，按 Inochi2D 三层架构（支持 PSD/工程 `auto-rig`、内置 `internal/skeleton` 2D 骨骼/RBF、双后端 `stock-inochi-0.8` / `nijilive-ext`）交付内含贴图的 `.inp`，或从同一工程多目标导出 `.dzpet`、Spine 4.x（`-format spine`）与 Godot 4（`-format godot`）。制作与调校 `.dzpet` 桌宠使用 `$dezirobroso-pet`。跨任务时保留同一原稿版本和部件名称。仅安装本入口时，可从能力列表查询相应命令。
