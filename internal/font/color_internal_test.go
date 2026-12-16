package font

import (
	"math"
	"sync"
	"testing"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype/tables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const notoColorPath = "testdata/noto-colrv1-subset.ttf"

// colorCollection returns a collection of the COLRv1 fixture and its face.
func colorCollection(t testing.TB) (*Collection, *Face) {
	t.Helper()
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(notoColorPath))
	f := c.Match([]string{"Noto Color Emoji"}, 400, false)
	require.Equal(t, "Noto Color Emoji", f.Family())
	return c, f
}

func colorFace(t testing.TB) *Face {
	t.Helper()
	_, f := colorCollection(t)
	return f
}

// walkPaint calls fn on pt and every paint below it.
func walkPaint(pt Paint, fn func(Paint)) {
	fn(pt)
	switch pt := pt.(type) {
	case PaintLayers:
		for _, l := range pt {
			walkPaint(l, fn)
		}
	case PaintGlyph:
		walkPaint(pt.Paint, fn)
	case PaintTransform:
		walkPaint(pt.Paint, fn)
	case PaintComposite:
		walkPaint(pt.Source, fn)
		walkPaint(pt.Backdrop, fn)
	}
}

func TestColorGlyphFixture(t *testing.T) {
	f := colorFace(t)
	assert.True(t, f.HasColorGlyphs())

	crown := f.ColorGlyph(f.GlyphID(0x1F451))
	require.NotNil(t, crown)
	assert.InDelta(t, 1024, crown.UnitsPerEm, 0)
	assert.Less(t, crown.Clip[0], crown.Clip[2], "clip width")
	assert.Less(t, crown.Clip[1], crown.Clip[3], "clip height")
	assert.NotNil(t, crown.Paint)

	assert.Nil(t, f.ColorGlyph(f.GlyphID(0x200D)), "a glyph without a color drawing")
	assert.Nil(t, f.ColorGlyph(0xFFFF), "a glyph the font lacks")
}

func TestColorGlyphWithoutCOLR(t *testing.T) {
	c := NewEmptyCollection()
	require.NoError(t, c.AddData(richFont(0), "Rich", 400, false))
	f := c.Match([]string{"Rich"}, 400, false)
	assert.False(t, f.HasColorGlyphs())
	assert.Nil(t, f.ColorGlyph(f.GlyphID('A')))
	assert.False(t, standardFor(stdHelvetica, false, false).HasColorGlyphs())
	assert.Nil(t, standardFor(stdHelvetica, false, false).ColorGlyph(1))
}

func TestColorGlyphEveryBaseGlyphConverts(t *testing.T) {
	f := colorFace(t)
	n := 0
	for gid := range f.NumGlyphs() {
		if f.ColorGlyph(uint16(gid)) != nil {
			n++
		}
	}
	assert.Equal(t, 165, n)
}

func TestColorGlyphCached(t *testing.T) {
	f := colorFace(t)
	gid := f.GlyphID(0x1F525)
	g := f.ColorGlyph(gid)
	require.NotNil(t, g)
	assert.Same(t, g, f.ColorGlyph(gid))
	assert.Nil(t, f.ColorGlyph(f.GlyphID(0x200D)))
	assert.Nil(t, f.ColorGlyph(f.GlyphID(0x200D)), "a miss is cached too")
}

func TestColorGlyphConcurrent(t *testing.T) {
	f := colorFace(t)
	n := f.NumGlyphs()
	var wg sync.WaitGroup
	results := make([][]*ColorGlyph, 8)
	for i := range results {
		wg.Go(func() {
			for gid := range n {
				results[i] = append(results[i], f.ColorGlyph(uint16(gid)))
			}
		})
	}
	wg.Wait()
	for _, r := range results[1:] {
		for gid := range n {
			assert.Same(t, results[0][gid], r[gid], "glyph %d", gid)
		}
	}
}

func TestColorGlyphFlagComposites(t *testing.T) {
	f := colorFace(t)
	shaped := f.Shape([]rune("🇬🇧"))
	require.Len(t, shaped, 1)
	g := f.ColorGlyph(shaped[0].ID)
	require.NotNil(t, g)

	modes := map[CompositeMode]bool{}
	walkPaint(g.Paint, func(p Paint) {
		if c, ok := p.(PaintComposite); ok {
			modes[c.Mode] = true
		}
	})
	assert.True(t, modes[CompositeSrcIn], "SRC_IN")
	assert.True(t, modes[CompositeSoftLight], "SOFT_LIGHT")
}

func TestShapeEmojiSequences(t *testing.T) {
	f := colorFace(t)
	for name, s := range map[string]string{
		"keycap":   "1️⃣",
		"flag":     "🇬🇧",
		"modifier": "👍🏽",
		"zwj":      "🧑‍🎄",
		"family":   "👨‍👩‍👧",
	} {
		t.Run(name, func(t *testing.T) {
			got := f.Shape([]rune(s))
			require.Len(t, got, 1)
			assert.NotNil(t, f.ColorGlyph(got[0].ID))
		})
	}
}

func TestColorConverterLinear(t *testing.T) {
	c := &colorConverter{}
	line := ColorLine{Stops: []ColorStop{{Offset: 0}, {Offset: 1}}}

	g := c.linear(0, 0, 100, 100, 0, 100, line).(PaintLinearGradient)
	assert.InDelta(t, 0, g.X0, 1e-9)
	assert.InDelta(t, 0, g.Y0, 1e-9)
	assert.InDelta(t, 100, g.X1, 1e-9)
	assert.InDelta(t, 0, g.Y1, 1e-9)
	assert.Equal(t, line, g.Line)

	g = c.linear(0, 0, 100, 100, 0, 0, line).(PaintLinearGradient)
	assert.InDelta(t, 100, g.X1, 1e-9, "p2 == p0 leaves p1")
	assert.InDelta(t, 100, g.Y1, 1e-9)
}

func TestColorTransforms(t *testing.T) {
	assert.Equal(t, [6]float64{2, 0, 0, 3, 0, 0}, scale(2, 3))
	assert.Equal(t, [6]float64{1, 0, 0, 1, 4, 5}, translate(4, 5))

	r := rotate(0.5) // a quarter turn counterclockwise
	for i, want := range [6]float64{0, 1, -1, 0, 0, 0} {
		assert.InDelta(t, want, r[i], 1e-12, "rotate[%d]", i)
	}

	s := skew(0.25, 0.25) // 45 degrees each way
	for i, want := range [6]float64{1, 1, -1, 1, 0, 0} {
		assert.InDelta(t, want, s[i], 1e-12, "skew[%d]", i)
	}

	m := around(scale(2, 2), 10, 10)
	x := m[0]*10 + m[2]*10 + m[4]
	y := m[1]*10 + m[3]*10 + m[5]
	assert.InDelta(t, 10, x, 1e-12)
	assert.InDelta(t, 10, y, 1e-12)
	x = m[0]*20 + m[2]*10 + m[4]
	assert.InDelta(t, 30, x, 1e-12, "other points scale away from the center")

	rm := around(rotate(0.5), 10, 0)
	x = rm[0]*10 + rm[2]*0 + rm[4]
	y = rm[1]*10 + rm[3]*0 + rm[5]
	assert.InDelta(t, 10, x, 1e-9)
	assert.InDelta(t, 0, y, 1e-9)
}

func TestSweepAngle(t *testing.T) {
	assert.InDelta(t, 180, sweepAngle(0), 0)
	assert.InDelta(t, 270, sweepAngle(tables.Fixed214(1<<13)), 1e-9)
	assert.InDelta(t, 0, sweepAngle(tables.Fixed214(-(1 << 14))), 1e-9)
}

func testConverter() *colorConverter {
	ft := &gotext.Font{CPAL: gotext.CPAL{{
		{Red: 255, Green: 0, Blue: 0, Alpha: 255},
		{Red: 0, Green: 0, Blue: 255, Alpha: 128},
	}}}
	return &colorConverter{ct: &colorTables{font: ft}, outlines: map[uint16][]Segment{}}
}

func TestColorConverterColor(t *testing.T) {
	c := testConverter()

	fg := c.color(0xFFFF, 0.25)
	assert.Equal(t, Color{A: 0.25, Foreground: true}, fg)
	assert.False(t, c.failed)

	red := c.color(0, 2)
	assert.Equal(t, Color{R: 1, A: 1}, red, "alpha is clamped")

	blue := c.color(1, 0.5)
	assert.InDelta(t, 1, blue.B, 1e-9)
	assert.InDelta(t, 128.0/255*0.5, blue.A, 1e-9)
	assert.False(t, c.failed)

	assert.Equal(t, Color{}, c.color(7, 1))
	assert.True(t, c.failed, "an index outside the palette")
}

func TestColorConverterDepthBudget(t *testing.T) {
	var pt tables.PaintTable = tables.PaintSolid{PaletteIndex: 0, Alpha: 1 << 14}
	for range 100 {
		pt = tables.PaintTransform{Paint: pt}
	}
	c := testConverter()
	c.paint(pt, 0)
	assert.True(t, c.failed)

	pt = tables.PaintSolid{PaletteIndex: 0, Alpha: 1 << 14}
	for range 10 {
		pt = tables.PaintTransform{Paint: pt}
	}
	c = testConverter()
	got := c.paint(pt, 0)
	require.NotNil(t, got)
	assert.False(t, c.failed)
	for range 10 {
		got = got.(PaintTransform).Paint
	}
	assert.Equal(t, PaintSolid{Color{R: 1, A: 1}}, got)
}

func TestColorConverterPaintBudget(t *testing.T) {
	c := testConverter()
	c.paints = maxColorPaints
	assert.Nil(t, c.paint(tables.PaintSolid{}, 0))
	assert.True(t, c.failed)
	assert.Nil(t, c.paint(tables.PaintSolid{}, 0), "stays failed")
}

func TestColorConverterUnknownPaint(t *testing.T) {
	c := testConverter()
	assert.Nil(t, c.paint(nil, 0))
	assert.True(t, c.failed)
}

func TestColorConverterColorLineExtend(t *testing.T) {
	c := testConverter()
	l := c.colorLine(tables.ColorLine{
		Extend:     tables.Extend(9),
		ColorStops: []tables.ColorStop{{StopOffset: 1 << 13, PaletteIndex: 0, Alpha: 1 << 14}},
	})
	assert.Equal(t, ExtendReflect, l.Extend, "an unknown mode is clamped")
	require.Len(t, l.Stops, 1)
	assert.InDelta(t, 0.5, l.Stops[0].Offset, 1e-9)
}

func TestClipBox(t *testing.T) {
	assert.Equal(t, [4]float64{1, 2, 3, 4}, clipBox(tables.ClipBoxFormat1{XMin: 1, YMin: 2, XMax: 3, YMax: 4}))
	assert.Equal(t, [4]float64{1, 2, 3, 4}, clipBox(tables.ClipBoxFormat2{XMin: 1, YMin: 2, XMax: 3, YMax: 4}))
	assert.Equal(t, [4]float64{}, clipBox(nil))
}

func TestColorGlyphOutlinesAreCubic(t *testing.T) {
	f := colorFace(t)
	g := f.ColorGlyph(f.GlyphID(0x1F600))
	require.NotNil(t, g)
	segments := 0
	walkPaint(g.Paint, func(p Paint) {
		if pg, ok := p.(PaintGlyph); ok {
			segments += len(pg.Outline)
			for _, s := range pg.Outline {
				assert.LessOrEqual(t, s.Op, CubeTo)
				for _, pt := range s.Pts {
					assert.False(t, math.IsNaN(pt[0]) || math.IsNaN(pt[1]))
				}
			}
		}
	})
	assert.NotZero(t, segments)
}

func TestColorConverterCountsVersion0Layers(t *testing.T) {
	c := testConverter()
	layers := make(tables.PaintColrLayersResolved, maxColorPaints+1)
	assert.Nil(t, c.paint(layers, 0))
	assert.True(t, c.failed, "each layer counts against the paint budget")
}

func TestColorGlyphBoundsWithoutClipList(t *testing.T) {
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(notoColorPath))
	f := c.Match([]string{"Noto Color Emoji"}, 400, false)
	ct := f.src.colorTables()
	require.NotNil(t, ct)
	ct.font.COLR.ClipList = tables.ClipList{}

	checked := 0
	for gid := range f.NumGlyphs() {
		g := f.ColorGlyph(uint16(gid))
		if g == nil {
			continue
		}
		checked++
		ext, ok := drawnExtent(g.Paint, [6]float64{1, 0, 0, 1, 0, 0})
		require.True(t, ok, "glyph %d", gid)
		const eps = 1e-6
		assert.True(t, g.Clip[0] <= ext[0]+eps && g.Clip[1] <= ext[1]+eps &&
			g.Clip[2] >= ext[2]-eps && g.Clip[3] >= ext[3]-eps,
			"glyph %d: box %v, drawn %v", gid, g.Clip, ext)
	}
	assert.Equal(t, 165, checked)
}

// drawnExtent returns the extent of the outlines a paint draws, through the
// transforms above them.
func drawnExtent(p Paint, m [6]float64) (b [4]float64, ok bool) {
	b = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	var walk func(Paint, [6]float64)
	walk = func(p Paint, m [6]float64) {
		switch p := p.(type) {
		case PaintLayers:
			for _, l := range p {
				walk(l, m)
			}
		case PaintGlyph:
			for _, s := range p.Outline {
				for _, pt := range s.Pts {
					if s.Op != CubeTo && pt != s.Pts[0] {
						continue
					}
					x, y := m[0]*pt[0]+m[2]*pt[1]+m[4], m[1]*pt[0]+m[3]*pt[1]+m[5]
					b[0], b[1], b[2], b[3] = min(b[0], x), min(b[1], y), max(b[2], x), max(b[3], y)
				}
			}
		case PaintTransform:
			n := p.Matrix
			walk(p.Paint, [6]float64{
				n[0]*m[0] + n[1]*m[2], n[0]*m[1] + n[1]*m[3],
				n[2]*m[0] + n[3]*m[2], n[2]*m[1] + n[3]*m[3],
				n[4]*m[0] + n[5]*m[2] + m[4], n[4]*m[1] + n[5]*m[3] + m[5],
			})
		case PaintComposite:
			walk(p.Source, m)
			walk(p.Backdrop, m)
		}
	}
	walk(p, m)
	return b, b[0] <= b[2]
}
