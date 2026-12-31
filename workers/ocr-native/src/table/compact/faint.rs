//! Re-read a tightly cropped, regular worksheet when detection has
//! joined several records. Require measured rules, even in empty rows.
use super::{glyph, light, Label, Point, RgbImage};

fn rules(img: &RgbImage, vertical: bool) -> Vec<usize> {
    let (n, len, stride, step) = if vertical {
        (img.width, img.height, 3, 3 * img.width)
    } else {
        (img.height, img.width, 3 * img.width, 3)
    };
    let value = |k: usize| light(&img.data[k..]);
    let mut lines = vec![0];
    for i in 4..n - 4 {
        let hits = (0..len)
            .filter(|&j| {
                let k = i * stride + j * step;
                let v = value(k);
                // Also accept a two-pixel selection outline.
                (145..=242).contains(&v) && v + 8 <= value(k - stride).min(value(k + stride))
                    || vertical
                        && v < 145
                        && value(k + stride) == v
                        && v + 24 <= value(k - stride).min(value(k + 2 * stride))
            })
            .count();
        if hits * 5 >= len * 3 {
            lines.push(i)
        }
    }
    lines.push(n);
    lines
}

pub(crate) fn recover(
    img: &RgbImage,
    labels: &mut Vec<Label>,
    read: impl FnOnce(&[RgbImage]) -> Result<Vec<(String, f32)>, String>,
) -> Result<(), String> {
    if !(120..=640).contains(&img.width)
        || !(96..=420).contains(&img.height)
        || labels.is_empty()
        || labels.len() > 128
        || !labels
            .iter()
            .any(|(p, _, _)| p[2].y - p[0].y > 30. || p[2].x - p[0].x > 48.)
    {
        return Ok(());
    }
    let ys = rules(img, false);
    let pitch = ys[1];
    if ys.len() < 7
        || !(15..=26).contains(&pitch)
        || ys.windows(2).any(|a| (a[1] - a[0]).abs_diff(pitch) > 2)
    {
        return Ok(());
    }
    let xs = rules(img, true);
    if xs.len() < 4
        || !(32..=160).contains(&xs[1])
        || xs
            .windows(2)
            .any(|a| (a[1] - a[0]).abs_diff(xs[1]) > if a[1] == img.width { xs[1] / 10 } else { 2 })
    {
        return Ok(());
    }
    // One long heading is insufficient. Require a tall detection or
    // repeated text boxes extending well across a measured divider.
    let tall = labels
        .iter()
        .any(|(p, _, _)| p[2].y - p[0].y > pitch as f64 * 1.7);
    if !tall
        && labels
            .iter()
            .filter(|(p, _, _)| {
                p[0].y >= pitch as f64 - 3.
                    && xs[1..xs.len() - 1]
                        .iter()
                        .any(|&x| p[0].x + 8. < x as f64 && p[2].x > x as f64 + 8.)
            })
            .count()
            < 3
    {
        return Ok(());
    }
    let mut boxes = Vec::new();
    let mut views = Vec::new();
    let mut kept = Vec::new();
    // Keep a single centered heading intact when the body rules stop below it.
    let heading = xs[1..xs.len() - 1].iter().all(|&x| {
        (2..pitch - 2)
            .filter(|&y| {
                let k = 3 * (y * img.width + x);
                light(&img.data[k..]) + 8
                    <= light(&img.data[k - 3..]).min(light(&img.data[k + 3..]))
            })
            .count()
            * 2
            < pitch
    });
    let full = [0, img.width];
    for y in ys.windows(2) {
        let cols = if heading && y[0] == 0 {
            &full[..]
        } else {
            &xs[..]
        };
        for x in cols.windows(2) {
            let point = |i: usize, j: usize| Point {
                x: i as f64,
                y: j as f64,
            };
            let rect = [
                point(x[0] + 2, y[0] + 1),
                point(x[1] - 2, y[0] + 1),
                point(x[1] - 2, y[1] - 1),
                point(x[0] + 2, y[1] - 1),
            ];
            let mut inside = labels.iter().filter(|(p, _, _)| {
                let cx = (p[0].x + p[2].x) / 2.;
                let cy = (p[0].y + p[2].y) / 2.;
                cx >= x[0] as f64 && cx < x[1] as f64 && cy >= y[0] as f64 && cy < y[1] as f64
            });
            let first = inside.next();
            if let Some((p, s, v)) = first {
                if inside.next().is_none()
                    && p[0].x + 5. >= x[0] as f64
                    && p[2].x <= x[1] as f64 + 5.
                    && p[0].y + 5. >= y[0] as f64
                    && p[2].y <= y[1] as f64 + 5.
                    && *v >= 0.8
                {
                    kept.push((*p, s.clone(), *v));
                    continue;
                }
            }
            if let Some(view) = glyph(
                img,
                [
                    x[0] + 2,
                    y[0] + 1,
                    x[1] - 2,
                    y[1] - usize::from(y[1] == img.height),
                ],
                145,
                3,
            ) {
                if views.len() >= 64 {
                    return Ok(());
                }
                views.push(view);
                boxes.push((rect, first));
            } else if let Some(label) = first {
                kept.push(label.clone());
            }
        }
    }
    if views.len() < 2 {
        return Ok(());
    }

    let mut accepted = 0;
    for ((p, previous), (s, v)) in boxes.into_iter().zip(read(&views)?) {
        if !s.is_empty() && v >= 0.6 {
            accepted += 1;
            kept.push((p, s, v))
        } else if let Some(label) = previous {
            kept.push(label.clone());
        }
    }
    if kept.len() > labels.len() && accepted * 4 >= views.len() * 3 {
        kept.sort_by_key(|(p, _, _)| {
            (
                ys.partition_point(|&y| y as f64 <= (p[0].y + p[2].y) / 2.),
                p[0].x as usize,
            )
        });
        *labels = kept;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn split_only_when_grid_and_recognition_agree() {
        let mut img = RgbImage {
            width: 180,
            height: 120,
            data: vec![255; 180 * 120 * 3],
        };
        for y in 0..120 {
            for x in 0..180 {
                let k = 3 * (y * 180 + x);
                if (x > 0 && x % 60 == 0) || (y > 0 && y % 20 == 0) {
                    img.data[k..k + 3].fill(218)
                }
                if (10..15).contains(&x) && (5..15).contains(&(y % 20)) {
                    img.data[k..k + 3].fill(0)
                }
            }
        }
        let mut p = [Point { x: 10., y: 4. }; 4];
        p[2] = Point { x: 15., y: 116. };
        let mut labels = vec![(p, "123456".into(), 0.9)];
        recover(&img, &mut labels, |views| {
            Ok(vec![("x".into(), 0.2); views.len()])
        })
        .unwrap();
        assert_eq!(labels[0].1, "123456");
        recover(&img, &mut labels, |views| {
            Ok((1..=views.len()).map(|n| (n.to_string(), 0.95)).collect())
        })
        .unwrap();
        assert_eq!(labels.len(), 6);
        assert_eq!(labels[5].1, "6");
        assert!(labels[5].0[0].y > 100.);
        recover(&img, &mut labels, |_| panic!("stable labels")).unwrap();
    }
}
