# Inochi2D 制作与验收

## 先定位问题

固定取景、缩放和输入，保存原稿、旧模型、新模型和回放记录。用同一段已有跟踪数据复播。只有用户要求现场采集时才需要相应设备。保持播放器和录制程序的安装路径固定。模型换版只换文件。

| 现象 | 单独复现 | 优先修改 |
| --- | --- | --- |
| 侧转像平移，后脑变扁 | 正面、左右中间角、左右极限角，分别看完整头部和隐藏头发的脸底 | 补全耳后、脸侧和刘海下方的原稿。分开投影头顶、后脑和前发，观察瞳孔中心相对头顶轮廓的位移 |
| 远眼拉长或眨眼漏线 | 只转头，再叠加眼球移动、半闭和全闭 | 分开眼白、眼皮、睫毛和虹膜，让眼白裁切虹膜。复查遮罩、透明边和左右眼映射 |
| 下巴变尖，嘴在脸上滑 | 用双眼连线消除画面倾斜，扣除正面静止偏移 | 分别看脸颊弧度、同高度两侧间距、唇心与下巴相对横移。按正面瞳距换算后与参考比较，保留原角色脸型 |
| 脖子像硬管或衣领被拉走 | 分开转头、侧倾、点头、耸肩和胸廓倾斜 | 让颈根接住衣领，头部水平转动只带少量颈侧位移。侧倾绕颈根渐变，投影裁切到颈部。高领、低领都要看 |
| 耳朵穿发，手随头发动 | 暂停风和其他通道，分别扫头发、头饰、手臂参数 | 补画被挡部分，检查前发、耳朵、后发的顺序及遮罩。吊饰根部与花簪共用挂点，检查临近图层有无残线 |
| 腿脚漂移，裙摆僵硬 | 全身镜头先关风，移动后急停 | 分开腰、裙摆、腿脚的权重。保持脚底和腿长，鞋与裸脚共用 2-step 膝/踝运动学且裸脚踝段权重在鞋口以上饱和；裙摆单独回摆 |
| 抬臂时泡泡袖分半或肩部露内线 | 单独扫抬臂、屈肘、胸前内收与前后伸展 | 前后袖口（如主袖与反折内衬）必须挂在同一 `ArmRoot` 并共享 100% 一致的逐顶点形变；肩部锁骨联动采用同心重叠圆弧 |
| 手势换图突兀、出现双指重影或手型怪异 | 先跑 `variant audit`，再用 `transition-audit` 扫 24 帧线性过渡 | 先在原稿层修平 `solidity`（消除团块拳）与 `interior_detail`；绑定改用双极参数 `[-1..0..+1]` + 腕/指尖地标双向 RBF 对应形变桥 + 宽幅不透明叠化，复查 `transition-strip.png` |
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

## 三项只读检查

### 1. 网格翻折与形变检查（`rig-audit`）

运行 `dezirobroso rig-audit model.inp` 或调用 `workbench_audit_inochi_rig(artifact="model.inp")`。对照 `checked_bindings` 与 `unsupported_bindings`，检查 `at_risk_intervals` 和最多 32 条 `examples`。按部件 ID、参数、从零开始的三角形编号和归一化轴位置在 Creator 复现。最小有向面积比接近零或为负意味着塌缩或翻面风险。当前按独立、完整的一维线性形变求解。二维、稀疏绑定和非部件目标会跳过。父节点、组合参数、物理、透明度和遮罩仍须实录确认。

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
