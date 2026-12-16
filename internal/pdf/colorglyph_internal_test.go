package pdf

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	crown   = "\U0001F451"
	crownCP = 0x1F451
)

func notoColor(t testing.TB) *font.Face {
	t.Helper()
	c := font.NewEmptyCollection()
	require.NoError(t, c.AddFile("../font/testdata/noto-colrv1-subset.ttf"))
	f := c.Match([]string{"Noto Color Emoji"}, 400, false)
	require.True(t, f.HasColorGlyphs())
	return f
}

// pagesOf returns the content stream of each page of a rendered document.
func pagesOf(t *testing.T, data []byte) []string {
	t.Helper()
	p := parsePDF(t, data)
	ids := p.find("/Type /Page ")
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(p.data(t, refOf(t, p.objs[id].dict, "/Contents"))))
	}
	return out
}

func newTestDoc() *Document {
	d := New()
	d.SetCompression(false)
	return d
}

func TestColorGlyphDrawn(t *testing.T) {
	f := notoColor(t)
	gid := f.GlyphID(crownCP)
	helv := font.Standard("Helvetica")
	d := newTestDoc()
	p := d.AddPage(200, 100)
	p.DrawText(helv, 10, 10, 20, "before", 0, 0)
	p.DrawText(f, 20, 10, 50, crown, 0, 0)
	p.DrawText(helv, 10, 10, 80, "after", 0, 0)
	data := render(t, d)
	content := pagesOf(t, data)[0]

	assert.Regexp(t, fmt.Sprintf(`3 Tr <%04X> Tj 0 Tr`, gid), content, "invisible text, then the page's mode")
	assert.Regexp(t, `ET\nq\n[-\d. ]+ cm\n/\w+ Do\nQ\n`, content, "the form is painted after the text object")
	assert.Contains(t, content, "(before) Tj")
	assert.Contains(t, content, "(after) Tj")
	assert.NotContains(t, content, "/Artifact", "untagged")
	assert.Contains(t, string(data), fmt.Sprintf("<%04X> <D83DDC51>", gid), "ToUnicode maps the glyph to the crown")
	assert.Contains(t, string(data), "/Subtype /Form")
}

func TestColorGlyphFormShared(t *testing.T) {
	f := notoColor(t)
	d := newTestDoc()
	p1 := d.AddPage(200, 100)
	p1.DrawText(f, 20, 10, 50, crown, 0, 0)
	p1.SetFillColor(1, 0, 0)
	p1.DrawText(f, 30, 60, 50, crown, 0, 0)
	p2 := d.AddPage(200, 100)
	p2.DrawText(f, 20, 10, 50, crown, 0, 0)

	assert.Len(t, d.colorGlyphs, 1)
	assert.Len(t, d.groups, 1, "one form, whatever the size, color and page")
	data := render(t, d)
	for i, c := range pagesOf(t, data) {
		assert.Equal(t, []int{2, 1}[i], strings.Count(c, " Do\n"), "page %d", i)
	}
	assert.Equal(t, 1, strings.Count(string(data), "/Type /XObject /Subtype /Form"))
}

func TestColorGlyphKeepsTextRenderMode(t *testing.T) {
	f := notoColor(t)
	gid := f.GlyphID(crownCP)
	d := newTestDoc()
	p := d.AddPage(200, 100)
	p.SetTextRenderMode(TextStroke)
	p.DrawText(f, 20, 10, 50, "a"+crown+"b", 0, 0)
	content := pagesOf(t, render(t, d))[0]

	assert.Regexp(t, fmt.Sprintf(`1 Tr\nBT [^\n]*<0000> Tj 3 Tr <%04X> Tj 1 Tr <0000> Tj`, gid), content)
	assert.NotContains(t, content, "0 Tr")
}

func TestColorGlyphTaggedArtifact(t *testing.T) {
	f := notoColor(t)
	d := newTestDoc()
	require.NoError(t, d.SetTagged(true))
	d.AddPage(200, 100).DrawText(f, 20, 10, 30, crown, 0, 0) // no marked content open
	content := pagesOf(t, render(t, d))[0]

	assert.Regexp(t, `ET\n/Artifact BMC\nq\n[-\d. ]+ cm\n/\w+ Do\nQ\nEMC\n`, content)
}

func TestColorGlyphInsideOpenTag(t *testing.T) {
	f := notoColor(t)
	d := newTestDoc()
	require.NoError(t, d.SetTagged(true))
	para := d.AddStructElem(nil, "P")
	p := d.AddPage(200, 100)
	p.BeginTagged(para, "")
	p.DrawText(f, 20, 10, 70, crown, 0, 0)
	p.FillRect(0, 0, 1, 1) // closes the text object while the element is open
	p.EndMarked()
	content := pagesOf(t, render(t, d))[0]

	assert.Regexp(t, `/P << /MCID 0 >> BDC\nBT [^\n]*\nET\nq\n[-\d. ]+ cm\n/\w+ Do\nQ\n`, content)
	assert.NotContains(t, content, "/Artifact")
}

// A color glyph that ends an element's text, which EndMarked closes, is
// painted inside the element, not as a nested artifact.
func TestColorGlyphEndingOpenTag(t *testing.T) {
	f := notoColor(t)
	d := newTestDoc()
	require.NoError(t, d.SetTagged(true))
	para := d.AddStructElem(nil, "P")
	p := d.AddPage(200, 100)
	p.BeginTagged(para, "")
	p.DrawText(f, 20, 10, 70, crown, 0, 0)
	p.EndMarked()
	content := pagesOf(t, render(t, d))[0]

	assert.Regexp(t, `/P << /MCID 0 >> BDC\nBT [^\n]*\nET\nq\n[-\d. ]+ cm\n/\w+ Do\nQ\nEMC\n`, content)
	assert.NotContains(t, content, "/Artifact")
}

func TestColorGlyphWithoutColorDrawing(t *testing.T) {
	f := notoColor(t)
	d := newTestDoc()
	p := d.AddPage(200, 100)
	p.DrawText(f, 20, 10, 50, "\u200D", 0, 0)
	content := pageContents(t, d)[0]
	assert.NotContains(t, content, "Tr")
	assert.NotContains(t, content, " Do")
	assert.Empty(t, d.colorGlyphs)
	assert.Nil(t, d.colorGlyphForm(font.Standard("Helvetica"), 1, rgb{}), "a face without COLR")
}

// ---- the painter, on synthetic paints ----

var square = []font.Segment{
	{Op: font.MoveTo, Pts: [3][2]float64{{100, 100}}},
	{Op: font.LineTo, Pts: [3][2]float64{{900, 100}}},
	{Op: font.LineTo, Pts: [3][2]float64{{900, 900}}},
	{Op: font.LineTo, Pts: [3][2]float64{{100, 900}}},
}

func solidGlyph(r, g, b float64) font.Paint {
	return font.PaintGlyph{Outline: square, Paint: font.PaintSolid{Color: font.Color{R: r, G: g, B: b, A: 1}}}
}

func synth(p font.Paint) *font.ColorGlyph {
	return &font.ColorGlyph{Paint: p, Clip: [4]float64{0, 0, 1000, 1000}, UnitsPerEm: 1000}
}

// paintedPDF draws p as a form and returns the content of every form it
// made, the document and its well-formed output.
func paintedPDF(t *testing.T, p font.Paint, fg rgb) (form string, d *Document, out string) {
	t.Helper()
	d = newTestDoc()
	d.drawColorGlyph(synth(p), fg)
	var all strings.Builder
	for _, g := range d.groups {
		all.Write(g.content)
	}
	form = all.String()
	data := render(t, d)
	parsePDF(t, data)
	return form, d, string(data)
}

func TestColorPainterComposites(t *testing.T) {
	src, dst := solidGlyph(1, 0, 0), solidGlyph(0, 0, 1)
	for _, tc := range []struct {
		name string
		mode font.CompositeMode
		want []string
	}{
		{"soft light", font.CompositeSoftLight, []string{"/Type /ExtGState /BM /SoftLight"}},
		{"multiply", font.CompositeMultiply, []string{"/BM /Multiply"}},
		{"src in", font.CompositeSrcIn, []string{"/SMask << /Type /Mask /S /Alpha"}},
		{"dest in", font.CompositeDestIn, []string{"/S /Alpha"}},
		{"src out", font.CompositeSrcOut, []string{"/S /Luminosity"}},
		{"dest out", font.CompositeDestOut, []string{"/S /Luminosity"}},
		{"src atop", font.CompositeSrcAtop, []string{"/S /Alpha"}},
		{"dest atop", font.CompositeDestAtop, []string{"/S /Alpha", "/S /Luminosity"}},
		{"xor", font.CompositeXor, []string{"/S /Luminosity"}},
		{"src over", font.CompositeSrcOver, nil},
		{"plus", font.CompositePlus, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form, _, out := paintedPDF(t, font.PaintComposite{Mode: tc.mode, Source: src, Backdrop: dst}, rgb{})
			assert.NotEmpty(t, form)
			for _, w := range tc.want {
				assert.Contains(t, out, w)
			}
			if tc.want == nil {
				assert.NotContains(t, out, "/SMask")
				assert.NotContains(t, out, "/BM")
			}
		})
	}
}

func TestColorPainterCompositeSimpleModes(t *testing.T) {
	src, dst := solidGlyph(1, 0, 0), solidGlyph(0, 0, 1)
	count := func(mode font.CompositeMode) (reds, blues int) {
		form, _, _ := paintedPDF(t, font.PaintComposite{Mode: mode, Source: src, Backdrop: dst}, rgb{})
		return strings.Count(form, "1 0 0 rg"), strings.Count(form, "0 0 1 rg")
	}
	r, b := count(font.CompositeSrc)
	assert.Equal(t, [2]int{1, 0}, [2]int{r, b}, "src")
	r, b = count(font.CompositeDest)
	assert.Equal(t, [2]int{0, 1}, [2]int{r, b}, "dest")
	r, b = count(font.CompositeSrcOver)
	assert.Equal(t, [2]int{1, 1}, [2]int{r, b}, "src over")

	form, _, _ := paintedPDF(t, font.PaintComposite{Mode: font.CompositeDestOver, Source: src, Backdrop: dst}, rgb{})
	assert.Less(t, strings.Index(form, "1 0 0 rg"), strings.Index(form, "0 0 1 rg"), "dest over paints the source first")
}

func TestColorPainterCompositeClear(t *testing.T) {
	cleared := font.PaintComposite{Mode: font.CompositeClear, Source: solidGlyph(1, 0, 0), Backdrop: solidGlyph(0, 0, 1)}
	form, d, _ := paintedPDF(t, cleared, rgb{})
	assert.Empty(t, form, "nothing painted")
	assert.Empty(t, d.groups)

	base := solidGlyph(0, 1, 0)
	with, _, _ := paintedPDF(t, font.PaintLayers{base, cleared}, rgb{})
	without, _, _ := paintedPDF(t, font.PaintLayers{base}, rgb{})
	assert.Equal(t, without, with, "a cleared composite leaves the layers below alone")
}

func TestColorPainterSweepGradient(t *testing.T) {
	sweep := font.PaintSweepGradient{CX: 500, CY: 500, Start: 0, End: 360, Line: font.ColorLine{Stops: []font.ColorStop{
		{Offset: 0, Color: font.Color{R: 1, A: 1}}, {Offset: 1, Color: font.Color{B: 1, A: 1}},
	}}}
	form, _, _ := paintedPDF(t, font.PaintGlyph{Outline: square, Paint: sweep}, rgb{})
	assert.Equal(t, int(360/sweepStep), strings.Count(form, "\nf\n"), "one wedge each")
	assert.Contains(t, form, "\nW n\n", "clipped to the glyph")

	empty := sweep
	empty.Line = font.ColorLine{}
	form, _, _ = paintedPDF(t, empty, rgb{})
	assert.Empty(t, form)
}

func TestColorPainterGradientAlpha(t *testing.T) {
	line := func(a0, a1 float64) font.ColorLine {
		return font.ColorLine{Stops: []font.ColorStop{
			{Offset: 0, Color: font.Color{R: 1, A: a0}}, {Offset: 1, Color: font.Color{B: 1, A: a1}},
		}}
	}
	linear := func(l font.ColorLine) font.Paint {
		return font.PaintGlyph{Outline: square, Paint: font.PaintLinearGradient{X0: 100, Y0: 0, X1: 900, Y1: 0, Line: l}}
	}
	radial := func(l font.ColorLine) font.Paint {
		return font.PaintGlyph{Outline: square, Paint: font.PaintRadialGradient{X0: 500, Y0: 500, R0: 0, X1: 500, Y1: 500, R1: 400, Line: l}}
	}

	for name, mk := range map[string]func(font.ColorLine) font.Paint{"linear": linear, "radial": radial} {
		t.Run(name, func(t *testing.T) {
			_, d, out := paintedPDF(t, mk(line(1, 0)), rgb{})
			assert.Len(t, d.softMasks, 1, "varying alpha is a luminosity soft mask")
			assert.Contains(t, out, "/S /Luminosity")
			assert.Contains(t, out, "/ShadingType")

			form, d, out := paintedPDF(t, mk(line(0.5, 0.5)), rgb{})
			assert.Empty(t, d.softMasks, "uniform alpha needs no mask")
			assert.NotContains(t, out, "/SMask")
			assert.Contains(t, form, "/Pattern cs")
			assert.Contains(t, out, "/ca 0.5")
		})
	}
}

func TestColorPainterForeground(t *testing.T) {
	paint := font.PaintGlyph{Outline: square, Paint: font.PaintSolid{Color: font.Color{A: 1, Foreground: true}}}
	red, _, _ := paintedPDF(t, paint, rgb{r: 1})
	blue, _, _ := paintedPDF(t, paint, rgb{b: 1})
	assert.Contains(t, red, "1 0 0 rg")
	assert.Contains(t, blue, "0 0 1 rg")

	fixed, _, _ := paintedPDF(t, solidGlyph(0, 1, 0), rgb{r: 1})
	assert.Contains(t, fixed, "0 1 0 rg", "a palette color ignores the text color")
	assert.NotContains(t, fixed, "1 0 0 rg")
}

func TestUsesForeground(t *testing.T) {
	fg := font.Color{A: 1, Foreground: true}
	plain := font.PaintSolid{Color: font.Color{R: 1, A: 1}}
	line := font.ColorLine{Stops: []font.ColorStop{{Color: font.Color{A: 1}}, {Offset: 1, Color: fg}}}
	for name, tc := range map[string]struct {
		paint font.Paint
		want  bool
	}{
		"palette solid":   {plain, false},
		"foreground":      {font.PaintSolid{Color: fg}, true},
		"layer":           {font.PaintLayers{plain, font.PaintSolid{Color: fg}}, true},
		"layers":          {font.PaintLayers{plain, plain}, false},
		"glyph":           {font.PaintGlyph{Paint: font.PaintSolid{Color: fg}}, true},
		"transform":       {font.PaintTransform{Paint: font.PaintSolid{Color: fg}}, true},
		"linear stop":     {font.PaintLinearGradient{Line: line}, true},
		"radial stop":     {font.PaintRadialGradient{Line: line}, true},
		"sweep stop":      {font.PaintSweepGradient{Line: line}, true},
		"composite src":   {font.PaintComposite{Source: font.PaintSolid{Color: fg}, Backdrop: plain}, true},
		"composite dst":   {font.PaintComposite{Source: plain, Backdrop: font.PaintSolid{Color: fg}}, true},
		"composite plain": {font.PaintComposite{Source: plain, Backdrop: plain}, false},
	} {
		assert.Equal(t, tc.want, usesForeground(tc.paint), name)
	}
}

func TestColorGlyphFormKeyIgnoresTextColorWithoutForeground(t *testing.T) {
	f := notoColor(t)
	gid := f.GlyphID(crownCP)
	d := newTestDoc()
	a := d.colorGlyphForm(f, gid, rgb{r: 1})
	b := d.colorGlyphForm(f, gid, rgb{b: 1})
	require.NotNil(t, a)
	assert.Same(t, a, b)
	assert.Len(t, d.colorGlyphs, 1)
}

func TestColorGlyphFixtureAvoidsForeground(t *testing.T) {
	f := notoColor(t)
	for gid := range f.NumGlyphs() {
		if g := f.ColorGlyph(uint16(gid)); g != nil {
			assert.False(t, usesForeground(g.Paint), "glyph %d", gid)
		}
	}
}

func TestEveryFixtureGlyphDraws(t *testing.T) {
	f := notoColor(t)
	d := newTestDoc()
	n := 0
	for gid := range f.NumGlyphs() {
		if f.ColorGlyph(uint16(gid)) == nil {
			continue
		}
		n++
		assert.NotNil(t, d.colorGlyphForm(f, uint16(gid), rgb{}), "glyph %d", gid)
	}
	assert.Equal(t, 165, n)
	parsePDF(t, render(t, d))
}

// ---- color lines ----

func stops(offsets ...float64) font.ColorLine {
	var l font.ColorLine
	for _, o := range offsets {
		l.Stops = append(l.Stops, font.ColorStop{Offset: o, Color: font.Color{R: o, A: 1}})
	}
	return l
}

func offsets(l font.ColorLine) []float64 {
	out := make([]float64, len(l.Stops))
	for i, s := range l.Stops {
		out[i] = s.Offset
	}
	return out
}

func TestSortedLine(t *testing.T) {
	in := stops(0.5, 0, 1, 0.5)
	in.Stops[0].Color.G, in.Stops[3].Color.G = 0.1, 0.2
	got := sortedLine(in)
	assert.Equal(t, []float64{0, 0.5, 0.5, 1}, offsets(got))
	assert.InDelta(t, 0.1, got.Stops[1].Color.G, 0, "equal offsets keep their order")
	assert.InDelta(t, 0.2, got.Stops[2].Color.G, 0)
	assert.Equal(t, []float64{0.5, 0, 1, 0.5}, offsets(in), "the input is not changed")
}

func TestRescaleLine(t *testing.T) {
	l := stops(0, 1)
	assert.Equal(t, l, rescaleLine(l, 0, 1))
	assert.Equal(t, l, rescaleLine(l, 1, 1), "an empty range")
	got := rescaleLine(l, -1, 3)
	assert.InDeltaSlice(t, []float64{0.25, 0.5}, offsets(got), 1e-12)
	assert.Equal(t, []float64{0, 1}, offsets(l), "the input is not changed")
}

func TestPeriodicLine(t *testing.T) {
	l := stops(0, 1)
	l.Stops[0].Color, l.Stops[1].Color = font.Color{R: 1, A: 1}, font.Color{B: 1, A: 1}

	l.Extend = font.ExtendRepeat
	got := periodicLine(l, -1, 2)
	assert.Equal(t, font.ExtendPad, got.Extend)
	assert.Equal(t, []float64{-1, 0, 0, 1, 1, 2}, offsets(got))
	for i, s := range got.Stops {
		assert.Equal(t, i%2 == 0, s.Color.R == 1, "repeat starts each period with the first color: %d", i)
	}

	l.Extend = font.ExtendReflect
	got = periodicLine(l, -1, 2)
	assert.Equal(t, []float64{-1, 0, 0, 1, 1, 2}, offsets(got))
	wantRed := []bool{false, true, true, false, false, true}
	for i, s := range got.Stops {
		assert.Equal(t, wantRed[i], s.Color.R == 1, "reflect mirrors odd periods: %d", i)
	}

	flat := stops(0.5, 0.5)
	assert.Equal(t, flat, periodicLine(flat, 0, 1), "no period")
	huge := periodicLine(l, 0, 1e6)
	assert.Equal(t, l, huge, "too many periods")
}

func TestColorAt(t *testing.T) {
	l := font.ColorLine{Stops: []font.ColorStop{
		{Offset: 0, Color: font.Color{R: 1, A: 0}},
		{Offset: 1, Color: font.Color{R: 0, B: 1, A: 1}},
	}}
	assert.Equal(t, font.Color{}, colorAt(font.ColorLine{}, 0.5))

	for _, tc := range []struct {
		name   string
		extend font.Extend
		t      float64
		r      float64
	}{
		{"pad before", font.ExtendPad, -3, 1},
		{"pad after", font.ExtendPad, 4, 0},
		{"start", font.ExtendPad, 0, 1},
		{"middle", font.ExtendPad, 0.25, 0.75},
		{"end", font.ExtendPad, 1, 0},
		{"repeat after", font.ExtendRepeat, 1.25, 0.75},
		{"repeat before", font.ExtendRepeat, -0.25, 0.25},
		{"reflect after", font.ExtendReflect, 1.25, 0.25},
		{"reflect second period", font.ExtendReflect, 2.25, 0.75},
		{"reflect before", font.ExtendReflect, -0.25, 0.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l.Extend = tc.extend
			got := colorAt(l, tc.t)
			assert.InDelta(t, tc.r, got.R, 1e-9)
			assert.InDelta(t, 1-tc.r, got.B, 1e-9)
		})
	}

	l.Extend = font.ExtendPad
	assert.InDelta(t, 0.5, colorAt(l, 0.5).A, 1e-9, "alpha interpolates too")

	step := font.ColorLine{Stops: []font.ColorStop{
		{Offset: 0.5, Color: font.Color{R: 1, A: 1}}, {Offset: 0.5, Color: font.Color{B: 1, A: 1}},
	}}
	assert.InDelta(t, 1, colorAt(step, 0.5).R, 0, "a hard stop belongs to the first color")
	assert.InDelta(t, 1, colorAt(step, 0.2).R, 0)
	assert.InDelta(t, 1, colorAt(step, 0.9).B, 0)

	fg := font.ColorLine{Stops: []font.ColorStop{{Color: font.Color{Foreground: true, A: 1}}, {Offset: 1, Color: font.Color{Foreground: true, A: 1}}}}
	assert.True(t, colorAt(fg, 0.5).Foreground)
	fg.Stops[1].Color.Foreground = false
	assert.False(t, colorAt(fg, 0.5).Foreground)
}

func TestNormalizeRadial(t *testing.T) {
	g := font.PaintRadialGradient{X0: 0, Y0: 0, R0: 10, X1: 100, Y1: 0, R1: 50, Line: stops(0.5, 0, 1)}
	line, out := normalizeRadial(g)
	assert.Equal(t, []float64{0, 0.5, 1}, offsets(line))
	assert.InDelta(t, g.X0, out.X0, 0)
	assert.InDelta(t, g.R1, out.R1, 0)

	g.Line = stops(0, 2)
	line, out = normalizeRadial(g)
	assert.Equal(t, []float64{0, 1}, offsets(line))
	assert.InDelta(t, 200, out.X1, 1e-9, "the outer circle moves to the last stop")
	assert.InDelta(t, 90, out.R1, 1e-9)

	g.Line = stops(-1, 1)
	_, out = normalizeRadial(g)
	assert.InDelta(t, 0, out.R0, 0, "a negative radius is clamped")

	_, out = normalizeRadial(font.PaintRadialGradient{R1: 5})
	assert.InDelta(t, 5, out.R1, 0, "no stops")
}

func TestLinearLineExtends(t *testing.T) {
	c := &colorPainter{}
	g := font.PaintLinearGradient{X0: 0, Y0: 0, X1: 100, Y1: 0, Line: stops(0, 1)}
	box := [4]float64{-100, 0, 200, 50}

	line, x0, _, x1, _ := c.linearLine(g, box)
	assert.Equal(t, []float64{0, 1}, offsets(line))
	assert.InDelta(t, 0, x0, 1e-9)
	assert.InDelta(t, 100, x1, 1e-9)

	g.Line.Extend = font.ExtendRepeat
	line, x0, _, x1, _ = c.linearLine(g, box)
	assert.InDelta(t, -100, x0, 1e-9, "the axis covers the box")
	assert.InDelta(t, 200, x1, 1e-9)
	assert.Len(t, line.Stops, 6)
	assert.InDelta(t, 0, line.Stops[0].Offset, 1e-9)
	assert.InDelta(t, 1, line.Stops[5].Offset, 1e-9)
}

func TestColorGlyphFormBoxIsClip(t *testing.T) {
	f := notoColor(t)
	d := newTestDoc()
	g := d.colorGlyphForm(f, f.GlyphID(crownCP), rgb{})
	require.NotNil(t, g)
	cg := f.ColorGlyph(f.GlyphID(crownCP))
	assert.Equal(t, nums(cg.Clip[0], cg.Clip[1], cg.Clip[2], cg.Clip[3]), g.bbox)
}

func TestColorPainterBudgetStopsNestedComposites(t *testing.T) {
	// Each Xor paints both of its paints twice, so the drawing doubles per level.
	p := solidGlyph(1, 0, 0)
	for range 40 {
		p = font.PaintComposite{Mode: font.CompositeXor, Source: p, Backdrop: p}
	}
	d := newTestDoc()
	assert.Nil(t, d.drawColorGlyph(synth(p), rgb{}))
	assert.Empty(t, d.groups, "the groups of an abandoned glyph are not written")
}

func TestColorPainterBudgetStopsSharedOutlines(t *testing.T) {
	outline := make([]font.Segment, 10000)
	for i := range outline {
		outline[i] = font.Segment{Op: font.LineTo, Pts: [3][2]float64{{float64(i % 1000), 500}}}
	}
	outline[0].Op = font.MoveTo
	layers := make(font.PaintLayers, 4096)
	for i := range layers {
		layers[i] = font.PaintGlyph{Outline: outline, Paint: font.PaintSolid{Color: font.Color{A: 1}}}
	}
	d := newTestDoc()
	assert.Nil(t, d.drawColorGlyph(synth(layers), rgb{}))
}

func TestColorPainterDocumentBudget(t *testing.T) {
	outline := make([]font.Segment, maxColorGlyphWork/4)
	outline[0].Op = font.MoveTo
	glyph := synth(font.PaintLayers{
		font.PaintGlyph{Outline: outline, Paint: font.PaintSolid{Color: font.Color{A: 1}}},
		font.PaintGlyph{Outline: outline, Paint: font.PaintSolid{Color: font.Color{A: 1}}},
	})
	d := newTestDoc()
	drawn := 0
	for range maxColorWork/(maxColorGlyphWork/2) + 2 {
		if d.drawColorGlyph(glyph, rgb{}) != nil {
			drawn++
		}
	}
	assert.Positive(t, drawn)
	assert.LessOrEqual(t, d.colorWork, maxColorWork)
	assert.Nil(t, d.drawColorGlyph(glyph, rgb{}), "the document's budget is spent")
}
