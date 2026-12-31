package desktop

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/ocr"
)

func sampleTableOCRResult() ocr.Result {
	box := func(text string, x0, y0, x1, y1 float64) ocr.Line {
		return ocr.Line{
			Text:       text,
			Confidence: 0.99,
			Box:        [4]ocr.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}},
		}
	}
	return ocr.Result{
		Grid: &ocr.TableGrid{
			Width:  480,
			Height: 180,
			HLines: []int{20, 60, 110, 160},
			VLines: []int{20, 160, 320, 460},
		},
		Lines: []ocr.Line{
			box("品名", 30, 30, 80, 50),
			box("数量", 175, 30, 225, 50),
			box("增长率", 335, 30, 405, 50),
			box("键盘", 30, 75, 80, 95),
			box("120", 175, 75, 220, 95),
			box("15.5%", 335, 75, 400, 95),
			box("显示器", 30, 125, 95, 145),
			box("35", 175, 125, 210, 145),
			box("8.2%", 335, 125, 390, 145),
		},
	}
}

func TestOCRTableTabEditCopyAndExportExcel(t *testing.T) {
	v := newOCRWindow()
	v.autoTable = true
	var copied string
	v.copyText = func(text string) error { copied = text; return nil }
	var savedPath string
	var savedData []byte
	v.saveFile = func(title, defaultName, filterName, ext string) (string, error) {
		return "/tmp/export-test", nil
	}
	v.writeFile = func(path string, data []byte) error {
		savedPath = path
		savedData = append([]byte(nil), data...)
		return nil
	}

	v.finish(sampleTableOCRResult(), nil)
	if v.tab != ocrTabTable {
		t.Fatalf("autoTable did not switch to table tab: tab=%d", v.tab)
	}
	if v.table.NumRows() != 3 || v.table.NumCols() != 3 {
		t.Fatalf("unexpected table dimensions: %dx%d", v.table.NumRows(), v.table.NumCols())
	}

	tt := ui.NewTester(v.view, 760, 620)
	if !tt.HasText("3 行 × 3 列 · 框线识别") {
		t.Fatalf("missing table summary in texts: %v", tt.Texts())
	}

	// Click cell B2 ("120") and edit it via the formula bar.
	if err := tt.Click("单元格 B2：120"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("编辑单元格 B2"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("256")
	tt.Key(0, ui.KeyEnter)
	if got := v.table.Rows[1][1].Text; got != "256" {
		t.Fatalf("edited cell B2 = %q, want 256", got)
	}

	// Copy TSV and Markdown.
	if err := tt.Click("复制表格"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(copied, "键盘\t256\t15.5%") {
		t.Fatalf("unexpected TSV copy: %q", copied)
	}
	if err := tt.Click("复制 Markdown"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(copied, "| 键盘 | 256 | 15.5% |") {
		t.Fatalf("unexpected Markdown copy: %q", copied)
	}

	// Export Excel (.xlsx) and verify valid OOXML ZIP.
	if err := tt.Click("导出 Excel"); err != nil {
		t.Fatal(err)
	}
	if savedPath != "/tmp/export-test.xlsx" {
		t.Fatalf("savedPath = %q, want .xlsx suffix", savedPath)
	}
	if _, err := zip.NewReader(bytes.NewReader(savedData), int64(len(savedData))); err != nil {
		t.Fatalf("exported xlsx is not a valid zip: %v", err)
	}

	// Export CSV and verify UTF-8 BOM.
	if err := tt.Click("导出 CSV"); err != nil {
		t.Fatal(err)
	}
	if savedPath != "/tmp/export-test.csv" || !bytes.HasPrefix(savedData, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("unexpected CSV export path=%q len=%d", savedPath, len(savedData))
	}

	// Delete last row, then reset back to original table.
	v.selectTableCell(2, 0)
	tt.Frame()
	if err := tt.Click("删行"); err != nil {
		t.Fatal(err)
	}
	if v.table.NumRows() != 2 {
		t.Fatalf("expected 2 rows after delete, got %d", v.table.NumRows())
	}
	if err := tt.Click("重置"); err != nil {
		t.Fatal(err)
	}
	if v.table.NumRows() != 3 || v.table.Rows[1][1].Text != "120" {
		t.Fatalf("reset did not restore original table: %+v", v.table.Rows)
	}

	// Compact layout check (400x400 dark mode) ensures footer buttons stay visible.
	ttCompact := ui.NewTester(v.view, 400, 400)
	ttCompact.SetDark(true)
	for _, label := range []string{"表格", "复制表格", "导出 CSV", "导出 Excel"} {
		r, ok := ttCompact.Find(label)
		if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 400.5 || r.Y+r.H > 400.5 {
			t.Fatalf("%s clipped in compact view: %+v", label, r)
		}
	}

	v.release()
	if !v.table.IsEmpty() || !v.tableOrig.IsEmpty() || v.saveFile != nil {
		t.Fatal("release did not clear table state")
	}
}

func TestEditMergedTable(t *testing.T) {
	v := newOCRWindow()
	covered := ocr.TableCell{Covered: true}
	single := ocr.TableCell{RowSpan: 1, ColSpan: 1, Text: "next"}
	v.setTable(ocr.Table{Rows: [][]ocr.TableCell{
		{single, {Text: "group", RowSpan: 3, ColSpan: 2}, covered, single},
		{single, covered, covered, single},
		{single, covered, covered, single},
	}})
	v.tab = ocrTabTable
	uiTest := ui.NewTester(v.view, 760, 620)
	if err := uiTest.Click("单元格 B1："); err != nil {
		t.Fatal(err)
	}
	if v.tableEditRow != 0 || v.tableEditCol != 1 {
		t.Fatal("continuation did not select anchor")
	}
	v.selectTableCell(2, 2)
	if v.tableEditRow != 0 || v.tableEditCol != 1 {
		t.Fatal("wrong anchor")
	}
	v.deleteTableCol(1)
	v.deleteTableRow(0)
	cell := v.table.Rows[0][1]
	if cell.Text != "group" || cell.RowSpan != 2 || cell.ColSpan != 1 || v.table.Rows[1][0].ColSpan != 1 || !v.table.Rows[1][1].Covered {
		t.Fatal(v.table)
	}
	v.deleteTableRow(1)
	if v.table.Rows[0][1].RowSpan != 1 {
		t.Fatal(v.table)
	}
}
