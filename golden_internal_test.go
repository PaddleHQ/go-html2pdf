package html2pdf

import (
	"flag"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/golden"
)

// Document-level golden tests: whole conversions (page geometry, scale,
// headers and footers, table of contents, outline) restricted to the
// standard fonts and a fixed clock, with the display list of every page
// compared with testdata/golden/doc-<case>.txt. Regenerate after an
// intended change with
//
//	go test . ./internal/layout -run Golden -update
//
// Layout of single HTML fixtures is covered by internal/layout's
// TestGoldenLayout.

var update = flag.Bool("update", false, "rewrite the golden files under testdata/golden (also enabled by UPDATE_GOLDEN=1)")

func goldenDoc(opts ...Option) *Document {
	d := New(append([]Option{Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC))}, opts...)...)
	d.newFonts = font.NewEmptyCollection
	return d
}

func dataHTML(s string) string { return "data:text/html," + url.PathEscape(s) }

func dumpRun(r *run) string {
	var b strings.Builder
	n := golden.Num
	fmt.Fprintf(&b, "# page %spt x %spt, margins top=%s right=%s bottom=%s left=%s, %d pages\n",
		n(r.pw), n(r.ph), n(r.mt), n(r.mr), n(r.mb), n(r.ml), r.total)
	for _, it := range r.flat {
		fmt.Fprintf(&b, "# outline level=%d page=%d %q\n", it.level, it.page, it.title)
	}
	for oi, st := range r.objs {
		fmt.Fprintf(&b, "object %d kind=%d scale=%s viewport=%spx pageheight=%spx pages=%d first=%d\n",
			oi, st.o.kind, n(st.scale), n(st.vw), n(st.pageH), st.pages, st.first)
		for p := range st.pages {
			fmt.Fprintf(&b, "page %d (object page %d)\n", st.first+p+1, p+1)
			vars := r.vars(st, p)
			for _, hs := range []*hfState{st.header, st.footer} {
				if hs == nil {
					continue
				}
				kind := "footer"
				if hs.header {
					kind = "header"
				}
				hf := hs.hf
				if hf.HTML != "" {
					res, scale := r.layoutHF(st, hs, vars)
					fmt.Fprintf(&b, "  %s html scale=%s height=%s\n", kind, n(scale), n(res.Height))
					for i := range res.Items {
						b.WriteString("    " + golden.Item(res.Items[i]) + "\n")
					}
					continue
				}
				fmt.Fprintf(&b, "  %s left=%q center=%q right=%q line=%v\n", kind,
					substitute(hf.Left, vars), substitute(hf.Center, vars), substitute(hf.Right, vars), hf.Line)
			}
			for i := range st.buckets[p] {
				b.WriteString("  " + golden.Item(st.buckets[p][i]) + "\n")
			}
		}
	}
	return b.String()
}

func TestGoldenDocuments(t *testing.T) {
	invoice := golden.Fixture(t, "layout/real-invoice.html")
	report := golden.Fixture(t, "layout/real-report.html")
	letter := golden.Fixture(t, "layout/real-letter.html")
	email := golden.Fixture(t, "documents/email-responsive.html")
	hfBody := `<h1>Alpha</h1><p>First section.</p><h2>Alpha one</h2><p>Detail.</p>
		<h1 style="page-break-before:always">Beta</h1><p>Second section.</p>
		<h1 style="page-break-before:always">Gamma</h1><p>Third section.</p>`

	cases := []struct {
		name string
		doc  func() *Document
	}{
		{"invoice-a4", func() *Document {
			d := goldenDoc()
			d.AddHTML(invoice)
			return d
		}},
		{"report-a4", func() *Document {
			d := goldenDoc()
			d.AddHTML(report)
			return d
		}},
		{"letter-us-letter", func() *Document {
			d := goldenDoc(PageSize("Letter"), Margins("25mm", "20mm", "25mm", "20mm"))
			d.AddHTML(letter)
			return d
		}},
		{"header-footer-text", func() *Document {
			d := goldenDoc()
			d.AddHTML(hfBody, HeaderLeft("[section]"), HeaderRight("[date]"), HeaderLine(true),
				FooterCenter("Page [page] of [topage]"), FooterLeft("[title]"), FooterFontSize(9), Replace("who", "me"))
			return d
		}},
		{"header-footer-html", func() *Document {
			d := goldenDoc()
			d.AddHTML(hfBody,
				HeaderHTML(dataHTML(`<!DOCTYPE html><html><body style="margin:0;font:10px Helvetica"><b>Report</b> - <span class="section"></span></body></html>`)),
				FooterHTML(dataHTML(`<!DOCTYPE html><html><body style="margin:0;font:10px Helvetica;text-align:right">Page <span class="page"></span> / <span class="topage"></span></body></html>`)),
				HeaderSpacing(3), FooterSpacing(3))
			return d
		}},
		{"toc-cover-outline", func() *Document {
			d := goldenDoc()
			d.AddCoverHTML(`<h1 style="margin-top:200px;text-align:center">Cover</h1>`)
			d.AddTOC(TOCHeaderText("Contents"))
			d.AddHTML(`<title>Doc</title>` + hfBody)
			return d
		}},
		{"page-scale-smart-shrink", func() *Document {
			d := goldenDoc()
			d.AddHTML(`<body style="margin:0;font:14px Helvetica"><div style="width:1200px;height:80px;background:#06c;color:#fff">Wide content shrinks to fit</div><p>Text</p></body>`)
			return d
		}},
		{"page-scale-zoom-no-shrink", func() *Document {
			d := goldenDoc(DPI(96))
			d.AddHTML(`<body style="margin:0;font:14px Helvetica"><div style="width:600px;height:50px;background:#c60">Zoomed</div></body>`,
				Zoom(1.5), DisableSmartShrinking(true))
			return d
		}},
		// A responsive email: wkhtmltopdf's 0px-wide media viewport applies
		// its max-width:600px block; LayoutMediaQueries does not.
		{"email-responsive", func() *Document {
			d := goldenDoc()
			d.AddHTML(email)
			return d
		}},
		{"email-responsive-layout-media", func() *Document {
			d := goldenDoc()
			d.AddHTML(email, LayoutMediaQueries(true))
			return d
		}},
		// A web font served as Google Fonts serves it, one
		// @font-face rule per subset separated by unicode-range, latin-ext
		// first (the synthetic subsets of internal/font/testdata). Each
		// character comes from the face whose range has it; the line
		// metrics from the latin face; what no face has from the next
		// family (Times).
		{"font-subsets", func() *Document {
			d := goldenDoc()
			d.AddHTML(`<style>` + subsetRules(t, "") + `
				body { font: 20px 'Lato', Times }
				h1 { font-size: 28px }
				li { font-size: 14px }
				</style>
				<h1>Łódź invoice</h1>
				<p>` + issueText + `</p>
				<p>Zażółć gęślą jaźń: 1–2 “quoted” ƀ</p>
				<ol><li>first</li><li>Łódź</li></ol>
				<table><tr><td>Ś</td><td>Kraków 12</td></tr></table>`)
			return d
		}},
		{"landscape-a5", func() *Document {
			d := goldenDoc(PageSize("A5"), Orientation("Landscape"))
			d.AddHTML(`<body style="font:14px Helvetica"><h1>Landscape A5</h1><p>Narrow page height, wide width.</p></body>`)
			return d
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := render(t, tc.doc())
			golden.Compare(t, "doc-"+tc.name, dumpRun(r), *update)
		})
	}
}
