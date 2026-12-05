package layout

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
)

// runNoImages is run with images off.
func runNoImages(t *testing.T, html string) *Result {
	t.Helper()
	doc := dom.Parse(html)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == "style" {
			cas.Add(css.Parse(n.Text(), css.Options{Media: "screen"}), css.OriginAuthor)
		}
		return true
	})
	return Layout(doc, Config{Width: 400, Fonts: font.NewEmptyCollection(), Cascade: cas, NoImages: true})
}

// TestNoImagesKeepSpecifiedSize checks that with images off an image keeps
// its specified width and height, each 0 when not given, and draws
// nothing, not even its alt text, as wkhtmltopdf --no-images does.
func TestNoImagesKeepSpecifiedSize(t *testing.T) {
	const img = `<img src="http://example.test/a.png" `
	tests := []struct {
		name, html string
		want       float64 // B's y minus A's
	}{
		{"attributes", reset + `<p>A</p>` + img + `width="200" height="100" alt="alt"><p>B</p>`, 120},
		{"css height", reset + `<p>A</p>` + img + `style="height:45px;max-width:auto"><p>B</p>`, 65},
		{"width only, quirks", reset + `<p>A</p>` + img + `width="150"><p>B</p>`, 20},
		{"bare, standards", `<!DOCTYPE html>` + reset + `<p>A</p>` + img + `alt="alt"><p>B</p>`, 40},
		{"table cell", reset + `<table cellspacing="0" cellpadding="0"><tr><td>A</td></tr><tr><td>` + img +
			`width="85" height="26"></td></tr><tr><td>B</td></tr></table>`, 46},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runNoImages(t, tt.html)
			assert.InDelta(t, tt.want, find(t, r, "B").Y-find(t, r, "A").Y, 0.01)
			for _, it := range r.Items {
				assert.NotEqual(t, IImage, it.Kind, "image item")
				assert.NotEqual(t, "alt", it.Text, "alt text")
			}
		})
	}
	r := runNoImages(t, reset+`<p>aa`+img+`width="40">bb</p>`)
	aa := find(t, r, "aa")
	assert.InDelta(t, 40, find(t, r, "bb").X-aa.X-aa.W, 0.01, "inline width")
}
