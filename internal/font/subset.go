package font

import (
	"errors"
	"io"
	"sort"
)

// Subset returns, for a face with CFF outlines (see CFF), a CID-keyed CFF
// font holding .notdef and the used glyphs, each with its glyph id as CID.
// Otherwise it returns a TrueType file containing the outlines of the used glyphs
// only (plus .notdef and the components of composite glyphs). Glyph ids are
// preserved: unused glyphs become empty and the glyph count is trimmed to the
// highest id kept. The result carries just the tables a PDF viewer needs for
// an embedded CIDFontType2: head, hhea, maxp, hmtx, loca, glyf and, when
// present, cvt, fpgm and prep.
func (f *Face) Subset(used map[uint16]bool) ([]byte, error) {
	if f.std != nil {
		return nil, ErrStandardSubset
	}
	t := f.load()
	if t == nil {
		return nil, f.src.err
	}
	r, done, err := f.src.open()
	if err != nil {
		return nil, err
	}
	defer done()
	dir, err := readDir(r, f.src.offset)
	if err != nil {
		return nil, err
	}
	src, err := readGlyfSource(dir, r, t)
	if err != nil {
		return nil, err
	}
	outlines := map[int][]byte{}
	maxGID := src.collect(used, outlines)

	n := maxGID + 1
	glyf, newLoca := buildGlyfLoca(outlines, n)
	newHM := min(src.numHM, n)
	newHmtx := subsetHmtx(src.hmtx, src.numHM, newHM, n)

	newHead := append([]byte(nil), src.head...)
	put32(newHead, 8, 0) // checkSumAdjustment, filled in below
	put16(newHead, 50, 1)
	newHhea := append([]byte(nil), src.hhea...)
	put16(newHhea, 34, uint16(newHM))
	newMaxp := append([]byte(nil), src.maxp...)
	put16(newMaxp, 4, uint16(n))

	tables := map[string][]byte{
		tagHead: newHead, tagHhea: newHhea, tagMaxp: newMaxp,
		tagHmtx: newHmtx, tagLoca: newLoca, tagGlyf: glyf,
	}
	for _, tag := range []string{tagCvt, tagFpgm, tagPrep} {
		if b := dir.read(r, tag); b != nil {
			tables[tag] = b
		}
	}
	return buildSFNT(tables), nil
}

// Errors from Subset.
var (
	// ErrStandardSubset reports an attempt to subset a standard font.
	ErrStandardSubset = errors.New("font: standard fonts cannot be subset")
	// ErrSubsetTables reports a TrueType face without the tables a subset
	// is built from.
	ErrSubsetTables = errors.New("font: cannot subset: required tables missing")
)

// glyfSource is the TrueType face a subset is built from: the tables it
// copies or rewrites, and access to the outlines.
type glyfSource struct {
	dir                          tableDir
	r                            io.ReaderAt
	head, hhea, maxp, hmtx, loca []byte
	long                         bool // long loca offsets
	numGlyphs, numHM             int
}

// readGlyfSource reads the tables a TrueType subset copies or rewrites. The
// metrics come from t, which checked them when it was loaded.
func readGlyfSource(dir tableDir, r io.ReaderAt, t *ttFont) (glyfSource, error) {
	if _, _, _, err := parseMetricsTables(dir, r); err != nil {
		return glyfSource{}, err
	}
	s := glyfSource{dir: dir, r: r, hmtx: t.hmtx, long: t.longLoca, numGlyphs: t.numGlyphs, numHM: t.numHMetrics}
	s.head, s.hhea, s.maxp = dir.read(r, tagHead), dir.read(r, tagHhea), dir.read(r, tagMaxp)
	s.loca = dir.read(r, tagLoca)
	if s.loca == nil || !dir.has(tagGlyf) {
		return glyfSource{}, ErrSubsetTables
	}
	return s, nil
}

func (s *glyfSource) locaAt(i int) uint32 {
	if s.long {
		return u32(s.loca, 4*i)
	}
	return 2 * uint32(u16(s.loca, 2*i))
}

// collect adds to outlines those of .notdef, the used glyphs and the
// components of composite glyphs, by glyph id, and returns the highest
// glyph id kept.
func (s *glyfSource) collect(used map[uint16]bool, outlines map[int][]byte) (maxGID int) {
	seen := map[int]bool{}
	// The glyphs of a well-formed font occupy disjoint ranges of glyf, so the
	// outlines kept never add up to more than the table.
	budget := int64(s.dir[tagGlyf].length)
	queue := []int{0}
	for g, ok := range used {
		if ok {
			queue = append(queue, int(g))
		}
	}
	for len(queue) > 0 {
		g := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if g >= s.numGlyphs || seen[g] {
			continue
		}
		seen[g] = true
		maxGID = max(maxGID, g)
		data := s.outline(g, &budget)
		if data == nil {
			continue
		}
		outlines[g] = data
		if i16(data, 0) < 0 {
			queue = appendComponents(queue, data)
		}
	}
	return maxGID
}

// outline returns the bytes of glyph g, or nil if it is empty or would
// exceed the budget; a loca that points many glyphs at the same bytes would
// otherwise copy them once per glyph.
func (s *glyfSource) outline(g int, budget *int64) []byte {
	start, end := s.locaAt(g), s.locaAt(g+1)
	if end <= start || int64(end-start) > *budget {
		return nil
	}
	data := s.dir.readRange(s.r, tagGlyf, start, end-start)
	if len(data) < 10 {
		return nil
	}
	*budget -= int64(len(data))
	return data
}

// appendComponents appends the glyph ids of the components of a composite
// glyph.
func appendComponents(queue []int, data []byte) []int {
	for pos := 10; pos+4 <= len(data); {
		flags := u16(data, pos)
		queue = append(queue, int(u16(data, pos+2)))
		pos += 4
		if flags&argsAreWords != 0 {
			pos += 4
		} else {
			pos += 2
		}
		switch {
		case flags&haveScale != 0:
			pos += 2
		case flags&haveXYScale != 0:
			pos += 4
		case flags&haveTwoByTwo != 0:
			pos += 8
		}
		if flags&moreComponents == 0 {
			break
		}
	}
	return queue
}

// buildGlyfLoca lays out the outlines of glyphs 0 to n-1 as a glyf table
// with a long loca table.
func buildGlyfLoca(outlines map[int][]byte, n int) (glyf, loca []byte) {
	loca = make([]byte, 4*(n+1))
	for g := range n {
		put32(loca, 4*g, uint32(len(glyf)))
		glyf = append(glyf, outlines[g]...)
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
	}
	put32(loca, 4*n, uint32(len(glyf)))
	return glyf, loca
}

// subsetHmtx returns the hmtx table of a subset of n glyphs with newHM
// metrics, from the original table with numHM: full metrics for the first
// newHM glyphs, then bare left side bearings.
func subsetHmtx(hmtx []byte, numHM, newHM, n int) []byte {
	out := make([]byte, 4*newHM+2*(n-newHM))
	copy(out, hmtx[:4*newHM])
	if n > numHM && len(hmtx) > 4*numHM {
		copy(out[4*newHM:], hmtx[4*numHM:])
	}
	return out
}

func tableChecksum(b []byte) uint32 {
	var sum uint32
	for i := 0; i+4 <= len(b); i += 4 {
		sum += uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
	}
	if rem := len(b) % 4; rem != 0 {
		var last [4]byte
		copy(last[:], b[len(b)-rem:])
		sum += uint32(last[0])<<24 | uint32(last[1])<<16 | uint32(last[2])<<8 | uint32(last[3])
	}
	return sum
}

// buildSFNT serializes tables into a TrueType file with correct checksums.
func buildSFNT(tables map[string][]byte) []byte {
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	n := len(tags)
	entrySelector := 0
	for 1<<(entrySelector+1) <= n {
		entrySelector++
	}
	searchRange := 16 << entrySelector

	size := 12 + 16*n
	for _, t := range tags {
		size += (len(tables[t]) + 3) &^ 3
	}
	out := make([]byte, size)
	put32(out, 0, 0x00010000)
	put16(out, 4, uint16(n))
	put16(out, 6, uint16(searchRange))
	put16(out, 8, uint16(entrySelector))
	put16(out, 10, uint16(16*n-searchRange))
	off := 12 + 16*n
	headOff := 0
	for i, t := range tags {
		rec := 12 + 16*i
		copy(out[rec:], t)
		put32(out, rec+4, tableChecksum(tables[t]))
		put32(out, rec+8, uint32(off))
		put32(out, rec+12, uint32(len(tables[t])))
		copy(out[off:], tables[t])
		if t == tagHead {
			headOff = off
		}
		off += (len(tables[t]) + 3) &^ 3
	}
	if headOff != 0 {
		put32(out, headOff+8, 0xB1B0AFBA-tableChecksum(out))
	}
	return out
}
