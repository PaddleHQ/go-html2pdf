package html2pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/layout"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var pageObjRE = regexp.MustCompile(`/Type\s*/Page[^s]`)

func pdfPages(t *testing.T, data []byte) int {
	t.Helper()
	require.True(t, bytes.HasPrefix(data, []byte("%PDF-")), "output lacks the PDF header")
	require.True(t, bytes.Contains(data[max(0, len(data)-32):], []byte("%%EOF")), "output lacks the EOF marker")
	return len(pageObjRE.FindAll(data, -1))
}

func render(t *testing.T, d *Document) *run {
	t.Helper()
	r, err := d.render(t.Context())
	require.NoError(t, err, "render")
	return r
}

func texts(st *objState, page int) string {
	var b strings.Builder
	for i := range st.buckets[page] {
		if it := &st.buckets[page][i]; it.Kind == layout.IText {
			b.WriteString(it.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func TestFromHTML(t *testing.T) {
	data, err := FromHTML(t.Context(), "<h1>Hello</h1><p>World</p>")
	require.NoError(t, err)
	assert.Equal(t, 1, pdfPages(t, data))
}

func TestPagination(t *testing.T) {
	d := New()
	d.AddHTML("<p>one</p><p style='page-break-before:always'>two</p><div style='page-break-after:always'>x</div><p>three</p>")
	r := render(t, d)
	st := r.objs[0]
	require.Equal(t, 3, st.pages)
	for i, want := range []string{"one", "two", "three"} {
		assert.Contains(t, texts(st, i), want, "page %d", i)
	}

	// Long text flows over several pages and no line is lost or duplicated.
	var sb strings.Builder
	for i := range 400 {
		fmt.Fprintf(&sb, "<p>line%d</p>", i)
	}
	d = New()
	d.AddHTML(sb.String())
	st = render(t, d).objs[0]
	require.GreaterOrEqual(t, st.pages, 5, "want several pages")
	seen := 0
	for p := 0; p < st.pages; p++ {
		seen += strings.Count(texts(st, p), "line")
	}
	assert.Equal(t, 400, seen, "lines across pages")
}

func TestCopies(t *testing.T) {
	for _, noCollate := range []bool{false, true} {
		d := New(Copies(3), NoCollate(noCollate))
		d.AddHTML("<p>a</p><p style='page-break-before:always'>b</p>")
		data, err := d.Bytes()
		require.NoError(t, err)
		assert.Equal(t, 6, pdfPages(t, data), "noCollate=%v", noCollate)
	}
}

func TestHeaderFooterVariables(t *testing.T) {
	d := New(Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)))
	d.AddHTML("<title>My Title</title><h1>Sec</h1><h2>Sub</h2><p style='page-break-before:always'>p2</p>",
		PageOffset(10), Replace("who", "me"), HeaderCenter("x"))
	r := render(t, d)
	v := r.vars(r.objs[0], 1)
	want := map[string]string{
		"page": "12", "frompage": "11", "topage": "12", "section": "Sec", "subsection": "Sub",
		"isodate": "2024-03-09", "title": "My Title", "doctitle": "My Title", "sitepage": "2", "sitepages": "2", "who": "me",
	}
	for k, w := range want {
		assert.Equal(t, w, v[k], "[%s]", k)
	}
	assert.Equal(t, "12/12 me [unknown]", substitute("[page]/[toPage] [WHO] [unknown]", v))
}

func TestHTMLHeaderGrowsMargin(t *testing.T) {
	dir := t.TempDir()
	hdr := filepath.Join(dir, "h.html")
	require.NoError(t, os.WriteFile(hdr, []byte(`<!DOCTYPE html><body style="margin:0"><div style="height:200px">Page <span class="page"></span> of <span class="topage"></span></div>`), 0o644))
	d := New()
	d.AddHTML("<p>body</p>", HeaderHTML(hdr))
	r := render(t, d)
	assert.InDelta(t, 200*0.6, r.mt, 1, "top margin") // 0.6pt per px: smart shrinking
	res, _ := r.layoutHF(r.objs[0], r.objs[0].header, map[string]string{"page": "7", "topage": "9"})
	var all strings.Builder
	for _, it := range res.Items {
		all.WriteString(it.Text)
	}
	assert.Equal(t, "Page 7 of 9", strings.Join(strings.Fields(all.String()), " "), "header text")
	doc := r.objs[0].header.doc
	res, _ = r.layoutHF(r.objs[0], r.objs[0].header, map[string]string{"page": "8", "topage": "9"})
	all.Reset()
	for _, it := range res.Items {
		all.WriteString(it.Text)
	}
	assert.Equal(t, "Page 8 of 9", strings.Join(strings.Fields(all.String()), " "), "header text, next page")
	assert.Same(t, doc, r.objs[0].header.doc, "the header is parsed once")
	// an explicit margin is kept
	d.opts.MarginTop = "5mm"
	assert.LessOrEqual(t, render(t, d).mt, 5*mm+0.01, "explicit top margin changed")
	_, err := d.Bytes()
	require.NoError(t, err)
}

func TestLoadErrorHandling(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.html")
	d := New()
	d.AddPage(missing)
	_, err := d.Bytes()
	assert.Error(t, err, "abort: missing file")
	d = New()
	d.AddPage(missing, LoadErrorHandling(LoadSkip))
	d.AddHTML("ok")
	assert.Len(t, render(t, d).objs, 1, "skip")
	d = New()
	d.AddPage(missing, LoadErrorHandling(LoadIgnore))
	assert.Len(t, render(t, d).objs, 1, "ignore")
	d = New()
	d.AddPage(missing, LoadErrorHandling(LoadSkip+1))
	_, err = d.Bytes()
	assert.ErrorIs(t, err, ErrInvalidOption, "unknown handling")
}

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
}

func hasImage(st *objState) bool {
	for i := range st.res.Items {
		if st.res.Items[i].Kind == layout.IImage {
			return true
		}
	}
	return false
}

func TestLocalFileAccess(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "i.png"), 40, 20)
	page := filepath.Join(dir, "p.html")
	require.NoError(t, os.WriteFile(page, []byte(`<img src="i.png">`), 0o644))

	d := New()
	d.AddPage(page)
	o := d.objects[0]
	assert.False(t, hasImage(render(t, d).objs[0]), "local image loaded although local file access is disabled by default")
	o.opts.EnableLocalFileAccess = true
	assert.True(t, hasImage(render(t, d).objs[0]), "image not loaded with EnableLocalFileAccess")
	o.opts.EnableLocalFileAccess = false
	o.opts.Allow = []string{dir}
	assert.True(t, hasImage(render(t, d).objs[0]), "image not loaded with Allow")
	_, err := d.Bytes()
	require.NoError(t, err)
	o.opts.Allow = nil
	o.opts.LoadMediaErrorHandling = LoadAbort
	_, err = d.Bytes()
	assert.Error(t, err, "media abort")
	// data: URLs need no file access
	d = New()
	d.AddHTML(`<img src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7">`)
	assert.True(t, hasImage(render(t, d).objs[0]), "data URL image not loaded")
}

func TestHTTP(t *testing.T) {
	var got struct {
		header, user, pass, method, field, cssHeader string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/s.css":
			got.cssHeader = r.Header.Get("X-Test")
			w.Header().Set("Content-Type", "text/css")
			_, _ = fmt.Fprint(w, "h1 { page-break-before: always }")
		case "/latin1":
			w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
			_, _ = w.Write([]byte("<p>caf\xe9</p>"))
		default:
			var ok bool
			if got.user, got.pass, ok = r.BasicAuth(); !ok {
				w.Header().Set("WWW-Authenticate", `Basic realm="t"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			got.header = r.Header.Get("X-Test")
			got.method = r.Method
			got.field = r.FormValue("f")
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<link rel="stylesheet" href="s.css"><p>a</p><h1>b</h1><a href="rel.html">l</a>`)
		}
	}))
	defer srv.Close()

	d := New()
	d.AddPage(srv.URL+"/page", CustomHeader("X-Test", "yes"),
		HTTPUsername("u"), HTTPPassword("p"), Post("f", "v"))
	r := render(t, d)
	assert.Equal(t, "yes", got.header, "custom header")
	assert.Equal(t, "u", got.user, "username")
	assert.Equal(t, "p", got.pass, "password")
	assert.Equal(t, "POST", got.method, "method")
	assert.Equal(t, "v", got.field, "post field")
	assert.Empty(t, got.cssHeader, "custom header propagated to sub-resource without CustomHeaderPropagation")
	st := r.objs[0]
	assert.Equal(t, 2, st.pages, "linked style sheet applied")
	link := ""
	for _, it := range st.res.Items {
		if it.Kind == layout.ILink {
			link = it.URL
		}
	}
	assert.Equal(t, srv.URL+"/rel.html", link, "link resolved against the page URL")

	d = New()
	d.AddPage(srv.URL + "/latin1")
	assert.Contains(t, texts(render(t, d).objs[0], 0), "café", "latin-1 page")
}

func TestSmartShrinking(t *testing.T) {
	const html = `<div style="width:1400px;height:10px;background:red"></div>`
	d := New()
	d.AddHTML(html)
	o := d.objects[0]
	st := render(t, d).objs[0]
	base := 72.0 / 96
	assert.LessOrEqual(t, st.scale, base*0.6, "scale about half of the base")
	assert.GreaterOrEqual(t, st.scale, base*0.45, "scale about half of the base")
	o.opts.DisableSmartShrinking = true
	assert.InDelta(t, base, render(t, d).objs[0].scale, 1e-9, "scale with shrinking disabled")
	o.opts.Zoom = 2
	assert.InDelta(t, base*2, render(t, d).objs[0].scale, 1e-9, "zoomed scale")
}

func TestGeometry(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{{"10", 10 * mm}, {"10mm", 10 * mm}, {"2cm", 20 * mm}, {"1in", 72}, {"36pt", 36}, {"0", 0}, {"1.5in", 108}}
	for _, c := range cases {
		got, err := parseUnitReal(c.in)
		if assert.NoError(t, err, "parseUnitReal(%q)", c.in) {
			assert.InDelta(t, c.want, got, 1e-6, "parseUnitReal(%q)", c.in)
		}
	}
	_, err := parseUnitReal("abc")
	assert.Error(t, err, "bad length")
	w, h, err := pageGeometry(&globalOptions{})
	assert.NoError(t, err)
	assert.Equal(t, 595, int(w+0.5), "default page width")
	assert.Equal(t, 842, int(h+0.5), "default page height")
	w, h, _ = pageGeometry(&globalOptions{PageSize: "Letter", Orientation: "Landscape"})
	assert.Equal(t, 792, int(w+0.5), "letter landscape width")
	assert.Equal(t, 612, int(h+0.5), "letter landscape height")
	w, h, _ = pageGeometry(&globalOptions{PageWidth: "100", PageHeight: "50mm"})
	assert.Equal(t, 100, int(w/mm+0.5), "custom width")
	assert.Equal(t, 50, int(h/mm+0.5), "custom height")
	_, _, err = pageGeometry(&globalOptions{PageSize: "Nope"})
	assert.Error(t, err, "unknown size")
}

// In a quirks-mode document class selectors match case-insensitively, as in
// QtWebKit; in standards mode they do not.
func TestQuirksClassSelectors(t *testing.T) {
	const body = "<style>.Big { page-break-before: always }</style><p>a</p><p class=big>b</p>"
	for doctype, want := range map[string]int{"": 2, "<!DOCTYPE html>": 1} {
		d := New()
		d.AddHTML(doctype + body)
		assert.Equal(t, want, render(t, d).objs[0].pages, doctype)
	}
}

// Writing one Document from several goroutines leaves its options as they
// were; run with -race.
func TestConcurrentWrites(t *testing.T) {
	d := New()
	d.AddHTML("<p>x</p>", DefaultHeader(true))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_, err := d.Bytes()
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	assert.Equal(t, headerFooter{}, d.objects[0].opts.Header, "DefaultHeader changed the options")
}

// Qt keeps the paper rectangle in whole points, so wkhtmltopdf writes A4 as
// 595 x 842 and lays it out at that size.
func TestPageGeometryWholePoints(t *testing.T) {
	w, h, err := pageGeometry(&globalOptions{})
	assert.NoError(t, err)
	assert.Equal(t, [2]float64{595, 842}, [2]float64{w, h}, "A4")
	w, h, err = pageGeometry(&globalOptions{PageWidth: "100mm", PageHeight: "50.3mm"})
	assert.NoError(t, err)
	assert.Equal(t, [2]float64{283, 143}, [2]float64{w, h}, "custom")
}
