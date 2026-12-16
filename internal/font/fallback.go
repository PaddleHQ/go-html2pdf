package font

import (
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Glyph fallback through the system fonts: the script's preferred families,
// then fallbackFamilies, then every other family, in a fixed order.

// CJK families, most common first. Kana and Hangul prefer their own list,
// then the others (which share the Han repertoire). Han prefers the pan-CJK
// Japanese families, then Chinese.
var (
	chineseFamilies = []string{
		"pingfang sc", "hiragino sans gb", "heiti sc", "stheiti", "songti sc",
		"noto sans cjk sc", "noto sans sc", "source han sans sc", "source han sans cn",
		"noto serif cjk sc", "wenquanyi zen hei", "wenquanyi micro hei", "ar pl uming cn",
		"ar pl ukai cn", "microsoft yahei", "simsun", "simhei", "droid sans fallback",
		"pingfang tc", "noto sans cjk tc", "source han sans tc", "microsoft jhenghei", "mingliu",
	}
	// Japanese-style families that also cover simplified and traditional Han
	// (not the Japanese-only subsets "noto sans jp" and "source han sans jp").
	// Kana and Han prefer them, so kanji match the kana beside them and Chinese
	// words still draw in one font.
	panCJKJapaneseFamilies = []string{"noto sans cjk jp", "source han sans"}
	japaneseFamilies       = slices.Concat(panCJKJapaneseFamilies, []string{
		"hiragino sans", "hiragino kaku gothic pron", "hiragino kaku gothic pro",
		"noto sans jp", "source han sans jp", "noto serif cjk jp", "ipaexgothic", "ipagothic",
		"takaogothic", "vl gothic", "yu gothic", "meiryo", "ms gothic", "hiragino mincho pron",
	})
	koreanFamilies = []string{
		"apple sd gothic neo", "noto sans cjk kr", "noto sans kr", "source han sans kr",
		"source han sans k", "noto serif cjk kr", "nanumgothic", "un dotum", "malgun gothic",
		"gulim", "applegothic",
	}
)

// Thai and Lao families, sans-serif first. Without them, fallbackFamilies
// picks whichever installed font covers the script first, such as FreeSerif.
var (
	thaiFamilies = []string{
		"noto sans thai", "noto sans thai ui", "thonburi", "leelawadee ui", "leelawadee",
		"tahoma", "garuda", "loma", "noto serif thai",
	}
	laoFamilies = []string{
		"noto sans lao", "noto sans lao ui", "lao sangam mn", "lao ui", "dokchampa",
		"phetsarath ot", "noto serif lao",
	}
)

// notoScripts are the scripts whose Noto font to prefer, sans-serif first,
// over whichever installed font fallbackFamilies finds first. A script
// added here likely belongs in complexScripts (shape.go) too.
var notoScripts = []struct {
	script *unicode.RangeTable
	name   string
}{
	{unicode.Devanagari, "devanagari"},
	{unicode.Bengali, "bengali"},
	{unicode.Gurmukhi, "gurmukhi"},
	{unicode.Gujarati, "gujarati"},
	{unicode.Oriya, "oriya"},
	{unicode.Tamil, "tamil"},
	{unicode.Telugu, "telugu"},
	{unicode.Kannada, "kannada"},
	{unicode.Malayalam, "malayalam"},
	{unicode.Sinhala, "sinhala"},
	{unicode.Myanmar, "myanmar"},
	{unicode.Khmer, "khmer"},
	{unicode.Ethiopic, "ethiopic"},
}

// scriptFamilies returns the families preferred for r's script, if any.
func scriptFamilies(r rune) [][]string {
	switch {
	case unicode.In(r, unicode.Hangul):
		return [][]string{koreanFamilies, chineseFamilies, japaneseFamilies}
	case unicode.In(r, unicode.Hiragana, unicode.Katakana) || r == 0x30FC:
		return [][]string{japaneseFamilies, chineseFamilies, koreanFamilies}
	case isHanOrCJKSymbol(r):
		return [][]string{panCJKJapaneseFamilies, chineseFamilies, japaneseFamilies, koreanFamilies}
	case unicode.In(r, unicode.Thai):
		return [][]string{thaiFamilies}
	case unicode.In(r, unicode.Lao):
		return [][]string{laoFamilies}
	}
	for _, n := range notoScripts {
		if unicode.Is(n.script, r) {
			return [][]string{{"noto sans " + n.name, "noto serif " + n.name}}
		}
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

// styledFaces are the system faces for one weight and slant, in style order
// and without color bitmap faces.
type styledFaces struct {
	byFamily map[string][]*Face
	sweep    []*Face // the faces of every family, in sweep order
}

// styleKey is a requested weight and slant.
type styleKey struct {
	weight int
	italic bool
}

// lazyStyled is the styledFaces of one style, built on first use.
type lazyStyled struct {
	once sync.Once
	st   *styledFaces
}

// styled returns the faces for a style, sorted once per style. Fallback
// rounds weights (see fallbackWeight), so there are at most 20 styles.
func (s *systemFonts) styled(weight int, italic bool) *styledFaces {
	k := styleKey{weight, italic}
	s.mu.Lock()
	l := s.styleSets[k]
	if l == nil {
		if s.styleSets == nil {
			s.styleSets = map[styleKey]*lazyStyled{}
		}
		l = &lazyStyled{}
		s.styleSets[k] = l
	}
	s.mu.Unlock()
	l.once.Do(func() { l.st = s.sortStyled(weight, italic) })
	return l.st
}

// sortStyled returns the faces of every family in style order, without
// color bitmap faces.
func (s *systemFonts) sortStyled(weight int, italic bool) *styledFaces {
	st := &styledFaces{byFamily: make(map[string][]*Face, len(s.sweep))}
	for _, fam := range s.sweep {
		var faces []*Face
		for _, f := range byStyle(s.byFamily[fam], weight, italic) {
			if !f.colorBitmaps {
				faces = append(faces, f)
			}
		}
		st.byFamily[fam] = faces
		st.sweep = append(st.sweep, faces...)
	}
	return st
}

// fallback finds a system face with a glyph for r, caching the result (nil
// included).
func (s *systemFonts) fallback(r rune, weight int, italic bool) *Face {
	return s.cachedFallback(fallbackKey{r: r, weight: weight, italic: italic})
}

// emojiFallback finds a system face that draws r as an emoji: a color font,
// those of colorEmojiFamilies first, then a monochrome emoji font.
func (s *systemFonts) emojiFallback(r rune, weight int, italic bool) *Face {
	return s.cachedFallback(fallbackKey{r: r, weight: weight, italic: italic, emoji: true})
}

func (s *systemFonts) cachedFallback(key fallbackKey) *Face {
	s.mu.RLock()
	f, ok := s.fallbacks[key]
	s.mu.RUnlock()
	if ok {
		return f
	}
	if key.emoji {
		f = s.findEmojiFallback(key.r, key.weight, key.italic)
	} else {
		f = s.findFallback(key.r, key.weight, key.italic)
	}
	s.mu.Lock()
	if len(s.fallbacks) >= maxFallbacks {
		// The cache lives as long as the process: start over rather than grow.
		s.fallbacks = map[fallbackKey]*Face{}
	}
	s.fallbacks[key] = f
	s.mu.Unlock()
	return f
}

func (s *systemFonts) findFallback(r rune, weight int, italic bool) *Face {
	st := s.styled(weight, italic)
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

// Emoji fonts by preference: color ones (COLR; sbix and CBDT fonts are never
// used, see sortStyled), then monochrome ones.
var (
	colorEmojiFamilies = []string{"noto color emoji", "segoe ui emoji", "twemoji mozilla", "twemoji"}
	monoEmojiFamilies  = []string{"noto emoji", "symbola", "segoe ui symbol", "noto sans symbols2"}
)

func (s *systemFonts) findEmojiFallback(r rune, weight int, italic bool) *Face {
	st := s.styled(weight, italic)
	if f := firstWithGlyph(st, colorEmojiFamilies, r); f != nil && f.colorLayers {
		return f
	}
	for _, f := range st.sweep {
		if f.colorLayers && f.Has(r) {
			return f
		}
	}
	return firstWithGlyph(st, monoEmojiFamilies, r)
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
