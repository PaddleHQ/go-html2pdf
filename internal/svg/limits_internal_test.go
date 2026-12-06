package svg

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A <use> fan-out over a long path or text is cut off by the work budget:
// before it, ten levels of ten-way <use> over a 10,000-segment path made
// billions of segments.
func TestUseFanOutWorkBudget(t *testing.T) {
	const maxWork = 200000
	for _, leaf := range []string{
		"<path id=a0 d='M0 0" + strings.Repeat(" L1 1", 10000) + "'/>",
		"<text id=a0>" + strings.Repeat("x", 10000) + "</text>",
	} {
		var sb strings.Builder
		sb.WriteString("<svg width=10 height=10><defs>" + leaf)
		for i := 1; i <= 10; i++ {
			fmt.Fprintf(&sb, "<g id=a%d>%s</g>", i, strings.Repeat(fmt.Sprintf("<use href='#a%d'/>", i-1), 10))
		}
		sb.WriteString("</defs><use href='#a10'/></svg>")
		start := time.Now()
		im, err := ParseBytes([]byte(sb.String()), Options{maxWork: maxWork})
		require.NoError(t, err)
		assert.LessOrEqual(t, im.Work(), maxWork+20000, "work, want at most about %d", maxWork)
		assert.LessOrEqual(t, time.Since(start), 10*time.Second, "parse took too long")
	}
}

// A <use> fan-out over a text with empty <tspan>s is charged for every
// <tspan> collected.
func TestUseFanOutEmptyTspansWorkBudget(t *testing.T) {
	const maxWork = 200000
	var sb strings.Builder
	sb.WriteString("<svg width=10 height=10><defs><text id=a0>" + strings.Repeat("<tspan/>", 4000) + "x</text>")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&sb, "<g id=a%d><use href='#a%d'/><use href='#a%d'/></g>", i, i-1, i-1)
	}
	sb.WriteString("</defs><use href='#a20'/></svg>")
	im, err := ParseBytes([]byte(sb.String()), Options{maxWork: maxWork})
	require.NoError(t, err)
	assert.LessOrEqual(t, im.Work(), maxWork+20000, "work, want at most about %d", maxWork)
}

// A <use> fan-out over children that draw nothing is charged for every
// element it walks, not only for the render nodes it makes.
func TestUseFanOutInvisibleChildrenWorkBudget(t *testing.T) {
	const maxWork = 200000
	var sb strings.Builder
	sb.WriteString("<svg width=10 height=10><defs><g id=a0>" + strings.Repeat("<q/>", 2000) + "<rect width=1 height=1/></g>")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&sb, "<g id=a%d><use href='#a%d'/><use href='#a%d'/></g>", i, i-1, i-1)
	}
	sb.WriteString("</defs><use href='#a20'/></svg>")
	im, err := ParseBytes([]byte(sb.String()), Options{maxWork: maxWork})
	require.NoError(t, err)
	assert.LessOrEqual(t, im.Work(), maxWork+20000, "work, want at most about %d", maxWork)
}

// fanOut returns an SVG whose defs hold leaf as #a0 and levels of ten-way
// <use> fan-out over it, preceded by head.
func fanOut(head, leaf string, levels int) string {
	var sb strings.Builder
	sb.WriteString("<svg width=10 height=10>" + head + "<defs>" + leaf)
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&sb, "<g id=a%d>%s</g>", i, strings.Repeat(fmt.Sprintf("<use href='#a%d'/>", i-1), 10))
	}
	fmt.Fprintf(&sb, "</defs><use href='#a%d'/></svg>", levels)
	return sb.String()
}

// fastestParse returns the fastest of three parses of src.
func fastestParse(t *testing.T, src string) time.Duration {
	t.Helper()
	d := time.Duration(1<<63 - 1)
	for range 3 {
		start := time.Now()
		_, err := ParseBytes([]byte(src), Options{})
		require.NoError(t, err)
		d = min(d, time.Since(start))
	}
	return d
}

// Selector matching depends on the element, not on the <use> instance: a
// large style sheet costs once per element, not once per instance.
func TestUseFanOutCascadesOnce(t *testing.T) {
	var rules strings.Builder
	rules.WriteString("<style>")
	for i := range 3000 {
		fmt.Fprintf(&rules, ".c%d rect:not(.x%d) { fill: red }\n", i, i)
	}
	rules.WriteString("</style>")
	leaf := "<rect id='a0' width='1' height='1'/>"
	sheet := fastestParse(t, fanOut(rules.String(), leaf, 1))
	plain := fastestParse(t, fanOut("<style>rect{fill:red}</style>", leaf, 4))
	styled := fastestParse(t, fanOut(rules.String(), leaf, 4))
	assert.Less(t, styled, 2*(sheet+plain)+20*time.Millisecond,
		"10,000 instances: %v with 3,000 rules, %v with one; 10 instances with 3,000 rules: %v", styled, plain, sheet)
}

// Every stop a repeated gradient tiles to is charged to the work budget,
// once per instance.
func TestUseFanOutChargesTiledStops(t *testing.T) {
	src := fanOut(`<linearGradient id="g" x2=".0001" spreadMethod="repeat">`+
		`<stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>`,
		`<rect id=a0 width=1 height=1 fill="url(#g)"/>`, 2)
	im, err := ParseBytes([]byte(src), Options{})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, im.Work(), 100*maxSpreadStops, "100 instances of %d stops", maxSpreadStops)
}

// Nested objectBoundingBox clips measure the content once, not once per
// level.
func TestNestedBoundingBoxClipsMeasureOnce(t *testing.T) {
	src := func(levels int) string {
		return `<svg width="10" height="10"><clipPath id="c" clipPathUnits="objectBoundingBox">` +
			`<rect width=".5" height=".5"/></clipPath>` + strings.Repeat(`<g clip-path="url(#c)">`, levels) +
			`<path d="M0 0` + strings.Repeat(" c1 1 2 -1 3 0", 20000) + `"/>` + strings.Repeat("</g>", levels) + `</svg>`
	}
	shallow := fastestParse(t, src(1))
	deep := fastestParse(t, src(100))
	assert.Less(t, deep, 3*shallow+50*time.Millisecond, "100 levels %v, one level %v", deep, shallow)
}

// A bounding-box gradient on text measures the text once, not once per
// run.
func TestTextGradientMeasuresOnce(t *testing.T) {
	src := func(spans int) string {
		return `<svg width="100" height="100"><linearGradient id="g"><stop offset="0" stop-color="red"/>` +
			`<stop offset="1" stop-color="blue"/></linearGradient><text fill="url(#g)">` +
			strings.Repeat("<tspan>x</tspan>", spans) + `</text></svg>`
	}
	small := fastestParse(t, src(500))
	large := fastestParse(t, src(4000))
	assert.Less(t, large, 16*small+50*time.Millisecond, "4,000 runs %v, 500 runs %v", large, small)
}
