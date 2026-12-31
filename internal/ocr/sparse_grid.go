package ocr

// Tight selections may leave only the outer vertical borders intact.
// Use the rightmost detail field to check the row pitch, independently
// of how much text was recognized (even if that field is entirely blank).
func sparseGrid(lum []byte, g *TableGrid) *TableGrid {
	w, h := g.Width, g.Height
	if len(g.HLines) < 3 || len(g.VLines) < 2 || w > 1200 || h > 1200 {
		return nil
	}
	framed := true
	for _, x := range []int{0, w - 1} {
		step := 1
		if x > 0 {
			step = -1
		}
		dark := 0
		for i := x; i < len(lum); i += w {
			if int(lum[i])+8 <= int(max(lum[i+2*step], lum[i+4*step])) {
				dark++
			}
		}
		if dark*5 < h*4 {
			framed = false
			break
		}
	}
	xs := []int{0}
	for _, x := range g.VLines {
		if x > 6 && x < w-7 {
			xs = append(xs, x)
		}
	}
	if len(xs) < 3 {
		return nil
	}
	xs = append(xs, w-1)
	for i, x := range xs[1:] {
		if x-xs[i] < 24 {
			return nil
		}
	}
	var lines []int
	for y := 10; y < h-10; y++ {
		if ruleCoverage(lum, w, y, xs[len(xs)-2], w-1) >= 60 {
			lines = append(lines, y)
		}
	}
	lines = clusterCoords(lines, 3)
	fallback := !regularBody(lines, h)
	if fallback {
		lines = g.HLines
	}
	if !regularBody(lines, h) {
		return nil
	}
	ys := append(append([]int{0}, lines...), h-1)
	// A title spanning all columns shortens the vertical rules. Check
	// the body for a missed divider instead of assuming equal widths.
	var body []int
	for x := 8; x < w-8; x++ {
		if thinSupport(lum, lines[0]*w+x, w, 1, h-lines[0]) >= 75 {
			body = append(body, x)
		}
	}
	for _, x := range clusterCoords(body, 4) {
		i := 0
		for xs[i] < x {
			i++
		}
		if x-xs[i-1] >= 24 && xs[i]-x >= 24 {
			xs = append(xs, 0)
			copy(xs[i+1:], xs[i:])
			xs[i] = x
		}
	}
	nr, nc := len(ys)-1, len(xs)-1
	// Without side borders require a tight crop on both axes. Every
	// internal divider still needs local pixel support, including blank cells.
	tight := nr >= 6 && len(g.HLines) >= nr-1
	pitch := (xs[nc-1] + (nc-1)/2) / (nc - 1)
	for i, x := range xs[1:] {
		tolerance := 2
		if i == nc-1 {
			tolerance = max(3, pitch/10)
		}
		if abs(x-xs[i]-pitch) > tolerance {
			tight = false
			break
		}
	}
	// Reversed (white-on-fill) header rules are invisible to
	// thinSupport. Keep the existing layout in that case.
	darkHeader := 0
	for _, v := range lum[3*w : 4*w] {
		if v < 200 {
			darkHeader++
		}
	}
	if darkHeader*2 > w {
		tight = false
	}
	if (!framed || fallback) && !tight {
		return nil
	}
	if nr > maxGridCells/nc {
		return nil
	}
	hz, vt := make([]int, (nr+1)*nc), make([]int, nr*(nc+1))
	for r, y := range ys {
		for c, x := range xs {
			if c < nc {
				score := 100
				if r > 0 && r < nr {
					score = thinSupport(lum, y*w+x, 1, w, xs[c+1]-x)
					if score < 55 && fillBoundary(lum, w, y, x, xs[c+1]) {
						score = 100
					}
					if score < 55 && (r == 1 || score > 35) {
						return nil
					}
					if score < 55 {
						score = 0
					}
				}
				hz[r*nc+c] = score
			}
			if r < nr {
				score := 100
				if c > 0 && c < nc {
					score = thinSupport(lum, y*w+x, w, 1, ys[r+1]-y)
					// Centered title strokes can resemble a short vertical
					// rule. Only relax the interior, never the flanking dividers.
					if tight && r == 0 && c > 1 && c < nc-1 && score < 50 && vt[1] <= 20 {
						score = 0
					}
					if score < 50 && (r > 0 || score > 20) {
						return nil
					}
				}
				vt[r*(nc+1)+c] = score
			}
		}
	}
	regions := rectangles(hz, vt, nr, nc)
	title := false
	spans := 0
	for _, a := range regions {
		if a.Right-a.Left > 1 {
			if a.Top != 0 || a.Right-a.Left != nc {
				return nil
			}
			title = true
		}
		if a.Bottom-a.Top > 1 {
			spans++
		}
	}
	if len(regions) == 0 {
		return nil
	}
	merged := framed && (title || spans >= 2)
	if !merged && (!tight || spans > 0 || !title && len(g.Regions) > 0 && !emptyBand(lum, w, xs, ys)) {
		return nil
	}
	return &TableGrid{Width: w, Height: h, HLines: ys, VLines: xs, Regions: regions}
}

// A selection can have two dark strokes with a one-pixel gap.
// Test both widths and tolerate a one-pixel offset after clustering.
func thinSupport(lum []byte, base, step, across, length int) int {
	best := 0
	for shift := -1; shift <= 1; shift++ {
		hits := 0
		for i := 3; i < length-3; i++ {
			k := base + i*step + shift*across
			near := min(lum[k-across], lum[k+across])
			far := min(lum[k-2*across], lum[k+2*across])
			if int(lum[k])+8 <= int(max(near, far)) {
				hits++
			}
		}
		best = max(best, hits)
	}
	return best * 100 / (length - 6)
}

// A fully empty band cannot be reconstructed from OCR coordinates.
// Keep normal text assignment on dense sheets with an interior grid.
func emptyBand(lum []byte, w int, xs, ys []int) bool {
	columns := make([]bool, len(xs)-1)
	for r, y := range ys[1:] {
		row := false
		for c, x := range xs[1:] {
		scan:
			for j := ys[r] + 3; j < y-3; j++ {
				for _, v := range lum[j*w+xs[c]+3 : j*w+x-3] {
					if v < 145 {
						row = true
						columns[c] = true
						break scan
					}
				}
			}
		}
		if !row {
			return true
		}
	}
	for _, ink := range columns {
		if !ink {
			return true
		}
	}
	return false
}
