package svg

import (
	"bytes"
	"fmt"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pageContent returns the content stream of the first page of an
// uncompressed document.
func pageContent(t testing.TB, doc *pdf.Document) string {
	t.Helper()
	var buf bytes.Buffer
	_, err := doc.WriteTo(&buf)
	require.NoError(t, err)
	return pageContentOf(t, buf.String())
}

// pageContentOf returns the content stream of the first page of an
// uncompressed PDF.
func pageContentOf(t testing.TB, s string) string {
	t.Helper()
	i := strings.Index(s, "stream\n1 0 0 -1 0 ")
	require.GreaterOrEqual(t, i, 0, "no page content stream")
	s = s[i+len("stream\n"):]
	return s[strings.Index(s, "\n")+1 : strings.Index(s, "\nendstream")]
}

func TestDrawContent(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
  <rect x="1" y="1" width="8" height="8" fill="#f00" stroke="#00f" stroke-width="2"/>
  <g transform="scale(2 1)" opacity=".5"><path d="M0 0L2 2" fill="none" stroke="#000" stroke-dasharray="1 2" stroke-dashoffset="-1"/></g>
  <path d="M0 5H10" fill="none" stroke="#000" stroke-width="2"/>
</svg>`)
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(200, 200)
	pg.SetFillColor(0, 1, 0)
	im.Draw(doc, pg, 10, 10, 100, 100)
	pg.SetFillColor(0, 1, 0) // unchanged as far as the page is concerned: nothing emitted
	pg.FillRect(0, 0, 1, 1)
	got := pageContent(t, doc)
	want := `0 1 0 rg
q
10 10 100 100 re W n
1 0 0 rg
20 20 m
100 20 l
100 100 l
20 100 l
h
f
0 0 1 RG
20 w
0 J
0 j
4 M
[] 0 d
20 20 m
100 20 l
100 100 l
20 100 l
h
S
0 G
/GS1 gs
q
20 0 0 10 10 10 cm
1 w
[1 2] 2 d
0 0 m
2 2 l
S
Q
/GS2 gs
10 60 m
110 60 l
S
Q
0 0 1 1 re f
`
	assert.Equal(t, want, got, "content")
}

func TestDrawGroupOpacityIsComposited(t *testing.T) {
	im := mustParse(t, `<svg viewBox="0 0 10 10"><g opacity=".5">
  <rect width="8" height="8" fill="#f00"/><rect x="2" y="2" width="8" height="8" fill="#00f"/></g></svg>`)
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	im.Draw(doc, pg, 0, 0, 10, 10)
	var buf bytes.Buffer
	_, err := doc.WriteTo(&buf)
	require.NoError(t, err)
	out := buf.String()
	assert.Contains(t, out, "/Group << /Type /Group /S /Transparency", "the children form a transparency group")
	assert.Contains(t, pageContentOf(t, out), "/Im1 Do", "the group is painted on the page")
	assert.NotContains(t, pageContentOf(t, out), "1 0 0 rg", "the children are not drawn on the page itself")
	assert.Contains(t, out, "/ca 0.5", "the group is painted with its opacity")
}

func TestDrawSingleObjectOpacityIsNotGrouped(t *testing.T) {
	im := mustParse(t, `<svg viewBox="0 0 10 10"><g opacity=".5"><rect width="8" height="8" fill="#f00"/></g></svg>`)
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	im.Draw(doc, pg, 0, 0, 10, 10)
	var buf bytes.Buffer
	_, err := doc.WriteTo(&buf)
	require.NoError(t, err)
	assert.NotContains(t, buf.String(), "/Subtype /Form", "one painted object needs no group")
}

func TestDrawDeepRenderTree(t *testing.T) {
	leafNode := &node{m: pdf.Identity, opacity: 1, leaf: &shapeLeaf{
		paintOps: paintOps{fill: paint{c: css.Color{R: 1, A: 1}}},
		path:     rectPath(0, 0, 10, 10, 0, 0),
	}}
	root := leafNode
	for range 3 * maxDepth {
		root = &node{m: pdf.Identity, opacity: 1, kids: []*node{root}}
	}
	im := &Image{Width: 10, Height: 10, root: root, viewBox: rect{0, 0, 10, 10}, aspect: parseAspect("")}
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	im.Draw(doc, pg, 0, 0, 10, 10)
	assert.Contains(t, pageContent(t, doc), "1 0 0 rg", "content below the old depth cap is drawn")
}

func TestDrawLeavesStateBalanced(t *testing.T) {
	for _, name := range fixtureNames {
		im := mustParse(t, fixtures[name])
		doc := pdf.New()
		doc.SetCompression(false)
		pg := doc.AddPage(300, 300)
		im.Draw(doc, pg, 10, 10, 200, 150)
		pg.FillRect(0, 0, 1, 1)
		content := pageContent(t, doc)
		depth := 0
		for line := range strings.SplitSeq(content, "\n") {
			switch {
			case line == "q":
				depth++
			case line == "Q":
				depth--
			case strings.HasPrefix(line, "q "): // DrawImage: "q ... cm /Im1 Do Q"
				assert.True(t, strings.HasSuffix(line, " Q"), "%s: unbalanced inline save: %s", name, line)
			}
			require.GreaterOrEqual(t, depth, 0, "%s: restore without save", name)
		}
		assert.Equal(t, 0, depth, "%s: unbalanced saves", name)
		assert.True(t, strings.HasPrefix(content, "q\n10 10 200 150 re W n\n") && strings.HasSuffix(content, "Q\n0 0 1 1 re f\n"), "%s: drawing is not wrapped in save, clip, restore", name)
		for _, bad := range []string{"NaN", "Inf", "e+", "e-"} {
			assert.NotContains(t, content, bad, "%s: content contains %q", name, bad)
		}
	}
}

func TestDrawDegenerateRect(t *testing.T) {
	im := mustParse(t, fixtures["shapes"])
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	for _, r := range [][4]float64{{0, 0, 0, 10}, {0, 0, 10, -1}, {0, 0, math.NaN(), 10}, {math.Inf(1), 0, 10, 10}, {0, 0, math.Inf(1), 10}, {math.NaN(), 0, 10, 10}} {
		im.Draw(doc, pg, r[0], r[1], r[2], r[3])
	}
	im.Draw(nil, pg, 0, 0, 10, 10)
	im.Draw(doc, nil, 0, 0, 10, 10)
	assert.Empty(t, strings.TrimSpace(pageContent(t, doc)), "degenerate rectangles produced output")
}

func TestOverflowVisible(t *testing.T) {
	const body = `><circle cx="5" cy="5" r="20"/></svg>`
	for src, wantClip := range map[string]bool{
		`<svg viewBox="0 0 10 10"` + body:                           true,
		`<svg viewBox="0 0 10 10" overflow="visible"` + body:        false,
		`<svg viewBox="0 0 10 10" style="overflow: visible"` + body: false,
		`<svg viewBox="0 0 10 10" overflow="hidden"` + body:         true,
	} {
		doc := pdf.New()
		doc.SetCompression(false)
		pg := doc.AddPage(100, 100)
		mustParse(t, src).Draw(doc, pg, 10, 10, 50, 50)
		assert.Equal(t, wantClip, strings.Contains(pageContent(t, doc), "10 10 50 50 re W n"), "%s: clipped", src)
	}
}

func TestConcurrentDraw(t *testing.T) {
	im := mustParse(t, fixtures["gradients"])
	text := mustParse(t, fixtures["text"])
	var wg sync.WaitGroup
	outputs := make([][]byte, 8)
	for i := range outputs {
		wg.Go(func() {
			doc := pdf.New()
			pg := doc.AddPage(300, 300)
			im.Draw(doc, pg, 0, 0, 300, 200)
			text.Draw(doc, pg, 0, 200, 300, 100)
			var buf bytes.Buffer
			_, err := doc.WriteTo(&buf)
			assert.NoError(t, err)
			outputs[i] = buf.Bytes()
		})
	}
	wg.Wait()
	for i, out := range outputs {
		// Only the trailer /ID and offsets could differ, and they do not.
		assert.Equal(t, outputs[0], out, "output %d differs from output 0", i)
	}
}

// TestRasterize renders the first showcase page with the system PDF
// renderer and checks the probes against its pixels. TestRenderTree checks
// most of the same probes on every platform.
func TestRasterize(t *testing.T) {
	sips, err := exec.LookPath("sips")
	if err != nil {
		if runtime.GOOS == "darwin" {
			t.Fatalf("sips is part of macOS but was not found: %v", err)
		}
		t.Skip("sips not available")
	}
	data, cells := renderShowcase(t, font.NewEmptyCollection())
	dir := t.TempDir()
	pdfPath, pngPath := filepath.Join(dir, "showcase.pdf"), filepath.Join(dir, "showcase.png")
	require.NoError(t, os.WriteFile(pdfPath, data, 0o644))
	out, err := exec.CommandContext(t.Context(), sips, "-s", "format", "png", "-Z", "2376", pdfPath, "--out", pngPath).CombinedOutput()
	require.NoError(t, err, "sips failed: %s", out)
	f, err := os.Open(pngPath)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	require.NoError(t, err)
	b := img.Bounds()
	scale := float64(b.Dy()) / 792
	sizes := map[string][2]float64{
		"shapes": {240, 160}, "icons": {120, 80}, "paths": {200, 120}, "transforms": {200, 120},
		"gradients": {300, 200}, "clip": {240, 100},
	}
	// at samples the page at a point given in a fixture's user units.
	at := func(name string, ux, uy float64) (int, int, int) {
		c, vb := cells[name], sizes[name]
		s := math.Min(c.w/vb[0], c.h/vb[1])
		x := c.x + (c.w-vb[0]*s)/2 + ux*s
		y := c.y + (c.h-vb[1]*s)/2 + uy*s
		pr, pg, pb, pa := img.At(b.Min.X+int(x*scale), b.Min.Y+int(y*scale)).RGBA()
		over := func(v uint32) int { return int((v + 0xFFFF - pa) >> 8) }
		return over(pr), over(pg), over(pb)
	}
	// The renderer color-manages DeviceRGB, which shifts saturated colors
	// noticeably; the probes only tell clearly different colors apart.
	const tolerance = 100
	for _, pr := range probes {
		r, g, bl := at(pr.fixture, pr.x, pr.y)
		assert.False(t, abs(r-pr.want[0]) > tolerance || abs(g-pr.want[1]) > tolerance || abs(bl-pr.want[2]) > tolerance,
			"%s (%v, %v) %s: got (%d, %d, %d), want about %v", pr.fixture, pr.x, pr.y, pr.what, r, g, bl, pr.want)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Every <use> instance of a gradient-filled shape shares one shading: the
// draw does not rebuild the shading's function per instance.
func TestDrawGradientInstancesShareShadings(t *testing.T) {
	fastestDraw := func(stops int) time.Duration {
		var sb strings.Builder
		sb.WriteString(`<linearGradient id="g">`)
		for i := range stops {
			fmt.Fprintf(&sb, `<stop offset="%g" stop-color="#%06x"/>`, float64(i)/float64(stops-1), i*997)
		}
		sb.WriteString(`</linearGradient>`)
		im := mustParse(t, fanOut(sb.String(), `<rect id="a0" width="1" height="1" fill="url(#g)"/>`, 3))
		d := time.Duration(1<<63 - 1)
		for range 3 {
			doc := pdf.New()
			pg := doc.AddPage(100, 100)
			start := time.Now()
			im.Draw(doc, pg, 0, 0, 10, 10)
			d = min(d, time.Since(start))
		}
		return d
	}
	few, many := fastestDraw(2), fastestDraw(200)
	assert.Less(t, many, 3*few+50*time.Millisecond, "1,000 instances: %v with 200 stops, %v with 2", many, few)
}
