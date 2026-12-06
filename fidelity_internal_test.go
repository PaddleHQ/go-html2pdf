package html2pdf

import (
	"fmt"
	"math"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		{"A3", div(100), []Option{PageSize("A3")}, nil, 0.75 * 0.800459},
		{"landscape", div(100), []Option{Orientation("Landscape")}, nil, 0.75 * 0.800459},
		{"margins 12mm", div(100), []Option{MarginLeft("12mm"), MarginRight("12mm")}, nil, 0.75 * 0.800683},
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
		// Within 0.01%, except at 72 dpi where wkhtmltopdf's device pixels
		// do not round as at other resolutions (0.07% off).
		tol := 0.0001
		if tc.name == "dpi 72" {
			tol = 0.001
		}
		assert.InDelta(t, tc.want, st.scale, tc.want*tol, "%s: pt per px", tc.name)
		assert.True(t, near(st.vw*st.scale, r.cw), "%s: viewport width %v px does not fill the %vpt content width", tc.name, st.vw, r.cw)
		// A page is a whole number of CSS px: the nearest, as in wkhtmltopdf,
		// so it can be up to half a px taller than the content height.
		assert.InDelta(t, math.Round(st.pageH), st.pageH, 1e-9, "%s: page height", tc.name)
		assert.InDelta(t, r.ch, st.pageH*st.scale, st.scale/2+0.001,
			"%s: page height %v px does not fill the %vpt content height", tc.name, st.pageH, r.ch)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

// TestPageHeightMatchesWkhtmltopdf checks the page height in CSS px against
// wkhtmltopdf 0.12.6: the tallest unbreakable image that still fits on the
// first page, for each setup. The paper and each margin are rounded to whole
// device pixels and the page is a whole number of CSS px.
func TestPageHeightMatchesWkhtmltopdf(t *testing.T) {
	div := func(w int) string {
		return fmt.Sprintf(`<body style="margin:0"><div style="width:%dpx;height:10px;background:red"></div></body>`, w)
	}
	margins := func(top, bottom string) []Option { return []Option{MarginTop(top), MarginBottom(bottom)} }
	cases := []struct {
		name string
		html string
		g    []Option
		p    []PageOption
		want float64
	}{
		{"A4 default", div(100), nil, nil, 1308},
		{"A4 15mm", div(100), margins("15mm", "15mm"), nil, 1261},
		{"A4 12.7mm", div(100), margins("12.7mm", "12.7mm"), nil, 1283},
		{"A4 5mm", div(100), margins("5mm", "5mm"), nil, 1356},
		{"A4 7mm and 13mm", div(100), margins("7mm", "13mm"), nil, 1310},
		{"A4 20mm", div(100), []Option{Margins("20mm", "20mm", "20mm", "20mm")}, nil, 1213},
		{"A5", div(100), []Option{PageSize("A5")}, nil, 896},
		{"Letter", div(100), []Option{PageSize("Letter")}, nil, 1225},
		{"Legal", div(100), []Option{PageSize("Legal")}, nil, 1585},
		{"dpi 300", div(100), append(margins("7mm", "13mm"), DPI(300)), nil, 1308},
		{"no smart shrinking", div(100), margins("7mm", "13mm"), []PageOption{DisableSmartShrinking(true)}, 1048},
		{"zoom 1.5", div(100), margins("7mm", "13mm"), []PageOption{Zoom(1.5)}, 873},
		{"zoom 0.7", div(100), nil, []PageOption{Zoom(0.7)}, 1869},
		{"content 1200px", div(1200), nil, nil, 1752},
	}
	for _, tc := range cases {
		d := New(tc.g...)
		d.AddHTML(tc.html, tc.p...)
		assert.InDelta(t, tc.want, render(t, d).objs[0].pageH, 0.001, tc.name)
	}
}

// TestHeadersUseThePageScale checks that HTML headers are shrunk like the
// page, while text headers keep their font size in points.
func TestHeadersUseThePageScale(t *testing.T) {
	d := New(NoPDFCompression(true))
	d.AddHTML(`<p style="font-size:20px">body</p>`, HeaderCenter("Head"), HeaderFontSize(11))
	r := render(t, d)
	require.InDelta(t, 0.6, r.objs[0].scale, 0.001, "scale")
	pdf, err := d.Bytes()
	require.NoError(t, err)
	assert.Contains(t, string(pdf), " 11 Tf", "text header is not drawn at 11pt")
	assert.Contains(t, string(pdf), " 20 Tf", "body text is not drawn at 20px inside the page scale")
}

// TestCanvasBackground checks the canvas fill against wkhtmltopdf: across
// the content area only, down to the end of the document, and at least one
// page in quirks mode.
func TestCanvasBackground(t *testing.T) {
	// A4: 896px wide at 717/896 device px per CSS px, 1308px pages.
	const s = 537.75 / 896
	const ch = 1308 * s
	cases := []struct {
		name string
		html string
		opts []PageOption
		want []float64 // fill height per page in points; none when empty
	}{
		// wkhtmltopdf: 896x58px: the body's top margin is dropped at the
		// top of the page, its bottom margin kept.
		{"short standards page", `<!DOCTYPE html><body style="background:#ccc"><div style="height:50px"></div></body>`, nil, []float64{58 * s}},
		{"short quirks page", `<body style="background:#ccc"><div style="height:50px"></div></body>`, nil, []float64{ch}},
		{"root background", `<!DOCTYPE html><html style="background:#ccc"><body style="margin:0"><div style="height:50px"></div></body></html>`, nil, []float64{50 * s}},
		// wkhtmltopdf: 1308px, 1308px, then 384px
		{"three pages", `<!DOCTYPE html><body style="background:#ccc;margin:0"><div style="height:3000px"></div></body>`, nil, []float64{ch, ch, 384 * s}},
		{"three pages, quirks", `<body style="background:#ccc;margin:0"><div style="height:3000px"></div></body>`, nil, []float64{ch, ch, 384 * s}},
		{"no background", `<!DOCTYPE html><body style="background:#ccc"><div style="height:50px"></div></body>`, []PageOption{NoBackground(true)}, nil},
	}
	fill := regexp.MustCompile(`(?m)^0\.8 g\n28\.5 28\.5 537\.75 ([0-9.]+) re f$`)
	for _, tc := range cases {
		d := New(NoPDFCompression(true))
		d.AddHTML(tc.html, tc.opts...)
		data, err := d.Bytes()
		require.NoError(t, err)
		fills := fill.FindAllStringSubmatch(string(data), -1)
		got := make([]float64, 0, len(fills))
		for _, m := range fills {
			var h float64
			_, _ = fmt.Sscan(m[1], &h)
			got = append(got, h)
		}
		if !assert.Len(t, got, len(tc.want), "%s: fills", tc.name) {
			continue
		}
		for i := range got {
			assert.InDelta(t, tc.want[i], got[i], 0.01, "%s: page %d fill height", tc.name, i+1)
		}
	}
}
