package layout

import (
	"path/filepath"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const notoColor = "Noto Color Emoji"

func colorFonts(t *testing.T) *font.Collection {
	t.Helper()
	fonts := font.NewEmptyCollection()
	require.NoError(t, fonts.AddFile(filepath.Join("..", "font", "testdata", "noto-colrv1-subset.ttf")))
	return fonts
}

type familyRun struct{ text, family string }

func familyRuns(c *ctx, sel *font.Selection, s string) []familyRun {
	runs := c.runs(sel, s)
	out := make([]familyRun, 0, len(runs))
	for _, r := range runs {
		out = append(out, familyRun{r.text, r.face.Family()})
	}
	return out
}

// An emoji sequence stays in one run in a color face, even when the text
// font of the list has some of its characters, and with a text selector or
// a modifier that no text font has.
func TestRunsKeepEmojiSequencesTogether(t *testing.T) {
	fonts := colorFonts(t)
	c := &ctx{cfg: Config{Fonts: fonts}, faces: map[faceKey]*font.Selection{}}
	for _, fam := range []string{"sans-serif", "Helvetica", "Helvetica, sans-serif"} {
		sel := fonts.Select([]string{fam}, 400, false)
		for name, seq := range map[string]string{
			"keycap":   "1️⃣",
			"modifier": "👍🏽",
			"flag":     "🇬🇧",
			"zwj":      "🧑‍🎄",
			"family":   "👨‍👩‍👧",
		} {
			t.Run(fam+" "+name, func(t *testing.T) {
				want := []familyRun{{"a", "Helvetica"}, {seq, notoColor}, {"b", "Helvetica"}}
				assert.Equal(t, want, familyRuns(c, sel, "a"+seq+"b"))
				assert.Equal(t, []familyRun{{seq, notoColor}}, familyRuns(c, sel, seq))
			})
		}
	}
}

func TestRunsEmojiPresentation(t *testing.T) {
	fonts := colorFonts(t)
	c := &ctx{cfg: Config{Fonts: fonts}, faces: map[faceKey]*font.Selection{}}
	sel := fonts.Select([]string{"sans-serif"}, 400, false)

	assert.Equal(t, []familyRun{{"😀", notoColor}}, familyRuns(c, sel, "😀"), "a lone emoji")
	assert.Equal(t, []familyRun{{"1", "Helvetica"}}, familyRuns(c, sel, "1"), "a digit alone is text")
	assert.Equal(t, []familyRun{{"a ", "Helvetica"}, {"❤", notoColor}, {" b", "Helvetica"}}, familyRuns(c, sel, "a ❤ b"),
		"text presentation falls back as any character does")
	assert.Equal(t, []familyRun{{"❤️", notoColor}}, familyRuns(c, sel, "❤️"), "the selector joins the heart")
	assert.Equal(t, []familyRun{{"a", "Helvetica"}, {"❤️", notoColor}}, familyRuns(c, sel, "a❤️"))
	assert.Equal(t, []familyRun{{"😀\ufe0e", notoColor}}, familyRuns(c, sel, "😀\ufe0e"),
		"the text selector stays with its character for shaping to hide")
}

func TestRunsNamedColorFamily(t *testing.T) {
	fonts := colorFonts(t)
	c := &ctx{cfg: Config{Fonts: fonts}, faces: map[faceKey]*font.Selection{}}
	sel := fonts.Select([]string{notoColor}, 400, false)
	assert.Equal(t, []familyRun{{"a1️⃣b🇬🇧", notoColor}}, familyRuns(c, sel, "a1️⃣b🇬🇧"))
}

func TestMeasureRunsWithEmojiSequence(t *testing.T) {
	fonts := colorFonts(t)
	c := &ctx{cfg: Config{Fonts: fonts}, faces: map[faceKey]*font.Selection{}}
	sel := fonts.Select([]string{"sans-serif"}, 400, false)
	st := &Style{FontSize: 20, Family: []string{"sans-serif"}, Weight: 400}

	plain := c.measureRuns(st, sel, "ab", false)
	assert.Greater(t, c.measureRuns(st, sel, "a👍b", false), plain)
	assert.Greater(t, c.measureRuns(st, sel, "a👍🏽b", false), plain)
}

func TestLayoutEmojiItems(t *testing.T) {
	fonts := colorFonts(t)
	for name, tc := range map[string]struct {
		html string
		want []familyRun
	}{
		"lone":     {`<p style="font:20px sans-serif">😀</p>`, []familyRun{{"😀", notoColor}}},
		"keycap":   {`<p style="font:20px Helvetica">1️⃣</p>`, []familyRun{{"1️⃣", notoColor}}},
		"modifier": {`<p style="font:20px Helvetica">👍🏽</p>`, []familyRun{{"👍🏽", notoColor}}},
		"flag":     {`<p style="font:20px Helvetica">🇬🇧</p>`, []familyRun{{"🇬🇧", notoColor}}},
		"zwj":      {`<p style="font:20px Helvetica">🧑‍🎄</p>`, []familyRun{{"🧑‍🎄", notoColor}}},
	} {
		t.Run(name, func(t *testing.T) {
			var got []familyRun
			for _, it := range texts(runHTML(t, fonts, tc.html)) {
				got = append(got, familyRun{it.Text, it.Face.Family()})
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLayoutEmojiBesideText(t *testing.T) {
	r := runHTML(t, colorFonts(t), `<p style="font:20px Helvetica">Hi 👍🏽!</p>`)
	got := map[string]string{}
	for _, it := range texts(r) {
		got[it.Text] = it.Face.Family()
	}
	assert.Equal(t, notoColor, got["👍🏽"], "the sequence is its own run: %v", got)
	for text, family := range got {
		if text != "👍🏽" {
			assert.Equal(t, "Helvetica", family, "%q", text)
		}
	}
}
