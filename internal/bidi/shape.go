package bidi

import "slices"

// joinType is a Joining_Type property value.
type joinType uint8

const (
	jU joinType = iota // non-joining
	jR                 // joins the preceding letter only
	jL                 // joins the following letter only
	jD                 // dual-joining
	jC                 // join-causing (tatweel, ZWJ)
	jT                 // transparent
)

type joinRange struct {
	lo, hi rune
	t      joinType
}

func joining(r rune) joinType {
	i, found := slices.BinarySearchFunc(joinRanges[:], r, func(j joinRange, r rune) int {
		switch {
		case j.hi < r:
			return -1
		case j.lo > r:
			return 1
		}
		return 0
	})
	if !found {
		return jU
	}
	return joinRanges[i].t
}

const (
	formIsolated = iota
	formFinal
	formInitial
	formMedial
)

const lam = 0x0644

func formsOf(r rune) *[4]rune {
	if r < formsFirst || r > formsLast {
		return nil
	}
	if f := &forms[r-formsFirst]; f[formIsolated] != 0 {
		return f
	}
	return nil
}

// lamAlef returns the isolated ligature of lam with the alef r, or 0. The
// final form is the next code point.
func lamAlef(r rune) rune {
	switch r {
	case 0x0622:
		return 0xFEF5
	case 0x0623:
		return 0xFEF7
	case 0x0625:
		return 0xFEF9
	case 0x0627:
		return 0xFEFB
	}
	return 0
}

// Shape performs Arabic contextual shaping on logical-order text for a
// renderer with no OpenType shaping: each Arabic letter is replaced by its
// isolated/initial/medial/final presentation form (Arabic Presentation
// Forms-B, and Forms-A for letters such as peh, tcheh, jeh, gaf, keheh,
// farsi yeh, heh goal, yeh barree) according to the joining types of its
// neighbors, and lam+alef sequences become the lam-alef ligatures
// (U+FEF5–U+FEFC), which shortens the text. Transparent marks are skipped
// when determining joining; ZWJ, ZWNJ and tatweel are honored. Marks
// between a lam and its alef are moved after the ligature.
//
// has reports whether the font has a glyph for a rune: a letter whose
// required presentation form is missing is left as the base letter, and a
// lam-alef whose ligature is missing is left as two shaped letters. A letter
// left as its base letter, or with no presentation forms, does not join its
// neighbors. A nil has means everything is available.
//
// src maps out back to text: out[i] was produced from text[src[i]], and for
// a ligature that is the lam; the alef has no entry. Use it to carry per-rune
// data (levels from Levels, styles, fonts) across the shaping. If nothing
// changes, out is text itself and src is nil, meaning the identity.
//
// Shape needs the context of the whole logical paragraph: call it once on the
// whole text, before splitting it into style or font runs and before
// reordering, because joining and ligatures cross run boundaries.
func Shape(text []rune, has func(rune) bool) (out []rune, src []int32) {
	first := 0
	for first < len(text) && formsOf(text[first]) == nil {
		first++
	}
	if first == len(text) {
		return text, nil
	}

	sh := shaper{text: text, has: has, prev: jU}
	for i := 0; i < len(text); i++ {
		i = sh.shapeAt(i)
	}
	if sh.out == nil {
		return text, nil
	}
	return sh.out, sh.src
}

// shaper holds the state of one Shape call.
type shaper struct {
	text []rune
	has  func(rune) bool
	out  []rune   // nil until the first change
	src  []int32  // source index of each rune of out
	prev joinType // joining type of the last non-transparent rune
}

// emit appends the rune that replaces text[i:i+n], copying the unchanged
// prefix on the first real change.
func (sh *shaper) emit(i, n int, r rune) {
	if sh.out == nil {
		if n == 1 && r == sh.text[i] {
			return
		}
		sh.out = make([]rune, i, len(sh.text))
		copy(sh.out, sh.text)
		sh.src = make([]int32, i, len(sh.text))
		for j := range sh.src {
			sh.src[j] = int32(j)
		}
	}
	sh.push(r, i)
}

// push appends r, produced from text[i], to the output.
func (sh *shaper) push(r rune, i int) {
	sh.out = append(sh.out, r)
	sh.src = append(sh.src, int32(i))
}

// shapeAt shapes the rune at i and returns the index of the last rune it
// consumed, which is later than i for a lam-alef ligature.
func (sh *shaper) shapeAt(i int) int {
	text := sh.text
	r := text[i]
	t, f := sh.drawnJoining(r)
	if t == jT || f == nil {
		sh.emit(i, 1, r)
		if t != jT {
			sh.prev = t
		}
		return i
	}

	next, joinsPrev, joinsNext := sh.joinContext(i, t)
	sh.prev = t

	if r == lam && next < len(text) && sh.ligature(i, next, joinsPrev) {
		sh.prev = jR
		return next
	}

	sh.emit(i, 1, sh.glyph(r, f, joinsPrev, joinsNext))
	return i
}

// drawnJoining returns the joining type of r narrowed to the joins its
// presentation forms can show, so that no neighbor joins a letter that is
// left in its unjoined base form, and those forms.
func (sh *shaper) drawnJoining(r rune) (jt joinType, forms *[4]rune) {
	t, f := joining(r), formsOf(r)
	switch t {
	case jD, jR, jL:
	default:
		return t, f
	}
	if f == nil {
		return jU, nil
	}
	return sh.narrow(t, f), f
}

// narrow returns the joining type of a letter with forms f once the forms the
// font lacks are taken into account.
func (sh *shaper) narrow(t joinType, f *[4]rune) joinType {
	final := sh.can(f, formFinal)
	both := sh.can(f, formInitial) && sh.can(f, formMedial)
	switch {
	case t == jD && final && both:
		return jD
	case t != jL && final:
		return jR
	}
	return jU
}

// can reports whether form of f exists and the font has its glyph.
func (sh *shaper) can(f *[4]rune, form int) bool {
	return f[form] != 0 && (sh.has == nil || sh.has(f[form]))
}

// joinContext returns the index of the next non-transparent rune after i,
// whose joining type is t, and whether the rune joins its neighbors.
func (sh *shaper) joinContext(i int, t joinType) (next int, joinsPrev, joinsNext bool) {
	text := sh.text
	next = i + 1
	for next < len(text) && joining(text[next]) == jT {
		next++
	}
	nextType := jU
	if next < len(text) {
		nextType, _ = sh.drawnJoining(text[next])
	}
	return next, joinsBackward(t, sh.prev), joinsForward(t, nextType)
}

// joinsBackward reports whether a letter of joining type t joins a preceding
// letter of type prev.
func joinsBackward(t, prev joinType) bool {
	return (t == jD || t == jR) && (prev == jD || prev == jL || prev == jC)
}

// joinsForward reports whether a letter of joining type t joins a following
// letter of type next.
func joinsForward(t, next joinType) bool {
	return (t == jD || t == jL) && (next == jD || next == jR || next == jC)
}

// ligature emits the lam-alef ligature for the lam at i and the alef at
// next, moving the marks between them after it. It reports false, emitting
// nothing, if the pair is no ligature or the font lacks it.
func (sh *shaper) ligature(i, next int, joinsPrev bool) bool {
	lig := lamAlef(sh.text[next])
	if lig == 0 || !allMarks(sh.text[i+1:next]) {
		return false
	}
	if joinsPrev {
		lig++
	}
	if sh.has != nil && !sh.has(lig) {
		return false
	}
	sh.emit(i, next+1-i, lig)
	for j := i + 1; j < next; j++ {
		sh.push(sh.text[j], j)
	}
	return true
}

// glyph returns the presentation form of r for its joining context, or r
// itself if the font lacks the form.
func (sh *shaper) glyph(r rune, f *[4]rune, joinsPrev, joinsNext bool) rune {
	form := formIsolated
	switch {
	case joinsPrev && joinsNext:
		form = formMedial
	case joinsPrev:
		form = formFinal
	case joinsNext:
		form = formInitial
	}
	if !sh.can(f, form) {
		return r
	}
	return f[form]
}

func allMarks(text []rune) bool {
	for _, r := range text {
		if classOf(r) != clNSM {
			return false
		}
	}
	return true
}
