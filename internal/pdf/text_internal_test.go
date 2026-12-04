package pdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToUnicodeShapedArabic(t *testing.T) {
	// Glyphs drawn for the presentation forms bidi.Shape substitutes copy as
	// the base letters, and the lam-alef ligature as lam and alef.
	f := &fontRes{used: map[uint16]rune{1: 0xFE91, 2: 0xFEFB, 3: 0x0628, 4: 'A', 5: 0x1F600}}
	cmap := string(f.toUnicode([]int{1, 2, 3, 4, 5}))
	for _, want := range []string{"<0001> <0628>\n", "<0002> <06440627>\n", "<0003> <0628>\n", "<0004> <0041>\n", "<0005> <D83DDE00>\n"} {
		assert.Contains(t, cmap, want)
	}
}
