//! A gray Excel rule on a light tinted fill can have almost the same
//! luminance as the background. Detect the chroma change on both axes.
use super::{Label, Point, RgbImage};

pub(crate) fn tiny_scale(img: &RgbImage) -> usize {
    if !(18..=38).contains(&img.height) || !(96..=384).contains(&img.width) {
        return 1;
    }
    let h = img.height;
    // A boxed two-row selection has matching dark edges at the top and bottom.
    let edge = |y: usize| {
        (0..img.width)
            .filter(|&x| {
                let at = |j: usize| super::light(&img.data[3 * (j * img.width + x)..]);
                at(y - 1).min(at(y + 1)) - at(y) >= 12
            })
            .count()
            * 2
            >= img.width
    };
    if (1..4).any(edge) && (h - 4..h - 1).any(edge) {
        2
    } else {
        1
    }
}

fn neutral(p: &[u8]) -> bool {
    (145..=240).contains(&p[0]) && spread(p) <= 4
}
fn spread(c: &[u8]) -> u8 {
    c[0].max(c[1]).max(c[2]) - c[0].min(c[1]).min(c[2])
}

fn axis(img: &RgbImage, count: usize, len: usize, stride: usize, step: usize) -> Vec<usize> {
    (0..count)
        .filter(|&i| {
            let next = if i + 2 < count { i + 1 } else { i - 1 };
            (0..len)
                .filter(|&j| {
                    let p = &img.data[3 * (i * stride + j * step)..];
                    let q = &img.data[3 * (next * stride + j * step)..];
                    neutral(p) && (14..=75).contains(&spread(q)) && super::light(q) > 150
                })
                .count()
                * 2
                >= len
        })
        .collect()
}

pub(crate) fn recover(
    img: &RgbImage,
    labels: &mut Vec<Label>,
    read: impl FnOnce(&[RgbImage]) -> Result<Vec<(String, f32)>, String>,
) -> Result<(), String> {
    let (w, h) = (img.width, img.height);
    if !(120..=768).contains(&w)
        || !(72..=512).contains(&h)
        || labels.len() < 8
        || labels
            .iter()
            .filter(|(b, _, _)| b[2].y - b[0].y > 42.)
            .count()
            < 2
    {
        return Ok(());
    }
    let ys = axis(img, h, w, w, 1);
    if ys.len() < 5
        || ys[0] > 3
        || h - ys[ys.len() - 1] > 4
        || !ys.windows(2).all(|a| (14..=32).contains(&(a[1] - a[0])))
    {
        return Ok(());
    }
    let xs = axis(img, w, h, 1, w);
    if xs.len() < 4
        || xs[0] > 3
        || w - xs[xs.len() - 1] > 4
        || !xs.windows(2).all(|a| (26..=128).contains(&(a[1] - a[0])))
    {
        return Ok(());
    }
    let cols = xs.len() - 1;
    let size = cols * (ys.len() - 1);
    if size > 96 || labels.len() >= size {
        return Ok(());
    }
    let mut cells = vec![None; size];
    let mut tall = vec![false; cols];
    for (b, s, p) in labels.iter() {
        let x = (b[0].x + b[2].x) * 0.5;
        let y = (b[0].y + b[2].y) * 0.5;
        let Some(c) = xs
            .windows(2)
            .position(|v| x > v[0] as f64 && x < v[1] as f64)
        else {
            return Ok(());
        };
        let Some(r) = ys
            .windows(2)
            .position(|v| y > v[0] as f64 && y < v[1] as f64)
        else {
            return Ok(());
        };
        if b[0].x + 4. < xs[c] as f64 || b[2].x > xs[c + 1] as f64 + 4. {
            return Ok(());
        }
        if b[2].y - b[0].y > 2. * (ys[r + 1] - ys[r]) as f64 {
            // A divider present only in adjacent columns can indicate a
            // real vertical merge. Require local evidence before splitting.
            for &line in &ys[1..ys.len() - 1] {
                if line as f64 > b[0].y
                    && (line as f64) < b[2].y
                    && (xs[c]..xs[c + 1])
                        .filter(|&x| neutral(&img.data[3 * (line * w + x)..]))
                        .count()
                        * 2
                        < xs[c + 1] - xs[c]
                {
                    return Ok(());
                }
            }
            tall[c] = true;
            continue;
        }
        if cells[r * cols + c].replace((s.clone(), *p)).is_some() {
            return Ok(());
        }
    }
    if tall.iter().filter(|&&t| t).count() < 2 || cells[..cols].iter().any(Option::is_none) {
        return Ok(());
    }
    let mut plans = vec![];
    let mut views = vec![];
    for (i, cell) in cells.iter().enumerate().skip(cols) {
        let (r, c) = (i / cols, i % cols);
        if cell
            .as_ref()
            .is_some_and(|(s, p)| *p >= 0.95 && !(s.len() == 1 && super::digits(s)))
        {
            continue;
        }
        let rect = [xs[c] + 1, ys[r] + 1, xs[c + 1], ys[r + 1]];
        let Some(view) = super::glyph(img, rect, 155, 2) else {
            if cell.is_none() {
                return Ok(());
            }
            continue;
        };
        plans.push(i);
        views.push(view);
    }
    if views.is_empty() || views.len() > 48 {
        return Ok(());
    }
    for (i, (s, p)) in plans.into_iter().zip(read(&views)?) {
        if s.is_empty() || p < 0.90 {
            continue;
        }
        if cells[i].as_ref().is_none_or(|(original, old)| {
            p > *old && (!super::digits(original) || super::digits(&s))
        }) {
            cells[i] = Some((s, p))
        }
    }
    if cells.iter().any(Option::is_none) {
        return Ok(());
    }
    let pt = |x: usize, y: usize| Point {
        x: x as f64,
        y: y as f64,
    };
    *labels = cells
        .into_iter()
        .flatten()
        .enumerate()
        .map(|(i, (s, p))| {
            let (r, c) = (i / cols, i % cols);
            let (l, t, right, d) = (xs[c] + 2, ys[r] + 2, xs[c + 1] - 2, ys[r + 1] - 2);
            ([pt(l, t), pt(right, t), pt(right, d), pt(l, d)], s, p)
        })
        .collect();
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    fn fixture() -> (RgbImage, Vec<Label>) {
        let mut img = RgbImage {
            width: 121,
            height: 81,
            data: vec![],
        };
        for y in 0..81 {
            for x in 0..121 {
                let p = if y % 20 == 0 || x % 40 == 0 {
                    [205; 3]
                } else if (15..25).contains(&(x % 40)) && (4..16).contains(&(y % 20)) {
                    [0; 3]
                } else {
                    [202, 229, 208]
                };
                img.data.extend(p)
            }
        }
        let pt = |x: usize, y: usize| Point {
            x: x as f64,
            y: y as f64,
        };
        let mut labels = vec![];
        for r in 0..4 {
            for c in 0..3 {
                if r >= 2 && c > 0 {
                    continue;
                }
                let (x, y) = (40 * c, 20 * r);
                let d = if r == 1 && c > 0 { 78 } else { y + 17 };
                labels.push((
                    [
                        pt(x + 10, y + 2),
                        pt(x + 30, y + 2),
                        pt(x + 30, d),
                        pt(x + 10, d),
                    ],
                    "类别".into(),
                    0.99,
                ));
            }
        }
        (img, labels)
    }
    #[test]
    fn require_all_cells_and_local_dividers() {
        let (mut img, mut labels) = fixture();
        let mut good = labels.clone();
        recover(&img, &mut good, |a| Ok(vec![("甲".into(), 0.99); a.len()])).unwrap();
        assert_eq!(good.len(), 12);
        recover(&img, &mut labels, |a| {
            Ok(vec![("甲".into(), 0.6); a.len()])
        })
        .unwrap();
        assert_eq!(labels.len(), 8);
        for x in 41..80 {
            let i = 3 * (40 * 121 + x);
            img.data[i..i + 3].copy_from_slice(&[202, 229, 208]);
        }
        recover(&img, &mut labels, |_| panic!("merged row")).unwrap();
    }
    #[test]
    fn tiny_selection_needs_both_edges() {
        let mut img = RgbImage {
            width: 120,
            height: 26,
            data: vec![222; 120 * 26 * 3],
        };
        img.data[360..720].fill(160);
        assert_eq!(tiny_scale(&img), 1);
        img.data[24 * 360..25 * 360].fill(160);
        assert_eq!(tiny_scale(&img), 2);
    }
}
