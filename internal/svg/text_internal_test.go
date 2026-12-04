package svg

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/bidi"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// visual returns the runes of a shaped, leveled text in visual order.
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

// bolder and lighter step from the parent weight, so bolder from 300 is a
// regular 400 and lighter from 900 is a bold 700.
func TestFontWeightIsRelative(t *testing.T) {
	t.Parallel()
	im := mustParse(t, `<svg width="200" height="200" font-size="10">
  <text y="10" font-weight="300">a</text>
  <text y="20" font-weight="600">b</text>
  <text y="30">c<tspan font-weight="bolder">d</tspan></text>
  <text y="40" font-weight="300"><tspan font-weight="bolder">e</tspan></text>
  <text y="50" font-weight="bold"><tspan font-weight="lighter">f</tspan></text>
  <text y="60" font-weight="900"><tspan font-weight="lighter">g</tspan></text>
</svg>`)
	want := map[string]bool{"a": false, "b": true, "c": false, "d": true, "e": false, "f": false, "g": true}
	got := map[string]bool{}
	for _, l := range textLeaves(im) {
		got[l.text] = l.face.Bold()
	}
	assert.Equal(t, want, got)
}

func TestTextWithOverflowingGeometryIsDropped(t *testing.T) {
	im := mustParse(t, `<svg width="200" height="50">`+
		`<text x="1e308" font-size="1e308" letter-spacing="1e308">ab</text><text y="10">ok</text></svg>`)
	got := textLeaves(im)
	require.Len(t, got, 1, "only the finite run")
	assert.Equal(t, "ok", got[0].text)
}
