package layout

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
)

// TestResourcesSubsetOfLayout checks that Resources lists only images Layout
// asks for, so loading them ahead of time makes no extra requests.
func TestResourcesSubsetOfLayout(t *testing.T) {
	src := `<html><body>
<img src="img.png">
<div style="display:none"><img src="none.png"></div>
<div style="height:5px;background:url(block.png)"></div>
<div style="height:5px;visibility:hidden;background:url(hidden.png)"></div>
<p><span style="background:url(inline.png)">x</span></p>
<table><tr style="background:url(row.png)"><td>c</td></tr></table>
<div style="display:table"><div style="display:table-row-group"><img src="csstable.png"></div></div>
<video><img src="video.png"></video>
<object><div style="height:5px;background:url(object.png)"></div></object>
<button><img src="button.png"></button>
<img src="img.png">
</body></html>`
	for _, tc := range []struct {
		name string
		cfg  Config
		want []string
	}{
		{"all", Config{}, []string{"img.png", "block.png", "row.png", "csstable.png", "button.png"}},
		{"no images", Config{NoImages: true}, []string{"block.png", "row.png"}},
		{"no backgrounds", Config{NoBackground: true}, []string{"img.png", "csstable.png", "button.png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := dom.Parse(src)
			cas := css.NewCascade()
			cas.Add(css.DefaultUA(), css.OriginUA)
			cfg := tc.cfg
			cfg.Cascade, cfg.Width, cfg.Fonts = cas, 400, font.NewEmptyCollection()
			listed, _ := Resources(doc, cfg)
			assert.Equal(t, tc.want, listed)

			asked := map[string]bool{}
			cfg.ImageSize = func(u string) (w, h int, ok bool) {
				asked[u] = true
				return 10, 10, true
			}
			Layout(doc, cfg)
			for _, u := range listed {
				assert.True(t, asked[u], "%s listed but not loaded by Layout", u)
			}
		})
	}
}

// TestLeafElemsBuiltWhole checks that leafElems, which Resources relies on,
// lists exactly the elements buildTag builds without their children.
func TestLeafElemsBuiltWhole(t *testing.T) {
	c := &ctx{cfg: Config{Fonts: font.NewEmptyCollection(), NoImages: true}, remSize: 16}
	for _, tag := range []string{
		"br", "wbr", "img", "input", "select", "textarea", "svg", "canvas", "iframe", "video", "audio", "object",
		"embed", "math", "a", "button", "h1", "div", "span", "table", "p",
	} {
		n := &dom.Node{Type: dom.ElementNode, Tag: tag}
		_, whole := c.buildTag(&Box{Node: n, St: &Style{}}, &Style{}, &buildEnv{}, nil)
		assert.Equal(t, leafElems.Has(tag), whole, tag)
	}
}
