package layout

import (
	"math"
	"strconv"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

type tCell struct {
	b              *Box
	row, col       int
	rs, cs         int
	y, h           float64 // top and content-driven height of the last layout
	start, end, bg int     // item range and background item of the last layout
}

type tRow struct {
	b     *Box // may be nil for anonymous rows
	cells []*tCell
	head  bool
	foot  bool
}

// tCol is the width a <col> or <colgroup> gives the next span columns.
type tCol struct {
	w    Length // pixels, a percentage or auto
	span int
	next *tCol
}

type grid struct {
	rows     []*tRow
	ncols    int
	captions []*Box
	heads    int // number of leading header rows
	foots    int // number of trailing footer rows
	ovx, ovy float64
	minW     []float64
	maxW     []float64
	pct      []float64
	fixed    []bool    // column has a cell with a definite width
	fixedW   []float64 // the widest definite width of a fixed column
}

// Span limits, as in browsers: colspan is clamped to 1000 and rowspan to
// 65534. maxSpanCols also caps how far column spans may widen the grid
// beyond its real cells, so a few short tags cannot create millions of
// columns.
const (
	maxColspan  = 1000
	maxRowspan  = 65534
	maxSpanCols = 1000
)

func span(b *Box, attr string, limit int) int {
	if b.Node == nil {
		return 1
	}
	return spanAttr(b.Node, attr, limit)
}

func spanAttr(el *dom.Node, attr string, limit int) int {
	v := el.Attr(attr)
	if v == "" { // the common case; Atoi would allocate an error
		return 1
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 1
	}
	return min(n, limit)
}

// setCols keeps the columns the children of b describe if it is a table.
func (c *ctx) setCols(b *Box, vars *varEnv) {
	if b.isTable() {
		b.cols, _ = c.tableCols(b.Node, b.St, vars, autoLen)
	}
}

// tableCols returns the first and last of the columns the <col> and
// <colgroup> children of n describe, nil if there are none; def is the
// width of those without one.
func (c *ctx) tableCols(n *dom.Node, ps *Style, pv *varEnv, def Length) (first, last *tCol) {
	for el := n.FirstChild; el != nil; el = el.NextSibling {
		from, to := c.colElement(el, ps, pv, def)
		switch {
		case from == nil:
			continue
		case first == nil:
			first = from
		default:
			last.next = from
		}
		last = to
	}
	return first, last
}

// colElement is tableCols for the element el alone. As in QtWebKit a group
// with columns of its own only gives its width to those without one, and a
// zero width counts as auto.
func (c *ctx) colElement(el *dom.Node, ps *Style, pv *varEnv, def Length) (first, last *tCol) {
	if el.Tag != elemCol && el.Tag != elemColgroup {
		return nil, nil
	}
	decl := c.cfg.Cascade.Compute(el)
	if d, _ := decl.Get("display"); d.String() == kwNone {
		return nil, nil
	}
	st, vars := c.styleEnv(decl, ps, pv)
	if (st.W.U == UPx || st.W.U == UPct) && st.W.V > 0 {
		def = st.W
	}
	if first, last = c.tableCols(el, st, vars, def); first == nil {
		first = &tCol{w: def, span: spanAttr(el, "span", maxColspan)}
		last = first
	}
	return first, last
}

// tableGrid organizes a table box's children into rows and cells.
func (c *ctx) tableGrid(b *Box) *grid {
	if b.grid != nil {
		return b.grid
	}
	gb := gridBuilder{c: c, g: &grid{}, table: b}
	for _, k := range b.Kids {
		if k.Kind == KBlock {
			gb.add(k)
		}
	}
	g := gb.g
	for _, r := range gb.head {
		r.head = true
	}
	g.heads = len(gb.head)
	for _, r := range gb.foot {
		r.foot = true
	}
	g.foots = len(gb.foot)
	g.rows = append(append(gb.head, gb.body...), gb.foot...)
	g.assignPositions()
	// border-collapse is approximated by overlapping adjacent cell borders
	if b.St.Collapse {
		g.ovx, g.ovy = g.borderOverlap()
	}
	c.tableColumns(b, g)
	b.grid = g
	return g
}

// gridBuilder sorts the children of a table into row groups.
type gridBuilder struct {
	c                *ctx
	g                *grid
	table            *Box
	head, body, foot []*tRow
	anonRow          *tRow // the row collecting cells outside rows
}

// add adds a block-level child of the table.
func (gb *gridBuilder) add(k *Box) {
	switch k.St.Display {
	case displayTableCaption:
		gb.g.captions = append(gb.g.captions, k)
		gb.anonRow = nil
	case displayTableHeaderGroup, displayTableFooterGroup, displayTableRowGroup:
		gb.addGroup(k)
		gb.anonRow = nil
	case displayTableRow:
		gb.addRow(&gb.body, k)
		gb.anonRow = nil
	default:
		cell := gb.cellBox(gb.table.St, k)
		if gb.anonRow == nil {
			gb.anonRow = &tRow{}
			gb.body = append(gb.body, gb.anonRow)
		}
		gb.anonRow.cells = append(gb.anonRow.cells, &tCell{b: cell})
	}
}

// addGroup adds the rows of a row group: the first header and footer
// groups are the table's head and foot, the others part of its body.
func (gb *gridBuilder) addGroup(k *Box) {
	dst := gb.groupRows(k)
	var anon *Box // the anonymous row collecting children that are not rows
	for _, rb := range k.Kids {
		switch {
		case rb.Kind != KBlock:
		case rb.St.Display == displayTableRow:
			if anon != nil {
				gb.addRow(dst, anon)
				anon = nil
			}
			gb.addRow(dst, rb)
		default:
			if anon == nil {
				anon = gb.c.anon(k.St, displayTableRow)
			}
			anon.Kids = append(anon.Kids, rb)
		}
	}
	if anon != nil {
		gb.addRow(dst, anon)
	}
}

// groupRows returns the rows the row group k adds to: the head or foot for
// the first header or footer group, else the body.
func (gb *gridBuilder) groupRows(k *Box) *[]*tRow {
	switch {
	case k.St.Display == displayTableHeaderGroup && gb.head == nil:
		return &gb.head
	case k.St.Display == displayTableFooterGroup && gb.foot == nil:
		return &gb.foot
	}
	return &gb.body
}

// addRow appends the row rb to dst.
func (gb *gridBuilder) addRow(dst *[]*tRow, rb *Box) {
	r := &tRow{b: rb}
	for _, k := range rb.Kids {
		if k.Kind != KBlock {
			continue
		}
		r.cells = append(r.cells, &tCell{b: gb.cellBox(rb.St, k)})
	}
	*dst = append(*dst, r)
}

// cellBox returns k if it is a table cell, else an anonymous cell around
// it inheriting from ps.
func (gb *gridBuilder) cellBox(ps *Style, k *Box) *Box {
	if k.St.Display == displayTableCell {
		return k
	}
	cell := gb.c.anon(ps, displayTableCell)
	cell.Kids = []*Box{k}
	gb.c.fixup(cell)
	return cell
}

// assignPositions assigns the cells their grid positions and spans.
func (g *grid) assignPositions() {
	// busy[col] is the first row below the cells spanning down through
	// that column
	var busy []int
	for ri, r := range g.rows {
		col := 0
		for _, cell := range r.cells {
			for col < len(busy) && busy[col] > ri {
				col++
			}
			g.placeCell(cell, ri, col)
			for len(busy) < col+cell.cs {
				busy = append(busy, 0)
			}
			for dc := 0; dc < cell.cs; dc++ {
				busy[col+dc] = max(busy[col+dc], ri+cell.rs)
			}
			col += cell.cs
			g.ncols = max(g.ncols, col)
		}
	}
}

// placeCell puts cell at row ri and column col and clamps its spans.
func (g *grid) placeCell(cell *tCell, ri, col int) {
	cell.row, cell.col = ri, col
	cell.cs, cell.rs = span(cell.b, "colspan", maxColspan), span(cell.b, "rowspan", maxRowspan)
	if cell.rs > len(g.rows)-ri {
		cell.rs = len(g.rows) - ri
	}
	// every cell gets a column of its own, but spans may only
	// widen the grid up to maxSpanCols columns
	if col+cell.cs > max(maxSpanCols, col+1) {
		cell.cs = max(maxSpanCols-col, 1)
	}
	cell.b.spans = [2]int{cell.rs, cell.cs}
}

// borderOverlap returns how far adjacent cells overlap horizontally and
// vertically in the collapsing border model.
func (g *grid) borderOverlap() (ovx, ovy float64) {
	var l, r, t, bo float64
	for _, row := range g.rows {
		for _, cell := range row.cells {
			bw := cell.b.St.BorderW
			l, r = max(l, bw[left]), max(r, bw[right])
			t, bo = max(t, bw[top]), max(bo, bw[bottom])
		}
	}
	return min(l, r), min(t, bo)
}

func (g *grid) spacing(st *Style) (h, v float64) {
	if st.Collapse {
		return -g.ovx, -g.ovy
	}
	return st.Spacing[0], st.Spacing[1]
}

// tableColumns computes per-column min/max content widths.
func (c *ctx) tableColumns(b *Box, g *grid) {
	n := g.ncols
	g.minW, g.maxW, g.pct, g.fixed = make([]float64, n), make([]float64, n), make([]float64, n), make([]bool, n)
	g.fixedW = make([]float64, n)
	hs, _ := g.spacing(b.St)
	cols := g.seedColumns(b.cols)
	for pass := range 2 {
		for _, r := range g.rows {
			for _, cell := range r.cells {
				if (cell.cs == 1) != (pass == 0) {
					continue
				}
				c.addCellWidths(g, cell, hs, cols)
			}
		}
	}
	for i := range g.maxW {
		g.maxW[i] = max(g.maxW[i], g.minW[i])
	}
}

// seedColumns gives the columns of g the widths col and its successors set,
// and returns those widths, at most one per column.
func (g *grid) seedColumns(col *tCol) []Length {
	var ws []Length
	for ; col != nil; col = col.next {
		for range min(col.span, g.ncols-len(ws)) {
			i := len(ws)
			ws = append(ws, col.w)
			switch col.w.U {
			case UPx:
				// overlapping borders are part of both columns they are between
				w := col.w.px(0) + g.ovx
				g.fixed[i], g.fixedW[i], g.maxW[i] = true, w, w
			case UPct:
				g.pct[i] = col.w.V
			default: // auto
			}
		}
	}
	return ws
}

// colsWidth returns the sum of the column widths ws that apply to cell, 0
// unless they are all in pixels.
func colsWidth(ws []Length, cell *tCell) float64 {
	sum := 0.0
	for i := cell.col; i < min(cell.col+cell.cs, len(ws)); i++ {
		if ws[i].U != UPx {
			return 0
		}
		sum += ws[i].px(0)
	}
	return sum
}

// addCellWidths widens the columns of a cell to its min/max content widths.
// The <col> widths cols replace the max-content width of a cell that has no
// width of its own; unlike a cell's they are widths of its border box.
func (c *ctx) addCellWidths(g *grid, cell *tCell, hs float64, cols []Length) {
	mn, mx, pct := c.cellMinMax(cell)
	if u := cell.b.St.W.U; u != UPx && u != UPct {
		if w := colsWidth(cols, cell); w > 0 {
			mx = max(mn, w+g.ovx)
		}
	}
	// QtWebKit keeps a cell's intrinsic widths in whole pixels, rounded up.
	mn, mx = pixelCeil(mn), pixelCeil(mx)
	if cell.cs == 1 {
		g.minW[cell.col] = max(g.minW[cell.col], mn)
		g.maxW[cell.col] = max(g.maxW[cell.col], mx)
		g.pct[cell.col] = max(g.pct[cell.col], pct)
		if cell.b.St.W.U == UPx {
			g.fixed[cell.col] = true
			g.fixedW[cell.col] = max(g.fixedW[cell.col], mx)
		}
		return
	}
	gap := hs * float64(cell.cs-1)
	g.spanMin(cell, mn-gap)
	growSpan(g.maxW, cell, gap, mx)
}

// spanMin widens the columns a spanning cell covers until their min-content
// widths add up to need, as QtWebKit's AutoTableLayout does: fixed columns
// beside auto ones take their fixed width first, then the others take
// shares of what the cell still needs in proportion to their max-content
// widths, each at most what the cell lacks.
func (g *grid) spanMin(cell *tCell, need float64) {
	end := cell.col + cell.cs
	sp := g.spanSums(cell.col, end, need)
	if need <= sp.remMin {
		return
	}
	for i := cell.col; sp.remMax >= 0 && i < end; i++ {
		if !sp.fixedFirst(g, i) {
			continue
		}
		w := max(g.minW[i], g.fixedW[i])
		sp.fixedW -= g.fixedW[i]
		sp.take(g, i, w)
	}
	for i := cell.col; sp.remMax >= 0 && i < end && sp.remMin < sp.need; i++ {
		if sp.fixedFirst(g, i) {
			continue
		}
		share := sp.need
		if sp.remMax > 0 {
			share = sp.need * g.maxW[i] / sp.remMax
		}
		sp.take(g, i, min(max(g.minW[i], share), g.minW[i]+sp.need-sp.remMin))
	}
}

// spanShare is what spanMin still has to share out over the columns of a
// spanning cell: the width the cell needs, the fixed widths of its fixed
// columns and the min- and max-content widths of the columns not yet
// widened.
type spanShare struct {
	need, fixedW, remMin, remMax float64
	haveAuto                     bool // whether an auto column is spanned
}

// spanSums sums the widths of columns from to end for a cell that needs
// need.
func (g *grid) spanSums(from, end int, need float64) spanShare {
	sp := spanShare{need: need}
	for i := from; i < end; i++ {
		sp.remMin += g.minW[i]
		sp.remMax += g.maxW[i]
		switch {
		case g.pct[i] > 0:
		case g.fixed[i]:
			sp.fixedW += g.fixedW[i]
		default:
			sp.haveAuto = true
		}
	}
	return sp
}

// fixedFirst reports whether column i takes its fixed width before the
// other columns share what the cell still needs.
func (sp *spanShare) fixedFirst(g *grid, i int) bool {
	return g.pct[i] == 0 && g.fixed[i] && sp.haveAuto && sp.fixedW <= sp.need
}

// take sets column i's min-content width to w, out of what the cell needs.
func (sp *spanShare) take(g *grid, i int, w float64) {
	sp.remMin -= g.minW[i]
	sp.remMax -= g.maxW[i]
	sp.need -= w
	g.minW[i] = w
}

// cellMinMax returns the min/max content widths of a cell's border box and
// its percentage width.
func (c *ctx) cellMinMax(cell *tCell) (mn, mx, pct float64) {
	st := cell.b.St
	mn, mx = c.minMax(cell.b)
	e := c.hExtra(cell.b, 0)
	switch st.W.U {
	case UPx:
		w := st.W.V
		if st.BorderBox {
			w -= e
		}
		mx = max(mn, w)
	case UPct:
		pct = st.W.V
	default: // auto or a math width: content-sized
	}
	return mn + e, mx + e, pct
}

// growSpan widens the columns ws spanned by cell, in proportion to their
// widths, until with the gaps between them they reach need.
func growSpan(ws []float64, cell *tCell, gap, need float64) {
	sum := 0.0
	for i := cell.col; i < cell.col+cell.cs; i++ {
		sum += ws[i]
	}
	if d := need - gap - sum; d > 0 {
		for i := cell.col; i < cell.col+cell.cs; i++ {
			if sum > 0 {
				ws[i] += d * ws[i] / sum
			} else {
				ws[i] += d / float64(cell.cs)
			}
		}
	}
}

func (g *grid) gaps(st *Style) float64 {
	hs, _ := g.spacing(st)
	if st.Collapse {
		return hs * float64(max(g.ncols-1, 0))
	}
	return hs * float64(g.ncols+1)
}

func (c *ctx) tableMinMax(b *Box) (minW, maxW float64) {
	g := c.tableGrid(b)
	mn, mx := g.gaps(b.St), g.gaps(b.St)
	for i := range g.minW {
		mn += g.minW[i]
		mx += g.maxW[i]
	}
	for _, caption := range g.captions {
		cn, _ := c.outerMinMax(caption)
		mn = max(mn, cn)
	}
	return max(mn, 0), max(mx, mn)
}

// columnWidths distributes the table's content width over its columns as
// QtWebKit's AutoTableLayout does. Every column starts at its min-content
// width; percentage columns then take their percentage of the width
// between the cell spacings (the last ones giving up any excess over
// 100%), fixed columns their width, and auto columns shares of all that
// is left in proportion to their max-content widths. Without auto
// columns, what is left is spread over the fixed columns, then the
// percentage ones, then all. A table narrower than that takes the excess
// back from auto, then fixed, then percentage columns, from the last one,
// in proportion to how far each is above its min-content width.
func (g *grid) columnWidths(st *Style, w float64) []float64 {
	out := make([]float64, g.ncols)
	tw := w - g.gaps(st)
	t, avail := g.startWidths(out, tw)
	if avail > 0 && t.pct > 0 {
		avail = g.allocPercent(out, tw, t.pct, avail)
	}
	avail = g.growFixed(out, avail)
	avail = g.spreadAuto(out, avail, t)
	avail = g.spreadFixed(out, avail, t)
	avail = g.spreadPercent(out, avail, t)
	avail = spreadEvenly(out, avail)
	for _, k := range [...]colKind{colAuto, colFixed, colPct} {
		if avail < -eps {
			avail = g.reduce(out, k, avail)
		}
	}
	return out
}

// colTotals sums what columnWidths shares out over each kind of column.
type colTotals struct {
	pct, auto, fixed  float64 // percentages; max-content widths
	allocAuto         float64 // min-content widths of the auto columns
	numAuto, numFixed int
}

// startWidths sets every column of out to its min-content width and
// returns the totals by kind and what is left of the width tw.
func (g *grid) startWidths(out []float64, tw float64) (t colTotals, avail float64) {
	avail = tw
	for i := range out {
		out[i] = g.minW[i]
		avail -= out[i]
		switch g.kind(i) {
		case colPct:
			t.pct += g.pct[i]
		case colFixed:
			t.numFixed++
			t.fixed += g.maxW[i]
		default:
			t.numAuto++
			t.auto += g.maxW[i]
			t.allocAuto += out[i]
		}
	}
	return t, avail
}

// growFixed widens the fixed columns to their width, if any of avail is
// left, and returns what is left.
func (g *grid) growFixed(out []float64, avail float64) float64 {
	if avail <= 0 {
		return avail
	}
	for i := range out {
		if g.kind(i) == colFixed && g.fixedW[i] > out[i] {
			avail += out[i] - g.fixedW[i]
			out[i] = g.fixedW[i]
		}
	}
	return avail
}

// spreadAuto gives the auto columns shares of what is left of avail and
// their min-content widths, in proportion to their max-content widths, and
// returns what is left.
func (g *grid) spreadAuto(out []float64, avail float64, t colTotals) float64 {
	if avail <= 0 || t.numAuto == 0 {
		return avail
	}
	avail += t.allocAuto
	total := t.auto
	for i := range out {
		if g.kind(i) == colAuto && total > 0 {
			cw := max(out[i], pixelTrunc(avail*g.maxW[i]/total))
			avail -= cw
			total -= g.maxW[i]
			out[i] = cw
		}
	}
	return avail
}

// spreadFixed adds shares of what is left of avail to the fixed columns,
// in proportion to their max-content widths, and returns what is left.
func (g *grid) spreadFixed(out []float64, avail float64, t colTotals) float64 {
	if avail <= 0 || t.numFixed == 0 {
		return avail
	}
	total := t.fixed
	for i := range out {
		if g.kind(i) == colFixed && total > 0 {
			cw := pixelTrunc(avail * g.maxW[i] / total)
			avail -= cw
			total -= g.maxW[i]
			out[i] += cw
		}
	}
	return avail
}

// spreadPercent adds shares of what is left of avail to the percentage
// columns, when they add up to less than 100%, in proportion to their
// percentages, and returns what is left.
func (g *grid) spreadPercent(out []float64, avail float64, t colTotals) float64 {
	if avail <= 0 || t.pct <= 0 || t.pct >= 100 {
		return avail
	}
	total := t.pct
	for i := 0; i < len(out) && avail > 0 && total > 0; i++ {
		if g.kind(i) == colPct {
			cw := pixelTrunc(avail * g.pct[i] / total)
			avail -= cw
			total -= g.pct[i]
			out[i] += cw
		}
	}
	return avail
}

// spreadEvenly adds equal shares of what is left of avail to every
// column, from the last, and returns what rounding leaves.
func spreadEvenly(out []float64, avail float64) float64 {
	if avail <= 0 {
		return avail
	}
	for i, left := len(out)-1, len(out); i >= 0; i, left = i-1, left-1 {
		cw := pixelTrunc(avail / float64(left))
		avail -= cw
		out[i] += cw
	}
	return avail
}

// colKind is how a column's width is specified.
type colKind uint8

const (
	colAuto colKind = iota
	colFixed
	colPct
)

func (g *grid) kind(i int) colKind {
	switch {
	case g.pct[i] > 0:
		return colPct
	case g.fixed[i]:
		return colFixed
	}
	return colAuto
}

// allocPercent widens the percentage columns to their percentage of the
// width tw, at least their min-content width, and returns what remains of
// avail (negative when they take more). Percentages over 100% give their
// excess back from the last columns.
func (g *grid) allocPercent(out []float64, tw, totalPct, avail float64) float64 {
	for i := range out {
		if g.kind(i) == colPct {
			cw := max(g.minW[i], pixelTrunc(g.pct[i]*tw/100))
			avail += out[i] - cw
			out[i] = cw
		}
	}
	if totalPct <= 100 {
		return avail
	}
	excess := pixelTrunc(tw * (totalPct - 100) / 100)
	for i := len(out) - 1; i >= 0; i-- {
		if g.kind(i) != colPct {
			continue
		}
		cw := out[i]
		cut := min(cw, excess)
		excess -= cut
		nw := max(g.minW[i], cw-cut)
		avail += cw - nw
		out[i] = nw
	}
	return avail
}

// reduce takes the overflow -avail back from the columns of kind k, from
// the last one, in proportion to their widths above min-content, and
// returns what is still over.
func (g *grid) reduce(out []float64, k colKind, avail float64) float64 {
	beyond := 0.0
	for i := range out {
		if g.kind(i) == k {
			beyond += out[i] - g.minW[i]
		}
	}
	for i := len(out) - 1; i >= 0 && beyond > 0; i-- {
		if g.kind(i) != k {
			continue
		}
		d := out[i] - g.minW[i]
		cut := pixelTrunc(avail * d / beyond)
		out[i] += cut
		avail -= cut
		beyond -= d
		if avail >= -eps {
			break
		}
	}
	return avail
}

// layoutTable lays out the table's rows inside its content box and returns
// the content height.
func (c *ctx) layoutTable(b *Box, x, y, w float64) float64 {
	g := c.tableGrid(b)
	st := b.St
	cur := y
	for _, caption := range g.captions {
		cur += c.layoutBlock(caption, x, cur+caption.St.Margin[top].px(w), w, -1) + caption.St.Margin[top].px(w) + caption.St.Margin[bottom].px(w)
	}
	if g.ncols == 0 {
		return cur - y
	}
	t := tableLayout{c: c, g: g, st: st, footH: -1}
	t.hs, t.vs = g.spacing(st)
	t.columnEdges(x, w)
	if !st.Collapse {
		cur += t.vs
	}
	t.endsAt = rowEnds(g)
	t.top = y
	if b.Node != nil {
		if offs := c.screen[b.Node]; len(offs) == len(g.rows) {
			t.screen = offs
		}
	}
	offs, cur := t.rows(b.Node, cur)
	if c.rowsOut != nil && b.Node != nil {
		c.rowsOut[b.Node] = offs
	}
	if st.Collapse {
		cur -= t.vs
	}
	return cur - y
}

// tableLayout is the state of layoutTable.
type tableLayout struct {
	c      *ctx
	g      *grid
	st     *Style
	hs, vs float64   // horizontal and vertical spacing
	footH  float64   // the footer rows' height and spacing; -1 until measured
	onPage bool      // a row of the table is on the current page
	nboxes []int     // boxes in each row's cells; nil until a row repeats
	xs     []float64 // column edges
	// endsAt[ri] lists, in row then cell order, the cells whose last row
	// is ri.
	endsAt [][]*tCell
	// top is the top of the table's content box; screen, if set, holds
	// each row's offset from there in the screen layout (see screenRows).
	top    float64
	screen []float64
}

// columnEdges sets the column edges for a table content box at x of
// width w.
func (t *tableLayout) columnEdges(x, w float64) {
	cols := t.g.columnWidths(t.st, w)
	t.xs = make([]float64, t.g.ncols+1)
	t.xs[0] = x
	if !t.st.Collapse {
		t.xs[0] += t.hs
	}
	for i, cw := range cols {
		t.xs[i+1] = t.xs[i] + cw + t.hs
	}
}

// rowEnds lists, for each row, the cells whose last row it is.
func rowEnds(g *grid) [][]*tCell {
	endsAt := make([][]*tCell, len(g.rows))
	for _, r := range g.rows {
		for _, cell := range r.cells {
			e := cell.row + cell.rs - 1
			endsAt[e] = append(endsAt[e], cell)
		}
	}
	return endsAt
}

// row lays out row ri at cur, moving it to the next page if it straddles
// one, and returns where the next row starts.
func (t *tableLayout) row(ri int, r *tRow, cur float64) float64 {
	c := t.c
	if t.breaksBefore(ri, r, cur) {
		cur = c.nextPage(cur)
	}
	s := c.snap()
	outer := c.rowStruts
	c.rowStruts = 0
	h := t.placeRow(ri, cur)
	inner, gap := c.rowStruts, 0.0
	sc, h, moved := t.crosses(ri, r, s, cur, h)
	if moved {
		c.restore(s)
		top := cur
		t.paintFoot(r, cur)
		cur = t.newPage(r, cur)
		s = c.snap()
		h = t.placeRow(ri, cur)
		// QtWebKit keeps, below the row, the height that rows of tables
		// inside it moving to a page added where it first laid it out. A
		// first row's strut moves its whole table, laid out again, instead.
		gap = inner
		if ri > 0 {
			inner += cur - top
		}
		if !sc.ok {
			sc = t.screenHeights(ri, s, cur, h)
		}
		if sc.ok {
			h, gap = max(h, sc.h), 0
			sc.apply(t.g.rows[ri].cells)
		}
	}
	c.rowStruts = outer + inner
	t.finishRow(ri, cur, h)
	t.onPage = true
	t.overlayHeads(r, cur, h)
	end, moved := t.rowEnd(ri, r, cur, h+gap)
	cur = end + t.vs
	if !moved && t.breaksAfter(ri, r) {
		cur = c.nextPage(cur - eps*2)
	}
	return cur
}

// crosses reports whether row r (index ri), laid out at cur after the
// snapshot s with height h, must move to the next page, and returns its
// screen-layout heights and its height, which they may raise.
func (t *tableLayout) crosses(ri int, r *tRow, s snapshot, cur, h float64) (screenRow, float64, bool) {
	if t.c.straddles(cur, h+t.roomBelow(r, h)) {
		return screenRow{}, h, true
	}
	// The row's height where the screen layout left it may make it cross
	// a page here.
	sc := t.screenHeights(ri, s, cur, h)
	if sc.ok {
		h = max(h, sc.h)
	}
	return sc, h, t.c.straddles(cur, h+t.roomBelow(r, h))
}

// roomBelow returns the room row r, h high, needs below it on its page:
// the footer's, unless the two cannot share a page, when moving the row
// would not make room and it moves only if it straddles on its own.
func (t *tableLayout) roomBelow(r *tRow, h float64) float64 {
	room := t.footRoom(r)
	if h+room > t.c.cfg.PageHeight+eps {
		return 0
	}
	return room
}

// rowEnd returns where the space of row ri (r), at cur and h high, ends,
// and whether it moved to the next page.
func (t *tableLayout) rowEnd(ri int, r *tRow, cur, h float64) (float64, bool) {
	c := t.c
	if !c.paginating() || c.atPageTop(cur) || !c.atPageTop(cur+h) {
		return cur + h, false
	}
	// QtWebKit takes a row ending on a page boundary for one crossing it:
	// it moves the row's space, not its content, to the next page, which
	// satisfies a break after the row. A header row's space there holds a
	// copy of the header rows so far, painted over what follows it.
	if r.head {
		top := c.nextPage(cur)
		t.repeatRows(0, ri+1, top)
		return top + h, true
	}
	return t.newPage(r, cur) + h, true
}

// screenRow is the layout of a row at its offset in the screen layout.
type screenRow struct {
	ok    bool
	h     float64   // the row's height there
	cells []float64 // the heights of its cells there
}

// cellHeights returns the heights of cells as last laid out.
func cellHeights(cells []*tCell) []float64 {
	hs := make([]float64, len(cells))
	for i, cell := range cells {
		hs[i] = cell.h
	}
	return hs
}

// apply raises the heights of a row's cells, which align their content,
// to those they had at the row's screen offset.
func (sc screenRow) apply(cells []*tCell) {
	for i, h := range sc.cells {
		cells[i].h = max(cells[i].h, h)
	}
}

// screenHeights returns the height row ri, laid out at cur with height h
// after the snapshot s, takes in QtWebKit: its height laid out at its
// offset in the screen layout, where its content may break across a page.
// It then lays the row out at cur again, its cells keeping the heights
// they had there. The result is not ok without a screen offset.
func (t *tableLayout) screenHeights(ri int, s snapshot, cur, h float64) screenRow {
	c := t.c
	r := t.g.rows[ri]
	if !t.sizesByScreen() {
		return screenRow{}
	}
	cells := r.cells
	key := screenKey{r, cur, h, c.screenShift}
	if sc, ok := c.screenMemo[key]; ok && c.screenReplay > 0 {
		sc.apply(cells)
		return sc
	}
	at := t.top + t.screen[ri] + c.screenShift
	// Unlike pagination, this counts a row taller than a page: QtWebKit sizes
	// it by its content laid out there too.
	if math.Abs(at-cur) < eps || !c.crossesBoundary(at, h) {
		return screenRow{ok: true, h: h, cells: cellHeights(cells)}
	}
	sc := t.relayScreen(ri, s, at, cur)
	if c.screenMemo == nil {
		c.screenMemo = map[screenKey]screenRow{}
	}
	c.screenMemo[key] = sc
	return sc
}

// relayScreen lays row ri out after the snapshot s at its screen offset at,
// then again at cur with the cells' heights from there.
func (t *tableLayout) relayScreen(ri int, s snapshot, at, cur float64) screenRow {
	c := t.c
	cells := t.g.rows[ri].cells
	// The two layouts again count against the budget like the original's.
	c.boxes += 2 * t.rowBoxes(ri)
	struts := c.rowStruts
	c.restore(s)
	c.screenAt++
	sc := screenRow{ok: true, h: t.placeRow(ri, at), cells: cellHeights(cells)}
	c.screenAt--
	c.restore(s)
	c.screenReplay++
	t.placeRow(ri, cur)
	c.screenReplay--
	sc.apply(cells)
	c.rowStruts = struts
	return sc
}

// sizesByScreen reports whether the table's rows are sized at their screen
// offsets.
func (t *tableLayout) sizesByScreen() bool {
	// Tables nested in a row laid out at its screen offset keep their plain
	// heights: sizing them too would multiply the work by each level.
	return t.screen != nil && t.c.paginating() && t.c.screenAt == 0
}

// screenKey identifies a row laid out at a position with a height.
type screenKey struct {
	r             *tRow
	cur, h, shift float64
}

// breaksBefore reports whether row ri, at cur, is forced onto a new page.
func (t *tableLayout) breaksBefore(ri int, r *tRow, cur float64) bool {
	c := t.c
	return r.b != nil && r.b.St.BreakBefore && c.paginating() && !c.atPageTop(cur) && ri > 0
}

// breaksAfter reports whether a page break is forced after row ri.
func (t *tableLayout) breaksAfter(ri int, r *tRow) bool {
	return r.b != nil && r.b.St.BreakAfter && t.c.paginating() && ri < len(t.g.rows)-1
}

// newPage moves to the top of the next page and, unless r is a header
// row, repeats the header rows there; it returns where r now starts.
func (t *tableLayout) newPage(r *tRow, cur float64) float64 {
	c, g := t.c, t.g
	cur = c.nextPage(cur)
	t.onPage = false
	if r.head || g.heads <= 0 || g.heads >= len(g.rows) {
		return cur
	}
	t.onPage = true
	return t.repeatRows(0, g.heads, cur)
}

// repeatRows lays out rows [from, to) again at y, as a copy repeated on
// another page, and returns where the copy ends. The copy is an artifact
// without the named destinations and outline entries of the original, and
// its boxes count against the layout budget like the original's.
func (t *tableLayout) repeatRows(from, to int, y float64) float64 {
	c := t.c
	start := len(c.items)
	c.copying++
	for ri := from; ri < to; ri++ {
		c.boxes += t.rowBoxes(ri)
		hh := t.placeRow(ri, y)
		t.finishRow(ri, y, hh)
		y += hh + t.vs
	}
	c.copying--
	for i := start; i < len(c.items); i++ {
		if k := c.items[i].Kind; k == IAnchor || k == IHeading {
			c.items[i] = Item{Kind: INone}
		}
	}
	c.markArtifacts(start)
	return y
}

// rowBoxes returns the number of boxes in the cells starting in row ri.
func (t *tableLayout) rowBoxes(ri int) int {
	if t.nboxes == nil {
		t.nboxes = make([]int, len(t.g.rows))
		for i, r := range t.g.rows {
			for _, cell := range r.cells {
				t.nboxes[i] += countBoxes(cell.b)
			}
		}
	}
	return t.nboxes[ri]
}

// countBoxes returns the number of boxes in the tree rooted at b.
func countBoxes(b *Box) int {
	n := 1
	for _, k := range b.Kids {
		n += countBoxes(k)
	}
	return n
}

// footRoom returns the height that the footer rows need below the header
// or body row r: QtWebKit moves a row to the next page unless the footer,
// which it repeats at the bottom of each page, fits under it.
func (t *tableLayout) footRoom(r *tRow) float64 {
	g := t.g
	if r.foot || g.foots <= 0 || g.foots >= len(g.rows)-g.heads {
		return 0
	}
	if t.footH < 0 {
		c, s := t.c, t.c.snap()
		c.noBreak++
		t.footH = 0
		for fi := len(g.rows) - g.foots; fi < len(g.rows); fi++ {
			t.footH += t.placeRow(fi, 0) + t.vs
		}
		c.noBreak--
		c.restore(s)
	}
	return t.footH
}

// paintFoot paints the footer rows at y, below the last row that row r
// leaves on the page when it moves to the next one. As in QtWebKit, a page
// with no row of the table gets no footer, nor does one it would not fit on.
func (t *tableLayout) paintFoot(r *tRow, y float64) {
	g := t.g
	room := t.footRoom(r)
	if room == 0 || !t.onPage || t.c.straddles(y, room) || room > t.c.cfg.PageHeight+eps {
		return
	}
	t.repeatRows(len(g.rows)-g.foots, len(g.rows), y)
}

// overlayHeads paints the header rows at the top of each page that row r,
// laid out at y with height h, continues onto. QtWebKit paints them there
// over the row's content, without making room for them.
func (t *tableLayout) overlayHeads(r *tRow, y, h float64) {
	c, g := t.c, t.g
	if !c.paginating() || r.head || g.heads <= 0 || g.heads >= len(g.rows) {
		return
	}
	top := c.nextPage(y)
	if pages := (y + h - top) / c.cfg.PageHeight; c.cfg.MaxPages > 0 && pages > float64(c.cfg.MaxPages) {
		return // the document is over the page limit and will be refused
	}
	for ; top < y+h-eps; top += c.cfg.PageHeight {
		t.repeatRows(0, g.heads, top)
		if c.tick() {
			return
		}
	}
}

// placeRow lays out the cells starting in row ri at y and returns the row
// height.
func (t *tableLayout) placeRow(ri int, y float64) float64 {
	c, r := t.c, t.g.rows[ri]
	rowBg := -1
	if r.b != nil && r.b.St.decorated() {
		rowBg = len(c.items)
		c.items = append(c.items, Item{})
	}
	h := 0.0
	if r.b != nil && r.b.St.H.U == UPx {
		h = r.b.St.H.V
	}
	// QtWebKit lays the cells out where the screen layout left them, so the
	// rows of tables nested in them start from there too.
	shift := c.screenShift
	if t.sizesByScreen() {
		c.screenShift += t.top + t.screen[ri] - y
	}
	for _, cell := range r.cells {
		h = t.placeCell(cell, y, h)
	}
	c.screenShift = shift
	// cells spanning down from earlier rows end here
	for _, cell := range t.endsAt[ri] {
		if cell.row < ri {
			h = max(h, cell.h-(y-cell.y))
		}
	}
	if rowBg >= 0 {
		t.rowBackground(r, rowBg, y, h)
	}
	return h
}

// placeCell lays out cell at y and returns the row height h raised to fit
// it if it spans only this row.
func (t *tableLayout) placeCell(cell *tCell, y, h float64) float64 {
	c, xs, hs := t.c, t.xs, t.hs
	cw := xs[cell.col+cell.cs] - xs[cell.col] - hs
	cell.y = y
	cell.start = len(c.items)
	cx := xs[cell.col]
	if t.st.RTL { // columns run right to left
		cx = xs[0] + (xs[t.g.ncols] - hs) - (xs[cell.col+cell.cs] - hs)
	}
	leave := c.enterCell(cell.b.Node, y, cw)
	outer := c.wholeLines
	c.wholeLines = nil
	if r := t.g.rows[cell.row].b; r != nil && r.St.AvoidInside {
		c.wholeLines = cell.b
	}
	cell.h = c.layoutBlock(cell.b, cx, y, cw, max(cw-c.hExtra(cell.b, cw), 0))
	c.wholeLines = outer
	leave()
	cell.bg = cell.b.bgIdx
	cell.end = len(c.items)
	if cell.rs != 1 {
		return h
	}
	h = max(h, cell.h)
	if cs := cell.b.St; cs.H.U == UPx {
		ch := cs.H.V
		// QtWebKit takes a cell's height as its border box in quirks mode.
		if !cs.BorderBox && c.strict {
			ch += c.vExtra(cell.b, cw)
		}
		h = max(h, ch)
	}
	return h
}

// rowBackground fills in the background item of row r, of height h at y.
func (t *tableLayout) rowBackground(r *tRow, rowBg int, y, h float64) {
	c, xs, hs := t.c, t.xs, t.hs
	it := c.boxItem(r.b.St, xs[0], y, xs[t.g.ncols]-hs-xs[0], h)
	if it.Deco != nil && !t.st.Collapse {
		it.Deco.BW = [4]float64{} // row borders only exist in the collapsing model
	}
	c.items[rowBg] = it
}

// finishRow stretches the cells ending in row ri, at y with height h, to
// the bottom of the row and aligns their content vertically.
func (t *tableLayout) finishRow(ri int, y, h float64) {
	c := t.c
	for _, cell := range t.endsAt[ri] {
		full := y + h - cell.y
		if cell.bg >= 0 && cell.bg < len(c.items) {
			c.items[cell.bg].H = full
		}
		if d := full - cell.h; d > 0 && !c.straddles(cell.y, full) {
			switch cell.b.St.VAlign {
			case valignMiddle:
				// QtWebKit halves the space with integer division.
				c.shift(cell.bg+1, cell.end, 0, pixelTrunc(d/2))
			case valignBottom:
				c.shift(cell.bg+1, cell.end, 0, d)
			default: // the rest align cells at the top
			}
		}
	}
}
