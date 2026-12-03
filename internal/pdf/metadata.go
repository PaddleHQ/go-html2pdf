package pdf

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// Document-level metadata: the XMP stream, PDF/A identification, the sRGB
// output intent and the catalog entries that refer to them.

// metaState holds the metadata settings of a Document.
type metaState struct {
	xmp       bool
	pdfaPart  int        // 0 (none), 2 or 3: PDF/A-2b or PDF/A-3b
	noGlyph   *font.Face // first embedded face asked to draw a rune it lacks
	noGlyphOf rune
}

// SetXMP turns the XMP metadata stream on or off. It is off by default and
// always written for PDF/A.
func (d *Document) SetXMP(on bool) { d.meta.xmp = on }

// SetPDFA makes the document claim conformance with PDF/A-2b (part 2) or
// PDF/A-3b (part 3); 0 turns it off. A PDF/A document is written as PDF
// 1.7 with XMP metadata and an sRGB output intent, and WriteTo fails with
// an error from PDFAProblem when its content cannot conform.
func (d *Document) SetPDFA(part int) error {
	switch part {
	case 0, 2, 3:
		d.meta.pdfaPart = part
		return nil
	}
	return fmt.Errorf("%w: %d", errPDFAPart, part)
}

// Errors of SetPDFA and PDFAProblem. PDFAProblem adds the font and character
// concerned after a colon.
var (
	errPDFAPart         = errors.New("pdf: unsupported PDF/A part")
	errPDFAFormFields   = errors.New("pdf: PDF/A does not allow interactive form fields")
	errPDFAStandardFont = errors.New("pdf: PDF/A requires embedded fonts, and text uses a standard font")
	errPDFANoGlyph      = errors.New("pdf: PDF/A does not allow drawing .notdef, and no available font has a glyph for a character")
)

// PDFAProblem reports why the document as drawn so far cannot be written as
// PDF/A, or nil if it can or PDF/A is off.
func (d *Document) PDFAProblem() error {
	if d.meta.pdfaPart == 0 {
		return nil
	}
	if d.encryption != nil {
		return errEncryptPDFA
	}
	if len(d.fields) > 0 {
		// Text fields rely on the unembedded Helvetica and NeedAppearances.
		return errPDFAFormFields
	}
	for _, f := range d.fonts.list {
		if f.face.IsStandard() {
			return fmt.Errorf("%w: %s, for which no TrueType or OpenType font was available", errPDFAStandardFont, f.face.PostScriptName())
		}
	}
	if f := d.meta.noGlyph; f != nil {
		return fmt.Errorf("%w: %U %q in font %s", errPDFANoGlyph, d.meta.noGlyphOf, d.meta.noGlyphOf, f.PostScriptName())
	}
	return nil
}

func (d *Document) missingGlyph(f *font.Face, r rune) {
	if d.meta.noGlyph == nil {
		d.meta.noGlyph, d.meta.noGlyphOf = f, r
	}
}

// version is the PDF version written in the header: PDF/A-2 and PDF/A-3 are
// based on PDF 1.7, and tagged output uses PDF 1.5+ entries (/Tabs).
func (d *Document) version() string {
	if d.meta.pdfaPart > 0 || d.tags.on {
		return "1.7"
	}
	return "1.4"
}

// metaText makes s safe to store in both the Info dictionary and XMP: valid
// UTF-8 without the control characters XML 1.0 cannot represent, so the two
// stay equal.
func metaText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)
}

// modified is the modification date: Info.Modified, or Info.Created.
func (d *Document) modified() time.Time {
	if !d.Info.Modified.IsZero() {
		return d.Info.Modified
	}
	return d.Info.Created
}

// writeMetadata writes the objects the catalog refers to for metadata and
// returns the catalog entries, each preceded by a space; their strings are
// built through o, the catalog's builder.
func (d *Document) writeMetadata(o *objBuf) string {
	w := o.w
	var cat strings.Builder
	if d.meta.xmp || d.meta.pdfaPart > 0 {
		id := w.alloc()
		w.stream(id, "/Type /Metadata /Subtype /XML", d.xmp(), false) // never compressed
		cat.WriteString(" /Metadata " + ref(id))
	}
	if d.meta.pdfaPart > 0 {
		icc := w.alloc()
		w.stream(icc, "/N 3", srgbICC(), true)
		srgb := o.str([]byte("sRGB IEC61966-2.1"))
		cat.WriteString(" /OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier " + srgb +
			" /RegistryName " + o.str([]byte("http://www.color.org")) + " /Info " + o.str([]byte("sRGB IEC61966-2.1")) +
			" /DestOutputProfile " + ref(icc) + " >>]")
	}
	if lang := metaText(d.Info.Lang); lang != "" {
		cat.WriteString(" /Lang " + o.text(lang))
	}
	if metaText(d.Info.Title) != "" {
		cat.WriteString(" /ViewerPreferences << /DisplayDocTitle true >>")
	}
	return cat.String()
}

// xmp returns the XMP packet: the Info dictionary entries in their XMP
// equivalents and, for PDF/A, the identification schema.
func (d *Document) xmp() []byte {
	var b bytes.Buffer
	esc := func(s string) {
		_ = xml.EscapeText(&b, []byte(s)) // writes to a bytes.Buffer cannot fail
	}
	elem := func(tag, val string) {
		if val = metaText(val); val != "" {
			b.WriteString("   <" + tag + ">")
			esc(val)
			b.WriteString("</" + tag + ">\n")
		}
	}
	// container wraps val in an rdf:Alt (language alternative, x-default),
	// rdf:Seq or rdf:Bag.
	container := func(tag, kind, val string) {
		if val = metaText(val); val != "" {
			attr := ""
			if kind == "Alt" {
				attr = ` xml:lang="x-default"`
			}
			b.WriteString("   <" + tag + "><rdf:" + kind + "><rdf:li" + attr + ">")
			esc(val)
			b.WriteString("</rdf:li></rdf:" + kind + "></" + tag + ">\n")
		}
	}
	date := func(tag string, t time.Time) {
		if !t.IsZero() {
			elem(tag, t.Format("2006-01-02T15:04:05-07:00"))
		}
	}

	b.WriteString("<?xpacket begin=\"\xEF\xBB\xBF\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n" +
		"<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">\n" +
		" <rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\">\n" +
		"  <rdf:Description rdf:about=\"\"" +
		" xmlns:dc=\"http://purl.org/dc/elements/1.1/\"" +
		" xmlns:xmp=\"http://ns.adobe.com/xap/1.0/\"" +
		" xmlns:pdf=\"http://ns.adobe.com/pdf/1.3/\"")
	if d.meta.pdfaPart > 0 {
		b.WriteString(" xmlns:pdfaid=\"http://www.aiim.org/pdfa/ns/id/\"")
	}
	b.WriteString(">\n")
	elem("dc:format", "application/pdf")
	container("dc:title", "Alt", d.Info.Title)
	container("dc:creator", "Seq", d.Info.Author)
	container("dc:description", "Alt", d.Info.Subject)
	container("dc:language", "Bag", d.Info.Lang)
	elem("pdf:Keywords", d.Info.Keywords)
	elem("pdf:Producer", d.Info.Producer)
	elem("xmp:CreatorTool", d.Info.Creator)
	date("xmp:CreateDate", d.Info.Created)
	date("xmp:ModifyDate", d.modified())
	if d.meta.pdfaPart > 0 {
		elem("pdfaid:part", fmt.Sprint(d.meta.pdfaPart))
		elem("pdfaid:conformance", "B")
	}
	b.WriteString("  </rdf:Description>\n </rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>")
	return b.Bytes()
}
