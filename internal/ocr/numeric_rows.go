package ocr

import (
	"math"
	"regexp"
	"strings"
)

// Allow whitespace after thousands separators only inside a complete,
// consistently grouped number. Preserve signs, scale and leading zeros.
var groupedAmount = regexp.MustCompile(`^[+-]?[¥￥$€£]?[0-9]{1,3}(, *[0-9]{3})+(\.[0-9]+)?%?$`)
var plainAmount = regexp.MustCompile(`^[+-]?[¥￥$€£]?[0-9]+(\.[0-9]+)?%?$`)

// Partial gridlines or striped fills can group several numeric records
// into one band. Require a uniform layout and a repeated numeric column.
func alignedNumericRows(boxes []textBox, medH float64) (Table, bool) {
	return numericRowsWithGrid(boxes, medH, nil)
}

func numericRowsWithGrid(boxes []textBox, medH float64, grid *TableGrid) (Table, bool) {
	if len(boxes) < 2 {
		return Table{}, false
	}
	rows := clusterRowsByGeometry(boxes, medH)
	if t, ok := checkNumericRows(rows, medH); ok {
		return t, true
	}
	// Detector padding can link neighboring bands transitively. Accept a
	// center-only grouping only when a repeated multi-column layout confirms it.
	if len(boxes) < 8 {
		return Table{}, false
	}
	rows = groupTextRows(boxes, medH, false)
	if len(rows) < 4 || len(rows[0]) < 2 {
		return Table{}, false
	}
	if grid != nil && len(grid.VLines) < 2 && len(grid.HLines) >= 3 {
		if t, ok := captionedAmounts(rows, medH); ok {
			return t, true
		}
	}
	// When each center lands inside its own ruled cell, crop only
	// the padding used for the layout test. Never clip through real spans.
	if grid != nil && len(grid.VLines) == len(rows[0])+1 && (len(grid.Regions) == 0 || len(grid.Regions) == (len(grid.HLines)-1)*len(rows[0])) {
		for _, row := range rows {
			if len(row) != len(rows[0]) {
				return Table{}, false
			}
			for c, b := range row {
				l, r := float64(grid.VLines[c]), float64(grid.VLines[c+1])
				if b.cx <= l+2 || b.cx >= r-2 || b.minX < l-medH/2 || b.maxX > r+medH/2 {
					return Table{}, false
				}
				row[c].minX = math.Max(l+2, b.minX)
				row[c].maxX = math.Min(r-2, b.maxX)
			}
		}
	}
	for c, b := range rows[0] {
		if c > 0 && b.minX-rows[0][c-1].maxX < 2 {
			return Table{}, false
		}
		if len(rows[1]) != len(rows[0]) || b.maxX < rows[1][c].minX || b.minX > rows[1][c].maxX {
			return Table{}, false
		}
	}
	return checkNumericRows(rows, medH)
}

func checkNumericRows(rows [][]textBox, medH float64) (Table, bool) {
	if len(rows) < 2 {
		return Table{}, false
	}
	cols := len(rows[0])
	if cols == 0 {
		return Table{}, false
	}
	for _, row := range rows {
		if len(row) != cols {
			return Table{}, false
		}
	}
	pitch := (rows[len(rows)-1][0].cy - rows[0][0].cy) / float64(len(rows)-1)
	if pitch < medH*0.55 || pitch > medH*1.5 {
		return Table{}, false
	}
	for r := 1; r < len(rows); r++ {
		if math.Abs(rows[r][0].cy-rows[r-1][0].cy-pitch) > pitch*0.25 {
			return Table{}, false
		}
		for c, b := range rows[r] {
			if c > 0 && b.minX-rows[r][c-1].maxX < 4 {
				return Table{}, false
			}
			ref := rows[1][c]
			if math.Min(math.Abs(b.minX-ref.minX), math.Abs(b.maxX-ref.maxX)) > medH*0.4 {
				return Table{}, false
			}
		}
	}
	// Two or three rows give little evidence of a repeating layout.
	// Require a numeric body, aligned edges and either a compact numeric
	// column or a separated multi-column header. Never split a known span.
	if len(rows) < 4 {
		if cols == 1 {
			first := rows[0][0]
			if pitch > medH || (!plainAmount.MatchString(first.text) && !groupedAmount.MatchString(first.text)) {
				return Table{}, false
			}
			for _, row := range rows[1:] {
				if math.Abs(row[0].maxX-first.maxX) > medH*0.25 {
					return Table{}, false
				}
			}
		} else {
			for c, b := range rows[0] {
				ref := rows[1][c]
				if c > 0 && b.minX-rows[0][c-1].maxX < 4 {
					return Table{}, false
				}
				if b.maxX < ref.minX || b.minX > ref.maxX {
					return Table{}, false
				}
			}
		}
	}
	numeric := false
	for c := 0; c < cols; c++ {
		all := true
		for _, row := range rows[1:] {
			if !plainAmount.MatchString(row[c].text) && !groupedAmount.MatchString(row[c].text) {
				all = false
				break
			}
		}
		if all {
			numeric = true
			break
		}
	}
	if !numeric {
		return Table{}, false
	}
	out := make([][]TableCell, len(rows))
	for r, row := range rows {
		out[r] = make([]TableCell, cols)
		for c, b := range row {
			text := b.text
			if strings.Contains(text, ", ") && groupedAmount.MatchString(text) {
				text = strings.ReplaceAll(text, " ", "")
			}
			out[r][c] = TableCell{Text: text, RowSpan: 1, ColSpan: 1}
		}
	}
	return Table{Rows: out, Source: "layout"}, true
}

// A blank corner, left or centered captions and right-aligned numbers create
// different gutters. Match a repeated right edge to each caption instead
// of treating the offset as another column.
func captionedAmounts(rows [][]textBox, medH float64) (Table, bool) {
	header := rows[0]
	n := len(header)
	if n < 3 || n > 64 || len(rows) < 5 {
		return Table{}, false
	}
	step := (header[n-1].cx - header[0].cx) / float64(n-1)
	if step < medH || step > 5*medH {
		return Table{}, false
	}
	pitch := (rows[len(rows)-1][0].cy - header[0].cy) / float64(len(rows)-1)
	if pitch < medH*.55 || pitch > medH*1.6 {
		return Table{}, false
	}
	for c, b := range header {
		if plainAmount.MatchString(b.text) || b.w > step || math.Abs(b.cx-header[0].cx-float64(c)*step) > step*.12 {
			return Table{}, false
		}
	}
	if len(rows[1]) != n+1 {
		return Table{}, false
	}
	offset := rows[1][1].maxX - header[0].cx
	if offset < step*.32 || offset > step*.92 {
		return Table{}, false
	}
	out := make([][]TableCell, len(rows))
	counts := make([]int, n+1)
	for r, row := range rows {
		if len(row) < n-1 || len(row) > n+1 {
			return Table{}, false
		}
		cells := make([]TableCell, n+1)
		for i := range cells {
			cells[i] = TableCell{RowSpan: 1, ColSpan: 1}
		}
		out[r] = cells
		for j, b := range row {
			if math.Abs(b.cy-header[0].cy-float64(r)*pitch) > pitch*.28 {
				return Table{}, false
			}
			c := j + 1
			if r > 0 {
				if j == 0 && b.maxX < header[0].cx-step*.35 && !plainAmount.MatchString(b.text) {
					c = 0
				} else {
					if !plainAmount.MatchString(b.text) || b.w > step {
						return Table{}, false
					}
					c = int(math.Round((b.maxX-header[0].cx-offset)/step + 1))
					if c < 1 || c > n || math.Abs(b.maxX-header[c-1].cx-offset) > step*.16 {
						return Table{}, false
					}
				}
				if cells[c].Text != "" {
					return Table{}, false
				}
				counts[c]++
			}
			cells[c].Text = b.text
		}
	}
	for _, count := range counts {
		if count < len(rows)-2 {
			return Table{}, false
		}
	}
	return Table{Rows: out, Source: "layout"}, true
}
