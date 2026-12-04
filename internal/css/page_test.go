package css_test

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
)

func TestPageRules(t *testing.T) {
	tests := []struct {
		name, css, media string
		pseudos          []string
		want             map[string]string
	}{
		{
			"size and margin", `@page { size: A5 landscape; margin: 5mm 1cm }`, "screen", nil,
			map[string]string{"size": "a5 landscape", "margin-top": "5mm", "margin-right": "1cm", "margin-bottom": "5mm", "margin-left": "1cm"},
		},
		{
			"longhand after shorthand", `@page { margin: 5mm; margin-left: 2cm }`, "screen", nil,
			map[string]string{"margin-top": "5mm", "margin-right": "5mm", "margin-bottom": "5mm", "margin-left": "2cm"},
		},
		{"later rule wins", `@page { size: A4 } @page { size: Letter }`, "screen", nil, map[string]string{"size": "letter"}},
		{"important wins", `@page { size: A4 !important } @page { size: Letter }`, "screen", nil, map[string]string{"size": "a4"}},
		{"case", `@PAGE { SIZE: a3 }`, "screen", nil, map[string]string{"size": "a3"}},
		{
			"first", `@page { size: A4 } @page :first { margin: 1cm }`, "screen",
			[]string{":first"},
			map[string]string{"size": "a4", "margin-top": "1cm", "margin-right": "1cm", "margin-bottom": "1cm", "margin-left": "1cm"},
		},
		{
			"first beats plain", `@page :first { size: A5 } @page { size: A4 }`, "screen",
			[]string{":first"},
			map[string]string{"size": "a5"},
		},
		{
			"important plain beats first", `@page { margin-top: 1cm !important } @page :first { margin-top: 2cm }`, "screen",
			[]string{":first"},
			map[string]string{"margin-top": "1cm"},
		},
		{
			"first beats right", `@page :first { size: A5 } @page :right { size: A3 }`, "screen",
			[]string{":first", ":right"},
			map[string]string{"size": "a5"},
		},
		{"left only on left", `@page :left { size: A3 } @page :right { size: A5 }`, "screen", []string{":left"}, map[string]string{"size": "a3"}},
		{"pseudo rules apart", `@page :left { margin: 1cm } @page :right { size: A3 }`, "screen", nil, map[string]string{}},
		{
			"named page dropped", `@page wide { size: A3 } @page { margin: 1cm }`, "screen", nil,
			map[string]string{"margin-top": "1cm", "margin-right": "1cm", "margin-bottom": "1cm", "margin-left": "1cm"},
		},
		{
			"margin boxes dropped", `@page { @top-center { content: "x"; color: red } size: A5; @bottom-left { content: "y" } margin-top: 1cm }`, "screen", nil,
			map[string]string{"size": "a5", "margin-top": "1cm"},
		},
		{"print media", `@media print { @page { size: A5 } }`, "print", nil, map[string]string{"size": "a5"}},
		{"print media on screen", `@media print { @page { size: A5 } }`, "screen", nil, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := css.NewCascade()
			c.Add(css.Parse(tt.css+` p { color: red }`, css.Options{Media: tt.media}), css.OriginAuthor)
			assert.Equal(t, tt.want, c.Page(tt.pseudos...), "Page(%q)", tt.pseudos)
			assert.Equal(t, "red", c.Compute(findID(t, dom.Parse(`<p id=t>`), "t")).Decls["color"], "rule after @page")
		})
	}
	// a user sheet's normal declarations lose to the author's
	c := css.NewCascade()
	c.Add(css.Parse(`@page { size: A3; margin: 1cm }`, css.Options{}), css.OriginUser)
	c.Add(css.Parse(`@page { size: A5 }`, css.Options{}), css.OriginAuthor)
	got := c.Page()
	assert.Equal(t, "a5", got["size"], "user and author @page size")
	assert.Equal(t, "1cm", got["margin-top"], "user and author @page margin-top")
}
