package layout

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runKern lays out HTML with only the synthetic kerned font of the font
// package's tests ("Synth Kern": glyphs A-D advancing 600, 700, 800 and
// 800, others (.notdef, so space) 500; kerning A-B -50, B-A -30, A-C +20,
// C-D -80, D-C -60, space-A -25, B-space -15 per 1000 em).
func runKern(t *testing.T, html string, width float64) *Result {
	t.Helper()
	fonts := font.NewEmptyCollection()
	require.NoError(t, fonts.AddFile(filepath.Join("..", "font", "testdata", "synth-kern.otf")))
	doc := dom.Parse(`<style>body{margin:0;font:10px/20px "Synth Kern"} p{margin:0}</style>` + html)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == "style" {
			cas.Add(css.Parse(n.Text(), css.Options{Media: "screen", ViewportWidth: width}), css.OriginAuthor)
		}
		return true
	})
	return Layout(doc, Config{Width: width, Fonts: fonts, Cascade: cas})
}

// drawnWidth is the advance of a text item as the PDF writer draws it.
func drawnWidth(it Item) float64 {
	f, w, k := it.Face, 0.0, 0.0
	prev := -1
	for _, r := range it.Text {
		w += f.Advance(r)*it.Size/1000 + it.LetterSp
		if r == ' ' {
			w += it.WordSp
		}
		g := f.GlyphID(r)
		if it.Kern && prev >= 0 {
			k += f.Kern(uint16(prev), g)
		}
		prev = int(g)
	}
	return w + k*it.Size/1000
}

func texts(r *Result) []Item {
	var out []Item
	for i := range r.Items {
		if r.Items[i].Kind == IText {
			out = append(out, r.Items[i])
		}
	}
	return out
}

func TestKerningStyle(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	for _, tc := range []struct {
		parent, decl map[string]string
		want         bool
	}{
		{nil, nil, false},
		{nil, map[string]string{"text-rendering": "optimizeLegibility"}, true},
		{nil, map[string]string{"text-rendering": "geometricprecision"}, true},
		{nil, map[string]string{"text-rendering": "optimizeSpeed"}, false},
		{nil, map[string]string{"text-rendering": "auto"}, false},
		{nil, map[string]string{"font-kerning": "normal"}, true},
		{nil, map[string]string{"font-kerning": "auto"}, false},
		{nil, map[string]string{"font-kerning": "none", "text-rendering": "optimizeLegibility"}, false},
		{nil, map[string]string{"font-kerning": "auto", "text-rendering": "optimizeLegibility"}, true},
		// both inherit
		{map[string]string{"text-rendering": "optimizeLegibility"}, nil, true},
		{map[string]string{"text-rendering": "optimizeLegibility"}, map[string]string{"font-kerning": "none"}, false},
		{map[string]string{"font-kerning": "none"}, map[string]string{"text-rendering": "optimizeLegibility"}, false},
		{map[string]string{"font-kerning": "normal"}, map[string]string{"text-rendering": "optimizeSpeed"}, true},
		{map[string]string{"font-kerning": "none"}, map[string]string{"font-kerning": "inherit"}, false},
	} {
		p := c.computeStyle(cascaded(tc.parent), root)
		assert.Equal(t, tc.want, c.computeStyle(cascaded(tc.decl), p).Kerning(), "parent %v, element %v", tc.parent, tc.decl)
	}
	// -webkit-font-kerning is an alias
	d := css.ParseDeclarations("-webkit-font-kerning: normal", "")
	require.Len(t, d, 1, "-webkit-font-kerning parsed as %+v", d)
	assert.Equal(t, "font-kerning", d[0].Name)
}

func TestWebkitTextAlign(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	for _, tc := range []struct {
		decl      string
		align     TextAlign
		blockWide bool
	}{
		{"-webkit-center", alignCenter, true},
		{"-webkit-left", alignLeft, true},
		{"-webkit-right", alignRight, true},
		{"center", alignCenter, false},
	} {
		p := c.computeStyle(cascaded(map[string]string{"text-align": tc.decl}), root)
		assert.Equal(t, tc.align, p.TextAlign, "text-align: %s", tc.decl)
		assert.Equal(t, tc.blockWide, p.WebkitAlign, "text-align: %s", tc.decl)
		child := c.computeStyle(nil, p)
		assert.Equal(t, tc.blockWide, child.WebkitAlign, "inherited text-align: %s", tc.decl)
	}
}

// cascaded returns the cascade result with the declarations m, or nil for
// a nil m.
func cascaded(m map[string]string) *css.Computed {
	if m == nil {
		return nil
	}
	return &css.Computed{Decls: m}
}

// Every text item must be drawn exactly as wide as it was laid out, with or
// without kerning, across spaces, line breaks, justification, letter and
// word spacing, hyphens, break-word and element boundaries.
func TestKerningMeasuredEqualsDrawn(t *testing.T) {
	cases := []string{
		`<p>ABAB CDCD BA DC AC</p>`,
		`<p>ABAB BA AB ABAB ABAB BA AB ABAB ABABAB AB B A BA</p>`,
		`<p style="text-align:justify">ABAB BA AB ABAB ABAB BA AB ABAB ABABAB AB B A BA DCDC AB BA</p>`,
		`<p style="text-align:justify;letter-spacing:1px;word-spacing:3px">ABAB BA AB ABAB ABAB BA AB ABAB ABABAB AB B A BA DCDC AB</p>`,
		`<p style="text-align:right">AB-AB-AB-AB-AB-AB-AB-AB-AB-AB-AB-AB-AB-AB-AB-AB</p>`,
		`<p style="word-wrap:break-word">ABABABABABABABABABABABABABABABABABABABABABABABABABAB BA</p>`,
		`<p style="white-space:pre-wrap">AB  BA   AB	BA AB  BA   AB	BA AB  BA   AB	BA</p>`,
		`<p style="white-space:pre">AB  BA
BA AB</p>`,
		`<p>AB<b>BA</b>AB <span style="letter-spacing:2px">ABBA</span> A<i>B</i> <span style="font-size:20px">AB</span>BA</p>`,
		`<p>AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB&#x200B;AB</p>`,
		`<p style="text-align:center">AB  <span> BA</span> AB&nbsp;BA</p>`,
		`<ol><li>ABBA</li></ol>`,
	}
	for _, kerning := range []string{"", "body{text-rendering:optimizeLegibility}", "body{font-kerning:normal}"} {
		for _, html := range cases {
			for _, width := range []float64{60, 97, 500} {
				r := runKern(t, "<style>"+kerning+"</style>"+html, width)
				items := texts(r)
				require.NotEmpty(t, items, "%s: no text", html)
				for _, it := range items {
					assert.Equal(t, kerning != "", it.Kern, "%s %s: item %q Kern", kerning, html, it.Text)
					assert.InDelta(t, it.W, drawnWidth(it), 1e-9, "%s %s width %v: item %q laid out vs drawn", kerning, html, width, it.Text)
				}
				// Items on a line follow each other without overlapping.
				sort.SliceStable(items, func(i, j int) bool {
					if items[i].Base != items[j].Base {
						return items[i].Base < items[j].Base
					}
					return items[i].X < items[j].X
				})
				for i := 1; i < len(items); i++ {
					a, b := items[i-1], items[i]
					if a.Base == b.Base {
						assert.LessOrEqual(t, a.X+a.W, b.X+1e-9, "%s %s width %v: %q overlaps %q", kerning, html, width, a.Text, b.Text)
					}
				}
			}
		}
	}
}

func TestKerningApplied(t *testing.T) {
	const html = `<p>ABAB CDC</p>`
	plain := runKern(t, html, 500)
	kerned := runKern(t, `<style>p{text-rendering:optimizeLegibility}</style>`+html, 500)
	pi, ki := find(t, plain, "ABAB"), find(t, kerned, "ABAB")
	require.False(t, pi.Kern, "plain text Kern flag")
	require.True(t, ki.Kern, "kerned text Kern flag")
	assert.InDelta(t, (600+700+600+700+500+800+800+800)/100.0, pi.W, 0.01, "unkerned width")
	// A-B -50, B-A -30, A-B -50, B-space -15, C-D -80, D-C -60
	assert.InDelta(t, pi.W-(50+30+50+15+80+60)/100.0, ki.W, 0.01, "kerned width")

	// Kerning stops at element boundaries, as in wkhtmltopdf.
	r := runKern(t, `<p style="text-rendering:optimizeLegibility">A<span>B</span>A</p>`, 500)
	a, b := find(t, r, "A"), find(t, r, "B")
	assert.InDelta(t, 6, a.W, 0.01, "A width (no kerning across elements)")
	assert.InDelta(t, 6, b.X, 0.01, "B start (no kerning across elements)")

	// A space-A pair is not kerned when the line breaks at the space.
	r = runKern(t, `<p style="text-rendering:optimizeLegibility;width:25px">AAAA AAAA</p>`, 500)
	items := texts(r)
	require.Len(t, items, 2, "want two lines")
	assert.NotEqual(t, items[0].Base, items[1].Base, "want two lines")
	assert.InDelta(t, 24, items[1].W, 0.01, "second line width")
}

// Min- and max-content widths include kerning, so shrink-to-fit boxes hold
// their text on one line.
func TestKerningIntrinsicWidth(t *testing.T) {
	for _, html := range []string{
		`<div style="float:left;text-rendering:optimizeLegibility">ABAB BABA CDCD</div>`,
		`<table style="text-rendering:optimizeLegibility"><tr><td>ABAB BABA CDCD</td></tr></table>`,
		`<div style="float:left;font-kerning:normal"><span>ABAB </span><b>BA </b><span style="white-space:pre">AB  BA</span></div>`,
	} {
		r := runKern(t, html, 500)
		items := texts(r)
		for _, it := range items[1:] {
			if !assert.InDelta(t, items[0].Base, it.Base, 0.01, "%s: text wraps: %+v", html, items) {
				break
			}
		}
	}
	// The float is as wide as its text in Qt's hinted metrics, which are
	// not kerned; the kerned text is narrower.
	r := runKern(t, `<div style="float:left;background:red;text-rendering:optimizeLegibility">ABAB</div>`, 500)
	bg := rects(r, red)
	it := find(t, r, "ABAB")
	require.Len(t, bg, 1, "float background")
	assert.InDelta(t, 26, bg[0].W, 0.01, "float background width")
	assert.InDelta(t, 26-1.3, it.W, 0.01, "text width")
}

// Right-to-left runs are drawn reversed and are not kerned.
func TestKerningSkipsRTL(t *testing.T) {
	r := runKern(t, `<p style="text-rendering:optimizeLegibility">ABAB אבאב</p>`, 500)
	for _, it := range texts(r) {
		assert.Equal(t, !strings.ContainsRune(it.Text, 'א'), it.Kern, "item %q Kern", it.Text)
	}
}
