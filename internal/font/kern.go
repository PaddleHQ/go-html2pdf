package font

import (
	"io"
	"sort"
	"sync/atomic"
)

// Pair kerning. Face.Kern looks pairs up in the GPOS 'kern' feature when the
// font has one (gpos.go) and in the legacy 'kern' table otherwise. The
// tables are read on the first Kern call, not when the face is loaded, and
// are kept as raw bytes that lookups walk with bounds-checked reads; a small
// lock-free cache in front of them keeps repeated pairs cheap.

// maxKernTable caps the size of a GPOS or kern table read for kerning.
const maxKernTable = 32 << 20

// kernSource adjusts the advance of the first glyph of a pair, in font units.
type kernSource interface {
	pair(left, right uint16) int
}

// kerning is a face's kerning data with its pair cache.
type kerning struct {
	src   kernSource
	cache [kernCacheSize]atomic.Uint64
}

// The cache is direct-mapped: an entry holds the pair in its high 32 bits,
// kernKnown, and the value (int16) in its low 16 bits. Racing writers store
// the same deterministic value for a pair, so no locking is needed.
const (
	kernCacheBits = 12
	kernCacheSize = 1 << kernCacheBits
	kernKnown     = 1 << 16
)

func (k *kerning) get(left, right uint16) int {
	key := uint32(left)<<16 | uint32(right)
	e := &k.cache[(key*0x9E3779B1)>>(32-kernCacheBits)]
	if v := e.Load(); v&kernKnown != 0 && v>>32 == uint64(key) {
		return int(int16(uint16(v)))
	}
	v := max(-32768, min(32767, k.src.pair(left, right)))
	e.Store(uint64(key)<<32 | kernKnown | uint64(uint16(int16(v))))
	return v
}

// Kern returns the kerning adjustment between the glyphs left and right
// drawn next to each other, in the units of Advance (1/1000 em): it is added
// to the advance of left, so it is negative when the pair moves closer. It
// is 0 for standard fonts and for faces without kerning data.
func (f *Face) Kern(left, right uint16) float64 {
	t := f.load()
	if t == nil {
		return 0
	}
	t.kernOnce.Do(func() { t.kern = f.loadKerning(t.dir) })
	if t.kern == nil {
		return 0
	}
	return float64(t.kern.get(left, right)) * t.scale
}

// loadKerning reads the face's kerning tables, found through the table
// directory the face loaded, or returns nil if it has none.
func (f *Face) loadKerning(dir tableDir) *kerning {
	// Uncached, like Subset: the kerning keeps its own copy of the tables.
	r, done, err := f.src.open()
	if err != nil {
		return nil
	}
	defer done()
	return readKerning(r, dir)
}

func readKerning(r io.ReaderAt, dir tableDir) *kerning {
	read := func(tag string) []byte {
		if rec, ok := dir[tag]; !ok || rec.length > maxKernTable {
			return nil
		}
		return dir.read(r, tag)
	}
	var src kernSource
	if g := parseGPOSKern(read(tagGPOS), read(tagGDEF)); g != nil {
		src = g
	} else if k := parseKernTable(read(tagKern)); k != nil {
		src = k
	}
	if src == nil {
		return nil
	}
	return &kerning{src: src}
}

// kernTable is the legacy TrueType 'kern' table: its horizontal format 0
// subtables, each a sorted array of (left, right, value) records.
type kernTable struct {
	subs []kernSub
}

type kernSub struct {
	pairs    []byte // nPairs records of 6 bytes
	n        int
	override bool // replaces rather than adds to the accumulated value
}

// maxKernSubtables bounds the subtables (kern) or lookup subtables (GPOS)
// consulted for each pair, so a hostile table cannot make lookups slow.
const maxKernSubtables = 256

// parseKernTable parses the Microsoft (version 0) and Apple (version 1)
// forms of the table, keeping only horizontal, non-cross-stream, non-minimum
// format 0 subtables. It returns nil when nothing usable is found.
func parseKernTable(b []byte) *kernTable {
	apple, n, pos, ok := kernTableHeader(b)
	if !ok {
		return nil
	}
	t := &kernTable{}
	for i := 0; i < n && pos < len(b) && len(t.subs) < maxKernSubtables; i++ {
		h, ok := readKernSubHeader(b, pos, apple)
		if !ok {
			break
		}
		if h.usable() {
			if s, ok := formatZeroPairs(b, pos+h.size, h.override); ok {
				t.subs = append(t.subs, s)
			}
		}
		if h.length < h.size {
			break
		}
		pos += h.length
	}
	if len(t.subs) == 0 {
		return nil
	}
	return t
}

// kernTableHeader reads the header of a kern table: whether it is in the
// Apple form, the number of subtables and the offset of the first, or ok
// == false for an unknown version.
func kernTableHeader(b []byte) (apple bool, n, pos int, ok bool) {
	if len(b) < 4 {
		return false, 0, 0, false
	}
	switch {
	case u16(b, 0) == 1 && u16(b, 2) == 0:
		return true, int(u32(b, 4)), 8, true
	case u16(b, 0) == 0:
		return false, int(u16(b, 2)), 4, true
	}
	return false, 0, 0, false
}

// kernSubHeader is the header of a kern subtable.
type kernSubHeader struct {
	length, format, size                 int // size: of the header
	horizontal, cross, minimum, override bool
}

// readKernSubHeader reads the header of the subtable at pos, in the Apple
// or Microsoft form, or reports false if it is truncated.
func readKernSubHeader(b []byte, pos int, apple bool) (kernSubHeader, bool) {
	var h kernSubHeader
	if apple {
		if pos+8 > len(b) {
			return h, false
		}
		h.length = int(u32(b, pos))
		cov := u16(b, pos+4)
		h.format = int(cov & 0xFF)
		h.horizontal = cov&0x8000 == 0
		h.cross = cov&0x4000 != 0
		h.minimum = cov&0x2000 != 0 // variation: not supported
		h.size = 8
		return h, true
	}
	if pos+6 > len(b) {
		return h, false
	}
	h.length = int(u16(b, pos+2))
	cov := u16(b, pos+4)
	h.format = int(cov >> 8)
	h.horizontal = cov&1 != 0
	h.minimum = cov&2 != 0
	h.cross = cov&4 != 0
	h.override = cov&8 != 0
	h.size = 6
	return h, true
}

// usable reports whether the subtable holds plain horizontal kerning pairs
// (format 0, not cross-stream, not minimum values).
func (h kernSubHeader) usable() bool {
	return h.format == 0 && h.horizontal && !h.cross && !h.minimum
}

// formatZeroPairs returns the pairs of the format 0 subtable whose body
// starts at body, or reports false if it has none.
func formatZeroPairs(b []byte, body int, override bool) (kernSub, bool) {
	if body+8 > len(b) {
		return kernSub{}, false
	}
	np := int(u16(b, body))
	// The 16-bit length of a Microsoft subtable overflows for
	// large pair counts, so trust nPairs within the table.
	np = min(np, (len(b)-body-8)/6)
	if np <= 0 {
		return kernSub{}, false
	}
	return kernSub{pairs: b[body+8 : body+8+6*np], n: np, override: override}, true
}

func (t *kernTable) pair(left, right uint16) int {
	key := uint32(left)<<16 | uint32(right)
	v := 0
	for i := range t.subs {
		s := &t.subs[i]
		i := sort.Search(s.n, func(m int) bool { return u32(s.pairs, 6*m) >= key })
		if i < s.n && u32(s.pairs, 6*i) == key {
			if s.override {
				v = int(i16(s.pairs, 6*i+4))
			} else {
				v += int(i16(s.pairs, 6*i+4))
			}
		}
	}
	return v
}
