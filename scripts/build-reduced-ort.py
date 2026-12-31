"""Build a Linux amd64 CPU-only ORT library from a trusted 1.31.1 source tree."""
import argparse
from pathlib import Path
import platform
import subprocess
import sys


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("build", type=Path)
    parser.add_argument("--jobs", type=int, default=4)
    parser.add_argument("--config", type=Path, default=Path(__file__).with_name("ort-cpu.config"))
    args = parser.parse_args()
    if platform.system() != "Linux" or platform.machine() != "x86_64" or args.jobs < 1:
        parser.error("Requires Linux x86_64 and at least one build job")
    src, build = args.source.resolve(), args.build.resolve()
    if (src / "VERSION_NUMBER").read_text(encoding="utf8").strip() != "1.31.1":
        parser.error("Unexpected ORT source version")
    subprocess.run([sys.executable, "tools/ci_build/build.py", "--build_dir", build,
                    "--config", "MinSizeRel", "--update", "--no_telemetry", "--skip_submodule_sync",
                    "--skip_tests", "--build_shared_lib", "--disable_ml_ops", "--cmake_generator", "Ninja",
                    "--include_ops_by_config", args.config.resolve(), "--cmake_extra_defines",
                    "onnxruntime_BUILD_UNIT_TESTS=OFF", "onnxruntime_BUILD_BENCHMARKS=OFF", "CMAKE_TLS_VERIFY=ON"],
                   cwd=src, check=True)
    out = build / "MinSizeRel"
    cache = (out / "CMakeCache.txt").read_text(encoding="utf8").splitlines()
    for setting in ("onnxruntime_REDUCED_OPS_BUILD:BOOL=ON", "onnxruntime_USE_TELEMETRY:BOOL=OFF"):
        if setting not in cache:
            raise RuntimeError(f"Unexpected runtime configuration, expected {setting}")
    subprocess.run(["ninja", "-C", out, f"-j{args.jobs}", "onnxruntime"], check=True)
    print((out / "libonnxruntime.so").resolve(strict=True))


if __name__ == "__main__":
    main()
