package layout

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Many floats lay out in linear time: ten times as many floats take about
// ten times as long. The bound is relative to a tenth of the floats laid
// out in the same process, so that it holds however slow or loaded the
// machine (the race detector with coverage slows layout fifty-fold), and
// quadratic placement (a hundred times as long) still fails it; the
// original 10s bound is its floor.
func TestManyFloats(t *testing.T) {
	floats := func(n int) string {
		return reset + strings.Repeat("<div style='float:left;width:1px;height:1px'></div>", n)
	}
	baseline := time.Duration(math.MaxInt64)
	small := floats(3000)
	for range 2 {
		start := time.Now()
		run(t, small, 600, 0)
		baseline = min(baseline, time.Since(start))
	}
	bound := max(10*time.Second, 30*baseline)
	html := floats(30000)
	start := time.Now()
	run(t, html, 600, 0)
	assert.LessOrEqual(t, time.Since(start), bound, "30000 floats, bound is 30 x %v for 3000", baseline)
	// float rule 5: a later float does not rise above an earlier one
	r := run(t, reset+`<div style="width:100px">
<div style="float:left;width:60px;height:50px;background:red"></div>
<div style="float:left;width:60px;height:10px;background:blue"></div>
<div style="float:left;width:30px;height:10px;background:red"></div></div>`, 600, 0)
	reds := rects(r, red)
	require.Len(t, reds, 2, "red floats")
	assert.GreaterOrEqual(t, reds[1].Y, 50.0, "third float, want it below the second")
}

// Config.Check stops a layout and its error is reported.
func TestCheckStopsLayout(t *testing.T) {
	doc := dom.Parse(strings.Repeat("<p>x</p>", 10000))
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	stop := errors.New("stop")
	calls := 0
	res := Layout(doc, Config{Width: 600, Fonts: font.NewEmptyCollection(), Cascade: cas, Check: func(boxes int) error {
		calls++
		if boxes > 1000 {
			return stop
		}
		return nil
	}})
	require.ErrorIs(t, res.Err, stop)
	assert.LessOrEqual(t, calls, 20, "layout went on after Check failed")
}

// Overflowing lengths are clamped, so a layout's positions stay finite and
// its pages are not overprinted on page 1.
func TestOverflowingLengthsKeepTheLayoutFinite(t *testing.T) {
	paras := strings.Repeat("<p>para</p>", 200)
	for _, style := range []string{
		"line-height:1e308", "font-size:1e308in", "height:1e308in", "width:1e308in", "line-height:-1e308",
		"padding-left:1e308in;padding-right:1e308in", "text-indent:-1e308in", "letter-spacing:1e308in",
		"top:1e308in;position:relative", "margin-top:-1e308in", "margin-left:1e308in;margin-right:-1e308in",
	} {
		r := run(t, reset+paras+`<p style="`+style+`">x</p>`, 400, 1000)
		require.False(t, math.IsNaN(r.Height) || math.IsInf(r.Height, 0), "%s: height %v", style, r.Height)
		for _, it := range r.Items {
			for _, v := range []float64{it.X, it.Y, it.W, it.H, it.Base} {
				require.False(t, math.IsNaN(v) || math.IsInf(v, 0), "%s: item %+v", style, it)
			}
		}
		assert.Greater(t, PageCount(r.Height, 1000), 3.0, "%s: pages", style)
	}
}

func TestPageOfHugePositions(t *testing.T) {
	p := NewPager(3, 100)
	for y, want := range map[float64]int{
		-1e300: 0, math.Inf(-1): 0, math.NaN(): 0, 150: 1, 1e300: 2, math.Inf(1): 2, 1e19: 2,
	} {
		assert.Equal(t, want, p.PageOf(y), "PageOf(%v)", y)
	}
}
