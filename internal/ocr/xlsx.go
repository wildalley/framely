package ocr

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// XLSXOptions controls formatting when exporting a Table to an Excel workbook.
type XLSXOptions struct {
	SheetName   string
	HeaderRow   bool // style row 1 as a frozen bold header
	AutoNumbers bool // store safe numeric/percent values as Excel numbers
}

// DefaultXLSXOptions returns sensible defaults for Excel exports.
func DefaultXLSXOptions() XLSXOptions {
	return XLSXOptions{
		SheetName:   "识别表格",
		HeaderRow:   true,
		AutoNumbers: true,
	}
}

// ExcelColName converts a 0-based column index to its Excel column label
// (0 -> "A", 25 -> "Z", 26 -> "AA").
func ExcelColName(index int) string {
	if index < 0 {
		return "A"
	}
	var buf [8]byte
	pos := len(buf)
	n := index + 1
	for n > 0 {
		n--
		pos--
		buf[pos] = byte('A' + n%26)
		n /= 26
	}
	return string(buf[pos:])
}

// XLSX encodes the table as a standards-compliant OOXML (.xlsx) workbook
// without any external dependencies.
func (t Table) XLSX(opts XLSXOptions) ([]byte, error) {
	sheetName := sanitizeSheetName(opts.SheetName)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	files := []struct {
		name string
		body string
	}{
		{"[Content_Types].xml", xlsxContentTypes},
		{"_rels/.rels", xlsxRootRels},
		{"xl/workbook.xml", buildWorkbookXML(sheetName)},
		{"xl/_rels/workbook.xml.rels", xlsxWorkbookRels},
		{"xl/styles.xml", xlsxStylesXML},
		{"xl/worksheets/sheet1.xml", buildSheetXML(t, opts)},
	}
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if _, err = w.Write([]byte(f.body)); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sanitizeSheetName(name string) string {
	name = strings.TrimSpace(name)
	replacer := strings.NewReplacer(`\`, "", `/`, "", `?`, "", `*`, "", `[`, "", `]`, "", `:`, "")
	name = strings.TrimSpace(replacer.Replace(name))
	if name == "" {
		return "Sheet1"
	}
	runes := []rune(name)
	if len(runes) > 31 {
		name = string(runes[:31])
	}
	return name
}

func sanitizeXMLText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == 0x09 || r == 0x0A || r == 0x0D ||
			(r >= 0x20 && r <= 0xD7FF) ||
			(r >= 0xE000 && r <= 0xFFFD) ||
			(r >= 0x10000 && r <= 0x10FFFF) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(sanitizeXMLText(s)))
	return b.String()
}

type parsedValue struct {
	numeric bool
	percent bool
	value   float64
}

// parseExcelNumber safely detects numeric/percentage values without corrupting
// leading-zero codes (e.g. "00123"), long identifiers (>15 digits), or formulas.
func parseExcelNumber(raw string) parsedValue {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 32 {
		return parsedValue{}
	}
	// Never parse formula-like strings or multi-line strings.
	if strings.ContainsAny(s, "\n\r\t=") {
		return parsedValue{}
	}
	percent := false
	if strings.HasSuffix(s, "%") || strings.HasSuffix(s, "％") {
		percent = true
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "%"), "％"))
		if s == "" {
			return parsedValue{}
		}
	}
	sign := ""
	if s[0] == '-' || s[0] == '+' {
		sign = s[:1]
		s = s[1:]
		if s == "" {
			return parsedValue{}
		}
	}
	// Strip well-formed thousands separators (e.g. 1,234,567.89).
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ".")
		if len(parts) > 2 {
			return parsedValue{}
		}
		groups := strings.Split(parts[0], ",")
		if len(groups[0]) == 0 || len(groups[0]) > 3 {
			return parsedValue{}
		}
		for _, g := range groups[1:] {
			if len(g) != 3 {
				return parsedValue{}
			}
		}
		s = strings.ReplaceAll(s, ",", "")
	}
	// Reject leading-zero integer codes like "00123" or "0102".
	if len(s) > 1 && s[0] == '0' && s[1] != '.' {
		return parsedValue{}
	}
	// Count digits to avoid IEEE-754 precision loss on >15-digit IDs / phone / card numbers.
	digits := 0
	dots := 0
	for _, r := range s {
		if r == '.' {
			dots++
			if dots > 1 {
				return parsedValue{}
			}
			continue
		}
		if r < '0' || r > '9' {
			return parsedValue{}
		}
		digits++
	}
	if digits == 0 || digits > 15 {
		return parsedValue{}
	}
	v, err := strconv.ParseFloat(sign+s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return parsedValue{}
	}
	if percent {
		v /= 100
	}
	return parsedValue{numeric: true, percent: percent, value: v}
}

func displayWidth(s string) float64 {
	best := 0.0
	for _, line := range strings.Split(s, "\n") {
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
	return best
}

func buildWorkbookXML(sheetName string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
		`<sheets><sheet name="` + xmlEscape(sheetName) + `" sheetId="1" r:id="rId1"/></sheets>` +
		`</workbook>`
}

func buildSheetXML(t Table, opts XLSXOptions) string {
	cols := t.NumCols()
	rows := t.NumRows()

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)

	if rows > 0 && cols > 0 {
		dim := fmt.Sprintf("A1:%s%d", ExcelColName(cols-1), rows)
		b.WriteString(`<dimension ref="` + dim + `"/>`)
	}

	b.WriteString(`<sheetViews><sheetView workbookViewId="0">`)
	if opts.HeaderRow && rows >= 2 {
		b.WriteString(`<pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/>`)
	}
	b.WriteString(`</sheetView></sheetViews>`)
	b.WriteString(`<sheetFormatPr defaultRowHeight="20"/>`)

	if cols > 0 {
		widths := make([]float64, cols)
		for _, row := range t.Rows {
			for c, cell := range row {
				if cell.Covered || cell.ColSpan > 1 {
					continue
				}
				if w := displayWidth(cell.Text); w > widths[c] {
					widths[c] = w
				}
			}
		}
		b.WriteString(`<cols>`)
		for c, w := range widths {
			colW := math.Min(52, math.Max(10, w+3.5))
			fmt.Fprintf(&b, `<col min="%d" max="%d" width="%.2f" customWidth="1"/>`, c+1, c+1, colW)
		}
		b.WriteString(`</cols>`)
	}

	var merges []string
	b.WriteString(`<sheetData>`)
	for r, row := range t.Rows {
		isHeader := opts.HeaderRow && r == 0
		rowNum := r + 1
		if isHeader {
			fmt.Fprintf(&b, `<row r="%d" ht="24" customHeight="1">`, rowNum)
		} else {
			fmt.Fprintf(&b, `<row r="%d">`, rowNum)
		}
		for c, cell := range row {
			ref := fmt.Sprintf("%s%d", ExcelColName(c), rowNum)
			if cell.Covered {
				style := 0
				if isHeader {
					style = 1
				}
				fmt.Fprintf(&b, `<c r="%s" s="%d"/>`, ref, style)
				continue
			}
			spanC := max(1, cell.ColSpan)
			spanR := max(1, cell.RowSpan)
			if spanC > 1 || spanR > 1 {
				endC := min(cols-1, c+spanC-1)
				endR := min(rows, rowNum+spanR-1)
				if endC > c || endR > rowNum {
					merges = append(merges, fmt.Sprintf("%s:%s%d", ref, ExcelColName(endC), endR))
				}
			}

			text := sanitizeXMLText(cell.Text)
			if !isHeader && opts.AutoNumbers {
				if pv := parseExcelNumber(text); pv.numeric {
					style := 2
					if pv.percent {
						style = 3
					}
					fmt.Fprintf(&b, `<c r="%s" s="%d"><v>%s</v></c>`, ref, style, strconv.FormatFloat(pv.value, 'g', 15, 64))
					continue
				}
			}
			style := 0
			if isHeader {
				style = 1
			}
			if text == "" {
				fmt.Fprintf(&b, `<c r="%s" s="%d"/>`, ref, style)
				continue
			}
			preserve := ""
			if strings.HasPrefix(text, " ") || strings.HasSuffix(text, " ") || strings.Contains(text, "\n") {
				preserve = ` xml:space="preserve"`
			}
			fmt.Fprintf(&b, `<c r="%s" s="%d" t="inlineStr"><is><t%s>%s</t></is></c>`, ref, style, preserve, xmlEscape(text))
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)

	if len(merges) > 0 {
		fmt.Fprintf(&b, `<mergeCells count="%d">`, len(merges))
		for _, m := range merges {
			fmt.Fprintf(&b, `<mergeCell ref="%s"/>`, m)
		}
		b.WriteString(`</mergeCells>`)
	}
	b.WriteString(`</worksheet>`)
	return b.String()
}

const xlsxContentTypes = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
	`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
	`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
	`<Default Extension="xml" ContentType="application/xml"/>` +
	`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
	`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
	`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
	`</Types>`

const xlsxRootRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
	`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
	`</Relationships>`

const xlsxWorkbookRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
	`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
	`</Relationships>`

// Styles:
//   0: regular text cell (wrap, vertical center, thin border)
//   1: header cell (bold, soft grey fill, wrap, vertical center, thin border)
//   2: numeric cell (right-aligned, vertical center, thin border)
//   3: percentage cell (right-aligned, vertical center, thin border, 0.##%)
const xlsxStylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
	`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
	`<numFmts count="1"><numFmt numFmtId="164" formatCode="0.##%"/></numFmts>` +
	`<fonts count="2">` +
	`<font><sz val="11"/><name val="Calibri"/></font>` +
	`<font><b/><sz val="11"/><name val="Calibri"/></font>` +
	`</fonts>` +
	`<fills count="3">` +
	`<fill><patternFill patternType="none"/></fill>` +
	`<fill><patternFill patternType="gray125"/></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FFF2F4F7"/><bgColor indexed="64"/></patternFill></fill>` +
	`</fills>` +
	`<borders count="2">` +
	`<border><left style="thin"><color rgb="FFD9DDE3"/></left><right style="thin"><color rgb="FFD9DDE3"/></right><top style="thin"><color rgb="FFD9DDE3"/></top><bottom style="thin"><color rgb="FFD9DDE3"/></bottom></border>` +
	`<border><left style="thin"><color rgb="FFCBD2DC"/></left><right style="thin"><color rgb="FFCBD2DC"/></right><top style="thin"><color rgb="FFCBD2DC"/></top><bottom style="medium"><color rgb="FFCBD2DC"/></bottom></border>` +
	`</borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs count="4">` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0" applyBorder="1" applyAlignment="1"><alignment vertical="center" wrapText="1"/></xf>` +
	`<xf numFmtId="0" fontId="1" fillId="2" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment vertical="center" wrapText="1"/></xf>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` +
	`<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` +
	`</cellXfs>` +
	`</styleSheet>`
