package layout

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// paintTest paints display items on one uncompressed PDF page.
type paintTest struct {
	t   *testing.T
	doc *pdf.Document
	p   Painter
}

func newPaintTest(t *testing.T) *paintTest {
	t.Helper()
	return newPaintTestTagged(t, false)
}

func newPaintTestTagged(t *testing.T, tagged bool) *paintTest {
	t.Helper()
	doc := pdf.New()
	doc.SetCompression(false)
	require.NoError(t, doc.SetTagged(tagged))
	return &paintTest{t: t, doc: doc, p: Painter{Page: doc.AddPage(600, 800)}}
}

// content paints items and returns the page's content stream after
// checking that every path is built, then painted, with no state changes
// in between.
func (pt *paintTest) content(items ...Item) string {
	t := pt.t
	t.Helper()
	pt.p.Page.Save()
	pt.p.Draw(items)
	pt.p.Page.Restore()
	var buf bytes.Buffer
	_, err := pt.doc.WriteTo(&buf)
	require.NoError(t, err)
	s := buf.String()
	const start = " cm\nq\n" // after the page's y-down transform and our Save
	i := strings.Index(s, start)
	require.GreaterOrEqual(t, i, 0, "no page content stream")
	s = s[i+len(start):]
	s, _, _ = strings.Cut(s, "\nendstream")
	s = strings.TrimSuffix(s, "Q\n")
	checkPaths(t, s)
	return s
}

// pngData is a 2x2 PNG.
func pngData(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	return buf.Bytes()
}

var (
	pathOps  = ascii.Words("m l c v y h re")
	paintOps = ascii.Words("f f* F S s B B* b b* n")
	clipOps  = ascii.Words("W W*")
)

// checkPaths fails unless every painting or clipping operator ends a path
// and no other operator interrupts one (ISO 32000-1 §8.5.1). Text objects
// are skipped.
func checkPaths(t *testing.T, content string) {
	t.Helper()
	inPath, inText := false, false
	for tok := range strings.FieldsSeq(content) {
		if !isOperator(tok) {
			continue
		}
		switch {
		case tok == "BT" || tok == "ET":
			inText = tok == "BT"
		case inText:
		case pathOps.Has(tok):
			inPath = true
		case clipOps.Has(tok):
			assert.True(t, inPath, "clip without a path in:\n%s", content)
		case paintOps.Has(tok):
			assert.True(t, inPath, "%s without a path in:\n%s", tok, content)
			inPath = false
		default:
			assert.False(t, inPath, "%s inside a path in:\n%s", tok, content)
		}
	}
	assert.False(t, inPath, "unfinished path in:\n%s", content)
}

func isOperator(tok string) bool {
	for _, r := range tok {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '*' && r != '\'' && r != '"' {
			return false
		}
	}
	return tok != ""
}

func TestPaintRects(t *testing.T) {
	red := Color{R: 1, A: 1}
	blue := Color{B: 1, A: 1}
	got := newPaintTest(t).content(
		Item{Kind: IRect, X: 10, Y: 20, W: 30, H: 40, Color: red},
		Item{Kind: IRect, X: 0, Y: 0, W: 10, H: 10, Color: Color{R: 1, A: 0.5}},
		Item{Kind: IRect, X: 0, Y: 0, W: 0, H: 10, Color: red}, // empty: nothing
		Item{Kind: IRect, X: 0, Y: 0, W: 10, H: 10, Color: red, Deco: &Deco{Radius: circular(2), Alpha: 1}},
		Item{Kind: INone, W: 10, H: 10, Color: blue},
	)
	assert.Equal(t, `1 0 0 rg
10 20 30 40 re f
/GS1 gs
0 0 10 10 re f
/GS2 gs
2 0 m
8 0 l
9.105 0 10 0.895 10 2 c
10 8 l
10 9.105 9.105 10 8 10 c
2 10 l
0.895 10 0 9.105 0 8 c
0 2 l
0 0.895 0.895 0 2 0 c
h
f
`, got)
}

func TestPaintBorders(t *testing.T) {
	black := Color{A: 1}
	side := func(s BorderStyle) *Deco {
		return &Deco{BW: [4]float64{3, 3, 3, 3}, BS: [4]BorderStyle{s, s, s, s}, BC: [4]Color{black, black, black, black}, Alpha: 1}
	}
	for _, tc := range []struct {
		style BorderStyle
		want  []string
	}{
		{borderSolid, []string{"0 0 m\n100 0 l\n97 3 l\n3 3 l\nh\nf"}},
		{borderDashed, []string{"[9 9] 0 d", "1.5 1.5 m 98.5 1.5 l S", "[] 0 d"}},
		{borderDotted, []string{"[3 3] 0 d"}},
		{borderDouble, []string{"0 0 m\n100 0 l\n99 1 l\n1 1 l\nh\nf", "2 2 m\n98 2 l\n97 3 l\n3 3 l\nh\nf"}},
		{borderInset, []string{"0 0 m\n100 0 l\n97 3 l\n3 3 l\nh\nf"}},
		{borderGroove, []string{"0 0 m\n100 0 l"}},
	} {
		got := newPaintTest(t).content(Item{Kind: IRect, W: 100, H: 50, Deco: side(tc.style)})
		for _, w := range tc.want {
			assert.Contains(t, got, w, "%v", tc.style)
		}
	}

	// a rounded uniform border is stroked along the middle of the band
	d := side(borderSolid)
	d.Radius = circular(10)
	got := newPaintTest(t).content(Item{Kind: IRect, W: 100, H: 50, Deco: d})
	assert.Contains(t, got, "3 w\n10 1.5 m\n90 1.5 l\n")
	assert.Contains(t, got, "S\n")

	// a rounded border wider than half the box covers all of it
	d = side(borderSolid)
	d.BW = [4]float64{50, 50, 50, 50}
	d.Radius = circular(5)
	got = newPaintTest(t).content(Item{Kind: IRect, W: 50, H: 50, Deco: d})
	assert.Contains(t, got, "50 w\n5 0 m\n")
	assert.NotContains(t, got, "S\n")

	// a hidden or transparent side draws nothing
	d = side(borderSolid)
	d.BW = [4]float64{0, 0, 0, 0}
	assert.Empty(t, newPaintTest(t).content(Item{Kind: IRect, W: 100, H: 50, Deco: d}))
}

func TestBorderHelpers(t *testing.T) {
	c := Color{R: 1, G: 0.5, B: 0.25, A: 0.5}
	dim := shade(c, 0.6)
	assert.InDeltaSlice(t, []float64{0.6, 0.3, 0.15, 0.5}, []float64{dim.R, dim.G, dim.B, dim.A}, 1e-9, "shaded keeps alpha")
	assert.Equal(t, c, sideColor(c, borderSolid, top))
	assert.Equal(t, dim, sideColor(c, borderInset, top))
	assert.Equal(t, c, sideColor(c, borderInset, bottom))
	assert.Equal(t, dim, sideColor(c, borderOutset, right))
	assert.Equal(t, c, sideColor(c, borderOutset, left))
	assert.Equal(t, shade(c, 0.8), sideColor(c, borderRidge, left))

	d := &Deco{BW: [4]float64{1, 1, 1, 1}}
	assert.True(t, uniformBorder(d))
	d.BS[2] = borderDashed
	assert.False(t, uniformBorder(d))
	assert.False(t, uniformBorder(&Deco{}), "no border")

	x, y := lerp([2]float64{0, 10}, [2]float64{10, 20}, 0.25)
	assert.InDelta(t, 2.5, x, 1e-9)
	assert.InDelta(t, 12.5, y, 1e-9)
}

func TestPaintShapesAndControls(t *testing.T) {
	blue := Color{B: 1, A: 1}
	got := newPaintTest(t).content(
		Item{Kind: IEllipse, X: 0, Y: 0, W: 10, H: 10, Color: blue},
		Item{Kind: IEllipse, X: 20, Y: 0, W: 16, H: 16, Color: blue, Ring: true},
		Item{Kind: IEllipse, W: 0, H: 10, Color: blue}, // empty: no path
		Item{Kind: ICheck, X: 40, Y: 0, W: 13, H: 13, On: true},
		Item{Kind: ICheck, X: 60, Y: 0, W: 13, H: 13, Radio: true, On: true},
		Item{Kind: ICheck, X: 80, Y: 0, W: 13, H: 13, Radio: true},
		Item{Kind: IField, X: 0, Y: 0, W: 10, H: 10, Name: "f"},
		Item{Kind: ILink, X: 0, Y: 0, W: 10, H: 10, URL: "#x"},
	)
	assert.Contains(t, got, "0 0 1 rg\n10 5 m\n")
	assert.Contains(t, got, "0 0 1 RG\n2 w\n35 8 m\n", "ring inset by half its line width")
	assert.Contains(t, got, "40.5 0.5 12 12 re f\n40.5 0.5 12 12 re S\n", "checkbox")
	assert.Contains(t, got, "0.15 G\n1.857 w\n42.86 6.76 m\n", "check mark")
	assert.Contains(t, got, "0.15 g\n69.1 6.5 m\n", "radio dot")
	assert.Equal(t, 2, strings.Count(got, "92.5 6.5 m\n"), "an empty radio button is filled and stroked")
}

func TestPaintText(t *testing.T) {
	r := run(t, reset+`<p style="color:rgba(0,0,255,.5);letter-spacing:1px;word-spacing:2px">Hi there</p>`, 400, 0)
	got := newPaintTest(t).content(r.Items...)
	assert.Contains(t, got, "0 0 1 rg\n/GS1 gs\nBT ")
	assert.Contains(t, got, " 1 Tc 2 Tw ")
	assert.Contains(t, got, "(Hi there) Tj\nET\n")

	// transparent text paints nothing
	it := find(t, r, "Hi there")
	it.Color.A = 0
	assert.Empty(t, newPaintTest(t).content(it))
}

func TestPaintImages(t *testing.T) {
	pt := newPaintTest(t)
	img, err := pt.doc.AddImage(pngData(t), pdf.ImageOptions{})
	require.NoError(t, err)
	var asked []string
	var vectors int
	pt.p.Image = func(src string, _, _ float64) *pdf.Image {
		asked = append(asked, src)
		if src == "missing" {
			return nil
		}
		return img
	}
	pt.p.Vector = func(src string) func(x, y, w, h float64) {
		if src != "svg" {
			return nil
		}
		return func(_, _, _, _ float64) { vectors++ }
	}
	got := pt.content(
		Item{Kind: IImage, X: 1, Y: 2, W: 30, H: 40, Src: "png", Color: Color{A: 1}},
		Item{Kind: IImage, X: 1, Y: 2, W: 30, H: 40, Src: "svg", Color: Color{A: 1}},
		Item{Kind: IImage, X: 1, Y: 2, W: 30, H: 40, Src: "missing", Color: Color{A: 1}},
		Item{Kind: IImage, X: 1, Y: 2, W: 0, H: 40, Src: "png", Color: Color{A: 1}},
	)
	assert.Equal(t, []string{"png", "missing"}, asked, "raster lookups")
	assert.Equal(t, 1, vectors, "vector draws")
	assert.Equal(t, 1, strings.Count(got, " Do"), "one raster image drawn")
}

func TestPaintBackgroundImages(t *testing.T) {
	tiles := func(d Deco, w, h float64) int {
		pt := newPaintTest(t)
		n := 0
		pt.p.Vector = func(string) func(x, y, w, h float64) {
			return func(_, _, _, _ float64) { n++ }
		}
		d.Img, d.Alpha = "bg", 1
		got := pt.content(Item{Kind: IRect, W: w, H: h, Deco: &d})
		if n > 0 {
			assert.Contains(t, got, "W n", "tiles are clipped to the box")
		}
		return n
	}
	assert.Equal(t, 12, tiles(Deco{IW: 10, IH: 10}, 40, 30), "repeat")
	assert.Equal(t, 4, tiles(Deco{IW: 10, IH: 10, Repeat: "repeat-x"}, 40, 30), "repeat-x")
	assert.Equal(t, 3, tiles(Deco{IW: 10, IH: 10, Repeat: "repeat-y"}, 40, 30), "repeat-y")
	assert.Equal(t, 1, tiles(Deco{IW: 10, IH: 10, Repeat: "no-repeat"}, 40, 30), "no-repeat")
	assert.Equal(t, 1, tiles(Deco{IW: 10, IH: 10, Repeat: "no-repeat", Radius: circular(4)}, 40, 30), "rounded clip")
	assert.Equal(t, 0, tiles(Deco{IW: 1, IH: 1}, 1000, 1000), "more than 4000 tiles are skipped")
	assert.Equal(t, 0, tiles(Deco{IW: 10, IH: 10, BW: [4]float64{20, 20, 20, 20}}, 40, 30), "no padding box")

	// a raster background that cannot be loaded draws nothing
	pt := newPaintTest(t)
	pt.p.Image = func(string, float64, float64) *pdf.Image { return nil }
	assert.Empty(t, pt.content(Item{Kind: IRect, W: 40, H: 30, Deco: &Deco{Img: "x", IW: 10, IH: 10, Alpha: 1}}))
}

func TestBackgroundGeometry(t *testing.T) {
	for _, tc := range []struct {
		size   string
		iw, ih float64
	}{
		{"", 20, 10},
		{"cover", 200, 100},
		{"contain", 100, 50},
		{"50px", 50, 25},
		{"auto 30px", 60, 30},
		{"50% 10px", 50, 10},
	} {
		w, h := bgSize(&Deco{IW: 20, IH: 10, Size: tc.size}, 100, 100)
		assert.InDelta(t, tc.iw, w, 1e-9, "%q width", tc.size)
		assert.InDelta(t, tc.ih, h, 1e-9, "%q height", tc.size)
	}

	for _, tc := range []struct {
		pos    string
		ox, oy float64
	}{
		{"", 0, 0},
		{"center", 50, 20},
		{"right bottom", 100, 40},
		{"bottom", 50, 40},
		{"top right", 100, 0},
		{"25% 10px", 25, 10},
		{"left bogus", 0, 0},
	} {
		ox, oy := bgOffset(tc.pos, 100, 40)
		assert.InDelta(t, tc.ox, ox, 1e-9, "%q x", tc.pos)
		assert.InDelta(t, tc.oy, oy, 1e-9, "%q y", tc.pos)
	}

	lo, hi := tileRange(true, 10, 100, 25, 20)
	assert.InDelta(t, -5, lo, 1e-9, "tiles start before the box")
	assert.InDelta(t, 110, hi, 1e-9)
	lo, hi = tileRange(false, 10, 100, 25, 20)
	assert.InDelta(t, 35, lo, 1e-9)
	assert.InDelta(t, 55, hi, 1e-9)
}

func TestPaintStops(t *testing.T) {
	items := make([]Item, 3*checkEvery)
	for i := range items {
		items[i] = Item{Kind: IRect, X: float64(i), W: 1, H: 1, Color: Color{A: 1}}
	}
	pt := newPaintTest(t)
	polls := 0
	pt.p.Stop = func() bool {
		polls++
		return polls == 2
	}
	got := pt.content(items...)
	assert.Equal(t, 2, polls)
	assert.Equal(t, 2*checkEvery-1, strings.Count(got, " re f"), "items painted before the second poll")
}

// circular returns the radii of four circular corners of radius r.
func circular(r float64) [4][2]float64 {
	c := [2]float64{r, r}
	return [4][2]float64{c, c, c, c}
}

func TestBackgroundImageOpacityEndsWithItsClip(t *testing.T) {
	pt := newPaintTest(t)
	pt.p.Vector = func(string) func(x, y, w, h float64) { return func(_, _, _, _ float64) {} }
	half := Color{R: 1, A: 0.5}
	got := pt.content(
		Item{Kind: IRect, W: 40, H: 30, Deco: &Deco{Img: "bg", IW: 10, IH: 10, Repeat: "no-repeat", Alpha: 0.5}},
		Item{Kind: IRect, Y: 40, W: 40, H: 30, Color: half},
	)
	_, after, ok := strings.Cut(got, "Q\n")
	require.True(t, ok, "the background image restores its clip")
	assert.Contains(t, after, " gs", "the next fill sets its opacity again")
}

func TestPaintClips(t *testing.T) {
	red := Color{R: 1, A: 1}
	got := newPaintTest(t).content(
		Item{Kind: IClipPush, X: 1, Y: 2, W: 30, H: 40},
		Item{Kind: IRect, W: 5, H: 5, Color: Color{R: 1, A: 0.5}},
		Item{Kind: IClipPush, W: 10, H: 10, Deco: &Deco{Radius: circular(2)}},
		Item{Kind: IClipPop},
		Item{Kind: IClipPush, W: -5, H: 10, Deco: &Deco{Radius: circular(2)}},
		Item{Kind: IClipPop},
		Item{Kind: IClipPop},
		Item{Kind: IClipPop}, // unbalanced: ignored
		Item{Kind: IRect, W: 5, H: 5, Color: red},
		Item{Kind: IClipPush, W: 5, H: 5}, // left open: closed by Draw
	)
	assert.Equal(t, `q
1 2 30 40 re W n
1 0 0 rg
/GS1 gs
0 0 5 5 re f
q
2 0 m
8 0 l
9.105 0 10 0.895 10 2 c
10 8 l
10 9.105 9.105 10 8 10 c
2 10 l
0.895 10 0 9.105 0 8 c
0 2 l
0 0.895 0.895 0 2 0 c
h
W n
Q
q
0 0 0 10 re W n
Q
Q
1 0 0 rg
0 0 5 5 re f
q
0 0 5 5 re W n
Q
`, got, "the opacity of a clip's content ends with the clip")
}

func TestPaintMarksTaggedContent(t *testing.T) {
	pt := newPaintTestTagged(t, true)
	p := pt.doc.AddStructElem(nil, pdf.StructP)
	fig := pt.doc.AddStructElem(nil, pdf.StructFigure)
	elems := map[int32]*pdf.StructElem{1: p, 2: fig}
	pt.p.Struct = func(tag int32) *pdf.StructElem { return elems[tag] }
	pt.p.Image = func(string, float64, float64) *pdf.Image { return nil }
	r := run(t, reset+`<p>abc</p>`, 400, 0)
	text := find(t, r, "abc")
	text.Tag = 1
	rtl := text
	rtl.RTL = true
	hidden := text
	hidden.Color.A = 0
	got := pt.content(
		text, text, // one sequence
		Item{Kind: IRect, W: 5, H: 5, Color: Color{A: 1}}, // an artifact
		hidden, // draws nothing: no sequence
		Item{Kind: ILink, W: 5, H: 5, URL: "#x", Tag: 1}, // likewise
		Item{Kind: IClipPush, W: 50, H: 50},
		rtl, // its own sequence, with the logical text
		Item{Kind: IImage, X: 1, Y: 2, W: 3, H: 4, Src: "x", Tag: 2},
		Item{Kind: IEllipse, W: 2, H: 2, Color: Color{A: 1}},
		Item{Kind: IClipPop},
	)
	var marks []string
	for line := range strings.Lines(got) {
		if strings.Contains(line, "BDC") || strings.Contains(line, "BMC") || strings.Contains(line, "EMC") {
			marks = append(marks, strings.TrimSpace(line))
		}
	}
	assert.Equal(t, []string{
		"/P << /MCID 0 >> BDC", "EMC",
		"/Artifact BMC", "EMC",
		"/P << /MCID 1 /ActualText (cba) >> BDC", "EMC",
		"/Figure << /MCID 2 >> BDC", "EMC",
		"/Artifact BMC", "EMC",
	}, marks)

	// right-to-left text is mirrored back into logical order
	assert.Equal(t, "(a]", logicalText("[a)"))
}
