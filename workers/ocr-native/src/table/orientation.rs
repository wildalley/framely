// Short digit strings such as 99 can be confident in both directions.
// Require several upright text and numeric anchors in the same grid.
// A page of upside-down text must keep its normal orientation correction.
pub(crate) fn numeric_retries(results: &[(String, f32)], rotated: &[bool]) -> Vec<usize> {
    let mut upright = 0;
    let mut numbers = 0;
    for ((s, p), &turned) in results.iter().zip(rotated) {
        if *p < 0.95 {
            continue;
        }
        if s.chars()
            .filter(|c| ('一'..='鿿').contains(c))
            .take(2)
            .count()
            == 2
        {
            if turned {
                return vec![];
            }
            upright += 1;
        }
        if !turned && digits(s) {
            numbers += 1;
        }
    }
    if upright < 2 || numbers < 3 {
        return vec![];
    }
    results
        .iter()
        .zip(rotated)
        .enumerate()
        .filter_map(|(i, ((s, _), turned))| {
            (*turned
                && (1..=8).contains(&s.len())
                && s.bytes().any(|c| c.is_ascii_digit())
                && s.bytes().all(|c| c.is_ascii_alphanumeric()))
            .then_some(i)
        })
        .take(12)
        .collect()
}
fn digits(s: &str) -> bool {
    !s.is_empty() && s.bytes().all(|c| c.is_ascii_digit())
}

pub(crate) fn prefer_original(old: &(String, f32), original: &(String, f32)) -> bool {
    digits(&original.0)
        && original.0.len() == old.0.len()
        && original.1 >= 0.93
        && original.1 + 0.05 >= old.1
}
// Weak gridlines can disappear while the rows and their column anchors
// remain intact. Only revisit horizontal boxes actually flipped by CLS.
pub(crate) fn aligned_retries(
    boxes: &[[crate::ocr::Point; 4]],
    results: &[(String, f32)],
    rotated: &[bool],
) -> Vec<usize> {
    if boxes.len() < 8 || boxes.len() > 512 || !rotated.contains(&true) {
        return vec![];
    }
    let han = |s: &str| {
        s.chars()
            .filter(|c| ('一'..='鿿').contains(c))
            .take(2)
            .count()
            == 2
    };
    let mut anchors = 0;
    for ((s, p), turned) in results.iter().zip(rotated) {
        if *p >= 0.95 && han(s) {
            if *turned {
                return vec![];
            }
            anchors += 1
        }
    }
    // A cropped numeric range may have no title. Require a strong
    // upright majority, including digits other than the reversible set.
    if anchors < 2 {
        let turns = rotated.iter().filter(|&&v| v).count();
        let upright = results
            .iter()
            .zip(rotated)
            .filter(|((s, p), turned)| {
                !**turned && *p >= 0.97 && s.bytes().any(|c| matches!(c, b'1'..=b'5' | b'7'))
            })
            .count();
        if turns * 8 > results.len() || upright < 4 || results.iter().any(|(s, _)| !digits(s)) {
            return vec![];
        }
    }
    let center = |i: usize| {
        let b = boxes[i];
        ((b[0].x + b[2].x) * 0.5, (b[0].y + b[2].y) * 0.5)
    };
    let mut ids = vec![];
    for (i, (s, _)) in results.iter().enumerate() {
        if !rotated[i] || !(s.is_empty() || (s.len() <= 3 && digits(s) && s.contains(['6', '9']))) {
            continue;
        }
        let (x, y) = center(i);
        let mut column = 0;
        let mut same_row = false;
        for (j, (text, p)) in results.iter().enumerate() {
            if rotated[j] || *p < 0.95 {
                continue;
            }
            let (a, b) = center(j);
            if (a - x).abs() < 7.
                && (if s.is_empty() {
                    b > y + 8.
                } else {
                    (b - y).abs() > 8.
                })
                && text.bytes().any(|v| v.is_ascii_digit())
            {
                column += 1
            }
            if (b - y).abs() < 7.
                && (a - x).abs() > 24.
                && (han(text) || (!s.is_empty() && digits(text)))
            {
                same_row = true
            }
        }
        if same_row && column >= 3 {
            ids.push(i)
        }
        if ids.len() == 8 {
            break;
        }
    }
    ids
}

pub(crate) fn prefer_aligned(old: &(String, f32), new: &(String, f32)) -> bool {
    if new.1 < 0.97 {
        return false;
    }
    if old.0.is_empty() {
        return (2..=5).contains(&new.0.chars().count())
            && new.0.chars().all(|c| ('一'..='鿿').contains(&c));
    }
    prefer_original(old, new)
        && old.0.bytes().rev().zip(new.0.bytes()).all(|(a, b)| {
            matches!(
                (a, b),
                (b'6', b'9') | (b'9', b'6') | (b'8', b'8') | (b'0', b'0')
            )
        })
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn require_upright_reference_and_preserve_precision() {
        let res = ["数量", "单价", "10", "20", "30", "66", "3.14"].map(|s| (s.into(), 0.99));
        let mut turned = [false, false, false, false, false, true, true];
        assert_eq!(numeric_retries(&res, &turned), [5]);
        turned[0] = true;
        assert!(numeric_retries(&res, &turned).is_empty());
        assert!(numeric_retries(&res, &[true; 7]).is_empty());
        assert!(prefer_original(&res[5], &("99".into(), 0.99)));
        for (s, p) in [("9", 0.99), ("999", 0.99), ("99", 0.7), ("9O", 0.99)] {
            assert!(!prefer_original(&res[5], &(s.into(), p)));
        }
    }

    #[test]
    fn numeric_only_needs_upright_majority() {
        let boxes: Vec<_> = (0..12)
            .map(|i| {
                [crate::ocr::Point {
                    x: (i % 2 * 60) as f64,
                    y: (i / 2 * 20) as f64,
                }; 4]
            })
            .collect();
        let mut results = vec![("45".into(), 1.); 12];
        results[6] = ("68".into(), 1.);
        let mut turned = vec![false; 12];
        turned[6] = true;
        assert_eq!(aligned_retries(&boxes, &results, &turned), [6]);
        assert!(prefer_aligned(&results[6], &("89".into(), 1.)));
        assert!(aligned_retries(&boxes, &results, &[true; 12]).is_empty());
        assert!(aligned_retries(&boxes, &vec![("68".into(), 1.); 12], &turned).is_empty());
    }

    #[test]
    fn require_aligned_flipped_digits() {
        use crate::ocr::Point;
        let mut boxes = vec![];
        let mut results = vec![];
        for (i, text) in [
            "姓名", "数量", "小林", "6", "小周", "2", "小张", "3", "小陈", "4",
        ]
        .iter()
        .enumerate()
        {
            boxes.push(
                [Point {
                    x: (i % 2 * 60) as f64,
                    y: (i / 2 * 20) as f64,
                }; 4],
            );
            results.push((text.to_string(), 0.99));
        }
        let mut rotated = vec![false; 10];
        rotated[3] = true;
        assert_eq!(aligned_retries(&boxes, &results, &rotated), [3]);
        rotated[0] = true;
        assert!(aligned_retries(&boxes, &results, &rotated).is_empty());
        assert!(prefer_aligned(&("86".into(), 0.99), &("98".into(), 0.999)));
        for bad in ["89", "96", "9", "980", "9O"] {
            assert!(!prefer_aligned(&("86".into(), 0.99), &(bad.into(), 0.99)))
        }
    }
}
