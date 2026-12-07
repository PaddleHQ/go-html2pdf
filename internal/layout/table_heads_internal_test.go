package layout

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHeadOverlaysSplitRow(t *testing.T) {
	// A 30-line row runs from 20 to 620 on 300px pages: QtWebKit paints the
	// header over the top of pages 2 and 3 and leaves the lines in place.
	lines := strings.Repeat("x<br>", 29) + "last"
	r := run(t, reset+`<style>table{border-spacing:0} td,th{padding:0}</style><table>
		<thead><tr><th style="background:red">HEAD</th></tr></thead>
		<tbody><tr><td>`+lines+`</td></tr></tbody></table>`, 400, 300)
	assert.InDeltaSlice(t, []float64{0, 300, 600}, rectTops(r, red), 0.01, "header tops")
	last := find(t, r, "last")
	assert.InDelta(t, 600, last.Y, 6, "the row's lines do not move")
	// the repeated header comes after the content, so it is painted over it
	var lastAt, headAt int
	for i, it := range r.Items {
		switch {
		case it.Kind == IText && it.Text == "last":
			lastAt = i
		case it.Kind == IText && it.Text == "HEAD":
			headAt = i
		}
	}
	require.Positive(t, lastAt)
	assert.Greater(t, headAt, lastAt, "the last header is drawn after the row")
}

// TestHeadCopyKeepsItsLines checks that a header repeated at the top of a
// page is the first layout's copy, as wkhtmltopdf 0.12.6 paints it: its line
// with glyphs above the line box stays put, not moved onto the page.
func TestHeadCopyKeepsItsLines(t *testing.T) {
	var b strings.Builder
	b.WriteString(reset + `<style>table{border-spacing:0} td{padding:0}</style><table width="100%">`)
	b.WriteString(`<thead><tr><td><p style="line-height:4px">HEAD</p></td></tr></thead><tbody>`)
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, "<tr><td>R%d</td></tr>", i)
	}
	r := run(t, b.String()+"</tbody></table>", 400, 100)
	var heads []float64
	for _, it := range r.Items {
		if it.Kind == IText && it.Text == "HEAD" {
			heads = append(heads, it.Y)
		}
	}
	require.Len(t, heads, 2)
	assert.InDelta(t, heads[0]+100, heads[1], 0.01, "the copy sits where the header does on page 1")
}

func TestHeadOverlayNeedsABodyRow(t *testing.T) {
	// a table of header rows only has nothing to repeat them over
	lines := strings.Repeat("x<br>", 29) + "last"
	r := run(t, reset+`<table><thead><tr><th style="background:red">`+lines+`</th></tr></thead></table>`, 400, 300)
	assert.Len(t, rects(r, red), 1, "header rows are not repeated over themselves")
}

func TestFootRepeatsAtPageBottom(t *testing.T) {
	// 20 rows of 20px on 300px pages: a row stays on the page only if the
	// 20px footer fits under it, and the footer closes each page.
	rows := strings.Repeat("<tr><td>r</td></tr>", 20)
	r := run(t, reset+`<style>table{border-spacing:0} td{padding:0}</style><table>
		<tfoot><tr><td style="background:red">FOOT</td></tr></tfoot><tbody>`+rows+`</tbody></table>`, 400, 300)
	assert.InDeltaSlice(t, []float64{280, 420}, rectTops(r, red), 0.01, "footer tops")
}

// rectTops returns the tops of the rectangles of color c, in paint order.
func rectTops(r *Result, c Color) []float64 {
	rs := rects(r, c)
	tops := make([]float64, len(rs))
	for i := range rs {
		tops[i] = rs[i].Y
	}
	return tops
}

// footTable's rows avoid page breaks inside them, so they keep their own
// height rather than the one the screen layout gives them (see screen.go).
const footTable = reset + `<style>table{border-spacing:0} td,th{padding:0;height:20px} tr{page-break-inside:avoid}</style>`

func TestFootTallerThanPageRoom(t *testing.T) {
	// A 200px row and the 150px footer never fit on a 300px page together:
	// rows move only when they straddle on their own, as without a footer,
	// and no footer is painted where it would cross the page break.
	r := run(t, footTable+`<table><tfoot><tr><td style="height:150px;background:red">F</td></tr></tfoot><tbody>`+
		strings.Repeat(`<tr><td style="height:200px;background:blue">r</td></tr>`, 3)+`</tbody></table>`, 400, 300)
	assert.InDeltaSlice(t, []float64{0, 300, 600}, rectTops(r, blue), 0.01, "row tops")
	for _, f := range rects(r, red) {
		assert.False(t, f.Y < 300 && f.Y+f.H > 300 || f.Y < 600 && f.Y+f.H > 600, "footer at %v crosses a page break", f.Y)
	}
}

func TestFootNeedsARowOnThePage(t *testing.T) {
	// Only 30px are left: the first row and the footer move to page 2, and
	// page 1, holding nothing of the table, gets no footer.
	r := run(t, footTable+`<div style="height:270px"></div><table><tfoot><tr><td style="background:red">F</td></tr></tfoot><tbody>`+
		strings.Repeat(`<tr><td>r</td></tr>`, 3)+`</tbody></table>`, 400, 300)
	assert.InDeltaSlice(t, []float64{360}, rectTops(r, red), 0.01, "footer tops")
}

func TestFootUnderHeader(t *testing.T) {
	foot := `<tfoot><tr><td style="background:red">F</td></tr></tfoot>`
	rows := strings.Repeat(`<tr><td>r</td></tr>`, 3)
	t.Run("header and footer fit", func(t *testing.T) {
		// The header stays at 260 and the footer closes page 1 under it.
		r := run(t, footTable+`<div style="height:260px"></div><table><thead><tr><th style="background:blue">H</th></tr></thead>`+
			foot+`<tbody>`+rows+`</tbody></table>`, 400, 300)
		assert.InDeltaSlice(t, []float64{280, 380}, rectTops(r, red), 0.01, "footer tops")
	})
	t.Run("header moves", func(t *testing.T) {
		// The header and the footer do not both fit in the 30px left, so
		// the header moves to page 2 with the rows.
		r := run(t, footTable+`<div style="height:270px"></div><table><thead><tr><th style="background:blue">H</th></tr></thead>`+
			foot+`<tbody>`+rows+`</tbody></table>`, 400, 300)
		assert.InDeltaSlice(t, []float64{300}, rectTops(r, blue), 0.01, "header tops")
		assert.InDeltaSlice(t, []float64{380}, rectTops(r, red), 0.01, "footer tops")
	})
}

func TestRepeatedRowsKeepOneAnchorAndHeading(t *testing.T) {
	// The footer repeats on every page, and the header over the pages of a
	// split row: their copies add no named destinations or outline entries.
	r := run(t, footTable+`<table><thead><tr><th id=head><h4 style="margin:0">Head</h4></th></tr></thead>
		<tfoot><tr><td id=total><h3 style="margin:0">Total</h3></td></tr></tfoot><tbody>`+
		strings.Repeat(`<tr><td>r</td></tr>`, 40)+`<tr><td style="height:auto">`+strings.Repeat("x<br>", 40)+`</td></tr></tbody></table>`, 400, 300)
	anchors := map[string]int{}
	headings := 0
	for _, it := range r.Items {
		switch it.Kind {
		case IAnchor:
			anchors[it.Anchor]++
		case IHeading:
			headings++
			anchors[it.Anchor]++
		}
	}
	assert.Equal(t, 2, headings, "outline entries")
	assert.Equal(t, 1, anchors["head"], "head anchors")
	assert.Equal(t, 1, anchors["total"], "total anchors")
}

func TestHeadOverlaysBounded(t *testing.T) {
	// One row 3000 pages tall under a 50-cell header.
	head := `<thead><tr>` + strings.Repeat(`<th style="background:red">h</th>`, 50) + `</tr></thead>`
	html := `<table>` + head + `<tbody><tr><td colspan=50 style="height:900000px">x</td></tr></tbody></table>`
	layout := func(cfg Config) *Result {
		cas := css.NewCascade()
		cas.Add(css.DefaultUA(), css.OriginUA)
		cas.Add(css.Parse(`table{border-spacing:0} td,th{padding:0;height:20px} body{margin:0;font:10px/20px Helvetica}`, css.Options{Media: "screen"}), css.OriginAuthor)
		cfg.Width, cfg.PageHeight, cfg.Fonts, cfg.Cascade = 400, 300, font.NewEmptyCollection(), cas
		return Layout(dom.Parse(html), cfg)
	}
	t.Run("over the page limit", func(t *testing.T) {
		r := layout(Config{MaxPages: 100})
		assert.Len(t, rects(r, red), 50, "no copies past the page limit")
	})
	t.Run("box budget", func(t *testing.T) {
		limit := errors.New("budget")
		r := layout(Config{Check: func(boxes int) error {
			if boxes > 10_000 {
				return limit
			}
			return nil
		}})
		assert.ErrorIs(t, r.Err, limit, "each copy counts its boxes")
	})
}
