package layout

import (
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
	cfg.Width, cfg.PageHeight, cfg.Prior = w2, ph2, first.Prior
	return Layout(doc, cfg)
}

// TestRelayoutKeepsMovedRowsInKeptCells checks that, laid out again, the
// rows of a table in a cell with its first place and width keep the space
// they took moving to a new page the first time, as in QtWebKit: there
// the blue row stays at 100 in a wrapper table and returns to 90 without,
// or when it is the first row, whose move takes its table along.
func TestRelayoutKeepsMovedRowsInKeptCells(t *testing.T) {
	inner := `<table cellspacing=0 cellpadding=0>
<tr><td><div style="width:300px;height:90px"></div></td></tr>
<tr><td><div style="height:40px;background:blue"></div></td></tr>
<tr><td><div style="height:10px;background:red"></div></td></tr></table>`
	for _, tc := range []struct {
		name  string
		html  string
		wantY float64
	}{
		{"wrapped", `<table width="100%" cellspacing=0 cellpadding=0><tr><td>` + inner + `</td></tr></table>`, 100},
		{"top level", inner, 90},
		{"first row moved", `<table width="100%" cellspacing=0 cellpadding=0><tr><td><div style="width:300px;height:90px"></div>
<table cellspacing=0 cellpadding=0><tr><td><div style="height:40px;background:blue"></div></td></tr>
<tr><td><div style="height:10px;background:red"></div></td></tr></table></td></tr></table>`, 90},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := relayout(t, reset+tc.html, 200, 100, 300, 1000)
			bl, rd := rects(r, blue), rects(r, red)
			require.Len(t, bl, 1)
			require.Len(t, rd, 1)
			require.InDelta(t, tc.wantY, bl[0].Y, 0.01)
			require.InDelta(t, tc.wantY+40, rd[0].Y, 0.01)
		})
	}
}
