package pdf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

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

func (p *parsedPDF) one(t *testing.T, subs ...string) pdfObj {
	t.Helper()
	ns := p.find(subs...)
	require.Len(t, ns, 1, "want exactly one object with %q", subs)
	return p.objs[ns[0]]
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
	cat := p.one(t, "/Type /Catalog")
	assert.NotContains(t, cat.dict, "/Outlines", "catalog has unexpected entries")
	assert.NotContains(t, cat.dict, "/AcroForm", "catalog has unexpected entries")
	assert.NotContains(t, cat.dict, "/PageMode", "catalog has unexpected entries")
	info := p.objs[refOf(t, p.trailer, "/Info")].dict
	assert.NotContains(t, info, "CreationDate", "zero Created must omit CreationDate")

	// An empty document is still well-formed.
	p = parsePDF(t, render(t, New()))
	pages := p.one(t, "/Type /Pages")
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
	assert.Equal(t, pagesObj, refOf(t, p.one(t, "/Type /Catalog").dict, "/Pages"), "catalog /Pages")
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
	p.Restore()
	p.SetFillColor(0, 1, 0) // must be re-emitted after Restore
	p.SetFillColor(1, 0, 0)
	p.SetLineWidth(3)
	p.SetFillColor(2, -1, math.NaN())
	p.SetDash([]float64{0, 0}, 0)
	p.SetDash([]float64{-1, 2}, 0)
	pp := parsePDF(t, render(t, d))
	page := pp.one(t, "/Type /Page ")
	got := string(pp.data(t, refOf(t, page.dict, "/Contents")))
	want := `1 0 0 -1 0 100 cm
1 0 0 rg
q
0 1 0 rg
3 w
Q
0 1 0 rg
1 0 0 rg
3 w
[] 0 d
[] 0 d
`
	assert.Equal(t, want, got, "content")
	assert.NotContains(t, page.dict, "/Group", "unexpected transparency")
	assert.NotContains(t, page.dict, "/ExtGState", "unexpected transparency")
}
