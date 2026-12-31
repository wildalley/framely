"""Reject mixed old/new OCR bundles before collecting release installers."""
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("package_release", Path(__file__).with_name("package-release.py"))
package = importlib.util.module_from_spec(spec)
spec.loader.exec_module(package)


class PortableInstallerTests(unittest.TestCase):
    def test_changed_sdk_installer_requires_review(self):
        with self.assertRaisesRegex(ValueError, "archive handling changed"):
            package.linux_portable_installer("#!/bin/sh\n")

    @unittest.skipUnless(sys.platform == "linux", "Linux installer")
    def test_extracted_runtime_and_explicit_archive(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "portable app"
            source.mkdir()
            for name in ("framely", "framely.png", "framely.desktop", "LICENSE"):
                (source / name).write_text(name, encoding="utf-8")
            (source / "framely").chmod(0o755)
            (source / "workers").mkdir()
            (source / "workers/worker").touch()
            script = source / "install.sh"
            # Run the injected bootstrap with the same variables as the SDK.
            # The SDK continues by extracting the selected archive.
            script.write_text(package.portable_archive_fallback('''#!/bin/sh
set -eu
name=framely
work="$1"
archive="${2:-}"
\tif [ -z "$archive" ]; then
\t\texit 1
\tfi
tar -tzf "$archive"
'''), encoding="utf-8")
            result = subprocess.check_output(["sh", str(script), str(root)], text=True)
            names = result.splitlines()
            self.assertIn("framely", names)
            self.assertIn("framely.desktop", names)
            self.assertIn("workers/worker", names)
            self.assertNotIn("screenpin.desktop", names)
            # An explicit archive must still work without adjacent binaries.
            (source / "framely").unlink()
            explicit = subprocess.check_output(["sh", str(script), str(root), str(root / "portable.tar.gz")], text=True)
            self.assertEqual(result, explicit)


class BundleResourceTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.resources = Path(self.temp.name)
        self.worker = self.resources / "framely-ocr"
        (self.worker / "licenses").mkdir(parents=True)
        (self.worker / "models").mkdir()
        (self.worker / "licenses/LICENSE.jieba").write_text("license", encoding="utf-8")
        exe = self.worker / "framely-ocr"
        exe.write_bytes(b"worker")
        (self.worker / "libonnxruntime.so").write_bytes(b"ort")
        (self.worker / "models/det.onnx").write_bytes(b"model")
        self.manifest = {
            "offline": True, "protocol": 2, "engine": "native-rust-ort",
            "worker_sha256": hashlib.sha256(b"worker").hexdigest(),
            "ort_libraries": ["libonnxruntime.so"],
            "model_sha256": {"det.onnx": hashlib.sha256(b"model").hexdigest()},
        }

    def verify(self):
        (self.worker / "manifest.json").write_text(json.dumps(self.manifest), encoding="utf-8")
        package.verify_ocr_resources(self.resources, "linux")

    def test_current_resources_pass(self):
        self.verify()

    def test_stale_or_incomplete_manifest_is_rejected(self):
        for field, value in (("protocol", 1), ("engine", "python-rapidocr"), ("worker_sha256", "old"),
                             ("ort_libraries", []), ("model_sha256", {}),
                             ("model_sha256", {"det.onnx": "0" * 64})):
            old = self.manifest[field]
            self.manifest[field] = value
            with self.assertRaises(ValueError, msg=field):
                self.verify()
            self.manifest[field] = old

    def test_darwin_runs_resigned_worker_instead_of_hashing(self):
        self.manifest["worker_sha256"] = "changed-by-codesign"
        (self.worker / "manifest.json").write_text(json.dumps(self.manifest), encoding="utf-8")
        with patch.object(package.subprocess, "check_output", return_value="framely-ocr 0.5.0 (native-rust-ort)\n") as run:
            package.verify_ocr_resources(self.resources, "darwin")
        run.assert_called_once()
        with patch.object(package.subprocess, "check_output", return_value="something else\n"):
            with self.assertRaisesRegex(ValueError, "Unexpected OCR worker"):
                package.verify_ocr_resources(self.resources, "darwin")

    def test_runtime_files_and_licenses_are_required(self):
        (self.worker / "libonnxruntime.so").unlink()
        with self.assertRaisesRegex(ValueError, "ONNX Runtime library"):
            self.verify()
        (self.worker / "libonnxruntime.so").write_bytes(b"ort")
        (self.worker / "licenses/LICENSE.jieba").unlink()
        with self.assertRaisesRegex(ValueError, "license"):
            self.verify()


class MediaResourceTests(unittest.TestCase):
    def test_media_bundle_rejects_missing_or_modified_runtime(self):
        with tempfile.TemporaryDirectory() as directory:
            resources=Path(directory)
            files={}
            for name in ("framely-record", "framely-ffmpeg"):
                data=(name.encode()*10000)
                (resources/name).write_bytes(data)
                files[name]=hashlib.sha256(data).hexdigest()
            (resources/"media-manifest.json").write_text(json.dumps({"protocol":1,"ffmpeg":"9.0.2","files":files}))
            licenses=resources/"media-licenses";licenses.mkdir()
            for name in ("COPYING.FFmpeg.LGPLv2.1","README.txt","framely-media-source.tar.gz"):
                (licenses/name).write_bytes(b"fixture")
            (licenses/"BUILD.json").write_text(json.dumps({"source":"https://ffmpeg.org/releases/ffmpeg-9.0.2.tar.xz","sha256":"a"*64}))
            with patch.object(package.subprocess,"check_output",side_effect=["2\n","ffmpeg version 9.0.2\n"]):
                package.verify_media_resources(resources,"linux")
            (resources/"framely-record").write_bytes(b"changed"*20000)
            with self.assertRaisesRegex(ValueError,"hash mismatch"):
                package.verify_media_resources(resources,"linux")


if __name__ == "__main__":
    unittest.main()
