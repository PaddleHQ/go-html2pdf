package layout

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMathLengths(t *testing.T) {
	lc := lenCtx{em: 10, rem: 16, vw: 200, vh: 100}
	tests := []struct {
		in   string
		base float64
		want float64
		unit Unit
	}{
		{"calc(10px + 5px)", 0, 15, UPx},
		{"calc(2em + 1rem)", 0, 36, UPx},
		{"calc(100% - 40px)", 400, 360, UCalc},
		{"calc(100% - (2 * 10px))", 400, 380, UCalc},
		{"calc(50%)", 400, 200, UPct},
		{"calc(50% + 0px)", 400, 200, UPct},
		{"calc((100% - 10px) / 2)", 210, 100, UCalc},
		{"calc(1in - 72pt + 10vw)", 0, 20, UPx},
		{"calc(10mm + 1cm)", 0, 2 * 96 / 2.54, UPx},
		{"calc(-1 * 10px)", 0, -10, UPx},
		{"calc(3 * (2px + 1px))", 0, 9, UPx},
		{"calc(1px + 2px * 3)", 0, 7, UPx},
		{"calc(10vh/2)", 0, 5, UPx},
		{"calc(1e1px)", 0, 10, UPx},
		{"calc(calc(5px + 5px) * 2)", 0, 20, UPx},
		{"-webkit-calc(100% - 10px)", 100, 90, UCalc},
		{"min(10px, 20px)", 0, 10, UPx},
		{"max(10px, 2em, 1rem)", 0, 20, UPx},
		{"min(30%, 50%)", 100, 30, UPct},
		{"clamp(10px, 5px, 20px)", 0, 10, UPx},
		{"clamp(10px, 50px, 20px)", 0, 20, UPx},
		{"clamp(30px, 10px, 20px)", 0, 30, UPx}, // min wins over max
		// these depend on the percentage base
		{"min(100%, 600px)", 400, 400, UExpr},
		{"min(100%, 600px)", 800, 600, UExpr},
		{"max(50%, 100px)", 100, 100, UExpr},
		{"clamp(100px, 50%, 300px)", 400, 200, UExpr},
		{"clamp(100px, 50%, 300px)", 1000, 300, UExpr},
		{"calc(min(100%, 600px) - 2 * 10px)", 400, 380, UExpr},
		{"calc(10px + max(10%, 5px))", 100, 20, UExpr},
	}
	for _, tt := range tests {
		l, ok := parseLength(tt.in, lc)
		if !assert.True(t, ok, "parseLength(%q) failed", tt.in) {
			continue
		}
		assert.Equal(t, tt.unit, l.U, "parseLength(%q) unit", tt.in)
		assert.InDelta(t, tt.want, l.exact(tt.base), 0.01, "parseLength(%q) at base %v", tt.in, tt.base)
	}
	for _, in := range []string{
		"calc(10px + 5)", "calc(5 + 10px)", "calc(10px * 5px)", "calc(10px / 2px)", "calc(1px / 0)",
		"calc()", "calc(10px, 2px)", "calc(10px", "calc(10px))", "calc(10foo)", "calc(10px +)",
		"min(1px, 2)", "clamp(1px, 2px)", "calc(1)", "min(2, 3)", "foo(1px)", "calc(var(--x))",
		"calc(" + strings.Repeat("(", 100) + "1px" + strings.Repeat(")", 100) + ")",
		"calc(1px)garbage", "calc(infpx)", "calc(nan * 1px)", "calc(0x10px)",
	} {
		l, ok := parseLength(in, lc)
		assert.False(t, ok, "parseLength(%q) = %+v, want failure", in, l)
	}
}

func TestMathNumbers(t *testing.T) {
	for in, want := range map[string]float64{
		"calc(1 + 2)": 3, "calc(3 / 2)": 1.5, "min(1, 0.5)": 0.5, "clamp(0, 2, 1)": 1, "0.5": 0.5, "calc(2 * (1 + 1))": 4,
	} {
		got, ok := numberValue(in)
		if assert.True(t, ok, "numberValue(%q)", in) {
			assert.InDelta(t, want, got, 0.01, "numberValue(%q)", in)
		}
	}
	for _, in := range []string{"calc(1px)", "calc(50%)", "x", "calc(1 + 1px)", "inf", "nan", "0x10", "1_0", "1.", "calc(inf)", "calc(0x10)"} {
		got, ok := numberValue(in)
		assert.False(t, ok, "numberValue(%q) = %v, want failure", in, got)
	}
}

func TestLengthStaysSmall(t *testing.T) {
	// Every Style holds about twenty Lengths; growing it costs every box.
	assert.Equal(t, uintptr(24), unsafe.Sizeof(Length{}), "Length size in bytes")
}

func TestManyDistinctExpressions(t *testing.T) {
	// Each length carries its own expression, so there is no process-wide
	// table to fill up: the 10,000th distinct expression is as valid as the first.
	for i := 100; i < 10_100; i++ {
		in := "min(100%, " + strconv.Itoa(i) + "px)"
		l, ok := parseLength(in, lenCtx{})
		require.True(t, ok, "parseLength(%q)", in)
		require.Equal(t, UExpr, l.U, in)
		assert.InDelta(t, float64(i), l.px(1e9), 0, in)
		assert.InDelta(t, 50, l.px(50), 0, in)
	}
}

func TestOverflowingMathLengthsAreClamped(t *testing.T) {
	for _, in := range []string{
		"calc(1e300 * 50%)", "calc(1e300 * 50% + 10px)", "calc(1e300 * 1e300px)",
		"calc(1e300 * min(100%, 10px))", "calc(-1e300 * max(100%, 10px) + 1e300 * min(100%, 10px))",
	} {
		l, ok := parseLength(in, lenCtx{})
		require.True(t, ok, in)
		for _, base := range []float64{0, 1000, maxLength} {
			px := l.px(base)
			assert.False(t, math.IsNaN(px) || math.IsInf(px, 0), "%s against %g: %g", in, base, px)
		}
	}
}

func TestCalcInComputedStyle(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800, ViewportHeight: 600}, remSize: 16}
	p := rootStyle()
	p.FontSize = 20
	s := c.computeStyle(cascaded(map[string]string{
		"font-size":           "calc(1em + 2px)", // em of the parent
		"margin-left":         "calc(1em + 10%)", // em of the element
		"padding-top":         "max(1px, 2px)",
		"line-height":         "calc(1 + 0.5)",
		"border-top-style":    "solid",
		"border-top-width":    "calc(1px + 1px)",
		"opacity":             "calc(0.25 * 2)",
		"flex":                "calc(1 + 1) 0 calc(10px * 3)",
		"gap":                 "calc(2px + 3px) calc(1em)",
		"letter-spacing":      "calc(3px / 2)",
		"background-position": "calc(1em + 10%) center",
		"background-size":     "calc(2em) min(10%, 5px)",
		"top":                 "clamp(10px, 50%, 100px)",
		"width":               "calc(100% - 2 * 1rem)",
	}), p)
	checks := []struct {
		name      string
		got, want float64
	}{
		{"font-size", s.FontSize, 22},
		{"margin-left", s.Margin[left].px(100), 32},
		{"padding-top", s.Padding[top].px(0), 2},
		{"line-height", s.LH.V, 1.5},
		{"border-top-width", s.BorderW[top], 2},
		{"opacity", s.Alpha, 0.5},
		{"flex-grow", s.Grow, 2},
		{"flex-shrink", s.Shrink, 0},
		{"flex-basis", s.Basis.px(0), 30},
		{"row-gap", s.Gap[0], 5},
		{"column-gap", s.Gap[1], 22},
		{"letter-spacing", s.LetterSp, 1},
		{"top", s.Top.px(400), 100},
		{"width", s.W.px(500), 468},
	}
	for _, ch := range checks {
		assert.InDelta(t, ch.want, ch.got, 0.01, ch.name)
	}
	assert.EqualValues(t, 1, s.LH.Kind, "line-height kind, want number")
	assert.Equal(t, "calc(22px + 10%) center", s.BgPos, "background-position")
	assert.Equal(t, "44px min(10%, 5px)", s.BgSize, "background-size")
}

func TestCalcLayout(t *testing.T) {
	r := run(t, reset+`<div style="width:400px">
		<div style="width:calc(100% - 40px);height:calc(5px * 2);margin-left:calc(5% + 10px);background:red"></div>
		<div style="width:min(100%, 150px);height:10px;padding-left:max(10%, 4px);background:blue"></div>
	</div>`, 800, 0)
	rs := rects(r, red)
	require.Len(t, rs, 1, "red")
	assert.InDelta(t, 360, rs[0].W, 0.01, "red width")
	assert.InDelta(t, 10, rs[0].H, 0.01, "red height")
	assert.InDelta(t, 30, rs[0].X, 0.01, "red x")
	bs := rects(r, blue)
	require.Len(t, bs, 1, "blue")
	assert.InDelta(t, 190, bs[0].W, 0.01, "blue width, want 150+40")
}
