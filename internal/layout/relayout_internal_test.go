package layout

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/require"
)

// relayout lays html out paginated at width w1 and page height ph1, then
// again at w2 and ph2 after it, as smart shrinking does.
func relayout(t *testing.T, html string, w1, ph1, w2, ph2 float64) *Result {
	t.Helper()
	doc := dom.Parse(html)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == "style" {
			cas.Add(css.Parse(n.Text(), css.Options{Media: "screen"}), css.OriginAuthor)
		}
		return true
	})
	cfg := Config{Width: w1, PageHeight: ph1, Fonts: font.NewEmptyCollection(), Cascade: cas}
	first := Layout(doc, cfg)
	require.NoError(t, first.Err)
	require.NotNil(t, first.Prior)
	cfg.Width, cfg.PageHeight, cfg.Prior = w2, ph2, first.Prior
	r := Layout(doc, cfg)
	require.Nil(t, r.Prior, "a relayout is not laid out again")
	return r
}

// TestRelayoutKeepsMovedRowsInKeptCells checks that, laid out again, the
// rows of a table in a cell with its first place and width keep the space
// they took moving to a new page the first time, as in QtWebKit: there
// the blue row stays at 100 in a wrapper table and returns to 90 without,
// or when it is the first row, whose move takes its table along. A
// caption or spacing above the first row is no such move.
func TestRelayoutKeepsMovedRowsInKeptCells(t *testing.T) {
	inner := func(attrs, caption string, first float64) string {
		return fmt.Sprintf(`<table %s>%s
<tr><td><div style="width:300px;height:%gpx"></div></td></tr>
<tr><td><div style="height:40px;background:blue"></div></td></tr>
<tr><td><div style="height:10px;background:red"></div></td></tr></table>`, attrs, caption, first)
	}
	plain := inner("cellspacing=0 cellpadding=0", "", 90)
	wrap := func(attrs, body string) string {
		return `<table ` + attrs + ` cellspacing=0 cellpadding=0><tr><td>` + body + `</td></tr></table>`
	}
	for _, tc := range []struct {
		name  string
		html  string
		wantY float64
		gap   float64 // spacing between the blue and red rows
	}{
		{name: "wrapped", html: wrap(`width="100%"`, plain), wantY: 100},
		{name: "top level", html: plain, wantY: 90},
		{name: "first row moved", html: wrap(`width="100%"`, `<div style="width:300px;height:90px"></div>
<table cellspacing=0 cellpadding=0><tr><td><div style="height:40px;background:blue"></div></td></tr>
<tr><td><div style="height:10px;background:red"></div></td></tr></table>`), wantY: 90},
		{name: "caption", html: wrap(`width="100%"`, inner("cellspacing=0 cellpadding=0",
			`<caption><div style="height:10px"></div></caption>`, 80)), wantY: 100},
		{name: "spacing", html: wrap(`width="100%"`, inner("cellspacing=5 cellpadding=0", "", 80)), wantY: 100, gap: 5},
		// The wrapper cell is 200px wide, then 300px: laid out again.
		{name: "widened cell", html: wrap(`width="100%"`, strings.Replace(plain, "width:300px", "width:100px", 1)), wantY: 90},
		// The wrapper cell starts at 10px, then 15px: laid out again.
		{name: "moved cell", html: `<div style="height:5vw"></div>` + wrap("", strings.Replace(plain, "height:90px", "height:80px", 1)), wantY: 95},
		// The table starts 20px lower in its cell, past a block that moved
		// to a new page; its moves would fall mid-page.
		{name: "moved table", html: wrap(`width="100%"`, `<div style="width:300px;height:85px"></div>
<div style="height:20px;page-break-inside:avoid"></div>`+strings.Replace(plain, "height:90px", "height:70px", 1)), wantY: 175},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := relayout(t, reset+tc.html, 200, 100, 300, 1000)
			bl, rd := rects(r, blue), rects(r, red)
			require.Len(t, bl, 1)
			require.Len(t, rd, 1)
			require.InDelta(t, tc.wantY, bl[0].Y, 0.01)
			require.InDelta(t, tc.wantY+40+tc.gap, rd[0].Y, 0.01)
		})
	}
}
