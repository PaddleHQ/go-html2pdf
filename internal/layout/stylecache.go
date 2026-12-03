package layout

import (
	"reflect"
	"unsafe"
)

// maxCachedStyles bounds the style cache of one layout.
const maxCachedStyles = 1 << 13

// styleKey is everything computeStyle's result depends on, apart from
// settings that are fixed for the whole layout (c.cfg):
//
//   - the cascaded declarations, by identity: css.Cascade hands out one
//     shared, read-only map per distinct cascade result, so elements with
//     the same rules, hints and style attribute pass the same map;
//   - the root font size, for rem units;
//   - the parent's inherited values (inheritedKey);
//   - the parent's custom properties, by the identity of their interned
//     environment (see varEnv): the same declarations map can resolve
//     var() differently under different ancestors.
//
// When computeStyle starts reading another field of the parent style — a new
// inherited property, say — that field must be added to inheritedKey;
// TestStyleCacheKeyCoversParent fails until it is.
type styleKey struct {
	decl unsafe.Pointer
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
	rtl                                          bool
	visibility                                   string
	color                                        Color
	family                                       *string // identity of the Family slice
	nfamily                                      int
	fontSize                                     float64
	bold, italic                                 bool
	weight                                       int16
	lh                                           LineHeight
	textAlign, whiteSpace, textTransform, vAlign string
	webkitAlign                                  bool
	vAlignLen                                    float64
	deco                                         uint8
	letterSp, wordSp, textIndent                 float64
	breakWord                                    bool
	textRendering, fontKerning                   uint8
	listType                                     string
	collapse                                     bool
	spacing                                      [2]float64
	alpha                                        float64
}

func inheritedOf(p *Style) inheritedKey {
	return inheritedKey{
		rtl: p.RTL, visibility: p.Visibility, color: p.Color,
		family: sliceData(p.Family), nfamily: len(p.Family),
		fontSize: p.FontSize, bold: p.Bold, italic: p.Italic, weight: p.Weight, lh: p.LH,
		textAlign: p.TextAlign, webkitAlign: p.WebkitAlign, whiteSpace: p.WhiteSpace, textTransform: p.TextTransform,
		vAlign: p.VAlign, vAlignLen: p.VAlignLen, deco: p.Deco,
		letterSp: p.LetterSp, wordSp: p.WordSp, textIndent: p.TextIndent,
		breakWord: p.BreakWord, listType: p.ListType, collapse: p.Collapse,
		textRendering: p.TextRendering, fontKerning: p.FontKerning,
		spacing: p.Spacing, alpha: p.Alpha,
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

// style returns computeStyle(decl, p), memoised per layout. Callers own and
// may modify the returned Style: the cache keeps a private copy and hands
// out a fresh copy on every hit. decl must not be modified after the call
// (maps from css.Cascade never are).
func (c *ctx) style(decl map[string]string, p *Style) *Style {
	s, _ := c.styleEnv(decl, p, nil)
	return s
}

// styleEnv is style for an element whose parent has the custom properties
// pv; it also returns the element's own (see computeStyleEnv).
func (c *ctx) styleEnv(decl map[string]string, p *Style, pv *varEnv) (*Style, *varEnv) {
	if p == nil {
		return c.computeStyleEnv(decl, nil, pv)
	}
	s, vars := c.sharedStyleEnv(decl, p, pv)
	cp := *s
	return &cp, vars
}

// sharedStyleEnv is styleEnv for callers that only read the result: it
// may return the cached Style itself, which must not be modified.
func (c *ctx) sharedStyleEnv(decl map[string]string, p *Style, pv *varEnv) (*Style, *varEnv) {
	if p == nil {
		return c.computeStyleEnv(decl, nil, pv)
	}
	// The key holds the map pointer, keeping the map alive: its address
	// cannot be reused by a different map while the entry exists.
	k := styleKey{decl: reflect.ValueOf(decl).UnsafePointer(), rem: c.remSize, vars: pv, inh: inheritedOf(p)}
	if e, ok := c.styles[k]; ok {
		return e.st, e.vars
	}
	s, vars := c.computeStyleEnv(decl, p, pv)
	if c.styles == nil {
		c.styles = map[styleKey]cachedStyle{}
	}
	if len(c.styles) < maxCachedStyles {
		c.styles[k] = cachedStyle{s, vars}
	}
	return s, vars
}
