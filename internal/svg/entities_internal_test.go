package svg

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEntityGrowthIsBounded(t *testing.T) {
	// Every 3-byte reference expands to 1023 bytes.
	src := "<!DOCTYPE svg [<!ENTITY a \"" + strings.Repeat("x", 1023) + "\">]><svg width='1' height='1'><desc>" +
		strings.Repeat("&a;", 100000) + "</desc></svg>"
	sh := newShared(testOptions)
	out := prepare(src, sh)
	assert.LessOrEqual(t, len(out), len(src)+maxEntityGrowth, "output size")
	assert.LessOrEqual(t, sh.entityBytes, maxEntityGrowth, "growth")
	assert.Contains(t, out, "&a;", "references beyond the budget are left alone")
}

func TestEntityGrowthIsSharedWithNestedDocuments(t *testing.T) {
	doc := "<!DOCTYPE svg [<!ENTITY a \"" + strings.Repeat("x", 1023) + "\">]><svg><desc>" +
		strings.Repeat("&a;", 1000) + "</desc></svg>"
	sh := newShared(testOptions)
	for range 4 {
		prepare(doc, sh)
	}
	assert.LessOrEqual(t, sh.entityBytes, maxEntityGrowth, "growth over four documents")

	// An image nested in a data: URI is prepared with the parent's budget.
	inner := "data:image/svg+xml," + url.PathEscape(doc)
	outer := "<svg width='1' height='1'><image width='1' height='1' href=\"" + inner + "\"/></svg>"
	sh = newShared(testOptions)
	sh.entityBytes = maxEntityGrowth
	im, err := parseBytes([]byte(outer), testOptions, 0, "", sh)
	require.NoError(t, err)
	assert.NotNil(t, im, "parsed")
	assert.Equal(t, maxEntityGrowth, sh.entityBytes, "a spent budget stays spent for the nested document")
}

func TestEntitiesExpandInTextAndAttributesOnly(t *testing.T) {
	src := `<!DOCTYPE svg [ <!ENTITY c "#00f"> <!ENTITY label 'say "hi"'> ]>
<svg width="10" height="10" id="&label;"><!-- &c; --><style><![CDATA[ rect { fill: red } /* &c; */ ]]></style><?pi &c; ?><text>&c;&amp;c;</text></svg>`
	out := prepare(src, newShared(testOptions))
	assert.Contains(t, out, `id="say &quot;hi&quot;"`, "a quote in the value cannot end the attribute")
	assert.Contains(t, out, "<!-- &c; -->", "comments are literal")
	assert.Contains(t, out, "/* &c; */", "CDATA is literal")
	assert.Contains(t, out, "<?pi &c; ?>", "processing instructions are literal")
	assert.Contains(t, out, "<text>#00f&amp;c;</text>", "text is expanded")
	assert.NotContains(t, out, "DOCTYPE", "the DOCTYPE is removed")

	im := mustParse(t, src)
	assert.InDelta(t, 10, im.Width, 1e-9, "width")
}

func TestExternalEntitiesAreNotExpanded(t *testing.T) {
	for _, decl := range []string{
		`<!ENTITY x SYSTEM "http://10.0.0.1/a.png">`,
		`<!ENTITY x PUBLIC "-//X//Y" "http://10.0.0.1/a.png">`,
	} {
		out := prepare(`<!DOCTYPE svg [`+decl+`]><svg><image href="&x;"/></svg>`, newShared(testOptions))
		assert.Contains(t, out, `href="&x;"`, decl)
		assert.NotContains(t, out, "10.0.0.1", decl)
	}
}

func TestSVGPrefixIsDropped(t *testing.T) {
	out := prepare(`<svg:svg xmlns:svg="http://www.w3.org/2000/svg"><svg:rect/><svg:g></svg:g></svg:svg>`, newShared(testOptions))
	assert.NotContains(t, out, "svg:rect", "start tag prefix")
	assert.NotContains(t, out, "</svg:", "end tag prefix")
	assert.Contains(t, out, "xmlns:svg=", "attributes are untouched")
}

func TestStandaloneFileSyntax(t *testing.T) {
	im := mustParse(t, "\xEF\xBB\xBF"+`<?xml version="1.0" encoding="utf-8"?>
<?xml-stylesheet href="x.css"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [
	<!ENTITY ns_svg "http://www.w3.org/2000/svg">
	<!ENTITY blue "#0000ff">
	<!ENTITY bomb "&blue;&blue;&blue;">
	<!ENTITY % param "ignored">
]>
<!-- comment with <svg> inside -->
<svg:svg xmlns:svg="&ns_svg;" width="10" height="10">
	<svg:rect width="5" height="5" fill="&blue;"/>
	<svg:g><![CDATA[ ignored text ]]><svg:circle r="2" fill="&bomb;"/></svg:g>
</svg:svg>`)
	got := leaves(im)
	require.Len(t, got, 2, "leaves")
	require.Equal(t, "#0000ff", hex(got[0].fill.c), "first leaf fill")
	require.Equal(t, "#000000", hex(got[1].fill.c), "second leaf fill")
	assert.InDelta(t, 10, im.Width, 1e-9, "width")
}

// The internal subset may be closed by "]" and ">" with white space
// between, and the svg: prefix is matched in any case, as IsSVG does.
func TestStandaloneFileVariants(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"spaced subset end": "<!DOCTYPE svg [ <!ENTITY c \"]#0000ff\"> ]\n ><svg width='10' height='10'>" +
			"<rect width='1' height='1' fill='&c;'/><circle r='1'/></svg>",
		"upper-case prefix": "<SVG:svg xmlns:svg='http://www.w3.org/2000/svg' width='10' height='10'>" +
			"<Svg:rect width='1' height='1'/><SVG:circle r='1'/></SVG:svg>",
	} {
		im, err := ParseBytes([]byte(src), testOptions)
		require.NoError(t, err, name)
		assert.Len(t, leaves(im), 2, "%s: a self-closed shape and its sibling", name)
	}
}

func TestMalformedEntityKeepsTheNextDeclaration(t *testing.T) {
	out := prepare(`<!DOCTYPE svg [<!ENTITY bad noquote><!ENTITY good "G">]><svg><text>[&bad;][&good;]</text></svg>`, newShared(testOptions))
	assert.Contains(t, out, "<text>[&bad;][G]</text>")
}

// Each declaration reads only its own tokens, not the rest of the subset.
func TestEntityDeclarationsReadOnlyTheirOwnTokens(t *testing.T) {
	src := func(junk int) string {
		return "<!DOCTYPE svg [" + strings.Repeat(`<!ENTITY e "v">`, 64) + strings.Repeat("a ", junk) +
			"]><svg width='1' height='1'/>"
	}
	fastest := func(s string) time.Duration {
		d := time.Duration(1<<63 - 1)
		for range 3 {
			start := time.Now()
			prepare(s, newShared(testOptions))
			d = min(d, time.Since(start))
		}
		return d
	}
	none, junk := fastest(src(0)), fastest(src(1<<19))
	assert.Less(t, junk, 50*time.Millisecond+none, "1 MiB of junk %v, none %v", junk, none)
}
