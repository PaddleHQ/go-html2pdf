// Package bidi implements the Unicode Bidirectional Algorithm (UAX #9) and
// a simple Arabic contextual shaper for renderers without OpenType shaping.
package bidi

//go:generate go run gen.go -o tables.go

import (
	"slices"
	"unicode/utf8"
)

// Direction is a paragraph base direction.
type Direction int8

// Paragraph base directions: left-to-right and right-to-left.
const (
	LTR Direction = 0
	RTL Direction = 1
)

// auto detects the direction from the first strong character (rules P2 and
// P3). Callers set the direction from CSS; the conformance tests need P2/P3.
const auto Direction = -1

// Paragraph is the extent and resolved level of one paragraph of the text
// passed to Levels.
type Paragraph struct {
	End   int // index one past the paragraph's last rune, including its separator
	Level uint8
}

// class is a Bidi_Class property value.
type class uint8

const (
	clL class = iota
	clR
	clAL
	clEN
	clES
	clET
	clAN
	clCS
	clNSM
	clBN
	clB
	clS
	clWS
	clON
	clLRE
	clLRO
	clRLE
	clRLO
	clPDF
	clLRI
	clRLI
	clFSI
	clPDI
)

const (
	maskInitiator = 1<<clLRI | 1<<clRLI | 1<<clFSI
	maskIsolate   = maskInitiator | 1<<clPDI
	maskEmbedding = 1<<clLRE | 1<<clRLE | 1<<clLRO | 1<<clRLO
	// maskRemoved is the set of classes removed by rule X9.
	maskRemoved = maskEmbedding | 1<<clPDF | 1<<clBN
	// maskNeutral is the set NI used by rules N1 and N2.
	maskNeutral = 1<<clB | 1<<clS | 1<<clWS | 1<<clON | maskIsolate
	// maskRTL is the set of classes that can produce a non-zero level in a
	// left-to-right paragraph.
	maskRTL = 1<<clR | 1<<clAL | 1<<clAN | maskEmbedding | 1<<clPDF | maskIsolate
)

func (c class) in(mask uint32) bool { return mask>>c&1 != 0 }

type classRange struct {
	lo, hi rune
	c      class
}

type bracket struct {
	r, pair rune
	open    bool
}

func classOf(r rune) class {
	if uint32(r) < uint32(len(latin1Class)) {
		return latin1Class[r]
	}
	i, j := 0, len(classRanges)
	for i < j {
		h := int(uint(i+j) >> 1)
		if classRanges[h].hi < r {
			i = h + 1
		} else {
			j = h
		}
	}
	if i < len(classRanges) && classRanges[i].lo <= r {
		return classRanges[i].c
	}
	return clL
}

// HasRTL reports whether s contains any character that can make text flow
// right-to-left (bidi classes R, AL, AN, or explicit directional
// formatting characters).
func HasRTL(s string) bool {
	for i := 0; i < len(s); i++ {
		// Every such character is at or above U+0590, whose UTF-8 encoding
		// starts with 0xD6.
		if s[i] < 0xD6 {
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if classOf(r).in(maskRTL) {
			return true
		}
		i += size - 1
	}
	return false
}

// Levels runs the Unicode Bidirectional Algorithm (UAX #9) on logical-order
// text and returns the resolved embedding level of every rune (after rules
// P2–P3, X1–X10, W1–W7, N0–N2, I1–I2) plus the paragraphs. base auto applies
// P2/P3 (first strong character, default LTR). Line-dependent rules (L1, L2)
// are not applied; see LineLevels and VisualOrder.
// Runes removed by X9 (explicit formatting chars, BN) get the level of the
// preceding rune (or the paragraph level) so that len(levels)==len(text).
//
// Text is split after each paragraph separator (class B) and every paragraph
// is resolved on its own with the same base. paras always holds at least one
// entry, in order, and the last one ends at len(text).
func Levels(text []rune, base Direction) (levels []uint8, paras []Paragraph) {
	levels = make([]uint8, len(text))
	classes := make([]class, len(text))
	var seen uint32
	for i, r := range text {
		c := classOf(r)
		classes[i] = c
		seen |= 1 << c
	}
	if base != RTL && seen&(maskRTL|1<<clB) == 0 {
		return levels, []Paragraph{{End: len(text)}}
	}

	var rs resolver
	for start := 0; start < len(text); {
		end := len(text)
		if seen&(1<<clB) != 0 {
			if i := slices.Index(classes[start:], clB); i >= 0 {
				end = start + i + 1
			}
		}
		lvl := rs.resolve(text[start:end], classes[start:end], levels[start:end], base)
		paras = append(paras, Paragraph{End: end, Level: lvl})
		start = end
	}
	if len(paras) == 0 {
		paras = []Paragraph{{Level: 1}}
	}
	return levels, paras
}

const (
	maxDepth        = 125
	maxBracketDepth = 63
)

type levelRun struct {
	start, end int32 // positions in resolver.order
	level      uint8
}

type bracketPair struct{ open, close int32 }

// resolver holds the state for one paragraph and the scratch buffers shared
// between paragraphs.
type resolver struct {
	text   []rune
	orig   []class // classes as looked up
	cls    []class // classes after the explicit rules X1–X8
	levels []uint8
	level  uint8   // paragraph embedding level
	match  []int32 // BD9: matching PDI of an initiator and vice versa, or -1

	order []int32 // indices of the runes not removed by X9
	runs  []levelRun
	seq   []int32 // indices of the current multi-run isolating run sequence
	sc    []class // classes of the current isolating run sequence
	pairs []bracketPair
	stack []int32
}

func (rs *resolver) resolve(text []rune, orig []class, levels []uint8, base Direction) uint8 {
	rs.text, rs.orig, rs.levels = text, orig, levels
	var seen uint32
	for _, c := range orig {
		seen |= 1 << c
	}

	rs.match = rs.match[:0]
	if seen&maskInitiator != 0 {
		rs.matchIsolates()
	}

	rs.level = rs.paragraphLevel(base)
	if rs.level == 0 && seen&maskRTL == 0 {
		return 0
	}

	rs.cls = append(rs.cls[:0], orig...)
	rs.explicit()
	rs.findRuns()
	rs.resolveSequences()

	if seen&maskRemoved != 0 {
		rs.levelRemoved()
	}
	return rs.level
}

// paragraphLevel returns the paragraph embedding level for base, applying
// P2 and P3 when base is auto.
func (rs *resolver) paragraphLevel(base Direction) uint8 {
	switch base {
	case LTR:
		return 0
	case RTL:
		return 1
	default:
		if rs.firstStrong(0, len(rs.orig)) == clR {
			return 1
		}
		return 0
	}
}

// levelRemoved gives every rune removed by X9 the level of the preceding
// rune, or the paragraph level.
func (rs *resolver) levelRemoved() {
	prev := rs.level
	for i, c := range rs.orig {
		if c.in(maskRemoved) {
			rs.levels[i] = prev
		} else {
			prev = rs.levels[i]
		}
	}
}

// matchIsolates pairs isolate initiators with their PDIs (BD9).
func (rs *resolver) matchIsolates() {
	rs.match = slices.Grow(rs.match[:0], len(rs.orig))[:len(rs.orig)]
	stack := rs.stack[:0]
	for i, c := range rs.orig {
		rs.match[i] = -1
		switch {
		case c.in(maskInitiator):
			stack = append(stack, int32(i))
		case c == clPDI && len(stack) > 0:
			open := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			rs.match[open] = int32(i)
			rs.match[i] = open
		}
	}
	rs.stack = stack
}

func (rs *resolver) matching(i int32) int32 {
	if len(rs.match) == 0 {
		return -1
	}
	return rs.match[i]
}

// firstStrong applies P2 to orig[from:to]: it returns clL or clR for the
// first strong character outside any isolate, or clON if there is none.
func (rs *resolver) firstStrong(from, to int) class {
	for i := from; i < to; i++ {
		switch c := rs.orig[i]; c {
		case clL:
			return clL
		case clR, clAL:
			return clR
		case clLRI, clRLI, clFSI:
			m := rs.match[i]
			if m < 0 {
				return clON
			}
			i = int(m)
		default:
		}
	}
	return clON
}

// explicitStatus is an entry of the directional status stack of rule X1.
type explicitStatus struct {
	level    uint8
	override class // clON when neutral
	isolate  bool
}

// explicitStack is the directional status stack together with the overflow
// and valid isolate counters of rule X1.
type explicitStack struct {
	stack                                            [maxDepth + 2]explicitStatus
	sp                                               int
	overflowIsolate, overflowEmbedding, validIsolate int
}

// canPush reports whether an entry of the given level fits (X2-X5c).
func (st *explicitStack) canPush(next uint8) bool {
	return next <= maxDepth && st.overflowIsolate == 0 && st.overflowEmbedding == 0
}

func (st *explicitStack) push(level uint8, override class, isolate bool) {
	st.sp++
	st.stack[st.sp] = explicitStatus{level, override, isolate}
}

// overrideOf returns the directional override an embedding or override
// initiator starts.
func overrideOf(c class) class {
	switch c {
	case clRLO:
		return clR
	case clLRO:
		return clL
	default:
		return clON
	}
}

// embedding applies rules X2-X5 to an embedding or override initiator.
func (st *explicitStack) embedding(c class, top *explicitStatus) {
	next := nextLevel(top.level, c == clRLE || c == clRLO)
	switch {
	case st.canPush(next):
		st.push(next, overrideOf(c), false)
	case st.overflowIsolate == 0:
		st.overflowEmbedding++
	}
}

// isolate applies rules X5a-X5c to an isolate initiator whose direction is rtl.
func (st *explicitStack) isolate(rtl bool, top *explicitStatus) {
	next := nextLevel(top.level, rtl)
	if st.canPush(next) {
		st.validIsolate++
		st.push(next, clON, true)
	} else {
		st.overflowIsolate++
	}
}

// pdi applies rule X6a to a PDI.
func (st *explicitStack) pdi() {
	switch {
	case st.overflowIsolate > 0:
		st.overflowIsolate--
	case st.validIsolate > 0:
		st.overflowEmbedding = 0
		for !st.stack[st.sp].isolate {
			st.sp--
		}
		st.sp--
		st.validIsolate--
	}
}

// pdf applies rule X7 to a PDF.
func (st *explicitStack) pdf(top *explicitStatus) {
	switch {
	case st.overflowIsolate > 0:
		// Inside an overflow isolate: ignored.
	case st.overflowEmbedding > 0:
		st.overflowEmbedding--
	case !top.isolate && st.sp > 0:
		st.sp--
	}
}

// applyOverride gives rune i the class of the directional override, if any.
func (rs *resolver) applyOverride(i int, top *explicitStatus) {
	if top.override != clON {
		rs.cls[i] = top.override
	}
}

// isolateRTL reports whether the isolate initiator c at i is right-to-left;
// a first-strong isolate looks for its direction (X5c).
func (rs *resolver) isolateRTL(i int, c class) bool {
	if c != clFSI {
		return c == clRLI
	}
	end := int(rs.match[i])
	if end < 0 {
		end = len(rs.orig)
	}
	return rs.firstStrong(i+1, end) == clR
}

// explicit applies rules X1–X8, assigning explicit levels and overrides.
func (rs *resolver) explicit() {
	var st explicitStack
	st.stack[0] = explicitStatus{rs.level, clON, false}

	for i, c := range rs.orig {
		top := &st.stack[st.sp]
		rs.levels[i] = top.level
		switch c {
		case clRLE, clLRE, clRLO, clLRO:
			st.embedding(c, top)
		case clRLI, clLRI, clFSI:
			rs.applyOverride(i, top)
			st.isolate(rs.isolateRTL(i, c), top)
		case clPDI:
			st.pdi()
			top = &st.stack[st.sp]
			rs.levels[i] = top.level
			rs.applyOverride(i, top)
		case clPDF:
			st.pdf(top)
		case clB:
			rs.levels[i] = rs.level
		case clBN:
		default:
			rs.applyOverride(i, top)
		}
	}
}

// nextLevel returns the least odd (rtl) or even level greater than level.
func nextLevel(level uint8, rtl bool) uint8 {
	if rtl {
		return (level + 1) | 1
	}
	return (level + 2) &^ 1
}

// findRuns computes the level runs (BD7) over the runes that survive X9.
func (rs *resolver) findRuns() {
	rs.order = rs.order[:0]
	rs.runs = rs.runs[:0]
	for i, c := range rs.orig {
		if c.in(maskRemoved) {
			continue
		}
		pos := int32(len(rs.order))
		rs.order = append(rs.order, int32(i))
		if n := len(rs.runs); n > 0 && rs.runs[n-1].level == rs.levels[i] {
			rs.runs[n-1].end = pos + 1
		} else {
			rs.runs = append(rs.runs, levelRun{pos, pos + 1, rs.levels[i]})
		}
	}
}

// runStartsAtPDI maps the first rune of every level run that starts with a
// matched PDI to the index of that run.
func (rs *resolver) runStartsAtPDI() map[int32]int {
	// Without matched isolates every level run is a sequence of its own.
	if len(rs.match) == 0 {
		return nil
	}
	runAt := make(map[int32]int)
	for k, run := range rs.runs {
		if first := rs.order[run.start]; rs.orig[first] == clPDI && rs.match[first] >= 0 {
			runAt[first] = k
		}
	}
	return runAt
}

// resolveSequences forms the isolating run sequences (BD13, X10) and
// resolves each of them.
func (rs *resolver) resolveSequences() {
	if cap(rs.sc) < len(rs.order) {
		rs.sc = make([]class, len(rs.order))
	}

	runAt := rs.runStartsAtPDI()

	for k, run := range rs.runs {
		first := rs.order[run.start]
		if rs.orig[first] == clPDI && rs.matching(first) >= 0 {
			if _, ok := runAt[first]; ok {
				continue // continues the sequence of its initiator
			}
		}

		prev := rs.level
		if k > 0 {
			prev = rs.runs[k-1].level
		}
		sos := dirOf(max(prev, run.level))

		idx, last := rs.chainRuns(k, runAt)

		next := rs.level
		if tail := idx[len(idx)-1]; last+1 < len(rs.runs) && !rs.orig[tail].in(maskInitiator) {
			next = rs.runs[last+1].level
		}
		eos := dirOf(max(next, run.level))

		rs.resolveSequence(idx, run.level, sos, eos)
	}
}

// chainRuns returns the runes of the isolating run sequence that starts with
// level run k, and the index of its last level run. A sequence of more than
// one run is collected in rs.seq.
func (rs *resolver) chainRuns(k int, runAt map[int32]int) (idx []int32, last int) {
	run := rs.runs[k]
	idx = rs.order[run.start:run.end]
	last = k
	for chained := false; ; {
		tail := rs.order[rs.runs[last].end-1]
		if !rs.orig[tail].in(maskInitiator) || rs.matching(tail) < 0 {
			break
		}
		next, ok := runAt[rs.match[tail]]
		if !ok {
			break
		}
		if !chained {
			chained = true
			rs.seq = append(rs.seq[:0], idx...)
		}
		last = next
		rs.seq = append(rs.seq, rs.order[rs.runs[next].start:rs.runs[next].end]...)
		idx = rs.seq
	}
	return idx, last
}

func dirOf(level uint8) class {
	if level&1 != 0 {
		return clR
	}
	return clL
}

// resolveSequence applies W1–W7, N0–N2 and I1–I2 to one isolating run
// sequence made of the runes at idx.
func (rs *resolver) resolveSequence(idx []int32, level uint8, sos, eos class) {
	sc := rs.sc[:len(idx)]
	var seen uint32
	for k, i := range idx {
		c := rs.cls[i]
		sc[k] = c
		seen |= 1 << c
	}
	embed := dirOf(level)

	// A sequence of nothing but characters of the embedding direction needs
	// no resolution at all.
	if seen == 1<<embed {
		return
	}

	resolveWeak(sc, seen, sos)

	if seen&(1<<clON) != 0 {
		rs.resolveBrackets(idx, sc, embed, sos)
	}

	resolveNeutrals(sc, embed, sos, eos)
	rs.resolveImplicit(idx, sc, level)
}

// resolveWeak applies rules W1–W7 to sc, whose classes together are seen.
func resolveWeak(sc []class, seen uint32, sos class) {
	if seen&(1<<clNSM) != 0 {
		weakW1(sc, sos)
	}
	if seen&(1<<clAL) != 0 {
		weakW2W3(sc, sos)
	}
	if seen&(1<<clES|1<<clCS|1<<clET) != 0 {
		weakW4(sc)
		weakW5W6(sc)
	}
	if seen&(1<<clEN) != 0 {
		weakW7(sc, sos)
	}
}

// weakW1 gives a nonspacing mark the class of the previous character.
func weakW1(sc []class, sos class) {
	prev := sos
	for k, c := range sc {
		if c == clNSM {
			if prev.in(maskIsolate) {
				sc[k] = clON
			} else {
				sc[k] = prev
			}
		}
		prev = sc[k]
	}
}

// weakW2W3 turns European numbers after Arabic letters into Arabic numbers
// and the letters themselves into R.
func weakW2W3(sc []class, sos class) {
	strong := sos
	for k, c := range sc {
		switch c {
		case clL, clR:
			strong = c
		case clAL:
			strong = clAL
			sc[k] = clR
		case clEN:
			if strong == clAL {
				sc[k] = clAN
			}
		default:
		}
	}
}

// weakW4 lets a single separator between two numbers of one kind join them.
func weakW4(sc []class) {
	for k := 1; k < len(sc)-1; k++ {
		switch sc[k] {
		case clES:
			if sc[k-1] == clEN && sc[k+1] == clEN {
				sc[k] = clEN
			}
		case clCS:
			if p := sc[k-1]; (p == clEN || p == clAN) && sc[k+1] == p {
				sc[k] = p
			}
		default:
		}
	}
}

// weakW5W6 lets terminators next to a European number join it and turns the
// remaining separators and terminators into neutrals.
func weakW5W6(sc []class) {
	for k := 0; k < len(sc); k++ {
		switch sc[k] {
		case clET:
			end, to := terminatorRun(sc, k)
			for ; k < end; k++ {
				sc[k] = to
			}
			k--
		case clES, clCS:
			sc[k] = clON
		default:
		}
	}
}

// terminatorRun returns the end of the run of terminators starting at k and
// the class it becomes under rules W5 and W6.
func terminatorRun(sc []class, k int) (end int, to class) {
	end = k + 1
	for end < len(sc) && sc[end] == clET {
		end++
	}
	if (k > 0 && sc[k-1] == clEN) || (end < len(sc) && sc[end] == clEN) {
		return end, clEN
	}
	return end, clON
}

// weakW7 turns European numbers in a left-to-right context into L.
func weakW7(sc []class, sos class) {
	strong := sos
	for k, c := range sc {
		switch c {
		case clL, clR:
			strong = c
		case clEN:
			if strong == clL {
				sc[k] = clL
			}
		default:
		}
	}
}

// resolveNeutrals applies rules N1 and N2.
func resolveNeutrals(sc []class, embed, sos, eos class) {
	for k := 0; k < len(sc); k++ {
		if !sc[k].in(maskNeutral) {
			continue
		}
		start := k
		for k < len(sc) && sc[k].in(maskNeutral) {
			k++
		}
		lead, trail := sos, eos
		if start > 0 {
			lead = strongOf(sc[start-1])
		}
		if k < len(sc) {
			trail = strongOf(sc[k])
		}
		dir := embed
		if lead == trail {
			dir = lead
		}
		for j := start; j < k; j++ {
			sc[j] = dir
		}
	}
}

// resolveImplicit applies rules I1 and I2.
func (rs *resolver) resolveImplicit(idx []int32, sc []class, level uint8) {
	if level&1 == 0 { // I1
		for k, i := range idx {
			switch sc[k] {
			case clR:
				rs.levels[i] = level + 1
			case clAN, clEN:
				rs.levels[i] = level + 2
			default:
			}
		}
	} else { // I2
		for k, i := range idx {
			if sc[k] != clR {
				rs.levels[i] = level + 1
			}
		}
	}
}

// strongOf returns the direction a resolved class has for the neutral
// rules, where numbers behave as R, or clON for a neutral.
func strongOf(c class) class {
	switch c {
	case clL:
		return clL
	case clR, clAL, clEN, clAN:
		return clR
	default:
		return clON
	}
}

// bracketOpener is an entry of the bracket stack of BD16.
type bracketOpener struct {
	pos    int32
	closer rune
}

// findBracketPairs identifies the bracket pairs of one isolating run
// sequence (BD16), sorted by opening position.
func (rs *resolver) findBracketPairs(idx []int32, sc []class) []bracketPair {
	var stack [maxBracketDepth]bracketOpener
	sp := 0
	pairs := rs.pairs[:0]
scan:
	for k, c := range sc {
		if c != clON {
			continue
		}
		pair, open, ok := bracketOf(rs.text[idx[k]])
		switch {
		case !ok:
		case open:
			if sp == maxBracketDepth {
				break scan
			}
			stack[sp] = bracketOpener{int32(k), pair}
			sp++
		default:
			// pair is the opening bracket here; compare by closer so that
			// canonically equivalent brackets match.
			closer, _, _ := bracketOf(pair)
			for t := sp - 1; t >= 0; t-- {
				if stack[t].closer == closer {
					pairs = append(pairs, bracketPair{stack[t].pos, int32(k)})
					sp = t
					break
				}
			}
		}
	}
	rs.pairs = pairs
	slices.SortFunc(pairs, func(a, b bracketPair) int { return int(a.open - b.open) })
	return pairs
}

// pairDirection decides the direction rule N0 gives the bracket pair p, or
// reports false if the pair keeps its class.
func pairDirection(p bracketPair, sc []class, embed, sos class) (dir class, ok bool) {
	opposite := clL ^ clR ^ embed
	var foundOpposite bool
	for k := p.open + 1; k < p.close; k++ {
		if s := strongOf(sc[k]); s == embed {
			return embed, true // N0 b
		} else if s == opposite {
			foundOpposite = true
		}
	}
	if !foundOpposite {
		return 0, false
	}
	// N0 c: the preceding context decides.
	context := sos
	for k := p.open - 1; k >= 0; k-- {
		if s := strongOf(sc[k]); s != clON {
			context = s
			break
		}
	}
	if context == opposite {
		return opposite, true
	}
	return embed, true
}

// resolveBrackets applies rule N0 to one isolating run sequence.
func (rs *resolver) resolveBrackets(idx []int32, sc []class, embed, sos class) {
	pairs := rs.findBracketPairs(idx, sc)
	for _, p := range pairs {
		dir, ok := pairDirection(p, sc, embed, sos)
		if !ok {
			continue
		}
		sc[p.open], sc[p.close] = dir, dir
		// Marks that followed a bracket before W1 follow its new class.
		for k := int(p.open) + 1; k < int(p.close) && rs.orig[idx[k]] == clNSM; k++ {
			sc[k] = dir
		}
		for k := int(p.close) + 1; k < len(sc) && rs.orig[idx[k]] == clNSM; k++ {
			sc[k] = dir
		}
	}
}

// bracketOf returns the other half of the bracket pair r belongs to and
// whether r is the opening half. Brackets with a canonical equivalent are
// reported as that equivalent's pair.
func bracketOf(r rune) (pair rune, open, ok bool) {
	if r < 0x80 {
		switch r {
		case '(':
			return ')', true, true
		case ')':
			return '(', false, true
		case '[', '{':
			return r + 2, true, true
		case ']', '}':
			return r - 2, false, true
		}
		return 0, false, false
	}
	i, found := slices.BinarySearchFunc(bracketPairs[:], r, func(b bracket, r rune) int { return int(b.r - r) })
	if !found {
		return 0, false, false
	}
	pair = bracketPairs[i].pair
	// U+2329/U+232A are canonically equivalent to U+3008/U+3009.
	switch pair {
	case 0x2329:
		pair = 0x3008
	case 0x232A:
		pair = 0x3009
	default:
	}
	return pair, bracketPairs[i].open, true
}

// LineLevels applies rule L1 to one line after line breaking: line is the
// line's runes, levels the matching slice of the levels from Levels, and para
// the level of the paragraph containing the line. It returns new levels for
// VisualOrder and for mirroring (L4); whitespace and isolate formatting
// characters at the end of the line or before a tab or paragraph separator
// get the paragraph level.
func LineLevels(line []rune, levels []uint8, para uint8) []uint8 {
	out := slices.Clone(levels)
	reset := true
	for i := len(line) - 1; i >= 0; i-- {
		switch c := classOf(line[i]); {
		case c == clB || c == clS:
			out[i] = para
			reset = true
		case c.in(maskRemoved):
		case c == clWS || c.in(maskIsolate):
			if reset {
				out[i] = para
			}
		default:
			reset = false
		}
	}
	return out
}

// VisualOrder applies rule L2 to the levels of one line, as returned by
// LineLevels (one entry per element; elements may be runes or larger runs),
// and returns the visual order: out[i] is the logical index of the i-th
// element from the left.
func VisualOrder(levels []uint8) []int {
	out := make([]int, len(levels))
	var highest uint8
	lowestOdd := uint8(255)
	for i, l := range levels {
		out[i] = i
		highest = max(highest, l)
		if l&1 != 0 {
			lowestOdd = min(lowestOdd, l)
		}
	}
	// Reversing a run of levels >= l only moves elements of such levels, so
	// the run boundaries can be read from the logical positions throughout.
	for l := highest; l >= lowestOdd; l-- {
		for i := 0; i < len(levels); i++ {
			if levels[i] < l {
				continue
			}
			start := i
			for i < len(levels) && levels[i] >= l {
				i++
			}
			slices.Reverse(out[start:i])
		}
	}
	return out
}

// Mirror returns the mirrored counterpart of r for rule L4 (brackets,
// parentheses, angle brackets, guillemets, math relations such as < > ≤ ≥
// …), or r itself.
func Mirror(r rune) rune {
	if r < 0x80 {
		switch r {
		case '(', ')':
			return r ^ 1
		case '<', '>':
			return r ^ 2
		case '[', ']', '{', '}':
			return r ^ 6
		}
		return r
	}
	if i, ok := slices.BinarySearchFunc(mirrorPairs[:], r, func(p [2]rune, r rune) int { return int(p[0] - r) }); ok {
		return mirrorPairs[i][1]
	}
	return r
}
