package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStripHinting(t *testing.T) {
	// A simple glyph with one contour: header, endPtsOfContours, 3 bytes
	// of instructions, then one flag and two one-byte coordinates.
	simple := []byte{0, 1, 0, 0, 0, 0, 0, 10, 0, 10, 0, 0, 0, 3, 0xB0, 0x01, 0x2F, 0x37, 5, 5}
	assert.Equal(t, []byte{0, 1, 0, 0, 0, 0, 0, 10, 0, 10, 0, 0, 0, 0, 0x37, 5, 5}, stripHinting(simple))

	// A composite of two components, byte arguments, the last with
	// WE_HAVE_INSTRUCTIONS and 2 bytes of instructions after it.
	composite := []byte{
		0xFF, 0xFF, 0, 0, 0, 0, 0, 10, 0, 10,
		0x00, moreComponents, 0, 1, 0, 0,
		0x01, 0x00, 0, 2, 3, 4,
		0, 2, 0xB0, 0x01,
	}
	assert.Equal(t, []byte{
		0xFF, 0xFF, 0, 0, 0, 0, 0, 10, 0, 10,
		0x00, moreComponents, 0, 1, 0, 0,
		0x00, 0x00, 0, 2, 3, 4,
	}, stripHinting(composite))

	// Unhinted and malformed glyphs are returned as they are.
	unhinted := []byte{0, 1, 0, 0, 0, 0, 0, 10, 0, 10, 0, 0, 0, 0, 0x37, 5, 5}
	assert.Equal(t, unhinted, stripHinting(unhinted))
	tooLong := []byte{0, 1, 0, 0, 0, 0, 0, 10, 0, 10, 0, 0, 0, 9, 0xB0}
	assert.Equal(t, tooLong, stripHinting(tooLong))
	truncated := []byte{0xFF, 0xFF, 0, 0, 0, 0, 0, 10, 0, 10, 0x00, moreComponents, 0, 1}
	assert.Equal(t, truncated, stripHinting(truncated))
	cut := []byte{0xFF, 0xFF, 0, 0, 0, 0, 0, 10, 0, 10, 0x00, argsAreWords, 0, 1, 0}
	assert.Equal(t, cut, stripHinting(cut))
	shortSimple := []byte{0, 5, 0, 0, 0, 0, 0, 10, 0, 10, 0, 0}
	assert.Equal(t, shortSimple, stripHinting(shortSimple))
}
