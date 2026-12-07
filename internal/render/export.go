package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"

	"github.com/egoist/mygo/ui"
	"github.com/gen2brain/webp"
	"github.com/wildalley/framely/internal/doc"
)

// Format is a format the editor exports to.
type Format string

const (
	PNG  Format = "png"
	JPEG Format = "jpeg"
	WebP Format = "webp"
)

// Formats lists the export formats in the order the menu shows them.
var Formats = []Format{PNG, JPEG, WebP}

// Label is the format's name as the menu shows it.
func (f Format) Label() string {
	switch f {
	case JPEG:
		return "JPEG"
	case WebP:
		return "WebP"
	}
	return "PNG"
}

// Extension is the file name extension of the format.
func (f Format) Extension() string {
	switch f {
	case JPEG:
		return "jpg"
	case WebP:
		return "webp"
	}
	return "png"
}

// Lossy reports whether the format takes a quality.
func (f Format) Lossy() bool { return f == JPEG || f == WebP }

// ErrMosaicUnavailable stops an export that would show what a mosaic hides.
var ErrMosaicUnavailable = errors.New("马赛克处理失败，已阻止导出以保护原图")

// Flatten draws the annotations over src at its full size. It builds bitmaps
// of its own, so it can run on any goroutine while the window draws.
func Flatten(src, mosaic *image.RGBA, list []doc.Annotation) (*image.RGBA, error) {
	return FlattenWithCorners(src, mosaic, list, 0)
}

// FlattenWithCorners clips both pixels and annotations, preserving alpha for
// PNG/WebP. JPEG encoding composites those transparent corners on white.
func FlattenWithCorners(src, mosaic *image.RGBA, list []doc.Annotation, ratio float64) (*image.RGBA, error) {
	return FlattenWithEffects(src, mosaic, nil, list, ratio)
}

// FlattenWithEffects is like FlattenWithCorners, reusing a precomputed blur
// image when provided instead of recomputing Gaussian blur on every export.
func FlattenWithEffects(src, mosaic, blur *image.RGBA, list []doc.Annotation, ratio float64) (*image.RGBA, error) {
	return FlattenRegionWithBlur(src, mosaic, blur, list, ratio, src.Bounds())
}

// FlattenRegion renders only the requested pixels while retaining the full
// scene's annotation and corner coordinates, including privacy masks.
func FlattenRegion(src, mosaic *image.RGBA, list []doc.Annotation, ratio float64, region image.Rectangle) (*image.RGBA, error) {
	return FlattenRegionWithBlur(src, mosaic, nil, list, ratio, region)
}

// FlattenRegionWithBlur renders only the requested pixels, reusing a
// precomputed blur image when available.
func FlattenRegionWithBlur(src, mosaic, blur *image.RGBA, list []doc.Annotation, ratio float64, region image.Rectangle) (*image.RGBA, error) {
	b := src.Bounds()
	region = region.Intersect(b)
	if region.Empty() {
		return nil, errors.New("识别选区为空")
	}
	needMosaic, needBlur := false, false
	for i := range list {
		if list[i].Type == doc.ToolMosaic {
			if list[i].Blur {
				needBlur = true
			} else {
				needMosaic = true
			}
		}
	}
	if needMosaic && mosaic == nil {
		return nil, ErrMosaicUnavailable
	}
	ratio = doc.ClampCornerRatio(ratio)
	if len(list) == 0 && ratio == 0 {
		if region == b {
			return src, nil
		}
		out := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
		draw.Draw(out, out.Bounds(), src, region.Min, draw.Src)
		return out, nil
	}
	s := &Scene{Image: ui.NewBitmap(src), Width: b.Dx(), Height: b.Dy(), Annotations: list, CornerRatio: ratio}
	if mosaic != nil {
		s.Mosaic = ui.NewBitmap(mosaic).Pixelated()
	}
	if needBlur {
		blurred := blur
		if blurred == nil {
			blurred = Blur(src)
		}
		if blurred == nil {
			return nil, ErrMosaicUnavailable
		}
		s.Blur = ui.NewBitmap(blurred)
	}
	out := ui.Render(func(c *ui.Context) {
		c.Root().Background(ui.Transparent)
		ui.Box(c).Size(float32(region.Dx()), float32(region.Dy())).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Transform(ui.Translation(r.X-float32(region.Min.X-b.Min.X), r.Y-float32(region.Min.Y-b.Min.Y)), 0, 0, func() { Draw(p, s) })
		})
	}, region.Dx(), region.Dy(), 1)
	if out == nil || out.Bounds().Dx() != region.Dx() || out.Bounds().Dy() != region.Dy() {
		return nil, errors.New("无法渲染导出图片")
	}
	return out, nil
}

// BeautifyPreset selects an optional decorative frame around exported screenshots.
type BeautifyPreset string

const (
	BeautifyNone   BeautifyPreset = ""
	BeautifyCloud  BeautifyPreset = "cloud"
	BeautifyMist   BeautifyPreset = "mist"
	BeautifySlate  BeautifyPreset = "slate"
	BeautifySunset BeautifyPreset = "sunset"
	BeautifyPaper  BeautifyPreset = "paper"
)

// BeautifyPresets lists all available beautify presets in UI display order.
var BeautifyPresets = []BeautifyPreset{
	BeautifyNone, BeautifyCloud, BeautifyMist, BeautifySlate, BeautifySunset, BeautifyPaper,
}

// BeautifyOptions configures decorative padding, backdrop gradient, rounded corners, and shadow.
type BeautifyOptions struct {
	Preset  BeautifyPreset
	Padding int
	Radius  float64
	Shadow  bool
}

// BeautifyPalette returns the start/end gradient colors and display label for p.
func BeautifyPalette(p BeautifyPreset) (color.RGBA, color.RGBA, string) {
	switch p {
	case BeautifyCloud:
		return color.RGBA{0xF4, 0xF5, 0xF8, 0xFF}, color.RGBA{0xE4, 0xE7, 0xEE, 0xFF}, "极简灰"
	case BeautifyMist:
		return color.RGBA{0xEE, 0xF4, 0xFC, 0xFF}, color.RGBA{0xD6, 0xE5, 0xFA, 0xFF}, "雾蓝"
	case BeautifySlate:
		return color.RGBA{0x2B, 0x2E, 0x35, 0xFF}, color.RGBA{0x17, 0x19, 0x1E, 0xFF}, "石墨"
	case BeautifySunset:
		return color.RGBA{0xFB, 0xEB, 0xE4, 0xFF}, color.RGBA{0xF2, 0xD8, 0xE6, 0xFF}, "暖粉"
	case BeautifyPaper:
		return color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}, color.RGBA{0xF7, 0xF8, 0xFA, 0xFF}, "纯白"
	default:
		return color.RGBA{}, color.RGBA{}, "无"
	}
}

// ApplyBeautify wraps img in a studio backdrop, padding, rounded card corners, and optional shadow.
func ApplyBeautify(img *image.RGBA, opts BeautifyOptions) *image.RGBA {
	if img == nil || opts.Preset == BeautifyNone || opts.Padding <= 0 {
		return img
	}
	pad := max(8, min(160, opts.Padding))
	srcW, srcH := img.Bounds().Dx(), img.Bounds().Dy()
	outW, outH := srcW+pad*2, srcH+pad*2
	c0, c1, _ := BeautifyPalette(opts.Preset)
	bg := image.NewRGBA(image.Rect(0, 0, outW, outH))
	denom := float64(max(1, outW+outH-2))
	for y := range outH {
		row := bg.Pix[y*bg.Stride:]
		for x := range outW {
			t := float64(x+y) / denom
			row[x*4] = uint8(float64(c0.R)*(1-t) + float64(c1.R)*t + 0.5)
			row[x*4+1] = uint8(float64(c0.G)*(1-t) + float64(c1.G)*t + 0.5)
			row[x*4+2] = uint8(float64(c0.B)*(1-t) + float64(c1.B)*t + 0.5)
			row[x*4+3] = 255
		}
	}
	radius := float32(max(0, min(opts.Radius, float64(min(srcW, srcH))/2)))
	bgBM := ui.NewBitmap(bg)
	fgBM := ui.NewBitmap(img)
	out := ui.Render(func(c *ui.Context) {
		c.Root().Background(ui.Transparent)
		ui.Box(c).Size(float32(outW), float32(outH)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Image(bgBM, r, ui.FillBox)
			card := ui.Rect{X: r.X + float32(pad), Y: r.Y + float32(pad), W: float32(srcW), H: float32(srcH)}
			if opts.Shadow {
				for i, a := range []float32{0.04, 0.06, 0.09, 0.12} {
					spread := float32(14 - i*3)
					dy := float32(10 - i*2)
					sh := ui.Rect{X: card.X - spread/2, Y: card.Y + dy - spread/3, W: card.W + spread, H: card.H + spread}
					p.Fill(sh, ui.RGBA(0, 0, 0, a), radius+spread/3)
				}
			}
			p.Clip(card, radius, func() {
				p.Image(fgBM, card, ui.FillBox)
			})
			borderAlpha := float32(0.08)
			if opts.Preset == BeautifySlate {
				borderAlpha = 0.14
				p.Stroke(card, ui.RGBA(255, 255, 255, borderAlpha), radius, 1)
			} else {
				p.Stroke(card, ui.RGBA(0, 0, 0, borderAlpha), radius, 1)
			}
		})
	}, outW, outH, 1)
	if out == nil || out.Bounds().Dx() != outW || out.Bounds().Dy() != outH {
		return img
	}
	return out
}

// EncodeFastPNGContext encodes img as a PNG with BestSpeed compression for
// latency-sensitive clipboard copies where file size is secondary.
func EncodeFastPNGContext(ctx context.Context, img *image.RGBA) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img == nil || img.Bounds().Empty() {
		return nil, errors.New("无法编码空图片")
	}
	var buf bytes.Buffer
	out := contextWriter{ctx, &buf}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(out, img); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Encode encodes img in format; quality, from 0 to 1, applies to lossy ones.
func Encode(img *image.RGBA, format Format, quality float64) ([]byte, error) {
	return EncodeContext(context.Background(), img, format, quality)
}

// EncodeContext stops producing output when its image window is closed.
func EncodeContext(ctx context.Context, img *image.RGBA, format Format, quality float64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img == nil || img.Bounds().Empty() {
		return nil, errors.New("无法编码空图片")
	}
	var buf bytes.Buffer
	out := contextWriter{ctx, &buf}
	switch format {
	case JPEG:
		// JPEG has no alpha channel: put the image on white, as the web
		// editor did, so transparent pixels do not turn black.
		flat := image.NewRGBA(img.Bounds())
		draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
		q := int(quality*100 + 0.5)
		if err := jpeg.Encode(out, flat, &jpeg.Options{Quality: max(1, min(100, q))}); err != nil {
			return nil, err
		}
	case WebP:
		// libwebp expects straight alpha and the portable backend expects
		// tightly packed rows. Normalize both, including cropped subimages.
		straight := image.NewNRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
		draw.Draw(straight, straight.Bounds(), img, img.Bounds().Min, draw.Src)
		q := max(1, min(100, int(quality*100+0.5)))
		err := webp.Encode(out, straight, webp.Options{Quality: q, Method: webp.DefaultMethod})
		// The native backend may replace a writer error with ErrEncode.
		if cancelErr := ctx.Err(); cancelErr != nil {
			return nil, cancelErr
		}
		if err != nil {
			return nil, err
		}
	case PNG:
		enc := png.Encoder{CompressionLevel: png.DefaultCompression}
		if err := enc.Encode(out, img); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("不支持的图片格式: %q", format)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type contextWriter struct {
	ctx context.Context
	buf *bytes.Buffer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.buf.Write(p)
}
