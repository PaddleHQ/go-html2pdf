// Package pdf writes PDF 1.4 documents, or PDF 1.5 to 1.7 when PDF/A,
// object streams or encryption need a later version.
//
// All page coordinates are in points with the origin at the top-left corner
// of the page and y growing downwards; the package converts to PDF's native
// bottom-left space.
package pdf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/md5" //nolint:gosec // MD5 digest for the trailer /ID, as ISO 32000-1 14.4 recommends; not used for security
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// Info is the document information dictionary. Empty fields are omitted, as
// is a zero Created time. A zero Modified time defaults to Created. Lang,
// the natural language of the document as a BCP 47 tag, goes into the
// catalog rather than the Info dictionary. The same values are written to
// the XMP metadata when it is enabled.
type Info struct {
	Title, Author, Subject, Keywords, Creator, Producer string
	Created, Modified                                   time.Time
	Lang                                                string
}

// Document is a PDF under construction. It is not safe for concurrent use.
type Document struct {
	Info Info

	compress bool
	gray     bool
	pages    []*Page

	resources []*resource // every registered resource, in registration order
	resCount  [len(resKinds)]int
	fonts     registry[*font.Face, fontRes]
	images    registry[imageKey, Image]
	gstates   registry[[2]float64, extGState]
	blends    registry[string, extGState]

	maxImagePixels, maxDecodedPixels int64 // see SetImageLimits
	decodedPixels                    int64
	imageBudgetHit                   bool

	shadings  registry[string, Shading]
	patterns  registry[patternKey, pattern]
	softMasks []*softMask
	groups    []*transparencyGroup
	// colorGlyphs are the color glyph forms by glyph; nil for a glyph
	// without a color drawing.
	colorGlyphs map[colorGlyphKey]*transparencyGroup
	colorWork   int // spent drawing them, see maxColorWork

	outlines []*OutlineItem
	fields   []*field
	// fieldNames holds the fully qualified names of the fields added so far.
	fieldNames map[string]bool
	meta       metaState
	tags       tagState

	encryption *encryption // see SetEncryption
	objStreams bool        // see SetObjectStreams

	written bool
}

// New returns an empty document with stream compression enabled.
func New() *Document {
	return &Document{
		compress: true,
	}
}

// SetCompression turns Flate compression of content streams, fonts, images
// and ToUnicode maps on or off. It is on by default.
func (d *Document) SetCompression(on bool) { d.compress = on }

// SetGrayscale makes every color set from now on be converted to DeviceGray
// luminance and every image added from now on be stored in grayscale.
func (d *Document) SetGrayscale(on bool) { d.gray = on }

// AddPage appends a page of the given size in points.
func (d *Document) AddPage(width, height float64) *Page {
	p := &Page{width: width, height: height, doc: d, gs: initialGState}
	p.buf.Grow(4 << 10)
	// Flip the y axis once, so all drawing happens in top-left coordinates.
	p.opNums("cm", 1, 0, 0, -1, 0, height)
	d.pages = append(d.pages, p)
	return p
}

// NumPages returns the number of pages added so far.
func (d *Document) NumPages() int { return len(d.pages) }

// pdfWriter serializes indirect objects and records their offsets.
type pdfWriter struct {
	w        *bufio.Writer
	n        int64
	xref     []xrefEntry // indexed by object number; entry 0 unused
	sum      hash.Hash
	compress bool
	err      error

	enc    *encryptor // non-nil when the document is encrypted
	objStm *objStream // non-nil when objects go into object streams
}

// Write implements io.Writer for printf. The first error is kept in w.err,
// which WriteTo returns, and is returned by every later call: the output
// is unusable after a failed write, so callers need not check each one.
func (w *pdfWriter) Write(b []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.w.Write(b)
	w.n += int64(n)
	w.sum.Write(b[:n])
	w.fail(err)
	return n, w.err
}

// fail records err, if it is the first error, as the error of WriteTo.
func (w *pdfWriter) fail(err error) {
	if err != nil && w.err == nil {
		w.err = err
	}
}

// write writes b; an error is recorded in w.err (see Write).
func (w *pdfWriter) write(b []byte) { _, _ = w.Write(b) }

// printf writes formatted output; an error is recorded in w.err (see Write).
func (w *pdfWriter) printf(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

// alloc reserves an object number.
func (w *pdfWriter) alloc() int {
	w.xref = append(w.xref, xrefEntry{})
	return len(w.xref) - 1
}

// object writes a non-stream object with the given body, or adds it to an
// object stream. Strings in body must come from an objBuf (see objectWith).
func (w *pdfWriter) object(id int, body string) {
	if w.packs(id) {
		w.addToObjStm(id, body)
		return
	}
	w.xref[id] = xrefEntry{off: w.n}
	w.printf("%d 0 obj\n%s\nendobj\n", id, body)
}

// Flate compressors and their output buffers are reused across streams (and
// documents): a zlib.Writer carries several hundred KB of state, so creating
// one per stream dominated the allocations of writing a document.
var (
	zlibPool = sync.Pool{New: func() any { return zlib.NewWriter(nil) }}
	bufPool  = sync.Pool{New: func() any { return new(bytes.Buffer) }}
)

// maxPooledBuf caps the buffers returned to bufPool, so one huge stream does
// not pin its memory for the life of the process.
const maxPooledBuf = 4 << 20

// stream writes a stream object. dict holds extra dictionary entries (without
// the enclosing brackets); flate requests compression when it is enabled.
// The data is encrypted, after compression, when the document is.
func (w *pdfWriter) stream(id int, dict string, data []byte, flate bool) {
	if w.err != nil {
		return // the output is already unusable: skip compression
	}
	if flate && w.compress {
		buf, err := deflate(data)
		w.fail(err)
		defer putBuf(buf)
		data = buf.Bytes()
		dict += " /Filter /FlateDecode"
	}
	if w.enc != nil {
		data = w.enc.encrypt(id, data)
	}
	w.xref[id] = xrefEntry{off: w.n}
	w.printf("%d 0 obj\n<< %s /Length %d >>\nstream\n", id, strings.TrimSpace(dict), len(data))
	w.write(data)
	w.printf("\nendstream\nendobj\n")
}

// deflate returns data Flate-compressed into a pooled buffer, which the
// caller hands back with putBuf. Writing to a bytes.Buffer cannot fail, but
// any error is returned all the same.
func deflate(data []byte) (*bytes.Buffer, error) {
	buf, ok := bufPool.Get().(*bytes.Buffer)
	if !ok {
		buf = new(bytes.Buffer)
	}
	buf.Reset()
	zw, ok := zlibPool.Get().(*zlib.Writer)
	if !ok {
		zw = zlib.NewWriter(nil)
	}
	zw.Reset(buf)
	_, err := zw.Write(data)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	zw.Reset(nil) // drop the reference to buf
	zlibPool.Put(zw)
	return buf, err
}

// putBuf returns a buffer from deflate to the pool unless it is too large.
func putBuf(buf *bytes.Buffer) {
	if buf.Cap() <= maxPooledBuf {
		bufPool.Put(buf)
	}
}

// Fixed object numbers of the catalog and the page tree root; WriteTo reserves
// them first so pages can refer to their parent before it is written.
const catalogObj, pagesObj = 1, 2

func ref(id int) string { return fmt.Sprintf("%d 0 R", id) }

// errWrittenTwice is returned by a second call of WriteTo.
var errWrittenTwice = errors.New("pdf: WriteTo called twice")

// WriteTo serializes the document. It may be called only once.
func (d *Document) WriteTo(dst io.Writer) (int64, error) {
	if d.written {
		return 0, errWrittenTwice
	}
	out, err := d.resolveOutput()
	if err != nil {
		return 0, err
	}
	d.written = true

	sum := md5.New() //nolint:gosec // trailer /ID digest, ISO 32000-1 14.4; changing it would change the output
	w := &pdfWriter{w: bufio.NewWriterSize(dst, 64<<10), sum: sum, compress: d.compress}
	w.xref = make([]xrefEntry, pagesObj+1)
	w.apply(out)
	w.printf("%%PDF-%s\n%%\xE2\xE3\xCF\xD3\n", out.version)

	catalogID, pagesID := catalogObj, pagesObj
	for _, p := range d.pages {
		p.id = w.alloc()
	}
	d.prepareStructure(w)
	if len(d.fields) > 0 {
		d.fontFor(font.Standard("Helvetica")) // the form font, /Helv
	}
	if err := d.writeBody(w); err != nil {
		return w.n, err
	}
	d.writePageTree(w, pagesID)
	w.objectWith(catalogID, func(o *objBuf) string { return d.catalog(o, pagesID) })

	infoID := w.alloc()
	w.objectWith(infoID, d.infoDict)

	w.finish(catalogID, infoID)
	w.fail(w.w.Flush())
	return w.n, w.err
}

// writeBody writes the fonts, images, graphics states, shadings, transparency
// groups, form fields and pages, in that order.
func (d *Document) writeBody(w *pdfWriter) error {
	for _, f := range d.fonts.list {
		if err := f.write(w); err != nil {
			return err
		}
	}
	for _, img := range d.images.list {
		img.write(w)
	}
	for _, g := range d.gstates.list {
		g.id = w.alloc()
		w.object(g.id, fmt.Sprintf("<< /Type /ExtGState /ca %s /CA %s >>", num(g.fill), num(g.stroke)))
	}
	for _, g := range d.blends.list {
		g.id = w.alloc()
		w.object(g.id, fmt.Sprintf("<< /Type /ExtGState /BM /%s >>", g.blend))
	}
	d.writeShadings(w)
	d.writeGroups(w)
	for _, f := range d.fields {
		f.write(w, d)
	}
	for _, p := range d.pages {
		p.write(w)
	}
	return nil
}

// writePageTree writes the page tree root, object pagesID.
func (d *Document) writePageTree(w *pdfWriter, pagesID int) {
	var kids strings.Builder
	for _, p := range d.pages {
		kids.WriteString(ref(p.id))
		kids.WriteByte(' ')
	}
	w.object(pagesID, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.TrimSpace(kids.String()), len(d.pages)))
}

// catalog writes the objects the catalog refers to (outlines, structure
// tree, metadata) and returns the catalog dictionary, built through o.
func (d *Document) catalog(o *objBuf, pagesID int) string {
	w := o.w
	catalog := "<< /Type /Catalog /Pages " + ref(pagesID)
	if len(d.outlines) > 0 {
		catalog += " /Outlines " + ref(d.writeOutlines(w)) + " /PageMode /UseOutlines"
	}
	if len(d.fields) > 0 {
		catalog += d.acroForm(o)
	}
	catalog += d.writeStructure(w)
	catalog += d.writeMetadata(o)
	catalog += w.catalogExtensions()
	return catalog + " >>"
}

// acroForm returns the /AcroForm catalog entry, preceded by a space.
func (d *Document) acroForm(o *objBuf) string {
	var fields strings.Builder
	for _, f := range d.fields {
		fields.WriteString(ref(f.id))
		fields.WriteByte(' ')
	}
	helv := d.fonts.get(font.Standard("Helvetica"))
	return fmt.Sprintf(" /AcroForm << /Fields [%s] /NeedAppearances true /DR << /Font << /Helv %s >> >> /DA %s >>",
		strings.TrimSpace(fields.String()), ref(helv.id), o.str([]byte("/Helv 0 Tf 0 g")))
}

func (d *Document) infoDict(o *objBuf) string {
	var b strings.Builder
	b.WriteString("<<")
	add := func(key, val string) {
		if val != "" {
			b.WriteString(" /" + key + " " + o.text(val))
		}
	}
	add("Title", metaText(d.Info.Title))
	add("Author", metaText(d.Info.Author))
	add("Subject", metaText(d.Info.Subject))
	add("Keywords", metaText(d.Info.Keywords))
	add("Creator", metaText(d.Info.Creator))
	add("Producer", metaText(d.Info.Producer))
	if !d.Info.Created.IsZero() {
		b.WriteString(" /CreationDate " + o.str([]byte(pdfDate(d.Info.Created))))
	}
	if m := d.modified(); !m.IsZero() {
		b.WriteString(" /ModDate " + o.str([]byte(pdfDate(m))))
	}
	b.WriteString(" >>")
	return b.String()
}

// pdfDate formats t as D:YYYYMMDDHHmmSS+HH'mm'.
func pdfDate(t time.Time) string {
	_, off := t.Zone()
	sign := '+'
	if off < 0 {
		sign, off = '-', -off
	}
	return fmt.Sprintf("D:%s%c%02d'%02d'", t.Format("20060102150405"), sign, off/3600, off%3600/60)
}
