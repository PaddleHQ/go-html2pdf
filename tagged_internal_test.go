package html2pdf

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- a reader for the structure tree of uncompressed output ----

type taggedPDF struct {
	objs  map[int]string // object number → dictionary (stream data excluded)
	data  map[int]string // object number → stream data
	pages []int
}

var (
	objHeadRE = regexp.MustCompile(`(?m)^(\d+) 0 obj\n`)
	kidRE     = regexp.MustCompile(`<< /Type /MCR /Pg (\d+) 0 R /MCID (\d+) >>|<< /Type /OBJR /Obj (\d+) 0 R /Pg (\d+) 0 R >>|(\d+) 0 R|(\d+)`)
)

func readTagged(t *testing.T, data []byte) *taggedPDF {
	t.Helper()
	p := &taggedPDF{objs: map[int]string{}, data: map[int]string{}}
	for _, m := range objHeadRE.FindAllSubmatchIndex(data, -1) {
		n, _ := strconv.Atoi(string(data[m[2]:m[3]]))
		body := data[m[1]:]
		if s := bytes.Index(body, []byte(">>\nstream\n")); s >= 0 && s < bytes.Index(body, []byte("\nendobj\n")) {
			dict := string(body[:s+2])
			l, _ := strconv.Atoi(regexp.MustCompile(`/Length (\d+)`).FindStringSubmatch(dict)[1])
			p.objs[n], p.data[n] = dict, string(body[s+10:s+10+l])
			continue
		}
		obj, _, _ := bytes.Cut(body, []byte("\nendobj\n"))
		p.objs[n] = string(obj)
	}
	for n := 1; n <= len(p.objs)+10; n++ {
		if strings.HasPrefix(p.objs[n], "<< /Type /Page /") {
			p.pages = append(p.pages, n)
		}
	}
	// pages are allocated in order, so their numbers ascend with the page
	return p
}

func (p *taggedPDF) ref(t *testing.T, n int, key string) int {
	t.Helper()
	m := regexp.MustCompile(regexp.QuoteMeta(key) + ` (\d+) 0 R`).FindStringSubmatch(p.objs[n])
	require.NotNil(t, m, "object %d has no %s: %s", n, key, p.objs[n])
	v, _ := strconv.Atoi(m[1])
	return v
}

func (p *taggedPDF) catalog(t *testing.T) string {
	for _, d := range p.objs {
		if strings.HasPrefix(d, "<< /Type /Catalog") {
			return d
		}
	}
	require.Fail(t, "no catalog")
	return ""
}

// structNode is a structure element read back from the file.
type structNode struct {
	id    int
	typ   string
	dict  string
	kids  []*structNode
	mcrs  [][2]int // page object, mcid
	objrs []int    // annotation objects
}

// tree reads the structure tree, checking each element's /P.
func (p *taggedPDF) tree(t *testing.T) *structNode {
	t.Helper()
	rootID := regexp.MustCompile(`/StructTreeRoot (\d+) 0 R`).FindStringSubmatch(p.catalog(t))
	require.NotNil(t, rootID, "catalog lacks /StructTreeRoot")
	root, _ := strconv.Atoi(rootID[1])
	var read func(id, parent int) *structNode
	read = func(id, parent int) *structNode {
		d := p.objs[id]
		require.True(t, strings.HasPrefix(d, "<< /S /"), "element %d: %s (parent %d)", id, d, parent)
		require.Contains(t, d, fmt.Sprintf(" /P %d 0 R", parent), "element %d: %s (parent %d)", id, d, parent)
		n := &structNode{id: id, typ: regexp.MustCompile(`/S /(\w+)`).FindStringSubmatch(d)[1], dict: d}
		pg := 0
		if m := regexp.MustCompile(`/Pg (\d+) 0 R /K`).FindStringSubmatch(d); m != nil {
			pg, _ = strconv.Atoi(m[1])
		}
		_, k, _ := strings.Cut(d, "/K [")
		k, _, _ = strings.Cut(k, "]")
		for _, m := range kidRE.FindAllStringSubmatch(k, -1) {
			num := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
			switch {
			case m[1] != "":
				n.mcrs = append(n.mcrs, [2]int{num(1), num(2)})
			case m[3] != "":
				n.objrs = append(n.objrs, num(3))
			case m[5] != "":
				n.kids = append(n.kids, read(num(5), id))
			default:
				require.NotZero(t, pg, "element %d: integer MCID without /Pg", id)
				n.mcrs = append(n.mcrs, [2]int{pg, num(6)})
			}
		}
		return n
	}
	return read(p.ref(t, root, "/K"), root)
}

func (n *structNode) walk(f func(*structNode)) {
	f(n)
	for _, k := range n.kids {
		k.walk(f)
	}
}

// parentTree reads the ParentTree /Nums array into key → value.
func (p *taggedPDF) parentTree(t *testing.T) map[int]string {
	t.Helper()
	root, _ := strconv.Atoi(regexp.MustCompile(`/StructTreeRoot (\d+) 0 R`).FindStringSubmatch(p.catalog(t))[1])
	nums := p.objs[p.ref(t, root, "/ParentTree")]
	m := regexp.MustCompile(`(\d+) (\[[^\]]*\]|\d+ 0 R)`).FindAllStringSubmatch(strings.TrimSuffix(strings.TrimPrefix(nums, "<< /Nums ["), "] >>"), -1)
	out := map[int]string{}
	for _, e := range m {
		k, _ := strconv.Atoi(e[1])
		out[k] = e[2]
	}
	return out
}

// markedContent checks the marked content of a page's content stream: every
// BDC/BMC has an EMC, sequences nest and lie within one q/Q level and text
// object, MCIDs count up from 0. It returns, for each MCID, its tag, and
// the text shown inside each kind of sequence ("mcid", "artifact",
// "header", "footer") and outside any.
func markedContent(t *testing.T, content string) (tags []string, text map[string]string) {
	t.Helper()
	type seq struct {
		q, bt int
		kind  string
	}
	var open []seq
	q, bt, inText := 0, 0, false
	text = map[string]string{}
	mcidRE := regexp.MustCompile(`^/(\w+) << /MCID (\d+)( /ActualText (?:<[0-9A-F]*>|\((?:[^()\\]|\\.)*\)))? >> BDC$`)
	strRE := regexp.MustCompile(`\(((?:[^()\\]|\\.)*)\) Tj`)
	for line := range strings.SplitSeq(content, "\n") {
		cur := func() int {
			if inText {
				return bt
			}
			return 0
		}
		switch {
		case line == "q":
			q++
		case line == "Q":
			if n := len(open); n > 0 {
				require.NotEqual(t, q, open[n-1].q, "Q inside a marked-content sequence")
			}
			q--
		case strings.HasPrefix(line, "BT "):
			bt++
			inText = true
		case line == "ET":
			if n := len(open); n > 0 && inText {
				require.NotEqual(t, bt, open[n-1].bt, "ET inside a marked-content sequence")
			}
			inText = false
		case strings.HasSuffix(line, " BDC") || strings.HasSuffix(line, " BMC"):
			kind := "artifact"
			m := mcidRE.FindStringSubmatch(line)
			switch {
			case m != nil:
				id, _ := strconv.Atoi(m[2])
				require.Equal(t, len(tags), id, "MCID")
				tags = append(tags, m[1])
				kind = "mcid"
				require.Empty(t, open, "tagged content nested in other marked content: %s", line)
			case strings.Contains(line, "/Pagination /Subtype /Header"):
				kind = "header"
			case strings.Contains(line, "/Pagination /Subtype /Footer"):
				kind = "footer"
			case line != "/Artifact BMC":
				require.Failf(t, "unexpected marked content", "%q", line)
			}
			open = append(open, seq{q, cur(), kind})
		case line == "EMC":
			require.NotEmpty(t, open, "EMC without BDC")
			n := len(open)
			require.True(t, open[n-1].q == q && open[n-1].bt == cur(), "marked-content sequence straddles q/Q or BT/ET")
			open = open[:n-1]
		}
		if strings.Contains(line, " Tj") {
			kind := "none"
			if len(open) > 0 {
				kind = open[len(open)-1].kind
			}
			for _, m := range strRE.FindAllStringSubmatch(line, -1) {
				text[kind] += m[1] + "|"
			}
		}
	}
	require.False(t, len(open) != 0 || q != 0 || inText, "content ends with %d open sequences, q depth %d, in text %v", len(open), q, inText)
	return tags, text
}

// checkTagged checks the invariants of a tagged file and returns its tree:
// pages have /Tabs and /StructParents, the ParentTree maps every MCID of
// every page to the element whose /K holds it and every tagged annotation
// to the element holding its OBJR, and link annotations are tagged.
func checkTagged(t *testing.T, data []byte) (*taggedPDF, *structNode, []map[string]string) {
	t.Helper()
	p := readTagged(t, data)
	cat := p.catalog(t)
	assert.Contains(t, cat, "/MarkInfo << /Marked true >>", "catalog lacks MarkInfo")
	root := p.tree(t)
	assert.Equal(t, "Document", root.typ, "root element")
	owner := map[[2]int]int{}       // page, mcid → element
	objrOf := map[int]*structNode{} // annotation → element
	root.walk(func(n *structNode) {
		for _, m := range n.mcrs {
			_, dup := owner[m]
			assert.False(t, dup, "MCID %v referenced twice", m)
			owner[m] = n.id
		}
		for _, a := range n.objrs {
			objrOf[a] = n
		}
	})
	tree := p.parentTree(t)
	var texts []map[string]string
	for _, pg := range p.pages {
		d := p.objs[pg]
		assert.Contains(t, d, "/Tabs /S", "page %d lacks /Tabs /S", pg)
		tags, text := markedContent(t, p.data[p.ref(t, pg, "/Contents")])
		texts = append(texts, text)
		m := regexp.MustCompile(`/StructParents (\d+)`).FindStringSubmatch(d)
		if len(tags) == 0 {
			assert.Nil(t, m, "page %d without MCIDs has /StructParents", pg)
			continue
		}
		require.NotNil(t, m, "page %d has MCIDs but no /StructParents", pg)
		key, _ := strconv.Atoi(m[1])
		refs := regexp.MustCompile(`(\d+) 0 R`).FindAllStringSubmatch(tree[key], -1)
		require.Len(t, refs, len(tags), "page %d: ParentTree entries for MCIDs", pg)
		for mcid, r := range refs {
			id, _ := strconv.Atoi(r[1])
			assert.Equal(t, id, owner[[2]int{pg, mcid}], "page %d MCID %d: ParentTree against the tree", pg, mcid)
			typ := regexp.MustCompile(`/S /(\w+)`).FindStringSubmatch(p.objs[id])[1]
			assert.Equal(t, tags[mcid], typ, "page %d MCID %d: element type against marked content", pg, mcid)
		}
		for mcid := range tags {
			_, ok := owner[[2]int{pg, mcid}]
			assert.True(t, ok, "page %d MCID %d is in no element", pg, mcid)
		}
	}
	for n, d := range p.objs {
		if !strings.Contains(d, "/Subtype /Link") && !strings.Contains(d, "/Subtype /Widget") {
			continue
		}
		m := regexp.MustCompile(`/StructParent (\d+)`).FindStringSubmatch(d)
		if !assert.NotNil(t, m, "annotation %d is not tagged: %s", n, d) {
			continue
		}
		key, _ := strconv.Atoi(m[1])
		e := objrOf[n]
		if assert.NotNil(t, e, "annotation %d: no element holds its OBJR", n) {
			assert.Equal(t, fmt.Sprintf("%d 0 R", e.id), tree[key], "annotation %d: ParentTree", n)
		}
		if strings.Contains(d, "/Subtype /Link") {
			if assert.NotNil(t, e, "link annotation %d: no element", n) {
				assert.Equal(t, "Link", e.typ, "link annotation %d: element", n)
			}
			assert.Contains(t, d, "/Contents (", "link annotation %d", n)
		}
	}
	return p, root, texts
}

func taggedTypes(root *structNode) string {
	var types []string
	root.walk(func(n *structNode) { types = append(types, n.typ) })
	return strings.Join(types, " ")
}

const taggedSample = `<!doctype html><html lang="en"><head><title>Report</title>
<style>body{font:12px Helvetica;margin:0} td,th{border:1px solid #000}</style></head><body>
<h1>Annual report</h1>
<p>See <a href="https://example.com/">the site</a> and <span lang="de">auf Deutsch</span>.</p>
<ul><li>first</li><li>second</li></ul>
<ol><li>one</li></ol>
<p><img src="IMG" alt="Sales chart" style="width:40px;height:20px"> <img src="IMG" alt="" style="width:40px;height:20px"></p>
<p aria-hidden="true">hidden</p>
<table><thead><tr><th>Name</th><th>Value</th></tr></thead><tbody>ROWS</tbody></table>
</body></html>`

func taggedSampleHTML(t *testing.T) string {
	var rows strings.Builder
	for i := range 60 {
		fmt.Fprintf(&rows, "<tr><th>row%d</th><td colspan=1>%d</td></tr>", i, i*i)
	}
	img := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData(t))
	return strings.NewReplacer("IMG", img, "ROWS", rows.String()).Replace(taggedSample)
}

// TestTaggedPDF converts a document with headings, a link, lists, images,
// hidden content, a table repeating its header across pages and text page
// headers and footers, and checks the structure tree and marked content.
func TestTaggedPDF(t *testing.T) {
	d := goldenDoc(TaggedPDF(true), NoPDFCompression(true), PageSize("A6"))
	d.AddHTML(taggedSampleHTML(t), HeaderLeft("Running head [page]"), FooterCenter("Footer [page]"))
	data, err := d.Bytes()
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(data, []byte("%PDF-1.7\n")), "header %q", data[:9])
	p, root, texts := checkTagged(t, data)
	require.GreaterOrEqual(t, len(p.pages), 2, "the table should continue on a second page")
	types := taggedTypes(root)
	want := "Document H1 P Link Span L LI LBody LI LBody L LI Lbl LBody P Figure Table THead TR TH TH TBody TR TH TD"
	assert.True(t, strings.HasPrefix(types, want), "structure types:\n got %s\nwant %s …", types, want)
	assert.Equal(t, 61, strings.Count(types, " TR "), "table rows")
	root.walk(func(n *structNode) {
		switch n.typ {
		case "Figure":
			assert.Contains(t, n.dict, "/Alt (Sales chart)", "Figure: %s", n.dict)
			assert.Contains(t, n.dict, "/A << /O /Layout /BBox [", "Figure: %s", n.dict)
		case "Span":
			assert.Contains(t, n.dict, "/Lang (de)", "Span: %s", n.dict)
		case "TH":
			assert.Contains(t, n.dict, "/Scope /", "TH without a scope: %s", n.dict)
		}
		if n.typ != "Document" {
			assert.NotContains(t, n.dict, "/Lang (en)", "%s repeats the document language", n.typ)
		}
	})
	assert.Equal(t, 1, strings.Count(types, "Figure"), "the decorative image is tagged: %s", types)
	assert.Contains(t, p.catalog(t), "/Lang (en)", "catalog lacks /Lang")
	for i, text := range texts {
		assert.Contains(t, text["header"], fmt.Sprintf("Running head %d|", i+1), "page %d: header not a pagination artifact: %q", i+1, text)
		assert.Contains(t, text["footer"], fmt.Sprintf("Footer %d|", i+1), "page %d: footer not a pagination artifact: %q", i+1, text)
		assert.Empty(t, text["none"], "page %d: text outside marked content", i+1)
		if i > 0 {
			assert.Contains(t, text["artifact"], "Name|Value|", "page %d: the repeated table header is not an artifact: %q", i+1, text)
			assert.NotContains(t, text["mcid"], "Name|", "page %d: the repeated table header is tagged: %q", i+1, text)
		}
	}
	assert.Contains(t, texts[0]["artifact"], "hidden|", "aria-hidden text is not an artifact: %q", texts[0])
	assert.NotContains(t, texts[0]["mcid"], "hidden", "aria-hidden text is tagged: %q", texts[0])
	assert.Contains(t, texts[0]["mcid"], "Name|Value|", "the table header is not tagged on its first page: %q", texts[0])
}

// TestTaggedPDFCopies checks that every copy gets its own elements, in
// order, and that the ParentTree stays valid.
func TestTaggedPDFCopies(t *testing.T) {
	for _, collate := range []bool{true, false} {
		d := goldenDoc(TaggedPDF(true), NoPDFCompression(true), Copies(2), NoCollate(!collate))
		d.AddHTML(`<html lang="en"><title>T</title><h1>One</h1><p><a href="https://example.com/">link</a></p>`)
		d.AddHTML(`<html lang="en"><h2>Two</h2>`)
		data, err := d.Bytes()
		require.NoError(t, err)
		_, root, _ := checkTagged(t, data)
		got := taggedTypes(root)
		want := "Document H1 P Link H2 H1 P Link H2"
		if !collate {
			want = "Document H1 P Link H1 P Link H2 H2"
		}
		assert.Equal(t, want, got, "collate %v", collate)
	}
}

// TestTaggedPDFTOCAndDepth checks a cover, a table of contents (with its
// internal links), HTML headers, positioned and clipped content and the
// DOM depth limit.
func TestTaggedPDFTOCAndDepth(t *testing.T) {
	d := goldenDoc(TaggedPDF(true), NoPDFCompression(true), Title("T"), Lang("en"))
	d.AddCoverHTML(`<h1>Cover</h1>`)
	d.AddTOC()
	deep := strings.Repeat("<div><span>", 700) + "deep" + strings.Repeat("</span></div>", 700)
	d.AddHTML(`<h1>Chapter</h1><div style="overflow:hidden;height:30px"><p>clipped <b>text</b></p>`+
		`<p style="position:relative;z-index:-1">behind</p><p style="position:absolute;top:0">on top</p></div>`+deep,
		HeaderHTML(dataHTML(`<body style="margin:0;font:10px Helvetica"><b>Header</b> <span class="page"></span></body>`)))
	data, err := d.Bytes()
	require.NoError(t, err)
	_, root, texts := checkTagged(t, data)
	types := taggedTypes(root)
	assert.True(t, strings.HasPrefix(types, "Document H1 "), "types %s", types)
	assert.Positive(t, strings.Count(types, "Link"), "types %s", types)
	depth := 0
	var measure func(n *structNode, d int)
	measure = func(n *structNode, d int) {
		depth = max(depth, d)
		for _, k := range n.kids {
			measure(k, d+1)
		}
	}
	measure(root, 0)
	assert.GreaterOrEqual(t, depth, 100, "deep nesting lost")
	last := texts[len(texts)-1]
	for _, w := range []string{"clipped", "behind|", "on top|", "Chapter|"} {
		found := false
		for _, tx := range texts {
			found = found || strings.Contains(tx["mcid"], w)
		}
		assert.True(t, found, "%q not tagged: %q", w, texts)
	}
	assert.Contains(t, last["header"], "Header|", "HTML header not a pagination artifact: %q", last)
}

// TestTaggedPDFFixtures converts every layout fixture tagged, on small
// pages, twice over and with page headers, and checks the invariants of
// tagged output on each.
func TestTaggedPDFFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "layout", "*.html"))
	require.NoError(t, err)
	require.NotEmpty(t, files, "no fixtures")
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".html"), func(t *testing.T) {
			src, err := os.ReadFile(file)
			require.NoError(t, err)
			d := goldenDoc(TaggedPDF(true), NoPDFCompression(true), PageSize("A6"), Copies(2), Title("T"), Lang("en"))
			d.AddHTML(string(src), HeaderLeft("[page]"), FooterRight("[page]"))
			data, err := d.Bytes()
			require.NoError(t, err)
			_, _, texts := checkTagged(t, data)
			for i, text := range texts {
				assert.Empty(t, text["none"], "page %d: text outside marked content", i+1)
			}
		})
	}
}

// TestTaggedPDFOff checks that the option is off by default and that
// turning it off gives the same bytes as never setting it.
func TestTaggedPDFOff(t *testing.T) {
	html := taggedSampleHTML(t)
	render := func(opts ...Option) []byte {
		d := goldenDoc(opts...)
		d.AddHTML(html, HeaderLeft("[page]"))
		b, err := d.Bytes()
		require.NoError(t, err)
		return b
	}
	def, off, on := render(), render(TaggedPDF(false)), render(TaggedPDF(true))
	assert.True(t, bytes.Equal(def, off), "TaggedPDF(false) changed the output")
	for _, s := range []string{"/StructTreeRoot", "/MarkInfo", "BDC", "/StructParent"} {
		assert.NotContains(t, string(def), s, "untagged output")
	}
	assert.Contains(t, string(on), "/StructTreeRoot", "tagged output lacks /StructTreeRoot")
}

// TestTaggedPDFWarnings checks the warnings about a missing title or
// language, which tagged output should have.
func TestTaggedPDFWarnings(t *testing.T) {
	for _, tt := range []struct {
		html   string
		opts   []Option
		warned []string
	}{
		{`<p>x</p>`, nil, []string{"no title", "no language"}},
		{`<html lang="en"><title>T</title><p>x</p>`, nil, nil},
		{`<p>x</p>`, []Option{Title("T"), Lang("en")}, nil},
		{`<p>x</p>`, []Option{TaggedPDF(false)}, nil},
	} {
		var log bytes.Buffer
		d := goldenDoc(append([]Option{TaggedPDF(true), Logger(textLogger(&log, slog.LevelWarn))}, tt.opts...)...)
		d.AddHTML(tt.html)
		_, err := d.Bytes()
		require.NoError(t, err)
		for _, w := range []string{"no title", "no language"} {
			want := false
			for _, x := range tt.warned {
				want = want || x == w
			}
			assert.Equal(t, want, strings.Contains(log.String(), "tagged PDF: the document has "+w), "%q %d: warned %q (%q)", tt.html, len(tt.opts), w, log.String())
		}
	}
}

// TestTaggedPDFForms checks that form fields are Form elements with an
// OBJR to their widget.
func TestTaggedPDFForms(t *testing.T) {
	d := goldenDoc(TaggedPDF(true), NoPDFCompression(true), EnableForms(true))
	d.AddHTML(`<html lang="en"><title>F</title><p>Name <input name="n" title="Your name"> <input type="checkbox" name="c"></p>`)
	data, err := d.Bytes()
	require.NoError(t, err)
	_, root, _ := checkTagged(t, data)
	assert.Equal(t, "Document P Form Form", taggedTypes(root), "types")
	root.walk(func(n *structNode) {
		if n.typ == "Form" {
			assert.Len(t, n.objrs, 1, "Form element without its widget: %s", n.dict)
		}
	})
	assert.Contains(t, string(data), "/TU (Your name)", "text field lacks /TU")
}

// TestTaggedPDFKit has Apple's PDFKit open a tagged and an untagged
// conversion of the same document and checks that they have the same text.
func TestTaggedPDFKit(t *testing.T) {
	osascript, err := exec.LookPath("osascript")
	if err != nil {
		t.Skip("osascript not available")
	}
	html := taggedSampleHTML(t)
	dir := t.TempDir()
	paths := make([]string, 0, 2)
	for _, tagged := range []bool{false, true} {
		d := New(TaggedPDF(tagged), Now(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)))
		d.AddHTML(html, HeaderLeft("Head [page]"))
		data, err := d.Bytes()
		require.NoError(t, err)
		path := filepath.Join(dir, fmt.Sprintf("tagged-%v.pdf", tagged))
		require.NoError(t, os.WriteFile(path, data, 0o644))
		paths = append(paths, path)
	}
	const script = `ObjC.import('PDFKit');
function run(argv) {
  var doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(argv[0]));
  if (doc.isNil()) return "FAILED TO OPEN";
  var out = "pages=" + doc.pageCount + "\n";
  for (var i = 0; i < doc.pageCount; i++) out += ObjC.unwrap(doc.pageAtIndex(i).string) + "\n";
  return out;
}`
	outs := make([]string, 0, len(paths))
	for _, path := range paths {
		raw, err := exec.CommandContext(t.Context(), osascript, "-l", "JavaScript", "-e", script, path).CombinedOutput()
		out := string(raw)
		if err != nil || !strings.HasPrefix(out, "pages=") {
			require.NotContains(t, out, "FAILED TO OPEN", "PDFKit could not open %s", path)
			t.Skipf("PDFKit scripting unavailable: %v\n%s", err, out)
		}
		outs = append(outs, out)
	}
	assert.ElementsMatch(t, pdfKitLines(outs[0]), pdfKitLines(outs[1]), "tagged and untagged text differ")
	assert.Contains(t, outs[1], "Annual report", "unexpected text")
	assert.Contains(t, outs[1], "row59", "unexpected text")
}

// pdfKitLines returns the lines of PDFKit's text without the object
// replacement character it prints for figures: newer PDFKit reads a tagged
// PDF in its own order, so only the lines themselves can be compared.
func pdfKitLines(s string) []string {
	var lines []string
	for l := range strings.Lines(s) {
		if l = strings.TrimSpace(strings.ReplaceAll(l, "\uFFFC", "")); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// BenchmarkConvertTagged measures the cost of TaggedPDF, alone and with
// CompactPDF, on the documents of BenchmarkConvertTextHeavy and
// BenchmarkConvertTables.
func BenchmarkConvertTagged(b *testing.B) {
	for _, doc := range []struct{ name, html string }{{"text", textReport(3000)}, {"tables", tableReport(5, 1000, false)}} {
		for _, mode := range []struct{ tagged, compact bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
			b.Run(fmt.Sprintf("%s/tagged=%v/compact=%v", doc.name, mode.tagged, mode.compact), func(b *testing.B) {
				benchConvert(b, func() *Document {
					d := New(TaggedPDF(mode.tagged), CompactPDF(mode.compact), Title("Benchmark"), Lang("en"))
					d.AddHTML(doc.html)
					return d
				})
			})
		}
	}
}
