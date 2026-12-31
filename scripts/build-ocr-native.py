"""Build the native Rust + ONNX Runtime C API framely-ocr worker.

Replaces the ~340 MB PyInstaller + Python + OpenCV + NumPy runtime with:
  - framely-ocr (~400 KB Rust binary)
  - official libonnxruntime (~18-24 MB shared library)
  - PP-OCRv6-small ONNX models (~31 MB)
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tarfile
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
ORT_VERSION = "1.31.1"
# ONNX Runtime stopped publishing Intel macOS binaries after 1.23.2.
ORT_VERSION_OVERRIDES = {("darwin", "amd64"): "1.23.2"}

NUGET_RIDS = {
    ("linux", "amd64"): "linux-x64",
    ("linux", "arm64"): "linux-arm64",
    ("windows", "amd64"): "win-x64",
    ("darwin", "arm64"): "osx-arm64",
    ("darwin", "amd64"): "osx-x64",
}

# PP-OCRv6-small models are taken from the RapidOCR wheel, pinned by hash.
RAPIDOCR_VERSION = "3.10.0"
RAPIDOCR_WHEEL_SHA256 = "2fc34e26cd0f48514804a94f8832283039c7334076bff60768b1fed9ad068050"

MODEL_FILES = (
    "PP-OCRv6_det_small.onnx",
    "PP-OCRv6_rec_small.onnx",
    "ch_ppocr_mobile_v2.0_cls_mobile.onnx",
)


def host_target():
    goos = {"Linux": "linux", "Windows": "windows", "Darwin": "darwin"}[platform.system()]
    goarch = {"x86_64": "amd64", "AMD64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[platform.machine()]
    return goos, goarch


def extract_nupkg(nupkg_path, dest_sdk, rid):
    inc_dst = dest_sdk / "include"
    lib_dst = dest_sdk / "lib"
    inc_dst.mkdir(parents=True, exist_ok=True)
    lib_dst.mkdir(parents=True, exist_ok=True)
    native_prefix = f"runtimes/{rid}/native/"
    with zipfile.ZipFile(nupkg_path) as zf:
        for info in zf.infolist():
            if info.is_dir():
                continue
            name = info.filename
            if name.startswith("build/native/include/"):
                rel = Path(name).name
                with zf.open(info) as src, (inc_dst / rel).open("wb") as dst:
                    shutil.copyfileobj(src, dst)
            elif name.startswith(native_prefix):
                rel = Path(name).name
                with zf.open(info) as src, (lib_dst / rel).open("wb") as dst:
                    shutil.copyfileobj(src, dst)
            elif name in ("LICENSE", "LICENSE.txt", "ThirdPartyNotices.txt"):
                out_name = "LICENSE" if name == "LICENSE.txt" else name
                with zf.open(info) as src, (dest_sdk / out_name).open("wb") as dst:
                    shutil.copyfileobj(src, dst)


def ensure_ort_sdk(goos, goarch, explicit_dir, version):
    if explicit_dir:
        sdk = Path(explicit_dir).resolve()
        if not (sdk / "include/onnxruntime_c_api.h").is_file():
            raise SystemExit(f"Missing include/onnxruntime_c_api.h under {sdk}")
        return sdk

    rid = NUGET_RIDS[(goos, goarch)]
    cache_root = ROOT / "build/ort-sdk"
    cache_root.mkdir(parents=True, exist_ok=True)
    extracted = cache_root / f"onnxruntime-{rid}-{version}"
    if (extracted / "include/onnxruntime_c_api.h").is_file() and (extracted / "LICENSE").is_file():
        return extracted

    nupkg = cache_root / f"Microsoft.ML.OnnxRuntime.{version}.nupkg"
    if not nupkg.is_file():
        url = f"https://www.nuget.org/api/v2/package/Microsoft.ML.OnnxRuntime/{version}"
        print(f"Downloading {url} ...", flush=True)
        tmp = nupkg.with_suffix(".tmp")
        urllib.request.urlretrieve(url, tmp)
        tmp.replace(nupkg)
    print(f"Extracting {nupkg.name} ({rid}) ...", flush=True)
    extract_nupkg(nupkg, extracted, rid)
    if not (extracted / "include/onnxruntime_c_api.h").is_file():
        raise SystemExit(f"Extracted SDK missing onnxruntime_c_api.h in {extracted}")
    return extracted


def find_existing_models(models_dir, goos, goarch):
    candidates = []
    if models_dir:
        candidates.append(Path(models_dir))
    candidates.append(ROOT / f"resources/{goos}-{goarch}/workers/framely-ocr/models")
    for cand in candidates:
        if all((cand / name).is_file() for name in MODEL_FILES):
            return cand
    if models_dir:
        raise SystemExit(
            "Missing PP-OCRv6 ONNX models; --models-dir must contain " + ", ".join(MODEL_FILES)
        )
    return fetch_locked_models()


def fetch_locked_models():
    """Extract the PP-OCRv6 models from the hash-pinned RapidOCR wheel (cached under build/)."""
    version, sha256 = RAPIDOCR_VERSION, RAPIDOCR_WHEEL_SHA256
    cache = ROOT / f"build/ocr-models/rapidocr-{version}"
    if all((cache / name).is_file() for name in MODEL_FILES):
        return cache

    wheel_name = f"rapidocr-{version}-py3-none-any.whl"
    wheel = ROOT / "build/ocr-models" / wheel_name
    wheel.parent.mkdir(parents=True, exist_ok=True)
    if not wheel.is_file() or hashlib.sha256(wheel.read_bytes()).hexdigest() != sha256:
        with urllib.request.urlopen(f"https://pypi.org/pypi/rapidocr/{version}/json") as resp:
            meta = json.load(resp)
        url = next((u["url"] for u in meta["urls"] if u["filename"] == wheel_name), None)
        if url is None:
            raise SystemExit(f"{wheel_name} is not published on PyPI")
        print(f"Downloading {url} ...", flush=True)
        tmp = wheel.with_suffix(".tmp")
        urllib.request.urlretrieve(url, tmp)
        digest = hashlib.sha256(tmp.read_bytes()).hexdigest()
        if digest != sha256:
            tmp.unlink()
            raise SystemExit(f"{wheel_name} sha256 {digest} does not match the pinned {sha256}")
        tmp.replace(wheel)

    staging = cache.with_name(cache.name + ".staging")
    if staging.exists():
        shutil.rmtree(staging)
    staging.mkdir(parents=True)
    with zipfile.ZipFile(wheel) as zf:
        for name in MODEL_FILES:
            with zf.open(f"rapidocr/models/{name}") as src, (staging / name).open("wb") as dst:
                shutil.copyfileobj(src, dst)
    if cache.exists():
        shutil.rmtree(cache)
    staging.rename(cache)
    return cache


def copy_ort_libs(sdk, dest, goos):
    lib_dir = sdk / "lib"
    copied = []
    if goos == "windows":
        patterns = ("onnxruntime.dll", "onnxruntime_providers_shared.dll")
    elif goos == "darwin":
        patterns = ("libonnxruntime*.dylib",)
    else:
        patterns = ("libonnxruntime.so*",)
    for pat in patterns:
        for src in sorted(lib_dir.glob(pat)):
            if src.is_symlink():
                target = dest / src.name
                if target.exists() or target.is_symlink():
                    target.unlink()
                target.symlink_to(src.readlink())
            elif src.is_file():
                shutil.copy2(src, dest / src.name)
                copied.append(src.name)
    if not copied:
        raise SystemExit(f"No ONNX Runtime shared libraries found in {lib_dir}")
    return copied


def msvc_linker():
    """Return MSVC's link.exe, skipping MSYS/Git coreutils `link` that may shadow it on PATH."""
    for entry in os.environ.get("PATH", "").split(os.pathsep):
        cand = Path(entry) / "link.exe"
        lowered = str(cand).lower().replace("/", "\\")
        if "msys" in lowered or "cygwin" in lowered or "\\git\\usr\\" in lowered:
            continue
        if cand.is_file():
            return cand
    return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ort-dir", help="Path to an already extracted official ONNX Runtime SDK directory")
    parser.add_argument("--ort-version", help="Override the ONNX Runtime NuGet version for this target")
    parser.add_argument("--reduced-ort-lib", type=Path,
                        help="Linux x64 only: use the tested custom CPU .so with the matching SDK headers")
    parser.add_argument("--models-dir", help="Path to PP-OCRv6 ONNX models directory")
    parser.add_argument("--out", help="Output directory (defaults to resources/<os>-<arch>/workers/framely-ocr)")
    args = parser.parse_args()

    goos, goarch = host_target()
    ort_version = args.ort_version or ORT_VERSION_OVERRIDES.get((goos, goarch), ORT_VERSION)
    if args.reduced_ort_lib:
        if (goos, goarch) != ("linux", "amd64") or ort_version != ORT_VERSION:
            parser.error("Reduced CPU build currently targets Linux amd64 with the pinned SDK")
        if not args.reduced_ort_lib.is_file():
            parser.error("Missing reduced ONNX Runtime library")
        if not args.out:
            parser.error("Use --out to isolate experimental reduced builds")
    sdk = ensure_ort_sdk(goos, goarch, args.ort_dir, ort_version)
    models_src = find_existing_models(args.models_dir, goos, goarch)

    env = os.environ.copy()
    env["ORT_INCLUDE_DIR"] = str(sdk / "include")
    if goos == "windows" and "CARGO_TARGET_X86_64_PC_WINDOWS_MSVC_LINKER" not in env:
        linker = msvc_linker()
        if linker is not None:
            env["CARGO_TARGET_X86_64_PC_WINDOWS_MSVC_LINKER"] = str(linker)
    manifest_toml = ROOT / "workers/ocr-native/Cargo.toml"
    subprocess.run(["cargo", "build", "--release", "--manifest-path", str(manifest_toml)], env=env, check=True)

    exe_suffix = ".exe" if goos == "windows" else ""
    built_bin = ROOT / "workers/ocr-native/target/release" / ("framely-ocr" + exe_suffix)
    if not built_bin.is_file():
        raise SystemExit(f"Built binary not found: {built_bin}")

    dest = Path(args.out).resolve() if args.out else (ROOT / f"resources/{goos}-{goarch}/workers/framely-ocr")
    staging = dest.with_name(dest.name + ".staging")
    if staging.exists():
        shutil.rmtree(staging)
    staging.mkdir(parents=True)

    shutil.copy2(built_bin, staging / ("framely-ocr" + exe_suffix))
    if goos != "windows":
        (staging / "framely-ocr").chmod(0o755)

    if args.reduced_ort_lib:
        ort_libs = ["libonnxruntime.so"]
        shutil.copy2(args.reduced_ort_lib, staging / ort_libs[0])
        subprocess.run(["strip", "--strip-unneeded", staging / ort_libs[0]], check=True)
    else:
        ort_libs = copy_ort_libs(sdk, staging, goos)

    models_dst = staging / "models"
    models_dst.mkdir()
    model_hashes = {}
    for name in MODEL_FILES:
        src = models_src / name
        shutil.copy2(src, models_dst / name)
        model_hashes[name] = hashlib.sha256(src.read_bytes()).hexdigest()

    licenses_dst = staging / "licenses"
    licenses_dst.mkdir()
    shutil.copy2(ROOT / "internal/ocrtext/LICENSE.jieba", licenses_dst / "LICENSE.jieba")
    for lic in ("LICENSE", "ThirdPartyNotices.txt"):
        if (sdk / lic).is_file():
            shutil.copy2(sdk / lic, licenses_dst / f"ONNXRUNTIME_{lic}")

    if args.reduced_ort_lib and not (licenses_dst / "ONNXRUNTIME_LICENSE").is_file():
        raise SystemExit("Missing ONNX Runtime license in reduced build")

    worker_sha = hashlib.sha256((staging / ("framely-ocr" + exe_suffix)).read_bytes()).hexdigest()
    (staging / "manifest.json").write_text(json.dumps({
        "protocol": 2,
        "engine": "native-rust-ort",
        "onnxruntime": ort_version,
        "reduced_operators": bool(args.reduced_ort_lib),
        "models": "PP-OCRv6-small",
        "offline": True,
        "translate": 1,
        "worker_sha256": worker_sha,
        "ort_libraries": ort_libs,
        "model_sha256": model_hashes,
    }, indent=2) + "\n", encoding="utf-8")

    if goos != "windows":
        for p in staging.rglob("*"):
            if p.is_symlink():
                continue
            if p.is_dir():
                p.chmod(0o755)
            elif p.name == "framely-ocr":
                p.chmod(0o755)
            else:
                p.chmod(0o644)
        staging.chmod(0o755)

    # Atomically swap staging into destination (preserve old copy first if models came from inside dest).
    old = dest.with_name(dest.name + ".old")
    if old.exists():
        shutil.rmtree(old)
    if dest.exists():
        dest.rename(old)
    staging.rename(dest)
    if old.exists():
        shutil.rmtree(old)

    total_bytes = sum(p.stat().st_size for p in dest.rglob("*") if p.is_file() and not p.is_symlink())
    print(f"Built native framely-ocr in {dest} ({total_bytes / (1024 * 1024):.1f} MiB total)")


if __name__ == "__main__":
    main()
