package ocr

import "image"

// Measure local dark strokes without counting the intersections.
func ruleCoverage(lum []byte, w, y, l, r int) int {
	hits := 0
	for x := l + 3; x < r-3; x++ {
		i := y*w + x
		if int(lum[i])+8 <= int(min(lum[i-2*w], lum[i+2*w])) {
			hits++
		}
	}
	return hits * 100 / (r - l - 6)
}

// A cell fill can replace a thin rule. Require a consistent shade
// change across most of the field, not just a few dark text strokes.
func fillBoundary(lum []byte, w, y, l, r int) bool {
	lighter, darker := 0, 0
	for x := l + 3; x < r-3; x++ {
		i := y*w + x
		upper, lower := int(lum[i-2*w]), int(lum[i+2*w])
		if abs(upper-int(lum[i-3*w])) > 5 || abs(lower-int(lum[i+3*w])) > 5 {
			continue
		}
		if upper-lower >= 8 {
			darker++
		} else if lower-upper >= 8 {
			lighter++
		}
	}
	return max(lighter, darker)*100 >= (r-l-6)*55
}

// A cropped sheet may retain its row dividers but lose one or both
// outside edges. Allow the header to be taller than the detail rows.
func parallelGroups(img *image.RGBA, lum []byte, g *TableGrid) *TableGrid {
	w, h := g.Width, g.Height
	lines := g.HLines
	if len(g.VLines) < 2 || !regularBody(lines, h) {
		return nil
	}
	xs := g.VLines
	if xs[0] <= 5 {
		xs = xs[1:]
	}
	if len(xs) > 0 && w-xs[len(xs)-1] <= 5 {
		xs = xs[:len(xs)-1]
	}
	if len(xs) < 2 || len(lines)+1 > maxGridCells/(len(xs)+1) {
		return nil
	}
	xs = append(append([]int{0}, xs...), w-1)
	for c := 1; c < len(xs); c++ {
		if xs[c]-xs[c-1] < 24 {
			return nil
		}
	}
	ys := append(append([]int{0}, lines...), h-1)
	return verticalGroups(img, lum, xs, ys, false)
}

// Never copy a neighboring span. Each column needs independent evidence
// of an open boundary; at least one detail column must separate every row.
func verticalGroups(img *image.RGBA, lum []byte, xs, ys []int, overlay bool) *TableGrid {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	nr, nc := len(ys)-1, len(xs)-1
	anchors := make([]int, nc)
	groups := make([]int, nc)
	regions := make([]TableRegion, 0, nr*nc)
	for r, y := range ys[:nr] {
		for c, x := range xs[:nc] {
			if c > 0 && edgeStrength(lum, y*w+x, w, 1, ys[r+1]-y) < minEdgeSupport {
				return nil
			}
			if r > 0 {
				right := xs[c+1]
				support := 0
				for j := y - 1; j <= y+1; j++ {
					support = max(support, ruleCoverage(lum, w, j, x, right))
				}
				if support < 55 && fillBoundary(lum, w, y, x, right) {
					support = 100
				}
				if support < 55 && !(overlay && r == 1 && c == 0 && redHeader(img, y, x, right)) {
					if r == 1 || support > 40 || (overlay && c != 0) {
						return nil
					}
					a := &regions[anchors[c]]
					if a.Top == r-1 {
						groups[c]++
					}
					a.Bottom = r + 1
					continue
				}
			}
			anchors[c] = len(regions)
			regions = append(regions, TableRegion{r, c, r + 1, c + 1})
		}
	}
	detail, repeated := false, false
	for _, n := range groups {
		if n == 1 {
			return nil
		}
		detail = detail || n == 0
		repeated = repeated || n >= 2
	}
	if !detail || !repeated {
		return nil
	}
	return &TableGrid{Width: w, Height: h, HLines: ys, VLines: xs, Regions: regions}
}

// The first band is a separate header and can have a different height.
func regularBody(lines []int, h int) bool {
	if len(lines) < 4 || lines[0] < 12 || h-1-lines[len(lines)-1] < 12 {
		return false
	}
	pitch := float64(h-lines[0]) / float64(len(lines))
	if pitch < 12 || float64(lines[0]) < pitch*.7 || float64(lines[0]) > pitch*1.7 {
		return false
	}
	for i, y := range lines {
		if abs(y-lines[0]-int(float64(i)*pitch+.5)) > 2 || i > 0 && y-lines[i-1] < 12 {
			return false
		}
	}
	return true
}
