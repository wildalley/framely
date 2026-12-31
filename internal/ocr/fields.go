package ocr

import (
	"image"
	"regexp"
	"sort"
	"strings"
)

var calendarField = regexp.MustCompile("^(?:[0-9]{4}年)?(?:0?[1-9]|1[0-2])月(?:0?[1-9]|[12][0-9]|3[01])日")

// A date and a left-aligned name may be detected as a single word.
// Require both headers and independent pairs in the same two columns.
// Split only the layout copy, never the OCR transcript.
func splitDateNames(g *TableGrid, boxes []textBox) []textBox {
	if g == nil || len(g.HLines) < 3 || len(g.VLines) == 0 || (len(g.Regions) > 0 && len(g.Regions) != (len(g.HLines)-1)*(len(g.VLines)-1)) {
		return boxes
	}
	col := func(x float64) int {
		return sort.Search(len(g.VLines), func(i int) bool { return float64(g.VLines[i]) > x })
	}
	row := func(y float64) int {
		return sort.Search(len(g.HLines), func(i int) bool { return float64(g.HLines[i]) > y })
	}
	dates, names := map[int]bool{}, map[int]bool{}
	for _, b := range boxes {
		if b.cy >= float64(g.HLines[0]) {
			continue
		}
		if strings.HasSuffix(b.text, "日期") {
			dates[col(b.cx)] = true
		}
		if b.text == "姓名" {
			names[col(b.cx)] = true
		}
	}
	if len(dates) == 0 || len(names) == 0 {
		return boxes
	}
	type pos struct{ r, c int }
	occupied := make(map[pos]int, len(boxes))
	for i, b := range boxes {
		k := pos{row(b.cy), col(b.cx)}
		if _, ok := occupied[k]; ok {
			occupied[k] = -1
		} else {
			occupied[k] = i
		}
	}
	peers := map[int]int{}
	for k, i := range occupied {
		if k.r == 0 || i < 0 || !dates[k.c] || !names[k.c+1] || calendarField.FindString(boxes[i].text) != boxes[i].text {
			continue
		}
		if j, ok := occupied[pos{k.r, k.c + 1}]; ok && j >= 0 && fieldName(boxes[j].text) {
			peers[k.c]++
		}
	}
	var extra []textBox
	for i, b := range boxes {
		c := col(b.minX)
		if peers[c] < 2 || col(b.maxX) != c+1 {
			continue
		}
		r := row(b.cy)
		if r == 0 {
			continue
		}
		l, left := occupied[pos{r, c}]
		j, right := occupied[pos{r, c + 1}]
		if (left && l != i) || (right && j != i) {
			continue
		}
		date := calendarField.FindString(b.text)
		name := strings.TrimSpace(b.text[len(date):])
		x := float64(g.VLines[c])
		if date == "" || !fieldName(name) || x-b.minX < b.h || b.maxX-x < b.h*.6 {
			continue
		}
		a := b
		a.text, a.maxX, a.cx, a.w = date, x, (b.minX+x)/2, x-b.minX
		b.text, b.minX, b.cx, b.w = name, x, (x+b.maxX)/2, b.maxX-x
		boxes[i] = a
		extra = append(extra, b)
	}
	return append(boxes, extra...)
}

func fieldName(s string) bool {
	n := 0
	for _, r := range s {
		if !isHanNameChar(r) {
			return false
		}
		n++
	}
	return n >= 2 && n <= 4
}

// A hollow Excel selection cursor can be read as a plus. Restrict this
// exception to a single mark in an otherwise unused final result column.
func withoutSheetCursor(img *image.RGBA, lines []Line, g *TableGrid) []Line {
	if g == nil || len(g.VLines) < 3 || len(g.HLines) < 4 || g.Height > 384 || g.Width > 384 {
		return nil
	}
	edge := float64(g.VLines[len(g.VLines)-1])
	mark := -1
	header := false
	for i, l := range lines {
		if (l.Box[0].X+l.Box[2].X)/2 <= edge {
			continue
		}
		if (l.Box[0].Y+l.Box[2].Y)/2 < float64(g.HLines[0]) {
			header = true
			continue
		}
		if mark >= 0 || l.Text != "+" || l.Confidence >= .95 {
			return nil
		}
		mark = i
	}
	if mark < 0 || !header || !hollowCross(img, lines[mark]) {
		return nil
	}
	out := make([]Line, 0, len(lines)-1)
	return append(append(out, lines[:mark]...), lines[mark+1:]...)
}

func hollowCross(img *image.RGBA, l Line) bool {
	rect := image.Rect(int(l.Box[0].X), int(l.Box[0].Y), int(l.Box[2].X)+1, int(l.Box[2].Y)+1).Intersect(img.Bounds())
	if rect.Dx() > 32 || rect.Dy() > 32 {
		return false
	}
	dark := func(x, y int) bool { p := img.RGBAAt(x, y); return int(p.R)+2*int(p.G)+int(p.B) < 4*175 }
	var ink image.Rectangle
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			if dark(x, y) {
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if ink.Dx() < 7 || ink.Dy() < 7 || abs(ink.Dx()-ink.Dy()) > 2 {
		return false
	}
	x, y := (ink.Min.X+ink.Max.X)/2, (ink.Min.Y+ink.Max.Y)/2
	if dark(x, y) || dark(x-1, y) || dark(x, y-1) {
		return false
	}
	for _, p := range []image.Point{{x, ink.Min.Y}, {x, ink.Max.Y - 1}, {ink.Min.X, y}, {ink.Max.X - 1, y}} {
		if !dark(p.X, p.Y) {
			return false
		}
	}
	for _, i := range []int{ink.Min.X + 1, ink.Max.X - 2} {
		for _, j := range []int{ink.Min.Y + 1, ink.Max.Y - 2} {
			if dark(i, j) {
				return false
			}
		}
	}
	return true
}
