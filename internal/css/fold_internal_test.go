package css

import (
	"testing"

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
