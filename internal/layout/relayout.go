package layout

import (
	"math"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// Prior is what a paginated layout leaves for laying the same document out
// again at another width (see Config.Prior). QtWebKit does not lay out
// again a table cell that keeps its width and offset in the document: it
// keeps its first layout, with the space rows took moving to a new page.
type Prior struct {
	cells map[*dom.Node]cellPos   // where each table cell was placed
	rows  map[*dom.Node][]float64 // row offsets of each table, as in ctx.screen
}

// cellPos is the top and content width of a placed table cell.
type cellPos struct {
	n    *dom.Node
	y, w float64
}

func newPrior() *Prior {
	return &Prior{cells: map[*dom.Node]cellPos{}, rows: map[*dom.Node][]float64{}}
}

// enterCell records the cell element n placed at y with content width w
// and returns a function that leaves it.
func (c *ctx) enterCell(n *dom.Node, y, w float64) func() {
	if n == nil {
		return func() {}
	}
	p := cellPos{n, y, w}
	if c.priorOut != nil {
		c.priorOut.cells[n] = p
	}
	c.openCells = append(c.openCells, p)
	return func() { c.openCells = c.openCells[:len(c.openCells)-1] }
}

// keptRows returns the prior row offsets of the table element n if a cell
// it lies in has its prior place and width, and so its prior layout.
func (c *ctx) keptRows(n *dom.Node, rows int) []float64 {
	if c.prior == nil || n == nil {
		return nil
	}
	// A first row moving to a new page moves its table, which QtWebKit
	// then lays out again (see tableLayout.row).
	offs := c.prior.rows[n]
	if len(offs) != rows || offs[0] > eps {
		return nil
	}
	for _, open := range c.openCells {
		p, ok := c.prior.cells[open.n]
		if ok && math.Abs(p.y-open.y) < eps && math.Abs(p.w-open.w) < eps {
			return offs
		}
	}
	return nil
}

// rows lays out the rows of table element n from cur and returns their
// offsets from t.top, as laid out from, and where the next content starts.
func (t *tableLayout) rows(n *dom.Node, cur float64) (offs []float64, next float64) {
	c := t.c
	kept := c.keptRows(n, len(t.g.rows))
	offs = make([]float64, 0, len(t.g.rows))
	placed := make([]float64, 0, len(t.g.rows))
	for ri, r := range t.g.rows {
		if kept != nil {
			cur = max(cur, t.top+kept[ri])
		}
		offs = append(offs, cur-t.top)
		top := cur
		cur = t.row(ri, r, cur)
		if len(r.cells) > 0 { // below top if the row moved to a new page
			top = max(top, r.cells[0].y)
		}
		placed = append(placed, top-t.top)
	}
	if c.priorOut != nil && n != nil {
		c.priorOut.rows[n] = placed
	}
	return offs, cur
}
