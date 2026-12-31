"""Stage OCR candidates outside release resources. Requires onnx and onnxruntime."""
import argparse
from pathlib import Path
import shutil

import onnx
from onnxruntime.quantization import QuantType, quantize_dynamic
from onnxruntime.tools.convert_onnx_models_to_ort import OptimizationStyle, convert_onnx_models_to_ort


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("models", type=Path)
    parser.add_argument("output", type=Path, help="new directory for experimental artifacts")
    parser.add_argument("--translation", action="append", type=Path, default=[],
                        help="also collect operators from this translation pack (repeatable)")
    parser.add_argument("--all-matmul", action="store_true", help="compare broader quantization")
    args = parser.parse_args()
    candidate = args.output / "models"
    args.output.mkdir(parents=True, exist_ok=False)
    candidate.mkdir()
    rec = "PP-OCRv6_rec_small.onnx"
    # CPU dynamic quantization of constant MatMul weights only. Keep Conv in FP32.
    for name in (rec, "PP-OCRv6_det_small.onnx", "ch_ppocr_mobile_v2.0_cls_mobile.onnx"):
        source = args.models / name
        dest = candidate / name
        if name == rec:
            model = onnx.load(source)
            # Only quantize the vocabulary projection. Quantizing attention also
            # saves ~685 kB but caused missing characters in small table headers.
            weights = {w.name: list(w.dims) for w in model.graph.initializer}
            heads = [n.name for n in model.graph.node if n.op_type == "MatMul"
                     and weights.get(n.input[1]) == [120, 18710]]
            if len(heads) != 1 or not heads[0]:
                raise ValueError("Unexpected PP-OCRv6 recognition head")
            quantize_dynamic(source, dest, op_types_to_quantize=["MatMul"],
                             nodes_to_quantize=None if args.all_matmul else heads,
                             weight_type=QuantType.QInt8)
        else:
            shutil.copy2(source, dest)
        print(name, source.stat().st_size, "->", dest.stat().st_size)

    # Isolate each pack because encoder/decoder filenames overlap across languages.
    ops = {}
    for index, folder in enumerate([args.models, candidate, *args.translation]):
        # The distributed worker loads ONNX directly. Include pre-fusion ops too.
        paths = sorted(folder.glob("*.onnx"))
        if not paths:
            raise ValueError(f"No ONNX graphs under {folder}")
        for path in paths:
            graph = onnx.load(path, load_external_data=False)
            versions = {o.domain or "ai.onnx": str(o.version) for o in graph.opset_import}
            for node in graph.graph.node:
                domain = node.domain or "ai.onnx"
                ops.setdefault((domain, versions[domain]), set()).add(node.op_type)
            del graph
        out = args.output / f"operators-{index}"
        convert_onnx_models_to_ort(folder.resolve(), output_dir=out.resolve(),
                                   optimization_styles=[OptimizationStyle.Fixed])
    # Include both original and candidate graphs. These configs cover only
    # the supplied packs, and are not a replacement for inference tests.
    for config in args.output.glob("operators-*/*.config"):
        for line in config.read_text(encoding="utf8").splitlines():
            if not line or line.startswith("#"):
                continue
            domain, version, names = line.split(";")
            ops.setdefault((domain, version), set()).update(names.split(","))
    if not ops:
        raise RuntimeError("No ONNX Runtime operator configuration was generated")
    # CPU graph fusions vary across runtime versions and architectures.
    ops.setdefault(("com.microsoft", "1"), set()).update({
        "Gelu", "BiasGelu", "FastGelu", "FusedConv", "FusedMatMul", "MatMulIntegerToFloat",
        "DynamicQuantizeMatMul", "SkipLayerNormalization", "Attention", "QAttention",
        "NhwcConv", "QuickGelu", "BiasSoftmax", "EmbedLayerNormalization"})
    # ORT_ENABLE_ALL adds hardware-dependent NCHWc nodes at session startup.
    ops.setdefault(("com.microsoft.nchwc", "1"), set()).update({
        "AveragePool", "Conv", "GlobalAveragePool", "GlobalMaxPool", "MaxPool",
        "ReorderInput", "ReorderOutput", "Upsample"})
    with (args.output / "required_operators.config").open("w", encoding="utf8") as stream:
        for (domain, version), names in sorted(ops.items()):
            print(domain, version, ",".join(sorted(names)), sep=";", file=stream)


if __name__ == "__main__":
    main()
