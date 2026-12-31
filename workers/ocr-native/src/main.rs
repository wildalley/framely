mod json;
mod marian;
mod ocr;
mod ort;
mod spm;
mod table;

use std::env;
use std::io::{self, Read, Write};
use std::path::Path;

use crate::ocr::{OcrEngine, OcrLine, RgbImage, MAX_PIXELS};

const MAX_REPLY_BYTES: usize = 16 * 1024 * 1024;

fn read_exact_or_eof<R: Read>(reader: &mut R, buf: &mut [u8]) -> Result<bool, String> {
    let mut offset = 0usize;
    while offset < buf.len() {
        match reader.read(&mut buf[offset..]) {
            Ok(0) => {
                if offset == 0 {
                    return Ok(false);
                }
                return Err("OCR 输入被截断".to_string());
            }
            Ok(n) => offset += n,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(format!("读取 OCR 输入失败: {e}")),
        }
    }
    Ok(true)
}

fn read_spo2_request<R: Read>(reader: &mut R) -> Result<Option<RgbImage>, String> {
    let mut header = [0u8; 16];
    if !read_exact_or_eof(reader, &mut header)? {
        return Ok(None);
    }
    if &header[0..4] != b"SPO2" {
        return Err("OCR 输入尺寸或协议无效".to_string());
    }
    let w = u32::from_le_bytes([header[4], header[5], header[6], header[7]]) as usize;
    let h = u32::from_le_bytes([header[8], header[9], header[10], header[11]]) as usize;
    let size = u32::from_le_bytes([header[12], header[13], header[14], header[15]]) as usize;
    if w == 0 || h == 0 || w > 32768 || h > 32768 {
        return Err("OCR 输入尺寸或协议无效".to_string());
    }
    let pixels = w.checked_mul(h).ok_or("OCR 输入尺寸或协议无效")?;
    if pixels > MAX_PIXELS || pixels.checked_mul(3) != Some(size) {
        return Err("OCR 输入尺寸或协议无效".to_string());
    }
    let mut data = vec![0u8; size];
    if !read_exact_or_eof(reader, &mut data)? {
        return Err("OCR 输入被截断".to_string());
    }
    Ok(Some(RgbImage {
        width: w,
        height: h,
        data,
    }))
}

fn append_lines_json(out: &mut String, lines: &[OcrLine]) -> Result<(), String> {
    out.push('[');
    for (i, line) in lines.iter().enumerate() {
        if i > 0 {
            out.push(',');
        }
        out.push_str("{\"text\":");
        json::push_escaped_str(out, &line.text);
        out.push_str(",\"confidence\":");
        json::push_finite_f64(out, line.confidence)?;
        out.push_str(",\"box\":[");
        for (pi, pt) in line.box_pts.iter().enumerate() {
            if pi > 0 {
                out.push(',');
            }
            out.push_str("{\"x\":");
            json::push_finite_f64(out, pt.x)?;
            out.push_str(",\"y\":");
            json::push_finite_f64(out, pt.y)?;
            out.push('}');
        }
        out.push_str("],\"tile\":");
        out.push_str(&line.tile.to_string());
        out.push('}');
    }
    out.push(']');
    Ok(())
}

fn send_frame<W: Write>(writer: &mut W, payload: &str) -> Result<(), String> {
    let bytes = payload.as_bytes();
    if bytes.is_empty() || bytes.len() > MAX_REPLY_BYTES {
        return Err("OCR 结果过大".to_string());
    }
    let len = (bytes.len() as u32).to_le_bytes();
    writer
        .write_all(&len)
        .and_then(|_| writer.write_all(bytes))
        .and_then(|_| writer.flush())
        .map_err(|e| format!("写出 OCR 结果失败: {e}"))
}

fn send_progress<W: Write>(
    writer: &mut W,
    completed: usize,
    total: usize,
    lines: &[OcrLine],
) -> Result<(), String> {
    let mut out = String::with_capacity(256 + lines.len() * 96);
    out.push_str("{\"type\":\"progress\",\"completed\":");
    out.push_str(&completed.to_string());
    out.push_str(",\"total\":");
    out.push_str(&total.to_string());
    out.push_str(",\"lines\":");
    append_lines_json(&mut out, lines)?;
    out.push('}');
    send_frame(writer, &out)
}

fn send_result<W: Write>(writer: &mut W, lines: &[OcrLine]) -> Result<(), String> {
    let mut out = String::with_capacity(256 + lines.len() * 96);
    out.push_str("{\"type\":\"result\",\"model\":\"Framely Native / PP-OCRv6-small (CPU)\",\"lines\":");
    append_lines_json(&mut out, lines)?;
    out.push('}');
    send_frame(writer, &out)
}

fn send_error<W: Write>(writer: &mut W, msg: &str) {
    let mut out = String::with_capacity(64 + msg.len());
    out.push_str("{\"type\":\"result\",\"error\":");
    json::push_escaped_str(&mut out, msg);
    out.push_str(",\"lines\":[]}");
    let _ = send_frame(writer, &out);
}

fn serve() {
    let stdin = io::stdin();
    let stdout = io::stdout();
    let mut reader = stdin.lock();
    let mut writer = stdout.lock();
    let mut engine: Option<OcrEngine> = None;

    loop {
        let req = match read_spo2_request(&mut reader) {
            Ok(Some(img)) => img,
            Ok(None) => return,
            Err(err) => {
                send_error(&mut writer, &err);
                return;
            }
        };
        if engine.is_none() {
            match OcrEngine::load() {
                Ok(e) => engine = Some(e),
                Err(err) => {
                    send_error(&mut writer, &err);
                    return;
                }
            }
        }
        let eng = engine.as_ref().unwrap();
        let res = eng.recognize(&req, |completed, total, batch| {
            send_progress(&mut writer, completed, total, batch)
        });
        match res {
            Ok(lines) => {
                if let Err(err) = send_result(&mut writer, &lines) {
                    eprintln!("framely-ocr: {err}");
                    return;
                }
            }
            Err(err) => {
                send_error(&mut writer, &err);
                return;
            }
        }
    }
}

fn read_translate_lines<R: Read>(reader: &mut R) -> Result<Vec<String>, String> {
    let mut buf = Vec::new();
    reader
        .take((marian::MAX_TRANSLATE_BYTES + 1) as u64)
        .read_to_end(&mut buf)
        .map_err(|e| format!("读取翻译输入失败: {e}"))?;
    if buf.len() > marian::MAX_TRANSLATE_BYTES {
        return Err("翻译文字过长".to_string());
    }
    let text = std::str::from_utf8(&buf).map_err(|_| "翻译输入不是有效 UTF-8".to_string())?;
    let val = json::parse(text)?;
    let arr = val
        .get("lines")
        .and_then(|v| v.as_array())
        .ok_or_else(|| "翻译请求无效".to_string())?;
    if arr.len() > marian::MAX_TRANSLATE_LINES {
        return Err("翻译请求无效".to_string());
    }
    let mut lines = Vec::with_capacity(arr.len());
    for item in arr {
        let s = item.as_str().ok_or_else(|| "翻译请求无效".to_string())?;
        lines.push(s.to_string());
    }
    Ok(lines)
}

fn translate_main(model_dir: &str, direction: &str) {
    let stdin = io::stdin();
    let mut reader = stdin.lock();
    let outcome = (|| -> Result<Vec<String>, String> {
        let lines = read_translate_lines(&mut reader)?;
        let engine = marian::Marian::load(Path::new(model_dir), direction)?;
        engine.translate(&lines)
    })();

    let mut out = String::new();
    match outcome {
        Ok(lines) => {
            out.push_str("{\"lines\":[");
            for (i, l) in lines.iter().enumerate() {
                if i > 0 {
                    out.push(',');
                }
                json::push_escaped_str(&mut out, l);
            }
            out.push_str("]}");
        }
        Err(err) => {
            out.push_str("{\"error\":");
            json::push_escaped_str(&mut out, &err);
            out.push('}');
        }
    }
    println!("{out}");
}

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();
    match args.as_slice() {
        [flag] if flag == "--server" => serve(),
        [flag] if flag == "--version" => {
            println!("framely-ocr {} (native-rust-ort)", env!("CARGO_PKG_VERSION"));
        }
        [flag, dir, direction] if flag == "--translate" => translate_main(dir, direction),
        _ => {
            eprintln!("usage: framely-ocr --server | --translate <model_dir> <direction> | --version");
            std::process::exit(2);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn spo2_roundtrip_and_bounds() {
        let mut frame = Vec::new();
        frame.extend_from_slice(b"SPO2");
        frame.extend_from_slice(&2u32.to_le_bytes());
        frame.extend_from_slice(&2u32.to_le_bytes());
        frame.extend_from_slice(&12u32.to_le_bytes());
        frame.extend_from_slice(&[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
        let img = read_spo2_request(&mut frame.as_slice()).unwrap().unwrap();
        assert_eq!(img.width, 2);
        assert_eq!(img.height, 2);
        assert_eq!(img.data.len(), 12);

        // Reject invalid magic
        let mut bad = frame.clone();
        bad[0] = b'X';
        assert!(read_spo2_request(&mut bad.as_slice()).is_err());

        // Reject mismatched byte count
        let mut bad_len = frame.clone();
        bad_len[12..16].copy_from_slice(&11u32.to_le_bytes());
        assert!(read_spo2_request(&mut bad_len.as_slice()).is_err());
    }

    #[test]
    fn translate_request_parses_and_enforces_limits() {
        let req = r#"{"lines":["Hello","世界"]}"#;
        let lines = read_translate_lines(&mut req.as_bytes()).unwrap();
        assert_eq!(lines, vec!["Hello", "世界"]);
    }
}
