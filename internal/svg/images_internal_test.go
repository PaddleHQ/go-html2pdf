package svg

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/datauri"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fanOutImage is an SVG whose <image> element is instantiated 2^levels times
// through nested <use>.
func fanOutImage(image string, levels int) string {
	var sb strings.Builder
	sb.WriteString("<svg width='10' height='10'><defs><g id='a0'>" + image + "</g>")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&sb, "<g id='a%d'><use href='#a%d'/><use href='#a%d'/></g>", i, i-1, i-1)
	}
	fmt.Fprintf(&sb, "</defs><use href='#a%d'/></svg>", levels)
	return sb.String()
}

func TestImageLoadedOncePerHref(t *testing.T) {
	for name, data := range map[string][]byte{
		"raster": checkerPNG(),
		"svg":    []byte("<svg width='1' height='1'><rect width='1' height='1'/></svg>"),
	} {
		calls := 0
		o := testOptions
		o.LoadImage = func(ImageRef) ([]byte, error) {
			calls++
			return data, nil
		}
		im, err := ParseBytes([]byte(fanOutImage("<image href='http://example.test/a' width='1' height='1'/>", 14)), o)
		require.NoError(t, err, name)
		assert.Greater(t, len(allLeaves(im)), 1000, "%s: instances", name)
		assert.Equal(t, 1, calls, "%s: LoadImage calls for one href", name)
	}
}

func TestImageRegisteredOncePerDraw(t *testing.T) {
	image := "<image href='" + checkerURI + "' width='1' height='1'/>"
	images := func(src string) int {
		doc := pdf.New()
		doc.SetCompression(false)
		mustParse(t, src).Draw(doc, doc.AddPage(100, 100), 0, 0, 10, 10)
		var buf bytes.Buffer
		_, err := doc.WriteTo(&buf)
		require.NoError(t, err)
		return bytes.Count(buf.Bytes(), []byte("/Subtype /Image"))
	}
	one := images("<svg width='10' height='10'>" + image + "</svg>")
	require.Positive(t, one, "image XObjects of one instance")
	assert.Equal(t, one, images(fanOutImage(image, 10)), "image XObjects of 1024 instances")
}

func TestImageRegisteredOncePerDocument(t *testing.T) {
	im := mustParse(t, "<svg width='10' height='10'><image href='"+checkerURI+"' width='1' height='1'/></svg>")
	doc := pdf.New()
	doc.SetCompression(false)
	im.Draw(doc, doc.AddPage(100, 100), 0, 0, 10, 10)
	require.Len(t, im.reg.docs[doc], 1, "images registered by the first draw")
	var src *imageSrc
	var first *pdf.Image
	for s, img := range im.reg.docs[doc] {
		src, first = s, img
	}
	require.NotNil(t, first, "registered image")
	src.data = nil // a second registration would now fail
	im.Draw(doc, doc.AddPage(100, 100), 0, 0, 10, 10)
	assert.Same(t, first, im.reg.docs[doc][src], "image of the second draw")
	assert.Len(t, im.reg.docs, 1, "documents with registered images")
}

func TestNestedImagesShareTheBudget(t *testing.T) {
	const maxWork = 8000
	long := "<path d='M0 0" + strings.Repeat(" L1 1", 5000) + "'/>"
	doc := func(next string) string {
		img := ""
		if next != "" {
			img = "<image href='" + next + "' width='1' height='1'/>"
		}
		return "<svg width='10' height='10'>" + long + img + "</svg>"
	}
	o := testOptions
	o.maxWork = maxWork
	o.LoadImage = func(ref ImageRef) ([]byte, error) {
		switch ref.Href {
		case "l1.svg":
			return []byte(doc("l2.svg")), nil
		case "l2.svg":
			return []byte(doc("l3.svg")), nil
		case "l3.svg":
			return []byte(doc("")), nil
		}
		return nil, fmt.Errorf("not found")
	}
	im, err := ParseBytes([]byte(doc("l1.svg")), o)
	require.NoError(t, err)
	assert.LessOrEqual(t, im.Work(), maxWork+6000, "work across the nested images, want at most about %d", maxWork)
}

func TestLoadImageGetsItsContext(t *testing.T) {
	var got []ImageRef
	o := testOptions
	o.LoadImage = func(ref ImageRef) ([]byte, error) {
		got = append(got, ref)
		if ref.Href == "https://cdn.example.test/brand/logo.svg" {
			return []byte(`<svg width="10" height="10"><image href="mark.png" width="5" height="5"/><image href="` + checkerURI + `" width="5" height="5"/></svg>`), nil
		}
		return checkerPNG(), nil
	}
	_, err := ParseBytes([]byte(`<svg width="10" height="10"><image href="https://cdn.example.test/brand/logo.svg" width="10" height="10"/><image href="top.png" width="10" height="10"/></svg>`), o)
	require.NoError(t, err)
	assert.Equal(t, []ImageRef{
		{Href: "https://cdn.example.test/brand/logo.svg"},
		{Href: "mark.png", Base: "https://cdn.example.test/brand/logo.svg", Depth: 1},
		{Href: "top.png"},
	}, got, "references handed to LoadImage")
}

func TestImages(t *testing.T) {
	var loaded []string
	o := testOptions
	o.LoadImage = func(ref ImageRef) ([]byte, error) {
		loaded = append(loaded, ref.Href)
		switch ref.Href {
		case "ok.png":
			return checkerPNG(), nil
		case "nested.svg":
			return []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 1"><rect width="2" height="1" fill="red"/></svg>`), nil
		case "loop.svg":
			return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><image href="loop.svg" width="10" height="10"/><rect width="1" height="1"/></svg>`), nil
		case "junk.bin":
			return []byte("not an image"), nil
		}
		return nil, errors.New("not found")
	}
	im, err := ParseBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 100 100">
  <image href="ok.png" x="10" y="10" width="40" height="20"/>
  <image xlink:href="ok.png" x="10" y="10" width="40" height="20" preserveAspectRatio="none"/>
  <image href="ok.png" x="10" y="10" width="40" height="20" preserveAspectRatio="xMaxYMid slice"/>
  <image href="ok.png" x="5" y="5"/>
  <image href="ok.png" width="20"/>
  <image href="`+checkerURI+`" height="8"/>
  <image href="nested.svg" x="0" y="50" width="40" height="40"/>
  <image href="loop.svg" width="10" height="10"/>
  <image href="missing.png" width="10" height="10"/>
  <image href="junk.bin" width="10" height="10"/>
  <image href="data:image/png;base64,!!!!" width="10" height="10"/>
  <image href="data:text/plain,hello" width="10" height="10"/>
  <image href="ok.png" width="0" height="10"/>
  <image width="10" height="10"/>
</svg>`), o)
	require.NoError(t, err)
	want := []rect{
		{20, 10, 20, 20}, // meet, centered
		{10, 10, 40, 20}, // none
		{10, 0, 40, 40},  // slice
		{5, 5, 4, 4},     // natural size
		{0, 0, 20, 20},   // height from the aspect ratio
		{0, 0, 8, 8},     // data URI, width from the aspect ratio
		{0, 60, 40, 20},  // nested SVG, its viewBox fitted
		{0, 0, 1, 1},     // loop.svg at nesting levels 1, 2 and 3: the recursion is cut
		{0, 0, 1, 1},
		{0, 0, 1, 1},
	}
	got := allLeaves(im)
	require.Len(t, got, len(want), "leaves")
	for i, w := range want {
		b := got[i].bounds()
		assert.True(t, rectNear(b, w), "image %d: bounds %v, want %v", i, b, w)
	}
	if nested, ok := got[6].leaf.(*shapeLeaf); assert.True(t, ok, "nested SVG image did not become vector content: %+v", got[6].leaf) {
		assert.Equal(t, "#ff0000", hex(nested.fill.c), "nested SVG image fill")
	}
	for _, href := range loaded {
		assert.False(t, strings.HasPrefix(href, "data:"), "LoadImage called for a data URI")
	}

	// Without a loader only data URIs are rendered.
	im = mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg"><image href="ok.png" width="4" height="4"/><image href="`+checkerURI+`"/></svg>`)
	noLoader := allLeaves(im)
	if assert.Len(t, noLoader, 1, "without LoadImage") {
		assert.IsType(t, &imageLeaf{}, noLoader[0].leaf, "without LoadImage")
	}

	// The image is registered with the document once, however often drawn.
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	im.Draw(doc, pg, 0, 0, 50, 50)
	im.Draw(doc, pg, 50, 50, 50, 50)
	var buf bytes.Buffer
	_, err = doc.WriteTo(&buf)
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(buf.String(), "/Subtype /Image"), "image objects") // image and its soft mask
	assert.Equal(t, 2, strings.Count(buf.String(), "/Im1 Do"), "image draws")
}

func TestInlineHTML(t *testing.T) {
	root := inlineSVG(t)
	im, err := Parse(root, testOptions)
	require.NoError(t, err)
	assert.InDelta(t, 120, im.Width, 1e-9, "width")
	assert.InDelta(t, 60, im.Height, 1e-9, "height")
	got := leaves(im)
	require.Len(t, got, 3, "shapes")
	// Gradient and symbol come from another <svg> of the same document.
	f := got[0].fill
	if assert.NotNil(t, f.grad, "document-level gradient not resolved") {
		assert.Len(t, f.grad.stops, 2, "document-level gradient stops")
	}
	assert.Equal(t, "#0080ff", hex(got[0].stroke.c), "currentColor stroke")
	b := got[1].bounds()
	assert.True(t, rectNear(b, rect{8 + 3.41*44/24, 8 + 5.59*44/24, (21 - 3.41) * 44 / 24, (19 - 5.59) * 44 / 24}), "sprite symbol bounds %v", b)
	c := got[2]
	assert.Equal(t, "#ffff00", hex(c.stroke.c), "circle stroke")
	if assert.NotNil(t, c.line, "circle line style") {
		assert.InDelta(t, 6, c.line.width, 1e-9, "circle stroke width")
	}
	images := allLeaves(im)
	require.Len(t, images, 4, "leaves")
	assert.IsType(t, &imageLeaf{}, images[3].leaf, "image kind")
	assert.True(t, rectNear(images[3].bounds(), rect{80, 22, 16, 16}), "image: %+v", images[3].bounds())
}

// A broken <image> leaves its box empty and is reported through Warn; data
// that loads but is not an image is not a load failure.
func TestImageLoadFailuresWarn(t *testing.T) {
	t.Parallel()
	errMissing := errors.New("missing")
	o := testOptions
	o.LoadImage = func(ref ImageRef) ([]byte, error) {
		if ref.Href == "junk.bin" {
			return []byte("junk"), nil
		}
		return nil, errMissing
	}
	var warnings []error
	o.Warn = func(err error) { warnings = append(warnings, err) }
	_, err := ParseBytes([]byte(`<svg width="10" height="10">
  <image href="missing.png" width="10" height="10"/>
  <image href="data:image/png;base64,!!!!" width="10" height="10"/>
  <image href="junk.bin" width="10" height="10"/>
</svg>`), o)
	require.NoError(t, err)
	require.Len(t, warnings, 2)
	var ie *ImageError
	require.ErrorAs(t, warnings[0], &ie)
	assert.Equal(t, ImageRef{Href: "missing.png"}, ie.Ref)
	assert.ErrorIs(t, warnings[0], errMissing)
	assert.ErrorIs(t, warnings[1], datauri.ErrInvalidBase64)
}

// An SVG image is a document of its own: it does not inherit the including
// document's color or root font size.
func TestImageDocumentIsIsolated(t *testing.T) {
	t.Parallel()
	o := testOptions
	o.RootFontSize = 40
	inner := `<svg xmlns='http://www.w3.org/2000/svg' width='10' height='10'><rect width='1rem' height='1' fill='currentColor'/></svg>`
	im, err := ParseBytes([]byte(`<svg width="100" height="100"><image href="data:image/svg+xml,`+inner+`" width="10" height="10"/></svg>`), o)
	require.NoError(t, err)
	var shapes []*shapeLeaf
	for _, l := range allLeaves(im) {
		if s, ok := l.leaf.(*shapeLeaf); ok {
			shapes = append(shapes, s)
		}
	}
	require.Len(t, shapes, 1)
	assert.Equal(t, "#000000", hex(shapes[0].fill.c), "currentColor")
	b, _ := shapes[0].path.bbox()
	assert.InDelta(t, 16, b.w, 1e-9, "1rem")
}
