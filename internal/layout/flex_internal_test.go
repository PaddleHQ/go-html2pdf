package layout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const flexReset = reset + `<style>.f{display:flex} .f>*{height:10px}</style>`

func xw(t *testing.T, r *Result, c Color, n int) [][2]float64 {
	t.Helper()
	rs := rects(r, c)
	require.Len(t, rs, n)
	out := make([][2]float64, n)
	for i := range rs {
		out[i] = [2]float64{rs[i].X, rs[i].W}
	}
	return out
}

func wantXW(t *testing.T, name string, got [][2]float64, want ...[2]float64) {
	t.Helper()
	for i, w := range want {
		assert.InDelta(t, w[0], got[i][0], 0.01, "%s: item %d x", name, i)
		assert.InDelta(t, w[1], got[i][1], 0.01, "%s: item %d w", name, i)
	}
}

func TestFlexGrowShrink(t *testing.T) {
	r := run(t, flexReset+`<div class="f"><div style="flex:1;background:red"></div><div style="width:100px;background:red"></div>
		<div style="flex:2;background:red"></div></div>`, 400, 0)
	wantXW(t, "grow", xw(t, r, red, 3), [2]float64{0, 100}, [2]float64{100, 100}, [2]float64{200, 200})

	// items shrink in proportion to their base size, but flex-shrink:0 holds
	r = run(t, flexReset+`<div class="f"><div style="width:300px;background:red"></div><div style="width:300px;background:red"></div>
		<div style="width:100px;flex-shrink:0;background:red"></div></div>`, 400, 0)
	wantXW(t, "shrink", xw(t, r, red, 3), [2]float64{0, 150}, [2]float64{150, 150}, [2]float64{300, 100})

	// max-width caps growth and the remainder goes to the other item
	r = run(t, flexReset+`<div class="f"><div style="flex:1;max-width:50px;background:red"></div><div style="flex:1;background:red"></div></div>`, 400, 0)
	wantXW(t, "max", xw(t, r, red, 2), [2]float64{0, 50}, [2]float64{50, 350})

	// flex-basis and padding/border are honored
	r = run(t, flexReset+`<div class="f"><div style="flex:0 0 120px;padding:0 10px;background:red"></div><div style="flex:1;background:red"></div></div>`, 400, 0)
	wantXW(t, "basis", xw(t, r, red, 2), [2]float64{0, 140}, [2]float64{140, 260})
}

func TestFlexJustifyAndOrder(t *testing.T) {
	item := `<div style="width:50px;background:red"></div>`
	cases := []struct {
		style string
		want  [3]float64
	}{
		{"", [3]float64{0, 50, 100}},
		{"justify-content:flex-end", [3]float64{250, 300, 350}},
		{"justify-content:center", [3]float64{125, 175, 225}},
		{"justify-content:space-between", [3]float64{0, 175, 350}},
		{"justify-content:space-around", [3]float64{250.0 / 6, 250.0/6 + 50 + 250.0/3, 350 - 250.0/6}},
		{"justify-content:space-evenly", [3]float64{62.5, 175, 287.5}},
		{"gap:10px", [3]float64{0, 60, 120}},
		// 2009 and 2012 syntaxes
		{"display:-webkit-box;-webkit-box-pack:justify", [3]float64{0, 175, 350}},
		{"display:-ms-flexbox;-ms-flex-pack:end", [3]float64{250, 300, 350}},
		{"display:-webkit-box;-webkit-box-pack:center", [3]float64{125, 175, 225}},
	}
	for _, tc := range cases {
		r := run(t, flexReset+`<div class="f" style="`+tc.style+`">`+item+item+item+`</div>`, 400, 0)
		got := xw(t, r, red, 3)
		for i, want := range tc.want {
			assert.InDelta(t, want, got[i][0], 0.01, "%q: item %d", tc.style, i)
		}
	}
	// reversed main axis: the first item sits at the right edge
	for _, style := range []string{"flex-direction:row-reverse", "direction:rtl", "display:-webkit-box;-webkit-box-direction:reverse"} {
		r := run(t, flexReset+`<div class="f" style="`+style+`"><div style="width:50px;background:red"></div><div style="width:70px;background:blue"></div></div>`, 400, 0)
		a, b := rects(r, red)[0], rects(r, blue)[0]
		assert.InDelta(t, 350, a.X, 0.01, "%q: first", style)
		assert.InDelta(t, 280, b.X, 0.01, "%q: second", style)
	}
	r := run(t, flexReset+`<div class="f"><div style="width:50px;order:2;background:red"></div><div style="width:70px;background:blue"></div>
		<div style="width:50px;margin-left:auto;background:blue"></div></div>`, 400, 0)
	a := rects(r, red)[0]
	assert.InDelta(t, 350, a.X, 0.01, "order: red, want last")
	b := rects(r, blue)
	assert.InDelta(t, 0, b[0].X, 0.01, "auto margin: first blue")
	assert.InDelta(t, 300, b[1].X, 0.01, "auto margin: second blue")
}

func TestFlexWrapAndAlign(t *testing.T) {
	r := run(t, flexReset+`<div class="f" style="flex-wrap:wrap;gap:10px 20px">
		<div style="width:190px;background:red"></div><div style="width:190px;background:red"></div><div style="width:190px;background:red"></div></div>`, 400, 0)
	rs := rects(r, red)
	assert.InDelta(t, 210, rs[1].X, 0.01, "wrap: second x")
	assert.InDelta(t, 0, rs[1].Y, 0.01, "wrap: second y")
	assert.InDelta(t, 0, rs[2].X, 0.01, "wrap: third x")
	assert.InDelta(t, 20, rs[2].Y, 0.01, "wrap: third y")

	// cross axis: stretch (default), center, flex-end, align-self
	r = run(t, reset+`<div style="display:flex;align-items:center"><div style="width:10px;height:100px;background:blue"></div>
		<div style="width:10px;height:20px;background:red"></div>
		<div style="width:10px;height:20px;align-self:flex-end;background:red"></div>
		<div style="width:10px;align-self:stretch;background:red"></div></div>`, 400, 0)
	rs = rects(r, red)
	assert.InDelta(t, 40, rs[0].Y, 0.01, "align: center y")
	assert.InDelta(t, 80, rs[1].Y, 0.01, "align: end y")
	assert.InDelta(t, 0, rs[2].Y, 0.01, "align: stretch y")
	assert.InDelta(t, 100, rs[2].H, 0.01, "align: stretch h")
	// legacy box-align and centering in a definite-height container
	r = run(t, reset+`<div style="display:-webkit-box;-webkit-box-align:center;height:100px"><div style="width:10px;height:20px;background:red"></div></div>`, 400, 0)
	assert.InDelta(t, 40, rects(r, red)[0].Y, 0.01, "box-align center y")
	assert.InDelta(t, 100, r.Height, 0.01, "container height")
}

func TestFlexColumn(t *testing.T) {
	r := run(t, reset+`<div style="display:flex;flex-direction:column;gap:5px">
		<div style="height:10px;background:red"></div><div style="height:10px;width:50px;align-self:center;background:red"></div>
		<div style="height:10px;width:50px;align-self:flex-end;background:red"></div></div>`, 400, 0)
	rs := rects(r, red)
	assert.InDelta(t, 400, rs[0].W, 0.01, "column: first w")
	assert.InDelta(t, 15, rs[1].Y, 0.01, "column: second y")
	assert.InDelta(t, 175, rs[1].X, 0.01, "column: second x")
	assert.InDelta(t, 350, rs[2].X, 0.01, "column: third x")
	assert.InDelta(t, 30, rs[2].Y, 0.01, "column: third y")
	// legacy vertical box; grow fills a definite height
	r = run(t, reset+`<div style="display:-webkit-box;-webkit-box-orient:vertical;height:100px">
		<div style="height:10px;background:red"></div><div style="-webkit-box-flex:1;background:blue"></div>
		<div style="height:10px;background:red"></div></div>`, 400, 0)
	rd, bl := rects(r, red), rects(r, blue)
	assert.InDelta(t, 10, bl[0].Y, 0.01, "column grow: blue y")
	assert.InDelta(t, 80, bl[0].H, 0.01, "column grow: blue h")
	assert.InDelta(t, 90, rd[1].Y, 0.01, "column grow: last red y")
	// justify-content in a definite-height column
	r = run(t, reset+`<div style="display:flex;flex-direction:column;justify-content:space-between;height:100px">
		<div style="height:10px;background:red"></div><div style="height:10px;background:red"></div></div>`, 400, 0)
	assert.InDelta(t, 90, rects(r, red)[1].Y, 0.01, "column space-between: second")
}

func TestFlexContentSizing(t *testing.T) {
	// text items take their content width; a text run becomes an item;
	// an inline-flex container shrinks to fit
	r := run(t, reset+`<div style="display:flex"><span style="background:red">aaaa</span>bb<b style="background:blue">aaaa</b></div>
		<p><span style="display:inline-flex;background:red"><i style="width:30px"></i><i style="width:20px"></i></span></p>`, 400, 0)
	rd, bl := rects(r, red), rects(r, blue)
	// a and b are 5.56px wide: "aaaa" is 22.25, 22 in whole pixels, and "bb" 11
	assert.InDelta(t, 22, rd[0].W, 0.01, "content sizing: red w")
	assert.InDelta(t, 22+11, bl[0].X, 0.01, "content sizing: blue x")
	assert.InDelta(t, 50, rd[1].W, 0.01, "inline-flex width")
	// equal columns: long text wraps inside flex:1 items instead of overflowing
	r = run(t, reset+`<div style="display:flex"><div style="flex:1;background:red">aaaa aaaa aaaa aaaa aaaa aaaa aaaa aaaa aaaa aaaa</div>
		<div style="flex:1;background:blue">b</div></div>`, 200, 0)
	a, b := rects(r, red)[0], rects(r, blue)[0]
	assert.InDelta(t, 100, a.W, 0.01, "equal columns: red w")
	assert.InDelta(t, 100, b.W, 0.01, "equal columns: blue w")
	assert.Greater(t, a.H, 20.0, "equal columns: red h")
	assert.InDelta(t, a.H, b.H, 0.01, "equal columns: heights")
}

// invoiceHeader is an email-style header row: a short heading beside a
// sibling whose text is much wider than the row. The widths expected below
// were measured from wkhtmltopdf 0.12.6 output for the same markup (with
// its own font metrics: there the heading was 174px wide).
func invoiceHeader(display, h1Style, sibStyle string) string {
	return reset + `<style>h1{margin:0;font:32px/40px Helvetica;background:red} .s{font:16px/20px Helvetica;background:blue}</style>
		<div style="width:600px;` + display + `"><h1 style="` + h1Style + `">Tax invoice</h1>
		<div class="s" style="` + sibStyle + `">Lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor incididunt ut labore et dolore magna aliqua</div></div>`
}

func TestFlexLegacyWebkitBoxHeader(t *testing.T) {
	// the heading's own width on one line
	one := run(t, reset+`<h1 style="margin:0;font:32px/40px Helvetica;display:inline-block;background:red">Tax invoice</h1>`, 600, 0)
	hw := rects(one, red)[0].W

	heading := func(name string, r *Result) Item {
		t.Helper()
		h := rects(r, red)[0]
		assert.InDelta(t, 40, h.H, 0.01, "%s: heading height, want one 40px line", name)
		return h
	}
	// wkhtmltopdf's WebKit ignores display:flex, so the declaration pair
	// renders as a 2009 box there: children without -webkit-box-flex keep
	// their width and never shrink, and the sibling is sized to fit the
	// container (600px) and overflows it.
	for _, display := range []string{"display:-webkit-box", "display:-webkit-box;display:flex", "display:flex;display:-webkit-box"} {
		r := run(t, invoiceHeader(display, "", ""), 600, 0)
		h, s := heading(display, r), rects(r, blue)[0]
		assert.InDelta(t, 0, h.X, 0.01, "%s: heading x", display)
		assert.InDelta(t, hw, h.W, 0.01, "%s: heading w", display)
		assert.InDelta(t, hw, s.X, 0.01, "%s: sibling x", display)
		assert.InDelta(t, 600, s.W, 0.01, "%s: sibling w", display)
	}
	// a flexible sibling takes the remaining space and wraps its own text
	r := run(t, invoiceHeader("display:-webkit-box;display:flex", "", "-webkit-box-flex:1"), 600, 0)
	h, s := heading("box-flex", r), rects(r, blue)[0]
	assert.InDelta(t, hw, h.W, 0.01, "box-flex sibling: heading w")
	assert.InDelta(t, hw, s.X, 0.01, "box-flex sibling: sibling x")
	assert.InDelta(t, 600-hw, s.W, 0.01, "box-flex sibling: sibling w")
	// two flexible children shrink by the same amount (not in proportion
	// to their size) and with no content-based minimum: wkhtmltopdf gives
	// 87px and 513px for a 174px heading
	r = run(t, invoiceHeader("display:-webkit-box", "-webkit-box-flex:1", "-webkit-box-flex:1"), 600, 0)
	h, s = rects(r, red)[0], rects(r, blue)[0]
	assert.InDelta(t, hw/2, h.W, 0.01, "both flexible: heading w")
	assert.InDelta(t, 600-hw/2, s.W, 0.01, "both flexible: sibling w")
	// the modern alignment properties are ignored in a 2009 box, the
	// -webkit-box-pack ones are not
	fixed := reset + `<div style="width:600px;display:-webkit-box;display:flex;%s"><div style="width:100px;height:10px;background:red"></div><div style="width:200px;height:10px;background:blue"></div></div>`
	for style, want := range map[string]float64{
		"justify-content:space-between":                          100,
		"-webkit-box-pack:justify":                               400,
		"-webkit-box-pack:justify;justify-content:flex-start":    400,
		"-webkit-box-pack:center":                                250,
		"-webkit-box-pack:end;justify-content:space-between":     400,
		"-webkit-box-pack:start;justify-content:space-between":   100,
		"-webkit-box-pack:justify;-webkit-box-align:end;gap:9px": 400,
	} {
		r := run(t, strings.Replace(fixed, "%s", style, 1), 600, 0)
		assert.InDelta(t, want, rects(r, blue)[0].X, 0.01, "%s: sibling", style)
	}
}

func TestFlexMinContentMinimum(t *testing.T) {
	// with only display:flex the modern rules apply: the items shrink in
	// proportion to their max-content size, but no item shrinks below its
	// min-content width (min-width:auto), so the heading breaks at its
	// space and keeps "invoice" whole
	word := run(t, reset+`<h1 style="margin:0;font:32px/40px Helvetica;display:inline-block;background:red">invoice</h1>`, 600, 0)
	ww := rects(word, red)[0].W
	r := run(t, invoiceHeader("display:flex", "", ""), 600, 0)
	h, s := rects(r, red)[0], rects(r, blue)[0]
	assert.InDelta(t, ww, h.W, 0.01, "flex: heading w")
	assert.InDelta(t, 80, h.H, 0.01, "flex: heading h")
	assert.InDelta(t, ww, s.X, 0.01, "flex: sibling x")
	assert.InDelta(t, 600-ww, s.W, 0.01, "flex: sibling w")
	// an explicit min-width:0 removes that minimum
	r = run(t, invoiceHeader("display:flex", "min-width:0", ""), 600, 0)
	assert.Less(t, rects(r, red)[0].W, ww-1, "min-width:0: heading w")
	// flex-shrink:0 keeps the heading on one line
	r = run(t, invoiceHeader("display:flex", "flex-shrink:0", ""), 600, 0)
	assert.InDelta(t, 40, rects(r, red)[0].H, 0.01, "flex-shrink:0: heading height")
}
