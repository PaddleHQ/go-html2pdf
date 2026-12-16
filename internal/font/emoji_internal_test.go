package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmojiPresentation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		r, next rune
		want    bool
	}{
		{"emoji presentation by default", 0x1F600, 0, true},
		{"text selector", 0x1F600, 0xFE0E, false},
		{"text default", 0x2764, 0, false},
		{"emoji selector", 0x2764, 0xFE0F, true},
		{"digit with emoji selector", '1', 0xFE0F, true},
		{"digit with keycap", '1', 0x20E3, true},
		{"letter with emoji selector", 'a', 0xFE0F, false},
		{"hash alone", '#', 0, false},
		{"flag letter", 0x1F1EC, 0, true},
		{"modifier", 0x1F3FB, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, EmojiPresentation(tc.r, tc.next))
		})
	}
}

func TestEmojiContinues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prev, r rune
		want    bool
	}{
		{"emoji selector", 'a', 0xFE0F, true},
		{"text selector", 'a', 0xFE0E, true},
		{"joiner", 'a', 0x200D, true},
		{"keycap", '1', 0x20E3, true},
		{"modifier", 0x1F44D, 0x1F3FB, true},
		{"tag", 0x1F3F4, 0xE0067, true},
		{"cancel tag", 0xE0067, 0xE007F, true},
		{"pictograph after joiner", 0x200D, 0x1F384, true},
		{"heart after joiner", 0x200D, 0x2764, true},
		{"second regional indicator", 0x1F1EC, 0x1F1E7, true},
		{"regional indicator after text", 'a', 0x1F1E7, false},
		{"letter after letter", 'b', 'a', false},
		{"pictograph after text", 'a', 0x1F384, false},
		{"letter after joiner", 0x200D, 'a', false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, EmojiContinues(tc.prev, tc.r))
		})
	}
}

func TestEmojiJoiner(t *testing.T) {
	assert.True(t, EmojiJoiner(0xFE0F))
	assert.True(t, EmojiJoiner(0x200D))
	assert.True(t, EmojiJoiner(0xFE0E))
	for _, r := range []rune{0x20E3, 'a', 0x1F600, 0} {
		assert.False(t, EmojiJoiner(r), "%U", r)
	}
}

func TestIsEmojiSequenceChar(t *testing.T) {
	for _, r := range []rune{0x200D, 0x20E3, 0xFE0F, 0xFE0E, 0x1F3FB, 0x1F3FF, 0xE0067, 0x1F1EC} {
		assert.True(t, isEmojiSequenceChar(r), "%U", r)
		assert.True(t, needsShaping(r), "%U", r)
	}
	for _, r := range []rune{'a', 0x1F600, 0x1F3FA, 0x1F400} {
		assert.False(t, isEmojiSequenceChar(r), "%U", r)
	}
}

// emojiCollection has the color fixture and a monochrome font that draws
// U+1F600 and A to D.
func emojiCollection(t testing.TB) (c *Collection, noto, mono *Face) {
	t.Helper()
	c, noto = colorCollection(t)
	require.NoError(t, c.AddData(testFont(12, "Mono", false, false), "Mono", 400, false))
	mono = c.Match([]string{"Mono"}, 400, false)
	require.Equal(t, "Mono", mono.Family())
	require.True(t, mono.Has(0x1F600))
	require.False(t, mono.HasColorGlyphs())
	return c, noto, mono
}

func TestEmojiFallback(t *testing.T) {
	c, noto, _ := emojiCollection(t)
	assert.Same(t, noto, c.EmojiFallback(0x1F600, 400, false))
	assert.Same(t, noto, c.EmojiFallback(0x1F600, 400, false), "cached")
	assert.Nil(t, c.EmojiFallback('A', 400, false), "only a color font counts, and the monochrome one has A")
}

func TestEmojiFaceFor(t *testing.T) {
	c, noto, mono := emojiCollection(t)

	t.Run("generic family skipped", func(t *testing.T) {
		assert.Same(t, noto, c.Select([]string{"sans-serif"}, 400, false).EmojiFaceFor(0x1F600, 0))
	})
	t.Run("named family wins", func(t *testing.T) {
		assert.Same(t, mono, c.Select([]string{"Mono"}, 400, false).EmojiFaceFor(0x1F600, 0))
	})
	t.Run("named family before a generic one", func(t *testing.T) {
		assert.Same(t, mono, c.Select([]string{"sans-serif", "Mono"}, 400, false).EmojiFaceFor(0x1F600, 0))
	})
	t.Run("named family without the rest of the sequence", func(t *testing.T) {
		sel := c.Select([]string{"Mono"}, 400, false)
		assert.Same(t, noto, sel.EmojiFaceFor(0x1F600, 0x200D), "joiner")
		assert.Same(t, noto, sel.EmojiFaceFor(0x1F600, 0x1F3FB), "modifier")
		assert.Same(t, noto, sel.EmojiFaceFor(0x1F600, 0xFE0F), "selector")
	})
	t.Run("a next that does not continue is ignored", func(t *testing.T) {
		assert.Same(t, mono, c.Select([]string{"Mono"}, 400, false).EmojiFaceFor(0x1F600, 'A'))
	})
	t.Run("named color family needs no glyph for a joiner", func(t *testing.T) {
		sel := c.Select([]string{"Noto Color Emoji", "Mono"}, 400, false)
		require.False(t, noto.Has(0xFE0F), "the fixture has no U+FE0F")
		assert.Same(t, noto, sel.EmojiFaceFor(0x1F600, 0xFE0F))
	})
	t.Run("named family with the whole sequence", func(t *testing.T) {
		sel := c.Select([]string{"Noto Color Emoji"}, 400, false)
		assert.Same(t, noto, sel.EmojiFaceFor(0x1F44D, 0x1F3FD))
	})
	t.Run("no color font", func(t *testing.T) {
		only := NewEmptyCollection()
		require.NoError(t, only.AddData(testFont(12, "Mono", false, false), "Mono", 400, false))
		got := only.Select([]string{"sans-serif"}, 400, false).EmojiFaceFor(0x1F600, 0)
		assert.NotNil(t, got, "FaceFor decides")
		assert.False(t, got.HasColorGlyphs())
	})
	t.Run("cached", func(t *testing.T) {
		sel := c.Select([]string{"sans-serif"}, 400, false)
		first := sel.EmojiFaceFor(0x1F600, 0)
		assert.Same(t, first, sel.EmojiFaceFor(0x1F600, 0))
	})
}

func TestFaceForUnchangedByEmojiFallback(t *testing.T) {
	c, _, mono := emojiCollection(t)
	sel := c.Select([]string{"Mono"}, 400, false)
	assert.Same(t, mono, sel.FaceFor('A'))
	assert.Same(t, mono, sel.FaceFor(0x1F600), "plain FaceFor keeps the named family")
	assert.Equal(t, "Mono", c.Select([]string{"Mono", "Noto Color Emoji"}, 400, false).FaceFor('B').Family())
}
