# Inochi2D 工作台

## 打开和预览

Windows 版支持双后端自动路由，要求 OpenGL 3.2：标准 `stock-inochi-0.8` 模型默认通过本地管道连接随包的 `dezirobroso-inochi.exe`（官方 Inochi2D SDK 0.8.7）；包含 `nijilive-ext` 扩展（如原生 `PathDeformer`、`GridDeformer`、焊接等）的模型自动路由至独立 sidecar `dezirobroso-nijilive.exe`（若未安装则返回明确错误，不会静默降级）。渲染协议已升级至 **`DZI6`**（向后兼容 `DZI2`–`DZI5`），支持实时顶点覆盖、动态 `Node` 变换/`zSort` 覆盖及零冲突后处理（外轮廓边缘光、高阈值泛光、可选预乘 Alpha FXAA）。每个同时预览的模型有独立的物理状态，关闭预览时释放。播放器不启动 OBS 或 Session，不读取摄像头，也不监听网络端口。

v0.4.10 已全量解锁官方 Inochi2D v0.8.7 原生能力（`Additive`/`Weighted`/`Multiplicative`/`Forced` 参数合成、`Cubic`/`Nearest`/`Stepped` 插值、19 种 `BlendMode`、`tint`/`screenTint`/`emissionStrength`/`alphaThreshold`/`zSort`/3D 倾斜通道、`Composite`/`MeshGroup` 容器、`SimplePhysics`/`XY` 物理、原生 `.inp` `"animations"` 与 ARKit-52 追踪预设），并提供纯 Go `auto-rig` 自动绑定、统一 2D `Skeleton`（FK/IK/DQS/PathDeformer/Welds/RBF）与多格式导出；v0.4.20 新增 2.5D SDF 自动法线贴图（`export -auto-normal` / `InochiPartStyle.AutoNormal`）、无损改稿绑定迁移（`transfer-rig`）、2D ARAP 网格自愈与遮挡补肉（`mesh-opt`）及步进沸腾线烘焙（`stroke-vfx -mode bake-boil`）；v0.4.30 新增二阶动力学与层级重叠滤波（`motion-fx`）、2.5D 耦合转头网格合成（`head-turn`）、原生 `Multiply` + `Mask` 暖色动态投影（`cast-shadow` / `InochiRig.auto_cast_shadows`）、WAV 声学韵律全脸编排（`prosody`）、跨体型 2D 动作重定向与 8 套内置手势（`retarget`）、发袖防穿模碰撞审计与摆锤钳制（`collision-check`）及多外观命名绑定预设（`rig_presets` / `export -rig-preset`）；v0.4.31 进一步新增多视角转身绑定编译（`turnaround-compile`）、侧面解剖投影辅助图（`side-guide`）、同构对应网格与连续视角插值（`correspondent-mesh`）、应变热点自适应重划分（`adaptive-remesh`）、统一体检与自动修复编排（`rig-doctor`）及 `DZI6` 后处理渲染（`render-postfx`）；v0.4.35 再增流线型中轴带状网格（`ribbon-mesh`）、7 套语义动漫材质物理预设（`physics-preset`）、纯 Go 虚拟风洞与冲击审计（`wind-tunnel`）及刚体不变折痕动态明暗与高光滑动（`fold-shading`）；v0.4.40 新增商业级超级绑定六大核心能力：五指 FK 手部绑定（`hand-rig`）、VBridger 高表现力口型编译（`vbridger-mouth`）、商业级果冻眼（`jelly-eye`）、关节胶囊体拆件补肉（`joint-cap`）、多套装换装打包去重（`outfit-packer`）与商业级交付分级审计（`tier-audit`）；v0.4.45 将 MCP 工具面整合为 **40 个统一工具**（支持 `--profile all|live2d|pixel`，静默兼容全部 73 个历史工具名），新增 `split-parity`、`combo-stress`、`rig-mirror`、`corner-synth`、`part-inpaint`，升级 `rig-audit`（12 条 `structural_issues` 规则）、`outfit-packer`（`-merge-inps`、`-compact-atlas`）与 `auto-rig`（`-tier standard|s|s_plus`），并深化 `handrig`/`vbridgermouth`/`jellyeye`/`outfitpacker` 编译器。完整架构见[三层增强与混合骨骼架构说明](inochi2d-3tier-patch-architecture.md)、[v0.4.20 跨领域纯 Go 增强文档](v0420-cross-domain-upgrades.md)、[v0.4.30 纯 Go 动作与 Live2D 创新文档](v0430-motion-innovations.md)、[v0.4.31 多视角转身绑定与 DZI6 协同文档](v0431-turnaround-and-dzi6.md)、[v0.4.35 发丝与布料动态文档](v0435-hair-cloth-motion.md)、[v0.4.40 商业级超级绑定文档](v0440-commercial-super-rig.md)与[v0.4.45 工具整合与一致性审计文档](v0445-consolidation-and-parity.md)。

- 在起始页选「Inochi2D」，或把自带贴图的 0.8 系列 `.inp` 拖进窗口。也可以直接运行 `dezirobroso-workbench.exe model.inp`。绘画工程的导出面板提供「打开 INP 预览」。
- 选择半身或全身，拖动参数，切换物理。鼠标驱动识别「头部左右」「头部俯仰」及常用英文名。其他命名可用参数滑块或载入时间线。
- 「并排对照」把第二个模型放在右边。手动模式按同名参数的各自范围映射。真人回放按各模型的 Session 绑定独立映射。导出对照时建议使用两个模型共有的参数名或同一份跟踪输入。
- 「载入回放」接受下文 JSON。播放中可暂停和逐帧检查。「手动调参」退出时间线。交互播放按时钟取样，较慢的机器可能略过中间帧。要逐样本复核动态，使用「导出透明帧」。它以固定时间步从头渲染，在所选目录下创建新文件夹，保存 PNG 和 `capture.json`。未加载时间线时导出当前参数姿势，物理从初始状态计算。
- 预览窗口和离线序列不能证明直播环境没有跳帧。交付前在 Inochi Creator 复核绑定，在 Inochi Session 用相同输入复播，参见[动作验收](../skills/dezirobroso-inochi/references/inochi-review.md)。

## 修改已有模型

在「绑定编辑」选部件或物理节点。选「网格顶点」可切换基础网格与已有形变关键点，拖动小视图中的顶点。主画布显示原有关键姿势，小视图显示当前修改。选「挂点位置」调整节点相对父节点的平移。四顶点、完整 UV、没有形变绑定的部件可以细分。替换遮罩会重设该部件的整组遮罩。

每项改完按「加入修改」。可撤销最近一项。另存时顺序执行列表，网格修改在写入前检查基础三角形和独立一维形变的翻折，并对完整二维形变的每个单元采样 25 个位置，报告不涵盖多参数叠加。选择新文件名。单模型编辑时右侧打开候选，保留左侧原件。关闭窗口前需另存，否则临时修改不会写入文件。

工程绑定随版本保存，可在导出面板直接预览。参见[桌宠制作和配准](desktop-pet.md)。单次覆盖仍可使用 `export -format inp -inochi-rig rig.json`。网格和参数配置由工程中的运动部件 ID 定位。原稿改动后可从同一配置重新导出，或用下文同步单张已配准的贴图。

## 命令行与 Agent

```powershell
dezirobroso inochi-info model.inp
dezirobroso inochi-edit model.inp
dezirobroso inochi-edit -node 10000 model.inp
dezirobroso inochi-edit -recipe changes.json -out edited.inp model.inp
dezirobroso inochi-render -half -width 1280 -height 1440 -timeline take.json -compare edited.inp -out review model.inp
dezirobroso inochi-render -fit -width 2400 -height 1800 -timeline take.json -out frames model-2x.inp
dezirobroso inspect -scope motion-bounds -scale 2 PROJECT
dezirobroso capture-check model.inp review/capture.json take.json
dezirobroso auto-rig -psd character.psd -measure-only [-roles LAYER=ROLE,...]
dezirobroso auto-rig -psd character.psd -out character.inp [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]
dezirobroso auto-rig -project PROJECT [-rev ID] [-measure-only] [-out-rig rig.json] [-apply] [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]
dezirobroso export -format inp|zip|dzpet|spine|godot [-profile stock-inochi-0.8|inochi2d-0.8|nijilive-ext] [-rig-preset NAME] [-auto-normal] [-normal-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome] [-normal-strength F] -out OUT PROJECT
dezirobroso normal-map -project PROJECT [-rev ID] [-profile pillow|dome|bevel|cylinder|flat|face_sdf] [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-light-mode anime|rim_only|physical] [-double-shadow-guard F] [-silhouette-weight F] [-local-relief F] [-rim-strength F] [-radius N] [-strength F] [-invert-y] [-relight] [-cel-steps N] [-variant GROUP=NAME,...] [-rig rig.json] [-include-hidden] -out OUT
dezirobroso transfer-rig -old OLD_PROJECT [-old-rev ID] -new NEW_PROJECT [-new-rev ID] [-rig old-rig.json] [-method hybrid|mvc|rbf] [-cage-samples N] [-preserve-magnitude] [-repair-folds=true] [-out-rig new-rig.json] [-apply]
dezirobroso mesh-opt -mode arap -project PROJECT [-rev ID] [-rig rig.json] [-max-stretch F] [-min-area-ratio F] [-out-rig healed.json] [-apply]
dezirobroso mesh-opt -mode bleed -in part.png -out part-bleed.png [-margin N] [-dir-x F -dir-y F] [-cone F] [-expand=true] [-feather N] [-sample-depth N]
dezirobroso stroke-vfx -mode bake-boil -project PROJECT [-rev ID] [-rig rig.json] [-amplitude F] [-freq F] [-hold N] [-cycle N] [-seed N] [-parts ID,...] [-out-rig boiled.json] [-apply]
dezirobroso motion-fx -project PROJECT [-rev ID] [-rig rig.json] [-preset snappy|bouncy|heavy|anticipated|hair_soft] [-f F] [-zeta F] [-r F] [-delay F] [-gain F] [-fps F] [-anims a,b] [-out-rig fx.json] [-apply]
dezirobroso head-turn -project PROJECT [-rev ID] [-rig rig.json] [-max-yaw F] [-max-pitch F] [-max-roll F] [-cols N] [-rows N] [-include-roll] [-roles LAYER=ROLE,...] [-out-rig turn.json] [-apply]
dezirobroso cast-shadow -project PROJECT [-rev ID] [-rig rig.json] [-auto=true] [-blur N] [-opacity F] [-light-x F -light-y F] [-preview shadow.png] [-out-rig shadow.json] [-apply]
dezirobroso prosody -wav voice.wav -project PROJECT [-rev ID] [-rig rig.json] [-anim NAME] [-mode auto|speech|music] [-fps F] [-expressiveness F] [-seed N] [-out-rig prosody.json] [-apply]
dezirobroso retarget [-list-presets] -project PROJECT [-rev ID] [-rig rig.json] (-preset NAME | -ir FILE.json) [-out-rig retarget.json] [-apply]
dezirobroso collision-check -project PROJECT [-rev ID] [-rig rig.json] [-clamp] [-radius F] [-swing-deg F] [-roles LAYER=ROLE,...] [-out-rig safe.json] [-apply]
dezirobroso turnaround-compile -front DIR_OR_PLAN [-front-rev ID] [-side DIR_OR_PLAN] [-side-rev ID] [-front-rig FILE.json] [-side-rig FILE.json] [-handoff-yaw F] [-spread F] [-mirror-left=true] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-out-inp FILE.inp] [-apply]
dezirobroso side-guide -project DIR_OR_PLAN [-rev ID] [-facing right|left] [-roles LAYER=ROLE,...] [-out-png FILE.png] [-out-json FILE.json]
dezirobroso correspondent-mesh -src DIR_OR_PLAN [-src-rev ID] -dst DIR_OR_PLAN [-dst-rev ID] -src-part ID -dst-part ID [-morph-t F] [-width N] [-height N] [-cage-samples N] [-out-json FILE.json] [-out-preview FILE.png]
dezirobroso adaptive-remesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-target-ratio F] [-parts ID,...] [-repair-folds=true] [-out-rig FILE.json] [-apply]
dezirobroso rig-doctor -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-fix=true] [-heal-arap=true] [-clamp-collisions=true] [-bleed] [-bleed-margin N] [-fix-ghosting=true] [-out-rig FILE.json] [-apply]
dezirobroso render-postfx -model IN.inp -out OUT.png [-width N] [-height N] [-rim-strength F] [-rim-width F] [-light-x F] [-light-y F] [-rim-color #RRGGBB] [-bloom-strength F] [-bloom-threshold F] [-bloom-radius F] [-fxaa F] [-zsort UUID=VAL,...]
dezirobroso ribbon-mesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-segments N] [-cols N] [-tip-bias F] [-root auto|top|bottom|left|right|anchor] [-skeleton] [-bones N] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]
dezirobroso physics-preset [-list] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] -preset NAME [-parts ID,...] [-stages N] [-detune F] [-disable-detune] [-gravity-scale F] [-frequency-scale F] [-damping-scale F] [-gain-scale F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]]
dezirobroso wind-tunnel -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-impulse head_flick_stop|jump_land|gust_pulse|steady_breeze] [-duration F] [-fps F] [-amplitude F] [-preset NAME] [-roles LAYER=ROLE,...] [-out-sheet FILE.png] [-out-json FILE.json]
dezirobroso fold-shading -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-shadow-map PART=SHADOW,...] [-highlight-map PART=HL,...] [-shadow-base F] [-shadow-max F] [-highlight-blend Screen|AddGlow] [-slide-gain F] [-max-slide F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]
dezirobroso hand-rig -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-side left|right|both] [-flip] [-socket-z F] [-max-curl F] [-out-rig FILE.json] [-apply]
dezirobroso vbridger-mouth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-cols N] [-rows N] [-max-open F] [-vbridger=true] [-out-rig FILE.json] [-apply]
dezirobroso jelly-eye -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-wave-lag F] [-jelly-freq F] [-jelly-damping F] [-detune F] [-out-rig FILE.json] [-apply]
dezirobroso joint-cap (-in PART.png | -project DIR_OR_PLAN [-rev ID] -part ID) [-kind elbow|knee|wrist|shoulder|finger] [-cx F -cy F] [-radius F] [-overlap F] [-bleed N] [-crease=true] -out-dir DIR
dezirobroso outfit-packer (-outfits NAME=DIR_OR_PLAN,... | -inp FILE.inp) [-switch-param NAME] [-dedup-hash=true] [-out-json FILE.json]
dezirobroso tier-audit (-inp FILE.inp | -project DIR_OR_PLAN [-rev ID] [-rig FILE.json]) [-out-json FILE.json] [-out-md FILE.md]
dezirobroso split-parity -before BEFORE.inp -after AFTER.inp [-before-png A.png -after-png B.png] [-out-json FILE.json]
dezirobroso combo-stress -model IN.inp [-max-combos N] [-min-area F] [-max-disp F] [-out-json FILE.json] [-out-timeline FILE.json]
dezirobroso rig-mirror -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-dir left_to_right|right_to_left] [-detune F] [-out-rig FILE.json] [-apply]
dezirobroso corner-synth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-params P1,P2] [-damping F] [-preserve-existing] [-out-rig FILE.json] [-apply]
dezirobroso part-inpaint (-in BASE.png [-occluder MASK.png] | -project DIR_OR_PLAN [-rev ID] -part ID [-occluder-part ID]) [-expand N] [-no-exclude-dark] -out FILE.png [-out-overlay FILE.png]
dezirobroso outfit-packer -merge-inps NAME=A.inp,NAME2=B.inp -out-inp MERGED.inp [-switch-param NAME] [-dedup-hash=true]
dezirobroso outfit-packer -inp FILE.inp -compact-atlas -out-inp OUT.inp [-atlas-size N] [-atlas-pad N]
dezirobroso rig-audit [-parity-before FILE.inp] [-combo-stress] model.inp
```

`-fit` 让模型包围盒精确铺满视口，去掉默认的 3.5% 安全边距；按画布栅格尺寸出图时，渲染结果与同画布的静态成图逐像素对位，不需要再算 zoom 或做亚像素裁切。`inspect -scope motion-bounds` 栅格化每个启用的运动部件，同时给出 `texture_bounds_xywh`（栅格像素）和换算好的 `model_bounds_xywh`（模型像素）—— 网格形变按顶点绝对模型坐标采样，而顶点位置由部件贴图包围盒决定，所以生成形变前先取这张表，不要为了拿包围盒去导出一次 `.inp` 再解析报告。`auto-rig` 支持从 8-bit RGB/灰度 PSD 直接测量并生成通过校验的 `.inp`，或为现有工程的启用运动部件生成并通过 `set_inochi_rig` 事务性写入 `InochiRig`；`export` 支持单工程多格式导出至 `.inp` / `.zip` / `.dzpet` / Spine 4.1（兼容 Spine 4.x 与 MIT Bone-2D）或 Godot 4 `Skeleton2D` + `Bone2D`，传入 `-auto-normal` 时默认以统一外轮廓融合（`-normal-mode composite`、`-normal-profile pillow`）与面部安全保护（`-normal-face-mode flat`）自动跳过隐藏/差分/默认 `opacity=0` 替换件生成无接缝 2.5D SDF 法线贴图并嵌入 `.inp` `textures[2]`。`normal-map` 同样默认采用 `light_mode=anime`（暖环境底色 + `double_shadow_guard=0.75` 防重影发脏）、`mode=composite` 与 `face_mode=flat` 并自动过滤隐藏与默认关闭的替换件（回报 `skipped_hidden_parts`，可用 `-variant GROUP=NAME,...` 切换差分或 `-include-hidden` 全量包含）。

`inochi-info` 返回参数范围、Session 映射与所需渲染后端（`stock-inochi-0.8` 或 `nijilive-ext`）。`inochi-edit` 不带修改文件时列出节点，加上节点编号可读取顶点、三角形和关键形态偏移。MCP 服务（`ServerVersion = "0.4.65"`）共提供 **40 个整合工具**（`--profile all` = 40 / `--profile live2d` = 37 / `--profile pixel` = 10），并通过 `legacyHandlers` 静默兼容全部 **73 个历史工具名**；详见[v0.4.45 工具整合与一致性审计文档](v0445-consolidation-and-parity.md)。`workbench_capabilities` 返回 `inochi_renderer_available`、`nijilive_renderer_available`，以及 v0.4.20–v0.4.65 全部能力标志（含 v0.4.60 新增的 `auto_skin_weights`/`advanced_ik_solver`/`full_trs_bake`/`fullbody_ik`/`pixel_compiler_v2`/`pet_dual_mode_ik`、v0.4.55 的 `hand_synth`/`prop_kit_slicer`、v0.4.50 的 `contact_seam_audit`/`anatomical_rom_guard`/`grasp_taxonomy`/`ballistic_jump`/`hand_chirality_solver`/`prop_penetration_audit`/`prop_rig_blueprint`/`hand_scale_parity_audit`、v0.4.47 的 `grip_kit`/`prop_ik`/`leg_ik` 与 v0.4.45 的 `split_parity`/`combo_stress`/`rig_mirror`/`corner_synth`/`part_inpaint`/`structural_audit`/`outfit_merge_inp`/`mcp_profiles`）。核心整合工具示例包括 `workbench_inspect_inochi`、`workbench_render_inochi`（传 `postfx=true` 启用 `DZI6` 后处理，传 `strip_frame` 与 `crop` 生成九格图）、`workbench_auto_rig_inochi`（支持 `tier="standard"|"s"|"s_plus"`）、`workbench_export_inochi`、`workbench_edit_inochi`、`workbench_sync_inochi_texture`、`workbench_mesh_tool`（`ribbon`/`adaptive`/`arap`/`bleed`/`correspondent`）、`workbench_compile_shading`（`normal_map`/`cast_shadow`/`fold_shading`）、`workbench_compile_rig_part`（`hand`/`vbridger_mouth`/`jelly_eye`/`joint_capsule`/`vector_split`；**上游矢量优先拆层**通过 `vector-split` CLI 或 `part_type="vector_split"` 直接在原始矢量工程上完成，`joint-cap`/`part-inpaint` 默认 `vector_mode="auto"` 保持纯矢量写回，`.inp` 导出已原生支持 `Layer.Mask`，`sync-from-inp` 仅用于外部第三方 `.inp` 或纯位图工程）、`workbench_rig_mirror`、`workbench_corner_synth`、`workbench_part_inpaint`、`workbench_pack_outfits`（支持 `merge_inps` 与 `compact_atlas`）、`workbench_audit_rig`（整合 `structural`/`sdk`/`verify`/`capture`/`transition`/`collision`/`tier`/`split_parity`/`combo_stress`）与 `workbench_test_motion`（`sweep`/`wind_tunnel`/`review_frames`）。示例中的摘要、编号和坐标要换成当前模型的值。

```json
{"model_sha256":"<原件 SHA-256>","changes":[
  {"node":10000,"field":"opacity","value":0.95},
  {"node":10000,"field":"deform","parameter":2147483655,"key":[0,0],"vertex":1,"point":[1.5,-2]}
]}
```

`key` 和 `vertex` 均从零编号。`deform` 的点是相对基础网格的最终偏移，`vertex` 为基础顶点的绝对坐标。批量修改用 `changes` 数组，输出路径必须尚不存在。不要将临时检查稿覆盖到已验收的模型上。

`take.json` 示例使用参数名，也可以用 `#` 加参数 UUID。一维参数第二项填写默认 Y 值。可直接用 `-pose` 传入单帧的参数对象。

```json
{"fps":30,"frames":[{"pose":{}},{"pose":{"头部左右":[0.3,0]}},{"pose":{"头部左右":[0.6,0]}}]}
```

已有真人跟踪数据可使用每帧的 `angles`（侧倾、俯仰、左右，角度制）和 `weights`（Blendshape 名称到数值的映射）。支持 Session 扩展中的 RatioBinding、Head 旋转，以及项目回放约定的 chestLean、shoulderLeft、shoulderRight。阻尼使用工作台的指数平滑近似。其他跟踪器可转换成显式 `pose`。时间线限制为 4–240 fps、最多 216000 帧和 64 MiB，实际可导出的长度还受磁盘空间限制。

## 更新贴图

```powershell
dezirobroso inochi-sync -node 10009 -source drawing.svg -group spring-cape-back -canvas-width 2048 -crop '[565,583,1474,1091]' -out revised.inp model.inp
```

使用自包含 SVG，需在 PATH 上有 `resvg`。按原始配准宽度栅格化，裁切坐标从左上角量起，右边和下边不包含在内。仅替换目标专用的 PNG 贴图，保留其他贴图、网格、参数和扩展。共享图集和尺寸不匹配会被拒绝。已有等尺寸透明 PNG 时省略 SVG 的分组和裁切参数。

## 构建

运行 `./packaging/build-inochi.ps1 -Destination out/runtime` 构建默认官方 SDK 0.8.7 原生工作进程 `dezirobroso-inochi.exe`；运行 `./packaging/build-nijilive.ps1 -Destination out/runtime` 构建独立 sidecar `dezirobroso-nijilive.exe`。完整 Windows 打包脚本 `build-windows.ps1` 默认同时构建并打包两个渲染进程（可传 `-SkipNijilive` 跳过 sidecar）。首次构建需要 PowerShell 7、Git、tar 和网络，脚本下载并校验固定版本的 LDC，检出固定提交的 SDK 并通过 DUB 构建。开发时可将 `DEZIROBROSO_INOCHI_RUNTIME` / `DEZIROBROSO_NIJILIVE_RUNTIME` 设为对应工作进程的绝对路径，或将其放在 CLI、工作台程序旁边。安装版不需要 D 编译器。
