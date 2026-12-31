# Agent Note: 本地推理、长截图与发行资源优化

Status: implemented

## Problem
GGUF 缺少摘要，文字进入进程参数，NLLB 安装判断与加载条件不符。拼接重复采样，OCR 重复分词，媒体源码与发行清单不一致。

## Decision
[GGUF 下载与调用](../../../../internal/translate/local_llm.go)固定版本、文件大小和摘要，模型校验结果按文件身份和修改时间复用。Unix 通过标准输入发送文字，Windows 使用独立临时文件。[短块批处理](../../../../internal/translate/gguf_batch.go)检查编号并在格式异常时逐块重试。NLLB 目录检查与 [Rust 加载器](../../../../workers/ocr-native/src/marian.rs)保持一致。

[拼接](../../../../internal/scrollshot/stitch.go)缓存上一帧特征，撤销时失效，仅复用已过期且未作为首帧图块的撤销缓冲。[预览](../../../../internal/scrollshot/preview.go)逐行定位图块，内容版本不变时复用只读快照。手动匹配已有 70 ms 间隔，不额外延迟最后一帧。OCR 合并中间进度，复用单次分词的工作空间，按当前模式生成选择数据。

[发行流程](../../../../docs/NATIVE.md)将固定 FFmpeg 源码归档作为独立附件校验。[OCR 实验](../../../../docs/OCR_WORKFLOW.md)输出候选模型和算子清单，保持发行默认值。

## Alternatives considered
逐段启动隔离简单，但重复初始化。大图切片省复制，但会延长整帧生命周期。直接替换模型能缩小安装包，但现有样例不足以覆盖小字、暗色和表格识别精度。

## Consequences
预览增加两行像素和列索引临时空间。GGUF 首次验证需要读完整文件，Windows 异常退出可能留下临时输入。批次超出预算会再次启动进程。默认按完整前缀解码。候选构建与可选增量解码见[精简推理运行时与缓存解码](2026-12-30-onnx-runtime-and-cache.md)。

## Testing
Go 全量测试、竞态检测、静态检查、Windows amd64 与 macOS arm64 交叉编译通过。Rust 11 项及 Python 27 项测试通过。WSL Linux 对照原版本执行两轮基准。预览从约 22.4 ms 降至 4.4 ms，31 帧拼接累计分配从约 316 MB 降至 140 MB。原始和实验模型均通过 Linux 原生双语及长图测试。GGUF 用模拟进程验证输入和批次，未运行真实大模型。未验证跨平台安装包及全部翻译模型。
