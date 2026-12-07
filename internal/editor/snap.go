package editor

import (
	"image"
	"math"
	"sort"

	"github.com/egoist/mygo"
	"github.com/wildalley/framely/internal/doc"
)

// snapIndex precomputes a compact edge pyramid and prefix-sum lookup tables for
// one display crop so hovering over windows, panels, cards, dialogs or images
// resolves nested bounding boxes in under 1 ms.
type snapIndex struct {
	w, h        int
	ds          int
	dipW, dipH  float64
	crop        image.Rectangle
	hPref       []int32 // row-wise prefix sums of dilated horizontal edges (h rows × (w+1))
	vPref       []int32 // col-wise prefix sums of dilated vertical edges   (w cols × (h+1))
	hRaw        []uint8 // undilated horizontal edge mask (w × h)
	vRaw        []uint8 // undilated vertical edge mask   (w × h)
	nativeRects []doc.Rect
}

func newSnapIndex(full *image.RGBA, crop image.Rectangle, display mygo.Display, nativeDesktop []image.Rectangle) *snapIndex {
	if full == nil || crop.Empty() || display.Bounds.Width <= 0 || display.Bounds.Height <= 0 {
		return nil
	}
	cw, ch := crop.Dx(), crop.Dy()
	ds := max(1, min(4, cw/960))
	w := max(1, cw/ds)
	h := max(1, ch/ds)
	if w < 16 || h < 16 {
		return nil
	}

	// Compute edges at full resolution and max-pool edge gradient strength into
	// the (w × h) working grid so 1px borders are never skipped by downsampling
	// and high-contrast window/card borders outrank faint dividers. Requiring
	// smoothness along the edge direction (<= 14) filters out text strokes and
	// photo noise while preserving crisp 1px UI borders, dark-theme subtle
	// outlines, soft shadows, and rounded cards.
	const (
		edge1Thresh  = 7
		edge2Thresh  = 9
		smoothThresh = 14
	)
	hRaw := make([]uint8, w*h)
	vRaw := make([]uint8, w*h)
	pix := full.Pix
	stride := full.Stride
	ox, oy := crop.Min.X-full.Rect.Min.X, crop.Min.Y-full.Rect.Min.Y
	for py := 1; py < ch-1; py++ {
		gy := py / ds
		if gy >= h {
			gy = h - 1
		}
		gRow := gy * w
		rowOff := (oy + py) * stride
		upOff := rowOff - stride
		dnOff := rowOff + stride
		for px := 1; px < cw-1; px++ {
			gx := px / ds
			if gx >= w {
				gx = w - 1
			}
			cell := gRow + gx
			curH := hRaw[cell]
			curV := vRaw[cell]
			if curH == 255 && curV == 255 {
				continue
			}
			o := rowOff + (ox+px)*4
			r, g, b := int(pix[o]), int(pix[o+1]), int(pix[o+2])
			lo := o - 4
			ro := o + 4
			uo := upOff + (ox+px)*4
			do := dnOff + (ox+px)*4

			if curH < 255 {
				// Smooth horizontally along the edge, contrasting vertically across it.
				if maxAbs3(r-int(pix[lo]), g-int(pix[lo+1]), b-int(pix[lo+2])) <= smoothThresh &&
					maxAbs3(r-int(pix[ro]), g-int(pix[ro+1]), b-int(pix[ro+2])) <= smoothThresh {
					g1 := maxAbs3(r-int(pix[uo]), g-int(pix[uo+1]), b-int(pix[uo+2]))
					g2 := maxAbs3(int(pix[do])-int(pix[uo]), int(pix[do+1])-int(pix[uo+1]), int(pix[do+2])-int(pix[uo+2]))
					if g1 >= edge1Thresh || g2 >= edge2Thresh {
						s := uint8(min(255, max(g1, g2)))
						if s > curH {
							hRaw[cell] = s
						}
					}
				}
			}
			if curV < 255 {
				// Smooth vertically along the edge, contrasting horizontally across it.
				if maxAbs3(r-int(pix[uo]), g-int(pix[uo+1]), b-int(pix[uo+2])) <= smoothThresh &&
					maxAbs3(r-int(pix[do]), g-int(pix[do+1]), b-int(pix[do+2])) <= smoothThresh {
					g1 := maxAbs3(r-int(pix[lo]), g-int(pix[lo+1]), b-int(pix[lo+2]))
					g2 := maxAbs3(int(pix[ro])-int(pix[lo]), int(pix[ro+1])-int(pix[lo+1]), int(pix[ro+2])-int(pix[lo+2]))
					if g1 >= edge1Thresh || g2 >= edge2Thresh {
						s := uint8(min(255, max(g1, g2)))
						if s > curV {
							vRaw[cell] = s
						}
					}
				}
			}
		}
	}

	// Build 1-pixel dilated prefix sums so anti-aliased or 2px borders keep
	// full edge support while queries remain O(1).
	hPref := make([]int32, h*(w+1))
	for y := range h {
		pRow := hPref[y*(w+1):]
		var acc int32
		for x := range w {
			hit := hRaw[y*w+x] != 0
			if !hit && y > 0 {
				hit = hRaw[(y-1)*w+x] != 0
			}
			if !hit && y+1 < h {
				hit = hRaw[(y+1)*w+x] != 0
			}
			if hit {
				acc++
			}
			pRow[x+1] = acc
		}
	}

	vPref := make([]int32, w*(h+1))
	for x := range w {
		pCol := vPref[x*(h+1):]
		var acc int32
		for y := range h {
			hit := vRaw[y*w+x] != 0
			if !hit && x > 0 {
				hit = vRaw[y*w+x-1] != 0
			}
			if !hit && x+1 < w {
				hit = vRaw[y*w+x+1] != 0
			}
			if hit {
				acc++
			}
			pCol[y+1] = acc
		}
	}

	// Project native OS window rects (desktop DIPs, Z-order top to bottom) into
	// this display's local DIPs, dropping windows fully occluded by a higher-Z window.
	b := display.Bounds
	dispRect := image.Rect(b.X, b.Y, b.X+b.Width, b.Y+b.Height)
	var native []doc.Rect
	for _, nr := range nativeDesktop {
		clipped := nr.Intersect(dispRect)
		if clipped.Dx() < 24 || clipped.Dy() < 24 {
			continue
		}
		cand := doc.Rect{
			X: float64(clipped.Min.X - b.X),
			Y: float64(clipped.Min.Y - b.Y),
			W: float64(clipped.Dx()),
			H: float64(clipped.Dy()),
		}
		occluded := false
		for _, above := range native {
			if rectContains(above, cand, 2) {
				occluded = true
				break
			}
		}
		if occluded {
			continue
		}
		native = append(native, cand)
	}

	return &snapIndex{
		w:           w,
		h:           h,
		ds:          ds,
		dipW:        float64(b.Width),
		dipH:        float64(b.Height),
		crop:        crop,
		hPref:       hPref,
		vPref:       vPref,
		hRaw:        hRaw,
		vRaw:        vRaw,
		nativeRects: native,
	}
}

func maxAbs3(a, b, c int) int {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	if c < 0 {
		c = -c
	}
	if b > a {
		a = b
	}
	if c > a {
		a = c
	}
	return a
}

type snapCandidate struct {
	rect   doc.Rect
	grid   [4]int // l, t, r, b for deferred full-res refinement
	hasGrd bool
	score  float64
	native bool
}

// Candidates returns nested auto-detected regions containing (dipX, dipY),
// sorted from smallest (innermost UI element) to largest (window / display).
func (idx *snapIndex) Candidates(dipX, dipY float64, full *image.RGBA, minimum image.Point) []doc.Rect {
	if idx == nil || idx.dipW <= 0 || idx.dipH <= 0 {
		return nil
	}
	pt := doc.Point{X: clamp(dipX, 0, idx.dipW), Y: clamp(dipY, 0, idx.dipH)}
	cx := clampInt(int(math.Floor(pt.X*float64(idx.w)/idx.dipW)), 0, idx.w-1)
	cy := clampInt(int(math.Floor(pt.Y*float64(idx.h)/idx.dipH)), 0, idx.h-1)

	var cands []snapCandidate

	// 1. Native OS / compositor windows containing the pointer (Z-order top to bottom).
	// Only the topmost window containing the pointer injects structural walls into
	// visual box detection so occluded background windows never slice through a
	// foreground window; larger partially-visible windows underneath remain
	// selectable when cycling outward with Wheel / Tab.
	var nativeL, nativeR, nativeT, nativeB []int
	var topNative *doc.Rect
	for i := range idx.nativeRects {
		nr := idx.nativeRects[i]
		if !nr.Contains(pt) {
			continue
		}
		if topNative != nil && rectContains(*topNative, nr, 2) {
			continue
		}
		score := 1.5
		if topNative == nil {
			top := nr
			topNative = &top
			score = 1.65
			gx0 := clampInt(int(math.Round(nr.X*float64(idx.w)/idx.dipW)), 0, idx.w-1)
			gx1 := clampInt(int(math.Round((nr.X+nr.W)*float64(idx.w)/idx.dipW)), 0, idx.w-1)
			gy0 := clampInt(int(math.Round(nr.Y*float64(idx.h)/idx.dipH)), 0, idx.h-1)
			gy1 := clampInt(int(math.Round((nr.Y+nr.H)*float64(idx.h)/idx.dipH)), 0, idx.h-1)
			if gx0 < cx {
				nativeL = append(nativeL, gx0)
			}
			if gx1 > cx {
				nativeR = append(nativeR, gx1)
			}
			if gy0 < cy {
				nativeT = append(nativeT, gy0)
			}
			if gy1 > cy {
				nativeB = append(nativeB, gy1)
			}
		}
		cands = append(cands, snapCandidate{rect: nr, score: score, native: true})
	}

	// 2. Structural visual UI boxes enclosing (cx, cy) — fast grid-only pass.
	visual := idx.detectVisualBoxes(cx, cy, nativeL, nativeR, nativeT, nativeB)
	cands = append(cands, visual...)

	// 3. Full display fallback as the outermost candidate.
	cands = append(cands, snapCandidate{
		rect:  doc.Rect{X: 0, Y: 0, W: idx.dipW, H: idx.dipH},
		score: 0.5,
	})

	// Filter by minimum physical pixel size when specified.
	sx := float64(idx.crop.Dx()) / idx.dipW
	sy := float64(idx.crop.Dy()) / idx.dipH
	minW := math.Max(20, float64(minimum.X)/sx)
	minH := math.Max(20, float64(minimum.Y)/sy)

	var filtered []snapCandidate
	for _, c := range cands {
		if c.rect.W >= minW && c.rect.H >= minH {
			filtered = append(filtered, c)
		}
	}

	// Sort smallest area first so index 0 is the innermost element.
	sort.SliceStable(filtered, func(i, j int) bool {
		ai := filtered[i].rect.W * filtered[i].rect.H
		aj := filtered[j].rect.W * filtered[j].rect.H
		if math.Abs(ai-aj) < 25 {
			if filtered[i].native != filtered[j].native {
				return filtered[i].native
			}
			return filtered[i].score > filtered[j].score
		}
		return ai < aj
	})

	// Deduplicate near-identical boxes (within 10 DIPs on every side).
	var dedup []snapCandidate
	for _, c := range filtered {
		merged := false
		for i := range dedup {
			if rectClose(dedup[i].rect, c.rect, 10) {
				if (c.native && !dedup[i].native) || (c.native == dedup[i].native && c.score > dedup[i].score) {
					dedup[i] = c
				}
				merged = true
				break
			}
		}
		if !merged {
			dedup = append(dedup, c)
		}
	}

	// Keep up to 8 genuinely distinct nesting scales via logarithmic area buckets.
	if len(dedup) > 8 {
		minA := math.Log(math.Max(1, dedup[0].rect.W*dedup[0].rect.H))
		maxA := math.Log(math.Max(1, dedup[len(dedup)-1].rect.W*dedup[len(dedup)-1].rect.H))
		const midBuckets = 6
		bestIdx := make([]int, midBuckets)
		for b := range bestIdx {
			bestIdx[b] = -1
		}
		span := math.Max(1e-6, maxA-minA)
		for i := 1; i < len(dedup)-1; i++ {
			a := math.Log(math.Max(1, dedup[i].rect.W*dedup[i].rect.H))
			b := clampInt(int(math.Floor((a-minA)/span*midBuckets)), 0, midBuckets-1)
			if bestIdx[b] < 0 || dedup[i].score > dedup[bestIdx[b]].score {
				bestIdx[b] = i
			}
		}
		kept := make([]snapCandidate, 0, 8)
		kept = append(kept, dedup[0])
		for _, idxPos := range bestIdx {
			if idxPos > 0 {
				kept = append(kept, dedup[idxPos])
			}
		}
		kept = append(kept, dedup[len(dedup)-1])
		dedup = kept
	}

	// Perform 1px full-resolution edge refinement ONLY on the final <= 8 boxes.
	out := make([]doc.Rect, len(dedup))
	for i, c := range dedup {
		if c.hasGrd && full != nil && idx.ds > 1 {
			out[i] = idx.gridToDIP(c.grid[0], c.grid[1], c.grid[2], c.grid[3], full)
		} else {
			out[i] = c.rect
		}
	}
	return out
}

type wallSeg struct {
	pos      int
	spanMin  int
	spanMax  int
	isBorder bool
}

func (idx *snapIndex) detectVisualBoxes(cx, cy int, nativeL, nativeR, nativeT, nativeB []int) []snapCandidate {
	minVRun := max(14, idx.h/36)
	minHRun := max(14, idx.w/36)

	lefts := idx.findVerticalWalls(cx, cy, -1, minVRun, nativeL)
	rights := idx.findVerticalWalls(cx, cy, +1, minVRun, nativeR)
	tops := idx.findHorizontalWalls(cx, cy, -1, minHRun, nativeT)
	bottoms := idx.findHorizontalWalls(cx, cy, +1, minHRun, nativeB)

	minBoxW := max(10, int(math.Ceil(20.0*float64(idx.w)/idx.dipW)))
	minBoxH := max(10, int(math.Ceil(20.0*float64(idx.h)/idx.dipH)))

	const (
		minSide      = 0.68
		minEnd       = 0.60
		minAvg       = 0.76
		maxRawBoxes  = 256
		maxSidesEach = 8
	)

	sx := idx.dipW / float64(idx.crop.Dx())
	sy := idx.dipH / float64(idx.crop.Dy())

	var out []snapCandidate
	for _, l := range lefts {
		for _, r := range rights {
			bw := r.pos - l.pos
			if bw < minBoxW {
				continue
			}
			type hHit struct {
				w   wallSeg
				sup float64
			}
			var goodT, goodB []hHit
			for _, t := range tops {
				sup, endsOK := idx.hSupportWithEnds(t.pos, l.pos, r.pos, minEnd)
				if endsOK && sup >= minSide {
					goodT = append(goodT, hHit{t, sup})
					if len(goodT) >= maxSidesEach {
						break
					}
				}
			}
			if len(goodT) == 0 {
				continue
			}
			for _, b := range bottoms {
				sup, endsOK := idx.hSupportWithEnds(b.pos, l.pos, r.pos, minEnd)
				if endsOK && sup >= minSide {
					goodB = append(goodB, hHit{b, sup})
					if len(goodB) >= maxSidesEach {
						break
					}
				}
			}
			if len(goodB) == 0 {
				continue
			}
			for _, th := range goodT {
				for _, bh := range goodB {
					boxH := bh.w.pos - th.w.pos
					if boxH < minBoxH {
						continue
					}
					if l.isBorder && r.isBorder && th.w.isBorder && bh.w.isBorder {
						continue
					}
					ls, lEnds := idx.vSupportWithEnds(l.pos, th.w.pos, bh.w.pos, minEnd)
					if !lEnds || ls < minSide {
						continue
					}
					rs, rEnds := idx.vSupportWithEnds(r.pos, th.w.pos, bh.w.pos, minEnd)
					if !rEnds || rs < minSide {
						continue
					}
					avg := (ls + rs + th.sup + bh.sup) / 4
					if avg < minAvg {
						continue
					}
					realEdges := 0
					if !l.isBorder {
						realEdges++
					}
					if !r.isBorder {
						realEdges++
					}
					if !th.w.isBorder {
						realEdges++
					}
					if !bh.w.isBorder {
						realEdges++
					}
					if realEdges < 2 {
						continue
					}
					score := avg + idx.boxEdgeStrength(l.pos, th.w.pos, r.pos, bh.w.pos)*0.25
					if realEdges == 4 {
						score += 0.15
					}
					pxL := l.pos * idx.ds
					pxT := th.w.pos * idx.ds
					pxR := min(idx.crop.Dx(), (r.pos+1)*idx.ds)
					pxB := min(idx.crop.Dy(), (bh.w.pos+1)*idx.ds)
					if r.isBorder {
						pxR = idx.crop.Dx()
					}
					if bh.w.isBorder {
						pxB = idx.crop.Dy()
					}
					x0 := clamp(float64(pxL)*sx, 0, idx.dipW)
					y0 := clamp(float64(pxT)*sy, 0, idx.dipH)
					x1 := clamp(float64(pxR)*sx, x0, idx.dipW)
					y1 := clamp(float64(pxB)*sy, y0, idx.dipH)
					out = append(out, snapCandidate{
						rect:   doc.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0},
						grid:   [4]int{l.pos, th.w.pos, r.pos, bh.w.pos},
						hasGrd: true,
						score:  score,
					})
					if len(out) >= maxRawBoxes {
						return out
					}
				}
			}
		}
	}
	return out
}

func (idx *snapIndex) findVerticalWalls(cx, cy, dir, minRun int, extra []int) []wallSeg {
	var walls []wallSeg
	seen := make([]bool, idx.w)
	add := func(seg wallSeg) {
		if seg.pos >= 0 && seg.pos < idx.w && !seen[seg.pos] {
			seen[seg.pos] = true
			walls = append(walls, seg)
		}
	}
	for _, x := range extra {
		y0, y1 := idx.vSpanAround(x, cy)
		add(wallSeg{pos: x, spanMin: y0, spanMax: y1, isBorder: x == 0 || x == idx.w-1})
	}
	const maxWalls = 12
	lastWall := -100
	var scanned []wallSeg
	for x := cx + dir; x > 0 && x < idx.w-1; x += dir {
		if !idx.vHit(x, cy) {
			continue
		}
		y0, y1 := idx.vSpanAround(x, cy)
		if y1-y0+1 >= minRun {
			if absInt(x-lastWall) <= 3 {
				if len(scanned) > 0 && (y1-y0) > (scanned[len(scanned)-1].spanMax-scanned[len(scanned)-1].spanMin) {
					scanned[len(scanned)-1] = wallSeg{pos: x, spanMin: y0, spanMax: y1}
					lastWall = x
				}
				continue
			}
			lastWall = x
			scanned = append(scanned, wallSeg{pos: x, spanMin: y0, spanMax: y1})
		}
	}
	for _, seg := range pickRepresentativeWalls(scanned, maxWalls-len(walls)-1) {
		add(seg)
	}
	if dir < 0 {
		add(wallSeg{pos: 0, spanMin: 0, spanMax: idx.h - 1, isBorder: true})
	} else {
		add(wallSeg{pos: idx.w - 1, spanMin: 0, spanMax: idx.h - 1, isBorder: true})
	}
	return walls
}

func (idx *snapIndex) findHorizontalWalls(cx, cy, dir, minRun int, extra []int) []wallSeg {
	var walls []wallSeg
	seen := make([]bool, idx.h)
	add := func(seg wallSeg) {
		if seg.pos >= 0 && seg.pos < idx.h && !seen[seg.pos] {
			seen[seg.pos] = true
			walls = append(walls, seg)
		}
	}
	for _, y := range extra {
		x0, x1 := idx.hSpanAround(cx, y)
		add(wallSeg{pos: y, spanMin: x0, spanMax: x1, isBorder: y == 0 || y == idx.h-1})
	}
	const maxWalls = 12
	lastWall := -100
	var scanned []wallSeg
	for y := cy + dir; y > 0 && y < idx.h-1; y += dir {
		if !idx.hHit(cx, y) {
			continue
		}
		x0, x1 := idx.hSpanAround(cx, y)
		if x1-x0+1 >= minRun {
			if absInt(y-lastWall) <= 3 {
				if len(scanned) > 0 && (x1-x0) > (scanned[len(scanned)-1].spanMax-scanned[len(scanned)-1].spanMin) {
					scanned[len(scanned)-1] = wallSeg{pos: y, spanMin: x0, spanMax: x1}
					lastWall = y
				}
				continue
			}
			lastWall = y
			scanned = append(scanned, wallSeg{pos: y, spanMin: x0, spanMax: x1})
		}
	}
	for _, seg := range pickRepresentativeWalls(scanned, maxWalls-len(walls)-1) {
		add(seg)
	}
	if dir < 0 {
		add(wallSeg{pos: 0, spanMin: 0, spanMax: idx.w - 1, isBorder: true})
	} else {
		add(wallSeg{pos: idx.h - 1, spanMin: 0, spanMax: idx.w - 1, isBorder: true})
	}
	return walls
}

// pickRepresentativeWalls preserves both the nearest inner walls (elements
// right around the cursor) and the longest structural walls (panels/windows)
// when a busy screen has more than limit walls along one ray.
func pickRepresentativeWalls(scanned []wallSeg, limit int) []wallSeg {
	if limit <= 0 || len(scanned) <= limit {
		return scanned
	}
	chosen := make([]bool, len(scanned))
	nearCount := min(limit/2, len(scanned))
	for i := range nearCount {
		chosen[i] = true
	}
	chosen[len(scanned)-1] = true
	remaining := limit - nearCount - 1
	if remaining > 0 {
		type ranked struct {
			idx int
			len int
		}
		var rest []ranked
		for i := nearCount; i < len(scanned)-1; i++ {
			rest = append(rest, ranked{i, scanned[i].spanMax - scanned[i].spanMin})
		}
		sort.SliceStable(rest, func(i, j int) bool { return rest[i].len > rest[j].len })
		for i := 0; i < remaining && i < len(rest); i++ {
			chosen[rest[i].idx] = true
		}
	}
	out := make([]wallSeg, 0, limit)
	for i, ok := range chosen {
		if ok {
			out = append(out, scanned[i])
		}
	}
	return out
}

func (idx *snapIndex) vHit(x, y int) bool {
	row := y * idx.w
	if idx.vRaw[row+x] != 0 {
		return true
	}
	if x > 0 && idx.vRaw[row+x-1] != 0 {
		return true
	}
	if x+1 < idx.w && idx.vRaw[row+x+1] != 0 {
		return true
	}
	return false
}

func (idx *snapIndex) hHit(x, y int) bool {
	if idx.hRaw[y*idx.w+x] != 0 {
		return true
	}
	if y > 0 && idx.hRaw[(y-1)*idx.w+x] != 0 {
		return true
	}
	if y+1 < idx.h && idx.hRaw[(y+1)*idx.w+x] != 0 {
		return true
	}
	return false
}

func (idx *snapIndex) vSpanAround(x, cy int) (int, int) {
	up, gap := cy, 0
	for y := cy - 1; y >= 0; y-- {
		if idx.vHit(x, y) {
			up = y
			gap = 0
		} else {
			gap++
			if gap > 2 {
				break
			}
		}
	}
	dn, gap := cy, 0
	for y := cy + 1; y < idx.h; y++ {
		if idx.vHit(x, y) {
			dn = y
			gap = 0
		} else {
			gap++
			if gap > 2 {
				break
			}
		}
	}
	return up, dn
}

func (idx *snapIndex) hSpanAround(cx, y int) (int, int) {
	left, gap := cx, 0
	for x := cx - 1; x >= 0; x-- {
		if idx.hHit(x, y) {
			left = x
			gap = 0
		} else {
			gap++
			if gap > 2 {
				break
			}
		}
	}
	right, gap := cx, 0
	for x := cx + 1; x < idx.w; x++ {
		if idx.hHit(x, y) {
			right = x
			gap = 0
		} else {
			gap++
			if gap > 2 {
				break
			}
		}
	}
	return left, right
}

// hSupportWithEnds returns the horizontal edge coverage along row y in [l, r]
// (insetting rounded corners) and verifies that BOTH end segments near l and r
// are supported.
func (idx *snapIndex) hSupportWithEnds(y, l, r int, minEnd float64) (float64, bool) {
	if y <= 0 || y >= idx.h-1 {
		return 1.0, true
	}
	span := r - l
	if span <= 0 {
		return 0, false
	}
	inset := min(max(8, 22/idx.ds), span/6)
	x0 := clampInt(l+inset, 0, idx.w-1)
	x1 := clampInt(r-inset, x0+1, idx.w)
	base := y * (idx.w + 1)
	effSpan := x1 - x0
	sup := float64(idx.hPref[base+x1]-idx.hPref[base+x0]) / float64(effSpan)
	endLen := min(max(6, 20/idx.ds), max(1, effSpan/3))
	leftEnd := float64(idx.hPref[base+x0+endLen]-idx.hPref[base+x0]) / float64(endLen)
	rightEnd := float64(idx.hPref[base+x1]-idx.hPref[base+x1-endLen]) / float64(endLen)
	return sup, leftEnd >= minEnd && rightEnd >= minEnd
}

// vSupportWithEnds returns the vertical edge coverage along col x in [t, b]
// and verifies that BOTH end segments near t and b are supported.
func (idx *snapIndex) vSupportWithEnds(x, t, b int, minEnd float64) (float64, bool) {
	if x <= 0 || x >= idx.w-1 {
		return 1.0, true
	}
	span := b - t
	if span <= 0 {
		return 0, false
	}
	inset := min(max(8, 22/idx.ds), span/6)
	y0 := clampInt(t+inset, 0, idx.h-1)
	y1 := clampInt(b-inset, y0+1, idx.h)
	base := x * (idx.h + 1)
	effSpan := y1 - y0
	sup := float64(idx.vPref[base+y1]-idx.vPref[base+y0]) / float64(effSpan)
	endLen := min(max(6, 20/idx.ds), max(1, effSpan/3))
	topEnd := float64(idx.vPref[base+y0+endLen]-idx.vPref[base+y0]) / float64(endLen)
	botEnd := float64(idx.vPref[base+y1]-idx.vPref[base+y1-endLen]) / float64(endLen)
	return sup, topEnd >= minEnd && botEnd >= minEnd
}

func (idx *snapIndex) gridToDIP(l, t, r, b int, full *image.RGBA) doc.Rect {
	pxL := l * idx.ds
	pxT := t * idx.ds
	pxR := min(idx.crop.Dx(), (r+1)*idx.ds)
	pxB := min(idx.crop.Dy(), (b+1)*idx.ds)
	if r == idx.w-1 {
		pxR = idx.crop.Dx()
	}
	if b == idx.h-1 {
		pxB = idx.crop.Dy()
	}
	if full != nil && idx.ds > 1 {
		if l > 0 {
			pxL = refineVerticalEdge(full, idx.crop, pxL, pxT, pxB, idx.ds)
		}
		if r < idx.w-1 {
			pxR = refineVerticalEdge(full, idx.crop, pxR, pxT, pxB, idx.ds)
		}
		if t > 0 {
			pxT = refineHorizontalEdge(full, idx.crop, pxT, pxL, pxR, idx.ds)
		}
		if b < idx.h-1 {
			pxB = refineHorizontalEdge(full, idx.crop, pxB, pxL, pxR, idx.ds)
		}
	}
	sx := idx.dipW / float64(idx.crop.Dx())
	sy := idx.dipH / float64(idx.crop.Dy())
	x0 := clamp(float64(pxL)*sx, 0, idx.dipW)
	y0 := clamp(float64(pxT)*sy, 0, idx.dipH)
	x1 := clamp(float64(pxR)*sx, x0, idx.dipW)
	y1 := clamp(float64(pxB)*sy, y0, idx.dipH)
	return doc.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func refineVerticalEdge(full *image.RGBA, crop image.Rectangle, px, y0, y1, radius int) int {
	cw, ch := crop.Dx(), crop.Dy()
	yStart := clampInt(y0+(y1-y0)/5, 0, ch-1)
	yEnd := clampInt(y1-(y1-y0)/5, yStart+1, ch)
	step := max(1, (yEnd-yStart)/24)
	bestX, bestScore := px, -1
	for x := max(1, px-radius); x <= min(cw-1, px+radius); x++ {
		score := 0
		sx := crop.Min.X + x - full.Rect.Min.X
		for y := yStart; y < yEnd; y += step {
			off := (crop.Min.Y+y-full.Rect.Min.Y)*full.Stride + sx*4
			score += maxAbs3(
				int(full.Pix[off])-int(full.Pix[off-4]),
				int(full.Pix[off+1])-int(full.Pix[off-3]),
				int(full.Pix[off+2])-int(full.Pix[off-2]),
			)
		}
		if score > bestScore {
			bestScore = score
			bestX = x
		}
	}
	return bestX
}

func refineHorizontalEdge(full *image.RGBA, crop image.Rectangle, py, x0, x1, radius int) int {
	cw, ch := crop.Dx(), crop.Dy()
	xStart := clampInt(x0+(x1-x0)/5, 0, cw-1)
	xEnd := clampInt(x1-(x1-x0)/5, xStart+1, cw)
	step := max(1, (xEnd-xStart)/24)
	bestY, bestScore := py, -1
	for y := max(1, py-radius); y <= min(ch-1, py+radius); y++ {
		score := 0
		sy := crop.Min.Y + y - full.Rect.Min.Y
		rowCur := full.Pix[sy*full.Stride:]
		rowPrev := full.Pix[(sy-1)*full.Stride:]
		for x := xStart; x < xEnd; x += step {
			o := (crop.Min.X + x - full.Rect.Min.X) * 4
			score += maxAbs3(
				int(rowCur[o])-int(rowPrev[o]),
				int(rowCur[o+1])-int(rowPrev[o+1]),
				int(rowCur[o+2])-int(rowPrev[o+2]),
			)
		}
		if score > bestScore {
			bestScore = score
			bestY = y
		}
	}
	return bestY
}

func (idx *snapIndex) boxEdgeStrength(l, t, r, b int) float64 {
	const samples = 8
	var sum, count int
	sampleH := func(y int) {
		if y <= 0 || y >= idx.h-1 || r <= l+2 {
			return
		}
		for i := 1; i <= samples; i++ {
			x := l + (r-l)*i/(samples+1)
			v := int(idx.hRaw[y*idx.w+x])
			if y > 0 {
				v = max(v, int(idx.hRaw[(y-1)*idx.w+x]))
			}
			if y+1 < idx.h {
				v = max(v, int(idx.hRaw[(y+1)*idx.w+x]))
			}
			sum += v
			count++
		}
	}
	sampleV := func(x int) {
		if x <= 0 || x >= idx.w-1 || b <= t+2 {
			return
		}
		for i := 1; i <= samples; i++ {
			y := t + (b-t)*i/(samples+1)
			v := int(idx.vRaw[y*idx.w+x])
			if x > 0 {
				v = max(v, int(idx.vRaw[y*idx.w+x-1]))
			}
			if x+1 < idx.w {
				v = max(v, int(idx.vRaw[y*idx.w+x+1]))
			}
			sum += v
			count++
		}
	}
	sampleH(t)
	sampleH(b)
	sampleV(l)
	sampleV(r)
	if count == 0 {
		return 0
	}
	return math.Min(1, float64(sum)/float64(count)/96.0)
}

// SnapX snaps a dragged vertical edge near dipX (spanning [y0, y1]) to the
// closest native window border or strong vertical UI wall within radiusDIP.
func (idx *snapIndex) SnapX(dipX, y0, y1, radiusDIP float64, full *image.RGBA) float64 {
	if idx == nil || idx.dipW <= 0 || radiusDIP <= 0 {
		return dipX
	}
	bestX, bestDist := dipX, radiusDIP+0.001
	for _, nr := range idx.nativeRects {
		if nr.Y+nr.H < y0-radiusDIP || nr.Y > y1+radiusDIP {
			continue
		}
		for _, edge := range [2]float64{nr.X, nr.X + nr.W} {
			if d := math.Abs(edge - dipX); d < bestDist {
				bestDist, bestX = d, edge
			}
		}
	}
	if bestDist <= radiusDIP {
		return clamp(bestX, 0, idx.dipW)
	}
	cx := clampInt(int(math.Round(dipX*float64(idx.w)/idx.dipW)), 0, idx.w-1)
	cy := clampInt(int(math.Round(((y0+y1)/2)*float64(idx.h)/idx.dipH)), 0, idx.h-1)
	radGrid := max(1, int(math.Ceil(radiusDIP*float64(idx.w)/idx.dipW)))
	minRun := max(14, idx.h/36)
	sx := idx.dipW / float64(idx.crop.Dx())
	for gx := max(1, cx-radGrid); gx <= min(idx.w-2, cx+radGrid); gx++ {
		if idx.vRaw[cy*idx.w+gx] == 0 {
			continue
		}
		s0, s1 := idx.vSpanAround(gx, cy)
		if s1-s0+1 < minRun {
			continue
		}
		px := gx * idx.ds
		if full != nil && idx.ds > 1 {
			px = refineVerticalEdge(full, idx.crop, px, s0*idx.ds, (s1+1)*idx.ds, idx.ds)
		}
		edge := float64(px) * sx
		if d := math.Abs(edge - dipX); d < bestDist {
			bestDist, bestX = d, edge
		}
	}
	return clamp(bestX, 0, idx.dipW)
}

// SnapY snaps a dragged horizontal edge near dipY (spanning [x0, x1]) to the
// closest native window border or strong horizontal UI wall within radiusDIP.
func (idx *snapIndex) SnapY(dipY, x0, x1, radiusDIP float64, full *image.RGBA) float64 {
	if idx == nil || idx.dipH <= 0 || radiusDIP <= 0 {
		return dipY
	}
	bestY, bestDist := dipY, radiusDIP+0.001
	for _, nr := range idx.nativeRects {
		if nr.X+nr.W < x0-radiusDIP || nr.X > x1+radiusDIP {
			continue
		}
		for _, edge := range [2]float64{nr.Y, nr.Y + nr.H} {
			if d := math.Abs(edge - dipY); d < bestDist {
				bestDist, bestY = d, edge
			}
		}
	}
	if bestDist <= radiusDIP {
		return clamp(bestY, 0, idx.dipH)
	}
	cy := clampInt(int(math.Round(dipY*float64(idx.h)/idx.dipH)), 0, idx.h-1)
	cx := clampInt(int(math.Round(((x0+x1)/2)*float64(idx.w)/idx.dipW)), 0, idx.w-1)
	radGrid := max(1, int(math.Ceil(radiusDIP*float64(idx.h)/idx.dipH)))
	minRun := max(14, idx.w/36)
	sy := idx.dipH / float64(idx.crop.Dy())
	for gy := max(1, cy-radGrid); gy <= min(idx.h-2, cy+radGrid); gy++ {
		if idx.hRaw[gy*idx.w+cx] == 0 {
			continue
		}
		s0, s1 := idx.hSpanAround(cx, gy)
		if s1-s0+1 < minRun {
			continue
		}
		py := gy * idx.ds
		if full != nil && idx.ds > 1 {
			py = refineHorizontalEdge(full, idx.crop, py, s0*idx.ds, (s1+1)*idx.ds, idx.ds)
		}
		edge := float64(py) * sy
		if d := math.Abs(edge - dipY); d < bestDist {
			bestDist, bestY = d, edge
		}
	}
	return clamp(bestY, 0, idx.dipH)
}

func rectClose(a, b doc.Rect, tol float64) bool {
	return math.Abs(a.X-b.X) <= tol &&
		math.Abs(a.Y-b.Y) <= tol &&
		math.Abs((a.X+a.W)-(b.X+b.W)) <= tol &&
		math.Abs((a.Y+a.H)-(b.Y+b.H)) <= tol
}

func rectContains(outer, inner doc.Rect, tol float64) bool {
	return inner.X >= outer.X-tol &&
		inner.Y >= outer.Y-tol &&
		inner.X+inner.W <= outer.X+outer.W+tol &&
		inner.Y+inner.H <= outer.Y+outer.H+tol
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
