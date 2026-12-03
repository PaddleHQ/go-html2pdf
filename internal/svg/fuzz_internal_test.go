package svg

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var parseSeeds = []string{
	``, `<svg`, `<svg/>`, `<svg><`, `<svg width="1e308" height="-0" viewBox="0 0 0 0"/>`,
	`<svg viewBox="0 0 24 24"><path d="M1 1L5 5h3v-2A5 5 0 1 1 9 9zC1 2 3 4 5 6s1 2 3 4Q1 1 2 2t3 3"/></svg>`,
	`<svg><g transform="rotate(45 1 1) scale(2) skewX(1e308)"><rect width="1em" height="50%" rx="2"/></g></svg>`,
	`<svg><svg x="1" width="10" viewBox="0 0 1 1" preserveAspectRatio="xMaxYMin slice"><circle r="1"/></svg></svg>`,
	`<svg><switch><ellipse rx="1" ry="2"/><line x2="5"/></switch><polygon points="1 2 3 4 5"/></svg>`,
	`<svg font-size="2rem" fill="currentColor" opacity="0.5"><rect width="50vw" height="10vh"/></svg>`,
	`<svg><path d="M0 0 A1e160 1e160 30 0 0 10 0 A 1 1 0 1 1 . ."/></svg>`,
}

// FuzzParseBytes checks that no input makes ParseBytes or Draw panic.
func FuzzParseBytes(f *testing.F) {
	for _, s := range parseSeeds {
		f.Add([]byte(s))
	}
	for _, n := range fixtureNames {
		f.Add([]byte(fixtures[n]))
	}
	for _, s := range nasty[:20] {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		exercise(t, data, testOptions)
	})
}

// TestParseDeepDOM checks the nesting cap on a DOM built by hand, which can
// be deeper than anything the parser produces.
func TestParseDeepDOM(t *testing.T) {
	root := dom.NewElement("svg")
	cur := root
	for range 100000 {
		g := dom.NewElement("g")
		cur.AppendChild(g)
		cur = g
	}
	rect := dom.NewElement("rect")
	rect.Attrs["width"] = "1"
	rect.Attrs["height"] = "1"
	cur.AppendChild(rect)
	im, err := Parse(root, testOptions)
	require.NoError(t, err)
	assert.Nil(t, im.root, "content below the nesting cap was rendered")
}

// nasty holds inputs that have tripped up SVG renderers.
var nasty = []string{
	`<svg viewBox="0 0 1 02"width="1e308">`,
	`<svg viewBox="0 0 1e308 1e-308" height="1e300"><rect width="1" height="1"/></svg>`,
	`<svg viewBox="0 0 -1 -1"><rect width="1" height="1"/></svg>`,
	`<svg viewBox="0 0 1e308 1e308" width="1e308" height="1e-320"><rect width="1e308" height="1e308" stroke="red" stroke-width="1e308"/></svg>`,
	`<svg><path d="M 1e308 1e308 L -1e308 -1e308 A 1e308 1e308 1e308 1 1 0 0 Z" stroke="red"/></svg>`,
	`<svg><path d="M0 0A1e-300 1e-300 0 0 1 1 1A1e300 1e-300 45 1 0 5 5"/></svg>`,
	`<svg><path d="M0 0a"/><path d="M"/><path d="MZ"/><path d="M0 0zzzzL"/><path d="m1 1 1"/><path/></svg>`,
	`<svg><g transform="scale(1e308) scale(1e308)"><rect width="1" height="1"/></g></svg>`,
	`<svg><g transform="matrix(0 0 0 0 0 0)"><rect width="1" height="1"/></g><rect transform="rotate(" width="1" height="1"/></svg>`,
	`<svg><rect width="10" height="10" rx="-5" ry="1e308" stroke="red" stroke-dasharray="1e308 1e308" stroke-dashoffset="-1e308"/></svg>`,
	`<svg><rect width="10" height="10" stroke="red" stroke-dasharray="1e-320" stroke-miterlimit="0" stroke-width="-1"/></svg>`,
	`<svg><linearGradient id="g" href="#g"><stop offset="nan"/></linearGradient><rect width="1" height="1" fill="url(#g)"/></svg>`,
	`<svg><linearGradient id="g" gradientTransform="scale(0)"><stop/><stop offset="1"/></linearGradient><rect width="1" height="1" fill="url(#g)"/></svg>`,
	`<svg><radialGradient id="g" r="0" fx="1e308" fr="5"><stop/><stop offset="1" stop-opacity="0"/></radialGradient><rect width="1" height="1" fill="url(#g)" stroke="url(#g)"/></svg>`,
	`<svg><radialGradient id="g" r="1e308" cx="-1e308"><stop/><stop offset="1" stop-opacity="0"/></radialGradient><rect width="1" height="1" fill="url(#g)" stroke="url(#g)"/></svg>`,
	`<svg><clipPath id="c"><rect width="1" height="1" clip-path="url(#c)"/><use href="#u"/></clipPath><g id="u" clip-path="url(#c)"><rect width="1" height="1"/></g></svg>`,
	`<svg><clipPath id="c" clipPathUnits="objectBoundingBox"><rect width="1" height="1"/></clipPath><line x2="5" stroke="red" clip-path="url(#c)"/></svg>`,
	`<svg><use href="#s" width="-1" height="0"/><symbol id="s" viewBox="0 0 0 0"><use href="#s"/></symbol></svg>`,
	`<svg id="r"><use href="#r"/><svg><use href="#r"/></svg></svg>`,
	`<svg><text x="nan" y="1e308" font-size="1e308" dx="a b c" letter-spacing="1e308">text<tspan font-size="-5">x</tspan><tspan><tspan><tspan/></tspan></tspan></text></svg>`,
	`<svg><text font-size="10" stroke="red" fill="url(#none)" transform="skewX(90)">` + "\x00�\U0001F600 emoji ́" + `</text></svg>`,
	`<svg><image href="data:image/png;base64," width="10"/><image href="data:image/svg+xml,<svg><image href='data:image/svg+xml,<svg/>'/></svg>"/></svg>`,
	`<svg><style>*{fill:url(</style><style>@media{{{{</style><rect style="fill:;;;:;stroke:" width="1" height="1"/></svg>`,
	`<svg><rect width="1" height="1" fill="url(" stroke="url(#" opacity="nan" fill-opacity="1e308"/></svg>`,
	`<svg><svg><svg><svg width="0"><rect width="1" height="1"/></svg></svg></svg><svg viewBox="1 2 3"/></svg>`,
	`<svg><switch/><switch><switch><g/></switch></switch><a/><g/><defs><rect width="1" height="1"/></defs></svg>`,
	`<svg preserveAspectRatio="xMidYMid slice slice slice" viewBox="0,0,,10"><circle r="1"/></svg>`,
	`<svg width="100%" height="100%" viewBox="0 0 10 1e-300"><circle r="1"/></svg>`,
	`<svg><polygon points="0,0 1e308,1e308 -1e308,5 nan"/><polyline points="1"/><polyline points="1 2"/><line stroke="red"/></svg>`,
	`<svg><rect width="1" height="1" transform="` + strings.Repeat("rotate(1) ", 5000) + `"/></svg>`,
	`<svg>` + strings.Repeat("<g>", 3000) + `<rect width="1" height="1"/>` + strings.Repeat("</g>", 3000) + `</svg>`,
	`<svg>` + strings.Repeat(`<svg x="1">`, 600) + `<rect width="1" height="1"/>`,
	`<svg><text>` + strings.Repeat("<tspan>", 3000) + `x</text></svg>`,
	`<svg><path d="` + strings.Repeat("M0 0A5 5 0 1 1 1 1", 20000) + `"/></svg>`,
}

// exercise parses src and, when that succeeds, draws it in several ways. It
// must never panic or hang whatever the input.
func exercise(t testing.TB, src []byte, o Options) {
	im, err := ParseBytes(src, o)
	if err != nil {
		return
	}
	require.True(t, im.Width > 0 && im.Height > 0 && !math.IsInf(im.Width, 0) && !math.IsInf(im.Height, 0), "intrinsic size %v x %v for %q", im.Width, im.Height, truncate(src))
	doc := pdf.New()
	pg := doc.AddPage(200, 200)
	im.Draw(doc, pg, 10, 10, 100, 80)
	pg.Transform(0.5, 0.2, -0.3, 2, 5, 5)
	im.Draw(doc, pg, -10, -10, 1e-3, 1e6)
	_, err = doc.WriteTo(discard{})
	require.NoError(t, err, "WriteTo for %q", truncate(src))
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func truncate(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "..."
	}
	return string(b)
}

func TestRobustness(t *testing.T) {
	for _, src := range nasty {
		exercise(t, []byte(src), testOptions)
	}
}

// TestMutations feeds truncated and randomly corrupted fixtures through the
// whole pipeline.
func TestMutations(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	alphabet := []byte("<>/=\"' #().,-+%;:&0123456789eEzZmMaAcCxy\x00\xff\n")
	names := append([]string{}, fixtureNames...)
	inputs := map[string][]byte{}
	for _, n := range names {
		inputs[n] = []byte(fixtures[n])
	}
	names = append(names, "inline")
	inputs["inline"] = []byte(strings.Replace(inlineHTML, "CHECKER", checkerURI, 1))

	step, mutations := 11, 200
	if testing.Short() {
		step, mutations = 41, 40
	}
	for _, name := range names {
		src := inputs[name]
		for cut := 0; cut < len(src); cut += step {
			exercise(t, src[:cut], testOptions)
			exercise(t, src[cut:], testOptions)
		}
		for i := 0; i < mutations; i++ {
			m := append([]byte{}, src...)
			for k := rng.Intn(4) + 1; k > 0; k-- {
				pos := rng.Intn(len(m))
				switch rng.Intn(4) {
				case 0: // overwrite
					m[pos] = alphabet[rng.Intn(len(alphabet))]
				case 1: // delete a span
					end := min(len(m), pos+rng.Intn(20))
					m = append(m[:pos], m[end:]...)
				case 2: // duplicate a span
					end := min(len(m), pos+rng.Intn(60))
					m = append(m[:end], append(append([]byte{}, m[pos:end]...), m[end:]...)...)
				case 3: // swap a number for an extreme one
					extreme := []string{"1e308", "-1e308", "0", "-0", "1e-320", "NaN", "999999999999", ".", "-"}
					m = append(m[:pos], append([]byte(extreme[rng.Intn(len(extreme))]), m[pos:]...)...)
				}
				if len(m) == 0 {
					break
				}
			}
			exercise(t, m, testOptions)
		}
	}
}
