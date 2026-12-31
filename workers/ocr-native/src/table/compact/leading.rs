//! Recover the first column when the selection starts at the image edge.
use super::{glyph, missing::short_han, Check, Label, Layout, RgbImage, MAX_CHECKS};

impl Layout {
    pub(super) fn leading(
        &self,
        img: &RgbImage,
        labels: &mut Vec<Label>,
        checks: &mut Vec<Check>,
        views: &mut Vec<RgbImage>,
    ) {
        if self.xs.len() < 2 || self.ys.len() < 5 {
            return;
        }
        let (right, top) = (self.xs[0], self.ys[0]);
        if !(28..=120).contains(&right) || right.abs_diff(self.xs[1] - right) > 4 {
            return;
        }
        let scale = self.scale as f64;
        // A menu fragment clipped by the upper edge overlaps a real caption,
        // whereas a separate title sits above the caption row.
        if top > self.pitch * 3 / 2 && top <= 40 {
            let captions: Vec<_> = labels
                .iter()
                .filter(|(_, s, p)| *p >= 0.95 && short_han(s))
                .map(|(b, _, _)| b)
                .filter(|b| {
                    let (x, y) = self.center(b);
                    x > right as f64 && (y - top as f64 * 0.55).abs() < top as f64 * 0.2
                })
                .copied()
                .collect();
            if captions.len() < 2 {
                return;
            }
            let before = labels.len();
            labels.retain(|(b, _, p)| {
                *p >= 0.8
                    || b[0].y > scale
                    || b[2].y > top as f64 * scale * 0.35
                    || !captions
                        .iter()
                        .any(|c| c[0].y < b[2].y && c[0].x < b[2].x && c[2].x > b[0].x)
            });
            if labels.len() != before
                && !labels.iter().any(|(b, _, _)| {
                    let (x, y) = self.center(b);
                    x < right as f64 && y < top as f64
                })
            {
                let rect = [5, 5, right - 1, top - 1];
                if let (Some(a), Some(b)) = (glyph(img, rect, 145, 1), glyph(img, rect, 145, 3)) {
                    checks.push(Check::Han(rect));
                    views.extend([a, b])
                }
            }
            return;
        }
        if self.scale != 1
            || top.abs_diff(self.pitch) > 2
            || self
                .ys
                .iter()
                .enumerate()
                .any(|(i, &v)| v.abs_diff((i + 1) * self.pitch) > 2)
        {
            return;
        }
        let mut slots = vec![None; self.ys.len()];
        let mut peers = 0;
        for (i, (b, s, p)) in labels.iter().enumerate() {
            let (x, y) = self.center(b);
            if x >= right as f64 {
                continue;
            }
            let r = self.ys.partition_point(|&v| (v as f64) < y);
            if r >= slots.len() || slots[r].replace(i).is_some() {
                return;
            }
            if short_han(s) && s.chars().count() == 2 && *p >= 0.95 {
                peers += 1
            }
        }
        if peers < 4 {
            return;
        }
        // Fill colors can replace a gridline at the transition.
        let boundary = |y: usize| {
            let lum = |x: usize, j: usize| super::light(&img.data[3 * (j * img.width + x)..]);
            super::single::edge(img, 2, right - 2, y)
                || (2..right - 2)
                    .filter(|&x| (lum(x, y - 1) - lum(x, y + 1)).abs() >= 36)
                    .count()
                    * 2
                    >= right - 4
        };
        for (r, id) in slots.into_iter().enumerate().skip(1) {
            if checks.len() >= MAX_CHECKS {
                break;
            }
            if !boundary(self.ys[r - 1]) || !boundary(self.ys[r]) {
                continue;
            }
            if let Some(i) = id {
                let s = &labels[i].1;
                if s.chars().count() != 1 || !s.chars().all(|c| ('一'..='鿿').contains(&c)) {
                    continue;
                }
            }
            let rect = [2, self.ys[r - 1] + 1, right - 2, self.ys[r]];
            // Normalize a solid yellow highlight, keeping the original untouched.
            let mut cell = img.crop(rect[0], rect[1], rect[2], rect[3]);
            for p in cell.data.chunks_exact_mut(3) {
                if p[0] > 180 && p[1] > 180 && p[2] < 100 {
                    p.fill(255)
                }
            }
            let area = [0, 0, cell.width, cell.height];
            if let (Some(a), Some(b)) = (glyph(&cell, area, 145, 1), glyph(&cell, area, 145, 3)) {
                checks.push(Check::Leading(id, rect));
                views.extend([a, b])
            }
        }
    }
}
