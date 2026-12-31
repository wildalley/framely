use std::collections::VecDeque;
use std::path::{Path, PathBuf};

use crate::ort::{Runtime, Session};

pub const MAX_PIXELS: usize = 32_000_000;
pub const TILE: usize = 1536;
pub const OVERLAP: usize = 192;
const MAX_LINES: usize = 20_000;

const DET_THRESH: f32 = 0.3;
const DET_BOX_THRESH: f32 = 0.5;
pub(crate) const DET_MAX_CANDIDATES: usize = 1000;
const DET_UNCLIP_RATIO: f64 = 1.6;
const DET_MIN_SIZE: f64 = 3.0;

const CLS_H: usize = 48;
const CLS_W: usize = 192;
const CLS_BATCH: usize = 6;
const CLS_THRESH: f32 = 0.9;

const REC_H: usize = 48;
const REC_BASE_W: usize = 320;
const REC_BATCH: usize = 6;
pub(crate) const TEXT_SCORE_THRESH: f32 = 0.5;

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Point {
    pub x: f64,
    pub y: f64,
}

#[derive(Debug, Clone)]
pub struct OcrLine {
    pub text: String,
    pub confidence: f64,
    pub box_pts: [Point; 4],
    pub tile: usize,
}

#[derive(Debug, Clone)]
pub struct RgbImage {
    pub width: usize,
    pub height: usize,
    pub data: Vec<u8>, // RGB interleaved, length = width * height * 3
}

impl RgbImage {
    pub fn crop(&self, x0: usize, y0: usize, x1: usize, y1: usize) -> RgbImage {
        let w = x1.saturating_sub(x0);
        let h = y1.saturating_sub(y0);
        let mut out = vec![0u8; w * h * 3];
        for row in 0..h {
            let src_start = ((y0 + row) * self.width + x0) * 3;
            let dst_start = row * w * 3;
            out[dst_start..dst_start + w * 3]
                .copy_from_slice(&self.data[src_start..src_start + w * 3]);
        }
        RgbImage {
            width: w,
            height: h,
            data: out,
        }
    }

    pub fn rotate_180(&mut self) {
        let pixels = self.width * self.height;
        for i in 0..(pixels / 2) {
            let j = pixels - 1 - i;
            let a = i * 3;
            let b = j * 3;
            self.data.swap(a, b);
            self.data.swap(a + 1, b + 1);
            self.data.swap(a + 2, b + 2);
        }
    }

    pub fn rotate_90_ccw(&self) -> RgbImage {
        let w = self.height;
        let h = self.width;
        let mut out = vec![0u8; w * h * 3];
        for y in 0..self.height {
            for x in 0..self.width {
                let nx = y;
                let ny = self.width - 1 - x;
                let src = (y * self.width + x) * 3;
                let dst = (ny * w + nx) * 3;
                out[dst..dst + 3].copy_from_slice(&self.data[src..src + 3]);
            }
        }
        RgbImage {
            width: w,
            height: h,
            data: out,
        }
    }
}

pub fn tile_origins(length: usize) -> Vec<usize> {
    if length <= TILE {
        return vec![0];
    }
    let step = TILE - OVERLAP;
    let mut result = Vec::new();
    let mut pos = 0;
    while pos <= length - TILE {
        result.push(pos);
        pos += step;
    }
    if *result.last().unwrap_or(&0) != length - TILE {
        result.push(length - TILE);
    }
    result
}

pub struct OcrEngine {
    det: Session,
    cls: Session,
    rec: Session,
    _rt: Runtime,
    dict: Vec<String>,
}

pub fn locate_models_dir() -> Result<PathBuf, String> {
    if let Ok(explicit) = std::env::var("FRAMELY_OCR_MODELS_DIR") {
        let p = PathBuf::from(explicit);
        if p.is_dir() {
            return Ok(p);
        }
    }
    let exe = std::env::current_exe().map_err(|e| format!("无法定位当前程序路径: {e}"))?;
    let dir = exe.parent().unwrap_or_else(|| Path::new("."));
    let models = dir.join("models");
    if models.join("PP-OCRv6_det_small.onnx").is_file() {
        return Ok(models);
    }
    Err(format!(
        "离线 OCR 模型缺失，请重新安装完整组件（查找目录: {}）",
        dir.display()
    ))
}

impl OcrEngine {
    pub fn load() -> Result<Self, String> {
        let lib_path = crate::ort::locate_ort_library()?;
        let models_dir = locate_models_dir()?;
        let det_path = models_dir.join("PP-OCRv6_det_small.onnx");
        let cls_path = models_dir.join("ch_ppocr_mobile_v2.0_cls_mobile.onnx");
        let rec_path = models_dir.join("PP-OCRv6_rec_small.onnx");
        for p in [&det_path, &cls_path, &rec_path] {
            if !p.is_file() {
                return Err(format!(
                    "离线 OCR 模型缺失，请重新安装完整组件：{}",
                    p.file_name().unwrap_or_default().to_string_lossy()
                ));
            }
        }
        let threads = std::thread::available_parallelism()
            .map(|n| n.get().min(4))
            .unwrap_or(2);
        let rt = Runtime::init(&lib_path)?;
        let det = rt.load_session(&det_path, threads)?;
        let cls = rt.load_session(&cls_path, threads)?;
        let rec = rt.load_session(&rec_path, threads)?;
        let raw_dict = rec
            .lookup_meta("character")?
            .ok_or_else(|| "识别模型缺少内嵌字符字典元数据 (character)".to_string())?;
        let dict = parse_character_dict(&raw_dict);
        if dict.len() < 10 {
            return Err("识别模型字符字典无效".to_string());
        }
        Ok(Self {
            _rt: rt,
            det,
            cls,
            rec,
            dict,
        })
    }

    pub fn recognize<F>(&self, image: &RgbImage, mut on_progress: F) -> Result<Vec<OcrLine>, String>
    where
        F: FnMut(usize, usize, &[OcrLine]) -> Result<(), String>,
    {
        let w = image.width;
        let h = image.height;
        let xs = tile_origins(w);
        let ys = tile_origins(h);
        let total = xs.len() * ys.len();
        let mut all_lines = Vec::new();
        let seams = crate::table::row_seams(image, &ys);

        for (yi, &y) in ys.iter().enumerate() {
            for (xi, &x) in xs.iter().enumerate() {
                let tile_idx = yi * xs.len() + xi + 1;
                let tile = image.crop(x, y, (x + TILE).min(w), (y + TILE).min(h));
                let layout = crate::table::compact::inspect(&tile);
                let scale = layout.as_ref().map_or_else(
                    || crate::table::compact::tinted::tiny_scale(&tile),
                    |g| g.scale,
                );
                let mut detected = if scale > 1 {
                    self.recognize_tile(&enlarge(&tile, scale))?
                } else {
                    self.recognize_tile(&tile)?
                };

                if let Some(grid) = layout {
                    grid.recheck(&tile, &mut detected, |views| self.run_rec(views))?;
                }
                if scale == 1 {
                    crate::table::compact::tinted::recover(&tile, &mut detected, |views| {
                        self.run_rec(views)
                    })?;
                    crate::table::compact::faint::recover(&tile, &mut detected, |views| {
                        self.run_rec(views)
                    })?;
                    crate::table::compact::selected::recover(&tile, &mut detected, |views| {
                        self.run_rec(views)
                    })?;
                }
                let top = seams[yi] as f64;
                let bottom = seams[yi + 1] as f64;

                let mut batch = Vec::new();
                for (pts, text, score) in detected {
                    let mut mapped = [Point { x: 0.0, y: 0.0 }; 4];
                    let mut cy = 0.0;
                    for i in 0..4 {
                        let px = (pts[i].x / scale as f64 + x as f64).clamp(0.0, w as f64);
                        let py = (pts[i].y / scale as f64 + y as f64).clamp(0.0, h as f64);
                        mapped[i] = Point { x: px, y: py };
                        cy += py;
                    }
                    cy /= 4.0;
                    if !(top <= cy && cy < bottom) {
                        continue;
                    }
                    let line = OcrLine {
                        text,
                        confidence: score as f64,
                        box_pts: mapped,
                        tile: tile_idx,
                    };
                    batch.push(line.clone());
                    all_lines.push(line);
                    if all_lines.len() > MAX_LINES {
                        return Err("图片包含过多文本行，请缩小识别区域".to_string());
                    }
                }
                on_progress(tile_idx, total, &batch)?;
            }
        }
        Ok(all_lines)
    }

    fn recognize_tile(&self, tile: &RgbImage) -> Result<Vec<([Point; 4], String, f32)>, String> {
        let mut boxes = self.run_det(tile)?;
        let grid = crate::table::refine(tile, &mut boxes);
        if boxes.is_empty() {
            return Ok(Vec::new());
        }
        sort_boxes_reading_order(&mut boxes);

        let mut crops: Vec<RgbImage> = Vec::with_capacity(boxes.len());
        for b in &boxes {
            let mut crop = perspective_crop(tile, b);
            if crop.height as f64 / (crop.width.max(1) as f64) >= 1.5 {
                crop = crop.rotate_90_ccw();
            }
            crops.push(crop);
        }

        let rotated = self.run_cls(&mut crops)?;
        let mut rec_results = self.run_rec(&crops)?;
        {
            use crate::table::orientation;
            let mut ids = if grid.is_some() {
                orientation::numeric_retries(&rec_results, &rotated)
            } else {
                orientation::aligned_retries(&boxes, &rec_results, &rotated)
            };
            // Only reconsider horizontal labels. Avoid large duplicate crops.
            ids.retain(|&i| {
                let b = &boxes[i];
                b[2].y - b[0].y < (b[2].x - b[0].x) * 1.5
                    && crops[i].width <= 256
                    && crops[i].height <= 64
            });
            if !ids.is_empty() {
                let originals: Vec<_> = ids
                    .iter()
                    .map(|&i| {
                        let mut crop = crops[i].clone();
                        crop.rotate_180();
                        crop
                    })
                    .collect();
                for (i, reading) in ids.into_iter().zip(self.run_rec(&originals)?) {
                    let ok = if grid.is_some() {
                        orientation::prefer_original(&rec_results[i], &reading)
                    } else {
                        orientation::prefer_aligned(&rec_results[i], &reading)
                    };
                    if ok {
                        rec_results[i] = reading;
                    }
                }
            }
        }
        if let Some(grid) = grid {
            grid.edge_checks(tile, &boxes, &mut rec_results, |batch| self.run_rec(batch))?;
            grid.retry(tile, &boxes, &mut rec_results, |batch| self.run_rec(batch))?;
        }

        crate::table::arrow_numbers(tile, &boxes, &mut rec_results, |views| self.run_rec(views))?;
        let mut out = Vec::with_capacity(boxes.len());
        for (b, (text, score)) in boxes.into_iter().zip(rec_results.into_iter()) {
            if !text.trim().is_empty() && score >= TEXT_SCORE_THRESH {
                out.push((b, text, score));
            }
        }
        Ok(out)
    }

    fn run_det(&self, img: &RgbImage) -> Result<Vec<[Point; 4]>, String> {
        let orig_w = img.width;
        let orig_h = img.height;
        if orig_w < 2 || orig_h < 2 {
            return Ok(Vec::new());
        }
        let max_side = orig_w.max(orig_h) as f64;
        let ratio = if max_side > TILE as f64 {
            TILE as f64 / max_side
        } else {
            1.0
        };
        let resize_w = (((orig_w as f64 * ratio) / 32.0).round() as usize * 32).max(32);
        let resize_h = (((orig_h as f64 * ratio) / 32.0).round() as usize * 32).max(32);

        let input = resize_and_normalize_bgr_nchw(img, resize_w, resize_h);
        let out = self.det.run_f32(&input, &[1, 3, resize_h, resize_w])?;
        if out.shape.len() < 4 {
            return Err(format!("检测模型输出维度无效: {:?}", out.shape));
        }
        let map_h = out.shape[2];
        let map_w = out.shape[3];
        if out.data.len() < map_h * map_w {
            return Err("检测模型输出数据截断".to_string());
        }
        Ok(db_postprocess(
            &out.data[..map_h * map_w],
            map_w,
            map_h,
            orig_w,
            orig_h,
        ))
    }

    fn run_cls(&self, crops: &mut [RgbImage]) -> Result<Vec<bool>, String> {
        let mut rotated = vec![false; crops.len()];
        let mut start = 0;
        while start < crops.len() {
            let end = (start + CLS_BATCH).min(crops.len());
            let batch_n = end - start;
            let plane = CLS_H * CLS_W;
            let mut input = vec![0.0f32; batch_n * 3 * plane];
            for (bi, crop) in crops[start..end].iter().enumerate() {
                let ratio = crop.width as f64 / crop.height.max(1) as f64;
                let resized_w = ((CLS_H as f64 * ratio).ceil() as usize).clamp(1, CLS_W);
                fill_normalized_bgr_padded(
                    crop,
                    resized_w,
                    CLS_H,
                    CLS_W,
                    &mut input[bi * 3 * plane..(bi + 1) * 3 * plane],
                );
            }
            let out = self.cls.run_f32(&input, &[batch_n, 3, CLS_H, CLS_W])?;
            let classes = *out.shape.last().unwrap_or(&2);
            if classes >= 2 && out.data.len() >= batch_n * classes {
                for bi in 0..batch_n {
                    let p0 = out.data[bi * classes];
                    let p1 = out.data[bi * classes + 1];
                    if p1 > p0 && p1 >= CLS_THRESH {
                        crops[start + bi].rotate_180();
                        rotated[start + bi] = true;
                    }
                }
            }
            start = end;
        }
        Ok(rotated)
    }

    fn run_rec(&self, crops: &[RgbImage]) -> Result<Vec<(String, f32)>, String> {
        let mut indices: Vec<usize> = (0..crops.len()).collect();
        indices.sort_by(|&a, &b| {
            let ra = crops[a].width as f64 / crops[a].height.max(1) as f64;
            let rb = crops[b].width as f64 / crops[b].height.max(1) as f64;
            ra.total_cmp(&rb)
        });

        let mut results = vec![(String::new(), 0.0f32); crops.len()];
        let mut start = 0;
        while start < indices.len() {
            let end = (start + REC_BATCH).min(indices.len());
            let batch_idx = &indices[start..end];
            let batch_n = batch_idx.len();

            let mut max_wh = REC_BASE_W as f64 / REC_H as f64;
            for &idx in batch_idx {
                let wh = crops[idx].width as f64 / crops[idx].height.max(1) as f64;
                if wh > max_wh {
                    max_wh = wh;
                }
            }
            let img_w = ((REC_H as f64 * max_wh).ceil() as usize).clamp(REC_BASE_W, 2048);
            let plane = REC_H * img_w;
            let mut input = vec![0.0f32; batch_n * 3 * plane];

            for (bi, &idx) in batch_idx.iter().enumerate() {
                let crop = &crops[idx];
                let wh = crop.width as f64 / crop.height.max(1) as f64;
                let resized_w = ((REC_H as f64 * wh).ceil() as usize).clamp(1, img_w);
                fill_normalized_bgr_padded(
                    crop,
                    resized_w,
                    REC_H,
                    img_w,
                    &mut input[bi * 3 * plane..(bi + 1) * 3 * plane],
                );
            }

            let out = self.rec.run_f32(&input, &[batch_n, 3, REC_H, img_w])?;
            if out.shape.len() != 3 {
                return Err(format!("识别模型输出维度无效: {:?}", out.shape));
            }
            let steps = out.shape[1];
            let num_classes = out.shape[2];
            let stride = steps * num_classes;
            if out.data.len() < batch_n * stride {
                return Err("识别模型输出数据截断".to_string());
            }
            for (bi, &orig_idx) in batch_idx.iter().enumerate() {
                let slice = &out.data[bi * stride..(bi + 1) * stride];
                results[orig_idx] = ctc_greedy_decode(slice, steps, num_classes, &self.dict);
            }
            start = end;
        }
        Ok(results)
    }
}

pub fn parse_character_dict(raw: &str) -> Vec<String> {
    let mut dict = Vec::with_capacity(18000);
    dict.push(String::new()); // index 0 is CTC blank
    for line in raw.lines() {
        let s = line.trim_end_matches('\r');
        dict.push(s.to_string());
    }
    dict.push(" ".to_string()); // trailing space token used by PP-OCR
    dict
}

pub fn ctc_greedy_decode(
    logits: &[f32],
    steps: usize,
    num_classes: usize,
    dict: &[String],
) -> (String, f32) {
    let mut text = String::new();
    let mut score_sum = 0.0f32;
    let mut count = 0usize;
    let mut prev_idx = 0usize;

    for t in 0..steps {
        let row = &logits[t * num_classes..(t + 1) * num_classes];
        let mut best_i = 0usize;
        let mut best_v = f32::NEG_INFINITY;
        for (c, &v) in row.iter().enumerate() {
            if v > best_v {
                best_v = v;
                best_i = c;
            }
        }
        if best_i != 0 && best_i != prev_idx {
            if let Some(ch) = dict.get(best_i) {
                text.push_str(ch);
                score_sum += best_v;
                count += 1;
            }
        }
        prev_idx = best_i;
    }
    let avg = if count > 0 {
        score_sum / count as f32
    } else {
        0.0
    };
    (text, avg)
}

fn sample_bilinear(img: &RgbImage, fx: f64, fy: f64) -> [f32; 3] {
    let x = fx.clamp(0.0, (img.width - 1) as f64);
    let y = fy.clamp(0.0, (img.height - 1) as f64);
    let x0 = x.floor() as usize;
    let y0 = y.floor() as usize;
    let x1 = (x0 + 1).min(img.width - 1);
    let y1 = (y0 + 1).min(img.height - 1);
    let dx = (x - x0 as f64) as f32;
    let dy = (y - y0 as f64) as f32;

    let i00 = (y0 * img.width + x0) * 3;
    let i10 = (y0 * img.width + x1) * 3;
    let i01 = (y1 * img.width + x0) * 3;
    let i11 = (y1 * img.width + x1) * 3;

    let mut out = [0.0f32; 3];
    for c in 0..3 {
        let v00 = img.data[i00 + c] as f32;
        let v10 = img.data[i10 + c] as f32;
        let v01 = img.data[i01 + c] as f32;
        let v11 = img.data[i11 + c] as f32;
        let top = v00 + (v10 - v00) * dx;
        let bot = v01 + (v11 - v01) * dx;
        out[c] = top + (bot - top) * dy;
    }
    out
}

fn enlarge(img: &RgbImage, scale: usize) -> RgbImage {
    let width = img.width * scale;
    let height = img.height * scale;
    let mut data = Vec::with_capacity(width * height * 3);
    let src = |p: usize| (p as f64 + 0.5) / scale as f64 - 0.5;
    for y in 0..height {
        for x in 0..width {
            data.extend(sample_bilinear(img, src(x), src(y)).map(|v| v.round() as u8));
        }
    }
    RgbImage {
        width,
        height,
        data,
    }
}

fn resize_and_normalize_bgr_nchw(img: &RgbImage, dst_w: usize, dst_h: usize) -> Vec<f32> {
    let plane = dst_w * dst_h;
    let mut out = vec![0.0f32; 3 * plane];
    let sx = img.width as f64 / dst_w as f64;
    let sy = img.height as f64 / dst_h as f64;
    for y in 0..dst_h {
        let fy = (y as f64 + 0.5) * sy - 0.5;
        for x in 0..dst_w {
            let fx = (x as f64 + 0.5) * sx - 0.5;
            let rgb = sample_bilinear(img, fx, fy);
            let idx = y * dst_w + x;
            // PaddleOCR uses BGR order normalized with mean=0.5, std=0.5 -> v/127.5 - 1.0
            out[idx] = rgb[2] / 127.5 - 1.0;
            out[plane + idx] = rgb[1] / 127.5 - 1.0;
            out[2 * plane + idx] = rgb[0] / 127.5 - 1.0;
        }
    }
    out
}

fn fill_normalized_bgr_padded(
    img: &RgbImage,
    resized_w: usize,
    dst_h: usize,
    pad_w: usize,
    dst: &mut [f32],
) {
    let plane = dst_h * pad_w;
    dst.fill(0.0);
    let sx = img.width as f64 / resized_w as f64;
    let sy = img.height as f64 / dst_h as f64;
    for y in 0..dst_h {
        let fy = (y as f64 + 0.5) * sy - 0.5;
        for x in 0..resized_w {
            let fx = (x as f64 + 0.5) * sx - 0.5;
            let rgb = sample_bilinear(img, fx, fy);
            let idx = y * pad_w + x;
            dst[idx] = rgb[2] / 127.5 - 1.0;
            dst[plane + idx] = rgb[1] / 127.5 - 1.0;
            dst[2 * plane + idx] = rgb[0] / 127.5 - 1.0;
        }
    }
}

/// DBNet post-processing: threshold -> 3x3 dilation -> 8-connected components ->
/// convex hull -> exact rotating-calipers min-area rectangle -> fast box score ->
/// polygon unclip -> scale back to original image coordinates.
pub fn db_postprocess(
    prob: &[f32],
    w: usize,
    h: usize,
    orig_w: usize,
    orig_h: usize,
) -> Vec<[Point; 4]> {
    let n = w * h;
    let mut bin = vec![0u8; n];
    for i in 0..n {
        if prob[i] > DET_THRESH {
            bin[i] = 1;
        }
    }

    // 3x3 dilation (use_dilation: true)
    let mut mask = vec![0u8; n];
    for y in 0..h {
        let y0 = y.saturating_sub(1);
        let y1 = (y + 1).min(h - 1);
        for x in 0..w {
            if bin[y * w + x] == 0 {
                continue;
            }
            let x0 = x.saturating_sub(1);
            let x1 = (x + 1).min(w - 1);
            for yy in y0..=y1 {
                for xx in x0..=x1 {
                    mask[yy * w + xx] = 1;
                }
            }
        }
    }

    let mut visited = vec![0u8; n];
    let mut queue = VecDeque::new();
    let mut boxes = Vec::new();
    let sx = orig_w as f64 / w as f64;
    let sy = orig_h as f64 / h as f64;

    for y in 0..h {
        for x in 0..w {
            let start = y * w + x;
            if mask[start] == 0 || visited[start] != 0 {
                continue;
            }
            visited[start] = 1;
            queue.clear();
            queue.push_back((x, y));

            let mut boundary: Vec<Point> = Vec::new();
            let mut min_x = x;
            let mut max_x = x;
            let mut min_y = y;
            let mut max_y = y;
            let mut score_sum = 0.0f64;
            let mut pixel_count = 0usize;

            while let Some((cx, cy)) = queue.pop_front() {
                pixel_count += 1;
                score_sum += prob[cy * w + cx] as f64;
                if cx < min_x {
                    min_x = cx;
                }
                if cx > max_x {
                    max_x = cx;
                }
                if cy < min_y {
                    min_y = cy;
                }
                if cy > max_y {
                    max_y = cy;
                }

                let mut is_border = cx == 0 || cy == 0 || cx + 1 == w || cy + 1 == h;
                let ny0 = cy.saturating_sub(1);
                let ny1 = (cy + 1).min(h - 1);
                let nx0 = cx.saturating_sub(1);
                let nx1 = (cx + 1).min(w - 1);
                for ny in ny0..=ny1 {
                    for nx in nx0..=nx1 {
                        if nx == cx && ny == cy {
                            continue;
                        }
                        let ni = ny * w + nx;
                        if mask[ni] == 0 {
                            if nx == cx || ny == cy {
                                is_border = true;
                            }
                        } else if visited[ni] == 0 {
                            visited[ni] = 1;
                            queue.push_back((nx, ny));
                        }
                    }
                }
                if is_border {
                    boundary.push(Point {
                        x: cx as f64,
                        y: cy as f64,
                    });
                }
            }

            if pixel_count < 6 || (max_x - min_x) < 2 || (max_y - min_y) < 2 {
                continue;
            }
            let mean_score = score_sum / pixel_count as f64;
            if mean_score < DET_BOX_THRESH as f64 {
                continue;
            }

            let hull = convex_hull(&boundary);
            if hull.len() < 3 {
                continue;
            }
            let (rect, short_side) = min_area_rect(&hull);
            if short_side < DET_MIN_SIZE {
                continue;
            }
            let expanded = unclip_rect(&rect, DET_UNCLIP_RATIO);
            let mut ordered = order_quad_clockwise(expanded);
            for p in &mut ordered {
                p.x = (p.x * sx).clamp(0.0, orig_w as f64);
                p.y = (p.y * sy).clamp(0.0, orig_h as f64);
            }
            let ew = dist(ordered[0], ordered[1]).max(dist(ordered[2], ordered[3]));
            let eh = dist(ordered[1], ordered[2]).max(dist(ordered[3], ordered[0]));
            if ew.min(eh) < DET_MIN_SIZE + 2.0 {
                continue;
            }
            boxes.push(ordered);
            if boxes.len() >= DET_MAX_CANDIDATES {
                break;
            }
        }
        if boxes.len() >= DET_MAX_CANDIDATES {
            break;
        }
    }
    boxes
}

fn dist(a: Point, b: Point) -> f64 {
    ((a.x - b.x).powi(2) + (a.y - b.y).powi(2)).sqrt()
}

fn cross(o: Point, a: Point, b: Point) -> f64 {
    (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x)
}

pub fn convex_hull(points: &[Point]) -> Vec<Point> {
    if points.len() <= 2 {
        return points.to_vec();
    }
    let mut pts = points.to_vec();
    pts.sort_by(|a, b| a.x.total_cmp(&b.x).then_with(|| a.y.total_cmp(&b.y)));
    pts.dedup_by(|a, b| (a.x - b.x).abs() < 1e-9 && (a.y - b.y).abs() < 1e-9);
    if pts.len() <= 2 {
        return pts;
    }

    let mut lower = Vec::new();
    for &p in &pts {
        while lower.len() >= 2 && cross(lower[lower.len() - 2], lower[lower.len() - 1], p) <= 0.0 {
            lower.pop();
        }
        lower.push(p);
    }
    let mut upper = Vec::new();
    for &p in pts.iter().rev() {
        while upper.len() >= 2 && cross(upper[upper.len() - 2], upper[upper.len() - 1], p) <= 0.0 {
            upper.pop();
        }
        upper.push(p);
    }
    lower.pop();
    upper.pop();
    lower.extend(upper);
    lower
}

pub fn min_area_rect(hull: &[Point]) -> ([Point; 4], f64) {
    let mut best_area = f64::INFINITY;
    let mut best_rect = [hull[0]; 4];
    let mut best_short = 0.0;

    let n = hull.len();
    for i in 0..n {
        let p0 = hull[i];
        let p1 = hull[(i + 1) % n];
        let dx = p1.x - p0.x;
        let dy = p1.y - p0.y;
        let len = (dx * dx + dy * dy).sqrt();
        if len < 1e-9 {
            continue;
        }
        let ux = dx / len;
        let uy = dy / len;
        let vx = -uy;
        let vy = ux;

        let mut min_u = f64::INFINITY;
        let mut max_u = f64::NEG_INFINITY;
        let mut min_v = f64::INFINITY;
        let mut max_v = f64::NEG_INFINITY;
        for &p in hull {
            let u = p.x * ux + p.y * uy;
            let v = p.x * vx + p.y * vy;
            if u < min_u {
                min_u = u;
            }
            if u > max_u {
                max_u = u;
            }
            if v < min_v {
                min_v = v;
            }
            if v > max_v {
                max_v = v;
            }
        }
        let w = max_u - min_u;
        let h = max_v - min_v;
        let area = w * h;
        if area < best_area {
            best_area = area;
            best_short = w.min(h);
            best_rect = [
                Point {
                    x: min_u * ux + min_v * vx,
                    y: min_u * uy + min_v * vy,
                },
                Point {
                    x: max_u * ux + min_v * vx,
                    y: max_u * uy + min_v * vy,
                },
                Point {
                    x: max_u * ux + max_v * vx,
                    y: max_u * uy + max_v * vy,
                },
                Point {
                    x: min_u * ux + max_v * vx,
                    y: min_u * uy + max_v * vy,
                },
            ];
        }
    }
    (best_rect, best_short)
}

/// Expand a rectangle outward by `distance = area * unclip_ratio / perimeter`,
/// matching DBNet's Clipper polygon offset on a 4-corner box.
pub fn unclip_rect(rect: &[Point; 4], ratio: f64) -> [Point; 4] {
    let w = dist(rect[0], rect[1]);
    let h = dist(rect[1], rect[2]);
    let perim = 2.0 * (w + h);
    if perim < 1e-6 {
        return *rect;
    }
    let d = (w * h) * ratio / perim;

    let ux = (rect[1].x - rect[0].x) / w.max(1e-9);
    let uy = (rect[1].y - rect[0].y) / w.max(1e-9);
    let vx = (rect[2].x - rect[1].x) / h.max(1e-9);
    let vy = (rect[2].y - rect[1].y) / h.max(1e-9);

    [
        Point {
            x: rect[0].x - ux * d - vx * d,
            y: rect[0].y - uy * d - vy * d,
        },
        Point {
            x: rect[1].x + ux * d - vx * d,
            y: rect[1].y + uy * d - vy * d,
        },
        Point {
            x: rect[2].x + ux * d + vx * d,
            y: rect[2].y + uy * d + vy * d,
        },
        Point {
            x: rect[3].x - ux * d + vx * d,
            y: rect[3].y - uy * d + vy * d,
        },
    ]
}

pub fn order_quad_clockwise(pts: [Point; 4]) -> [Point; 4] {
    let mut x_sorted = pts;
    x_sorted.sort_by(|a, b| a.x.total_cmp(&b.x));
    let mut left = [x_sorted[0], x_sorted[1]];
    let mut right = [x_sorted[2], x_sorted[3]];
    left.sort_by(|a, b| a.y.total_cmp(&b.y));
    right.sort_by(|a, b| a.y.total_cmp(&b.y));
    [left[0], right[0], right[1], left[1]]
}

fn sort_boxes_reading_order(boxes: &mut [[Point; 4]]) {
    boxes.sort_by(|a, b| {
        a[0].y
            .total_cmp(&b[0].y)
            .then_with(|| a[0].x.total_cmp(&b[0].x))
    });
    for i in 0..boxes.len().saturating_sub(1) {
        let mut j = i;
        while j + 1 > 0 {
            if (boxes[j + 1][0].y - boxes[j][0].y).abs() < 10.0 && boxes[j + 1][0].x < boxes[j][0].x
            {
                boxes.swap(j, j + 1);
            } else {
                break;
            }
            if j == 0 {
                break;
            }
            j -= 1;
        }
    }
}

/// Perspective warp from 4 source corners onto a clean axis-aligned crop.
pub fn perspective_crop(img: &RgbImage, pts: &[Point; 4]) -> RgbImage {
    let dst_w = (dist(pts[0], pts[1]).max(dist(pts[2], pts[3])).round() as usize).max(1);
    let dst_h = (dist(pts[0], pts[3]).max(dist(pts[1], pts[2])).round() as usize).max(1);

    let dst = [
        Point { x: 0.0, y: 0.0 },
        Point {
            x: dst_w as f64,
            y: 0.0,
        },
        Point {
            x: dst_w as f64,
            y: dst_h as f64,
        },
        Point {
            x: 0.0,
            y: dst_h as f64,
        },
    ];
    let h = match solve_homography(&dst, pts) {
        Some(m) => m,
        None => {
            let x0 = pts
                .iter()
                .map(|p| p.x)
                .fold(f64::INFINITY, f64::min)
                .floor()
                .max(0.0) as usize;
            let y0 = pts
                .iter()
                .map(|p| p.y)
                .fold(f64::INFINITY, f64::min)
                .floor()
                .max(0.0) as usize;
            let x1 = (pts.iter().map(|p| p.x).fold(0.0, f64::max).ceil() as usize).min(img.width);
            let y1 = (pts.iter().map(|p| p.y).fold(0.0, f64::max).ceil() as usize).min(img.height);
            return img.crop(
                x0,
                y0,
                x1.max(x0 + 1).min(img.width),
                y1.max(y0 + 1).min(img.height),
            );
        }
    };

    let mut out = vec![0u8; dst_w * dst_h * 3];
    for y in 0..dst_h {
        let py = y as f64 + 0.5;
        for x in 0..dst_w {
            let px = x as f64 + 0.5;
            let denom = h[6] * px + h[7] * py + 1.0;
            let sx = (h[0] * px + h[1] * py + h[2]) / denom;
            let sy = (h[3] * px + h[4] * py + h[5]) / denom;
            let rgb = sample_bilinear(img, sx, sy);
            let idx = (y * dst_w + x) * 3;
            out[idx] = rgb[0].round().clamp(0.0, 255.0) as u8;
            out[idx + 1] = rgb[1].round().clamp(0.0, 255.0) as u8;
            out[idx + 2] = rgb[2].round().clamp(0.0, 255.0) as u8;
        }
    }
    RgbImage {
        width: dst_w,
        height: dst_h,
        data: out,
    }
}

fn solve_homography(src: &[Point; 4], dst: &[Point; 4]) -> Option<[f64; 8]> {
    let mut a = [[0.0f64; 9]; 8];
    for i in 0..4 {
        let sx = src[i].x;
        let sy = src[i].y;
        let dx = dst[i].x;
        let dy = dst[i].y;
        let r0 = 2 * i;
        let r1 = r0 + 1;
        a[r0] = [sx, sy, 1.0, 0.0, 0.0, 0.0, -dx * sx, -dx * sy, dx];
        a[r1] = [0.0, 0.0, 0.0, sx, sy, 1.0, -dy * sx, -dy * sy, dy];
    }
    for col in 0..8 {
        let mut pivot = col;
        for r in (col + 1)..8 {
            if a[r][col].abs() > a[pivot][col].abs() {
                pivot = r;
            }
        }
        if a[pivot][col].abs() < 1e-12 {
            return None;
        }
        a.swap(col, pivot);
        let div = a[col][col];
        for j in col..9 {
            a[col][j] /= div;
        }
        for r in 0..8 {
            if r == col {
                continue;
            }
            let factor = a[r][col];
            for j in col..9 {
                a[r][j] -= factor * a[col][j];
            }
        }
    }
    let mut out = [0.0f64; 8];
    for i in 0..8 {
        out[i] = a[i][8];
    }
    Some(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tile_origins_match_python_worker() {
        assert_eq!(tile_origins(1000), vec![0]);
        assert_eq!(tile_origins(1536), vec![0]);
        assert_eq!(tile_origins(2000), vec![0, 464]);
        assert_eq!(tile_origins(3000), vec![0, 1344, 1464]);
    }

    #[test]
    fn db_postprocess_detects_text_region() {
        let w = 128;
        let h = 64;
        let mut prob = vec![0.0f32; w * h];
        for y in 20..36 {
            for x in 16..96 {
                prob[y * w + x] = 0.92;
            }
        }
        let boxes = db_postprocess(&prob, w, h, 256, 128);
        assert_eq!(boxes.len(), 1);
        let b = boxes[0];
        assert!(b[0].x < 32.0 && b[1].x > 190.0);
        assert!(b[0].y < 40.0 && b[2].y > 70.0);
    }

    #[test]
    fn ctc_decode_collapses_repeats_and_blanks() {
        let dict = parse_character_dict("A\nB\nC\n");
        let classes = dict.len();
        // Sequence: [0(blank), 1(A), 1(A), 0(blank), 2(B), 3(C)] -> "ABC"
        let seq = [0usize, 1, 1, 0, 2, 3];
        let mut logits = vec![0.01f32; seq.len() * classes];
        for (t, &idx) in seq.iter().enumerate() {
            logits[t * classes + idx] = 0.95;
        }
        let (text, score) = ctc_greedy_decode(&logits, seq.len(), classes, &dict);
        assert_eq!(text, "ABC");
        assert!((score - 0.95).abs() < 1e-4);
    }
}
