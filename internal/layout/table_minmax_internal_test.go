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
