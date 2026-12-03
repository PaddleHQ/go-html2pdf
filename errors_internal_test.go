package html2pdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The error values below wrap unexported sentinels; their text is what
// callers see and must stay as it is.
func TestErrorText(t *testing.T) {
	errOf := func(_ any, err error) error { return err }
	errOf3 := func(_, _ any, err error) error { return err }
	for _, c := range []struct {
		name     string
		err      error
		sentinel error
		text     string
	}{
		{"length", errOf(parseUnitReal(" -1 ")), errInvalidLength, `invalid length "-1"`},
		{"unit", errOf(parseUnitReal("3furlong")), errUnknownUnit, `unknown unit in "3furlong"`},
		{
			"page size", errOf3(pageGeometry(&globalOptions{PageSize: "A11"})), errUnknownPageSize,
			`html2pdf: invalid option PageSize: unknown page size "A11"`,
		},
		{
			"orientation", errOf3(pageGeometry(&globalOptions{Orientation: "sideways"})), errUnknownOrientation,
			`html2pdf: invalid option Orientation: unknown orientation "sideways"`,
		},
		{
			"invalid page size", errOf3(pageGeometry(&globalOptions{PageWidth: "0", PageHeight: "297mm"})), errInvalidPageSize,
			"html2pdf: invalid option PageWidth and PageHeight: invalid page size 0x842",
		},
		{
			"page width", errOf3(pageGeometry(&globalOptions{PageWidth: "x", PageHeight: "1cm"})), errInvalidLength,
			`html2pdf: invalid option PageWidth: invalid length "x"`,
		},
		{
			"page height", errOf3(pageGeometry(&globalOptions{PageWidth: "1cm", PageHeight: "1q"})), errUnknownUnit,
			`html2pdf: invalid option PageHeight: unknown unit in "1q"`,
		},
		{"data URL", decodeDataURL("data:text/plain").err, errMalformedDataURL, "malformed data URL"},
	} {
		assert.EqualError(t, c.err, c.text, c.name)
		assert.ErrorIs(t, c.err, c.sentinel, c.name)
		if c.name != "length" && c.name != "unit" {
			assert.ErrorIs(t, c.err, ErrInvalidOption, c.name)
		}
	}
}

// Options are checked when they are given, not when the document is
// converted.
func TestInvalidOptionsAreReportedEagerly(t *testing.T) {
	d := New(PageSize("letter"), Orientation("LANDSCAPE"), PageWidth("10cm"), PageHeight("4in"))
	assert.NoError(t, d.Err())

	d = New(PageSize("A11"), Orientation("sideways"), PageWidth("1e400"), PageHeight("NaN"))
	err := d.Err()
	assert.ErrorIs(t, err, ErrInvalidOption)
	for _, want := range []error{errUnknownPageSize, errUnknownOrientation, errInvalidLength} {
		assert.ErrorIs(t, err, want)
	}
	assert.ErrorContains(t, err, "PageHeight")
}
