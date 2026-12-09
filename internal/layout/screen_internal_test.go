package layout

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
)

// rowsTable returns a 100%-wide table: a 10px spacer row, a row whose words
// wrap one per line in the screen layout, then ten 20px rows R1..R10.
func rowsTable(tr, caption string) string {
	var b strings.Builder
	b.WriteString(reset + `<style>table{border-spacing:0} td{padding:0}</style><table width="100%">`)
	b.WriteString(caption)
	b.WriteString(`<tr><td style="height:10px"></td></tr>` + tr + `<td>aaaa bbbb cccc dddd</td></tr>`)
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&b, "%s<td>R%d</td></tr>", tr, i)
	}
	return b.String() + "</table>"
}

func TestStaleRowHeightFromScreenLayout(t *testing.T) {
	// Rows sit 60px lower in the screen layout, where the second row wraps.
	r := run(t, rowsTable("<tr>", ""), 400, 100)
	y := func(s string) float64 { return find(t, r, s).Y }
	assert.InDelta(t, 30, y("R1"), 0.01)
	assert.InDelta(t, 27, y("R2")-y("R1"), 0.01, "R1 crosses the page at 90 there, its glyphs (93 to 106) moving 7px")
	assert.InDelta(t, 20, y("R3")-y("R2"), 0.01)
}

func TestStaleRowHeightInCSSTable(t *testing.T) {
	// The same table out of display:table divs has the same stale row.
	doc := rowsTable("<tr>", "")
	for _, r := range [][2]string{
		{`<table width="100%">`, `<div style="display:table;width:100%">`},
		{"</table>", "</div>"},
		{"<tr>", `<div style="display:table-row">`},
		{"</tr>", "</div>"},
		{"<td", `<div class=c`},
		{"</td>", "</div>"},
		{"td{", ".c{display:table-cell;"},
	} {
		doc = strings.ReplaceAll(doc, r[0], r[1])
	}
	r := run(t, doc, 400, 100)
	y := func(s string) float64 { return find(t, r, s).Y }
	assert.InDelta(t, 27, y("R2")-y("R1"), 0.01)
}

func TestStaleRowHeightSkipsAvoidRowCellLines(t *testing.T) {
	r := run(t, rowsTable(`<tr style="page-break-inside:avoid">`, ""), 400, 100)
	y := func(s string) float64 { return find(t, r, s).Y }
	assert.InDelta(t, 20, y("R2")-y("R1"), 0.01)
}

// TestStaleRowHeightInAvoidRowBlocks checks that lines of a block inside a
// cell move to the next page in a row avoiding breaks too, as wkhtmltopdf
// 0.12.6 lays them out: only the cell's own lines stay.
func TestStaleRowHeightInAvoidRowBlocks(t *testing.T) {
	inP := func(doc string) string {
		for i := 1; i <= 10; i++ {
			doc = strings.Replace(doc, fmt.Sprintf("<td>R%d</td>", i), fmt.Sprintf("<td><p>R%d</p></td>", i), 1)
		}
		return doc
	}
	avoid := run(t, inP(rowsTable(`<tr style="page-break-inside:avoid">`, "")), 400, 100)
	plain := run(t, inP(rowsTable("<tr>", "")), 400, 100)
	for i := 1; i <= 10; i++ {
		s := fmt.Sprintf("R%d", i)
		assert.InDelta(t, find(t, plain, s).Y, find(t, avoid, s).Y, 0.01, s)
	}
	assert.Greater(t, find(t, avoid, "R2").Y-find(t, avoid, "R1").Y, 20.0, "R1 keeps its screen-layout height")
}

// TestAvoidRowCellLinesStayAcrossPages checks that the cell's own lines in a
// row avoiding breaks and taller than a page stay where they are laid out,
// across a boundary, as in wkhtmltopdf 0.12.6.
func TestAvoidRowCellLinesStayAcrossPages(t *testing.T) {
	lines := "R1<br>R2<br>R3<br>R4<br>R5<br>R6<br>R7"
	doc := func(tr string) string {
		return reset + `<style>table{border-spacing:0} td{padding:0}</style><table width="100%">` +
			`<tr><td style="height:35px"></td></tr>` + tr + `<td>` + lines + `</td></tr></table>`
	}
	avoid := run(t, doc(`<tr style="page-break-inside:avoid">`), 400, 100)
	assert.InDelta(t, 95, find(t, avoid, "R4").Y, 0.01, "R4 stays across the boundary at 100")
	plain := run(t, doc("<tr>"), 400, 100)
	assert.Greater(t, find(t, plain, "R4").Y, 95.0, "a plain row's line moves")
}

func TestMovedRowKeepsStaleHeight(t *testing.T) {
	// The caption's screen-layout lines count: rows sit 100px lower there.
	r := run(t, rowsTable("<tr>", "<caption>aaaa bbbb cccc</caption>"), 400, 100)
	y := func(s string) float64 { return find(t, r, s).Y }
	assert.InDelta(t, 100, y("R3"), 0.01, "R3 crosses the page and moves")
	assert.InDelta(t, 27, y("R4")-y("R3"), 0.01, "at 190 in the screen layout its glyphs cross 200")
	assert.InDelta(t, 20, y("R5")-y("R4"), 0.01)
}

// TestNestedRowSizedAtOuterScreenOffset checks that a row of a table nested
// in a row is sized where the screen layout left both: QtWebKit lays the
// outer row's cells out there before moving them.
func TestNestedRowSizedAtOuterScreenOffset(t *testing.T) {
	doc := reset + `<style>table{border-spacing:0} td{padding:0}</style><table width="100%">` +
		`<tr><td style="height:10px"></td></tr><tr><td>aaaa bbbb cccc dddd eeee</td></tr>` +
		`<tr><td><table width="100%"><tr><td>aaaa bbbb</td></tr><tr><td>aaaa bbbb</td></tr>` +
		`<tr><td>R3</td></tr><tr><td>END</td></tr></table></td></tr></table>`
	r := run(t, doc, 400, 200)
	y := func(s string) float64 { return find(t, r, s).Y }
	// The outer row sits 80px lower in the screen layout, and R3 80px lower
	// in its table there: at 190, where its glyphs cross the page at 200.
	assert.InDelta(t, 70, y("R3"), 0.01)
	assert.InDelta(t, 27, y("END")-y("R3"), 0.01)
}

func TestRowTallerThanPageKeepsStaleHeight(t *testing.T) {
	var b strings.Builder
	b.WriteString(reset + `<style>table{border-spacing:0} td{padding:0}</style><table width="100%">`)
	b.WriteString(`<tr><td style="height:10px"></td></tr><tr><td>aaaa bbbb cccc dddd</td></tr><tr><td><table width="100%">`)
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, `<tr><td style="height:30px">R%d</td></tr>`, i)
	}
	r := run(t, b.String()+`</table></td></tr><tr><td>END</td></tr></table>`, 400, 100)
	y := func(s string) float64 { return find(t, r, s).Y }
	// The row holding the inner table sits 60px lower in the screen layout,
	// where the inner rows break across pages differently.
	assert.InDelta(t, 265, y("R8"), 0.01)
	assert.InDelta(t, 370, y("END"), 0.01, "not 300: the row keeps its height from there")
}

func TestRowEndingOnPageBoundaryMovesItsSpace(t *testing.T) {
	var b strings.Builder
	b.WriteString(reset + `<style>table{border-spacing:0} td{padding:0}</style><table width="100%"><thead><tr><td>HEAD</td></tr></thead>`)
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&b, "<tr><td>R%d</td></tr>", i)
	}
	r := run(t, b.String()+"</table>", 400, 100)
	y := func(s string) float64 { return find(t, r, s).Y }
	// R4 ends on the page boundary: it stays painted at 80, but the next
	// row starts below a repeated header and a blank band of R4's height.
	assert.InDelta(t, 60, y("R4")-y("R1"), 0.01)
	assert.InDelta(t, 120, y("R5")-y("R1"), 0.01)
	assert.Len(t, textYs(r, "HEAD"), 2)
}

// boundaryTable returns a table of a header row HEAD and n 20px rows
// R1..Rn after a spacer of h px; tr opens the rows.
func boundaryTable(h int, tr func(i int) string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, reset+`<style>table{border-spacing:0} td{padding:0;height:20px}</style><div style="height:%dpx"></div>`, h)
	b.WriteString(`<table width="100%"><thead><tr><td>HEAD</td></tr></thead>`)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%s<td>R%d</td></tr>", tr(i), i)
	}
	return b.String() + "</table>"
}

func textYs(r *Result, s string) []float64 {
	var ys []float64
	for i := range r.Items {
		if it := &r.Items[i]; it.Kind == IText && it.Text == s {
			ys = append(ys, it.Y)
		}
	}
	return ys
}

func TestHeaderEndingOnPageBoundaryRepeatsInItsSpace(t *testing.T) {
	r := run(t, boundaryTable(80, func(int) string { return "<tr>" }, 3), 400, 100)
	// As in wkhtmltopdf: the header's space moves to the next page, where
	// a copy of the header fills it.
	assert.Equal(t, []float64{80, 100}, textYs(r, "HEAD"))
	assert.InDelta(t, 120, find(t, r, "R1").Y, 0.01)
}

func TestBreakAfterRowEndingOnPageBoundary(t *testing.T) {
	tr := func(i int) string {
		if i == 4 {
			return `<tr style="page-break-after:always">`
		}
		return "<tr>"
	}
	r := run(t, boundaryTable(0, tr, 6), 400, 100)
	// R4 ends on the page boundary: moving its space to the next page
	// is its break, as in wkhtmltopdf.
	assert.InDelta(t, 120, find(t, r, "R5").Y-find(t, r, "R1").Y, 0.01)
	assert.Equal(t, []float64{0, 100}, textYs(r, "HEAD"))
}

func TestOnceSVGRegistersEachElementOnce(t *testing.T) {
	assert.Nil(t, onceSVG(nil))
	calls := 0
	f := onceSVG(func(*dom.Node, map[string]string, float64) (string, float64, float64, bool) {
		calls++
		return "k", 1, 2, true
	})
	n := &dom.Node{}
	for range 2 {
		key, w, h, ok := f(n, nil, 16)
		assert.Equal(t, "k", key)
		assert.Equal(t, [2]float64{1, 2}, [2]float64{w, h})
		assert.True(t, ok)
	}
	assert.Equal(t, 1, calls)
}

func TestShareImageSizeLoadsAsInOneLayout(t *testing.T) {
	a, b := shareImageSize(nil)
	assert.Nil(t, a)
	assert.Nil(t, b)
	calls := map[string]int{}
	a, b = shareImageSize(func(u string) (int, int, bool) {
		calls[u]++
		return calls[u], 2, u == "x"
	})
	for range 2 {
		w, h, ok := a("x")
		assert.Equal(t, [2]int{calls["x"], 2}, [2]int{w, h})
		assert.True(t, ok)
	}
	w, _, _ := b("x")
	assert.Equal(t, 1, w, "the first result")
	w, _, ok := b("y")
	assert.Equal(t, 1, w)
	assert.False(t, ok)
	_, _, _ = b("x")
	_, _, _ = b("x")
	assert.Equal(t, map[string]int{"x": 3, "y": 1}, calls)
}

// TestScreenNestedLinear guards against the screen pass re-laying every
// nested table at each level, which made the work exponential in depth,
// and checks that the re-layouts count against the box budget.
func TestScreenNestedLinear(t *testing.T) {
	var b strings.Builder
	const depth = 14
	for range depth {
		b.WriteString(`<table width="100%"><tr><td style="height:10px"></td></tr><tr><td>aaaa bbbb cccc dddd</td></tr><tr><td>`)
	}
	b.WriteString(strings.Repeat("<p>x</p>", 60))
	for range depth {
		b.WriteString(`</td></tr></table>`)
	}
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	cas.Add(css.Parse(`body{margin:0}table{border-spacing:0}td{padding:0}`, css.Options{Media: "screen", ViewportWidth: 400}), css.OriginAuthor)
	boxes := func(pageH float64) int {
		n := 0
		r := Layout(dom.Parse(b.String()), Config{
			Width: 400, PageHeight: pageH, Fonts: font.NewEmptyCollection(), Cascade: cas,
			Check: func(boxes int) error { n = boxes; return nil },
		})
		assert.NoError(t, r.Err)
		return n
	}
	done := make(chan int, 1)
	go func() { done <- boxes(100) }()
	select {
	case paged := <-done:
		assert.Greater(t, paged, boxes(0), "screen re-layouts not charged to the box budget")
	case <-time.After(10 * time.Second):
		t.Fatal("screen re-layouts grew with nesting depth")
	}
}
