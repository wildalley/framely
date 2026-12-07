package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/editor"
	"github.com/wildalley/framely/internal/ocr"
	"github.com/wildalley/framely/internal/ocrtext"
	"github.com/wildalley/framely/internal/translate"
)

const (
	ocrTabWords     = 0
	ocrTabText      = 1
	ocrTabTranslate = 2
	ocrTabTable     = 3
)

func (s *application) recognizePicture(picture editor.Picture) { s.recognize(picture, ocrTabWords) }

// translatePicture recognizes the picture's text and translates it.
func (s *application) translatePicture(picture editor.Picture) { s.recognize(picture, ocrTabTranslate) }

// recognizeTablePicture recognizes the picture's text and opens the table view.
func (s *application) recognizeTablePicture(picture editor.Picture) {
	s.recognize(picture, ocrTabTable)
}

func (s *application) recognize(picture editor.Picture, startTab int) {
	defer picture.Close()
	retained := picture.Retain()
	ctx, cancel := context.WithCancel(s.ctx)
	progress, complete := s.startOCRMode(cancel, startTab)
	pixels := picture.OCRPixels()
	s.worker(func() {
		defer retained.Close()
		defer cancel()
		result, err := ocr.RecognizePrepared(ctx, func(context.Context) (*image.RGBA, error) { return pixels, nil }, progress)
		complete(result, err)
	})
}

type ocrWindow struct {
	win             *mygo.Window
	ctx             context.Context
	cancel          context.CancelFunc
	closed, running bool
	status, text    string
	tab             int
	characters      bool
	selection       *ocrtext.Selection
	rows            [][2]int
	list            ui.ListState
	wordScroll      ui.ScrollState
	anchor          int
	preview         string
	selected        int
	copyText        func(string) error
	closeWindow     func()
	hits            []ocrWordHit
	hitUsed         int
	sweep           ocrSweep

	// Translation, on the third tab. translator runs off the main thread
	// through run; later brings its result back while the window is open.
	translator    func(ctx context.Context, text, target string) (translate.Result, error)
	run, later    func(func())
	openSettings  func()
	provider      string // the service's name, empty when none is set
	offline       bool   // the service is a model on this computer
	autoTranslate bool   // switch to the translation once text is recognized
	target        string // translate.Auto, Chinese or English
	tr            ocrTranslation
	trConfig      config.Config
	trGeneration  uint64 // identifies the request allowed to update the window

	// Table reconstruction & Excel/CSV export, on the fourth tab.
	autoTable      bool
	table          ocr.Table
	tableOrig      ocr.Table
	tableHeader    bool
	tableNumbers   bool
	tableEditRow   int
	tableEditCol   int
	tableExporting bool
	pendingToast   string
	saveFile       func(title, defaultName, filterName, ext string) (string, error)
	writeFile      func(path string, data []byte) error
}

// ocrTranslation is the translation of source, or its progress or error.
type ocrTranslation struct {
	running                    bool
	cancel                     context.CancelFunc
	source                     string
	text                       string
	err                        string
	canceled                   bool
	resultSource, resultTarget string
	showSource                 bool
	hint, action               string
	details                    bool
}

func newOCRWindow() *ocrWindow {
	return &ocrWindow{
		ctx:          context.Background(),
		selection:    ocrtext.New("", false),
		anchor:       -1,
		copyText:     func(text string) error { mygo.Clipboard.WriteText(text); return nil },
		tableHeader:  true,
		tableNumbers: true,
		tableEditRow: -1,
		tableEditCol: -1,
		writeFile:    func(path string, data []byte) error { return os.WriteFile(path, data, 0o644) },
	}
}

func (s *application) openOCR() *ocrWindow {
	if s.scroll != nil && s.scroll.running {
		s.scroll.show()
	}
	v := newOCRWindow()
	v.ctx = s.ctx
	s.operations++
	v.win = mygo.NewWindow(mygo.WindowOptions{Title: brand.Title("文字识别"), Width: 760, Height: 620, MinWidth: 400, MinHeight: 400, UseContentSize: true, Vibrancy: brand.WindowVibrancy(), Content: ui.View(v.view)})
	v.closeWindow = func() { v.win.Close() }
	s.ocrWindows = append(s.ocrWindows, v)
	v.win.OnClosed(func() {
		v.release()
		s.ocrWindows = slices.DeleteFunc(s.ocrWindows, func(window *ocrWindow) bool { return window == v })
		s.operations--
		s.maybeQuit()
	})
	v.setTranslationConfig(s.cfg)
	v.run = s.worker
	v.later = func(fn func()) {
		s.dispatch(func() {
			if !v.closed {
				fn()
				v.win.Invalidate()
			}
		})
	}
	v.openSettings = s.showTranslationSettings
	v.saveFile = func(title, defaultName, filterName, ext string) (string, error) {
		return mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      v.win,
			Title:       title,
			ButtonLabel: "导出",
			DefaultPath: defaultName,
			Filters:     []mygo.FileFilter{{Name: filterName, Extensions: []string{ext}}},
		})
	}
	return v
}

// setTranslationConfig replaces the request's immutable configuration on the
// main thread. A changed service invalidates pending/results from the old one;
// saving settings alone must not send text to the newly selected service.
func (v *ocrWindow) setTranslationConfig(next config.Config) {
	if v.closed {
		return
	}
	previous := v.trConfig
	changed := previous.TranslateProvider != next.TranslateProvider ||
		previous.TranslateBaseURL != next.TranslateBaseURL ||
		previous.TranslateModel != next.TranslateModel ||
		previous.TranslateTarget != next.TranslateTarget
	if changed {
		v.resetTranslation()
		v.autoTranslate = false
	}
	if previous.TranslateTarget != next.TranslateTarget {
		v.target = next.TranslateTarget
	}
	v.trConfig = next
	p := translate.Provider(next.TranslateProvider)
	v.provider = ""
	if p != translate.None {
		v.provider = p.Label()
	}
	v.offline = p == translate.Offline
	v.translator = func(ctx context.Context, text, target string) (translate.Result, error) {
		return translateWith(ctx, next, text, target)
	}
}

func (v *ocrWindow) resetTranslation() {
	if v.tr.cancel != nil {
		v.tr.cancel()
	}
	v.trGeneration++
	v.tr = ocrTranslation{}
}

// cancelTranslation invalidates late callbacks while preserving the last
// successful result and the source/direction that produced it.
func (v *ocrWindow) cancelTranslation() {
	if v.tr.cancel != nil {
		v.tr.cancel()
	}
	v.trGeneration++
	v.tr.running, v.tr.cancel, v.tr.canceled = false, nil, true
	v.tr.err, v.tr.hint, v.tr.action = "", "", ""
}

// startTranslate keeps the last successful result until its replacement arrives.
func (v *ocrWindow) startTranslate() {
	text := strings.TrimSpace(v.text)
	if v.closed || v.ctx.Err() != nil || text == "" || v.translator == nil {
		return
	}
	v.cancelTranslation()
	generation := v.trGeneration
	ctx, cancel := context.WithCancel(v.ctx)
	v.tr.running, v.tr.cancel, v.tr.source, v.tr.canceled, v.tr.details = true, cancel, v.text, false, false
	source := v.text
	translator, target, later := v.translator, v.target, v.later
	v.run(func() {
		defer cancel()
		result, err := translator(ctx, text, target)
		later(func() {
			if v.closed || generation != v.trGeneration || v.ctx.Err() != nil {
				return // Replaced, cancelled or closed.
			}
			v.tr.running, v.tr.cancel = false, nil
			if err != nil {
				v.tr.err = err.Error()
				v.tr.hint, v.tr.action = translationRecovery(err)
				return
			}
			v.tr.text, v.tr.resultSource, v.tr.resultTarget = result.Text, source, result.Target
		})
	})
}

func (s *application) showOCR(result ocr.Result) { v := s.openOCR(); v.finish(result, nil) }

func (s *application) startOCR(cancel context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error)) {
	return s.startOCRMode(cancel, ocrTabWords)
}

func (s *application) startOCRTable(cancel context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error)) {
	return s.startOCRMode(cancel, ocrTabTable)
}

// startOCRWith opens the text window for a recognition; with translate,
// it shows the translation once the text is in.
func (s *application) startOCRWith(cancel context.CancelFunc, translate bool) (func(ocr.Progress), func(ocr.Result, error)) {
	mode := ocrTabWords
	if translate {
		mode = ocrTabTranslate
	}
	return s.startOCRMode(cancel, mode)
}

func (s *application) startOCRMode(cancel context.CancelFunc, startTab int) (func(ocr.Progress), func(ocr.Result, error)) {
	v := s.openOCR()
	v.autoTranslate = startTab == ocrTabTranslate
	v.autoTable = startTab == ocrTabTable
	if startTab == ocrTabTable {
		v.tab = ocrTabTable
	}
	v.cancel = cancel
	v.running = true
	v.status = "等待识别…"
	dispatch := v.later
	// Merge and segment on the OCR goroutine; dispatch only prepared text to
	// the UI, so model progress cannot stall selection or window movement.
	var lines []ocr.Line
	return func(p ocr.Progress) {
			var next *ocrText
			if len(p.Lines) > 0 {
				lines = append(lines, p.Lines...)
				next = prepareOCRText((ocr.Result{Lines: ocr.MergeLines(lines)}).Text())
			}
			dispatch(func() { v.progress(p, next) })
		}, func(r ocr.Result, err error) {
			lines = nil
			var next *ocrText
			var tbl ocr.Table
			if err == nil {
				next = prepareOCRText(r.Text())
				tbl = r.Table()
			}
			dispatch(func() {
				v.finishPreparedWithTable(r, err, next, tbl)
				s.scheduleIdleTrim()
			})
		}
}

func (v *ocrWindow) release() {
	if v.closed {
		return
	}
	v.closed = true
	v.running = false
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.rows = nil
	v.text = ""
	v.preview = ""
	v.selection = nil
	v.list = ui.ListState{}
	v.wordScroll = ui.ScrollState{}
	v.copyText = nil
	v.closeWindow = nil
	v.hits, v.hitUsed, v.sweep = nil, 0, ocrSweep{}
	v.resetTranslation()
	v.trConfig = config.Config{}
	v.translator, v.run, v.later, v.openSettings = nil, nil, nil, nil
	v.table, v.tableOrig = ocr.Table{}, ocr.Table{}
	v.tableEditRow, v.tableEditCol = -1, -1
	v.tableExporting, v.pendingToast = false, ""
	v.saveFile, v.writeFile = nil, nil
}

func (v *ocrWindow) progress(p ocr.Progress, next *ocrText) {
	if !v.running {
		return
	}
	switch p.Stage {
	case "queued":
		v.status = "已排队，等待上一张图片完成…"
	case "preparing":
		v.status = "正在准备选区…"
	case "recognizing":
		v.status = "正在本地识别…"
		if p.Total > 0 {
			v.status = fmt.Sprintf("正在识别 %d / %d 区块", p.Completed, p.Total)
		}
	}
	if next != nil {
		v.setPrepared(next, true)
	}
}

func (v *ocrWindow) finish(result ocr.Result, err error) {
	var next *ocrText
	var tbl ocr.Table
	if err == nil {
		next = prepareOCRText(result.Text())
		tbl = result.Table()
	}
	v.finishPreparedWithTable(result, err, next, tbl)
}

func (v *ocrWindow) finishPrepared(result ocr.Result, err error, next *ocrText) {
	var tbl ocr.Table
	if err == nil {
		tbl = result.Table()
	}
	v.finishPreparedWithTable(result, err, next, tbl)
}

func (v *ocrWindow) finishPreparedWithTable(result ocr.Result, err error, next *ocrText, tbl ocr.Table) {
	v.running = false
	v.cancel = nil
	if err != nil {
		if errors.Is(err, context.Canceled) {
			v.status = "识别已取消，已完成的文字仍可使用"
		} else {
			v.status = "识别失败：" + err.Error()
		}
		return
	}
	v.setPrepared(next, true)
	v.setTable(tbl)
	v.status = fmt.Sprintf("识别完成 · %d 行 · 点选文字，组合复制", len(result.Lines))
	if tbl.LooksLikeTable() {
		v.status = fmt.Sprintf("识别完成 · %d 行 · 检测到 %d×%d 表格", len(result.Lines), tbl.NumRows(), tbl.NumCols())
	}
	if len(result.Lines) == 0 {
		v.status = "未找到文字，可缩小选区后重试"
		return
	}
	if v.autoTable {
		v.autoTable = false
		v.tab = ocrTabTable
		return
	}
	if v.autoTranslate {
		v.autoTranslate = false
		v.tab = ocrTabTranslate
		if v.provider != "" {
			v.startTranslate()
		}
	}
}

func (v *ocrWindow) setText(text string, preserve bool) {
	v.setPrepared(prepareOCRText(text), preserve)
}

type ocrText struct{ words, characters *ocrtext.Selection }

func prepareOCRText(text string) *ocrText {
	return &ocrText{words: ocrtext.New(text, false), characters: ocrtext.New(text, true)}
}

func (v *ocrWindow) setPrepared(text *ocrText, preserve bool) {
	v.sweep = ocrSweep{}
	old := v.selection
	next := text.words
	if v.characters {
		next = text.characters
	}
	if preserve && old != nil {
		next.PreserveFrom(old)
	}
	v.text = next.Text
	v.selection = next
	v.rows = next.Rows()
	v.anchor = -1
	v.refreshSelection()
}

func (v *ocrWindow) refreshSelection() {
	v.selected = v.selection.Count()
	v.preview = v.selection.SelectedText()
}
func (v *ocrWindow) copy(c *ui.Context, text string) {
	if text == "" {
		return
	}
	if err := v.copyText(text); err != nil {
		c.Toast("复制失败：" + err.Error())
	} else {
		c.Toast("已复制")
	}
}

func (v *ocrWindow) view(c *ui.Context) {
	if v.closed {
		return
	}
	panelTheme(c)
	if v.pendingToast != "" {
		c.Toast(v.pendingToast)
		v.pendingToast = ""
	}
	if v.tab != ocrTabWords {
		v.sweep = ocrSweep{}
	}
	if c.Shortcut(0, ui.KeyEscape) {
		if v.tab == ocrTabTable && v.tableEditRow >= 0 {
			v.tableEditRow, v.tableEditCol = -1, -1
			return
		}
		if v.closeWindow != nil {
			v.closeWindow()
		}
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyW) {
		if v.closeWindow != nil {
			v.closeWindow()
		}
		return
	}
	if v.tab == ocrTabTranslate && c.Shortcut(ui.Cmd, ui.KeyC) {
		v.copy(c, v.tr.text)
	}
	if v.tab == ocrTabTable && v.tableEditRow < 0 && c.Shortcut(ui.Cmd, ui.KeyC) {
		if tsv := v.table.TSV(); tsv != "" {
			if err := v.copyText(tsv); err != nil {
				c.Toast("复制失败：" + err.Error())
			} else {
				c.Toast("已复制表格，可直接粘贴到 Excel")
			}
		}
	}
	if v.tab == ocrTabWords {
		if c.Shortcut(ui.Cmd, ui.KeyA) {
			v.selection.All(true)
			v.refreshSelection()
		}
		if c.Shortcut(ui.Cmd, ui.KeyC) {
			v.copy(c, v.preview)
		}
	}
	t := c.Theme()
	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	}
	root := ui.Column(c).Fill()
	brand.ApplyPanelBackdrop(c, root)
	root.Children(func() {
		subtitle := "离线识别 · 不上传图片"
		if v.tab == ocrTabTranslate && v.offline {
			subtitle = "本机离线翻译 · 不联网"
		} else if v.tab == ocrTabTranslate && v.provider != "" {
			subtitle = "译文由 " + v.provider + " 生成 · 只发送文字，不发送图片"
		} else if v.tab == ocrTabTable {
			subtitle = "离线表格识别 · 支持导出 Excel / CSV / Markdown"
		}
		// Streamlined header with divider.
		hdr := ui.Column(c.Key("ocr-header")).FillWidth().Padding(12, 16, 8).Gap(8)
		brand.ApplyGlassBar(c, hdr, false, t.Background, t.Border)
		hdr.Children(func() {
			panelHeader(c, "提取文字", subtitle, func() {
				if v.running && ui.Button(c, "取消识别").Clicked() {
					if v.cancel != nil {
						v.cancel()
					}
					v.status = "正在取消…"
				}
			})
			previousTab := v.tab
			ui.Tabs(c, &v.tab, "选词复制", "全文编辑", "翻译", "表格")
			if previousTab != v.tab {
				v.sweep = ocrSweep{}
				if v.tab == ocrTabTranslate && v.provider != "" && !v.running && !v.tr.running && v.tr.source != v.text {
					v.startTranslate()
				}
			}
			if previousTab == ocrTabText && v.tab == ocrTabWords && v.text != v.selection.Text {
				v.setText(v.text, false)
			}
		})

		// Body content area.
		ui.Column(c.Key("ocr-body")).Grow(1).MinHeight(0).FillWidth().Padding(12, 16).Gap(10).Children(func() {
			if v.tab == 0 {
				ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					if ui.Button(c, "全选").Disabled(len(v.rows) == 0).Clicked() {
						v.selection.All(true)
						v.refreshSelection()
					}
					if ui.Button(c, "反选").Disabled(len(v.rows) == 0).Clicked() {
						v.selection.Invert()
						v.refreshSelection()
					}
					if ui.Button(c, "清空").Disabled(v.selected == 0).Clicked() {
						v.selection.All(false)
						v.refreshSelection()
					}
					ui.Box(c).Width(1).Height(18).Margin(0, 2).Background(brand.GlassDivider(c)).Shrink(0)
					charToggle := ui.Toggle(c, &v.characters, "单字").Tooltip("拆成单字，精确选择中文或符号")
					if v.characters {
						charToggle.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, t.Accent)
					}
					if charToggle.Changed() {
						v.sweep = ocrSweep{}
						v.selection.SetCharacters(v.characters)
						v.rows = v.selection.Rows()
						v.anchor = -1
						v.refreshSelection()
					}
					ui.Spacer(c).Grow(1).MinWidth(0)
					if v.status != "" {
						ui.Text(c, v.status).FontSize(11).TextColor(t.TextMuted).MaxLines(1)
					}
				})
				if len(v.rows) == 0 {
					empty := ui.Column(c).Grow(1).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(8).Radius(12)
					brand.ApplyGlassCard(c, empty, t.Surface, t.Border)
					empty.Children(func() {
						ui.Text(c, "文字会出现在这里").FontSize(15).FontWeight(500)
						ui.Text(c, "识别完成一部分，即可开始选词").FontSize(12).TextColor(t.TextMuted)
					})
				} else {
					v.sweepFrame(c)
					v.hitUsed = 0
					frame := ui.Box(c.Key("ocr-words-frame")).Grow(1).MinHeight(50).FillWidth().Padding(8, 10).Radius(12)
					brand.ApplyGlassCard(c, frame, t.Surface, t.Border)
					frame.Children(func() {
						ui.List(c.Key("ocr-words"), &v.list, len(v.rows), func(row int) {
							rangeRow := v.rows[row]
							ui.Row(c).FillWidth().Wrap().Gap(6).Padding(4, 0).FocusGroup(ui.Horizontal | ui.Vertical).Label(fmt.Sprintf("文字块第 %d 组", row+1)).Children(func() {
								for i := rangeRow[0]; i < rangeRow[1]; i++ {
									tk := &v.selection.Tokens[i]
									chip := ui.Toggle(c.Key(fmt.Sprintf("word-%d", i)), &tk.Selected, "").Label(fmt.Sprintf("文字块 %d：%s", i+1, tk.Text)).MinHeight(32).Padding(6, 10).Radius(7).MaxWidthPercent(100)
									if v.hitUsed == len(v.hits) {
										v.hits = append(v.hits, ocrWordHit{})
									}
									hit := &v.hits[v.hitUsed]
									hit.index = i
									chip.Bind(&hit.handle)
									v.hitUsed++
									if tk.Selected {
										chip.Background(t.Accent).TextColor(t.AccentText).Border(1, t.Accent)
									} else if chip.Hovered() {
										chip.Background(t.SurfaceHover).Border(1, brand.GlassWellBorder(c))
									} else {
										chipBg := t.Background
										if brand.Glass() {
											chipBg = brand.GlassWell(c)
										}
										chip.Background(chipBg).Border(1, brand.GlassWellBorder(c))
									}
									chip.Children(func() { ui.Text(c, tk.Text).MaxLines(3) })
									if chip.Changed() {
										if chip.ClickModifiers()&ui.Shift != 0 && v.anchor >= 0 {
											v.selection.Range(v.anchor, i, tk.Selected)
										}
										v.anchor = i
										v.refreshSelection()
									}
								}
							})
						}).TrackScroll(&v.wordScroll).Fill().HandleInput(func(ev ui.InputEvent) bool { return v.sweepInput(c, ev) })
					})
				}
				previewCard := ui.Column(c).FillWidth().Padding(8, 12).Gap(3).Radius(10)
				brand.ApplyGlassCard(c, previewCard, t.Surface, t.Border)
				previewCard.Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("已选 %d 块", v.selected)).FontSize(12).FontWeight(600)
						ui.Text(c, "拖动扫选 / Shift 连选").FontSize(11).TextColor(t.TextMuted).MaxLines(1)
					})
					preview := v.preview
					if preview == "" {
						preview = "选中的文字会按原文顺序组合"
					}
					ui.Text(c, preview).MaxLines(2).FontSize(13)
				})
			} else if v.tab == ocrTabText {
				ui.TextArea(c.Key("ocr-text"), &v.text).Label("识别文字，可编辑后复制").Disabled(v.running).Grow(1).MinHeight(50).FillWidth()
			} else if v.tab == ocrTabTranslate {
				v.translationView(c)
			} else {
				v.tableView(c)
			}
		})

		// Clean sticky footer bar.
		footer := ui.Row(c.Key("ocr-footer")).FillWidth().Wrap().Padding(10, 16).Gap(8).Justify(ui.End)
		brand.ApplyGlassBar(c, footer, true, t.Background, t.Border)
		footer.Children(func() {
			if v.tab == ocrTabTranslate {
				if ui.Button(c, "复制原文").Disabled(strings.TrimSpace(v.text) == "").Clicked() {
					v.copy(c, v.text)
				}
				if ui.PrimaryButton(c, "复制译文").Disabled(v.tr.text == "").Clicked() {
					v.copy(c, v.tr.text)
				}
				return
			}
			if v.tab == ocrTabTable {
				empty := v.table.IsEmpty()
				if ui.Button(c.Key("table-copy-md"), "复制 Markdown").Disabled(empty).Clicked() {
					v.copy(c, v.table.Markdown(v.tableHeader))
				}
				if ui.Button(c.Key("table-copy-tsv"), "复制表格").Disabled(empty).
					Tooltip("复制为制表符表格，可直接粘贴到 Excel / WPS / 飞书表格").Clicked() {
					if err := v.copyText(v.table.TSV()); err != nil {
						c.Toast("复制失败：" + err.Error())
					} else {
						c.Toast("已复制表格，可直接粘贴到 Excel")
					}
				}
				ui.Spacer(c).Grow(1).MinWidth(0)
				if ui.Button(c.Key("table-export-csv"), "导出 CSV").Disabled(empty || v.tableExporting).Clicked() {
					v.exportTable(c, "csv")
				}
				if ui.PrimaryButton(c.Key("table-export-xlsx"), "导出 Excel").Disabled(empty || v.tableExporting).Clicked() {
					v.exportTable(c, "xlsx")
				}
				return
			}
			if ui.Button(c, "复制全文").Disabled(strings.TrimSpace(v.text) == "").Clicked() {
				v.copy(c, v.text)
			}
			if v.tab == ocrTabWords && ui.PrimaryButton(c, "复制选中").Disabled(v.selected == 0).Clicked() {
				v.copy(c, v.preview)
			}
		})
	})
}

var targetLabels = []string{"自动", "译成中文", "译成英文"}
var targetValues = []string{translate.Auto, translate.Chinese, translate.English}

// translationView shows the recognized text beside its translation, or
// what is needed before translating.
func (v *ocrWindow) translationView(c *ui.Context) {
	t := c.Theme()
	if v.provider == "" {
		ui.Column(c).Grow(1).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "还没有设置翻译服务").FontSize(16)
			ui.Text(c, "可下载离线模型在本机翻译，无需密钥；也可设置 DeepL、百度、腾讯或兼容 OpenAI 的服务，只发送文字。").FontSize(12).TextColor(t.TextMuted).MaxLines(4)
			if ui.PrimaryButton(c, "设置翻译服务").Clicked() && v.openSettings != nil {
				v.openSettings()
			}
		})
		return
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		choice := targetLabels[0]
		for i, value := range targetValues {
			if value == v.target {
				choice = targetLabels[i]
			}
		}
		if ui.Select(c.Key("translate-target"), &choice, targetLabels).Label("翻译方向").Width(120).Changed() {
			for i, label := range targetLabels {
				if label == choice {
					v.target = targetValues[i]
				}
			}
			v.startTranslate()
		}
		status := "由 " + v.provider + " 翻译"
		switch {
		case v.running:
			status = "等待识别完成…"
		case v.tr.running:
			status = "正在翻译…"
		case v.tr.err != "":
			status = v.tr.hint
		case v.tr.canceled:
			status = "已取消翻译"
		case v.tr.source != "" && v.tr.source != v.text:
			status = "原文已修改，可重新翻译"
		}
		color := t.TextMuted
		if v.tr.err != "" && !v.tr.running {
			color = t.Danger
		}
		ui.Text(c, status).FontSize(12).TextColor(color).MaxLines(2).Grow(1).MinWidth(0).Selectable()
		if v.tr.running {
			if ui.Button(c.Key("translate-cancel"), "取消翻译").Clicked() {
				v.cancelTranslation()
			}
		} else if ui.Button(c.Key("translate-again"), "重新翻译").Disabled(v.running || strings.TrimSpace(v.text) == "").Clicked() {
			v.startTranslate()
		}
	})
	if v.tr.err != "" && !v.tr.running {
		ui.Row(c).Wrap().Gap(8).Children(func() {
			if ui.Button(c.Key("translate-recover"), v.tr.action).Clicked() && v.openSettings != nil {
				v.openSettings()
			}
			label := "查看错误详情"
			if v.tr.details {
				label = "收起错误详情"
			}
			if ui.Button(c.Key("translate-details"), label).Clicked() {
				v.tr.details = !v.tr.details
			}
			if v.tr.details && ui.Button(c.Key("translate-copy-error"), "复制错误详情").Clicked() {
				v.copy(c, v.tr.err)
			}
		})
		if v.tr.details {
			ui.Text(c, v.tr.err).FontSize(12).MaxLines(4).Tooltip(v.tr.err).Selectable()
		}
	}
	w, height := c.Size()
	compactPanes := w < 560 && height < 460
	pane := func(key, caption, text, empty string) {
		box := ui.Column(c.Key(key)).MinWidth(0).Padding(10).Gap(6).Radius(10)
		brand.ApplyGlassCard(c, box, t.Surface, t.Border)
		if compactPanes {
			box.Height(130).Shrink(0).FillWidth()
		} else {
			box.Grow(1).Basis(0).MinHeight(60).FillHeight()
		}
		box.Children(func() {
			previousSource := key == "translate-result" && v.tr.text != "" && v.tr.resultSource != v.text
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				heading := ui.Text(c, caption).FontSize(11).FontWeight(600).TextColor(t.TextMuted).Grow(1).MinWidth(0).MaxLines(2)
				if key == "translate-result" {
					heading.Tooltip(v.tr.resultSource)
				}
				if previousSource {
					label := "查看对应原文"
					if v.tr.showSource {
						label = "收起对应原文"
					}
					if ui.Button(c.Key("translate-result-source"), label).Height(24).FontSize(12).Padding(0, 6).Shrink(0).Clicked() {
						v.tr.showSource = !v.tr.showSource
					}
				}
			})
			ui.Scroll(c.Key(key + "-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				if previousSource && v.tr.showSource {
					ui.Text(c, v.tr.resultSource).FontSize(12).Selectable().FillWidth()
					ui.Box(c).Height(1).Margin(6, 0).FillWidth().Background(t.Border)
				}
				if text == "" {
					ui.Text(c, empty).FontSize(13).TextColor(t.TextMuted)
				} else {
					ui.Text(c, text).FontSize(14).LineHeight(1.6).Selectable().FillWidth()
				}
			})
		})
	}
	var body ui.Element
	if compactPanes {
		body = ui.Scroll(c.Key("translation")).Grow(1).MinHeight(0).FillWidth().Gap(10)
	} else if w < 560 {
		body = ui.Column(c.Key("translation")).Grow(1).MinHeight(0).FillWidth().Gap(10).AlignItems(ui.Stretch)
	} else {
		body = ui.Row(c.Key("translation")).Grow(1).MinHeight(0).FillWidth().Gap(10).AlignItems(ui.Stretch)
	}
	body.Children(func() {
		if !compactPanes {
			pane("translate-source", "原文", v.text, "识别出的文字会出现在这里")
		}
		caption := "译文"
		if v.tr.text != "" {
			if v.tr.running || v.tr.err != "" || v.tr.canceled || v.tr.resultSource != v.text {
				caption = "上次译文"
			}
			if v.tr.resultTarget == translate.Chinese {
				caption += " · 中文"
			} else if v.tr.resultTarget == translate.English {
				caption += " · 英文"
			}
			if v.tr.resultSource != v.text {
				caption += " · 原文已修改"
			}
		}
		pane("translate-result", caption, v.tr.text, "译文会出现在这里")
		if compactPanes {
			pane("translate-source", "原文", v.text, "识别出的文字会出现在这里")
		}
	})
}
