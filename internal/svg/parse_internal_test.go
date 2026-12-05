package svg

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-6*max(1, math.Abs(b)) }

func TestParseNumbers(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []float64
	}{
		{"1.5.5-2e-3", []float64{1.5, 0.5, -0.002}},
		{"10,20 30", []float64{10, 20, 30}},
		{" \n-.5+.5 1e2,1E+1 ", []float64{-0.5, 0.5, 100, 10}},
		{"3. 4", []float64{3, 4}},
		{"0 0 24 24", []float64{0, 0, 24, 24}},
		{"1 2 x 3", []float64{1, 2}},
		{"1,,2", []float64{1}},
		{"1e", []float64{1}},
		{"1e999 2", nil},
		{".", nil},
		{"", nil},
	} {
		assert.Equal(t, tc.want, parseNumbers(tc.in), "parseNumbers(%q)", tc.in)
	}
	for _, bad := range []string{"", "abc", "1 2", "1px", "--1", "NaN", "Inf", "0x10"} {
		v, ok := parseNumber(bad)
		assert.False(t, ok, "parseNumber(%q) = %v", bad, v)
	}
	for _, tc := range []struct {
		in   string
		want float64
	}{{"0.5", 0.5}, {"50%", 0.5}, {"150%", 1}, {"-1", 0}, {" 1 ", 1}} {
		got, ok := parseFraction(tc.in)
		assert.True(t, ok, "parseFraction(%q)", tc.in)
		assert.InDelta(t, tc.want, got, 1e-9, "parseFraction(%q)", tc.in)
	}
	_, ok := parseFraction("1px")
	assert.False(t, ok, "parseFraction accepted a length")
}

func TestParseLength(t *testing.T) {
	base := lengthBase{em: 10, rem: 16, vw: 300, vh: 400}
	for _, tc := range []struct {
		in   string
		want float64 // resolved with 100% = 200 and base
		ok   bool
	}{
		{"10", 10, true},
		{"10px", 10, true},
		{" 12pt ", 16, true},
		{"1in", 96, true},
		{"2.54cm", 96, true},
		{"25.4mm", 96, true},
		{"1pc", 16, true},
		{"50%", 100, true},
		{"2em", 20, true},
		{"2ex", 10, true},
		{"2ch", 10, true},
		{"2rem", 32, true},
		{"2REM", 32, true},
		{"10vw", 30, true},
		{"10vh", 40, true},
		{"10vmin", 30, true},
		{"10vmax", 40, true},
		{"1q", 96 / 101.6, true},
		{"1e1", 10, true},
		{"1E1PX", 10, true},
		{"-5", -5, true},
		{".5em", 5, true},
		{"", 0, false},
		{"px", 0, false},
		{"10 px", 0, false},
		{"10furlongs", 0, false},
		{"auto", 0, false},
	} {
		l, ok := parseLength(tc.in)
		assert.Equal(t, tc.ok, ok, "parseLength(%q) ok", tc.in)
		if ok {
			got := l.resolve(200, base)
			assert.True(t, near(got, tc.want), "parseLength(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
