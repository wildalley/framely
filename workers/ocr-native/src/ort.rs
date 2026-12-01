use std::path::{Path, PathBuf};

#[derive(Debug, Clone)]
pub struct TensorF32 {
    pub data: Vec<f32>,
    pub shape: Vec<usize>,
}

pub fn locate_ort_library() -> Result<PathBuf, String> {
    if let Ok(explicit) = std::env::var("FRAMELY_ORT_LIB") {
        let p = PathBuf::from(explicit);
        if p.is_file() {
            return Ok(p);
        }
    }
    let exe = std::env::current_exe().map_err(|e| format!("无法定位当前程序路径: {e}"))?;
    let dir = exe.parent().unwrap_or_else(|| Path::new("."));
    let candidates: &[&str] = if cfg!(target_os = "windows") {
        &["onnxruntime.dll", "lib/onnxruntime.dll"]
    } else if cfg!(target_os = "macos") {
        &["libonnxruntime.dylib", "lib/libonnxruntime.dylib"]
    } else {
        &[
            "libonnxruntime.so",
            "libonnxruntime.so.1",
            "lib/libonnxruntime.so",
            "lib/libonnxruntime.so.1",
        ]
    };
    for rel in candidates {
        let p = dir.join(rel);
        if p.is_file() {
            return Ok(p);
        }
    }
    Err(format!(
        "缺少 ONNX Runtime 动态库（查找目录: {}），请重新安装完整 OCR 组件",
        dir.display()
    ))
}

#[cfg(not(ort_stub))]
mod ffi {
    use super::*;
    use std::ffi::{CStr, CString};
    use std::os::raw::{c_char, c_int, c_void};

    #[repr(C)]
    pub struct FramelyOrt {
        _private: [u8; 0],
    }

    #[repr(C)]
    pub struct FramelySession {
        _private: [u8; 0],
    }

    extern "C" {
        fn framely_ort_init(
            lib_path: *const c_char,
            err_buf: *mut c_char,
            err_len: usize,
        ) -> *mut FramelyOrt;
        fn framely_ort_shutdown(rt: *mut FramelyOrt);
        fn framely_ort_load_session(
            rt: *mut FramelyOrt,
            model_path: *const c_char,
            intra_threads: c_int,
            err_buf: *mut c_char,
            err_len: usize,
        ) -> *mut FramelySession;
        fn framely_ort_free_session(s: *mut FramelySession);
        fn framely_ort_lookup_meta(
            s: *mut FramelySession,
            key: *const c_char,
            err_buf: *mut c_char,
            err_len: usize,
        ) -> *mut c_char;
        fn framely_ort_free_buffer(ptr: *mut c_void);
        fn framely_ort_run_f32(
            s: *mut FramelySession,
            in_data: *const f32,
            in_count: usize,
            in_shape: *const i64,
            in_rank: usize,
            out_data: *mut *mut f32,
            out_count: *mut usize,
            out_shape: *mut i64,
            out_rank: *mut usize,
            max_rank: usize,
            err_buf: *mut c_char,
            err_len: usize,
        ) -> c_int;
        fn framely_ort_run_marian_encoder(
            s: *mut FramelySession,
            input_ids: *const i64,
            attention_mask: *const i64,
            batch: i64,
            seq_len: i64,
            out_data: *mut *mut f32,
            out_count: *mut usize,
            out_shape: *mut i64,
            out_rank: *mut usize,
            max_rank: usize,
            err_buf: *mut c_char,
            err_len: usize,
        ) -> c_int;
        fn framely_ort_run_marian_decoder(
            s: *mut FramelySession,
            input_ids: *const i64,
            batch: i64,
            dec_len: i64,
            enc_mask: *const i64,
            enc_len: i64,
            enc_hidden: *const f32,
            hidden_dim: i64,
            out_data: *mut *mut f32,
            out_count: *mut usize,
            out_shape: *mut i64,
            out_rank: *mut usize,
            max_rank: usize,
            err_buf: *mut c_char,
            err_len: usize,
        ) -> c_int;
    }

    fn err_string(buf: &[c_char]) -> String {
        unsafe { CStr::from_ptr(buf.as_ptr()).to_string_lossy().into_owned() }
    }

    pub struct Runtime {
        ptr: *mut FramelyOrt,
    }

    impl Runtime {
        pub fn init(lib_path: &Path) -> Result<Self, String> {
            let cpath = CString::new(lib_path.to_string_lossy().as_bytes())
                .map_err(|_| "ONNX Runtime 路径包含空字节".to_string())?;
            let mut err = [0 as c_char; 512];
            let ptr = unsafe { framely_ort_init(cpath.as_ptr(), err.as_mut_ptr(), err.len()) };
            if ptr.is_null() {
                return Err(format!("初始化 ONNX Runtime 失败: {}", err_string(&err)));
            }
            Ok(Self { ptr })
        }

        pub fn load_session(&self, model_path: &Path, intra_threads: usize) -> Result<Session, String> {
            let cpath = CString::new(model_path.to_string_lossy().as_bytes())
                .map_err(|_| "模型路径包含空字节".to_string())?;
            let mut err = [0 as c_char; 512];
            let ptr = unsafe {
                framely_ort_load_session(
                    self.ptr,
                    cpath.as_ptr(),
                    intra_threads as c_int,
                    err.as_mut_ptr(),
                    err.len(),
                )
            };
            if ptr.is_null() {
                return Err(format!(
                    "加载模型 {} 失败: {}",
                    model_path.display(),
                    err_string(&err)
                ));
            }
            Ok(Session { ptr })
        }
    }

    impl Drop for Runtime {
        fn drop(&mut self) {
            unsafe { framely_ort_shutdown(self.ptr) };
        }
    }

    pub struct Session {
        ptr: *mut FramelySession,
    }

    impl Session {
        pub fn lookup_meta(&self, key: &str) -> Result<Option<String>, String> {
            let ckey = CString::new(key).map_err(|_| "元数据键无效".to_string())?;
            let mut err = [0 as c_char; 512];
            let raw = unsafe {
                framely_ort_lookup_meta(self.ptr, ckey.as_ptr(), err.as_mut_ptr(), err.len())
            };
            if raw.is_null() {
                let msg = err_string(&err);
                if !msg.is_empty() {
                    return Err(msg);
                }
                return Ok(None);
            }
            let text = unsafe { CStr::from_ptr(raw).to_string_lossy().into_owned() };
            unsafe { framely_ort_free_buffer(raw as *mut c_void) };
            Ok(Some(text))
        }

        pub fn run_f32(&self, input: &[f32], shape: &[usize]) -> Result<TensorF32, String> {
            let in_shape: Vec<i64> = shape.iter().map(|&d| d as i64).collect();
            let mut out_ptr: *mut f32 = std::ptr::null_mut();
            let mut out_count: usize = 0;
            let mut out_shape = [0i64; 8];
            let mut out_rank: usize = 0;
            let mut err = [0 as c_char; 512];
            let rc = unsafe {
                framely_ort_run_f32(
                    self.ptr,
                    input.as_ptr(),
                    input.len(),
                    in_shape.as_ptr(),
                    in_shape.len(),
                    &mut out_ptr,
                    &mut out_count,
                    out_shape.as_mut_ptr(),
                    &mut out_rank,
                    out_shape.len(),
                    err.as_mut_ptr(),
                    err.len(),
                )
            };
            if rc != 0 {
                return Err(format!("ONNX 推理失败: {}", err_string(&err)));
            }
            let data = if out_count == 0 {
                Vec::new()
            } else {
                let slice = unsafe { std::slice::from_raw_parts(out_ptr, out_count) };
                let v = slice.to_vec();
                unsafe { framely_ort_free_buffer(out_ptr as *mut c_void) };
                v
            };
            let dims = out_shape[..out_rank].iter().map(|&d| d as usize).collect();
            Ok(TensorF32 { data, shape: dims })
        }

        pub fn run_marian_encoder(
            &self,
            input_ids: &[i64],
            attention_mask: &[i64],
            batch: usize,
            seq_len: usize,
        ) -> Result<TensorF32, String> {
            let mut out_ptr: *mut f32 = std::ptr::null_mut();
            let mut out_count: usize = 0;
            let mut out_shape = [0i64; 8];
            let mut out_rank: usize = 0;
            let mut err = [0 as c_char; 512];
            let rc = unsafe {
                framely_ort_run_marian_encoder(
                    self.ptr,
                    input_ids.as_ptr(),
                    attention_mask.as_ptr(),
                    batch as i64,
                    seq_len as i64,
                    &mut out_ptr,
                    &mut out_count,
                    out_shape.as_mut_ptr(),
                    &mut out_rank,
                    out_shape.len(),
                    err.as_mut_ptr(),
                    err.len(),
                )
            };
            if rc != 0 {
                return Err(format!("Marian 编码器推理失败: {}", err_string(&err)));
            }
            let data = if out_count == 0 {
                Vec::new()
            } else {
                let slice = unsafe { std::slice::from_raw_parts(out_ptr, out_count) };
                let v = slice.to_vec();
                unsafe { framely_ort_free_buffer(out_ptr as *mut c_void) };
                v
            };
            let dims = out_shape[..out_rank].iter().map(|&d| d as usize).collect();
            Ok(TensorF32 { data, shape: dims })
        }

        pub fn run_marian_decoder(
            &self,
            input_ids: &[i64],
            batch: usize,
            dec_len: usize,
            enc_mask: &[i64],
            enc_len: usize,
            enc_hidden: &[f32],
            hidden_dim: usize,
        ) -> Result<TensorF32, String> {
            let mut out_ptr: *mut f32 = std::ptr::null_mut();
            let mut out_count: usize = 0;
            let mut out_shape = [0i64; 8];
            let mut out_rank: usize = 0;
            let mut err = [0 as c_char; 512];
            let rc = unsafe {
                framely_ort_run_marian_decoder(
                    self.ptr,
                    input_ids.as_ptr(),
                    batch as i64,
                    dec_len as i64,
                    enc_mask.as_ptr(),
                    enc_len as i64,
                    enc_hidden.as_ptr(),
                    hidden_dim as i64,
                    &mut out_ptr,
                    &mut out_count,
                    out_shape.as_mut_ptr(),
                    &mut out_rank,
                    out_shape.len(),
                    err.as_mut_ptr(),
                    err.len(),
                )
            };
            if rc != 0 {
                return Err(format!("Marian 解码器推理失败: {}", err_string(&err)));
            }
            let data = if out_count == 0 {
                Vec::new()
            } else {
                let slice = unsafe { std::slice::from_raw_parts(out_ptr, out_count) };
                let v = slice.to_vec();
                unsafe { framely_ort_free_buffer(out_ptr as *mut c_void) };
                v
            };
            let dims = out_shape[..out_rank].iter().map(|&d| d as usize).collect();
            Ok(TensorF32 { data, shape: dims })
        }
    }

    impl Drop for Session {
        fn drop(&mut self) {
            unsafe { framely_ort_free_session(self.ptr) };
        }
    }
}

#[cfg(ort_stub)]
mod ffi {
    use super::*;

    pub struct Runtime;
    pub struct Session;

    impl Runtime {
        pub fn init(_lib_path: &Path) -> Result<Self, String> {
            Err("当前二进制在无 ORT_INCLUDE_DIR 模式下编译，请使用 scripts/build-ocr-native.py 构建完整推理组件".to_string())
        }
        pub fn load_session(&self, _model_path: &Path, _intra_threads: usize) -> Result<Session, String> {
            Err("ONNX Runtime 后端未启用".to_string())
        }
    }

    impl Session {
        pub fn lookup_meta(&self, _key: &str) -> Result<Option<String>, String> {
            Ok(None)
        }
        pub fn run_f32(&self, _input: &[f32], _shape: &[usize]) -> Result<TensorF32, String> {
            Err("ONNX Runtime 后端未启用".to_string())
        }
        pub fn run_marian_encoder(
            &self,
            _input_ids: &[i64],
            _attention_mask: &[i64],
            _batch: usize,
            _seq_len: usize,
        ) -> Result<TensorF32, String> {
            Err("ONNX Runtime 后端未启用".to_string())
        }
        pub fn run_marian_decoder(
            &self,
            _input_ids: &[i64],
            _batch: usize,
            _dec_len: usize,
            _enc_mask: &[i64],
            _enc_len: usize,
            _enc_hidden: &[f32],
            _hidden_dim: usize,
        ) -> Result<TensorF32, String> {
            Err("ONNX Runtime 后端未启用".to_string())
        }
    }
}

pub use ffi::{Runtime, Session};
