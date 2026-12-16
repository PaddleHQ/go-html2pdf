package font

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// FaceRule describes a face declared by a CSS @font-face rule: the family
// it joins, the weights and style it is declared for, and the characters
// it may be used for. Several rules may declare faces of one family, for
// instance one per weight and, as Google Fonts serves them, one per subset
// of Unicode for each weight.
type FaceRule struct {
	Family string
	// MinWeight and MaxWeight are the declared font-weight (a range for a
	// variable font); 0 means 400.
	MinWeight, MaxWeight int
	Italic               bool
	// Ranges is the unicode-range: inclusive code point ranges. nil means
	// every character.
	Ranges [][2]rune

	// Local marks a rule whose src reaches local() before a usable url. As
	// in wkhtmltopdf, its family is then drawn with the installed family of
	// that name, or else the default sans-serif, and its sources are unused.
	Local bool
}

// Source supplies the font data of a face declared by AddRule.
type Source struct {
	// URL identifies the source; Collection.Pending reports it so that it
	// can be fetched ahead of time.
	URL string
	// Load returns the font data, in any format AddData accepts.
	Load func() ([]byte, error)
	// Decoded, if set, is used instead of Load: it returns the font
	// already decoded, as from a cache shared between documents.
	Decoded func() (*Decoded, error)
	// Failed, if set, is called with the reason this source gave no usable
	// font, before the next source is tried. It runs while the face loads,
	// so it must not use the collection.
	Failed func(err error)
}

// face returns the first usable face of the source's font.
func (s Source) face() (*Face, error) {
	switch {
	case s.Decoded != nil:
		d, err := s.Decoded()
		if err != nil {
			return nil, err
		}
		if d == nil || len(d.faces) == 0 {
			return nil, errNoGlyf
		}
		return d.faces[0], nil
	case s.Load != nil:
		data, err := s.Load()
		if err != nil {
			return nil, err
		}
		return decodeFace(data)
	}
	return nil, errNoSource
}

var errNoSource = errors.New("font: source has neither Load nor Decoded")

// ruleFace is a face registered for a family by a FaceRule. The rule (and
// so its unicode-range) belongs to the registration, not to the font data,
// which several rules may share: each registration decodes a Face of its
// own.
type ruleFace struct {
	rule   FaceRule
	lo, hi int       // weight range
	ranges []rr      // sorted and merged; nil means every character
	ascii  [2]uint64 // which of U+0000 to U+007F the ranges cover
	url    string    // of the first source

	once sync.Once
	// loaded is set when once has run, so that Pending and peeking finds
	// can ask without blocking on a load in progress.
	loaded  atomic.Bool
	sources []Source
	face    *Face
}

type rr struct{ lo, hi rune }

func newRuleFace(rule FaceRule) *ruleFace {
	e := &ruleFace{rule: rule, lo: rule.MinWeight, hi: rule.MaxWeight}
	if e.lo == 0 && e.hi == 0 {
		e.lo, e.hi = 400, 400
	}
	if e.hi < e.lo {
		e.lo, e.hi = e.hi, e.lo
	}
	if rule.Ranges != nil {
		e.ranges = mergeRanges(rule.Ranges)
		e.ascii = asciiCoverage(e.ranges)
	}
	return e
}

// mergeRanges returns the valid ranges sorted, with overlapping and
// adjacent ones merged. It never returns nil: no valid range covers
// nothing.
func mergeRanges(ranges [][2]rune) []rr {
	rs := make([]rr, 0, len(ranges))
	for _, r := range ranges {
		if r[0] <= r[1] {
			rs = append(rs, rr{r[0], r[1]})
		}
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].lo < rs[j].lo })
	merged := rs[:0]
	for _, r := range rs {
		if n := len(merged); n > 0 && r.lo <= merged[n-1].hi+1 {
			merged[n-1].hi = max(merged[n-1].hi, r.hi)
			continue
		}
		merged = append(merged, r)
	}
	if merged == nil {
		merged = []rr{} // ranges given, none valid: covers nothing
	}
	return merged
}

// asciiCoverage returns a bit set of the ASCII characters the ranges
// cover.
func asciiCoverage(ranges []rr) [2]uint64 {
	var ascii [2]uint64
	for _, r := range ranges {
		for c := max(r.lo, 0); c <= min(r.hi, 0x7F); c++ {
			ascii[c>>6] |= 1 << (c & 63)
		}
	}
	return ascii
}

// covers reports whether the rule's unicode-range includes r.
func (e *ruleFace) covers(r rune) bool {
	if e.ranges == nil {
		return true
	}
	if uint32(r) < 0x80 {
		return e.ascii[r>>6]&(1<<(r&63)) != 0
	}
	i := sort.Search(len(e.ranges), func(i int) bool { return e.ranges[i].hi >= r })
	return i < len(e.ranges) && e.ranges[i].lo <= r
}

// get returns the face, loading it from the first source that yields a
// usable font the first time it is asked for, or nil if none does.
func (e *ruleFace) get() *Face {
	e.once.Do(func() {
		for _, src := range e.sources {
			f, err := src.face()
			if f != nil {
				e.face = e.adopt(f)
				break
			}
			if err != nil && src.Failed != nil {
				src.Failed(err)
			}
		}
		e.sources = nil
		e.loaded.Store(true)
	})
	return e.face
}

// adopt returns a face named after the rule, as the face is known to the
// document, sharing f's font data.
func (e *ruleFace) adopt(f *Face) *Face {
	w := min(max(f.weight, e.lo), e.hi)
	if e.lo == e.hi {
		w = e.lo
	}
	return &Face{
		psName: f.psName, family: e.rule.Family, subfamily: f.subfamily,
		bold: w >= 600, italic: e.rule.Italic, weight: w, width: 5,
		colorBitmaps: f.colorBitmaps, colorLayers: f.colorLayers, std: f.std, src: f.src,
	}
}

// decodeFace returns the first usable face of a font held in memory.
func decodeFace(data []byte) (*Face, error) {
	faces, err := memoryFaces(data)
	if err != nil {
		return nil, err
	}
	usable, err := usableFaces(faces)
	if err != nil {
		return nil, err
	}
	return usable[0], nil
}

// AddRule declares a face of rule.Family the way an @font-face rule does.
// The face is loaded from the first of the sources that returns a usable
// font, lazily: only when the face is first considered for a character in
// its unicode-range (or for the family's line metrics, when its range
// includes the space), as browsers download web fonts. Sources are loaded
// at most once, possibly from another goroutine using the collection.
//
// For the characters they cover, faces declared later take precedence over
// earlier ones with the same style, as in CSS.
func (c *Collection) AddRule(rule FaceRule, sources ...Source) {
	e := newRuleFace(rule)
	e.sources = sources
	if len(sources) > 0 {
		e.url = sources[0].URL
	}
	c.addRule(e)
}

// addRuleFace declares an already loaded face for a rule.
func (c *Collection) addRuleFace(rule FaceRule, f *Face) {
	e := newRuleFace(rule)
	e.once.Do(func() {
		e.face = e.adopt(f)
		e.loaded.Store(true)
	})
	c.addRule(e)
}

func (c *Collection) addRule(e *ruleFace) {
	key := strings.ToLower(e.rule.Family)
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.rule.Local {
		c.addLocal(key)
		return
	}
	if c.rules == nil {
		c.rules = map[string][]*ruleFace{}
	}
	if _, ok := c.rules[key]; !ok {
		c.ruleFamilies = append(c.ruleFamilies, key)
	}
	c.rules[key] = append(c.rules[key], e)
	c.reset()
}

// addLocal records a family declared by a Local rule; c.mu must be held.
func (c *Collection) addLocal(key string) {
	if c.local[key] {
		return
	}
	if c.local == nil {
		c.local = map[string]bool{}
	}
	c.local[key] = true
	c.reset()
}

// reset drops the cached decisions after the set of fonts changed; c.mu
// must be held.
func (c *Collection) reset() {
	c.gen++
	c.fallbacks = nil
	c.cands = nil
}

// cand is a face that may draw text in a family: an installed or added
// face, or a face declared by a rule.
type cand struct {
	f    *Face
	rule *ruleFace
}

func (k cand) covers(r rune) bool { return k.rule == nil || k.rule.covers(r) }

func (k cand) face() *Face {
	if k.rule != nil {
		return k.rule.get()
	}
	if k.f.usable() {
		return k.f
	}
	return nil
}

// firstLoaded returns the face of the first of cands that loads, or nil.
func firstLoaded(cands []cand) *Face {
	for _, k := range cands {
		if f := k.face(); f != nil {
			return f
		}
	}
	return nil
}

type candKey struct {
	name   string
	weight int
	italic bool
}

// candidates returns the faces of one family name of a font-family list
// (lower case) in order of preference for the style: the faces declared
// for it by rules or, without any, the added or installed faces of the
// family (or of the first family a generic name or alias group resolves
// to). The slice must not be modified.
func (c *Collection) candidates(name string, weight int, italic bool) []cand {
	k := candKey{name, weight, italic}
	c.mu.RLock()
	cs, ok := c.cands[k]
	rules := c.rules[name]
	local := c.local[name]
	gen := c.gen
	c.mu.RUnlock()
	if ok {
		return cs
	}
	switch {
	case len(rules) > 0:
		cs = rankRules(rules, weight, italic)
	case local:
		if cs = c.installed(name, weight, italic); cs == nil {
			cs = c.installedIn(defaultFamilies, weight, italic)
		}
	default:
		cs = c.installed(name, weight, italic)
	}
	c.storeCands(k, cs, gen)
	return cs
}

// storeCands caches a decision unless the set of fonts changed since gen was
// read.
func (c *Collection) storeCands(k candKey, cs []cand, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	if c.cands == nil {
		c.cands = map[candKey][]cand{}
	}
	c.cands[k] = cs
}

// installed returns the added or system faces for a family name, by style:
// those of the family a generic name stands for, or else of the first
// installed metric-compatible alias.
func (c *Collection) installed(name string, weight int, italic bool) []cand {
	if g, ok := genericFamilies[name]; ok {
		name = g
	}
	names := []string{name}
	if g := aliasesOf(name); g != nil {
		names = append(names, g...)
	}
	return c.installedIn(names, weight, italic)
}

// installedIn returns the added or system faces, by style, of the first of
// the families that has any.
func (c *Collection) installedIn(names []string, weight int, italic bool) []cand {
	for _, n := range names {
		faces := byStyle(c.lookup(n), weight, italic)
		var cs []cand
		for _, f := range faces {
			if f.usable() {
				cs = append(cs, cand{f: f})
			}
		}
		if len(cs) > 0 {
			return cs
		}
	}
	return nil
}

// rankRules orders a family's rule faces as CSS font matching prefers
// them: the requested style first, then by the CSS weight matching order,
// and among faces with the same descriptors the last declared first.
func rankRules(rules []*ruleFace, weight int, italic bool) []cand {
	type ranked struct {
		e          *ruleFace
		style, wd  int
		declaredAt int
	}
	rs := make([]ranked, len(rules))
	for i, e := range rules {
		s := 0
		if e.rule.Italic != italic {
			s = 1
		}
		rs[i] = ranked{e, s, weightDistance(e.lo, e.hi, weight), i}
	}
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		if a.style != b.style {
			return a.style < b.style
		}
		if a.wd != b.wd {
			return a.wd < b.wd
		}
		return a.declaredAt > b.declaredAt
	})
	cs := make([]cand, len(rs))
	for i, r := range rs {
		cs[i] = cand{rule: r.e}
	}
	return cs
}

// weightDistance ranks a face declared for weights lo to hi for a request
// of weight w by the CSS Fonts weight matching rules (lower is better): a
// face covering w is best; for w from 400 to 500, heavier weights up to 500
// come next, then lighter ones, then heavier ones; below 400, lighter
// weights before heavier ones; above 500, heavier before lighter.
func weightDistance(lo, hi, w int) int {
	switch {
	case lo <= w && w <= hi:
		return 0
	case w >= 400 && w <= 500:
		return normalWeightDistance(lo, hi, w)
	case w < 400:
		if hi < w {
			return w - hi
		}
		return 1000 + lo - w
	default:
		if lo > w {
			return lo - w
		}
		return 1000 + w - hi
	}
}

// normalWeightDistance is weightDistance for a request of weight w from
// 400 to 500 that the face does not cover: heavier weights up to 500 come
// first, then lighter ones, then heavier ones.
func normalWeightDistance(lo, hi, w int) int {
	switch {
	case lo > w && lo <= 500:
		return lo - w
	case hi < w:
		return 1000 + w - hi
	default:
		return 2000 + lo - w
	}
}

// Selection chooses the faces that draw text for one CSS font-family list
// in one style. It is not safe for concurrent use.
type Selection struct {
	c        *Collection
	families []string // lower case, trimmed, without empty names
	weight   int
	italic   bool

	primary *Face
	// first is set when no face precedes primary in the order FaceFor
	// tries faces, so that primary draws every character it covers.
	first bool
	prule *ruleFace // the rule that declared primary, if it has a unicode-range
	// ascii has a bit set for each ASCII character that primary draws,
	// decided once (see FaceFor).
	ascii    [2]uint64
	fallback map[rune]*Face
	emoji    map[[2]rune]*Face // see EmojiFaceFor
}

// Select returns the selection for a CSS font-family list (in priority
// order, case-insensitive, generic names allowed), a weight from 1 to 1000
// (400 normal, 700 bold) and a style.
func (c *Collection) Select(families []string, weight int, italic bool) *Selection {
	s := &Selection{c: c, weight: weight, italic: italic}
	s.families = normalizeFamilies(families)
	s.primary, s.prule, s.first = c.primary(s.families, weight, italic)
	if s.prule != nil && s.prule.ranges == nil {
		s.prule = nil
	}
	if s.first {
		s.setASCII()
	}
	return s
}

// normalizeFamilies returns the family names in lower case and trimmed,
// without empty ones.
func normalizeFamilies(families []string) []string {
	var names []string
	for _, name := range families {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// setASCII decides which ASCII characters primary draws (see FaceFor).
func (s *Selection) setASCII() {
	all := s.prule == nil && (s.primary.IsStandard() ||
		len(s.families) == 1 && len(s.c.candidates(s.families[0], s.weight, s.italic)) == 1)
	for r := range rune(0x80) {
		if all || s.coveredByPrimary(r) {
			s.ascii[r>>6] |= 1 << (r & 63)
		}
	}
}

// coveredByPrimary reports whether primary's unicode-range includes r and
// it has a glyph for it.
func (s *Selection) coveredByPrimary(r rune) bool {
	return (s.prule == nil || s.prule.covers(r)) && s.primary.Has(r)
}

// Weight returns the requested weight.
func (s *Selection) Weight() int { return s.weight }

// Italic reports whether italic was requested.
func (s *Selection) Italic() bool { return s.italic }

// Primary returns the first available font: the face that would draw a
// space, whose metrics set the line height. It is never nil.
func (s *Selection) Primary() *Face { return s.primary }

// FaceFor returns the face that draws r: the first face, through the
// font-family list, whose unicode-range includes r and that has a glyph
// for it, trying each family's faces in order of preference for the
// style; failing those, the primary face if it has the glyph (a default
// font, when no family of the list is available), then another font that
// has it (see Collection.Fallback). It returns nil when no available font
// has one.
//
// As a shortcut, ASCII is drawn in the primary face without checking
// for glyphs when it is a standard font, or the only face of the only
// family of the list, with no unicode-range: fonts almost always cover
// ASCII, and one that does not draws it as .notdef.
func (s *Selection) FaceFor(r rune) *Face {
	if uint32(r) < 0x80 {
		if s.ascii[r>>6]&(1<<(r&63)) != 0 {
			return s.primary
		}
	} else if s.first && s.coveredByPrimary(r) {
		return s.primary
	}
	if f, ok := s.fallback[r]; ok {
		return f
	}
	f, _ := s.c.find(s.families, s.weight, s.italic, r, false)
	if f == nil && s.coveredByPrimary(r) {
		f = s.primary
	}
	if f == nil {
		f = s.c.Fallback(r, s.weight, s.italic)
	}
	if s.fallback == nil {
		s.fallback = map[rune]*Face{}
	}
	s.fallback[r] = f
	return f
}

// EmojiFaceFor is FaceFor for r drawn as an emoji (see EmojiPresentation),
// followed by next: a family the list names still wins if it has the
// glyphs of both when next continues the sequence, as a browser picks a
// font for the whole cluster, but a generic family does not, as its fonts
// draw emoji as text. Fallback prefers color fonts (see
// Collection.EmojiFallback) before falling back as FaceFor does.
func (s *Selection) EmojiFaceFor(r, next rune) *Face {
	if !EmojiContinues(r, next) {
		next = 0
	}
	key := [2]rune{r, next}
	if f, ok := s.emoji[key]; ok {
		return f
	}
	f := s.namedEmojiFace(r, next)
	if f == nil {
		f = s.c.EmojiFallback(r, s.weight, s.italic)
	}
	if f == nil {
		f = s.FaceFor(r)
	}
	if s.emoji == nil {
		s.emoji = map[[2]rune]*Face{}
	}
	s.emoji[key] = f
	return f
}

// namedEmojiFace returns the face of the first family the list names, not a
// generic one, that draws r and covers next (see EmojiFaceFor), or nil.
func (s *Selection) namedEmojiFace(r, next rune) *Face {
	for _, name := range s.families {
		if _, generic := genericFamilies[name]; generic {
			continue
		}
		f, _ := s.c.find([]string{name}, s.weight, s.italic, r, false)
		if f != nil && (next == 0 || f.Has(next) || f.colorLayers && EmojiJoiner(next)) {
			return f
		}
	}
	return nil
}

// primary returns the first available font for a family list: the first
// face whose unicode-range includes the space and that loads, as CSS
// defines it, and the rule that declared it. Without one it falls back to
// the default sans-serif family, then to a standard font. first reports
// whether no face of the list was passed over to find it.
func (c *Collection) primary(families []string, weight int, italic bool) (f *Face, rule *ruleFace, first bool) {
	std := ""
	first = true
	for _, name := range families {
		cs := c.candidates(name, weight, italic)
		for _, k := range cs {
			if k.covers(' ') {
				if f := k.face(); f != nil {
					return f, k.rule, first
				}
			}
			first = false
		}
		if len(cs) == 0 && c.standardFamily(name) != "" {
			first = false // find tries the standard font it stands for
		}
		if std == "" {
			std = c.standardFamily(name)
		}
	}
	return c.defaultPrimary(std, weight, italic), nil, first
}

// defaultPrimary returns the face that draws a family list none of whose
// families is available, as QtWebKit chooses it: the standard family
// (Times, or an alias), else Qt's default font (see defaultFamilies), or
// else the standard font std (Helvetica if none).
func (c *Collection) defaultPrimary(std string, weight int, italic bool) *Face {
	if f := firstLoaded(c.installed(familyTimes, weight, italic)); f != nil {
		return f
	}
	if f := firstLoaded(c.installedIn(defaultFamilies, weight, italic)); f != nil {
		return f
	}
	if std == "" {
		std = stdHelvetica
	}
	return standardFor(std, weight >= 600, italic)
}

// find returns the first face of the family list that covers r and has a
// glyph for it, or nil. A family with no faces stands for the standard font
// that suits it. With peek, the search stops at the first rule face it would
// have to load and returns that rule instead of loading it.
func (c *Collection) find(families []string, weight int, italic bool, r rune, peek bool) (*Face, *ruleFace) {
	for _, name := range families {
		cs := c.candidates(name, weight, italic)
		if f, e := findIn(cs, r, peek); f != nil || e != nil {
			return f, e
		}
		if len(cs) == 0 {
			if f := standIn(c.standardFamily(name), weight, italic, r); f != nil {
				return f, nil
			}
		}
	}
	return nil, nil
}

// findIn is find for the candidates of one family name.
func findIn(cs []cand, r rune, peek bool) (*Face, *ruleFace) {
	for _, k := range cs {
		if !k.covers(r) {
			continue
		}
		if peek && k.rule != nil && !k.rule.loaded.Load() {
			return nil, k.rule
		}
		if f := k.face(); f != nil && f.Has(r) {
			return f, nil
		}
	}
	return nil, nil
}

// standIn returns the standard font std an absent family stands for, if it
// has a glyph for r.
func standIn(std string, weight int, italic bool, r rune) *Face {
	if std == "" {
		return nil
	}
	if f := standardFor(std, weight >= 600, italic); f.Has(r) {
		return f
	}
	return nil
}

// standardFamily is standardFamilyFor, with Helvetica, the default sans-serif,
// for a family declared Local. Standard fonts stand in for absent families
// only in a collection with no installed or added faces: with installed
// fonts, an absent family is passed over, as QtWebKit does.
func (c *Collection) standardFamily(name string) string {
	if c.hasInstalled() {
		return ""
	}
	if std := standardFamilyFor(name); std != "" {
		return std
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.local[name] {
		return stdHelvetica
	}
	return ""
}

// hasInstalled reports whether the collection has added or system faces.
func (c *Collection) hasInstalled() bool {
	c.mu.RLock()
	n := len(c.added.faces)
	c.mu.RUnlock()
	return n > 0 || c.system != nil && len(c.system().faces) > 0
}

// Pending returns the URLs of the first sources of the faces declared by
// AddRule, not loaded yet, that drawing the characters of text in the
// font-family list and style would load: for each character, the first
// face in the order FaceFor tries them whose unicode-range includes it,
// assuming that face has the glyph; and the face that would be the first
// available font. Fetching them ahead of time, together, saves a fetch
// per face during layout.
func (c *Collection) Pending(families []string, weight int, italic bool, text string) []string {
	names := normalizeFamilies(families)
	var out []string
	seen := map[*ruleFace]bool{}
	visit := func(r rune) {
		if e := c.pendingRule(names, weight, italic, r); e != nil && !seen[e] {
			seen[e] = true
			if e.url != "" {
				out = append(out, e.url)
			}
		}
	}
	visit(' ')
	var done runeSet
	done.add(' ')
	for _, r := range text {
		if done.add(r) {
			visit(r)
		}
	}
	return out
}

// runeSet is a set of runes, with a bit set for ASCII.
type runeSet struct {
	ascii [2]uint64
	other map[rune]bool
}

// add adds r to the set, reporting whether it was not in it yet.
func (s *runeSet) add(r rune) bool {
	if uint32(r) < 0x80 {
		if s.ascii[r>>6]&(1<<(r&63)) != 0 {
			return false
		}
		s.ascii[r>>6] |= 1 << (r & 63)
		return true
	}
	if s.other[r] {
		return false
	}
	if s.other == nil {
		s.other = map[rune]bool{}
	}
	s.other[r] = true
	return true
}

// pendingRule returns the rule face, not loaded yet, that drawing r in the
// family list would load, or nil if r is drawn by a loaded face first.
func (c *Collection) pendingRule(names []string, weight int, italic bool, r rune) *ruleFace {
	if r != ' ' {
		if f, e := c.find(names, weight, italic, r, true); f != nil || e != nil {
			return e
		}
		return c.pendingFallbackRule(r, weight, italic)
	}
	for _, name := range names {
		for _, k := range c.candidates(name, weight, italic) {
			if !k.covers(r) {
				continue
			}
			if k.rule == nil || k.rule.loaded.Load() {
				if k.face() != nil {
					return nil
				}
				continue
			}
			return k.rule
		}
	}
	return nil
}

// pendingFallbackRule is pendingRule for a character the family list lacks:
// the rule face of any family that findFallback would load for it.
func (c *Collection) pendingFallbackRule(r rune, weight int, italic bool) *ruleFace {
	c.mu.RLock()
	addedFamilies := slices.Clone(c.added.families)
	ruleFamilies := slices.Clone(c.ruleFamilies)
	c.mu.RUnlock()
	if c.addedFallback(addedFamilies, r, weight, italic) != nil {
		return nil
	}
	for _, fam := range ruleFamilies {
		if f, e := findIn(c.candidates(fam, weight, italic), r, true); f != nil || e != nil {
			return e
		}
	}
	return nil
}
