package render

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/ocr"
)

// TextBlock is a spatial paragraph of OCR lines translated and rendered
// together on top of the source image.
type TextBlock struct {
	Rect       image.Rectangle
	Source     string
	Translated string
	Lines      []ocr.Line
	Angle      float64
	Centered   bool
	AvgLineH   float64
}

type lineGeom struct {
	line  ocr.Line
	rect  image.Rectangle
	angle float64
}

func ocrLineGeom(l ocr.Line, bounds image.Rectangle) (lineGeom, bool) {
	if strings.TrimSpace(l.Text) == "" {
		return lineGeom{}, false
	}
	minX, minY := l.Box[0].X, l.Box[0].Y
	maxX, maxY := minX, minY
	for _, p := range l.Box[1:] {
		minX = math.Min(minX, p.X)
		minY = math.Min(minY, p.Y)
		maxX = math.Max(maxX, p.X)
		maxY = math.Max(maxY, p.Y)
	}
	r := image.Rect(
		int(math.Floor(minX)),
		int(math.Floor(minY)),
		int(math.Ceil(maxX)),
		int(math.Ceil(maxY)),
	).Intersect(bounds)
	if r.Dx() < 2 || r.Dy() < 2 {
		return lineGeom{}, false
	}
	dx := l.Box[1].X - l.Box[0].X
	dy := l.Box[1].Y - l.Box[0].Y
	angle := 0.0
	if math.Hypot(dx, dy) >= 8 {
		a := math.Atan2(dy, dx)
		if math.Abs(a) >= 2.0*math.Pi/180.0 && math.Abs(a) <= 25.0*math.Pi/180.0 {
			angle = a
		}
	}
	return lineGeom{line: l, rect: r, angle: angle}, true
}

// GroupTextBlocks clusters spatially adjacent OCR lines into coherent
// paragraph blocks so multi-line sentences (e.g. speech bubbles, UI paragraphs)
// translate naturally instead of line-by-line fragments.
func GroupTextBlocks(lines []ocr.Line, bounds image.Rectangle) []TextBlock {
	geoms := make([]lineGeom, 0, len(lines))
	for _, l := range lines {
		if g, ok := ocrLineGeom(l, bounds); ok {
			geoms = append(geoms, g)
		}
	}
	if len(geoms) == 0 {
		return nil
	}
	slices.SortStableFunc(geoms, func(a, b lineGeom) int {
		if a.rect.Min.Y != b.rect.Min.Y {
			return a.rect.Min.Y - b.rect.Min.Y
		}
		return a.rect.Min.X - b.rect.Min.X
	})

	type cluster struct {
		items   []lineGeom
		rect    image.Rectangle
		last    image.Rectangle
		sumH    float64
		sumAng  float64
		angCnt  int
	}
	var clusters []*cluster
	for _, g := range geoms {
		lh := float64(g.rect.Dy())
		var best *cluster
		bestScore := math.Inf(1)
		for _, cl := range clusters {
			avgH := cl.sumH / float64(len(cl.items))
			maxH := math.Max(lh, avgH)
			minH := math.Min(lh, avgH)
			if minH/maxH < 0.56 {
				continue
			}
			// Never merge side-by-side columns on the same horizontal band.
			vOverlap := float64(min(cl.last.Max.Y, g.rect.Max.Y) - max(cl.last.Min.Y, g.rect.Min.Y))
			hGap := float64(max(0, max(g.rect.Min.X-cl.rect.Max.X, cl.rect.Min.X-g.rect.Max.X)))
			if vOverlap > 0.55*minH && hGap > 0.9*maxH {
				continue
			}
			vGap := float64(g.rect.Min.Y - cl.last.Max.Y)
			if vGap < -0.35*maxH || vGap > math.Max(10, 0.90*maxH) {
				continue
			}
			hOverlap := float64(min(cl.rect.Max.X, g.rect.Max.X) - max(cl.rect.Min.X, g.rect.Min.X))
			if hOverlap <= 0 && hGap > 1.0*maxH {
				continue
			}
			// Prefer blocks whose horizontal span aligns closely with this line.
			leftDiff := math.Abs(float64(g.rect.Min.X - cl.rect.Min.X))
			centerCl := float64(cl.rect.Min.X+cl.rect.Max.X) / 2
			centerG := float64(g.rect.Min.X+g.rect.Max.X) / 2
			centerDiff := math.Abs(centerG - centerCl)
			alignDiff := math.Min(leftDiff, centerDiff)
			if hOverlap <= 0 && alignDiff > 1.8*maxH {
				continue
			}
			score := math.Max(0, vGap) + alignDiff*0.25
			if score < bestScore {
				bestScore = score
				best = cl
			}
		}
		if best == nil {
			cl := &cluster{
				items: []lineGeom{g},
				rect:  g.rect,
				last:  g.rect,
				sumH:  lh,
			}
			if g.angle != 0 {
				cl.sumAng, cl.angCnt = g.angle, 1
			}
			clusters = append(clusters, cl)
		} else {
			best.items = append(best.items, g)
			best.rect = best.rect.Union(g.rect)
			best.last = g.rect
			best.sumH += lh
			if g.angle != 0 {
				best.sumAng += g.angle
				best.angCnt++
			}
		}
	}

	blocks := make([]TextBlock, 0, len(clusters))
	for _, cl := range clusters {
		avgH := cl.sumH / float64(len(cl.items))
		ocrLines := make([]ocr.Line, len(cl.items))
		var sb strings.Builder
		for i, item := range cl.items {
			ocrLines[i] = item.line
			txt := strings.TrimSpace(item.line.Text)
			if i > 0 && needsJoinSpace(sb.String(), txt) {
				sb.WriteByte(' ')
			}
			sb.WriteString(txt)
		}
		centered := false
		if len(cl.items) >= 2 {
			minL, maxL := cl.items[0].rect.Min.X, cl.items[0].rect.Min.X
			minC, maxC := float64(cl.items[0].rect.Min.X+cl.items[0].rect.Max.X)/2, float64(cl.items[0].rect.Min.X+cl.items[0].rect.Max.X)/2
			for _, it := range cl.items[1:] {
				minL = min(minL, it.rect.Min.X)
				maxL = max(maxL, it.rect.Min.X)
				c := float64(it.rect.Min.X+it.rect.Max.X) / 2
				minC = math.Min(minC, c)
				maxC = math.Max(maxC, c)
			}
			leftSpread := float64(maxL - minL)
			centerSpread := maxC - minC
			if centerSpread < leftSpread*0.75 && centerSpread <= avgH*1.2 {
				centered = true
			}
		}
		angle := 0.0
		if cl.angCnt > 0 {
			angle = cl.sumAng / float64(cl.angCnt)
		}
		blocks = append(blocks, TextBlock{
			Rect:     cl.rect,
			Source:   sb.String(),
			Lines:    ocrLines,
			Angle:    angle,
			Centered: centered,
			AvgLineH: avgH,
		})
	}
	return blocks
}

func needsJoinSpace(prev, next string) bool {
	if prev == "" || next == "" {
		return false
	}
	rPrev, _ := utf8.DecodeLastRuneInString(prev)
	rNext, _ := utf8.DecodeRuneInString(next)
	if unicode.IsSpace(rPrev) || unicode.IsSpace(rNext) {
		return false
	}
	if rPrev < 128 && rNext < 128 {
		return true
	}
	return false
}

// RenderTranslatedImage erases each translated block's original text using
// feathered border-sampled background reconstruction and renders the
// translated text in place with auto-matched foreground color and font size.
func RenderTranslatedImage(src *image.RGBA, blocks []TextBlock) (*image.RGBA, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("原图为空，无法生成译图")
	}
	b := src.Bounds()
	erased := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(erased, erased.Bounds(), src, b.Min, draw.Src)

	type preparedBlock struct {
		block TextBlock
		rect  image.Rectangle
		fg    color.RGBA
	}
	var ready []preparedBlock
	for _, blk := range blocks {
		if strings.TrimSpace(blk.Translated) == "" {
			continue
		}
		localRect := blk.Rect.Sub(b.Min).Intersect(erased.Bounds())
		if localRect.Dx() < 4 || localRect.Dy() < 4 {
			continue
		}
		bg, fg := sampleBlockColors(erased, localRect)
		eraseTextBlock(erased, localRect, bg)
		ready = append(ready, preparedBlock{block: blk, rect: localRect, fg: fg})
	}
	if len(ready) == 0 {
		return erased, nil
	}

	baseBitmap := ui.NewBitmap(erased)
	w, h := erased.Bounds().Dx(), erased.Bounds().Dy()
	out := ui.Render(func(c *ui.Context) {
		c.Root().Background(ui.Transparent)
		ui.Box(c).Size(float32(w), float32(h)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Image(baseBitmap, r, ui.FillBox)
			for _, item := range ready {
				drawTranslatedBlock(p, r, item.block, item.rect, item.fg)
			}
		})
	}, w, h, 1)
	if out == nil || out.Bounds().Dx() != w || out.Bounds().Dy() != h {
		return nil, errors.New("无法渲染翻译后的图片")
	}
	return out, nil
}

func sampleBlockColors(img *image.RGBA, rect image.Rectangle) (bg, fg color.RGBA) {
	bounds := img.Bounds()
	var bgR, bgG, bgB []uint8
	addBG := func(x, y int) {
		if x < bounds.Min.X || x >= bounds.Max.X || y < bounds.Min.Y || y >= bounds.Max.Y {
			return
		}
		c := img.RGBAAt(x, y)
		bgR = append(bgR, c.R)
		bgG = append(bgG, c.G)
		bgB = append(bgB, c.B)
	}
	stepX := max(1, rect.Dx()/48)
	stepY := max(1, rect.Dy()/48)
	for _, pad := range []int{2, 4} {
		for x := rect.Min.X - pad; x <= rect.Max.X+pad; x += stepX {
			addBG(x, rect.Min.Y-pad)
			addBG(x, rect.Max.Y+pad)
		}
		for y := rect.Min.Y; y <= rect.Max.Y; y += stepY {
			addBG(rect.Min.X-pad, y)
			addBG(rect.Max.X+pad, y)
		}
	}
	if len(bgR) == 0 {
		bg = img.RGBAAt(rect.Min.X, rect.Min.Y)
	} else {
		bg = color.RGBA{R: medianByte(bgR), G: medianByte(bgG), B: medianByte(bgB), A: 255}
	}

	type pxDist struct {
		c    color.RGBA
		dist int
	}
	var interior []pxDist
	inStepX := max(1, rect.Dx()/36)
	inStepY := max(1, rect.Dy()/36)
	for y := rect.Min.Y; y < rect.Max.Y; y += inStepY {
		for x := rect.Min.X; x < rect.Max.X; x += inStepX {
			c := img.RGBAAt(x, y)
			dr := int(c.R) - int(bg.R)
			dg := int(c.G) - int(bg.G)
			db := int(c.B) - int(bg.B)
			interior = append(interior, pxDist{c: c, dist: dr*dr + dg*dg + db*db})
		}
	}
	if len(interior) > 0 {
		slices.SortFunc(interior, func(a, b pxDist) int { return b.dist - a.dist })
		topN := max(1, len(interior)/6)
		fgR := make([]uint8, topN)
		fgG := make([]uint8, topN)
		fgB := make([]uint8, topN)
		for i := range topN {
			fgR[i], fgG[i], fgB[i] = interior[i].c.R, interior[i].c.G, interior[i].c.B
		}
		fg = color.RGBA{R: medianByte(fgR), G: medianByte(fgG), B: medianByte(fgB), A: 255}
	}
	if contrastRatio(bg, fg) < 3.0 {
		if relLuminance(bg) < 0.45 {
			fg = color.RGBA{R: 255, G: 255, B: 255, A: 255}
		} else {
			fg = color.RGBA{R: 0x17, G: 0x17, B: 0x17, A: 255}
		}
	}
	return bg, fg
}

func eraseTextBlock(img *image.RGBA, rect image.Rectangle, bg color.RGBA) {
	bounds := img.Bounds()
	pad := 2
	er := image.Rect(rect.Min.X-pad, rect.Min.Y-pad, rect.Max.X+pad, rect.Max.Y+pad).Intersect(bounds)
	if er.Empty() {
		return
	}
	w, h := er.Dx(), er.Dy()
	// Snapshot boundary colors so writing into img does not feed back into sampling.
	topRow := make([]color.RGBA, w)
	botRow := make([]color.RGBA, w)
	leftCol := make([]color.RGBA, h)
	rightCol := make([]color.RGBA, h)
	topY := max(bounds.Min.Y, er.Min.Y-1)
	botY := min(bounds.Max.Y-1, er.Max.Y)
	leftX := max(bounds.Min.X, er.Min.X-1)
	rightX := min(bounds.Max.X-1, er.Max.X)
	clampEdge := func(c color.RGBA) color.RGBA {
		// Reject outlier edge pixels (e.g. adjacent borders or speech-bubble strokes).
		dr := int(c.R) - int(bg.R)
		dg := int(c.G) - int(bg.G)
		db := int(c.B) - int(bg.B)
		if dr*dr+dg*dg+db*db > 75*75 {
			return bg
		}
		return c
	}
	for i := range w {
		topRow[i] = clampEdge(img.RGBAAt(er.Min.X+i, topY))
		botRow[i] = clampEdge(img.RGBAAt(er.Min.X+i, botY))
	}
	for j := range h {
		leftCol[j] = clampEdge(img.RGBAAt(leftX, er.Min.Y+j))
		rightCol[j] = clampEdge(img.RGBAAt(rightX, er.Min.Y+j))
	}

	const feather = 2.0
	for y := er.Min.Y; y < er.Max.Y; y++ {
		j := y - er.Min.Y
		v := (float64(j) + 0.5) / float64(h)
		lC, rC := leftCol[j], rightCol[j]
		row := img.Pix[y*img.Stride:]
		for x := er.Min.X; x < er.Max.X; x++ {
			i := x - er.Min.X
			u := (float64(i) + 0.5) / float64(w)
			tC, bC := topRow[i], botRow[i]

			// Bilinear edge blend + 35% anchor toward robust ring median bg.
			hR := float64(lC.R)*(1-u) + float64(rC.R)*u
			hG := float64(lC.G)*(1-u) + float64(rC.G)*u
			hB := float64(lC.B)*(1-u) + float64(rC.B)*u
			vR := float64(tC.R)*(1-v) + float64(bC.R)*v
			vG := float64(tC.G)*(1-v) + float64(bC.G)*v
			vB := float64(tC.B)*(1-v) + float64(bC.B)*v
			estR := 0.325*hR + 0.325*vR + 0.35*float64(bg.R)
			estG := 0.325*hG + 0.325*vG + 0.35*float64(bg.G)
			estB := 0.325*hB + 0.325*vB + 0.35*float64(bg.B)

			edgeDist := math.Min(
				math.Min(float64(i+1), float64(w-i)),
				math.Min(float64(j+1), float64(h-j)),
			)
			alpha := math.Min(1.0, edgeDist/feather)
			off := x * 4
			row[off] = uint8(math.Round(float64(row[off])*(1-alpha) + estR*alpha))
			row[off+1] = uint8(math.Round(float64(row[off+1])*(1-alpha) + estG*alpha))
			row[off+2] = uint8(math.Round(float64(row[off+2])*(1-alpha) + estB*alpha))
			row[off+3] = 255
		}
	}
}

func drawTranslatedBlock(p *ui.Painter, root ui.Rect, blk TextBlock, rect image.Rectangle, fg color.RGBA) {
	boxW := float64(rect.Dx())
	boxH := float64(rect.Dy())
	if boxW < 6 || boxH < 6 {
		return
	}
	fgColor := ui.RGBA(fg.R, fg.G, fg.B, 1)
	maxSize := clamp(blk.AvgLineH*1.12, 12, 96)
	if maxSize > boxH {
		maxSize = max(9, boxH*0.92)
	}
	lo, hi := 9.0, maxSize
	bestSize := lo
	var bestLines []string
	const lineRatio = 1.22

	fit := func(sz float64) ([]string, bool) {
		lines := wrapTranslatedLines(p, blk.Translated, sz, boxW)
		totalH := float64(len(lines)) * sz * lineRatio
		return lines, totalH <= boxH*1.08
	}
	for range 10 {
		mid := (lo + hi) / 2
		lines, ok := fit(mid)
		if ok {
			bestSize = mid
			bestLines = lines
			lo = mid
		} else {
			hi = mid
		}
	}
	if len(bestLines) == 0 {
		bestLines = wrapTranslatedLines(p, blk.Translated, bestSize, boxW)
	}

	lineH := bestSize * lineRatio
	totalH := float64(len(bestLines)) * lineH
	startY := float64(root.Y) + float64(rect.Min.Y) + math.Max(0, (boxH-totalH)/2)
	cx := root.X + float32(rect.Min.X) + float32(boxW/2)
	cy := root.Y + float32(rect.Min.Y) + float32(boxH/2)

	paintLines := func() {
		for i, line := range bestLines {
			if line == "" {
				continue
			}
			span := ui.Span{Text: line, Font: TextFont, Size: float32(bestSize), Weight: 600, Color: fgColor}
			lw, _ := p.MeasureText(0, span)
			x := root.X + float32(rect.Min.X)
			if blk.Centered {
				x += max(0, (float32(boxW)-lw)/2)
			}
			y := float32(startY + float64(i)*lineH)
			p.RichText(x, y, 0, span)
		}
	}
	if blk.Angle != 0 {
		p.Transform(ui.Rotation(float32(blk.Angle)), cx, cy, paintLines)
	} else {
		paintLines()
	}
}

func wrapTranslatedLines(p *ui.Painter, text string, fontSize, maxWidth float64) []string {
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		tokens := splitWrapTokens(para)
		cur := ""
		for _, tok := range tokens {
			candidate := cur + tok
			if cur == "" {
				candidate = strings.TrimLeft(tok, " ")
			}
			w, _ := p.MeasureText(0, ui.Span{Text: candidate, Font: TextFont, Size: float32(fontSize), Weight: 600})
			if float64(w) <= maxWidth || cur == "" {
				cur = candidate
				continue
			}
			out = append(out, strings.TrimRight(cur, " "))
			cur = strings.TrimLeft(tok, " ")
		}
		if cur != "" {
			out = append(out, strings.TrimRight(cur, " "))
		}
	}
	return out
}

// splitWrapTokens breaks text into CJK characters and space-delimited Latin
// words so both Chinese and English wrap cleanly inside narrow speech bubbles.
func splitWrapTokens(s string) []string {
	var tokens []string
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			tokens = append(tokens, buf.String())
			buf.Reset()
		}
	}
	for _, r := range s {
		if r > 127 && !unicode.IsPunct(r) {
			flush()
			tokens = append(tokens, string(r))
		} else if unicode.IsSpace(r) {
			buf.WriteRune(r)
			flush()
		} else {
			buf.WriteRune(r)
		}
	}
	flush()
	return tokens
}

func medianByte(vals []uint8) uint8 {
	if len(vals) == 0 {
		return 0
	}
	slices.Sort(vals)
	return vals[len(vals)/2]
}

func relLuminance(c color.RGBA) float64 {
	lin := func(u uint8) float64 {
		v := float64(u) / 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func contrastRatio(a, b color.RGBA) float64 {
	la, lb := relLuminance(a), relLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}
