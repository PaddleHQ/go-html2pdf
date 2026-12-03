package font

import (
	"sort"
	"strings"
	"unicode"
)

// Glyph fallback through the system fonts: the script's preferred families,
// then fallbackFamilies, then every other family, in a fixed order.

// CJK families, most common first. Each script prefers its own list, then
// the others (which share the Han repertoire).
var (
	chineseFamilies = []string{
		"pingfang sc", "hiragino sans gb", "heiti sc", "stheiti", "songti sc",
		"noto sans cjk sc", "noto sans sc", "source han sans sc", "source han sans cn",
		"noto serif cjk sc", "wenquanyi zen hei", "wenquanyi micro hei", "ar pl uming cn",
		"ar pl ukai cn", "microsoft yahei", "simsun", "simhei", "droid sans fallback",
		"pingfang tc", "noto sans cjk tc", "source han sans tc", "microsoft jhenghei", "mingliu",
	}
	japaneseFamilies = []string{
		"hiragino sans", "hiragino kaku gothic pron", "hiragino kaku gothic pro",
		"noto sans cjk jp", "noto sans jp", "source han sans jp", "source han sans",
		"noto serif cjk jp", "ipaexgothic", "ipagothic", "takaogothic", "vl gothic",
		"yu gothic", "meiryo", "ms gothic", "hiragino mincho pron",
	}
	koreanFamilies = []string{
		"apple sd gothic neo", "noto sans cjk kr", "noto sans kr", "source han sans kr",
		"source han sans k", "noto serif cjk kr", "nanumgothic", "un dotum", "malgun gothic",
		"gulim", "applegothic",
	}
)

// scriptFamilies returns the families preferred for r's script, if any.
func scriptFamilies(r rune) [][]string {
	switch {
	case unicode.In(r, unicode.Hangul):
		return [][]string{koreanFamilies, chineseFamilies, japaneseFamilies}
	case unicode.In(r, unicode.Hiragana, unicode.Katakana) || r == 0x30FC:
		return [][]string{japaneseFamilies, chineseFamilies, koreanFamilies}
	case isHanOrCJKSymbol(r):
		return [][]string{chineseFamilies, japaneseFamilies, koreanFamilies}
	}
	return nil
}

// isHanOrCJKSymbol reports whether r is a Han or Bopomofo character or a
// CJK symbol or form shared by the CJK scripts.
func isHanOrCJKSymbol(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Bopomofo) ||
		r >= 0x3000 && r <= 0x303F || // CJK symbols and punctuation
		r >= 0xFF00 && r <= 0xFFEF || // half- and full-width forms
		r >= 0x3200 && r <= 0x33FF // enclosed CJK, CJK compatibility
}

// styleIndex numbers the four bold and italic combinations.
func styleIndex(bold, italic bool) int {
	i := 0
	if bold {
		i |= 1
	}
	if italic {
		i |= 2
	}
	return i
}

// styledFaces are the system faces for one bold and italic combination, in
// style order and without color bitmap faces.
type styledFaces struct {
	byFamily map[string][]*Face
	sweep    []*Face // the faces of every family, in sweep order
}

// styled returns the faces for a style, sorted once.
func (s *systemFonts) styled(bold, italic bool) *styledFaces {
	i := styleIndex(bold, italic)
	s.styledOnce[i].Do(func() {
		st := &styledFaces{byFamily: make(map[string][]*Face, len(s.sweep))}
		for _, fam := range s.sweep {
			var faces []*Face
			for _, f := range byStyle(s.byFamily[fam], weightFor(bold), italic) {
				if !f.colorBitmaps {
					faces = append(faces, f)
				}
			}
			st.byFamily[fam] = faces
			st.sweep = append(st.sweep, faces...)
		}
		s.styledSet[i] = st
	})
	return s.styledSet[i]
}

// fallback finds a system face with a glyph for r, caching the result (nil
// included).
func (s *systemFonts) fallback(r rune, bold, italic bool) *Face {
	key := fallbackKey{r, bold, italic}
	s.mu.RLock()
	f, ok := s.fallbacks[key]
	s.mu.RUnlock()
	if ok {
		return f
	}
	f = s.findFallback(r, bold, italic)
	s.mu.Lock()
	s.fallbacks[key] = f
	s.mu.Unlock()
	return f
}

func (s *systemFonts) findFallback(r rune, bold, italic bool) *Face {
	st := s.styled(bold, italic)
	for _, list := range scriptFamilies(r) {
		if f := firstWithGlyph(st, list, r); f != nil {
			return f
		}
	}
	if f := firstWithGlyph(st, fallbackFamilies, r); f != nil {
		return f
	}
	// Sweep everything else; hidden (dot-prefixed) system families last.
	for _, f := range st.sweep {
		if f.Has(r) {
			return f
		}
	}
	return nil
}

// firstWithGlyph returns the first face of the families that has a glyph for
// r.
func firstWithGlyph(st *styledFaces, families []string, r rune) *Face {
	for _, fam := range families {
		for _, f := range st.byFamily[fam] {
			if f.Has(r) {
				return f
			}
		}
	}
	return nil
}

// sweepFamilies returns the families in the order of the final fallback
// sweep: alphabetical, hidden (dot-prefixed) families last.
func sweepFamilies(families []string) []string {
	order := append([]string(nil), families...)
	sort.Slice(order, func(i, j int) bool {
		hi, hj := strings.HasPrefix(order[i], "."), strings.HasPrefix(order[j], ".")
		if hi != hj {
			return hj
		}
		return order[i] < order[j]
	})
	return order
}

// Script returns the name of r's Unicode script, such as "Han", "Cyrillic"
// or "Common", or "Unknown" for an unassigned code point.
func Script(r rune) string {
	for name, tab := range unicode.Scripts {
		if unicode.Is(tab, r) {
			return name
		}
	}
	return "Unknown"
}
