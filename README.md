# Dezirobroso

Dezirobroso 是一个面向分层绘画、参考临摹和像素动画的工作台。桌面应用、CLI 和 Agent Skill 共用绘画引擎。

## Windows 安装

从 [GitHub Releases](https://github.com/qiyuanhuakai/dezirobroso/releases) 下载 `dezirobroso-*-windows-x64-setup.exe`，运行安装程序。支持 Windows 10 和 11 的 x64 环境。安装到当前用户，可在 Windows 的「已安装的应用」中卸载。开始菜单包含工作台、CLI 和中文使用说明。

- **工作台**可打开目录工程、OpenRaster（`.ora`）和 Aseprite（`.ase`、`.aseprite`）。支持参考图分屏、局部诊断、笔画编辑、候选审阅、图层导出、像素动画预览和拼接。
- **CLI**支持工程检查、修订、预览与提交，OpenRaster 图层检查和拆分，以及 PNG、ORA、PSD、SVG、Aseprite 和 Inochi2D 等格式的相应导出。
- **像素动画**可以导出 Aseprite、精灵表和 MP4。MP4 导出需要 [FFmpeg](https://ffmpeg.org/download.html) 在 `PATH` 中。
- **Agent Skill**提供参考诊断、分层绘画和动画导出的操作流程。可以直接调用 CLI，也可配置本地 MCP。
- **布料运行器**随应用安装，可用于配套的 Inochi2D 实时布料包。

## 快速开始

打开开始菜单中的 **Dezirobroso CLI**。

```powershell
dezirobroso capabilities
dezirobroso init drawing
dezirobroso export -format ora -out drawing.ora drawing
```

在工作台打开 `drawing` 或 `drawing.ora`。打开已有动画后，可直接在像素动画面板导出，也可以在 CLI 中运行：

```powershell
dezirobroso pixel-animation -format mp4 -all-frames -out animation.mp4 animation.aseprite
```

## Agent Skill 和 MCP

把安装目录 `skills\dezirobroso` 复制到 Codex 的用户 skills 目录（通常为 `%USERPROFILE%\.codex\skills`）。重启后用 `$dezirobroso` 调用。也可以从仓库复制同名 [Skill 目录](skills/dezirobroso)。

安装版自带 MCP 的运行时和 Inochi2D 验证组件。把安装目录下 `dezirobroso-mcp\dezirobroso-mcp.exe` 的完整路径设为 MCP 客户端的 stdio 命令，并传入 `--workspace` 和已存在的画稿目录。客户端配置示例中请替换两个路径。

```toml
[mcp_servers.dezirobroso]
command = 'C:\Users\YourName\AppData\Local\Programs\Dezirobroso\dezirobroso-mcp\dezirobroso-mcp.exe'
args = ['--workspace', 'D:\Art']
```

MCP 会自动找到同一安装中的 CLI。升级时，把原有 MCP 服务项更新为上述配置。生成的文件默认写入画稿工作区下的 `out\agent-workbench`。

## 从源码构建

构建机需要 Windows x64、PowerShell 7、Go 1.27.3、64 位 Python 3.11 和 Inno Setup 6。然后从仓库根目录运行：

```powershell
go test ./cmd/... ./internal/... ./pilot/development/cloth/live
go -C desktop/mygo test ./...
./packaging/build-windows.ps1 -Version 0.1.1
```

安装程序和 SHA-256 校验文件写入 `out/releases/v0.1.1`。构建脚本在独立的虚拟环境中封装 MCP。安装目录的 `licenses` 包含随应用分发的第三方组件许可。
