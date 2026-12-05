package layout

import "github.com/PaddleHQ/go-html2pdf/internal/css"

// maxCachedStyles bounds the style cache of one layout.
const maxCachedStyles = 1 << 13

// styleKey is everything computeStyle's result depends on, apart from
// settings that are fixed for the whole layout (c.cfg):
//
//   - the cascaded declarations, by identity: css.Cascade hands out one
//     shared, read-only *css.Computed per distinct cascade result, so
//     elements with the same rules, hints and style attribute pass the same
//     pointer;
//   - the root font size, for rem units;
//   - the parent's inherited values (inheritedKey);
//   - the parent's custom properties, by the identity of their interned
//     environment (see varEnv): the same declarations can resolve
//     var() differently under different ancestors.
//
// When computeStyle starts reading another field of the parent style — a new
// inherited property, say — that field must be added to inheritedKey;
// TestStyleCacheKeyCoversParent fails until it is. A style that inherits a
// property that is not inherited reads a field outside the key and is not
// cached.
type styleKey struct {
	decl *css.Computed
	rem  float64
	vars *varEnv
	inh  inheritedKey
}

// cachedStyle is a style cache entry: the computed style and the
// element's own custom properties.
type cachedStyle struct {
	st   *Style
	vars *varEnv
}

// inheritedKey holds the parent style fields read by computeStyle.
type inheritedKey struct {
	rtl                          bool
	visibility                   Visibility
	color                        Color
	family                       *string // identity of the Family slice
	nfamily                      int
	fontSize                     float64
	italic                       bool
	weight                       int16
	lh                           LineHeight
	textAlign                    TextAlign
	whiteSpace                   WhiteSpace
	textTransform                TextTransform
	vAlign                       VAlign
	webkitAlign                  bool
	vAlignLen                    float64
	deco                         uint8
	letterSp, wordSp, textIndent float64
	breakWord, breakAll          bool
	textRendering                TextRendering
	fontKerning                  FontKerning
	listType                     ListStyle
	collapse                     bool
	spacing                      [2]float64
	alpha                        float64
	legacyContainer              bool
	orphans, widows              int
	borderC                      [4]Color
	borderCSet                   [4]bool
}

func inheritedOf(p *Style) inheritedKey {
	return inheritedKey{
		rtl: p.RTL, visibility: p.Visibility, color: p.Color,
		family: sliceData(p.Family), nfamily: len(p.Family),
		fontSize: p.FontSize, italic: p.Italic, weight: p.Weight, lh: p.LH,
		textAlign: p.TextAlign, webkitAlign: p.WebkitAlign, whiteSpace: p.WhiteSpace, textTransform: p.TextTransform,
		vAlign: p.VAlign, vAlignLen: p.VAlignLen, deco: p.Deco,
		letterSp: p.LetterSp, wordSp: p.WordSp, textIndent: p.TextIndent,
		breakWord: p.BreakWord, breakAll: p.BreakAll, listType: p.ListType, collapse: p.Collapse,
		textRendering: p.TextRendering, fontKerning: p.FontKerning,
		spacing: p.Spacing, alpha: p.Alpha, legacyContainer: p.legacyContainer(),
		orphans: p.Orphans, widows: p.Widows,
		borderC: p.BorderC, borderCSet: p.borderCSet,
	}
}

// sliceData returns the address of the first element of f's backing
// array, or nil if it has none: with the length it identifies the slice.
func sliceData(f []string) *string {
	if cap(f) == 0 {
		return nil
	}
	return &f[:1][0]
}

// style returns computeStyle(decl, p), memoized per layout. Callers own and
// may modify the returned Style: the cache keeps a private copy and hands
// out a fresh copy on every hit. decl must not be modified after the call
// (results from css.Cascade never are).
func (c *ctx) style(decl *css.Computed, p *Style) *Style {
	s, _ := c.styleEnv(decl, p, nil)
	return s
}

// styleEnv is style for an element whose parent has the custom properties
// pv; it also returns the element's own (see computeStyleEnv).
func (c *ctx) styleEnv(decl *css.Computed, p *Style, pv *varEnv) (*Style, *varEnv) {
	if p == nil {
		return c.computeStyleEnv(decl, nil, pv)
	}
	s, vars := c.sharedStyleEnv(decl, p, pv)
	cp := *s
	return &cp, vars
}

// sharedStyleEnv is styleEnv for callers that only read the result: it
// may return the cached Style itself, which must not be modified.
func (c *ctx) sharedStyleEnv(decl *css.Computed, p *Style, pv *varEnv) (*Style, *varEnv) {
	if p == nil {
		return c.computeStyleEnv(decl, nil, pv)
	}
	// The key keeps decl alive, so its address is not reused by another
	// result while the entry exists.
	k := styleKey{decl: decl, rem: c.remSize, vars: pv, inh: inheritedOf(p)}
	if e, ok := c.styles[k]; ok {
		return e.st, e.vars
	}
	s, vars, keyed := c.computeStyleKeyed(decl, p, pv)
	if !keyed {
		return s, vars
	}
	if c.styles == nil {
		c.styles = map[styleKey]cachedStyle{}
	}
	if len(c.styles) < maxCachedStyles {
		c.styles[k] = cachedStyle{s, vars}
	}
	return s, vars
}
