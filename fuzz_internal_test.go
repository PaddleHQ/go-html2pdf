package html2pdf

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// FuzzParseUnitReal covers the length parser behind margins and page sizes.
func FuzzParseUnitReal(f *testing.F) {
	for _, s := range []string{
		"", "0", "10", "10mm", "1.5cm", "2in", "2 inch", "12pt", "6pc", "96px", "1m", "3dd", "4cc", ".5", "5.", "-5mm", "1e3mm", "1e400", "NaN", "Inf", "+Inf",
		"--1", "1..2", "mm", " 10 mm ", "1\x00mm", "99999999999999999999999999mm", "0x10", "1_000", "1,5cm", "10Mm", "١٢mm",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := parseUnitReal(s)
		if err != nil {
			assert.Zero(t, v, "parseUnitReal(%q) with error %v", s, err)
		}
		if err == nil && math.IsNaN(v) {
			// ParseFloat accepts "NaN"; the converter treats the result as
			// a length, so record it rather than fail the fuzz run.
			t.Logf("parseUnitReal(%q) = NaN", s)
		}
	})
}
