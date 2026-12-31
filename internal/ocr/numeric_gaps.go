package ocr

import (
	"image"
	"math"
	"strings"
)

// A borderless numeric selection can arrive as a single detection per row.
// Never rewrite the plain OCR output. Require independently visible spaces
// on at least two rows and the same ink gap on every row, including those
// whose space was dropped. Refuse ambiguous digit groups and amounts.
func splitNumericSelection(img *image.RGBA, lines []Line, grid *TableGrid) []Line {
	if len(lines) < 3 || len(lines) > 512 || (grid != nil && (len(grid.Regions) > 0 || len(grid.VLines) > 1)) {
		return nil
	}
	spaces := 0
	for _, l := range lines {
		if strings.Contains(l.Text, " ") {
			spaces++
		}
	}
	if spaces < 2 {
		return nil
	}
	out := make([]Line, 0, 2*len(lines))
	var axis, prev, pitch float64
	pairs, spaced := 0, 0
	for _, line := range lines {
		a, b, ok := numericGap(img, line)
		if !ok {
			out = append(out, line)
			continue
		}
		x := (a.Box[1].X + b.Box[0].X) / 2
		y := (line.Box[0].Y + line.Box[2].Y) / 2
		if pairs == 0 {
			axis = x
		} else {
			if pairs == 1 {
				pitch = y - prev
			}
			if math.Abs(x-axis) > 2 || pitch < 8 || math.Abs(y-prev-pitch) > pitch*0.25 {
				return nil
			}
		}
		prev = y
		pairs++
		if strings.Contains(line.Text, " ") {
			spaced++
		}
		out = append(out, a, b)
	}
	if pairs < 3 || spaced < 2 {
		return nil
	}
	if pairs != len(lines) {
		// A header or a separate text column must corroborate the split.
		// Reject a candidate if it leaves even one incomplete body row.
		boxes := toTextBoxes(out)
		heights := make([]float64, len(boxes))
		for i, b := range boxes {
			heights[i] = b.h
		}
		med := math.Max(8, medianFloat(heights))
		rows := groupTextRows(boxes, med, false)
		if len(rows) != pairs && len(rows) != pairs+1 {
			return nil
		}
		if _, ok := checkNumericRows(rows, med); !ok {
			return nil
		}
		for _, row := range rows {
			matched := false
			for i := 1; i < len(row); i++ {
				if row[i-1].maxX <= axis && row[i].minX >= axis {
					matched = true
					break
				}
			}
			if !matched {
				return nil
			}
		}
	}
	return out
}

func numericGap(img *image.RGBA, line Line) (Line, Line, bool) {
	fail := func() (Line, Line, bool) { return Line{}, Line{}, false }
	if len(line.Text) > 33 || math.Abs(line.Box[1].Y-line.Box[0].Y) > 2 || math.Abs(line.Box[3].X-line.Box[0].X) > 2 {
		return fail()
	}
	digits := strings.Replace(line.Text, " ", "", 1)
	for _, c := range digits {
		if c < '0' || c > '9' {
			return fail()
		}
	}
	box := bounds(line).Intersect(image.Rect(0, 0, img.Rect.Dx(), img.Rect.Dy()))
	h := box.Dy()
	if h < 12 || h > 64 || box.Dx() > 640 || len(digits) < 4 {
		return fail()
	}
	// Count dark columns in the middle of the line. Ignore isolated specks
	// and full-height selection borders. Demand one component per digit.
	pad := h / 5
	var runs [32][2]int
	n := 0
	for x := box.Min.X; x < box.Max.X; x++ {
		ink := 0
		for y := box.Min.Y + pad; y < box.Max.Y-pad; y++ {
			k := y*img.Stride + 4*x
			if max(img.Pix[k], img.Pix[k+1], img.Pix[k+2]) < 155 {
				ink++
			}
		}
		if ink < 2 || ink >= h-2*pad-1 {
			continue
		}
		if n == 0 || runs[n-1][1] != x {
			if n == len(runs) {
				return fail()
			}
			runs[n][0] = x
			n++
		}
		runs[n-1][1] = x + 1
	}
	if n != len(digits) {
		return fail()
	}
	best, second, pos := 0, 0, 0
	for j := 1; j < n; j++ {
		gap := runs[j][0] - runs[j-1][1]
		if gap > best {
			second, best, pos = best, gap, j
		} else {
			second = max(second, gap)
		}
	}
	// A three-digit tail may be thousands grouping.
	if best < max(4, h/4, second*2) || pos < 2 || n-pos < 2 || n-pos == 3 {
		return fail()
	}
	if at := strings.IndexByte(line.Text, ' '); at >= 0 && at != pos {
		return fail()
	}
	l, r := float64(runs[pos-1][1]), float64(runs[pos][0])
	left, right := line, line
	left.Text, right.Text = digits[:pos], digits[pos:]
	left.Box[1].X, left.Box[2].X = l, l
	right.Box[0].X, right.Box[3].X = r, r
	return left, right, true
}
