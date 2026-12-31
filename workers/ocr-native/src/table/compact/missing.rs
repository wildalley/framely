use super::{digits, glyph, Check, Label, Layout, RgbImage, MAX_CHECKS};

pub(super) fn short_han(s: &str) -> bool {
    (2..=4).contains(&s.chars().count()) && s.chars().all(|c| ('一'..='鿿').contains(&c))
}

pub(super) fn completes(old: &str, new: &str) -> bool {
    digits(new) && new.starts_with(old) && new.len() == old.len() + 1
}

impl Layout {
    pub(super) fn missing(
        &self,
        img: &RgbImage,
        labels: &[Label],
        checks: &mut Vec<Check>,
        views: &mut Vec<RgbImage>,
    ) {
        // A selected column may have only one visible vertical edge.
        // For existing labels, use the original detection and horizontal rules.
        for (i, (b, s, p)) in labels.iter().enumerate() {
            if checks.len() >= MAX_CHECKS {
                return;
            }
            if *p >= 0.94 || !(2..=9).contains(&s.len()) || !s.starts_with('0') || !digits(s) {
                continue;
            }
            if checks
                .iter()
                .any(|c| matches!(c,Check::Round(j,_,_) if *j==i))
            {
                continue;
            }
            let (cx, cy) = self.center(b);
            let row = self.ys.partition_point(|&v| (v as f64) < cy);
            if row == 0 || row == self.ys.len() {
                continue;
            }
            let (top, end) = (self.ys[row - 1], self.ys[row]);
            if (end - top).abs_diff(self.pitch) > 1 {
                continue;
            }
            let mut above = false;
            let mut below = false;
            let mut peers = 0;
            let mut conflict = false;
            for (j, (other, t, q)) in labels.iter().enumerate() {
                if i == j {
                    continue;
                }
                let (x, y) = self.center(other);
                if (x - cx).abs() > 5. {
                    continue;
                }
                if y >= top as f64 && y < end as f64 {
                    conflict = true;
                }
                if *q < 0.95 || !digits(t) {
                    continue;
                }
                if t.len() != s.len() + 1 {
                    conflict = true;
                }
                if t.starts_with('0') {
                    above |= y < top as f64;
                    below |= y >= end as f64;
                    peers += 1;
                }
            }
            if conflict || !above || !below || peers < 3 {
                continue;
            }
            let scale = self.scale as f64;
            let rect = [
                (b[0].x / scale) as usize,
                top + 1,
                ((b[2].x / scale).ceil() as usize).min(img.width),
                end,
            ];
            if let (Some(a), Some(b)) = (glyph(img, rect, 135, 1), glyph(img, rect, 135, 2)) {
                checks.push(Check::Suffix(i));
                views.extend([a, b]);
            }
        }
        if self.xs.len() >= 2 && self.scale == 1 {
            // A partial single-character result in an otherwise multi-character
            // column may be missing its suffix. Keep the recognized prefix.
            for xx in self.xs.windows(2) {
                if xx[1] - xx[0] < 24 || xx[1] - xx[0] > 128 {
                    continue;
                }
                let column: Vec<_> = labels
                    .iter()
                    .enumerate()
                    .filter(|(_, (b, _, _))| {
                        let x = self.center(b).0;
                        x > xx[0] as f64 && x < xx[1] as f64
                    })
                    .collect();
                if column
                    .iter()
                    .filter(|(_, (_, s, p))| *p >= 0.95 && short_han(s))
                    .count()
                    < 3
                {
                    continue;
                }
                for &(i, (b, s, _)) in &column {
                    if checks.len() >= MAX_CHECKS {
                        return;
                    }
                    if s.chars().count() != 1 || !s.chars().all(|c| ('一'..='鿿').contains(&c)) {
                        continue;
                    }
                    let y = self.center(b).1;
                    let Some(yy) = self
                        .ys
                        .windows(2)
                        .find(|v| y > v[0] as f64 && y < v[1] as f64)
                    else {
                        continue;
                    };
                    if (yy[1] - yy[0]).abs_diff(self.pitch) > 1
                        || column.iter().any(|(j, (other, _, _))| {
                            *j != i && (self.center(other).1 - y).abs() < self.pitch as f64 * 0.65
                        })
                    {
                        continue;
                    }
                    // Stop at a full-height red annotation in the outer
                    // margin. Do not strip colored glyphs inside the label.
                    let right = (xx[1] - 8..xx[1])
                        .find(|&x| {
                            (yy[0] + 1..yy[1]).all(|j| {
                                let p = &img.data[3 * (j * img.width + x)..];
                                p[0] > 180 && p[0].saturating_sub(p[1].max(p[2])) > 100
                            })
                        })
                        .unwrap_or(xx[1] - 1);
                    let rect = [xx[0] + 1, yy[0] + 1, right, yy[1]];
                    if let (Some(a), Some(b)) = (glyph(img, rect, 145, 1), glyph(img, rect, 145, 3))
                    {
                        checks.push(Check::Leading(Some(i), rect));
                        views.extend([a, b])
                    }
                }
            }
        }
        if self.xs.len() < 3 {
            return;
        }
        // Recover only isolated holes between two short Chinese labels.
        for xx in self.xs.windows(2) {
            if xx[1] - xx[0] > 120 {
                continue;
            }
            let mut slots = vec![None; self.ys.len() + 1];
            for (b, s, p) in labels {
                let (x, y) = self.center(b);
                if x <= xx[0] as f64 || x >= xx[1] as f64 {
                    continue;
                }
                let row = self.ys.partition_point(|&v| (v as f64) < y);
                slots[row] = Some(slots[row].is_none() && *p >= 0.9 && short_han(s));
            }
            for (k, yy) in self.ys.windows(2).enumerate() {
                if checks.len() >= MAX_CHECKS {
                    return;
                }
                if slots[k..k + 3] != [Some(true), None, Some(true)]
                    || (yy[1] - yy[0]).abs_diff(self.pitch) > 1
                {
                    continue;
                }
                let rect = [xx[0] + 1, yy[0] + 1, xx[1], yy[1]];
                let scale = self.scale as f64;
                if labels.iter().any(|(b, _, _)| {
                    b[0].x / scale + 2. < rect[2] as f64
                        && b[2].x / scale - 2. > rect[0] as f64
                        && b[0].y / scale + 2. < rect[3] as f64
                        && b[2].y / scale - 2. > rect[1] as f64
                }) {
                    continue;
                }
                if let (Some(a), Some(b)) = (glyph(img, rect, 165, 1), glyph(img, rect, 165, 3)) {
                    checks.push(Check::Han(rect));
                    views.extend([a, b]);
                }
            }
        }
    }
}
