package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGenericFamiliesLikeQtWebKit checks family matching with installed
// fonts against wkhtmltopdf with DejaVu and Lato installed: a generic name
// asks for one family (serif Times, sans-serif Helvetica, monospace Courier
// New), drawn only if it or a metric-compatible alias is installed, and an
// absent family is passed over. A list with nothing available is drawn
// with Times, else the default sans.
func TestGenericFamiliesLikeQtWebKit(t *testing.T) {
	c := NewEmptyCollection()
	for _, fam := range []string{"DejaVu Sans", "DejaVu Serif", "DejaVu Sans Mono", "Lato"} {
		require.NoError(t, c.AddData(testFont(4, fam, false, false), "", 400, false))
	}
	family := func(families ...string) string {
		s := c.Select(families, 400, false)
		assert.Equal(t, s.Primary(), s.FaceFor('A'), "%v: A drawn by another face", families)
		return s.Primary().Family()
	}
	assert.Equal(t, "DejaVu Sans", family("serif"))
	assert.Equal(t, "DejaVu Sans", family("monospace"))
	assert.Equal(t, "DejaVu Sans", family("sans-serif"))
	assert.Equal(t, "DejaVu Sans", family("cursive"))
	assert.Equal(t, "DejaVu Sans", family("system-ui"))
	assert.Equal(t, "DejaVu Sans", family("Times New Roman"))
	assert.Equal(t, "Lato", family("serif", "Lato"))
	assert.Equal(t, "Lato", family("Times", "Lato"))
	assert.Equal(t, "Lato", family("Arial", "Lato"))
	assert.Equal(t, "DejaVu Serif", family("DejaVu Serif", "Lato"))

	require.NoError(t, c.AddData(testFont(4, "Times", false, false), "", 400, false))
	assert.Equal(t, "Times", family("serif"))
	assert.Equal(t, "Times", family("Times New Roman"))
	assert.Equal(t, "Times", family("No Such Family"))
	assert.Equal(t, "Times", family("cursive"))
	assert.Equal(t, "DejaVu Sans", family("sans-serif", "DejaVu Sans"))

	// Without installed fonts, the standard fonts stand in as before.
	assert.Equal(t, "Times-Roman", NewEmptyCollection().Match([]string{"serif"}, 400, false).PostScriptName())
	assert.Equal(t, "Times-Roman", NewEmptyCollection().Match([]string{"Times", "Lato"}, 400, false).PostScriptName())
}
