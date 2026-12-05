package layout

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
)

// A cell's Tag takes the span the grid clamps it to, not the attribute.
func TestTagCellSpansClamped(t *testing.T) {
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	res := Layout(dom.Parse(`<table><tr><td rowspan=10>a<td>x<tr><td>b</table>`),
		Config{Width: 400, Fonts: font.NewEmptyCollection(), Cascade: cas, Tagged: true})
	var spans [][2]int
	for _, tg := range res.Tags {
		if tg.Type == pdf.StructTD {
			spans = append(spans, [2]int{tg.RowSpan, tg.ColSpan})
		}
	}
	assert.Equal(t, [][2]int{{2, 1}, {0, 0}, {0, 0}}, spans)
}
