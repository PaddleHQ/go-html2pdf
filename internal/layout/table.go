package layout

import "strconv"

type tCell struct {
	b        *Box
	row, col int
	rs, cs   int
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
