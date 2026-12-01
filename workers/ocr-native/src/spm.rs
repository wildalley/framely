use std::collections::HashMap;
use std::path::Path;

/// Pure-Rust SentencePiece Unigram tokenizer/detokenizer reading `.spm`
/// protobuf ModelProto files directly with zero external dependencies.
pub struct SentencePiece {
    pieces: HashMap<String, f32>,
    max_piece_bytes: usize,
    min_score: f32,
}

impl SentencePiece {
    pub fn load(path: &Path) -> Result<Self, String> {
        let data = std::fs::read(path)
            .map_err(|e| format!("无法读取分词模型 {}: {e}", path.display()))?;
        Self::from_protobuf(&data)
    }

    pub fn from_protobuf(data: &[u8]) -> Result<Self, String> {
        let mut pieces = HashMap::new();
        let mut max_piece_bytes = 0usize;
        let mut min_score = 0.0f32;

        let mut pos = 0usize;
        while pos < data.len() {
            let (tag, next) = read_varint(data, pos)?;
            pos = next;
            let field = tag >> 3;
            let wire = tag & 7;
            match wire {
                0 => {
                    let (_, n) = read_varint(data, pos)?;
                    pos = n;
                }
                1 => {
                    pos = pos.checked_add(8).filter(|&p| p <= data.len()).ok_or("spm 截断")?;
                }
                2 => {
                    let (len, n) = read_varint(data, pos)?;
                    let end = n.checked_add(len as usize).filter(|&p| p <= data.len()).ok_or("spm 字段越界")?;
                    if field == 1 {
                        // repeated SentencePiece pieces = 1;
                        if let Some((piece, score, kind)) = parse_piece(&data[n..end])? {
                            // kind: 1=NORMAL, 2=UNKNOWN, 3=CONTROL, 4=USER_DEFINED, 6=BYTE
                            if kind == 1 || kind == 4 {
                                if piece.len() > max_piece_bytes {
                                    max_piece_bytes = piece.len();
                                }
                                if score < min_score {
                                    min_score = score;
                                }
                                pieces.insert(piece, score);
                            }
                        }
                    }
                    pos = end;
                }
                5 => {
                    pos = pos.checked_add(4).filter(|&p| p <= data.len()).ok_or("spm 截断")?;
                }
                _ => return Err(format!("不支持的 protobuf wire type: {wire}")),
            }
        }
        if pieces.is_empty() {
            return Err("SentencePiece 词表为空".to_string());
        }
        Ok(Self {
            pieces,
            max_piece_bytes,
            min_score,
        })
    }

    /// Encode text into SentencePiece string tokens using exact Unigram Viterbi DP.
    pub fn encode(&self, text: &str) -> Vec<String> {
        let normalized = normalize_for_spm(text);
        if normalized.is_empty() {
            return Vec::new();
        }
        let bytes = normalized.as_bytes();
        let n = bytes.len();
        let unk_penalty = self.min_score - 10.0;

        let mut best_score = vec![f64::NEG_INFINITY; n + 1];
        let mut best_prev = vec![0usize; n + 1];
        best_score[0] = 0.0;

        for i in 0..n {
            if !best_score[i].is_finite() || !normalized.is_char_boundary(i) {
                continue;
            }
            let max_end = (i + self.max_piece_bytes).min(n);
            let mut matched_any = false;
            let mut j = i + 1;
            while j <= max_end {
                if normalized.is_char_boundary(j) {
                    if let Some(&sc) = self.pieces.get(&normalized[i..j]) {
                        let cand = best_score[i] + sc as f64;
                        if cand > best_score[j] {
                            best_score[j] = cand;
                            best_prev[j] = i;
                        }
                        matched_any = true;
                    }
                }
                j += 1;
            }
            if !matched_any {
                let ch = normalized[i..].chars().next().unwrap();
                let next_i = i + ch.len_utf8();
                let cand = best_score[i] + unk_penalty as f64;
                if cand > best_score[next_i] {
                    best_score[next_i] = cand;
                    best_prev[next_i] = i;
                }
            }
        }

        let mut out = Vec::new();
        let mut cur = n;
        while cur > 0 {
            let prev = best_prev[cur];
            out.push(normalized[prev..cur].to_string());
            cur = prev;
        }
        out.reverse();
        out
    }

    pub fn decode_pieces(&self, pieces: &[&str]) -> String {
        let mut joined = String::new();
        for p in pieces {
            joined.push_str(p);
        }
        let text = joined.replace('\u{2581}', " ");
        text.trim().to_string()
    }
}

fn normalize_for_spm(text: &str) -> String {
    let mut out = String::with_capacity(text.len() + 8);
    let mut prev_space = true;
    for ch in text.trim().chars() {
        if ch.is_whitespace() {
            if !prev_space {
                out.push('\u{2581}');
                prev_space = true;
            }
        } else {
            if out.is_empty() {
                out.push('\u{2581}');
            }
            out.push(ch);
            prev_space = false;
        }
    }
    out
}

fn read_varint(data: &[u8], mut pos: usize) -> Result<(u64, usize), String> {
    let mut val = 0u64;
    let mut shift = 0u32;
    loop {
        let b = *data.get(pos).ok_or("varint 截断")?;
        pos += 1;
        val |= ((b & 0x7F) as u64) << shift;
        if b & 0x80 == 0 {
            return Ok((val, pos));
        }
        shift += 7;
        if shift >= 64 {
            return Err("varint 溢出".to_string());
        }
    }
}

fn parse_piece(data: &[u8]) -> Result<Option<(String, f32, u64)>, String> {
    let mut piece = String::new();
    let mut score = 0.0f32;
    let mut kind = 1u64; // default NORMAL
    let mut pos = 0usize;
    while pos < data.len() {
        let (tag, next) = read_varint(data, pos)?;
        pos = next;
        let field = tag >> 3;
        let wire = tag & 7;
        match (field, wire) {
            (1, 2) => {
                let (len, n) = read_varint(data, pos)?;
                let end = n + len as usize;
                if end > data.len() {
                    return Err("piece 字符串越界".to_string());
                }
                piece = String::from_utf8_lossy(&data[n..end]).into_owned();
                pos = end;
            }
            (2, 5) => {
                if pos + 4 > data.len() {
                    return Err("piece score 越界".to_string());
                }
                score = f32::from_le_bytes([data[pos], data[pos + 1], data[pos + 2], data[pos + 3]]);
                pos += 4;
            }
            (3, 0) => {
                let (v, n) = read_varint(data, pos)?;
                kind = v;
                pos = n;
            }
            (_, 0) => {
                let (_, n) = read_varint(data, pos)?;
                pos = n;
            }
            (_, 1) => pos += 8,
            (_, 2) => {
                let (len, n) = read_varint(data, pos)?;
                pos = n + len as usize;
            }
            (_, 5) => pos += 4,
            _ => return Err("piece 字段格式无效".to_string()),
        }
    }
    if piece.is_empty() {
        Ok(None)
    } else {
        Ok(Some((piece, score, kind)))
    }
}

fn is_cjk(c: char) -> bool {
    let cp = c as u32;
    (0x3000..=0x303F).contains(&cp)
        || (0x3400..=0x9FFF).contains(&cp)
        || (0xFF00..=0xFFEF).contains(&cp)
}

/// Remove spurious spaces adjacent to CJK characters and normalize ASCII
/// punctuation to full-width Chinese punctuation (matches the former Python worker).
pub fn tidy_chinese(text: &str) -> String {
    let chars: Vec<char> = text.chars().collect();
    let mut out = String::with_capacity(text.len());
    let mut i = 0;
    while i < chars.len() {
        if chars[i].is_whitespace() {
            let prev_cjk = out.chars().last().map(is_cjk).unwrap_or(false);
            let mut j = i + 1;
            while j < chars.len() && chars[j].is_whitespace() {
                j += 1;
            }
            let next_cjk = chars.get(j).copied().map(is_cjk).unwrap_or(false);
            if !prev_cjk && !next_cjk {
                for &ws in &chars[i..j] {
                    out.push(ws);
                }
            }
            i = j;
            continue;
        }
        let mapped = match chars[i] {
            ',' => '，',
            ';' => '；',
            ':' => '：',
            '?' => '？',
            '!' => '！',
            c => c,
        };
        out.push(mapped);
        i += 1;
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn encode_piece_proto(piece: &str, score: f32) -> Vec<u8> {
        let mut inner = Vec::new();
        inner.push(0x0A); // field 1, wire 2
        inner.push(piece.len() as u8);
        inner.extend_from_slice(piece.as_bytes());
        inner.push(0x15); // field 2, wire 5 (float)
        inner.extend_from_slice(&score.to_le_bytes());

        let mut outer = Vec::new();
        outer.push(0x0A); // ModelProto.pieces field 1, wire 2
        outer.push(inner.len() as u8);
        outer.extend_from_slice(&inner);
        outer
    }

    #[test]
    fn viterbi_prefers_higher_scoring_segmentation() {
        let mut proto = Vec::new();
        proto.extend(encode_piece_proto("\u{2581}hello", -1.0));
        proto.extend(encode_piece_proto("\u{2581}he", -3.0));
        proto.extend(encode_piece_proto("llo", -3.0));
        proto.extend(encode_piece_proto("\u{2581}world", -1.2));

        let spm = SentencePiece::from_protobuf(&proto).unwrap();
        let pieces = spm.encode("hello world");
        assert_eq!(pieces, vec!["\u{2581}hello", "\u{2581}world"]);
        let refs: Vec<&str> = pieces.iter().map(String::as_str).collect();
        assert_eq!(spm.decode_pieces(&refs), "hello world");
    }

    #[test]
    fn tidy_chinese_removes_cjk_spaces_and_maps_punctuation() {
        assert_eq!(tidy_chinese("你好 , 世界 !"), "你好，世界！");
        assert_eq!(tidy_chinese("hello world"), "hello world");
    }
}
