//! Resolve O/0 only where the sheet itself supplies a contrasting glyph.
//! Width by itself cannot identify a digit across different fonts.
use super::{light, mixed_code, Check, Label, Layout, RgbImage, MAX_CHECKS};

struct Sample {
    index: usize,
    pos: usize,
    col: usize,
    rect: [usize; 4],
}

impl Sample {
    fn width(&self) -> usize {
        self.rect[2] - self.rect[0]
    }
    fn height(&self) -> usize {
        self.rect[3] - self.rect[1]
    }
    fn wide(&self) -> bool {
        self.width() * 8 >= self.height() * 7
    }
    fn narrow(&self) -> bool {
        self.width() * 4 <= self.height() * 3
    }
}

// Project dark pixels onto columns. Refuse touching or fragmented glyphs:
// positions must correspond one-to-one with the recognized ASCII bytes.
fn segments(img: &RgbImage, [x, y, r, d]: [usize; 4], threshold: i16) -> Vec<[usize; 4]> {
    let mut rects = Vec::new();
    let mut start = None;
    let (mut top, mut bottom) = (d, y);
    for i in x..=r {
        let mut ink = false;
        if i < r {
            for j in y..d {
                if light(&img.data[(j * img.width + i) * 3..]) < threshold {
                    ink = true;
                    top = top.min(j);
                    bottom = bottom.max(j + 1);
                }
            }
        }
        if ink {
            start.get_or_insert(i);
        } else if let Some(left) = start.take() {
            rects.push([left, top, i, bottom]);
            top = d;
            bottom = y;
        }
    }
    rects
}

fn crop(img: &RgbImage, [x, y, r, d]: [usize; 4], pad: usize) -> RgbImage {
    // Tight and loose margins change the model's context without
    // stretching the oval or changing the source aspect ratio.
    let side = if pad == 0 { 1 } else { 4 };
    let width = r - x + 2 * side;
    let height = d - y + 2 * pad;
    let mut data = vec![255; 3 * width * height];
    for j in y..d {
        for i in x..r {
            let k = 3 * ((j - y + pad) * width + i - x + side);
            data[k..k + 3].fill(light(&img.data[(j * img.width + i) * 3..]) as u8);
        }
    }
    RgbImage {
        width,
        height,
        data,
    }
}

impl Layout {
    pub(super) fn round_codes(
        &self,
        img: &RgbImage,
        labels: &[Label],
        checks: &mut Vec<Check>,
        views: &mut Vec<RgbImage>,
    ) {
        if checks.len() >= MAX_CHECKS {
            return;
        }
        let scale = self.scale as f64;
        let mut codes = vec![0; self.xs.len() + 1];
        let mut samples = Vec::new();
        for (index, (b, text, score)) in labels.iter().enumerate() {
            if !(2..=10).contains(&text.len())
                || !text
                    .bytes()
                    .all(|c| c.is_ascii_uppercase() || c.is_ascii_digit())
            {
                continue;
            }
            let (cx, cy) = self.center(b);
            let col = self.xs.partition_point(|&x| (x as f64) < cx);
            if col == 0 || col == self.xs.len() {
                continue;
            }
            // A mistaken O in a numeric column must not qualify that
            // column as containing identifiers.
            if mixed_code(text)
                && *score >= 0.85
                && text.bytes().any(|c| c.is_ascii_uppercase() && c != b'O')
            {
                codes[col] += 1;
            }
            if !text.contains(['O', '0']) {
                continue;
            }
            let half = self.pitch as f64 * 0.4;
            let rect = [
                ((b[0].x / scale) as usize).max(self.xs[col - 1] + 1),
                (cy - half) as usize,
                ((b[2].x / scale).ceil() as usize).min(self.xs[col]),
                ((cy + half).ceil() as usize).min(img.height),
            ];
            // Antialiasing may bridge a one-pixel gutter or break a thin
            // stroke. Keep the first full, unambiguous segmentation.
            let Some(parts) = [155, 125, 95, 185]
                .into_iter()
                .map(|threshold| segments(img, rect, threshold))
                .find(|parts| parts.len() == text.len() && parts.iter().all(|p| p[3] - p[1] >= 4))
            else {
                continue;
            };
            for (pos, rect) in parts.into_iter().enumerate() {
                if matches!(text.as_bytes()[pos], b'0' | b'O')
                    && (7..=24).contains(&(rect[3] - rect[1]))
                {
                    samples.push(Sample {
                        index,
                        pos,
                        col,
                        rect,
                    });
                }
            }
        }
        for s in &samples {
            if checks.len() == MAX_CHECKS {
                break;
            }
            if codes[s.col] < 2 || (!s.wide() && !s.narrow()) {
                continue;
            }
            let old = labels[s.index].1.as_bytes()[s.pos];
            let target = if s.wide() { b'O' } else { b'0' };
            if old == target {
                continue;
            }
            // Never schedule two edits of the same label in one batch.
            if checks.iter().any(|c| match c {
                Check::Code(i)
                | Check::Letter(i, _)
                | Check::Round(i, _, _)
                | Check::Number(Some(i), _) => *i == s.index,
                _ => false,
            }) {
                continue;
            }
            let peer = samples.iter().any(|p| {
                if p.index == s.index
                    || p.col != s.col
                    || p.height() != s.height()
                    || p.width().abs_diff(s.width()) < 2
                {
                    return false;
                }
                let (_, text, score) = &labels[p.index];
                *score >= 0.90
                    && text.as_bytes()[p.pos] == old
                    && if target == b'O' { p.narrow() } else { p.wide() }
            });
            if !peer {
                continue;
            }
            checks.push(Check::Round(s.index, s.pos, target));
            views.extend([crop(img, s.rect, 0), crop(img, s.rect, 1)]);
        }
    }
}

pub(super) fn confirmed(target: u8, a: &(String, f32), b: &(String, f32)) -> Option<f32> {
    if target == b'0' {
        let score = a.1.min(b.1);
        return (a.0 == "0" && b.0 == "0" && score >= 0.98).then_some(score);
    }
    let mut support = 0.0_f32;
    for (text, score) in [a, b] {
        if text.eq_ignore_ascii_case("O") {
            support = support.max(*score);
        } else if text != "0" || *score >= 0.85 {
            return None;
        }
    }
    (support >= 0.5).then_some(support)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::ocr::Point;

    fn fixture(wide: usize) -> (Layout, RgbImage, Vec<Label>) {
        let grid = Layout {
            xs: vec![4, 64, 120],
            ys: vec![4, 24, 44, 64, 84],
            scale: 1,
            pitch: 20,
        };
        let mut img = RgbImage {
            width: 124,
            height: 88,
            data: vec![255; 124 * 88 * 3],
        };
        let mut labels = Vec::new();
        for (r, text) in ["01", "01", "A1", "B2"].into_iter().enumerate() {
            let top = 9 + r * 20;
            let w = if r == 0 { wide } else { 6 };
            for y in top..top + 10 {
                for x in 10..10 + w {
                    if x == 10 || x == 9 + w || y == top || y == top + 9 {
                        let i = 3 * (y * 124 + x);
                        img.data[i..i + 3].fill(30);
                    }
                }
                let k = 3 * (y * 124 + 24);
                img.data[k..k + 6].fill(30);
            }
            let point = |x, y| Point { x, y: y as f64 };
            labels.push((
                [
                    point(8., top),
                    point(30., top),
                    point(30., top + 10),
                    point(8., top + 10),
                ],
                text.to_owned(),
                0.99,
            ));
        }
        (grid, img, labels)
    }

    #[test]
    fn only_the_outlier_changes() {
        let (grid, img, mut labels) = fixture(10);
        grid.recheck(&img, &mut labels, |batch| {
            assert_eq!(batch.len(), 2);
            Ok(vec![("O".into(), 0.83), ("0".into(), 0.62)])
        })
        .unwrap();
        assert_eq!(labels[0].1, "O1");
        assert_eq!(labels[1].1, "01");
        let (grid, img, mut labels) = fixture(10);
        for entry in &mut labels[..2] {
            entry.1 = "O1".to_owned();
        }
        grid.recheck(&img, &mut labels, |_| Ok(vec![("0".into(), 0.99); 2]))
            .unwrap();
        assert_eq!(labels[0].1, "O1");
        assert_eq!(labels[1].1, "01");
    }

    #[test]
    fn no_guessing_from_width_alone() {
        for w in [6, 8] {
            let (grid, img, mut labels) = fixture(w);
            grid.recheck(&img, &mut labels, |_| panic!("ambiguous widths"))
                .unwrap();
        }
        let (grid, img, mut labels) = fixture(10);
        labels[2].1 = "001".into();
        labels[3].1 = "002".into();
        grid.recheck(&img, &mut labels, |_| panic!("numeric column"))
            .unwrap();
        assert_eq!(labels[0].1, "01");
    }

    #[test]
    fn strong_conflict_vetoes_replacement() {
        let zero = ("0".into(), 0.99);
        let letter = ("O".into(), 0.86);
        assert!(confirmed(b'O', &zero, &letter).is_none());
        assert!(confirmed(b'0', &zero, &letter).is_none());
        assert!(confirmed(b'O', &zero, &zero).is_none());
    }
}
