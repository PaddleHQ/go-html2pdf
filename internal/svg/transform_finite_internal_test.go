package svg

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
)

// An overflowing prefix is rejected even when a later function is invalid.
func TestTransformOverflowBeforeInvalid(t *testing.T) {
	m, ok := parseTransform("scale(1e200) scale(1e200) bogus(1)")
	assert.False(t, ok)
	assert.Equal(t, pdf.Identity, m)
	m, ok = parseTransform("scale(2) bogus(1)")
	assert.True(t, ok)
	assert.InDelta(t, 2, m[0], 1e-9)
}
