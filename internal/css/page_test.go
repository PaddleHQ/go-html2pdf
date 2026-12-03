package css_test

import (
	"reflect"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

func TestPageRules(t *testing.T) {
	tests := []struct {
		name, css, media, sel string
		want                  map[string]string
	}{
		{
			"size and margin", `@page { size: A5 landscape; margin: 5mm 1cm }`, "screen", "",
			map[string]string{"size": "a5 landscape", "margin-top": "5mm", "margin-right": "1cm", "margin-bottom": "5mm", "margin-left": "1cm"},
		},
		{
			"longhand after shorthand", `@page { margin: 5mm; margin-left: 2cm }`, "screen", "",
			map[string]string{"margin-top": "5mm", "margin-right": "5mm", "margin-bottom": "5mm", "margin-left": "2cm"},
		},
		{"later rule wins", `@page { size: A4 } @page { size: Letter }`, "screen", "", map[string]string{"size": "letter"}},
		{"important wins", `@page { size: A4 !important } @page { size: Letter }`, "screen", "", map[string]string{"size": "a4"}},
		{"case", `@PAGE { SIZE: a3 }`, "screen", "", map[string]string{"size": "a3"}},
		{
			"first", `@page { size: A4 } @page :first { margin: 1cm }`, "screen", ":first",
			map[string]string{"margin-top": "1cm", "margin-right": "1cm", "margin-bottom": "1cm", "margin-left": "1cm"},
		},
		{"pseudo rules apart", `@page :left { margin: 1cm } @page :right { size: A3 }`, "screen", "", map[string]string{}},
		{
			"named page dropped", `@page wide { size: A3 } @page { margin: 1cm }`, "screen", "",
			map[string]string{"margin-top": "1cm", "margin-right": "1cm", "margin-bottom": "1cm", "margin-left": "1cm"},
		},
		{
			"margin boxes dropped", `@page { @top-center { content: "x"; color: red } size: A5; @bottom-left { content: "y" } margin-top: 1cm }`, "screen", "",
			map[string]string{"size": "a5", "margin-top": "1cm"},
		},
		{"print media", `@media print { @page { size: A5 } }`, "print", "", map[string]string{"size": "a5"}},
		{"print media on screen", `@media print { @page { size: A5 } }`, "screen", "", map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := css.NewCascade()
			c.Add(css.Parse(tt.css+` p { color: red }`, css.Options{Media: tt.media}), css.OriginAuthor)
			if got := c.Page(tt.sel); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Page(%q) = %v, want %v", tt.sel, got, tt.want)
			}
			if got := c.Compute(findID(t, dom.Parse(`<p id=t>`), "t"))["color"]; got != "red" {
				t.Errorf("rule after @page: color = %q", got)
			}
		})
	}
	// a user sheet's normal declarations lose to the author's
	c := css.NewCascade()
	c.Add(css.Parse(`@page { size: A3; margin: 1cm }`, css.Options{}), css.OriginUser)
	c.Add(css.Parse(`@page { size: A5 }`, css.Options{}), css.OriginAuthor)
	if got := c.Page(""); got["size"] != "a5" || got["margin-top"] != "1cm" {
		t.Errorf("user and author @page: %v", got)
	}
}
