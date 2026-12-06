package html2pdf

import (
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The synthetic latin and latin-ext subsets of internal/font (see its
// TestSubsetFixtures): the latin one covers ASCII and Latin-1, the
// latin-ext one U+0100-017F, plus a space and an A that its unicode-range
// excludes, with taller line metrics.
func subsetDataURL(t testing.TB, file string) string {
	t.Helper()
	data, err := os.ReadFile("internal/font/testdata/" + file)
	require.NoError(t, err)
	return "data:font/woff2;base64," + base64.StdEncoding.EncodeToString(data)
}

// subsetRules returns two @font-face rules, latin-ext first,
// with the fixture subsets as sources (from base, or as data: URLs).
func subsetRules(t testing.TB, base string) string {
	latin, ext := base+"synth-latin.woff2", base+"synth-latinext.woff2"
	if base == "" {
		latin, ext = subsetDataURL(t, "synth-latin.woff2"), subsetDataURL(t, "synth-latinext.woff2")
	}
	return `@font-face { font-family: 'Lato'; font-style: normal; font-weight: 400; src: url(` + ext + `) format('woff2');
  unicode-range: U+0100-024F, U+0259, U+1E00-1EFF, U+2020, U+20A0-20AB, U+20AD-20CF, U+2113, U+2C60-2C7F, U+A720-A7FF; }
@font-face { font-family: 'Lato'; font-style: normal; font-weight: 400; src: url(` + latin + `) format('woff2');
  unicode-range: U+0000-00FF, U+0131, U+0152-0153, U+02BB-02BC, U+02C6, U+02DA, U+02DC, U+2000-206F, U+2074, U+20AC, U+2122, U+2191, U+2193, U+2212, U+2215, U+FEFF, U+FFFD; }
`
}

const issueText = "Tax invoice 12345 Łódź"

// pdfFonts maps the BaseFont of each embedded (Type0) font of an
// uncompressed PDF, without its subset tag, to the text its ToUnicode
// CMap maps glyphs to, in glyph id order; a glyph 0 (.notdef) maps to
// "\x00".
func pdfFonts(t *testing.T, pdf string) map[string]string {
	t.Helper()
	fontRE := regexp.MustCompile(`/Subtype /Type0 /BaseFont /(?:[A-Z]{6}\+)?([^ /]+) .*?/ToUnicode (\d+) 0 R`)
	out := map[string]string{}
	for _, m := range fontRE.FindAllStringSubmatch(pdf, -1) {
		obj := regexp.MustCompile(`(?s)\n` + m[2] + ` 0 obj.*?endcodespacerange(.*?)endstream`).FindStringSubmatch(pdf)
		require.NotNil(t, obj, "ToUnicode %s 0 R not found", m[2])
		var b strings.Builder
		for _, e := range regexp.MustCompile(`<([0-9A-F]{4})> <([0-9A-F]+)>`).FindAllStringSubmatch(obj[1], -1) {
			if e[1] == "0000" {
				b.WriteByte(0)
				continue
			}
			var u []uint16
			for i := 0; i+4 <= len(e[2]); i += 4 {
				v, _ := strconv.ParseUint(e[2][i:i+4], 16, 16)
				u = append(u, uint16(v))
			}
			for _, r := range string(utf16Decode(u)) {
				b.WriteRune(r)
			}
		}
		out[m[1]] += b.String()
	}
	return out
}

func utf16Decode(u []uint16) []rune {
	var out []rune
	for i := 0; i < len(u); i++ {
		if u[i] >= 0xD800 && u[i] < 0xDC00 && i+1 < len(u) {
			out = append(out, rune(u[i]-0xD800)<<10+rune(u[i+1]-0xDC00)+0x10000)
			i++
			continue
		}
		out = append(out, rune(u[i]))
	}
	return out
}

func sortedRunes(s string) string {
	rs := []rune(s)
	slices.Sort(rs)
	var out []rune
	for i, r := range rs {
		if i == 0 || r != rs[i-1] {
			out = append(out, r)
		}
	}
	return string(out)
}

// TestFontFaceUnicodeRange checks that, with a family declared as Google
// Fonts declares it, one @font-face rule per subset separated by
// unicode-range, every character is drawn from the face whose range
// includes it, none from .notdef or a fallback font, and the line metrics
// come from the latin face (whose range has the space).
func TestFontFaceUnicodeRange(t *testing.T) {
	var h recorder
	d := New(NoPDFCompression(true), Logger(slog.New(&h)))
	d.newFonts = font.NewEmptyCollection
	d.AddHTML(`<style>` + subsetRules(t, "") + `p { font-family: 'Lato'; font-size: 20px; margin: 0 }</style><p>` + issueText + `</p>`)
	r := render(t, d)
	var drawn strings.Builder
	var base float64
	for _, it := range r.objs[0].buckets[0] {
		if it.Kind != layout.IText {
			continue
		}
		want := "SynthLatin-Regular"
		if strings.ContainsAny(it.Text, "Łź") {
			want = "SynthLatinExt-Regular"
			assert.Empty(t, strings.Trim(it.Text, "Łź"), "run %q mixes faces", it.Text)
		}
		assert.Equal(t, want, it.Face.PostScriptName(), "%q drawn in", it.Text)
		if base == 0 {
			base = it.Base
		} else {
			assert.InDelta(t, base, it.Base, 1e-9, "%q baseline", it.Text)
		}
		drawn.WriteString(it.Text)
	}
	assert.Equal(t, strings.ReplaceAll(issueText, " ", ""), strings.ReplaceAll(drawn.String(), " ", ""), "drawn %q", drawn.String())
	assert.Empty(t, h.attrs(missingGlyphMsg, logChar), "missing glyphs reported")

	data, err := d.Bytes()
	require.NoError(t, err)
	fonts := pdfFonts(t, string(data))
	want := map[string]string{
		"SynthLatin-Regular":    sortedRunes("Tax invoice12345ód"),
		"SynthLatinExt-Regular": sortedRunes("Łź"),
	}
	for name, chars := range fonts {
		fonts[name] = sortedRunes(chars)
	}
	assert.Equal(t, want, fonts, "embedded fonts and their characters")
	assert.NotContains(t, string(data), "/Subtype /Type1", "a standard font is used")

	// The line box is that of the latin face, declared second: the same as
	// with the latin face alone.
	d2 := New()
	d2.newFonts = font.NewEmptyCollection
	d2.AddHTML(`<style>@font-face { font-family: 'Lato'; src: url(` + subsetDataURL(t, "synth-latin.woff2") + `) }
		p { font-family: 'Lato'; font-size: 20px; margin: 0 }</style><p>Tax invoice 12345</p>`)
	it := textItem(t, render(t, d2).objs[0], "Tax")
	assert.InDelta(t, base, it.Base, 1e-9, "baseline with the latin face alone, against both subsets")
	assert.Equal(t, "SynthLatin-Regular", it.Face.PostScriptName())
}

// TestFontFaceUnicodeRangeFetches checks that only the subsets a document
// uses are fetched, each once, and the prefetch agrees with the layout.
func TestFontFaceUnicodeRangeFetches(t *testing.T) {
	fixtures := map[string][]byte{}
	for _, f := range []string{"synth-latin.woff2", "synth-latinext.woff2"} {
		data, err := os.ReadFile("internal/font/testdata/" + f)
		require.NoError(t, err)
		fixtures["/"+f] = data
	}
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if data, ok := fixtures[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "font/woff2")
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		text    string
		workers int
		want    []string
	}{
		{"Tax invoice 12345", sequential, []string{"/synth-latin.woff2"}},
		{"Tax invoice 12345", defaultPrefetchWorkers, []string{"/synth-latin.woff2"}},
		{issueText, sequential, []string{"/synth-latin.woff2", "/synth-latinext.woff2"}},
		{issueText, defaultPrefetchWorkers, []string{"/synth-latin.woff2", "/synth-latinext.woff2"}},
		{"Łódź", defaultPrefetchWorkers, []string{"/synth-latin.woff2", "/synth-latinext.woff2"}},
	} {
		func() {
			d := New(prefetchWorkers(tc.workers))
			d.newFonts = font.NewEmptyCollection
			d.AddHTML(`<style>` + subsetRules(t, srv.URL+"/") + `
				@font-face { font-family: Unused; src: url(` + srv.URL + `/unused.woff2) }
				p { font-family: 'Lato' }</style>
				<p>` + tc.text + `</p>`)
			_, err := d.Bytes()
			require.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			got := make([]string, 0, len(hits))
			for p, n := range hits {
				assert.Equal(t, 1, n, "%q, %d workers: %s fetched", tc.text, tc.workers, p)
				got = append(got, p)
			}
			sort.Strings(got)
			assert.Equal(t, tc.want, got, "%q, %d workers: fetched", tc.text, tc.workers)
			hits = map[string]int{}
		}()
	}
}

// PDF/A needs every glyph drawn to exist: true of the subsets, not of a
// character that no font has.
func TestFontFaceUnicodeRangePDFA(t *testing.T) {
	for _, tc := range []struct {
		text string
		ok   bool
	}{{issueText, true}, {issueText + " ƀ", false}} {
		d := New(PDFA(PDFA2b), TaggedPDF(true))
		d.newFonts = font.NewEmptyCollection
		d.AddHTML(`<style>` + subsetRules(t, "") + `p { font-family: 'Lato' }</style><p>` + tc.text + `</p>`)
		_, err := d.Bytes()
		if tc.ok {
			assert.NoError(t, err, "%q: PDF/A", tc.text)
		} else {
			assert.ErrorIs(t, err, ErrPDFA, "%q: PDF/A", tc.text)
		}
	}
}

// A character missing from every face of the family comes from the next
// family of font-family, and is reported missing (and drawn as .notdef)
// only when no font has it.
func TestFontFaceNextFamily(t *testing.T) {
	var h recorder
	d := New(Logger(slog.New(&h)))
	d.newFonts = font.NewEmptyCollection
	d.AddHTML(`<style>@font-face { font-family: Ext; src: url(` + subsetDataURL(t, "synth-latinext.woff2") + `); unicode-range: U+0100-017F }
		p { font-family: Ext, Times }</style><p>Łx ƀ</p>`)
	r := render(t, d)
	faces := map[string]string{}
	for _, it := range r.objs[0].buckets[0] {
		if it.Kind == layout.IText {
			faces[it.Text] = it.Face.PostScriptName()
		}
	}
	// The space is not in Ext's range, so Times is the first available
	// font, which also draws the ƀ that no font has.
	assert.Equal(t, "SynthLatinExt-Regular", faces["Ł"], "faces %q", faces)
	assert.Equal(t, "Times-Roman", faces["x ƀ"], "faces %q", faces)
	missing := strings.Join(h.attrs(missingGlyphMsg, logChar), " ")
	assert.Contains(t, missing, "U+0180", "log does not report U+0180")
	assert.NotContains(t, missing, "U+0141", "log reports U+0141")
}
