package font

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScript(t *testing.T) {
	for r, want := range map[rune]string{
		'中': "Han", 'あ': "Hiragana", 'ア': "Katakana", '한': "Hangul",
		'Ж': "Cyrillic", 'a': "Latin", '1': "Common", 0x0301: "Inherited", 0x0378: "Unknown",
	} {
		assert.Equal(t, want, Script(r), "Script(%U)", r)
	}
}

func TestScriptFamilies(t *testing.T) {
	first := func(r rune) string {
		if l := scriptFamilies(r); len(l) > 0 {
			return l[0][0]
		}
		return ""
	}
	for r, want := range map[rune]string{
		'中': panCJKJapaneseFamilies[0], '。': panCJKJapaneseFamilies[0], 'Ａ': panCJKJapaneseFamilies[0],
		'の': panCJKJapaneseFamilies[0], 'ー': panCJKJapaneseFamilies[0], '한': koreanFamilies[0], 'a': "", 'Ж': "",
		'ก': "noto sans thai", '\u0E48': "noto sans thai", 'ກ': "noto sans lao",
		'क': "noto sans devanagari", 'ক': "noto sans bengali", 'ਕ': "noto sans gurmukhi",
		'ક': "noto sans gujarati", 'କ': "noto sans oriya", 'க': "noto sans tamil",
		'క': "noto sans telugu", 'ಕ': "noto sans kannada", 'ക': "noto sans malayalam",
		'ක': "noto sans sinhala", 'က': "noto sans myanmar", 'ក': "noto sans khmer",
		'ሀ': "noto sans ethiopic",
	} {
		assert.Equal(t, want, first(r), "first family for %U", r)
	}
	// A Japanese-only font lacks simplified characters such as 东, so Han
	// prefers pan-CJK Japanese fonts and then Chinese, keeping a word in one font.
	assert.Equal(t, [][]string{panCJKJapaneseFamilies, chineseFamilies, japaneseFamilies, koreanFamilies}, scriptFamilies('东'))
	for _, l := range [][]string{chineseFamilies, japaneseFamilies, koreanFamilies, thaiFamilies, laoFamilies, fallbackFamilies} {
		for _, f := range l {
			assert.Equal(t, strings.ToLower(f), f, "family %q is not lower case", f)
		}
	}
}

// The pan-CJK Japanese families must cover simplified and traditional Han,
// or Chinese words would mix them with a Chinese font. It checks only the
// fonts installed, so it needs Noto Sans CJK or Source Han Sans to test anything.
func TestPanCJKJapaneseCoverage(t *testing.T) {
	for _, fam := range panCJKJapaneseFamilies {
		for _, f := range installedFonts().byFamily[fam] {
			for _, r := range "东们这體們" {
				assert.True(t, f.Has(r), "%s lacks %c", f.PostScriptName(), r)
			}
		}
	}
}

// With system CJK fonts installed, CJK text falls back to a CJK font of the
// matching language and weight, the same one every time, and missing
// characters are cached as such.
func TestCJKSystemFallback(t *testing.T) {
	c := NewCollection()
	cases := []struct {
		r     rune
		lists []string
	}{
		{'中', slices.Concat(panCJKJapaneseFamilies, chineseFamilies)},
		{'东', slices.Concat(panCJKJapaneseFamilies, chineseFamilies)},
		{'あ', japaneseFamilies},
		{'한', koreanFamilies},
	}
	for _, tc := range cases {
		f := c.Fallback(tc.r, 400, false)
		if f == nil {
			t.Logf("no system font covers %U", tc.r)
			continue
		}
		// A font preferred for the script wins whenever one is installed.
		for _, fam := range tc.lists {
			if fs := installedFonts().byFamily[fam]; len(fs) > 0 && fs[0].Has(tc.r) {
				assert.True(t, strings.ToLower(f.Family()) == fam || slices.Contains(tc.lists[:slices.Index(tc.lists, fam)], strings.ToLower(f.Family())),
					"%U => %s, but preferred family %q has it", tc.r, f.Family(), fam)
				break
			}
		}
		b := c.Fallback(tc.r, 700, false)
		require.NotNil(t, b, "bold fallback for %U", tc.r)
		require.True(t, b.Has(tc.r), "bold fallback for %U = %v", tc.r, b)
		assert.Same(t, f, NewCollection().Fallback(tc.r, 400, false), "fallback for %U differs between collections", tc.r)
		t.Logf("%U => %s (outlines %v), bold %s", tc.r, f.PostScriptName(), f.Outlines(), b.PostScriptName())
	}
	// The negative result is cached for the process.
	if c.Fallback(0x10FFFD, 400, false) == nil {
		installedFonts().mu.RLock()
		f, ok := installedFonts().fallbacks[fallbackKey{r: 0x10FFFD, weight: 400}]
		installedFonts().mu.RUnlock()
		assert.True(t, ok, "missing rune not cached")
		assert.Nil(t, f, "missing rune not cached")
	}
	// Color bitmap fonts (whose glyphs a PDF cannot show) are skipped.
	for _, f := range installedFonts().faces {
		if f.colorBitmaps {
			assert.NotSame(t, f, c.Fallback(0x1F600, 400, false), "fallback chose the color bitmap font %s", f.PostScriptName())
		}
	}
}
