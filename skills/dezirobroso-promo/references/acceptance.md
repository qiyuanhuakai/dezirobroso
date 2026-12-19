# 验收清单

全部在成片文件上执行。静帧只用于看排版，不能证明动画会播放。

## 规格

```sh
ffprobe -v error -show_entries stream=codec_type,codec_name,width,height,r_frame_rate,nb_frames,duration -of default=nw=1 out/video.mp4
```

确认分辨率、帧率、帧数、时长与音轨都与计划一致。

## 抽帧联系表

```sh
ffmpeg -y -loglevel error -i out/video.mp4 -vf "fps=1/5,scale=640:-1" out/check/f_%02d.png
```

每 5 秒一帧拼成联系表，逐场景核对内容、顺序与文字。

## 运动检测

按半秒采样，使用 `ffmpeg` 计算相邻帧差异（`YAVG` 接近 0 表示静止帧），找出静止段：

```sh
ffmpeg -v error -i out/video.mp4 -vf "fps=2,tblend=all_mode=difference,signalstats,metadata=print:key=lavfi.signalstats.YAVG" -f null -
```

也可在 Go 程序中用标准库 `image/png` 逐帧比较平均像素差（阈值 `< 0.05` 视为静止）。静止采样过多，或出现超过 2 秒的静止段，说明动画没有播放：先查场景时间索引，再查随时间变化的内容是否写在 `ui.Show` 或动态属性里。

## 点击位置

在点击时刻按原始分辨率裁剪目标区域，确认精灵的手和涟漪落在控件上：

```sh
ffmpeg -y -loglevel error -ss 46.2 -i out/video.mp4 -frames:v 1 -vf "crop=500:360:115:330" out/click/a.png
```

## 声音

```sh
ffprobe -v error -show_entries format=duration -of default=nw=1 out/audio.wav
ffmpeg -hide_banner -i out/audio.wav -af volumedetect -f null -
```

再抽几个音效时间点，用 `-ss <t> -t 0.15` 分段运行 `volumedetect` 比较音效前后的 `mean_volume` 与 `max_volume`，确认音效确实落在该处。合成的声音无法试听，音量平衡需要人耳确认。

## 清理

删除渲染中间文件（分段、临时静帧、测试片段），保留成片、分享版、音频与事件时间点。
