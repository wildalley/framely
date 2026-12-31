package scrollshot

import (
	"image"
	"math"
	"sort"
)

func (s *Stitcher) Preview(w, h int) *image.RGBA {
	ratio := math.Min(1, math.Min(float64(w)/float64(max(1, s.width)), float64(h)/float64(max(1, s.height))))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(s.width)*ratio)), max(1, int(float64(s.height)*ratio))))
	if s.width > 0 && s.height > 0 {
		scalePreview(out, s.tiles())
	}
	return out
}

// Resolve each source row once. Only rows with an overlay need scratch pixels.
func (t tiled) previewRow(y int, scratch []byte) []byte {
	i := sort.SearchInts(t.ends, y+1)
	c := t.chunks[i]
	offset := (y + c.Rect.Dy() - t.ends[i]) * c.Stride
	w := t.bounds.Dx()
	pixels := c.Pix[offset : offset+4*w]
	f := t.sidebarFrame
	side := f != nil && y < f.Rect.Dy()
	if !side && t.scrollbar.Empty() {
		return pixels
	}
	copy(scratch, pixels)
	if side {
		row := f.Pix[y*f.Stride:][:4*f.Rect.Dx()]
		copy(scratch[:4*t.left], row)
		copy(scratch[4*(w-t.right):], row[len(row)-4*t.right:])
	}
	if !t.scrollbar.Empty() {
		bg := 4 * max(0, t.scrollbar.Min.X-2)
		for x := t.scrollbar.Min.X; x < t.scrollbar.Max.X; x++ {
			copy(scratch[4*x:], scratch[bg:bg+4])
		}
	}
	return scratch
}

type samplePair struct {
	lo, hi int
	frac   float64
}

func pair(i int, scale float64, size int) samplePair {
	pos := (float64(i)+0.5)*scale - 0.5
	lo := int(pos)
	return samplePair{lo, min(lo+1, size-1), pos - float64(lo)}
}

// Preview only downsamples. Match ApproxBiLinear's 16-bit RGBA rounding.
func scalePreview(dst *image.RGBA, t tiled) {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	sw, sh := t.bounds.Dx(), t.bounds.Dy()
	cols := make([]samplePair, w)
	for x := range cols {
		cols[x] = pair(x, float64(sw)/float64(w), sw)
	}
	buf := make([]byte, 8*sw)
	for y := range h {
		v := pair(y, float64(sh)/float64(h), sh)
		a, b := t.previewRow(v.lo, buf[:4*sw]), t.previewRow(v.hi, buf[4*sw:])
		out := dst.Pix[y*dst.Stride:]
		for x, u := range cols {
			for k := range 4 {
				l, r := 4*u.lo+k, 4*u.hi+k
				top := (1-u.frac)*float64(uint16(a[l])*257) + u.frac*float64(uint16(a[r])*257)
				bottom := (1-u.frac)*float64(uint16(b[l])*257) + u.frac*float64(uint16(b[r])*257)
				out[4*x+k] = byte(uint16((1-v.frac)*top+v.frac*bottom) >> 8)
			}
		}
	}
}
