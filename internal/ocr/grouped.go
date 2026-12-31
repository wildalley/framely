package ocr

import (
	"math"
	"sort"
)

// Both outside vertical rules and a regular row pitch anchor the crop.
// Top and bottom may be clipped. Only accept repeated vertical groups
// on one side of an otherwise uninterrupted detail column.
func groupedGrid(lum []byte, g *TableGrid) *TableGrid {
	if len(g.VLines) != 1 || len(g.HLines) < 3 {
		return nil
	}
	w, h := g.Width, g.Height
	n, ok := croppedAxis(g.HLines, h)
	if !ok || n != len(g.HLines)+1 || n > maxGridCells/2 {
		return nil
	}
	for _, x := range []int{0, w - 1} {
		inside := 2
		if x != 0 {
			inside = w - 3
		}
		dark := 0
		for y := 0; y < h; y++ {
			if int(lum[y*w+x])+8 <= int(lum[y*w+inside]) {
				dark++
			}
		}
		if dark*5 < h*4 {
			return nil
		}
	}
	ys := append(append([]int{0}, g.HLines...), h-1)
	xs := []int{0, g.VLines[0], w - 1}
	regions := partitionGrid(lum, w, ys, xs, true)
	groups, side := 0, -1
	for _, a := range regions {
		if a.Right-a.Left != 1 {
			return nil
		}
		if a.Bottom-a.Top > 1 {
			if a.Top == 0 || side >= 0 && a.Left != side {
				return nil
			}
			groups++
			side = a.Left
		}
	}
	if groups < 2 {
		return nil
	}
	return &TableGrid{Width: w, Height: h, HLines: ys, VLines: xs, Regions: regions}
}

// An empty corner above the row labels and blank result columns can
// leave the header with no matching record layout. Use actual dividers
// only if the body consistently occupies the same contiguous prefix.
func sparseHeading(g *TableGrid, boxes []textBox) (Table, bool) {
	if g == nil || len(g.HLines) < 3 || len(g.VLines) < 2 || len(g.Regions) != (len(g.HLines)-1)*(len(g.VLines)-1) {
		return Table{}, false
	}
	nr, nc := len(g.HLines)+1, len(g.VLines)+1
	if nr > maxGridCells/nc || len(boxes) < nc-1+2*(nr-1) {
		return Table{}, false
	}
	if n, ok := croppedAxis(g.HLines, g.Height); !ok || n != nr {
		return Table{}, false
	}
	xs := append(append([]int{0}, g.VLines...), g.Width)
	ys := append(append([]int{0}, g.HLines...), g.Height)
	for c := 0; c < nc; c++ {
		if xs[c+1]-xs[c] < 24 {
			return Table{}, false
		}
	}
	rows := make([][]TableCell, nr)
	for r := range rows {
		rows[r] = make([]TableCell, nc)
		for c := range rows[r] {
			rows[r][c] = recordCell("")
		}
	}
	last := 0
	for _, b := range boxes {
		r := sort.Search(len(g.HLines), func(i int) bool { return float64(g.HLines[i]) > b.cy })
		c := sort.Search(len(g.VLines), func(i int) bool { return float64(g.VLines[i]) > b.cx })
		dx, dy := float64(xs[c+1]-xs[c]), float64(ys[r+1]-ys[r])
		if math.Abs((b.cy-float64(ys[r]))/dy-.5) > .26 || b.h > 1.8*dy || math.Abs((b.cx-float64(xs[c]))/dx-.5) > .32 || b.w > 1.15*dx || rows[r][c].Text != "" {
			return Table{}, false
		}
		rows[r][c].Text = b.text
		if r > 0 {
			last = max(last, c)
		}
	}
	if last < 1 || last == nc-1 {
		return Table{}, false
	}
	for r, row := range rows {
		for c, cell := range row {
			required := r == 0 && c > 0 || r > 0 && c <= last
			if required != (cell.Text != "") {
				return Table{}, false
			}
		}
	}
	return Table{Rows: rows, Source: "grid"}, true
}
