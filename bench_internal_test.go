package html2pdf

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// BenchmarkCacheImages converts an invoice-like document (a logo and eight
// icons, plus a large photo in the "photo" case) whose images come from a
// server that takes 5ms per response, with and without a shared Cache.
func BenchmarkCacheImages(b *testing.B) {
	delay := 5 * time.Millisecond
	big, small := testPNG(b, 1200, 800), testPNG(b, 64, 64)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=3600")
		if r.URL.Path == "/photo.png" {
			_, _ = w.Write(big)
			return
		}
		_, _ = w.Write(small)
	}))
	defer s.Close()
	var page strings.Builder
	page.WriteString(`<style>body{font:11px Helvetica} img.icon{width:12px}</style><p><img src="` + s.URL + `/logo.png" style="width:120px"></p>`)
	for i := range 8 {
		fmt.Fprintf(&page, `<p><img class=icon src="%s/icon%d.png"> line item %d</p>`, s.URL, i, i)
	}
	icons := page.String()
	photo := icons + `<p><img src="` + s.URL + `/photo.png" style="width:300px"></p>`
	run := func(b *testing.B, html string, opts ...Option) {
		b.ReportAllocs()
		for b.Loop() {
			d := New(append([]Option{Now(cacheNow)}, opts...)...)
			d.AddHTML(html)
			_, err := d.Bytes()
			require.NoError(b, err)
		}
	}
	for _, doc := range []struct{ name, html string }{{"icons", icons}, {"photo", photo}} {
		b.Run(doc.name+"/uncached", func(b *testing.B) { run(b, doc.html) })
		b.Run(doc.name+"/cached", func(b *testing.B) { run(b, doc.html, ResourceCache(NewCache(64<<20))) })
	}
}

// BenchmarkCacheFonts renders a document with six WOFF2 @font-face faces
// served with 5ms of latency, as a font CDN would: without a cache, with a
// cache of the fetched bytes only, with decoded fonts cached too, and with
// the fonts preloaded. The faces are the committed fixture unless
// $HTML2PDF_BENCH_FONTS lists WOFF2 files (separated by the OS path list
// separator) to use instead, such as six real web fonts.
func BenchmarkCacheFonts(b *testing.B) {
	var fonts [][]byte
	for _, p := range filepath.SplitList(os.Getenv("HTML2PDF_BENCH_FONTS")) {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		require.NoError(b, err)
		fonts = append(fonts, data)
	}
	if len(fonts) == 0 {
		fonts = [][]byte{richWOFF2(b)}
	}
	files := map[string][]byte{}
	srcs := map[string]string{}
	var preload []Option
	s, _ := fontServer(b, 5*time.Millisecond, files)
	for i := range 6 {
		path := fmt.Sprintf("/f%d.woff2", i)
		files[path] = fonts[i%len(fonts)]
		srcs[fmt.Sprintf("Face %d", i)] = s.URL + path
		preload = append(preload, PreloadFont(s.URL+path, files[path]))
	}
	page := fontPage(srcs)
	run := func(b *testing.B, opts ...Option) {
		b.ReportAllocs()
		for b.Loop() {
			d := New(append([]Option{Now(cacheNow)}, opts...)...)
			d.AddHTML(page)
			_, err := d.Bytes()
			require.NoError(b, err)
		}
	}
	b.Run("no-cache", func(b *testing.B) { run(b) })
	b.Run("cache-fetch-only", func(b *testing.B) {
		run(b, ResourceCache(NewCache(64<<20, CacheOnly(CacheFonts|CacheStyleSheets|CacheImages))))
	})
	b.Run("cache-decoded", func(b *testing.B) { run(b, ResourceCache(NewCache(64<<20))) })
	b.Run("preloaded", func(b *testing.B) { run(b, preload...) })
	b.Run("preloaded-cache-decoded", func(b *testing.B) {
		run(b, append(preload, ResourceCache(NewCache(64<<20)))...)
	})
}

// The benchmarks below convert deterministic, generated documents end to end
// (HTML in, PDF bytes out). They never touch the network and use only
// standard font families (Helvetica), so they depend little on which system
// fonts are installed; the Arabic benchmark uses whatever font covers Arabic
// on the machine.

func benchConvert(b *testing.B, build func() *Document) {
	b.Helper()
	b.ReportAllocs()
	var n int
	for b.Loop() {
		out, err := build().Bytes()
		require.NoError(b, err)
		n = len(out)
	}
	b.ReportMetric(float64(n)/1024, "KiB/pdf")
}

func benchHTML(b *testing.B, html string) {
	b.Helper()
	benchConvert(b, func() *Document {
		d := New()
		d.AddHTML(html)
		return d
	})
}

func textReport(paras int) string {
	var sb strings.Builder
	sb.WriteString(`<style>body{font:11px/1.4 Helvetica} p{margin:0 0 6px} a{color:#036}</style>`)
	for i := range paras {
		fmt.Fprintf(&sb, `<p>Paragraph %d: <b>bold lead</b> followed by <i>italic</i> text, a <a href="https://example.com/%d">link</a> and `+
			`<code>code</code> with <span style="color:#a00">coloured</span> words that are long enough to wrap over a couple of lines on an A4 page.</p>`, i, i) //nolint:misspell // benchmark input text; kept so results stay comparable
	}
	return sb.String()
}

func tableReport(tables, rowsEach int, striped bool) string {
	var sb strings.Builder
	sb.WriteString(`<style>body{font:10px Helvetica} table{border-collapse:collapse;width:100%;margin-bottom:10px} td,th{border:1px solid #999;padding:2px}`)
	if striped {
		sb.WriteString(`tr:nth-child(even){background:#eef} tr:nth-child(3n+1) td:first-child{font-weight:bold}`)
	}
	sb.WriteString(`</style>`)
	for range tables {
		sb.WriteString(`<table><thead><tr><th>#</th><th>Name</th><th>Description</th><th>Qty</th></tr></thead><tbody>`)
		for r := range rowsEach {
			fmt.Fprintf(&sb, `<tr><td>%d</td><td>Item %d</td><td>Some descriptive text for the row %d</td><td>%d</td></tr>`, r, r, r, r%97)
		}
		sb.WriteString(`</tbody></table>`)
	}
	return sb.String()
}

func BenchmarkConvertTextHeavy(b *testing.B) {
	benchHTML(b, textReport(3000))
}

// BenchmarkConvertTextHeavyKerned is BenchmarkConvertTextHeavy with pair
// kerning turned on (which needs an installed Helvetica or other TrueType
// fallback: the base-14 fonts are never kerned).
func BenchmarkConvertTextHeavyKerned(b *testing.B) {
	benchHTML(b, `<style>body{text-rendering:optimizeLegibility}</style>`+textReport(3000))
}

func BenchmarkConvertTables(b *testing.B) {
	// 5,000 rows over 5 tables.
	b.Run("plain", func(b *testing.B) { benchHTML(b, tableReport(5, 1000, false)) })
	b.Run("nth-child", func(b *testing.B) { benchHTML(b, tableReport(5, 1000, true)) })
}

func BenchmarkConvertLargeTable(b *testing.B) {
	for _, rows := range []int{2000, 20000} {
		b.Run(strconv.Itoa(rows)+"rows", func(b *testing.B) { benchHTML(b, tableReport(1, rows, false)) })
	}
}

func benchPNG(seed, size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.Set(x, y, color.RGBA{uint8(x*3 + seed), uint8(y*3 + seed*7), uint8(x ^ y), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func benchJPEG(seed, size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.Set(x, y, color.RGBA{uint8(x*2 + seed), uint8(y*2 + seed), uint8(seed * 5), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func BenchmarkConvertImages(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<style>img{margin:2px}</style>`)
	// 40 distinct images, each used several times, as inline data: URLs.
	var srcs []string
	for i := range 40 {
		if i%2 == 0 {
			srcs = append(srcs, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(benchPNG(i, 48)))
		} else {
			srcs = append(srcs, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(benchJPEG(i, 48)))
		}
	}
	for i := range 400 {
		fmt.Fprintf(&sb, `<img src="%s" width="60" height="60">`, srcs[i%len(srcs)])
		if i%8 == 7 {
			sb.WriteString("<p>row of images</p>")
		}
	}
	benchHTML(b, sb.String())
}

func BenchmarkConvertFlex(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<style>body{font:11px Helvetica} .row{display:flex;gap:8px;margin-bottom:6px}
.row>div{flex:1 1 0;padding:4px;background:#eef} .row>div.wide{flex:2} .wrap{display:flex;flex-wrap:wrap}
.wrap>span{flex:0 0 30%;border:1px solid #888;margin:2px}</style>`)
	for i := range 600 {
		fmt.Fprintf(&sb, `<div class="row"><div>Cell %d a</div><div class="wide">Wider cell with more text to wrap around %d</div><div>c</div></div>`, i, i)
		if i%10 == 0 {
			sb.WriteString(`<div class="wrap"><span>1</span><span>2</span><span>3</span><span>4</span><span>5</span></div>`)
		}
	}
	benchHTML(b, sb.String())
}

func BenchmarkConvertMultiObject(b *testing.B) {
	var chapters strings.Builder
	chapters.WriteString(`<style>body{font:11px Helvetica} h1{page-break-before:always}</style>`)
	for c := range 30 {
		fmt.Fprintf(&chapters, `<h1>Chapter %d</h1><h2>Overview</h2>`, c)
		for p := range 30 {
			fmt.Fprintf(&chapters, `<p>Chapter %d paragraph %d with some <b>formatted</b> text that wraps across more than a single line of the page.</p>`, c, p)
		}
	}
	cover := `<body style="text-align:center;font:30px Helvetica"><h1>Annual Report</h1><p>Generated</p></body>`
	benchConvert(b, func() *Document {
		d := New()
		d.AddCoverHTML(cover)
		d.AddTOC()
		d.AddHTML(chapters.String(),
			HeaderLeft("[doctitle]"), HeaderRight("[date]"), HeaderLine(true),
			FooterCenter("Page [page] of [topage] - [section]"), FooterLine(true), FooterFontSize(8))
		return d
	})
}

func BenchmarkConvertRTL(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<body dir="rtl" style="font:12px/1.5 Helvetica">`)
	for i := range 500 {
		fmt.Fprintf(&sb, `<p>هذه فقرة رقم %d من النص العربي الذي يحتوي على كلمات كثيرة، مع بعض الكلمات English والأرقام 12345 لاختبار الاتجاه المختلط وتقسيم الأسطر.</p>`, i)
	}
	sb.WriteString(`</body>`)
	benchHTML(b, sb.String())
}

// reportHTML builds a table-heavy report of the shape that dominates real
// workloads: a styled data table with many rows followed by many paragraphs.
func reportHTML(rows, paras int) string {
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><head><style>
body { font-family: sans-serif; font-size: 12px; color: #222 }
h1 { font-size: 20px; border-bottom: 2px solid #448 }
table.data { width: 100%; border-collapse: collapse }
table.data th { background: #eef; text-align: left; padding: 4px 6px }
table.data td { padding: 3px 6px; border-bottom: 1px solid #ddd }
table.data tr:nth-child(even) td { background: #f8f8f8 }
td.num { text-align: right; font-variant-numeric: tabular-nums }
td.status .ok { color: green } td.status .bad { color: #a00; font-weight: bold }
p.note { margin: 6px 0; line-height: 1.4 } p.note em { color: #555 }
</style></head><body><h1>Quarterly report</h1>
<table class="data"><thead><tr><th>ID</th><th>Name</th><th>Region</th><th>Amount</th><th>Status</th></tr></thead><tbody>
`)
	for i := range rows {
		status := `<span class="ok">ok</span>`
		if i%7 == 0 {
			status = `<span class="bad">late</span>`
		}
		fmt.Fprintf(&sb, `<tr><td>%d</td><td>Customer %d</td><td>Region %d</td><td class="num">%d.%02d</td><td class="status">%s</td></tr>`+"\n",
			i, i, i%12, i*37%10000, i%100, status)
	}
	sb.WriteString("</tbody></table>\n")
	for i := range paras {
		fmt.Fprintf(&sb, `<p class="note">Note %d: the figures above are <em>provisional</em> and subject to revision once the period closes; see appendix %d.</p>`+"\n", i, i%9)
	}
	sb.WriteString("</body></html>")
	return sb.String()
}

func BenchmarkFromHTMLReport(b *testing.B) {
	html := reportHTML(5000, 1000)
	b.SetBytes(int64(len(html)))
	b.ReportAllocs()
	for b.Loop() {
		_, err := FromHTML(b.Context(), html)
		require.NoError(b, err)
	}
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
