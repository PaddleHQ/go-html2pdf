package layout

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
)

// Content of CSS tables outside rows and cells goes into anonymous rows and
// cells instead of being dropped.
func TestCSSTableAnonymousParts(t *testing.T) {
	for _, tc := range []struct{ html, text string }{
		{`<div style="display:table"><div style="display:table-row-group"><div style="display:table-cell">X</div></div></div>`, "X"},
		{`<div style="display:table">hello<div style="display:table-row"><div style="display:table-cell">c</div></div></div>`, "hello"},
		{`<div style="display:table"><div style="display:table-row">world<div style="display:table-cell">c</div></div></div>`, "world"},
		{`<div style="display:table"><div style="display:table-row-group">group</div></div>`, "group"},
	} {
		r := run(t, reset+tc.html, 400, 0)
		found := false
		for _, it := range r.Items {
			found = found || it.Kind == IText && it.Text == tc.text
		}
		assert.True(t, found, "%s: no %q", tc.html, tc.text)
	}
	doc := dom.Parse(`<div style="display:table"><div style="display:table-row">a<div style="display:table-cell">b</div></div></div>`)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	c := &ctx{cfg: Config{Width: 400, Fonts: font.NewEmptyCollection(), Cascade: cas}, remSize: 16}
	row := c.buildRoot(doc).Kids[0].Kids[0].Kids[0]
	if assert.Len(t, row.Kids, 2) {
		assert.Equal(t, "a", row.Kids[0].Kids[0].Text, "the text's anonymous block comes first")
		assert.Equal(t, displayTableCell, row.Kids[1].St.Display)
	}
}
