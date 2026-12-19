# 桌宠与演示视频验收

## 桌宠包

- `dezirobroso-pet -selftest MODEL.dzpet` 退出码 0：可见与透明像素命中、拖动阈值、拎起后窗口扩大一倍、松手并站稳后复原、松手后落到工作区下沿、休息与唤醒。
- `dezirobroso rig-audit MODEL.inp`：`at_risk_intervals` 与 `unsupported_bindings` 均为空；`dezirobroso inochi-info MODEL.dzpet` 核对 `runtime_profile`（`stock-inochi-0.8` 或 `nijilive-ext`）与所需渲染后端；含 `Controls.Skeleton` 时确认 `DZI5` 宿主（`RenderWithDeforms`）无协议降级报错。
- `dezirobroso capture-check MODEL.dzpet RECEIPT.json TIMELINE.json`：`consistent` 为真。
- 打包脚本里的 `TestExamplePicking` 与 `TestCarriedExamples` 通过：点击、抚摸、拎起、落地、闪现、睡醒各有一段回放，且网格审计无风险帧。

## 动作

- 每个 `walk` 动作的 `stride` 与腿部形变幅度一致：支撑期脚相对身体移动的距离等于身体前进的距离。
- 支撑脚：支撑期内鞋底的世界坐标变化在几个像素以内，鞋底高度不变。
- 鞋腿连接：步态全行程内袜口和鞋没有可见缝隙。
- 膝盖：屈膝时小腿绕膝关节转动，鞋跟随踝点，没有压扁感。
- 手背与掌心换图：切换前后手指并拢，轮廓连贯；手臂全程没有停顿；必要时运行 `dezirobroso transition-audit -timeline FILE -crop x,y,w,h -out DIR MODEL.dzpet` 核对帧间跳变峰与重影膨胀并复核 `transition-strip.png`。
- 抚摸：反应播放期间不会被反复重置。
- 闪现：消失两帧后出现在新位置，落点至少隔一个半窗口宽，高度不变。

## 演示视频

- 分辨率、帧率、时长与要求一致；不是低分辨率放大。
- 每段字幕与画面内容对应，相邻字幕不同帧。
- 点击日志逐条显示命中的部件 ID，全部是目标部件。
- 拖动段鼠标始终在抓取点上。
- 走动段能看出迈步、收脚、落地缓冲和边缘掉头。
- 闪现段能看到消失、出现和特效。
- 悬浮段角色离开地面并横向漂浮。
