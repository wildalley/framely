//! Recover vertical detections in tinted worksheet selections. The outer
//! grid may be obscured by a selection outline or alternating row fills.
use super::single::{apply, Repair};
use super::{light, Label, RgbImage};

const MAX_ROWS: usize = 32;

fn value(img: &RgbImage, x: usize, y: usize) -> i16 {
    light(&img.data[3 * (y * img.width + x)..])
}

// A divider must cross the sheet and the suspected column. A three-pixel
// stroke may have only one scanline with contrast on both sides.
fn rules(img: &RgbImage) -> Vec<usize> {
    let mut rows = Vec::new();
    for y in 2..img.height - 2 {
        if rows.last().is_some_and(|&v| y <= v + 2) {
            continue;
        }
        if (0..img.width).filter(|&x| divider(img, x, y)).count() * 2 >= img.width {
            rows.push(y)
        }
    }
    rows
}

fn divider(img: &RgbImage, x: usize, y: usize) -> bool {
    value(img, x, y - 2).min(value(img, x, y + 2)) - value(img, x, y) >= 12
}

fn parts(img: &RgbImage, rows: &[usize], label: &Label, n: usize) -> Option<Vec<[usize; 4]>> {
    let b = label.0;
    let (l, t, r, d) = (
        b[0].x as usize,
        b[0].y as usize,
        (b[2].x as usize).min(img.width),
        (b[2].y as usize).min(img.height),
    );
    if r <= l + 7 || r - l > 120 || d <= t {
        return None;
    }
    let pitch = (d - t) / n;
    if !(14..=100).contains(&pitch) || r - l > pitch * 2 {
        return None;
    }
    let mut ys: Vec<_> = rows
        .iter()
        .copied()
        .filter(|&y| {
            y + pitch / 3 >= t
                && y <= d + pitch / 3
                && (l..r).filter(|&x| divider(img, x, y)).count() * 3 >= r - l
        })
        .collect();
    // A dark header may meet the first body row at a color step.
    if ys.len() == n && n >= 3 {
        let step = ys[1] - ys[0];
        let first = ys[0].checked_sub(step)?;
        if first < 2
            || first.abs_diff(t) > pitch / 3
            || (l..r)
                .filter(|&x| (value(img, x, first + 2) - value(img, x, first - 2)).abs() >= 35)
                .count()
                * 2
                < r - l
        {
            return None;
        }
        ys.insert(0, first)
    }
    if ys.len() != n + 1 {
        return None;
    }
    let mean = (ys[n] - ys[0]) / n;
    if mean < 14 || mean.abs_diff(pitch) > pitch / 3 {
        return None;
    }
    ys.windows(2)
        .map(|w| {
            if (w[1] - w[0]).abs_diff(mean) > mean / 4 {
                return None;
            }
            let (y, end) = (w[0] + 2, w[1] - 1);
            // Exclude a selection edge running down the side of the text box.
            let bg = (l..r).map(|x| value(img, x, (y + end) / 2)).max()?;
            let clear = |x: usize| (y..end).all(|j| value(img, x, j) >= bg - 38);
            let x = (l..(l + r) / 2).find(|&x| clear(x))?;
            let right = ((l + r) / 2..r).rev().find(|&x| clear(x))?;
            (right > x + 5).then_some([x, y, right, end])
        })
        .collect()
}

pub(crate) fn recover(
    img: &RgbImage,
    labels: &mut Vec<Label>,
    read: impl FnOnce(&[RgbImage]) -> Result<Vec<(String, f32)>, String>,
) -> Result<(), String> {
    if img.width < 48 || img.height < 40 || labels.len() < 3 || labels.len() > 512 {
        return Ok(());
    }
    remove_filters(img, labels);
    let mut lines = None;
    let mut plans = vec![];
    let mut views = vec![];
    for (i, label) in labels.iter().enumerate() {
        let (b, s, _) = label;
        if b[2].y - b[0].y < (b[2].x - b[0].x) * 1.4
            || !s.chars().all(|c| ('一'..='鿿').contains(&c))
        {
            continue;
        }
        let n = s.chars().count();
        if !(2..=MAX_ROWS - views.len() / 2).contains(&n) {
            continue;
        }
        let Some(cells) = parts(img, lines.get_or_insert_with(|| rules(img)), label, n) else {
            continue;
        };
        let start = views.len();
        for &rect in &cells {
            let [x, y, r, d] = rect;
            let bg = (x..r)
                .map(|i| value(img, i, (y + d) / 2))
                .max()
                .unwrap_or(0);
            let cut = (bg - 50).min(145);
            let Some(a) = super::glyph(img, rect, cut, 1) else {
                break;
            };
            if a.height < 9 || a.width * 3 < a.height * 2 || a.width * 3 > a.height * 4 {
                break;
            }
            let Some(b) = super::glyph(img, rect, cut, 3) else {
                break;
            };
            views.extend([a, b])
        }
        if views.len() != start + 2 * n {
            views.truncate(start);
            continue;
        }
        plans.push(Repair {
            old: vec![i],
            cells,
        });
    }
    if !views.is_empty() {
        apply(plans, labels, &read(&views)?)
    }
    Ok(())
}

// Only suppress repeated, aligned dropdowns. A letter or an isolated
// triangle on its own is not sufficient evidence of filter controls.
fn remove_filters(img: &RgbImage, labels: &mut Vec<Label>) {
    let mut buttons = Vec::new();
    for (i, (b, s, _)) in labels.iter().enumerate() {
        let (cx, cy) = (
            ((b[0].x + b[2].x) / 2.) as usize,
            ((b[0].y + b[2].y) / 2.) as usize,
        );
        let w = b[2].x - b[0].x;
        let h = b[2].y - b[0].y;
        if cy > img.height / 3
            || s.chars().count() != 1
            || !(12.0..=48.0).contains(&w)
            || (w - h).abs() > w * 0.3
        {
            continue;
        }
        if (cy.saturating_sub(5)..=cy + 2)
            .any(|y| (cx.saturating_sub(3)..=cx + 3).any(|x| triangle(img, x, y)))
        {
            buttons.push((i, cx, cy))
        }
    }
    let mut idx = 0;
    labels.retain(|_| {
        let remove = buttons.iter().any(|&(i, x, y)| {
            i == idx
                && buttons
                    .iter()
                    .any(|&(_, a, b)| a.abs_diff(x) > 40 && b.abs_diff(y) <= 3)
        });
        idx += 1;
        !remove
    });
}

fn triangle(img: &RgbImage, x: usize, y: usize) -> bool {
    if x < 8 || y < 3 || x + 8 >= img.width || y + 9 >= img.height {
        return false;
    }
    let bg = value(img, x, y - 2);
    if bg < 145
        || (x - 7..=x + 7).any(|i| {
            (value(img, i, y + 8) - bg).abs() > 40 || (value(img, i, y - 2) - bg).abs() > 40
        })
    {
        return false;
    }
    (2..=5).any(|radius| {
        (0..=radius + 1).all(|j| {
            (x - radius - 2..=x + radius + 2).all(|i| {
                let dark = bg - value(img, i, y + j) > 55;
                dark == (i.abs_diff(x) + j <= radius)
            })
        })
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::ocr::Point;

    fn label(x: usize, y: usize, r: usize, d: usize, s: &str) -> Label {
        let pt = |x: usize, y: usize| Point {
            x: x as f64,
            y: y as f64,
        };
        ([pt(x, y), pt(r, y), pt(r, d), pt(x, d)], s.to_owned(), 0.99)
    }
    fn paint(img: &mut RgbImage, x: usize, y: usize, v: u8) {
        let k = 3 * (y * img.width + x);
        img.data[k..k + 3].fill(v)
    }
    fn fixture(n: usize) -> (RgbImage, Vec<Label>) {
        let h = 20 * n + 25;
        let mut img = RgbImage {
            width: 100,
            height: h,
            data: vec![170; 300 * h],
        };
        for i in 0..=n {
            let y = 21 + 20 * i;
            for j in y - 1..=y + 1 {
                for x in 0..100 {
                    paint(&mut img, x, j, 0)
                }
            }
            if i < n {
                for j in y + 4..y + 16 {
                    for x in 65..77 {
                        paint(&mut img, x, j, 10)
                    }
                }
            }
        }
        (
            img,
            vec![
                label(5, 2, 32, 18, "类别"),
                label(61, 2, 90, 18, "等级"),
                label(60, 20, 82, h - 2, &"甲".repeat(n)),
            ],
        )
    }
    #[test]
    fn check_entire_tinted_column_or_keep_original() {
        let (mut img, mut labels) = fixture(16);
        let mut good = labels.clone();
        recover(&img, &mut good, |a| {
            assert_eq!(a.len(), 32);
            Ok(vec![("甲".into(), 0.99); 32])
        })
        .unwrap();
        assert_eq!(good.len(), 18);
        recover(&img, &mut labels, |_| {
            let mut a = vec![("甲".into(), 0.99); 32];
            a[31].0 = "乙".into();
            Ok(a)
        })
        .unwrap();
        assert_eq!(labels.len(), 3);
        for x in 60..83 {
            for y in 40..43 {
                paint(&mut img, x, y, 170)
            }
        }
        recover(&img, &mut labels, |_| panic!("local divider missing")).unwrap();
        let (img, mut labels) = fixture(MAX_ROWS + 1);
        recover(&img, &mut labels, |_| panic!("over budget")).unwrap();
    }
    #[test]
    fn repeated_arrows_only() {
        let mut img = RgbImage {
            width: 200,
            height: 120,
            data: vec![210; 72000],
        };
        let mut labels = vec![
            label(20, 7, 46, 33, "A"),
            label(120, 7, 146, 33, "F"),
            label(65, 7, 91, 33, "A"),
        ];
        for x in [33, 133] {
            for j in 0..5 {
                for i in x - 4 + j..=x + 4 - j {
                    paint(&mut img, i, 18 + j, 70)
                }
            }
            if x == 33 {
                remove_filters(&img, &mut labels);
                assert_eq!(labels.len(), 3)
            }
        }
        remove_filters(&img, &mut labels);
        assert_eq!(labels.len(), 1);
        assert_eq!(labels[0].0[0].x, 65.);
    }
}
