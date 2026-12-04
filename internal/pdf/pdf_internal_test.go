package pdf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- a small PDF reader used to validate output ----

type pdfObj struct {
	dict   string // everything before the stream (or the whole body)
	stream []byte // raw (still encoded) stream data, nil if not a stream
}

type parsedPDF struct {
	objs    map[int]pdfObj
	trailer string
}

var (
	refRe    = regexp.MustCompile(`(\d+) 0 R`)
	lengthRe = regexp.MustCompile(`/Length (\d+)`)
)

// parsePDF checks the file structure strictly: header, xref offsets, object
// framing, stream lengths, trailer, and that every reference resolves.
func parsePDF(t *testing.T, data []byte) *parsedPDF {
	t.Helper()
	require.True(t, (bytes.HasPrefix(data, []byte("%PDF-1.4\n%")) || bytes.HasPrefix(data, []byte("%PDF-1.7\n%"))) && data[10] >= 0x80, "bad header %q", data[:min(20, len(data))])
	require.True(t, bytes.HasSuffix(data, []byte("\n%%EOF\n")), "missing EOF marker")
	i := bytes.LastIndex(data, []byte("startxref\n"))
	require.GreaterOrEqual(t, i, 0, "no startxref")
	xrefOff, err := strconv.Atoi(strings.TrimSpace(string(data[i+10 : len(data)-7])))
	require.NoError(t, err, "bad startxref")
	require.Less(t, xrefOff, len(data), "bad startxref")
	xref := data[xrefOff:]
	var size int
	_, err = fmt.Sscanf(string(xref[:min(40, len(xref))]), "xref\n0 %d\n", &size)
	require.NoError(t, err, "bad xref header")
	entries := xref[bytes.IndexByte(xref[5:], '\n')+6:]
	require.GreaterOrEqual(t, len(entries), 20*size, "xref table truncated")
	require.Equal(t, "0000000000 65535 f \n", string(entries[:20]), "bad free entry")
	p := &parsedPDF{objs: map[int]pdfObj{}}
	offsets := map[int]int{}
	for n := 1; n < size; n++ {
		e := string(entries[20*n : 20*n+20])
		require.True(t, len(e) == 20 && e[10:] == " 00000 n \n", "bad xref entry %d: %q", n, e)
		off, err := strconv.Atoi(e[:10])
		require.NoError(t, err, "bad xref offset %q", e)
		head := fmt.Sprintf("%d 0 obj\n", n)
		require.True(t, off+len(head) <= len(data) && string(data[off:off+len(head)]) == head, "xref entry %d points at %q", n, data[off:min(off+20, len(data))])
		offsets[n] = off
		body := data[off+len(head):]
		var obj pdfObj
		if s := bytes.Index(body, []byte(">>\nstream\n")); s >= 0 && s < bytes.Index(body, []byte("endobj")) {
			obj.dict = string(body[:s+2])
			m := lengthRe.FindStringSubmatch(obj.dict)
			require.NotNil(t, m, "object %d: stream without /Length", n)
			length, _ := strconv.Atoi(m[1])
			start := s + 10
			require.True(t, start+length+18 <= len(body) && string(body[start+length:start+length+18]) == "\nendstream\nendobj\n", "object %d: /Length %d does not lead to endstream", n, length)
			obj.stream = body[start : start+length]
		} else {
			before, _, ok := bytes.Cut(body, []byte("\nendobj\n"))
			require.True(t, ok, "object %d: no endobj", n)
			obj.dict = string(before)
		}
		p.objs[n] = obj
	}
	tr := entries[20*size:]
	require.True(t, bytes.HasPrefix(tr, []byte("trailer\n<<")), "bad trailer %q", tr[:min(30, len(tr))])
	trailer, _, ok := bytes.Cut(tr, []byte("startxref"))
	require.True(t, ok, "no startxref")
	p.trailer = string(trailer)
	for _, key := range []string{"/Root", "/Info", "/ID [<", fmt.Sprintf("/Size %d ", size)} {
		assert.Contains(t, p.trailer, key, "trailer")
	}
	check := func(where, s string) {
		for _, m := range refRe.FindAllStringSubmatch(s, -1) {
			n, _ := strconv.Atoi(m[1])
			_, ok := p.objs[n]
			assert.True(t, ok, "%s: dangling reference %s", where, m[0])
		}
	}
	check("trailer", p.trailer)
	for n, o := range p.objs {
		check(fmt.Sprintf("object %d", n), o.dict)
		assert.Equal(t, strings.Count(o.dict, "<<"), strings.Count(o.dict, ">>"), "object %d: unbalanced dictionary: %s", n, o.dict)
	}
	return p
}

// data returns the decoded stream of an object.
func (p *parsedPDF) data(t *testing.T, n int) []byte {
	t.Helper()
	o := p.objs[n]
	if !strings.Contains(o.dict, "/FlateDecode") {
		return o.stream
	}
	zr, err := zlib.NewReader(bytes.NewReader(o.stream))
	require.NoError(t, err, "object %d", n)
	out, err := io.ReadAll(zr)
	require.NoError(t, err, "object %d", n)
	return out
}

// find returns the numbers of all objects whose dictionary contains every
// given substring, in ascending order.
func (p *parsedPDF) find(subs ...string) []int {
	var out []int
	for n := 1; n <= len(p.objs); n++ {
		ok := true
		for _, s := range subs {
			ok = ok && strings.Contains(p.objs[n].dict, s)
		}
		if ok {
			out = append(out, n)
		}
	}
	return out
}

func (p *parsedPDF) one(t *testing.T, subs ...string) (int, pdfObj) {
	t.Helper()
	ns := p.find(subs...)
	require.Len(t, ns, 1, "want exactly one object with %q", subs)
	return ns[0], p.objs[ns[0]]
}

func refOf(t *testing.T, dict, key string) int {
	t.Helper()
	m := regexp.MustCompile(regexp.QuoteMeta(key) + ` \[?(\d+) 0 R`).FindStringSubmatch(dict)
	require.NotNil(t, m, "no %s reference in %s", key, dict)
	n, _ := strconv.Atoi(m[1])
	return n
}

func render(t *testing.T, d *Document) []byte {
	t.Helper()
	var buf bytes.Buffer
	n, err := d.WriteTo(&buf)
	require.NoError(t, err)
	require.Equal(t, int64(buf.Len()), n, "WriteTo return value")
	return buf.Bytes()
}

// ---- test images ----

func pngBytes(t testing.TB, img image.Image) []byte {
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// alphaPNG is a red-to-blue disc with soft edges on a transparent ground.
func alphaPNG(t testing.TB, size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	c := float64(size) / 2
	for y := range size {
		for x := range size {
			d := math.Hypot(float64(x)+0.5-c, float64(y)+0.5-c) / c
			a := max(0, min(1, (1-d)*4))
			img.SetNRGBA(x, y, color.NRGBA{uint8(255 * x / size), 40, uint8(255 * y / size), uint8(255 * a)})
		}
	}
	return pngBytes(t, img)
}

func photoJPEG(t testing.TB, w, h int, gray bool) []byte {
	var img image.Image
	if gray {
		g := image.NewGray(image.Rect(0, 0, w, h))
		for i := range g.Pix {
			g.Pix[i] = uint8(i % w * 255 / w)
		}
		img = g
	} else {
		c := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				c.SetRGBA(x, y, color.RGBA{uint8(255 * x / w), uint8(255 * y / h), 128, 255})
			}
		}
		img = c
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	return buf.Bytes()
}

// transparentGIF has a transparent left half and a green right half.
func transparentGIF(t testing.TB) []byte {
	pal := color.Palette{color.RGBA{}, color.RGBA{0, 160, 0, 255}}
	img := image.NewPaletted(image.Rect(0, 0, 16, 8), pal)
	for y := range 8 {
		for x := 8; x < 16; x++ {
			img.SetColorIndex(x, y, 1)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, gif.Encode(&buf, img, nil))
	return buf.Bytes()
}

// ---- fonts ----

// sansFace returns an embeddable sans-serif face, or nil when the machine
// has no usable fonts.
func sansFace(weight int, italic bool) *font.Face {
	f := font.NewCollection().Match([]string{"Arial", "sans-serif"}, weight, italic)
	if f.IsStandard() {
		return nil
	}
	return f
}

func TestAstralToUnicode(t *testing.T) {
	var face *font.Face
	var r rune
	for _, c := range []rune{0x1D11E, 0x1F600, 0x10330, 0x20000, 0x1F0A1} {
		if f := font.NewCollection().Fallback(c, 400, false); f != nil && !f.IsStandard() {
			face, r = f, c
			break
		}
	}
	if face == nil {
		t.Skip("no system font with an astral glyph")
	}
	d := New()
	d.AddPage(100, 100).DrawText(face, 10, 10, 50, "a"+string(r), 0, 0)
	p := parsePDF(t, render(t, d))
	_, type0 := p.one(t, "/Subtype /Type0")
	cmap := string(p.data(t, refOf(t, type0.dict, "/ToUnicode")))
	hi, lo := 0xD800+(r-0x10000)>>10, 0xDC00+(r-0x10000)&0x3FF
	want := fmt.Sprintf("<%04X> <%04X%04X>", face.GlyphID(r), hi, lo)
	assert.Contains(t, cmap, want, "ToUnicode (font %s)", face.PostScriptName())
}

func TestNumberFormatting(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0", 1: "1", -1: "-1", 0.5: "0.5", 1.0004: "1", -0.0004: "0", 1e-9: "0", 123456789: "123456789",
		0.1 + 0.2: "0.3", 2.0006: "2.001", -12.340: "-12.34", math.NaN(): "0", 100: "100",
		// ISO 32000-1 Annex C bounds numbers to ±(2^31−1), and PDF/A enforces it.
		1e15: "2147483647", -1e30: "-2147483647", math.Inf(1): "2147483647", math.Inf(-1): "-2147483647",
		2147483646.5: "2147483646.5",
	} {
		assert.Equal(t, want, num(v), "num(%v)", v)
	}
	assert.Equal(t, "1 2.5 0", nums(1, 2.5, -0.0001), "nums")
}

func TestStrings(t *testing.T) {
	for in, want := range map[string]string{
		"plain":        "(plain)",
		"a(b)c\\":      `(a\(b\)c\\)`,
		"tab\there":    `(tab\011here)`,
		"é":            "<FEFF00E9>",
		"\U0001F600":   "<FEFFD83DDE00>",
		"":             "()",
		"ctl\x01":      "<FEFF00630074006C0001>",
		"tilde~":       "(tilde~)",
		"del\x7f":      "<FEFF00640065006C007F>",
		"line\nbreak":  `(line\012break)`,
		"日本":           "<FEFF65E5672C>",
		"nbsp\u00a0x":  "<FEFF006E00620073007000A00078>",
		"cr\r":         `(cr\015)`,
		"mixed (é) \\": "<FEFF006D0069007800650064002000280" + "0E90029" + "0020005C>",
	} {
		assert.Equal(t, want, textString(in), "textString(%q)", in)
	}
	assert.Equal(t, "/A#20B#23#28c#29#2F#C3#A9", name("A B#(c)/é"), "name")
	assert.Equal(t, "D:20240229235958+00'00'", pdfDate(time.Date(2024, 2, 29, 23, 59, 58, 0, time.UTC)), "date")
	assert.Equal(t, "D:20240102030405+09'30'", pdfDate(time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("", 9*3600+30*60))), "date")
}

func TestMinimalAndDeterministic(t *testing.T) {
	build := func() []byte {
		d := New()
		d.AddPage(200, 100).FillRect(10, 10, 20, 20)
		return render(t, d)
	}
	a, b := build(), build()
	assert.Equal(t, a, b, "output is not deterministic")
	p := parsePDF(t, a)
	_, cat := p.one(t, "/Type /Catalog")
	assert.NotContains(t, cat.dict, "/Outlines", "catalog has unexpected entries")
	assert.NotContains(t, cat.dict, "/AcroForm", "catalog has unexpected entries")
	assert.NotContains(t, cat.dict, "/PageMode", "catalog has unexpected entries")
	info := p.objs[refOf(t, p.trailer, "/Info")].dict
	assert.NotContains(t, info, "CreationDate", "zero Created must omit CreationDate")

	// An empty document is still well-formed.
	p = parsePDF(t, render(t, New()))
	_, pages := p.one(t, "/Type /Pages")
	assert.Contains(t, pages.dict, "/Count 0", "pages")

	d := New()
	_, err := d.WriteTo(io.Discard)
	require.NoError(t, err)
	_, err = d.WriteTo(io.Discard)
	require.ErrorIs(t, err, errWrittenTwice, "second WriteTo")
	d = New()
	d.AddPage(10, 10)
	_, err = d.WriteTo(failWriter{})
	require.ErrorIs(t, err, io.ErrClosedPipe, "write error not reported")
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPagesReferenceThePageTree(t *testing.T) {
	d := New()
	d.AddPage(10, 10)
	d.AddPage(20, 20)
	p := parsePDF(t, render(t, d))

	require.Equal(t, []int{pagesObj}, p.find("/Type /Pages"), "page tree object number")
	_, catObj := p.one(t, "/Type /Catalog")
	assert.Equal(t, pagesObj, refOf(t, catObj.dict, "/Pages"), "catalog /Pages")
	leaves := p.find("/Type /Page /")
	require.Len(t, leaves, 2)
	for _, n := range leaves {
		assert.Equal(t, pagesObj, refOf(t, p.objs[n].dict, "/Parent"), "page %d /Parent", n)
	}
}

func TestStickyErrorSkipsWork(t *testing.T) {
	var out bytes.Buffer
	w := &pdfWriter{w: bufio.NewWriter(&out), sum: sha256.New(), compress: true, xref: make([]xrefEntry, 2), err: io.ErrClosedPipe}

	n, err := w.Write([]byte("data"))
	assert.Zero(t, n, "bytes accepted after an error")
	require.ErrorIs(t, err, io.ErrClosedPipe)

	w.stream(1, "", bytes.Repeat([]byte("x"), 1<<16), true)
	require.NoError(t, w.w.Flush())
	assert.Zero(t, out.Len(), "output written after an error")
	assert.Zero(t, w.n, "offset advanced after an error")
	assert.Equal(t, xrefEntry{}, w.xref[1], "object recorded after an error")
}

func TestGraphicsStateTracking(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(100, 100)
	p.SetFillColor(0, 0, 0) // already the default: nothing emitted
	p.SetLineWidth(1)
	p.SetOpacity(1, 1)
	p.SetFillColor(1, 0, 0)
	p.SetFillColor(1, 0, 0) // redundant
	p.Save()
	p.SetFillColor(0, 1, 0)
	p.SetLineWidth(3)
	p.DrawText(font.Standard("Courier"), 10, 0, 10, "a b", 1, 2)
	p.Restore()
	p.SetFillColor(0, 1, 0) // must be re-emitted after Restore
	p.SetFillColor(1, 0, 0)
	p.SetLineWidth(3)
	p.DrawText(font.Standard("Courier"), 10, 0, 10, "a b", 1, 2) // Tc/Tw re-emitted too
	p.SetFillColor(2, -1, math.NaN())
	p.SetDash([]float64{0, 0}, 0)
	p.SetDash([]float64{-1, 2}, 0)
	p.DrawText(nil, 10, 0, 0, "x", 0, 0)
	p.DrawText(font.Standard("Courier"), 10, 0, 0, "", 0, 0)
	p.DrawImage(nil, 0, 0, 1, 1)
	pp := parsePDF(t, render(t, d))
	_, page := pp.one(t, "/Type /Page ")
	got := string(pp.data(t, refOf(t, page.dict, "/Contents")))
	want := `1 0 0 -1 0 100 cm
1 0 0 rg
q
0 1 0 rg
3 w
BT /F1 10 Tf 1 Tc 2 Tw 1 0 0 -1 0 10 Tm (a b) Tj
ET
Q
0 1 0 rg
1 0 0 rg
3 w
BT /F1 10 Tf 1 Tc 2 Tw 1 0 0 -1 0 10 Tm (a b) Tj
ET
[] 0 d
[] 0 d
`
	assert.Equal(t, want, got, "content")
	assert.NotContains(t, page.dict, "/Group", "unexpected transparency")
	assert.NotContains(t, page.dict, "/ExtGState", "unexpected transparency")
}

func TestImages(t *testing.T) {
	d := New()
	data := alphaPNG(t, 64)
	w, h, err := ImageSize(data)
	assert.NoError(t, err, "ImageSize")
	assert.Equal(t, 64, w, "ImageSize width")
	assert.Equal(t, 64, h, "ImageSize height")
	_, _, err = ImageSize([]byte("junk"))
	assert.Error(t, err, "ImageSize accepted junk")
	_, err = d.AddImage([]byte("junk"), ImageOptions{})
	assert.Error(t, err, "AddImage accepted junk")
	a, err := d.AddImage(data, ImageOptions{})
	require.NoError(t, err)
	b, _ := d.AddImage(append([]byte(nil), data...), ImageOptions{JPEGQuality: 94}) // 0 means 94
	assert.Same(t, a, b, "identical data and options not deduplicated")
	c, _ := d.AddImage(data, ImageOptions{MaxWidth: 16})
	assert.NotSame(t, a, c, "downscaled: %+v", c)
	assert.Equal(t, 64, c.Width, "downscaled width")
	assert.Equal(t, 64, c.Height, "downscaled height")
	assert.Equal(t, 16, c.w, "downscaled stored width")
	assert.Equal(t, 16, c.h, "downscaled stored height")
	e, _ := d.AddImage(data, ImageOptions{MaxWidth: 64, MaxHeight: 1000})
	assert.Equal(t, 64, e.w, "image within limits was resized")

	// Aspect ratio is preserved by whichever limit binds.
	wide := pngBytes(t, image.NewRGBA(image.Rect(0, 0, 400, 100)))
	w1, _ := d.AddImage(wide, ImageOptions{MaxWidth: 100, MaxHeight: 50})
	assert.Equal(t, 100, w1.w, "fit width")
	assert.Equal(t, 25, w1.h, "fit height")
	assert.Equal(t, 400, w1.Width, "fit original width")
	w2, _ := d.AddImage(wide, ImageOptions{MaxHeight: 10})
	assert.Equal(t, 40, w2.w, "fit width")
	assert.Equal(t, 10, w2.h, "fit height")

	// Opaque PNG: no soft mask; uniformly gray content is stored as gray.
	opaque := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range opaque.Pix {
		opaque.Pix[i] = 0xFF
	}
	opaque.SetRGBA(1, 1, color.RGBA{200, 10, 10, 255})
	o, _ := d.AddImage(pngBytes(t, opaque), ImageOptions{})
	assert.Nil(t, o.alpha, "opaque png alpha")
	assert.False(t, o.gray, "opaque png gray")
	require.Len(t, samples(t, o.pix), 48, "opaque png samples")
	assert.Equal(t, byte(200), samples(t, o.pix)[15], "opaque png sample")
	grayPNG := image.NewGray(image.Rect(0, 0, 4, 4))
	gp, _ := d.AddImage(pngBytes(t, grayPNG), ImageOptions{})
	assert.True(t, gp.gray, "gray png")
	assert.Len(t, samples(t, gp.pix), 16, "gray png samples")
	assert.Nil(t, gp.alpha, "gray png alpha")
	og, _ := d.AddImage(pngBytes(t, opaque), ImageOptions{Gray: true})
	assert.True(t, og.gray, "gray conversion")
	assert.Equal(t, luminance(200, 10, 10), samples(t, og.pix)[5], "gray conversion")
	assert.Equal(t, byte(255), samples(t, og.pix)[0], "gray conversion")

	// Box filter: a 2x2 checkerboard of black and white averages to mid gray;
	// half-transparent averaging is alpha-weighted.
	chk := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	chk.SetNRGBA(0, 0, color.NRGBA{255, 255, 255, 255})
	chk.SetNRGBA(1, 1, color.NRGBA{255, 255, 255, 255})
	chk.SetNRGBA(0, 1, color.NRGBA{0, 0, 0, 255})
	chk.SetNRGBA(1, 0, color.NRGBA{0, 0, 0, 255})
	ck, _ := d.AddImage(pngBytes(t, chk), ImageOptions{MaxWidth: 1})
	assert.Equal(t, 1, ck.w, "box filter width")
	assert.Equal(t, 1, ck.h, "box filter height")
	assert.GreaterOrEqual(t, samples(t, ck.pix)[0], byte(127), "box filter")
	assert.LessOrEqual(t, samples(t, ck.pix)[0], byte(128), "box filter")
	half := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	half.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	half.SetNRGBA(1, 0, color.NRGBA{0, 0, 255, 0}) // fully transparent blue must not tint
	hf, _ := d.AddImage(pngBytes(t, half), ImageOptions{MaxWidth: 1})
	require.NotEmpty(t, hf.alpha, "premultiplied averaging alpha")
	assert.GreaterOrEqual(t, samples(t, hf.alpha)[0], byte(127), "premultiplied averaging: alpha %v", samples(t, hf.alpha))
	assert.LessOrEqual(t, samples(t, hf.alpha)[0], byte(128), "premultiplied averaging: alpha %v", samples(t, hf.alpha))
	assert.GreaterOrEqual(t, samples(t, hf.pix)[0], byte(250), "premultiplied averaging: pix %v", samples(t, hf.pix))
	assert.LessOrEqual(t, samples(t, hf.pix)[2], byte(5), "premultiplied averaging: pix %v", samples(t, hf.pix))

	// GIF with transparency.
	g, err := d.AddImage(transparentGIF(t), ImageOptions{})
	require.NoError(t, err)
	assert.Equal(t, 16, g.Width, "gif width")
	require.NotNil(t, g.alpha, "gif alpha")
	assert.Equal(t, byte(0), samples(t, g.alpha)[0], "gif alpha")
	assert.Equal(t, byte(255), samples(t, g.alpha)[15], "gif alpha")
	assert.Equal(t, byte(160), samples(t, g.pix)[3*15+1], "gif sample")

	// JPEGs: untouched when possible, re-encoded otherwise.
	jp := photoJPEG(t, 64, 48, false)
	j, _ := d.AddImage(jp, ImageOptions{MaxWidth: 64})
	assert.Equal(t, jp, j.jpeg, "JPEG not passed through")
	assert.False(t, j.gray, "JPEG not passed through")
	gj := photoJPEG(t, 64, 48, true)
	j2, _ := d.AddImage(gj, ImageOptions{Gray: true})
	assert.Equal(t, gj, j2.jpeg, "gray JPEG not passed through")
	assert.True(t, j2.gray, "gray JPEG not passed through")
	j3, _ := d.AddImage(jp, ImageOptions{Gray: true})
	assert.NotEqual(t, jp, j3.jpeg, "JPEG not converted to gray")
	assert.True(t, j3.gray, "JPEG not converted to gray")
	assert.NotNil(t, j3.jpeg, "JPEG not converted to gray")
	j4, _ := d.AddImage(jp, ImageOptions{MaxHeight: 24, JPEGQuality: 30})
	j5, _ := d.AddImage(jp, ImageOptions{MaxHeight: 24, JPEGQuality: 95})
	assert.Equal(t, 32, j4.w, "JPEG downscale width")
	assert.Equal(t, 24, j4.h, "JPEG downscale height")
	assert.NotNil(t, j4.jpeg, "JPEG downscale")
	assert.Less(t, len(j4.jpeg), len(j5.jpeg), "JPEG quality/downscale")
	cmyk := image.NewCMYK(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(cmyk.Pix); i += 4 {
		cmyk.Pix[i+1] = 255 // magenta
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, cmyk, nil))
	if cfg, _ := jpeg.DecodeConfig(bytes.NewReader(buf.Bytes())); cfg.ColorModel == color.CMYKModel {
		j6, err := d.AddImage(buf.Bytes(), ImageOptions{})
		require.NoError(t, err)
		assert.NotEqual(t, buf.Bytes(), j6.jpeg, "CMYK JPEG must be re-encoded as RGB")
		assert.False(t, j6.gray, "CMYK JPEG must be re-encoded as RGB")
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(j6.jpeg))
		assert.NoError(t, err, "re-encoded CMYK")
		assert.Equal(t, color.YCbCrModel, cfg.ColorModel, "re-encoded CMYK")
	}

	// Everything still serializes to a valid file, each image once.
	p := d.AddPage(100, 100)
	for _, img := range d.images.list {
		p.DrawImage(img, 0, 0, 10, 10)
	}
	pp := parsePDF(t, render(t, d))
	n := len(pp.find("/Subtype /Image", "/ColorSpace /DeviceRGB")) + len(pp.find("/Subtype /Image", "/SMask", "/ColorSpace /DeviceGray")) +
		len(pp.find("/Subtype /Image", "/DCTDecode", "/DeviceGray"))
	assert.GreaterOrEqual(t, n, 10, "image objects written")
}

// samples returns the raw samples of Flate-compressed image data.
func samples(t *testing.T, z []byte) []byte {
	t.Helper()
	zr, err := zlib.NewReader(bytes.NewReader(z))
	require.NoError(t, err)
	raw, err := io.ReadAll(zr)
	require.NoError(t, err)
	return raw
}

func TestImageSamplesKeptCompressed(t *testing.T) {
	d := New()
	d.SetCompression(false)
	src := image.NewRGBA(image.Rect(0, 0, 1000, 1000))
	draw.Draw(src, src.Bounds(), image.NewUniform(color.RGBA{R: 200, G: 30, B: 10, A: 255}), image.Point{}, draw.Src)
	img, err := d.AddImage(pngBytes(t, src), ImageOptions{})
	require.NoError(t, err)
	assert.Less(t, len(img.pix)+len(img.alpha), 20_000, "samples retained uncompressed")
	assert.Empty(t, img.alpha, "an opaque image has no soft mask")
	assert.Len(t, samples(t, img.pix), 3_000_000, "decompressed RGB samples")

	p := d.AddPage(100, 100)
	p.DrawImage(img, 0, 0, 10, 10)
	pp := parsePDF(t, render(t, d))
	assert.Len(t, pp.find("/Subtype /Image", "/FlateDecode"), 1, "image not Flate-compressed with SetCompression(false)")
}

func TestImageTotalBudgetDefault(t *testing.T) {
	d := New()
	d.decodedPixels = DefaultMaxDecodedPixels
	_, err := d.AddImage(pngBytes(t, image.NewGray(image.Rect(0, 0, 2, 2))), ImageOptions{})
	assert.ErrorIs(t, err, ErrImageBudget, "default total budget")

	d = New()
	d.SetImageLimits(0, -1)
	d.decodedPixels = DefaultMaxDecodedPixels
	_, err = d.AddImage(pngBytes(t, image.NewGray(image.Rect(0, 0, 2, 2))), ImageOptions{})
	assert.NoError(t, err, "negative total means no limit")
}

func TestDrawImageForeignDocument(t *testing.T) {
	red := image.NewRGBA(image.Rect(0, 0, 2, 2))
	blue := image.NewRGBA(image.Rect(0, 0, 3, 3))
	a, b := New(), New()
	a.SetCompression(false)
	b.SetCompression(false)
	logo, err := a.AddImage(pngBytes(t, red), ImageOptions{})
	require.NoError(t, err)
	own, err := b.AddImage(pngBytes(t, blue), ImageOptions{})
	require.NoError(t, err)
	p := b.AddPage(100, 100)
	p.DrawImage(own, 0, 0, 10, 10)
	p.DrawImage(logo, 50, 50, 10, 10)

	pp := parsePDF(t, render(t, b))
	_, page := pp.one(t, "/Type /Page ")
	content := string(pp.data(t, refOf(t, page.dict, "/Contents")))
	assert.Equal(t, 1, strings.Count(content, " Do"), "foreign image drawn: %q", content)
}

func TestAddImageCopiesPassThroughJPEG(t *testing.T) {
	data := photoJPEG(t, 16, 16, false)
	orig := bytes.Clone(data)
	d := New()
	img, err := d.AddImage(data, ImageOptions{})
	require.NoError(t, err)
	clear(data)
	assert.Equal(t, orig, img.jpeg, "pass-through JPEG aliases the caller's slice")
}
