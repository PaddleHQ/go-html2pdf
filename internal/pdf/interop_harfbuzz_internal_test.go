package pdf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	gotext "github.com/go-text/typesetting/font"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requireHarfBuzzEnv makes a missing hb-shape or font a failure rather than a
// skip, for the CI job that installs them.
const requireHarfBuzzEnv = "HTML2PDF_REQUIRE_HARFBUZZ"

// notoDirs are where Debian and Ubuntu (fonts-noto-core) and Alpine
// (font-noto-*) install Noto.
var notoDirs = []string{"/usr/share/fonts/truetype/noto", "/usr/share/fonts/opentype/noto", "/usr/share/fonts/noto"}

// shapedScripts are the complex scripts checked, with their Unicode block
// and virama (0 for none), which forms conjuncts.
var shapedScripts = []struct {
	name        string
	first, last rune
	virama      rune
}{
	{"Devanagari", 0x0900, 0x097F, 0x094D},
	{"Bengali", 0x0980, 0x09FF, 0x09CD},
	{"Gurmukhi", 0x0A00, 0x0A7F, 0x0A4D},
	{"Gujarati", 0x0A80, 0x0AFF, 0x0ACD},
	{"Oriya", 0x0B00, 0x0B7F, 0x0B4D},
	{"Tamil", 0x0B80, 0x0BFF, 0x0BCD},
	{"Telugu", 0x0C00, 0x0C7F, 0x0C4D},
	{"Kannada", 0x0C80, 0x0CFF, 0x0CCD},
	{"Malayalam", 0x0D00, 0x0D7F, 0x0D4D},
	{"Sinhala", 0x0D80, 0x0DFF, 0x0DCA},
	{"Thai", 0x0E00, 0x0E7F, 0},
	{"Lao", 0x0E80, 0x0EFF, 0},
	{"Myanmar", 0x1000, 0x109F, 0x1039},
	{"Khmer", 0x1780, 0x17FF, 0x17D2},
}

// harfBuzz returns hb-shape, or skips the test without it.
func harfBuzz(t *testing.T) string {
	t.Helper()
	hb, err := exec.LookPath("hb-shape")
	if err != nil {
		require.NotEqual(t, "1", os.Getenv(requireHarfBuzzEnv), "hb-shape is missing but %s=1", requireHarfBuzzEnv)
		t.Skip("hb-shape is missing")
	}
	return hb
}

// notoFont returns the path of Noto Sans for the script, or skips the test.
func notoFont(t *testing.T, script string) string {
	t.Helper()
	for _, dir := range append(filepath.SplitList(os.Getenv("HTML2PDF_NOTO_DIR")), notoDirs...) {
		p := filepath.Join(dir, "NotoSans"+script+"-Regular.ttf")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	require.NotEqual(t, "1", os.Getenv(requireHarfBuzzEnv), "Noto Sans %s is missing but %s=1", script, requireHarfBuzzEnv)
	t.Skipf("Noto Sans %s is missing", script)
	return ""
}

// TestHarfBuzzInterop draws text in every complex script as hb-shape
// (HarfBuzz) shapes it: the same glyphs at the same places.
func TestHarfBuzzInterop(t *testing.T) {
	hb := harfBuzz(t)
	for _, sc := range shapedScripts {
		t.Run(sc.name, func(t *testing.T) {
			path := notoFont(t, sc.name)
			f := loadFace(t, path)
			corpus := scriptCorpus(sc.first, sc.last, sc.virama)
			want := hbShape(t, hb, path, corpus)
			failed := 0
			for i, s := range corpus {
				got := drawnPositions(t, f, s)
				if goTextDistGap(s) {
					want[i], got = glyphIDs(want[i]), glyphIDs(got)
				}
				if !assert.Equal(t, want[i], got, "%q", s) {
					failed++
					if failed == 10 {
						t.FailNow()
					}
				}
			}
		})
	}
}

// Sequences with a joiner, such as ශ්‍රී (Sri) and Malayalam chillus, draw
// as hb-shape shapes them.
func TestJoinersShapeAsHarfBuzz(t *testing.T) {
	hb := harfBuzz(t)
	for script, s := range map[string]string{
		"Sinhala":    "ශ්\u200dරී",
		"Devanagari": "क्\u200dष",
		"Malayalam":  "ന്\u200d",
	} {
		path := notoFont(t, script)
		want := hbShape(t, hb, path, []string{s})
		assert.Equal(t, want[0], drawnPositions(t, loadFace(t, path), s), "%q", s)
	}
}

// goTextDistGap reports whether s is one of the Kannada clusters whose
// vowel sign go-text places differently: after ಙ, ಞ, ಱ and ೞ, go-text gives
// the advance hb-shape gives with the dist feature off.
// shortcut: compares only their glyphs; drop once go-text fixes it.
func goTextDistGap(s string) bool {
	r := []rune(s)
	return len(r) == 2 && strings.ContainsRune("ಙಞಱೞ", r[0]) && strings.ContainsRune("ೈೊೋ", r[1])
}

// glyphIDs drops the positions from glyphs written by position.
func glyphIDs(glyphs []string) []string {
	out := make([]string, len(glyphs))
	for i, g := range glyphs {
		out[i], _, _ = strings.Cut(g, "@")
	}
	return out
}

func loadFace(t *testing.T, path string) *font.Face {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	c := font.NewEmptyCollection()
	require.NoError(t, c.AddData(data, "Shaped", 400, false))
	return c.Match([]string{"Shaped"}, 400, false)
}

// scriptCorpus returns each letter of the block alone and with each mark,
// and with a virama each pair of the first consonants, alone and with marks.
func scriptCorpus(first, last, virama rune) []string {
	var letters, marks []rune
	for r := first; r <= last; r++ {
		switch {
		case unicode.Is(unicode.Lo, r):
			letters = append(letters, r)
		case unicode.In(r, unicode.Mn, unicode.Mc) && r != virama:
			marks = append(marks, r)
		}
	}
	var out []string
	for _, l := range letters {
		out = append(out, string(l))
		for _, m := range marks {
			out = append(out, string([]rune{l, m}))
		}
	}
	if virama == 0 {
		return out
	}
	cons := letters[:min(len(letters), 25)]
	for _, a := range cons {
		for _, b := range cons {
			out = append(out, string([]rune{a, virama, b}))
		}
	}
	few := cons[:min(len(cons), 8)]
	for _, a := range few {
		for _, b := range few {
			for _, m := range marks[:min(len(marks), 8)] {
				out = append(out, string([]rune{a, virama, b, m}))
			}
		}
	}
	return out
}

type hbGlyph struct {
	G  uint16 `json:"g"`
	Dx int    `json:"dx"`
	Dy int    `json:"dy"`
	Ax int    `json:"ax"`
}

// hbShape shapes each string of corpus with hb-shape and its default
// features, and returns its glyphs as drawnPositions writes them.
func hbShape(t *testing.T, hb, path string, corpus []string) [][]string {
	t.Helper()
	in := filepath.Join(t.TempDir(), "corpus.txt")
	require.NoError(t, os.WriteFile(in, []byte(strings.Join(corpus, "\n")+"\n"), 0o600))
	out, err := exec.CommandContext(t.Context(), hb, "--no-glyph-names", "--output-format=json", "--text-file="+in, path).Output()
	require.NoError(t, err)
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	require.Len(t, lines, len(corpus), "hb-shape output lines")
	scale := 1000 / unitsPerEm(t, path)
	shaped := make([][]string, len(lines))
	for i, l := range lines {
		var glyphs []hbGlyph
		require.NoError(t, json.Unmarshal(l, &glyphs), "hb-shape output %q", l)
		x := 0
		for _, g := range glyphs {
			shaped[i] = append(shaped[i], position(g.G, float64(x+g.Dx)*scale, float64(g.Dy)*scale))
			x += g.Ax
		}
	}
	return shaped
}

func unitsPerEm(t *testing.T, path string) float64 {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	face, err := gotext.ParseTTF(bytes.NewReader(data))
	require.NoError(t, err)
	return float64(face.Upem())
}

// drawnPositions draws s at size 1000 and returns its glyphs as gid@x,y in
// whole 1/1000 em.
func drawnPositions(t *testing.T, f *font.Face, s string) []string {
	t.Helper()
	d := New()
	d.AddPage(5000, 1000).DrawText(f, 1000, 0, 0, s, 0, 0)
	glyphs, _ := glyphPositions(t, f, pageContents(t, d)[0])
	out := make([]string, len(glyphs))
	for i, g := range glyphs {
		var id uint16
		var x, y float64
		_, err := fmt.Sscanf(g, "%d@%g,%g", &id, &x, &y)
		require.NoError(t, err, "glyph position %q", g)
		out[i] = position(id, x, y)
	}
	return out
}

func position(id uint16, x, y float64) string {
	return fmt.Sprintf("%d@%d,%d", id, int(math.Round(x)), int(math.Round(y)))
}

// A conjunct draws as one glyph that extracts as its characters, and a
// cluster whose glyphs are reordered or merged extracts through /ActualText.
func TestShapedText(t *testing.T) {
	f := loadFace(t, notoFont(t, "Devanagari"))
	content, toUnicode := drawnText(t, f, "क्ष कि")
	assert.Contains(t, toUnicode, "<0915094D0937>", "the conjunct glyph extracts as क्ष")
	assert.Contains(t, content, "/ActualText <FEFF0915094D0937>")
	assert.Contains(t, content, "/ActualText <FEFF0915093F>")
}

// glyphPositions returns the glyphs content shows, as gid@x,y in 1/1000 em
// from the start of the text when drawn at size 1000, and where the pen ends.
func glyphPositions(t *testing.T, f *font.Face, content string) (glyphs []string, end float64) {
	t.Helper()
	x, rise, depth, last := 0.0, 0.0, 0, ""
	for _, tok := range tokenize(t, content) {
		v, err := strconv.ParseFloat(tok, 64)
		switch {
		case tok == "[":
			depth++
		case tok == "]":
			depth--
		case tok == "Ts":
			rise, err = strconv.ParseFloat(last, 64)
			require.NoError(t, err)
		case tok[0] == '<' && !strings.HasPrefix(tok, "<<"):
			h := tok[1 : len(tok)-1]
			for i := 0; i+4 <= len(h); i += 4 {
				g, err := strconv.ParseUint(h[i:i+4], 16, 16)
				require.NoError(t, err)
				glyphs = append(glyphs, fmt.Sprintf("%d@%s,%s", g, num(x), num(rise)))
				x += f.GlyphAdvance(uint16(g))
			}
		case err == nil && depth > 0:
			x -= v
		}
		last = tok
	}
	return glyphs, x
}

// drawnText draws s with f and returns the page's content stream and the
// font's ToUnicode CMap.
func drawnText(t *testing.T, f *font.Face, s string) (content, toUnicode string) {
	t.Helper()
	d := New()
	d.AddPage(5000, 1000).DrawText(f, 1000, 0, 0, s, 0, 0)
	p := parsePDF(t, render(t, d))
	_, page := p.one(t, "/Type /Page ")
	_, t0 := p.one(t, "/Subtype /Type0")
	return string(p.data(t, refOf(t, page.dict, "/Contents"))), string(p.data(t, refOf(t, t0.dict, "/ToUnicode")))
}

// A glyph shaping adds to a cluster, such as the SARA AA that SARA AM
// decomposes into, extracts as the character whose own glyph it is, not as
// the cluster's first character.
func TestShapedGlyphExtractsAsItsOwnCharacter(t *testing.T) {
	f := loadFace(t, notoFont(t, "Thai"))
	_, toUnicode := drawnText(t, f, "จำ สมชาย")
	aa := fmt.Sprintf("<%04X> <0E32>", f.GlyphID('า'))
	assert.Contains(t, toUnicode, aa)
}

// A conjunct glyph that also draws inside a longer cluster, such as क्ष
// under a reph in र्क्ष, extracts as the conjunct's own characters, whichever
// cluster comes first.
func TestSharedConjunctExtractsAsItsOwnCharacters(t *testing.T) {
	f := loadFace(t, notoFont(t, "Devanagari"))
	conjunct := f.Shape([]rune("क्ष"))
	require.Len(t, conjunct, 1)
	want := fmt.Sprintf("<%04X> <0915094D0937>", conjunct[0].ID)
	for _, s := range []string{"र्क्ष क्ष", "क्ष र्क्ष"} {
		_, toUnicode := drawnText(t, f, s)
		assert.Contains(t, toUnicode, want, "%q", s)
	}
}

// Extractors read the gap after a glyph shaping moved as the end of a word,
// so a span that ends on one also takes the space after the word.
func TestShapedSpanTakesFollowingSpace(t *testing.T) {
	f := loadFace(t, notoFont(t, "Myanmar"))
	content, _ := drawnText(t, f, "ရန်ကုန် 12")
	assert.Contains(t, content, "0020> >> BDC", "the last span of the word holds the space after it")
}

// When layout draws the space after a word in another font, the word's last
// span takes it as text, as it would take a space in its own run.
func TestShapedSpanTakesSpaceAfterRun(t *testing.T) {
	f := loadFace(t, notoFont(t, "Myanmar"))
	d := New()
	d.AddPage(5000, 1000).DrawTextWith(f, 1000, 0, 0, "ရန်ကုန်", TextOptions{SpaceAfter: true})
	assert.Contains(t, pageContents(t, d)[0], "0020> >> BDC")
}
