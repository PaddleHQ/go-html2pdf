package svg

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/require"
)

type cell struct {
	page       int
	x, y, w, h float64
	label      string
}

// showcase draws every fixture into labeled, framed cells and returns the
// document with the layout used.
func showcase(t testing.TB, fonts *font.Collection) (doc *pdf.Document, cells map[string]cell) {
	t.Helper()
	doc = pdf.New()
	cells = map[string]cell{}
	o := Options{Fonts: fonts, Inherited: map[string]string{"color": "#1a1a99"}}
	var pages []*pdf.Page
	label := font.Standard("Helvetica")
	place := func(name string, im *Image, c cell) {
		for len(pages) <= c.page {
			pages = append(pages, doc.AddPage(612, 792))
		}
		pg := pages[c.page]
		pg.SetFillColor(0.3, 0.3, 0.3)
		pg.DrawText(label, 8, c.x, c.y-3, c.label, 0, 0)
		pg.SetStrokeColor(0.7, 0.7, 0.7)
		pg.SetLineWidth(0.5)
		pg.StrokeRect(c.x, c.y, c.w, c.h)
		im.Draw(doc, pg, c.x, c.y, c.w, c.h)
		cells[name] = c
	}
	parse := func(src string) *Image {
		im, err := ParseBytes([]byte(src), o)
		require.NoError(t, err, "ParseBytes")
		return im
	}

	i := 0
	for _, name := range fixtureNames {
		if name == "aspect" {
			continue
		}
		c := cell{page: i / 6, x: 24 + float64(i%2)*288, y: 30 + float64(i%6/2)*250, w: 276, h: 226, label: name}
		place(name, parse(fixtures[name]), c)
		i++
	}

	// The same viewBox in boxes of other proportions.
	aspects := []string{
		"none", "xMinYMin meet", "xMidYMid meet", "xMaxYMax meet",
		"xMinYMin slice", "xMidYMid slice", "xMaxYMax slice", "",
	}
	for k, a := range aspects {
		src := fixtures["aspect"]
		if a != "" {
			src = strings.Replace(src, "<svg ", `<svg preserveAspectRatio="`+a+`" `, 1)
		}
		im := parse(src)
		lbl := a
		if lbl == "" {
			lbl = "(default)"
		}
		col, row := float64(k%4), float64(k/4)
		place("wide "+a, im, cell{2, 24 + col*144, 30 + row*250, 130, 50, "wide " + lbl})
		place("tall "+a, im, cell{2, 24 + col*144, 100 + row*250, 50, 130, "tall " + lbl})
	}

	// Drawing under a caller transform must work too.
	pg := pages[2]
	pg.Save()
	pg.Translate(430, 620)
	pg.Transform(0.866, 0.5, -0.5, 0.866, 0, 0)
	place("rotated", parse(fixtures["gradients"]), cell{2, -75, -50, 150, 100, "drawn under a rotated CTM"})
	pg.Restore()
	return doc, cells
}

func renderShowcase(t testing.TB, fonts *font.Collection) (data []byte, cells map[string]cell) {
	t.Helper()
	var doc *pdf.Document
	doc, cells = showcase(t, fonts)
	var buf bytes.Buffer
	_, err := doc.WriteTo(&buf)
	require.NoError(t, err)
	return buf.Bytes(), cells
}

// TestShowcaseFile writes the showcase PDF to $SVG_TEST_OUT for inspection.
func TestShowcaseFile(t *testing.T) {
	dir := os.Getenv("SVG_TEST_OUT")
	if dir == "" {
		t.Skip("SVG_TEST_OUT not set")
	}
	data, _ := renderShowcase(t, font.NewCollection())
	require.NoError(t, os.WriteFile(filepath.Join(dir, "showcase.pdf"), data, 0o644))
}
