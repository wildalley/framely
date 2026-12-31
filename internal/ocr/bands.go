package ocr

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

// A tight selection can omit all four outer rules. Keep the measured
// interior bands even if padded detections overlap across several rows.
// Only accept complete records and isolated, bounded separator rows.
func measuredBands(g *TableGrid, boxes []textBox) (Table, bool) {
	if g == nil || len(g.HLines) < 3 || len(g.VLines) < 2 || len(g.Regions) != (len(g.HLines)-1)*(len(g.VLines)-1) {
		return Table{}, false
	}
	nr, nc := len(g.HLines)+1, len(g.VLines)+1
	if nr > maxGridCells/nc || len(boxes) < (nr/2+1)*nc {
		return Table{}, false
	}
	if n, ok := croppedAxis(g.HLines, g.Height); !ok || n != nr {
		return Table{}, false
	}
	if n, ok := croppedAxis(g.VLines, g.Width); !ok || n != nc {
		return Table{}, false
	}
	rows := make([][]TableCell, nr)
	counts := make([]int, nr)
	for r := range rows {
		rows[r] = make([]TableCell, nc)
		for c := range rows[r] {
			rows[r][c] = recordCell("")
		}
	}
	dx, dy := float64(g.Width)/float64(nc), float64(g.Height)/float64(nr)
	first := make(map[int]textBox)
	for _, b := range boxes {
		r := sort.Search(len(g.HLines), func(i int) bool { return float64(g.HLines[i]) > b.cy })
		c := sort.Search(len(g.VLines), func(i int) bool { return float64(g.VLines[i]) > b.cx })
		if math.Abs(b.cy/dy-float64(r)-.5) > .28 || b.h > 2*dy || !recordPosition(b, c, dx) {
			return Table{}, false
		}
		cell := &rows[r][c]
		if cell.Text != "" {
			// A thin Chinese numeral can be detected apart from its suffix.
			a, ok := first[r]
			if c != 0 || !ok || !singleHanBox(b) || math.Abs(a.cy-b.cy) > dy*.2 {
				return Table{}, false
			}
			if a.cx > b.cx {
				a, b = b, a
			}
			if !strings.Contains("一二三四五六七八九十", a.text) || b.cx-a.cx < dy*.45 || b.cx-a.cx > dy*1.3 {
				return Table{}, false
			}
			cell.Text = a.text + b.text
			delete(first, r)
			continue
		}
		if c == 0 && singleHanBox(b) {
			first[r] = b
		}
		cell.Text = b.text
		counts[r]++
	}
	for r, n := range counts {
		if n == nc {
			continue
		}
		if n != 0 || r < 2 || r == nr-1 || counts[r-1] != nc || counts[r+1] != nc {
			return Table{}, false
		}
	}
	return Table{Rows: rows, Source: "grid"}, true
}

func singleHanBox(b textBox) bool {
	r, n := utf8.DecodeRuneInString(b.text)
	return n == len(b.text) && isHanNameChar(r)
}

// A duration field often has only a heading or a single example value.
// Require clock entries throughout the preceding column(s), plus measured
// row boundaries. Never fill the result from the displayed times.
func durationRecords(g *TableGrid, boxes []textBox, medH float64) (Table, bool) {
	if g == nil || len(g.HLines) < 3 || len(g.VLines) == 0 || len(g.HLines) > 32 ||
		(len(g.Regions) > 0 && len(g.Regions) != (len(g.HLines)-1)*(len(g.VLines)-1)) {
		return Table{}, false
	}
	possible := false
	for _, b := range boxes {
		if b.cy < float64(g.HLines[0]) && strings.Contains(b.text, "时长") {
			possible = true
			break
		}
	}
	if !possible {
		return Table{}, false
	}
	rows := groupTextRows(boxes, medH, false)
	if len(rows) < 5 || len(rows) > len(g.HLines)+2 {
		return Table{}, false
	}
	head := rows[0]
	n := len(head)
	if n < 3 || n > maxGridCells/len(rows) || n > len(g.VLines)+1 || !strings.Contains(head[n-1].text, "时长") {
		return Table{}, false
	}
	titles := make([]string, n)
	for i, b := range head {
		titles[i] = b.text
	}
	// Only split the final caption if the previous heading shares its
	// time suffix and a value separately anchors the result column.
	split := false
	if before, after, ok := strings.Cut(titles[n-1], "时间"); ok && before != "" && strings.Contains(after, "时长") && strings.HasSuffix(titles[n-2], "时间") {
		titles[n-1] = before + "时间"
		titles = append(titles, after)
		split = true
	}
	nc := len(titles)
	dy := float64(g.Height) / float64(len(rows))
	if dy < 12 || dy > 48 {
		return Table{}, false
	}
	for i, y := range g.HLines {
		k := len(rows) - len(g.HLines) + i
		if math.Abs(float64(y)-float64(k)*dy) > 3 {
			return Table{}, false
		}
	}
	aligned := false
	for _, v := range g.VLines {
		for j := 1; j < n; j++ {
			if float64(v) >= head[j-1].maxX-medH*.4 && float64(v) <= head[j].minX+medH*.4 {
				aligned = true
			}
		}
	}
	if !aligned {
		return Table{}, false
	}
	t := Table{Rows: make([][]TableCell, len(rows)), Source: "hybrid"}
	populated := 0
	for r, row := range rows {
		cells := make([]TableCell, nc)
		for c := range cells {
			cells[c] = recordCell("")
		}
		if r == 0 {
			for c, s := range titles {
				cells[c].Text = s
			}
		} else {
			if len(row) != nc-1 && len(row) != nc {
				return Table{}, false
			}
			if len(row) == nc {
				populated++
			}
			for c, b := range row {
				if math.Abs(b.cy-(float64(r)+.5)*dy) > .32*dy || (c > 0 && !clockValue.MatchString(b.text)) {
					return Table{}, false
				}
				if c < nc-1 && (b.cx < head[c].minX-medH*.3 || b.cx > head[c].maxX+medH*.3 || math.Abs(b.cx-rows[1][c].cx) > medH*.75) {
					return Table{}, false
				}
				if c == nc-1 && (b.cx < head[n-1].minX || b.cx > head[n-1].maxX+medH*.3 || b.minX < row[c-1].maxX || (split && b.cx <= head[n-1].cx)) {
					return Table{}, false
				}
				cells[c].Text = b.text
			}
		}
		t.Rows[r] = cells
	}
	if populated > 1 || (split && populated != 1) {
		return Table{}, false
	}
	return t, true
}
