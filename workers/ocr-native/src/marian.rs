use std::collections::HashMap;
use std::path::Path;

use crate::json;
use crate::ort::{locate_ort_library, Runtime, Session};
use crate::spm::{tidy_chinese, SentencePiece};

pub const MAX_TRANSLATE_LINES: usize = 2000;
pub const MAX_TRANSLATE_BYTES: usize = 256 * 1024;
const MAX_TOKENS: usize = 512;
const BATCH_SIZE: usize = 16;

enum Arch {
    Marian,
    Nllb {
        explicit_src: Option<String>,
        tgt_lang: String,
        tgt_id: i64,
    },
}

pub struct Marian {
    arch: Arch,
    direction: String,
    target_code: String,
    vocab: HashMap<String, i64>,
    tokens: HashMap<i64, String>,
    source: SentencePiece,
    target: Option<SentencePiece>,
    eos: i64,
    unk: i64,
    pad: i64,
    encoder: Session,
    decoder: Session,
    incremental: Option<Session>,
    _rt: Runtime,
}

fn nllb_lang_code(code: &str) -> Option<&'static str> {
    match code {
        "zh" => Some("zho_Hans"),
        "en" => Some("eng_Latn"),
        "ja" => Some("jpn_Jpan"),
        "ko" => Some("kor_Hang"),
        "fr" => Some("fra_Latn"),
        "de" => Some("deu_Latn"),
        "es" => Some("spa_Latn"),
        "ru" => Some("rus_Cyrl"),
        _ => None,
    }
}

fn detect_nllb_source(text: &str) -> &'static str {
    let (mut kana, mut hangul, mut cyrillic, mut han) = (0usize, 0usize, 0usize, 0usize);
    for ch in text.chars() {
        let u = ch as u32;
        if (0x3040..=0x30FF).contains(&u) {
            kana += 1;
        } else if (0xAC00..=0xD7AF).contains(&u) || (0x1100..=0x11FF).contains(&u) {
            hangul += 1;
        } else if (0x0400..=0x04FF).contains(&u) {
            cyrillic += 1;
        } else if (0x4E00..=0x9FFF).contains(&u) {
            han += 1;
        }
    }
    if kana > 0 {
        return "jpn_Jpan";
    }
    if hangul > 0 {
        return "kor_Hang";
    }
    if cyrillic > 0 {
        return "rus_Cyrl";
    }
    if han > 0 {
        return "zho_Hans";
    }
    "eng_Latn"
}

fn parse_nllb_direction(direction: &str) -> Result<(Option<String>, String, String), String> {
    let rest = direction
        .strip_prefix("nllb:")
        .ok_or_else(|| "不支持的翻译方向".to_string())?;
    if let Some((src, tgt)) = rest.split_once('-') {
        let tgt_nllb =
            nllb_lang_code(tgt).ok_or_else(|| format!("多语言离线模型不支持目标语言: {tgt}"))?;
        let explicit_src = if src == "auto" {
            None
        } else {
            Some(
                nllb_lang_code(src)
                    .ok_or_else(|| format!("多语言离线模型不支持源语言: {src}"))?
                    .to_string(),
            )
        };
        Ok((explicit_src, tgt_nllb.to_string(), tgt.to_string()))
    } else {
        let tgt_nllb =
            nllb_lang_code(rest).ok_or_else(|| format!("多语言离线模型不支持目标语言: {rest}"))?;
        Ok((None, tgt_nllb.to_string(), rest.to_string()))
    }
}

impl Marian {
    pub fn load(model_dir: &Path, direction: &str) -> Result<Self, String> {
        let is_nllb = direction.starts_with("nllb:");
        if !is_nllb && direction != "en-zh" && direction != "zh-en" {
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

        let (arch, target_code, source, target) = if is_nllb {
            let (explicit_src, tgt_lang, tgt_code) = parse_nllb_direction(direction)?;
            let tgt_id = *vocab
                .get(&tgt_lang)
                .ok_or_else(|| format!("词表缺少目标语言标记 {tgt_lang}"))?;
            let shared_spm = model_dir.join("sentencepiece.bpe.model");
            let (src_spm, tgt_spm) = if shared_spm.is_file() {
                (SentencePiece::load(&shared_spm)?, None)
            } else {
                (
                    SentencePiece::load(&model_dir.join("source.spm"))?,
                    Some(SentencePiece::load(&model_dir.join("target.spm"))?),
                )
            };
            (
                Arch::Nllb {
                    explicit_src,
                    tgt_lang,
                    tgt_id,
                },
                tgt_code,
                src_spm,
                tgt_spm,
            )
        } else {
            let tgt_code = if direction.ends_with("-zh") {
                "zh"
            } else {
                "en"
            }
            .to_string();
            (
                Arch::Marian,
                tgt_code,
                SentencePiece::load(&model_dir.join("source.spm"))?,
                Some(SentencePiece::load(&model_dir.join("target.spm"))?),
            )
        };

        let threads = std::thread::available_parallelism()
            .map(|n| n.get().min(4))
            .unwrap_or(2);
        let lib_path = locate_ort_library()?;
        let rt = Runtime::init(&lib_path)?;
        let encoder = rt.load_session(&model_dir.join("encoder_model_quantized.onnx"), threads)?;
        let decoder = rt.load_session(&model_dir.join("decoder_model_quantized.onnx"), threads)?;

        let cached = model_dir.join("decoder_with_past_model_quantized.onnx");
        let incremental =
            if cached.is_file() && std::env::var("FRAMELY_KV_CACHE").as_deref() == Ok("1") {
                // Reuse short-lived decode temporaries in OPUS only. The larger
                // NLLB decoder already needs a second copy of the model weights.
                match rt.load_session_with_arena(&cached, threads, !is_nllb) {
                    Ok(session) => Some(session),
                    Err(_) => {
                        eprintln!("KV decode fallback");
                        None
                    }
                }
            } else {
                None
            };
        Ok(Self {
            incremental,
            arch,
            direction: direction.to_string(),
            target_code,
            vocab,
            tokens,
            source,
            target,
            eos,
            unk,
            pad,
            encoder,
            decoder,
            _rt: rt,
        })
    }

    fn encode_chunks(&self, text: &str) -> Vec<Vec<i64>> {
        let mut prefix = Vec::new();
        match &self.arch {
            Arch::Marian => {
                if self.direction == "en-zh" {
                    if let Some(&tag_id) = self.vocab.get(">>cmn_Hans<<") {
                        prefix.push(tag_id);
                    }
                }
            }
            Arch::Nllb { explicit_src, .. } => {
                let src_code = explicit_src
                    .as_deref()
                    .unwrap_or_else(|| detect_nllb_source(text));
                if let Some(&src_id) = self.vocab.get(src_code) {
                    prefix.push(src_id);
                }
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
        let skip_tgt = match &self.arch {
            Arch::Nllb { tgt_id, .. } => Some(*tgt_id),
            Arch::Marian => None,
        };
        let mut pieces: Vec<&str> = Vec::with_capacity(ids.len());
        for &id in ids {
            if id == self.eos || id == self.pad || Some(id) == skip_tgt {
                continue;
            }
            if let Some(tok) = self.tokens.get(&id) {
                if matches!(&self.arch, Arch::Nllb { tgt_lang, .. } if tok == tgt_lang) {
                    continue;
                }
                pieces.push(tok.as_str());
            }
        }
        let text = self
            .target
            .as_ref()
            .unwrap_or(&self.source)
            .decode_pieces(&pieces);
        if self.target_code == "zh" {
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

        let sep = if self.target_code == "zh" || self.target_code == "ja" {
            ""
        } else {
            " "
        };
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
        if hidden.shape.len() != 3
            || hidden.shape[0] != batch
            || hidden.shape[1] != width
            || hidden.shape[2] == 0
        {
            return Err(format!("编码器输出维度无效: {:?}", hidden.shape));
        }
        if let Some(step) = self.incremental.as_ref() {
            // Dynamic quantization may drift on the incremental graph. Discard
            // a failed or runaway batch and retry the unmodified encoder state.
            match self.decode_batch(encoded, &mask, &hidden, Some(step)) {
                Ok(lines) => return Ok(lines),
                Err(_) => eprintln!("KV decode fallback"),
            }
        }
        self.decode_batch(encoded, &mask, &hidden, None)
    }

    fn decode_batch(
        &self,
        encoded: &[&[i64]],
        mask: &[i64],
        hidden: &crate::ort::TensorF32,
        incremental: Option<&Session>,
    ) -> Result<Vec<String>, String> {
        let batch = encoded.len();
        let width = hidden.shape[1];
        let hidden_dim = hidden.shape[2];

        let init_prefix: Vec<i64> = match &self.arch {
            Arch::Marian => vec![self.pad],
            Arch::Nllb { tgt_id, .. } => vec![self.eos, *tgt_id],
        };
        let prefix_len = init_prefix.len();
        let mut tokens: Vec<Vec<i64>> = vec![init_prefix; batch];
        let mut done = vec![false; batch];

        let mut flat = Vec::with_capacity(batch * (MAX_TOKENS + prefix_len));
        let mut cache = incremental.map(Session::decoder_cache).transpose()?;
        for step in 0..MAX_TOKENS {
            let dec_len = if step > 0 && cache.is_some() {
                1
            } else {
                tokens[0].len()
            };
            flat.clear();
            for row in &tokens {
                flat.extend_from_slice(&row[row.len() - dec_len..]);
            }
            let next_ids = self.decoder.run_marian_decoder_argmax(
                cache.as_mut(),
                &flat,
                batch,
                dec_len,
                mask,
                width,
                &hidden.data,
                hidden_dim,
                self.pad,
            )?;
            for r in 0..batch {
                if done[r] {
                    tokens[r].push(self.pad);
                    continue;
                }
                let next_id = next_ids[r];
                tokens[r].push(next_id);
                if next_id == self.eos {
                    done[r] = true;
                } else if cache.is_some() && runaway(&tokens[r][prefix_len..], encoded[r].len()) {
                    return Err("缓存解码出现重复或异常扩展".into());
                }
            }
            if done.iter().all(|&d| d) {
                break;
            }
        }

        if !done.iter().all(|&d| d) {
            return Err("离线译文超过模型长度限制，请缩短原文后重试".to_string());
        }
        Ok(tokens
            .iter()
            .map(|row| self.decode_ids(&row[prefix_len..]))
            .collect())
    }
}

// Never truncate or rewrite text here. A suspicious output requests a
// complete full-prefix retry, which also handles legitimate repetitions.
fn runaway(tokens: &[i64], source_len: usize) -> bool {
    if tokens.len() > (source_len * 5).max(24) {
        return true;
    }
    (1..=8).any(|period| {
        let Some(start) = tokens.len().checked_sub(period * 5) else {
            return false;
        };
        tokens[start..]
            .chunks_exact(period)
            .all(|part| part == &tokens[start..start + period])
    })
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn incremental_repetition_requires_full_retry() {
        assert!(!runaway(&[1, 2, 1, 2, 1, 2, 1, 2], 10));
        assert!(runaway(&[3, 1, 2, 1, 2, 1, 2, 1, 2, 1, 2], 10));
        assert!(runaway(&(0..25).collect::<Vec<_>>(), 2));
        assert!(!runaway(&(0..25).collect::<Vec<_>>(), 12));
    }

    #[test]
    fn nllb_direction_and_script_detection() {
        assert_eq!(
            parse_nllb_direction("nllb:ja").unwrap(),
            (None, "jpn_Jpan".to_string(), "ja".to_string())
        );
        assert_eq!(
            parse_nllb_direction("nllb:zh-ko").unwrap(),
            (
                Some("zho_Hans".to_string()),
                "kor_Hang".to_string(),
                "ko".to_string()
            )
        );
        assert!(parse_nllb_direction("nllb:unknown").is_err());
        assert_eq!(detect_nllb_source("こんにちは世界"), "jpn_Jpan");
        assert_eq!(detect_nllb_source("안녕하세요"), "kor_Hang");
        assert_eq!(detect_nllb_source("Привет мир"), "rus_Cyrl");
        assert_eq!(detect_nllb_source("你好世界"), "zho_Hans");
        assert_eq!(detect_nllb_source("Hello world"), "eng_Latn");
    }
}
