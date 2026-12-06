package css

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
)

// cascadeMode computes element t of html under author with the cascade's
// mode set to quirks or standards.
func cascadeMode(t *testing.T, author, html string, quirks bool) map[string]string {
	t.Helper()
	c := NewCascade()
	c.SetQuirks(quirks)
	c.Add(Parse(author, Options{}), OriginAuthor)
	return c.Compute(findID(t, dom.Parse(html), "t")).strs()
}

// QtWebKit's parser accepts a unitless length only in quirks mode. In a
// standards-mode document the declaration is dropped, so an earlier valid
// one stays in force.
func TestUnitlessLengthsByMode(t *testing.T) {
	tests := []struct {
		name, css, prop, quirks, standards string
	}{
		{"width", `#t{width:5px; width:10}`, "width", "10", "5px"},
		{"zero is a length", `#t{width:5px; width:0}`, "width", "0", "0"},
		{"line-height number", `#t{line-height:2px; line-height:3}`, "line-height", "3", "3"},
		{"margin shorthand", `#t{margin:1px; margin:2px 3}`, "margin-left", "3", "1px"},
		{"font-size", `#t{font-size:9px; font-size:12}`, "font-size", "12", "9px"},
		{"border width", `#t{border:1px solid; border:2 solid}`, "border-top-width", "2", "1px"},
		{
			"background-position", `#t{background-position:1px 2px; background-position:10 20}`,
			"background-position", "10 20", "1px 2px",
		},
		{
			"background-position layers", `#t{background-position:1px; background-position:0 0, 5 0}`,
			"background-position", "0 0, 5 0", "1px",
		},
		{"background-size", `#t{background-size:4px; background-size:30}`, "background-size", "30", "4px"},
		{
			"background shorthand", `#t{background-position:1px; background:url(a.png) 10 0}`,
			"background-position", "10 0", "1px",
		},
		{"inline", `#t{width:5px}`, "width", "5px", "5px"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			html := `<p id=t>`
			assert.Equal(t, tt.quirks, cascadeMode(t, tt.css, html, true)[tt.prop], "quirks")
			assert.Equal(t, tt.standards, cascadeMode(t, tt.css, html, false)[tt.prop], "standards")
		})
	}
	style := `<p id=t style="height:4px; height:8">`
	assert.Equal(t, "8", cascadeMode(t, "", style, true)["height"], "inline quirks")
	assert.Equal(t, "4px", cascadeMode(t, "", style, false)["height"], "inline standards")

	c := NewCascade() // a cascade whose mode is never set accepts both
	c.Add(Parse(`#t{width:10}`, Options{}), OriginAuthor)
	assert.Equal(t, "10", c.Compute(findID(t, dom.Parse(`<p id=t>`), "t")).strs()["width"], "mode unset")
}

func TestUnitlessPageDeclarationsByMode(t *testing.T) {
	for _, quirks := range []bool{true, false} {
		c := NewCascade()
		c.SetQuirks(quirks)
		c.Add(Parse(`@page{margin-top:1px; margin-top:20}`, Options{}), OriginAuthor)
		want := map[bool]string{true: "20", false: "1px"}[quirks]
		assert.Equal(t, want, c.Page()["margin-top"], "quirks %v", quirks)
	}
}

// In quirks mode QtWebKit reads a color written without '#' (three or six
// hex digits, or a number padded to six digits) as a hex color.
func TestHashlessColorsByMode(t *testing.T) {
	tests := []struct {
		name, css, prop, quirks, standards string
	}{
		{"ident", `#t{color:blue; color:ff0000}`, "color", "#ff0000", "blue"},
		{"short", `#t{color:blue; color:fc0}`, "color", "#fc0", "blue"},
		{"digits first", `#t{color:blue; color:00ff00}`, "color", "#00ff00", "blue"},
		{"number", `#t{color:blue; color:123456}`, "color", "#123456", "blue"},
		{"number padded", `#t{color:blue; color:123}`, "color", "#000123", "blue"},
		{
			"background-color", `#t{background-color:blue; background-color:abcdef}`,
			"background-color", "#abcdef", "blue",
		},
		{
			"border shorthand", `#t{border:1px solid blue; border:1px solid ff0000}`,
			"border-top-color", "#ff0000", "blue",
		},
		{"four digits", `#t{color:blue; color:abcd}`, "color", "blue", "blue"},
		{"not hex", `#t{color:blue; color:ffgg00}`, "color", "blue", "blue"},
		{"keyword stays", `#t{color:blue; color:red}`, "color", "red", "red"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			html := `<p id=t>`
			assert.Equal(t, tt.quirks, cascadeMode(t, tt.css, html, true)[tt.prop], "quirks")
			assert.Equal(t, tt.standards, cascadeMode(t, tt.css, html, false)[tt.prop], "standards")
		})
	}
}
