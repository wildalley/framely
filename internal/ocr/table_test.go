package ocr

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"image"
	"image/color"
	"io"
	"slices"
	"strings"
	"testing"
)

func lineBox(text string, x0, y0, x1, y1 float64) Line {
	return Line{
		Text:       text,
		Confidence: 0.98,
		Box: [4]Point{
			{X: x0, Y: y0},
			{X: x1, Y: y0},
			{X: x1, Y: y1},
			{X: x0, Y: y1},
		},
	}
}

func makeBorderedTableImage(w, h int, bg, border color.RGBA, hLines, vLines []int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, bg)
		}
	}
	x0, x1 := 20, w-20
	y0, y1 := 20, h-20
	for _, hy := range hLines {
		for x := x0; x <= x1; x++ {
			img.SetRGBA(x, hy, border)
		}
	}
	for _, vx := range vLines {
		for y := y0; y <= y1; y++ {
			img.SetRGBA(vx, y, border)
		}
	}
	return img
}

func TestDetectTableGridLightAndDark(t *testing.T) {
	hExpected := []int{20, 60, 100, 140, 180}
	vExpected := []int{20, 160, 300, 440}
	for _, tc := range []struct {
		name   string
		bg     color.RGBA
		border color.RGBA
	}{
		{"excel-light", color.RGBA{255, 255, 255, 255}, color.RGBA{212, 212, 212, 255}},
		{"dark-ui", color.RGBA{24, 24, 27, 255}, color.RGBA{63, 63, 70, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := makeBorderedTableImage(460, 200, tc.bg, tc.border, hExpected, vExpected)
			grid := DetectTableGrid(img)
			if grid == nil {
				t.Fatal("expected gridlines to be detected")
			}
			if len(grid.HLines) != len(hExpected) {
				t.Fatalf("hLines = %v, want %v", grid.HLines, hExpected)
			}
			if len(grid.VLines) != len(vExpected) {
				t.Fatalf("vLines = %v, want %v", grid.VLines, vExpected)
			}
		})
	}
}

func TestExtractTableWithGridEmptyCellsAndWrappedText(t *testing.T) {
	grid := &TableGrid{
		Width:  500,
		Height: 240,
		HLines: []int{20, 60, 120, 180},
		VLines: []int{20, 180, 340, 480},
	}
	lines := []Line{
		// Header row (y: 20..60)
		lineBox("姓名", 35, 30, 80, 50),
		lineBox("部门", 195, 30, 240, 50),
		lineBox("销售额", 355, 30, 420, 50),
		// Row 1 (y: 60..120): wrapped 2-line cell in col 1, empty col 0? No, keep col 0 filled, empty col 1 in row 2
		lineBox("张三", 35, 75, 80, 95),
		lineBox("华东大区", 195, 68, 270, 86),
		lineBox("上海一部", 195, 92, 270, 110),
		lineBox("12,345.50", 355, 75, 440, 95),
		// Row 2 (y: 120..180): empty middle cell!
		lineBox("李四", 35, 138, 80, 158),
		lineBox("98.5%", 355, 138, 415, 158),
	}

	tbl := ExtractTable(lines, grid)
	if tbl.Source != "grid" {
		t.Fatalf("source = %q, want grid", tbl.Source)
	}
	if !tbl.LooksLikeTable() || tbl.NumRows() != 3 || tbl.NumCols() != 3 {
		t.Fatalf("unexpected dimensions %dx%d looks=%v", tbl.NumRows(), tbl.NumCols(), tbl.LooksLikeTable())
	}
	if got := tbl.Rows[1][1].Text; got != "华东大区\n上海一部" {
		t.Fatalf("wrapped cell = %q, want multiline text", got)
	}
	if got := tbl.Rows[2][1].Text; got != "" {
		t.Fatalf("empty middle cell = %q, want empty", got)
	}
	if got := tbl.Rows[2][2].Text; got != "98.5%" {
		t.Fatalf("row 2 col 2 = %q, want 98.5%%", got)
	}
}

func TestExtractThreeLineTableSplitsBodyRows(t *testing.T) {
	// Academic 3-line table: top rule, header divider, bottom rule, no vertical lines.
	grid := &TableGrid{
		Width:  500,
		Height: 240,
		HLines: []int{15, 50, 190},
	}
	lines := []Line{
		lineBox("Model", 20, 22, 80, 42),
		lineBox("Size", 180, 22, 230, 42),
		lineBox("Latency", 340, 22, 410, 42),
		// Body band (y: 50..190) has 3 borderless data rows:
		lineBox("PP-OCRv6", 20, 62, 110, 80),
		lineBox("59 MB", 180, 62, 235, 80),
		lineBox("79 ms", 340, 62, 395, 80),

		lineBox("OPUS-MT", 20, 100, 105, 118),
		lineBox("110 MB", 180, 100, 240, 118),
		lineBox("42 ms", 340, 100, 395, 118),

		lineBox("Whisper", 20, 138, 100, 156),
		lineBox("145 MB", 180, 138, 240, 156),
		lineBox("180 ms", 340, 138, 405, 156),
	}
	tbl := ExtractTable(lines, grid)
	if tbl.NumRows() != 4 || tbl.NumCols() != 3 {
		t.Fatalf("3-line table dimensions = %dx%d, want 4x3 (%+v)", tbl.NumRows(), tbl.NumCols(), tbl.Rows)
	}
	if tbl.Rows[3][0].Text != "Whisper" || tbl.Rows[3][2].Text != "180 ms" {
		t.Fatalf("last row = %+v", tbl.Rows[3])
	}
}

func TestExtractBorderlessTableWithBannerTitle(t *testing.T) {
	lines := []Line{
		// Wide banner title spanning across the whole table width
		lineBox("2026 年第一季度区域销售统计报表", 20, 10, 420, 34),
		// Header row
		lineBox("区域", 20, 50, 70, 70),
		lineBox("订单数", 170, 50, 230, 70),
		lineBox("金额", 330, 50, 390, 70),
		// Data rows
		lineBox("北京", 20, 86, 65, 106),
		lineBox("128", 185, 86, 225, 106),
		lineBox("45,200", 335, 86, 400, 106),

		lineBox("深圳", 20, 122, 65, 142),
		lineBox("96", 190, 122, 220, 142),
		lineBox("31,800", 335, 122, 400, 142),
	}
	tbl := ExtractTable(lines, nil)
	if tbl.Source != "layout" {
		t.Fatalf("source = %q, want layout", tbl.Source)
	}
	if tbl.NumRows() != 4 || tbl.NumCols() != 3 {
		t.Fatalf("dimensions = %dx%d, want 4x3 (%+v)", tbl.NumRows(), tbl.NumCols(), tbl.Rows)
	}
	if tbl.Rows[0][0].ColSpan != 3 || !tbl.Rows[0][1].Covered || !tbl.Rows[0][2].Covered {
		t.Fatalf("expected banner row to span 3 cols: %+v", tbl.Rows[0])
	}
	if tbl.Rows[2][1].Text != "128" || tbl.Rows[3][2].Text != "31,800" {
		t.Fatalf("unexpected data cells: %+v", tbl.Rows)
	}
}

func TestXLSXExportValidityAndFormats(t *testing.T) {
	tbl := Table{
		Source: "grid",
		Rows: [][]TableCell{
			{{Text: "报表总览", ColSpan: 4, RowSpan: 1}, {Covered: true}, {Covered: true}, {Covered: true}},
			{{Text: "编号", ColSpan: 1, RowSpan: 1}, {Text: "名称 & 说明", ColSpan: 1, RowSpan: 1}, {Text: "金额", ColSpan: 1, RowSpan: 1}, {Text: "占比", ColSpan: 1, RowSpan: 1}},
			{{Text: "00123", ColSpan: 1, RowSpan: 1}, {Text: "=SUM(A1:A2)\n第二行", ColSpan: 1, RowSpan: 1}, {Text: "1,234.50", ColSpan: 1, RowSpan: 1}, {Text: "12.5%", ColSpan: 1, RowSpan: 1}},
			{{Text: "110101199001011234", ColSpan: 1, RowSpan: 1}, {Text: "长身份证号", ColSpan: 1, RowSpan: 1}, {Text: "-42", ColSpan: 1, RowSpan: 1}, {Text: "", ColSpan: 1, RowSpan: 1}},
		},
	}

	opts := DefaultXLSXOptions()
	opts.SheetName = "2026/Q1:销售*表?"
	data, err := tbl.XLSX(opts)
	if err != nil {
		t.Fatalf("XLSX failed: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	contents := make(map[string]string)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		// Every file inside the OOXML package must be well-formed XML.
		dec := xml.NewDecoder(bytes.NewReader(raw))
		for {
			_, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("invalid XML in %s: %v\n%s", f.Name, err, string(raw))
			}
		}
		contents[f.Name] = string(raw)
	}

	wb := contents["xl/workbook.xml"]
	if !strings.Contains(wb, `name="2026Q1销售表"`) || strings.Contains(wb, "*") {
		t.Fatalf("unexpected workbook XML: %s", wb)
	}

	sheet := contents["xl/worksheets/sheet1.xml"]
	// Merged title A1:D1
	if !strings.Contains(sheet, `<mergeCell ref="A1:D1"/>`) {
		t.Fatalf("missing mergeCell A1:D1 in %s", sheet)
	}
	// Leading-zero code "00123" must stay inline string, not numeric 123.
	if !strings.Contains(sheet, `<c r="A3" s="0" t="inlineStr"><is><t>00123</t></is></c>`) {
		t.Fatalf("leading zero code was not preserved as text: %s", sheet)
	}
	// Formula-like text must stay inlineStr (never evaluated as <f>).
	if strings.Contains(sheet, "<f>") || !strings.Contains(sheet, "=SUM(A1:A2)") {
		t.Fatalf("formula-like cell mishandled: %s", sheet)
	}
	// 1,234.50 -> numeric 1234.5; 12.5% -> 0.125 with percent style s="3"
	if !strings.Contains(sheet, `<c r="C3" s="2"><v>1234.5</v></c>`) {
		t.Fatalf("numeric cell missing: %s", sheet)
	}
	if !strings.Contains(sheet, `<c r="D3" s="3"><v>0.125</v></c>`) {
		t.Fatalf("percent cell missing: %s", sheet)
	}
	// 18-digit ID must stay text so Excel does not lose precision.
	if !strings.Contains(sheet, `<c r="A4" s="0" t="inlineStr"><is><t>110101199001011234</t></is></c>`) {
		t.Fatalf("18-digit ID was not preserved as text: %s", sheet)
	}

	// Verify CSV BOM and TSV/Markdown formats.
	csvData, err := tbl.CSV()
	if err != nil {
		t.Fatalf("CSV failed: %v", err)
	}
	if !bytes.HasPrefix(csvData, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("CSV missing UTF-8 BOM")
	}
	tsv := tbl.TSV()
	if !strings.Contains(tsv, `"=SUM(A1:A2)`+"\n"+`第二行"`) {
		t.Fatalf("TSV did not quote multiline cell: %q", tsv)
	}
	md := tbl.Markdown(true)
	if !strings.Contains(md, "<br>") || !strings.Contains(md, "| --- |") {
		t.Fatalf("unexpected Markdown: %s", md)
	}
}

func TestPaddedSingleColumnBoundaries(t *testing.T) {
	lines := []Line{lineBox("编号", 10, 0, 90, 28), lineBox("001", 61, 20, 100, 44), lineBox("002", 61, 35, 100, 59), lineBox("003", 61, 50, 100, 74)}
	grid := &TableGrid{HLines: []int{25, 40, 55}, VLines: []int{2, 101}}
	if got := ExtractTable(lines, grid).TSV(); got != "编号\n001\n002\n003" {
		t.Fatalf("unexpected single column %q", got)
	}
	// A wrapped label shares its band with another fragment.
	lines[1] = lineBox("说明", 10, 9, 90, 26)
	if cuts := filterCleanHorizontalLines([]float64{25, 40, 55}, toTextBoxes(lines)); len(cuts) == 3 {
		t.Fatal("accepted an empty band")
	}
}

func TestOverlayCutsPreserveBlankFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		left float64
		body float64
		want int
	}{
		{"annotation", 75, 115, 1}, {"real empty column", 103, 115, 2}, {"unaligned", 75, 140, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := [][]textBox{toTextBoxes([]Line{lineBox("日期", 1, 0, 30, 14), lineBox("英文缩写", tc.left, 0, 155, 14)})}
			for i := 1; i < 5; i++ {
				y := float64(i * 16)
				rows = append(rows, toTextBoxes([]Line{lineBox("日期值", 10, y, 70, y+14), lineBox("Jan", tc.body-10, y, tc.body+10, y+14)}))
			}
			if cuts := pruneOverlayCuts([]float64{73, 93}, rows, 16); len(cuts) != tc.want || cuts[0] != 73 {
				t.Fatalf("cuts %v", cuts)
			}
		})
	}
}

func TestRegularGridWithOverlappingPadding(t *testing.T) {
	var lines []Line
	for i := range 5 {
		y := float64(10 + 20*i)
		lines = append(lines, lineBox("短文本", 1, y-16, 46, y+16), lineBox("甲", 80, y-12, 106, y+12))
	}
	grid := &TableGrid{HLines: []int{20, 40, 60, 80}, VLines: []int{60}}
	got := ExtractTable(lines, grid)
	if got.NumRows() != 5 || got.NumCols() != 2 {
		t.Fatal(got.TSV())
	}
	boxes := toTextBoxes(lines)
	ys, xs := []float64{20, 40, 60, 80}, []float64{60}
	if !regularCellCenters(boxes, ys, xs) {
		t.Fatal("full grid rejected")
	}
	boxes[1].cy = 19
	if regularCellCenters(boxes, ys, xs) {
		t.Fatal("ambiguous center")
	}
	boxes[1] = boxes[0]
	if regularCellCenters(boxes, ys, xs) {
		t.Fatal("wrapped cell")
	}
}

func TestCompletePartialColumnCuts(t *testing.T) {
	var rows [][]textBox
	for i := range 5 {
		y := float64(i * 20)
		rows = append(rows, toTextBoxes([]Line{lineBox("姓名", 0, y, 28, y+15), lineBox("成绩", 50, y, 75, y+15), lineBox("等级", 100, y, 130, y+15)}))
	}
	if cuts := completeColumnCuts([]float64{90}, rows, 15); len(cuts) != 2 || cuts[1] != 90 || cuts[0] <= 28 || cuts[0] >= 50 {
		t.Fatal(cuts)
	}
	if cuts := completeColumnCuts([]float64{32, 46}, rows, 15); len(cuts) != 2 || cuts[1] != 46 {
		t.Fatal("blank column lost")
	}
	rows[1] = rows[1][:2]
	if cuts := completeColumnCuts([]float64{90}, rows, 15); len(cuts) != 1 {
		t.Fatal("incomplete row")
	}
}

func TestRepeatedStrokeAndBlankField(t *testing.T) {
	white, black := color.RGBA{255, 255, 255, 255}, color.RGBA{0, 0, 0, 255}
	ys := []int{20, 80, 140, 200, 260}
	img := makeBorderedTableImage(400, 280, white, black, ys, []int{20, 120, 130, 260, 380})
	for _, y := range ys[:4] {
		for dy := 10; dy < 50; dy++ {
			img.SetRGBA(205, y+dy, black)
		}
	}
	g := DetectTableGrid(img)
	if g == nil || len(g.VLines) != 5 || g.VLines[1] != 120 || g.VLines[2] != 130 {
		t.Fatalf("lost true blank or accepted stroke: %+v", g)
	}
	red := color.RGBA{255, 0, 0, 255}
	for y := 20; y <= 260; y++ {
		img.SetRGBA(120, y, red)
	}
	if g = DetectTableGrid(img); len(g.VLines) != 4 || g.VLines[1] != 130 {
		t.Fatal(g.VLines)
	}
	for y := 20; y <= 260; y++ {
		img.SetRGBA(130, y, red)
	}
	if g = DetectTableGrid(img); len(g.VLines) != 5 {
		t.Fatal(g.VLines)
	}
}

func TestNumericSelectionPreservesText(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 72))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	var lines []Line
	for r, s := range []string{"120034", "56 0078", "90 0012"} {
		y := r * 24
		for _, x := range []int{10, 18, 36, 44, 52, 60} {
			for j := y + 7; j < y+17; j++ {
				for k := x; k < x+5; k++ {
					img.SetRGBA(k, j, color.RGBA{A: 255})
				}
			}
		}
		lines = append(lines, lineBox(s, 5, float64(y), 70, float64(y+24)))
	}
	result := Result{Lines: lines, tableLines: splitNumericSelection(img, lines, nil)}
	if result.Text() != "120034\n56 0078\n90 0012" || result.Table().TSV() != "12\t0034\n56\t0078\n90\t0012" {
		t.Fatal(result.Text(), result.Table().TSV())
	}
	for _, s := range []string{"1 20034", "12.0034", "12 034", "120 034", "1200345"} {
		lines[0].Text = s
		if splitNumericSelection(img, lines, nil) != nil {
			t.Fatalf("unsafe split %q", s)
		}
	}
	// Move the wide gap to the thousands position while keeping the
	// digit count and the visible space consistent with the pixels.
	for j := 7; j < 17; j++ {
		for k := 36; k < 41; k++ {
			img.SetRGBA(k, j, color.RGBA{255, 255, 255, 255})
		}
		for k := 26; k < 31; k++ {
			img.SetRGBA(k, j, color.RGBA{A: 255})
		}
	}
	lines[0].Text = "120 034"
	if _, _, ok := numericGap(img, lines[0]); ok {
		t.Fatal("split thousands grouping")
	}
	for i := range lines {
		lines[i].Text = "120034"
	}
	if splitNumericSelection(img, lines, nil) != nil {
		t.Fatal("split unspaced IDs")
	}
}

func TestMixedRowsAndOverlappingPadding(t *testing.T) {
	var lines []Line
	for i, s := range []string{"编号", "001", "002", "003", "004"} {
		y := float64(i * 11)
		lines = append(lines, lineBox(s, 4, y, 43, y+20), lineBox("类别", 64, y, 99, y+20), lineBox("商品名", 122, y, 172, y+20))
	}
	got := ExtractTable(lines, &TableGrid{VLines: []int{110}, HLines: []int{38, 49}})
	if got.NumRows() != 5 || got.NumCols() != 3 || got.Rows[1][0].Text != "001" {
		t.Fatal(got.TSV())
	}
	if _, ok := alignedNumericRows(toTextBoxes(lines[:len(lines)-1]), 20); ok {
		t.Fatal("incomplete body accepted")
	}
}

func TestNumericGapWithHeaderAndText(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 130, 96))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	lines := []Line{lineBox("批次", 5, 0, 25, 24), lineBox("编号", 34, 0, 70, 24), lineBox("商品", 80, 0, 120, 24)}
	for i, text := range []string{"120034", "56 0078", "90 0012"} {
		y := (i + 1) * 24
		for _, x := range []int{10, 18, 36, 44, 52, 60} {
			for j := y + 7; j < y+17; j++ {
				for k := x; k < x+5; k++ {
					img.SetRGBA(k, j, color.RGBA{A: 255})
				}
			}
		}
		lines = append(lines, lineBox(text, 5, float64(y), 70, float64(y+24)), lineBox("纸张", 80, float64(y), 120, float64(y+24)))
	}
	got := Result{Lines: lines, tableLines: splitNumericSelection(img, lines, nil)}
	if got.Table().TSV() != "批次\t编号\t商品\n12\t0034\t纸张\n56\t0078\t纸张\n90\t0012\t纸张" {
		t.Fatal(got.Table().TSV())
	}
	lines[0] = lineBox("标题", 5, 0, 69, 24)
	if splitNumericSelection(img, lines, nil) != nil {
		t.Fatal("split under spanning header")
	}
}

func TestCompactGridClipsOnlyPadding(t *testing.T) {
	var lines []Line
	for i := 0; i < 5; i++ {
		y := float64(11 * i)
		lines = append(lines, lineBox("类别", 3, y, 34, y+20), lineBox("0036", 26, y, 62, y+20), lineBox("城市", 58, y, 89, y+20))
	}
	grid := &TableGrid{HLines: []int{4, 15, 26, 37, 48, 59}, VLines: []int{1, 30, 60, 90}}
	if got, ok := numericRowsWithGrid(toTextBoxes(lines), 20, grid); !ok || got.NumRows() != 5 || got.NumCols() != 3 {
		t.Fatal(got.TSV())
	}
	grid.Regions = []TableRegion{{Top: 0, Left: 0, Bottom: 2, Right: 1}}
	if _, ok := numericRowsWithGrid(toTextBoxes(lines), 20, grid); ok {
		t.Fatal("ignored a real span")
	}
}

func TestShortInterruptedDividers(t *testing.T) {
	img := makeBorderedTableImage(220, 140, color.RGBA{255, 255, 255, 255}, color.RGBA{210, 210, 210, 255}, []int{20, 34, 48, 62, 76, 90, 104, 118}, []int{20, 110, 200})
	for y := 0; y < 140; y++ {
		if y%14 != 6 {
			img.SetRGBA(110, y, color.RGBA{220, 220, 220, 255})
		}
	}
	grid := DetectTableGrid(img)
	if grid == nil || !slices.Contains(grid.VLines, 110) {
		t.Fatalf("missed repeated divider %+v", grid)
	}
}
