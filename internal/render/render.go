// Package render draws a document, the image and its annotations, with a
// ui.Painter. The editor's canvas and the exported image draw through the
// same function, so what is exported is what was on screen.
package render

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/doc"
)

// Scene is what Draw draws, in image pixels.
type Scene struct {
	Image *ui.Bitmap
	// Mosaic is the image pixelated, nil while it is not ready: mosaics
	// then draw as opaque blocks, so nothing under them ever shows.
	Mosaic *ui.Bitmap
	// Blur is a Gaussian-blurred version of the image for smooth redaction.
	Blur        *ui.Bitmap
	Width       int
	Height      int
	Annotations []doc.Annotation
	// Hidden is the ID of an annotation not to draw, the text being edited.
	Hidden      string
	CornerRatio float64
	// Dimmer reuses the highlight geometry across editor frames. Exports can
	// leave it nil; a cache belongs to one renderer and is not shared with workers.
	Dimmer *DimmerCache
	// Strokes reuses compiled freehand ui.Paths across editor frames.
	Strokes *StrokeCache
}

// TextFont is the family of text annotations; "" is the system's.
const TextFont = ""

// Draw paints s with its top-left corner at the origin of p, one unit per
// image pixel. Transform p to place and zoom it.
func Draw(p *ui.Painter, s *Scene) {
	if radius := doc.RelativeCornerRadius(float64(s.Width), float64(s.Height), s.CornerRatio); radius > 0 {
		p.Clip(ui.Rect{W: float32(s.Width), H: float32(s.Height)}, float32(radius), func() { drawScene(p, s) })
		return
	}
	drawScene(p, s)
}

func drawScene(p *ui.Painter, s *Scene) {
	full := ui.Rect{W: float32(s.Width), H: float32(s.Height)}
	if s.Image != nil {
		p.Image(s.Image, full, ui.FillBox)
	}
	var areas []doc.Rect
	dim := 0.0
	for i := range s.Annotations {
		a := &s.Annotations[i]
		if a.Type == doc.ToolAreaHighlight {
			n := a.Normalized()
			areas = append(areas, doc.Rect{X: n.X, Y: n.Y, W: n.Width, H: n.Height})
			dim = math.Max(dim, a.Opacity)
		}
		if a.ID == s.Hidden {
			continue
		}
		drawAnnotation(p, s, a)
	}
	if len(areas) > 0 && dim > 0 {
		p.FillPath(s.Dimmer.pathFor(areas, s.Width, s.Height), ui.RGBA(0, 0, 0, float32(dim)))
	}
}

// Color parses #rrggbb and applies opacity.
func Color(hex string, opacity float64) ui.Color {
	if len(hex) != 7 || hex[0] != '#' {
		return ui.Color{}
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return ui.Color{}
	}
	return ui.RGBA(uint8(v>>16), uint8(v>>8), uint8(v), float32(opacity))
}

func f(v float64) float32 { return float32(v) }

func drawAnnotation(p *ui.Painter, s *Scene, a *doc.Annotation) {
	stroke := Color(a.Color, a.Opacity)
	width := f(a.StrokeWidth)
	switch a.Type {
	case doc.ToolRectangle:
		n := a.Normalized()
		path := RoundedRect(n.X, n.Y, n.Width, n.Height, a.CornerRadius())
		if a.Fill != "transparent" {
			p.FillPath(path, Color(a.Fill, a.Opacity))
		}
		if width > 0 {
			p.StrokePath(path, width, stroke)
		}
	case doc.ToolEllipse:
		n := a.Normalized()
		path := Ellipse(n.X+n.Width/2, n.Y+n.Height/2, n.Width/2, n.Height/2)
		if a.Fill != "transparent" {
			p.FillPath(path, Color(a.Fill, a.Opacity))
		}
		if width > 0 {
			p.StrokePath(path, width, stroke)
		}
	case doc.ToolArrow:
		// One path, so where the shaft meets the head is not painted twice
		// and a translucent arrow stays even.
		tip := a.End()
		angle := math.Atan2(tip.Y-a.Y, tip.X-a.X)
		size := math.Max(12, a.StrokeWidth*4)
		var path ui.Path
		path.MoveTo(f(a.X), f(a.Y)).LineTo(f(tip.X), f(tip.Y))
		path.MoveTo(f(tip.X-size*math.Cos(angle-math.Pi/6)), f(tip.Y-size*math.Sin(angle-math.Pi/6))).
			LineTo(f(tip.X), f(tip.Y)).
			LineTo(f(tip.X-size*math.Cos(angle+math.Pi/6)), f(tip.Y-size*math.Sin(angle+math.Pi/6)))
		p.StrokePath(&path, width, stroke)
	case doc.ToolPen, doc.ToolHighlighter:
		if len(a.Points) == 0 {
			return
		}
		path := s.Strokes.pathFor(a)
		p.StrokePath(path, width, stroke)
	case doc.ToolText:
		DrawText(p, a, a.TextValue())
	case doc.ToolStep:
		drawStep(p, a)
	case doc.ToolMosaic:
		n := a.Normalized()
		if n.Width <= 0 || n.Height <= 0 {
			return
		}
		box := ui.Rect{X: f(n.X), Y: f(n.Y), W: f(n.Width), H: f(n.Height)}
		source := s.Mosaic
		if a.Blur {
			source = s.Blur
		}
		if source == nil {
			p.Fill(box, ui.RGBA(0x20, 0x23, 0x26, 1), 0)
			return
		}
		p.Clip(box, 3, func() {
			p.Image(source, ui.Rect{W: float32(s.Width), H: float32(s.Height)}, ui.FillBox)
		})
	}
}

// TextSpan is how a text annotation's text is drawn.
func TextSpan(a *doc.Annotation, text string) ui.Span {
	return ui.Span{Text: text, Font: TextFont, Size: f(a.FontSize), Weight: 600, Color: Color(a.Color, a.Opacity)}
}

// isLightColor reports whether hex (#rrggbb) has high perceptual luminance.
func isLightColor(hex string) bool {
	if len(hex) != 7 || hex[0] != '#' {
		return false
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return false
	}
	r := float64(uint8(v>>16)) / 255
	g := float64(uint8(v>>8)) / 255
	b := float64(uint8(v)) / 255
	return 0.2126*r+0.7152*g+0.0722*b >= 0.58
}

// DrawText draws text in the style of the text annotation a, one line per
// line of text, LineHeight font sizes apart. When TextBackdrop is enabled, a
// high-contrast rounded pill is drawn behind the text block for legibility.
func DrawText(p *ui.Painter, a *doc.Annotation, text string) {
	lines := doc.TextLines(text)
	if a.TextBackdrop {
		var maxW float32
		lastNonEmpty := -1
		for i, line := range lines {
			if line == "" {
				continue
			}
			lastNonEmpty = i
			w, _ := p.MeasureText(0, TextSpan(a, line))
			if w > maxW {
				maxW = w
			}
		}
		if maxW > 0 && lastNonEmpty >= 0 {
			padX := f(math.Max(6, a.FontSize*0.30))
			padY := f(math.Max(3, a.FontSize*0.16))
			lineH := f(a.FontSize * doc.LineHeight)
			blockH := float32(lastNonEmpty)*lineH + f(a.FontSize*1.15)
			radius := f(math.Max(5, a.FontSize*0.24))
			pill := ui.Rect{
				X: f(a.X) - padX,
				Y: f(a.Y) - padY,
				W: maxW + padX*2,
				H: blockH + padY*2,
			}
			bg := ui.RGBA(255, 255, 255, float32(0.90*a.Opacity))
			border := ui.RGBA(0, 0, 0, float32(0.14*a.Opacity))
			if isLightColor(a.Color) {
				bg = ui.RGBA(0x14, 0x16, 0x1a, float32(0.84*a.Opacity))
				border = ui.RGBA(255, 255, 255, float32(0.20*a.Opacity))
			}
			p.Fill(pill, bg, radius)
			p.Stroke(pill, border, radius, 1)
		}
	}
	for i, line := range lines {
		if line == "" {
			continue
		}
		p.RichText(f(a.X), f(a.Y+float64(i)*a.FontSize*doc.LineHeight), 0, TextSpan(a, line))
	}
}

func drawStep(p *ui.Painter, a *doc.Annotation) {
	d := doc.StepDiameter(a.FontSize)
	cx, cy, r := f(a.X+d/2), f(a.Y+d/2), f(d/2)
	fill := Color(a.Color, a.Opacity)
	p.FillPath((&ui.Path{}).Circle(cx, cy+f(math.Max(1, d*0.04)), r), ui.RGBA(0, 0, 0, float32(0.18*a.Opacity)))
	circle := (&ui.Path{}).Circle(cx, cy, r)
	p.FillPath(circle, fill)
	ring := ui.RGBA(255, 255, 255, float32(0.92*a.Opacity))
	if strings.EqualFold(a.Color, "#ffffff") {
		ring = ui.RGBA(0x17, 0x17, 0x17, float32(0.28*a.Opacity))
	}
	p.StrokePath(circle, f(math.Max(1.5, d*0.06)), ring)
	label := strconv.Itoa(max(1, a.Step))
	size := d * 0.54
	if len(label) == 2 {
		size = d * 0.44
	} else if len(label) >= 3 {
		size = d * 0.35
	}
	textColor := ui.RGBA(255, 255, 255, float32(a.Opacity))
	if strings.EqualFold(a.Color, "#ffffff") || strings.EqualFold(a.Color, "#f2c94c") {
		textColor = ui.RGBA(0x17, 0x17, 0x17, float32(a.Opacity))
	}
	span := ui.Span{Text: label, Font: TextFont, Size: f(size), Weight: 700, Features: "tnum", Color: textColor}
	tw, th := p.MeasureText(0, span)
	p.RichText(cx-tw/2, cy-th/2, 0, span)
}

// kappa places the control points of a cubic Bézier quarter circle.
const kappa = 0.5522847498

// Ellipse returns the outline of an ellipse.
func Ellipse(cx, cy, rx, ry float64) *ui.Path {
	kx, ky := rx*kappa, ry*kappa
	var p ui.Path
	p.MoveTo(f(cx+rx), f(cy))
	p.CubeTo(f(cx+rx), f(cy+ky), f(cx+kx), f(cy+ry), f(cx), f(cy+ry))
	p.CubeTo(f(cx-kx), f(cy+ry), f(cx-rx), f(cy+ky), f(cx-rx), f(cy))
	p.CubeTo(f(cx-rx), f(cy-ky), f(cx-kx), f(cy-ry), f(cx), f(cy-ry))
	p.CubeTo(f(cx+kx), f(cy-ry), f(cx+rx), f(cy-ky), f(cx+rx), f(cy))
	p.Close()
	return &p
}

// RoundedRect returns the outline of a rectangle with corners of radius r,
// which a stroke centers on as SVG's does.
func RoundedRect(x, y, w, h, r float64) *ui.Path {
	r = math.Max(0, math.Min(r, math.Min(w, h)/2))
	k := r * (1 - kappa)
	var p ui.Path
	p.MoveTo(f(x+r), f(y))
	p.LineTo(f(x+w-r), f(y))
	p.CubeTo(f(x+w-k), f(y), f(x+w), f(y+k), f(x+w), f(y+r))
	p.LineTo(f(x+w), f(y+h-r))
	p.CubeTo(f(x+w), f(y+h-k), f(x+w-k), f(y+h), f(x+w-r), f(y+h))
	p.LineTo(f(x+r), f(y+h))
	p.CubeTo(f(x+k), f(y+h), f(x), f(y+h-k), f(x), f(y+h-r))
	p.LineTo(f(x), f(y+r))
	p.CubeTo(f(x), f(y+k), f(x+k), f(y), f(x+r), f(y))
	p.Close()
	return &p
}

// StrokeCache retains compiled freehand paths across frames for one renderer.
type StrokeCache struct {
	entries map[string]cachedStroke
}

type cachedStroke struct {
	count int
	first doc.Point
	last  doc.Point
	path  *ui.Path
}

func (c *StrokeCache) pathFor(a *doc.Annotation) *ui.Path {
	n := len(a.Points)
	first, last := a.Points[0], a.Points[n-1]
	if c != nil && a.ID != "" {
		if e, ok := c.entries[a.ID]; ok && e.count == n && e.first == first && e.last == last && e.path != nil {
			return e.path
		}
	}
	var path ui.Path
	path.MoveTo(f(first.X), f(first.Y))
	switch {
	case n == 1:
		path.LineTo(f(first.X)+0.01, f(first.Y))
	case n == 2:
		path.LineTo(f(last.X), f(last.Y))
	default:
		// Quadratic Bézier midpoint smoothing elevated to exact cubic segments
		// so rapid freehand strokes render smoothly while 2-point Shift lines
		// remain crisp straight segments.
		prev := first
		for i := 1; i < n-1; i++ {
			ctrl := a.Points[i]
			next := a.Points[i+1]
			mid := doc.Point{X: (ctrl.X + next.X) / 2, Y: (ctrl.Y + next.Y) / 2}
			c1x := prev.X + (2.0/3.0)*(ctrl.X-prev.X)
			c1y := prev.Y + (2.0/3.0)*(ctrl.Y-prev.Y)
			c2x := mid.X + (2.0/3.0)*(ctrl.X-mid.X)
			c2y := mid.Y + (2.0/3.0)*(ctrl.Y-mid.Y)
			path.CubeTo(f(c1x), f(c1y), f(c2x), f(c2y), f(mid.X), f(mid.Y))
			prev = mid
		}
		path.LineTo(f(last.X), f(last.Y))
	}
	if c != nil && a.ID != "" {
		if c.entries == nil {
			c.entries = map[string]cachedStroke{}
		}
		if len(c.entries) > 256 {
			clear(c.entries)
		}
		c.entries[a.ID] = cachedStroke{count: n, first: first, last: last, path: &path}
	}
	return &path
}

// DimmerCache retains only the current highlight geometry, never image pixels
// or annotation history. Compare copied rectangles so an in-place drag also
// invalidates the path while hover, zoom and opacity changes can reuse it.
type DimmerCache struct {
	areas         []doc.Rect
	width, height int
	path          *ui.Path
}

func (c *DimmerCache) pathFor(areas []doc.Rect, width, height int) *ui.Path {
	if c == nil {
		return dimmerPath(areas, width, height)
	}
	if c.path == nil || c.width != width || c.height != height || !slices.Equal(c.areas, areas) {
		c.path = dimmerPath(areas, width, height)
		c.areas = append(c.areas[:0], areas...)
		c.width, c.height = width, height
	}
	return c.path
}

// Sweep horizontal bands and merge their covered X intervals. This avoids
// testing every rectangle against every cell of a Cartesian edge grid.
// All uncovered spans form one path, so overlaps never dim twice and adjacent
// spans meet without an antialiasing seam.
func dimmerPath(areas []doc.Rect, width, height int) *ui.Path {
	ys := []float64{0, float64(height)}
	clipped := make([]doc.Rect, 0, len(areas))
	for _, r := range areas {
		x0, x1 := clamp(math.Min(r.X, r.X+r.W), 0, float64(width)), clamp(math.Max(r.X, r.X+r.W), 0, float64(width))
		y0, y1 := clamp(math.Min(r.Y, r.Y+r.H), 0, float64(height)), clamp(math.Max(r.Y, r.Y+r.H), 0, float64(height))
		if x0 < x1 && y0 < y1 {
			clipped = append(clipped, doc.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0})
			ys = append(ys, y0, y1)
		}
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	type interval struct{ lo, hi float64 }
	spans := make([]interval, 0, len(clipped))
	var p ui.Path
	add := func(x0, y0, x1, y1 float64) {
		p.MoveTo(f(x0), f(y0)).LineTo(f(x1), f(y0)).
			LineTo(f(x1), f(y1)).LineTo(f(x0), f(y1)).Close()
	}
	for j := 0; j+1 < len(ys); j++ {
		spans = spans[:0]
		for _, r := range clipped {
			if r.Y < ys[j+1] && r.Y+r.H > ys[j] {
				spans = append(spans, interval{r.X, r.X + r.W})
			}
		}
		slices.SortFunc(spans, func(a, b interval) int {
			if a.lo < b.lo {
				return -1
			}
			if a.lo > b.lo {
				return 1
			}
			return 0
		})
		x := 0.0
		for _, span := range spans {
			if span.lo > x {
				add(x, ys[j], span.lo, ys[j+1])
			}
			x = math.Max(x, span.hi)
		}
		if x < float64(width) {
			add(x, ys[j], float64(width), ys[j+1])
		}
	}
	return &p
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// MosaicBlock is the size of a mosaic's squares, in image pixels.
func MosaicBlock(width, height int) int {
	return max(8, int(math.Round(float64(min(width, height))/90)))
}

// Pixelate shrinks img to one pixel per mosaic square, each the average of
// the square's pixels. Drawn back at the image's size, pixelated, it is the
// mosaic.
func Pixelate(img *image.RGBA) *image.RGBA {
	b := img.Bounds()
	block := MosaicBlock(b.Dx(), b.Dy())
	w, h := (b.Dx()+block-1)/block, (b.Dy()+block-1)/block
	sums := make([][5]uint64, w*h)
	for y := 0; y < b.Dy(); y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+b.Dx()*4]
		cells := sums[(y/block)*w:]
		for x := 0; x < b.Dx(); x++ {
			s := &cells[x/block]
			px := row[x*4 : x*4+4]
			s[0] += uint64(px[0])
			s[1] += uint64(px[1])
			s[2] += uint64(px[2])
			s[3] += uint64(px[3])
			s[4]++
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, s := range sums {
		if n := s[4]; n > 0 {
			out.SetRGBA(i%w, i/w, color.RGBA{uint8(s[0] / n), uint8(s[1] / n), uint8(s[2] / n), uint8(s[3] / n)})
		}
	}
	return out
}

// Blur produces a strong Gaussian-like blurred copy of img for smooth privacy
// redaction using 3 separable box-blur passes on a downsampled buffer.
func Blur(img *image.RGBA) *image.RGBA {
	if img == nil || img.Bounds().Empty() {
		return nil
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	scale := 1
	if srcW >= 128 && srcH >= 128 {
		scale = 2
	}
	if srcW >= 1600 && srcH >= 1600 {
		scale = 4
	}
	w, h := max(1, (srcW+scale-1)/scale), max(1, (srcH+scale-1)/scale)
	bufA := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		sy := min(srcH-1, y*scale+scale/2)
		srcRow := img.Pix[sy*img.Stride:]
		dstRow := bufA.Pix[y*bufA.Stride:]
		for x := range w {
			sx := min(srcW-1, x*scale+scale/2)
			copy(dstRow[x*4:x*4+4], srcRow[sx*4:sx*4+4])
		}
	}
	radius := max(4, min(20, int(math.Round(float64(min(w, h))/36))))
	bufB := image.NewRGBA(image.Rect(0, 0, w, h))
	sums := make([][4]uint32, w)
	for range 3 {
		boxBlurH(bufA, bufB, radius)
		boxBlurV(bufB, bufA, radius, sums)
	}
	return bufA
}

func boxBlurH(src, dst *image.RGBA, r int) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	span := uint32(r*2 + 1)
	for y := range h {
		sRow := src.Pix[y*src.Stride:]
		dRow := dst.Pix[y*dst.Stride:]
		var sr, sg, sb, sa uint32
		for i := -r; i <= r; i++ {
			x := max(0, min(w-1, i))
			p := sRow[x*4 : x*4+4]
			sr += uint32(p[0])
			sg += uint32(p[1])
			sb += uint32(p[2])
			sa += uint32(p[3])
		}
		for x := range w {
			d := dRow[x*4 : x*4+4]
			d[0], d[1], d[2], d[3] = uint8(sr/span), uint8(sg/span), uint8(sb/span), uint8(sa/span)
			remX := max(0, x-r)
			addX := min(w-1, x+r+1)
			pr := sRow[remX*4 : remX*4+4]
			pa := sRow[addX*4 : addX*4+4]
			sr = sr - uint32(pr[0]) + uint32(pa[0])
			sg = sg - uint32(pr[1]) + uint32(pa[1])
			sb = sb - uint32(pr[2]) + uint32(pa[2])
			sa = sa - uint32(pr[3]) + uint32(pa[3])
		}
	}
}

func boxBlurV(src, dst *image.RGBA, r int, sums [][4]uint32) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if w == 0 || h == 0 {
		return
	}
	span := uint32(r*2 + 1)
	clear(sums[:w])
	for i := -r; i <= r; i++ {
		y := max(0, min(h-1, i))
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		for x := range w {
			p := row[x*4 : x*4+4]
			s := &sums[x]
			s[0] += uint32(p[0])
			s[1] += uint32(p[1])
			s[2] += uint32(p[2])
			s[3] += uint32(p[3])
		}
	}
	for y := range h {
		dRow := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
		remY := max(0, y-r)
		addY := min(h-1, y+r+1)
		remRow := src.Pix[remY*src.Stride : remY*src.Stride+w*4]
		addRow := src.Pix[addY*src.Stride : addY*src.Stride+w*4]
		for x := range w {
			s := &sums[x]
			d := dRow[x*4 : x*4+4]
			d[0], d[1], d[2], d[3] = uint8(s[0]/span), uint8(s[1]/span), uint8(s[2]/span), uint8(s[3]/span)
			pr := remRow[x*4 : x*4+4]
			pa := addRow[x*4 : x*4+4]
			s[0] = s[0] - uint32(pr[0]) + uint32(pa[0])
			s[1] = s[1] - uint32(pr[1]) + uint32(pa[1])
			s[2] = s[2] - uint32(pr[2]) + uint32(pa[2])
			s[3] = s[3] - uint32(pr[3]) + uint32(pa[3])
		}
	}
}

// ToRGBA returns img as *image.RGBA, converting it only when it is not one.
func ToRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok && rgba.Rect.Min == (image.Point{}) {
		return rgba
	}
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}
