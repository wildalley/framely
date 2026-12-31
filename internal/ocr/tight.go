package ocr

import (
	"regexp"
	"sort"
	"strings"
)

// A rule at the very edge has no outside pixels for a two-sided
// contrast test. Require all four sides, each darker than its inside.
func framedGrid(lum []byte, g *TableGrid) *TableGrid {
	w, h := g.Width, g.Height
	ys, xs := g.HLines, g.VLines
	if len(ys) < 3 || len(xs) < 2 || ys[0] < 12 || xs[0] < 12 || h-1-ys[len(ys)-1] < 12 || w-1-xs[len(xs)-1] < 12 {
		return nil
	}
	side := func(start, step, inward, n int) bool {
		dark := 0
		for i := 0; i < n; i++ {
			k := start + i*step
			if int(lum[k])+32 <= int(lum[k+inward]) {
				dark++
			}
		}
		return dark*10 >= 9*n
	}
	if !side(0, 1, w, w) || !side((h-1)*w, 1, -w, w) || !side(0, w, 1, h) || !side(w-1, w, -1, h) {
		return nil
	}
	ys = append(append([]int{0}, ys...), h-1)
	xs = append(append([]int{0}, xs...), w-1)
	regions := partitionGrid(lum, w, ys, xs, true)
	// Only take precedence over ordinary tight-crop handling when
	// interior horizontal gaps actually establish a vertical span.
	for _, region := range regions {
		if region.Bottom-region.Top > 1 {
			return &TableGrid{Width: w, Height: h, HLines: ys, VLines: xs, Regions: regions}
		}
	}
	return nil
}

var serialLabel = regexp.MustCompile(`^([0-9]{1,5}) *([一-鿿]{2,8})$`)
var fullDate = regexp.MustCompile(`^[0-9]{4}[-/.][0-9]{1,2}[-/.][0-9]{1,2}$`)
var pairedMonths = regexp.MustCompile(`^((?:1[0-2]|[1-9])月([一-鿿]{1,6})) *((?:1[0-2]|[1-9])月([一-鿿]{1,6}))$`)

// Only split when every other cell is independently occupied and the
// split explains a repeated seam or two matching monthly headings.
func splitTightRecords(g *TableGrid, boxes []textBox) (Table, bool) {
	if g == nil || len(g.HLines) < 3 || len(g.VLines) < 2 || (len(g.Regions) > 0 && len(g.Regions) != (len(g.HLines)-1)*(len(g.VLines)-1)) {
		return Table{}, false
	}
	xs, ys := g.VLines, g.HLines
	if g.Width-xs[len(xs)-1] <= 4 {
		xs = xs[:len(xs)-1]
	}
	nr, nc := len(ys)+1, len(xs)+1
	if nc < 3 || nr > maxGridCells/nc || len(boxes) > nr*nc || len(boxes) < nr*(nc-1) {
		return Table{}, false
	}
	for i, y := range ys {
		if y < 12 || g.Height-y < 12 || i > 0 && y-ys[i-1] < 12 {
			return Table{}, false
		}
	}
	locate := func(lines []int, p float64) int {
		return sort.Search(len(lines), func(i int) bool { return float64(lines[i]) > p })
	}
	rows := make([][]TableCell, nr)
	for i := range rows {
		rows[i] = make([]TableCell, nc)
	}
	var serials, months int
	dateCol := -1
	var mark *textBox
	for _, b := range boxes {
		r, c := locate(ys, b.cy), locate(xs, b.cx)
		lo, hi := 0, g.Height
		if r > 0 {
			lo = ys[r-1]
		}
		if r < len(ys) {
			hi = ys[r]
		}
		if b.cy < float64(lo)+.2*float64(hi-lo) || b.cy > float64(hi)-.2*float64(hi-lo) || b.h > 2*float64(hi-lo) {
			return Table{}, false
		}
		left, right := locate(xs, b.minX+6), locate(xs, b.maxX-6)
		// Preserve a standalone sign over a divider separately. It cannot
		// determine the row or substitute for a missing numeric value.
		if b.text == "+" && r > 0 && left+1 == right && c == right && mark == nil {
			mark = &b
			continue
		}
		if right == left+1 {
			var a, z string
			if left == 0 && r > 0 {
				if m := serialLabel.FindStringSubmatch(b.text); m != nil {
					a, z = m[1], m[2]
					serials++
				}
			} else if r == 0 {
				if m := pairedMonths.FindStringSubmatch(b.text); m != nil && m[2] == m[4] && m[1] != m[3] {
					a, z = m[1], m[3]
					months++
				} else if title, ok := strings.CutSuffix(b.text, "日期"); ok && fieldName(title) && dateCol < 0 {
					a, z = title, "日期"
					dateCol = right
				}
			}
			if a != "" {
				if rows[r][left].Text != "" || rows[r][right].Text != "" {
					return Table{}, false
				}
				rows[r][left], rows[r][right] = recordCell(a), recordCell(z)
				continue
			}
		}
		if rows[r][c].Text != "" {
			return Table{}, false
		}
		rows[r][c] = recordCell(b.text)
	}
	if serials > 0 && (serials < 3 || !strings.HasSuffix(rows[0][0].Text, "序号")) || (serials+months == 0 && dateCol < 0) {
		return Table{}, false
	}
	if mark != nil {
		r, c := locate(ys, mark.cy), locate(xs, mark.cx)
		if dateCol < 0 || c <= dateCol || (rows[r][c].Text == "" || strings.Trim(rows[r][c].Text, "0123456789") != "") {
			return Table{}, false
		}
		rows[r][c].Text = "+ " + rows[r][c].Text
	}
	for r, row := range rows {
		if dateCol >= 0 && r > 0 && !fullDate.MatchString(row[dateCol].Text) {
			return Table{}, false
		}
		for _, cell := range row {
			if cell.Text == "" {
				return Table{}, false
			}
		}
	}
	return Table{Rows: rows, Source: "grid"}, true
}
