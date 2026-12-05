package css

import (
	"strings"
	"unicode"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// FontFace describes one @font-face rule.
type FontFace struct {
	Family  string   // as declared, unquoted, original case
	Sources []string // absolute URLs of TrueType/OpenType (or untyped) sources, in order
	Italic  bool
	// Local is set when src reaches a local() before any usable url(), and
	// Sources is then empty: QtWebKit draws such a rule with the installed
	// family of the rule's own name, whatever local() names, and fetches
	// nothing.
	Local bool
	// MinWeight and MaxWeight are the font-weight descriptor: one weight
	// (both equal, 400 by default) or a range such as "100 900".
	MinWeight, MaxWeight int
	// Ranges is the unicode-range descriptor, as inclusive code point
	// ranges in declaration order; nil (no or an invalid descriptor) means
	// every character.
	Ranges [][2]rune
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
	src = normalizeNewlines(strings.TrimPrefix(src, "\xEF\xBB\xBF"))
	p := &parser{s: stripComments(src), o: o, sheet: &Sheet{}}
	p.rules(0)
	return p.sheet
}

type parser struct {
	s     string
	i     int
	o     Options
	sheet *Sheet
	// noImports is set once a style rule or a block at-rule has been seen:
	// an @import after it is invalid.
	noImports bool
}

// skipSpace skips white space and the CDO and CDC tokens allowed between
// rules.
func (p *parser) skipSpace() {
	for {
		t, j := nextToken(p.s, p.i)
		if t.kind != tkWhitespace && t.kind != tkCDO && t.kind != tkCDC {
			return
		}
		p.i = j
	}
}

// rules parses a rule list; depth > 0 means inside an at-rule block, which
// ends at its closing brace.
func (p *parser) rules(depth int) {
	for {
		p.skipSpace()
		t, j := nextToken(p.s, p.i)
		switch t.kind {
		case tkEOF:
			return
		case tkCloseCurly:
			p.i = j
			if depth > 0 {
				return
			}
		case tkAtKeyword:
			p.atRule(ascii.ToLower(t.value), j, depth)
		default:
			p.noImports = true
			prelude, term := p.prelude(false, depth > 0)
			if term == tkOpenCurly {
				p.addRule(prelude, p.block())
			}
		}
	}
}

// prelude reads up to the '{' opening a block (consumed), the ';' ending a
// statement (consumed, only if stopSemi), or the '}' closing the enclosing
// block (not consumed, only if nested). Blocks in () and [] are skipped
// whole. term is tkEOF at the end of input.
func (p *parser) prelude(stopSemi, nested bool) (text string, term tokKind) {
	s, start := p.s, p.i
	for {
		t, j := nextToken(s, p.i)
		switch {
		case t.kind == tkEOF:
			p.i = len(s)
			return s[start:], tkEOF
		case t.kind == tkOpenCurly:
			p.i = j
			return s[start : j-1], tkOpenCurly
		case t.kind == tkSemicolon && stopSemi:
			p.i = j
			return s[start : j-1], tkSemicolon
		case t.kind == tkCloseCurly && nested:
			return s[start:p.i], tkCloseCurly
		}
		p.i = skipBlockAt(s, t, j)
	}
}

// block returns the contents of the block whose '{' was just consumed and
// consumes the matching '}'. Nested blocks of every kind are skipped whole,
// so a '}' inside () or [] does not end it.
func (p *parser) block() string {
	start := p.i
	end, closed := blockEnd(p.s, p.i, tkCloseCurly)
	p.i = end
	if closed {
		end--
	}
	return p.s[start:end]
}

// atRule parses the at-rule called name whose prelude starts at p.s[i].
func (p *parser) atRule(name string, i, depth int) {
	p.i = i
	prelude, term := p.prelude(true, depth > 0)
	if term != tkOpenCurly {
		// A statement at-rule; of those only @import is supported, and only
		// before any other rule and outside blocks.
		if name == "import" && depth == 0 && !p.noImports {
			p.importRule(prelude)
		}
		return
	}
	p.noImports = true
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
	decls := ParseDeclarations(block, p.o.BaseURL)
	if len(decls) == 0 {
		return
	}
	p.sheet.rules = append(p.sheet.rules, rule{sels, decls})
}

func (p *parser) pageRule(prelude, block string) {
	sel := ascii.ToLower(strings.TrimSpace(prelude))
	switch sel {
	case "", ":first", ":left", ":right", ":blank":
	default:
		return
	}
	// Drop the margin at-rules (@top-left { … } and the like).
	var b strings.Builder
	for i := 0; i < len(block); {
		t, j := nextToken(block, i)
		if t.kind == tkEOF {
			break
		}
		if t.kind == tkAtKeyword {
			q := &parser{s: block, i: j}
			if _, term := q.prelude(true, false); term == tkOpenCurly {
				q.block()
			}
			b.WriteByte(';')
			i = q.i
			continue
		}
		j = skipBlockAt(block, t, j)
		b.WriteString(block[i:j])
		i = j
	}
	if decls := ParseDeclarations(b.String(), p.o.BaseURL); len(decls) > 0 {
		p.sheet.Pages = append(p.sheet.Pages, PageRule{Selector: sel, Decls: decls})
	}
}

func (p *parser) importRule(prelude string) {
	s := strings.TrimSpace(prelude)
	t, j := nextToken(s, 0)
	u, end, ok := t.value, j, t.kind == tkString || t.kind == tkBadString
	if !ok {
		u, end, ok = urlAt(s, 0)
	}
	if u = strings.TrimSpace(u); !ok || u == "" || !matchMedia(s[end:], p.o) {
		return
	}
	p.sheet.Imports = append(p.sheet.Imports, ResolveURL(p.o.BaseURL, u))
}

// urlAt reads the url(...) at s[i], quoted or not, returning the unescaped
// URL and the index just past it; ok is false if s[i] starts no URL.
func urlAt(s string, i int) (u string, end int, ok bool) {
	t, j := nextToken(s, i)
	switch {
	case t.kind == tkURL || t.kind == tkBadURL:
		return t.value, j, true
	case t.kind == tkFunction && strings.EqualFold(t.value, "url"):
		if a, k := nextToken(s, spaceEnd(s, j)); a.kind == tkString || a.kind == tkBadString {
			return a.value, skipBlock(s, k, tkCloseParen), true
		}
	}
	return "", i, false
}

func (p *parser) fontFace(block string) {
	f := FontFace{MinWeight: 400, MaxWeight: 400}
	for _, d := range splitDecls(block) {
		switch d.name {
		case "font-family":
			f.Family = fontFaceFamily(d.value)
		case "src":
			f.Sources, f.Local = p.fontSources(d.value) // a later src replaces earlier ones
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
	if f.Family != "" && f.hasSource() {
		p.sheet.FontFaces = append(p.sheet.FontFaces, f)
	}
}

// hasSource reports whether the rule has a usable source.
func (f *FontFace) hasSource() bool { return len(f.Sources) > 0 || f.Local }

// fontFaceItalic reports whether a font-style descriptor is italic or
// oblique.
func fontFaceItalic(v string) bool {
	v = ascii.ToLower(v)
	return strings.HasPrefix(v, "italic") || strings.HasPrefix(v, "oblique")
}

// fontFaceFamily returns the family name of a font-family descriptor
// (non-empty): a string unquoted, otherwise its words joined by spaces.
func fontFaceFamily(v string) string {
	if t, _ := nextToken(v, 0); t.kind == tkString || t.kind == tkBadString {
		return t.value
	}
	return strings.Join(strings.Fields(v), " ")
}

// fontFaceWeight parses the font-weight descriptor of @font-face: one
// weight or two (a range), each a number from 1 to 1000 or normal or bold.
func fontFaceWeight(v string) (lo, hi int, ok bool) {
	fields := strings.Fields(ascii.ToLower(v))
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
	case weightBold, weightBolder: // bolder is not valid here but is accepted as bold
		return 700, true
	case weightLighter:
		return 400, true
	}
	if t, whole := firstToken(s); whole && t.kind == tkNumber && t.num >= 1 && t.num <= 1000 {
		return int(t.num + 0.5), true
	}
	return 0, false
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
		if q > 0 || !ascii.IsHex(c) {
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

// fontSources returns the usable url() sources of a src descriptor, or
// local when a local() comes before any of them.
// The font-weight keywords.
const (
	weightBold    = "bold"
	weightBolder  = "bolder"
	weightLighter = "lighter"
)

func (p *parser) fontSources(v string) (out []string, local bool) {
	for _, part := range splitTop(v, ',') {
		u, end, ok := urlAt(part, 0)
		if !ok || u == "" {
			if t, _ := nextToken(part, 0); t.kind == tkFunction && strings.EqualFold(t.value, "local") && len(out) == 0 {
				return nil, true
			}
			continue // anything unrecognized
		}
		switch fontFormat(part[end:]) {
		case "", "truetype", "opentype", "ttf", "otf", "woff", "woff2":
			out = append(out, ResolveURL(p.o.BaseURL, u))
		}
	}
	return out, false
}

// fontFormat returns the lower-cased argument of the format() after a
// font source URL, or "" if there is none.
func fontFormat(s string) string {
	for i := 0; ; {
		t, j := nextToken(s, i)
		switch {
		case t.kind == tkEOF:
			return ""
		case t.kind == tkFunction && strings.EqualFold(t.value, "format"):
			a, _ := nextToken(s, spaceEnd(s, j))
			return ascii.ToLower(a.value)
		}
		i = skipBlockAt(s, t, j)
	}
}
