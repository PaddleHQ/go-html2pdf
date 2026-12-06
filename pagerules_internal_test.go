package html2pdf

import (
	"math"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mediaBoxes returns the MediaBox of every page of an uncompressed PDF.
func mediaBoxes(t *testing.T, d *Document) []string {
	t.Helper()
	data, err := d.Bytes()
	require.NoError(t, err)
	boxes := regexp.MustCompile(`/MediaBox \[0 0 ([0-9.]+ [0-9.]+)\]`).FindAllStringSubmatch(string(data), -1)
	out := make([]string, 0, len(boxes))
	for _, m := range boxes {
		out = append(out, m[1])
	}
	return out
}

func TestCSSPageRules(t *testing.T) {
	const a5 = `<style>@page { size: A5 landscape; margin: 5mm }</style><p>x</p>`
	const a4w, a4h = 595, 842           // the page options give whole points
	const a5w, a5h = 210 * mm, 148 * mm // A5 landscape: 210x148mm
	cases := []struct {
		name           string
		html           string
		opts           []Option
		pw, ph         float64
		mt, mr, mb, ml float64
	}{
		{"off by default, as in wkhtmltopdf", a5, nil, a4w, a4h, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{"size and margin", a5, []Option{CSSPageRules(true)}, a5w, a5h, 5 * mm, 5 * mm, 5 * mm, 5 * mm},
		{"page size option wins", a5, []Option{CSSPageRules(true), PageSize("Letter")}, 279.4 * mm, 215.9 * mm, 5 * mm, 5 * mm, 5 * mm, 5 * mm},
		{"orientation option wins", a5, []Option{CSSPageRules(true), Orientation("Portrait")}, 148 * mm, 210 * mm, 5 * mm, 5 * mm, 5 * mm, 5 * mm},
		{"page width option wins", a5, []Option{CSSPageRules(true), PageWidth("100mm"), PageHeight("200mm")}, 567, 283, 5 * mm, 5 * mm, 5 * mm, 5 * mm},
		{"margin options win", a5, []Option{CSSPageRules(true), MarginTop("20mm"), MarginLeft("0")}, a5w, a5h, 20 * mm, 5 * mm, 5 * mm, 0},
		{"bare landscape", `<style>@page { size: landscape }</style>`, []Option{CSSPageRules(true)}, a4h, a4w, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{
			"lengths", `<style>@page { size: 4in 6in; margin: 0.5in 10px 1cm 2% }</style>`,
			[]Option{CSSPageRules(true)},
			288, 432, 36, 7.5, 10 * mm, 0.02 * 288,
		},
		{"ledger is portrait", `<style>@page { size: ledger }</style>`, []Option{CSSPageRules(true)}, 279.4 * mm, 431.8 * mm, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{"margin longhand", `<style>@page { margin-left: 30mm }</style>`, []Option{CSSPageRules(true)}, a4w, a4h, 10 * mm, 10 * mm, 10 * mm, 30 * mm},
		{":first ignored", `<style>@page :first { size: A5; margin: 0 }</style>`, []Option{CSSPageRules(true)}, a4w, a4h, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{"invalid size ignored", `<style>@page { size: A5 A4; margin: 1cm }</style>`, []Option{CSSPageRules(true)}, a4w, a4h, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{"print media only with PrintMediaType", `<style>@media print { @page { size: A5 } }</style>`, []Option{CSSPageRules(true)}, a4w, a4h, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{"print media", `<style>@media print { @page { size: A5 } }</style>`, []Option{CSSPageRules(true), PrintMediaType(true)}, 148 * mm, 210 * mm, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{"margins leaving no room ignored", `<style>@page { margin: 150mm }</style>`, []Option{CSSPageRules(true)}, a4w, a4h, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
		{"size leaving no room ignored", `<style>@page { size: 10mm 10mm }</style>`, []Option{CSSPageRules(true)}, a4w, a4h, 10 * mm, 10 * mm, 10 * mm, 10 * mm},
	}
	for _, tc := range cases {
		d := New(append([]Option{NoPDFCompression(true)}, tc.opts...)...)
		d.AddHTML(tc.html)
		r := render(t, d)
		// Content starts on whole device pixels (0.75pt at 96 dpi).
		snap := func(v float64) float64 { return math.Round(v*96/72) * 72 / 96 }
		for _, v := range []struct {
			name      string
			got, want float64
		}{{"width", r.pw, tc.pw}, {"height", r.ph, tc.ph}, {"top", r.mt, snap(tc.mt)}, {"right", r.mr, tc.mr}, {"bottom", r.mb, tc.mb}, {"left", r.ml, snap(tc.ml)}} {
			assert.InDelta(t, v.want, v.got, 0.01, "%s: %s", tc.name, v.name)
		}
	}

	// The MediaBox and the content position follow; the page scale fits the
	// layout to the new content width.
	d := New(NoPDFCompression(true), CSSPageRules(true))
	d.AddHTML(`<!DOCTYPE html>` + a5)
	boxes := mediaBoxes(t, d)
	assert.Equal(t, []string{"595.276 419.528"}, boxes, "MediaBox")
	data, err := d.Bytes()
	require.NoError(t, err)
	r := render(t, d)
	st := r.objs[0]
	want := (a5w - 10*mm) / (1.25 * (a5w - 10*mm) / 0.75)
	assert.InDelta(t, want, st.scale, 1e-6, "scale")
	// 5mm is 18.9 device px, placed at 19 (14.25pt)
	assert.Contains(t, string(data), "\n1 0 0 1 14.25 14.25 cm\n", "content not translated to the 5mm margins")

	// The first object declaring @page sets the size for every object.
	d = New(CSSPageRules(true))
	d.AddHTML(`<p>no rules</p>`)
	d.AddHTML(`<style>@page { size: A5 }</style><p>A5</p>`)
	d.AddHTML(`<style>@page { size: A3 }</style><p>A3</p>`)
	r = render(t, d)
	assert.InDelta(t, 148*mm, r.pw, 0.01, "document width, want A5")
	assert.InDelta(t, 210*mm, r.ph, 0.01, "document height, want A5")
}

func TestPageSizeValue(t *testing.T) {
	cases := []struct {
		v      string
		w, h   float64
		orient string
		ok     bool
	}{
		{"auto", 0, 0, "", true},
		{"a4", 210 * mm, 297 * mm, "", true},
		{"landscape a3", 297 * mm, 420 * mm, "landscape", true},
		{"b5 portrait", 176 * mm, 250 * mm, "portrait", true},
		{"legal", 215.9 * mm, 355.6 * mm, "", true},
		{"10cm", 100 * mm, 100 * mm, "", true},
		{"8.5in 11in", 612, 792, "", true},
		{"jis-b4", 257 * mm, 364 * mm, "", true},
		{"ledger", 279.4 * mm, 431.8 * mm, "", true},
		{"400Q 2IN", 100 * mm, 144, "", true},
		{"1e1cm 5e1MM", 100 * mm, 50 * mm, "", true},
		{"10cm landscape", 0, 0, "", false},
		{"201in", 0, 0, "", false},
		{"a4 a5", 0, 0, "", false},
		{"portrait landscape", 0, 0, "", false},
		{"-1in 2in", 0, 0, "", false},
		{"50%", 0, 0, "", false},
		{"huge", 0, 0, "", false},
		{"", 0, 0, "", false},
	}
	for _, tc := range cases {
		w, h, orient, ok := pageSizeValue(tc.v)
		assert.Equal(t, tc.ok, ok, "pageSizeValue(%q) ok", tc.v)
		assert.InDelta(t, tc.w, w, 0.01, "pageSizeValue(%q) width", tc.v)
		assert.InDelta(t, tc.h, h, 0.01, "pageSizeValue(%q) height", tc.v)
		assert.Equal(t, tc.orient, orient, "pageSizeValue(%q) orientation", tc.v)
	}
}
