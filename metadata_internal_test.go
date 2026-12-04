package html2pdf

import (
	"bytes"
	"encoding/xml"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const metaHTML = `<!doctype html><html lang="en-GB"><head><title>Page title</title>
<meta name="Author" content=" Jane   Doe "><meta name="description" content="What it is about">
<meta name="keywords" content="alpha, beta"><meta name="keywords" content="ignored"></head><body><p>Hello</p></body></html>`

func TestMetadataFromDocument(t *testing.T) {
	d := New(Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)))
	d.AddCoverHTML(`<p>cover without metadata</p>`)
	d.AddTOC()
	d.AddHTML(metaHTML)
	d.AddHTML(`<html lang="fr"><meta name="author" content="Second"><p>x</p>`)
	r := render(t, d)
	got := r.pdf.Info
	assert.Equal(t, "Page title", got.Title)
	assert.Equal(t, "Jane Doe", got.Author)
	assert.Equal(t, "What it is about", got.Subject)
	assert.Equal(t, "alpha, beta", got.Keywords)
	assert.Equal(t, "en-GB", got.Lang)
	assert.Equal(t, "go-html2pdf", got.Creator)
	assert.Equal(t, "go-html2pdf", got.Producer)
}

func TestMetadataOptions(t *testing.T) {
	clock := time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)
	d := New(Now(clock), Title("T & <x>"), Author("Ann"), Subject("Subj"), Keywords("k1, k2"),
		Creator("My App"), Lang("de-CH"), XMPMetadata(true))
	d.AddHTML(metaHTML)
	b, err := d.Bytes()
	require.NoError(t, err)
	s := string(b)
	for _, want := range []string{
		"/Title (T & <x>) /Author (Ann) /Subject (Subj) /Keywords (k1, k2) /Creator (My App) /Producer (go-html2pdf) " +
			"/CreationDate (D:20240309150400+00'00') /ModDate (D:20240309150400+00'00')",
		"/Lang (de-CH)", "/ViewerPreferences << /DisplayDocTitle true >>", "/Type /Metadata /Subtype /XML",
	} {
		assert.Contains(t, s, want, "output lacks %s", want)
	}
	assert.True(t, bytes.HasPrefix(b, []byte("%PDF-1.4\n")), "XMPMetadata alone must not make a PDF/A document")
	assert.NotContains(t, s, "pdfaid", "XMPMetadata alone must not make a PDF/A document")
	assert.NotContains(t, s, "/OutputIntents", "XMPMetadata alone must not make a PDF/A document")
	packet := xmpPacket(t, b)
	for _, want := range []string{
		"<rdf:li xml:lang=\"x-default\">T &amp; &lt;x&gt;</rdf:li>", "<rdf:li>Ann</rdf:li>",
		"<pdf:Keywords>k1, k2</pdf:Keywords>", "<xmp:CreatorTool>My App</xmp:CreatorTool>",
		"<xmp:CreateDate>2024-03-09T15:04:00+00:00</xmp:CreateDate>", "<rdf:li>de-CH</rdf:li>",
	} {
		assert.Contains(t, packet, want, "XMP lacks %s", want)
	}

	// Without the options nothing new is written but ModDate.
	d = New(Now(clock))
	d.AddHTML(`<p>x</p>`)
	b, err = d.Bytes()
	require.NoError(t, err)
	for _, unwanted := range []string{"/Metadata", "/Lang", "/ViewerPreferences", "/Author"} {
		assert.NotContains(t, string(b), unwanted, "default output has %s", unwanted)
	}
}

// xmpPacket returns the XMP packet of a PDF, checking that it is
// well-formed XML.
func xmpPacket(t *testing.T, pdf []byte) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<< /Type /Metadata /Subtype /XML /Length \d+ >>\nstream\n(.*?)\nendstream`).FindSubmatch(pdf)
	require.NotNil(t, m, "no XMP metadata stream")
	dec := xml.NewDecoder(bytes.NewReader(m[1]))
	for {
		if _, err := dec.Token(); err != nil {
			require.ErrorIs(t, err, io.EOF, "XMP is not well-formed")
			break
		}
	}
	return string(m[1])
}

// embeddableFonts skips the test when the machine has no font that can be
// embedded for the default sans-serif and the header font.
func embeddableFonts(t *testing.T) {
	t.Helper()
	c := font.NewCollection()
	for _, fam := range []string{"sans-serif", "Arial"} {
		if c.Match([]string{fam}, 400, false).IsStandard() {
			t.Skipf("no embeddable font for %s on this machine", fam)
		}
	}
}

func TestPDFA(t *testing.T) {
	embeddableFonts(t)
	gen := func(level PDFALevel) []byte {
		d := New(Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)), PDFA(level))
		d.AddTOC()
		d.AddHTML(`<html lang="en"><title>Archive</title><h1>Heading</h1><p style="opacity:.5">text <a href="https://example.com">link</a> <a href="#b">internal</a></p>
			<div style="background:linear-gradient(red, rgba(0,0,255,.5));height:20px"></div><h2 id="b">B</h2>`,
			HeaderLeft("[date]"), FooterRight("[page]/[topage]"))
		b, err := d.Bytes()
		require.NoError(t, err)
		return b
	}
	for _, level := range []PDFALevel{PDFA2b, PDFA3b} {
		b := gen(level)
		assert.True(t, bytes.Equal(b, gen(level)), "%s: two conversions with a fixed clock differ", level)
		assert.True(t, bytes.HasPrefix(b, []byte("%PDF-1.7\n%")), "%s: header %q", level, b[:9])
		packet := xmpPacket(t, b)
		part := strconv.Itoa(level.part())
		assert.Contains(t, packet, "<pdfaid:part>"+part+"</pdfaid:part>", "%s: XMP lacks the PDF/A identification", level)
		assert.Contains(t, packet, "<pdfaid:conformance>B</pdfaid:conformance>", "%s: XMP lacks the PDF/A identification", level)
		s := string(b)
		for _, want := range []string{"/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1", "/Lang (en)", "/FontFile2", "/F 4"} {
			assert.Contains(t, s, want, "%s: output lacks %s", level, want)
		}
		assert.NotContains(t, s, "/Subtype /Type1", "%s: unembedded font in PDF/A output", level)
	}
}

func TestPDFAErrors(t *testing.T) {
	for _, level := range []PDFALevel{PDFA3b + 1, 255} {
		d := New(PDFA(level))
		d.AddHTML(`<p>x</p>`)
		_, err := d.Bytes()
		assert.ErrorIs(t, err, ErrInvalidOption, "PDFA(%d)", level)
		assert.ErrorContains(t, err, "PDF/A", "PDFA(%d)", level)
	}

	d := New(PDFA(PDFA2b), EnableForms(true))
	d.AddHTML(`<input value="x">`)
	_, err := d.Bytes()
	assert.ErrorIs(t, err, ErrPDFA, "EnableForms")
	assert.ErrorContains(t, err, "EnableForms")

	// Only the standard fonts: text cannot be embedded.
	for _, c := range []struct{ name, html string }{
		{"text", `<p>x</p>`},
		{"svg text", `<svg width="50" height="20"><text y="10">x</text></svg>`},
	} {
		d = New(PDFA(PDFA2b))
		d.newFonts = font.NewEmptyCollection
		d.AddHTML(c.html)
		_, err = d.Bytes()
		assert.ErrorIs(t, err, ErrPDFA, "%s with standard fonts", c.name)
		assert.ErrorContains(t, err, "standard font", "%s with standard fonts", c.name)
		var wrapped interface{ Unwrap() []error }
		if assert.ErrorAs(t, err, &wrapped, "%s: wraps both errors", c.name) {
			assert.Len(t, wrapped.Unwrap(), 2, "%s: wraps ErrPDFA and pdf's error", c.name)
		}
	}
	d = New(PDFA(PDFA2b), FooterCenter("[page]"))
	d.newFonts = font.NewEmptyCollection
	d.AddHTML(`<div style="height:10px"></div>`)
	_, err = d.Bytes()
	assert.ErrorIs(t, err, ErrPDFA, "footer with standard fonts")

	// The same documents convert without PDF/A.
	d = New()
	d.newFonts = font.NewEmptyCollection
	d.AddHTML(`<p>x</p>`)
	_, err = d.Bytes()
	assert.NoError(t, err)
}

func TestPDFAMissingGlyph(t *testing.T) {
	embeddableFonts(t)
	d := New(PDFA(PDFA2b))
	d.AddHTML("<p>a\U0010FFFDb</p>")
	_, err := d.Bytes()
	assert.ErrorIs(t, err, ErrPDFA)
	assert.ErrorContains(t, err, "U+10FFFD")
}

// Err reports the option combinations conversion would reject, as invalid
// options, and the messages name the module once.
func TestErrReportsOptionCombinations(t *testing.T) {
	d := New(EncryptionCipher(CipherAES128), UserPassword("日本"))
	err := d.Err()
	require.ErrorIs(t, err, ErrInvalidOption)
	assert.Equal(t, 1, strings.Count(err.Error(), "html2pdf: "), err.Error())
	assert.NotContains(t, err.Error(), "pdf: AES")

	for name, d := range map[string]*Document{
		"encryption": New(PDFA(PDFA2b), UserPassword("x")),
		"forms":      func() *Document { d := New(PDFA(PDFA2b)); d.AddHTML("<p>x</p>", EnableForms(true)); return d }(),
	} {
		err := d.Err()
		assert.ErrorIs(t, err, ErrInvalidOption, name)
		assert.ErrorIs(t, err, ErrPDFA, name)
	}

	d = New(PDFA(PDFA2b))
	d.newFonts = font.NewEmptyCollection
	d.AddHTML(`<p>x</p>`)
	_, err = d.Bytes()
	require.ErrorIs(t, err, ErrPDFA)
	assert.NotContains(t, err.Error(), "pdf: PDF/A", "pdf's prefix repeated")
}
