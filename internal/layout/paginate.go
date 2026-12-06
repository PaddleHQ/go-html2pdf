package layout

import "math"

// Pagination: block flow pushes boxes that must not break across a page
// boundary to the next page, and retries a layout from a snapshot when it
// has to.

func (c *ctx) paginating() bool { return c.cfg.PageHeight > 0 && c.noBreak == 0 }

const eps = 0.01

func (c *ctx) nextPage(y float64) float64 {
	ph := c.cfg.PageHeight
	return (math.Floor((y+eps)/ph) + 1) * ph
}

// pageBreakAfter moves the cursor to the next page for page-break-after.
func (c *ctx) pageBreakAfter(l *kidsLayout) {
	if c.paginating() {
		l.cursor = c.nextPage(l.cursor + max(l.pend, 0) - eps*2)
		l.pend = 0
	}
}

func (c *ctx) atPageTop(y float64) bool {
	ph := c.cfg.PageHeight
	return math.Abs(y-math.Round(y/ph)*ph) < eps
}

// straddles reports whether a box of height h at y crosses a page boundary
// although it would fit on a single page.
func (c *ctx) straddles(y, h float64) bool {
	return h <= c.cfg.PageHeight+eps && c.crossesBoundary(y, h)
}

// crossesBoundary reports whether a box at y, h high, crosses a page
// boundary, however tall it is.
func (c *ctx) crossesBoundary(y, h float64) bool {
	if !c.paginating() || h <= 0 {
		return false
	}
	ph := c.cfg.PageHeight
	return math.Floor((y+eps)/ph) != math.Floor((y+h-eps)/ph)
}

// fit returns y, moved to the top of the next page if the box would straddle.
func (c *ctx) fit(y, h float64) float64 {
	if c.straddles(y, h) {
		return c.nextPage(y)
	}
	return y
}

// truncateMargin returns where a block whose margin starts at y and ends at
// top is placed: a margin that starts at a page top or crosses into the
// next page is truncated there, as WebKit does (RenderBlock::collapseMargins).
// This drops the top margin of the first block of a document, and of a
// block after a forced page break, the way wkhtmltopdf does.
func (c *ctx) truncateMargin(y, top float64) float64 {
	if top <= y {
		return top
	}
	if !c.atPageTop(y) {
		y = c.nextPage(y)
	}
	return min(top, y)
}

type snapshot struct {
	items, floats int
	abs           []int
}

func (c *ctx) snap() snapshot {
	s := snapshot{items: len(c.items), floats: len(*c.floats)}
	for _, a := range c.abs {
		s.abs = append(s.abs, len(*a))
	}
	return s
}

func (c *ctx) restore(s snapshot) {
	c.items = c.items[:s.items]
	*c.floats = (*c.floats)[:s.floats]
	for i, n := range s.abs {
		*c.abs[i] = (*c.abs[i])[:n]
	}
}

// unbreakable reports whether a block must not break across pages.
func unbreakable(k *Box) bool {
	st := k.St
	return st.AvoidInside || k.Kind == KImage || k.Kind == KCheck ||
		(k.isFlex() && !k.flexColumn() && !st.FlexWrap)
}
