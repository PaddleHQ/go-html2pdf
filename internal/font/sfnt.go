package font

import (
	"errors"
	"io"
)

// Bounds-checked big-endian accessors: out-of-range reads yield zero so that
// malformed fonts degrade instead of panicking.

func u16(b []byte, i int) uint16 {
	if i < 0 || i+2 > len(b) {
		return 0
	}
	return uint16(b[i])<<8 | uint16(b[i+1])
}

func i16(b []byte, i int) int16 { return int16(u16(b, i)) }

func u32(b []byte, i int) uint32 {
	if i < 0 || i+4 > len(b) {
		return 0
	}
	return uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
}

// reader is a big-endian cursor over a table. The first read past the end
// sets a sticky error and every read after it yields zero.
type reader struct {
	b   []byte
	pos int
	bad bool
}

func newReader(b []byte) *reader { return &reader{b: b} }

func (r *reader) advance(n int) bool {
	if r.bad || n < 0 || n > len(r.b)-r.pos {
		r.bad = true
		return false
	}
	r.pos += n
	return true
}

func (r *reader) skip(n int) { r.advance(n) }

func (r *reader) u16() uint16 {
	if !r.advance(2) {
		return 0
	}
	return u16(r.b, r.pos-2)
}

func (r *reader) i16() int16 { return int16(r.u16()) }

func (r *reader) u32() uint32 {
	if !r.advance(4) {
		return 0
	}
	return u32(r.b, r.pos-4)
}

// err reports whether any read ran past the end.
func (r *reader) err() error {
	if r.bad {
		return errTruncated
	}
	return nil
}

// headTable holds the head fields in use.
type headTable struct {
	unitsPerEm uint16
	bbox       [4]int16
	locFormat  int16
}

func parseHead(b []byte) (headTable, error) {
	r := newReader(b)
	var h headTable
	r.skip(18)
	h.unitsPerEm = r.u16()
	r.skip(16)
	for i := range h.bbox {
		h.bbox[i] = r.i16()
	}
	r.skip(6)
	h.locFormat = r.i16()
	r.skip(2)
	return h, r.err()
}

// hheaTable holds the hhea fields in use.
type hheaTable struct {
	ascender, descender, lineGap int16
	numHMetrics                  uint16
}

func parseHhea(b []byte) (hheaTable, error) {
	r := newReader(b)
	var h hheaTable
	r.skip(4)
	h.ascender, h.descender, h.lineGap = r.i16(), r.i16(), r.i16()
	r.skip(24)
	h.numHMetrics = r.u16()
	return h, r.err()
}

// maxpTable holds the maxp fields in use.
type maxpTable struct{ numGlyphs uint16 }

func parseMaxp(b []byte) (maxpTable, error) {
	r := newReader(b)
	r.skip(4)
	m := maxpTable{numGlyphs: r.u16()}
	return m, r.err()
}

// os2Table holds the OS/2 fields in use. The table comes in several lengths,
// so the flags say which groups of fields are present.
type os2Table struct {
	winAscent, winDescent uint16
	xHeight, capHeight    int16
	hasWin, hasHeights    bool
}

func parseOS2(b []byte) os2Table {
	r := newReader(b)
	var o os2Table
	version := r.u16()
	r.skip(72)
	o.winAscent, o.winDescent = r.u16(), r.u16()
	o.hasWin = r.err() == nil
	r.skip(8)
	o.xHeight, o.capHeight = r.i16(), r.i16()
	o.hasHeights = r.err() == nil && version >= 2
	return o
}

// postTable holds the post fields in use.
type postTable struct {
	italicAngle int32 // 16.16 fixed point
	ulPos       int16
	ulThick     int16
}

func parsePost(b []byte) (postTable, error) {
	r := newReader(b)
	var p postTable
	r.skip(4)
	p.italicAngle = int32(r.u32())
	p.ulPos, p.ulThick = r.i16(), r.i16()
	return p, r.err()
}

type tableRec struct{ offset, length uint32 }

type tableDir map[string]tableRec

const maxTableSize = 512 << 20

// Table tags.
const (
	tagCmap = "cmap"
	tagGlyf = "glyf"
	tagHead = "head"
	tagHhea = "hhea"
	tagHmtx = "hmtx"
	tagLoca = "loca"
	tagMaxp = "maxp"
	tagOS2  = "OS/2"
	tagPost = "post"
)

var (
	errNotSFNT   = errors.New("font: not a TrueType/OpenType file")
	errTruncated = errors.New("font: table truncated")

	// ErrMetricsTables reports a head, hhea or maxp table that is missing
	// or too short.
	ErrMetricsTables = errors.New("font: head/hhea/maxp table missing or truncated")
	// ErrUnitsPerEm reports a head table with an implausible unitsPerEm.
	ErrUnitsPerEm = errors.New("font: bad unitsPerEm")
	// ErrHmtx reports a missing or truncated hmtx table.
	ErrHmtx = errors.New("font: hmtx table missing or truncated")
)

func readDir(r io.ReaderAt, off uint32) (tableDir, error) {
	var h [12]byte
	if _, err := r.ReadAt(h[:], int64(off)); err != nil {
		return nil, errNotSFNT
	}
	n := int(u16(h[:], 4))
	if n == 0 || n > 512 || !within(r, int64(off)+12, 16*int64(n)) {
		return nil, errNotSFNT
	}
	buf := make([]byte, 16*n)
	if _, err := r.ReadAt(buf, int64(off)+12); err != nil {
		return nil, errNotSFNT
	}
	dir := make(tableDir, n)
	for i := range n {
		e := buf[16*i:]
		dir[string(e[:4])] = tableRec{u32(e, 8), u32(e, 12)}
	}
	return dir, nil
}

// within reports whether n bytes at off lie inside r, when r knows its
// size (bytes.Reader, io.SectionReader). Checking before allocating stops a
// tiny malformed font from claiming tables of hundreds of megabytes.
func within(r io.ReaderAt, off, n int64) bool {
	if s, ok := r.(interface{ Size() int64 }); ok {
		return off >= 0 && n >= 0 && off+n <= s.Size()
	}
	return true
}

// read returns the table's bytes, or nil if it is absent or unreadable.
func (d tableDir) read(r io.ReaderAt, tag string) []byte {
	rec, ok := d[tag]
	if !ok || rec.length == 0 || rec.length > maxTableSize || !within(r, int64(rec.offset), int64(rec.length)) {
		return nil
	}
	buf := make([]byte, rec.length)
	if _, err := r.ReadAt(buf, int64(rec.offset)); err != nil {
		return nil
	}
	return buf
}

// readRange reads n bytes at offset off within the table.
func (d tableDir) readRange(r io.ReaderAt, tag string, off, n uint32) []byte {
	rec, ok := d[tag]
	if !ok || n > maxTableSize || uint64(off)+uint64(n) > uint64(rec.length) ||
		!within(r, int64(rec.offset)+int64(off), int64(n)) {
		return nil
	}
	buf := make([]byte, n)
	if _, err := r.ReadAt(buf, int64(rec.offset)+int64(off)); err != nil {
		return nil
	}
	return buf
}

// ttFont holds the parsed tables of a loaded TrueType face.
type ttFont struct {
	scale       float64 // 1000 / unitsPerEm
	numGlyphs   int
	numHMetrics int
	hmtx        []byte

	cmap       []byte // the chosen subtable
	cmapFormat int
	symbol     bool
	gids       glyphCache // resolved GlyphID results, see Face.GlyphID

	metrics
}

func loadTT(r io.ReaderAt, off uint32) (*ttFont, error) {
	dir, err := readDir(r, off)
	if err != nil {
		return nil, err
	}
	t, head, hhea, err := readTTMetrics(dir, r)
	if err != nil {
		return nil, err
	}

	t.setLineMetrics(hhea, parseOS2(dir.read(r, tagOS2)))
	t.setPost(dir.read(r, tagPost))

	t.cmap = dir.read(r, tagCmap)
	t.pickCmap()

	// Fonts with an old OS/2 table: measure the outlines of 'x' and 'H'.
	if t.xHeight <= 0 || t.capHeight <= 0 {
		t.measureHeights(dir, r, int(head.locFormat))
	}
	return t, nil
}

// parseMetricsTables parses the head, hhea and maxp tables.
func parseMetricsTables(dir tableDir, r io.ReaderAt) (head headTable, hhea hheaTable, maxp maxpTable, err error) {
	head, headErr := parseHead(dir.read(r, tagHead))
	hhea, hheaErr := parseHhea(dir.read(r, tagHhea))
	maxp, maxpErr := parseMaxp(dir.read(r, tagMaxp))
	if headErr != nil || hheaErr != nil || maxpErr != nil {
		return headTable{}, hheaTable{}, maxpTable{}, ErrMetricsTables
	}
	return head, hhea, maxp, nil
}

// readTTMetrics reads the head, hhea, maxp and hmtx tables into a new
// ttFont, returning it with the head and hhea tables.
func readTTMetrics(dir tableDir, r io.ReaderAt) (t *ttFont, head headTable, hhea hheaTable, err error) {
	head, hhea, maxp, err := parseMetricsTables(dir, r)
	if err != nil {
		return nil, headTable{}, hheaTable{}, err
	}
	upem := float64(head.unitsPerEm)
	if upem < 16 || upem > 16384 {
		return nil, headTable{}, hheaTable{}, ErrUnitsPerEm
	}
	t = &ttFont{scale: 1000 / upem, numGlyphs: int(maxp.numGlyphs), numHMetrics: int(hhea.numHMetrics)}
	for i := range t.bbox {
		t.bbox[i] = float64(head.bbox[i]) * t.scale
	}
	t.hmtx = dir.read(r, tagHmtx)
	if t.numHMetrics == 0 || len(t.hmtx) < 4*t.numHMetrics {
		return nil, headTable{}, hheaTable{}, ErrHmtx
	}
	return t, head, hhea, nil
}

// setLineMetrics sets the ascent, descent, line gap, x-height and cap
// height from the hhea and OS/2 tables (falling back to the bounding box).
func (t *ttFont) setLineMetrics(hhea hheaTable, os2 os2Table) {
	s := t.scale
	t.ascent = float64(hhea.ascender) * s
	t.descent = -float64(hhea.descender) * s
	t.lineGap = float64(hhea.lineGap) * s
	if t.ascent == 0 && t.descent == 0 && os2.hasWin {
		t.ascent = float64(os2.winAscent) * s
		t.descent = float64(os2.winDescent) * s
		t.lineGap = 0
	}
	if t.ascent == 0 && t.descent == 0 {
		t.ascent, t.descent = t.bbox[3], -t.bbox[1]
	}
	if t.descent < 0 {
		t.descent = -t.descent
	}
	if os2.hasHeights {
		t.xHeight = float64(os2.xHeight) * s
		t.capHeight = float64(os2.capHeight) * s
	}
}

// setPost sets the italic angle and underline position and thickness from
// the post table.
func (t *ttFont) setPost(b []byte) {
	t.ulPos, t.ulThick = 100, 50
	post, err := parsePost(b)
	if err != nil {
		return
	}
	t.italicAngle = float64(post.italicAngle) / 65536
	if th := float64(post.ulThick) * t.scale; th > 0 {
		t.ulPos = -float64(post.ulPos) * t.scale
		t.ulThick = th
	}
}

// measureHeights sets a missing x-height or cap height from the top of the
// outline of 'x' or 'H', or else from the ascent.
func (t *ttFont) measureHeights(dir tableDir, r io.ReaderAt, locFormat int) {
	if t.xHeight <= 0 {
		if t.xHeight = t.glyphYMax(dir, r, locFormat, 'x'); t.xHeight <= 0 {
			t.xHeight = 0.5 * t.ascent
		}
	}
	if t.capHeight <= 0 {
		if t.capHeight = t.glyphYMax(dir, r, locFormat, 'H'); t.capHeight <= 0 {
			t.capHeight = 0.7 * t.ascent
		}
	}
}

// glyphYMax returns the yMax of the glyph for ch, or 0 if it has none.
func (t *ttFont) glyphYMax(dir tableDir, r io.ReaderAt, locFormat int, ch rune) float64 {
	gid := t.lookup(ch)
	if gid == 0 {
		return 0
	}
	start, end := glyphRange(dir, r, locFormat, int(gid))
	if end-start < 10 {
		return 0
	}
	return float64(i16(dir.readRange(r, tagGlyf, start, 10), 8)) * t.scale
}

// glyphRange returns the byte range of a glyph within the glyf table.
func glyphRange(dir tableDir, r io.ReaderAt, locFormat, gid int) (start, end uint32) {
	if locFormat == 0 {
		b := dir.readRange(r, tagLoca, uint32(2*gid), 4)
		return 2 * uint32(u16(b, 0)), 2 * uint32(u16(b, 2))
	}
	b := dir.readRange(r, tagLoca, uint32(4*gid), 8)
	return u32(b, 0), u32(b, 4)
}

// pickCmap selects the best supported Unicode subtable and narrows t.cmap
// to it, so that lookups cannot read a neighboring subtable.
func (t *ttFont) pickCmap() {
	table := t.cmap
	t.cmap = nil
	best := 0
	n := int(u16(table, 2))
	for i := range n {
		rec := 4 + 8*i
		p, e := u16(table, rec), u16(table, rec+2)
		sub := cmapSubtable(table, int(u32(table, rec+4)))
		if sub == nil {
			continue
		}
		if pr := cmapPriority(p, e); pr > best {
			best = pr
			t.cmap, t.cmapFormat = sub, int(u16(sub, 0))
			t.symbol = p == 3 && e == 0
		}
	}
}

// cmapSubtable returns the supported subtable at off, cut to its declared
// length, or nil if the format is unsupported or the length overruns the table.
func cmapSubtable(table []byte, off int) []byte {
	var n int
	switch u16(table, off) {
	case 4, 6:
		n = int(u16(table, off+2))
	case 12:
		n = int(u32(table, off+4))
	default:
		return nil
	}
	if off < 0 || n <= 0 || n > len(table)-off {
		return nil
	}
	return table[off : off+n]
}

// cmapPriority ranks a cmap subtable by platform and encoding id (higher
// is preferred; 0 is not a Unicode subtable).
func cmapPriority(p, e uint16) int {
	switch p {
	case 0:
		switch e {
		case 4:
			return 6
		case 6:
			return 5
		case 3:
			return 3
		}
		return 2
	case 3:
		switch e {
		case 10:
			return 7
		case 1:
			return 4
		case 0:
			return 1
		}
	}
	return 0
}

func (t *ttFont) lookup(r rune) uint16 {
	if r < 0 || t.cmapFormat == 0 {
		return 0
	}
	g := t.lookupRaw(uint32(r))
	if g == 0 && t.symbol && r < 0x100 {
		g = t.lookupRaw(uint32(r) + 0xF000)
	}
	if int(g) >= t.numGlyphs {
		return 0
	}
	return g
}

func (t *ttFont) lookupRaw(c uint32) uint16 {
	b := t.cmap
	switch t.cmapFormat {
	case 4:
		return cmap4Lookup(b, 0, c)
	case 6:
		first := uint32(u16(b, 6))
		if c < first || c-first >= uint32(u16(b, 8)) {
			return 0
		}
		return u16(b, 10+2*int(c-first))
	case 12:
		return cmap12Lookup(b, 0, c)
	}
	return 0
}

// cmap4Lookup looks c up in the format 4 subtable at offset o of b.
func cmap4Lookup(b []byte, o int, c uint32) uint16 {
	if c > 0xFFFF {
		return 0
	}
	segX2 := int(u16(b, o+6))
	segs := segX2 / 2
	ends := o + 14
	starts := ends + segX2 + 2
	deltas := starts + segX2
	ranges := deltas + segX2
	if ranges+segX2 > len(b) {
		return 0 // truncated: the zero reads below would map c to glyph c
	}
	lo, hi := 0, segs
	for lo < hi {
		m := (lo + hi) / 2
		if uint32(u16(b, ends+2*m)) < c {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo >= segs {
		return 0
	}
	start := uint32(u16(b, starts+2*lo))
	if start > c {
		return 0
	}
	delta := u16(b, deltas+2*lo)
	ro := int(u16(b, ranges+2*lo))
	if ro == 0 {
		return uint16(c) + delta
	}
	g := u16(b, ranges+2*lo+ro+2*int(c-start))
	if g == 0 {
		return 0
	}
	return g + delta
}

// cmap12Lookup looks c up in the format 12 subtable at offset o of b.
func cmap12Lookup(b []byte, o int, c uint32) uint16 {
	n := int(u32(b, o+12))
	groups := o + 16
	if n < 0 || groups > len(b) || n > (len(b)-groups)/12 {
		return 0
	}
	lo, hi := 0, n
	for lo < hi {
		m := (lo + hi) / 2
		if u32(b, groups+12*m+4) < c {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo >= n {
		return 0
	}
	start := u32(b, groups+12*lo)
	if start > c {
		return 0
	}
	g := u32(b, groups+12*lo+8) + (c - start)
	if g > 0xFFFF {
		return 0
	}
	return uint16(g)
}

func (t *ttFont) advance(gid uint16) float64 {
	i := int(gid)
	if i >= t.numHMetrics {
		i = t.numHMetrics - 1
	}
	return float64(u16(t.hmtx, 4*i)) * t.scale
}
