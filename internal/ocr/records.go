package ocr

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

// A tight crop can lose rules at both edges. Check the whole sheet against
// its text centers when interior rectangles alone cannot explain the layout.
func repeatedRecords(grid *TableGrid, boxes []textBox, medH float64) (Table, bool) {
	if grid == nil || len(grid.HLines) == 0 || len(grid.VLines) < 2 || len(boxes) < 15 {
		return Table{}, false
	}
	if len(grid.Regions) > 0 && len(grid.Regions) != (len(grid.HLines)-1)*(len(grid.VLines)-1) {
		return Table{}, false
	}
	rows := groupTextRows(boxes, medH, false)
	nr, nc := len(rows), len(rows[0])
	if nr < 5 || nc < 3 || nc > len(grid.VLines)+2 || nc > len(boxes)/nr+1 {
		return Table{}, false
	}
	dx, dy := float64(grid.Width)/float64(nc), float64(grid.Height)/float64(nr)
	dividers := recordDividers(grid, nc, dx, dy)
	if dividers == nil {
		return Table{}, false
	}

	// Count only independent, complete body rows as column evidence.
	digits, han := make([]int, nc), make([]int, nc)
	complete := 0
	for r, row := range rows {
		if len(row) != nc && len(row) != nc-1 {
			return Table{}, false
		}
		for c, b := range row {
			if math.Abs(b.cy-(float64(r)+.5)*dy) > .29*dy || b.h > 2*dy {
				return Table{}, false
			}
			if len(row) != nc || r == 0 {
				continue
			}
			if strings.Trim(b.text, "0123456789") == "" {
				digits[c]++
			}
			if shortHanField(b.text) {
				han[c]++
			}
		}
		if r > 0 && len(row) == nc {
			complete++
		}
	}
	if complete < 3 || complete*3 < 2*(nr-1) {
		return Table{}, false
	}
	if slices.Max(digits)*4 < complete*3 {
		return Table{}, false
	}

	t := Table{Source: "grid", Rows: make([][]TableCell, nr)}
	for r, row := range rows {
		cells := make([]TableCell, 0, nc)
		for j, b := range row {
			c := len(cells)
			// A missing rule can establish spacing but never authorize a split.
			if c < nc-1 && len(cells) == j && len(row) < nc && digits[c] >= 3 && digits[c]*4 >= complete*3 && han[c+1] == complete {
				x := float64(dividers[c+1])
				tail := strings.TrimLeft(b.text, "0123456789")
				if x > 0 && b.minX <= x-4 && b.maxX >= x+4 && math.Abs(b.cx-x) < dx*.25 &&
					b.w <= dx && len(tail) < len(b.text) && shortHanField(tail) {
					cells = append(cells, recordCell(strings.TrimSuffix(b.text, tail)), recordCell(tail))
					continue
				}
			}
			if c >= nc || !recordPosition(b, c, dx) {
				return Table{}, false
			}
			cells = append(cells, recordCell(b.text))
		}
		if len(cells) != nc {
			return Table{}, false
		}
		t.Rows[r] = cells
	}
	return t, true
}

func recordPosition(b textBox, c int, dx float64) bool {
	left := float64(c) * dx
	return b.cx > left && b.cx < left+dx && b.minX >= left-.2*dx && b.maxX <= left+1.2*dx
}

func shortHanField(s string) bool {
	if n := utf8.RuneCountInString(s); n < 1 || n > 2 {
		return false
	}
	for _, r := range s {
		if !isHanNameChar(r) {
			return false
		}
	}
	return true
}

func recordCell(s string) TableCell { return TableCell{Text: s, ColSpan: 1, RowSpan: 1} }

// All visible rules must agree with the pitch implied by the crop.
// At least three interior rules must remain to infer a missing column.
func recordDividers(grid *TableGrid, nc int, dx, dy float64) []int {
	if dx < 16 || dy < 12 {
		return nil
	}
	dividers := make([]int, nc+1)
	for _, x := range grid.VLines {
		i := int(math.Round(float64(x) / dx))
		if i < 0 || i > nc || math.Abs(float64(x)-float64(i)*dx) > 3 {
			return nil
		}
		dividers[i] = x
	}
	missing := 0
	for _, x := range dividers[1:nc] {
		if x == 0 {
			missing++
		}
	}
	if missing > 1 || (missing == 1 && nc < 5) {
		return nil
	}
	interior := false
	for _, y := range grid.HLines {
		interior = interior || (y > 3 && y < grid.Height-3)
		if y < 0 || y > grid.Height || math.Abs(math.Remainder(float64(y), dy)) > 3 {
			return nil
		}
	}
	if !interior {
		return nil
	}
	return dividers
}
