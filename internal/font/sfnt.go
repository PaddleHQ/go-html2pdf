package font

import (
	"encoding/binary"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
)

// Bounds-checked big-endian accessors: out-of-range reads yield zero so that
// malformed fonts degrade instead of panicking.

func u16(b []byte, i int) uint16 {
	if i < 0 || i+2 > len(b) {
		return 0
	}
	return binary.BigEndian.Uint16(b[i:])
}

func i16(b []byte, i int) int16 { return int16(u16(b, i)) }

func u32(b []byte, i int) uint32 {
	if i < 0 || i+4 > len(b) {
		return 0
	}
	return binary.BigEndian.Uint32(b[i:])
}

// reader is a big-endian cursor over a table or a WOFF2 stream. The first
// read past the end sets a sticky error and every read after it yields zero.
type reader struct {
	b   []byte
	pos int
	bad bool
}

func newReader(b []byte) *reader { return &reader{b: b} }

func (r *reader) advance(n int) bool {
	if r.bad || n < 0 || n > len(r.b)-r.pos {
		r.fail()
		return false
	}
	r.pos += n
	return true
}

// fail sets the sticky error and leaves nothing to read.
func (r *reader) fail() {
	r.bad = true
	r.pos = len(r.b)
}

func (r *reader) skip(n int) { r.advance(n) }

// bytes returns the next n bytes, or nil past the end.
func (r *reader) bytes(n int) []byte {
	if !r.advance(n) {
		return nil
	}
	return r.b[r.pos-n : r.pos]
}

func (r *reader) u8() uint8 {
	if !r.advance(1) {
		return 0
	}
	return r.b[r.pos-1]
}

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
	macStyle   uint16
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
	h.macStyle = r.u16()
	r.skip(4)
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
	weightClass, widthClass uint16
	fsSelection             uint16
	winAscent, winDescent   uint16
	xHeight, capHeight      int16
	hasStyle, hasWin        bool
	hasHeights              bool
}

func parseOS2(b []byte) os2Table {
	r := newReader(b)
	var o os2Table
	version := r.u16()
	r.skip(2)
	o.weightClass, o.widthClass = r.u16(), r.u16()
	r.skip(54)
	o.fsSelection = r.u16()
	o.hasStyle = r.err() == nil
	r.skip(10)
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

func put16(b []byte, i int, v uint16) { binary.BigEndian.PutUint16(b[i:], v) }

func put32(b []byte, i int, v uint32) { binary.BigEndian.PutUint32(b[i:], v) }

type tableRec struct{ offset, length uint32 }

type tableDir map[string]tableRec

const maxTableSize = 512 << 20

// File signatures: the first four bytes of a font file.
const (
	sigTrueType   = 0x00010000
	sigAppleTrue  = 0x74727565 // 'true'
	sigOpenType   = 0x4F54544F // 'OTTO'
	sigCollection = 0x74746366 // 'ttcf'
	sigWOFF       = 0x774F4646 // 'wOFF'
	sigWOFF2      = 0x774F4632 // 'wOF2'
)

// IsFont reports whether data starts with the signature of a font AddData
// accepts (TrueType, OpenType, a collection, WOFF or WOFF2), without reading
// further, so that a caller can reject other data cheaply.
func IsFont(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	switch binary.BigEndian.Uint32(data) {
	case sigTrueType, sigAppleTrue, sigOpenType, sigCollection, sigWOFF, sigWOFF2:
		return true
	}
	return false
}

// Table tags.
const (
	tagCFF  = "CFF "
	tagCFF2 = "CFF2"
	tagCBDT = "CBDT"
	tagCmap = "cmap"
	tagCOLR = "COLR"
	tagCPAL = "CPAL"
	tagCvt  = "cvt "
	tagFpgm = "fpgm"
	tagGDEF = "GDEF"
	tagGPOS = "GPOS"
	tagGlyf = "glyf"
	tagHead = "head"
	tagHhea = "hhea"
	tagHmtx = "hmtx"
	tagKern = "kern"
	tagLoca = "loca"
	tagMaxp = "maxp"
	tagName = "name"
	tagOS2  = "OS/2"
	tagPost = "post"
	tagPrep = "prep"
	tagSbix = "sbix"
)

var (
	errNotSFNT        = errors.New("font: not a TrueType/OpenType file")
	errTruncated      = errors.New("font: table truncated")
	errMetricsTables  = errors.New("font: head/hhea/maxp table missing or truncated")
	errUnitsPerEm     = errors.New("font: bad unitsPerEm")
	errHmtx           = errors.New("font: hmtx table missing or truncated")
	errNoGlyf         = errors.New("font: no TrueType (glyf) or CFF outlines; bitmap-only fonts are not supported")
	errRequiredTables = errors.New("font: required tables missing")
)

// faceOffsets returns the offset of every sfnt table directory in the file:
// one for a plain font, one per face for a TrueType collection.
func faceOffsets(r io.ReaderAt) ([]uint32, error) {
	var h [12]byte
	if _, err := r.ReadAt(h[:], 0); err != nil {
		return nil, errNotSFNT
	}
	switch u32(h[:], 0) {
	case sigTrueType, sigAppleTrue, sigOpenType:
		return []uint32{0}, nil
	case sigCollection:
		n := int(u32(h[:], 8))
		if n <= 0 || n > 4096 || !within(r, 12, 4*int64(n)) {
			return nil, errNotSFNT
		}
		buf := make([]byte, 4*n)
		if _, err := r.ReadAt(buf, 12); err != nil {
			return nil, errNotSFNT
		}
		offs := make([]uint32, 0, n)
		seen := make(map[uint32]bool, n)
		for i := range n {
			if off := u32(buf, 4*i); !seen[off] {
				seen[off] = true
				offs = append(offs, off)
			}
		}
		return offs, nil
	}
	return nil, errNotSFNT
}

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

func (d tableDir) has(tags ...string) bool {
	for _, t := range tags {
		if _, ok := d[t]; !ok {
			return false
		}
	}
	return true
}

// within reports whether n bytes at off lie inside r, when r knows its
// size (bytes.Reader, io.SectionReader). Checking before allocating stops a
// tiny malformed font from claiming tables of hundreds of megabytes.
func within(r io.ReaderAt, off, n int64) bool {
	if c, ok := r.(*cachedReader); ok {
		r = c.ReaderAt
	}
	if s, ok := r.(interface{ Size() int64 }); ok {
		return off >= 0 && n >= 0 && off+n <= s.Size()
	}
	return true
}

// tableCache memoizes the tables read from one font file, so that the faces
// of a collection that share tables read them once, and caps the bytes read
// at a multiple of the file size. Cached slices must not be modified.
type tableCache struct {
	mu    sync.Mutex
	tabs  map[tableRec][]byte
	spent int64
	limit int64
}

const (
	cacheBudgetFactor = 4
	unknownSize       = 1 << 60
)

func newTableCache(size int64) *tableCache {
	return &tableCache{tabs: map[tableRec][]byte{}, limit: cacheBudgetFactor * size}
}

// cachedReader reads whole tables through a tableCache.
type cachedReader struct {
	io.ReaderAt
	cache *tableCache
}

// readerSize returns the size of r, or a very large value if r does not
// know it.
func readerSize(r io.ReaderAt) int64 {
	if s, ok := r.(interface{ Size() int64 }); ok {
		return s.Size()
	}
	return unknownSize
}

func (c *cachedReader) table(rec tableRec) []byte {
	c.cache.mu.Lock()
	defer c.cache.mu.Unlock()
	if b, ok := c.cache.tabs[rec]; ok {
		return b
	}
	if c.cache.spent+int64(rec.length) > c.cache.limit {
		return nil
	}
	b := readTable(c.ReaderAt, rec)
	if b != nil {
		c.cache.spent += int64(rec.length)
		c.cache.tabs[rec] = b
	}
	return b
}

func readTable(r io.ReaderAt, rec tableRec) []byte {
	buf := make([]byte, rec.length)
	if _, err := r.ReadAt(buf, int64(rec.offset)); err != nil {
		return nil
	}
	return buf
}

// read returns the table's bytes, or nil if it is absent or unreadable.
func (d tableDir) read(r io.ReaderAt, tag string) []byte {
	rec, ok := d[tag]
	if !ok || rec.length == 0 || rec.length > maxTableSize || !within(r, int64(rec.offset), int64(rec.length)) {
		return nil
	}
	if c, ok := r.(*cachedReader); ok {
		return c.table(rec)
	}
	return readTable(r, rec)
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

const (
	nameFamily        = 1
	nameSubfamily     = 2
	namePostScript    = 6
	nameTypoFamily    = 16
	nameTypoSubfamily = 17
)

// parseNames extracts the name records we care about, preferring English
// Windows strings, then English Macintosh, then Unicode-platform ones.
func parseNames(b []byte) map[uint16]string {
	out := map[uint16]string{}
	rank := map[uint16]int{}
	count := int(u16(b, 2))
	strOff := int(u16(b, 4))
	for i := range count {
		rec := 6 + 12*i
		platform, enc, lang, id := u16(b, rec), u16(b, rec+2), u16(b, rec+4), u16(b, rec+6)
		if !wantedName(id) {
			continue
		}
		rk := nameRank(platform, enc, lang)
		if rk == 0 || rk <= rank[id] {
			continue
		}
		start := strOff + int(u16(b, rec+10))
		end := start + int(u16(b, rec+8))
		if start < 0 || end > len(b) || start >= end {
			continue
		}
		if s := strings.TrimSpace(decodeName(platform, b[start:end])); s != "" {
			out[id], rank[id] = s, rk
		}
	}
	return out
}

// wantedName reports whether parseNames keeps name records with this id.
func wantedName(id uint16) bool {
	switch id {
	case nameFamily, nameSubfamily, namePostScript, nameTypoFamily, nameTypoSubfamily:
		return true
	}
	return false
}

// nameRank ranks a name record's platform, encoding and language (higher is
// preferred), or returns 0 for a record that is not used.
func nameRank(platform, enc, lang uint16) int {
	switch {
	case platform == 3 && (enc == 1 || enc == 10 || enc == 0):
		if lang == 0x409 {
			return 5
		}
		return 2
	case platform == 1 && enc == 0:
		if lang == 0 {
			return 4
		}
		return 1
	case platform == 0:
		return 3
	}
	return 0
}

// decodeName decodes a name string: Mac Roman on the Macintosh platform,
// UTF-16BE otherwise.
func decodeName(platform uint16, b []byte) string {
	if platform == 1 {
		return decodeMacRoman(b)
	}
	return decodeUTF16BE(b)
}

func decodeUTF16BE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// decodeMacRoman decodes Mac OS Roman, the encoding of Macintosh-platform
// names.
func decodeMacRoman(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		sb.WriteRune(charmap.Macintosh.DecodeByte(c))
	}
	return sb.String()
}

// scanFace reads just enough of a face (table directory, name, OS/2, head)
// to describe it for matching. The heavy tables are left for Face.load.
func scanFace(r io.ReaderAt, off uint32) (*Face, error) {
	dir, err := readDir(r, off)
	if err != nil {
		return nil, err
	}
	if err := dir.outlines(); err != nil {
		return nil, err
	}
	if !dir.has(tagHead, tagHhea, tagMaxp, tagHmtx) {
		return nil, errRequiredTables
	}
	f := &Face{src: &source{offset: off}, weight: 400, width: 5}
	f.colorBitmaps = dir.has(tagSbix) || dir.has(tagCBDT)
	f.colorLayers = dir.has(tagCOLR) && dir.has(tagCPAL)
	f.setNames(parseNames(dir.read(r, tagName)))

	head, err := parseHead(dir.readRange(r, tagHead, 0, 54))
	if err != nil {
		return nil, errMetricsTables
	}
	f.bold, f.italic = head.macStyle&1 != 0, head.macStyle&2 != 0
	// Only the leading 64 bytes (through fsSelection) are needed.
	rec := dir[tagOS2]
	if os2 := parseOS2(dir.readRange(r, tagOS2, 0, min(rec.length, 64))); os2.hasStyle {
		f.setOS2Style(os2)
	} else if f.bold {
		f.weight = 700
	}
	return f, nil
}

// setNames sets the face's family, subfamily and PostScript names from its
// name records.
func (f *Face) setNames(names map[uint16]string) {
	f.legacyFamily = names[nameFamily]
	f.family, f.subfamily = names[nameTypoFamily], names[nameTypoSubfamily]
	if f.family == "" {
		f.family, f.subfamily = f.legacyFamily, names[nameSubfamily]
	}
	if f.subfamily == "" {
		f.subfamily = names[nameSubfamily]
	}
	f.psName = names[namePostScript]
}

// setOS2Style sets the face's weight, width and italic flag from its OS/2
// table.
func (f *Face) setOS2Style(os2 os2Table) {
	if w := int(os2.weightClass); w > 0 {
		if w < 10 { // some old fonts use 1..9
			w *= 100
		}
		f.weight = w
		f.bold = w >= 600
	}
	if w := int(os2.widthClass); w >= 1 && w <= 9 {
		f.width = w
	}
	f.italic = f.italic || os2.fsSelection&0x201 != 0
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
	longLoca   bool
	outlines   OutlineFormat
	dir        tableDir   // for reading the tables loadTT leaves unread
	gids       glyphCache // resolved GlyphID results, see Face.GlyphID
	kernOnce   sync.Once  // reads kern, on the first Face.Kern call
	kern       *kerning   // nil without kerning data

	metrics
}

func loadTT(r io.ReaderAt, off uint32) (*ttFont, error) {
	dir, err := readDir(r, off)
	if err != nil {
		return nil, err
	}
	if err := dir.outlines(); err != nil {
		return nil, err
	}
	t, head, hhea, err := readTTMetrics(dir, r)
	if err != nil {
		return nil, err
	}

	t.dir = dir
	t.longLoca = head.locFormat != 0
	t.setLineMetrics(hhea, parseOS2(dir.read(r, tagOS2)))
	t.setPost(dir.read(r, tagPost))

	t.cmap = dir.read(r, tagCmap)
	t.pickCmap()

	if !dir.has(tagGlyf, tagLoca) {
		if err := checkCFF(dir, r); err != nil {
			return nil, err
		}
		t.outlines = OutlineCFF
		t.defaultHeights()
		return t, nil
	}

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
		return headTable{}, hheaTable{}, maxpTable{}, errMetricsTables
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
		return nil, headTable{}, hheaTable{}, errUnitsPerEm
	}
	t = &ttFont{scale: 1000 / upem, numGlyphs: int(maxp.numGlyphs), numHMetrics: min(int(hhea.numHMetrics), int(maxp.numGlyphs))}
	for i := range t.bbox {
		t.bbox[i] = float64(head.bbox[i]) * t.scale
	}
	t.hmtx = dir.read(r, tagHmtx)
	if t.numHMetrics == 0 || len(t.hmtx) < 4*t.numHMetrics {
		return nil, headTable{}, hheaTable{}, errHmtx
	}
	return t, head, hhea, nil
}

// defaultHeights sets a missing x-height or cap height from the ascent.
func (t *ttFont) defaultHeights() {
	if t.xHeight <= 0 {
		t.xHeight = 0.5 * t.ascent
	}
	if t.capHeight <= 0 {
		t.capHeight = 0.7 * t.ascent
	}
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
	lo := sort.Search(segs, func(m int) bool { return uint32(u16(b, ends+2*m)) >= c })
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
	lo := sort.Search(n, func(m int) bool { return u32(b, groups+12*m+4) >= c })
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

// outlines reports whether the face has outlines this package can use:
// TrueType (glyf and loca) or CFF.
func (d tableDir) outlines() error {
	switch {
	case d.has(tagGlyf, tagLoca), d.has(tagCFF):
		return nil
	case d.has(tagCFF2):
		return errCFF2
	}
	return errNoGlyf
}

// checkCFF validates the start of the CFF table (header, Name INDEX and Top
// DICT) when a face is loaded, without reading the whole table.
func checkCFF(dir tableDir, r io.ReaderAt) error {
	rec, ok := dir[tagCFF]
	if !ok {
		return errNoCFF
	}
	b := dir.readRange(r, tagCFF, 0, min(rec.length, 64<<10))
	if b == nil {
		return errCFF
	}
	_, err := parseCFFHeader(b)
	return err
}

// tableChecksum is the sfnt checksum of b: the sum of its big-endian 32-bit
// words, the last one padded with zeros.
func tableChecksum(b []byte) uint32 {
	var sum uint32
	for i := 0; i < len(b); i += 4 {
		var w [4]byte
		copy(w[:], b[i:])
		sum += binary.BigEndian.Uint32(w[:])
	}
	return sum
}

// sfntTable is one table of a font being reassembled.
type sfntTable struct {
	tag  string
	data []byte
}

// assembleSFNT serializes tables into an sfnt with the given flavor
// (sigTrueType, sigAppleTrue or sigOpenType), sorted by tag, 4-byte aligned, with
// correct table checksums and head.checkSumAdjustment.
func assembleSFNT(flavor uint32, tables []sfntTable) []byte {
	sort.Slice(tables, func(i, j int) bool { return tables[i].tag < tables[j].tag })
	n := len(tables)
	entrySelector := 0
	for 1<<(entrySelector+1) <= n {
		entrySelector++
	}
	searchRange := 16 << entrySelector
	size := 12 + 16*n
	for _, t := range tables {
		size += (len(t.data) + 3) &^ 3
	}
	out := make([]byte, size)
	put32(out, 0, flavor)
	put16(out, 4, uint16(n))
	put16(out, 6, uint16(searchRange))
	put16(out, 8, uint16(entrySelector))
	put16(out, 10, uint16(16*n-searchRange))
	off := 12 + 16*n
	headOff := -1
	for i, t := range tables {
		rec := 12 + 16*i
		copy(out[rec:rec+4], t.tag)
		copy(out[off:], t.data)
		if t.tag == tagHead && len(t.data) >= 12 {
			headOff = off
			put32(out, off+8, 0) // checksummed as zero
		}
		put32(out, rec+4, tableChecksum(out[off:off+len(t.data)]))
		put32(out, rec+8, uint32(off))
		put32(out, rec+12, uint32(len(t.data)))
		off += (len(t.data) + 3) &^ 3
	}
	if headOff >= 0 {
		put32(out, headOff+8, 0xB1B0AFBA-tableChecksum(out))
	}
	return out
}
