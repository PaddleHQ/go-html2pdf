package layout

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"

	"github.com/stretchr/testify/assert"
)

var (
	red  = Color{R: 1, A: 1}
	blue = Color{B: 1, A: 1}
)

func TestValues(t *testing.T) {
	colors := map[string]Color{
		"#f00": red, "#0000ff": blue, "rgb(255, 0, 0)": red, "rgba(0,0,255,1)": blue, "red": red,
		"hsl(240, 100%, 50%)": blue, "transparent": {},
	}
	for in, want := range colors {
		got, ok := css.ParseColor(in)
		if assert.True(t, ok, "ParseColor(%q)", in) {
			assert.InDelta(t, want.R, got.R, 0.01, "ParseColor(%q) R", in)
			assert.InDelta(t, want.G, got.G, 0.01, "ParseColor(%q) G", in)
			assert.InDelta(t, want.B, got.B, 0.01, "ParseColor(%q) B", in)
			assert.InDelta(t, want.A, got.A, 0.01, "ParseColor(%q) A", in)
		}
	}
	for _, in := range []string{"nonsense", "rgb(nan, 0, 0)", "hsl(inf, 100%, 50%)", "rgb(1, 2, 3, 4, 5)"} {
		_, ok := css.ParseColor(in)
		assert.False(t, ok, "ParseColor(%q)", in)
	}
	lc := lenCtx{em: 10, rem: 16, vw: 200, vh: 100}
	lengths := map[string]Length{
		"12px": {V: 12}, "2em": {V: 20}, "1rem": {V: 16}, "50%": {V: 50, U: UPct},
		"1in": {V: 96}, "72pt": {V: 96}, "10vw": {V: 20}, "0": {},
		"1e1px": {V: 10}, "1E1px": {V: 10}, "5e-1em": {V: 5}, "+.5in": {V: 48}, "4q": {V: 3.78},
	}
	for in, want := range lengths {
		got, ok := parseLength(in, lc)
		if assert.True(t, ok, "parseLength(%q)", in) {
			assert.InDelta(t, want.V, got.V, 0.01, "parseLength(%q) value", in)
			assert.Equal(t, want.U, got.U, "parseLength(%q) unit", in)
		}
	}
	for _, in := range []string{"nanpx", "infpx", "0x10px", "1.px", "px", "1e999px", "3furlongs"} {
		_, ok := parseLength(in, lc)
		assert.False(t, ok, "parseLength(%q)", in)
	}
}

func TestUnitlessLengthsAreQuirks(t *testing.T) {
	quirks, strict := lenCtx{em: 10}, lenCtx{em: 10, strict: true}
	got, ok := parseLength("200", quirks)
	assert.True(t, ok, "quirks mode takes a number as px")
	assert.Equal(t, Length{V: 200}, got)
	_, ok = parseLength("200", strict)
	assert.False(t, ok, "standards mode wants a unit")
	for _, in := range []string{"0", "-0", "+0.0", "0px"} {
		got, ok = parseLength(in, strict)
		assert.True(t, ok, "parseLength(%q) in standards mode", in)
		assert.Zero(t, got.V, in)
	}
}

func TestOverflowingLengthsAreClamped(t *testing.T) {
	lc := lenCtx{em: 1e300, rem: 16, vw: 1e300, vh: 100}
	for in, want := range map[string]Length{
		"1e308in": {V: maxLength}, "-1e308in": {V: -maxLength}, "1e300px": {V: maxLength},
		"1e10em": {V: maxLength}, "1e10vw": {V: maxLength}, "1e308%": {V: maxLength, U: UPct},
	} {
		got, ok := parseLength(in, lc)
		if assert.True(t, ok, "parseLength(%q)", in) {
			assert.Equal(t, want, got, "parseLength(%q)", in)
		}
	}
}
