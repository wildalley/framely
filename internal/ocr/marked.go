package ocr

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// A selection border or callout can cover the dividers of empty result
// columns. Only extend a measured grid at its right edge when every header
// independently supports the same pitch and every row has a visible rule.
func markedRecords(g *TableGrid, boxes []textBox) (Table, bool) {
	if g == nil || len(g.HLines) == 0 || len(g.HLines) > 32 ||
		(len(g.Regions) > 0 && len(g.Regions) != (len(g.HLines)-1)*(len(g.VLines)-1)) {
		return Table{}, false
	}
	if t, ok := headerOnlyColumns(g, boxes); ok {
		return t, true
	}
	if len(g.VLines) == 0 {
		return Table{}, false
	}
	nr := len(g.HLines) + 1
	dy := float64(g.Height) / float64(nr)
	if dy < 12 || dy > 48 {
		return Table{}, false
	}
	for i, y := range g.HLines {
		if math.Abs(float64(y)-float64(i+1)*dy) > 2 {
			return Table{}, false
		}
	}
	nc := 0
	for _, b := range boxes {
		if b.cy < float64(g.HLines[0]) {
			nc++
		}
	}
	missing := nc - 1 - len(g.VLines)
	if nc < 3 || missing < 0 || missing > 2 || nc > maxGridCells/nr {
		return Table{}, false
	}
	dx := float64(g.Width) / float64(nc)
	if dx < 30 {
		return Table{}, false
	}
	for i, x := range g.VLines {
		if math.Abs(float64(x)-float64(i+1)*dx) > 3 {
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
	for _, b := range boxes {
		if b.cy >= float64(g.HLines[0]) {
			continue
		}
		c := int(b.cx / dx)
		if c < 0 || c >= nc || !recordPosition(b, c, dx) || rows[0][c].Text != "" || !strings.ContainsFunc(b.text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			return Table{}, false
		}
		rows[0][c].Text = b.text
	}
	serial := missing == 0 && nr >= 4 && rows[0][0].Text == "序号" && rows[0][1].Text == "姓名"
	if !serial && missing == 0 {
		return Table{}, false
	}
	splits, formulas := 0, 0
	for _, b := range boxes {
		r := int(b.cy / dy)
		if r < 0 || r >= nr || math.Abs(b.cy/dy-float64(r)-.5) > .29 || b.h > 1.75*dy {
			return Table{}, false
		}
		if (r == 0) != (b.cy < float64(g.HLines[0])) {
			return Table{}, false
		}
		if r == 0 {
			continue
		}
		c := int(b.cx / dx)
		if c < 0 || c >= nc {
			return Table{}, false
		}
		row := rows[r]
		if serial && b.minX < dx-4 && b.maxX > dx+4 {
			tail := strings.TrimLeft(b.text, "0123456789")
			name := strings.TrimSpace(tail)
			if len(tail) == len(b.text) || !fieldName(name) || row[0].Text != "" || row[1].Text != "" || b.maxX > 2*dx {
				return Table{}, false
			}
			row[0].Text = strings.TrimSuffix(b.text, tail)
			row[1].Text = name
			splits++
			continue
		}
		// Excel displays an edited formula across otherwise empty cells.
		// Assign by its leading edge and leave its exact text intact.
		if missing > 0 && strings.HasPrefix(b.text, "=") && math.Abs(b.minX-float64(nc-missing)*dx) < dx*.15 {
			c = nc - missing
			formulas++
		} else if !recordPosition(b, c, dx) || c >= nc-missing ||
			(!(serial && c == 1 && fieldName(b.text)) && !plainAmount.MatchString(b.text) && !clockValue.MatchString(b.text)) {
			return Table{}, false
		}
		if row[c].Text != "" {
			return Table{}, false
		}
		row[c].Text = b.text
	}
	if serial && splits < 2 || formulas > 1 {
		return Table{}, false
	}
	for _, row := range rows[1:] {
		blanks := 0
		for _, cell := range row[:nc-missing] {
			if cell.Text == "" {
				blanks++
			}
		}
		if blanks > 0 && !(missing > 0 && blanks == 1 && strings.HasPrefix(row[nc-missing].Text, "=")) {
			return Table{}, false
		}
	}
	return Table{Rows: rows, Source: "grid"}, true
}

// A taller heading can shift every inferred row. Locate the body by
// actual rules, then verify the repeated pitch independently of the header.
// With no vertical rules, insist on centered, complete data columns.
func headerOnlyColumns(g *TableGrid, boxes []textBox) (Table, bool) {
	nr := len(g.HLines) + 1
	if nr < 4 || len(boxes) < nr+1 {
		return Table{}, false
	}
	first := g.HLines[0]
	dy := float64(g.Height-first) / float64(nr-1)
	if dy < 12 || dy > 48 || float64(first) < .7*dy || float64(first) > 1.65*dy {
		return Table{}, false
	}
	for i, y := range g.HLines {
		if math.Abs(float64(y-first)-float64(i)*dy) > 2 {
			return Table{}, false
		}
	}
	nc := 0
	for _, b := range boxes {
		if b.cy < float64(first) {
			nc++
		}
	}
	ruled := len(g.VLines) > 0
	if nc < 2 || nc > maxGridCells/nr || len(boxes) > nr*(nc-1)+1 || (ruled && len(g.VLines) != nc-1) || (!ruled && nc < 3) {
		return Table{}, false
	}
	dx := float64(g.Width) / float64(nc)
	if dx < 30 {
		return Table{}, false
	}
	for i, x := range g.VLines {
		if math.Abs(float64(x)-float64(i+1)*dx) > 3 {
			return Table{}, false
		}
	}
	rows := make([][]TableCell, nr)
	for i := range rows {
		rows[i] = make([]TableCell, nc)
		for c := range rows[i] {
			rows[i][c] = recordCell("")
		}
	}
	last := 0
	for _, b := range boxes {
		r := sort.Search(len(g.HLines), func(i int) bool { return float64(g.HLines[i]) > b.cy })
		c := int(b.cx / dx)
		top, h := 0., float64(first)
		if r > 0 {
			top, h = float64(g.HLines[r-1]), dy
			last = max(last, c)
		}
		if c < 0 || c >= nc || math.Abs((b.cy-top)/h-.5) > .26 || b.h > 1.75*h || !recordPosition(b, c, dx) ||
			(!ruled && math.Abs(b.cx/dx-float64(c)-.5) > .19) || rows[r][c].Text != "" {
			return Table{}, false
		}
		rows[r][c].Text = b.text
	}
	if last >= nc-1 || last < nc-3 || (!ruled && last != nc-2) {
		return Table{}, false
	}
	numeric := false
	for c, header := range rows[0] {
		if !strings.ContainsFunc(header.Text, isHanNameChar) {
			return Table{}, false
		}
		if c > last {
			continue
		}
		var valid func(string) bool
		count := 0
		for _, row := range rows[1:] {
			v := row[c].Text
			if v == "" {
				continue
			}
			if valid == nil {
				switch {
				case clockValue.MatchString(v):
					valid = clockValue.MatchString
					numeric = true
				case plainAmount.MatchString(v):
					valid = plainAmount.MatchString
					numeric = true
				case ruled && calendarField.FindString(v) == v:
					valid = func(s string) bool { return calendarField.FindString(s) == s }
				default:
					valid = fieldName
				}
			}
			if !valid(v) {
				return Table{}, false
			}
			count++
		}
		if count != nr-1 && (!ruled || c == 0 || count < 3 || count < nr-2) {
			return Table{}, false
		}
	}
	if !numeric {
		return Table{}, false
	}
	source := "hybrid"
	if ruled {
		source = "grid"
	}
	return Table{Rows: rows, Source: source}, true
}
