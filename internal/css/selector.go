package css

import (
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// selector is a complex selector stored right-to-left: parts[0] is the
// compound that must match the subject element, and parts[i].comb is the
// combinator linking parts[i] to parts[i+1] on its left.
type selector struct {
	parts  []compound
	spec   uint32 // specificity: ids<<20 | classes<<10 | types
	pseudo string // "", "before" or "after"
}

type compound struct {
	tag     string // "" matches any element
	id      string
	classes []string
	attrs   []attrSel
	pseudos []pseudoSel
	never   bool // contradictory (e.g. two different ids)
	comb    byte // ' ', '>', '+', '~'; 0 for the leftmost compound
}

type attrSel struct {
	name, val string
	op        byte // 0 (presence), '=', '~', '|', '^', '$', '*'
	fold      bool // case-insensitive value comparison
}

type pseudoKind uint8

const (
	psFirstChild pseudoKind = iota
	psLastChild
	psOnlyChild
	psNthChild
	psNthLastChild
	psFirstOfType
	psLastOfType
	psOnlyOfType
	psNthOfType
	psNthLastOfType
	psNot
	psRoot
	psEmpty
	psLink
	psChecked
	psDisabled
	psEnabled
	psNever
)

type pseudoSel struct {
	kind pseudoKind
	a, b int       // an+b for the nth-* family
	not  *compound // argument of :not()
}

var simplePseudos = map[string]pseudoKind{
	"first-child":   psFirstChild,
	"last-child":    psLastChild,
	"only-child":    psOnlyChild,
	"first-of-type": psFirstOfType,
	"last-of-type":  psLastOfType,
	"only-of-type":  psOnlyOfType,
	"root":          psRoot,
	"empty":         psEmpty,
	"link":          psLink,
	"any-link":      psLink,
	"checked":       psChecked,
	"disabled":      psDisabled,
	"enabled":       psEnabled,
	// Dynamic states never apply to a static rendering.
	"hover":         psNever,
	"active":        psNever,
	"focus":         psNever,
	"focus-within":  psNever,
	"focus-visible": psNever,
	"visited":       psNever,
	"target":        psNever,
}

var nthPseudos = map[string]pseudoKind{
	"nth-child":        psNthChild,
	"nth-last-child":   psNthLastChild,
	"nth-of-type":      psNthOfType,
	"nth-last-of-type": psNthLastOfType,
}

// HTML attributes whose values compare case-insensitively in selectors:
// QtWebKit's htmlAttributeHasCaseInsensitiveValue list.
var foldAttrs = ascii.Words("accept accept-charset align alink axis bgcolor charset checked clear codetype color compact " +
	"declare defer dir disabled enctype face frame hreflang http-equiv lang language link media method multiple nohref " +
	"noresize noshade nowrap readonly rel rev rules scope scrolling selected shape target text type valign valuetype vlink")

const (
	specID    = 1 << 20
	specClass = 1 << 10
	specType  = 1
)

// parseSelectorList parses a comma-separated selector list. Per CSS, one
// invalid selector invalidates the whole list.
func parseSelectorList(s string) ([]*selector, bool) {
	var out []*selector
	for _, part := range splitTop(s, ',') {
		sel, ok := parseSelector(part)
		if !ok {
			return nil, false
		}
		out = append(out, sel)
	}
	return out, len(out) > 0
}

type selParser struct {
	s      string
	i      int
	nested bool // parsing the argument of :not(), which may not nest
}

func parseSelector(s string) (*selector, bool) {
	p := selParser{s: s}
	sel := &selector{}
	var a, b, c uint32
	for {
		comp, pe, sp, ok := p.compound()
		if !ok {
			return nil, false
		}
		a, b, c = a+sp[0], b+sp[1], c+sp[2]
		sel.parts = append(sel.parts, comp)
		if pe != "" {
			sel.pseudo = pe
			p.skipSpace()
			if p.i < len(s) {
				return nil, false
			}
			break
		}
		ws := p.skipSpace()
		if p.i >= len(s) {
			break
		}
		comb := byte(' ')
		if ch := s[p.i]; ch == '>' || ch == '+' || ch == '~' {
			comb = ch
			p.i++
			p.skipSpace()
		} else if !ws {
			return nil, false
		}
		// Parsed left-to-right; the combinator belongs with the compound
		// on its left once the list is reversed.
		sel.parts[len(sel.parts)-1].comb = comb
	}
	sel.parts = reverseParts(sel.parts)
	sel.spec = min(a, 1023)*specID | min(b, 1023)*specClass | min(c, 1023)*specType
	return sel, true
}

// reverseParts returns the compounds of a selector parsed left to right in
// right-to-left order, so the subject compound comes first, moving each
// combinator onto the compound to its right in source order.
func reverseParts(parts []compound) []compound {
	n := len(parts)
	rev := make([]compound, n)
	for i, part := range parts {
		rev[n-1-i] = part
		rev[n-1-i].comb = 0
	}
	for i := 0; i+1 < n; i++ {
		rev[n-2-i].comb = parts[i].comb
	}
	return rev
}

func (p *selParser) skipSpace() bool {
	start := p.i
	for p.i < len(p.s) && ascii.IsSpace(p.s[p.i]) {
		p.i++
	}
	return p.i > start
}

// identStart reports whether an identifier starts at p.i.
func (p *selParser) identStart() bool { return startsIdent(p.s, p.i) }

// name reads a run of identifier characters and escapes, decoded.
func (p *selParser) name() string {
	n, next := consumeName(p.s, p.i)
	p.i = next
	return n
}

// compound parses one compound selector. pe is the pseudo-element name if
// the compound ends in ::before/::after, and sp its specificity triple.
func (p *selParser) compound() (c compound, pe string, sp [3]uint32, ok bool) {
	s := p.s
	n := 0
	if p.typeSelector(&c, &sp) {
		n++
	}
	for p.i < len(s) {
		switch s[p.i] {
		case '#':
			ok = p.idSelector(&c, &sp)
		case '.':
			ok = p.classSelector(&c, &sp)
		case '[':
			ok = p.attrSelector(&c, &sp)
		case ':':
			// a pseudo-element (only ever returned with ok) ends the compound
			if pe, ok = p.pseudoSelector(&c, &sp); pe != "" {
				return c, pe, sp, true
			}
		default:
			return c, "", sp, n > 0
		}
		if !ok {
			return c, "", sp, false
		}
		n++
	}
	return c, "", sp, n > 0
}

// typeSelector reads a leading '*' or type selector into c, reporting
// whether there was one.
func (p *selParser) typeSelector(c *compound, sp *[3]uint32) bool {
	if p.i < len(p.s) && p.s[p.i] == '*' {
		p.i++
		return true
	}
	if p.identStart() {
		c.tag = ascii.ToLower(p.name())
		sp[2]++
		return true
	}
	return false
}

// idSelector reads the id selector whose '#' is at p.i into c.
func (p *selParser) idSelector(c *compound, sp *[3]uint32) bool {
	p.i++
	if !p.identStart() {
		return false
	}
	id := p.name()
	if c.id != "" && c.id != id {
		c.never = true
	}
	c.id = id
	sp[0]++
	return true
}

// classSelector reads the class selector whose '.' is at p.i into c.
func (p *selParser) classSelector(c *compound, sp *[3]uint32) bool {
	p.i++
	if !p.identStart() {
		return false
	}
	c.classes = append(c.classes, p.name())
	sp[1]++
	return true
}

// attrSelector reads the attribute selector whose '[' is at p.i into c.
func (p *selParser) attrSelector(c *compound, sp *[3]uint32) bool {
	a, ok := p.attr()
	if !ok {
		return false
	}
	c.attrs = append(c.attrs, a)
	sp[1]++
	return true
}

// pseudoSelector reads the pseudo-class or pseudo-element whose ':' is at
// p.i. A pseudo-class is added to c; for ::before and ::after (with one or
// two colons) pe is the pseudo-element name.
func (p *selParser) pseudoSelector(c *compound, sp *[3]uint32) (pe string, ok bool) {
	p.i++
	double := p.skipByte(':')
	name := ascii.ToLower(p.name())
	switch {
	case name == "":
		return "", false
	case name == pseudoBefore || name == pseudoAfter:
		sp[2]++
		return name, true
	case double || unsupportedPseudoElement(name):
		return "", false
	}
	args, hasArgs, ok := p.pseudoArgs()
	if !ok {
		return "", false
	}
	ps, psSpec, ok := makePseudo(name, args, hasArgs, p.nested)
	if !ok {
		return "", false
	}
	c.pseudos = append(c.pseudos, ps)
	for i := range sp {
		sp[i] += psSpec[i]
	}
	return "", true
}

// skipByte consumes the byte c if it is next, reporting whether it was.
func (p *selParser) skipByte(c byte) bool {
	if p.i < len(p.s) && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}

// unsupportedPseudoElement reports whether name is a pseudo-element that
// may be written with one colon but is not supported.
func unsupportedPseudoElement(name string) bool {
	return name == "first-line" || name == "first-letter"
}

// pseudoArgs reads the parenthesised argument of a functional pseudo-class
// if one follows; ok is false if its ')' is missing.
func (p *selParser) pseudoArgs() (args string, hasArgs, ok bool) {
	s := p.s
	if p.i >= len(s) || s[p.i] != '(' {
		return "", false, true
	}
	end, closed := blockEnd(s, p.i+1, tkCloseParen)
	if !closed {
		return "", false, false
	}
	args = strings.TrimSpace(s[p.i+1 : end-1])
	p.i = end
	return args, true, true
}

func (p *selParser) attr() (a attrSel, ok bool) {
	s := p.s
	p.i++ // '['
	p.skipSpace()
	if !p.identStart() {
		return a, false // "[2]" or "[-]"
	}
	a.name = ascii.ToLower(p.name())
	if a.name == "" {
		return a, false
	}
	a.fold = foldAttrs.Has(a.name)
	p.skipSpace()
	if p.i >= len(s) {
		return a, false
	}
	if p.skipByte(']') {
		return a, true
	}
	if a.op, ok = p.attrOp(); !ok {
		return a, false
	}
	var quoted bool
	if a.val, quoted, ok = p.attrValue(); !ok {
		return a, false
	}
	p.attrFlag(&a, quoted)
	if !p.skipByte(']') {
		return a, false
	}
	if a.fold {
		a.val = ascii.ToLower(a.val)
	}
	return a, true
}

// attrOp reads the operator of an attribute selector.
func (p *selParser) attrOp() (op byte, ok bool) {
	s := p.s
	switch c := s[p.i]; c {
	case '=':
		p.i++
		return '=', true
	case '~', '|', '^', '$', '*':
		if p.i+1 >= len(s) || s[p.i+1] != '=' {
			return 0, false
		}
		p.i += 2
		return c, true
	}
	return 0, false
}

// attrValue reads the value of an attribute selector, a string or an
// identifier, after optional white space.
func (p *selParser) attrValue() (val string, quoted, ok bool) {
	s := p.s
	p.skipSpace()
	if p.i >= len(s) {
		return "", false, false
	}
	if t, next := nextToken(s, p.i); t.kind == tkString || t.kind == tkBadString {
		p.i = next
		return t.value, true, true
	}
	if !p.identStart() {
		return "", false, false
	}
	return p.name(), false, true
}

// attrFlag reads the i or s flag of an attribute selector, which must be
// separated from an unquoted value by white space.
func (p *selParser) attrFlag(a *attrSel, quoted bool) {
	s := p.s
	if (p.skipSpace() || quoted) && p.i < len(s) && (s[p.i]|0x20 == 'i' || s[p.i]|0x20 == 's') {
		a.fold = s[p.i]|0x20 == 'i'
		p.i++
		p.skipSpace()
	}
}

func makePseudo(name, args string, hasArgs, nested bool) (ps pseudoSel, sp [3]uint32, ok bool) {
	if kind, found := simplePseudos[name]; found && !hasArgs {
		return pseudoSel{kind: kind}, [3]uint32{0, 1, 0}, true
	}
	if kind, found := nthPseudos[name]; found && hasArgs {
		a, b, ok := parseNth(args)
		return pseudoSel{kind: kind, a: a, b: b}, [3]uint32{0, 1, 0}, ok
	}
	if name == kwNot && hasArgs && !nested {
		return makeNot(args)
	}
	return ps, sp, false
}

// makeNot parses the argument of :not(), a single simple selector: as in
// Selectors 3 and QtWebKit, a compound such as .a.b makes the rule invalid.
func makeNot(args string) (ps pseudoSel, sp [3]uint32, ok bool) {
	sub := selParser{s: args, nested: true}
	c, pe, sp, ok := sub.compound()
	if !ok || pe != "" || sub.i != len(args) || sp[0]+sp[1]+sp[2] > 1 {
		return ps, sp, false
	}
	return pseudoSel{kind: psNot, not: &c}, sp, true
}

// parseNth parses an an+b expression (or odd/even).
func parseNth(arg string) (a, b int, ok bool) {
	arg = ascii.ToLower(strings.Join(strings.Fields(arg), ""))
	switch arg {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	case "":
		return 0, 0, false
	}
	idx := strings.IndexByte(arg, 'n')
	if idx < 0 {
		b, err := strconv.Atoi(arg)
		return 0, b, err == nil
	}
	if a, ok = nthStep(arg[:idx]); !ok {
		return 0, 0, false
	}
	if b, ok = nthOffset(arg[idx+1:]); !ok {
		return 0, 0, false
	}
	return a, b, true
}

// nthStep parses the a of an+b: the text before the n.
func nthStep(as string) (int, bool) {
	switch as {
	case "", "+":
		return 1, true
	case "-":
		return -1, true
	}
	a, err := strconv.Atoi(as)
	return a, err == nil
}

// nthOffset parses the +b or -b of an+b, which may be absent.
func nthOffset(bs string) (int, bool) {
	if bs == "" {
		return 0, true
	}
	if bs[0] != '+' && bs[0] != '-' {
		return 0, false
	}
	b, err := strconv.Atoi(bs)
	return b, err == nil
}

func nthMatches(a, b, pos int) bool {
	if a == 0 {
		return pos == b
	}
	d := pos - b
	return d%a == 0 && d/a >= 0
}

// matchCtx is the per-match context. Sibling positions are cached on the
// parent node (see dom.Node.ChildPos), so structural pseudo-classes cost
// amortized O(1) per element however long the sibling list is.
//
// sets, when not nil, holds the class names of elements with long class
// lists (see manyClassBytes).
type matchCtx struct {
	sets   *classSets
	sibs   *siblingScans // nil disables the memo
	quirks bool          // class and id names compare ASCII case-insensitively
}

// match reports whether n matches the selector from parts[i] leftwards.
func (s *selector) match(m *matchCtx, n *dom.Node, i int) bool {
	return s.matchFrom(m, n, i) == matched
}

// matchResult is the outcome of matching parts[i:] of a selector. Besides
// success it says how far a failure reaches, which stops combinators from
// retrying candidates that cannot succeed: without that, a selector such
// as "a b c d" against deeply nested markup backtracks exponentially.
type matchResult uint8

const (
	matched matchResult = iota
	// a later candidate sibling (for "~") may still match.
	retrySibling
	// only another ancestor for an enclosing descendant combinator may
	// still match.
	retryAncestor
	// no other candidate anywhere can match.
	failGlobal
)

// matchFrom matches parts[i:] against n and its ancestors or earlier
// siblings, following the algorithm of Servo's selectors crate.
func (s *selector) matchFrom(m *matchCtx, n *dom.Node, i int) matchResult {
	c := &s.parts[i]
	if !c.match(m, n) {
		return retrySibling
	}
	if i == len(s.parts)-1 {
		return matched
	}
	if c.comb == '~' {
		return m.siblingScan(s, i+1, prevElement(n))
	}
	sibling := c.comb == '+'
	for e := nextCandidate(n, sibling); ; e = nextCandidate(e, sibling) {
		if e == nil {
			if sibling {
				return retryAncestor // a higher ancestor may have such a sibling
			}
			return failGlobal // no higher ancestor exists
		}
		if r, done := combinatorResult(c.comb, s.matchFrom(m, e, i+1)); done {
			return r
		}
		// a descendant combinator tries the next ancestor
	}
}

// siblingScan matches parts[i:] of s against e and then each earlier
// sibling in turn, for a "~" combinator, until one decides the result. The
// result depends only on e, so it is memoized for e and every sibling
// passed on the way, keeping a run of n siblings linear per rule.
func (m *matchCtx) siblingScan(s *selector, i int, e *dom.Node) matchResult {
	var passed []siblingScanKey
	r := retryAncestor // no earlier sibling: a higher ancestor may have one
	for ; e != nil; e = prevElement(e) {
		k := siblingScanKey{s, i, e}
		if m.sibs != nil {
			if cached, ok := m.sibs.get(k); ok {
				r = cached
				break
			}
		}
		passed = append(passed, k)
		if res, done := combinatorResult('~', s.matchFrom(m, e, i)); done {
			r = res
			break
		}
	}
	if m.sibs != nil {
		m.sibs.put(passed, r)
	}
	return r
}

// nextCandidate returns the element after e to test against the compound
// on the left of a combinator: the previous sibling element for '+' and
// '~', otherwise the parent element.
func nextCandidate(e *dom.Node, sibling bool) *dom.Node {
	if sibling {
		return prevElement(e)
	}
	if p := e.Parent; p != nil && p.Type == dom.ElementNode {
		return p
	}
	return nil
}

// combinatorResult decides, from the result r of matching one candidate
// through combinator comb, whether matching stops (done) and with which
// result.
func combinatorResult(comb byte, r matchResult) (result matchResult, done bool) {
	switch {
	case r == matched || r == failGlobal || comb == '+':
		return r, true
	case comb == '>':
		return retryAncestor, true
	case comb == '~' && r == retryAncestor:
		return r, true
	}
	return r, false
}

func prevElement(n *dom.Node) *dom.Node {
	for p := n.PrevSibling; p != nil; p = p.PrevSibling {
		if p.Type == dom.ElementNode {
			return p
		}
	}
	return nil
}

func nextElement(n *dom.Node) *dom.Node {
	for p := n.NextSibling; p != nil; p = p.NextSibling {
		if p.Type == dom.ElementNode {
			return p
		}
	}
	return nil
}

func (c *compound) match(m *matchCtx, n *dom.Node) bool {
	if c.never || c.tag != "" && c.tag != n.Tag {
		return false
	}
	if c.id != "" && !m.sameName(n.Attr("id"), c.id) {
		return false
	}
	return c.matchClasses(m, n) && c.matchAttrs(n) && c.matchPseudos(m, n)
}

func (c *compound) matchClasses(m *matchCtx, n *dom.Node) bool {
	for _, cl := range c.classes {
		if !m.hasClass(n, cl) {
			return false
		}
	}
	return true
}

func (c *compound) matchAttrs(n *dom.Node) bool {
	for i := range c.attrs {
		if !c.attrs[i].match(n) {
			return false
		}
	}
	return true
}

func (c *compound) matchPseudos(m *matchCtx, n *dom.Node) bool {
	for i := range c.pseudos {
		if !c.pseudos[i].match(m, n) {
			return false
		}
	}
	return true
}

func (a *attrSel) match(n *dom.Node) bool {
	if !n.HasAttr(a.name) {
		return false
	}
	v := n.Attr(a.name)
	if a.op == 0 {
		return true
	}
	if a.fold {
		v = ascii.ToLower(v)
	}
	return a.matchValue(v)
}

// includesWord reports whether the white-space-separated list v contains
// the word w, as [attr~=w] requires. Like class names, the list splits on
// ASCII white space only, so [class~=a] and .a agree.
func includesWord(v, w string) bool {
	if w == "" || strings.ContainsAny(w, " \t\n\r\f") {
		return false
	}
	for f := range ascii.Fields(v) {
		if f == w {
			return true
		}
	}
	return false
}

// isDashMatch reports whether v is w or starts with w followed by '-', as
// [attr|=w] requires.
func isDashMatch(v, w string) bool {
	return v == w || strings.HasPrefix(v, w+"-")
}

// matchValue compares the attribute value v (lower-cased if the selector
// folds case) using the selector's operator.
func (a *attrSel) matchValue(v string) bool {
	switch a.op {
	case '=':
		return v == a.val
	case '~':
		return includesWord(v, a.val)
	case '|':
		return isDashMatch(v, a.val)
	case '^':
		return a.val != "" && strings.HasPrefix(v, a.val)
	case '$':
		return a.val != "" && strings.HasSuffix(v, a.val)
	default:
		return a.val != "" && strings.Contains(v, a.val)
	}
}

// hasClass reports whether n has the class cl.
func (m *matchCtx) hasClass(n *dom.Node, cl string) bool {
	if m != nil && m.sets != nil && len(n.Attr("class")) > manyClassBytes {
		_, ok := m.sets.of(n)[foldName(cl, m.quirks)]
		return ok
	}
	if m == nil || !m.quirks {
		return n.HasClass(cl)
	}
	for name := range ascii.Fields(n.Attr("class")) {
		if m.sameName(name, cl) {
			return true
		}
	}
	return false
}

// sameName reports whether the class or id names a and b are equal, ASCII
// case-insensitively in quirks mode.
func (m *matchCtx) sameName(a, b string) bool {
	if m == nil || !m.quirks {
		return a == b
	}
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if ascii.LowerByte(a[i]) != ascii.LowerByte(b[i]) {
			return false
		}
	}
	return true
}

// sibPos returns the cached sibling positions of n. Nodes without a parent
// element or document (detached roots) fall back to a direct scan.
func sibPos(n *dom.Node) dom.SiblingPos {
	if n.Parent != nil {
		if p, ok := n.Parent.ChildPos(n); ok {
			return p
		}
	}
	return dom.SiblingPos{
		Index:     scanPos(n, false, false),
		IndexLast: scanPos(n, true, false),
		Type:      scanPos(n, false, true),
		TypeLast:  scanPos(n, true, true),
	}
}

// scanPos returns the 1-based position of n among its element siblings,
// counting forwards or backwards, optionally only those with the same tag.
func scanPos(n *dom.Node, fromEnd, sameType bool) int {
	pos := 1
	step := prevElement
	if fromEnd {
		step = nextElement
	}
	for s := step(n); s != nil; s = step(s) {
		if !sameType || s.Tag == n.Tag {
			pos++
		}
	}
	return pos
}

var disableable = ascii.Words("button input select textarea optgroup option fieldset")

func (ps *pseudoSel) match(m *matchCtx, n *dom.Node) bool {
	switch ps.kind {
	case psFirstChild, psLastChild, psOnlyChild, psNthChild, psNthLastChild:
		p := sibPos(n)
		return ps.matchPos(p.Index, p.IndexLast)
	case psFirstOfType, psLastOfType, psOnlyOfType, psNthOfType, psNthLastOfType:
		p := sibPos(n)
		return ps.matchPos(p.Type, p.TypeLast)
	case psNot:
		return !ps.not.match(m, n)
	case psRoot:
		return isRoot(n)
	case psEmpty:
		return isEmpty(n)
	case psLink:
		return isLink(n)
	case psChecked:
		return isChecked(n)
	case psDisabled, psEnabled:
		return isDisableable(n, ps.kind == psDisabled)
	default:
		// psNever: dynamic states never apply to a static rendering.
		return false
	}
}

// matchPos matches a structural pseudo-class given n's 1-based position
// among its (same-type, for the -of-type kinds) siblings counted from the
// start and from the end.
func (ps *pseudoSel) matchPos(first, last int) bool {
	switch ps.kind {
	case psFirstChild, psFirstOfType:
		return first == 1
	case psLastChild, psLastOfType:
		return last == 1
	case psOnlyChild, psOnlyOfType:
		return first == 1 && last == 1
	case psNthChild, psNthOfType:
		return nthMatches(ps.a, ps.b, first)
	default: // psNthLastChild, psNthLastOfType
		return nthMatches(ps.a, ps.b, last)
	}
}

func isRoot(n *dom.Node) bool {
	return n.Parent != nil && n.Parent.Type == dom.DocumentNode
}

// isEmpty reports whether n has no element children and no non-empty text.
func isEmpty(n *dom.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == dom.ElementNode || c.Type == dom.TextNode && c.Data != "" {
			return false
		}
	}
	return true
}

func isLink(n *dom.Node) bool {
	return (n.Tag == "a" || n.Tag == "area") && n.HasAttr("href")
}

func isChecked(n *dom.Node) bool {
	switch n.Tag {
	case "input":
		t := ascii.ToLower(n.Attr("type"))
		return (t == "checkbox" || t == "radio") && n.HasAttr("checked")
	case "option":
		return n.HasAttr("selected")
	}
	return false
}

// isDisableable reports whether n is a form control that can be disabled
// and whether its disabled attribute is present equals disabled.
func isDisableable(n *dom.Node, disabled bool) bool {
	return disableable.Has(n.Tag) && n.HasAttr("disabled") == disabled
}
