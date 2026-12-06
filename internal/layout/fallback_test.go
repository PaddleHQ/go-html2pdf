package layout_test

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"

	"github.com/stretchr/testify/assert"
)

// MissingGlyph is reported once per rune and style when no font has it.
func TestMissingGlyphHook(t *testing.T) {
	doc := dom.Parse(`<p>a 中中 é 中</p><p><b>中</b> €</p>`)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	var missing []rune
	layout.Layout(doc, layout.Config{
		Width: 500, Fonts: font.NewEmptyCollection(), Cascade: cas,
		MissingGlyph: func(r rune) { missing = append(missing, r) },
	})
	assert.Equal(t, []rune{'中', '中'}, missing, "regular and bold")
}
