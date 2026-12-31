package desktop

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/ocr"
)

func (v *ocrWindow) setTable(tbl ocr.Table) {
	v.table = tbl
	v.tableOrig = tbl.Clone()
	v.tableEditRow = -1
	v.tableEditCol = -1
}

func (v *ocrWindow) tableDirty() bool {
	if v.table.NumRows() != v.tableOrig.NumRows() || v.table.NumCols() != v.tableOrig.NumCols() {
		return true
	}
	for r := range v.table.Rows {
		for c := range v.table.Rows[r] {
			if v.table.Rows[r][c] != v.tableOrig.Rows[r][c] {
				return true
			}
		}
	}
	return false
}

func (v *ocrWindow) selectTableCell(r, c int) {
	if r < 0 || r >= v.table.NumRows() || c < 0 || c >= v.table.NumCols() {
		v.tableEditRow, v.tableEditCol = -1, -1
		return
	}
	if v.table.Rows[r][c].Covered {
		for y := r; y >= 0; y-- {
			for x := c; x >= 0; x-- {
				cell := v.table.Rows[y][x]
				if !cell.Covered && x+cell.ColSpan > c && y+cell.RowSpan > r {
					v.tableEditRow, v.tableEditCol = y, x
					return
				}
			}
		}
		v.tableEditRow, v.tableEditCol = -1, -1
		return
	}
	v.tableEditRow, v.tableEditCol = r, c
}

func (v *ocrWindow) deleteTableRow(r int) {
	if r < 0 || r >= v.table.NumRows() || v.table.NumRows() <= 1 {
		return
	}
	rows := v.table.Rows
	for y := 0; y <= r; y++ {
		for x, cell := range rows[y] {
			if cell.RowSpan <= 1 || y+cell.RowSpan <= r {
				continue
			}
			cell.RowSpan--
			if y == r {
				rows[y+1][x] = cell
			} else {
				rows[y][x] = cell
			}
		}
	}
	v.table.Rows = append(rows[:r], rows[r+1:]...)
	if v.tableEditRow > r {
		v.tableEditRow--
	}
	v.selectTableCell(min(v.tableEditRow, v.table.NumRows()-1), v.tableEditCol)
}

func (v *ocrWindow) deleteTableCol(col int) {
	if col < 0 || col >= v.table.NumCols() || v.table.NumCols() <= 1 {
		return
	}
	for r, row := range v.table.Rows {
		for x := 0; x <= col; x++ {
			cell := row[x]
			if cell.ColSpan <= 1 || x+cell.ColSpan <= col {
				continue
			}
			cell.ColSpan--
			if x == col {
				row[x+1] = cell
			} else {
				row[x] = cell
			}
		}
		v.table.Rows[r] = append(row[:col], row[col+1:]...)
	}
	if v.tableEditCol > col {
		v.tableEditCol--
	}
	v.selectTableCell(v.tableEditRow, min(v.tableEditCol, v.table.NumCols()-1))
}

func tableSourceLabel(source string) string {
	switch source {
	case "grid":
		return "框线识别"
	case "hybrid":
		return "混合识别"
	default:
		return "对齐推算"
	}
}

func tableColWidths(tbl ocr.Table) []float32 {
	cols := tbl.NumCols()
	if cols == 0 {
		return nil
	}
	widths := make([]float32, cols)
	for c := range cols {
		best := 4.0
		for _, row := range tbl.Rows {
			cell := row[c]
			if cell.Covered || cell.ColSpan > 1 {
				continue
			}
			for _, line := range strings.Split(cell.Text, "\n") {
				w := 0.0
				for _, r := range line {
					if unicode.Is(unicode.Han, r) || (r >= 0x3000 && r <= 0x9FFF) || (r >= 0xFF00 && r <= 0xFFEF) {
						w += 2.0
					} else {
						w += 1.05
					}
				}
				if w > best {
					best = w
				}
			}
		}
		px := float32(math.Round(best*7.8)) + 26
		if px < 88 {
			px = 88
		}
		if px > 240 {
			px = 240
		}
		widths[c] = px
	}
	return widths
}

func (v *ocrWindow) tableView(c *ui.Context) {
	t := c.Theme()
	if v.table.IsEmpty() {
		empty := ui.Column(c).Grow(1).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(8).Radius(12)
		brand.ApplyGlassCard(c, empty, t.Surface, t.Border)
		empty.Children(func() {
			title := "识别出文字后会自动整理为表格"
			sub := "支持有框线与无框线表格，可导出为 Excel (.xlsx) / CSV 或直接粘贴"
			if v.running {
				title = "正在识别表格结构…"
			}
			ui.Text(c, title).FontSize(15).FontWeight(500)
			ui.Text(c, sub).FontSize(12).TextColor(t.TextMuted).MaxLines(2)
		})
		return
	}

	// Top compact toolbar.
	ui.Row(c.Key("table-toolbar")).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		summary := fmt.Sprintf("%d 行 × %d 列 · %s", v.table.NumRows(), v.table.NumCols(), tableSourceLabel(v.table.Source))
		ui.Box(c).Padding(4, 10).Radius(6).Background(brand.GlassWell(c)).Border(1, brand.GlassWellBorder(c)).Children(func() {
			ui.Text(c, summary).FontSize(11).FontWeight(600).TextColor(t.Text)
		})
		headerToggle := ui.Toggle(c.Key("table-header-toggle"), &v.tableHeader, "首行表头").
			Tooltip("导出 Excel 时加粗冻结首行，Markdown 以首行作为表头")
		if v.tableHeader {
			headerToggle.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, t.Accent)
		} else {
			brand.GlassButton(c, headerToggle)
		}
		numToggle := ui.Toggle(c.Key("table-num-toggle"), &v.tableNumbers, "识别数值").
			Tooltip("导出 Excel 时自动将数字与百分比转为数值格式，前导零编码与长证件号保持文本")
		if v.tableNumbers {
			numToggle.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, t.Accent)
		} else {
			brand.GlassButton(c, numToggle)
		}
		if v.tableDirty() {
			if ui.Button(c.Key("table-reset"), "重置").Clicked() {
				v.table = v.tableOrig.Clone()
				v.tableEditRow, v.tableEditCol = -1, -1
			}
		}
		ui.Spacer(c).Grow(1).MinWidth(0)
		if !v.table.LooksLikeTable() {
			ui.Text(c, "未检测到多列表格，仍可编辑或导出").FontSize(11).TextColor(t.TextMuted).MaxLines(1)
		} else if v.tableEditRow < 0 {
			ui.Text(c, "点选单元格可修改内容").FontSize(11).TextColor(t.TextMuted).MaxLines(1)
		}
	})

	// Formula / cell editor bar when a cell is selected.
	if v.tableEditRow >= 0 && v.tableEditRow < v.table.NumRows() &&
		v.tableEditCol >= 0 && v.tableEditCol < v.table.NumCols() {
		cell := &v.table.Rows[v.tableEditRow][v.tableEditCol]
		coord := fmt.Sprintf("%s%d", ocr.ExcelColName(v.tableEditCol), v.tableEditRow+1)
		fbar := ui.Row(c.Key("table-formula-bar")).FillWidth().Padding(6, 10).Gap(6).AlignItems(ui.Center).Radius(10)
		brand.ApplyGlassCard(c, fbar, t.Surface, t.Accent)
		fbar.Border(1, t.Accent).Children(func() {
			ui.Box(c).MinWidth(38).Padding(3, 8).Radius(5).Background(brand.Soft(c)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, coord).FontSize(11).FontWeight(700).TextColor(brand.Ink(c))
			})
			inp := ui.TextInput(c.Key(fmt.Sprintf("table-edit-%d-%d", v.tableEditRow, v.tableEditCol)), &cell.Text).
				Label("编辑单元格 " + coord).Grow(1).MinWidth(80)
			if inp.Submitted() {
				if next := v.tableEditRow + max(1, cell.RowSpan); next < v.table.NumRows() {
					v.selectTableCell(next, v.tableEditCol)
				} else {
					v.tableEditRow, v.tableEditCol = -1, -1
				}
			}
			if ui.Button(c.Key("table-del-row"), "删行").Disabled(v.table.NumRows() <= 1).Clicked() {
				v.deleteTableRow(v.tableEditRow)
			}
			if ui.Button(c.Key("table-del-col"), "删列").Disabled(v.table.NumCols() <= 1).Clicked() {
				v.deleteTableCol(v.tableEditCol)
			}
			if ui.Button(c.Key("table-edit-done"), "完成").Clicked() {
				v.tableEditRow, v.tableEditCol = -1, -1
			}
		})
	}

	// Bidirectional scrollable spreadsheet grid.
	colW := tableColWidths(v.table)
	const gutterW float32 = 38
	totalW := gutterW
	for _, w := range colW {
		totalW += w
	}

	tableFrame := ui.Box(c.Key("ocr-table-frame")).Grow(1).MinHeight(80).FillWidth().Radius(12).Clip()
	brand.ApplyGlassCard(c, tableFrame, t.Surface, t.Border)
	gridBorder := brand.GlassDivider(c)
	headerBg := t.Background
	gutterBg := t.Background
	evenRowBg := t.Surface
	oddRowBg := t.Background
	if brand.Glass() {
		headerBg = brand.GlassWell(c)
		gutterBg = brand.GlassWell(c)
		evenRowBg = ui.Transparent
		oddRowBg = brand.GlassWell(c)
	}
	tableFrame.Children(func() {
		ui.ScrollBoth(c.Key("ocr-table-scroll")).Fill().Children(func() {
			ui.Column(c.Key("ocr-table-grid")).Width(totalW).Shrink(0).Children(func() {
				// Column letters header (A, B, C...)
				ui.Row(c.Key("table-col-headers")).Width(totalW).Height(28).Background(headerBg).
					BorderWidth(0, 0, 1, 0).BorderColor(gridBorder).Children(func() {
					ui.Box(c).Width(gutterW).FillHeight().Justify(ui.Center).AlignItems(ui.Center).
						BorderWidth(0, 1, 0, 0).BorderColor(gridBorder).Children(func() {
						ui.Text(c, "#").FontSize(11).FontWeight(600).TextColor(t.TextMuted)
					})
					for col, w := range colW {
						ui.Box(c).Width(w).FillHeight().Justify(ui.Center).AlignItems(ui.Center).
							BorderWidth(0, 1, 0, 0).BorderColor(gridBorder).Children(func() {
							ui.Text(c, ocr.ExcelColName(col)).FontSize(11).FontWeight(600).TextColor(t.TextMuted)
						})
					}
				})

				// A vertical continuation still occupies its full column width.
				anchors := make([]int, len(colW))
				for r, row := range v.table.Rows {
					isHeader := v.tableHeader && r == 0
					rowBg := evenRowBg
					if isHeader {
						rowBg = brand.Soft(c)
					} else if r%2 == 1 {
						rowBg = oddRowBg
					}
					ui.Row(c.Key(fmt.Sprintf("tr-%d", r))).Width(totalW).MinHeight(34).Background(rowBg).
						BorderWidth(0, 0, 1, 0).BorderColor(gridBorder).AlignItems(ui.Stretch).Children(func() {
						// Row index gutter
						ui.Box(c).Width(gutterW).Justify(ui.Center).AlignItems(ui.Center).Background(gutterBg).
							BorderWidth(0, 1, 0, 0).BorderColor(gridBorder).Children(func() {
							ui.Text(c, fmt.Sprintf("%d", r+1)).FontSize(11).TextColor(t.TextMuted)
						})

						for col := 0; col < len(row); col++ {
							cell := row[col]
							anchor := r
							if cell.Covered {
								anchor = anchors[col]
								cell = v.table.Rows[anchor][col]
								cell.Text = ""
							} else {
								anchors[col] = r
							}
							span := max(1, cell.ColSpan)
							cellW := float32(0)
							for k := 0; k < span && col+k < len(colW); k++ {
								cellW += colW[col+k]
							}
							selected := anchor == v.tableEditRow && col == v.tableEditCol
							coord := fmt.Sprintf("%s%d", ocr.ExcelColName(col), anchor+1)
							cellEl := ui.ButtonBase(c.Key(fmt.Sprintf("tc-%d-%d", r, col))).
								Label(fmt.Sprintf("单元格 %s：%s", coord, cell.Text)).
								Width(cellW).MinHeight(34).Padding(6, 9).Justify(ui.Center).AlignItems(ui.Start)
							if selected {
								cellEl.Background(brand.Soft(c)).Border(2, t.Accent)
							} else {
								cellEl.BorderWidth(0, 1, 0, 0).BorderColor(gridBorder)
							}
							cellEl.Children(func() {
								txt := ui.Text(c, cell.Text).FontSize(12).MaxLines(3).FillWidth()
								if isHeader {
									txt.FontWeight(600).TextColor(brand.Ink(c))
								} else {
									txt.TextColor(t.Text)
								}
							})
							if cellEl.Clicked() {
								v.selectTableCell(anchor, col)
							}
							col += span - 1
						}
					})
				}
			})
		})
	})
}

func (v *ocrWindow) exportTable(c *ui.Context, format string) {
	if v.closed || v.table.IsEmpty() || v.tableExporting || v.saveFile == nil || v.writeFile == nil {
		return
	}
	v.tableExporting = true
	tbl := v.table.Clone()
	opts := ocr.XLSXOptions{
		SheetName:   "识别表格",
		HeaderRow:   v.tableHeader,
		AutoNumbers: v.tableNumbers,
	}
	stamp := time.Now().Format("20060102-150405")
	title, defaultName, filterName, ext := "导出 Excel 表格", "Framely-表格-"+stamp+".xlsx", "Excel 工作簿", "xlsx"
	if format == "csv" {
		title, defaultName, filterName, ext = "导出 CSV 表格", "Framely-表格-"+stamp+".csv", "CSV 表格", "csv"
	}
	saveFile, writeFile, later, run := v.saveFile, v.writeFile, v.later, v.run
	work := func() {
		path, err := saveFile(title, defaultName, filterName, ext)
		if err != nil || path == "" {
			if later != nil {
				later(func() {
					v.tableExporting = false
					if err != nil {
						v.pendingToast = "导出失败：" + err.Error()
					}
				})
			} else {
				v.tableExporting = false
			}
			return
		}
		if !strings.EqualFold(filepath.Ext(path), "."+ext) {
			path += "." + ext
		}
		var data []byte
		if format == "csv" {
			data, err = tbl.CSV()
		} else {
			data, err = tbl.XLSX(opts)
		}
		if err == nil {
			err = writeFile(path, data)
		}
		done := func() {
			v.tableExporting = false
			if err != nil {
				v.pendingToast = "导出失败：" + err.Error()
				return
			}
			v.pendingToast = "已导出 " + filepath.Base(path)
		}
		if later != nil {
			later(done)
		} else {
			done()
		}
	}
	if run != nil {
		run(work)
	} else {
		work()
		if v.pendingToast != "" && c != nil {
			c.Toast(v.pendingToast)
			v.pendingToast = ""
		}
	}
}
