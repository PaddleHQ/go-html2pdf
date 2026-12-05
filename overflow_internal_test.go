package html2pdf

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/layout"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var streamRE = regexp.MustCompile(`(?s)stream\r?\n(.*?)endstream`)

// pageStreams returns the content streams of an uncompressed PDF in page
// order.
func pageStreams(t *testing.T, d *Document) []string {
	t.Helper()
	data, err := d.Bytes()
	require.NoError(t, err)
	var out []string
	for _, m := range streamRE.FindAllSubmatch(data, -1) {
		if s := string(m[1]); strings.Contains(s, " cm\n") {
			out = append(out, s)
		}
	}
	return out
}

// balanced reports whether the q and Q operators of a content stream nest.
func balanced(s string) bool {
	depth := 0
	for l := range strings.SplitSeq(s, "\n") {
		switch l {
		case "q":
			depth++
		case "Q":
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

// TestOverflowClipInPDF checks that a child wider than its overflow:hidden
// parent is drawn inside a clip to the parent's padding box, as
// wkhtmltopdf does.
func TestOverflowClipInPDF(t *testing.T) {
	d := New(NoPDFCompression(true))
	d.AddHTML(`<body style="margin:0"><div style="overflow:hidden;width:200px;height:60px;padding:10px;border:5px solid #000">` +
		`<div style="width:400px;height:100px;background:#f00"></div></div></body>`)
	pages := pageStreams(t, d)
	require.Len(t, pages, 1)
	s := pages[0]
	clip := strings.Index(s, "q\n5 5 220 80 re W n\n")
	red := strings.Index(s, "1 0 0 rg\n15 15 400 100 re f\n")
	require.GreaterOrEqual(t, clip, 0, "red child not drawn inside the padding box clip:\n%s", s)
	require.GreaterOrEqual(t, red, clip, "red child not drawn inside the padding box clip:\n%s", s)
	assert.GreaterOrEqual(t, strings.Index(s[red:], "\nQ\n"), 0, "clip not restored after the child")
	assert.True(t, balanced(s), "unbalanced q/Q")
}

// TestOverflowClipAcrossPages checks that a clipped box spanning pages
// gets a balanced clip on every page its content reaches.
func TestOverflowClipAcrossPages(t *testing.T) {
	d := New(NoPDFCompression(true))
	d.AddHTML(`<body style="margin:0"><div style="overflow:hidden;width:300px">` +
		strings.Repeat(`<div style="height:500px;border-bottom:1px solid #000">x</div>`, 6) + `</div></body>`)
	pages := pageStreams(t, d)
	require.GreaterOrEqual(t, len(pages), 3, "pages")
	for i, s := range pages {
		assert.Contains(t, s, "0 0 300 3006 re W n", "page %d lacks the clip", i+1)
		assert.True(t, balanced(s), "page %d: unbalanced q/Q", i+1)
	}
}

// TestZIndexPaintOrder checks that of two overlapping absolutely positioned
// boxes the one with the higher z-index is painted last, whatever the
// document order.
func TestZIndexPaintOrder(t *testing.T) {
	d := New(NoPDFCompression(true))
	d.AddHTML(`<body style="margin:0">
		<div style="position:absolute;top:0;left:0;width:50px;height:50px;background:#f00;z-index:2"></div>
		<div style="position:absolute;top:20px;left:20px;width:50px;height:50px;background:#00f;z-index:1"></div>
		<div style="position:absolute;top:40px;left:40px;width:50px;height:50px;background:#0f0;z-index:-1"></div>
		<p>flow</p></body>`)
	s := pageStreams(t, d)[0]
	green, text := strings.Index(s, "0 1 0 rg"), strings.Index(s, "BT")
	blue, red := strings.Index(s, "0 0 1 rg"), strings.Index(s, "1 0 0 rg")
	assert.True(t, green >= 0 && green < text && text < blue && blue < red, "paint order green %d, text %d, blue %d, red %d; want ascending", green, text, blue, red)
}

// TestFixedPosition checks position: fixed the way wkhtmltopdf 0.12.6
// prints it: against the initial containing block, not the nearest
// positioned ancestor, painted once rather than repeated on every page.
func TestFixedPosition(t *testing.T) {
	d := goldenDoc()
	d.AddHTML(`<!DOCTYPE html><body style="margin:0">
		<div style="position:relative;margin:100px"><div style="position:fixed;top:10px;left:10px;width:50px;height:20px;background:#f00"></div></div>
		<div style="height:5000px"></div></body>`)
	r := render(t, d)
	st := r.objs[0]
	require.GreaterOrEqual(t, st.pages, 3, "pages")
	found := 0
	for p := range st.pages {
		for _, it := range st.buckets[p] {
			if it.Kind == layout.IRect && it.Color == (layout.Color{R: 1, A: 1}) {
				found++
				assert.Equal(t, 0, p, "fixed box on page %d; want page 1", p+1)
				assert.InDelta(t, 10, it.X, 1e-9, "fixed box x")
				assert.InDelta(t, 10, it.Y, 1e-9, "fixed box y")
			}
		}
	}
	assert.Equal(t, 1, found, "fixed box paint count")
}

// TestLinksClippedByOverflow checks that a link annotation does not reach
// outside an overflow:hidden ancestor.
func TestLinksClippedByOverflow(t *testing.T) {
	d := New(NoPDFCompression(true))
	d.AddHTML(`<body style="margin:0;font:20px Helvetica"><div style="overflow:hidden;width:100px;height:30px">` +
		`<a href="https://example.com/in" style="white-space:nowrap">a long link text running out of the box</a></div>` +
		`<div style="overflow:hidden;height:30px"><div style="margin-top:40px"><a href="https://example.com/hidden">hidden</a></div></div></body>`)
	data, err := d.Bytes()
	require.NoError(t, err)
	s := string(data)
	assert.NotContains(t, s, "example.com/hidden", "a link clipped away entirely still has an annotation")
	m := regexp.MustCompile(`/Rect \[([0-9.]+) [0-9.]+ ([0-9.]+) [0-9.]+\][^>]*example\.com/in`).FindStringSubmatch(s)
	require.NotNil(t, m, "no annotation for the visible link")
	// the clip ends at the 28.5pt margin (38 device px) plus 100px at 537.75/896 pt/px
	x1, _ := strconv.ParseFloat(m[2], 64)
	assert.LessOrEqual(t, x1, 28.5+100*537.75/896+0.001, "link annotation reaches past the clip")
}
