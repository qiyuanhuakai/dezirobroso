# Dezirobroso v0.4.45 · 工具整合、一致性审计与商业绑定深化文档

本文档记录 `v0.4.45` 的核心升级内容：将 MCP 工具面精简整合为 **40 个统一工具**（支持 `--profile all` / `live2d` / `pixel` 按场景加载，同时通过 `legacyHandlers` 静默兼容全部 **73 个历史工具名**），新增 5 个 CLI 子命令与 3 个增强子命令，深化 `v0.4.40` 四大商业级绑定编译器，并引入 12 条结构审计规则（`structural_issues`）。`ServerVersion = "0.4.45"`，全部产物严格兼容官方 Inochi2D v0.8.7（`stock-inochi-0.8`），保持纯 Go 零 CGO 实现。

能力标志（`workbench_capabilities` 顶层与 `engine` 均返回 `true`）：

- `split_parity`
- `combo_stress`
- `rig_mirror`
- `corner_synth`
- `part_inpaint`
- `structural_audit`
- `outfit_merge_inp`
- `mcp_profiles`
- `grip_kit`
- `prop_ik`
- `leg_ik`
- `contact_seam_audit`
- `anatomical_rom_guard`
- `grasp_taxonomy`
- `ballistic_jump`

---

## 1. 新增 5 个 CLI 子命令

### 1.1 拆件前后一致性审计（`split-parity`）

对比拆件/改稿前后两份 `.inp` 模型（及可选静态参考 PNG）的结构、贴图、节点与渲染一致性，防止拆层引入漏图、偏位或 alpha 差异：

- CLI：`dezirobroso split-parity -before BEFORE.inp -after AFTER.inp [-before-png A.png -after-png B.png] [-out-json FILE.json]`
- MCP：`workbench_audit_rig(checks=["split_parity"], parity_before="BEFORE.inp", artifact="AFTER.inp")`

### 1.2 多参数组合极限压力测试（`combo-stress`）

在参数极限组合下检测网格面积塌缩/翻折与叠加位移爆炸，并可导出用于回放复核的时间线：

- CLI：`dezirobroso combo-stress -model IN.inp [-max-combos N] [-min-area F] [-max-disp F] [-out-json FILE.json] [-out-timeline FILE.json]`
- MCP：`workbench_audit_rig(checks=["combo_stress"], artifact="IN.inp", max_combos=32, min_area=0.02, max_disp=180.0)`

### 1.3 左右对称绑定镜像（`rig-mirror`）

将单侧已完成的参数形变、绑定通道与摆锤物理镜像至对侧，可选频率失谐（`detune_ratio`）避免机械对称：

- CLI：`dezirobroso rig-mirror -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-dir left_to_right|right_to_left] [-detune F] [-out-rig FILE.json] [-apply]`
- MCP：`workbench_rig_mirror` — 必填 `project`；可选 `revision`、`rig`、`direction`、`detune_ratio`、`out_rig`、`commit`。

### 1.4 2D 参数四角形变合成（`corner-synth`）

为双轴参数（如 `Head::YawPitch`）自动合成缺失的四个对角线关键点形变，支持阻尼系数与保留已有手工关键点：

- CLI：`dezirobroso corner-synth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-params P1,P2] [-damping F] [-preserve-existing] [-out-rig FILE.json] [-apply]`
- MCP：`workbench_corner_synth` — 必填 `project`；可选 `revision`、`rig`、`params`、`damping`、`preserve_existing`、`out_rig`、`commit`。

### 1.5 被遮挡部件纯底色补肉修补（`part-inpaint`）

对被上层遮挡的部件执行外扩底色修补（默认避开深色线稿采样），可输出修补后贴图与叠加诊断图：

- CLI：`dezirobroso part-inpaint (-in BASE.png [-occluder MASK.png] | -project DIR_OR_PLAN [-rev ID] -part ID [-occluder-part ID]) [-expand N] [-no-exclude-dark] -out FILE.png [-out-overlay FILE.png]`
- MCP：`workbench_part_inpaint` — 传入 `input_png`（可选 `occluder_png`）或 `project` + `part_id`（可选 `occluder_part_id`）；可选 `revision`、`expand_px`、`exclude_dark`、`out`、`out_overlay`。

---

## 2. 升级 3 个既有 CLI 子命令

### 2.1 `rig-audit`：12 条结构审计规则与联合审计开关

`rig-audit` 新增输出 `structural_issues`，并支持 `-parity-before FILE.inp` 与 `-combo-stress` 参数直接串联一致性与组合压力测试。12 条内置规则如下：

| 规则 ID | 说明 |
| --- | --- |
| `mouth_double_layer` | 口型双层残留/重影风险 |
| `prop_swap_incomplete` | 道具替换变体不完整 |
| `crouch_foot_lift` | 下蹲动作脚部离地漂浮 |
| `crouch_shoe_squash` | 下蹲动作鞋底过度压扁 |
| `leg_bow_rotation` | 腿部剪切/弯曲时错误刚体旋转 |
| `skirt_updraft_thigh_exposure` | 裙摆上扬导致大腿穿帮暴露 |
| `unmasked_undershadow` | 投影阴影缺少遮罩裁剪 |
| `sleeve_wind_clip` | 衣袖受风摆动穿模 |
| `hair_root_detachment` | 发根与头部脱离 |
| `runtime_compat_stepped` | 运行时 `Stepped` 插值兼容性风险 |
| `runtime_compat_transform_name` | 运行时变换通道命名兼容性风险 |
| `runtime_compat_zero_opacity` | 运行时零不透明度部件/通道兼容性风险 |

### 2.2 `outfit-packer`：真实 `.inp` 合并与 MaxRects 图集紧凑重排

新增多 `.inp` 真实合并与 MaxRects 图集重排能力：

- `-merge-inps NAME=A.inp,NAME2=B.inp -out-inp MERGED.inp`（MCP：`workbench_pack_outfits` 传入 `merge_inps` 与 `out_inp`）
- `-compact-atlas -out-inp OUT.inp [-atlas-size N] [-atlas-pad N]`（MCP：`workbench_pack_outfits` 传入 `compact_atlas=true`、`inp`、`out_inp`，可选 `atlas_size`、`atlas_pad`）

### 2.3 `auto-rig`：分级自动绑定预设

新增 `-tier standard|s|s_plus`（MCP：`workbench_auto_rig_inochi` 传入 `tier`），按交付等级自动编排绑定管线。

### 2.4 握持与闭链 IK 专用命令（`grip-kit`、`prop-ik`、`leg-ik`）

纯 Go（`CGO_ENABLED=0`）原生 `.inp` 握持与闭链 IK 求解/烘焙工具，保持官方 Inochi2D v0.8.7 兼容，统一挂接至 `workbench_compile_rig_part`（`part_type="grip_kit"|"prop_ik"|"leg_ik"`），同时通过 `legacyHandlers` 静默兼容 `workbench_build_grip_kit`、`workbench_solve_prop_ik` 与 `workbench_solve_leg_ik`：

- **通用三明治握持手与 `zSort` 修复（`grip-kit`）**：
  `dezirobroso grip-kit -inp IN.inp [-side left|right|both] [-param NAME] [-prop NODE] [-fix-opacity=true] [-lift-zsort=true] [-fix-squash=true] [-out-inp OUT.inp] [-out-json FILE.json]`
  MCP：`workbench_compile_rig_part(part_type="grip_kit", ...)`（旧别名：`workbench_build_grip_kit`）
- **单/双手道具闭链 IK 求解与烘焙（`prop-ik`）**：
  `dezirobroso prop-ik -inp IN.inp -prop NODE [-mode dual_arm|one_hand] [-preset gamepad_play|sword_flourish|mic_sway|cup_sip|two_hand_slash] [-traj FILE.json] [-grip-l X,Y] [-grip-r X,Y] [-amp F] [-param NAME] [-out-inp OUT.inp] [-out-json FILE.json]`
  MCP：`workbench_compile_rig_part(part_type="prop_ik", ...)`（旧别名：`workbench_solve_prop_ik`）
- **双脚钉地 2.5D 屈膝下蹲与四阶段抛物线跳跃（`leg-ik`）**：
  `dezirobroso leg-ik -inp IN.inp [-mode crouch|jump|both] [-crouch-param NAME] [-jump-param NAME] [-drop F] [-jump-height F] [-max-bow F] [-shadow-node NODE] [-jump-style excited_hop|cheerful_jump|ballet_leap|heavy_land] [-jump-fps N] [-jump-duration F] [-out-timeline FILE.json] [-out-inp OUT.inp] [-out-json FILE.json]`
  MCP：`workbench_compile_rig_part(part_type="leg_ik", ...)`（旧别名：`workbench_solve_leg_ik`）

### 2.5 生物力学三重守卫（能力标志 `contact_seam_audit`、`anatomical_rom_guard`、`grasp_taxonomy`、`ballistic_jump`，MCP 维持 40 工具 / `0.4.65`）

- **关节接触缝与解剖 ROM 审计（`rig-audit`）**：
  `dezirobroso rig-audit [-contact-audit] [-contact-strip FILE.png] [-rom-audit] MODEL.inp`
  - `-contact-audit`：自动发现 `calf_shoe` / `shoe_outsole` / `thigh_calf` / `upper_arm_forearm` / `forearm_wrist` / `neck_face` 接触对，输出 `contact_audit`；`-contact-strip FILE.png` 隐式运行接触审计并输出每格 256×256 的 4× 放大接缝条带 PNG。
  - `-rom-audit`：校验肘屈曲、腕扭转、指屈伸/肌腱耦合、膝外翻及头倾 ROM 上限，输出 `rom_audit`。
  - MCP：`workbench_audit_rig(checks=["contact", "rom"], artifact="MODEL.inp", contact_strip="strip.png")`。
- **6 类握持原型与道具可供性解析（`grip-kit`）**：
  - `-list-grasps`：无需 `-inp`，直接输出全部 6 类握持原型 JSON（`power_cylinder`、`two_hand_rim`、`pinch_precision`、`cradle_palm`、`hook_carry`、`open_present`）。
  - `-grasp auto|KIND`：当 `auto` 且传入 `-prop` 时按中英关键词自动匹配握持原型，在报告中附带 `grasp_spec`。
  - MCP：`workbench_compile_rig_part(part_type="grip_kit", list_grasps=true | grasp="auto", prop=...)`。
- **5 阶段抛物线弹道跳跃（`leg-ik`）**：
  - `-jump-style excited_hop|cheerful_jump|ballet_leap|heavy_land`（可选 `-jump-fps`、`-jump-duration`、`-out-timeline FILE.json`）：调用 `legik.GenerateBallisticJump` 生成 `Linear` 插值的 5 阶段弹道时间线与 `ballistic_audit`（支持仅传 `-inp` 不覆写 `-out-inp`）。
  - MCP：`workbench_compile_rig_part(part_type="leg_ik", jump_style="cheerful_jump", jump_fps=30, out_timeline="jump.json")`。
- **手性朝向 3 通道拓扑、道具反挂 `PropRig` 与真像素尺度/穿模守卫**（能力标志 `hand_chirality_solver`、`prop_penetration_audit`、`prop_rig_blueprint`、`hand_scale_parity_audit`，保持 40 工具 / `0.4.65`）：
  - **手性真值表与 `PropRig` 蓝图/注入（`grip-kit`）**：`-palm-facing toward_self|toward_camera|inward_medial|downward`、`-prop-facing default|screen_facing_user|display_to_camera`、`-topology`、`-prop-rig-blueprint`（支持无 `-inp` 独立输出）、`-inject-prop-rig`（向 `-out-inp` 注入 `PropRig_<PropID>`、`DodgeMask` 与 `Nearest` 显隐绑定）。
  - **手-道具穿模与错层审计（`rig-audit`）**：`-prop-penetration [-prop-node NODE] [-prop-facing F] [-palm-facing F] [-penetration-map FILE.png]`（输出 512×512 红蓝品红穿模诊断图）。
  - **真 Alpha 像素手部尺度守恒审计（`rig-audit`）**：`-hand-scale`（直接解码 `TEX_SECT` PNG Alpha 包围盒，识破透明留白画布导致的缩水手与空 Alpha 死层）。
  - MCP：`workbench_compile_rig_part(part_type="grip_kit", palm_facing=..., prop_facing=..., topology=true, prop_rig_blueprint=true, inject_prop_rig=...)` 与 `workbench_audit_rig(checks=["prop_penetration","hand_scale"], prop_node=..., prop_facing=..., penetration_map=...)`。
- **v0.4.55 握持手 3D FK 形态参照、`PropRig` 自动拆层与香肠指门禁**（能力标志 `hand_synth`、`prop_kit_slicer`，保持 40 工具 / `0.4.65`）：
  - `hand-synth`：纯 Go 3D 固定骨长 FK + SDF 光线步进（`gamepad_play` / `mic_hold` / `sword_hold`）用于形态与手性参照。
  - `grip-kit -slice-painted`：独立纯 Go 三明治拆层器（`gamepad_back` / `mic_front` / `sword_thumb_front`），集成暖白高光保护、无暗棕糊边内部扩散、手柄掌心凸包补全与倾斜剑柄最小二乘中轴拟合。
  - `rig-audit -hand-scale`：新增 `hand_sausage_fingers` 轮廓门禁拦截香肠指/梳子指。
  - MCP：`workbench_compile_rig_part(part_type="grip_kit", slice_painted=..., slice_mode=..., slice_out_dir=..., slice_board=...)`。

---

## 3. 深化的 v0.4.40 商业级编译器

| 包路径 | 新增核心函数 | 作用 |
| --- | --- | --- |
| `internal/handrig/` | `BuildFingerSkinWeights`、`SynthesizeFingerCurlDeforms` | 构建五指骨骼蒙皮权重并合成自然卷曲形变 |
| `internal/vbridgermouth/` | `SynthesizeLipArcDeforms` | 合成 VBridger 唇弓弧度形变关键点 |
| `internal/jellyeye/` | `SynthesizeWaveLashDeforms` | 合成眨眼波浪睫毛滞后形变 |
| `internal/outfitpacker/` | `MergeINPBytes`、`CompactINPAtlasesMaxRects` | 执行多套 `.inp` 字节级合并与 MaxRects 图集紧凑重排 |

---

## 4. 40 个整合 MCP 工具与按需 Profile

`v0.4.45` 将原本分散的 73 个 MCP 工具整合为 **40 个统一入口工具**，并通过 `--profile` 控制暴露面：

- `--profile all`：**40** 个工具（默认）
- `--profile live2d`：**37** 个工具
- `--profile pixel`：**10** 个工具
- 向后兼容：`legacyHandlers` 静默保留全部 **73 个旧工具名**，旧客户端与既有脚本通过 `tools/call` 仍可 100% 正常调用。

### 工具分组一览（共 40 个）

| 分组 | 数量 | 工具名 |
| --- | --- | --- |
| **Core（核心工程）** | 9 | `workbench_capabilities`、`workbench_init`、`workbench_fork_drawing`、`workbench_inspect`、`workbench_pick`、`workbench_preview_edit`、`workbench_commit`、`workbench_restore_revision`、`workbench_export_drawing` |
| **Ref / Layer Prep（参考与拆层准备）** | 5 | `workbench_align_reference`、`workbench_ref_audit`、`workbench_variant`、`workbench_ora`、`workbench_part_inpaint` |
| **Inochi Core（Inochi2D 核心）** | 7 | `workbench_inspect_inochi`、`workbench_render_inochi`、`workbench_export_inochi`、`workbench_measure_layers`、`workbench_auto_rig_inochi`、`workbench_edit_inochi`、`workbench_sync_inochi_texture` |
| **Live2D Compilers（Live2D 编译器）** | 13 | `workbench_mesh_tool`、`workbench_transfer_rig`、`workbench_rig_mirror`、`workbench_corner_synth`、`workbench_synthesize_head_turn`、`workbench_compile_turnaround`、`workbench_compile_shading`、`workbench_apply_physics_preset`、`workbench_apply_motion_fx`、`workbench_choreograph_prosody`、`workbench_retarget_motion`、`workbench_compile_rig_part`、`workbench_pack_outfits` |
| **Unified Audit & Motion QA（统一审计与动作质检）** | 3 | `workbench_audit_rig`、`workbench_test_motion`、`workbench_rig_doctor` |
| **Optional Profiles（可选工作流）** | 3 | `workbench_painting_replay`、`workbench_pixel_studio`、`workbench_pet_package` |

常用整合入口速查：

- `workbench_init(mode="plan"|"reference_ink")`
- `workbench_preview_edit(dry_run=true)`（等价原 `workbench_plan_edit`）
- `workbench_ref_audit(mode="fast"|"likeness"|"proposal"|"region")`
- `workbench_ora(action="inspect"|"split")`
- `workbench_render_inochi(postfx=true)`（等价原 `workbench_render_dzi6_postfx`）
- `workbench_mesh_tool(mode="ribbon"|"adaptive"|"arap"|"bleed"|"correspondent")`
- `workbench_compile_turnaround(action="compile"|"side_guide")`
- `workbench_compile_shading(mode="normal_map"|"cast_shadow"|"fold_shading")`
- `workbench_compile_rig_part(part_type="hand"|"vbridger_mouth"|"jelly_eye"|"joint_capsule"|"grip_kit"|"prop_ik"|"leg_ik")`（新增旧别名兼容：`workbench_build_grip_kit`、`workbench_solve_prop_ik`、`workbench_solve_leg_ik`）
- `workbench_audit_rig(checks=["structural"|"sdk"|"verify"|"capture"|"transition"|"collision"|"tier"|"split_parity"|"combo_stress"|"contact"|"rom"|"prop_penetration"|"hand_scale"])`
- `workbench_test_motion(mode="sweep"|"wind_tunnel"|"review_frames")`
