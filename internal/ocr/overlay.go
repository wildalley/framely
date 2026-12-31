package ocr

import "image"

func redSegment(img *image.RGBA, start, step, length int) bool {
	count := 0
	for i := 0; i < length; i++ {
		p := img.Pix[start+i*step:]
		if int(p[0])-max(int(p[1]), int(p[2])) > 100 {
			count++
		}
	}
	return count*4 >= 3*length
}

// A thick annotation can obscure the header rule itself.
func redHeader(img *image.RGBA, y, left, right int) bool {
	for j := y - 2; j <= y+2; j++ {
		if redSegment(img, j*img.Stride+4*left, 4, right-left) {
			return true
		}
	}
	return false
}

// A long red frame can run parallel to the real grid. Only inspect
// first-column groups when a side of the frame follows the crop edge.
func overlayGroups(img *image.RGBA, lum []byte, g *TableGrid) *TableGrid {
	w, h := g.Width, g.Height
	if len(g.HLines) < 4 || len(g.VLines) == 0 || h < 72 {
		return nil
	}
	red := func(x int) bool { return redSegment(img, 4*x, img.Stride, h) }
	framed := false
	for x := 0; x < min(w/8, 9); x++ {
		if red(x) {
			framed = true
			break
		}
	}
	if !framed {
		return nil
	}
	xs := overlayColumns(lum, g, red)
	if len(xs) < 3 {
		return nil
	}
	// Measure the detail column alone. A line can be too short for
	// global detection when it stops at the merged label.
	var lines []int
	for y := 10; y < h-10; y++ {
		if ruleCoverage(lum, w, y, xs[1], xs[2]) >= 65 {
			lines = append(lines, y)
		}
	}
	lines = clusterCoords(lines, 3)
	nr, nc := len(lines)+1, len(xs)-1
	if nr < 5 || nr > maxGridCells/nc {
		return nil
	}
	if n, ok := croppedAxis(lines, h); !ok || n != nr {
		return nil
	}
	ys := append(append([]int{0}, lines...), h-1)
	return verticalGroups(img, lum, xs, ys, true)
}

func overlayColumns(lum []byte, g *TableGrid, red func(int) bool) []int {
	w, h := g.Width, g.Height
	xs := g.VLines
	if len(xs) == 1 {
		// An inner frame edge may have clustered with the divider.
		// Require an independent dark line on the detail side.
		mid := xs[0]
		if mid < 30 || mid > w-30 {
			return nil
		}
		best, at := 0, 0
		for x := mid - 8; x <= mid+8; x++ {
			if red(x) {
				continue
			}
			n := 0
			for i := x; i < len(lum); i += w {
				if int(lum[i])+8 <= int(min(lum[i-1], lum[i+1])) {
					n++
				}
			}
			if n > best {
				best, at = n, x
			}
		}
		if best*4 < h*3 {
			return nil
		}
		xs = []int{0, at, w - 1}
	} else if len(xs) < 3 || xs[0] > 6 || w-xs[len(xs)-1] > 6 {
		return nil
	}
	for c := 1; c < len(xs); c++ {
		if xs[c]-xs[c-1] < 24 {
			return nil
		}
	}
	return xs
}
