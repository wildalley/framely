//! Check cells clipped by the selection edge or a red diagonal annotation.
use super::{compact::glyph, Grid, Point, RgbImage};
type Reading = (String, f32);

fn pair(s: &str) -> bool {
    s.chars().count() == 2 && s.chars().all(|c| ('一'..='鿿').contains(&c))
}

fn amount(s: &str) -> bool {
    let Some((a, b)) = s.split_once('.') else {
        return false;
    };
    (1..=3).contains(&a.len())
        && b.len() == 2
        && a.bytes().chain(b.bytes()).all(|c| c.is_ascii_digit())
}

fn prefix(new: &str, old: &str) -> bool {
    let Some(head) = new.strip_suffix(old).and_then(|v| v.strip_suffix(',')) else {
        return false;
    };
    amount(old)
        && old.len() == 6
        && (1..=3).contains(&head.len())
        && head.bytes().all(|c| c.is_ascii_digit())
}

fn red(p: &[u8]) -> bool {
    p[0] > 180 && p[0].saturating_sub(p[1].max(p[2])) > 100
}

// Only mask a saturated stripe that travels diagonally from edge to edge.
// A red amount, horizontal underline or highlighted cell must survive.
fn mask_stripe(cell: &mut RgbImage) -> bool {
    let mut centers = Vec::new();
    for row in cell.data.chunks_exact(cell.width * 3) {
        let Some(l) = row.chunks_exact(3).position(red) else {
            return false;
        };
        let Some(r) = row.chunks_exact(3).rposition(red) else {
            return false;
        };
        if r - l > cell.width / 5 || row[3 * l..3 * r + 3].chunks_exact(3).any(|p| !red(p)) {
            return false;
        }
        centers.push((l + r) / 2);
    }
    let start = centers[0] as f64;
    let delta = centers[centers.len() - 1] as f64 - start;
    if delta.abs() < cell.height as f64 * 0.4
        || centers.iter().enumerate().any(|(i, &x)| {
            (x as f64 - start - delta * i as f64 / (cell.height - 1) as f64).abs() > 3.
        })
    {
        return false;
    }
    for p in cell.data.chunks_exact_mut(3) {
        if red(p) {
            p.fill(255)
        }
    }
    true
}

// An arrow may erase the top half of a thousands digit. Three reads of
// the same surviving stroke are not independent evidence for the prefix.
// Require dark ink outside the existing box at both heights of the digits.
fn prefix_visible(cell: &RgbImage, split: usize) -> bool {
    if split < 4 || split >= cell.width {
        return false;
    }
    let ink = |x: usize, y: usize| super::light(&cell.data[3 * (y * cell.width + x)..]) < 145;
    let suffix = |y: usize| (split..cell.width).any(|x| ink(x, y));
    let Some(top) = (0..cell.height).find(|&y| suffix(y)) else {
        return false;
    };
    let bottom = (top..cell.height).rfind(|&y| suffix(y)).unwrap_or(top);
    let h = bottom - top + 1;
    if h < 8 {
        return false;
    }
    let support = |start: usize| {
        (start..start + h / 3)
            .filter(|&y| (0..split - 2).any(|x| ink(x, y)))
            .count()
            >= 2
    };
    support(top) && support(bottom + 1 - h / 3)
}

// Only reconsider a weak, entirely non-numeric reading. Codes containing
// digits, signs or punctuation retain their original text.
fn weak_integer(s: &str, score: f32) -> bool {
    score < 0.85
        && (2..=6).contains(&s.chars().count())
        && s.chars()
            .all(|c| c.is_ascii_alphabetic() || ('一'..='鿿').contains(&c))
}

impl Grid {
    // Edge columns often lack an outer border. Use the text box for the
    // horizontal crop, and actual row rules to exclude adjacent records.
    fn integer_rect(
        &self,
        img: &RgbImage,
        boxes: &[[Point; 4]],
        results: &[Reading],
        i: usize,
    ) -> Option<[usize; 4]> {
        let b = &boxes[i];
        let n = results[i].0.chars().count();
        let center = |b: &[Point; 4]| ((b[0].x + b[2].x) * 0.5, (b[0].y + b[2].y) * 0.5);
        let (x, y) = center(b);
        let col = self.xs.partition_point(|v| (v.at as f64) < x);
        let left = if col == 0 { 0 } else { self.xs[col - 1].at + 1 };
        let right = self.xs.get(col).map_or(img.width, |v| v.at);
        let band = |cy: f64| self.ys.partition_point(|h| (h.at as f64) < cy);
        let row = band(y);
        if row == 0 || row == self.ys.len() {
            return None;
        }
        let top = self.ys[row - 1].at + 1;
        let bottom = self.ys[row].at;
        let l = (b[0].x as usize).max(left);
        let r = (b[2].x.ceil() as usize).min(right);
        if !(10..=60).contains(&bottom.saturating_sub(top))
            || !(10..=160).contains(&r.saturating_sub(l))
            || l <= left
            || r >= right
        {
            return None;
        }
        let mut seen = vec![false; self.ys.len() + 1];
        seen[row] = true;
        let mut peers = 0;
        for (j, (bb, (text, p))) in boxes.iter().zip(results).enumerate() {
            let (cx, cy) = center(bb);
            if i == j || cx <= left as f64 || cx >= right as f64 {
                continue;
            }
            let k = band(cy);
            if k == 0 {
                continue;
            }
            if seen[k] || text.len() != n || !text.bytes().all(|c| c.is_ascii_digit()) {
                return None;
            }
            seen[k] = true;
            if *p >= 0.95 && (cx - x).abs() <= (bottom - top) as f64 * 0.5 {
                peers += 1;
            }
        }
        (peers >= 4).then_some([l, top, r, bottom])
    }
}

// The detector can miss a one-stroke prefix at the left edge. Require
// two full labels with this suffix and a separate stroke in the crop.
impl Grid {
    fn leading_rect(
        &self,
        img: &RgbImage,
        boxes: &[[Point; 4]],
        results: &[Reading],
        i: usize,
    ) -> Option<[usize; 4]> {
        let b = &boxes[i];
        let right = self.xs[0].at;
        if !(28..=120).contains(&right)
            || right.abs_diff(self.xs[1].at - right) > 3
            || b[2].x >= right as f64
        {
            return None;
        }
        let y = (b[0].y + b[2].y) * 0.5;
        let row = self.ys.partition_point(|v| (v.at as f64) < y);
        if row == 0 {
            return None;
        }
        let top = self.ys[row - 1].at;
        let bottom = self.ys.get(row).map_or(img.height - 1, |v| v.at);
        if !(14..=40).contains(&(bottom - top))
            || (bottom - top).abs_diff(self.ys[1].at - self.ys[0].at) > 2
        {
            return None;
        }
        let mut peers = 0;
        for (j, (bb, (s, p))) in boxes.iter().zip(results).enumerate() {
            if j == i || bb[0].x + bb[2].x >= 2. * right as f64 {
                continue;
            }
            let cy = (bb[0].y + bb[2].y) * 0.5;
            if cy > top as f64 && cy < bottom as f64 {
                return None;
            }
            if cy > self.ys[0].at as f64 && *p >= 0.90 && pair(s) && s.ends_with(&results[i].0) {
                peers += 1
            }
        }
        let end = (b[0].x as usize).min(right).saturating_sub(1);
        if peers < 2 || end < 8 {
            return None;
        }
        let visible = (top + 2..bottom - 1).any(|v| {
            (3..end)
                .filter(|&u| super::light(&img.data[3 * (img.width * v + u)..]) < 145)
                .count()
                >= 5
        });
        visible.then_some([3, top + 1, right - 2, bottom])
    }
}

enum Repair {
    Leading,
    Name,
    Amount,
    Integer,
}

impl Grid {
    pub(crate) fn edge_checks(
        &self,
        img: &RgbImage,
        boxes: &[[Point; 4]],
        results: &mut [Reading],
        read: impl FnOnce(&[RgbImage]) -> Result<Vec<Reading>, String>,
    ) -> Result<(), String> {
        if self.ys.len() < 5 || self.xs.len() < 3 || boxes.len() > 512 {
            return Ok(());
        }
        let end = self.ys[self.ys.len() - 1].at;
        let step = end - self.ys[self.ys.len() - 2].at;
        let mut views = vec![];
        let mut ids = vec![];
        for (i, (b, (s, score))) in boxes.iter().zip(results.iter()).enumerate() {
            if ids.len() >= 6 {
                break;
            }
            if s.chars().count() == 1 && s.chars().all(|c| ('一'..='鿿').contains(&c)) {
                if let Some(rect) = self.leading_rect(img, boxes, results, i) {
                    if let Some(crops) = (1..=3)
                        .map(|pad| glyph(img, rect, 145, pad))
                        .collect::<Option<Vec<_>>>()
                    {
                        views.extend(crops);
                        ids.push((i, Repair::Leading));
                        continue;
                    }
                }
            }
            if weak_integer(s, *score) {
                if let Some(rect) = self.integer_rect(img, boxes, results, i) {
                    if let Some(crops) = (1..=3)
                        .map(|pad| glyph(img, rect, 145, pad))
                        .collect::<Option<Vec<_>>>()
                    {
                        views.extend(crops);
                        ids.push((i, Repair::Integer));
                        continue;
                    }
                }
            }
            let x = (b[0].x + b[2].x) * 0.5;
            let y = (b[0].y + b[2].y) * 0.5;
            let Some(col) = self
                .xs
                .windows(2)
                .find(|v| x > v[0].at as f64 && x < v[1].at as f64)
            else {
                continue;
            };
            let (l, r) = (col[0].at + 2, col[1].at - 1);
            let numeric = amount(s) && s.len() == 6;
            let (t, d) = if numeric {
                let Some(row) = self
                    .ys
                    .windows(2)
                    .find(|v| y > v[0].at as f64 && y < v[1].at as f64)
                else {
                    continue;
                };
                (row[0].at + 2, row[1].at - 1)
            } else {
                if y <= end as f64
                    || (img.height - end).abs_diff(step) > 2
                    || s.chars().count() != 1
                    || !s.chars().all(|c| ('一'..='鿿').contains(&c))
                {
                    continue;
                }
                (end + 1, img.height - 1)
            };
            if !(24..=200).contains(&r.saturating_sub(l))
                || !(10..=60).contains(&d.saturating_sub(t))
            {
                continue;
            }
            let mut cell = img.crop(l, t, r, d);
            if numeric
                && (!mask_stripe(&mut cell)
                    || !prefix_visible(&cell, (b[0].x as usize).saturating_sub(l)))
            {
                continue;
            }
            let mut peers = 0;
            let mut other = false;
            for (j, (bb, (text, p))) in boxes.iter().zip(results.iter()).enumerate() {
                let cx = (bb[0].x + bb[2].x) * 0.5;
                let cy = (bb[0].y + bb[2].y) * 0.5;
                if i == j || cx <= l as f64 || cx >= r as f64 {
                    continue;
                }
                if cy >= t as f64 && cy <= d as f64 {
                    other = true;
                    break;
                }
                if *p >= 0.95
                    && (if numeric {
                        text.split_once(',')
                            .is_some_and(|(_, tail)| prefix(text, tail))
                    } else {
                        pair(text)
                    })
                {
                    peers += 1
                }
            }
            if peers < 3 || other {
                continue;
            }
            let rect = [0, 0, cell.width, cell.height];
            let Some(crops) = (1..=3)
                .map(|pad| glyph(&cell, rect, 145, pad))
                .collect::<Option<Vec<_>>>()
            else {
                continue;
            };
            views.extend(crops);
            ids.push((
                i,
                if numeric {
                    Repair::Amount
                } else {
                    Repair::Name
                },
            ))
        }
        if views.is_empty() {
            return Ok(());
        }
        for ((i, repair), group) in ids.into_iter().zip(read(&views)?.chunks_exact(3)) {
            let new = &group[0].0;
            if confirmed(&results[i].0, repair, group) {
                results[i] = (new.clone(), group.iter().map(|v| v.1).fold(1.0, f32::min))
            }
        }
        Ok(())
    }
}

fn confirmed(old: &str, repair: Repair, group: &[Reading]) -> bool {
    if group.len() != 3 {
        return false;
    }
    let new = &group[0].0;
    if !group.iter().all(|(s, p)| s == new && *p >= 0.97) {
        return false;
    }
    match repair {
        Repair::Leading => pair(new) && new.ends_with(old) && new.starts_with(['一', '二', '三']),
        Repair::Amount => prefix(new, old),
        Repair::Name => pair(new) && new.starts_with(old),
        Repair::Integer => {
            new.len() == old.chars().count() && new.bytes().all(|c| c.is_ascii_digit())
        }
    }
}

// A diagonal annotation may close a digit's open stroke. Require a
// through-going stripe, same-width integer peers, and a correction confined
// to the crossed digit. A repeated value alone is never evidence.
pub(crate) fn arrow_numbers(
    img: &RgbImage,
    boxes: &[[Point; 4]],
    results: &mut [Reading],
    read: impl FnOnce(&[RgbImage]) -> Result<Vec<Reading>, String>,
) -> Result<(), String> {
    if !(5..=512).contains(&boxes.len()) {
        return Ok(());
    }
    let mut pending = Vec::new();
    let mut views = Vec::new();
    for (i, (b, (s, p))) in boxes.iter().zip(results.iter()).enumerate() {
        if pending.len() >= 4 {
            break;
        }
        if *p >= 0.99 || !(2..=6).contains(&s.len()) || !s.bytes().all(|c| c.is_ascii_digit()) {
            continue;
        }
        let h = (b[2].y - b[0].y) as usize;
        let x = (b[0].x as usize).saturating_sub(3);
        let r = (b[2].x.ceil() as usize + 3).min(img.width);
        if !(14..=60).contains(&h) || !(18..=140).contains(&r.saturating_sub(x)) {
            continue;
        }
        let top = b[0].y as usize + h / 5;
        let bottom = (b[2].y as usize).min(img.height).saturating_sub(h / 5);
        if bottom <= top + 7 {
            continue;
        }
        let mut cell = img.crop(x, top, r, bottom);
        if !mask_stripe(&mut cell) {
            continue;
        }
        // Compressed edges can retain darker red pixels immediately
        // beside the verified stripe. Reject other saturated marks.
        for (j, row) in cell.data.chunks_exact_mut(cell.width * 3).enumerate() {
            let start = 3 * ((top + j) * img.width + x);
            let source = &img.data[start..start + row.len()];
            for (k, p) in row.chunks_exact_mut(3).enumerate() {
                if p[0].saturating_sub(p[1].max(p[2])) > 100
                    && source[3 * k.saturating_sub(1)..(3 * k + 6).min(source.len())]
                        .chunks_exact(3)
                        .any(red)
                {
                    p.fill(255);
                }
            }
        }
        let mut peers = 0;
        for (j, (bb, (text, score))) in boxes.iter().zip(results.iter()).enumerate() {
            if i == j || (b[2].x - bb[2].x).abs() > 6. {
                continue;
            }
            if (b[0].y - bb[0].y).abs() < 8. {
                peers = 0;
                break;
            }
            if *score >= 0.97 && text.len() == s.len() && text.bytes().all(|c| c.is_ascii_digit()) {
                peers += 1;
            }
        }
        if peers < 4 {
            continue;
        }
        let rect = [0, 0, cell.width, cell.height];
        let Some(crops) = (1..=3)
            .map(|pad| glyph(&cell, rect, 145, pad))
            .collect::<Option<Vec<_>>>()
        else {
            continue;
        };
        let mid = (top + bottom) / 2;
        let stripe = (x..r).find(|&u| red(&img.data[3 * (mid * img.width + u)..]));
        let Some(u) = stripe else {
            continue;
        };
        let pos = (u as f64 - b[0].x) / (b[2].x - b[0].x);
        if !(0.0..1.0).contains(&pos) {
            continue;
        }
        pending.push((i, (pos * s.len() as f64) as usize));
        views.extend(crops);
    }
    if !pending.is_empty() {
        for ((i, digit), group) in pending.into_iter().zip(read(&views)?.chunks_exact(3)) {
            if let Some(new) = arrow_reading(&results[i].0, digit, group) {
                results[i] = new;
            }
        }
    }
    Ok(())
}

fn arrow_reading(old: &str, digit: usize, group: &[Reading]) -> Option<Reading> {
    let (new, _) = group.first()?;
    if group.len() != 3
        || new.len() != old.len()
        || new == old
        || !new.bytes().all(|c| c.is_ascii_digit())
        || !group.iter().all(|(v, p)| v == new && *p >= 0.99)
        || old
            .bytes()
            .zip(new.bytes())
            .enumerate()
            .any(|(j, (a, b))| j != digit && a != b)
    {
        return None;
    }
    Some((new.clone(), group.iter().map(|v| v.1).fold(1., f32::min)))
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn integer_requires_unanimous_digits_and_consistent_peers() {
        assert!(weak_integer("三L三", 0.72));
        for s in ["A12", "-11", "1.0", "三+三"] {
            assert!(!weak_integer(s, 0.7));
        }
        assert!(!weak_integer("合计", 0.99));
        let mut group = vec![("363".to_string(), 0.99); 3];
        assert!(confirmed("三L三", Repair::Integer, &group));
        assert!(!confirmed("三三", Repair::Integer, &group));
        group[2].1 = 0.96;
        assert!(!confirmed("三L三", Repair::Integer, &group));
        group[2] = ("368".to_string(), 0.99);
        assert!(!confirmed("三L三", Repair::Integer, &group));

        let rule = |at| super::super::Rule {
            at,
            start: 0,
            end: 119,
        };
        let grid = Grid {
            xs: vec![rule(20), rule(40), rule(60)],
            ys: (1..=5).map(|i| rule(i * 20)).collect(),
        };
        let img = RgbImage {
            width: 120,
            height: 120,
            data: vec![255; 120 * 120 * 3],
        };
        let boxes: Vec<_> = (1..=5)
            .map(|i| {
                let y = (20 * i) as f64;
                let p = |x, y| Point { x, y };
                [p(74., y), p(105., y), p(105., y + 18.), p(74., y + 18.)]
            })
            .collect();
        let mut readings = vec![("321".to_string(), 0.99); 5];
        readings[1] = ("三L三".to_string(), 0.72);
        assert_eq!(
            grid.integer_rect(&img, &boxes, &readings, 1),
            Some([74, 41, 105, 60])
        );
        readings[3].0 = "A01".to_string();
        assert!(grid.integer_rect(&img, &boxes, &readings, 1).is_none());
    }
    #[test]
    fn leading_numeral_needs_same_suffix_and_clear_reads() {
        let mut reads = vec![("三组".to_string(), 0.99); 3];
        assert!(confirmed("组", Repair::Leading, &reads));
        assert!(!confirmed("部", Repair::Leading, &reads));
        reads[1].0 = "二组".into();
        assert!(!confirmed("组", Repair::Leading, &reads));
        assert!(!confirmed(
            "组",
            Repair::Leading,
            &vec![("甲组".to_string(), 0.99); 3]
        ));
    }

    #[test]
    fn verify_only_crossed_digit() {
        let mut reads = vec![("82".into(), 0.999); 3];
        assert!(arrow_reading("88", 1, &reads).is_some());
        assert!(arrow_reading("88", 0, &reads).is_none());
        assert!(arrow_reading("008", 1, &reads).is_none());
        assert!(arrow_reading("38", 1, &reads).is_none());
        reads[2].1 = 0.97;
        assert!(arrow_reading("88", 1, &reads).is_none());
        reads[2] = ("83".into(), 1.);
        assert!(arrow_reading("88", 1, &reads).is_none());
    }

    #[test]
    fn reject_partial_prefix() {
        let mut cell = RgbImage {
            width: 48,
            height: 20,
            data: vec![255; 48 * 20 * 3],
        };
        for y in 2..18 {
            let i = 3 * (48 * y);
            cell.data[i + 60..i + 78].fill(0);
            if y > 9 {
                cell.data[i + 6..i + 9].fill(0)
            }
        }
        assert!(!prefix_visible(&cell, 16));
        for y in 2..10 {
            let i = 3 * (48 * y);
            cell.data[i + 6..i + 9].fill(0)
        }
        assert!(prefix_visible(&cell, 16));
    }
    #[test]
    fn preserve_conflicts_and_scale() {
        let mut a = vec![("2,345.00".to_string(), 0.99); 3];
        assert!(confirmed("345.00", Repair::Amount, &a));
        assert!(!confirmed("345.0", Repair::Amount, &a));
        assert!(!confirmed("346.00", Repair::Amount, &a));
        a[2].0 = "1,345.00".into();
        assert!(!confirmed("345.00", Repair::Amount, &a));
    }
    #[test]
    fn isolate_only_diagonal_annotations() {
        let mut cell = RgbImage {
            width: 30,
            height: 15,
            data: vec![230; 30 * 15 * 3],
        };
        for y in 0..15 {
            let i = 3 * (y * 30 + 4);
            cell.data[i..i + 3].copy_from_slice(&[240, 0, 0]);
        }
        assert!(!mask_stripe(&mut cell));
        for y in 0..15 {
            let i = 3 * (y * 30 + 4);
            cell.data[i..i + 3].fill(230);
            let j = i + 3 * y;
            cell.data[j..j + 3].copy_from_slice(&[240, 0, 0]);
        }
        assert!(mask_stripe(&mut cell));
    }
}
