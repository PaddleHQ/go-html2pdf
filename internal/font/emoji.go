package font

import "unicode"

//go:generate go run emojigen.go -o emoji_tables.go

// The characters that shape an emoji's presentation or join emoji into one.
const (
	textPresentation  = '︎'
	emojiPresentation = '️'
	zeroWidthJoiner   = '‍'
	combiningKeycap   = '⃣'
)

// EmojiPresentation reports whether r, followed by next, draws as an emoji
// rather than as text: by default for a character whose Emoji_Presentation
// property is Yes, unless U+FE0E asks for text, and for another emoji when
// U+FE0F or a keycap follows it.
func EmojiPresentation(r, next rune) bool {
	if unicode.Is(emojiPresentationTable, r) {
		return next != textPresentation
	}
	return (next == emojiPresentation || next == combiningKeycap) && unicode.Is(emojiTable, r)
}

// EmojiContinues reports whether r continues the emoji sequence that prev
// ends, so that it is drawn in the same face for shaping to join them: a
// variation selector, joiner, keycap, skin-tone modifier or tag character,
// a pictograph after a joiner, or the second letter of a flag.
func EmojiContinues(prev, r rune) bool {
	switch {
	case r == emojiPresentation || r == textPresentation || r == zeroWidthJoiner || r == combiningKeycap,
		isEmojiModifier(r), isTagChar(r):
		return true
	case prev == zeroWidthJoiner:
		return unicode.Is(extendedPictographicTable, r)
	}
	return isRegionalIndicator(prev) && isRegionalIndicator(r)
}

// EmojiJoiner reports whether r is a presentation selector or a zero-width
// joiner: invisible characters of an emoji sequence, which stay in its face
// even when the font has no glyph for them, as shaping hides them (see
// needsShaping).
func EmojiJoiner(r rune) bool {
	return r == emojiPresentation || r == textPresentation || r == zeroWidthJoiner
}

// isEmojiSequenceChar reports whether r only appears inside an emoji
// sequence, so that a word holding it is shaped for the font's ligatures.
func isEmojiSequenceChar(r rune) bool {
	return EmojiJoiner(r) || r == combiningKeycap ||
		isEmojiModifier(r) || isTagChar(r) || isRegionalIndicator(r)
}

func isEmojiModifier(r rune) bool     { return r >= 0x1F3FB && r <= 0x1F3FF }
func isTagChar(r rune) bool           { return r >= 0xE0020 && r <= 0xE007F }
func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }
