"""Linux offline decoder checks. Times include worker startup and graph loading."""
import argparse
import json
import os
from pathlib import Path
import statistics
import subprocess
import tempfile
import time


def cases(root):
    en = "Choose the area to capture, then press Enter to save the image in your local folder."
    zh = "请选择要截取的区域，然后按回车键将图片保存到本地文件夹。"
    for direction, short, text in [("en-zh", "Hello world", en), ("zh-en", "你好，世界！", zh)]:
        folder = root / ("opus-mt-" + direction)
        yield direction, folder, "mixed", [short, "", text, "2026"]
        yield direction, folder, "long", [" ".join([text] * 3)]
        # Boundaries and empty lines must survive multiple 16-item batches.
        yield direction, folder, "multi", [short] * 16 + ["", short]
        if direction == "en-zh":
            yield direction, folder, "paragraph", [
                "The new release adds a preview window. Select the region you want to capture. "
                "Scroll down slowly until the last row is visible. You can pause at any time. "
                "When you are finished, save the result as a PNG file and close the editor."
            ]
    folder = root / "nllb-200-distilled-600M"
    yield "nllb:en-ja", folder, "mixed", ["Hello world", "", "Save this image."]
    yield "nllb:zh-en", folder, "short", ["你好，世界！"]


def run(worker, folder, direction, lines, cached):
    env = {**os.environ, "FRAMELY_KV_CACHE": str(int(cached))}
    env.pop("FRAMELY_ORT_LIB", None)
    with tempfile.TemporaryDirectory() as tmp:
        rss = Path(tmp) / "peak"
        start = time.monotonic()
        proc = subprocess.run(["/usr/bin/time", "-f", "%M", "-o", rss, worker, "--translate",
                               folder, direction], env=env, capture_output=True, text=True,
                              input=json.dumps({"lines": lines}, ensure_ascii=False), timeout=120)
        elapsed = time.monotonic() - start
        if proc.returncode:
            raise RuntimeError(proc.stderr[-1000:])
        response = json.loads(proc.stdout)
        if "error" in response:
            raise RuntimeError(response["error"])
        result = response["lines"]
        if len(lines) != len(result) or any(bool(a) != bool(b) for a, b in zip(lines, result)):
            raise RuntimeError("incorrect line mapping")
        return result, elapsed, int(rss.read_text(encoding="utf8")) / 1024, proc.stderr.count("KV decode fallback")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("worker", type=Path)
    parser.add_argument("models", type=Path)
    parser.add_argument("--reference", type=Path, help="full runtime worker with same cache support")
    parser.add_argument("--repeat", type=int, default=1)
    parser.add_argument("--report", type=Path, required=True)
    parser.add_argument("--case", action="append", help="limit cases, e.g. en-zh/paragraph")
    args = parser.parse_args()
    if args.repeat < 1:
        parser.error("repeat must be positive")
    report = []
    for direction, folder, name, lines in cases(args.models):
        if args.case and f"{direction}/{name}" not in args.case:
            continue
        if not (folder / "decoder_with_past_model_quantized.onnx").is_file():
            raise FileNotFoundError(f"Missing incremental graph in {folder}")
        row = dict(direction=direction, case=name)
        for cached, key in [(False, "prefix"), (True, "cached")]:
            runs = [run(args.worker, folder, direction, lines, cached) for _ in range(args.repeat)]
            result = runs[0][0]
            if any(r[0] != result for r in runs):
                raise RuntimeError(f"unstable output {direction}/{name}/{key}")
            if args.reference:
                ref = run(args.reference, folder, direction, lines, cached)
                if ref[0] != result or ref[3] != runs[0][3]:
                    raise RuntimeError(f"runtime changed output or retry count {direction}/{name}/{key}")
            row[key] = dict(lines=result, retries=runs[0][3], seconds=round(statistics.median(r[1] for r in runs), 3),
                            peak_mib=round(max(r[2] for r in runs), 1))
        a, b = row["prefix"], row["cached"]
        row["different"] = sum(x != y for x, y in zip(a["lines"], b["lines"]))
        report.append(row)
        print(direction, name, a["seconds"], b["seconds"], a["peak_mib"], b["peak_mib"],
              "changed", row["different"], "retries", b["retries"], flush=True)
    if not report:
        parser.error("No matching cases")
    args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf8")


if __name__ == "__main__":
    main()
