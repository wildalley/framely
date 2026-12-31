//! A bounded second pass for uncertain labels on light spreadsheet cells.
use super::{light, Grid, Point, RgbImage, Rule};
use crate::ocr::TEXT_SCORE_THRESH;

const MAX_RETRIES: usize = 12;
type Reading = (String, f32);

fn bounds(lines: &[Rule], lo: f64, hi: f64, limit: usize) -> (usize, usize) {
    let mid = (lo + hi) * 0.5;
    let split = lines.partition_point(|l| (l.at as f64) < mid);
    let mut a = lo.floor() as usize;
    let mut b = (hi.ceil() as usize).min(limit);
    if split > 0 && lines[split - 1].at <= a + 10 {
        a = a.max(lines[split - 1].at + 1);
    }
    if split < lines.len() && lines[split].at + 10 >= b {
        b = b.min(lines[split].at);
    }
    (a, b)
}

// Remove pale background marks in a copy only. Keep a second, less
// aggressive view to check punctuation and faint decimal points.
fn views(img: &RgbImage, b: &[Point; 4], grid: &Grid, uncertain: bool) -> Option<[RgbImage; 2]> {
    if (b[0].y - b[1].y).abs() > 4. || (b[0].x - b[3].x).abs() > 3. {
        return None;
    }
    let (x, r) = bounds(&grid.xs, b[0].x, b[2].x, img.width);
    let (mut y, mut d) = bounds(&grid.ys, b[0].y, b[2].y, img.height);
    if !(10..=320).contains(&r.saturating_sub(x)) || !(10..=64).contains(&d.saturating_sub(y)) {
        return None;
    }
    let lum = |i: usize, j: usize| light(&img.data[(j * img.width + i) * 3..]);
    // Detection boxes next to a filled header can contain a band of
    // solid ink. Exclude it only at the outer edge, never inside the text.
    let solid = |j| (x..r).filter(|&i| lum(i, j) < 140).count() * 5 >= (r - x) * 4;
    let margin = (d - y) / 4;
    let clipped_header = solid(y);
    if let Some(last) = (y..y + margin).rfind(|&j| solid(j)) {
        y = last + 1;
    }
    if let Some(first) = (d - margin..d).find(|&j| solid(j)) {
        d = first;
    }
    let (mut left, mut top, mut right, mut bottom) = (r, d, x, y);
    let (mut white, mut pale, mut dark) = (0, 0, 0);
    for j in y..d {
        for i in x..r {
            match lum(i, j) {
                245.. => white += 1,
                175..=235 => pale += 1,
                0..=135 => {
                    dark += 1;
                    left = left.min(i);
                    right = right.max(i + 1);
                    top = top.min(j);
                    bottom = bottom.max(j + 1);
                }
                _ => {}
            }
        }
    }
    // Exclude vertical selection outlines at the crop boundary.
    let solid_col = |i| (y..d).filter(|&j| lum(i, j) < 140).count() * 5 >= (d - y) * 4;
    while left < right && left < x + 2 && solid_col(left) {
        left += 1;
    }
    while right > left && right + 2 > r && solid_col(right - 1) {
        right -= 1;
    }
    let area = (r - x) * (d - y);
    if white * 3 < area || dark < 10 || (!uncertain && !clipped_header && pale * 10 < area) {
        return None;
    }
    if bottom - top < 6 || right - left < 4 {
        return None;
    }
    let make = |cut: i16, pad: usize| {
        let width = right - left + 2 * pad;
        let height = bottom - top + 2 * pad;
        let mut data = vec![255; width * height * 3];
        for j in top..bottom {
            for i in left..right {
                let k = ((j - top + pad) * width + i - left + pad) * 3;
                let v = lum(i, j) as i32;
                data[k..k + 3].fill((v * 255 / cut as i32).min(255) as u8);
            }
        }
        RgbImage {
            width,
            height,
            data,
        }
    };
    Some([make(185, 2), make(210, 2)])
}

fn accept(old: &Reading, a: &Reading, b: &Reading) -> bool {
    if a.0.is_empty() || a.0 != b.0 || a.0 == old.0 || a.1.min(b.1) < 0.9 {
        return false;
    }
    let best = a.1.max(b.1);
    if old.1 < TEXT_SCORE_THRESH {
        return best >= 0.96;
    }
    let numeric = |s: &str| s.chars().any(|c| c.is_numeric());
    if numeric(&old.0) || numeric(&a.0) {
        // Never replace an emitted number with a different value, sign,
        // currency or decimal scale. Dropped boxes are handled above.
        return false;
    }
    best > old.1 + 0.01 || (a.1.min(b.1) > 0.999 && best > old.1 + 0.005)
}

// A short low-score integer can acquire a spurious trailing dot from
// the bottom rule. Never change the digits or remove a visible dot.
fn dotted(
    img: &RgbImage,
    boxes: &[[Point; 4]],
    results: &[Reading],
    i: usize,
) -> Option<[RgbImage; 2]> {
    let digits = results[i].0.strip_suffix('.')?;
    if results[i].1 >= 0.90
        || !(1..=3).contains(&digits.len())
        || !digits.bytes().all(|c| c.is_ascii_digit())
    {
        return None;
    }
    let b = boxes[i];
    let cx = (b[0].x + b[2].x) * 0.5;
    if boxes
        .iter()
        .zip(results)
        .filter(|(other, (s, p))| {
            *p >= 0.95
                && !s.is_empty()
                && s.bytes().all(|c| c.is_ascii_digit())
                && ((other[0].x + other[2].x) * 0.5 - cx).abs() < 4.
        })
        .take(3)
        .count()
        < 3
    {
        return None;
    }
    let rect = [
        b[0].x as usize,
        b[0].y as usize,
        (b[2].x.ceil() as usize).min(img.width),
        (b[2].y.ceil() as usize).min(img.height),
    ];
    let [x, y, r, d] = rect;
    if !(6..=64).contains(&r.saturating_sub(x)) || !(10..=48).contains(&d.saturating_sub(y)) {
        return None;
    }
    // Reject a detached mark to the right of the main glyph.
    let mut ink = false;
    let mut gap = false;
    for col in x..r {
        if (y..d).any(|j| light(&img.data[3 * (j * img.width + col)..]) < 160) {
            if gap {
                return None;
            }
            ink = true
        } else if ink {
            gap = true
        }
    }
    Some([
        super::compact::glyph(img, rect, 145, 1)?,
        super::compact::glyph(img, rect, 165, 3)?,
    ])
}

impl Grid {
    pub(crate) fn retry(
        &self,
        img: &RgbImage,
        boxes: &[[Point; 4]],
        results: &mut [Reading],
        recognize: impl FnOnce(&[RgbImage]) -> Result<Vec<Reading>, String>,
    ) -> Result<(), String> {
        let mut candidates: Vec<_> = (0..results.len())
            .filter(|&i| {
                let (text, score) = &results[i];
                (*score < 0.90 && text.ends_with('.'))
                    || *score < TEXT_SCORE_THRESH
                    || (*score < 0.995 && !text.chars().any(|c| c.is_numeric()))
            })
            .collect();
        candidates.sort_by(|&a, &b| results[a].1.total_cmp(&results[b].1));
        let mut ids = Vec::new();
        let mut crops = Vec::new();
        for i in candidates {
            let dot = results[i].1 >= TEXT_SCORE_THRESH
                && results[i].0.ends_with('.')
                && results[i].0.as_bytes()[0].is_ascii_digit();
            let pair = if dot {
                dotted(img, boxes, results, i)
            } else {
                views(img, &boxes[i], self, results[i].1 < 0.94)
            };
            if let Some(pair) = pair {
                ids.push((i, dot));
                crops.extend(pair);
                if ids.len() == MAX_RETRIES {
                    break;
                }
            }
        }
        if ids.is_empty() {
            return Ok(());
        }
        let readings = recognize(&crops)?;
        for ((i, dot), pair) in ids.into_iter().zip(readings.chunks_exact(2)) {
            let (a, b) = (&pair[0], &pair[1]);
            if dot {
                if a.0 == b.0
                    && a.1.min(b.1) >= 0.97
                    && results[i].0.strip_suffix('.') == Some(a.0.as_str())
                {
                    results[i] = a.clone()
                }
            } else if accept(&results[i], a, b) {
                results[i] = if a.1 > b.1 { a.clone() } else { b.clone() };
            }
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn preserve_visible_dot_and_decimal() {
        let mut img = RgbImage {
            width: 22,
            height: 80,
            data: vec![245; 22 * 80 * 3],
        };
        for y in 4..16 {
            for x in 5..11 {
                let k = 3 * (22 * y + x);
                img.data[k..k + 3].fill(10)
            }
        }
        let pt = |x, y| Point { x, y };
        let boxes: Vec<_> = (0..4)
            .map(|r| {
                let y = r as f64 * 20.;
                [pt(1., y), pt(21., y), pt(21., y + 19.), pt(1., y + 19.)]
            })
            .collect();
        let mut a = vec![reading("1", 0.99); 4];
        a[0] = reading("1.", 0.82);
        assert!(dotted(&img, &boxes, &a, 0).is_some());
        let k = 3 * (22 * 15 + 15);
        img.data[k..k + 3].fill(0);
        assert!(dotted(&img, &boxes, &a, 0).is_none());
        a[0] = reading("1.0", 0.8);
        assert!(dotted(&img, &boxes, &a, 0).is_none());
    }
    fn reading(s: &str, p: f32) -> Reading {
        (s.into(), p)
    }

    #[test]
    fn recovery_requires_agreement_and_preserves_numbers() {
        let dropped = reading("S49*.9", 0.49);
        let good = reading("$49.99", 0.99);
        assert!(accept(&dropped, &good, &good));
        assert!(!accept(&dropped, &good, &reading("$4999", 0.99)));
        assert!(!accept(&dropped, &good, &reading("$49.99", 0.82)));
        for original in ["-$49.99", "$4999", "$49.990", "$49.89"] {
            assert!(!accept(&reading(original, 0.62), &good, &good));
        }
        let word = reading("示例", 0.99);
        assert!(accept(&reading("示例Y", 0.88), &word, &word));
        assert!(!accept(&reading("示例Y", 0.99), &word, &word));
    }

    #[test]
    fn retry_is_bounded_and_never_writes_to_the_original() {
        let mut img = RgbImage {
            width: 40,
            height: 24,
            data: vec![255; 40 * 24 * 3],
        };
        for y in 5..17 {
            img.data[(y * 40 + 4) * 3..(y * 40 + 14) * 3].fill(20);
            img.data[(y * 40 + 17) * 3..(y * 40 + 24) * 3].fill(220);
        }
        let original = img.data.clone();
        let grid = Grid {
            xs: vec![],
            ys: vec![],
        };
        let boxes = vec![
            [
                Point { x: 1., y: 1. },
                Point { x: 37., y: 1. },
                Point { x: 37., y: 23. },
                Point { x: 1., y: 23. }
            ];
            30
        ];
        let mut results = vec![reading("old", 0.66); 30];
        grid.retry(&img, &boxes, &mut results, |views| {
            assert_eq!(views.len(), 2 * MAX_RETRIES);
            assert!(views.iter().all(|v| v.width <= 14));
            Ok(vec![reading("new", 0.99); views.len()])
        })
        .unwrap();
        assert_eq!(img.data, original);
        assert_eq!(results.iter().filter(|r| r.0 == "new").count(), MAX_RETRIES);
        results.fill(reading("-1.30", 0.61));
        grid.retry(&img, &boxes, &mut results, |_| panic!("unnecessary retry"))
            .unwrap();
    }
}
