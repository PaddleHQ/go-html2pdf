package pdf

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// xmpValues parses an XMP packet with encoding/xml, failing on malformed
// XML, and returns the text of every leaf element by its namespace-prefixed
// name (container elements yield the value of their single rdf:li).
func xmpValues(t *testing.T, packet []byte) map[string]string {
	t.Helper()
	assert.True(t, bytes.HasPrefix(packet, []byte("<?xpacket begin=\"\xEF\xBB\xBF\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>")) &&
		bytes.HasSuffix(packet, []byte(`<?xpacket end="w"?>`)), "bad xpacket wrapper: %q", packet)
	prefixes := map[string]string{
		"http://purl.org/dc/elements/1.1/": "dc", "http://ns.adobe.com/xap/1.0/": "xmp",
		"http://ns.adobe.com/pdf/1.3/": "pdf", "http://www.aiim.org/pdfa/ns/id/": "pdfaid",
		"http://www.w3.org/1999/02/22-rdf-syntax-ns#": "rdf", "adobe:ns:meta/": "x",
	}
	dec := xml.NewDecoder(bytes.NewReader(packet))
	vals := map[string]string{}
	var stack []string
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		require.NoError(t, err, "XMP is not well-formed:\n%s", packet)
		switch tok := tok.(type) {
		case xml.StartElement:
			p, ok := prefixes[tok.Name.Space]
			assert.True(t, ok, "unexpected namespace %q", tok.Name.Space)
			stack = append(stack, p+":"+tok.Name.Local)
			text.Reset()
		case xml.CharData:
			text.Write(tok)
		case xml.EndElement:
			name := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if name == "rdf:li" || !strings.HasPrefix(name, "rdf:") && !strings.HasPrefix(name, "x:") {
				// The property is the nearest non-rdf ancestor.
				prop := name
				for i := len(stack) - 1; prop == "rdf:li" && i >= 0; i-- {
					if !strings.HasPrefix(stack[i], "rdf:") {
						prop = stack[i]
					}
				}
				if _, seen := vals[prop]; !seen {
					vals[prop] = text.String()
				}
			}
		}
	}
	return vals
}

// metadataOf returns the decoded XMP packet referenced from the catalog,
// checking the stream dictionary.
func metadataOf(t *testing.T, p *parsedPDF) []byte {
	t.Helper()
	_, cat := p.one(t, "/Type /Catalog")
	n := refOf(t, cat.dict, "/Metadata")
	o := p.objs[n]
	assert.Contains(t, o.dict, "/Type /Metadata /Subtype /XML", "metadata stream dictionary")
	assert.NotContains(t, o.dict, "/Filter", "metadata stream dictionary")
	return o.stream
}

// literalValue decodes the Info dictionary value of key: a literal or a
// UTF-16BE hex string.
func literalValue(t *testing.T, dict, key string) string {
	t.Helper()
	m := regexp.MustCompile(`/` + key + ` (\((?:\\.|[^\\)])*\)|<FEFF[0-9A-F]*>)`).FindStringSubmatch(dict)
	require.NotNil(t, m, "no /%s in %s", key, dict)
	s := m[1]
	if s[0] == '<' {
		var units []uint16
		for i := 5; i+4 <= len(s)-1; i += 4 {
			var u uint16
			for _, c := range s[i : i+4] {
				u = u<<4 | uint16(strings.IndexRune(hexDigits, c))
			}
			units = append(units, u)
		}
		var out []rune
		for i := 0; i < len(units); i++ {
			r := rune(units[i])
			if r >= 0xD800 && r < 0xDC00 && i+1 < len(units) {
				r = 0x10000 + (r-0xD800)<<10 + rune(units[i+1]) - 0xDC00
				i++
			}
			out = append(out, r)
		}
		return string(out)
	}
	var b strings.Builder
	for i := 1; i < len(s)-1; i++ {
		c := s[i]
		if c == '\\' {
			i++
			c = s[i]
			if c >= '0' && c <= '7' {
				c = (s[i]-'0')<<6 | (s[i+1]-'0')<<3 | (s[i+2] - '0')
				i += 2
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func TestXMPMetadata(t *testing.T) {
	zone := time.FixedZone("x", -(3*3600 + 30*60))
	d := New()
	d.Info = Info{
		Title:    `Title <&> "quoted" ‘Zoë’ 𝄞`,
		Author:   "A & B\x01", // the control character cannot be stored in XMP and is dropped
		Subject:  "Line 1\nLine 2",
		Keywords: "alpha, beta",
		Creator:  "app",
		Producer: "go-html2pdf",
		Created:  time.Date(2024, 3, 9, 15, 4, 5, 0, zone),
		Modified: time.Date(2024, 3, 10, 1, 2, 3, 0, time.UTC),
		Lang:     "en-GB",
	}
	d.SetXMP(true)
	d.AddPage(100, 100)
	p := parsePDF(t, render(t, d))

	info := p.objs[refOf(t, p.trailer, "/Info")].dict
	vals := xmpValues(t, metadataOf(t, p))
	pairs := []struct{ info, xmp, want string }{
		{"Title", "dc:title", d.Info.Title},
		{"Author", "dc:creator", "A & B"},
		{"Subject", "dc:description", d.Info.Subject},
		{"Keywords", "pdf:Keywords", d.Info.Keywords},
		{"Creator", "xmp:CreatorTool", d.Info.Creator},
		{"Producer", "pdf:Producer", d.Info.Producer},
	}
	for _, c := range pairs {
		assert.Equal(t, c.want, literalValue(t, info, c.info), "Info /%s", c.info)
		assert.Equal(t, c.want, vals[c.xmp], "XMP %s", c.xmp)
	}
	assert.Equal(t, "D:20240309150405-03'30'", literalValue(t, info, "CreationDate"), "CreationDate")
	assert.Equal(t, "D:20240310010203+00'00'", literalValue(t, info, "ModDate"), "ModDate")
	assert.Equal(t, "2024-03-09T15:04:05-03:30", vals["xmp:CreateDate"], "XMP create date")
	assert.Equal(t, "2024-03-10T01:02:03+00:00", vals["xmp:ModifyDate"], "XMP modify date")
	assert.Equal(t, "en-GB", vals["dc:language"], "XMP language")
	assert.Equal(t, "application/pdf", vals["dc:format"], "XMP format")
	assert.NotContains(t, vals, "pdfaid:part", "pdfaid written without PDF/A")
	_, cat := p.one(t, "/Type /Catalog")
	for _, want := range []string{"/Lang (en-GB)", "/ViewerPreferences << /DisplayDocTitle true >>"} {
		assert.Contains(t, cat.dict, want, "catalog")
	}
}

func TestMetadataDefaults(t *testing.T) {
	d := New()
	d.Info = Info{Producer: "p", Created: time.Date(2024, 3, 9, 15, 4, 5, 0, time.UTC)}
	d.AddPage(100, 100)
	data := render(t, d)
	assert.True(t, bytes.HasPrefix(data, []byte("%PDF-1.4\n")), "header %q", data[:9])
	p := parsePDF(t, data)
	_, cat := p.one(t, "/Type /Catalog")
	for _, k := range []string{"/Metadata", "/OutputIntents", "/Lang", "/ViewerPreferences"} {
		assert.NotContains(t, cat.dict, k, "catalog has %s by default", k)
	}
	// ModDate defaults to the creation date.
	info := p.objs[refOf(t, p.trailer, "/Info")].dict
	assert.Contains(t, info, "/ModDate (D:20240309150405+00'00')", "Info")
}

// checkICC validates the structure of an ICC profile as PDF/A needs it: a
// version 2 RGB display or output profile whose tag table is in bounds and
// has the tags of a matrix/TRC profile.
func checkICC(t *testing.T, icc []byte) {
	t.Helper()
	be := binary.BigEndian
	require.GreaterOrEqual(t, len(icc), 132, "ICC size")
	require.Equal(t, len(icc), int(be.Uint32(icc)), "ICC size field")
	assert.Equal(t, "acsp", string(icc[36:40]), "ICC signature")
	assert.Equal(t, byte(2), icc[8], "ICC version")
	assert.Equal(t, "mntr", string(icc[12:16]), "ICC class")
	assert.Equal(t, "RGB ", string(icc[16:20]), "ICC color space")
	assert.Equal(t, "XYZ ", string(icc[20:24]), "ICC PCS")
	n := int(be.Uint32(icc[128:]))
	tags := map[string][]byte{}
	for i := range n {
		e := icc[132+12*i:]
		off, size := int(be.Uint32(e[4:])), int(be.Uint32(e[8:]))
		require.True(t, off%4 == 0 && off >= 132+12*n && off+size <= len(icc), "tag %q out of bounds: %d+%d", e[:4], off, size)
		tags[string(e[:4])] = icc[off : off+size]
	}
	for sig, typ := range map[string]string{
		"desc": "desc", "cprt": "text", "wtpt": "XYZ ",
		"rXYZ": "XYZ ", "gXYZ": "XYZ ", "bXYZ": "XYZ ", "rTRC": "curv", "gTRC": "curv", "bTRC": "curv",
	} {
		d := tags[sig]
		assert.True(t, len(d) >= 12 && string(d[:4]) == typ, "tag %s missing or not %q", sig, typ)
	}
	// The colorants add up to the D50 white of the PCS.
	var sum [3]float64
	for _, sig := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		for i := range sum {
			sum[i] += float64(int32(be.Uint32(tags[sig][8+4*i:]))) / 65536
		}
	}
	for i, want := range []float64{0.9642, 1, 0.8249} {
		assert.InDelta(t, want, sum[i], 0.001, "colorant sum %v, want D50", sum)
	}
	c := tags["rTRC"]
	assert.GreaterOrEqual(t, int(be.Uint32(c[8:])), 2, "transfer curve entries")
	assert.Equal(t, uint16(0xFFFF), be.Uint16(c[len(c)-2:]), "transfer curve end")
	assert.Equal(t, uint16(0), be.Uint16(c[12:]), "transfer curve start")
}

func TestSRGBProfile(t *testing.T) {
	profile := srgbICC()
	checkICC(t, profile)
	assert.Equal(t, profile, srgbICC(), "profile not stable")
}

func TestPDFA(t *testing.T) {
	face := sansFace(400, false)
	if face == nil {
		t.Skip("no embeddable system font")
	}
	for _, part := range []int{2, 3} {
		d := New()
		require.NoError(t, d.SetPDFA(part))
		d.Info = Info{
			Title: "PDF/A", Author: "me", Producer: "go-html2pdf", Creator: "test",
			Created: time.Date(2024, 3, 9, 15, 4, 5, 0, time.UTC),
		}
		pg := d.AddPage(200, 200)
		pg.DrawText(face, 12, 10, 20, "Hello, PDF/A", 0, 0)
		pg.SetOpacity(0.5, 0.5)
		pg.FillRect(10, 30, 50, 50)
		img, err := d.AddImage(alphaPNG(t, 8), ImageOptions{})
		require.NoError(t, err)
		pg.DrawImage(img, 70, 30, 40, 40)
		pg.LinkURI(10, 100, 50, 10, "https://example.com/")
		pg.LinkGoTo(10, 120, 50, 10, 0, 0)
		d.AddOutline(nil, "Top", 0, 0)
		data := render(t, d)

		assert.True(t, bytes.HasPrefix(data, []byte("%PDF-1.7\n%")), "header %q", data[:10])
		for _, c := range data[10:14] {
			assert.GreaterOrEqual(t, c, byte(128), "binary comment %q", data[9:15])
		}
		p := parsePDF(t, data)
		assert.NotContains(t, p.trailer, "/Encrypt", "trailer")
		assert.Regexp(t, `/ID \[<[0-9a-f]{32}> <[0-9a-f]{32}>\]`, p.trailer, "trailer")
		vals := xmpValues(t, metadataOf(t, p))
		assert.Equal(t, string(rune('0'+part)), vals["pdfaid:part"], "pdfaid part")
		assert.Equal(t, "B", vals["pdfaid:conformance"], "pdfaid conformance")
		assert.Equal(t, "PDF/A", vals["dc:title"], "XMP title")
		assert.Equal(t, "me", vals["dc:creator"], "XMP creator")
		assert.Equal(t, "2024-03-09T15:04:05+00:00", vals["xmp:CreateDate"], "XMP create date")

		_, cat := p.one(t, "/Type /Catalog")
		assert.Contains(t, cat.dict, "/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB IEC61966-2.1)", "catalog")
		profile := refOf(t, cat.dict, "/DestOutputProfile")
		assert.Contains(t, p.objs[profile].dict, "/N 3", "profile dict")
		checkICC(t, p.data(t, profile))

		assert.NotEmpty(t, p.find("/Type /Font"), "no fonts")
		for _, n := range p.find("/Type /Font") {
			assert.NotContains(t, p.objs[n].dict, "/Subtype /Type1", "unembedded font")
			assert.NotContains(t, p.objs[n].dict, "/Subtype /TrueType", "unembedded font")
		}
		for _, n := range p.find("/Type /FontDescriptor") {
			assert.Contains(t, p.objs[n].dict, "/FontFile", "font program not embedded")
		}
		for _, n := range p.find("/Type /Annot") {
			assert.Contains(t, p.objs[n].dict, "/F 4", "annotation without the Print flag")
		}
		for n, o := range p.objs {
			for _, bad := range []string{"/JavaScript", "/Launch", "/NeedAppearances", "/Interpolate true", "/LZWDecode", "/Encrypt"} {
				assert.NotContains(t, o.dict, bad, "object %d", n)
			}
		}
	}
}

func TestPDFAProblems(t *testing.T) {
	require.ErrorIs(t, New().SetPDFA(1), errPDFAPart, "PDF/A-1 accepted")
	date := time.Date(2024, 3, 9, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		draw    func(p *Page)
		wantErr error
		want    string
	}{
		{"standard font", func(p *Page) { p.DrawText(font.Standard("Helvetica"), 12, 10, 20, "x", 0, 0) }, errPDFAStandardFont, "Helvetica"},
		{"form field", func(p *Page) { p.TextField("f", "v", 10, 10, 50, 20, 0, false) }, errPDFAFormFields, "form fields"},
		{"missing glyph", func(p *Page) {
			face := sansFace(400, false)
			if face == nil {
				t.Skip("no embeddable system font")
			}
			p.DrawText(face, 12, 10, 20, "a\U0010FFFDb", 0, 0)
		}, errPDFANoGlyph, "U+10FFFD"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := New()
			require.NoError(t, d.SetPDFA(2))
			d.Info.Created = date
			c.draw(d.AddPage(100, 100))
			require.ErrorIs(t, d.PDFAProblem(), c.wantErr, "PDFAProblem()")
			assert.ErrorContains(t, d.PDFAProblem(), c.want, "PDFAProblem()")
			var buf bytes.Buffer
			_, err := d.WriteTo(&buf)
			assert.Error(t, err, "WriteTo")
			assert.Zero(t, buf.Len(), "WriteTo wrote bytes")

			// Without PDF/A the same document is written.
			d2 := New()
			c.draw(d2.AddPage(100, 100))
			assert.NoError(t, d2.PDFAProblem(), "PDFAProblem without PDF/A")
			parsePDF(t, render(t, d2))
		})
	}
	d := New()
	require.NoError(t, d.SetPDFA(2))
	d.AddPage(100, 100).FillRect(0, 0, 10, 10)
	assert.NoError(t, d.PDFAProblem(), "document without text")
}

// TestPDFKitMetadata checks, on macOS, that PDFKit reads the metadata and
// the version of a PDF/A document.
func TestPDFKitMetadata(t *testing.T) {
	osascript, err := exec.LookPath("osascript")
	if err != nil {
		t.Skip("osascript not available")
	}
	face := sansFace(400, false)
	if face == nil {
		t.Skip("no embeddable system font")
	}
	d := New()
	require.NoError(t, d.SetPDFA(2))
	d.Info = Info{
		Title: "Zoë’s title", Author: "An Author", Subject: "About <things>", Keywords: "one, two",
		Creator: "creator app", Producer: "go-html2pdf", Created: time.Date(2024, 3, 9, 15, 4, 5, 0, time.UTC), Lang: "fr",
	}
	d.AddPage(100, 100).DrawText(face, 12, 10, 20, "Bonjour", 0, 0)
	path := filepath.Join(t.TempDir(), "meta.pdf")
	require.NoError(t, os.WriteFile(path, render(t, d), 0o644))
	const script = `ObjC.import('PDFKit');
function run(argv) {
  var doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(argv[0]));
  if (doc.isNil()) return "FAILED TO OPEN";
  var a = doc.documentAttributes, out = "version=" + doc.majorVersion + "." + doc.minorVersion + "\n";
  ["Title", "Author", "Subject", "Creator", "Producer"].forEach(function (k) { out += k + "=" + ObjC.unwrap(a.objectForKey(k)) + "\n"; });
  var kw = a.objectForKey("Keywords");
  out += "Keywords=" + (kw.isNil() ? "" : ObjC.deepUnwrap(kw).join("|")) + "\n";
  return out + "text=" + ObjC.unwrap(doc.pageAtIndex(0).string) + "\n";
}`
	raw, err := exec.CommandContext(t.Context(), osascript, "-l", "JavaScript", "-e", script, path).CombinedOutput()
	out := string(raw)
	if err != nil || !strings.HasPrefix(out, "version=") {
		require.NotContains(t, out, "FAILED TO OPEN", "PDFKit could not open the document")
		t.Skipf("PDFKit scripting unavailable: %v\n%s", err, out)
	}
	for _, want := range []string{
		"version=1.7\n", "Title=Zoë’s title\n", "Author=An Author\n", "Subject=About <things>\n",
		"Creator=creator app\n", "Producer=go-html2pdf\n", "Keywords=one|two\n", "text=Bonjour",
	} {
		assert.Contains(t, out, want, "PDFKit output")
	}
}
