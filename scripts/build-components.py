"""Build host-native workers; Rust + C/C++ toolchains are build dependencies."""
from pathlib import Path
import os
import platform
import shutil
import subprocess
import sys

root = Path(__file__).resolve().parents[1]
os.chdir(root)
system = platform.system()
if system not in ("Linux", "Windows", "Darwin"):
    sys.exit("Components currently target Linux, Windows and macOS")

if "--python-ocr" in sys.argv[1:]:
    uv = shutil.which("uv")
    if uv is None:
        sys.exit("Install uv to build the legacy Python 3.12 OCR runtime")
    venv = root / "build" / "ocr-venv"
    python = venv / ("Scripts/python.exe" if system == "Windows" else "bin/python")
    if not python.is_file():
        subprocess.run([uv, "venv", "--allow-existing", "--python", "3.12", str(venv)], check=True)
    if subprocess.check_output([str(python), "-c", "import sys; print('.'.join(map(str, sys.version_info[:2])))"], text=True).strip() != "3.12":
        sys.exit("build/ocr-venv must use Python 3.12; recreate this build environment")
    subprocess.run([uv, "pip", "sync", "--python", str(python), "--require-hashes", "--only-binary", ":all:",
                    "workers/ocr/requirements.lock", "workers/ocr/rapidocr.lock"], check=True)
    subprocess.run([str(python), "scripts/build-ocr.py"], check=True)
else:
    if shutil.which("cargo") is None:
        sys.exit("Install Rust (cargo) to build the native framely-ocr worker, or pass --python-ocr")
    subprocess.run([sys.executable, "scripts/build-ocr-native.py"], check=True)
if system == "Windows":
    subprocess.run(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "scripts/build-capture.ps1"], check=True)
elif system == "Linux":
    subprocess.run(["bash", "scripts/build-capture.sh"], check=True)
else:
    print("macOS: offline OCR bundled; scrolling capture is not yet supported")

subprocess.run([sys.executable, "scripts/build-media.py"], check=True)

# Retire generated artifacts from the old brand only after all new workers build.
arch = {"AMD64": "amd64", "x86_64": "amd64", "arm64": "arm64", "aarch64": "arm64"}[platform.machine()]
goos = {"Windows": "windows", "Linux": "linux", "Darwin": "darwin"}[system]
workers = root / "resources" / f"{goos}-{arch}" / "workers"
for artifact in workers.glob("screenpin-*"):
    if artifact.is_dir():
        shutil.rmtree(artifact)
    else:
        artifact.unlink()
(workers / "media-licenses/screenpin-media-source.tar.gz").unlink(missing_ok=True)
