package svg

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An invalid paint-order keeps the inherited order, as a CSS parser drops
// the declaration; normal resets it.
func TestPaintOrderInvalidKeepsInherited(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg"><g paint-order="stroke">
  <path d="M0 0h5v5z" paint-order="bogus"/>
  <path d="M0 0h5v5z" paint-order="stroke bogus"/>
  <path d="M0 0h5v5z" paint-order="normal"/>
  <path d="M0 0h5v5z" paint-order="markers fill"/>
</g></svg>`)
	got := leaves(im)
	require.Len(t, got, 4)
	assert.True(t, got[0].strokeFirst, "bogus")
	assert.True(t, got[1].strokeFirst, "stroke bogus")
	assert.False(t, got[2].strokeFirst, "normal")
	assert.False(t, got[3].strokeFirst, "markers fill")
}

// A style sheet declaration whose paint does not parse is dropped, so an
// earlier rule for the element still applies.
func TestInvalidSheetPaintFallsBack(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg"><style>
.a{fill:#4682b4;stroke:#000} .a.b{fill:bogus;stroke:url(#g) junk}
</style><rect class="a b" width="5" height="5"/></svg>`)
	got := leaves(im)
	require.Len(t, got, 1)
	assert.InDelta(t, 0x46/255.0, got[0].fill.c.R, 1e-6, "fill")
	assert.InDelta(t, 1, got[0].stroke.c.A, 1e-6, "stroke")
}
