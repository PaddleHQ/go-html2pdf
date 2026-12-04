package pdf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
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

// suffixFrom returns s from the first occurrence of sub on, failing the
// test if there is none.
func suffixFrom(t *testing.T, s, sub string) string {
	t.Helper()
	i := strings.Index(s, sub)
	require.GreaterOrEqual(t, i, 0, "%q not found in %s", sub, s)
	return s[i:]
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

func textWidth(f *font.Face, size float64, s string, cs, ws float64) float64 {
	w := 0.0
	for _, r := range s {
		w += f.Advance(r)*size/1000 + cs
		if r == ' ' {
			w += ws
		}
	}
	return w
}

// ---- the showcase document: exercises every API ----

func showcase(t testing.TB, compress bool) *Document {
	d := New()
	d.SetCompression(compress)
	d.Info = Info{
		Title: "Showcase", Author: "Zoë — tester", Subject: "pdf package", Keywords: "a, b (c) \\", Creator: "pdf_test", Producer: "go-html2pdf",
		Created: time.Date(2026, 12, 2, 10, 30, 5, 0, time.FixedZone("x", -(5*3600+30*60))),
	}
	helv, helvB := font.Standard("Helvetica"), font.Standard("Helvetica-Bold")
	timesI, courier := font.Standard("Times-Italic"), font.Standard("Courier")
	sans := sansFace(400, false)
	label := func(p *Page, x, y float64, s string) {
		p.SetFillColor(0.3, 0.3, 0.3)
		p.DrawText(helv, 8, x, y, s, 0, 0)
	}

	p := d.AddPage(595, 842)
	// Corner markers prove the top-left origin: red at the top-left, blue at
	// the bottom-right.
	p.SetFillColor(1, 0, 0)
	p.FillRect(0, 0, 30, 30)
	p.SetFillColor(0, 0, 1)
	p.FillRect(565, 812, 30, 30)
	label(p, 36, 12, "red square = top-left origin (0,0); blue square = bottom-right")

	// Text in an embedded TrueType font, with a rule exactly as wide as the
	// text is supposed to be.
	y := 70.0
	if sans != nil {
		title := "Embedded TrueType: Héllo Wörld € — Ж ß"
		p.SetFillColor(0, 0, 0)
		p.DrawText(sans, 22, 40, y, title, 0, 0)
		p.SetStrokeColor(1, 0, 0)
		p.SetLineWidth(1)
		p.Line(40, y+5, 40+textWidth(sans, 22, title, 0, 0), y+5)

		s := "char spacing 2pt, word spacing 10pt applied"
		p.DrawText(sans, 12, 40, y+30, s, 2, 10)
		p.Line(40, y+34, 40+textWidth(sans, 12, s, 2, 10), y+34)
		p.DrawText(sans, 12, 40, y+52, s, 0, 0)
		p.Line(40, y+56, 40+textWidth(sans, 12, s, 0, 0), y+56)
		if b := sansFace(700, true); b != nil {
			p.SetFillColor(0, 0.4, 0)
			p.DrawText(b, 12, 330, y+52, "bold italic face, green", 0, 0)
		}
	}
	if cjk := font.NewCollection().Fallback(0x4E2D, 400, false); cjk != nil {
		p.SetFillColor(0, 0, 0)
		p.DrawText(cjk, 12, 475, y, "中文字体 fallback", 0, 0)
	}

	// Standard (non-embedded) fonts.
	y = 160
	p.SetFillColor(0, 0, 0)
	s := "Standard Helvetica: quotes “x” – café £5 (parens) \\ • 100€"
	p.DrawText(helv, 14, 40, y, s, 0, 0)
	p.SetStrokeColor(0, 0, 1)
	p.Line(40, y+4, 40+textWidth(helv, 14, s, 0, 0), y+4)
	s = "Helvetica-Bold spaced: char 1.5pt word 8pt"
	p.DrawText(helvB, 12, 40, y+22, s, 1.5, 8)
	p.Line(40, y+26, 40+textWidth(helvB, 12, s, 1.5, 8), y+26)
	p.DrawText(timesI, 14, 40, y+44, "Times-Italic after spacing reset, unencodable: 中", 0, 0)
	p.DrawText(courier, 11, 340, y+44, "Courier 11pt |....|", 0, 0)

	// Images: transparency over a striped ground, an embedded JPEG, a GIF.
	y = 230
	label(p, 40, y, "PNG with alpha over stripes; JPEG; downscaled gray JPEG; transparent GIF")
	for i := range 6 {
		p.SetFillColor(1, 0.85, 0.2)
		p.FillRect(40+float64(i)*20, y+8, 10, 100)
	}
	alpha, err := d.AddImage(alphaPNG(t, 96), ImageOptions{})
	require.NoError(t, err)
	p.DrawImage(alpha, 50, y+8, 100, 100)
	photo, err := d.AddImage(photoJPEG(t, 120, 80, false), ImageOptions{})
	require.NoError(t, err)
	p.DrawImage(photo, 180, y+8, 150, 100)
	small, err := d.AddImage(photoJPEG(t, 120, 80, false), ImageOptions{Gray: true, MaxWidth: 30, JPEGQuality: 80})
	require.NoError(t, err)
	p.DrawImage(small, 350, y+8, 90, 60)
	g, err := d.AddImage(transparentGIF(t), ImageOptions{})
	require.NoError(t, err)
	p.SetFillColor(0.8, 0.8, 1)
	p.FillRect(460, y+8, 100, 50)
	p.DrawImage(g, 460, y+8, 100, 50)

	// Clipping.
	y = 360
	label(p, 40, y, "ClipRect (stripes cut to a box); Clip to a circle; even-odd ring")
	p.Save()
	p.ClipRect(40, y+10, 120, 60)
	p.SetStrokeColor(0.8, 0, 0.5)
	p.SetLineWidth(6)
	for i := -5; i < 15; i++ {
		p.Line(40+float64(i)*20, y+90, 100+float64(i)*20, y)
	}
	p.Restore()
	p.Save()
	circle(p, 240, y+45, 35)
	p.Clip()
	p.DrawImage(photo, 190, y+5, 110, 80)
	p.Restore()
	circle(p, 370, y+45, 35)
	circle(p, 370, y+45, 18)
	p.SetFillColor(0.1, 0.5, 0.5)
	p.FillEvenOdd()

	// Strokes: dashes, caps, widths.
	y = 460
	label(p, 40, y, "solid 1pt; dashed [6 3]; dotted round caps; square cap 8pt; stroked rect")
	p.SetStrokeColor(0, 0, 0)
	p.SetLineWidth(1)
	p.Line(40, y+12, 300, y+12)
	p.SetDash([]float64{6, 3}, 0)
	p.SetLineWidth(2)
	p.Line(40, y+24, 300, y+24)
	p.SetDash([]float64{0, 8}, 0)
	p.SetLineCap(1)
	p.SetLineWidth(4)
	p.Line(40, y+38, 300, y+38)
	p.SetDash(nil, 0)
	p.SetLineCap(2)
	p.SetLineWidth(8)
	p.Line(40, y+56, 300, y+56)
	p.SetLineCap(0)
	p.SetLineWidth(1.5)
	p.SetStrokeColor(0.9, 0.4, 0)
	p.StrokeRect(330, y+10, 100, 50)
	p.MoveTo(450, y+60)
	p.LineTo(500, y+10)
	p.LineTo(550, y+60)
	p.ClosePath()
	p.Stroke()

	// Opacity and transforms.
	y = 550
	label(p, 40, y, "50% opaque blue over red; rotated + scaled group; translated")
	p.SetFillColor(1, 0, 0)
	p.FillRect(40, y+10, 80, 60)
	p.Save()
	p.SetOpacity(0.5, 0.25)
	p.SetFillColor(0, 0, 1)
	p.FillRect(80, y+30, 80, 60)
	p.SetStrokeColor(0, 0, 0)
	p.SetLineWidth(6)
	p.Line(40, y+95, 160, y+95)
	p.Restore()
	p.FillRect(170, y+10, 12, 12) // red again after Restore
	p.Save()
	p.Translate(260, y+30)
	rad := 20 * math.Pi / 180
	p.Transform(math.Cos(rad), math.Sin(rad), -math.Sin(rad), math.Cos(rad), 0, 0) // clockwise on screen
	p.Scale(1.5, 1.5)
	p.SetFillColor(0.2, 0.2, 0.7)
	p.FillRect(0, 0, 60, 20)
	p.SetFillColor(1, 1, 1)
	p.DrawText(helvB, 10, 4, 14, "rotated 20°", 0, 0)
	p.LinkURI(0, 0, 60, 20, "https://example.com/rotated")
	p.Restore()
	p.Save()
	p.Translate(420, y+20)
	p.SetFillColor(0, 0.6, 0)
	p.MoveTo(0, 0)
	p.CurveTo(40, -20, 80, 60, 120, 20)
	p.LineTo(120, 50)
	p.LineTo(0, 50)
	p.ClosePath()
	p.Fill()
	p.Restore()

	// Links and form fields.
	y = 680
	p.SetFillColor(0, 0, 0.8)
	p.DrawText(helv, 12, 40, y, "external link", 0, 0)
	p.LinkURI(40, y-10, 70, 14, "https://example.com/a b?q=ü")
	p.DrawText(helv, 12, 140, y, "go to page 3", 0, 0)
	p.LinkGoTo(140, y-10, 70, 14, 2, 300)
	p.LinkGoTo(240, y-10, 70, 14, 99, 0) // dropped: no such page
	label(p, 40, y+22, "text field, multiline field, checked and unchecked boxes:")
	p.SetStrokeColor(0.5, 0.5, 0.5)
	p.SetLineWidth(0.5)
	p.StrokeRect(40, y+30, 150, 20)
	p.TextField("name", "Zoë Smith", 40, y+30, 150, 20, 11, false)
	p.StrokeRect(210, y+30, 150, 50)
	p.TextField("notes", "line one\nline two", 210, y+30, 150, 50, 10, true)
	p.Checkbox("agree", true, 380, y+30, 16, 16)
	p.Checkbox("spam", false, 410, y+30, 16, 16)
	p.Save() // deliberately left open: WriteTo balances it

	// Page 2: grayscale mode, different size.
	p2 := d.AddPage(400, 300)
	d.SetGrayscale(true)
	p2.SetFillColor(1, 0, 0)
	p2.FillRect(20, 20, 100, 50)
	p2.SetStrokeColor(0, 1, 0)
	p2.StrokeRect(140, 20, 100, 50)
	grayImg, err := d.AddImage(alphaPNG(t, 96), ImageOptions{})
	require.NoError(t, err)
	p2.DrawImage(grayImg, 20, 90, 80, 80)
	p2.DrawImage(alpha, 120, 90, 80, 80) // registered before grayscale: stays color
	p2.SetFillColor(0, 0, 0)
	p2.DrawText(helv, 12, 20, 200, "Page 2 (grayscale colors)", 0, 0)
	if sans != nil {
		p2.DrawText(sans, 12, 20, 220, "shared font: Wörld \U0001F600", 0, 0)
	}
	d.SetGrayscale(false)

	// Outline entries may point at pages that do not exist yet.
	ch1 := d.AddOutline(nil, "Chapter 1", 0, 0)
	d.AddOutline(ch1, "Section 1.1 – images", 0, 230)
	sec := d.AddOutline(ch1, "Section 1.2", 1, 20)
	d.AddOutline(sec, "Deep (page 3)", 2, 100)
	d.AddOutline(nil, "Chapitre «deux» ✓", 2, 0)
	d.AddOutline(nil, "Nowhere", 42, 0)

	p3 := d.AddPage(300, 500)
	p3.SetFillColor(0, 0, 0)
	p3.DrawText(helv, 12, 20, 300, "Page 3: link target at y=300", 0, 0)
	p3.LinkGoTo(20, 20, 100, 20, 0, 0)
	p3.Restore() // unbalanced: ignored
	return d
}

// circle appends a circular subpath made of four Bézier arcs.
func circle(p *Page, cx, cy, r float64) {
	const k = 0.5523
	p.MoveTo(cx+r, cy)
	p.CurveTo(cx+r, cy+k*r, cx+k*r, cy+r, cx, cy+r)
	p.CurveTo(cx-k*r, cy+r, cx-r, cy+k*r, cx-r, cy)
	p.CurveTo(cx-r, cy-k*r, cx-k*r, cy-r, cx, cy-r)
	p.CurveTo(cx+k*r, cy-r, cx+r, cy-k*r, cx+r, cy)
	p.ClosePath()
}

func TestShowcaseStructure(t *testing.T) {
	for _, compress := range []bool{true, false} {
		t.Run(fmt.Sprintf("compress=%v", compress), func(t *testing.T) {
			d := showcase(t, compress)
			require.Equal(t, 3, d.NumPages(), "NumPages")
			data := render(t, d)
			if dir := os.Getenv("PDF_TEST_OUT"); dir != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("showcase-compress-%v.pdf", compress)), data, 0o644))
			}
			p := parsePDF(t, data)
			// Image samples are stored compressed whatever the setting.
			hasFlate := len(p.find("/FlateDecode")) > len(p.find("/Subtype /Image", "/FlateDecode"))
			assert.Equal(t, compress, hasFlate, "non-image FlateDecode present with compression %v", compress)

			// Catalog, page tree, pages.
			_, cat := p.one(t, "/Type /Catalog")
			for _, key := range []string{"/Pages 2 0 R", "/Outlines", "/PageMode /UseOutlines", "/AcroForm", "/NeedAppearances true", "/Helv"} {
				assert.Contains(t, cat.dict, key, "catalog")
			}
			_, pages := p.one(t, "/Type /Pages")
			assert.Contains(t, pages.dict, "/Count 3", "pages")
			pageIDs := p.find("/Type /Page ")
			require.Len(t, pageIDs, 3, "page objects")
			kids := fmt.Sprintf("/Kids [%d 0 R %d 0 R %d 0 R]", pageIDs[0], pageIDs[1], pageIDs[2])
			assert.Contains(t, pages.dict, kids, "kids")
			for i, box := range []string{"[0 0 595 842]", "[0 0 400 300]", "[0 0 300 500]"} {
				assert.Contains(t, p.objs[pageIDs[i]].dict, "/MediaBox "+box, "page %d", i)
			}

			// Info.
			info := p.objs[refOf(t, p.trailer, "/Info")].dict
			for _, want := range []string{
				"/Title (Showcase)", "/Author <FEFF005A006F00EB0020201400200074006500730074006500720>"[:30],
				`/Keywords (a, b \(c\) \\)`, "/CreationDate (D:20261202103005-05'30')", "/Producer (go-html2pdf)",
			} {
				assert.Contains(t, info, want, "info")
			}

			// Page 1 content.
			page1 := p.objs[pageIDs[0]].dict
			content := string(p.data(t, refOf(t, page1, "/Contents")))
			assert.True(t, strings.HasPrefix(content, "1 0 0 -1 0 842 cm\n"), "content does not start with the flip: %q", content[:40])
			q, Q := strings.Count(content, "\nq\n")+strings.Count(content, "\nq "), strings.Count(content, "Q\n")
			assert.Equal(t, Q, q, "unbalanced q/Q")
			for _, op := range []string{
				"1 0 0 rg\n0 0 30 30 re f\n", "40 370 120 60 re W n\n", "[6 3] 0 d\n", "[] 0 d\n", "1 J\n", "2 J\n",
				"330 470 100 50 re S\n", " gs\n", "W n\n", "f*\n", " c\n", "h\n", "1.5 Tc 8 Tw ", "0 Tc 0 Tw ",
				"q 100 0 0 -100 50 338 cm /Im1 Do Q\n", "0.939693 0.34202 -0.34202 0.939693 0 0 cm\n", "1.5 0 0 1.5 0 0 cm\n",
				`(Standard Helvetica: quotes \223x\224 \226 caf\351 \2435 \(parens\) \\ \225 100\200) Tj`,
				"unencodable: ?) Tj",
			} {
				assert.Contains(t, content, op, "page 1 content")
			}
			assert.NotContains(t, content, "-0 ", "badly formatted number in content")
			assert.NotContains(t, content, "e-", "badly formatted number in content")
			assert.NotContains(t, content, "NaN", "badly formatted number in content")

			// Page 2: grayscale conversion.
			content2 := string(p.data(t, refOf(t, p.objs[pageIDs[1]].dict, "/Contents")))
			assert.Contains(t, content2, "0.299 g\n20 20 100 50 re f\n", "grayscale conversion")
			assert.Contains(t, content2, "0.587 G\n", "grayscale conversion")

			// Annotations.
			assert.Len(t, p.find("/Subtype /Link"), 4, "link annotations (out-of-range target dropped)")
			for _, n := range p.find("/Subtype /Link") {
				assert.Contains(t, p.objs[n].dict, "/Border [0 0 0]", "link without border")
			}
			_, uri := p.one(t, "/URI (https://example.com/a%20b?q=%C3%BC)")
			assert.Contains(t, uri.dict, "/Rect [40 158 110 172]", "link rect")
			// The link inside the rotated, scaled group covers its bounding box.
			_, rot := p.one(t, "/URI (https://example.com/rotated)")
			m := regexp.MustCompile(`/Rect \[([\d.]+) ([\d.]+) ([\d.]+) ([\d.]+)\]`).FindStringSubmatch(rot.dict)
			require.NotNil(t, m, "no rect: %s", rot.dict)
			var r [4]float64
			for i := range r {
				r[i], _ = strconv.ParseFloat(m[i+1], 64)
			}
			assert.InDelta(t, 260-30*math.Sin(rad20), r[0], 0.01, "transformed link rect %v", r)
			assert.InDelta(t, 842-580, r[3], 0.01, "transformed link rect %v", r)
			assert.InDelta(t, 260+90*math.Cos(rad20), r[2], 0.01, "transformed link rect %v", r)
			assert.InDelta(t, 842-580-90*math.Sin(rad20)-30*math.Cos(rad20), r[1], 0.01, "transformed link rect %v", r)
			_, goTo := p.one(t, "/Subtype /Link", fmt.Sprintf("/Dest [%d 0 R /XYZ 0 200 null]", pageIDs[2]))
			_ = goTo
			p.one(t, "/Subtype /Link", fmt.Sprintf("/Dest [%d 0 R /XYZ 0 842 null]", pageIDs[0]))
			if assert.Contains(t, page1, "/Annots [", "page 1 annots") {
				assert.Equal(t, 7, strings.Count(suffixFrom(t, page1, "/Annots"), " 0 R"), "page 1 annots: %s", page1)
			}

			// Outlines.
			_, root := p.one(t, "/Type /Outlines")
			assert.Contains(t, root.dict, "/Count 6", "outline root")
			_, ch1 := p.one(t, "/Title (Chapter 1)")
			assert.Contains(t, ch1.dict, "/Count 3", "chapter 1")
			assert.Contains(t, ch1.dict, "/Next", "chapter 1")
			assert.NotContains(t, ch1.dict, "/Prev", "chapter 1")
			assert.Contains(t, ch1.dict, fmt.Sprintf("/Dest [%d 0 R /XYZ 0 842 null]", pageIDs[0]), "chapter 1")
			_, sec := p.one(t, "/Title <FEFF00530065006300740069006F006E00200031002E0031002020130020") // "Section 1.1 – "
			assert.Contains(t, sec.dict, "/XYZ 0 612 null", "section")
			_, deep := p.one(t, "/Title (Deep \\(page 3\\))")
			assert.Contains(t, deep.dict, fmt.Sprintf("/Dest [%d 0 R /XYZ 0 400 null]", pageIDs[2]), "deep")
			_, nowhere := p.one(t, "/Title (Nowhere)")
			assert.NotContains(t, nowhere.dict, "/Dest", "out-of-range outline kept a destination")

			// Form fields.
			_, name := p.one(t, "/FT /Tx", "/T (name)")
			for _, want := range []string{"/V <FEFF005A006F00EB00200053006D006900740068>", "/DA (/Helv 11 Tf 0 g)", "/Subtype /Widget", "/Rect [40 112 190 132]", fmt.Sprintf("/P %d 0 R", pageIDs[0])} {
				assert.Contains(t, name.dict, want, "text field")
			}
			assert.NotContains(t, name.dict, "/Ff", "single-line field has flags")
			ap := string(p.data(t, refOf(t, name.dict, "/N")))
			assert.Contains(t, ap, `(Zo\353 Smith) Tj`, "text field appearance")
			_, notes := p.one(t, "/FT /Tx", "/T (notes)")
			assert.Contains(t, notes.dict, "/Ff 4096", "multiline")
			_, agree := p.one(t, "/FT /Btn", "/T (agree)")
			assert.Contains(t, agree.dict, "/V /Yes /AS /Yes", "checkbox")
			on, off := p.data(t, refOf(t, agree.dict, "/Yes")), p.data(t, refOf(t, agree.dict, "/Off"))
			assert.Greater(t, len(on), len(off), "checkbox on appearance has no tick")
			_, spam := p.one(t, "/FT /Btn", "/T (spam)")
			assert.Contains(t, spam.dict, "/V /Off /AS /Off", "checkbox")

			// ExtGState.
			_, gs := p.one(t, "/Type /ExtGState")
			assert.Contains(t, gs.dict, "/ca 0.5 /CA 0.25", "extgstate")
			assert.Contains(t, page1, "/Group", "page with transparency lacks a transparency group")

			// Images.
			jpegs := p.find("/Subtype /Image", "/DCTDecode")
			require.Len(t, jpegs, 2, "JPEG images")
			photoObj := p.objs[jpegs[0]]
			assert.Contains(t, photoObj.dict, "/Width 120 /Height 80 /ColorSpace /DeviceRGB", "JPEG was not embedded as-is")
			assert.Equal(t, photoJPEG(t, 120, 80, false), photoObj.stream, "JPEG was not embedded as-is")
			grayObj := p.objs[jpegs[1]]
			if assert.Contains(t, grayObj.dict, "/Width 30 /Height 20 /ColorSpace /DeviceGray", "downscaled gray JPEG") {
				cfg, err := jpeg.DecodeConfig(bytes.NewReader(grayObj.stream))
				assert.NoError(t, err, "re-encoded JPEG")
				assert.Equal(t, 30, cfg.Width, "re-encoded JPEG")
				assert.Equal(t, color.GrayModel, cfg.ColorModel, "re-encoded JPEG")
			}
			masked := p.find("/Subtype /Image", "/SMask")
			require.Len(t, masked, 3, "images with soft masks")
			rgbImg := p.objs[masked[0]]
			assert.Contains(t, rgbImg.dict, "/Width 96 /Height 96 /ColorSpace /DeviceRGB /BitsPerComponent 8", "alpha png")
			assert.Len(t, p.data(t, masked[0]), 96*96*3, "rgb data")
			mask := p.objs[refOf(t, rgbImg.dict, "/SMask")]
			maskData := p.data(t, refOf(t, rgbImg.dict, "/SMask"))
			assert.Contains(t, mask.dict, "/ColorSpace /DeviceGray", "soft mask")
			require.Len(t, maskData, 96*96, "soft mask")
			assert.Equal(t, byte(0), maskData[0], "soft mask")
			assert.Equal(t, byte(255), maskData[48*96+48], "soft mask")
			// NRGBA values must survive the premultiplied round trip at full alpha.
			px := p.data(t, masked[0])[3*(48*96+48):][:3]
			assert.Equal(t, []byte{127, 40, 127}, px, "center pixel")
			grayCount := 0
			for _, n := range masked {
				if strings.Contains(p.objs[n].dict, "/ColorSpace /DeviceGray") {
					grayCount++
					assert.Len(t, p.data(t, n), 96*96, "gray image sample count")
				}
			}
			assert.Equal(t, 1, grayCount, "gray soft-masked images (added in grayscale mode)")

			// Fonts.
			_, helv := p.one(t, "/BaseFont /Helvetica ")
			assert.Contains(t, helv.dict, "/Subtype /Type1", "standard font")
			assert.Contains(t, helv.dict, "/Encoding /WinAnsiEncoding", "standard font")
			p.one(t, "/BaseFont /Times-Italic ")
			if sansFace(400, false) != nil {
				checkEmbeddedFont(t, p, sansFace(400, false), content+content2)
			}
		})
	}
}

const rad20 = 20 * math.Pi / 180

// checkEmbeddedFont validates the Type0 font objects for face and that the
// text drawn with it can be recovered through the ToUnicode map.
func checkEmbeddedFont(t *testing.T, p *parsedPDF, face *font.Face, content string) {
	t.Helper()
	ps := face.PostScriptName()
	n, type0 := p.one(t, "/Subtype /Type0", "+"+ps+" ")
	assert.Regexp(t, `/BaseFont /[A-Z]{6}\+`+regexp.QuoteMeta(ps)+` `, type0.dict, "type0")
	assert.Contains(t, type0.dict, "/Encoding /Identity-H", "type0")
	cid := p.objs[refOf(t, type0.dict, "/DescendantFonts")]
	for _, want := range []string{"/Subtype /CIDFontType2", "/CIDToGIDMap /Identity", "/DW 1000", "/W [", "/Registry (Adobe)", "/Ordering (Identity)"} {
		assert.Contains(t, cid.dict, want, "CID font")
	}
	desc := p.objs[refOf(t, cid.dict, "/FontDescriptor")]
	for _, want := range []string{"/Type /FontDescriptor", "/FontName /", "/Flags 4", "/FontBBox [", "/ItalicAngle 0", "/Ascent ", "/Descent -", "/CapHeight ", "/StemV ", "/FontFile2 "} {
		assert.Contains(t, desc.dict, want, "descriptor")
	}
	fileID := refOf(t, desc.dict, "/FontFile2")
	ttf := p.data(t, fileID)
	assert.Contains(t, p.objs[fileID].dict, fmt.Sprintf("/Length1 %d", len(ttf)), "Length1 mismatch (%d bytes)", len(ttf))
	// The embedded file must be a loadable TrueType font with the same advances.
	c := font.NewEmptyCollection()
	require.NoError(t, c.AddData(ttf, "Embedded", 400, false), "embedded font does not parse")
	emb := c.Match([]string{"Embedded"}, 400, false)
	orig, _ := os.ReadFile("/System/Library/Fonts/Supplemental/Arial.ttf")
	if ps == "ArialMT" && len(orig) > 0 {
		assert.LessOrEqual(t, len(ttf), len(orig)/3, "font not subset: %d of %d bytes", len(ttf), len(orig))
	}

	// ToUnicode: glyph id => text.
	cmap := string(p.data(t, refOf(t, type0.dict, "/ToUnicode")))
	assert.Contains(t, cmap, "begincodespacerange\n<0000> <FFFF>", "ToUnicode CMap")
	assert.Contains(t, cmap, "endcmap", "ToUnicode CMap")
	toUni := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^<([0-9A-F]{4})> <([0-9A-F]+)>$`).FindAllStringSubmatch(cmap, -1) {
		var units []uint16
		for i := 0; i < len(m[2]); i += 4 {
			u, _ := strconv.ParseUint(m[2][i:i+4], 16, 16)
			units = append(units, uint16(u))
		}
		var s []rune
		for i := 0; i < len(units); i++ {
			r := rune(units[i])
			if r >= 0xD800 && r < 0xDC00 && i+1 < len(units) {
				r = 0x10000 + (r-0xD800)<<10 + rune(units[i+1]) - 0xDC00
				i++
			}
			s = append(s, r)
		}
		toUni[m[1]] = string(s)
	}
	// Extract the text shown in this font from the content streams.
	resName := regexp.MustCompile(`/(F\d+) ` + strconv.Itoa(n) + ` 0 R`).FindStringSubmatch(func() string {
		for _, id := range p.find("/Type /Page ") {
			if strings.Contains(p.objs[id].dict, fmt.Sprintf(" %d 0 R", n)) {
				return p.objs[id].dict
			}
		}
		return ""
	}())
	require.NotNil(t, resName, "font is not in any page's resources")
	var extracted strings.Builder
	widths := suffixFrom(t, cid.dict, "/W [")
	// The font is set only when it changes, so follow Tf across lines; each
	// DrawText is one line.
	tf := regexp.MustCompile(`/(F\d+) [\d.]+ Tf `)
	cur := ""
	for line := range strings.SplitSeq(content, "\n") {
		if m := tf.FindStringSubmatchIndex(line); m != nil {
			cur, line = line[m[2]:m[3]], line[m[1]:]
		}
		if cur != resName[1] || !strings.HasSuffix(line, "Tj") && !strings.HasSuffix(line, "TJ") {
			continue
		}
		for _, m := range regexp.MustCompile(`<([0-9A-F]+)>`).FindAllStringSubmatch(line, -1) {
			for i := 0; i < len(m[1]); i += 4 {
				code := m[1][i : i+4]
				s, ok := toUni[code]
				assert.True(t, ok, "glyph %s has no ToUnicode entry", code)
				extracted.WriteString(s)
				gid, _ := strconv.ParseUint(code, 16, 16)
				assert.InDelta(t, face.GlyphAdvance(uint16(gid)), emb.GlyphAdvance(uint16(gid)), 1e-9, "glyph %s: embedded advance differs", code)
			}
		}
		extracted.WriteByte('\n')
	}
	text := extracted.String()
	for _, want := range []string{"Embedded TrueType: Héllo Wörld € — Ж ß\n", "char spacing 2pt, word spacing 10pt applied\n", "shared font: Wörld "} {
		assert.Contains(t, text, want, "extracted text")
	}
	// Width of 'H' must appear in /W.
	w := num(face.Advance('H'))
	assert.Contains(t, widths, w, "/W lacks the advance of H")
	// Word spacing for two-byte codes is done with TJ adjustments.
	space := fmt.Sprintf("%04X", face.GlyphID(' '))
	assert.Contains(t, content, space+"> -833.333 <", "word spacing adjustment for Type0 text")
	assert.Contains(t, content, "] TJ\n", "word spacing adjustment for Type0 text")
	assert.Contains(t, content, " Tf 2 Tc 1 0 0 -1 40 100 Tm [<", "char spacing for Type0 text")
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

// TestRasterize renders page 1 with macOS's own PDF engine as an end-to-end
// validity check.
func TestRasterize(t *testing.T) {
	sips, err := exec.LookPath("sips")
	if err != nil {
		t.Skip("sips not available")
	}
	dir := os.Getenv("PDF_TEST_OUT")
	if dir == "" {
		dir = t.TempDir()
	}
	pdfPath, pngPath := filepath.Join(dir, "showcase.pdf"), filepath.Join(dir, "showcase.png")
	require.NoError(t, os.WriteFile(pdfPath, render(t, showcase(t, true)), 0o644))
	if err := os.Remove(pngPath); !errors.Is(err, fs.ErrNotExist) {
		require.NoError(t, err)
	}
	out, err := exec.CommandContext(t.Context(), sips, "-s", "format", "png", "-Z", "1684", pdfPath, "--out", pngPath).CombinedOutput()
	require.NoError(t, err, "sips failed:\n%s", out)
	raw, err := os.ReadFile(pngPath)
	require.NoError(t, err, "sips produced no output:\n%s", out)
	img, err := png.Decode(bytes.NewReader(raw))
	require.NoError(t, err)
	b := img.Bounds()
	sx, sy := float64(b.Dx())/595, float64(b.Dy())/842
	at := func(x, y float64) (r, g, bl int) {
		// Composite over white paper: sips leaves unpainted areas transparent.
		pr, pg, pb, pa := img.At(b.Min.X+int(x*sx), b.Min.Y+int(y*sy)).RGBA()
		over := func(c uint32) int { return int((c + 0xFFFF - pa) >> 8) }
		return over(pr), over(pg), over(pb)
	}
	type probe struct {
		name       string
		x, y       float64
		r, g, b    int
		rt, gt, bt int // tolerances
	}
	for _, pr := range []probe{
		{"top-left red marker (y-down origin)", 15, 15, 255, 0, 0, 80, 80, 80},
		{"bottom-right blue marker", 580, 827, 0, 0, 255, 80, 80, 80},
		{"white paper", 300, 40, 255, 255, 255, 5, 5, 5},
		{"alpha image: transparent corner shows the stripe", 64, 241, 255, 217, 51, 80, 80, 80},
		{"alpha image: transparent corner shows paper", 54, 240, 255, 255, 255, 12, 12, 12},
		{"alpha image: opaque center", 100, 288, 127, 40, 127, 80, 80, 80},
		{"JPEG top-left is dark blue-ish", 184, 242, 5, 5, 128, 80, 80, 80},
		{"JPEG bottom-right is yellow-ish/pink", 326, 334, 250, 250, 128, 80, 80, 80},
		{"GIF transparent half shows backdrop", 480, 260, 204, 204, 255, 12, 12, 12},
		{"GIF opaque half is green", 540, 260, 0, 160, 0, 80, 80, 80},
		{"clip rect: outside stays white", 170, 400, 255, 255, 255, 5, 5, 5},
		{"clip circle: center shows image", 240, 405, 115, 127, 128, 60, 60, 40},
		{"clip circle: corner of image clipped away", 193, 368, 255, 255, 255, 5, 5, 5},
		{"even-odd ring: hole", 370, 405, 255, 255, 255, 5, 5, 5},
		{"even-odd ring: band", 397, 405, 26, 128, 128, 80, 80, 80},
		{"square-cap thick line", 150, 516, 0, 0, 0, 30, 30, 30},
		{"opacity: red alone", 50, 570, 255, 0, 0, 80, 80, 80},
		{"opacity: blue over red blends", 100, 590, 128, 0, 128, 80, 80, 80},
		{"opacity: blue over paper", 150, 630, 128, 128, 255, 80, 80, 80},
		{"fill color restored after Q", 176, 566, 255, 0, 0, 80, 80, 80},
		{"translated curve fill", 480, 610, 0, 153, 0, 80, 80, 80},
	} {
		r, g, bl := at(pr.x, pr.y)
		assert.LessOrEqual(t, abs(r-pr.r), pr.rt, "%s: red at (%v, %v) = %d, want about %d", pr.name, pr.x, pr.y, r, pr.r)
		assert.LessOrEqual(t, abs(g-pr.g), pr.gt, "%s: green at (%v, %v) = %d, want about %d", pr.name, pr.x, pr.y, g, pr.g)
		assert.LessOrEqual(t, abs(bl-pr.b), pr.bt, "%s: blue at (%v, %v) = %d, want about %d", pr.name, pr.x, pr.y, bl, pr.b)
	}
	// Text must have left ink on its line; the rules under the text end
	// where the text does (so advances, Tc and TJ spacing agree with the font metrics).
	ink := func(x0, x1, y0, y1 float64) int {
		n := 0
		for y := y0; y < y1; y += 0.5 {
			for x := x0; x < x1; x += 0.5 {
				if r, g, bl := at(x, y); r+g+bl < 300 {
					n++
				}
			}
		}
		return n
	}
	assert.GreaterOrEqual(t, ink(40, 400, 148, 162), 300, "standard font text dark samples")
	if sans := sansFace(400, false); sans != nil {
		assert.GreaterOrEqual(t, ink(40, 400, 52, 72), 300, "embedded font text dark samples")
		s := "char spacing 2pt, word spacing 10pt applied"
		end := 40 + textWidth(sans, 12, s, 2, 10)
		assert.GreaterOrEqual(t, ink(end-9, end-1.5, 90, 101), 10, "spaced text does not reach its computed end (samples)")
		assert.Zero(t, ink(end+1, end+30, 90, 101), "spaced text runs past its computed end (samples)")
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestPDFKit opens the showcase with Apple's PDFKit (when available) and
// checks the page count, metadata, outline and extracted text, which
// exercises the ToUnicode maps with an independent implementation.
func TestPDFKit(t *testing.T) {
	osascript, err := exec.LookPath("osascript")
	if err != nil {
		t.Skip("osascript not available")
	}
	path := filepath.Join(t.TempDir(), "showcase.pdf")
	require.NoError(t, os.WriteFile(path, render(t, showcase(t, true)), 0o644))
	const script = `ObjC.import('PDFKit');
function run(argv) {
  var doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(argv[0]));
  if (doc.isNil()) return "FAILED TO OPEN";
  var out = "pages=" + doc.pageCount + "\n";
  var attrs = doc.documentAttributes;
  out += "title=" + ObjC.unwrap(attrs.objectForKey("Title")) + "\nauthor=" + ObjC.unwrap(attrs.objectForKey("Author")) + "\n";
  for (var i = 0; i < doc.pageCount; i++) {
    var pg = doc.pageAtIndex(i);
    out += "annots=" + pg.annotations.count + "\n" + ObjC.unwrap(pg.string) + "\n";
  }
  function walk(o, depth) {
    for (var i = 0; i < o.numberOfChildren; i++) {
      var c = o.childAtIndex(i), d = c.destination;
      out += "outline" + depth + ": " + ObjC.unwrap(c.label) + (d.isNil() ? " (none)" : " -> " + doc.indexForPage(d.page) + " @" + d.point.y) + "\n";
      walk(c, depth + 1);
    }
  }
  if (!doc.outlineRoot.isNil()) walk(doc.outlineRoot, 0);
  return out;
}`
	raw, err := exec.CommandContext(t.Context(), osascript, "-l", "JavaScript", "-e", script, path).CombinedOutput()
	out := string(raw)
	if err != nil || !strings.HasPrefix(out, "pages=") {
		require.NotContains(t, out, "FAILED TO OPEN", "PDFKit could not open the document")
		t.Skipf("PDFKit scripting unavailable: %v\n%s", err, out)
	}
	wants := []string{
		"pages=3\n", "title=Showcase\n", "author=Zoë — tester\n", "annots=7\n", "annots=0\n", "annots=1\n",
		"Standard Helvetica: quotes “x” – café £5 (parens) \\ • 100€",
		"Helvetica-Bold spaced: char 1.5pt word 8pt",
		"unencodable: ?",
		"Page 3: link target at y=300",
		"outline0: Chapter 1 -> 0 @842\n",
		"outline1: Section 1.1 – images -> 0 @612\n",
		"outline2: Deep (page 3) -> 2 @400\n",
		"outline0: Chapitre «deux» ✓ -> 2 @500\n",
		"outline0: Nowhere (none)\n",
	}
	if sansFace(400, false) != nil {
		wants = append(wants, "Embedded TrueType: Héllo Wörld € — Ж ß", "char spacing 2pt, word spacing 10pt applied", "shared font: Wörld")
	}
	for _, want := range wants {
		assert.Contains(t, out, want, "PDFKit output")
	}
	if t.Failed() {
		t.Log(out)
	}
}

func TestFieldNamesAreUnique(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(200, 200)
	p.TextField("field2", "a", 10, 10, 80, 20, 0, false)
	p.TextField("", "b", 10, 40, 80, 20, 0, false)
	p.TextField("", "c", 10, 70, 80, 20, 0, false)
	p.Checkbox("field2", false, 10, 100, 12, 12)
	p.TextField("user.email", "d", 10, 130, 80, 20, 0, false)
	p.TextField("user_email", "e", 10, 160, 80, 20, 0, false)
	pp := parsePDF(t, render(t, d))

	seen := map[string]bool{}
	for _, n := range pp.find("/Subtype /Widget") {
		m := regexp.MustCompile(`/T \(([^)]*)\)`).FindStringSubmatch(pp.objs[n].dict)
		require.NotNil(t, m, "widget %d has no /T", n)
		assert.False(t, seen[m[1]], "duplicate field name %q", m[1])
		seen[m[1]] = true
	}
	assert.Equal(t, map[string]bool{"field2": true, "field3": true, "field4": true, "field2_2": true, "user_email": true, "user_email_2": true}, seen, "field names")
}
