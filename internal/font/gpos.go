package font

// Pair kerning from the OpenType GPOS table: the PairPos lookups (type 2,
// directly or through Extension lookups, type 9) of the 'kern' feature,
// with only the first glyph's XAdvance applied. Offsets are validated when
// the table is parsed and every read is bounds-checked (u16 and friends
// read zero past the end), so a malformed table yields wrong or no kerning
// but never a panic.

// gposKern is the parsed 'kern' feature: its PairPos lookups in lookup list
// order. Lookups accumulate; within a lookup the first subtable that applies
// to a pair wins.
type gposKern struct {
	lookups []kernLookup
	gdef    gdef
}

type kernLookup struct {
	flag uint16
	subs []pairPos
}

// pairPos is a PairPos subtable; b starts at the subtable.
type pairPos struct {
	b          []byte
	format     uint16
	cov        []byte // Coverage table
	xadv       int    // offset of XAdvance in ValueRecord1, or -1
	rec1, rec2 int    // ValueRecord sizes
	// format 1
	setCount int
	// format 2
	cd1, cd2   []byte // ClassDef tables
	c1n, c2n   int
	classRecOf int // offset of the Class1Record array
}

// gdef holds what lookup flags need from the GDEF table.
type gdef struct {
	classes []byte // GlyphClassDef
	attach  []byte // MarkAttachClassDef
}

const (
	lookupIgnoreBase      = 0x2
	lookupIgnoreLigatures = 0x4
	lookupIgnoreMarks     = 0x8
	lookupMarkFilter      = 0x10
	lookupMarkAttachType  = 0xFF00
)

// sub returns b[off:], or nil if off is out of range or zero (a null
// offset).
func sub(b []byte, off int) []byte {
	if off <= 0 || off >= len(b) {
		return nil
	}
	return b[off:]
}

// featureKern is the tag of the kerning feature.
const featureKern = "kern"

// parseGPOSKern returns the kern feature of a GPOS table, or nil if there is
// none with usable pair lookups.
func parseGPOSKern(b, gdefTable []byte) *gposKern {
	if len(b) < 10 || u16(b, 0) != 1 {
		return nil
	}
	scripts := sub(b, int(u16(b, 4)))
	features := sub(b, int(u16(b, 6)))
	lookups := sub(b, int(u16(b, 8)))
	if scripts == nil || features == nil || lookups == nil {
		return nil
	}
	langSys := kernLangSys(scripts, features)
	if langSys == nil {
		return nil
	}
	nLookups := min(int(u16(lookups, 0)), (len(lookups)-2)/2)
	use := make([]bool, nLookups)
	markKernLookups(langSys, features, use)
	g := &gposKern{lookups: parsePairLookups(lookups, use)}
	if len(g.lookups) == 0 {
		return nil
	}
	if len(gdefTable) >= 12 && u16(gdefTable, 0) == 1 {
		g.gdef.classes = sub(gdefTable, int(u16(gdefTable, 4)))
		g.gdef.attach = sub(gdefTable, int(u16(gdefTable, 10)))
	}
	return g
}

// kernLangSys returns the default language system of the Latin script if
// it has a kern feature, or else of the default script, or else of the
// first script; nil if none of them has one.
func kernLangSys(scripts, features []byte) []byte {
	nScripts := min(int(u16(scripts, 0)), (len(scripts)-2)/6)
	latn, dflt := -1, -1
	for i := range nScripts {
		switch string(scripts[2+6*i : 2+6*i+4]) {
		case "latn":
			latn = i
		case "DFLT":
			dflt = i
		}
	}
	for _, i := range []int{latn, dflt, 0} {
		if i < 0 || i >= nScripts {
			continue
		}
		script := sub(scripts, int(u16(scripts, 2+6*i+4)))
		if ls := sub(script, int(u16(script, 0))); ls != nil && hasKernFeature(ls, features) {
			return ls
		}
	}
	return nil
}

// markKernLookups marks in use the lookups (of the first len(use)) of every
// 'kern' feature of the language system.
func markKernLookups(langSys, features []byte, use []bool) {
	nLookups := len(use)
	nFeat := min(int(u16(features, 0)), (len(features)-2)/6)
	seen := make([]bool, nFeat) // a feature listed twice is read once
	for i, n := 0, min(int(u16(langSys, 4)), (len(langSys)-6)/2); i < n; i++ {
		fi := int(u16(langSys, 6+2*i))
		rec := 2 + 6*fi
		if fi >= nFeat || seen[fi] || string(features[rec:rec+4]) != featureKern {
			continue
		}
		seen[fi] = true
		feat := sub(features, int(u16(features, rec+4)))
		for j, m := 0, min(int(u16(feat, 2)), (len(feat)-4)/2); j < m; j++ {
			if li := int(u16(feat, 4+2*j)); li < nLookups {
				use[li] = true
			}
		}
	}
}

// pairLookupParser reads PairPos lookups, counting the subtables kept and
// looked at across them.
type pairLookupParser struct {
	total, visited int
}

func (p *pairLookupParser) more() bool { return p.total < maxKernSubtables && p.visited < 1<<16 }

// parsePairLookups returns the used lookups that have PairPos subtables,
// in lookup list order.
func parsePairLookups(lookups []byte, use []bool) []kernLookup {
	var out []kernLookup
	var p pairLookupParser
	for li := 0; li < len(use) && p.more(); li++ {
		if !use[li] {
			continue
		}
		lk := sub(lookups, int(u16(lookups, 2+2*li)))
		if len(lk) < 6 {
			continue
		}
		typ, flag := u16(lk, 0), u16(lk, 2)
		if typ != 2 && typ != 9 {
			continue
		}
		if l := p.lookup(lk, typ, flag); len(l.subs) > 0 {
			out = append(out, l)
		}
	}
	return out
}

// lookup reads the PairPos subtables of a lookup of type typ (2, or 9 for
// Extension lookups).
func (p *pairLookupParser) lookup(lk []byte, typ, flag uint16) kernLookup {
	l := kernLookup{flag: flag}
	for si, n := 0, min(int(u16(lk, 4)), (len(lk)-6)/2); si < n && p.more(); si++ {
		p.visited++
		st := sub(lk, int(u16(lk, 6+2*si)))
		t := typ
		if t == 9 && len(st) >= 8 && u16(st, 0) == 1 {
			t = u16(st, 2)
			st = sub(st, int(u32(st, 4)))
		}
		if t != 2 {
			continue
		}
		if pp, ok := parsePairPos(st); ok {
			l.subs = append(l.subs, pp)
			p.total++
		}
	}
	return l
}

// hasKernFeature reports whether a LangSys table lists a 'kern' feature.
func hasKernFeature(langSys, features []byte) bool {
	nFeat := min(int(u16(features, 0)), (len(features)-2)/6)
	for i, n := 0, min(int(u16(langSys, 4)), (len(langSys)-6)/2); i < n; i++ {
		if fi := int(u16(langSys, 6+2*i)); fi < nFeat && string(features[2+6*fi:2+6*fi+4]) == featureKern {
			return true
		}
	}
	return false
}

// valueSize returns the size of a ValueRecord of the given format.
func valueSize(format uint16) int {
	n := 0
	for f := format & 0xFF; f != 0; f &= f - 1 {
		n++
	}
	return 2 * n
}

func parsePairPos(b []byte) (pairPos, bool) {
	if len(b) < 10 {
		return pairPos{}, false
	}
	vf1, vf2 := u16(b, 4), u16(b, 6)
	p := pairPos{b: b, format: u16(b, 0), cov: sub(b, int(u16(b, 2))), rec1: valueSize(vf1), rec2: valueSize(vf2), xadv: -1}
	if p.cov == nil {
		return pairPos{}, false
	}
	if vf1&4 != 0 {
		p.xadv = valueSize(vf1 & 3)
	}
	switch p.format {
	case 1:
		p.setCount = min(int(u16(b, 8)), (len(b)-10)/2)
	case 2:
		if len(b) < 16 {
			return pairPos{}, false
		}
		p.cd1, p.cd2 = sub(b, int(u16(b, 8))), sub(b, int(u16(b, 10)))
		p.c1n, p.c2n = int(u16(b, 12)), int(u16(b, 14))
		p.classRecOf = 16
		// An array that overruns the subtable would read as zeros: refuse it.
		if p.c1n*p.c2n*(p.rec1+p.rec2) > len(b)-p.classRecOf {
			return pairPos{}, false
		}
	default:
		return pairPos{}, false
	}
	return p, true
}

// apply returns the XAdvance adjustment of the pair and whether the subtable
// applies to it (its coverage includes left, and for format 1 the pair is
// listed).
func (p *pairPos) apply(left, right uint16) (int, bool) {
	ci := coverageIndex(p.cov, left)
	if ci < 0 {
		return 0, false
	}
	switch p.format {
	case 1:
		return p.applyFormat1(ci, right)
	case 2:
		return p.applyFormat2(left, right)
	}
	return 0, false
}

// applyFormat1 looks right up in the PairSet of coverage index ci.
func (p *pairPos) applyFormat1(ci int, right uint16) (int, bool) {
	if ci >= p.setCount {
		return 0, false
	}
	set := sub(p.b, int(u16(p.b, 10+2*ci)))
	size := 2 + p.rec1 + p.rec2
	n := min(int(u16(set, 0)), (len(set)-2)/size)
	i := searchU16(set, 2, size, n, right)
	if i >= n || u16(set, 2+size*i) != right {
		return 0, false
	}
	if p.xadv < 0 {
		return 0, true
	}
	return int(i16(set, 2+size*i+2+p.xadv)), true
}

// applyFormat2 looks the pair up by the glyphs' classes.
func (p *pairPos) applyFormat2(left, right uint16) (int, bool) {
	c1, c2 := classOf(p.cd1, left), classOf(p.cd2, right)
	if c1 >= p.c1n || c2 >= p.c2n {
		return 0, false
	}
	if p.xadv < 0 {
		return 0, true
	}
	size := p.rec1 + p.rec2
	return int(i16(p.b, p.classRecOf+(c1*p.c2n+c2)*size+p.xadv)), true
}

func (g *gposKern) pair(left, right uint16) int {
	v := 0
	for i := range g.lookups {
		l := &g.lookups[i]
		if l.flag&(lookupIgnoreBase|lookupIgnoreLigatures|lookupIgnoreMarks|lookupMarkFilter|lookupMarkAttachType) != 0 &&
			(g.ignored(left, l.flag) || g.ignored(right, l.flag)) {
			// The lookup would skip the glyph and pair the other with a
			// neighbor beyond it, which pairwise kerning cannot do.
			continue
		}
		for j := range l.subs {
			if a, ok := l.subs[j].apply(left, right); ok {
				v += a
				break
			}
		}
	}
	return v
}

// ignored reports whether a lookup with the given flags skips the glyph.
// Mark filtering sets are not read: under one, every mark is skipped.
func (g *gposKern) ignored(gid uint16, flag uint16) bool {
	switch classOf(g.gdef.classes, gid) {
	case 1:
		return flag&lookupIgnoreBase != 0
	case 2:
		return flag&lookupIgnoreLigatures != 0
	case 3:
		if flag&lookupIgnoreMarks != 0 || flag&lookupMarkFilter != 0 {
			return true
		}
		if t := int(flag >> 8); t != 0 {
			return classOf(g.gdef.attach, gid) != t
		}
	}
	return false
}

// coverageIndex returns the coverage index of gid, or -1.
func coverageIndex(b []byte, gid uint16) int {
	switch u16(b, 0) {
	case 1: // a sorted glyph array
		n := min(int(u16(b, 2)), (len(b)-4)/2)
		if i := searchU16(b, 4, 2, n, gid); i < n && u16(b, 4+2*i) == gid {
			return i
		}
	case 2:
		if rec, ok := rangeRecord(b, gid); ok {
			return int(u16(b, rec+4)) + int(gid-u16(b, rec))
		}
	}
	return -1
}

// classOf returns the class of gid in a ClassDef table (0 when absent).
func classOf(b []byte, gid uint16) int {
	switch u16(b, 0) {
	case 1:
		start, n := u16(b, 2), min(int(u16(b, 4)), (len(b)-6)/2)
		if gid >= start && int(gid-start) < n {
			return int(u16(b, 6+2*int(gid-start)))
		}
	case 2:
		if rec, ok := rangeRecord(b, gid); ok {
			return int(u16(b, rec+4))
		}
	}
	return 0
}

// rangeRecord returns the offset of the RangeRecord (start, end, value)
// that contains gid in a format 2 Coverage or ClassDef table.
func rangeRecord(b []byte, gid uint16) (int, bool) {
	n := min(int(u16(b, 2)), (len(b)-4)/6)
	i := searchU16(b, 4+2, 6, n, gid) // by end glyph
	rec := 4 + 6*i
	return rec, i < n && u16(b, rec) <= gid
}

// searchU16 returns the first of n records of stride bytes, sorted by the
// uint16 at offset at+stride*i, whose key is at least key; n if none is.
func searchU16(b []byte, at, stride, n int, key uint16) int {
	lo, hi := 0, n
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if u16(b, at+stride*m) < key {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}
