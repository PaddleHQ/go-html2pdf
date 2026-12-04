package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFontWeight(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	assert.Equal(t, 400, root.FontWeight())
	assert.Equal(t, 400, (&Style{}).FontWeight(), "zero Style")
	for _, tc := range []struct {
		parent, decl string
		want         int
	}{
		{"", "normal", 400},
		{"", "bold", 700},
		{"", "300", 300},
		{"", "550", 550},
		{"", "calc(250 * 2)", 500},
		{"", "0", 400},
		{"", "1001", 400},
		{"", "heavy", 400},
		{"300", "bolder", 400},
		{"400", "bolder", 700},
		{"700", "bolder", 900},
		{"700", "lighter", 400},
		{"500", "lighter", 100},
		{"800", "inherit", 800},
		{"800", "", 800},
	} {
		p := root
		if tc.parent != "" {
			p = c.computeStyle(cascaded(map[string]string{"font-weight": tc.parent}), root)
		}
		var decl map[string]string
		if tc.decl != "" {
			decl = map[string]string{"font-weight": tc.decl}
		}
		got := c.computeStyle(cascaded(decl), p).FontWeight()
		assert.Equal(t, tc.want, got, "font-weight %q under %q", tc.decl, tc.parent)
	}
}
