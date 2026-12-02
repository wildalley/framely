<p align="center"><img src="assets/app-icon.svg" width="96" alt="Framely 图标"></p>

# Framely · 取景

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/framely)

轻量、原生、驻留托盘的跨平台桌面截图与录屏工具——集 **智能截图、标注裁剪、钉图、长截图、录屏转 GIF、离线取字/表格导出 Excel 与翻译** 于一体。

基于 **Go + MyGo 原生 UI** 与 **Rust 原生 ONNX 推理引擎** 构建，支持 **Windows、Linux 与 macOS**。一次框选即可完成复制、保存、标注、钉图、长截图、录屏、取字、提表格或翻译；每张图片独立开窗，关闭即释放内存与编辑历史。

[下载最新版](https://github.com/wildalley/framely/releases/latest) · [更新日志](CHANGELOG.md) · [发布说明](docs/releases/v0.6.1.md) · [使用与开发说明](docs/NATIVE.md) · [问题反馈](https://github.com/wildalley/framely/issues)

![Framely 原生截图编辑器](docs/images/framely.png)

## 核心功能

| 模块 | 能力 |
| --- | --- |
| **智能截图与自动吸附** | 悬停自动识别窗口与内部 UI 卡片/面板，单击即选，滚轮/`Tab` 切换嵌套层级，拖动照常自由框选；内置放大镜与 `#RRGGBB` 取色。 |
| **标注、裁剪与美化导出** | 矩形、椭圆、箭头、画笔、荧光笔、区域高亮、序号（`N`）、文字、像素马赛克与高斯模糊；支持画布内二次裁剪（`C`）、`Ctrl+D` 复制标注、400% 自由缩放平移、6 套美化背景预览及默认目录 `Ctrl+S` 一键直存。 |
| **液态玻璃与外观主题** | 支持「跟随系统 / 浅色 / 深色」即时切换、「原生系统蓝 / 极致石墨灰」配色，以及可开关的 **MyGo 液态玻璃质感**（浅色折射玻璃 + 深色黑曜烟熏磨砂，全套浮空工具栏、样式弹窗、悬浮控制台与设置/OCR/录屏窗口风格统一；macOS / Windows 11 同步启用原生毛玻璃）。 |
| **无边框钉图** | 置顶悬停显示，支持拖动、滚轮缩放、`Ctrl/Alt+滚轮` 调节不透明度（20%–100%）、鼠标穿透（托盘一键恢复）与双击返回编辑。 |
| **滚动长截图** | Windows / Linux 支持自动/手动滚动拼接、动态固定侧栏去重、独立实时预览、暂停、撤回与完成。 |
| **区域录屏与 GIF** | 沿用截图或上次区域，支持 30/60 fps MP4、720p–4K、3/5 秒倒计时、暂停/继续与画面预览剪辑导出 GIF；Linux 支持录制系统声与麦克风。 |
| **离线取字与表格导出** | 内置中英文 PP-OCRv6 模型，支持选词/单字/拖动扫选复制；自动识别框线与无框线表格，支持单元格编辑与导出标准 Excel（`.xlsx`）、CSV、TSV、Markdown。 |
| **离线与在线翻译** | 支持按需下载本机离线中英模型，或配置 DeepL、百度、腾讯、OpenAI 兼容接口（仅发送识别文字，不上传图片）。 |

## 下载与安装

当前版本为 **v0.6.1**。发行包已内置屏幕采集、录屏与离线 OCR 组件，无需额外安装 Go、Python 或 FFmpeg（离线翻译模型在设置中按需下载）。

从 [GitHub Releases](https://github.com/wildalley/framely/releases/latest) 下载对应平台附件（发布页附 `SHA256SUMS`）：

| 平台 | 安装包 |
| --- | --- |
| Windows x64 | `framely-0.6.1-windows-amd64-setup.exe` / `framely-0.6.1-windows-amd64-portable.zip` |
| macOS 15+ (Apple Silicon) | `framely-0.6.1-darwin-arm64.dmg` |
| macOS 15+ (Intel) | `framely-0.6.1-darwin-amd64.dmg` |
| Ubuntu / Debian x64 | `framely-0.6.1-linux-amd64.deb`（`sudo apt install ./framely-0.6.1-linux-amd64.deb`） |
| Arch Linux x64 | `framely-0.6.1-1-x86_64.pkg.tar.zst`（`sudo pacman -U ./framely-0.6.1-1-x86_64.pkg.tar.zst`） |
| 其他 Linux x64 | `framely-0.6.1-linux-amd64-portable.tar.gz`（解压后执行 `./install.sh`） |

> 升级前请先从托盘选择「退出 Framely」，再安装并启动新版。

## 快速上手

- **默认截图快捷键**：Windows `Win+Shift+S` · macOS `⌘+⇧+S` · Linux `Super+Shift+S`（可在设置中自定义）。
- **选区快捷操作**：悬停单击选中识别区域、滚轮/`Tab` 切层级、`Enter` 直接复制、双击钉图、`C` 复制颜色、`R` 重复上次区域、`Esc` 取消。
- **编辑器快捷键**：`Ctrl/Cmd+C` 复制、`Ctrl/Cmd+S` 保存、`Ctrl/Cmd+D` 复制标注、`Ctrl/Cmd+滚轮` 缩放、`C` 裁剪、`N` 序号、`Ctrl/Cmd+W` 关闭。

```bash
framely                 # 启动或唤起托盘实例
framely --capture       # 区域截图
framely --scroll        # 长截图（Windows / Linux）
framely --record        # 沿用上次区域录屏；录制中再次执行结束保存
framely --ocr           # 框选取字
framely --translate     # 框选并翻译
framely --color         # 独立取色器（Windows / Linux）
framely --repeat        # 重复上次区域（Windows / Linux）
framely ./example.png   # 打开图片进入编辑器
```

## 隐私与平台支持

- **本地优先**：截图、标注、OCR 识别、表格导出与离线翻译均在本机完成，绝不上传图片。在线翻译仅在你主动配置后向所选 HTTPS 接口发送文字，密钥存储在系统密钥库。
- **Linux**：需 GTK3、AppIndicator、PipeWire 与对应桌面 `xdg-desktop-portal`（支持 `niri` / `Hyprland` 窗口吸附与控制条定位）。
- **Windows**：支持 Windows 10 1903+（Windows Graphics Capture，Windows 11 同步启用原生毛玻璃）。
- **macOS**：需 macOS 15+（暂不支持长截图、独立取色器与重复上次区域）。

## 技术栈与源码构建

| 层次 | 技术实现 |
| --- | --- |
| 应用与原生 UI | Go 1.27 + [MyGo](https://github.com/egoist/mygo) 0.10（原生窗口 + `plugins/glass` 液态玻璃） |
| 采集与录屏 | Linux PipeWire / Portal、Windows WGC、macOS ScreenCaptureKit + 精简 LGPL FFmpeg |
| 离线 OCR / 翻译 | Rust 原生 Worker（`workers/ocr-native`）+ ONNX Runtime C API（PP-OCRv6 / OPUS-MT） |

构建需 **Go 1.27.3+** 与 **Rust（cargo）** 工具链：

```bash
git clone https://github.com/wildalley/framely.git
cd framely

# 测试与静态检查
go test -race ./...
go vet ./...
cargo test --manifest-path workers/ocr-native/Cargo.toml

# 构建当前平台原生组件并打包（Linux x64 示例）
python3 scripts/build-components.py
go tool mygo build -platform linux/amd64 -skip-installer -skip-dmg -skip-notarize
python3 scripts/package-release.py
```

详细平台依赖、快捷键与集成说明见 [使用与开发说明](docs/NATIVE.md)、[OCR 说明](docs/OCR_WORKFLOW.md) 与 [录屏说明](docs/RECORDING.md)。

## 许可证

采用 [MIT](LICENSE) 许可证；录屏组件使用的精简 LGPL FFmpeg 及第三方模型/词典均随发行包保留对应源码信息与许可证。
