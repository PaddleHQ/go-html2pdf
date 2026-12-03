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
		{"length", errOf(parseUnitReal(" 1x2 ")), errInvalidLength, `html2pdf: invalid length "1x2"`},
		{"unit", errOf(parseUnitReal("3furlong")), errUnknownUnit, `html2pdf: unknown unit in "3furlong"`},
		{"page size", errOf3(pageGeometry(&globalOptions{PageSize: "A11"})), errUnknownPageSize, `html2pdf: unknown page size "A11"`},
		{
			"orientation", errOf3(pageGeometry(&globalOptions{Orientation: "sideways"})), errUnknownOrientation,
			`html2pdf: unknown orientation "sideways"`,
		},
		{"invalid page size", errOf3(pageGeometry(&globalOptions{PageWidth: "0"})), errInvalidPageSize, "html2pdf: invalid page size 0x841.8897637795275"},
	} {
		assert.EqualError(t, c.err, c.text, c.name)
		assert.ErrorIs(t, c.err, c.sentinel, c.name)
	}
}
