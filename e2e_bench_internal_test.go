package html2pdf

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The benchmarks below convert deterministic, generated documents end to end
// (HTML in, PDF bytes out). They never touch the network and use only
// standard font families (Helvetica), so they depend little on which system
// fonts are installed; the Arabic benchmark uses whatever font covers Arabic
// on the machine.

func benchConvert(b *testing.B, build func() *Document) {
	b.Helper()
	b.ReportAllocs()
	var n int
	for i := 0; i < b.N; i++ {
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
