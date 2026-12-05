package css

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// QtWebKit maps a list's type attribute per tag: ol takes only the
// case-sensitive numbering letters, ul any keyword, li both.
func TestListTypeHintPerTag(t *testing.T) {
	tests := []struct{ html, want string }{
		{`<ul id=t type=SQUARE>`, "square"},
		{`<ul id=t type=a>`, "disc"},
		{`<ul id=t type=banana>`, "disc"},
		{`<ol id=t type=square>`, "decimal"},
		{`<ol id=t type=a>`, "lower-alpha"},
		{`<ol id=t type=A>`, "upper-alpha"},
		{`<ol id=t type=I>`, "upper-roman"},
		{`<ul><li id=t type=Disc>`, "disc"},
		{`<ol><li id=t type=a>`, "lower-alpha"},
		{`<ol><li id=t type=A>`, "upper-alpha"},
		{`<ol><li id=t type=Lower-Greek>`, "lower-greek"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, prop(computeT(t, tt.html, ""), "list-style-type"), "%s", tt.html)
	}
}

// QtWebKit reads one trailing dot after the digits, but not a second one.
func TestDimAttrTrailingDot(t *testing.T) {
	tests := []struct{ in, want string }{
		{"300.", "300px"},
		{"50.%", "50%"},
		{"300.5", "300.5px"},
		{"300.5.", ""},
		{"1..", ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, dimAttr(tt.in), "dimAttr(%q)", tt.in)
	}
	assert.Equal(t, "300px", prop(computeT(t, `<img id=t width="300.">`, ""), "width"))
}
