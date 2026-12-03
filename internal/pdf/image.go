package pdf

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // register the GIF decoder with image.Decode
	"image/jpeg"
	_ "image/png" // register the PNG decoder with image.Decode
	"math"
)

// ImageOptions controls how an image is stored.
type ImageOptions struct {
	Gray        bool // convert to grayscale
	JPEGQuality int  // 1-100 for re-encoded JPEGs; 0 means 94
	// MaxWidth and MaxHeight downscale larger images, preserving the aspect
	// ratio; 0 means no limit.
	MaxWidth, MaxHeight int
}

// Image is an image XObject registered with a document.
type Image struct {
	resource

	Width, Height int // original pixel size, before any downscale

	doc   *Document // the document it was added to
	w, h  int       // stored pixel size
	gray  bool      // one sample per pixel instead of three
	jpeg  []byte    // DCT-encoded data, or nil
	pix   []byte    // Flate-compressed samples when jpeg is nil
	alpha []byte    // Flate-compressed soft mask samples, nil when fully opaque
}

type imageKey struct {
	sum  [sha256.Size]byte
	opts ImageOptions
}

// DefaultMaxImagePixels is the default limit on the pixel count of one
// image (see SetImageLimits).
const DefaultMaxImagePixels = 50_000_000

// DefaultMaxDecodedPixels is the default limit on the pixels decoded for one
// document in total (see SetImageLimits).
const DefaultMaxDecodedPixels = 4 * DefaultMaxImagePixels

// ErrImageBudget is returned by AddImage when decoding the image would take
// the pixels decoded for the document past the total set with
// SetImageLimits.
var ErrImageBudget = errors.New("pdf: image: document image pixel budget exceeded")

// ErrImageDimensions is returned by AddImage for an image with no pixels
// or more than the per-image limit; the message goes on with the size.
var ErrImageDimensions = errors.New("pdf: image: unsupported dimensions")

// ErrEmptyImage is returned by AddImage when the decoded image is empty.
var ErrEmptyImage = errors.New("pdf: image: empty image")

// SetImageLimits bounds the memory and time images may take. An image with
// more than perImage pixels is rejected (0 means DefaultMaxImagePixels), and
// once the images decoded for the document add up to more than total pixels
// AddImage fails with ErrImageBudget (0 means DefaultMaxDecodedPixels, a
// negative value no total limit). JPEG data embedded without decoding does
// not count towards the total.
func (d *Document) SetImageLimits(perImage, total int64) {
	d.maxImagePixels, d.maxDecodedPixels = perImage, total
}

// ImageBudgetExceeded reports whether AddImage has failed with
// ErrImageBudget.
func (d *Document) ImageBudgetExceeded() bool { return d.imageBudgetHit }

// ImageSize returns the pixel dimensions of a PNG, JPEG or GIF by reading
// only its header.
func ImageSize(data []byte) (w, h int, err error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, fmt.Errorf("pdf: image: %w", err)
	}
	return cfg.Width, cfg.Height, nil
}

// AddImage registers a PNG, JPEG or GIF (first frame) image. Adding the same
// data with the same options again returns the same *Image.
func (d *Document) AddImage(data []byte, o ImageOptions) (*Image, error) {
	o = d.imageOptions(o)
	key := imageKey{sha256.Sum256(data), o}
	if img := d.images.get(key); img != nil {
		return img, nil
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("pdf: image: %w", err)
	}
	pixels, err := d.checkImageSize(cfg)
	if err != nil {
		return nil, err
	}
	img := &Image{Width: cfg.Width, Height: cfg.Height, doc: d}
	img.w, img.h = fit(cfg.Width, cfg.Height, o.MaxWidth, o.MaxHeight)
	resize := img.w != cfg.Width || img.h != cfg.Height

	// Go only decodes 8-bit baseline and progressive JPEGs, so a successful
	// DecodeConfig with a gray or YCbCr model means the data can be embedded
	// untouched. CMYK JPEGs are converted.
	if !resize && embeddableJPEG(cfg, format, o.Gray) {
		img.jpeg, img.gray = bytes.Clone(data), cfg.ColorModel == color.GrayModel
	} else if err := d.decodeImage(img, data, format, pixels, o); err != nil {
		return nil, err
	}

	d.register(&img.resource, resXObject)
	d.images.add(key, img)
	return img, nil
}

// embeddableJPEG reports whether an image with header cfg is a JPEG whose
// data can be embedded as it is: gray, or YCbCr when not converting to gray.
func embeddableJPEG(cfg image.Config, format string, toGray bool) bool {
	if format != "jpeg" {
		return false
	}
	return cfg.ColorModel == color.GrayModel || (cfg.ColorModel == color.YCbCrModel && !toGray)
}

// imageOptions returns o with the document's grayscale setting applied and
// its values normalized.
func (d *Document) imageOptions(o ImageOptions) ImageOptions {
	o.Gray = o.Gray || d.gray
	if o.JPEGQuality <= 0 || o.JPEGQuality > 100 {
		o.JPEGQuality = 94
	}
	o.MaxWidth, o.MaxHeight = max(o.MaxWidth, 0), max(o.MaxHeight, 0)
	return o
}

// checkImageSize returns the pixel count of an image with header cfg, or an
// error if it has no pixels or more than the per-image limit.
func (d *Document) checkImageSize(cfg image.Config) (int64, error) {
	limit := d.maxImagePixels
	if limit <= 0 {
		limit = DefaultMaxImagePixels
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if cfg.Width <= 0 || cfg.Height <= 0 || pixels > limit {
		return 0, fmt.Errorf("%w %dx%d (limit %d pixels)", ErrImageDimensions, cfg.Width, cfg.Height, limit)
	}
	return pixels, nil
}

// decodeImage decodes and stores an image of the given pixel count, charging
// it to the document's pixel budget.
func (d *Document) decodeImage(img *Image, data []byte, format string, pixels int64, o ImageOptions) error {
	limit := d.maxDecodedPixels
	if limit == 0 {
		limit = DefaultMaxDecodedPixels
	}
	if limit > 0 && d.decodedPixels+pixels > limit {
		d.imageBudgetHit = true
		return ErrImageBudget
	}
	d.decodedPixels += pixels
	return img.encode(data, format, o)
}

// fit returns the size w×h scaled down to fit within the limits.
func fit(w, h, maxW, maxH int) (fw, fh int) {
	scale := 1.0
	if maxW > 0 && w > maxW {
		scale = float64(maxW) / float64(w)
	}
	if maxH > 0 && h > maxH {
		scale = math.Min(scale, float64(maxH)/float64(h))
	}
	if scale == 1 {
		return w, h
	}
	return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
}

// encode decodes the image and stores it as raw samples (plus a soft mask
// when it has transparency), or as a re-encoded JPEG if the source was an
// opaque JPEG.
func (img *Image) encode(data []byte, format string, o ImageOptions) error {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("pdf: image: %w", err)
	}
	rgba, err := img.toRGBA(src, o)
	if err != nil {
		return err
	}

	n := img.w * img.h
	opaque, allGray := scanPixels(rgba.Pix[:4*n])
	img.gray = o.Gray || allGray

	if format == "jpeg" && opaque {
		return img.encodeJPEG(rgba, n, o.JPEGQuality)
	}
	return img.storeSamples(rgba.Pix[:4*n], opaque)
}

// toRGBA returns the decoded image src in premultiplied RGBA at the stored
// size, downscaled if need be. image/draw has fast paths into RGBA for
// every decoder output type, and averaging must be premultiplied anyway.
func (img *Image) toRGBA(src image.Image, o ImageOptions) (*image.RGBA, error) {
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, ErrEmptyImage
	}
	if b.Dx() != img.Width || b.Dy() != img.Height {
		// The decoded frame differs from the size in the header (a GIF whose
		// first frame is smaller than its logical screen): trust the pixels.
		img.Width, img.Height = b.Dx(), b.Dy()
		img.w, img.h = fit(img.Width, img.Height, o.MaxWidth, o.MaxHeight)
	}
	rgba, ok := src.(*image.RGBA)
	if !ok || b.Min != (image.Point{}) || rgba.Stride != 4*b.Dx() {
		rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	}
	if img.w != b.Dx() || img.h != b.Dy() {
		rgba = downscale(rgba, img.w, img.h)
	}
	return rgba, nil
}

// scanPixels reports whether all the RGBA pixels in pix are opaque and
// whether all are gray.
func scanPixels(pix []byte) (opaque, allGray bool) {
	opaque, allGray = true, true
	for i := 0; i < len(pix); i += 4 {
		px := pix[i : i+4 : i+4]
		if px[3] != 0xFF {
			opaque = false
		}
		if px[0] != px[1] || px[1] != px[2] {
			allGray = false
		}
	}
	return opaque, allGray
}

// encodeJPEG stores the n opaque pixels of rgba as a JPEG.
func (img *Image) encodeJPEG(rgba *image.RGBA, n, quality int) error {
	var buf bytes.Buffer
	var out image.Image = rgba
	if img.gray {
		g := image.NewGray(rgba.Bounds())
		for i := range n {
			g.Pix[i] = luminance(rgba.Pix[4*i], rgba.Pix[4*i+1], rgba.Pix[4*i+2])
		}
		out = g
	}
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: quality}); err != nil {
		return fmt.Errorf("pdf: image: %w", err)
	}
	img.jpeg = buf.Bytes()
	return nil
}

// storeSamples stores the premultiplied RGBA pixels in pix as gray or RGB
// samples, plus a soft mask unless they are opaque. Both are kept
// Flate-compressed, so retained memory follows the output size.
func (img *Image) storeSamples(pix []byte, opaque bool) error {
	n := len(pix) / 4
	samples := 3
	if img.gray {
		samples = 1
	}
	raw := make([]byte, samples*n)
	var alpha []byte
	if !opaque {
		alpha = make([]byte, n)
	}
	for i := range n {
		r, g, bl, a := pix[4*i], pix[4*i+1], pix[4*i+2], pix[4*i+3]
		if a != 0xFF {
			alpha[i] = a
			r, g, bl = unpremultiply(r, a), unpremultiply(g, a), unpremultiply(bl, a)
		} else if alpha != nil {
			alpha[i] = 0xFF
		}
		if img.gray {
			raw[i] = luminance(r, g, bl)
		} else {
			raw[3*i], raw[3*i+1], raw[3*i+2] = r, g, bl
		}
	}
	var err error
	if img.pix, err = deflated(raw); err != nil {
		return err
	}
	if alpha != nil {
		img.alpha, err = deflated(alpha)
	}
	return err
}

// deflated returns a Flate-compressed copy of data.
func deflated(data []byte) ([]byte, error) {
	buf, err := deflate(data)
	defer putBuf(buf)
	if err != nil {
		return nil, fmt.Errorf("pdf: image: %w", err)
	}
	return bytes.Clone(buf.Bytes()), nil
}

// unpremultiply undoes the premultiplication of component c by alpha a; a
// fully transparent pixel keeps its (zero) components.
func unpremultiply(c, a uint8) uint8 {
	if a == 0 {
		return c
	}
	return uint8((uint32(c)*0xFF + uint32(a)/2) / uint32(a))
}

func luminance(r, g, b uint8) uint8 {
	return uint8((299*uint32(r) + 587*uint32(g) + 114*uint32(b) + 500) / 1000)
}

// downscale shrinks a premultiplied image with a box filter: every
// destination pixel is the average of the source pixels it covers.
func downscale(src *image.RGBA, w, h int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0 := y * sh / h
		y1 := max(y0+1, min(sh, (y+1)*sh/h))
		for x := range w {
			x0 := x * sw / w
			x1 := max(x0+1, min(sw, (x+1)*sw/w))
			var r, g, b, a uint32
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride+4*x0 : sy*src.Stride+4*x1]
				for i := 0; i < len(row); i += 4 {
					r += uint32(row[i])
					g += uint32(row[i+1])
					b += uint32(row[i+2])
					a += uint32(row[i+3])
				}
			}
			cnt := uint32((y1 - y0) * (x1 - x0))
			o := dst.Pix[y*dst.Stride+4*x:]
			o[0] = uint8((r + cnt/2) / cnt)
			o[1] = uint8((g + cnt/2) / cnt)
			o[2] = uint8((b + cnt/2) / cnt)
			o[3] = uint8((a + cnt/2) / cnt)
		}
	}
	return dst
}

func (img *Image) write(w *pdfWriter) {
	img.id = w.alloc()
	cs := "/DeviceRGB"
	if img.gray {
		cs = "/DeviceGray"
	}
	dict := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8", img.w, img.h, cs)
	if img.jpeg != nil {
		w.stream(img.id, dict+" /Filter /DCTDecode", img.jpeg, false)
		return
	}
	if img.alpha != nil {
		maskID := w.alloc()
		mask := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8", img.w, img.h)
		w.stream(maskID, mask+" /Filter /FlateDecode", img.alpha, false)
		dict += " /SMask " + ref(maskID)
	}
	w.stream(img.id, dict+" /Filter /FlateDecode", img.pix, false)
}
