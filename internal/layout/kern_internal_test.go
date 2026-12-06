package layout

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKerningStyle(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	for _, tc := range []struct {
		parent, decl map[string]string
		want         bool
	}{
		{nil, nil, false},
		{nil, map[string]string{"text-rendering": "optimizeLegibility"}, true},
		{nil, map[string]string{"text-rendering": "geometricprecision"}, true},
		{nil, map[string]string{"text-rendering": "optimizeSpeed"}, false},
		{nil, map[string]string{"text-rendering": "auto"}, false},
		{nil, map[string]string{"font-kerning": "normal"}, true},
		{nil, map[string]string{"font-kerning": "auto"}, false},
		{nil, map[string]string{"font-kerning": "none", "text-rendering": "optimizeLegibility"}, false},
		{nil, map[string]string{"font-kerning": "auto", "text-rendering": "optimizeLegibility"}, true},
		// both inherit
		{map[string]string{"text-rendering": "optimizeLegibility"}, nil, true},
		{map[string]string{"text-rendering": "optimizeLegibility"}, map[string]string{"font-kerning": "none"}, false},
		{map[string]string{"font-kerning": "none"}, map[string]string{"text-rendering": "optimizeLegibility"}, false},
		{map[string]string{"font-kerning": "normal"}, map[string]string{"text-rendering": "optimizeSpeed"}, true},
		{map[string]string{"font-kerning": "none"}, map[string]string{"font-kerning": "inherit"}, false},
	} {
		p := c.computeStyle(cascaded(tc.parent), root)
		assert.Equal(t, tc.want, c.computeStyle(cascaded(tc.decl), p).Kerning(), "parent %v, element %v", tc.parent, tc.decl)
	}
	// -webkit-font-kerning is an alias
	d := css.ParseDeclarations("-webkit-font-kerning: normal", "")
	require.Len(t, d, 1, "-webkit-font-kerning parsed as %+v", d)
	assert.Equal(t, "font-kerning", d[0].Name)
}

func TestWebkitTextAlign(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	for _, tc := range []struct {
		decl      string
		align     TextAlign
		blockWide bool
	}{
		{"-webkit-center", alignCenter, true},
		{"-webkit-left", alignLeft, true},
		{"-webkit-right", alignRight, true},
		{"center", alignCenter, false},
	} {
		p := c.computeStyle(cascaded(map[string]string{"text-align": tc.decl}), root)
		assert.Equal(t, tc.align, p.TextAlign, "text-align: %s", tc.decl)
		assert.Equal(t, tc.blockWide, p.WebkitAlign, "text-align: %s", tc.decl)
		child := c.computeStyle(nil, p)
		assert.Equal(t, tc.blockWide, child.WebkitAlign, "inherited text-align: %s", tc.decl)
	}
}

// cascaded returns the cascade result with the declarations m, or nil for
// a nil m.
func cascaded(m map[string]string) *css.Computed {
	if m == nil {
		return nil
	}
	return &css.Computed{Decls: m}
}
