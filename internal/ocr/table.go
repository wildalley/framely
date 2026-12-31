package ocr

import (
	"bytes"
	"encoding/csv"
	"image"
	"math"
	"regexp"
	"sort"
	"strings"
)

// TableGrid holds visual horizontal and vertical rule coordinates detected
// from the source image before it is released.
type TableGrid struct {
	Regions []TableRegion `json:"regions,omitempty"`
	Width   int           `json:"width,omitempty"`
	Height  int           `json:"height,omitempty"`
	HLines  []int         `json:"hLines,omitempty"`
	VLines  []int         `json:"vLines,omitempty"`
}

// TableCell is a single logical cell in an extracted table.
type TableCell struct {
	Text    string
	ColSpan int  // >= 1 for visible cells; 0 when Covered is true
	RowSpan int  // >= 1 for visible cells; 0 when Covered is true
	Covered bool // covered by an earlier spanning cell
}

// Table is a structured 2D table reconstructed from OCR text boxes and
// optional visual gridlines.
type Table struct {
	Rows   [][]TableCell
	Source string // "grid", "hybrid", or "layout"
}

// IsEmpty reports whether the table has no rows or columns.
func (t Table) IsEmpty() bool { return len(t.Rows) == 0 || t.NumCols() == 0 }

// NumRows returns the number of rows in the table.
func (t Table) NumRows() int { return len(t.Rows) }

// NumCols returns the number of columns in the table.
func (t Table) NumCols() int {
	if len(t.Rows) == 0 {
		return 0
	}
	return len(t.Rows[0])
}

// LooksLikeTable reports whether the reconstructed grid exhibits clear
// multi-row, multi-column tabular structure.
func (t Table) LooksLikeTable() bool {
	if t.NumRows() < 2 || t.NumCols() < 2 {
		return false
	}
	multiColRows := 0
	for _, row := range t.Rows {
		filled := 0
		for _, cell := range row {
			if !cell.Covered && strings.TrimSpace(cell.Text) != "" {
				filled++
			}
		}
		if filled >= 2 {
			multiColRows++
		}
	}
	return multiColRows >= 2
}

// Clone returns a deep copy of the table.
func (t Table) Clone() Table {
	out := Table{Source: t.Source}
	if len(t.Rows) == 0 {
		return out
	}
	out.Rows = make([][]TableCell, len(t.Rows))
	for r, row := range t.Rows {
		out.Rows[r] = append([]TableCell(nil), row...)
	}
	return out
}

// TSV formats the table as tab-separated values suitable for pasting directly
// into Excel, WPS, LibreOffice Calc, Google Sheets, or Feishu/Notion tables.
func (t Table) TSV() string {
	if t.IsEmpty() {
		return ""
	}
	var b strings.Builder
	for r, row := range t.Rows {
		if r > 0 {
			b.WriteByte('\n')
		}
		for c, cell := range row {
			if c > 0 {
				b.WriteByte('\t')
			}
			text := ""
			if !cell.Covered {
				text = cell.Text
			}
			if strings.ContainsAny(text, "\t\n\r\"") {
				b.WriteByte('"')
				b.WriteString(strings.ReplaceAll(text, `"`, `""`))
				b.WriteByte('"')
			} else {
				b.WriteString(text)
			}
		}
	}
	return b.String()
}

// CSV encodes the table as UTF-8 with BOM and CRLF line endings so Microsoft
// Excel opens Chinese text directly without mojibake.
func (t Table) CSV() ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	for _, row := range t.Rows {
		rec := make([]string, len(row))
		for c, cell := range row {
			if !cell.Covered {
				rec[c] = cell.Text
			}
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Markdown formats the table as a GitHub-Flavored Markdown table.
func (t Table) Markdown(headerRow bool) string {
	if t.IsEmpty() {
		return ""
	}
	cols := t.NumCols()
	escape := func(s string) string {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
		s = strings.ReplaceAll(s, "|", `\|`)
		s = strings.ReplaceAll(s, "\n", "<br>")
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	writeRow := func(vals []string) {
		b.WriteByte('|')
		for _, v := range vals {
			b.WriteByte(' ')
			b.WriteString(v)
			b.WriteString(" |")
		}
		b.WriteByte('\n')
	}
	sep := make([]string, cols)
	for i := range sep {
		sep[i] = "---"
	}
	if !headerRow {
		header := make([]string, cols)
		for i := range header {
			header[i] = ExcelColName(i)
		}
		writeRow(header)
		writeRow(sep)
	}
	for r, row := range t.Rows {
		vals := make([]string, cols)
		for c := range cols {
			if !row[c].Covered {
				vals[c] = escape(row[c].Text)
			}
		}
		writeRow(vals)
		if headerRow && r == 0 {
			writeRow(sep)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// Table reconstructs a 2D table from the recognition result and any detected
// visual gridlines.
func (r Result) Table() Table {
	if r.tableLines != nil {
		return ExtractTable(r.tableLines, r.Grid)
	}
	return ExtractTable(r.Lines, r.Grid)
}

// DetectTableGrid scans img for crisp horizontal and vertical table rules.
// It supports both light-mode and dark-mode thin 1-3px borders as well as
// clean alternating-row boundaries, returning nil when no gridlines are found.
func DetectTableGrid(img *image.RGBA) *TableGrid {
	if img == nil {
		return nil
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w < 48 || h < 32 {
		return nil
	}
	// Downsample very large images uniformly only if huge? Wait: 1px table
	// gridlines vanish on heavy downsampling, and luminance scan on up to
	// 4000x4000 takes only ~12 ms in Go. Skip images exceeding 16M pixels.
	if int64(w)*int64(h) > 16_000_000 {
		return nil
	}

	lum := make([]uint8, w*h)
	for y := range h {
		srcRow := img.Pix[y*img.Stride : y*img.Stride+w*4]
		dstRow := lum[y*w : (y+1)*w]
		for x := range w {
			o := x * 4
			r, g, b := int(srcRow[o]), int(srcRow[o+1]), int(srcRow[o+2])
			dstRow[x] = uint8((299*r + 587*g + 114*b + 500) / 1000)
		}
	}

	minHRun := max(36, w/7)
	minHSeg := max(18, w/24)
	minHTotal := max(minHRun, w/3)
	var rawH []int
	for y := 2; y < h-2; y++ {
		row := lum[y*w:]
		up1, dn1 := lum[(y-1)*w:], lum[(y+1)*w:]
		up2, dn2 := lum[(y-2)*w:], lum[(y+2)*w:]
		run, maxRun, total := 0, 0, 0
		for x := 1; x < w-1; x++ {
			cur := int(row[x])
			smooth := abs(cur-int(row[x-1])) <= 10 && abs(cur-int(row[x+1])) <= 10
			isEdge := false
			if smooth {
				// 1-2px thin rule contrasting against both sides above and below.
				dUp := max(abs(cur-int(up1[x])), abs(cur-int(up2[x])))
				dDn := max(abs(cur-int(dn1[x])), abs(cur-int(dn2[x])))
				thinRule := dUp >= 8 && dDn >= 8 &&
					((cur < int(up2[x])-6 && cur < int(dn2[x])-6) ||
						(cur > int(up2[x])+6 && cur > int(dn2[x])+6) ||
						(cur < int(up1[x])-6 && cur < int(dn1[x])-6) ||
						(cur > int(up1[x])+6 && cur > int(dn1[x])+6))
				// Clean step boundary (e.g., header fill or zebra row transition).
				stepEdge := abs(int(up1[x])-int(dn1[x])) >= 8 &&
					abs(int(up1[x])-int(up2[x])) <= 4 &&
					abs(int(dn1[x])-int(dn2[x])) <= 4 &&
					abs(int(up1[x])-int(up1[x-1])) <= 6 &&
					abs(int(dn1[x])-int(dn1[x-1])) <= 6
				isEdge = thinRule || stepEdge
			}
			if isEdge {
				run++
			} else {
				if run >= minHSeg {
					total += run
				}
				if run > maxRun {
					maxRun = run
				}
				run = 0
			}
		}
		if run >= minHSeg {
			total += run
		}
		if run > maxRun {
			maxRun = run
		}
		if maxRun >= minHRun || total >= minHTotal {
			rawH = append(rawH, y)
		}
	}

	minVRun := max(28, h/7)
	// Intersections split a continuous column border into row-height runs.
	// Bound the run threshold, even for tables thousands of pixels tall.
	minVSeg := 16
	minVTotal := max(minVRun, h/3)
	if h > 16*24 {
		minVTotal = max(minVRun, h/2)
	}
	// Dense worksheets can break every vertical rule into runs shorter
	// than minVSeg. Count two-sided contrast independently of run length.
	compact := len(rawH) >= 4 && h <= 512 && w <= 640
	var rawV []int
	for x := 2; x < w-2; x++ {
		support, thin := 0, 0
		run, maxRun, total := 0, 0, 0
		for y := 1; y < h-1; y++ {
			off := y*w + x
			cur := int(lum[off])
			if compact {
				if int(lum[off-2])-cur >= 8 && int(lum[off+2])-cur >= 8 {
					support++
				}
				// A right-aligned digit can touch the second pixel beside
				// a one-pixel rule on nearly every row of a tiny sheet.
				if int(lum[off-1])-cur >= 8 && int(lum[off+1])-cur >= 8 {
					thin++
				}
			}
			smooth := abs(cur-int(lum[off-w])) <= 10 && abs(cur-int(lum[off+w])) <= 10
			isEdge := false
			if smooth {
				l1, r1 := int(lum[off-1]), int(lum[off+1])
				l2, r2 := int(lum[off-2]), int(lum[off+2])
				dL := max(abs(cur-l1), abs(cur-l2))
				dR := max(abs(cur-r1), abs(cur-r2))
				thinRule := dL >= 8 && dR >= 8 &&
					((cur < l2-6 && cur < r2-6) ||
						(cur > l2+6 && cur > r2+6) ||
						(cur < l1-6 && cur < r1-6) ||
						(cur > l1+6 && cur > r1+6))
				stepEdge := abs(l1-r1) >= 8 &&
					abs(l1-l2) <= 4 &&
					abs(r1-r2) <= 4 &&
					abs(l1-int(lum[off-w-1])) <= 6 &&
					abs(r1-int(lum[off-w+1])) <= 6
				isEdge = thinRule || stepEdge
			}
			if isEdge {
				run++
			} else {
				if run >= minVSeg {
					total += run
				}
				if run > maxRun {
					maxRun = run
				}
				run = 0
			}
		}
		if run >= minVSeg {
			total += run
		}
		if run > maxRun {
			maxRun = run
		}
		if maxRun >= minVRun || total >= minVTotal || support*5 >= h*4 || thin*10 >= h*9 {
			rawV = append(rawV, x)
		}
	}

	hLines := clusterCoords(rawH, 4)
	vLines := filterVerticalArtifacts(img, lum, hLines, clusterCoords(rawV, 4))
	if len(hLines) == 0 && len(vLines) == 0 {
		return nil
	}
	g := &TableGrid{Width: w, Height: h, HLines: hLines, VLines: vLines}
	if annotated := overlayGroups(img, lum, g); annotated != nil {
		return annotated
	}
	if grouped := groupedGrid(lum, g); grouped != nil {
		return grouped
	}
	if framed := framedGrid(lum, g); framed != nil {
		return framed
	}
	g.Regions = gridRegions(lum, w, hLines, vLines)
	if len(g.Regions) == 0 {
		if grouped := parallelGroups(img, lum, g); grouped != nil {
			return grouped
		}
	}
	// Existing regions can cover only the interior of a tight crop.
	if sparse := sparseGrid(lum, g); sparse != nil {
		return sparse
	}
	return g
}

// A repeated vertical stroke in the same character can pass the run
// detector. Test for contact with the horizontal rules before turning
// such an outlier into a column. Keep thin but continuous blank fields.
func filterVerticalArtifacts(img *image.RGBA, lum []byte, ys, xs []int) []int {
	if len(xs) < 3 || len(ys) < 3 {
		return xs
	}
	out := make([]int, 0, len(xs))
	for j, x := range xs {
		if j == 0 || j+1 == len(xs) {
			out = append(out, x)
			continue
		}
		neighbor := xs[j-1]
		if xs[j+1]-x < x-neighbor {
			neighbor = xs[j+1]
		}
		gap := abs(neighbor - x)
		// Allow a wider colored annotation only between broad fields.
		left := j
		if neighbor < x {
			left--
		}
		wide := left > 0 && left+2 < len(xs) && xs[left]-xs[left-1] >= 5*gap && xs[left+2]-xs[left+1] >= 5*gap
		if gap < 12 || gap <= 16 && wide {
			if redOverlay(img, ys, x, neighbor) {
				continue
			}
		} else if len(xs) >= 5 && len(ys) >= 5 && isolatedStroke(lum, img.Rect.Dx(), ys, x) {
			continue
		}
		out = append(out, x)
	}
	return out
}

// A red callout can run beside a neutral divider. Do not remove
// same-colored double rules or infer overlays from width alone.
func redOverlay(img *image.RGBA, ys []int, x, neighbor int) bool {
	red := 0
	for y := ys[0]; y < ys[len(ys)-1]; y++ {
		row := img.Pix[y*img.Stride:]
		if int(row[x*4])-int(row[x*4+1]) > 120 && abs(int(row[neighbor*4])-int(row[neighbor*4+1])) < 35 {
			red++
		}
	}
	return red*4 > 3*(ys[len(ys)-1]-ys[0])
}

// Require a gap at both ends of every band. Never infer a gap from
// rows that are too short to separate text from the intersections.
func isolatedStroke(lum []byte, w int, ys []int, x int) bool {
	for i, y := range ys[1:] {
		if y-ys[i] < 24 {
			return false
		}
		for _, at := range []int{ys[i] + 3, y - 3} {
			for col := x - 1; col <= x+1; col++ {
				k := at*w + col
				if col < 2 || col >= w-2 || abs(int(lum[k])-int(lum[k-2])) >= 8 || abs(int(lum[k])-int(lum[k+2])) >= 8 {
					return false
				}
			}
		}
	}
	return true
}

func clusterCoords(coords []int, tol int) []int {
	if len(coords) == 0 {
		return nil
	}
	sort.Ints(coords)
	var out []int
	start, sum, count := coords[0], coords[0], 1
	last := coords[0]
	for _, v := range coords[1:] {
		if v-last <= tol {
			sum += v
			count++
			last = v
		} else {
			_ = start
			out = append(out, (sum+count/2)/count)
			start, sum, count, last = v, v, 1, v
		}
	}
	out = append(out, (sum+count/2)/count)
	return out
}

type textBox struct {
	text       string
	minX, minY float64
	maxX, maxY float64
	cx, cy     float64
	w, h       float64
}

func toTextBoxes(lines []Line) []textBox {
	out := make([]textBox, 0, len(lines))
	for _, l := range lines {
		txt := strings.TrimSpace(l.Text)
		if txt == "" {
			continue
		}
		minX, minY := l.Box[0].X, l.Box[0].Y
		maxX, maxY := minX, minY
		for _, p := range l.Box[1:] {
			minX = math.Min(minX, p.X)
			minY = math.Min(minY, p.Y)
			maxX = math.Max(maxX, p.X)
			maxY = math.Max(maxY, p.Y)
		}
		w := math.Max(1, maxX-minX)
		h := math.Max(1, maxY-minY)
		out = append(out, textBox{
			text: txt,
			minX: minX, minY: minY, maxX: maxX, maxY: maxY,
			cx: (minX + maxX) / 2, cy: (minY + maxY) / 2,
			w: w, h: h,
		})
	}
	return out
}

func medianFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 16
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 0 {
		return (cp[mid-1] + cp[mid]) / 2
	}
	return cp[mid]
}

// ExtractTable reconstructs a 2D Table from OCR lines and optional visual gridlines.
func ExtractTable(lines []Line, grid *TableGrid) Table {
	t := extractTable(lines, grid)
	if t.Source == "grid" && len(t.Rows) >= 4 {
		joinNames(t, lines)
	}
	return t
}

// Distributed alignment may produce two separate character boxes.
// Only undo spaces added during layout in a clearly labeled name column.
func joinNames(t Table, lines []Line) {
	verbatim := map[string]bool{}
	for _, l := range lines {
		if strings.Contains(l.Text, " ") {
			verbatim[strings.TrimSpace(l.Text)] = true
		}
	}
	for c, header := range t.Rows[0] {
		if header.Text != "姓名" || header.ColSpan != 1 || header.RowSpan != 1 {
			continue
		}
		peers := 0
		var split []*TableCell
		for _, row := range t.Rows[1:] {
			cell := &row[c]
			if cell.ColSpan != 1 || cell.RowSpan != 1 {
				continue
			}
			chars := []rune(cell.Text)
			if len(chars) == 3 && chars[1] == ' ' && !verbatim[cell.Text] && isHanNameChar(chars[0]) && isHanNameChar(chars[2]) {
				split = append(split, cell)
			} else if len(chars) >= 2 && len(chars) <= 4 && strings.IndexFunc(cell.Text, func(r rune) bool { return !isHanNameChar(r) }) < 0 {
				peers++
			}
		}
		if peers >= 2 {
			for _, cell := range split {
				cell.Text = strings.Replace(cell.Text, " ", "", 1)
			}
		}
	}
}
func isHanNameChar(r rune) bool { return r >= '一' && r <= '鿿' }

func extractTable(lines []Line, grid *TableGrid) Table {
	boxes := toTextBoxes(lines)
	if len(boxes) == 0 {
		return Table{}
	}
	// If all boxes have zero geometry (e.g. unit tests constructing Lines with
	// Text only), fall back to one-column rows preserving line order.
	hasGeom := false
	for _, b := range boxes {
		if b.maxX > b.minX || b.maxY > b.minY {
			hasGeom = true
			break
		}
	}
	if !hasGeom {
		rows := make([][]TableCell, len(boxes))
		for i, b := range boxes {
			rows[i] = []TableCell{{Text: b.text, ColSpan: 1, RowSpan: 1}}
		}
		return Table{Rows: rows, Source: "layout"}
	}

	heights := make([]float64, len(boxes))
	minAllX, maxAllX := boxes[0].minX, boxes[0].maxX
	minAllY, maxAllY := boxes[0].minY, boxes[0].maxY
	for i, b := range boxes {
		heights[i] = b.h
		minAllX = math.Min(minAllX, b.minX)
		maxAllX = math.Max(maxAllX, b.maxX)
		minAllY = math.Min(minAllY, b.minY)
		maxAllY = math.Max(maxAllY, b.maxY)
	}
	medH := math.Max(8, medianFloat(heights))
	boxes = splitDateNames(grid, boxes)

	if grid != nil && len(grid.Regions) > 0 {
		if t, ok := grid.extractRegions(boxes, medH); ok {
			// Alternating fills may hide a column and a row. If only
			// rows are missing, preserve any explicit merged regions.
			if len(boxes) > t.NumRows()*t.NumCols() {
				plain := len(grid.Regions) == t.NumRows()*t.NumCols()
				if aligned, ok := numericRowsWithGrid(boxes, medH, grid); ok && aligned.NumRows() >= 4 && aligned.NumRows() > t.NumRows() &&
					(aligned.NumCols() > t.NumCols() || (plain && aligned.NumCols() == t.NumCols())) {
					return aligned
				}
			}
			return t
		}
	}
	if t, ok := sparseHeading(grid, boxes); ok {
		return t
	}
	if t, ok := splitTightRecords(grid, boxes); ok {
		return t
	}
	if t, ok := measuredBands(grid, boxes); ok {
		return t
	}
	if t, ok := durationRecords(grid, boxes, medH); ok {
		return t
	}
	if t, ok := markedRecords(grid, boxes); ok {
		return t
	}
	if t, ok := repeatedRecords(grid, boxes, medH); ok {
		return t
	}
	if t, ok := croppedRecords(grid, boxes); ok {
		return t
	}

	if t, ok := numericRowsWithGrid(boxes, medH, grid); ok {
		return t
	}
	// Filter visual gridlines to interior dividers that actually partition boxes.
	var interiorH, interiorV []float64
	if grid != nil {
		interiorH = filterInteriorDividers(grid.HLines, minAllY+medH*0.4, maxAllY-medH*0.4)
		interiorV = filterInteriorDividers(grid.VLines, minAllX+4, maxAllX-4)
		// A padded box may cross a rule even though all its neighbors
		// independently confirm the same row and column.
		if !regularCellCenters(boxes, interiorH, interiorV) {
			interiorV = filterCleanVerticalLines(interiorV, boxes)
			interiorH = filterCleanHorizontalLines(interiorH, boxes)
		}
	}

	// Step 1: Partition boxes into logical rows.
	var rowGroups [][]textBox
	usedH := false
	if len(interiorH) > 0 {
		bands := partitionByHorizontalLines(boxes, interiorH)
		// Inside any tall band (such as the body of an academic 3-line table),
		// sub-cluster into geometric rows when the band clearly holds multiple
		// multi-column rows rather than wrapped lines of a single cell.
		for _, band := range bands {
			if len(band) == 0 {
				continue
			}
			sub := clusterRowsByGeometry(band, medH)
			if len(sub) >= 2 && shouldSplitBand(sub) {
				rowGroups = append(rowGroups, sub...)
			} else {
				rowGroups = append(rowGroups, band)
			}
		}
		usedH = true
	} else {
		rowGroups = clusterRowsByGeometry(boxes, medH)
	}

	if len(rowGroups) == 0 {
		return Table{}
	}

	// Step 2: Determine column boundaries (visual VLines or geometric gutters).
	var colCuts []float64
	usedV := false
	if len(interiorV) > 0 {
		colCuts = pruneOverlayCuts(interiorV, rowGroups, medH)
		if len(rowGroups) >= 4 || (len(grid.Regions) == 0 && len(interiorH) == len(rowGroups)-1 && usedH) {
			colCuts = completeColumnCuts(colCuts, rowGroups, medH)
		}
		usedV = true
	} else {
		colCuts = discoverColumnCuts(rowGroups, minAllX, maxAllX, medH)
	}

	numCols := len(colCuts) + 1
	gridRows := make([][]TableCell, len(rowGroups))
	for r, group := range rowGroups {
		row := make([]TableCell, numCols)
		for c := range numCols {
			row[c] = TableCell{ColSpan: 1, RowSpan: 1}
		}
		// Sort boxes inside this row top-to-bottom then left-to-right so
		// multi-line wrapped cell text reads in natural order.
		sorted := append([]textBox(nil), group...)
		sort.SliceStable(sorted, func(i, j int) bool {
			if math.Abs(sorted[i].cy-sorted[j].cy) > medH*0.55 {
				return sorted[i].cy < sorted[j].cy
			}
			return sorted[i].minX < sorted[j].minX
		})

		// Detect single full-width banner row spanning multiple columns.
		if len(sorted) == 1 && numCols >= 2 {
			b := sorted[0]
			leftCol := columnIndex(b.minX+math.Min(4, b.w*0.1), colCuts)
			rightCol := columnIndex(b.maxX-math.Min(4, b.w*0.1), colCuts)
			if rightCol > leftCol && b.w > (maxAllX-minAllX)*0.55 {
				row[leftCol] = TableCell{Text: b.text, ColSpan: rightCol - leftCol + 1, RowSpan: 1}
				for c := leftCol + 1; c <= rightCol; c++ {
					row[c] = TableCell{Covered: true}
				}
				gridRows[r] = row
				continue
			}
		}

		// Map each box into its column (or spanned columns when crossing a
		// divider significantly and the spanned target cells are free).
		type cellEntry struct {
			boxes []textBox
		}
		entries := make([]cellEntry, numCols)
		spans := make([]int, numCols)
		for _, b := range sorted {
			cStart, cEnd := boxColumnSpan(b, colCuts)
			if cEnd > cStart && len(sorted) < numCols {
				// Only treat as a merged cell if both sides contain substantial
				// box width (>25% each) and no other box claims those columns.
				entries[cStart].boxes = append(entries[cStart].boxes, b)
				if cEnd-cStart+1 > spans[cStart] {
					spans[cStart] = cEnd - cStart + 1
				}
				continue
			}
			col := columnIndex(b.cx, colCuts)
			entries[col].boxes = append(entries[col].boxes, b)
		}

		// Resolve spans safely: only apply ColSpan if covered columns are empty.
		for c := 0; c < numCols; c++ {
			if len(entries[c].boxes) == 0 {
				continue
			}
			row[c].Text = joinCellBoxes(entries[c].boxes, medH)
			if spans[c] > 1 {
				canSpan := true
				for k := c + 1; k < c+spans[c] && k < numCols; k++ {
					if len(entries[k].boxes) > 0 {
						canSpan = false
						break
					}
				}
				if canSpan {
					end := min(numCols, c+spans[c])
					row[c].ColSpan = end - c
					for k := c + 1; k < end; k++ {
						row[k] = TableCell{Covered: true}
					}
				}
			}
		}
		gridRows[r] = row
	}

	gridRows = trimEmptyRowsAndCols(gridRows)
	source := "layout"
	if usedH && usedV {
		source = "grid"
	} else if usedH || usedV {
		source = "hybrid"
	}
	return Table{Rows: gridRows, Source: source}
}

func filterInteriorDividers(coords []int, minVal, maxVal float64) []float64 {
	var out []float64
	for _, c := range coords {
		v := float64(c)
		if v > minVal && v < maxVal {
			out = append(out, v)
		}
	}
	return out
}

// Trust a compact grid only when each cell contains a distinct center,
// all rows have a consistent pitch and no center lies near a horizontal
// rule. Incomplete rows and wrapped text still use the crossing filters.
func regularCellCenters(boxes []textBox, ys, xs []float64) bool {
	cols := len(xs) + 1
	if cols < 2 || len(ys) < 3 || len(boxes)/cols != len(ys)+1 || len(boxes)%cols != 0 {
		return false
	}
	pitch := (ys[len(ys)-1] - ys[0]) / float64(len(ys)-1)
	if pitch < 7 {
		return false
	}
	for i := 1; i < len(ys); i++ {
		if math.Abs(ys[i]-ys[i-1]-pitch) > pitch*0.2 {
			return false
		}
	}
	seen := make([]bool, len(boxes))
	for _, b := range boxes {
		row := sort.SearchFloat64s(ys, b.cy)
		center := ys[0] - pitch/2
		if row > 0 {
			center = ys[row-1] + pitch/2
		}
		slot := row*cols + columnIndex(b.cx, xs)
		if math.Abs(b.cy-center) > pitch*0.28 || seen[slot] {
			return false
		}
		seen[slot] = true
	}
	return true
}

func filterCleanVerticalLines(vLines []float64, boxes []textBox) []float64 {
	if len(vLines) == 0 || len(boxes) == 0 {
		return nil
	}
	var clean []float64
	for _, x := range vLines {
		crossed := 0
		leftCount, rightCount := 0, 0
		for _, b := range boxes {
			margin := math.Min(4, b.w*0.18)
			if b.minX+margin < x && x < b.maxX-margin {
				crossed++
			} else if b.cx < x {
				leftCount++
			} else {
				rightCount++
			}
		}
		if leftCount == 0 || rightCount == 0 {
			continue
		}
		if crossed <= max(1, len(boxes)/5) {
			clean = append(clean, x)
		}
	}
	return clean
}

var clockValue = regexp.MustCompile(`^(?:[01]?[0-9]|2[0-3]):[0-5][0-9](?::[0-5][0-9])?$`)

// Partial vertical rules can hide a whole group of columns. Fill only
// gutters shared by every row, including the header. Two rules in one
// gutter may delimit a real blank column, so never collapse them.
func completeColumnCuts(cuts []float64, rows [][]textBox, medH float64) []float64 {
	if len(rows) < 2 || len(cuts) == 0 || len(rows[0]) <= len(cuts)+1 {
		return cuts
	}
	n := len(rows[0])
	// A callout can obscure one divider on a short sheet. Require
	// individually aligned fields, not just spaces between words.
	short := len(rows) < 4
	if short && n != len(cuts)+2 {
		return cuts
	}
	var header []textBox
	left, right := make([]float64, n-1), make([]float64, n-1)
	for r, row := range rows {
		if len(row) != n {
			return cuts
		}
		// Geometric groups arrive in reading order, but band contents
		// can also come directly from the detector.
		ordered := append([]textBox(nil), row...)
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].cx < ordered[j].cx })
		if r == 0 {
			header = ordered
		}
		for j, b := range ordered {
			if math.Abs(b.cy-ordered[0].cy) > medH*0.4 {
				return cuts
			}
			if short && r > 0 && (math.Abs(b.cx-header[j].cx) > medH*.45 ||
				(!plainAmount.MatchString(b.text) && !clockValue.MatchString(b.text))) {
				return cuts
			}
			if j == 0 {
				continue
			}
			if r == 0 {
				left[j-1], right[j-1] = ordered[j-1].maxX, b.minX
			} else {
				left[j-1] = math.Max(left[j-1], ordered[j-1].maxX)
				right[j-1] = math.Min(right[j-1], b.minX)
			}
		}
	}
	out := make([]float64, 0, n-1)
	used := 0
	for i, l := range left {
		h := right[i]
		if h-l < math.Max(4, medH*0.35) {
			return cuts
		}
		cut := (l + h) / 2
		if used < len(cuts) && cuts[used] <= h {
			if cuts[used] < l {
				return cuts
			}
			cut = cuts[used]
			used++
		}
		out = append(out, cut)
	}
	if used != len(cuts) {
		return cuts
	}
	return out
}

// A selection rectangle can add a second vertical rule inside one
// column. Require a header crossing it, aligned text beneath that header,
// and no text centers in the narrow strip beside the real divider.
// Explicit merged regions have already been handled by ExtractTable.
func pruneOverlayCuts(cuts []float64, rows [][]textBox, medH float64) []float64 {
	if len(cuts) < 2 || len(rows) < 4 || len(rows[0]) != len(cuts) {
		return cuts
	}
	counts := make([]int, len(cuts)+1)
	for r, row := range rows {
		if len(row) != len(cuts) {
			return cuts
		}
		for _, b := range row {
			col := columnIndex(b.cx, cuts)
			if counts[col] != r {
				return cuts
			}
			counts[col]++
		}
	}
	gap := -1
	for i, n := range counts {
		if n == 0 && i > 0 && i < len(cuts) {
			gap = i
		} else if n != len(rows) {
			return cuts
		}
	}
	if gap < 0 || cuts[gap]-cuts[gap-1] > 2*medH {
		return cuts
	}
	for _, header := range rows[0] {
		col := columnIndex(header.cx, cuts)
		drop := -1
		if col == gap+1 && header.minX+4 < cuts[gap] && header.minX >= cuts[gap-1]-2 {
			drop = gap
		}
		if col == gap-1 && header.maxX-4 > cuts[gap-1] && header.maxX <= cuts[gap]+2 {
			drop = gap - 1
		}
		if drop < 0 {
			continue
		}
		aligned := 0
		for _, row := range rows[1:] {
			for _, b := range row {
				if columnIndex(b.cx, cuts) == col && math.Abs(b.cx-header.cx) <= medH*0.5 {
					aligned++
					break
				}
			}
		}
		if aligned == len(rows)-1 {
			return append(cuts[:drop], cuts[drop+1:]...)
		}
	}
	return cuts
}

func filterCleanHorizontalLines(hLines []float64, boxes []textBox) []float64 {
	if len(hLines) == 0 || len(boxes) == 0 {
		return nil
	}
	// Padded detection boxes can overlap both end dividers. If every
	// horizontal band has exactly one well-centered box, trust the bands
	// even when the first or last box would otherwise count as crossing.
	if len(boxes) >= 4 && len(hLines) == len(boxes)-1 {
		seen := make([]bool, len(boxes))
		valid := true
		for _, b := range boxes {
			i := sort.SearchFloat64s(hLines, b.cy)
			if seen[i] || (i > 0 && b.cy-hLines[i-1] < b.h*0.2) || (i < len(hLines) && hLines[i]-b.cy < b.h*0.2) {
				valid = false
				break
			}
			seen[i] = true
		}
		if valid {
			return hLines
		}
	}
	var clean []float64
	for _, y := range hLines {
		crossed := 0
		above, below := 0, 0
		for _, b := range boxes {
			margin := math.Min(3, b.h*0.25)
			if b.minY+margin < y && y < b.maxY-margin {
				crossed++
			} else if b.cy < y {
				above++
			} else {
				below++
			}
		}
		if above == 0 || below == 0 {
			continue
		}
		if crossed <= max(1, len(boxes)/6) {
			clean = append(clean, y)
		}
	}
	return clean
}

func partitionByHorizontalLines(boxes []textBox, hLines []float64) [][]textBox {
	bands := make([][]textBox, len(hLines)+1)
	for _, b := range boxes {
		idx := sort.SearchFloat64s(hLines, b.cy)
		bands[idx] = append(bands[idx], b)
	}
	return bands
}

// shouldSplitBand distinguishes a multi-row borderless body (like a 3-line
// table) from a single bordered row whose cell wraps across multiple lines.
func shouldSplitBand(subRows [][]textBox) bool {
	multiBoxRows := 0
	for _, r := range subRows {
		if len(r) >= 2 {
			multiBoxRows++
		}
	}
	return multiBoxRows >= 2
}

func clusterRowsByGeometry(boxes []textBox, medH float64) [][]textBox {
	return groupTextRows(boxes, medH, true)
}

func groupTextRows(boxes []textBox, medH float64, allowOverlap bool) [][]textBox {
	if len(boxes) == 0 {
		return nil
	}
	sorted := append([]textBox(nil), boxes...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if math.Abs(sorted[i].cy-sorted[j].cy) < 1e-3 {
			return sorted[i].minX < sorted[j].minX
		}
		return sorted[i].cy < sorted[j].cy
	})

	type rowAcc struct {
		boxes      []textBox
		minY, maxY float64
		sumCY      float64
	}
	var accs []rowAcc
	for _, b := range sorted {
		placed := false
		if len(accs) > 0 {
			cur := &accs[len(accs)-1]
			avgCY := cur.sumCY / float64(len(cur.boxes))
			overlap := math.Min(cur.maxY, b.maxY) - math.Max(cur.minY, b.minY)
			minH := math.Min(cur.maxY-cur.minY, b.h)
			if (allowOverlap && overlap >= 0.42*minH) || math.Abs(b.cy-avgCY) <= 0.45*math.Min(b.h, medH) {
				cur.boxes = append(cur.boxes, b)
				cur.minY = math.Min(cur.minY, b.minY)
				cur.maxY = math.Max(cur.maxY, b.maxY)
				cur.sumCY += b.cy
				placed = true
			}
		}
		if !placed {
			accs = append(accs, rowAcc{boxes: []textBox{b}, minY: b.minY, maxY: b.maxY, sumCY: b.cy})
		}
	}

	rows := make([][]textBox, len(accs))
	for i, a := range accs {
		sort.SliceStable(a.boxes, func(p, q int) bool { return a.boxes[p].minX < a.boxes[q].minX })
		rows[i] = a.boxes
	}
	return rows
}

func discoverColumnCuts(rows [][]textBox, minAllX, maxAllX, medH float64) []float64 {
	spanW := maxAllX - minAllX
	if spanW < 8 {
		return nil
	}
	const step = 2.0
	bins := int(math.Ceil(spanW/step)) + 2
	if bins > 4096 {
		// Safety cap for extreme aspect images.
		bins = 4096
	}
	binW := spanW / float64(bins)
	if binW < 1 {
		binW = 1
		bins = int(math.Ceil(spanW)) + 1
	}

	cover := make([]int, bins)
	gapVotes := make([]int, bins)
	multiColRows := 0

	for _, row := range rows {
		// Skip single wide banner/title rows so they don't seal column gutters.
		if len(row) == 1 && row[0].w > spanW*0.55 {
			continue
		}
		sorted := append([]textBox(nil), row...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].minX < sorted[j].minX })
		if len(sorted) >= 2 {
			multiColRows++
		}
		for _, b := range sorted {
			shrink := math.Min(2, b.w*0.06)
			x0 := b.minX + shrink
			x1 := b.maxX - shrink
			if x1 <= x0 {
				x0, x1 = b.minX, b.maxX
			}
			i0 := clampInt(int(math.Floor((x0-minAllX)/binW)), 0, bins-1)
			i1 := clampInt(int(math.Ceil((x1-minAllX)/binW)), 0, bins-1)
			for i := i0; i <= i1; i++ {
				cover[i]++
			}
		}
		for i := 0; i+1 < len(sorted); i++ {
			left, right := sorted[i], sorted[i+1]
			gap := right.minX - left.maxX
			if gap < math.Max(2, medH*0.22) {
				continue
			}
			g0 := clampInt(int(math.Floor((left.maxX-minAllX)/binW)), 0, bins-1)
			g1 := clampInt(int(math.Ceil((right.minX-minAllX)/binW)), 0, bins-1)
			for k := g0; k <= g1; k++ {
				gapVotes[k]++
			}
		}
	}

	if multiColRows == 0 {
		return nil
	}

	// Find active X bounds (first and last covered bin).
	firstBin, lastBin := -1, -1
	for i := range bins {
		if cover[i] > 0 {
			if firstBin < 0 {
				firstBin = i
			}
			lastBin = i
		}
	}
	if firstBin < 0 || lastBin <= firstBin {
		return nil
	}

	// Mark gutter bins: either strictly uncovered (cover==0 && gapVotes>0),
	// or strongly voted as an intra-row gap with at most minor outlier crossing.
	maxOutlier := max(1, multiColRows/5)
	isGutter := make([]bool, bins)
	for i := firstBin + 1; i < lastBin; i++ {
		if cover[i] == 0 && gapVotes[i] >= 1 {
			isGutter[i] = true
		} else if gapVotes[i] >= 2 && cover[i] <= maxOutlier && gapVotes[i] >= cover[i]*3 {
			isGutter[i] = true
		}
	}

	// Extract contiguous gutter runs and pick the strongest cut inside each.
	var cuts []float64
	for i := firstBin + 1; i < lastBin; {
		if !isGutter[i] {
			i++
			continue
		}
		j := i
		bestIdx := i
		bestScore := -1_000_000
		sumIdx, zeroCount := 0, 0
		for j < lastBin && isGutter[j] {
			score := gapVotes[j]*4 - cover[j]*10
			if score > bestScore {
				bestScore = score
				bestIdx = j
			}
			if cover[j] == 0 {
				sumIdx += j
				zeroCount++
			}
			j++
		}
		var cutPos float64
		if zeroCount > 0 {
			cutPos = minAllX + (float64(sumIdx)/float64(zeroCount)+0.5)*binW
		} else {
			cutPos = minAllX + (float64(bestIdx)+0.5)*binW
		}
		if len(cuts) == 0 || cutPos-cuts[len(cuts)-1] >= math.Max(8, medH*0.5) {
			cuts = append(cuts, cutPos)
		}
		i = j
	}
	return cuts
}

func columnIndex(x float64, colCuts []float64) int {
	return sort.SearchFloat64s(colCuts, x)
}

func boxColumnSpan(b textBox, colCuts []float64) (int, int) {
	if len(colCuts) == 0 {
		return 0, 0
	}
	cStart := columnIndex(b.minX+math.Min(4, b.w*0.15), colCuts)
	cEnd := columnIndex(b.maxX-math.Min(4, b.w*0.15), colCuts)
	if cEnd <= cStart {
		c := columnIndex(b.cx, colCuts)
		return c, c
	}
	// Confirm the box genuinely crosses the divider(s) with meaningful text on both sides.
	firstCut := colCuts[cStart]
	lastCut := colCuts[cEnd-1]
	leftPortion := firstCut - b.minX
	rightPortion := b.maxX - lastCut
	if leftPortion < b.w*0.22 || rightPortion < b.w*0.22 {
		c := columnIndex(b.cx, colCuts)
		return c, c
	}
	return cStart, cEnd
}

func joinCellBoxes(boxes []textBox, medH float64) string {
	if len(boxes) == 1 {
		return boxes[0].text
	}
	// Group by visual line within the cell, joining same-line pieces with a
	// space and distinct vertical lines with '\n'.
	sorted := append([]textBox(nil), boxes...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if math.Abs(sorted[i].cy-sorted[j].cy) > medH*0.5 {
			return sorted[i].cy < sorted[j].cy
		}
		return sorted[i].minX < sorted[j].minX
	})
	var b strings.Builder
	prev := sorted[0]
	b.WriteString(prev.text)
	for _, cur := range sorted[1:] {
		if math.Abs(cur.cy-prev.cy) > medH*0.5 {
			b.WriteByte('\n')
		} else {
			b.WriteByte(' ')
		}
		b.WriteString(cur.text)
		prev = cur
	}
	return b.String()
}

func trimEmptyRowsAndCols(rows [][]TableCell) [][]TableCell {
	if len(rows) == 0 {
		return nil
	}
	// Drop completely empty rows.
	var keptRows [][]TableCell
	for _, row := range rows {
		nonEmpty := false
		for _, cell := range row {
			if !cell.Covered && strings.TrimSpace(cell.Text) != "" {
				nonEmpty = true
				break
			}
		}
		if nonEmpty {
			keptRows = append(keptRows, row)
		}
	}
	if len(keptRows) == 0 {
		return nil
	}
	cols := len(keptRows[0])
	keepCol := make([]bool, cols)
	for _, row := range keptRows {
		for c, cell := range row {
			if cell.Covered || strings.TrimSpace(cell.Text) != "" {
				keepCol[c] = true
			}
		}
	}
	keptCount := 0
	for _, ok := range keepCol {
		if ok {
			keptCount++
		}
	}
	if keptCount == cols {
		return keptRows
	}
	if keptCount == 0 {
		return nil
	}
	out := make([][]TableCell, len(keptRows))
	for r, row := range keptRows {
		nr := make([]TableCell, 0, keptCount)
		for c, cell := range row {
			if keepCol[c] {
				nr = append(nr, cell)
			}
		}
		// Recalculate ColSpan if any spanned empty column was trimmed.
		for c := 0; c < len(nr); c++ {
			if nr[c].Covered {
				continue
			}
			span := 1
			for c+span < len(nr) && nr[c+span].Covered {
				span++
			}
			nr[c].ColSpan = span
		}
		out[r] = nr
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
