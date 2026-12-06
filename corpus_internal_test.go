package html2pdf

// Byte-identical output guard for refactoring.
//
// TestWriteCorpus converts every fixture under testdata/layout and
// testdata/documents, plus a set of inline documents that exercise as much
// of the engine as possible, each under many option sets, and writes the
// PDFs to the directory named by HTML2PDF_CORPUS_DIR. It is skipped when the
// variable is unset, so it costs nothing in normal runs.
//
// Two passes are written: <dir>/standard uses only the built-in standard
// fonts (reproducible on any machine); <dir>/system also loads the fonts
// installed on the machine, which covers the embedded-font code paths but
// is only comparable between runs on the same machine. The clock is fixed
// with the Now option. Encrypted output is random by design and is not
// part of the corpus.
//
// To check that a change leaves the output byte for byte identical, write
// the corpus before and after and compare the directories:
//
//	HTML2PDF_CORPUS_DIR=/tmp/before go test -run TestWriteCorpus -count=1 .
//	# ... make the change ...
//	HTML2PDF_CORPUS_DIR=/tmp/after go test -run TestWriteCorpus -count=1 .
//	diff -r /tmp/before /tmp/after

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/golden"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const corpusEnv = "HTML2PDF_CORPUS_DIR"

// corpusDoc is one document of the corpus: the HTML and how it is added.
type corpusDoc struct {
	name string
	html string
}

// corpusSet is one option set. build adds the document to d; when nil the
// document is added as a single page.
type corpusSet struct {
	name  string
	opts  []Option
	build func(d *Document, html string)
	// mayFail marks sets that legitimately refuse some documents (PDF/A).
	mayFail bool
}

var corpusNameRE = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func corpusFile(name string) string {
	return corpusNameRE.ReplaceAllString(name, "-")
}

func corpusDataURL(t testing.TB, mime, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("internal", "font", "testdata", file))
	require.NoError(t, err)
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func corpusImages(t testing.TB) (pngAlpha, jpg, gifURL string) {
	t.Helper()
	enc := func(mime string, b []byte) string {
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
	}
	rgba := image.NewNRGBA(image.Rect(0, 0, 48, 32))
	for y := range 32 {
		for x := range 48 {
			rgba.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 5), G: uint8(y * 7), B: 128, A: uint8(255 - x*5)})
		}
	}
	var pb, jb, gb bytes.Buffer
	require.NoError(t, png.Encode(&pb, rgba))
	require.NoError(t, jpeg.Encode(&jb, rgba, &jpeg.Options{Quality: 80}))
	pal := color.Palette{color.White, color.Black, color.RGBA{R: 200, A: 255}, color.RGBA{B: 200, A: 255}}
	pimg := image.NewPaletted(image.Rect(0, 0, 24, 24), pal)
	for y := range 24 {
		for x := range 24 {
			pimg.SetColorIndex(x, y, uint8((x/6+y/6)%4))
		}
	}
	require.NoError(t, gif.Encode(&gb, pimg, nil))
	return enc("image/png", pb.Bytes()), enc("image/jpeg", jb.Bytes()), enc("image/gif", gb.Bytes())
}

func corpusParas(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "<p>Paragraph %d. The quick brown fox jumps over the lazy dog, then waits a little while "+
			"so that the line has to wrap; pack my box with five dozen liquor jugs. AV To Ty We Wa Yo fi fl.</p>\n", i+1)
	}
	return b.String()
}

func corpusRowspanTable() string {
	var b strings.Builder
	b.WriteString(`<table border="1" style="border-collapse:collapse;width:100%"><thead><tr><th>Group</th><th>Item</th><th>Value</th></tr></thead><tbody>`)
	for g := range 30 {
		fmt.Fprintf(&b, `<tr><td rowspan="3">Group %d</td><td>a</td><td>%d</td></tr><tr><td>b</td><td>%d</td></tr><tr><td>c</td><td>%d</td></tr>`, g, g, g*2, g*3)
	}
	b.WriteString(`</tbody></table>`)
	return b.String()
}

func corpusInlineDocs(t testing.TB) []corpusDoc {
	t.Helper()
	pngURL, jpgURL, gifURL := corpusImages(t)
	headings := `<h1>Alpha</h1>` + corpusParas(8) + `<h2>Alpha one</h2>` + corpusParas(6) +
		`<h1 style="page-break-before:always">Beta</h1>` + corpusParas(8) + `<h2>Beta one</h2><h3>Beta one a</h3>` + corpusParas(6) +
		`<h1 style="page-break-before:always">Gamma</h1><p><a href="#alpha-target">internal</a> <a href="https://example.com/">external</a></p>` +
		`<a name="alpha-target"></a>` + corpusParas(4)
	fontFace := func(family, mime, file, format string) string {
		return `@font-face{font-family:"` + family + `";src:url(` + corpusDataURL(t, mime, file) + `) format("` + format + `")}`
	}
	webFonts := `<style>` +
		fontFace("Rich Woff", "font/woff", "rich.woff", "woff") +
		fontFace("Rich Woff2", "font/woff2", "rich.woff2", "woff2") +
		fontFace("Synth CFF", "font/otf", "synth-cff.otf", "opentype") +
		fontFace("Synth CID", "font/otf", "synth-cid.otf", "opentype") +
		fontFace("Synth Kern", "font/otf", "synth-kern.otf", "opentype") +
		subsetRules(t, "") + `
		p{font-size:18px;margin:6px 0}</style>
		<p style="font-family:'Rich Woff',serif">Rich WOFF: ABCD abcd 1234</p>
		<p style="font-family:'Rich Woff2',serif">Rich WOFF2: ABCD abcd 1234</p>
		<p style="font-family:'Synth CFF',serif">ABCD CFF</p>
		<p style="font-family:'Synth CID',serif">ABCD CID</p>
		<p style="font-family:'Synth Kern',serif;text-rendering:optimizeLegibility">AVAVAV kerning ABCD</p>
		<p style="font-family:'Lato',Times">` + issueText + ` Zażółć gęślą jaźń 12 “quoted” ƀ</p>
		<p style="font-family:'Missing Family',Times,serif">Fallback to the next family</p>`
	svgInline := `<svg width="200" height="100" viewBox="0 0 200 100" xmlns="http://www.w3.org/2000/svg">
		<defs><linearGradient id="g" x1="0" x2="1"><stop offset="0" stop-color="#06c"/><stop offset="1" stop-color="#fc0"/></linearGradient>
		<clipPath id="c"><circle cx="150" cy="50" r="30"/></clipPath></defs>
		<rect x="5" y="5" width="120" height="60" rx="8" fill="url(#g)" stroke="#333" stroke-width="2"/>
		<circle cx="150" cy="50" r="30" fill="#c33" fill-opacity="0.6" clip-path="url(#c)"/>
		<path d="M10 90 C 40 60, 80 120, 120 90 S 190 80 195 95" fill="none" stroke="#080" stroke-width="3" stroke-dasharray="6 3"/>
		<polygon points="20,20 40,20 30,40" fill="#609"/><text x="60" y="30" font-size="14" fill="#000">SVG text</text>
		<g transform="translate(150 10) rotate(15)"><line x1="0" y1="0" x2="30" y2="0" stroke="#000"/></g></svg>`
	svgData := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svgInline))
	rtl := `<body dir="rtl" style="font:18px serif"><h1>مرحبا بالعالم</h1><p>هذا نص عربي للاختبار، فيه أرقام ١٢٣ وكلمات English مختلطة.</p>
		<p dir="ltr">Left to right with <span dir="rtl">עברית ושלום</span> embedded.</p>
		<ul><li>بند أول</li><li>بند ثان</li></ul><table border="1"><tr><td>خلية</td><td>خلية ٢</td></tr></table></body>`

	return []corpusDoc{
		{"inline-basic", `<h1>Hello</h1><p>Plain document.</p>`},
		{"inline-headings-sections", `<title>Sections</title>` + headings},
		{"inline-long-text-kerning", `<body style="text-rendering:optimizeLegibility;font:16px Times">` + corpusParas(40) + `</body>`},
		{"inline-rtl-arabic", rtl},
		{"inline-cjk-fallback", `<body style="font:18px sans-serif"><p>日本語のテキスト 漢字かな交じり</p><p>中文文本 测试 繁體字</p><p>한국어 텍스트 테스트</p><p>Mixed English 日本語 text.</p></body>`},
		{"inline-web-fonts", webFonts},
		{"inline-css-variables-calc", `<style>:root{--gap:12px;--brand:#0a58ca;--w:60%}
			.box{width:calc(var(--w) - 2 * var(--gap));padding:var(--gap);margin:calc(var(--gap) / 2) 0;background:var(--brand);color:#fff;font-size:calc(10px + 0.5em)}
			.nest{--gap:4px;padding:var(--gap);border:calc(var(--gap) / 2) solid var(--brand,red)}</style>
			<div class="box">calc and var</div><div class="nest">nested override</div><div class="box" style="width:calc(100% - 40px)">wide</div>`},
		{"inline-flexbox", `<style>.row{display:flex;gap:8px;margin:6px 0}.row>div{padding:6px;background:#def;border:1px solid #69c}
			.g1{flex:1}.g2{flex:2}.wrap{flex-wrap:wrap}.wrap>div{flex:0 0 30%}.col{flex-direction:column;height:120px;justify-content:space-between}
			.c{align-items:center;justify-content:center;height:80px}.rev{flex-direction:row-reverse}</style>
			<div class="row"><div class="g1">one</div><div class="g2">two two</div><div>three</div></div>
			<div class="row wrap"><div>a</div><div>b</div><div>c</div><div>d</div><div>e</div></div>
			<div class="row col"><div>top</div><div>mid</div><div>bottom</div></div>
			<div class="row c"><div>centered</div></div><div class="row rev"><div>1</div><div>2</div><div>3</div></div>`},
		{"inline-webkit-box", `<style>.b{display:-webkit-box;-webkit-box-orient:horizontal;-webkit-box-pack:justify;-webkit-box-align:center;height:60px;border:1px solid #333}
			.b>div{-webkit-box-flex:1;padding:4px;background:#fed}.v{-webkit-box-orient:vertical;height:150px}</style>
			<div class="b"><div>left</div><div style="-webkit-box-flex:2">middle</div><div>right</div></div>
			<div class="b v"><div>top</div><div>bottom</div></div>`},
		{"inline-table-rowspans-pages", `<title>Rowspans</title>` + corpusRowspanTable()},
		{"inline-table-colspans-widths", `<table border="1" style="border-collapse:collapse"><caption>Caption</caption><colgroup><col width="100"><col></colgroup>
			<tr><th colspan="2">Head</th></tr><tr><td>x</td><td style="width:300px">wide <b>cell</b></td></tr>
			<tr><td rowspan="2">r</td><td>s</td></tr><tr><td>t</td></tr></table>
			<table cellspacing="6" cellpadding="3" style="background:#eee;margin-top:10px"><tr><td>1</td><td>2</td></tr></table>`},
		{"inline-floats", `<style>.l{float:left;width:30%;height:70px;background:#fcc;margin:0 10px 10px 0}.r{float:right;width:25%;height:120px;background:#cfc}
			.cl{clear:both}</style><div class="l">left</div><div class="r">right</div>` + corpusParas(5) + `<div class="cl">cleared</div>` + corpusParas(2)},
		{"inline-positioned-zindex", `<style>.c{position:relative;height:200px;border:1px solid #000;margin:10px}
			.a,.b,.d{position:absolute;width:100px;height:80px;color:#fff}.a{left:10px;top:10px;background:#c00;z-index:3}
			.b{left:50px;top:40px;background:#0a0;z-index:2}.d{left:90px;top:70px;background:#00c;z-index:1;opacity:.7}
			.f{position:fixed;right:10px;top:10px;background:#fc0;padding:4px}.s{position:sticky;top:0}</style>
			<div class="c"><div class="a">A</div><div class="b">B</div><div class="d">C</div></div><div class="f">fixed</div>
			<div style="position:relative;left:20px;top:5px">relative</div>` + corpusParas(3)},
		{"inline-overflow-clipping", `<style>.o{width:150px;height:60px;overflow:hidden;border:1px solid #000;margin:6px}
			.r{border-radius:20px;overflow:hidden;width:120px;height:80px;background:#06c}.r>div{width:200px;height:200px;background:#c60}</style>
			<div class="o">` + strings.Repeat("overflowing text ", 20) + `</div><div class="o" style="overflow:scroll">scroll</div>
			<div class="r"><div>rounded clip</div></div><div style="width:100px;height:40px;overflow:auto">` + strings.Repeat("auto ", 40) + `</div>`},
		{"inline-orphans-widows", `<style>p{orphans:3;widows:3;margin:0 0 10px}.k{page-break-inside:avoid;border:1px solid #999;padding:4px}
			.b{page-break-before:always}</style>` + corpusParas(22) + `<div class="k">` + corpusParas(3) + `</div>` + corpusParas(14) + `<h2 class="b">After break</h2>` + corpusParas(6)},
		{"inline-svg-inline-and-image", `<h2>Inline SVG</h2>` + svgInline + `<h2>SVG image</h2><img src="` + svgData + `" width="200" height="100">
			<div style="width:150px;height:80px;background:url(` + svgData + `) no-repeat"></div>`},
		{"inline-raster-images", `<p>PNG alpha <img src="` + pngURL + `"> JPEG <img src="` + jpgURL + `"> GIF <img src="` + gifURL + `"></p>
			<div style="background:#ccc;padding:10px"><img src="` + pngURL + `" style="width:200px;opacity:.8"></div>
			<div style="width:200px;height:120px;background:url(` + jpgURL + `) repeat;border:1px solid #000"></div>
			<img src="` + gifURL + `" style="display:block;width:100%;max-width:300px;image-rendering:pixelated">`},
		{"inline-forms", `<form><p>Name <input type="text" name="n" value="Ada" size="20"></p><p><input type="checkbox" name="c" checked> check
			<input type="radio" name="r" value="1" checked> one <input type="radio" name="r" value="2"> two</p>
			<p><select name="s"><option>One</option><option selected>Two</option></select></p>
			<p><textarea name="t" rows="3" cols="30">Some text</textarea></p><p><input type="submit" value="Send"> <button>Button</button></p></form>`},
		{"inline-lists-counters", `<style>ol{counter-reset:x}li::before{content:counter(x) ". ";counter-increment:x}ul.sq{list-style:square}</style>
			<ol><li>one</li><li>two<ul class="sq"><li>nested</li></ul></li></ol><ol type="i"><li>roman</li><li>roman</li></ol><dl><dt>Term</dt><dd>Definition</dd></dl>`},
		{"inline-page-rules", `<style>@page{size:A5 landscape;margin:15mm}@page :first{margin-top:40mm}.n{page-break-before:always}
			body{font:14px Helvetica}</style><h1>@page rules</h1>` + corpusParas(4) + `<div class="n"><h1>Second page</h1>` + corpusParas(3) + `</div>`},
		{"inline-media-queries", `<style>.x{background:#fcc}@media print{.x{background:#cfc}.p{display:none}}@media (max-width:600px){.y{color:#c00}}
			@media (min-width:900px){.y{color:#00c}}@media screen{.s{font-weight:bold}}</style>
			<div class="x">print vs screen</div><div class="p">hidden in print</div><div class="y">viewport</div><div class="s">screen only bold</div>`},
		{"inline-backgrounds-borders", `<div style="border:4px double #333;border-radius:12px;padding:10px;background:linear-gradient(#fff,#9cf);box-shadow:3px 3px 6px #888">gradient, radius, shadow</div>
			<div style="border-top:3px dashed red;border-bottom:3px dotted blue;border-left:5px solid green;border-right:2px ridge #999;padding:8px;margin:8px 0">mixed borders</div>
			<div style="background:radial-gradient(circle,#ff0,#f00);height:60px"></div><div style="transform:rotate(5deg);width:100px;background:#eef">rotated</div>`},
		{"inline-text-styles", `<p style="font:italic bold 20px/1.4 Georgia,serif;text-decoration:underline;letter-spacing:1px;word-spacing:4px">Styled</p>
			<p style="text-align:justify;width:300px">` + strings.Repeat("Justified text wraps and spreads. ", 8) + `</p>
			<p style="text-transform:uppercase;text-indent:20px;line-height:2">transform and indent</p>
			<pre>preformatted
  text   here</pre><code>mono</code> <sub>sub</sub> <sup>sup</sup> <s>strike</s> <mark>mark</mark> &copy; &euro; &#x2603;
			<p style="font-family:Courier,monospace;white-space:nowrap;text-overflow:ellipsis;overflow:hidden;width:120px">nowrap ellipsis text</p>`},
		{"inline-links-anchors", `<h1 id="top">Links</h1><p><a href="#end">to end</a> <a href="https://example.com/a?b=c">absolute</a> <a href="rel/page.html">relative</a>
			<a href="mailto:a@example.com">mail</a></p><div style="height:1200px"></div><h2 id="end">End</h2><a href="#top">back</a>`},
	}
}

func corpusSets() []corpusSet {
	hfBody := `<style>body{font:10px Helvetica;margin:0}</style>`
	hfHeader := dataHTML(hfBody + `<b>Header</b> <span class="section"></span> <span class="date"></span> <span class="title"></span>`)
	hfFooter := dataHTML(hfBody + `<div style="text-align:right">Page <span class="page"></span> / <span class="topage"></span> (<span class="frompage"></span>-<span class="subpage"></span>/<span class="subtopage"></span>)</div>`)
	tocBuild := func(d *Document, html string) {
		d.AddCoverHTML(`<h1 style="margin-top:200px;text-align:center">Cover page</h1><p style="text-align:center">Subtitle</p>`)
		d.AddTOC(TOCHeaderText("Contents"), TOCLevelIndentation("2em"), TOCTextSizeShrink(0.8))
		d.AddHTML(html)
		d.AddHTML(`<title>Second object</title><h1>Appendix</h1><h2>Appendix detail</h2>` + corpusParas(3))
	}
	return []corpusSet{
		{name: "default"},
		{name: "print-media", opts: []Option{PrintMediaType(true)}},
		{name: "landscape", opts: []Option{Orientation("Landscape")}},
		{name: "a5", opts: []Option{PageSize("A5")}},
		{name: "letter", opts: []Option{PageSize("Letter")}},
		{name: "custom-margins", opts: []Option{Margins("25mm", "10mm", "30mm", "15mm")}},
		{name: "custom-page-size", opts: []Option{PageWidth("150mm"), PageHeight("200mm")}},
		{name: "zoom", opts: []Option{Zoom(1.5)}},
		{name: "zoom-no-smart-shrink", opts: []Option{Zoom(0.8), DisableSmartShrinking(true)}},
		{name: "viewport", opts: []Option{ViewportSize("800x600")}},
		{name: "dpi-300", opts: []Option{DPI(300), ImageDPI(150), ImageQuality(60)}},
		{name: "header-footer-text", opts: []Option{
			HeaderLeft("[section]"), HeaderCenter("[title]"), HeaderRight("[date] [time]"), HeaderLine(true), HeaderSpacing(3), HeaderFontSize(9),
			FooterLeft("[frompage]-[topage]"), FooterCenter("Page [page] of [topage] [sitepage]/[sitepages]"), FooterRight("[webpage] [doctitle]"),
			FooterLine(true), FooterSpacing(3), FooterFontName("Times"), FooterFontSize(8), Replace("who", "me"),
		}},
		{name: "header-footer-html", opts: []Option{HeaderHTML(hfHeader), FooterHTML(hfFooter), HeaderSpacing(2), FooterSpacing(2)}},
		{name: "cover-toc-outline", build: tocBuild, opts: []Option{OutlineDepth(2), EnableTOCBackLinks(true)}},
		{name: "toc-no-links-no-dots", build: func(d *Document, html string) {
			d.AddTOC(DisableDottedLines(true), DisableTOCLinks(true))
			d.AddHTML(html)
		}},
		{name: "no-outline", opts: []Option{NoOutline(true)}},
		{name: "grayscale", opts: []Option{Grayscale(true)}},
		{name: "low-quality", opts: []Option{LowQuality(true)}},
		{name: "no-compression", opts: []Option{NoPDFCompression(true)}},
		{name: "no-background", opts: []Option{NoBackground(true)}},
		{name: "no-images", opts: []Option{NoImages(true)}},
		{name: "forms", opts: []Option{EnableForms(true)}},
		{name: "tagged", opts: []Option{TaggedPDF(true), Lang("en-GB"), Title("Tagged")}},
		{name: "compact", opts: []Option{CompactPDF(true)}},
		{name: "compact-tagged", opts: []Option{CompactPDF(true), TaggedPDF(true)}},
		{name: "pdfa-2b", mayFail: true, opts: []Option{PDFA(PDFA2b), Title("PDF/A"), Author("A. Author"), Lang("en")}},
		{name: "xmp-metadata", opts: []Option{
			XMPMetadata(true), Title("Metadata title"), Author("A. Author"), Subject("Subject"), Keywords("one, two"), Creator("Corpus"), Lang("en-GB"),
		}},
		{name: "css-page-rules", opts: []Option{CSSPageRules(true)}},
		{name: "layout-media-queries", opts: []Option{LayoutMediaQueries(true)}},
		{name: "copies-collated", opts: []Option{Copies(2)}},
		{name: "copies-uncollated", opts: []Option{Copies(3), NoCollate(true)}},
		{name: "min-font-size", opts: []Option{MinimumFontSize(14), PageOffset(4)}},
		{name: "disable-links", opts: []Option{DisableExternalLinks(true), DisableInternalLinks(true)}},
		{name: "everything", build: tocBuild, opts: []Option{
			PrintMediaType(true), CSSPageRules(true), LayoutMediaQueries(true), PageSize("A4"), Margins("20mm", "15mm", "20mm", "15mm"),
			HeaderHTML(hfHeader), FooterLeft("[page]/[topage]"), TaggedPDF(true), CompactPDF(true), EnableForms(true), XMPMetadata(true), Title("All"),
		}},
	}
}

// writeCorpus converts every document under every option set into dir.
// newFonts nil means the system fonts; skips counts refused PDF/A variants.
func writeCorpus(t *testing.T, dir string, newFonts func() *font.Collection, docs []corpusDoc) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o750))
	sets := corpusSets()
	now := Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, doc := range docs {
		for _, set := range sets {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				d := New(append([]Option{now}, set.opts...)...)
				d.newFonts = newFonts
				if set.build != nil {
					set.build(d, doc.html)
				} else {
					d.AddHTML(doc.html)
				}
				out, err := d.Bytes()
				if err != nil {
					if set.mayFail {
						return
					}
					assert.NoError(t, err, "%s under %s", doc.name, set.name)
					return
				}
				name := filepath.Join(dir, corpusFile(doc.name)+"__"+corpusFile(set.name)+".pdf")
				assert.NoError(t, os.WriteFile(name, out, 0o600))
			}()
		}
	}
	wg.Wait()
}

func TestWriteCorpus(t *testing.T) {
	dir := os.Getenv(corpusEnv)
	if dir == "" {
		t.Skip(corpusEnv + " is not set")
	}
	var docs []corpusDoc
	for _, sub := range []string{"layout", "documents"} {
		files, err := filepath.Glob(filepath.Join("testdata", sub, "*.html"))
		require.NoError(t, err)
		for _, f := range files {
			base := strings.TrimSuffix(filepath.Base(f), ".html")
			docs = append(docs, corpusDoc{name: sub + "-" + base, html: golden.Fixture(t, sub+"/"+filepath.Base(f))})
		}
	}
	docs = append(docs, corpusInlineDocs(t)...)
	writeCorpus(t, filepath.Join(dir, "standard"), font.NewEmptyCollection, docs)
	writeCorpus(t, filepath.Join(dir, "system"), nil, docs)
}
