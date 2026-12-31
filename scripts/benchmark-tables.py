"""Render labelled table PNGs and exercise the actual Go OCR-to-table pipeline."""
import argparse
import json
import os
from pathlib import Path
import runpy
import subprocess
import tempfile

from PIL import Image, ImageDraw, ImageFont

root = Path(__file__).resolve().parents[1]
bench = runpy.run_path(str(root / "scripts/benchmark-ocr.py"))


def extra(fonts):
    rows = [["城市", "型号", "件数", "费用"], ["广州", "D27", "63", "38.90"],
            ["杭州", "", "21", "260.00"], ["北京", "F39", "85", "71.50"]]
    for path in fonts:
        for kind in ("dark", "double", "borderless"):
            for size in (15, 20):
                dark = kind == "dark"
                img = Image.new("RGB", (616, 200), "#242628" if dark else "white")
                draw = ImageDraw.Draw(img)
                font = ImageFont.truetype(str(path), size)
                for y, row in enumerate(rows):
                    for x, text in enumerate(row):
                        draw.text((28 + x * 146, 37 + y * 42), text, font=font, anchor="lm",
                                  fill="white" if dark else "#151515")
                if kind != "borderless":
                    for i in range(5):
                        for line in [(16, 16+42*i, 600, 16+42*i), (16+146*i, 16, 16+146*i, 184)]:
                            draw.line(line, fill="#595959" if dark else "#879298",
                                      width=2 if kind == "double" else 1)
                yield kind, f"{path.name}-{size}", img, rows


def mixed_codes(font_path):
    """Put true digits, letters and blank cells next to similar-looking IDs."""
    rows = [["代号", "编号", "数量", "金额"], ["A", "A01", "2", "2.30"],
            ["X", "7B", "8", "5.10"], ["2", "78", "", "0.08"],
            ["B", "018", "5", "15.20"], ["S", "O18", "1", "0.07"],
            ["Z", "X2", "0", "6.32"], ["2", "B8", "3", "18.00"]]
    for pitch, size in ((14, 10), (20, 13), (23, 16)):
        img = Image.new("RGB", (310, pitch * len(rows) + 12), "white")
        draw = ImageDraw.Draw(img)
        font = ImageFont.truetype(str(font_path), size)
        for r, row in enumerate(rows):
            for c, value in enumerate(row):
                draw.text((42 + 74*c, 6 + r*pitch + pitch//2), value,
                          font=font, fill="black", anchor="mm")
        for r in range(len(rows)+1):
            draw.line((6, 6+r*pitch, 302, 6+r*pitch), fill="#bbbbbb")
        for c in range(5):
            draw.line((6+c*74, 6, 6+c*74, img.height-6), fill="#bbbbbb")
        yield "mixed", f"{font_path.name}-{size}", img, rows


def round_codes(font_path):
    """Counterexamples for O/0 edits, including equal-looking codes and amounts."""
    rows = [["编号", "序号", "金额"], ["O24", "001", "0.50"], ["024", "002", "0.00"],
            ["A03", "003", "12.00"], ["AO3", "004", "10.01"], ["2O", "005", "15.10"],
            ["20", "006", "10.00"], ["O57", "007", "0.90"], ["B07", "008", "7.00"]]
    for pitch, size in ((15, 11), (18, 12), (22, 15), (26, 18)):
        img = Image.new("RGB", (300, pitch * len(rows) + 12), "white")
        draw = ImageDraw.Draw(img)
        font = ImageFont.truetype(str(font_path), size)
        for r, row in enumerate(rows):
            for c, value in enumerate(row):
                draw.text((16 + 96*c, 6 + r*pitch + pitch//2), value,
                          font=font, fill="#181818", anchor="lm")
        for r in range(len(rows)+1):
            draw.line((6, 6+r*pitch, 294, 6+r*pitch), fill="#cccccc")
        for c in range(4):
            draw.line((6+c*96, 6, 6+c*96, img.height-6), fill="#cccccc")
        yield "round", f"{font_path.name}-{size}", img, rows


def long_table(font_path):
    """A merged header and a vertical group across the first tile seam."""
    font = ImageFont.truetype(str(font_path), 18)
    rows = [["区域", "", "季度", ""], ["", "", "收入", "成本"]]
    for i in range(1, 91):
        rows.append(["华东" if i == 35 else "" if 36 <= i <= 40 else "华北",
                     f"A{i:03}", str(1000+i), str(500+i)])
    spans = [(0, 0, 2, 2), (0, 2, 1, 2), (36, 0, 6, 1)]
    w, h = 130, 38
    img = Image.new("RGB", (4*w+32, len(rows)*h+32), "white")
    draw = ImageDraw.Draw(img)
    for r, row in enumerate(rows):
        for c, text in enumerate(row):
            if not text:
                continue
            nr, nc = next(((a, b) for y, x, a, b in spans if (r, c) == (y, x)), (1, 1))
            x, y = 16+c*w, 16+r*h
            draw.rectangle((x, y, x+nc*w, y+nr*h), outline="#a5a5a5")
            draw.text((x+nc*w//2, y+nr*h//2), text, font=font, anchor="mm", fill="#151515")
    return img, rows, spans


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("components", type=Path, help="directory containing framely-ocr/")
    parser.add_argument("--font", type=Path, action="append", default=[])
    parser.add_argument("--fixtures", type=Path, help="directory with labels.json and numbered screenshot PNGs")
    parser.add_argument("--report", type=Path, required=True)
    parser.add_argument("--mixed", action="store_true", help="include mixed letter/digit and leading zero checks")
    parser.add_argument("--long", action="store_true", help="include the 92-row merged table")
    args = parser.parse_args()
    if not args.font and (not args.fixtures or args.long or args.mixed):
        parser.error("provide --font for generated cases or --fixtures for local screenshots")
    with tempfile.TemporaryDirectory() as tmp:
        cases = []
        def add(group, name, img, rows, spans=()):
            img.save(Path(tmp) / f"{len(cases)}.png")
            cases.append(dict(group=group, name=name, expected=rows, spans=[list(a) for a in spans]))
        if args.fixtures:
            labels = json.loads((args.fixtures / "labels.json").read_text(encoding="utf8"))
            span_file = args.fixtures / "spans.json"
            spans_by_name = json.loads(span_file.read_text(encoding="utf8")) if span_file.exists() else {}
            for i, (name, crop, rows) in enumerate(labels):
                with Image.open(args.fixtures / f"{i}.png") as image:
                    add("screenshot", name, image.convert("RGB"), rows, spans_by_name.get(name, ()))
                cases[-1]["crop"] = crop
        if args.font:
            for hold in (False, True):
                for group, name, img, rows, _ in bench["cases"](args.font, hold):
                    if group == "table":
                        add(group, name, img, rows)
            for entry in extra(args.font):
                add(*entry)
            if args.mixed:
                for path in args.font:
                    for generate in (mixed_codes, round_codes):
                        for entry in generate(path):
                            add(*entry)
            if args.long:
                for path in args.font:
                    add("long", path.name, *long_table(path))
        env = dict(os.environ, FRAMELY_TABLE_FIXTURES=tmp, FRAMELY_COMPONENTS_DIR=str(args.components.resolve()))
        env.pop("FRAMELY_ORT_LIB", None)
        subprocess.run(["go", "test", "-count=1", "-run", "^TestTableOCRFixtures$", "./internal/ocr"],
                       cwd=root, env=env, check=True)
        tables = json.loads((Path(tmp) / "tables.json").read_text(encoding="utf8"))
        structures = json.loads((Path(tmp) / "structure.json").read_text(encoding="utf8"))
        for case, table, structure in zip(cases, tables, structures, strict=True):
            spans = [[r, c, cell["RowSpan"], cell["ColSpan"]]
                     for r, row in enumerate(structure["Rows"] or []) for c, cell in enumerate(row)
                     if cell["RowSpan"] > 1 or cell["ColSpan"] > 1]
            actual = table or []
            expected = case["expected"]
            nonempty = correct = numbers = correct_numbers = 0
            errors = 0
            wrong = 0
            for i in range(max(len(actual), len(expected))):
                a = actual[i] if i < len(actual) else []
                e = expected[i] if i < len(expected) else []
                for j in range(max(len(a), len(e))):
                    want = bench["normalize"](e[j]) if j < len(e) else ""
                    got = bench["normalize"](a[j]) if j < len(a) else ""
                    if want:
                        match = j < len(a) and a[j] == e[j]
                        nonempty += 1
                        correct += match
                        if any(ch.isdigit() for ch in want):
                            numbers += 1
                            correct_numbers += match
                    errors += bench["distance"](want, got)
                    wrong += int(want != got)
            shape = len(actual) == len(expected) and all(len(row) == len(expected[0]) for row in actual)
            case.update(nonempty=nonempty, correct=correct, numbers=numbers, correct_numbers=correct_numbers,
                        actual=actual, shape=shape, actual_spans=spans, merges=spans == case["spans"],
                        strict=actual == expected and spans == case["spans"], errors=errors, wrong=wrong)
        args.report.write_text(json.dumps(cases, ensure_ascii=False, indent=2), encoding="utf8")
        for group in sorted({c["group"] for c in cases}):
            data = [c for c in cases if c["group"] == group]
            print(group, len(data), "shape", sum(c["shape"] for c in data),
                  "merges", sum(c["merges"] for c in data), "strict", sum(c["strict"] for c in data),
                  "normalized", sum(c["shape"] and not c["wrong"] for c in data),
                  "exact nonempty", sum(c["correct"] for c in data), "/", sum(c["nonempty"] for c in data),
                  "with digits", sum(c["correct_numbers"] for c in data), "/", sum(c["numbers"] for c in data),
                  "wrong cells", sum(c["wrong"] for c in data), "edit distance", sum(c["errors"] for c in data))


if __name__ == "__main__":
    main()
