package css_test

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"

	"github.com/stretchr/testify/assert"
)

func TestResolveURL(t *testing.T) {
	const base = "http://ex.com/css/main.css"
	tests := []struct{ base, ref, want string }{
		{base, "img/a.png", "http://ex.com/css/img/a.png"},
		{base, " ../a.png ", "http://ex.com/a.png"},
		{base, "#frag", "#frag"},
		{base, "", ""},
		{base, "DATA:text/plain,x", "DATA:text/plain,x"},
		{base, "data:,x", "data:,x"},
		{"", "a.png", "a.png"},
		{"http://[::1", "a.png", "a.png"},
		{base, "http://[::1", "http://[::1"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, css.ResolveURL(tt.base, tt.ref), "ResolveURL(%q, %q)", tt.base, tt.ref)
	}
}

func TestCutURL(t *testing.T) {
	tests := []struct {
		s, ref, rest string
		ok           bool
	}{
		{"url(#g)", "#g", "", true},
		{` url( "#a)b" ) red`, "#a)b", "red", true},
		{`URL('a\'b.png')`, "a'b.png", "", true},
		{`url(a\)b.png) none`, "a)b.png", "none", true},
		{`url("x"`, "x", "", true},
		{"url(a b)", "", "url(a b)", false},
		{`url("x" "y")`, "", `url("x" "y")`, false},
		{"red", "", "red", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		ref, rest, ok := css.CutURL(tt.s)
		assert.Equal(t, tt.ok, ok, "CutURL(%q) ok", tt.s)
		assert.Equal(t, tt.ref, ref, "CutURL(%q) ref", tt.s)
		assert.Equal(t, tt.rest, rest, "CutURL(%q) rest", tt.s)
	}
}

func TestScanNumber(t *testing.T) {
	tests := []struct {
		s    string
		i    int
		v    float64
		next int
		ok   bool
	}{
		{"12px", 0, 12, 2, true},
		{"-.5e+2%", 0, -50, 6, true},
		{"1E3", 0, 1000, 3, true},
		{"1em", 0, 1, 1, true},
		{"1e-3px", 0, 0.001, 4, true},
		{"1.5.5", 0, 1.5, 3, true},
		{"1.5.5", 3, 0.5, 5, true},
		{"1.", 0, 1, 1, true},
		{"x1", 1, 1, 2, true},
		{"+", 0, 0, 0, false},
		{".", 0, 0, 0, false},
		{"e5", 0, 0, 0, false},
		{"0x10", 0, 0, 1, true},
		{"1e999", 0, 0, 0, false},
		{"", 0, 0, 0, false},
		{"5", 1, 0, 1, false},
	}
	for _, tt := range tests {
		v, next, ok := css.ScanNumber(tt.s, tt.i)
		assert.Equal(t, tt.ok, ok, "ScanNumber(%q, %d) ok", tt.s, tt.i)
		if !ok {
			assert.Equal(t, tt.i, next, "ScanNumber(%q, %d) next", tt.s, tt.i)
			continue
		}
		assert.InDelta(t, tt.v, v, 1e-12, "ScanNumber(%q, %d)", tt.s, tt.i)
		assert.Equal(t, tt.next, next, "ScanNumber(%q, %d) next", tt.s, tt.i)
	}
}

func TestSplitDimension(t *testing.T) {
	v, unit, ok := css.SplitDimension("2.5mm")
	assert.True(t, ok)
	assert.InDelta(t, 2.5, v, 0)
	assert.Equal(t, "mm", unit)

	v, unit, ok = css.SplitDimension("-1e2%")
	assert.True(t, ok)
	assert.InDelta(t, -100, v, 0)
	assert.Equal(t, "%", unit)

	_, _, ok = css.SplitDimension("mm")
	assert.False(t, ok)
	_, _, ok = css.SplitDimension(" 1px")
	assert.False(t, ok, "leading white space is the caller's to trim")
}

func TestAbsoluteUnitPx(t *testing.T) {
	for unit, want := range map[string]float64{
		"px": 1, "pt": 4.0 / 3, "pc": 16, "in": 96, "cm": 96 / 2.54, "mm": 96 / 25.4, "q": 96 / 101.6,
	} {
		got, ok := css.AbsoluteUnitPx(unit)
		assert.True(t, ok, unit)
		assert.InDelta(t, want, got, 1e-12, unit)
	}
	for _, unit := range []string{"", "%", "em", "vw", "PX", "Q"} {
		_, ok := css.AbsoluteUnitPx(unit)
		assert.False(t, ok, unit)
	}
}

func TestScanString(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		next     int
	}{
		{`"abc" x`, "abc", 5},
		{`'a\'b'`, "a'b", 6},
		{`"\2022  x"`, "\u2022 x", 10},
		{`"\0"`, "\ufffd", 4},
		{"\"line\ncut\"", "line", 5},
		{`"open`, "open", 5},
	} {
		got, next := css.ScanString(tc.in, 0)
		assert.Equal(t, tc.want, got, "ScanString(%q)", tc.in)
		assert.Equal(t, tc.next, next, "ScanString(%q) next", tc.in)
	}
}
