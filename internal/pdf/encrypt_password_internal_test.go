package pdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPDFDocPassword(t *testing.T) {
	// Every PDFDocEncoding character encodes, including the accents at
	// 0x18-0x1F and the punctuation at 0x80-0x9E.
	got, err := pdfDocPassword("a\t˘˜•‰ﬁž€¡ÿ")
	require.NoError(t, err)
	assert.Equal(t, []byte{'a', '\t', 0x18, 0x1F, 0x80, 0x8B, 0x93, 0x9E, 0xA0, 0xA1, 0xFF}, got)

	for _, r := range []rune{0x01, 0x7F, 0x80, 0x9F, 0xAD, 0x100, '✓'} {
		_, err := pdfDocPassword(string(r))
		assert.ErrorIs(t, err, errPasswordEncoding, "%U", r)
	}
}
