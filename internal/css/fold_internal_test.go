package css

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
)

func TestAttributeMatchingCase(t *testing.T) {
	tests := []struct {
		name, html, css, prop, want string
	}{
		{"lang folds", `<p id=t lang="EN-US">`, `[lang|=en]{color:red}`, "color", "red"},
		{"rel folds", `<p id=t rel="NoFollow">`, `[rel=nofollow]{width:1px}`, "width", "1px"},
		{"title does not fold", `<p id=t title="Ab">`, `[title=ab]{width:1px}`, "width", ""},
		{"i flag folds ASCII only", "<p id=t data-k=\"K\">", `[data-k="k" i]{height:2px}`, "height", ""},
		{"i flag folds ASCII", `<p id=t data-k="K">`, `[data-k="k" i]{height:2px}`, "height", "2px"},
		{"~= splits on ASCII space", "<p id=t class=\"a b\">", `[class~="a"]{color:red}`, "color", ""},
		{"~= agrees with class", "<p id=t class=\"a b\">", `.a{color:red}`, "color", ""},
		{"~= splits on tab", "<p id=t data-x=\"a\tb\">", `[data-x~="b"]{color:red}`, "color", "red"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, prop(computeT(t, tt.html, tt.css), tt.prop))
		})
	}
}

// In a quirks-mode document QtWebKit lower-cases class and id selectors and
// the element's own names, so they match ASCII case-insensitively.
func TestQuirksClassAndIDCase(t *testing.T) {
	const author = `.Total{color:red} #Main{width:1px} .Outer p{height:2px} DIV.Sum{margin-top:3px}` +
		` p:not(.Skip){padding-top:4px}`
	tests := []struct {
		name, html, prop, quirks, standards string
	}{
		{"class", `<p id=t class="total">`, "color", "red", ""},
		{"class in element", `<p id=t class="TOTAL">`, "color", "red", ""},
		{"ancestor class", `<div class=outer><p id=t>`, "height", "2px", ""},
		{"tag and class", `<div id=t class=sum>`, "margin-top", "3px", ""},
		{"not class", `<p id=t class=skip>`, "padding-top", "", "4px"},
		{"non-ASCII stays exact", "<p id=t class=\"İ\">", "color", "", ""},
	}
	run := func(t *testing.T, html, prop string, quirks bool) string {
		t.Helper()
		c := NewCascade()
		c.SetQuirks(quirks)
		c.Add(Parse(author, Options{}), OriginAuthor)
		return c.Compute(findID(t, dom.Parse(html), "t")).strs()[prop]
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.quirks, run(t, tt.html, tt.prop, true), "quirks")
			assert.Equal(t, tt.standards, run(t, tt.html, tt.prop, false), "standards")
		})
	}
	c := NewCascade()
	c.SetQuirks(true)
	c.Add(Parse(author, Options{}), OriginAuthor)
	assert.Equal(t, "1px", c.Compute(findID(t, dom.Parse(`<p id=MAIN>`), "MAIN")).strs()["width"], "id")

	long := `<p id=t class="` + strings.Repeat("x ", manyClassBytes) + `TOTAL">`
	assert.Equal(t, "red", run(t, long, "color", true), "long class list")
}
