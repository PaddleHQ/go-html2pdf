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

const (
	formsFirst = 0x0621
	formsLast  = 0x06D3
	lam        = 0x0644
)

// forms maps the letters U+0621..U+06D3 to their isolated, final, initial
// and medial presentation forms; zero where Unicode encodes none.
var forms = [formsLast - formsFirst + 1][4]rune{
	0x0621 - formsFirst: {0xFE80},
	0x0622 - formsFirst: {0xFE81, 0xFE82},
	0x0623 - formsFirst: {0xFE83, 0xFE84},
	0x0624 - formsFirst: {0xFE85, 0xFE86},
	0x0625 - formsFirst: {0xFE87, 0xFE88},
	0x0626 - formsFirst: {0xFE89, 0xFE8A, 0xFE8B, 0xFE8C},
	0x0627 - formsFirst: {0xFE8D, 0xFE8E},
	0x0628 - formsFirst: {0xFE8F, 0xFE90, 0xFE91, 0xFE92},
	0x0629 - formsFirst: {0xFE93, 0xFE94},
	0x062A - formsFirst: {0xFE95, 0xFE96, 0xFE97, 0xFE98},
	0x062B - formsFirst: {0xFE99, 0xFE9A, 0xFE9B, 0xFE9C},
	0x062C - formsFirst: {0xFE9D, 0xFE9E, 0xFE9F, 0xFEA0},
	0x062D - formsFirst: {0xFEA1, 0xFEA2, 0xFEA3, 0xFEA4},
	0x062E - formsFirst: {0xFEA5, 0xFEA6, 0xFEA7, 0xFEA8},
	0x062F - formsFirst: {0xFEA9, 0xFEAA},
	0x0630 - formsFirst: {0xFEAB, 0xFEAC},
	0x0631 - formsFirst: {0xFEAD, 0xFEAE},
	0x0632 - formsFirst: {0xFEAF, 0xFEB0},
	0x0633 - formsFirst: {0xFEB1, 0xFEB2, 0xFEB3, 0xFEB4},
	0x0634 - formsFirst: {0xFEB5, 0xFEB6, 0xFEB7, 0xFEB8},
	0x0635 - formsFirst: {0xFEB9, 0xFEBA, 0xFEBB, 0xFEBC},
	0x0636 - formsFirst: {0xFEBD, 0xFEBE, 0xFEBF, 0xFEC0},
	0x0637 - formsFirst: {0xFEC1, 0xFEC2, 0xFEC3, 0xFEC4},
	0x0638 - formsFirst: {0xFEC5, 0xFEC6, 0xFEC7, 0xFEC8},
	0x0639 - formsFirst: {0xFEC9, 0xFECA, 0xFECB, 0xFECC},
	0x063A - formsFirst: {0xFECD, 0xFECE, 0xFECF, 0xFED0},
	0x0641 - formsFirst: {0xFED1, 0xFED2, 0xFED3, 0xFED4},
	0x0642 - formsFirst: {0xFED5, 0xFED6, 0xFED7, 0xFED8},
	0x0643 - formsFirst: {0xFED9, 0xFEDA, 0xFEDB, 0xFEDC},
	0x0644 - formsFirst: {0xFEDD, 0xFEDE, 0xFEDF, 0xFEE0},
	0x0645 - formsFirst: {0xFEE1, 0xFEE2, 0xFEE3, 0xFEE4},
	0x0646 - formsFirst: {0xFEE5, 0xFEE6, 0xFEE7, 0xFEE8},
	0x0647 - formsFirst: {0xFEE9, 0xFEEA, 0xFEEB, 0xFEEC},
	0x0648 - formsFirst: {0xFEED, 0xFEEE},
	0x0649 - formsFirst: {0xFEEF, 0xFEF0, 0xFBE8, 0xFBE9},
	0x064A - formsFirst: {0xFEF1, 0xFEF2, 0xFEF3, 0xFEF4},

	// Arabic Presentation Forms-A.
	0x0671 - formsFirst: {0xFB50, 0xFB51},
	0x0677 - formsFirst: {0xFBDD},
	0x0679 - formsFirst: {0xFB66, 0xFB67, 0xFB68, 0xFB69},
	0x067A - formsFirst: {0xFB5E, 0xFB5F, 0xFB60, 0xFB61},
	0x067B - formsFirst: {0xFB52, 0xFB53, 0xFB54, 0xFB55},
	0x067E - formsFirst: {0xFB56, 0xFB57, 0xFB58, 0xFB59},
	0x067F - formsFirst: {0xFB62, 0xFB63, 0xFB64, 0xFB65},
	0x0680 - formsFirst: {0xFB5A, 0xFB5B, 0xFB5C, 0xFB5D},
	0x0683 - formsFirst: {0xFB76, 0xFB77, 0xFB78, 0xFB79},
	0x0684 - formsFirst: {0xFB72, 0xFB73, 0xFB74, 0xFB75},
	0x0686 - formsFirst: {0xFB7A, 0xFB7B, 0xFB7C, 0xFB7D},
	0x0687 - formsFirst: {0xFB7E, 0xFB7F, 0xFB80, 0xFB81},
	0x0688 - formsFirst: {0xFB88, 0xFB89},
	0x068C - formsFirst: {0xFB84, 0xFB85},
	0x068D - formsFirst: {0xFB82, 0xFB83},
	0x068E - formsFirst: {0xFB86, 0xFB87},
	0x0691 - formsFirst: {0xFB8C, 0xFB8D},
	0x0698 - formsFirst: {0xFB8A, 0xFB8B},
	0x06A4 - formsFirst: {0xFB6A, 0xFB6B, 0xFB6C, 0xFB6D},
	0x06A6 - formsFirst: {0xFB6E, 0xFB6F, 0xFB70, 0xFB71},
	0x06A9 - formsFirst: {0xFB8E, 0xFB8F, 0xFB90, 0xFB91},
	0x06AD - formsFirst: {0xFBD3, 0xFBD4, 0xFBD5, 0xFBD6},
	0x06AF - formsFirst: {0xFB92, 0xFB93, 0xFB94, 0xFB95},
	0x06B1 - formsFirst: {0xFB9A, 0xFB9B, 0xFB9C, 0xFB9D},
	0x06B3 - formsFirst: {0xFB96, 0xFB97, 0xFB98, 0xFB99},
	0x06BA - formsFirst: {0xFB9E, 0xFB9F},
	0x06BB - formsFirst: {0xFBA0, 0xFBA1, 0xFBA2, 0xFBA3},
	0x06BE - formsFirst: {0xFBAA, 0xFBAB, 0xFBAC, 0xFBAD},
	0x06C0 - formsFirst: {0xFBA4, 0xFBA5},
	0x06C1 - formsFirst: {0xFBA6, 0xFBA7, 0xFBA8, 0xFBA9},
	0x06C5 - formsFirst: {0xFBE0, 0xFBE1},
	0x06C6 - formsFirst: {0xFBD9, 0xFBDA},
	0x06C7 - formsFirst: {0xFBD7, 0xFBD8},
	0x06C8 - formsFirst: {0xFBDB, 0xFBDC},
	0x06C9 - formsFirst: {0xFBE2, 0xFBE3},
	0x06CB - formsFirst: {0xFBDE, 0xFBDF},
	0x06CC - formsFirst: {0xFBFC, 0xFBFD, 0xFBFE, 0xFBFF},
	0x06D0 - formsFirst: {0xFBE4, 0xFBE5, 0xFBE6, 0xFBE7},
	0x06D2 - formsFirst: {0xFBAE, 0xFBAF},
	0x06D3 - formsFirst: {0xFBB0, 0xFBB1},
}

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
