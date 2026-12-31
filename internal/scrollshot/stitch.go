// Package scrollshot stitches settled viewports without platform capture code.
package scrollshot

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
)

var (
	ErrOverlap   = errors.New("暂未对齐画面，请稍停一下；若已跳过内容，可略向上滚回以保留重叠")
	ErrAmbiguous = errors.New("画面内容重复，无法确定拼接位置；已保留此前结果")
	ErrReverse   = errors.New("检测到向上滚动，未追加重复内容")
	ErrSize      = errors.New("画面尺寸已变化，请完成当前长截图后重新开始")
	ErrLimit     = errors.New("长截图已达到长度或内存上限，请完成当前图片")
)

// A wide table may change only names/phone numbers when moving one full row;
// most dates, labels and whitespace remain identical.
const duplicateThreshold = 0.15

type Outcome struct {
	Added     int
	Duplicate bool
	Height    int
}
type undo struct {
	chunks              []*image.RGBA
	previous, footer    *image.RGBA
	top, bottom, height int
	left, right         int
	prevLeft, prevRight int
	sidebarFill         [2]color.RGBA
	sidebarFrame        *image.RGBA
}
type Stitcher struct {
	previousFeatures           features
	revision                   uint64
	chunks                     []*image.RGBA
	previous, footer           *image.RGBA
	top, bottom, height, width int
	last                       *undo
	MaxPixels                  int64
	MaxHeight                  int
	scrollbar                  image.Rectangle
	sidebarFrame               *image.RGBA
	left, right                int
	prevLeft, prevRight        int
	sidebarFill                [2]color.RGBA
}

func New() *Stitcher              { return &Stitcher{MaxPixels: 24_000_000, MaxHeight: 30000} }
func (s *Stitcher) Height() int   { return s.height }
func (s *Stitcher) CanUndo() bool { return s.last != nil }
func (s *Stitcher) Undo() bool {
	if s.last == nil {
		return false
	}
	s.revision++
	s.previousFeatures = features{}
	u := s.last
	s.chunks, s.previous, s.footer, s.top, s.bottom, s.height = u.chunks, u.previous, u.footer, u.top, u.bottom, u.height
	s.left, s.right = u.left, u.right
	s.prevLeft, s.prevRight = u.prevLeft, u.prevRight
	s.sidebarFill = u.sidebarFill
	s.sidebarFrame = u.sidebarFrame
	s.last = nil
	return true
}
func (s *Stitcher) Release() {
	s.chunks, s.previous, s.footer, s.last = nil, nil, nil, nil
	s.revision++
	s.previousFeatures = features{}
	s.height, s.width = 0, 0
	s.scrollbar = image.Rectangle{}
	s.sidebarFrame = nil
	s.left, s.right = 0, 0
	s.prevLeft, s.prevRight = 0, 0
	s.sidebarFill = [2]color.RGBA{}
}

func (s *Stitcher) Add(frame *image.RGBA) (Outcome, error) {
	if frame == nil || frame.Bounds().Dx() < 32 || frame.Bounds().Dy() < 80 {
		return Outcome{}, ErrSize
	}
	w, h := frame.Bounds().Dx(), frame.Bounds().Dy()
	if s.previous == nil {
		if !s.fits(w, h) {
			return Outcome{}, ErrLimit
		}
		first := clone(frame, frame.Bounds())
		s.width, s.height = w, h
		s.revision++
		s.previous = first
		s.chunks = []*image.RGBA{first}
		s.scrollbar = scrollbarStrip(first)
		return Outcome{Added: h, Height: h}, nil
	}
	if w != s.width || h != s.previous.Bounds().Dy() {
		return Outcome{Height: s.height}, ErrSize
	}
	if motionDifference(s.previous, frame) < duplicateThreshold {
		return Outcome{Duplicate: true, Height: s.height}, nil
	}
	if s.previousFeatures.n == 0 {
		s.previousFeatures = sample(s.previous)
	}
	a, b := s.previousFeatures, sample(frame)
	columns := movingColumns(a, b)
	if len(columns) < 4 {
		return Outcome{Duplicate: true, Height: s.height}, nil
	}
	stepTop, stepBottom := stationaryEdges(a, b, columns)
	top, bottom := max(s.top, stepTop), max(s.bottom, stepBottom)
	if len(s.chunks) == 1 && s.last == nil {
		top, bottom = stepTop, stepBottom
	}
	forward := match(a, b, columns, top, bottom)
	if !forward.valid && (top > s.top || bottom > s.bottom) {
		top, bottom = s.top, s.bottom
		forward = match(a, b, columns, top, bottom)
	}
	reverse := match(b, a, columns, top, bottom)
	if reverse.valid && !reverse.ambiguous && (!forward.valid || reverse.score+1 < forward.score) {
		return Outcome{Height: s.height}, ErrReverse
	}
	if !forward.valid {
		return Outcome{Height: s.height}, ErrOverlap
	}
	if forward.ambiguous {
		return Outcome{Height: s.height}, ErrAmbiguous
	}
	delta := forward.shift
	left, right := stationarySides(s.previous, frame, top, bottom, delta, s.scrollbar)
	if !s.fits(w, s.height+delta) {
		return Outcome{Height: s.height}, ErrLimit
	}
	// Only the first viewport doubles as an immutable tile. Later previous
	// frames belong solely to the expiring undo record and can be overwritten.
	var reuse *image.RGBA
	if old := s.last; old != nil && old.height > h {
		reuse = old.previous
	}
	s.last = &undo{chunks: append([]*image.RGBA(nil), s.chunks...), previous: s.previous, footer: s.footer, top: s.top, bottom: s.bottom, height: s.height, left: s.left, right: s.right, prevLeft: s.prevLeft, prevRight: s.prevRight, sidebarFill: s.sidebarFill, sidebarFrame: s.sidebarFrame}
	// Replace the overlapping tail at a seam inside the moving content.
	// Keeping only a newly revealed bottom strip duplicates sticky footers
	// and can cut through rows when blank row padding is mistaken for a bar.
	loSeam := max(top, h/10)
	hiSeam := h - max(bottom, h/12) - delta
	seam := (loSeam + hiSeam) / 2
	if hiSeam >= top {
		seam = max(top, min(hiSeam, seam))
	}
	cut := s.height - h + seam + delta
	// Retain only the stationary strips from the first viewport, not the entire
	// first screenshot. Shrink top-viewport sidebar bounds only while the new
	// chunk still overlaps the first viewport (cut < h); wide content far below
	// (such as full-width suggested topics at the bottom of a forum thread) must
	// never unmask repeated sidebars on earlier chunks.
	topLeft, topRight := left, right
	if s.height == h {
		s.sidebarFrame = sidebarPixels(s.previous, left, right)
	} else if cut < h {
		topLeft, topRight = min(left, s.left), min(right, s.right)
	} else {
		topLeft, topRight = s.left, s.right
	}
	s.chunks = s.prefix(cut)
	if len(s.last.chunks) == 1 && s.last.height == h {
		s.top, s.bottom = top, bottom
	}
	if topLeft != s.left || topRight != s.right {
		s.sidebarFill = [2]color.RGBA{
			sidebarBackground(s.sidebarFrame, 0, topLeft),
			sidebarRightBackground(s.sidebarFrame, topRight),
		}
	}
	s.left, s.right = topLeft, topRight
	prevLeft, prevRight := s.prevLeft, s.prevRight
	s.prevLeft, s.prevRight = left, right
	s.previousFeatures = b
	s.revision++
	if reuse == nil {
		reuse = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	draw.Draw(reuse, reuse.Bounds(), frame, frame.Rect.Min, draw.Src)
	s.previous = reuse
	chunk := clone(s.previous, image.Rect(0, seam, w, h))
	// Erase stationary sidebars directly on each appended chunk. Use either the
	// first-viewport sidebar or a late-appearing narrow sidebar (<= w/3) confirmed
	// across two consecutive steps so a single periodic table shift can never
	// misclassify scrolling content while a rail that appears below a wide header
	// is kept once and never repeated.
	confirmedLeft := s.left
	if confirmedLeft == 0 && prevLeft > 0 && prevLeft <= w/3 && left <= w/3 {
		confirmedLeft = prevLeft
	}
	confirmedRight := s.right
	if confirmedRight == 0 && prevRight > 0 && prevRight <= w/3 && right <= w/3 {
		confirmedRight = prevRight
	}
	eraseLeft, eraseRight := min(left, confirmedLeft), min(right, confirmedRight)
	if eraseLeft > 0 {
		fill := s.sidebarFill[0]
		if s.left == 0 {
			fill = sidebarBackground(s.previous, 0, eraseLeft)
		}
		draw.Draw(chunk, image.Rect(0, 0, eraseLeft, chunk.Rect.Dy()), image.NewUniform(fill), image.Point{}, draw.Src)
	}
	if eraseRight > 0 {
		fill := s.sidebarFill[1]
		if s.right == 0 {
			fill = sidebarBackground(s.previous, w-eraseRight, w)
		}
		draw.Draw(chunk, image.Rect(w-eraseRight, 0, w, chunk.Rect.Dy()), image.NewUniform(fill), image.Point{}, draw.Src)
	}
	s.chunks = append(s.chunks, chunk)
	s.footer = nil
	s.height += delta
	return Outcome{Added: delta, Height: s.height}, nil
}

func (s *Stitcher) prefix(height int) []*image.RGBA {
	chunks := make([]*image.RGBA, 0, len(s.chunks)+1)
	for _, c := range s.chunks {
		if height <= 0 {
			break
		}
		if height >= c.Rect.Dy() {
			chunks = append(chunks, c)
			height -= c.Rect.Dy()
		} else {
			// Detach the small retained strip from the previous full viewport.
			chunks = append(chunks, clone(c, image.Rect(c.Rect.Min.X, c.Rect.Min.Y, c.Rect.Max.X, c.Rect.Min.Y+height)))
			break
		}
	}
	return chunks
}

func (s *Stitcher) fits(w, h int) bool {
	return w > 0 && h > 0 && h <= s.MaxHeight && int64(w)*int64(h) <= s.MaxPixels
}
func clone(src *image.RGBA, r image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), src, r.Min, draw.Src)
	return out
}

// Image is an immutable tile view, so previewing does not allocate a full long
// image on each accepted viewport. Only finishing allocates the final pixels.
func (s *Stitcher) Image() image.Image { return s.tiles() }

func (s *Stitcher) tiles() tiled {
	chunks := append([]*image.RGBA(nil), s.chunks...)
	if s.footer != nil {
		chunks = append(chunks, s.footer)
	}
	ends := make([]int, len(chunks))
	y := 0
	for i, c := range chunks {
		y += c.Bounds().Dy()
		ends[i] = y
	}
	return tiled{chunks: chunks, ends: ends, bounds: image.Rect(0, 0, s.width, s.height), scrollbar: s.scrollbar, sidebarFrame: s.sidebarFrame, left: s.left, right: s.right, sidebarFill: s.sidebarFill}
}
func (s *Stitcher) Flatten() *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	y := 0
	for _, c := range s.chunks {
		r := image.Rect(0, y, s.width, y+c.Rect.Dy())
		draw.Draw(out, r, c, c.Rect.Min, draw.Src)
		y += c.Rect.Dy()
	}
	if s.footer != nil {
		draw.Draw(out, image.Rect(0, y, s.width, s.height), s.footer, s.footer.Rect.Min, draw.Src)
	}
	// Preserve each stationary sidebar once at its original first-viewport size.
	// Later chunks already erased their own stationary strips while preserving
	// any genuinely full-width scrolling sections below the first viewport.
	if f := s.sidebarFrame; f != nil {
		for i, r := range []image.Rectangle{
			image.Rect(0, 0, s.left, min(s.height, f.Rect.Dy())),
			image.Rect(s.width-s.right, 0, s.width, min(s.height, f.Rect.Dy())),
		} {
			if r.Empty() {
				continue
			}
			sourceX := 0
			if i == 1 {
				sourceX = f.Rect.Dx() - s.right
			}
			draw.Draw(out, r, f, image.Pt(f.Rect.Min.X+sourceX, f.Rect.Min.Y), draw.Src)
		}
	}
	if !s.scrollbar.Empty() {
		for y := range s.height {
			background := out.RGBAAt(max(0, s.scrollbar.Min.X-2), y)
			for x := s.scrollbar.Min.X; x < s.scrollbar.Max.X; x++ {
				out.SetRGBA(x, y, background)
			}
		}
	}
	return out
}

type tiled struct {
	chunks       []*image.RGBA
	ends         []int
	bounds       image.Rectangle
	scrollbar    image.Rectangle
	sidebarFrame *image.RGBA
	left, right  int
	sidebarFill  [2]color.RGBA
}

func (t tiled) ColorModel() color.Model { return color.RGBAModel }
func (t tiled) Bounds() image.Rectangle { return t.bounds }
func (t tiled) At(x, y int) color.Color { return t.rgbaAt(x, y) }

// x/image/draw uses RGBA64Image to sample without boxing millions of colors
// into interfaces while scaling a long screenshot preview.
func (t tiled) RGBA64At(x, y int) color.RGBA64 {
	c := t.rgbaAt(x, y)
	return color.RGBA64{uint16(c.R) * 0x101, uint16(c.G) * 0x101, uint16(c.B) * 0x101, uint16(c.A) * 0x101}
}

func (t tiled) rgbaAt(x, y int) color.RGBA {
	if !image.Pt(x, y).In(t.bounds) {
		return color.RGBA{}
	}
	if !t.scrollbar.Empty() && x >= t.scrollbar.Min.X && x < t.scrollbar.Max.X {
		x = max(0, t.scrollbar.Min.X-2)
	}
	if f := t.sidebarFrame; f != nil && y < f.Rect.Dy() && (x < t.left || x >= t.bounds.Dx()-t.right) {
		fx := x
		if x >= t.bounds.Dx()-t.right {
			fx = f.Rect.Dx() - t.bounds.Dx() + x
		}
		return f.RGBAAt(f.Rect.Min.X+fx, f.Rect.Min.Y+y)
	}
	i := sort.SearchInts(t.ends, y+1)
	if i >= len(t.chunks) {
		return color.RGBA{}
	}
	start := 0
	if i > 0 {
		start = t.ends[i-1]
	}
	c := t.chunks[i]
	return c.RGBAAt(c.Rect.Min.X+x, c.Rect.Min.Y+y-start)
}

// scrollbarStrip recognizes only a narrow neutral thumb at the right edge,
// with a long uniform light or dark track around it. Text, colored graphics
// and full-height borders do not qualify. Filling from the neighboring gutter
// keeps width unchanged and prevents multiple thumb fragments in the finished image.
func scrollbarStrip(frame *image.RGBA) image.Rectangle {
	w, h := frame.Rect.Dx(), frame.Rect.Dy()
	if w < 80 || h < 160 {
		return image.Rectangle{}
	}
	type column struct {
		x, top, length int
		dark           bool
	}
	var columns []column
	for x := max(2, w-56); x < w; x++ {
		lightStart, lightRun, lightBestTop, lightBest, lightTrack := 0, 0, 0, 0, 0
		darkStart, darkRun, darkBestTop, darkBest, darkTrack := 0, 0, 0, 0, 0
		for y := range h {
			c := frame.RGBAAt(frame.Rect.Min.X+x, frame.Rect.Min.Y+y)
			neutral := abs(int(c.R)-int(c.G)) <= 14 && abs(int(c.R)-int(c.B)) <= 14 && abs(int(c.G)-int(c.B)) <= 14
			if neutral && c.R >= 232 {
				lightTrack++
			}
			if neutral && c.R <= 48 {
				darkTrack++
			}
			if neutral && c.R >= 70 && c.R <= 210 {
				if lightRun == 0 {
					lightStart = y
				}
				lightRun++
				if lightRun > lightBest {
					lightBestTop, lightBest = lightStart, lightRun
				}
			} else {
				lightRun = 0
			}
			if neutral && c.R >= 60 && c.R <= 175 {
				if darkRun == 0 {
					darkStart = y
				}
				darkRun++
				if darkRun > darkBest {
					darkBestTop, darkBest = darkStart, darkRun
				}
			} else {
				darkRun = 0
			}
		}
		minThumb, maxThumb := max(32, h/20), h*3/4
		if lightTrack >= h/4 && lightBest >= minThumb && lightBest < maxThumb {
			columns = append(columns, column{x: x, top: lightBestTop, length: lightBest})
		} else if darkTrack >= h/4 && darkBest >= minThumb && darkBest < maxThumb {
			columns = append(columns, column{x: x, top: darkBestTop, length: darkBest, dark: true})
		}
	}
	for i := 0; i < len(columns); {
		j := i + 1
		for j < len(columns) &&
			columns[j].dark == columns[i].dark &&
			columns[j].x == columns[j-1].x+1 &&
			abs(columns[j].top-columns[i].top) <= 3 &&
			abs(columns[j].length-columns[i].length) <= 6 {
			j++
		}
		if j-i >= 3 && j-i <= 16 {
			// Include the rounded/antialiased edge of the recognized thumb.
			return image.Rect(max(2, columns[i].x-2), 0, min(w, columns[j-1].x+3), h)
		}
		i = j
	}
	return image.Rectangle{}
}

// Difference ignores isolated cursor/animation pixels by sampling the image.
func Difference(a, b *image.RGBA) float64 {
	if a == nil || b == nil || a.Bounds().Size() != b.Bounds().Size() {
		return math.Inf(1)
	}
	var total, count int64
	for y := 0; y < a.Rect.Dy(); y += max(1, a.Rect.Dy()/120) {
		for x := 0; x < a.Rect.Dx(); x += max(1, a.Rect.Dx()/160) {
			ca, cb := a.RGBAAt(a.Rect.Min.X+x, a.Rect.Min.Y+y), b.RGBAAt(b.Rect.Min.X+x, b.Rect.Min.Y+y)
			total += int64(abs(int(gray(ca)) - int(gray(cb))))
			count++
		}
	}
	return float64(total) / float64(max(int64(1), count))
}
func gray(c color.RGBA) uint8 { return uint8((77*uint32(c.R) + 150*uint32(c.G) + 29*uint32(c.B)) >> 8) }
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

type features struct {
	rows []uint8
	ink  []bool
	n, h int
}

func sample(img *image.RGBA) features {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	left, right := max(1, w/100), w-max(10, w/40)
	n := min(192, right-left)
	f := features{rows: make([]uint8, n*h), ink: make([]bool, n*h), n: n, h: h}
	var offsets [192]int
	for i := range n {
		offsets[i] = 4 * (left + i*max(1, right-left-1)/max(1, n-1))
	}
	for y := range h {
		row := img.Pix[y*img.Stride:]
		for i, off := range offsets[:n] {
			p := row[off : off+3]
			f.rows[y*n+i] = uint8((77*uint32(p[0]) + 150*uint32(p[1]) + 29*uint32(p[2])) >> 8)
		}
	}
	for y := range h {
		a, b, c, d := max(0, y-12)*n, max(0, y-6)*n, min(h-1, y+6)*n, min(h-1, y+12)*n
		for x := range n {
			p, q, r, t := int(f.rows[a+x]), int(f.rows[b+x]), int(f.rows[c+x]), int(f.rows[d+x])
			// Average the two middle samples without sorting.
			background := (p + q + r + t - min(p, q, r, t) - max(p, q, r, t)) / 2
			f.ink[y*n+x] = abs(int(f.rows[y*n+x])-background) >= 10
		}
	}
	return f
}
func movingColumns(a, b features) []int {
	var cols []int
	for x := range a.n {
		changed := 0
		for y := 0; y < a.h; y += 2 {
			if abs(int(a.rows[y*a.n+x])-int(b.rows[y*b.n+x])) > 8 {
				changed++
			}
		}
		if changed >= max(2, a.h/60) {
			cols = append(cols, x)
		}
	}
	return cols
}
func rowError(a, b features, ay, by int, cols []int) float64 {
	sum, count := 0, 0
	for _, x := range cols {
		if !a.ink[ay*a.n+x] && !b.ink[by*b.n+x] {
			continue
		}
		sum += abs(int(a.rows[ay*a.n+x]) - int(b.rows[by*b.n+x]))
		count++
	}
	return float64(sum) / float64(max(1, count))
}
func stationaryEdges(a, b features, cols []int) (int, int) {
	if len(cols) == 0 {
		cols = make([]int, a.n)
		for i := range cols {
			cols[i] = i
		}
	}
	limit := a.h / 4
	scan := func(rowAt func(i int) int) int {
		edge := 0
		for edge < limit {
			if rowError(a, b, rowAt(edge), rowAt(edge), cols) < 1.5 {
				edge++
				continue
			}
			// Bridge a tiny 1-2px dynamic sliver (e.g. top loading bar or border
			// highlight) only when at least 8 contiguous stationary rows follow.
			bridged := false
			for skip := 1; skip <= 2 && edge+skip+8 <= limit; skip++ {
				ok := true
				for k := range 8 {
					r := rowAt(edge + skip + k)
					if rowError(a, b, r, r, cols) >= 1.5 {
						ok = false
						break
					}
				}
				if ok {
					edge += skip + 8
					bridged = true
					break
				}
			}
			if !bridged {
				break
			}
		}
		return edge
	}
	top := scan(func(i int) int { return i })
	bottom := scan(func(i int) int { return a.h - i - 1 })
	return top, bottom
}

type alignment struct {
	shift            int
	score            float64
	valid, ambiguous bool
}

func match(a, b features, cols []int, top, bottom int) alignment {
	start, end := max(top, a.h/10), a.h-max(bottom, a.h/12)
	minOverlap := max(32, a.h/6)
	var rows []int
	for y := start; y < end; y += 2 {
		lo, hi := 255, 0
		for _, x := range cols {
			v := int(b.rows[y*b.n+x])
			lo, hi = min(lo, v), max(hi, v)
		}
		if hi-lo >= 18 {
			rows = append(rows, y)
		}
	}
	if len(rows) < 6 {
		return alignment{}
	}
	// Scores are evaluated serially and only the average escapes. Reuse the
	// small scratch buffer across shifts instead of allocating for each one.
	var scratch [28]float64
	score := func(d int) float64 {
		count := sort.SearchInts(rows, end-d)
		if count < 6 {
			return math.Inf(1)
		}
		n := min(28, count)
		values := scratch[:n]
		for i := range n {
			y := rows[i*(count-1)/max(1, n-1)]
			values[i] = rowError(a, b, y+d, y, cols)
		}
		sort.Float64s(values)
		keep := max(6, n-n/6)
		sum := 0.0
		for _, v := range values[:keep] {
			sum += v
		}
		return sum / float64(keep)
	}
	maxShift := end - start - minOverlap
	if maxShift < 1 {
		return alignment{}
	}
	best := alignment{score: math.Inf(1)}
	coarse := make([]alignment, 0, maxShift)
	for d := 1; d <= maxShift; d++ {
		v := score(d)
		coarse = append(coarse, alignment{shift: d, score: v})
		if v < best.score {
			best.shift, best.score = d, v
		}
	}
	sort.Slice(coarse, func(i, j int) bool { return coarse[i].score < coarse[j].score })
	for _, candidate := range coarse[:min(5, len(coarse))] {
		for d := max(1, candidate.shift-2); d <= min(maxShift, candidate.shift+2); d++ {
			if v := score(d); v < best.score {
				best.shift, best.score = d, v
			}
		}
	}
	if best.score > 8 {
		return alignment{}
	}
	second := math.Inf(1)
	for _, candidate := range coarse {
		if abs(candidate.shift-best.shift) > 3 {
			second = math.Min(second, candidate.score)
		}
	}
	best.valid = true
	best.ambiguous = second-best.score < math.Max(0.65, best.score*0.25)
	return best
}

func channelDiff(a, b color.RGBA) int {
	return max(abs(int(a.R)-int(b.R)), abs(int(a.G)-int(b.G)), abs(int(a.B)-int(b.B)))
}

// Only contiguous non-scrolling columns at the outer edges qualify. Interior
// columns (for example repeated table values) must still follow the scroll.
// Comparing against the known vertical shift delta lets fixed navigation rails
// that contain small moving scroll indicators (such as a timeline scrubber or
// unread counter) stay recognized, while genuine scrolling text, avatars, or
// horizontal table dividers immediately stop the scan.
func stationarySides(a, b *image.RGBA, top, bottom, delta int, scrollbar image.Rectangle) (int, int) {
	w, h := a.Rect.Dx(), a.Rect.Dy()
	y0, y1 := top, h-bottom
	activeH := y1 - y0
	if activeH <= 0 {
		return 0, 0
	}
	maxChanged := max(2, activeH/4)
	stationary := func(x int) bool {
		if !scrollbar.Empty() && x >= scrollbar.Min.X && x < scrollbar.Max.X {
			return true
		}
		changed, scrolledInk := 0, 0
		for y := y0; y < y1; y++ {
			ca := a.RGBAAt(a.Rect.Min.X+x, a.Rect.Min.Y+y)
			cb := b.RGBAAt(b.Rect.Min.X+x, b.Rect.Min.Y+y)
			if channelDiff(ca, cb) <= 8 {
				continue
			}
			changed++
			if changed >= maxChanged {
				return false
			}
			if delta > 0 && y+delta < y1 {
				shifted := a.RGBAAt(a.Rect.Min.X+x, a.Rect.Min.Y+y+delta)
				shiftedNow := b.RGBAAt(b.Rect.Min.X+x, b.Rect.Min.Y+y+delta)
				// A pixel only proves upward scrolling if it matches a(x, y+delta)
				// AND the source at y+delta itself moved away (not a stationary
				// widget of the same color sitting at y+delta).
				if channelDiff(shifted, cb) <= 10 && channelDiff(shifted, shiftedNow) > 8 {
					// Require vertical contrast so returning to a uniform vertical
					// rail/track color is not mistaken for scrolling content.
					up := b.RGBAAt(b.Rect.Min.X+x, b.Rect.Min.Y+max(y0, y-2))
					down := b.RGBAAt(b.Rect.Min.X+x, b.Rect.Min.Y+min(y1-1, y+2))
					if channelDiff(cb, up) > 8 || channelDiff(cb, down) > 8 {
						scrolledInk++
						if scrolledInk >= 3 {
							return false
						}
					}
				}
			}
		}
		return true
	}
	left, right := 0, 0
	for left < w/2 && stationary(left) {
		left++
	}
	for right < w/2 && stationary(w-right-1) {
		right++
	}
	minimum := max(24, min(48, w/30))
	if left < minimum {
		left = 0
	}
	if right < minimum {
		right = 0
	}
	return left, right
}

// Sample the dominant actual color rather than averaging text/avatar pixels
// into a dirty fill. Cache this on accepted boundary changes, not each preview.
func sidebarBackground(frame *image.RGBA, left, right int) color.RGBA {
	if frame == nil || right <= left {
		return color.RGBA{}
	}
	counts := make(map[color.RGBA]int)
	var best color.RGBA
	most := 0
	for y := 0; y < frame.Rect.Dy(); y += max(1, frame.Rect.Dy()/128) {
		for x := left; x < right; x += max(1, (right-left)/64) {
			c := frame.RGBAAt(frame.Rect.Min.X+x, frame.Rect.Min.Y+y)
			counts[c]++
			if counts[c] > most {
				best, most = c, counts[c]
			}
		}
	}
	return best
}

// Pack both sidebars into one small detached buffer. A SubImage would keep
// the entire desktop frame alive even for a narrow navigation rail.
func sidebarPixels(frame *image.RGBA, left, right int) *image.RGBA {
	if left+right == 0 {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, left+right, frame.Rect.Dy()))
	draw.Draw(out, image.Rect(0, 0, left, out.Rect.Dy()), frame, frame.Rect.Min, draw.Src)
	draw.Draw(out, image.Rect(left, 0, left+right, out.Rect.Dy()), frame, image.Pt(frame.Rect.Max.X-right, frame.Rect.Min.Y), draw.Src)
	return out
}

func sidebarRightBackground(frame *image.RGBA, right int) color.RGBA {
	if frame == nil {
		return color.RGBA{}
	}
	return sidebarBackground(frame, frame.Rect.Dx()-right, frame.Rect.Dx())
}

// motionDifference ignores changes confined to a small horizontal band, such
// as an inline GIF or a blinking status widget. Document scrolling changes
// tiles throughout the viewport and keeps the original mean-difference test.
// It is not a promise to capture arbitrary full-page animation reliably.
func motionDifference(a, b *image.RGBA) float64 {
	if a == nil || b == nil || a.Bounds().Size() != b.Bounds().Size() {
		return math.Inf(1)
	}
	const columns, rows = 8, 12
	var sums, counts [columns * rows]int
	w, h := a.Rect.Dx(), a.Rect.Dy()
	total, count := 0, 0
	for y := 0; y < h; y += max(1, h/120) {
		for x := 0; x < w; x += max(1, w/160) {
			ca, cb := a.RGBAAt(a.Rect.Min.X+x, a.Rect.Min.Y+y), b.RGBAAt(b.Rect.Min.X+x, b.Rect.Min.Y+y)
			d := abs(int(gray(ca)) - int(gray(cb)))
			index := (y*rows/h)*columns + x*columns/w
			sums[index] += d
			counts[index]++
			total += d
			count++
		}
	}
	var values [columns * rows]float64
	first, last := rows, -1
	peak := 0.0
	for i := range values {
		values[i] = float64(sums[i]) / float64(max(1, counts[i]))
		peak = max(peak, values[i])
		if values[i] > 4 {
			first = min(first, i/columns)
			last = max(last, i/columns)
		}
	}
	if peak < 24 || last < 0 || last-first+1 > rows/3+1 {
		return float64(total) / float64(max(1, count))
	}
	sort.Float64s(values[:])
	// Ignore at most a quarter of the tiles. The unchanged majority must still
	// agree, and sparse changes spread over the whole page are not trimmed.
	keep := len(values) * 3 / 4
	sum := 0.0
	for _, v := range values[:keep] {
		sum += v
	}
	return sum / float64(keep)
}
