use std::env;
use std::path::PathBuf;
use std::process::Command;

fn main() {
    println!("cargo::rustc-check-cfg=cfg(ort_stub)");
    println!("cargo:rerun-if-changed=src/ort_shim.c");
    println!("cargo:rerun-if-env-changed=ORT_INCLUDE_DIR");
    println!("cargo:rerun-if-env-changed=CC");

    let include_dir = match env::var("ORT_INCLUDE_DIR") {
        Ok(dir) if !dir.trim().is_empty() => PathBuf::from(dir),
        _ => {
            println!("cargo:rustc-cfg=ort_stub");
            return;
        }
    };

    let header = include_dir.join("onnxruntime_c_api.h");
    if !header.is_file() {
        panic!(
            "ORT_INCLUDE_DIR is set to {:?}, but onnxruntime_c_api.h was not found",
            include_dir
        );
    }

    let out_dir = PathBuf::from(env::var("OUT_DIR").expect("OUT_DIR"));
    let target_os = env::var("CARGO_CFG_TARGET_OS").unwrap_or_default();
    let target_env = env::var("CARGO_CFG_TARGET_ENV").unwrap_or_default();

    let obj = out_dir.join(if target_env == "msvc" {
        "ort_shim.obj"
    } else {
        "ort_shim.o"
    });
    let lib = out_dir.join(if target_env == "msvc" {
        "ort_shim.lib"
    } else {
        "libort_shim.a"
    });

    if target_env == "msvc" {
        let cc = env::var("CC").unwrap_or_else(|_| "cl.exe".to_string());
        let status = Command::new(&cc)
            .args(["/nologo", "/O2", "/c", "/MD", "src/ort_shim.c"])
            .arg(format!("/I{}", include_dir.display()))
            .arg(format!("/Fo{}", obj.display()))
            .status()
            .expect("failed to run MSVC cl.exe");
        assert!(status.success(), "cl.exe failed compiling ort_shim.c");

        let status = Command::new("lib.exe")
            .args(["/nologo"])
            .arg(format!("/OUT:{}", lib.display()))
            .arg(&obj)
            .status()
            .expect("failed to run lib.exe");
        assert!(status.success(), "lib.exe failed archiving ort_shim.lib");
    } else {
        let cc = env::var("CC").unwrap_or_else(|_| {
            if target_os == "macos" {
                "clang".to_string()
            } else {
                "cc".to_string()
            }
        });
        let status = Command::new(&cc)
            .args(["-O2", "-fPIC", "-Wall", "-Wextra", "-c", "src/ort_shim.c"])
            .arg(format!("-I{}", include_dir.display()))
            .arg("-o")
            .arg(&obj)
            .status()
            .expect("failed to run C compiler for ort_shim.c");
        assert!(status.success(), "C compiler failed compiling ort_shim.c");

        let status = Command::new("ar")
            .args(["rcs"])
            .arg(&lib)
            .arg(&obj)
            .status()
            .expect("failed to run ar");
        assert!(status.success(), "ar failed archiving libort_shim.a");
    }

    println!("cargo:rustc-link-search=native={}", out_dir.display());
    println!("cargo:rustc-link-lib=static=ort_shim");
    if target_os == "linux" {
        println!("cargo:rustc-link-lib=dl");
    }
}
