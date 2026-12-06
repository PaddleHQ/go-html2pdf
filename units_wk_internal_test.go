package html2pdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parseUnitReal takes what wkhtmltopdf's --page-width takes, probed with
// wkhtmltopdf 0.12.6: long unit names, but no sign, exponent or space.
func TestUnitRealLikeWkhtmltopdf(t *testing.T) {
	for in, want := range map[string]float64{
		"10millimeter": 10 * mm, "2centimeter": 20 * mm, "0.1meter": 100 * mm, "1.mm": mm, ".5cm": 5 * mm,
		"100MM": 100 * mm, "100didot": 37.5 * mm, "2cicero": 9 * mm, "10pica": 120, "100pixel": 75,
	} {
		got, err := parseUnitReal(in)
		if assert.NoError(t, err, in) {
			assert.InDelta(t, want, got, 1e-9, in)
		}
	}
	for _, in := range []string{"1e3mm", "-5mm", "+5mm", "10 mm", "10dd", "10cc", "10q", ".", "mm"} {
		_, err := parseUnitReal(in)
		assert.Error(t, err, in)
	}
}

// As in wkhtmltopdf, PageWidth or PageHeight alone leaves the page size.
func TestLonePageDimensionIgnored(t *testing.T) {
	for _, g := range []*globalOptions{{PageWidth: "100mm"}, {PageHeight: "100mm"}} {
		w, h, err := pageGeometry(g)
		require.NoError(t, err)
		assert.Equal(t, [2]float64{595, 842}, [2]float64{w, h})
	}
	w, h, err := pageGeometry(&globalOptions{PageWidth: "100mm", PageHeight: "200mm"})
	require.NoError(t, err)
	assert.Equal(t, [2]float64{283, 567}, [2]float64{w, h})
}
