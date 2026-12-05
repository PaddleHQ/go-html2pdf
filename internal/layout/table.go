package layout

import "strconv"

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
}

type grid struct {
	rows     []*tRow
	ncols    int
	captions []*Box
	heads    int // number of leading header rows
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
	v := ""
	if b.Node != nil {
		v = b.Node.Attr(attr)
	}
	if v == "" { // the common case; Atoi would allocate an error
		return 1
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 1
	}
	return min(n, limit)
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
	for pass := range 2 {
		for _, r := range g.rows {
			for _, cell := range r.cells {
				if (cell.cs == 1) != (pass == 0) {
					continue
				}
				c.addCellWidths(g, cell, hs)
			}
		}
	}
	for i := range g.maxW {
		g.maxW[i] = max(g.maxW[i], g.minW[i])
	}
}

// addCellWidths widens the columns of a cell to its min/max content widths.
func (c *ctx) addCellWidths(g *grid, cell *tCell, hs float64) {
	mn, mx, pct := c.cellMinMax(cell)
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
	spanMin, spanMax, fixedW := 0.0, 0.0, 0.0
	haveAuto := false
	for i := cell.col; i < end; i++ {
		spanMin += g.minW[i]
		spanMax += g.maxW[i]
		switch {
		case g.pct[i] > 0:
		case g.fixed[i]:
			fixedW += g.fixedW[i]
		default:
			haveAuto = true
		}
	}
	if need <= spanMin {
		return
	}
	fixedFirst := func(i int) bool { return g.pct[i] == 0 && g.fixed[i] && haveAuto && fixedW <= need }
	remMax, remMin := spanMax, spanMin
	for i := cell.col; remMax >= 0 && i < end; i++ {
		if fixedFirst(i) {
			w := max(g.minW[i], g.fixedW[i])
			fixedW -= g.fixedW[i]
			remMin -= g.minW[i]
			remMax -= g.maxW[i]
			need -= w
			g.minW[i] = w
		}
	}
	for i := cell.col; remMax >= 0 && i < end && remMin < need; i++ {
		if fixedFirst(i) {
			continue
		}
		share := need
		if remMax > 0 {
			share = need * g.maxW[i] / remMax
		}
		w := min(max(g.minW[i], share), g.minW[i]+need-remMin)
		remMax -= g.maxW[i]
		remMin -= g.minW[i]
		need -= w
		g.minW[i] = w
	}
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
	n := g.ncols
	out := make([]float64, n)
	tw := w - g.gaps(st)
	avail := tw
	totalPct, totalAuto, totalFixed, allocAuto := 0.0, 0.0, 0.0, 0.0
	numAuto, numFixed := 0, 0
	for i := range n {
		out[i] = g.minW[i]
		avail -= out[i]
		switch g.kind(i) {
		case colPct:
			totalPct += g.pct[i]
		case colFixed:
			numFixed++
			totalFixed += g.maxW[i]
		default:
			numAuto++
			totalAuto += g.maxW[i]
			allocAuto += out[i]
		}
	}
	if avail > 0 && totalPct > 0 {
		avail = g.allocPercent(out, tw, totalPct, avail)
	}
	if avail > 0 {
		for i := range n {
			if g.kind(i) == colFixed && g.fixedW[i] > out[i] {
				avail += out[i] - g.fixedW[i]
				out[i] = g.fixedW[i]
			}
		}
	}
	if avail > 0 && numAuto > 0 {
		avail += allocAuto
		for i := range n {
			if g.kind(i) == colAuto && totalAuto > 0 {
				cw := max(out[i], avail*g.maxW[i]/totalAuto)
				avail -= cw
				totalAuto -= g.maxW[i]
				out[i] = cw
			}
		}
	}
	if avail > 0 && numFixed > 0 {
		for i := range n {
			if g.kind(i) == colFixed && totalFixed > 0 {
				cw := avail * g.maxW[i] / totalFixed
				avail -= cw
				totalFixed -= g.maxW[i]
				out[i] += cw
			}
		}
	}
	if avail > 0 && totalPct > 0 && totalPct < 100 {
		for i := 0; i < n && avail > 0 && totalPct > 0; i++ {
			if g.kind(i) == colPct {
				cw := avail * g.pct[i] / totalPct
				avail -= cw
				totalPct -= g.pct[i]
				out[i] += cw
			}
		}
	}
	if avail > 0 {
		for i, left := n-1, n; i >= 0; i, left = i-1, left-1 {
			cw := avail / float64(left)
			avail -= cw
			out[i] += cw
		}
	}
	for _, k := range [...]colKind{colAuto, colFixed, colPct} {
		if avail < -eps {
			avail = g.reduce(out, k, avail)
		}
	}
	return out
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
			cw := max(g.minW[i], g.pct[i]*tw/100)
			avail += out[i] - cw
			out[i] = cw
		}
	}
	if totalPct <= 100 {
		return avail
	}
	excess := tw * (totalPct - 100) / 100
	for i := len(out) - 1; i >= 0; i-- {
		if g.kind(i) == colPct {
			cw := out[i]
			cut := min(cw, excess)
			excess -= cut
			nw := max(g.minW[i], cw-cut)
			avail += cw - nw
			out[i] = nw
		}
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
		cut := avail * d / beyond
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
	t := tableLayout{c: c, g: g, st: st}
	t.hs, t.vs = g.spacing(st)
	t.columnEdges(x, w)
	if !st.Collapse {
		cur += t.vs
	}
	t.endsAt = rowEnds(g)
	for ri, r := range g.rows {
		cur = t.row(ri, r, cur)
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
	xs     []float64 // column edges
	// endsAt[ri] lists, in row then cell order, the cells whose last row
	// is ri.
	endsAt [][]*tCell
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
	if c.straddles(cur, h) {
		c.restore(s)
		top := cur
		cur = t.newPage(r, cur)
		h = t.placeRow(ri, cur)
		// QtWebKit keeps, below the row, the height that rows of tables
		// inside it moving to a page added where it first laid it out. A
		// first row's strut moves its whole table, laid out again, instead.
		gap = inner
		if ri > 0 {
			inner += cur - top
		}
	}
	c.rowStruts = outer + inner
	t.finishRow(ri, cur, h)
	cur += h + gap + t.vs
	if t.breaksAfter(ri, r) {
		cur = c.nextPage(cur - eps*2)
	}
	return cur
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
	if r.head || g.heads <= 0 || g.heads >= len(g.rows) {
		return cur
	}
	for hi := 0; hi < g.heads; hi++ {
		hh := t.placeRow(hi, cur)
		t.finishRow(hi, cur, hh)
		cur += hh + t.vs
	}
	return cur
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
	for _, cell := range r.cells {
		h = t.placeCell(cell, y, h)
	}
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
	cell.h = c.layoutBlock(cell.b, cx, y, cw, max(cw-c.hExtra(cell.b, cw), 0))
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
				c.shift(cell.bg+1, cell.end, 0, d/2)
			case valignBottom:
				c.shift(cell.bg+1, cell.end, 0, d)
			default: // the rest align cells at the top
			}
		}
	}
}
