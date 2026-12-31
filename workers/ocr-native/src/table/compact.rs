use super::{light, Point, RgbImage};

pub(crate) struct Layout {
    xs: Vec<usize>,
    ys: Vec<usize>,
    pub scale: usize,
    pitch: usize,
}
type Label = ([Point; 4], String, f32);
const MAX_CHECKS: usize = 12;

// Tiny worksheet selections lose single digits at the detector's native
// resolution. Require repeated thin dividers on both axes before enlarging.
pub(crate) fn inspect(img: &RgbImage) -> Option<Layout> {
    if img.width < 48 || img.height < 40 || img.width.max(img.height) > 384 {
        return None;
    }
    let dividers = |length: usize, count: usize, step: usize, stride: usize| {
        (1..count - 1)
            .filter(|&i| {
                (0..length)
                    .filter(|&j| {
                        let k = i * stride + j * step;
                        light(&img.data[k - stride..]).min(light(&img.data[k + stride..]))
                            - light(&img.data[k..])
                            >= 8
                    })
                    .count()
                    * 2
                    >= length
            })
            .collect::<Vec<_>>()
    };
    let ys = dividers(img.width, img.height, 3, img.width * 3);
    if ys.len() < 5 {
        return None;
    }
    let mut gaps: Vec<_> = ys.windows(2).map(|w| w[1] - w[0]).collect();
    gaps.sort_unstable();
    let pitch = gaps[gaps.len() / 2];
    if !(7..=26).contains(&pitch) {
        return None;
    }
    let regular = gaps.iter().filter(|&&d| d.abs_diff(pitch) <= 1).count();
    let xs = dividers(img.height, img.width, img.width * 3, 3);
    // One faint horizontal rule can disappear at small scales. Require
    // a double-height gap and regular columns, without inventing a rule.
    if regular < 4
        && !(regular == 3
            && pitch < 15
            && gaps.len() == 4
            && gaps[3].abs_diff(2 * pitch) <= 1
            && xs.len() >= 4
            && xs
                .windows(2)
                .all(|w| (w[1] - w[0]).abs_diff(xs[1] - xs[0]) <= 1 && w[1] - w[0] >= 16))
    {
        return None;
    }
    // A partial grid may still support a suffix check. Never enlarge it.
    if xs.len() < 3 && pitch < 15 {
        return None;
    }
    let scale = match pitch {
        7..=9 => 3,
        10..=14 => 2,
        // Narrow three-column selections can lose entire rows of small
        // labels. Require a regular lattice extending to the crop edges.
        15..=19
            if xs.len() == 2
                && regular == gaps.len()
                && ys[0].abs_diff(pitch) <= 2
                && img.height - ys[ys.len() - 1] <= pitch + 2
                && xs[0] >= 32
                && (xs[1] - xs[0]).abs_diff(xs[0]) <= 2
                && (img.width - xs[1]).abs_diff(xs[0]) <= 2 =>
        {
            2
        }
        _ => 1,
    };
    Some(Layout {
        xs,
        ys,
        scale,
        pitch,
    })
}

// Tight crops of the unscaled source retain strokes lost during detection.
// Reject colored marks crossing a cell, blank cells, and isolated noise.
pub(super) fn glyph(img: &RgbImage, rect: [usize; 4], cut: i16, pad: usize) -> Option<RgbImage> {
    let [x, y, r, d] = rect;
    if r <= x || d <= y || r - x > 200 || d - y > 100 {
        return None;
    }
    let (mut l, mut t, mut right, mut bottom) = (r, d, x, y);
    let pixel = |i: usize, j: usize| &img.data[3 * (j * img.width + i)..];
    let mut ink = 0;
    for j in y..d {
        for i in x..r {
            let p = pixel(i, j);
            if p[0].abs_diff(p[1]) > 120 || p[1].abs_diff(p[2]) > 120 {
                return None;
            }
            if light(p) < cut {
                l = l.min(i);
                right = right.max(i + 1);
                t = t.min(j);
                bottom = bottom.max(j + 1);
                ink += 1;
            }
        }
    }
    if ink < 6
        || ink * 4 >= (d - y) * (r - x) * 3
        || bottom - t < 4
        || right - l < 2
        || right - l > 5 * (bottom - t)
    {
        return None;
    }
    let width = right - l + pad * 2;
    let height = bottom - t + pad * 2;
    let mut data = vec![255; 3 * width * height];
    for j in t..bottom {
        for i in l..right {
            let k = 3 * ((j - t + pad) * width + i - l + pad);
            data[k..k + 3].fill(light(pixel(i, j)) as u8);
        }
    }
    Some(RgbImage {
        width,
        height,
        data,
    })
}

fn digits(s: &str) -> bool {
    !s.is_empty() && s.bytes().all(|c| c.is_ascii_digit())
}

pub(crate) mod faint;
mod leading;
mod missing;
mod round;
pub(crate) mod selected;
mod single;
pub(crate) mod tinted;

enum Check {
    Suffix(usize),
    Han([usize; 4]),
    Leading(Option<usize>, [usize; 4]),
    Round(usize, usize, u8),
    Letter(usize, bool),
    Code(usize),
    Number(Option<usize>, [usize; 4]),
}

// Never manufacture a code from a column majority. Both image readings
// must support it, and there must be corroboration in the same column.
fn letter_change(old: &str, new: &str, repeated: bool) -> bool {
    if new.len() != 1 || !new.as_bytes()[0].is_ascii_uppercase() {
        return false;
    }
    if old.eq_ignore_ascii_case(new) {
        return true;
    }
    repeated
        && matches!(
            (old, new),
            ("2", "Z") | ("5", "S") | ("8", "B") | ("0", "O") | ("1", "I")
        )
}

fn integer_change(old: &str, new: &str) -> bool {
    old.len() == new.len()
        && digits(new)
        && old.bytes().zip(new.bytes()).all(|(o, n)| {
            o == n
                || matches!(
                    (o, n),
                    (b'B', b'8') | (b'O', b'0') | (b'I', b'1') | (b'Z', b'2') | (b'S', b'5')
                )
        })
}

fn mixed_code(s: &str) -> bool {
    (2..=10).contains(&s.len())
        && s.bytes().all(|c| c.is_ascii_alphanumeric())
        && s.bytes().any(|c| c.is_ascii_alphabetic())
        && s.bytes().any(|c| c.is_ascii_digit())
}

// Read a case-ambiguous prefix alone only if separated by a clear
// background column. Never change any part of the numeric suffix.
fn isolate_prefix(img: &RgbImage, rect: [usize; 4]) -> Option<[usize; 4]> {
    let [x, y, r, d] = rect;
    let ink = |i: usize| (y..d).any(|j| light(&img.data[3 * (j * img.width + i)..]) < 130);
    let left = (x..r).find(|&i| ink(i))?;
    let gap = (left..r).find(|&i| !ink(i))?;
    if gap - left < 3 || !(gap + 1..r).any(ink) {
        return None;
    }
    Some([left, y, gap, d])
}

impl Layout {
    pub(crate) fn recheck(
        &self,
        img: &RgbImage,
        labels: &mut Vec<Label>,
        read: impl FnOnce(&[RgbImage]) -> Result<Vec<(String, f32)>, String>,
    ) -> Result<(), String> {
        if labels.len() < 4 || labels.len() > 512 {
            return Ok(());
        }
        let mut checks = Vec::new();
        let mut views = Vec::new();
        self.leading(img, labels, &mut checks, &mut views);
        if self.xs.len() >= 3 {
            self.letters(img, labels, &mut checks, &mut views);
            self.numbers(img, labels, &mut checks, &mut views);
            self.round_codes(img, labels, &mut checks, &mut views);
        }
        self.missing(img, labels, &mut checks, &mut views);
        let first_single = views.len();
        let repairs = self.single_columns(img, labels, &mut views);
        if views.is_empty() {
            return Ok(());
        }
        let scale = self.scale as f64;
        let original_len = labels.len();
        let readings = read(&views)?;
        for (check, pair) in checks.into_iter().zip(readings.chunks_exact(2)) {
            let (a, b) = (&pair[0], &pair[1]);
            if let Check::Round(i, pos, target) = check {
                if let Some(score) = round::confirmed(target, a, b) {
                    labels[i]
                        .1
                        .replace_range(pos..pos + 1, if target == b'O' { "O" } else { "0" });
                    labels[i].2 = labels[i].2.min(score);
                }
                continue;
            }
            if a.0 != b.0 {
                continue;
            }
            let score = a.1.min(b.1);
            match check {
                Check::Suffix(i) if score >= 0.97 && missing::completes(&labels[i].1, &a.0) => {
                    labels[i].1 = a.0.clone();
                    labels[i].2 = score;
                }
                Check::Han(_) if score < 0.97 || !missing::short_han(&a.0) => continue,
                Check::Number(_, _) if score < 0.97 || !digits(&a.0) => continue,
                Check::Code(i)
                    if score >= 0.90 && letter_change(&labels[i].1[..1], &a.0, false) =>
                {
                    labels[i].1.replace_range(..1, &a.0);
                    labels[i].2 = labels[i].2.min(score);
                }
                Check::Letter(i, repeated)
                    if score >= 0.90 && letter_change(&labels[i].1, &a.0, repeated) =>
                {
                    labels[i].1 = a.0.clone();
                    labels[i].2 = score;
                }
                Check::Number(Some(i), [x, _, r, _]) => {
                    let old = &labels[i].1;
                    if integer_change(old, &a.0)
                        && labels[..original_len].iter().any(|(b, s, p)| {
                            let other = self.center(b).0;
                            s == &a.0 && *p >= 0.8 && other > x as f64 && other < r as f64
                        })
                    {
                        labels[i].1 = a.0.clone();
                        labels[i].2 = score;
                    }
                }
                Check::Leading(_, _)
                    if score < 0.97 || !missing::short_han(&a.0) || a.0.chars().count() != 2 =>
                {
                    continue
                }
                Check::Leading(Some(i), _) => {
                    if a.0.starts_with(&labels[i].1) {
                        labels[i].1 = a.0.clone();
                        labels[i].2 = score
                    }
                }
                Check::Leading(None, [x, y, r, d])
                | Check::Han([x, y, r, d])
                | Check::Number(None, [x, y, r, d]) => {
                    let pt = |x, y| Point {
                        x: (x as f64) * scale,
                        y: (y as f64) * scale,
                    };
                    labels.push(([pt(x, y), pt(r, y), pt(r, d), pt(x, d)], a.0.clone(), score));
                }
                _ => {}
            }
        }
        single::apply(
            repairs,
            labels,
            readings.get(first_single..).unwrap_or_default(),
        );
        if labels.len() > original_len {
            labels.sort_by(|a, b| {
                a.0[0]
                    .y
                    .total_cmp(&b.0[0].y)
                    .then_with(|| a.0[0].x.total_cmp(&b.0[0].x))
            });
        }
        Ok(())
    }

    fn center(&self, b: &[Point; 4]) -> (f64, f64) {
        let scale = self.scale as f64;
        (
            (b[0].x + b[2].x) / (2. * scale),
            (b[0].y + b[2].y) / (2. * scale),
        )
    }

    fn letters(
        &self,
        img: &RgbImage,
        labels: &[Label],
        checks: &mut Vec<Check>,
        views: &mut Vec<RgbImage>,
    ) {
        let scale = self.scale as f64;
        // Only revisit weak, isolated codes in a column with repeated letters.
        for (i, (b, text, score)) in labels.iter().enumerate() {
            if checks.len() == MAX_CHECKS {
                break;
            }
            let code = *score < 0.97
                && mixed_code(text)
                && text.as_bytes()[0].is_ascii_lowercase()
                && digits(&text[1..]);
            if !code
                && (*score >= 0.80
                    || text.len() != 1
                    || !text.as_bytes()[0].is_ascii_alphanumeric())
            {
                continue;
            }
            let (cx, cy) = self.center(b);
            let mut letters = 0;
            let mut numeric = false;
            let mut repeated = false;
            for (other, s, p) in labels.iter() {
                let (ox, oy) = self.center(other);
                if (ox - cx).abs() > 6. {
                    continue;
                }
                if text == s && (oy - cy).abs() > self.pitch as f64 * 0.65 && *p < 0.8 {
                    repeated = true;
                }
                if *p < 0.85 {
                    continue;
                }
                if code {
                    if mixed_code(s) && !s.bytes().any(|c| c.is_ascii_lowercase()) {
                        letters += 1;
                    }
                } else {
                    if s.len() == 1 && s.as_bytes()[0].is_ascii_uppercase() {
                        letters += 1;
                    }
                    if digits(s) {
                        numeric = true;
                    }
                }
            }
            let required = if code { 3 } else { 2 };
            if letters < required || numeric {
                continue;
            }
            let half = self.pitch as f64 * 0.4;
            let rect = [
                (b[0].x / scale) as usize,
                (cy - half) as usize,
                ((b[2].x / scale).ceil() as usize).min(img.width),
                ((cy + half).ceil() as usize).min(img.height),
            ];
            let rect = if code {
                let Some(prefix) = isolate_prefix(img, rect) else {
                    continue;
                };
                prefix
            } else {
                rect
            };
            if let (Some(a), Some(mut b)) = (glyph(img, rect, 130, 1), glyph(img, rect, 170, 1)) {
                // A second contrast setting is distinct even when both
                // thresholds produce the same bounding rectangle.
                for pixel in &mut b.data {
                    *pixel = pixel.saturating_sub(15);
                    *pixel = ((*pixel as u16 * 255 / 215).min(255)) as u8;
                }
                checks.push(if code {
                    Check::Code(i)
                } else {
                    Check::Letter(i, repeated)
                });
                views.extend([a, b]);
            }
        }
    }

    fn numbers(
        &self,
        img: &RgbImage,
        labels: &[Label],
        checks: &mut Vec<Check>,
        views: &mut Vec<RgbImage>,
    ) {
        // Only revisit cells on complete, tiny rows in predominantly integer
        // columns. A genuine numeric result is never replaced.

        for xx in self.xs.windows(2) {
            let occupants: Vec<_> = labels
                .iter()
                .enumerate()
                .filter_map(|(i, (b, _, _))| {
                    let (x, y) = self.center(b);
                    (x > xx[0] as f64 && x < xx[1] as f64).then_some((i, y))
                })
                .collect();
            let integer_count = occupants
                .iter()
                .filter(|(i, _)| digits(&labels[*i].1))
                .count();
            // Repeated captions alternate with individual records on
            // some exports. Require identical, reliable captions.
            let repeated = integer_count >= 3
                && occupants.len() == integer_count * 2 + 1
                && occupants.windows(2).all(|pair| pair[0].1 < pair[1].1)
                && occupants.iter().enumerate().all(|(j, (i, _))| {
                    let (_, s, p) = &labels[*i];
                    if j > 0 && j % 2 == 0 {
                        digits(s)
                    } else {
                        *p >= 0.95 && missing::short_han(s) && s == &labels[occupants[0].0].1
                    }
                });
            if !repeated && (integer_count < 4 || integer_count * 4 < occupants.len() * 3) {
                continue;
            }
            for yy in self.ys.windows(2).skip(usize::from(!repeated)) {
                if checks.len() == MAX_CHECKS {
                    return;
                }
                if (yy[1] - yy[0]).abs_diff(self.pitch) > 1 {
                    continue;
                }
                let mut found = occupants
                    .iter()
                    .filter(|(_, y)| *y >= yy[0] as f64 && *y < yy[1] as f64);
                let existing = found.next().map(|a| a.0);
                if found.next().is_some() {
                    continue;
                }
                if let Some(i) = existing {
                    let (_, s, p) = &labels[i];
                    if self.scale == 1
                        || *p >= 0.94
                        || digits(s)
                        || !s.bytes().any(|c| c.is_ascii_digit())
                        || !s.bytes().all(|c| c.is_ascii_alphanumeric())
                    {
                        continue;
                    }
                }
                let rect = [xx[0] + 1, yy[0] + 1, xx[1], yy[1]];
                let inset = if repeated { self.pitch as f64 / 3. } else { 2. };
                // A missing interior rule may be a merged cell, so do not
                // create a second label over a neighboring detection.
                if existing.is_none()
                    && labels.iter().any(|(b, _, _)| {
                        let scale = self.scale as f64;
                        b[0].x / scale + 2. < xx[1] as f64
                            && b[2].x / scale - 2. > xx[0] as f64
                            && b[0].y / scale + inset < yy[1] as f64
                            && b[2].y / scale - inset > yy[0] as f64
                    })
                {
                    continue;
                }
                if self.scale == 1 && !yy.iter().all(|&y| single::edge(img, rect[0], rect[2], y)) {
                    continue;
                }
                let threshold = if self.scale > 1 { 230 } else { 145 };
                if let (Some(a), Some(b)) = (
                    glyph(img, rect, threshold, 1),
                    glyph(img, rect, threshold, 2),
                ) {
                    if self.scale == 1 && (a.width > a.height * 2 || a.height < 8) {
                        continue;
                    }
                    checks.push(Check::Number(existing, rect));
                    views.extend([a, b]);
                }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn enlarge_regular_three_column_crop() {
        let mut img = RgbImage {
            width: 180,
            height: 108,
            data: vec![255; 180 * 108 * 3],
        };
        for y in 0..108 {
            for x in 0..180 {
                if x % 60 == 0 || y % 18 == 0 {
                    let k = (180 * y + x) * 3;
                    img.data[k..k + 3].fill(190);
                }
            }
        }
        assert_eq!(inspect(&img).unwrap().scale, 2);
        for y in 0..108 {
            let k = (180 * y + 60) * 3;
            img.data[k..k + 3].fill(255);
        }
        assert_eq!(inspect(&img).unwrap().scale, 1);
    }

    #[test]
    fn small_sheet_with_one_faint_row_rule() {
        let mut img = RgbImage {
            width: 150,
            height: 85,
            data: vec![255; 150 * 85 * 3],
        };
        for y in 0..85 {
            for x in 0..150 {
                if [12, 24, 48, 60, 72].contains(&y) || [30, 60, 90, 120].contains(&x) {
                    let k = 3 * (150 * y + x);
                    img.data[k..k + 3].fill(190);
                }
            }
        }
        let layout = inspect(&img).unwrap();
        assert_eq!(layout.scale, 2);
        assert!(!layout.ys.contains(&36));
        for y in 0..85 {
            let k = 3 * (150 * y + 60);
            img.data[k..k + 3].fill(255);
        }
        assert!(inspect(&img).is_none());
    }

    #[test]
    fn no_guessing_from_column_format() {
        assert!(letter_change("2", "Z", true));
        assert!(!letter_change("2", "Z", false));
        assert!(!letter_change("7", "Z", true));
        assert!(integer_change("7B", "78"));
        for (a, b) in [
            ("7B", "88"),
            ("017", "17"),
            ("0.5", "05"),
            ("-1", "1"),
            ("7A", "78"),
        ] {
            assert!(!integer_change(a, b));
        }
    }
    #[test]
    fn recover_only_confirmed_suffix_or_short_han() {
        let layout = Layout {
            xs: vec![1, 41, 81],
            ys: vec![1, 17, 33, 49, 65, 81],
            pitch: 16,
            scale: 1,
        };
        let mut img = RgbImage {
            width: 84,
            height: 84,
            data: vec![255; 84 * 84 * 3],
        };
        for y in 36..46 {
            for x in [10, 50] {
                img.data[(y * 84 + x) * 3..(y * 84 + x + 12) * 3].fill(0);
            }
        }
        let mut labels = Vec::new();
        for (r, s) in ["0012", "0014", "000", "0017", "0020"].iter().enumerate() {
            let y = (9 + r * 16) as f64;
            let point = |x| Point { x, y };
            labels.push((
                [point(45.), point(75.), point(75.), point(45.)],
                s.to_string(),
                if r == 2 { 0.8 } else { 0.99 },
            ));
            if r != 2 {
                labels.push(([point(20.); 4], "中文".to_string(), 0.99));
            }
        }
        let run = |labels: &mut Vec<Label>, a: &str, b: &str, c: &str, d: &str| {
            layout
                .recheck(&img, labels, |views| {
                    assert_eq!(views.len(), 4);
                    Ok([a, b, c, d].map(|s| (s.to_string(), 0.99)).to_vec())
                })
                .unwrap()
        };
        run(&mut labels, "0003", "0008", "甲乙", "甲丙");
        run(&mut labels, "0015", "0015", "甲2", "甲2");
        assert_eq!(labels[4].1, "000");
        assert_eq!(labels.len(), 9);
        let mut varied = labels.clone();
        varied[0].1 = "123".into();
        layout
            .recheck(&img, &mut varied, |views| {
                assert_eq!(views.len(), 2);
                Ok(vec![("".into(), 0.); 2])
            })
            .unwrap();
        assert_eq!(varied[4].1, "000");
        run(&mut labels, "0003", "0003", "甲乙", "甲乙");
        assert_eq!(labels.len(), 10);
        for s in ["0003", "甲乙"] {
            assert!(labels.iter().any(|l| l.1 == s));
        }
    }

    #[test]
    fn empty_and_annotated_cells_are_not_labels() {
        let mut img = RgbImage {
            width: 64,
            height: 32,
            data: vec![255; 64 * 32 * 3],
        };
        let rect = [4, 4, 32, 16];
        assert!(glyph(&img, rect, 230, 1).is_none());
        for y in 6..13 {
            img.data[(y * 64 + 10) * 3..(y * 64 + 13) * 3].fill(0);
        }
        assert!(glyph(&img, rect, 230, 1).is_some());
        img.data[(8 * 64 + 7) * 3..(8 * 64 + 7) * 3 + 3].copy_from_slice(&[255, 0, 0]);
        assert!(glyph(&img, rect, 230, 1).is_none());
    }
    #[test]
    fn require_two_readings_and_protect_numeric_column() {
        let layout = Layout {
            xs: vec![2, 34, 66],
            ys: vec![2, 10, 18, 26, 34, 42, 50],
            pitch: 8,
            scale: 3,
        };
        let mut img = RgbImage {
            width: 68,
            height: 52,
            data: vec![255; 68 * 52 * 3],
        };
        for row in 0..6 {
            for y in 4 + row * 8..9 + row * 8 {
                img.data[(y * 68 + 12) * 3..(y * 68 + 16) * 3].fill(60);
            }
        }
        let mut labels = Vec::new();
        for (r, s) in ["类别", "2", "8", "018", "23"].iter().enumerate() {
            labels.push((
                [Point {
                    x: 40.,
                    y: (6 + 8 * r) as f64 * 3.,
                }; 4],
                s.to_string(),
                0.99,
            ));
        }
        layout
            .recheck(&img, &mut labels, |batch| {
                assert_eq!(batch.len(), 2);
                Ok(vec![("4".into(), 0.99), ("7".into(), 0.99)])
            })
            .unwrap();
        assert_eq!(labels.len(), 5);
        layout
            .recheck(&img, &mut labels, |_| Ok(vec![("4".into(), 0.99); 2]))
            .unwrap();
        assert_eq!(labels[5].1, "4");
        assert_eq!(labels[3].1, "018");
    }

    #[test]
    fn repeated_captions_need_ink_and_matching_labels() {
        let grid = Layout {
            xs: vec![2, 42, 82],
            ys: (1..=8).map(|n| n * 18).collect(),
            pitch: 18,
            scale: 1,
        };
        let mut img = RgbImage {
            width: 84,
            height: 146,
            data: vec![255; 84 * 146 * 3],
        };
        for y in &grid.ys {
            img.data[y * 84 * 3..(y + 1) * 84 * 3].fill(0)
        }
        let mut labels: Vec<Label> = ["序号", "序号", "2", "序号", "3", "序号", "4"]
            .iter()
            .zip([9, 45, 63, 81, 99, 117, 135])
            .map(|(s, y)| {
                (
                    [Point {
                        x: 21.,
                        y: y as f64,
                    }; 4],
                    s.to_string(),
                    0.99,
                )
            })
            .collect();
        let count = |img: &RgbImage, labels: &[Label]| {
            let mut views = vec![];
            grid.numbers(img, labels, &mut vec![], &mut views);
            views.len()
        };
        assert_eq!(count(&img, &labels), 0);
        for y in 21..33 {
            img.data[(y * 84 + 18) * 3..(y * 84 + 21) * 3].fill(10)
        }
        assert_eq!(count(&img, &labels), 2);
        labels[1].1 = "总分".into();
        assert_eq!(count(&img, &labels), 0);
    }
}
