package font

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
		'中': chineseFamilies[0], '。': chineseFamilies[0], 'Ａ': chineseFamilies[0],
		'の': japaneseFamilies[0], 'ー': japaneseFamilies[0], '한': koreanFamilies[0], 'a': "", 'Ж': "",
	} {
		assert.Equal(t, want, first(r), "first family for %U", r)
	}
	for _, l := range [][]string{chineseFamilies, japaneseFamilies, koreanFamilies, fallbackFamilies} {
		for _, f := range l {
			assert.Equal(t, strings.ToLower(f), f, "family %q is not lower case", f)
		}
	}
}
