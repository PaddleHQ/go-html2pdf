package layout

import (
	"slices"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// wkhtmltopdf loads a page in a screen layout at a zero-width viewport
// before it prints it, and QtWebKit sizes a table row by laying its cells
// out where the previous layout left them: at the row's offset in that
// screen layout below the table's printed top. A row whose content breaks
// across a page there keeps the height it gained, wherever it is printed.

// screenRows lays doc out unpaginated at a zero-width viewport and returns
// the offsets of the rows of each table, by table element, from the top
// of the table's content box.
func screenRows(doc *dom.Node, cfg Config) map[*dom.Node][]float64 {
	cfg.Width, cfg.PageHeight = 0, 0
	cfg.MissingGlyph, cfg.Tagged = nil, false
	c := newCtx(doc, cfg)
	c.rowsOut = map[*dom.Node][]float64{}
	var bg Color
	if root, _, _ := c.layoutDoc(doc, &bg); root == nil || c.err != nil {
		return nil
	}
	return c.rowsOut
}

// hasTable reports whether the box tree has a table of an element: an
// anonymous table has no screen offsets to keep.
func hasTable(b *Box) bool {
	return b.isTable() && b.Node != nil || slices.ContainsFunc(b.Kids, hasTable)
}

// imageSize is the type of Config.ImageSize.
type imageSize = func(url string) (w, h int, ok bool)

// shareImageSize wraps an ImageSize callback for the screen and print
// layouts of one document: the nth lookup of a URL in either reuses the
// nth result of the other, so an image loads and warns as often as in
// one layout.
func shareImageSize(f imageSize) (a, b imageSize) {
	if f == nil {
		return nil, nil
	}
	type result struct {
		w, h int
		ok   bool
	}
	results := map[string][]result{}
	layout := func() imageSize {
		n := map[string]int{}
		return func(u string) (int, int, bool) {
			i := n[u]
			n[u]++
			if rs := results[u]; i < len(rs) {
				return rs[i].w, rs[i].h, rs[i].ok
			}
			w, h, ok := f(u)
			results[u] = append(results[u], result{w, h, ok})
			return w, h, ok
		}
	}
	return layout(), layout()
}

// inlineSVG is the type of Config.InlineSVG.
type inlineSVG = func(n *dom.Node, inherited map[string]string, rootFontSize float64) (key string, w, h float64, ok bool)

// onceSVG wraps an InlineSVG callback so that each element is registered
// once across the screen and print layouts.
func onceSVG(f inlineSVG) inlineSVG {
	if f == nil {
		return nil
	}
	type result struct {
		key  string
		w, h float64
		ok   bool
	}
	seen := map[*dom.Node]result{}
	return func(n *dom.Node, inherited map[string]string, rootFontSize float64) (string, float64, float64, bool) {
		if r, ok := seen[n]; ok {
			return r.key, r.w, r.h, r.ok
		}
		key, w, h, ok := f(n, inherited, rootFontSize)
		seen[n] = result{key, w, h, ok}
		return key, w, h, ok
	}
}
