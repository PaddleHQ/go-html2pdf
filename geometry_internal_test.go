package html2pdf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mediaProbe shows OK unless (max-height:10px) matches, and NARROW unless
// the viewport is at least 897px wide (A4's snapped width is 896px).
const mediaProbe = `<style>.a{display:none}@media (max-height:10px){.a{display:inline}.b{display:none}}
@media (min-width:897px){.w{display:none}}</style><span class=a>BROKEN</span><span class=b>OK</span> <span class=w>NARROW</span>`

func words(texts []string) string { return strings.Join(strings.Fields(strings.Join(texts, " ")), " ") }

func TestMediaQueriesSeeSnappedContentBox(t *testing.T) {
	t.Run("header", func(t *testing.T) {
		hdr := filepath.Join(t.TempDir(), "h.html")
		require.NoError(t, os.WriteFile(hdr, []byte(`<!DOCTYPE html><body style="margin:0">`+mediaProbe), 0o644))
		d := New()
		d.AddHTML("<p>body</p>", HeaderHTML(hdr), LayoutMediaQueries(true))
		r := render(t, d)
		res, _ := r.layoutHF(r.objs[0], r.objs[0].header, map[string]string{})
		texts := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			texts = append(texts, it.Text)
		}
		assert.Equal(t, "OK NARROW", words(texts))
	})
	t.Run("page rules", func(t *testing.T) {
		d := New(CSSPageRules(true))
		d.AddHTML(mediaProbe, LayoutMediaQueries(true))
		items := render(t, d).objs[0].res.Items
		texts := make([]string, 0, len(items))
		for _, it := range items {
			texts = append(texts, it.Text)
		}
		assert.Equal(t, "OK NARROW", words(texts))
	})
}

func TestNoContentAreaAfterRounding(t *testing.T) {
	// At 1 dpi a device pixel is 72pt: 289pt margins round to 4 pixels
	// each and the 595pt page to 8, leaving no content width.
	d := New(DPI(1), MarginLeft("289pt"), MarginRight("289pt"))
	d.AddHTML("<p>x</p>")
	_, err := d.Bytes()
	assert.ErrorIs(t, err, errNoContentArea)
}

func TestPageHeightIsAtLeastOnePixel(t *testing.T) {
	assert.InDelta(t, 1.0, pageHeight(0.2, 1), 0)
	assert.InDelta(t, 1309.0, pageHeight(1309.4, 1), 0)
}

// TestFooterStartsAtContentBottom checks the footer's top against
// wkhtmltopdf 0.12.6 (A4, a black 20px footer, --footer-spacing 0): it
// sits on the snapped content bottom, not the unrounded bottom margin.
func TestFooterStartsAtContentBottom(t *testing.T) {
	for m, want := range map[string]float64{"4.1mm": 831, "7mm": 822.75, "10mm": 813.75, "13.3mm": 804.75} {
		d := New(MarginBottom(m))
		d.AddHTML("<p>x</p>")
		assert.InDelta(t, want, render(t, d).hfEdge(false, 0), 0.01, "margin-bottom %s", m)
	}
}
