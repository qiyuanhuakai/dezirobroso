# Dezirobroso v0.4.40 · 商业级超级绑定六大核心能力文档

本文档记录 `v0.4.40` 新增的六大纯 Go（`CGO_ENABLED=0`）商业级 Inochi2D 超级绑定与质检能力、对应 API、`pilot` 入口、CLI 命令与 6 个新增 MCP 工具（总工具数 `67 → 73`，`ServerVersion = "0.4.40"`）。所有导出 `.inp` 与参数绑定均严格兼容官方 Inochi2D v0.8.7（`stock-inochi-0.8`），不引入任何自定义着色器或破坏性协议扩展。

能力标志（`workbench_capabilities` 顶层与 `engine` 均返回 `true`）：

- `hand_rig`
- `vbridger_mouth`
- `jelly_eye`
- `joint_cap`
- `outfit_packer`
- `tier_audit`

---

## 1. 五指 FK 手部绑定、道具挂点与手势系统（`internal/handrig/`）

从启用的运动部件（含手势替换变体）中自动识别左右手掌、五指、道具挂点等部件，生成防重名骨骼链、手势/握拳参数与道具 `HandSocket` 挂点，全部基于官方 Inochi2D 原生参数与骨骼绑定：

- **自动识别与左右选择**：支持 `left` / `right` / `both`（默认 `both`），按命名与几何包围盒自动区分左右手及五指部件，并支持生成翻转手势变体（`include_flip`）。
- **骨骼合并与幂等参数**：合并五指 FK 骨骼链至 `out.Skeleton`（重名自动追加 `_L` / `_R` 等确定性后缀并重映射父骨），幂等写入 `HandSocket`（含 `socket_z_sort` 深度排序）、手指卷曲（`max_curl_deg`）与手势参数，最后刷新 `rest_v1`。
- **`pilot` 入口（`internal/pilot/v0440_commercial_rig.go`）**：
  - `BuildHandRigForRevision(ctx, rev, rig, opts)`：输出更新后的 `*InochiRig` 与各侧 `*handrig.HandRigPlan`。
- **CLI / MCP**：
  - CLI：`dezirobroso hand-rig -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-side left|right|both] [-flip] [-socket-z F] [-max-curl F] [-out-rig FILE.json] [-apply]`
  - MCP：`workbench_build_hand_rig` — 必填 `project`；可选 `revision`、`rig`、`side`、`include_flip`、`socket_z_sort`、`max_curl_deg`、`out_rig`、`commit`。

---

## 2. VBridger 高表现力口型编译器（`internal/vbridgermouth/`）

自动识别口腔内部、舌头、上下唇、牙齿与阴影部件，编译兼容官方 `stock-inochi-0.8` 的 2D `MouthForm × MouthOpen` 与 1D VBridger 扩展口型轴（含追踪映射）：

- **安全遮罩与投影样式**：按独立性规则合并口腔裁剪遮罩（防止循环/嵌套冲突），并为口腔内部伴随阴影层写入原生 `BlendMode: "Multiply"` 样式。
- **网格与扩展轴参数**：可配置口腔变形网格密度（`grid_cols`、`grid_rows`）、最大张口像素位移（`max_open_px`）与是否启用 VBridger 扩展轴（`enable_vbridger_axes`，默认开启），幂等合并至 `InochiRig` 并刷新 `rest_v1`。
- **`pilot` 入口（`internal/pilot/v0440_commercial_rig.go`）**：
  - `CompileVBridgerMouthForRevision(ctx, rev, rig, opts)`：输出更新后的 `*InochiRig` 与 `*vbridgermouth.MouthPlan`。
- **CLI / MCP**：
  - CLI：`dezirobroso vbridger-mouth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-cols N] [-rows N] [-max-open F] [-vbridger=true] [-out-rig FILE.json] [-apply]`
  - MCP：`workbench_compile_vbridger_mouth` — 必填 `project`；可选 `revision`、`rig`、`grid_cols`、`grid_rows`、`max_open_px`、`enable_vbridger_axes`、`out_rig`、`commit`。

---

## 3. 商业级果冻眼（Jelly-Eye）编译器（`internal/jellyeye/`）

自动识别眼白、虹膜、高光、睫毛与眼睑阴影层，编译波浪眨眼滞后、虹膜视差、情绪形变与异步果冻高光物理节点：

- **遮罩与混合样式**：安全绑定虹膜→眼白裁剪遮罩，并为眼神阴影/高光层配置原生 `Multiply`、`Screen` / `AddGlow` 样式。
- **波浪眨眼与异步弹簧物理**：支持调节眨眼波浪相位滞后（`wave_phase_lag`）、果冻高光物理频率（`jelly_frequency`）、阻尼（`jelly_damping`）、左右/多层高光失谐（`highlight_detune`）及摆锤父节点（`pendulum_parent`，默认 `"root"`），自动生成对应驱动参数与 `SpringPendulum` `XY` 物理节点并刷新 `rest_v1`。
- **`pilot` 入口（`internal/pilot/v0440_commercial_rig.go`）**：
  - `CompileJellyEyeForRevision(ctx, rev, rig, opts)`：输出更新后的 `*InochiRig` 与 `*jellyeye.JellyEyePlan`。
- **CLI / MCP**：
  - CLI：`dezirobroso jelly-eye -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-wave-lag F] [-jelly-freq F] [-jelly-damping F] [-detune F] [-out-rig FILE.json] [-apply]`
  - MCP：`workbench_compile_jelly_eye` — 必填 `project`；可选 `revision`、`rig`、`wave_phase_lag`、`jelly_frequency`、`jelly_damping`、`highlight_detune`、`pendulum_parent`、`out_rig`、`commit`。

---

## 4. 关节胶囊体自动拆件与补肉（`internal/jointcap/`）

针对肘、膝、腕、肩、指节等大角度弯折关节，将单张连续肢体部件 PNG 精确拆分为带圆弧端盖与重叠余量的上下两段独立贴图，同时执行防露缝底色外扩补肉与可选关节折痕线生成：

- **输入来源**：支持直接传入 `input_png`（`-in PART.png`），或从工程修订指定 `project` + `part_id`（`-project DIR_OR_PLAN [-rev ID] -part ID`）。
- **关节类型与几何参数**：支持 `elbow` / `knee` / `wrist` / `shoulder` / `finger` 五类关节预设，可显式指定关节中心（`center_x`/`center_y`）、胶囊半径（`radius_px`）、重叠比例（`overlap_ratio`）、底色外扩像素（`bleed_margin_px`）与折痕层生成开关（`generate_crease`，默认开启），输出至指定目录 `out_dir`。
- **CLI / MCP**：
  - CLI：`dezirobroso joint-cap (-in PART.png | -project DIR_OR_PLAN [-rev ID] -part ID) [-kind elbow|knee|wrist|shoulder|finger] [-cx F -cy F] [-radius F] [-overlap F] [-bleed N] [-crease=true] -out-dir DIR`
  - MCP：`workbench_split_joint_capsule` — 支持 `input_png` 或 `project` + `part_id`；可选 `revision`、`kind`、`center_x`、`center_y`、`radius_px`、`overlap_ratio`、`bleed_margin_px`、`generate_crease`、`out_dir`。

---

## 5. 多套装换装打包与贴图哈希去重（`internal/outfitpacker/`）

将多套服装工程/计划（`NAME=DIR_OR_PLAN,...`）或已有 `.inp` 打包审计为统一的换装切换参数方案，并按贴图内容哈希自动去重以降低包体体积与显存开销：

- **输入模式**：支持多服装源 `outfits`（`-outfits NAME=DIR_OR_PLAN,...`）或单个 `.inp` 文件（`-inp FILE.inp`）。
- **切换参数与去重**：可自定义换装切换参数名（`switch_param_name`），默认开启内容哈希贴图去重（`deduplicate_by_hash=true`），可选输出结构化清单报告 `out_json`。
- **CLI / MCP**：
  - CLI：`dezirobroso outfit-packer (-outfits NAME=DIR_OR_PLAN,... | -inp FILE.inp) [-switch-param NAME] [-dedup-hash=true] [-out-json FILE.json]`
  - MCP：`workbench_pack_outfits` — 支持 `inp` 或 `outfits`；可选 `switch_param_name`、`deduplicate_by_hash`、`out_json`。

---

## 6. 商业级交付分级审计（`internal/tieraudit/`）

对 `.inp` 模型或工程修订/绑定执行商业化交付标准审计，量化评估结构完整性、网格与参数覆盖度、物理/遮罩/表情系统完善度并输出分级报告：

- **输入与输出**：支持审计已有 `.inp`（`-inp FILE.inp`）或工程修订与绑定（`-project DIR_OR_PLAN [-rev ID] [-rig FILE.json]`），可选导出机器可读 JSON 报告（`out_json`）与人类可读 Markdown 报告（`out_md`）。
- **CLI / MCP**：
  - CLI：`dezirobroso tier-audit (-inp FILE.inp | -project DIR_OR_PLAN [-rev ID] [-rig FILE.json]) [-out-json FILE.json] [-out-md FILE.md]`
  - MCP：`workbench_audit_commercial_tier` — 支持 `inp` 或 `project`；可选 `revision`、`rig`、`title`、`out_json`、`out_md`。
