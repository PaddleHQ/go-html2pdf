package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// QtWebKit's tables take neither max-width nor min-width, so neither
// bounds the width a table asks of the cell around it.
func TestTableMinMaxIgnoresMinAndMaxWidth(t *testing.T) {
	for _, tc := range []struct {
		name, inner string
	}{
		{"max-width", `max-width:50px`},
		{"min-width", `min-width:500px`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run(t, reset+`<table cellspacing=0 cellpadding=0><tr><td style="padding:10px;background:blue">
				<table cellspacing=0 cellpadding=0 style="`+tc.inner+`"><tr>
				<td style="white-space:nowrap;background:red">some content wider than fifty px</td>
				</tr></table></td></tr></table>`, 800, 0)
			bl, rd := rects(r, blue), rects(r, red)
			require.Len(t, bl, 1)
			require.Len(t, rd, 1)
			assert.InDelta(t, rd[0].W+20, bl[0].W, 0.01, "the cell wraps the inner table and its padding")
		})
	}
}

// TestMinContentWordAcrossInlines checks that a word split across inline
// elements counts whole in a cell's min-content width, as in QtWebKit,
// where only white space or a hyphen ends it.
func TestMinContentWordAcrossInlines(t *testing.T) {
	cellW := func(content string) float64 {
		r := run(t, reset+`<table width="1" cellspacing=0 cellpadding=0><tr>
			<td style="background:red">`+content+`</td></tr></table>`, 800, 0)
		rd := rects(r, red)
		require.Len(t, rd, 1)
		return rd[0].W
	}
	whole := cellW("aaaabbbb cc")
	assert.InDelta(t, whole, cellW("<span>aaaa</span>bbbb cc"), 0.01)
	assert.InDelta(t, whole, cellW("<span>aa<b></b>aa</span>bbbb cc"), 0.01)
	assert.Less(t, cellW("<span>aaaa </span>bbbb cc"), whole, "a space ends the word")
	assert.InDelta(t, cellW("aaaa-bbbb cc"), cellW("<span>aaaa-</span>bbbb cc"), 0.01, "so does a hyphen")
}

// TestMaxContentStripsTrailingSpace checks that a collapsible space ending
// a block's last line counts in neither of its intrinsic widths, as
// QtWebKit strips it.
func TestMaxContentStripsTrailingSpace(t *testing.T) {
	floatW := func(content string) float64 {
		r := run(t, reset+`<div style="float:left;background:red">`+content+`</div>`, 800, 0)
		rd := rects(r, red)
		require.Len(t, rd, 1)
		return rd[0].W
	}
	want := floatW("<b>Payment method:</b>")
	assert.InDelta(t, want, floatW("<b>Payment method: </b>"), 0.01)
	assert.InDelta(t, want, floatW("<b>Payment method: </b> "), 0.01)
	assert.InDelta(t, want, floatW("<b>Payment method: </b><br>"), 0.01, "before a forced break too")
	assert.Greater(t, floatW(`<b>Payment method: </b><span style="white-space:pre">x</span>`), want, "only at the end of a line")
}
