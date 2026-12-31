package ocr

import "math"

// A crop can omit outer rules while retaining the full interior grid.
// Only infer an edge one pitch away. Never invent an interior divider.
func croppedAxis(lines []int, extent int) (int, bool) {
	if extent <= 0 || len(lines) < 2 || lines[0] < 0 || lines[len(lines)-1] > extent {
		return 0, false
	}
	first, last := lines[0], lines[len(lines)-1]
	pitch := float64(last-first) / float64(len(lines)-1)
	if pitch < 12 {
		return 0, false
	}
	count := len(lines) - 1
	for _, gap := range []int{first, extent - last} {
		if gap <= 3 {
			continue
		}
		if math.Abs(float64(gap)-pitch) > math.Max(3, pitch*.08) {
			return 0, false
		}
		count++
	}
	for i, x := range lines {
		if math.Abs(float64(x-first)-float64(i)*pitch) > math.Max(2, pitch*.06) {
			return 0, false
		}
	}
	return count, true
}

// Allow isolated misses and a reserved column between repeated records.
// Every row must be independently supported on both sides of the sheet.
func croppedRecords(grid *TableGrid, boxes []textBox) (Table, bool) {
	if grid == nil || len(grid.HLines) < 3 || len(grid.VLines) < 2 {
		return Table{}, false
	}
	if len(grid.Regions) > 0 && len(grid.Regions) != (len(grid.HLines)-1)*(len(grid.VLines)-1) {
		return Table{}, false
	}
	nr, ok := croppedAxis(grid.HLines, grid.Height)
	if !ok || nr < 4 {
		return Table{}, false
	}
	nc, ok := croppedAxis(grid.VLines, grid.Width)
	if !ok || nc < 3 || nr > maxGridCells/nc || len(boxes) < nr*(nc-1) || len(boxes) >= nr*nc {
		return Table{}, false
	}
	w, h := float64(grid.Width)/float64(nc), float64(grid.Height)/float64(nr)
	cells := make([]TableCell, nr*nc)
	for i := range cells {
		cells[i] = TableCell{RowSpan: 1, ColSpan: 1}
	}
	rows := make([][]TableCell, nr)
	counts := make([]int, nc)
	for _, b := range boxes {
		r, c := int(b.cy/h), int(b.cx/w)
		if r < 0 || r >= nr || c < 0 || c >= nc || math.Abs(b.cy/h-float64(r)-.5) > .26 || math.Abs(b.cx/w-float64(c)-.5) > .42 ||
			b.minX < float64(c)*w-w*.14 || b.maxX > float64(c+1)*w+w*.14 || b.h > h*1.65 {
			return Table{}, false
		}
		p := &cells[r*nc+c]
		if p.Text != "" {
			return Table{}, false
		}
		p.Text = b.text
		counts[c]++
	}
	// A sheet can have a header for an otherwise empty result
	// column. All the other columns must contain complete records.
	if nr == 4 || (counts[nc-1] == 1 && cells[nc-1].Text != "") {
		if len(boxes) != nr*(nc-1)+1 {
			return Table{}, false
		}
		emptyBody := false
		for c, n := range counts {
			if cells[c].Text == "" || (n != nr && n != 1) {
				return Table{}, false
			}
			emptyBody = emptyBody || n == 1
		}
		if !emptyBody {
			return Table{}, false
		}
	} else {
		for c, count := range counts {
			if c > 0 && c < nc-1 && count == 0 {
				continue
			}
			if count*3 < 2*nr {
				return Table{}, false
			}
		}
	}
	for i := range rows {
		rows[i] = cells[i*nc : (i+1)*nc]
		missing := 0
		for _, cell := range rows[i] {
			if cell.Text == "" {
				missing++
			}
		}
		if missing > 1 {
			return Table{}, false
		}
	}
	return Table{Rows: rows, Source: "grid"}, true
}
