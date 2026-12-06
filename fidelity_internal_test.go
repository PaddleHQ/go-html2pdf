package html2pdf

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestScaleMatchesWkhtmltopdf checks the size of a CSS pixel on the page
// against values measured from wkhtmltopdf 0.12.6 output for the same
// options: the product of the "cm" scale matrices around the content, in
// points per CSS px (with --dpi the device pixel size times dpi/96).
func TestScaleMatchesWkhtmltopdf(t *testing.T) {
	div := func(w int) string {
		return fmt.Sprintf(`<body style="margin:0"><div style="width:%dpx;height:10px;background:red"></div></body>`, w)
	}
	cases := []struct {
		name string
		html string
		g    []Option
		p    []PageOption
		want float64 // wkhtmltopdf, pt per CSS px
	}{
		{"A4 default", div(100), nil, nil, 0.75 * 0.800223},
		{"A4 content 896px", div(896), nil, nil, 0.75 * 0.800223},
		{"Letter", div(100), []Option{PageSize("Letter")}, nil, 0.75 * 0.8},
		{"A5", div(100), []Option{PageSize("A5")}, nil, 0.75 * 0.8},
		{"A3", div(100), []Option{PageSize("A3")}, nil, 0.75 * 0.8},
		{"landscape", div(100), []Option{Orientation("Landscape")}, nil, 0.75 * 0.8},
		{"margins 25mm/7mm", div(100), []Option{MarginLeft("25mm"), MarginRight("7mm")}, nil, 0.75 * 0.800238},
		{"100mm wide page", div(100), []Option{PageWidth("100mm"), PageHeight("200mm")}, nil, 0.75 * 0.800532},
		{"167mm page, no margins", div(100), []Option{PageWidth("167mm"), PageHeight("300mm"), MarginLeft("0"), MarginRight("0")}, nil, 0.75 * 0.800761},
		{"content 1000px", div(1000), nil, nil, 0.75 * 0.717},
		{"content 1434px", div(1434), nil, nil, 0.75 * 0.5},
		{"content 2000px", div(2000), nil, nil, 0.75 * 0.5},
		{"no smart shrinking", div(100), nil, []PageOption{DisableSmartShrinking(true)}, 0.75},
		{"no smart shrinking, 2000px", div(2000), nil, []PageOption{DisableSmartShrinking(true)}, 0.75},
		{"zoom 0.5", div(100), nil, []PageOption{Zoom(0.5)}, 0.5 * 0.75 * 0.800223},
		{"zoom 1.5", div(100), nil, []PageOption{Zoom(1.5)}, 1.5 * 0.75 * 0.800223},
		{"zoom 0.5, content 1000px", div(1000), nil, []PageOption{Zoom(0.5)}, 0.5 * 0.75 * 0.800223},
		{"zoom 1.5, content 1000px", div(1000), nil, []PageOption{Zoom(1.5)}, 1.5 * 0.75 * 0.5},
		{"dpi 72", div(100), []Option{DPI(72)}, nil, 1 * 0.800892 * 72 / 96},
		{"dpi 300", div(100), []Option{DPI(300)}, nil, 0.24 * 0.800214 * 300 / 96},
		{"dpi 300, content 1000px", div(1000), []Option{DPI(300)}, nil, 0.24 * 0.71776 * 300 / 96},
		{"viewport 1280x1024", div(100), nil, []PageOption{ViewportSize("1280x1024")}, 0.75 * 0.800223},
		{"viewport 400x400, content 1000px", div(1000), nil, []PageOption{ViewportSize("400x400")}, 0.75 * 0.717},
	}
	for _, tc := range cases {
		d := New(tc.g...)
		d.AddHTML(tc.html, tc.p...)
		r := render(t, d)
		st := r.objs[0]
		// wkhtmltopdf rounds the content width to whole device pixels;
		// the library does not, a difference of under 0.25%
		assert.InDelta(t, tc.want, st.scale, tc.want*0.0025, "%s: pt per px", tc.name)
		cw := r.pw - r.ml - r.mr
		assert.True(t, near(st.vw*st.scale, cw), "%s: viewport width %v px does not fill the %vpt content width", tc.name, st.vw, cw)
		assert.True(t, near(st.pageH*st.scale, r.ph-r.mt-r.mb), "%s: viewport height %v px does not fill the %vpt content height", tc.name, st.pageH, r.ph-r.mt-r.mb)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }
