package layout

import (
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

// hasTable reports whether the document has a table element.
func hasTable(doc *dom.Node) bool {
	found := false
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == elemTable {
			found = true
		}
		return !found
	})
	return found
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
