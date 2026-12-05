package html2pdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGeometry(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{{"10", 10 * mm}, {"10mm", 10 * mm}, {"2cm", 20 * mm}, {"1in", 72}, {"36pt", 36}, {"0", 0}, {"1.5 in", 108}}
	for _, c := range cases {
		got, err := parseUnitReal(c.in)
		if assert.NoError(t, err, "parseUnitReal(%q)", c.in) {
			assert.InDelta(t, c.want, got, 1e-6, "parseUnitReal(%q)", c.in)
		}
	}
	_, err := parseUnitReal("abc")
	assert.Error(t, err, "bad length")
	w, h, err := pageGeometry(&globalOptions{})
	assert.NoError(t, err)
	assert.Equal(t, 595, int(w+0.5), "default page width")
	assert.Equal(t, 842, int(h+0.5), "default page height")
	w, h, _ = pageGeometry(&globalOptions{PageSize: "Letter", Orientation: "Landscape"})
	assert.Equal(t, 792, int(w+0.5), "letter landscape width")
	assert.Equal(t, 612, int(h+0.5), "letter landscape height")
	w, h, _ = pageGeometry(&globalOptions{PageWidth: "100", PageHeight: "50mm"})
	assert.Equal(t, 100, int(w/mm+0.5), "custom width")
	assert.Equal(t, 50, int(h/mm+0.5), "custom height")
	_, _, err = pageGeometry(&globalOptions{PageSize: "Nope"})
	assert.Error(t, err, "unknown size")
}

// Qt keeps the paper rectangle in whole points, so wkhtmltopdf writes A4 as
// 595 x 842 and lays it out at that size.
func TestPageGeometryWholePoints(t *testing.T) {
	w, h, err := pageGeometry(&globalOptions{})
	assert.NoError(t, err)
	assert.Equal(t, [2]float64{595, 842}, [2]float64{w, h}, "A4")
	w, h, err = pageGeometry(&globalOptions{PageWidth: "100mm", PageHeight: "50.3mm"})
	assert.NoError(t, err)
	assert.Equal(t, [2]float64{283, 143}, [2]float64{w, h}, "custom")
}
