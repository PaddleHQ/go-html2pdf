package pdf

import (
	"bytes"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	redToBlue = []GradientStop{{0, 1, 0, 0}, {1, 0, 0, 1}}
	rainbow   = []GradientStop{{0.2, 1, 0, 0}, {0.5, 1, 1, 0}, {0.5, 0, 1, 0}, {1, 0, 0, 1}}
	fadeOut   = []GradientStop{{0, 1, 1, 1}, {1, 0, 0, 0}}
)

func TestStopFunction(t *testing.T) {
	d := New()
	const red, blue = "/C0 [1 0 0] /C1 [0 0 1] /N 1 >>", "/C0 [0 0 1] /C1 [0 0 1] /N 1 >>"
	for _, tc := range []struct {
		name  string
		stops []GradientStop
		want  string
	}{
		{
			"two stops are one exponential function", redToBlue,
			"<< /FunctionType 2 /Domain [0 1] " + red,
		},
		{
			"no stops is black", nil,
			"<< /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [0] /N 1 >>",
		},
		{
			"one stop is constant",
			[]GradientStop{{0.3, 0, 0, 1}},
			"<< /FunctionType 3 /Domain [0 1] /Functions [<< /FunctionType 2 /Domain [0 1] " + blue + " << /FunctionType 2 /Domain [0 1] " + blue + "] /Bounds [0.3] /Encode [0 1 0 1] >>",
		},
		{
			"padding before the first stop and a hard edge", rainbow,
			"<< /FunctionType 3 /Domain [0 1] /Functions [" +
				"<< /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [1 0 0] /N 1 >> " +
				"<< /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [1 1 0] /N 1 >> " +
				"<< /FunctionType 2 /Domain [0 1] /C0 [0 1 0] /C1 [0 0 1] /N 1 >>" +
				"] /Bounds [0.2 0.5] /Encode [0 1 0 1 0 1] >>",
		},
		{
			"offsets are clamped and kept monotonic",
			[]GradientStop{{-1, 1, 0, 0}, {0.6, 0, 0, 1}, {0.4, 0, 0, 1}, {7, 0, 0, 1}},
			"<< /FunctionType 3 /Domain [0 1] /Functions [<< /FunctionType 2 /Domain [0 1] " + red + " << /FunctionType 2 /Domain [0 1] " + blue + "] /Bounds [0.6] /Encode [0 1 0 1] >>",
		},
		{
			"a hard edge at the very end",
			[]GradientStop{{0, 1, 0, 0}, {1, 0, 0, 1}, {1, 0, 1, 0}},
			"<< /FunctionType 2 /Domain [0 1] " + red,
		},
	} {
		got := d.stopFunction(tc.stops)
		got = strings.ReplaceAll(got, "/C0 [0 0 0] /C1 [0 0 0]", "/C0 [0] /C1 [0]")
		assert.Equal(t, tc.want, got, tc.name)
	}
}

func TestShadingStructure(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(200, 100)
	axial := d.NewAxialShading(0, 0, 1, 0, redToBlue)
	assert.Same(t, axial, d.NewAxialShading(0, 0, 1, 0, redToBlue), "equal shadings are not shared")
	radial := d.NewRadialShading(0.25, 0.25, -1, 0.5, 0.5, 0.5, rainbow)
	mask := d.NewAxialShading(0, 0, 0, 1, fadeOut)

	p.SetFillShading(axial, [6]float64{100, 0, 0, 50, 10, 20})
	p.FillRect(10, 20, 100, 50)
	p.SetFillShading(axial, [6]float64{100, 0, 0, 50, 10, 20}) // same pattern object again
	p.SetFillColor(0, 0, 0)                                    // black is the tracked default, but must still replace the pattern
	p.Save()
	p.Translate(100, 0)
	p.Scale(2, 2)
	p.SetStrokeShading(radial, [6]float64{40, 0, 0, 40, 5, 5})
	p.SetMiterLimit(4)
	p.SetMiterLimit(0)
	p.SetShadingMask(mask, [6]float64{1, 0, 0, 40, 0, 5}, 45, 45, -40, -40)
	p.StrokeRect(5, 5, 40, 40)
	p.SetTextRenderMode(1)
	p.SetTextRenderMode(9)
	p.Restore()
	p.SetStrokeColor(0, 0, 0)
	p.SetFillShading(nil, [6]float64{1, 0, 0, 1, 0, 0})
	p.SetStrokeShading(nil, [6]float64{1, 0, 0, 1, 0, 0})
	p.SetShadingMask(nil, [6]float64{1, 0, 0, 1, 0, 0}, 0, 0, 1, 1)

	// A second page using none of it must not list the resources.
	d.AddPage(100, 100).FillRect(0, 0, 10, 10)

	pp := parsePDF(t, render(t, d))
	pages := pp.find("/Type /Page ")
	require.Len(t, pages, 2, "pages")
	page := pp.objs[pages[0]]
	got := string(pp.data(t, refOf(t, page.dict, "/Contents")))
	want := `1 0 0 -1 0 100 cm
/Pattern cs /P1 scn
10 20 100 50 re f
/Pattern cs /P1 scn
0 g
q
1 0 0 1 100 0 cm
2 0 0 2 0 0 cm
/Pattern CS /P2 SCN
4 M
1 M
/GS1 gs
5 5 40 40 re S
1 Tr
0 Tr
Q
`
	assert.Equal(t, want, got, "content")

	assert.Len(t, pp.find("/ShadingType"), 3, "shading objects")
	_, ax := pp.one(t, "/ShadingType 2", "/C0 [1 0 0]")
	assert.Contains(t, ax.dict, "/ColorSpace /DeviceRGB /Coords [0 0 1 0] /Function << /FunctionType 2", "axial shading")
	assert.Contains(t, ax.dict, "/Extend [true true]", "axial shading")
	radID, rad := pp.one(t, "/ShadingType 3")
	assert.Contains(t, rad.dict, "/Coords [0.25 0.25 0 0.5 0.5 0.5] /Function << /FunctionType 3", "radial shading")

	// Pattern matrices fold in the CTM at the time of use and the y flip.
	patterns := pp.find("/PatternType 2")
	require.Len(t, patterns, 2, "patterns")
	assert.Contains(t, pp.objs[patterns[0]].dict, "/Matrix [100 0 0 -50 10 80]", "fill pattern")
	strokePattern := pp.objs[patterns[1]].dict
	assert.Contains(t, strokePattern, "/Matrix [80 0 0 -80 110 90]", "stroke pattern")
	assert.Equal(t, radID, refOf(t, strokePattern, "/Shading"), "stroke pattern shading")

	// The soft mask: an ExtGState whose luminosity group paints the shading.
	_, gs := pp.one(t, "/SMask")
	formID := refOf(t, gs.dict, "/G")
	form := pp.objs[formID]
	for _, s := range []string{"/Subtype /Form", "/BBox [5 5 45 45]", "/Group << /Type /Group /S /Transparency /CS /DeviceGray >>", "/Resources << /Shading << /Sh "} {
		assert.Contains(t, form.dict, s, "mask form")
	}
	assert.Equal(t, "1 0 0 40 0 5 cm /Sh sh\n", string(pp.data(t, formID)), "mask form content")

	for _, s := range []string{"/Pattern << /P1 ", " /P2 ", "/ExtGState << /GS1 ", "/Group << /Type /Group /S /Transparency"} {
		assert.Contains(t, page.dict, s, "page")
	}
	other := pp.objs[pages[1]].dict
	assert.NotContains(t, other, "/Pattern", "unrelated page lists shading resources")
	assert.NotContains(t, other, "/ExtGState", "unrelated page lists shading resources")
}

func TestShadingGrayscale(t *testing.T) {
	d := New()
	d.SetGrayscale(true)
	p := d.AddPage(100, 100)
	p.SetFillShading(d.NewAxialShading(0, 0, 100, 0, redToBlue), [6]float64{1, 0, 0, 1, 0, 0})
	p.FillRect(0, 0, 100, 100)
	pp := parsePDF(t, render(t, d))
	_, sh := pp.one(t, "/ShadingType 2")
	assert.Contains(t, sh.dict, "/C0 [0.299 0.299 0.299] /C1 [0.114 0.114 0.114]", "grayscale shading")
}

// TestShadingRasterise renders gradients with the system PDF renderer and
// checks colors where they are unambiguous.
func TestShadingRasterise(t *testing.T) {
	sips, err := exec.LookPath("sips")
	if err != nil {
		t.Skip("sips not available")
	}
	d := New()
	p := d.AddPage(300, 200)
	p.SetFillShading(d.NewAxialShading(0, 0, 1, 0, redToBlue), [6]float64{100, 0, 0, 1, 20, 0})
	p.FillRect(20, 20, 100, 60)
	p.Save()
	p.Translate(150, 0)
	p.SetFillShading(d.NewRadialShading(0, 0, 0, 0, 0, 1, []GradientStop{{0, 1, 1, 1}, {0.5, 0, 0.6, 0}, {1, 0, 0, 0}}), [6]float64{40, 0, 0, 40, 60, 50})
	p.FillRect(10, 0, 100, 100)
	p.Restore()
	p.SetFillColor(0, 0, 1) // replaces the pattern
	p.FillRect(20, 110, 40, 40)
	p.SetLineWidth(10)
	p.SetStrokeShading(d.NewAxialShading(0, 0, 0, 1, redToBlue), [6]float64{1, 0, 0, 60, 0, 110})
	p.Line(90, 110, 90, 170)
	p.Save()
	p.SetShadingMask(d.NewAxialShading(0, 0, 1, 0, fadeOut), [6]float64{100, 0, 0, 1, 160, 0}, 160, 120, 100, 50)
	p.SetFillColor(1, 0, 0)
	p.FillRect(150, 110, 120, 70) // wider than the mask rectangle: the excess is not painted
	p.Restore()
	p.FillRect(280, 180, 10, 10) // the mask ends with Restore
	p.DrawText(font.Standard("Helvetica"), 6, 2, 198, "shading", 0, 0)

	dir := t.TempDir()
	pdfPath, pngPath := filepath.Join(dir, "shading.pdf"), filepath.Join(dir, "shading.png")
	require.NoError(t, os.WriteFile(pdfPath, render(t, d), 0o644))
	out, err := exec.CommandContext(t.Context(), sips, "-s", "format", "png", "-Z", "900", pdfPath, "--out", pngPath).CombinedOutput()
	require.NoError(t, err, "sips failed:\n%s", out)
	raw, err := os.ReadFile(pngPath)
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(raw))
	require.NoError(t, err)
	b := img.Bounds()
	sx, sy := float64(b.Dx())/300, float64(b.Dy())/200
	for _, pr := range []struct {
		name    string
		x, y    float64
		r, g, b int
	}{
		{"axial start", 23, 50, 255, 0, 0},
		{"axial middle", 70, 50, 128, 0, 128},
		{"axial end", 117, 50, 0, 0, 255},
		{"radial center under a translate", 210, 50, 255, 255, 255},
		{"radial middle stop", 230, 50, 0, 153, 0},
		{"radial extends past the last stop", 165, 5, 0, 0, 0},
		{"plain color after a pattern", 40, 130, 0, 0, 255},
		{"stroke shading start", 90, 113, 255, 0, 0},
		{"stroke shading end", 90, 167, 0, 0, 255},
		{"mask opaque end", 163, 140, 255, 0, 0},
		{"mask transparent end", 257, 140, 255, 255, 255},
		{"outside the mask rectangle", 155, 140, 255, 255, 255},
		{"mask and its fill color gone after restore", 285, 185, 0, 0, 255},
		{"paper", 140, 100, 255, 255, 255},
	} {
		cr, cg, cb, ca := img.At(b.Min.X+int(pr.x*sx), b.Min.Y+int(pr.y*sy)).RGBA()
		over := func(c uint32) int { return int((c + 0xFFFF - ca) >> 8) }
		r, g, bl := over(cr), over(cg), over(cb)
		assert.LessOrEqual(t, abs(r-pr.r), 80, "%s: red at (%v, %v) = %d, want about %d", pr.name, pr.x, pr.y, r, pr.r)
		assert.LessOrEqual(t, abs(g-pr.g), 80, "%s: green at (%v, %v) = %d, want about %d", pr.name, pr.x, pr.y, g, pr.g)
		assert.LessOrEqual(t, abs(bl-pr.b), 80, "%s: blue at (%v, %v) = %d, want about %d", pr.name, pr.x, pr.y, bl, pr.b)
	}
}
