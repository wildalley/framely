use std::collections::HashMap;
use std::path::Path;

use crate::json;
use crate::ort::{locate_ort_library, Runtime, Session};
use crate::spm::{tidy_chinese, SentencePiece};

pub const MAX_TRANSLATE_LINES: usize = 2000;
pub const MAX_TRANSLATE_BYTES: usize = 256 * 1024;
const MAX_TOKENS: usize = 512;
const BATCH_SIZE: usize = 16;

pub struct Marian {
    _rt: Runtime,
    direction: String,
    vocab: HashMap<String, i64>,
    tokens: HashMap<i64, String>,
    source: SentencePiece,
    target: SentencePiece,
    eos: i64,
    unk: i64,
    pad: i64,
    encoder: Session,
    decoder: Session,
}

impl Marian {
    pub fn load(model_dir: &Path, direction: &str) -> Result<Self, String> {
        if direction != "en-zh" && direction != "zh-en" {
            return Err("不支持的翻译方向".to_string());
        }
        let vocab_text = std::fs::read_to_string(model_dir.join("vocab.json"))
            .map_err(|e| format!("无法读取翻译词表: {e}"))?;
        let vocab = json::parse(&vocab_text)?.into_string_i64_map()?;
        let mut tokens = HashMap::with_capacity(vocab.len());
        for (k, &v) in &vocab {
            tokens.insert(v, k.clone());
        }
        let eos = *vocab.get("</s>").ok_or("词表缺少 </s>")?;
        let unk = *vocab.get("<unk>").ok_or("词表缺少 <unk>")?;
        let pad = *vocab.get("<pad>").ok_or("词表缺少 <pad>")?;

        let source = SentencePiece::load(&model_dir.join("source.spm"))?;
        let target = SentencePiece::load(&model_dir.join("target.spm"))?;

        let threads = std::thread::available_parallelism()
            .map(|n| n.get().min(4))
            .unwrap_or(2);
        let lib_path = locate_ort_library()?;
        let rt = Runtime::init(&lib_path)?;
        let encoder = rt.load_session(&model_dir.join("encoder_model_quantized.onnx"), threads)?;
        let decoder = rt.load_session(&model_dir.join("decoder_model_quantized.onnx"), threads)?;

        Ok(Self {
            _rt: rt,
            direction: direction.to_string(),
            vocab,
            tokens,
            source,
            target,
            eos,
            unk,
            pad,
            encoder,
            decoder,
        })
    }

    fn encode_chunks(&self, text: &str) -> Vec<Vec<i64>> {
        let mut prefix = Vec::new();
        if self.direction == "en-zh" {
            if let Some(&tag_id) = self.vocab.get(">>cmn_Hans<<") {
                prefix.push(tag_id);
            }
        }
        let pieces = self.source.encode(text);
        let limit = MAX_TOKENS - prefix.len() - 1;
        let mut chunks = Vec::new();
        let mut start = 0usize;
        while start < pieces.len() {
            let mut end = (start + limit).min(pieces.len());
            if end < pieces.len() {
                let min_split = start + limit / 2;
                for i in (min_split..end).rev() {
                    if ends_sentence(&pieces[i]) {
                        end = i + 1;
                        break;
                    }
                }
            }
            let mut ids = Vec::with_capacity(prefix.len() + (end - start) + 1);
            ids.extend_from_slice(&prefix);
            for p in &pieces[start..end] {
                ids.push(*self.vocab.get(p).unwrap_or(&self.unk));
            }
            ids.push(self.eos);
            chunks.push(ids);
            start = end;
        }
        if chunks.is_empty() {
            let mut empty = prefix;
            empty.push(self.eos);
            chunks.push(empty);
        }
        chunks
    }

    fn decode_ids(&self, ids: &[i64]) -> String {
        let mut pieces: Vec<&str> = Vec::with_capacity(ids.len());
        for &id in ids {
            if id == self.eos || id == self.pad {
                continue;
            }
            if let Some(tok) = self.tokens.get(&id) {
                pieces.push(tok.as_str());
            }
        }
        let text = self.target.decode_pieces(&pieces);
        if self.direction.ends_with("-zh") {
            tidy_chinese(&text)
        } else {
            text
        }
    }

    pub fn translate(&self, lines: &[String]) -> Result<Vec<String>, String> {
        let mut out: Vec<Vec<String>> = vec![Vec::new(); lines.len()];
        let mut todo: Vec<(usize, usize, Vec<i64>)> = Vec::new();

        for (i, line) in lines.iter().enumerate() {
            let trimmed = line.trim();
            if !trimmed.is_empty() {
                let chunks = self.encode_chunks(trimmed);
                out[i] = vec![String::new(); chunks.len()];
                for (j, ids) in chunks.into_iter().enumerate() {
                    todo.push((i, j, ids));
                }
            }
        }
        todo.sort_by_key(|row| row.2.len());

        let mut start = 0usize;
        while start < todo.len() {
            let end = (start + BATCH_SIZE).min(todo.len());
            let batch_ids: Vec<&[i64]> = todo[start..end].iter().map(|r| r.2.as_slice()).collect();
            let decoded = self.run_batch(&batch_ids)?;
            for (row, text) in todo[start..end].iter().zip(decoded.into_iter()) {
                out[row.0][row.1] = text;
            }
            start = end;
        }

        let sep = if self.direction.ends_with("-zh") { "" } else { " " };
        Ok(out.into_iter().map(|chunks| chunks.join(sep)).collect())
    }

    fn run_batch(&self, encoded: &[&[i64]]) -> Result<Vec<String>, String> {
        let batch = encoded.len();
        let width = encoded.iter().map(|ids| ids.len()).max().unwrap_or(1);
        let mut input_ids = vec![self.pad; batch * width];
        let mut mask = vec![0i64; batch * width];
        for (row, ids) in encoded.iter().enumerate() {
            for (col, &id) in ids.iter().enumerate() {
                input_ids[row * width + col] = id;
                mask[row * width + col] = 1;
            }
        }

        let hidden = self
            .encoder
            .run_marian_encoder(&input_ids, &mask, batch, width)?;
        if hidden.shape.len() != 3 {
            return Err(format!("Marian 编码器输出维度无效: {:?}", hidden.shape));
        }
        let hidden_dim = hidden.shape[2];

        let mut tokens: Vec<Vec<i64>> = vec![vec![self.pad]; batch];
        let mut done = vec![false; batch];

        for _ in 0..MAX_TOKENS {
            let dec_len = tokens[0].len();
            let mut flat = Vec::with_capacity(batch * dec_len);
            for row in &tokens {
                flat.extend_from_slice(row);
            }
            let logits = self.decoder.run_marian_decoder(
                &flat,
                batch,
                dec_len,
                &mask,
                width,
                &hidden.data,
                hidden_dim,
            )?;
            if logits.shape.len() != 3 {
                return Err(format!("Marian 解码器输出维度无效: {:?}", logits.shape));
            }
            let vocab_size = logits.shape[2];
            for r in 0..batch {
                if done[r] {
                    tokens[r].push(self.pad);
                    continue;
                }
                let step_offset = (r * dec_len + (dec_len - 1)) * vocab_size;
                let step = &logits.data[step_offset..step_offset + vocab_size];
                let mut best_id = 0usize;
                let mut best_val = f32::NEG_INFINITY;
                for (vid, &val) in step.iter().enumerate() {
                    if vid as i64 == self.pad {
                        continue;
                    }
                    if val > best_val {
                        best_val = val;
                        best_id = vid;
                    }
                }
                let next_id = best_id as i64;
                tokens[r].push(next_id);
                if next_id == self.eos {
                    done[r] = true;
                }
            }
            if done.iter().all(|&d| d) {
                break;
            }
        }

        if !done.iter().all(|&d| d) {
            return Err("离线译文超过模型长度限制，请缩短原文后重试".to_string());
        }
        Ok(tokens.iter().map(|row| self.decode_ids(&row[1..])).collect())
    }
}

fn ends_sentence(piece: &str) -> bool {
    piece.ends_with('.')
        || piece.ends_with('!')
        || piece.ends_with('?')
        || piece.ends_with('。')
        || piece.ends_with('！')
        || piece.ends_with('？')
        || piece.ends_with(';')
        || piece.ends_with('；')
}
