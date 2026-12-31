"""Fixture metric and operator coverage checks without optional ML dependencies."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
import zipfile


ROOT = Path(__file__).parent
spec = importlib.util.spec_from_file_location("bench", ROOT / "benchmark-ocr.py")
bench = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bench)


class InferenceTests(unittest.TestCase):
    def test_sdk_license_names(self):
        spec = importlib.util.spec_from_file_location("build_ocr", ROOT / "build-ocr-native.py")
        build = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(build)
        for name in ("LICENSE", "LICENSE.txt"):
            with tempfile.TemporaryDirectory() as folder:
                sdk = Path(folder)
                with zipfile.ZipFile(sdk / "sdk.zip", "w") as archive:
                    archive.writestr(name, "license")
                build.extract_nupkg(sdk / "sdk.zip", sdk, "linux-x64")
                self.assertEqual((sdk / "LICENSE").read_bytes(), b"license")

    def test_metrics(self):
        self.assertEqual(bench.normalize("Ａ ９\n中文：X"), "A9中文:X")
        self.assertEqual(bench.distance("aB3", "ab3"), 1)
        self.assertEqual(bench.distance("编号金额", "编号额"), 1)
        self.assertEqual(bench.distance("", "金额"), 2)

    def test_runtime_ops(self):
        ops = {}
        for line in (ROOT / "ort-cpu.config").read_text(encoding="utf8").splitlines():
            domain, version, names = line.split(";")
            ops[domain, version] = set(names.split(","))
        self.assertLessEqual({"Conv", "ReorderInput", "ReorderOutput"}, ops["com.microsoft.nchwc", "1"])
        self.assertLessEqual({"MatMulInteger", "DynamicQuantizeLinear", "Concat"}, ops["ai.onnx", "11"])
        self.assertIn("DynamicQuantizeMatMul", ops["com.microsoft", "1"])

    def test_decoder_pairs(self):
        data = json.loads((ROOT / "translation-fixtures.json").read_text(encoding="utf8"))
        self.assertEqual(set(data), {"opus-mt-en-zh", "opus-mt-zh-en", "nllb-200-distilled-600M"})
        for m in data.values():
            self.assertRegex(m["revision"], r"^[0-9a-f]{40}$")
            for name in ("encoder_model", "decoder_model", "decoder_with_past_model"):
                entry = m["files"][f"onnx/{name}_quantized.onnx"]
                self.assertRegex(entry["sha256"], r"^[0-9a-f]{64}$")
                self.assertGreater(entry["size"], 0)
