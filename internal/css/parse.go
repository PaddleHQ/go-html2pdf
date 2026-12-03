// Package css implements a CSS parser, selector matching and the cascade
// for a CSS 2.1-era feature set.
package css

import (
	"strconv"
	"strings"
	"unicode"
)

// FontFace describes one @font-face rule.
type FontFace struct {
	Family  string   // as declared, unquoted, original case
	Sources []string // absolute URLs of TrueType/OpenType (or untyped) sources, in order
	Bold    bool     // MinWeight is 600 or more
	Italic  bool
	// MinWeight and MaxWeight are the font-weight descriptor: one weight
	// (both equal, 400 by default) or a range such as "100 900".
	MinWeight, MaxWeight int
	// Ranges is the unicode-range descriptor, as inclusive code point
	// ranges in declaration order; nil (no or an invalid descriptor) means
	// every character.
	Ranges [][2]rune
}

// Options controls how a stylesheet is parsed.
type Options struct {
	Media         string  // "screen" or "print"
	ViewportWidth float64 // CSS px, for min-width/max-width media queries
	BaseURL       string  // base for url(...), @import and @font-face src; "" leaves them as-is

	// The rest of the media query environment: CSS px for the viewport
	// height and the device (screen) size, and the device pixel ratio
	// (0 means 1).
	ViewportHeight, DeviceWidth, DeviceHeight float64
	DevicePixelRatio                          float64
}

// Sheet is a parsed stylesheet.
type Sheet struct {
	FontFaces []FontFace
	Imports   []string // resolved @import URLs whose media matches, in order
	Pages     []PageRule

	rules []rule
}

// PageRule is an @page rule whose media matches.
type PageRule struct {
	// Selector is the page pseudo-class, lower case: "" for every page,
	// or ":first", ":left", ":right" or ":blank". Rules for named pages
	// are dropped.
	Selector string
	// Decls are the rule's declarations with shorthands expanded
	// (margin becomes margin-top, margin-right, …). Margin at-rules
	// such as @top-center are dropped.
	Decls []Declaration
}

type rule struct {
	sels  []*selector
	decls []Declaration
}

// maxNesting bounds nested @media recursion.
const maxNesting = 32

// Parse parses a stylesheet. It never fails: anything it cannot parse is
// skipped following CSS error-recovery rules.
func Parse(src string, o Options) *Sheet {
	src = strings.TrimPrefix(src, "\xEF\xBB\xBF")
	p := &parser{s: stripComments(src), o: o, sheet: &Sheet{}}
	p.rules(0)
	return p.sheet
}

type parser struct {
	s     string
	i     int
	o     Options
	sheet *Sheet
}

func (p *parser) skipSpace() {
	for p.i < len(p.s) {
		switch {
		case isSpace(p.s[p.i]):
			p.i++
		case strings.HasPrefix(p.s[p.i:], "<!--"):
			p.i += 4
		case strings.HasPrefix(p.s[p.i:], "-->"):
			p.i += 3
		default:
			return
		}
	}
}

// rules parses a rule list; depth > 0 means inside an at-rule block, which
// ends at its closing brace.
func (p *parser) rules(depth int) {
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			return
		}
		switch p.s[p.i] {
		case '}':
			p.i++
			if depth > 0 {
				return
			}
		case '@':
			p.atRule(depth)
		default:
			prelude, term := p.prelude(false, depth > 0)
			if term == '{' {
				p.addRule(prelude, p.block())
			}
		}
	}
}

// prelude reads up to the '{' opening a block (consumed), the ';' ending a
// statement (consumed, only if stopSemi), or the '}' closing the enclosing
// block (not consumed, only if nested). term is 0 at end of input.
func (p *parser) prelude(stopSemi, nested bool) (text string, term byte) {
	s, start, depth := p.s, p.i, 0
	for p.i < len(s) {
		if j, skipped := skipQuoted(s, p.i); skipped {
			p.i = j
			continue
		}
		switch c := s[p.i]; c {
		case '(', '[':
			depth++
		case ')', ']':
			depth = max(depth-1, 0)
		case '{':
			p.i++
			return s[start : p.i-1], '{'
		case ';', '}':
			if depth == 0 && endsPrelude(c, stopSemi, nested) {
				if c == ';' {
					p.i++ // a ';' is consumed, a '}' is not
					return s[start : p.i-1], ';'
				}
				return s[start:p.i], '}'
			}
		}
		p.i++
	}
	p.i = len(s)
	return s[start:], 0
}

// endsPrelude reports whether a top-level ';' or '}' ends a prelude: a ';'
// only if stopSemi, a '}' only if nested.
func endsPrelude(c byte, stopSemi, nested bool) bool {
	if c == ';' {
		return stopSemi
	}
	return nested
}

// block returns the contents of the block whose '{' was just consumed and
// consumes the matching '}'.
func (p *parser) block() string {
	s, start, depth := p.s, p.i, 0
	for p.i < len(s) {
		switch s[p.i] {
		case '"', '\'':
			p.i = skipString(s, p.i)
			continue
		case '\\':
			p.i += 2
			continue
		case '{':
			depth++
		case '}':
			if depth == 0 {
				p.i++
				return s[start : p.i-1]
			}
			depth--
		}
		p.i++
	}
	p.i = len(s)
	return s[start:]
}

func (p *parser) atRule(depth int) {
	p.i++ // '@'
	start := p.i
	for p.i < len(p.s) && isNameChar(p.s[p.i]) {
		p.i++
	}
	name := lower(p.s[start:p.i])
	prelude, term := p.prelude(true, depth > 0)
	if term != '{' {
		// A statement at-rule; of those only @import is supported.
		if name == "import" {
			p.importRule(prelude)
		}
		return
	}
	switch name {
	case "media":
		p.mediaBlock(prelude, depth)
	case "font-face":
		p.fontFace(p.block())
	case "page":
		p.pageRule(prelude, p.block())
	default:
		// @import with a block, @charset, @keyframes, @supports and
		// unknown at-rules.
		p.block()
	}
}

// mediaBlock parses the block of an @media rule if its query matches and
// the nesting limit allows, and skips it otherwise.
func (p *parser) mediaBlock(prelude string, depth int) {
	if depth < maxNesting && matchMedia(prelude, p.o) {
		p.rules(depth + 1)
	} else {
		p.block()
	}
}

func (p *parser) addRule(prelude, block string) {
	sels, ok := parseSelectorList(prelude)
	if !ok {
		return
	}
	decls := parseDecls(block, p.o.BaseURL)
	if len(decls) == 0 {
		return
	}
	p.sheet.rules = append(p.sheet.rules, rule{sels, decls})
}

func (p *parser) pageRule(prelude, block string) {
	sel := lower(strings.TrimSpace(prelude))
	switch sel {
	case "", ":first", ":left", ":right", ":blank":
	default:
		return
	}
	// Drop the margin at-rules (@top-left { … } and the like).
	var b strings.Builder
	for i := 0; i < len(block); {
		switch c := block[i]; c {
		case '"', '\'':
			j := skipString(block, i)
			b.WriteString(block[i:j])
			i = j
		case '@':
			q := &parser{s: block, i: i}
			if _, term := q.prelude(true, false); term == '{' {
				q.block()
			}
			b.WriteByte(';')
			i = q.i
		default:
			b.WriteByte(c)
			i++
		}
	}
	if decls := parseDecls(b.String(), p.o.BaseURL); len(decls) > 0 {
		p.sheet.Pages = append(p.sheet.Pages, PageRule{Selector: sel, Decls: decls})
	}
}

func (p *parser) importRule(prelude string) {
	s := strings.TrimSpace(prelude)
	var u, media string
	switch {
	case s == "":
		return
	case s[0] == '"' || s[0] == '\'':
		j := skipString(s, 0)
		u, media = unescape(stringContent(s[:j])), s[j:]
	case hasPrefixFold(s, "url("):
		var j int
		j, u = parseURLToken(s, 0)
		media = s[j:]
	default:
		return
	}
	if u = strings.TrimSpace(u); u == "" || !matchMedia(media, p.o) {
		return
	}
	p.sheet.Imports = append(p.sheet.Imports, resolveURL(p.o.BaseURL, u))
}

func (p *parser) fontFace(block string) {
	f := FontFace{MinWeight: 400, MaxWeight: 400}
	for _, d := range splitDecls(block) {
		switch d.name {
		case "font-family":
			f.Family = fontFaceFamily(d.value)
		case "src":
			f.Sources = p.fontSources(d.value) // a later src replaces earlier ones
		case "font-weight":
			if lo, hi, ok := fontFaceWeight(d.value); ok {
				f.MinWeight, f.MaxWeight = lo, hi
			}
		case "unicode-range":
			f.Ranges = parseUnicodeRange(d.value)
		case "font-style":
			f.Italic = fontFaceItalic(d.value)
		}
	}
	f.Bold = f.MinWeight >= 600
	if f.Family != "" && len(f.Sources) > 0 {
		p.sheet.FontFaces = append(p.sheet.FontFaces, f)
	}
}

// fontFaceItalic reports whether a font-style descriptor is italic or
// oblique.
func fontFaceItalic(v string) bool {
	v = lower(v)
	return strings.HasPrefix(v, "italic") || strings.HasPrefix(v, "oblique")
}

// fontFaceFamily returns the family name of a font-family descriptor
// (non-empty): a string unquoted, otherwise its words joined by spaces.
func fontFaceFamily(v string) string {
	if v[0] == '"' || v[0] == '\'' {
		return unescape(stringContent(v[:skipString(v, 0)]))
	}
	return strings.Join(strings.Fields(v), " ")
}

// fontFaceWeight parses the font-weight descriptor of @font-face: one
// weight or two (a range), each a number from 1 to 1000 or normal or bold.
func fontFaceWeight(v string) (lo, hi int, ok bool) {
	fields := strings.Fields(lower(v))
	if len(fields) == 0 || len(fields) > 2 {
		return 0, 0, false
	}
	var w [2]int
	for i, s := range fields {
		if w[i], ok = fontWeightValue(s); !ok {
			return 0, 0, false
		}
	}
	if len(fields) == 1 {
		w[1] = w[0]
	}
	return min(w[0], w[1]), max(w[0], w[1]), true
}

// fontWeightValue parses one weight of the @font-face font-weight
// descriptor.
func fontWeightValue(s string) (int, bool) {
	switch s {
	case kwNormal:
		return 400, true
	case "bold", "bolder": // bolder is not valid here but is accepted as bold
		return 700, true
	case "lighter":
		return 400, true
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n < 1 || n > 1000 {
		return 0, false
	}
	return int(n + 0.5), true
}

// parseUnicodeRange parses a unicode-range descriptor: a comma-separated
// list of U+XXXX, U+XXXX-YYYY or wildcard U+4?? forms, case-insensitive. It
// returns nil when any part is invalid, which makes the descriptor
// ignored (the face is used for every character).
func parseUnicodeRange(v string) [][2]rune {
	var out [][2]rune
	for part := range strings.SplitSeq(v, ",") {
		part = strings.TrimSpace(part)
		if len(part) < 3 || part[0]|0x20 != 'u' || part[1] != '+' {
			return nil
		}
		part = part[2:]
		first, last, isRange := strings.Cut(part, "-")
		lo, hi, ok := unicodeRangeBound(first, !isRange)
		if !ok {
			return nil
		}
		if isRange {
			var ok2 bool
			if hi, _, ok2 = unicodeRangeBound(last, false); !ok2 {
				return nil
			}
		}
		if hi > unicode.MaxRune {
			hi = unicode.MaxRune
		}
		if lo > hi {
			return nil
		}
		out = append(out, [2]rune{lo, hi})
	}
	return out
}

// unicodeRangeBound parses 1 to 6 hex digits; with wild, trailing '?'
// characters stand for any digit and give the range they cover.
func unicodeRangeBound(s string, wild bool) (lo, hi rune, ok bool) {
	if s == "" || len(s) > 6 {
		return 0, 0, false
	}
	q := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '?' && wild {
			q++
			lo, hi = lo<<4, hi<<4|0xF
			continue
		}
		if q > 0 || !isHex(c) {
			return 0, 0, false // not a hex digit, or a digit after a '?'
		}
		d := rune(hexDigit(c))
		lo, hi = lo<<4|d, hi<<4|d
	}
	if lo > unicode.MaxRune {
		return 0, 0, false
	}
	return lo, hi, true
}

func (p *parser) fontSources(v string) []string {
	var out []string
	for _, part := range splitTop(v, ',') {
		if !hasPrefixFold(part, "url(") {
			continue // local(...) and anything unrecognized
		}
		end, u := parseURLToken(part, 0)
		if u == "" {
			continue
		}
		format := ""
		rest := lower(part[end:])
		if _, after, ok := strings.Cut(rest, "format("); ok {
			format = after
			if e := strings.IndexByte(format, ')'); e >= 0 {
				format = format[:e]
			}
			format = strings.Trim(format, "\"' \t\n")
		}
		switch format {
		case "", "truetype", "opentype", "ttf", "otf", "woff", "woff2":
			out = append(out, resolveURL(p.o.BaseURL, u))
		}
	}
	return out
}
