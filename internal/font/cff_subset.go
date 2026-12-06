package font

// Subsets are CID-keyed fonts (Adobe-Identity-0) holding only the kept glyphs,
// each with its glyph id as CID; unused subroutines are emptied in place.

// subset returns a CID-keyed CFF holding the glyphs in keep, each with its
// original glyph id as CID. keep is sorted and unique, starts with .notdef
// and lies below len(f.charStrings).
func (f *cffTable) subset(keep []int) []byte {
	fdMap, fds := f.usedFDs(keep)
	use := cffSubrUse{lused: make([][]bool, len(f.privates)), allL: make([]bool, len(f.privates))}
	f.findSubrs(keep, &use)

	charStrings := make([][]byte, len(keep))
	for i, g := range keep {
		charStrings[i] = f.charStrings[g]
	}
	charset := cffCharset(keep)
	fdSelect := f.subsetFDSelect(keep, fdMap)
	privs := f.subsetPrivates(fds, use)

	strs := cffIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrs := cffIndex(pruneSubrs(f.gsubrs, use.gused, use.allG))
	names := cffIndex([][]byte{f.name})
	csIndex := cffIndex(charStrings)

	// Offsets are written as 5-byte integers, so the DICT sizes do not
	// depend on their values: lay out once with zeros, then for real.
	tb := cffTopBuilder{f: f, cidCount: keep[len(keep)-1] + 1, fds: fds, privs: privs}
	zeros := make([]int, len(fds))
	topIdx, fdArray := tb.build(cffOffsets{privs: zeros})
	offs := cffOffsets{privs: make([]int, len(fds))}
	off := offs.layout(4+len(names)+len(topIdx)+len(strs)+len(gsubrs), len(charset), len(fdSelect), len(csIndex), len(fdArray), privs)
	topIdx, fdArray = tb.build(offs)

	out := make([]byte, 0, off)
	out = append(out, 1, 0, 4, 4)
	for _, part := range [][]byte{names, topIdx, strs, gsubrs, charset, fdSelect, csIndex, fdArray} {
		out = append(out, part...)
	}
	for _, p := range privs {
		out = append(append(out, p.dict...), p.subrs...)
	}
	return out
}

// fdOf returns the font dict index of glyph g.
func (f *cffTable) fdOf(g int) int {
	if f.fdSelect == nil {
		return 0
	}
	return int(f.fdSelect[g])
}

// usedFDs returns the font dicts the kept glyphs use, in order of first use
// (fds), and the new index of each original font dict (fdMap; -1 if
// unused).
func (f *cffTable) usedFDs(keep []int) (fdMap, fds []int) {
	fdMap = make([]int, len(f.privates))
	for i := range fdMap {
		fdMap[i] = -1
	}
	for _, g := range keep {
		if fd := f.fdOf(g); fdMap[fd] < 0 {
			fdMap[fd] = len(fds)
			fds = append(fds, fd)
		}
	}
	return fdMap, fds
}

// cffSubrUse records the subroutines the kept glyphs call. If a charstring is
// not understood, all subroutines of its font dict and the global ones stay.
type cffSubrUse struct {
	gused []bool
	lused [][]bool // nil for a font dict no kept glyph uses
	allG  bool
	allL  []bool
}

// findSubrs scans the kept glyphs for the subroutines they call, recording
// them in use, whose lused and allL have one entry per font dict. A total
// budget bounds the scan; once it is spent every subroutine is kept. It
// returns the number of operators scanned.
func (f *cffTable) findSubrs(keep []int, use *cffSubrUse) (steps int) {
	s := &csScanner{gsubrs: f.gsubrs, gused: make([]bool, len(f.gsubrs))}
	total := csTotalBudget
	for _, g := range keep {
		fd := f.fdOf(g)
		if use.lused[fd] == nil {
			use.lused[fd] = make([]bool, len(f.privates[fd].subrs))
		}
		if total < 0 {
			use.allG, use.allL[fd] = true, true
			continue
		}
		if s.glyph(f.charStrings[g], f.privates[fd].subrs, use.lused[fd]) != nil {
			use.allG, use.allL[fd] = true, true
		}
		spent := csGlyphBudget - s.budget
		total -= spent
		steps += spent
	}
	use.gused = s.gused
	return steps
}

// pruneSubrs empties the subroutines not used, unless all are kept.
func pruneSubrs(subrs [][]byte, used []bool, all bool) [][]byte {
	out := make([][]byte, len(subrs))
	for i, sb := range subrs {
		if all || used[i] {
			out[i] = sb
		}
	}
	return out
}

// cffCharset returns a format 0 charset mapping each kept glyph (after
// .notdef) to its original glyph id as CID.
func cffCharset(keep []int) []byte {
	charset := make([]byte, 1, 1+2*(len(keep)-1))
	for _, g := range keep[1:] {
		charset = append(charset, byte(g>>8), byte(g))
	}
	return charset
}

// subsetFDSelect returns a format 3 FDSelect for the kept glyphs, with
// font dicts renumbered by fdMap.
func (f *cffTable) subsetFDSelect(keep, fdMap []int) []byte {
	var ranges []byte
	nr := 0
	for i, g := range keep {
		fd := byte(fdMap[f.fdOf(g)])
		if i == 0 || fd != ranges[len(ranges)-1] {
			ranges = append(ranges, byte(i>>8), byte(i), fd)
			nr++
		}
	}
	fdSelect := append([]byte{3, byte(nr >> 8), byte(nr)}, ranges...)
	return append(fdSelect, byte(len(keep)>>8), byte(len(keep)))
}

// cffSubsetPrivate is a Private DICT of a subset with its local
// subroutines (an encoded INDEX, or nil).
type cffSubsetPrivate struct {
	dict  []byte
	subrs []byte
}

// subsetPrivates returns the Private DICTs of the font dicts fds, with
// their pruned subroutines placed right after them.
func (f *cffTable) subsetPrivates(fds []int, use cffSubrUse) []cffSubsetPrivate {
	privs := make([]cffSubsetPrivate, len(fds))
	for i, fd := range fds {
		p := f.privates[fd]
		var d []byte
		for _, e := range p.dict {
			if e.op != opSubrs {
				d = append(d, e.raw...)
			}
		}
		// A Subrs INDEX whose items are all empty has no data; FreeType, and
		// so poppler, refuses a CFF that ends with one. Kept glyphs that call
		// no local subroutine need none.
		if subrs := pruneSubrs(p.subrs, use.lused[fd], use.allL[fd] || use.lused[fd] == nil); hasData(subrs) {
			d = append(appendCFFInt5(d, len(d)+6), opSubrs)
			privs[i].subrs = cffIndex(subrs)
		}
		privs[i].dict = d
	}
	return privs
}

// hasData reports whether any of items holds a byte.
func hasData(items [][]byte) bool {
	for _, it := range items {
		if len(it) > 0 {
			return true
		}
	}
	return false
}

// cffOffsets are the offsets of the parts of a subset that its Top DICT
// and font dicts point to.
type cffOffsets struct {
	charset, fdSelect, charStrings, fdArray int
	privs                                   []int
}

// layout sets the offsets of the parts that follow the Global Subr INDEX,
// which ends at start, and returns the size of the whole subset.
func (o *cffOffsets) layout(start, charset, fdSelect, charStrings, fdArray int, privs []cffSubsetPrivate) int {
	off := start
	o.charset = off
	off += charset
	o.fdSelect = off
	off += fdSelect
	o.charStrings = off
	off += charStrings
	o.fdArray = off
	off += fdArray
	for i, p := range privs {
		o.privs[i] = off
		off += len(p.dict) + len(p.subrs)
	}
	return off
}

// cffTopBuilder writes the Top DICT and FDArray of a subset.
type cffTopBuilder struct {
	f        *cffTable
	cidCount int
	fds      []int
	privs    []cffSubsetPrivate
}

// build returns the Top DICT INDEX and the FDArray INDEX for the given
// offsets.
func (tb *cffTopBuilder) build(offs cffOffsets) (top, fdArray []byte) {
	top = appendCFFInt(appendCFFInt(appendCFFInt(nil, 391), 392), 0)
	top = append(top, 12, 30) // ROS
	for _, e := range tb.f.top {
		if cffTopKeep[e.op] {
			top = append(top, e.raw...)
		}
	}
	top = append(appendCFFInt(top, tb.cidCount), 12, 34) // CIDCount
	top = append(appendCFFInt5(top, offs.charset), opCharset)
	top = append(appendCFFInt5(top, offs.charStrings), opCharStrings)
	top = append(appendCFFInt5(top, offs.fdArray), 12, 36)
	top = append(appendCFFInt5(top, offs.fdSelect), 12, 37)
	dicts := make([][]byte, len(tb.fds))
	for i, fd := range tb.fds {
		var d []byte
		if tb.f.fdDicts != nil {
			for _, e := range tb.f.fdDicts[fd] {
				if e.op != opPrivate && e.op != opFontName {
					d = append(d, e.raw...)
				}
			}
		}
		d = appendCFFInt5(appendCFFInt5(d, len(tb.privs[i].dict)), offs.privs[i])
		dicts[i] = append(d, opPrivate)
	}
	return cffIndex([][]byte{top}), cffIndex(dicts)
}

// cffIndex encodes an INDEX.
func cffIndex(items [][]byte) []byte {
	if len(items) == 0 {
		return []byte{0, 0}
	}
	total := 1
	for _, it := range items {
		total += len(it)
	}
	offSize := 1
	for total >= 1<<(8*offSize) {
		offSize++
	}
	out := make([]byte, 0, 3+(len(items)+1)*offSize+total-1)
	out = append(out, byte(len(items)>>8), byte(len(items)), byte(offSize))
	put := func(v int) {
		for i := offSize - 1; i >= 0; i-- {
			out = append(out, byte(v>>(8*i)))
		}
	}
	pos := 1
	put(pos)
	for _, it := range items {
		pos += len(it)
		put(pos)
	}
	for _, it := range items {
		out = append(out, it...)
	}
	return out
}

// appendCFFInt appends a DICT integer operand in its shortest encoding.
func appendCFFInt(b []byte, v int) []byte {
	switch {
	case v >= -107 && v <= 107:
		return append(b, byte(v+139))
	case v >= 108 && v <= 1131:
		v -= 108
		return append(b, byte(v>>8+247), byte(v))
	case v >= -1131 && v <= -108:
		v = -v - 108
		return append(b, byte(v>>8+251), byte(v))
	case v >= -32768 && v <= 32767:
		return append(b, 28, byte(v>>8), byte(v))
	}
	return appendCFFInt5(b, v)
}

// appendCFFInt5 appends a DICT integer operand in the fixed 5-byte form.
func appendCFFInt5(b []byte, v int) []byte {
	return append(b, 29, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}
