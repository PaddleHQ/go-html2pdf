package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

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
