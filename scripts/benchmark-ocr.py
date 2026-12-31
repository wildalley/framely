"""Paired end-to-end OCR benchmark on deterministic labelled screenshot fixtures."""
import argparse
import json
import os
from pathlib import Path
import struct
import subprocess
import unicodedata


def normalize(text):
    return "".join(unicodedata.normalize("NFKC", text).split())


def distance(a, b):
    row = list(range(len(b) + 1))
    for i, left in enumerate(a, 1):
        nxt = [i]
        for j, right in enumerate(b, 1):
            nxt.append(min(row[j] + 1, nxt[-1] + 1, row[j-1] + (left != right)))
        row = nxt
    return row[-1]


def cases(fonts, holdout=False):
    from PIL import Image, ImageDraw, ImageFont

    zh = ["截取窗口并复制到剪贴板", "按住鼠标左键拖动选择区域", "识别完成后自动关闭浮窗",
          "数据导出失败，请稍后再试", "图像处理与多语言文字识别", "启用高对比度和深色模式"]
    en = ["Export selected rows as CSV", "Windows Linux and macOS", "Frame rate 60 fps at 1080p",
          "Settings and keyboard shortcuts", "Build 2026.12.30  x64", "Invoice ID AB-0729-051"]
    if holdout:
        zh = ["保存到默认目录或另存为", "会议将在明天下午三点开始", "检查网络连接后重新下载",
              "版本更新与常见问题", "长截图预览窗口已暂停", "浅色界面与系统主题同步"]
        en = ["Cancel or continue?", "No files selected", "Project 42  Revision 3.1",
              "Build passed in 157 ms", "Storage usage 64.8%", "Zoom level 125%"]
    for path in fonts:
        for group, sizes in (("zh", (16, 22)), ("en", (16, 22)), ("small", (10, 12, 14)),
                             ("dark", (12, 18)), ("table", (13, 18))):
            for base_size in sizes:
                size = base_size + int(holdout)
                font = ImageFont.truetype(str(path), size)
                for i in range(3):
                    rows = [[zh[i]], [zh[i+3]]] if group == "zh" else [[en[i]], [en[i+3]]]
                    if group in ("small", "dark"):
                        rows = [[zh[i]], [en[i]], [zh[i+3]], [en[i+3]]]
                    if group == "table":
                        rows = [["编号", "项目", "数量", "金额"], [f"A{i+31}", "显示器", "12", "2400.00"],
                                [f"B{i+48}", "键盘", "36", "864.50"], [f"C{i+15}", "鼠标", "28", "420.80"]]
                        if holdout:
                            rows = [["日期", "地区", "批次", "单价"], [f"09/1{i}", "南京", "L8", "39.90"],
                                    [f"10/2{i}", "上海", "Q5", "521.00"], [f"11/0{i}", "深圳", "H7", "18.60"]]
                    width = 122 if group == "table" else 500
                    height = size + 20
                    dark = group == "dark"
                    img = Image.new("RGB", (width * len(rows[0]) + 24, height * len(rows) + 24),
                                    "#202124" if dark else "white")
                    draw = ImageDraw.Draw(img)
                    for y, row in enumerate(rows):
                        for x, label in enumerate(row):
                            left, top = 12 + x * width, 12 + y * height
                            if group == "table":
                                draw.rectangle((left, top, left+width, top+height), outline="#adb3bb")
                            draw.text((left+8, top+height//2), label, font=font, anchor="lm",
                                      fill="#e8eaed" if dark else "#17212b")
                    yield group, f"{path.name}-{size}-{i}", img, rows, height
    if holdout:
        return
    img = Image.open(Path(__file__).resolve().parents[1] / "internal/ocr/testdata/bilingual.png")
    yield "fixture", "bilingual", img.convert("RGB"), [["ScreenPin OCR test"],
          ["离线文字识别：你好，世界！"], ["Windows 10 / Linux"]], None


def recognize(proc, img, height):
    pixels = img.tobytes()
    proc.stdin.write(struct.pack("<4sIII", b"SPO2", *img.size, len(pixels)) + pixels)
    proc.stdin.flush()
    while True:
        header = proc.stdout.read(4)
        if len(header) != 4:
            raise RuntimeError("worker exited before result")
        length, = struct.unpack("<I", header)
        if not 0 < length <= 16 << 20:
            raise RuntimeError("invalid frame")
        reply = json.loads(proc.stdout.read(length))
        if reply.get("error"):
            raise RuntimeError(reply["error"])
        if reply["type"] == "result":
            break

    def position(line):
        box = line["box"]
        y = sum(pt["y"] for pt in box) / len(box)
        return ((y - 12) // height if height else y, min(pt["x"] for pt in box))

    return normalize("".join(line["text"] for line in sorted(reply["lines"], key=position)))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("--font", type=Path, action="append", required=True)
    parser.add_argument("--report", type=Path, required=True)
    parser.add_argument("--holdout", action="store_true", help="alternate labels, table cells and font sizes")
    args = parser.parse_args()
    records = []
    env = os.environ.copy()
    env.pop("FRAMELY_ORT_LIB", None)
    with subprocess.Popen([args.baseline, "--server"], stdin=-1, stdout=-1, env=env) as a, \
            subprocess.Popen([args.candidate, "--server"], stdin=-1, stdout=-1, env=env) as b:
        for group, name, img, rows, height in cases(args.font, args.holdout):
            truth = normalize("".join("".join(row) for row in rows))
            before, after = (recognize(proc, img, height) for proc in (a, b))
            records.append(dict(group=group, name=name, truth=truth, before=before, after=after,
                                base_errors=distance(truth, before), errors=distance(truth, after)))
    args.report.write_text(json.dumps(records, ensure_ascii=False, indent=2), encoding="utf8")
    print("group samples chars baseline_CER candidate_CER baseline_exact candidate_exact worse better changed")
    for group in sorted({r["group"] for r in records}) + ["all"]:
        data = [r for r in records if group == "all" or r["group"] == group]
        n = sum(len(r["truth"]) for r in data)
        print(group, len(data), n, *(f"{sum(r[k] for r in data)/n:.3%}" for k in ("base_errors", "errors")),
              *(sum(r[k] == 0 for r in data) for k in ("base_errors", "errors")),
              sum(r["errors"] > r["base_errors"] for r in data), sum(r["errors"] < r["base_errors"] for r in data),
              sum(r["before"] != r["after"] for r in data))


if __name__ == "__main__":
    main()
