//! Refine short axis-aligned labels inside a reliably ruled grid. The image
//! and the visual grid used by the Go table exporter are never modified.
use crate::ocr::{Point, RgbImage};

#[derive(Clone, Copy, Debug)]
struct Rule {
    at: usize,
    start: usize,
    end: usize,
}

fn light(rgb: &[u8]) -> i16 {
    (rgb[0] as i16 + 2 * rgb[1] as i16 + rgb[2] as i16) / 4
}

// Require long, thin strokes with contrast on both sides. Bridge the few
// missing pixels at intersections without joining separated text strokes.
fn rules(img: &RgbImage, horizontal: bool) -> Vec<Rule> {
    let (len, count, step, stride) = if horizontal {
        (img.width, img.height, 3, img.width * 3)
    } else {
        (img.height, img.width, img.width * 3, 3)
    };
    let mut found: Vec<Rule> = Vec::new();
    for at in 2..count - 2 {
        let mut start = 0;
        let mut end = 0;
        let mut best = (0, 0);
        let mut support = 0;
        for i in 0..len {
            let off = at * stride + i * step;
            let v = light(&img.data[off..]);
            let a = light(&img.data[off - 2 * stride..]) - v;
            let b = light(&img.data[off + 2 * stride..]) - v;
            if img.width <= 640 && img.height <= 512 && a >= 8 && b >= 8 {
                support += 1;
            }
            if (a >= 12 && b >= 12) || (a <= -12 && b <= -12) {
                if end == 0 || i > end + 2 {
                    start = i;
                }
                end = i + 1;
                if end - start > best.1 - best.0 {
                    best = (start, end);
                }
            }
        }
        // Partial header rules may only cover one column group.
        // Intersections and antialiasing interrupt faint worksheet lines.
        // Use accumulated contrast only for small selections. Keep the
        // longest run for subsequent checks of local coverage.
        let required = if horizontal { 3 } else { 4 };
        if best.1 - best.0 < len * 2 / 5 && support * 5 < len * required {
            continue;
        }
        if let Some(last) = found.last() {
            if at - last.at < 10 {
                continue;
            }
        }
        found.push(Rule {
            at,
            start: best.0,
            end: best.1,
        });
    }
    found
}

fn spans(rules: &[Rule], cross: &[Rule]) -> bool {
    let first = cross[0].at;
    let last = cross[cross.len() - 1].at;
    rules
        .iter()
        .all(|r| r.start.abs_diff(first) <= 4 && r.end.abs_diff(last) <= 4)
}

// Only accept one clearly isolated band on a flat background. Leave complex
// cells (wrapped labels, graphics, low contrast or merged content) to DBNet.
fn label(img: &RgbImage, x0: usize, y0: usize, x1: usize, y1: usize) -> Option<[Point; 4]> {
    let lum = |x: usize, y: usize| light(&img.data[(y * img.width + x) * 3..]);
    let bg = lum(x0, y0);
    let (mut left, mut top, mut right, mut bottom) = (x1, y1, x0, y0);
    for y in y0..y1 {
        let mut ink = false;
        for x in x0..x1 {
            if (lum(x, y) - bg).abs() < 40 {
                continue;
            }
            if x == x0 || x + 1 == x1 || y == y0 || y + 1 == y1 {
                return None;
            }
            ink = true;
            left = left.min(x);
            right = right.max(x + 1);
        }
        if ink {
            if top < y1 && y > bottom + 1 {
                return None;
            }
            top = top.min(y);
            bottom = y + 1;
        }
    }
    if top >= bottom {
        return None;
    }
    let h = bottom - top;
    if !(7..=48).contains(&h) || right - left < 4 || right - left > h * 18 {
        return None;
    }
    // perspective_crop samples at destination pixel centers (+0.5). Align
    // integer source pixels to avoid smearing small glyphs across two pixels.
    let pad = h.div_ceil(5).max(2);
    let l = left.saturating_sub(pad).max(x0) as f64 - 0.5;
    let r = (right + pad).min(x1) as f64 - 0.5;
    let t = top.saturating_sub(pad).max(y0) as f64 - 0.5;
    let b = (bottom + pad).min(y1) as f64 - 0.5;
    Some([
        Point { x: l, y: t },
        Point { x: r, y: t },
        Point { x: r, y: b },
        Point { x: l, y: b },
    ])
}

#[derive(Clone, Copy)]
enum Cell {
    Empty,
    Single(usize),
    Multiple,
}

// In borderless tables DBNet can give two digits more vertical padding
// than ink. Require repeated, well separated columns before tightening
// near-square boxes. Only inspect pixels inside each original detection.
fn refine_layout(img: &RgbImage, boxes: &mut [[Point; 4]]) {
    if boxes.len() < 9 {
        return;
    }
    let mut order: Vec<_> = (0..boxes.len()).collect();
    let mid = |i: usize| (boxes[i][0].y + boxes[i][2].y) * 0.5;
    order.sort_unstable_by_key(|&i| mid(i) as usize);
    let mut rows = Vec::new();
    let mut rest = order.as_mut_slice();
    while !rest.is_empty() {
        let y = mid(rest[0]);
        let n = rest.partition_point(|&i| mid(i) as usize <= y as usize + 6);
        let (row, tail) = rest.split_at_mut(n);
        rest = tail;
        if n < 3 {
            continue;
        }
        row.sort_unstable_by_key(|&i| boxes[i][0].x as usize);
        if row
            .windows(2)
            .all(|p| boxes[p[1]][0].x - boxes[p[0]][1].x >= 16.)
        {
            rows.push(row);
        }
    }
    // Each matched triple contributes all three labels, even when another
    // column has a blank cell.
    let mut matched = vec![false; boxes.len()];
    for triple in rows.windows(3) {
        let mut aligned = Vec::new();
        for &i in triple[0].iter() {
            let x = boxes[i][0].x;
            let find = |row: &[usize]| {
                row.iter()
                    .copied()
                    .find(|&j| (boxes[j][0].x - x).abs() <= 6.)
            };
            if let (Some(j), Some(k)) = (find(triple[1]), find(triple[2])) {
                aligned.push([i, j, k]);
            }
        }
        if aligned.len() >= 3 {
            for i in aligned.into_iter().flatten() {
                matched[i] = true;
            }
        }
    }
    for (b, ok) in boxes.iter_mut().zip(matched) {
        if !ok || (b[0].y - b[1].y).abs() > 2. || (b[0].x - b[3].x).abs() > 2. {
            continue;
        }
        let (x, y) = (b[0].x as usize, b[0].y as usize);
        let (r, d) = (
            (b[2].x as usize).min(img.width),
            (b[2].y as usize).min(img.height),
        );
        if r <= x || d <= y || r - x > d - y || d - y > 80 {
            continue;
        }
        if let Some(rect) = label(img, x, y, r, d) {
            if rect[2].y - rect[0].y < (d - y) as f64 * 0.8 {
                *b = rect;
            }
        }
    }
}

// Decide seam ownership once in global coordinates. Keep both crops
// overlapped, moving only the ownership cut to a nearby long horizontal rule.
pub fn row_seams(img: &RgbImage, origins: &[usize]) -> Vec<usize> {
    let mut seams = vec![0];
    for pair in origins.windows(2) {
        let mid = (pair[0] + crate::ocr::TILE + pair[1]) / 2;
        let mut cut = mid;
        'search: for d in 0..=crate::ocr::OVERLAP / 4 {
            for y in [mid - d, mid + d] {
                if img.width < 64 || y < 2 || y + 2 >= img.height {
                    continue;
                }
                let stride = img.width * 3;
                let hits = (0..img.width)
                    .step_by(4)
                    .filter(|x| {
                        let k = y * stride + x * 3;
                        let v = light(&img.data[k..]);
                        let a = light(&img.data[k - 2 * stride..]) - v;
                        let b = light(&img.data[k + 2 * stride..]) - v;
                        (a >= 12 && b >= 12) || (a <= -12 && b <= -12)
                    })
                    .count();
                if hits * 4 * 5 >= img.width * 3 {
                    cut = y;
                    break 'search;
                }
            }
        }
        seams.push(cut)
    }
    seams.push(img.height);
    seams
}

// Split a joined recognition only at a vertical rule that is actually
// present at the label, never at an inferred column inside a merged cell.
fn split_columns(img: &RgbImage, xs: &[Rule], ys: &[Rule], boxes: &mut Vec<[Point; 4]>) {
    let limit = crate::ocr::DET_MAX_CANDIDATES.saturating_sub(boxes.len());
    if limit == 0 {
        return;
    }
    // In taller rows a lone spanning box may be a title. Only open a
    // divider if boxes in distinct rows straddle that same x coordinate.
    let dense = ys.windows(2).any(|y| y[1].at - y[0].at < 32);
    let dividers: Vec<_> = xs[1..xs.len() - 1]
        .iter()
        .filter(|rule| {
            if dense {
                return true;
            }
            let mut first = None;
            boxes.iter().any(|b| {
                let x = rule.at as f64;
                if x - b[0].x < 14. || b[1].x - x < 14. {
                    return false;
                }
                let cy = (b[0].y + b[2].y) * 0.5;
                let row = ys.partition_point(|y| (y.at as f64) < cy);
                row > 0 && row < ys.len() && *first.get_or_insert(row) != row
            })
        })
        .collect();
    let mut extra = Vec::new();
    for b in boxes.iter_mut() {
        // A faint overlay can tilt DBNet's enclosing rectangle slightly.
        // Permit a shallow slope on long joined labels only.
        let tolerance = ((b[1].x - b[0].x) * 0.05).clamp(3., 6.);
        if (b[0].y - b[1].y).abs() > tolerance || (b[0].x - b[3].x).abs() > 3. {
            continue;
        }
        let cy = ((b[0].y + b[2].y) / 2.) as usize;
        if cy < 7 || cy + 7 >= img.height {
            continue;
        }
        for rule in &dividers {
            let x = rule.at;
            if x as f64 - b[0].x < 14. || b[1].x - (x as f64) < 14. {
                continue;
            }
            // A pale watermark can change the shade of a divider halfway
            // through a row. Check local continuity instead of requiring
            // every pixel to match the center of the intersection.
            let hit = (cy - 6..=cy + 6)
                .filter(|&y| {
                    let k = (y * img.width + x) * 3;
                    let v = light(&img.data[k..]);
                    let step = img.width * 3;
                    // JPEG ringing can change the shade of a thin line
                    // on every scanline. Contrast on both sides at two
                    // distances still distinguishes it from a fill edge.
                    if [1, 2].into_iter().all(|offset| {
                        light(&img.data[k - offset * 3..]) - v >= 12
                            && light(&img.data[k + offset * 3..]) - v >= 12
                    }) {
                        return true;
                    }
                    if (v - light(&img.data[k - step..])).abs() > 10
                        && (v - light(&img.data[k + step..])).abs() > 10
                    {
                        return false;
                    }
                    [1, 2, 3, 6].into_iter().any(|offset| {
                        let a = light(&img.data[k - offset..]) - v;
                        let b = light(&img.data[k + offset..]) - v;
                        (a >= 12 && b >= 12) || (a <= -12 && b <= -12)
                    })
                })
                .count();
            if hit < 7 {
                continue;
            }
            let mut left = *b;
            let fraction = (x as f64 - b[0].x) / (b[1].x - b[0].x);
            left[1].y = b[0].y + (b[1].y - b[0].y) * fraction;
            left[2].y = b[3].y + (b[2].y - b[3].y) * fraction;
            b[0].y = left[1].y;
            b[3].y = left[2].y;
            left[1].x = x as f64 - 0.5;
            left[2].x = left[1].x;
            b[0].x = x as f64 + 0.5;
            b[3].x = b[0].x;
            extra.push(left);
            if extra.len() == limit {
                break;
            }
        }
        if extra.len() == limit {
            break;
        }
    }
    boxes.extend(extra);
}

pub(crate) mod compact;

#[cfg(test)]
fn small_grid_scale(img: &RgbImage) -> usize {
    compact::inspect(img).map_or(1, |g| g.scale)
}

mod edge;
pub(crate) use edge::arrow_numbers;
pub(crate) mod orientation;
mod retry;

pub(crate) struct Grid {
    xs: Vec<Rule>,
    ys: Vec<Rule>,
}

// A single upright detection may span two records. Require the three
// local horizontal borders and two independent ink bands. A divider
// present only in a neighboring column is not a split.
fn split_rows(img: &RgbImage, xs: &[Rule], ys: &[Rule], boxes: &mut Vec<[Point; 4]>) {
    let limit = crate::ocr::DET_MAX_CANDIDATES;
    let count = boxes.len();
    for i in 0..count {
        if boxes.len() >= limit {
            break;
        }
        let b = boxes[i];
        if (b[0].y - b[1].y).abs() > 3. || (b[0].x - b[3].x).abs() > 3. {
            continue;
        }
        let cx = (b[0].x + b[2].x) / 2.;
        let c = xs.partition_point(|r| (r.at as f64) < cx);
        if c == 0 || c == xs.len() {
            continue;
        }
        let (l, r) = (xs[c - 1].at, xs[c].at);
        if r - l < 24 || b[0].x + 3. < l as f64 || b[2].x > r as f64 + 3. {
            continue;
        }
        let cy = (b[0].y + b[2].y) / 2.;
        let k = ys.partition_point(|y| (y.at as f64) < cy - 4.);
        if k == 0 || k + 1 >= ys.len() || (ys[k].at as f64 - cy).abs() > 4. {
            continue;
        }
        let (a, m, d) = (ys[k - 1].at, ys[k].at, ys[k + 1].at);
        if !(14..=48).contains(&(m - a))
            || (m - a).abs_diff(d - m) > 2
            || b[0].y > a as f64 + 3.
            || b[2].y + 3. < d as f64
            || b[2].y - b[0].y > 3.4 * (m - a) as f64
        {
            continue;
        }
        if ![a, m, d].iter().all(|&y| {
            (l + 3..r - 3)
                .filter(|&x| {
                    let offset = (y * img.width + x) * 3;
                    let step = img.width * 6;
                    let v = light(&img.data[offset..]);
                    let p = light(&img.data[offset - step..]) - v;
                    let q = light(&img.data[offset + step..]) - v;
                    (p >= 12 && q >= 12) || (p <= -12 && q <= -12)
                })
                .count()
                * 4
                >= (r - l - 6) * 3
        }) {
            continue;
        }
        if boxes.iter().enumerate().any(|(j, p)| {
            let x = (p[0].x + p[2].x) / 2.;
            let y = (p[0].y + p[2].y) / 2.;
            i != j && x > l as f64 && x < r as f64 && y > a as f64 && y < d as f64
        }) {
            continue;
        }
        if let (Some(top), Some(bottom)) = (
            label(img, l + 2, a + 2, r - 1, m - 1),
            label(img, l + 2, m + 2, r - 1, d - 1),
        ) {
            boxes[i] = top;
            boxes.push(bottom);
        }
    }
}

pub fn refine(img: &RgbImage, boxes: &mut Vec<[Point; 4]>) -> Option<Grid> {
    if boxes.is_empty() || img.width < 64 || img.height < 40 {
        return None;
    }
    let ys = rules(img, true);
    if ys.is_empty() {
        refine_layout(img, boxes);
    }
    if ys.len() < 3 {
        return None;
    }
    let xs = rules(img, false);
    if xs.len() >= 3 {
        split_columns(img, &xs, &ys, boxes);
    }
    if xs.len() < 3 || (xs.len() - 1) * (ys.len() - 1) > crate::ocr::DET_MAX_CANDIDATES {
        return None;
    }
    split_rows(img, &xs, &ys, boxes);
    let complete = spans(&ys, &xs) && spans(&xs, &ys);
    let mut cells = vec![Cell::Empty; xs.len() * ys.len()];
    for (i, b) in boxes.iter().enumerate() {
        let x = (b[0].x + b[2].x) * 0.5;
        let y = (b[0].y + b[2].y) * 0.5;
        let col = xs.partition_point(|r| (r.at as f64) < x);
        let row = ys.partition_point(|r| (r.at as f64) < y);
        if col == 0 || row == 0 || col == xs.len() || row == ys.len() {
            continue;
        }
        let slot = &mut cells[row * xs.len() + col];
        *slot = match slot {
            Cell::Empty => Cell::Single(i),
            _ => Cell::Multiple,
        };
    }
    for row in 1..ys.len() {
        for col in 1..xs.len() {
            let Cell::Single(i) = cells[row * xs.len() + col] else {
                continue;
            };
            // A tile can end in the middle of a table, or contain a merged
            // header. Only refine individual cells with four supported edges.
            if !complete {
                let covers =
                    |rule: Rule, lo: usize, hi: usize| rule.start <= lo + 4 && rule.end + 4 >= hi;
                if ![ys[row - 1], ys[row]]
                    .iter()
                    .all(|&line| covers(line, xs[col - 1].at, xs[col].at))
                    || ![xs[col - 1], xs[col]]
                        .iter()
                        .all(|&line| covers(line, ys[row - 1].at, ys[row].at))
                {
                    continue;
                }
            }
            let b = &boxes[i];
            // In a ruled cell, detector padding can cover both dividers.
            // Stay short of the neighboring centers and require isolated ink below.
            let pitch = (ys[row].at - ys[row - 1].at) as f64;
            let margin = (pitch * 0.4).clamp(6., 10.);
            // Preserve the orientation and extent of rotated and spanning boxes.
            if (b[0].y - b[1].y).abs() > 4.0
                || (b[0].x - b[3].x).abs() > 4.0
                || b.iter().any(|p| {
                    p.x < xs[col - 1].at as f64 - 6.0
                        || p.x > xs[col].at as f64 + 6.0
                        || p.y < ys[row - 1].at as f64 - margin
                        || p.y > ys[row].at as f64 + margin
                })
            {
                continue;
            }
            if let Some(rect) = label(
                img,
                xs[col - 1].at + 2,
                ys[row - 1].at + 2,
                xs[col].at - 1,
                ys[row].at - 1,
            ) {
                boxes[i] = rect;
            }
        }
    }
    Some(Grid { xs, ys })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn grid(dark: bool, thickness: usize, vertical: bool) -> RgbImage {
        let mut img = RgbImage {
            width: 180,
            height: 100,
            data: vec![0; 180 * 100 * 3],
        };
        for y in 0..100 {
            for x in 0..180 {
                let h =
                    (8..=172).contains(&x) && [8, 48, 88].iter().any(|&at| x_in(y, at, thickness));
                let v = vertical
                    && (8..=88).contains(&y)
                    && [8, 90, 172].iter().any(|&at| x_in(x, at, thickness));
                let glyph = (20..39).contains(&x) && (21..34).contains(&y);
                let value = if h || v {
                    168
                } else if glyph {
                    0
                } else {
                    255
                };
                let offset = (y * 180 + x) * 3;
                img.data[offset..offset + 3].fill(if dark { 255 - value } else { value });
            }
        }
        img
    }
    fn x_in(x: usize, at: usize, width: usize) -> bool {
        (at..at + width).contains(&x)
    }
    fn original() -> [Point; 4] {
        [
            Point { x: 6., y: 8. },
            Point { x: 50., y: 8. },
            Point { x: 50., y: 48. },
            Point { x: 6., y: 48. },
        ]
    }

    #[test]
    fn boxes_exclude_grid_and_preserve_exact_pixels() {
        for dark in [true, false] {
            for thick in [1, 2] {
                let img = grid(dark, thick, true);
                let mut boxes = vec![original()];
                refine(&img, &mut boxes);
                let crop = crate::ocr::perspective_crop(&img, &boxes[0]);
                assert_eq!((crop.width, crop.height), (25, 19));
                assert_eq!(crop.data, img.crop(17, 18, 42, 37).data);
            }
        }
    }

    #[test]
    fn leave_unruled_wrapped_and_ambiguous_cells_alone() {
        let mut boxes = vec![original()];
        refine(&grid(false, 1, false), &mut boxes);
        assert_eq!(boxes, [original()]);
        let mut img = grid(false, 1, true);
        let mut pair = vec![original(), original()];
        refine(&img, &mut pair);
        assert_eq!(pair, [original(), original()]);
        for y in 38..43 {
            let off = (y * 180 + 20) * 3;
            img.data[off..off + 40].fill(0);
        }
        refine(&img, &mut boxes);
        assert_eq!(boxes, [original()]);
    }

    #[test]
    fn borderless_needs_repeated_columns() {
        let mut img = RgbImage {
            width: 180,
            height: 120,
            data: vec![255; 180 * 120 * 3],
        };
        let mut boxes = Vec::new();
        for y in [5, 45, 85] {
            for x in [10, 70, 130] {
                for dy in 8..20 {
                    let off = ((y + dy) * 180 + x + 5) * 3;
                    img.data[off..off + 12 * 3].fill(0);
                }
                let (x, y) = (x as f64, y as f64);
                boxes.push([
                    Point { x, y },
                    Point { x: x + 22., y },
                    Point {
                        x: x + 22.,
                        y: y + 30.,
                    },
                    Point { x, y: y + 30. },
                ]);
            }
        }
        boxes.reverse();
        let mut misaligned = boxes.clone();
        for point in &mut misaligned[0] {
            point.x += 12.;
        }
        let before = misaligned.clone();
        refine(&img, &mut misaligned);
        assert_eq!(misaligned, before);
        refine(&img, &mut boxes);
        assert!(boxes.iter().all(|b| b[2].y - b[0].y == 18.));
    }

    #[test]
    fn preserve_rotated_and_spanning_boxes() {
        let img = grid(false, 1, true);
        let mut rotated = original();
        rotated[1].y += 6.;
        let mut spanning = original();
        spanning[1].x = 112.;
        spanning[2].x = 112.;
        for b in [rotated, spanning] {
            let mut boxes = vec![b];
            refine(&img, &mut boxes);
            assert_eq!(boxes, [b]);
        }
    }

    #[test]
    fn split_two_rows_only_with_local_rule_and_two_labels() {
        let mut img = grid(false, 1, true);
        let mut tall = original();
        tall[2].y = 88.;
        tall[3].y = 88.;
        tall[1].x = 80.;
        tall[2].x = 80.;
        let mut blank = vec![tall];
        refine(&img, &mut blank);
        assert_eq!(blank, [tall]);
        for y in 60..74 {
            img.data[(y * 180 + 20) * 3..(y * 180 + 39) * 3].fill(0);
        }
        let mut boxes = vec![tall];
        refine(&img, &mut boxes);
        assert_eq!(boxes.len(), 2);
        assert!(boxes[0][2].y < 48. && boxes[1][0].y > 48.);
        let mut duplicate = vec![tall, original()];
        refine(&img, &mut duplicate);
        assert_eq!(duplicate.len(), 2);
        img.data[(48 * 180 + 9) * 3..(48 * 180 + 90) * 3].fill(255);
        let mut merged = vec![tall];
        refine(&img, &mut merged);
        assert_eq!(merged, [tall]);
    }

    #[test]
    fn faint_interrupted_rule_needs_local_support() {
        let mut img = grid(false, 1, true);
        for y in 0..img.height {
            let k = (y * img.width + 90) * 3;
            let v = if y % 10 == 0 {
                255
            } else if y % 2 == 0 {
                240
            } else {
                210
            };
            img.data[k..k + 3].fill(v);
        }
        let xs = rules(&img, false);
        assert!(xs.iter().any(|r| r.at == 90));
        let mut wide = original();
        wide[1].x = 140.;
        wide[2].x = 140.;
        let mut pair = vec![wide];
        split_columns(
            &img,
            &xs,
            &[
                Rule {
                    at: 8,
                    start: 8,
                    end: 172,
                },
                Rule {
                    at: 30,
                    start: 8,
                    end: 172,
                },
            ],
            &mut pair,
        );
        assert_eq!(pair.len(), 2);
    }

    #[test]
    fn seam_uses_nearest_rule_or_original_midpoint() {
        let mut img = RgbImage {
            width: 80,
            height: 3000,
            data: vec![255; 80 * 3000 * 3],
        };
        let origins = crate::ocr::tile_origins(3000);
        assert_eq!(row_seams(&img, &origins), [0, 1440, 2172, 3000]);
        img.data[1450 * 240..1451 * 240].fill(100);
        assert_eq!(row_seams(&img, &origins), [0, 1450, 2172, 3000]);
    }

    #[test]
    fn tall_rows_require_repeated_crossings() {
        let img = grid(false, 1, true);
        let mut wide = original();
        wide[1].x = 140.;
        wide[2].x = 140.;
        let mut next = wide;
        for p in &mut next {
            p.y += 40.;
        }
        let mut boxes = vec![wide, next];
        refine(&img, &mut boxes);
        assert_eq!(boxes.len(), 4);
    }

    #[test]
    fn split_only_across_present_divider() {
        let mut img = grid(false, 1, true);
        let xs = rules(&img, false);
        let mut ys = rules(&img, true);
        ys[1].at = 30; // Exercise the dense-row path.
        let mut wide = original();
        wide[1].x = 140.;
        wide[2].x = 140.;
        let mut boxes = vec![wide];
        split_columns(&img, &xs, &ys, &mut boxes);
        assert_eq!(boxes.len(), 2);
        for y in 9..48 {
            let off = (y * 180 + 90) * 3;
            img.data[off..off + 3].fill(255);
        }
        let mut merged = vec![wide];
        split_columns(&img, &xs, &ys, &mut merged);
        assert_eq!(merged, [wide]);
    }

    #[test]
    fn scale_only_densely_ruled_small_sheets() {
        let mut img = RgbImage {
            width: 96,
            height: 72,
            data: vec![255; 96 * 72 * 3],
        };
        for y in (3..70).step_by(8) {
            img.data[y * 288..(y + 1) * 288].fill(220);
        }
        assert_eq!(small_grid_scale(&img), 1);
        for x in [4, 48, 91] {
            for y in 0..72 {
                let i = (y * 96 + x) * 3;
                img.data[i..i + 3].fill(220);
            }
        }
        assert_eq!(small_grid_scale(&img), 3);
        assert_eq!(small_grid_scale(&grid(false, 1, true)), 1);
    }
}
