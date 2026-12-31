# Agent Note: 精简推理运行时与缓存解码

Status: implemented

## Problem
[前一轮体积实验](2026-12-30-native-optimization.md)只验证了少量 OCR 样本。原始模型和可选翻译包共享运行时，算子覆盖及增量解码的输出差异需要分别验证。

## Decision
[量化工具](../../../../scripts/experiment-ocr.py)默认只处理识别模型词表投影层。Linux amd64 的[裁剪构建](../../../../scripts/build-reduced-ort.py)使用[算子清单](../../../../scripts/ort-cpu.config)，纳入原始图、优化图和 CPU 在加载时才生成的 NCHWc 布局转换及卷积，关闭遥测。候选组件与发行资源分目录构建。

[翻译 Worker](../../../../workers/ocr-native/src/marian.rs)仅在存在配套解码图且显式启用 FRAMELY_KV_CACHE=1 时增量解码。OPUS-MT 的增量会话开启内存池。每批由 [Rust](../../../../workers/ocr-native/src/ort.rs) 管理[原生缓存](../../../../workers/ocr-native/src/ort_shim.c)生命周期，跨步复用编码器键值，逐步替换解码器键值。缓存路径异常时复用编码状态并从头执行完整前缀。

## Alternatives considered
量化全部常量 MatMul 可再省约 685 kB，但首组 4 张小字号表格各多错一字。直接使用 ORT 转换清单可简化构建，但实测会缺少 com.microsoft.nchwc.Conv。单线程减少线程池占用，但两组长文未获得明显提速。默认开启缓存有利于部分长文，但会改变译文并提高峰值内存。

## Consequences
Linux 候选组件由 59.1 MiB 缩至 34.4 MiB。正式包继续使用官方库和原始模型。双向 OPUS-MT 与 NLLB 需另行准备各自缓存图，避免默认下载额外权重。异常回退无法消除所有生成差异。未验证 Windows 和 macOS 的裁剪库、真实用户截图或其他 CPU 指令集。

## Testing
[复现方法与结果](../../../../docs/OCR_WORKFLOW.md)包含原生推理和基准命令。199 张图共 9467 字符，两版均错 63 字，198 张标准化输出一致。9 组翻译分别在相同解码模式下对照两个运行时，译文和回退次数相同；切换缓存时有 4 组译文不同。测试覆盖缺失和无效缓存图、重复输出回退、空行及跨批处理。Go 测试和 vet、Rust 两种构建各 12 项、Python 31 项及 C 严格语法检查均通过。
