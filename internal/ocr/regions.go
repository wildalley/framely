package ocr

import "sort"

// TableRegion is a half-open rectangle of logical rows and columns.
type TableRegion struct{ Top, Left, Bottom, Right int }

// Measure continuity along a single side, ignoring the intersections.
// A step between fills also counts as a boundary. Ignore short text strokes.
func edgeStrength(lum []byte, base, step, across, length int) int {
	best := 0
	for shift := -1; shift <= 1; shift++ {
		run, total := 0, 0
		// A centered label in a merged header may itself have a long
		// straight stroke. Require support near at least one intersection.
		anchored := false
		for i := 3; i < length-3; i++ {
			k := base + shift*across + i*step
			if k-2*across < 0 || k+2*across >= len(lum) {
				continue
			}
			v := int(lum[k])
			if (abs(v-int(lum[k-2*across])) >= 8 || abs(v-int(lum[k+2*across])) >= 8) && abs(v-int(lum[k-step])) < 8 {
				run++
				if run >= 3 {
					if run == 3 {
						total += 2
					}
					total++
					if i-run+1 <= max(4, length/5) || i >= length-1-max(4, length/5) {
						anchored = true
					}
				}
			} else {
				run = 0
			}
		}
		if !anchored {
			continue
		}
		best = max(best, total)
	}
	return best * 100 / (length - 6)
}

const maxGridCells = 50000
const minEdgeSupport = 25 // minimum supported fraction of a divider, in percent

func gridRegions(lum []byte, w int, ys, xs []int) []TableRegion {
	return partitionGrid(lum, w, ys, xs, false)
}

func partitionGrid(lum []byte, w int, ys, xs []int, framed bool) []TableRegion {
	nr, nc := len(ys)-1, len(xs)-1
	if nr < 2 || nc < 2 || nr > maxGridCells/nc {
		return nil
	}
	for _, axis := range [][]int{ys, xs} {
		for i := 1; i < len(axis); i++ {
			if axis[i]-axis[i-1] < 12 {
				return nil
			}
		}
	}
	h, v := make([]int, (nr+1)*nc), make([]int, nr*(nc+1))
	for r, y := range ys {
		for c, x := range xs {
			if c < nc {
				if framed && (r == 0 || r == nr) {
					h[r*nc+c] = 100
				} else {
					h[r*nc+c] = edgeStrength(lum, y*w+x, 1, w, xs[c+1]-x)
				}
			}
			if r < nr {
				if framed && (c == 0 || c == nc) {
					v[r*(nc+1)+c] = 100
				} else {
					v[r*(nc+1)+c] = edgeStrength(lum, y*w+x, w, 1, ys[r+1]-y)
				}
			}
		}
	}
	// A weak isolated stroke between two open gaps can be part of
	// a title. Check that its shade repeats on the same grid line.
	for r := 1; r < nr-1; r++ {
		for c := 2; c < nc-1; c++ {
			i := r*(nc+1) + c
			if v[i] < minEdgeSupport || v[i] >= 60 || v[i-1] >= minEdgeSupport || v[i+1] >= minEdgeSupport {
				continue
			}
			x := xs[c]
			matches := 0
			for y := ys[r] + 3; y < ys[r+1]-3; y++ {
				value := int(lum[y*w+x])
				if abs(value-int(lum[y*w+x-2])) < 8 && abs(value-int(lum[y*w+x+2])) < 8 {
					continue
				}
				if abs(value-int(lum[(ys[r]-4)*w+x])) < 8 || abs(value-int(lum[(ys[r+1]+4)*w+x])) < 8 {
					matches++
				}
			}
			if matches < 3 {
				v[i] = 0
			}
		}
	}
	return rectangles(h, v, nr, nc)
}

// Grow only through absent dividers. Require all internal edges to be
// absent and the perimeter to be present. Never coerce an L into a span.
func rectangles(h, v []int, nr, nc int) []TableRegion {
	// Occlusion at an outer edge does not imply a merge. Require support
	// for most of each side instead of rejecting a whole sheet for one gap.
	supported := func(n int, start, step int, edges []int) bool {
		count := 0
		for i := 0; i < n; i++ {
			if edges[start+i*step] >= minEdgeSupport {
				count++
			}
		}
		return count*4 >= 3*n
	}
	if !supported(nc, 0, 1, h) || !supported(nc, nr*nc, 1, h) || !supported(nr, 0, nc+1, v) || !supported(nr, nc, nc+1, v) {
		return nil
	}
	seen := make([]bool, nr*nc)
	var regions []TableRegion
	for r := 0; r < nr; r++ {
		for c := 0; c < nc; c++ {
			if seen[r*nc+c] {
				continue
			}
			right, bottom := c+1, r+1
			for right < nc && v[r*(nc+1)+right] < minEdgeSupport {
				right++
			}
			for bottom < nr && h[bottom*nc+c] < minEdgeSupport {
				bottom++
			}
			for y := r; y < bottom; y++ {
				for x := c; x < right; x++ {
					if seen[y*nc+x] || (x > c && v[y*(nc+1)+x] >= minEdgeSupport) || (y > r && h[y*nc+x] >= minEdgeSupport) {
						return nil
					}
					if (x == c && c > 0 && v[y*(nc+1)+c] < minEdgeSupport) || (x == right-1 && right < nc && v[y*(nc+1)+right] < minEdgeSupport) ||
						(y == r && r > 0 && h[r*nc+x] < minEdgeSupport) || (y == bottom-1 && bottom < nr && h[bottom*nc+x] < minEdgeSupport) {
						return nil
					}
					seen[y*nc+x] = true
				}
			}
			regions = append(regions, TableRegion{r, c, bottom, right})
		}
	}
	return regions
}

func (g *TableGrid) extractRegions(boxes []textBox, medH float64) (Table, bool) {
	nr, nc := len(g.HLines)-1, len(g.VLines)-1
	if nr < 2 || nc < 2 || nr > maxGridCells/nc {
		return Table{}, false
	}
	owners := make([]int, nr*nc)
	rows := make([][]TableCell, nr)
	for r := range rows {
		rows[r] = make([]TableCell, nc)
	}
	for i, a := range g.Regions {
		if a.Top < 0 || a.Left < 0 || a.Bottom > nr || a.Right > nc || a.Top >= a.Bottom || a.Left >= a.Right {
			return Table{}, false
		}
		for y := a.Top; y < a.Bottom; y++ {
			for x := a.Left; x < a.Right; x++ {
				if owners[y*nc+x] != 0 {
					return Table{}, false
				}
				owners[y*nc+x] = i + 1
				rows[y][x] = TableCell{Covered: true}
			}
		}
		rows[a.Top][a.Left] = TableCell{RowSpan: a.Bottom - a.Top, ColSpan: a.Right - a.Left}
	}
	groups := make(map[int][]textBox)
	locate := func(axis []int, p float64) int {
		return sort.Search(len(axis), func(i int) bool { return float64(axis[i]) > p }) - 1
	}
	// A repeated vertical stroke inside the first label can look like
	// a divider on alternating fills. Require distinct rows cutting
	// through the text core and no centered text in the leading strip.
	cutRows := make(map[int]bool)
	firstUsed := false
	cut := float64(g.VLines[1])
	for _, b := range boxes {
		r, c := locate(g.HLines, b.cy), locate(g.VLines, b.cx)
		if r < 0 || c < 0 || r >= nr || c >= nc || owners[r*nc+c] == 0 {
			return Table{}, false
		}
		if c == 0 {
			firstUsed = true
		} else if c == 1 && b.minX+b.w*0.25 < cut && cut < b.cx {
			cutRows[r] = true
		}
		i := owners[r*nc+c] - 1
		groups[i] = append(groups[i], b)
	}
	if nc >= 3 && !firstUsed && len(cutRows) >= 3 && len(cutRows)*2 >= nr {
		return Table{}, false
	}
	for i, bs := range groups {
		a := g.Regions[i]
		rows[a.Top][a.Left].Text = joinCellBoxes(bs, medH)
	}
	return Table{Rows: rows, Source: "grid"}, true
}
