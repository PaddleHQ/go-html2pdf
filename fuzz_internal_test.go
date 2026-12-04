package html2pdf

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// refuseTransport fails every HTTP request, so fuzzed documents cannot reach
// the network (data: URLs are decoded in memory and never use it).
type refuseTransport struct{}

func (refuseTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("fuzz: network access refused")
}

// isolated returns the options that keep a fuzzed conversion away from the
// disk and the network: an empty in-memory file system, no local file
// access, a transport that refuses everything and a short timeout.
func isolated() []Option {
	return []Option{
		FileSystem(fstest.MapFS{}),
		EnableLocalFileAccess(false),
		HTTPTransport(refuseTransport{}),
		Timeout(time.Second),
	}
}

// FuzzParseUnitReal covers the length parser behind margins and page sizes.
func FuzzParseUnitReal(f *testing.F) {
	for _, s := range []string{
		"", "0", "10", "10mm", "1.5cm", "2in", "2 inch", "12pt", "6pc", "96px", "1m", "3dd", "4cc", ".5", "5.", "-5mm", "1e3mm", "1e400", "NaN", "Inf", "+Inf",
		"--1", "1..2", "mm", " 10 mm ", "1\x00mm", "99999999999999999999999999mm", "0x10", "1_000", "1,5cm", "10Mm", "١٢mm",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := parseUnitReal(s)
		if err != nil {
			assert.Zero(t, v, "parseUnitReal(%q) with error %v", s, err)
			return
		}
		assert.False(t, math.IsNaN(v) || math.IsInf(v, 0), "parseUnitReal(%q) = %v", s, v)
	})
}

// FuzzPageGeometry covers page size, orientation and margin parsing through
// the public options.
func FuzzPageGeometry(f *testing.F) {
	for _, s := range []string{"A4", "Letter", "a0", "B10", "nosuch", "", "10mm", "1in", "-1", "1e9", "0", "NaN", "Inf", "100000cm"} {
		f.Add(s, s, "Landscape")
	}
	f.Add("A4", "10mm", "Portrait")
	f.Add("", "5cm", "")
	f.Fuzz(func(t *testing.T, size, length, orient string) {
		d := New(append(isolated(), PageSize(size), PageWidth(length), PageHeight(length), Orientation(orient),
			Margins(length, length, length, length))...)
		d.AddHTML("<p>x</p>")
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		var sink strings.Builder
		_ = d.WriteContext(ctx, &sink)
	})
}

// FuzzSubstitute covers [variable] substitution in headers and footers.
func FuzzSubstitute(f *testing.F) {
	for _, s := range []string{
		"", "[page]", "Page [page] of [topage]", "[PAGE]", "[date] [time] [isodate]", "[section]/[subsection]", "[webpage] [title] [doctitle]",
		"[", "]", "[]", "[[page]]", "[page", "page]", "[a-b]", "[ü]", "[x][y][z]", "[sitepage] of [sitepages]", "[frompage]-[topage]", "\x00[page]\xff",
		strings.Repeat("[page]", 100), strings.Repeat("[", 1000),
	} {
		f.Add(s)
	}
	vars := map[string]string{"page": "3", "topage": "10", "title": "T [page]", "x": "[x]", "section": "", "y": "<b>"}
	f.Fuzz(func(t *testing.T, s string) {
		out := substitute(s, vars)
		if !strings.Contains(s, "[") {
			assert.Equal(t, s, out, "no placeholder in %q", s)
		}
		// The same text through the public API as header and footer text.
		d := New(isolated()...)
		d.AddHTML("<h1>T</h1><p>body</p>",
			HeaderLeft(s), HeaderCenter(s), HeaderRight(s), FooterLeft(s), FooterCenter(s), FooterRight(s),
			Replace("x", s), Replace(s, "v"))
		_, err := d.Bytes()
		require.NoError(t, err, "conversion failed")
	})
}

var pipelineSeeds = []string{
	"", " ", "<", "<html>", "plain text only", "<table>", "<table><tr><td rowspan=5 colspan=9>x", "<td>stray cell</td>",
	"<ul><li><ol><li><ul><li>deep", "<img>", "<img src='missing.png' alt='alt text'>", "<br><br><br>",
	"<div style='float:left'><div style='float:right'><table><tr><td><div style='float:left'>x",
	"<p style='width:0'>averyveryverylongwordthatcannotfit and more</p>",
	"<div style='width:-5px;height:-9px;margin:-50px;padding:-3px'>neg</div>",
	"<span style='display:table-cell'>cell</span><span style='display:table-row'>row</span>",
	"<div style='position:absolute;left:0;right:0;top:0;bottom:0'>abs</div>",
	"<div style='display:inline-block;width:100%'><div style='display:inline-block;width:200%'>x</div></div>",
	"<p style='font-size:0'>zero</p><p style='font-size:5000px'>huge</p><p style='line-height:0'>lh</p>",
	"<table style='width:1px;border-collapse:collapse'><tr><td style='width:50%'>a<td style='width:90%'>b</table>",
	"<h1></h1><a href=''></a><a name=''></a><input><select></select><textarea></textarea><button></button>",
	"<pre>\ttab\n\n\nlines   spaces </pre>", "<p style='text-align:justify'>" + strings.Repeat("word ", 50) + "</p>",
	"<style>*{float:left;position:relative;display:inline-block}</style><div><p>a<b>b</b></p></div>",
	"日本語のテキスト 😀 \u200b  mixed العربية", `<body dir=rtl><p>مرحبا بالعالم hello 123 <b>עברית</b></p></body>`,
	`<style>.r{display:flex;flex-wrap:wrap;gap:4px}.r>*{flex:1 1 30%}</style><div class=r><p>a</p><p>b</p><p>c</p><p>d</p></div>`,
	`<h1>One</h1><h2>Two</h2><a href="#x">in</a><a id=x>t</a><a href="https://example.com/">out</a><a href="file:///etc/passwd">f</a>`,
	`<link rel=stylesheet href="http://127.0.0.1/a.css"><link rel=stylesheet href="local.css"><img src="http://127.0.0.1/a.png"><img src="/etc/passwd"><iframe src="x.html"></iframe>`,
	`<img src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==" width=50>`,
	`<svg width=100 height=100><circle cx=50 cy=50 r=40 fill=red /><text x=5 y=20>hi</text></svg><img src="data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg' width='10' height='10'><rect width='10' height='10'/></svg>">`,
	`<style>@font-face{font-family:F;src:url(http://127.0.0.1/f.ttf)}@import url(http://127.0.0.1/x.css);p{font-family:F;background:url(nope.png);content:"\201C"}p::before{content:counter(a) " " attr(id)}</style><p id=q>t</p>`,
	`<form><input type=text value=v><input type=checkbox checked><select><option>a<option selected>b</select><textarea>t</textarea><button>b</button></form>`,
	`<div style="transform:rotate(45deg) scale(2);opacity:.5;overflow:hidden;border-radius:50%;box-shadow:1px 1px red;background:linear-gradient(red,blue)">x</div>`,
	`<style>@page{size:A5 landscape;margin:5mm 1in 2% 0}@page :first{margin:0}</style><p style="orphans:3;widows:2">a<br>b<br>c</p>`,
	`<ol start=-3 reversed><li value=5>a<li>b</ol><dl><dt>a<dd>b</dl><center><font color=red size=7>f</font></center><marquee>m</marquee>`,
}

// FuzzConvert runs arbitrary HTML through the whole pipeline via the public
// API. The input cannot reach the disk or the network (see isolated). It must
// not panic or fail to terminate in reasonable time.
func FuzzConvert(f *testing.F) {
	for _, s := range pipelineSeeds {
		f.Add(s, false)
	}
	f.Add(pipelineSeeds[28], true)
	f.Add(pipelineSeeds[33], true)
	f.Fuzz(func(t *testing.T, html string, forms bool) {
		if len(html) > 1<<16 {
			return
		}
		d := New(append(isolated(), CSSPageRules(true))...)
		d.AddHTML(html, EnableForms(forms))
		d.AddTOC()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		start := time.Now()
		var sink strings.Builder
		_ = d.WriteContext(ctx, &sink)
		require.LessOrEqual(t, time.Since(start), 10*time.Second, "conversion too slow for a %d byte input", len(html))
	})
}
