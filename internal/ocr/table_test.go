package ocr

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"image"
	"image/color"
	"io"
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
