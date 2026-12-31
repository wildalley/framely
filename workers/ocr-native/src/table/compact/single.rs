//! Restore a run of single Chinese characters only if every occupied
//! cell in a tall detection can be read independently.
use super::{glyph, light, Label, Layout, Point, RgbImage, MAX_CHECKS};

pub(super) struct Repair {
    pub(super) old: Vec<usize>,
    pub(super) cells: Vec<[usize; 4]>,
}

fn single(text: &str) -> bool {
    let mut chars = text.chars();
    matches!(chars.next(), Some('一'..='鿿')) && chars.next().is_none()
}

pub(super) fn edge(img: &RgbImage, x: usize, r: usize, y: usize) -> bool {
    let stride = img.width * 3;
    (x..r)
        .filter(|&i| {
            let k = y * stride + i * 3;
            let v = light(&img.data[k..]);
            let before = light(&img.data[k - stride..]);
            let after = light(&img.data[k + stride..]);
            // A thick selection edge can meet the screenshot boundary.
            before.min(after) - v >= 8
                || (y < 3 && light(&img.data[k + 2 * stride..]) - v >= 40)
                || (y + 3 >= img.height && light(&img.data[k - 2 * stride..]) - v >= 40)
        })
        .count()
        * 2
        >= r - x
}

impl Layout {
    pub(super) fn single_columns(
        &self,
        img: &RgbImage,
        labels: &[Label],
        views: &mut Vec<RgbImage>,
    ) -> Vec<Repair> {
        let mut repairs = Vec::new();
        if self.scale != 1 || self.xs.len() < 3 {
            return repairs;
        }
        for xx in self.xs.windows(2) {
            if views.len() >= 2 * MAX_CHECKS {
                break;
            }
            let (x, r) = (xx[0] + 3, xx[1].saturating_sub(2));
            if r <= x + 6 || r - x > 120 {
                continue;
            }
            let mut old = Vec::new();
            let mut peers = 0;
            let mut occupied = vec![false; self.ys.len() + 1];
            for (i, (b, s, p)) in labels.iter().enumerate() {
                let (cx, cy) = self.center(b);
                if cx < xx[0] as f64 || cx >= xx[1] as f64 {
                    continue;
                }
                if b[2].y - b[0].y > self.pitch as f64 * 1.8
                    && b[2].x - b[0].x <= self.pitch as f64 * 2.2
                    && s.chars().all(|c| ('一'..='鿿').contains(&c))
                {
                    old.push(i);
                } else {
                    occupied[self.ys.partition_point(|&v| (v as f64) < cy)] = true;
                    if *p >= 0.95 && single(s) {
                        peers += 1;
                    }
                }
            }
            if peers < 2 && old.is_empty() {
                continue;
            }
            let start = views.len();
            let mut cells = Vec::new();
            let mut covered = vec![0; old.len()];
            let mut required = vec![0; old.len()];
            for (row, yy) in self.ys.windows(2).enumerate() {
                let cy = (yy[0] + yy[1]) as f64 / 2.;
                let mut inside = false;
                for (j, &i) in old.iter().enumerate() {
                    if labels[i].0[0].y < cy && labels[i].0[2].y > cy {
                        inside = true;
                        required[j] += 1;
                    }
                }
                if (!inside && peers < 2)
                    || occupied[row + 1]
                    || (yy[1] - yy[0]).abs_diff(self.pitch) > 1
                    || views.len() >= 2 * MAX_CHECKS
                {
                    continue;
                }
                if !yy.iter().all(|&y| edge(img, x, r, y)) {
                    continue;
                }
                let rect = [x, yy[0] + 2, r, yy[1] - 1];
                let Some(a) = glyph(img, rect, 145, 1) else {
                    continue;
                };
                if a.height < 9 || a.width * 3 < a.height * 2 || a.width * 3 > a.height * 4 {
                    continue;
                }
                let Some(b) = glyph(img, rect, 145, 3) else {
                    continue;
                };

                for (j, &i) in old.iter().enumerate() {
                    if labels[i].0[0].y < cy && labels[i].0[2].y > cy {
                        covered[j] += 1;
                    }
                }
                views.extend([a, b]);
                cells.push(rect);
            }
            // Do not lose the tail of a merged label when a cell is
            // blank, unruled or outside the remaining retry budget.
            if cells.is_empty() || required != covered || covered.iter().any(|&n| n < 2) {
                views.truncate(start);
                continue;
            }
            repairs.push(Repair { old, cells });
        }
        repairs
    }
}

pub(super) fn apply(repairs: Vec<Repair>, labels: &mut Vec<Label>, readings: &[(String, f32)]) {
    if repairs.is_empty() {
        return;
    }
    let mut remove = vec![false; labels.len()];
    let mut offset = 0;
    for repair in repairs {
        let end = offset + 2 * repair.cells.len();
        let Some(group) = readings.get(offset..end) else {
            break;
        };
        offset = end;
        if !group
            .chunks_exact(2)
            .all(|p| p[0].0 == p[1].0 && p[0].1.min(p[1].1) >= 0.97 && single(&p[0].0))
        {
            continue;
        }
        for i in repair.old {
            remove[i] = true;
        }
        for ([x, y, r, d], pair) in repair.cells.into_iter().zip(group.chunks_exact(2)) {
            let pt = |x, y| Point {
                x: x as f64,
                y: y as f64,
            };
            labels.push((
                [pt(x, y), pt(r, y), pt(r, d), pt(x, d)],
                pair[0].0.clone(),
                pair[0].1.min(pair[1].1),
            ));
        }
    }
    let mut flags = remove.into_iter();
    labels.retain(|_| !flags.next().unwrap_or(false));
}

#[cfg(test)]
mod tests {
    use super::*;
    fn fixture() -> (Layout, RgbImage, Vec<Label>) {
        let g = Layout {
            xs: vec![2, 42, 82],
            ys: vec![2, 20, 38, 56, 74, 92],
            pitch: 18,
            scale: 1,
        };
        let mut img = RgbImage {
            width: 84,
            height: 94,
            data: vec![255; 84 * 94 * 3],
        };
        for &y in &g.ys {
            img.data[y * 84 * 3..(y + 1) * 84 * 3].fill(195);
        }
        for row in 0..5 {
            for y in 5 + row * 18..17 + row * 18 {
                img.data[(y * 84 + 11) * 3..(y * 84 + 23) * 3].fill(15);
            }
        }
        let p = |x, y| Point { x, y };
        let mut labels = vec![(
            [p(6., 2.), p(30., 2.), p(30., 56.), p(6., 56.)],
            "甲乙丙".to_owned(),
            0.99,
        )];
        for i in 0..5 {
            labels.push(([p(60., (11 + 18 * i) as f64); 4], "类别".to_owned(), 0.999));
        }
        (g, img, labels)
    }

    #[test]
    fn spanning_label_requires_every_cell() {
        let (g, mut img, mut labels) = fixture();
        g.recheck(&img, &mut labels, |v| {
            assert_eq!(v.len(), 6);
            Ok(["甲", "甲", "乙", "丁", "丙", "丙"]
                .map(|s| (s.to_owned(), 0.99))
                .to_vec())
        })
        .unwrap();
        assert_eq!(labels[0].1, "甲乙丙");
        let mut short = vec![img.crop(0, 0, 2, 2); 2 * (MAX_CHECKS - 2)];
        assert!(g.single_columns(&img, &labels, &mut short).is_empty());
        assert_eq!(short.len(), 2 * (MAX_CHECKS - 2));
        let mut good = labels.clone();
        g.recheck(&img, &mut good, |_| {
            Ok(["甲", "甲", "乙", "乙", "丙", "丙"]
                .map(|s| (s.to_owned(), 0.99))
                .to_vec())
        })
        .unwrap();
        assert_eq!(good.len(), 8);
        assert_eq!(good.iter().filter(|l| single(&l.1)).count(), 3);
        img.data[20 * 84 * 3..(20 * 84 + 42) * 3].fill(255);
        assert!(g.single_columns(&img, &labels, &mut Vec::new()).is_empty());
    }
    #[test]
    fn blank_cells_stay_blank_and_isolated_holes_are_checked() {
        let (g, mut img, mut labels) = fixture();
        labels.remove(0);
        for y in [11., 47., 65.] {
            labels.push(([Point { x: 16., y }; 4], "甲".to_owned(), 0.99));
        }
        img.data[75 * 84 * 3..92 * 84 * 3].fill(255);
        g.recheck(&img, &mut labels, |v| {
            assert_eq!(v.len(), 2);
            Ok(vec![("乙".to_owned(), 0.999); 2])
        })
        .unwrap();
        assert_eq!(labels.len(), 9);
        assert_eq!(labels.iter().find(|l| l.1 == "乙").unwrap().0[0].y, 22.);
    }
    #[test]
    fn native_scale_number_requires_ink_and_matching_views() {
        let (g, mut img, mut labels) = fixture();
        labels.remove(0);
        for y in [11., 47., 65., 83.] {
            labels.push(([Point { x: 16., y }; 4], "8".to_owned(), 0.99));
        }
        for digit in ["2", "1"] {
            g.recheck(&img, &mut labels, |v| {
                assert_eq!(v.len(), 2);
                Ok(vec![("1".to_owned(), 0.999), (digit.to_owned(), 0.999)])
            })
            .unwrap();
            assert_eq!(labels.len(), if digit == "1" { 10 } else { 9 });
        }
        labels.retain(|l| l.1 != "1");
        img.data[21 * 84 * 3..38 * 84 * 3].fill(255);
        g.recheck(&img, &mut labels, |_| panic!("empty cell retried"))
            .unwrap();
    }
}
