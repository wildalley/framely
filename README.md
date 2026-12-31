<p align="center"><img src="assets/app-icon.svg" width="96" alt="Framely 图标"></p>

# Framely · 取景

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/framely)

轻量、原生、驻留托盘的跨平台桌面截图与录屏工具——集 **智能截图、标注裁剪、钉图、长截图、录屏转 GIF、离线取字/表格导出 Excel 与翻译** 于一体。

基于 **Go + MyGo 原生 UI** 与 **零第三方依赖的 Rust 原生 ONNX 推理引擎** 构建，支持 **Windows、Linux 与 macOS**。一次框选即可完成复制、保存、标注、钉图、长截图、录屏、取字、提表格或翻译；每张图片独立开窗，关闭即销毁，全部窗口空闲后自动回收内存。

[下载最新版](https://github.com/wildalley/framely/releases/latest) · [更新日志](CHANGELOG.md) · [发布说明](docs/releases/v0.8.0.md) · [开发说明](docs/NATIVE.md) · [问题反馈](https://github.com/wildalley/framely/issues)

![Framely 原生截图编辑器](docs/images/framely.png)

## 核心功能

| 模块 | 能力 |
| --- | --- |
| **智能截图与自动吸附** | 唤起即按当前光标位置首帧吸附窗口与内部 UI 卡片/面板，单击即选，滚轮/`Tab` 切换嵌套层级，按住 `Alt` 临时关闭吸附；拖动句柄支持 5px 边缘磁吸对齐与 `Ctrl+方向键` 调尺寸；内置放大镜与 `#RRGGBB` 取色。 |
| **标注、裁剪与美化导出** | 矩形、椭圆、箭头、画笔、荧光笔、区域高亮、序号（`N`）、文字、像素马赛克与高斯模糊；二级属性栏统一位于主工具栏下方，不遮挡画面；支持画布内二次裁剪（`C`，可撤销）、`Ctrl/Cmd+D` 复制标注、400% 自由缩放平移、6 套美化背景预览及默认目录 `Ctrl/Cmd+S` 一键直存。 |
| **液态玻璃与外观主题** | 支持「跟随系统 / 浅色 / 深色」即时切换、「原生系统蓝 / 极致石墨灰」配色，以及可开关的 **MyGo 液态玻璃质感**（浅色折射玻璃 + 深色黑曜烟熏磨砂）；液态玻璃模式下编辑器仅呈现纯截图，工具栏与属性栏置于独立透明附着浮窗（`Flyout`）随图移动，全套控制台与设置/OCR/录屏窗口风格统一；macOS / Windows 11 同步启用原生毛玻璃。 |
| **无边框钉图** | 置顶悬停显示，支持拖动、滚轮缩放、`Ctrl/Cmd/Alt+滚轮` 调节不透明度（20%–100%）、鼠标穿透（托盘一键恢复）与双击返回编辑。 |
| **滚动长截图** | Windows / Linux 统一支持透明选区边框、贴边悬浮玻璃控制条与独立实时预览卡，支持自动/手动滚动拼接、动态固定侧栏去重、暂停、撤回与完成。 |
| **区域录屏与 GIF** | 沿用截图或上次区域，支持 30/60 fps MP4、720p–4K、无/3/5 秒倒计时、暂停/继续与带画面预览的双端时间轴剪辑导出 GIF；Windows 与 Linux 支持录制系统声与麦克风及录制中实时开关麦克风（macOS 当前仅录画面）。 |
| **离线取字与表格导出** | 内置中英文 PP-OCRv6 模型，支持选词/单字/拖动扫选复制；识别有框线和无框线表格，重建横向及纵向合并单元格，支持单元格编辑与导出标准 Excel（`.xlsx`）、CSV、TSV、Markdown。 |
| **离线与在线翻译** | 可按需下载轻量离线模型（OPUS-MT、NLLB），也可使用本地 GGUF 模型（需另装兼容推理引擎），或配置 DeepL、百度、腾讯、OpenAI 兼容接口（仅发送识别文字，不上传图片）。 |

## 下载与安装

当前版本为 **v0.8.0**。发行包已内置屏幕采集、录屏与离线 OCR 组件，无需额外安装 Go、Python 或 FFmpeg（离线翻译模型在设置中按需下载）。

从 [GitHub Releases](https://github.com/wildalley/framely/releases/latest) 下载对应平台附件（发布页附 `SHA256SUMS`）：

| 平台 | 安装包 |
| --- | --- |
| Windows x64 | `framely-0.8.0-windows-amd64-setup.exe` / `framely-0.8.0-windows-amd64-portable.zip` |
| macOS 15+ (Apple Silicon) | `framely-0.8.0-darwin-arm64.dmg` |
| macOS 15+ (Intel) | `framely-0.8.0-darwin-amd64.dmg` |
| Ubuntu / Debian x64 | `framely-0.8.0-linux-amd64.deb`（`sudo apt install ./framely-0.8.0-linux-amd64.deb`） |
| Arch Linux x64 | `framely-0.8.0-1-x86_64.pkg.tar.zst`（`sudo pacman -U ./framely-0.8.0-1-x86_64.pkg.tar.zst`） |
| 其他 Linux x64 | `framely-0.8.0-linux-amd64-portable.tar.gz`（解压后执行 `./install.sh`） |

> 升级前请先从托盘选择「退出 Framely」，再安装并启动新版。应用内置**非强制 GitHub 自动更新检查**，发现新版时可在设置中查看更新日志、忽略该版本，或直接下载并通过 `SHA256SUMS` 校验当前平台安装包（可在「设置 → 常规」关闭）。

## 快速上手

- **默认截图快捷键**：Windows `Win+Shift+S` · macOS `⌘+⇧+S` · Linux `Super+Shift+S`（长截图推荐 `Super+Shift+L`、录屏推荐 `Super+Shift+R`，均可在设置中自定义）。
- **选区快捷操作**：悬停单击选中识别区域、滚轮/`Tab` 切层级、按住 `Alt` 临时关闭吸附/磁吸、方向键平移 / `Ctrl+方向键` 调尺寸（加 `Shift` 为 10px）、`Enter` 直接复制、双击钉图、`C` 复制颜色、`R` 重复上次区域、`Esc` 取消。
- **编辑器快捷键**：`Ctrl/Cmd+C` 复制、`Ctrl/Cmd+S` 保存、`Ctrl/Cmd+D` 复制标注、`Ctrl/Cmd+滚轮` 缩放、`C` 裁剪、`N` 序号、`Alt+左键拖动` 任意工具下移动窗口、`Ctrl/Cmd+W` 关闭。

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

## 隐私、内存与平台支持

- **本地优先**：截图、标注、OCR 识别、表格导出与离线翻译均在本机完成，绝不上传图片。在线翻译仅在你主动配置后向所选 HTTPS 接口发送文字，密钥存储在系统密钥库；非强制版本更新仅请求 GitHub Releases，下载强制校验 `SHA256SUMS` 且拦截跨站/降级重定向，可在设置中关闭。
- **内存自动回收**：每张图片独立开窗、关闭即销毁；截图/录屏/OCR 任务结束后满 3 秒（即使仍保留编辑窗、钉图或结果窗），自动释放位图 CPU mipmap 并归还 Go 与平台原生空闲堆（Linux `malloc_trim(0)` / Windows 工作集裁剪）。
- **Linux**：需 GTK3、AppIndicator、PipeWire、VA-API 与对应桌面 `xdg-desktop-portal`（原生窗口吸附支持 `niri`、`Hyprland`、`Sway` 及纯 X11，其余桌面自动回退像素边缘识别）。
- **Windows**：支持 Windows 10 1903+（Windows Graphics Capture，Windows 11 同步启用原生毛玻璃）。
- **macOS**：需 macOS 15+（暂不支持长截图、独立取色器与重复上次区域）。

## 技术栈与源码构建

| 层次 | 技术实现 |
| --- | --- |
| 应用与原生 UI | Go 1.27.4 + [MyGo](https://github.com/egoist/mygo) 0.11.1（原生窗口 + `Flyout` 附着浮窗 + `plugins/glass` 液态玻璃） |
| 采集与录屏 | Linux PipeWire / Portal、Windows WGC、macOS ScreenCaptureKit + 精简 LGPL FFmpeg 9.0.2 |
| 离线 OCR / 翻译 | 零第三方 Crate 依赖的 Rust 原生 Worker（`workers/ocr-native`）+ ONNX Runtime C API（PP-OCRv6 / OPUS-MT） |

构建需 **Go 1.27.4+**、**Rust（`cargo`）**、**Python 3** 与对应平台 C/C++ 编译工具链（Linux 需 PipeWire / VA-API 开发头文件与 NASM）：

```bash
git clone https://github.com/wildalley/framely.git
cd framely

# 测试与静态检查
go test -race ./...
go vet ./...
cargo test --manifest-path workers/ocr-native/Cargo.toml

# 构建当前平台原生组件并打包（Linux x64 示例）
python3 scripts/build-components.py
go tool mygo build -platform linux/amd64 -skip-dmg -skip-notarize
python3 scripts/package-release.py
```

更多细节可参考 [OCR 说明](docs/OCR_WORKFLOW.md)、[录屏说明](docs/RECORDING.md) 与 [历史开发文档](docs/NATIVE.md)。

## 许可证

采用 [MIT](LICENSE) 许可证；录屏组件使用的精简 LGPL FFmpeg 及第三方模型/词典均随发行包保留对应源码信息与许可证。
