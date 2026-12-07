# OCR 流程与词块选择

离线取字与离线翻译现已切换为 **原生 Rust 推理 Worker（`workers/ocr-native`）+ 官方 ONNX Runtime C API**，彻底移除 PyInstaller / Python / OpenCV / NumPy 及 EOL OpenSSL 1.1.1 依赖，继续使用 `PP-OCRv6-small` CPU 模型与按需下载的 `OPUS-MT`（Marian）中英模型。

## 使用流程

```mermaid
flowchart LR
  A[托盘框选取字 / --ocr] --> B[截图选区]
  C[图片窗口识别] --> D[整图或框选]
  D --> E[等待全局 OCR 名额]
  B --> E
  E --> F[仅合成识别区域]
  F --> G[复用本地模型 · 逐块返回]
  G --> H[点选 / 拖动扫选 / Shift 连选 / 单字]
  H --> I[按原文顺序组合复制]
  H --> J[全文编辑与复制 / 离线或在线翻译]
```

- 中文使用本地词频表分词；英文、版本、数字、邮箱和网址尽量不拆开。
- 全选复制保留原始空白与换行；跳选英文词时补空格，跨行选择保留换行。
- 识别进度中的选中内容会尽量保留。插入新行时匹配未变化的独立文本行；无法确定身份的重复行不自动选中。
- 单字模式用于精确选取；只选中词的一部分再切回分词时，不会额外选中整个词。
- 鼠标拖动扫过词块可连续选中；从已选词块开始则连续取消。同一手势划回不会反复切换，快速移动会检查两个指针采样点之间经过的词块。保留点击、Shift 连选和方向键/空格；列表滚动后按实际可见位置命中，进度更新、切换分词模式/页签或关闭会终止旧手势。
- 大量词块使用虚拟列表；结果合并和分词在识别线程执行，UI 只更新文字和选中状态。
- OCR 无磁盘结果缓存，不上传截图；关闭结果窗口释放文字、词块、列表和回调，关闭来源图片也会取消识别。

## 原生推理与协议

- **零第三方 Crate 依赖**：`workers/ocr-native` 仅依赖 Rust 标准库与极简 C 胶水层 `src/ort_shim.c`（直接针对官方 `onnxruntime_c_api.h` 编译并动态加载同目录 `libonnxruntime`），内置纯 Rust DBNet 轮廓/旋转卡壳/外扩/透视矫正、Cls 180° 方向校正、Rec 内嵌字典 CTC 解码，以及纯 Rust SentencePiece Unigram Protobuf 分词器与 Marian 批解码。
- **协议 2 完整兼容**：16 字节请求头为 `SPO2` + 小端 `uint32` 宽、高、RGB 字节数，随后逐行传输 RGB；响应为小端 `uint32` 长度 + JSON（`progress` 与 `result`）。`--server` 模式首次请求加载模型并在空闲 45 秒后退出释放全部内存；`--translate <model_dir> <direction>` 模式单次启动、译完即退。
- **安全边界**：32768 最大边长、32 MP、3 分钟超时（含排队）、20000 文本行、2 MiB 文本；响应单帧最多 16 MiB，总计 32 MiB、最多 1024 条消息，stderr 诊断最多 16 KiB。
- **分词词典**：压缩 338,279 字节，按需解压；采用 jieba MIT 许可词频表的 60,000 个词，发布组件附带 `LICENSE.jieba` 与 ONNX Runtime 许可。

## 本机实测（Linux amd64）

以下为本机集成测试 `SCREENPIN_OCR_INTEGRATION=1 go test -count=1 -v -run TestPackagedOfflineWorker ./internal/ocr` 与打包实测值（不同硬件与图片会有差异）：

| 指标 | 旧版（Python + PyInstaller） | 新版（Rust + ORT C API） |
| --- | ---: | ---: |
| `framely-ocr` 组件解压体积 | ~340 MiB | **59.1 MiB**（二进制 505 KB + ORT 28 MiB + 模型 31 MiB） |
| Linux 便携包 `.tar.gz` 总体积 | 159 MB | **60 MB**（含主程序、录屏、FFmpeg 源码与 OCR 模型） |
| 中英文样例首次识别（冷启动） | 449 ms – 数秒 | **225 ms**（3 行、1 次区块进度） |
| 同一图片复用模型（热识别） | 78 ms | **79 ms**（3 行、1 次区块进度） |
| 2000 × 2200 分块长图 | 3.24 s | **3.22 s**（18 行、4 次区块进度） |

## 后续计划

- Windows / macOS 真机校验原生 `framely-ocr` 与离线翻译模型端到端推理。
- 原图文字框联动高亮与有界结果缓存（结构化表格识别与 `.xlsx` / `.csv` / TSV / Markdown 导出已于 v0.6.0 上线）。
