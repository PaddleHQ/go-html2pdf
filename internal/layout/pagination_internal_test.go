package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// linesPerPage lays out a paragraph of n 20px lines (L1, L2, …) below a
// spacer on 200px pages and counts the lines landing on each page.
func linesPerPage(t *testing.T, css string, spacer, n int) []int {
	t.Helper()
	var lines []string
	for i := 1; i <= n; i++ {
		lines = append(lines, fmt.Sprintf("L%d", i))
	}
	r := run(t, reset+`<style>`+css+`</style><div style="height:`+fmt.Sprint(spacer)+`px"></div><p>`+
		strings.Join(lines, "<br>")+`</p>`, 400, 200)
	var pages []int
	for i := 1; i <= n; i++ {
		it := find(t, r, fmt.Sprintf("L%d", i))
		require.Equal(t, fmt.Sprintf("L%d", i), it.Text, "line %d", i)
		p := int(math.Floor(it.Y / 200))
		top := it.Y - float64(p)*200
		require.LessOrEqual(t, top+it.H, 200.0, "line %d straddles a page break", i)
		for len(pages) <= p {
			pages = append(pages, 0)
		}
		pages[p]++
	}
	return pages
}

// TestOrphansAndWidows checks where a paragraph breaks across pages. The
// cases mirror measurements of wkhtmltopdf 0.12.6, scaled to 10 lines per
// page: orphans and widows are only enforced when set, and widows never
// leaves fewer than orphans (2 while auto) lines before the break.
func TestOrphansAndWidows(t *testing.T) {
	cases := []struct {
		css         string
		spacer, n   int
		linesOnPage []int
	}{
		// defaults (auto): no constraint
		{"", 180, 10, []int{1, 9}},
		{"", 20, 10, []int{9, 1}},
		// orphans: too few lines before the break move the whole paragraph
		{"p{orphans:2}", 180, 10, []int{0, 10}},
		{"body{orphans:2}", 180, 10, []int{0, 10}}, // inherited
		{"body{orphans:2} p{orphans:auto}", 180, 10, []int{1, 9}},
		{"p{orphans:4}", 140, 10, []int{0, 10}},
		{"p{orphans:4}", 120, 10, []int{4, 6}},
		{"p{orphans:1}", 180, 10, []int{1, 9}},
		// a paragraph taller than a page is not moved
		{"p{orphans:3}", 160, 15, []int{2, 10, 3}},
		// widows: lines move to the next page
		{"p{widows:2}", 20, 10, []int{8, 2}},
		{"p{widows:4}", 40, 10, []int{6, 4}},
		{"p{widows:4}", 60, 10, []int{6, 4}},
		{"p{widows:2}", 60, 10, []int{7, 3}},
		// …but leave orphans (2 while auto) lines behind
		{"p{widows:9}", 40, 10, []int{2, 8}},
		{"p{widows:9;orphans:1}", 40, 10, []int{1, 9}},
		{"p{widows:9;orphans:4}", 40, 10, []int{4, 6}},
		{"p{widows:9;orphans:9}", 40, 10, []int{0, 10}},
		// widows applies to the last break of a paragraph spanning pages
		{"p{widows:3}", 100, 16, []int{5, 8, 3}},
		{"p{widows:3}", 100, 17, []int{5, 9, 3}},
		// page-break-inside: avoid still keeps the paragraph whole
		{"p{page-break-inside:avoid;widows:2}", 40, 10, []int{0, 10}},
	}
	for _, tc := range cases {
		got := linesPerPage(t, tc.css, tc.spacer, tc.n)
		assert.Equal(t, tc.linesOnPage, got, "%q, spacer %d, %d lines: lines per page", tc.css, tc.spacer, tc.n)
	}
}

// TestOrphansMoveTheBlock checks that a paragraph moved for its orphans
// takes its box with it.
func TestOrphansMoveTheBlock(t *testing.T) {
	r := run(t, reset+`<div style="height:170px"></div><p style="orphans:2;padding-top:5px;background:red">a<br>b<br>c</p>`, 400, 200)
	p := rects(r, red)[0]
	assert.InDelta(t, 200, p.Y, 0.01, "paragraph box y")
	assert.InDelta(t, 65, p.H, 0.01, "paragraph box h")
	// a paragraph already starting a page stays
	r = run(t, reset+`<p style="orphans:20">`+strings.Repeat("x<br>", 12)+`</p>`, 400, 200)
	assert.LessOrEqual(t, find(t, r, "x").Y, 1.0, "first line moved")
}

// TestPageTopMargins checks that a top margin is truncated where it adjoins
// the top of a page, as wkhtmltopdf does: the body's (and anything collapsing
// through it) on the first page, a block's after a forced break, and one
// that crosses a page boundary.
func TestPageTopMargins(t *testing.T) {
	const box = `<div style="height:50px;background:red">X</div>`
	cases := []struct {
		name  string
		html  string
		pageH float64
		want  float64 // y of the red box
	}{
		{"body margin", `<body>` + box, 200, 0},
		{"unpaginated", `<body>` + box, 0, 8},
		{"collapsed child margin", `<body><div style="margin-top:30px;height:50px;background:red"></div>`, 200, 0},
		{"html margin", `<html style="margin-top:10px"><body style="padding-top:1px;margin-top:20px">` + box, 200, 1},
		{"html border", `<html style="margin-top:10px;border-top:2px solid"><body style="padding-top:1px;margin-top:20px">` + box, 200, 23},
		{"html padding", `<html style="padding-top:5px"><body>` + box, 200, 13},
		{"body padding", `<body style="padding-top:1px"><div style="margin-top:30px;height:50px;background:red"></div>`, 200, 31},
		{"body border", `<body style="border-top:1px solid"><div style="margin-top:30px;height:50px;background:red"></div>`, 200, 31},
		{"page-break-before", `<body><div style="height:50px"></div><div style="page-break-before:always;margin-top:30px;height:50px;background:red"></div>`, 200, 200},
		{"page-break-after", `<body><div style="height:50px;page-break-after:always"></div><div style="margin-top:30px;height:50px;background:red"></div>`, 200, 200},
		{"empty page-break-after", `<body><div style="height:50px"></div><div style="page-break-after:always"></div><div style="margin-top:30px;height:50px;background:red"></div>`, 200, 200},
		{"empty page-break-after first", `<body><div style="page-break-after:always"></div><div style="height:50px;background:red"></div>`, 200, 0},
		{"margin across a page break", `<body><div style="height:180px"></div><div style="margin-top:30px;height:50px;background:red"></div>`, 200, 200},
		{"margin before a page break", `<body><div style="height:150px"></div><div style="margin-top:30px;height:10px;background:red"></div>`, 200, 180},
	}
	for _, tc := range cases {
		r := run(t, `<style>div{font:10px/20px Helvetica}</style>`+tc.html, 400, tc.pageH)
		got := rects(r, red)
		if assert.Len(t, got, 1, "%s: red boxes", tc.name) {
			assert.InDelta(t, tc.want, got[0].Y, 0.01, "%s: red box y", tc.name)
		}
	}
}
