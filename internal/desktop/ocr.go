package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/editor"
	"github.com/wildalley/framely/internal/ocr"
	"github.com/wildalley/framely/internal/ocrtext"
	"github.com/wildalley/framely/internal/render"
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
	progress, complete := s.startOCRModeWithSource(cancel, startTab, picture.Retain())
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
	characterMode   atomic.Bool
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
	translator      func(ctx context.Context, text, target string) (translate.Result, error)
	batchTranslator func(ctx context.Context, texts []string, target string) ([]string, error)
	run, later      func(func())
	openSettings    func()
	provider        string // the service's name, empty when none is set
	offline         bool   // the service is a model on this computer
	autoTranslate   bool   // switch to the translation once text is recognized
	target          string // translate.Auto, Chinese or English
	tr              ocrTranslation
	trConfig        config.Config
	trGeneration    uint64 // identifies the request allowed to update the window

	// In-place image translation state (reuses source pixels retained until close).
	ocrLines   []ocr.Line
	srcPicture *editor.Picture
	srcPixels  *image.RGBA
	srcBitmap  *ui.Bitmap
	imgTr      ocrImageTranslation
	copyImage  func([]byte) error
	openImage  func(*image.RGBA, bool)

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
		copyImage:    func(data []byte) error { return mygo.Clipboard.WriteImage(data) },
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
	v.openImage = func(pixels *image.RGBA, pinned bool) {
		if pixels == nil {
			return
		}
		pic, err := editor.PictureFromPixels(pixels, "译图")
		if err != nil {
			s.notify("打开译图失败：" + err.Error())
			return
		}
		if pinned {
			pic = pic.WithPick(editor.Pick{Action: editor.PickPin})
		}
		s.showPicture(pic, nil, "")
	}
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

func (s *application) showOCR(result ocr.Result) { v := s.openOCR(); v.finish(result, nil) }

func (s *application) startOCR(cancel context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error)) {
	return s.startOCRMode(cancel, ocrTabWords)
}

func (s *application) startOCRTranslate(cancel context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error)) {
	return s.startOCRMode(cancel, ocrTabTranslate)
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
	return s.startOCRModeWithSource(cancel, startTab, editor.Picture{})
}

func (s *application) startOCRModeWithSource(cancel context.CancelFunc, startTab int, source editor.Picture) (func(ocr.Progress), func(ocr.Result, error)) {
	v := s.openOCR()
	if px := source.OCRPixels(); px != nil {
		pic := source
		v.srcPicture = &pic
		v.srcPixels = px
	} else {
		source.Close()
	}
	v.autoTranslate = startTab == ocrTabTranslate
	v.autoTable = startTab == ocrTabTable
	if startTab == ocrTabTable {
		v.tab = ocrTabTable
	}
	v.cancel = cancel
	v.running = true
	v.status = "等待识别…"
	dispatch := v.later
	mode := &v.characterMode
	// Merge and segment on the OCR goroutine; dispatch only prepared text to
	// the UI, so model progress cannot stall selection or window movement.
	var lines []ocr.Line
	var lastPreview time.Time
	return func(p ocr.Progress) {
			var next *ocrText
			if len(p.Lines) > 0 {
				lines = append(lines, p.Lines...)
				// Keep every line, but coalesce intermediate segmentation. Completion
				// always prepares the authoritative result, including the trailing batch.
				if time.Since(lastPreview) >= 100*time.Millisecond || (p.Total > 0 && p.Completed == p.Total) {
					next = prepareOCRMode((ocr.Result{Lines: ocr.MergeLines(lines)}).Text(), mode.Load())
					lastPreview = time.Now()
				}
			}
			dispatch(func() { v.progress(p, next) })
		}, func(r ocr.Result, err error) {
			lines = nil
			var next *ocrText
			var tbl ocr.Table
			if err == nil {
				next = prepareOCRMode(r.Text(), mode.Load())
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
	v.resetImageTranslation()
	v.ocrLines = nil
	if v.srcPicture != nil {
		v.srcPicture.Close()
		v.srcPicture = nil
	}
	v.srcPixels = nil
	v.srcBitmap = nil
	v.copyImage = nil
	v.openImage = nil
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
	v.ocrLines = slices.Clone(result.Lines)
	v.resetImageTranslation()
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

type ocrText struct{ selection *ocrtext.Selection }

func prepareOCRText(text string) *ocrText {
	return prepareOCRMode(text, false)
}
func prepareOCRMode(text string, characters bool) *ocrText {
	return &ocrText{selection: ocrtext.New(text, characters)}
}

func (v *ocrWindow) setPrepared(text *ocrText, preserve bool) {
	v.sweep = ocrSweep{}
	old := v.selection
	next := text.selection
	if next.Characters != v.characters {
		// The toggle may change while a progress update is queued.
		next = ocrtext.New(next.Text, v.characters)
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
		if v.imgTr.mode == translateModeImage && v.imgTr.pixels != nil {
			v.copyTranslatedImage(c)
		} else {
			v.copy(c, v.tr.text)
		}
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
					} else {
						brand.GlassButton(c, charToggle)
					}
					if charToggle.Changed() {
						v.sweep = ocrSweep{}
						v.characterMode.Store(v.characters)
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
				if v.imgTr.mode == translateModeImage {
					hasImg := v.imgTr.pixels != nil && !v.imgTr.running
					compare := v.imgTr.showOriginal
					cmpBtn := ui.Toggle(c.Key("imgtr-compare"), &compare, "对比原图").Disabled(!hasImg)
					if compare {
						cmpBtn.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, t.Accent)
					} else {
						brand.GlassButton(c, cmpBtn)
					}
					if cmpBtn.Changed() {
						v.imgTr.showOriginal = compare
					}
					ui.Spacer(c).Grow(1).MinWidth(0)
					if ui.Button(c.Key("imgtr-save"), "保存译图").Disabled(!hasImg || v.imgTr.exporting).Clicked() {
						v.saveTranslatedImage(c)
					}
					if ui.Button(c.Key("imgtr-pin"), "钉住译图").Disabled(!hasImg || v.openImage == nil).Clicked() {
						v.openImage(render.ToRGBA(v.imgTr.pixels), true)
					}
					if ui.PrimaryButton(c.Key("imgtr-copy"), "复制译图").Disabled(!hasImg || v.imgTr.exporting).Clicked() {
						v.copyTranslatedImage(c)
					}
					return
				}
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
