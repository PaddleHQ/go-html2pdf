package css

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// Origin is the cascade origin of a stylesheet.
type Origin int

const (
	// OriginUA is the built-in user-agent style sheet.
	OriginUA Origin = iota
	// OriginUser is a style sheet supplied by the user.
	OriginUser
	// OriginAuthor is a style sheet of the document.
	OriginAuthor
)

// entry is one selector of one rule, as indexed by the cascade.
type entry struct {
	sel       *selector
	decls     []Declaration
	origin    Origin
	order     int // rule position across all Add calls
	id        int // unique across all entries of a cascade
	important bool
	// anc has a bit for every tag, id and class that some ancestor of a
	// matching element must have (see ancestorBits).
	anc uint64
}

// ruleIndex buckets entries by the most selective key of their subject
// compound so that an element is only tested against plausible rules.
type ruleIndex struct {
	byID, byClass, byTag map[string][]*entry
	any                  []*entry
	sets                 *classSets // shared by the indexes of a cascade; may be nil
	sibs                 *siblingScans
	quirks               bool // class and id names compare ASCII case-insensitively
}

func newRuleIndex() *ruleIndex {
	return &ruleIndex{
		byID:    map[string][]*entry{},
		byClass: map[string][]*entry{},
		byTag:   map[string][]*entry{},
	}
}

func (ix *ruleIndex) add(e *entry) {
	parts := e.sel.parts
	for i := 1; i < len(parts); i++ {
		// a part reached through a descendant or child combinator is an
		// ancestor of the subject
		if comb := parts[i-1].comb; (comb == ' ' || comb == '>') && !parts[i].never {
			e.anc |= compoundBits(&parts[i], ix.quirks)
		}
	}
	c := &parts[0]
	switch {
	case c.never:
	case c.id != "":
		id := foldName(c.id, ix.quirks)
		ix.byID[id] = append(ix.byID[id], e)
	case len(c.classes) > 0:
		cl := foldName(c.classes[0], ix.quirks)
		ix.byClass[cl] = append(ix.byClass[cl], e)
	case c.tag != "":
		ix.byTag[c.tag] = append(ix.byTag[c.tag], e)
	default:
		ix.any = append(ix.any, e)
	}
}

// reindex files the entries again under the class and id keys of the
// given mode, as rules added before a mode change were keyed for the other.
func (ix *ruleIndex) reindex(quirks bool) {
	if ix.quirks == quirks {
		return
	}
	all := slices.Clone(ix.any)
	for _, m := range [3]map[string][]*entry{ix.byID, ix.byClass, ix.byTag} {
		for _, es := range m {
			all = append(all, es...)
		}
	}
	slices.SortFunc(all, func(a, b *entry) int { return cmp.Compare(a.id, b.id) })
	ix.byID, ix.byClass, ix.byTag, ix.any = map[string][]*entry{}, map[string][]*entry{}, map[string][]*entry{}, nil
	ix.quirks = quirks
	for _, e := range all {
		e.anc = 0
		ix.add(e)
	}
}

// compoundBits returns the filter bits (see keyBit) of the tag, id and
// classes that a compound requires.
func compoundBits(p *compound, quirks bool) uint64 {
	var bits uint64
	if p.tag != "" {
		bits |= keyBit('t', p.tag)
	}
	if p.id != "" {
		bits |= keyBit('#', foldName(p.id, quirks))
	}
	for _, cl := range p.classes {
		bits |= keyBit('.', foldName(cl, quirks))
	}
	return bits
}

// foldName returns a class or id name as compared in quirks mode, where
// QtWebKit lower-cases both the selectors and the element's names.
func foldName(s string, quirks bool) string {
	if quirks {
		return ascii.ToLower(s)
	}
	return s
}

// cascadeOrder orders entries by origin, then specificity, then source order.
func cascadeOrder(a, b *entry) int {
	return cmp.Or(
		cmp.Compare(a.origin, b.origin),
		cmp.Compare(a.sel.spec, b.sel.spec),
		cmp.Compare(a.order, b.order),
	)
}

// matches appends the entries matching n to out and returns them in cascade
// order (see cascadeOrder). Callers pass a scratch slice to avoid allocating.
// anc is n's ancestor filter (see Cascade.ancestorBits).
func (ix *ruleIndex) matches(n *dom.Node, anc uint64, out []*entry) []*entry {
	m := matchCtx{sets: ix.sets, sibs: ix.sibs, quirks: ix.quirks}
	if id := n.Attr("id"); id != "" && len(ix.byID) > 0 {
		out = appendMatches(out, ix.byID[foldName(id, ix.quirks)], &m, n, anc)
	}
	if class := n.Attr("class"); class != "" && len(ix.byClass) > 0 {
		out = ix.appendClassMatches(out, class, &m, n, anc)
	}
	out = appendMatches(out, ix.byTag[n.Tag], &m, n, anc)
	out = appendMatches(out, ix.any, &m, n, anc)
	if len(out) > 1 && !slices.IsSortedFunc(out, cascadeOrder) {
		slices.SortFunc(out, cascadeOrder)
	}
	return out
}

// appendMatches appends the entries of es that match n to out.
func appendMatches(out, es []*entry, m *matchCtx, n *dom.Node, anc uint64) []*entry {
	for _, e := range es {
		// skip rules needing an ancestor that n cannot have: this keeps
		// rules like "ol ul" from walking to the root of deep markup
		if e.anc&^anc == 0 && e.sel.match(m, n, 0) {
			out = append(out, e)
		}
	}
	return out
}

// appendClassMatches appends to out the entries of the class buckets named
// by n's class attribute that match n.
func (ix *ruleIndex) appendClassMatches(out []*entry, class string, m *matchCtx, n *dom.Node, anc uint64) []*entry {
	// a class list may repeat names: test each bucket once
	var tested map[string]bool
	if len(class) > manyClassBytes {
		tested = map[string]bool{}
	}
	off := 0
	for name := range ascii.Fields(class) {
		start := off + strings.Index(class[off:], name)
		off = start + len(name)
		key := foldName(name, ix.quirks)
		if ix.byClass[key] == nil {
			continue
		}
		before := "" // folded only for a short list: a long one would cost K×len
		if tested == nil {
			before = foldName(class[:start], ix.quirks)
		}
		if repeatedClass(tested, before, key) {
			continue
		}
		out = appendMatches(out, ix.byClass[key], m, n, anc)
	}
	return out
}

// repeatedClass reports whether name already occurs in the class list
// before it: in tested for a long list (recording it otherwise), else in
// the short prefix itself.
func repeatedClass(tested map[string]bool, before, name string) bool {
	if tested != nil {
		seen := tested[name]
		tested[name] = true
		return seen
	}
	for w := range ascii.Fields(before) {
		if w == name {
			return true
		}
	}
	return false
}

// Cascade resolves the declarations that apply to an element from a set of
// stylesheets. It memoizes per element and per result without locking, so
// it is not safe for concurrent use: each conversion builds its own.
type Cascade struct {
	base          string
	order         int
	entries       int
	main          *ruleIndex
	before, after *ruleIndex
	results       resultCache
	bits          map[*dom.Node]uint64 // ancestorBits by element, memoized
	quirks        bool
	strictValues  bool // drop quirky declarations; see SetQuirks
	pages         []pageEntry
}

// keyBit hashes a tag (kind 't'), id ('#') or class ('.') to one bit of a
// 64-bit Bloom-style filter.
func keyBit(kind byte, s string) uint64 {
	h := uint32(2166136261) ^ uint32(kind)
	for i := 0; i < len(s); i++ {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return 1 << (h % 64)
}

// ancestorBits returns the filter bits of the tags, ids and classes of n's
// element ancestors. A rule whose required bits are not all present cannot
// match; collisions only cost a full match.
func (c *Cascade) ancestorBits(n *dom.Node) uint64 {
	if c.bits == nil {
		c.bits = map[*dom.Node]uint64{}
	}
	// find the nearest ancestor with known bits, then fill in downwards
	var chain []*dom.Node
	bits := uint64(0)
	for p := n.Parent; p != nil && p.Type == dom.ElementNode; p = p.Parent {
		if b, ok := c.bits[p]; ok {
			bits = b
			break
		}
		chain = append(chain, p)
	}
	for _, p := range slices.Backward(chain) {
		bits |= keyBit('t', p.Tag)
		if id := p.Attr("id"); id != "" {
			bits |= keyBit('#', foldName(id, c.quirks))
		}
		for cl := range ascii.Fields(p.Attr("class")) {
			bits |= keyBit('.', foldName(cl, c.quirks))
		}
		c.bits[p] = bits
	}
	return bits
}

type pageEntry struct {
	rule   PageRule
	origin Origin
}

// NewCascade returns an empty cascade.
func NewCascade() *Cascade {
	c := &Cascade{main: newRuleIndex(), before: newRuleIndex(), after: newRuleIndex()}
	sets, sibs := &classSets{}, &siblingScans{}
	for _, ix := range [3]*ruleIndex{c.main, c.before, c.after} {
		ix.sets, ix.sibs = sets, sibs
	}
	return c
}

// SetQuirks sets the document's mode, as QtWebKit applies it. In quirks
// mode class and id selectors match ASCII case-insensitively; in standards
// mode quirky declarations (see Declaration.Quirky) are dropped. A cascade
// whose mode is never set accepts quirky declarations.
func (c *Cascade) SetQuirks(quirks bool) {
	c.quirks = quirks
	c.strictValues = !quirks
	for _, ix := range [3]*ruleIndex{c.main, c.before, c.after} {
		ix.reindex(quirks)
	}
	c.main.sets.quirks = quirks
	c.reset()
}

// manyClassBytes is the length of class attribute above which class
// selectors are tested against a memoized set of the names rather than by
// scanning the attribute, which would make an element with K classes
// tested by R class rules cost K×R.
const manyClassBytes = 256

// classSets memoizes the class names of elements with long class lists.
type classSets struct {
	m      map[*dom.Node]map[string]struct{}
	quirks bool // names are stored lower-cased
}

// of returns the set of n's class names.
func (cs *classSets) of(n *dom.Node) map[string]struct{} {
	set, ok := cs.m[n]
	if !ok {
		if cs.m == nil {
			cs.m = map[*dom.Node]map[string]struct{}{}
		}
		set = map[string]struct{}{}
		for cl := range ascii.Fields(n.Attr("class")) {
			set[foldName(cl, cs.quirks)] = struct{}{}
		}
		cs.m[n] = set
	}
	return set
}

// siblingScans memoizes the result of matching the compounds left of a "~"
// combinator against an element and its earlier siblings (see
// matchCtx.siblingScan). The result does not depend on the subject, so
// each sibling is scanned once per rule instead of once per later sibling.
type siblingScans struct {
	m map[siblingScanKey]matchResult
}

type siblingScanKey struct {
	sel  *selector
	part int
	e    *dom.Node
}

func (ss *siblingScans) get(k siblingScanKey) (matchResult, bool) {
	r, ok := ss.m[k]
	return r, ok
}

func (ss *siblingScans) put(keys []siblingScanKey, r matchResult) {
	if ss.m == nil {
		ss.m = map[siblingScanKey]matchResult{}
	}
	for _, k := range keys {
		ss.m[k] = r
	}
}

// SetBaseURL sets the base against which url(...) values in inline style
// attributes are resolved.
func (c *Cascade) SetBaseURL(base string) {
	c.base = base
	c.reset()
}

// reset drops everything memoized: the results, and the per-element
// ancestor filters, class sets and sibling scans, which would otherwise pin
// every element ever computed for the life of the cascade.
func (c *Cascade) reset() {
	c.results.reset()
	c.bits = nil
	c.main.sets.m = nil
	c.main.sibs.m = nil
}

// Add appends a sheet with the given origin. The order of Add calls is the
// source order used to break specificity ties.
func (c *Cascade) Add(s *Sheet, o Origin) {
	if s == nil {
		return
	}
	for _, r := range s.rules {
		important := false
		for _, d := range r.decls {
			important = important || d.Important
		}
		for _, sel := range r.sels {
			e := &entry{sel: sel, decls: r.decls, origin: o, order: c.order, id: c.entries, important: important}
			c.entries++
			switch sel.pseudo {
			case pseudoBefore:
				c.before.add(e)
			case pseudoAfter:
				c.after.add(e)
			default:
				c.main.add(e)
			}
		}
		c.order++
	}
	for _, r := range s.Pages {
		c.pages = append(c.pages, pageEntry{r, o})
	}
	c.reset()
}

// Page returns the cascaded value of every longhand property declared by
// the @page rules that apply to a page with the given pseudo-classes
// (":first", ":left", ":right", ":blank"; none for a plain page). Rules
// rank by origin and importance, then specificity (:first and :blank above
// :left and :right above none), then source order.
func (c *Cascade) Page(pseudos ...string) map[string]string {
	out := map[string]string{}
	rank := map[string][2]int{}
	for _, e := range c.pages {
		spec := pageSpecificity[e.rule.Selector]
		if spec > 0 && !slices.Contains(pseudos, e.rule.Selector) {
			continue
		}
		for _, d := range e.rule.Decls {
			if d.Pending != nil {
				continue // var() has no element to resolve against in @page
			}
			if d.Quirky && c.strictValues {
				continue
			}
			r := [2]int{precedence(e.origin, d.Important), spec}
			if old, ok := rank[d.Name]; !ok || cmp.Or(cmp.Compare(r[0], old[0]), cmp.Compare(r[1], old[1])) >= 0 {
				out[d.Name], rank[d.Name] = d.Value.s, r
			}
		}
	}
	return out
}

// pageSpecificity ranks the page pseudo-classes, as in CSS Paged Media.
var pageSpecificity = map[string]int{":left": 1, ":right": 1, ":first": 2, ":blank": 2}

// precedence ranks an origin and importance: normal UA < user < author <
// important author < user < UA.
func precedence(o Origin, important bool) int {
	if important {
		return 5 - int(o)
	}
	return int(o)
}

// Computed is the cascaded result of an element or pseudo-element.
// Elements with the same matching rules, presentational hints and style
// attribute share one *Computed (see resultCache), so it must not be
// modified; callers may use the pointer to identify the result. The
// declarations are reachable only through methods for that reason.
type Computed struct {
	// decls maps every longhand declared for the element to its cascaded
	// value. Values are neither inherited nor resolved.
	decls map[string]Value
	// pending holds the var() declaration behind each longhand of decls
	// whose value awaits substitution (see Resolve).
	pending map[string]*VarDecl
	// LegacyDisplay is the display value that wins the cascade when the
	// modern flexbox keywords (display: flex and friends) are treated as
	// invalid, as the 2011 WebKit inside wkhtmltopdf 0.12 treats them. A
	// rule such as "display: -webkit-box; display: flex" cascades to flex
	// but leaves -webkit-box here, which is what wkhtmltopdf renders.
	LegacyDisplay string
}

// NewComputed returns a result that declares decls, with nothing pending.
func NewComputed(decls map[string]string) *Computed {
	out := &Computed{decls: make(map[string]Value, len(decls))}
	for k, v := range decls {
		out.decls[k] = ValueOf(v)
	}
	return out
}

// Get returns the cascaded value of prop as declared, without var()
// substitution; ok is false if prop is not declared. A nil result declares
// nothing.
func (c *Computed) Get(prop string) (v Value, ok bool) {
	if c == nil {
		return Value{}, false
	}
	v, ok = c.decls[prop]
	return v, ok
}

// Has reports whether prop is declared.
func (c *Computed) Has(prop string) bool {
	_, ok := c.Get(prop)
	return ok
}

// All yields every declared property and its value as Get returns it, in
// no particular order.
func (c *Computed) All() iter.Seq2[string, Value] {
	if c == nil {
		return func(func(string, Value) bool) {}
	}
	return maps.All(c.decls)
}

// Pending returns the var() declaration that prop's value comes from, or
// nil if prop is not declared or needs no substitution.
func (c *Computed) Pending(prop string) *VarDecl {
	if c == nil {
		return nil
	}
	return c.pending[prop]
}

// Compute returns the cascaded values of element n. A non-element gets an
// empty result.
func (c *Cascade) Compute(n *dom.Node) *Computed {
	if n == nil || n.Type != dom.ElementNode {
		return &Computed{}
	}
	var msBuf [32]*entry
	var keyBuf [256]byte
	ms := c.main.matches(n, c.ancestorBits(n), msBuf[:0])
	hints := presentationalHints(n)
	style := n.Attr("style")
	key := resultKey(keyBuf[:0], kindMain, ms, hints, style)
	if out, ok := c.results.get(key); ok {
		return out
	}
	var inline []Declaration
	if style != "" {
		inline = ParseDeclarations(style, c.base)
	}
	out := &Computed{decls: make(map[string]Value, declCount(ms)+len(hints)+len(inline))}
	apply(out, ms, hints, inline, c.strictValues)
	c.results.put(key, out)
	return out
}

// ComputePseudo returns the cascaded values for the ::before or ::after
// pseudo-element of n, or nil unless a matching rule sets content. As with
// Compute, the result may be shared and must not be modified.
func (c *Cascade) ComputePseudo(n *dom.Node, pseudo string) *Computed {
	if n == nil || n.Type != dom.ElementNode {
		return nil
	}
	var ix *ruleIndex
	var kind byte
	switch pseudo {
	case pseudoBefore:
		ix, kind = c.before, kindBefore
	case pseudoAfter:
		ix, kind = c.after, kindAfter
	default:
		return nil
	}
	var msBuf [8]*entry
	ms := ix.matches(n, c.ancestorBits(n), msBuf[:0])
	if len(ms) == 0 {
		return nil
	}
	var keyBuf [64]byte
	key := resultKey(keyBuf[:0], kind, ms, nil, "")
	if out, ok := c.results.get(key); ok {
		return out
	}
	out := &Computed{decls: make(map[string]Value, declCount(ms))}
	apply(out, ms, nil, nil, c.strictValues)
	if !out.Has("content") {
		out = nil
	}
	c.results.put(key, out)
	return out
}

// modernDisplay lists the display keywords old WebKit does not parse.
var modernDisplay = ascii.Words("flex inline-flex -webkit-flex -webkit-inline-flex -ms-flexbox -ms-inline-flexbox")

// setDecls writes the declarations of ds whose importance is important
// into out, also recording a display value old WebKit parses as
// LegacyDisplay. strict drops quirky declarations.
func setDecls(out *Computed, ds []Declaration, important, strict bool) {
	for _, d := range ds {
		if d.Important != important || d.Quirky && strict {
			continue
		}
		out.decls[d.Name] = d.Value
		if d.Pending == nil {
			delete(out.pending, d.Name)
			if d.Name == "display" && !modernDisplay.Has(d.Value.s) {
				out.LegacyDisplay = d.Value.s
			}
			continue
		}
		if out.pending == nil {
			out.pending = map[string]*VarDecl{}
		}
		out.pending[d.Name] = d.Pending
	}
}

// declCount is the number of declarations in ms: an upper bound on the size
// of the map they cascade into.
func declCount(ms []*entry) int {
	n := 0
	for _, e := range ms {
		n += len(e.decls)
	}
	return n
}

// apply writes declarations into out from lowest to highest precedence:
// UA, user, presentational hints (the start of the author level, as in
// WebKit and HTML), author, inline style, then !important declarations of
// author rules, inline style, user and UA.
func apply(out *Computed, ms []*entry, hints, inline []Declaration, strict bool) {
	set := func(ds []Declaration, important bool) { setDecls(out, ds, important, strict) }
	i := 0
	for ; i < len(ms) && ms[i].origin != OriginAuthor; i++ {
		set(ms[i].decls, false)
	}
	set(hints, false)
	for ; i < len(ms); i++ {
		set(ms[i].decls, false)
	}
	set(inline, false)
	for _, o := range [...]Origin{OriginAuthor, OriginUser, OriginUA} {
		for _, m := range ms {
			if m.important && m.origin == o {
				set(m.decls, true)
			}
		}
		if o == OriginAuthor {
			set(inline, true)
		}
	}
}
