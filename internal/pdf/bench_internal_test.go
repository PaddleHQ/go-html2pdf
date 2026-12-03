package pdf

import (
	"bytes"
	"strconv"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/require"
)

// buildReport draws a document shaped like a long HTML report: 100 pages,
// each with a 50-row bordered table (alternating row backgrounds, colored
// cells, bold text) followed by a few paragraphs, in standard fonts and, when
// a system font is available, an embedded TrueType font.
func buildReport(emb *font.Face) *Document {
	d := New()
	helv, bold := font.Standard("Helvetica"), font.Standard("Helvetica-Bold")
	body := helv
	if emb != nil {
		body = emb
	}
	row := 0
	for range 100 {
		p := d.AddPage(595, 842)
		y := 40.0
		for range 50 {
			if row%2 == 1 {
				p.SetFillColor(0.93, 0.93, 1)
				p.FillRect(40, y, 515, 14)
			}
			x := 40.0
			for c, w := range [5]float64{50, 120, 80, 60, 205} {
				p.SetStrokeColor(0.6, 0.6, 0.6)
				p.SetLineWidth(0.75)
				p.StrokeRect(x, y, w, 14)
				f, s := helv, strconv.Itoa(row)
				switch c {
				case 1:
					s = "Customer " + strconv.Itoa(row*7)
				case 2:
					p.SetFillColor(0.67, 0, 0)
					s = strconv.Itoa(row*13) + ".50"
				case 3:
					f, s = bold, "ok"
				case 4:
					f, s = body, "Some note text for row "+strconv.Itoa(row)
				}
				if c != 2 {
					p.SetFillColor(0, 0, 0)
				}
				p.DrawText(f, 9, x+3, y+10.5, s, 0, 0)
				x += w
			}
			y += 14
			row++
		}
		p.SetFillColor(0.2, 0.2, 0.2)
		for range 6 {
			y += 12
			p.DrawText(body, 10, 40, y, "Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod", 0, 0.4)
			p.DrawText(font.Standard("Helvetica-Oblique"), 10, 380, y, "tempor incididunt", 0, 0.4)
		}
	}
	return d
}

func BenchmarkReport(b *testing.B) {
	for _, bc := range []struct {
		name string
		emb  *font.Face
	}{{"standard", nil}, {"embedded", sansFace(false, false)}} {
		if bc.name == "embedded" && bc.emb == nil {
			continue
		}
		b.Run(bc.name, func(b *testing.B) {
			var buf bytes.Buffer
			b.ReportAllocs()
			for b.Loop() {
				buf.Reset()
				_, err := buildReport(bc.emb).WriteTo(&buf)
				require.NoError(b, err)
			}
			b.ReportMetric(float64(buf.Len()), "pdf-bytes")
		})
	}
}

// BenchmarkWriteTo measures serialization alone (stream compression and
// object output) of an already drawn report.
func BenchmarkWriteTo(b *testing.B) {
	var buf bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		d := buildReport(nil)
		buf.Reset()
		b.StartTimer()
		_, err := d.WriteTo(&buf)
		require.NoError(b, err)
	}
	b.ReportMetric(float64(buf.Len()), "pdf-bytes")
}
