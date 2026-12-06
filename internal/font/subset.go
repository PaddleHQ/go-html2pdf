package font

import (
	"errors"
	"io"
	"runtime/debug"
	"slices"
	"sort"
)

// OutlineFormat is the kind of outlines a face has.
type OutlineFormat int

// The outline formats.
const (
	OutlineTrueType OutlineFormat = iota
	OutlineCFF
)

// Program is a font program ready for embedding, in the format of the
// outlines of the face it was made from.
type Program struct {
	Format OutlineFormat
	Data   []byte
}

// Outlines returns the face's outline format. Standard faces report
// OutlineTrueType.
func (f *Face) Outlines() OutlineFormat {
	if t := f.load(); t != nil {
		return t.outlines
	}
	return OutlineTrueType
}

// Subset returns a font program with the outlines of .notdef and the given
// glyphs. For a CFF face it is a bare CID-keyed CFF font, each glyph's id its
// CID; otherwise a TrueType file with the glyphs' outlines (and the components
// of composite glyphs), in which glyph ids are preserved: unused glyphs are
// empty and the glyph count is trimmed to the highest id kept.
func (f *Face) Subset(gids []uint16) (Program, error) {
	if f.std != nil {
		return Program{}, errStandardSubset
	}
	t := f.load()
	if t == nil {
		return Program{}, f.src.err
	}
	// Uncached: a system face's table cache lives as long as the process,
	// and the tables a subset copies are read once per document.
	r, done, err := f.src.open()
	if err != nil {
		return Program{}, err
	}
	defer done()
	dir := t.dir
	keep := normalizeGlyphs(gids, t.numGlyphs)
	if t.outlines == OutlineCFF {
		data, cerr := subsetCFF(r, dir, keep)
		return Program{Format: OutlineCFF, Data: data}, cerr
	}
	data, err := subsetGlyf(r, dir, t, keep)
	return Program{Format: OutlineTrueType, Data: data}, err
}

// normalizeGlyphs returns the glyph ids below n, sorted and without
// duplicates, with .notdef first.
func normalizeGlyphs(gids []uint16, n int) []int {
	keep := make([]int, 1, len(gids)+1)
	for _, g := range gids {
		if int(g) < n {
			keep = append(keep, int(g))
		}
	}
	sort.Ints(keep)
	return slices.Compact(keep)
}

// subsetGlyf returns a TrueType file with the outlines of the glyphs in
// keep, without hinting: head, hhea, maxp, hmtx, loca and glyf, which is what
// a PDF viewer needs for an embedded CIDFontType2.
func subsetGlyf(r io.ReaderAt, dir tableDir, t *ttFont, keep []int) ([]byte, error) {
	src, err := readGlyfSource(dir, r, t)
	if err != nil {
		return nil, err
	}
	outlines := map[int][]byte{}
	maxGID := src.collect(keep, outlines)

	n := maxGID + 1
	glyf, newLoca := buildGlyfLoca(outlines, n)
	newHM := min(src.numHM, n)
	newHmtx := subsetHmtx(src.hmtx, src.numHM, newHM, n)

	newHead := append([]byte(nil), src.head...)
	put16(newHead, 50, 1)
	newHhea := append([]byte(nil), src.hhea...)
	put16(newHhea, 34, uint16(newHM))
	newMaxp := append([]byte(nil), src.maxp...)
	put16(newMaxp, 4, uint16(n))
	if len(newMaxp) >= 28 {
		put16(newMaxp, 26, 0) // maxSizeOfInstructions: the subset has no hinting
	}

	tables := []sfntTable{
		{tagHead, newHead},
		{tagHhea, newHhea},
		{tagMaxp, newMaxp},
		{tagHmtx, newHmtx},
		{tagLoca, newLoca},
		{tagGlyf, glyf},
	}
	return assembleSFNT(sigTrueType, tables), nil
}

// subsetCFF returns a CID-keyed CFF table with the outlines of the glyphs in
// keep, each with its glyph id as CID.
func subsetCFF(r io.ReaderAt, dir tableDir, keep []int) (out []byte, err error) {
	b, release := readCFF(r, dir)
	if b == nil {
		return nil, errNoCFF
	}
	if release != nil {
		// A font file truncated while mapped faults instead of failing a read.
		defer release()
		defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			// Only a memory fault means the file changed; anything else is a bug.
			if _, fault := r.(interface{ Addr() uintptr }); !fault {
				panic(r)
			}
			out, err = nil, errNoCFF
		}()
	}
	c, err := parseCFF(b)
	if err != nil {
		return nil, err
	}
	keep = keep[:sort.SearchInts(keep, len(c.charStrings))]
	return c.subset(keep), nil
}

// readCFF returns the CFF table of a font file mapped into memory, with the
// function that unmaps it, or else the table read into memory: a subset
// touches only the outlines it keeps, a small part of a large CJK font.
func readCFF(r io.ReaderAt, dir tableDir) (table []byte, release func()) {
	rec, ok := dir[tagCFF]
	if ok && rec.length > 0 && rec.length <= maxTableSize && within(r, int64(rec.offset), int64(rec.length)) {
		if b, release, ok := mapRange(r, int64(rec.offset), int64(rec.length)); ok {
			return b, release
		}
	}
	return dir.read(r, tagCFF), nil
}

// Errors from Subset.
var (
	errStandardSubset = errors.New("font: standard fonts cannot be subset")
	errSubsetTables   = errors.New("font: cannot subset: required tables missing")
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
	s := glyfSource{dir: dir, r: r, hmtx: t.hmtx, long: t.longLoca, numGlyphs: t.numGlyphs, numHM: t.numHMetrics}
	s.head, s.hhea, s.maxp = dir.read(r, tagHead), dir.read(r, tagHhea), dir.read(r, tagMaxp)
	s.loca = dir.read(r, tagLoca)
	// The lengths loadTT checked, should the file have changed since.
	if len(s.head) < 54 || len(s.hhea) < 36 || len(s.maxp) < 6 || s.loca == nil || !dir.has(tagGlyf) {
		return glyfSource{}, errSubsetTables
	}
	return s, nil
}

func (s *glyfSource) locaAt(i int) uint32 {
	if s.long {
		return u32(s.loca, 4*i)
	}
	return 2 * uint32(u16(s.loca, 2*i))
}

// collect adds to outlines those of the glyphs in keep and the components of
// composite glyphs, by glyph id, and returns the highest glyph id kept.
func (s *glyfSource) collect(keep []int, outlines map[int][]byte) (maxGID int) {
	seen := map[int]bool{}
	// The glyphs of a well-formed font occupy disjoint ranges of glyf, so the
	// outlines kept never add up to more than the table.
	budget := int64(s.dir[tagGlyf].length)
	queue := append([]int(nil), keep...)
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
		if i16(data, 0) < 0 {
			queue = appendComponents(queue, data)
		}
		outlines[g] = stripHinting(data)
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

// Composite glyph flags.
const (
	argsAreWords     = 0x0001
	haveScale        = 0x0008
	moreComponents   = 0x0020
	haveXYScale      = 0x0040
	haveTwoByTwo     = 0x0080
	haveInstructions = 0x0100
)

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

// stripHinting returns glyph data without its TrueType instructions. Qt,
// and so wkhtmltopdf, embeds subsets without hinting, which PDF viewers
// drawing at print resolution do not need; it is up to half of a hinted
// font's glyph data. Malformed data is returned as it is.
func stripHinting(data []byte) []byte {
	if i16(data, 0) < 0 {
		return stripCompositeHinting(data)
	}
	at := 10 + 2*int(i16(data, 0))
	if at+2 > len(data) {
		return data
	}
	n := int(u16(data, at))
	if n == 0 || at+2+n > len(data) {
		return data
	}
	out := make([]byte, 0, len(data)-n)
	out = append(append(out, data[:at]...), 0, 0)
	return append(out, data[at+2+n:]...)
}

// stripCompositeHinting clears the instruction flag of a composite glyph's
// components and drops the instructions after them.
func stripCompositeHinting(data []byte) []byte {
	out := append([]byte(nil), data...)
	for pos := 10; pos+4 <= len(out); {
		flags := u16(out, pos)
		put16(out, pos, flags&^haveInstructions)
		pos += 4 + componentArgsSize(flags)
		if flags&moreComponents == 0 {
			if pos > len(out) {
				return data
			}
			return out[:pos]
		}
	}
	return data
}

// componentArgsSize is the size of a composite glyph component's arguments
// and transform, after its flags and glyph id.
func componentArgsSize(flags uint16) int {
	n := 2
	if flags&argsAreWords != 0 {
		n = 4
	}
	switch {
	case flags&haveScale != 0:
		n += 2
	case flags&haveXYScale != 0:
		n += 4
	case flags&haveTwoByTwo != 0:
		n += 8
	}
	return n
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
