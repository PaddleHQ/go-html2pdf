package svg

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/bidi"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// visual returns the runes of a shaped, levelled text in visual order.
func visual(runes []rune, levels, para []uint8) string {
	line := bidi.LineLevels(runes, levels, para[0])
	var sb strings.Builder
	for _, i := range bidi.VisualOrder(line) {
		sb.WriteRune(runes[i])
	}
	return sb.String()
}

func TestShapeLevelsHebrewIsReversed(t *testing.T) {
	runes, levels, para, _ := shapeLevels([]rune("שלום abc"), bidi.LTR, nil)
	assert.Equal(t, "םולש abc", visual(runes, levels, para))
}

func TestShapeLevelsArabicIsJoined(t *testing.T) {
	in := []rune("كتب")
	runes, levels, para, from := shapeLevels(in, bidi.LTR, nil)
	require.Len(t, runes, len(in), "shaped runes")
	for i, r := range runes {
		assert.GreaterOrEqual(t, r, rune(0xFB50), "rune %d is a presentation form", i)
		assert.NotEqual(t, in[i], r, "rune %d is shaped", i)
		assert.Equal(t, i, from[i], "rune %d source", i)
	}
	assert.NotEqual(t, runes[0], runes[1], "initial and medial forms differ")
	assert.Equal(t, string([]rune{runes[2], runes[1], runes[0]}), visual(runes, levels, para), "right to left order")
}

func TestTextHebrewIsReordered(t *testing.T) {
	im := mustParse(t, `<svg width="200" height="50"><text x="10" y="30" font-size="10">שלום abc</text></svg>`)
	var sb strings.Builder
	for _, l := range textLeaves(im) {
		sb.WriteString(l.text)
	}
	assert.Equal(t, "םולש abc", sb.String(), "visual order")
}

func TestTextAnchorMirrorsForRTL(t *testing.T) {
	width := textWidth(font.Standard("Helvetica"), 10, "abc", 0)
	for anchor, want := range map[string]float64{"start": 100 - width, "end": 100, "middle": 100 - width/2} {
		im := mustParse(t, `<svg width="200" height="50"><text x="100" y="30" font-size="10" direction="rtl" text-anchor="`+anchor+`">abc</text></svg>`)
		got := textLeaves(im)
		require.Len(t, got, 1, "text runs for anchor %s", anchor)
		assert.InDelta(t, want, got[0].x, 1e-6, "x for anchor %s", anchor)
	}
}
