package font

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/google/brotli/go/brotli"
)

// WOFF2 decoding, following https://www.w3.org/TR/WOFF2/.

// woff2KnownTags are the table tags a WOFF2 directory can refer to by index.
var woff2KnownTags = [63]string{
	tagCmap, tagHead, tagHhea, tagHmtx, tagMaxp, tagName, tagOS2, tagPost, tagCvt,
	tagFpgm, tagGlyf, tagLoca, tagPrep, tagCFF, "VORG", "EBDT", "EBLC", "gasp",
	"hdmx", tagKern, "LTSH", "PCLT", "VDMX", "vhea", "vmtx", "BASE", tagGDEF,
	tagGPOS, "GSUB", "EBSC", "JSTF", "MATH", tagCBDT, "CBLC", "COLR", "CPAL",
	"SVG ", tagSbix, "acnt", "avar", "bdat", "bloc", "bsln", "cvar", "fdsc",
	"feat", "fmtx", "fvar", "gvar", "hsty", "just", "lcar", "mort", "morx",
	"opbd", "prop", "trak", "Zapf", "Silf", "Glat", "Gloc", "Feat", "Sill",
}

// woff2Reader reads the WOFF2 primitive types from a byte slice. Reading
// past the end sets err and yields zeros.
type woff2Reader struct {
	b   []byte
	pos int
	err error
}

func (r *woff2Reader) fail() {
	if r.err == nil {
		r.err = errWOFF2
	}
}

func (r *woff2Reader) bytes(n int) []byte {
	if n < 0 || n > len(r.b)-r.pos {
		r.fail()
		r.pos = len(r.b)
		return nil
	}
	b := r.b[r.pos : r.pos+n]
	r.pos += n
	return b
}

func (r *woff2Reader) u8() uint8 {
	if b := r.bytes(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *woff2Reader) u16() uint16 {
	if b := r.bytes(2); b != nil {
		return u16(b, 0)
	}
	return 0
}

func (r *woff2Reader) u32() uint32 {
	if b := r.bytes(4); b != nil {
		return u32(b, 0)
	}
	return 0
}

// base128 reads a UIntBase128.
func (r *woff2Reader) base128() uint32 {
	var v uint32
	for i := range 5 {
		c := r.u8()
		if i == 0 && c == 0x80 || v&0xFE000000 != 0 { // leading zeros, overflow
			r.fail()
			return 0
		}
		v = v<<7 | uint32(c&0x7f)
		if c&0x80 == 0 {
			return v
		}
	}
	r.fail()
	return 0
}

// u255 reads a 255UInt16.
func (r *woff2Reader) u255() int {
	switch c := r.u8(); c {
	case 253:
		return int(r.u16())
	case 254:
		return int(r.u8()) + 253*2
	case 255:
		return int(r.u8()) + 253
	default:
		return int(c)
	}
}

type woff2Entry struct {
	tag         string
	origLen     uint32
	length      uint32 // of the (possibly transformed) data in the stream
	transformed bool
	data        []byte
}

// decodeWOFF2 decodes a WOFF2 font.
func decodeWOFF2(data []byte, limit int) ([]byte, error) {
	r := &woff2Reader{b: data}
	flavor, numTables, compressedSize, err := readWOFF2Header(r, len(data))
	if err != nil {
		return nil, err
	}
	entries, streamSize, err := readWOFF2Directory(r, numTables, limit)
	if err != nil {
		return nil, err
	}
	// Real fonts compress about 20 times at most; the reference decoder
	// refuses a ratio above 100 as a bomb.
	if streamSize > 100*int64(len(data)) {
		return nil, errLarge
	}
	byTag := map[string]*woff2Entry{}
	for i := range entries {
		byTag[entries[i].tag] = &entries[i]
	}
	if err := checkGlyfLoca(byTag[tagGlyf], byTag[tagLoca]); err != nil {
		return nil, err
	}
	if err := readWOFF2Stream(r, entries, compressedSize, streamSize); err != nil {
		return nil, err
	}
	if err := untransformGlyf(byTag[tagGlyf], byTag[tagLoca], limit); err != nil {
		return nil, err
	}
	if err := untransformHmtx(byTag); err != nil {
		return nil, err
	}
	return assembleWOFF2(flavor, entries, limit)
}

// assembleWOFF2 builds the sfnt from the decoded tables, if it fits in limit.
func assembleWOFF2(flavor uint32, entries []woff2Entry, limit int) ([]byte, error) {
	tables := make([]sfntTable, len(entries))
	total := int64(12 + 16*len(entries))
	for i, e := range entries {
		tables[i] = sfntTable{e.tag, e.data}
		total += (int64(len(e.data)) + 3) &^ 3
	}
	if total > int64(limit) {
		return nil, errLarge
	}
	return assembleSFNT(flavor, tables), nil
}

// readWOFF2Header reads the WOFF2 header of a file of the given size,
// returning the sfnt flavor, the number of tables and the size of the
// compressed stream.
func readWOFF2Header(r *woff2Reader, size int) (flavor uint32, numTables int, compressedSize uint32, err error) {
	if r.u32() != 0x774F4632 { // 'wOF2'
		return 0, 0, 0, errWOFF2
	}
	flavor = r.u32()
	length := r.u32()
	numTables = int(r.u16())
	r.u16() // reserved
	r.u32() // totalSfntSize: advisory
	compressedSize = r.u32()
	r.bytes(24) // version, metadata and private blocks
	if r.err != nil || int64(length) != int64(size) || numTables == 0 {
		return 0, 0, 0, errWOFF2
	}
	if flavor == 0x74746366 { // 'ttcf'
		return 0, 0, 0, fmt.Errorf("%w: font collections are not supported", errWOFF2)
	}
	return flavor, numTables, compressedSize, nil
}

// readWOFF2Directory reads the table directory, returning its entries and
// the total size of the decompressed stream. It fails if the stream or the
// decoded font would be larger than limit.
func readWOFF2Directory(r *woff2Reader, numTables, limit int) ([]woff2Entry, int64, error) {
	entries := make([]woff2Entry, numTables)
	seen := map[string]bool{}
	var streamSize, total int64 = 0, int64(12 + 16*numTables)
	for i := range entries {
		e := &entries[i]
		if err := readWOFF2Entry(r, e); err != nil {
			return nil, 0, err
		}
		if r.err != nil || seen[e.tag] {
			return nil, 0, errWOFF2
		}
		seen[e.tag] = true
		streamSize += int64(e.length)
		total += (int64(e.origLen) + 3) &^ 3
		if streamSize > int64(limit) || total > int64(limit) {
			return nil, 0, errLarge
		}
	}
	return entries, streamSize, nil
}

// readWOFF2Entry reads one table directory entry.
func readWOFF2Entry(r *woff2Reader, e *woff2Entry) error {
	flags := r.u8()
	if idx := flags & 63; idx == 63 {
		e.tag = string(r.bytes(4))
	} else {
		e.tag = woff2KnownTags[idx]
	}
	e.origLen = r.base128()
	if err := e.setTransform(flags >> 6); err != nil {
		return err
	}
	e.length = e.origLen
	if e.transformed {
		e.length = r.base128()
		if e.tag == tagLoca && e.length != 0 {
			return errWOFF2
		}
	}
	return nil
}

// setTransform records whether the table is transformed, given the
// transformation version of its directory entry.
func (e *woff2Entry) setTransform(version byte) error {
	switch e.tag {
	case tagGlyf, tagLoca:
		e.transformed = version == 0
		if version != 0 && version != 3 {
			return errWOFF2
		}
	case tagHmtx:
		e.transformed = version == 1
		if version > 1 {
			return errWOFF2
		}
	default:
		if version != 0 {
			return errWOFF2
		}
	}
	return nil
}

// checkGlyfLoca checks that glyf and loca are both present (or both
// absent) and transformed alike.
func checkGlyfLoca(glyf, loca *woff2Entry) error {
	if (glyf != nil) != (loca != nil) || glyf != nil && glyf.transformed != loca.transformed {
		return errWOFF2
	}
	return nil
}

// readWOFF2Stream decompresses the table data and hands each entry its
// part of it.
func readWOFF2Stream(r *woff2Reader, entries []woff2Entry, compressedSize uint32, streamSize int64) error {
	compressed := r.bytes(int(compressedSize))
	if r.err != nil {
		return errWOFF2
	}
	stream, err := decodeBrotli(compressed, streamSize)
	if err != nil {
		return err
	}
	off := 0
	for i := range entries {
		e := &entries[i]
		e.data = stream[off : off+int(e.length)]
		off += int(e.length)
	}
	return nil
}

// decodeBrotli decompresses src, which must expand to exactly size bytes.
// It decodes at most one byte past size, so a stream that inflates beyond
// its declared size is refused without being expanded.
func decodeBrotli(src []byte, size int64) (out []byte, err error) {
	// The decoder panics on some internal error codes; a malformed font
	// must not crash the caller.
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("%w: %v", errWOFF2, r)
		}
	}()
	errSize := fmt.Errorf("%w: decompressed data does not match the table directory", errWOFF2)
	br := brotli.NewReader(bytes.NewReader(src))
	defer func() { _ = br.Close() }()
	out = make([]byte, size)
	if _, rerr := io.ReadFull(br, out); rerr != nil {
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			return nil, errSize
		}
		return nil, fmt.Errorf("%w: %v", errWOFF2, rerr)
	}
	var extra [1]byte
	switch _, rerr := io.ReadFull(br, extra[:]); {
	case rerr == nil:
		return nil, errSize
	case !errors.Is(rerr, io.EOF):
		return nil, fmt.Errorf("%w: %v", errWOFF2, rerr)
	}
	return out, nil
}

// untransformGlyf reverses the glyf transform, if glyf (and so loca) is
// transformed.
func untransformGlyf(glyf, loca *woff2Entry, limit int) error {
	if glyf == nil || !glyf.transformed {
		return nil
	}
	g, l, err := reconstructGlyf(glyf.data, limit)
	if err != nil {
		return err
	}
	if len(l) != int(loca.origLen) {
		return fmt.Errorf("%w: loca size mismatch", errWOFF2)
	}
	glyf.data, loca.data = g, l
	return nil
}

// untransformHmtx reverses the hmtx transform, if hmtx is transformed.
func untransformHmtx(byTag map[string]*woff2Entry) error {
	hmtx := byTag[tagHmtx]
	if hmtx == nil || !hmtx.transformed {
		return nil
	}
	glyf, loca := byTag[tagGlyf], byTag[tagLoca]
	if glyf == nil {
		return errWOFF2
	}
	hd, hh, mp, err := hmtxInputs(byTag)
	if err != nil {
		return err
	}
	h, err := reconstructHmtx(hmtx.data, glyf.data, loca.data, hd, hh, mp)
	if err != nil {
		return err
	}
	if len(h) != int(hmtx.origLen) {
		return fmt.Errorf("%w: hmtx size mismatch", errWOFF2)
	}
	hmtx.data = h
	return nil
}

// hmtxInputs parses the head, hhea and maxp tables the hmtx transform needs.
func hmtxInputs(byTag map[string]*woff2Entry) (hd headTable, hh hheaTable, mp maxpTable, err error) {
	hhea, maxp, head := byTag[tagHhea], byTag[tagMaxp], byTag[tagHead]
	if hhea == nil || maxp == nil || head == nil {
		return hd, hh, mp, errWOFF2
	}
	hd, hderr := parseHead(head.data)
	hh, hherr := parseHhea(hhea.data)
	mp, mperr := parseMaxp(maxp.data)
	if hderr != nil || hherr != nil || mperr != nil {
		return hd, hh, mp, errWOFF2
	}
	return hd, hh, mp, nil
}

// glyfTransform is a transformed glyf table being decoded: its header and
// its streams.
type glyfTransform struct {
	numGlyphs   int
	indexFormat uint16

	nContours, nPoints, flags, glyphs, composites, bboxes, instrs *woff2Reader

	overlap    []byte // overlapSimpleBitmap, or nil
	bboxBitmap []byte

	// The points of the current simple glyph, reused from glyph to glyph.
	xs, ys  []int
	onCurve []bool
}

// init reads the header of a transformed glyf table and splits the rest
// into its streams.
func (t *glyfTransform) init(b []byte) error {
	hdr := &woff2Reader{b: b}
	hdr.u16() // reserved
	options := hdr.u16()
	t.numGlyphs = int(hdr.u16())
	t.indexFormat = hdr.u16()
	var sizes [7]int
	for i := range sizes {
		sizes[i] = int(hdr.u32())
	}
	if hdr.err != nil || t.indexFormat > 1 {
		return errWOFF2
	}
	var streams [7]*woff2Reader // nContour, nPoints, flag, glyph, composite, bbox, instruction
	for i, n := range sizes {
		streams[i] = &woff2Reader{b: hdr.bytes(n)}
	}
	if options&1 != 0 {
		t.overlap = hdr.bytes((t.numGlyphs + 7) / 8)
	}
	if hdr.err != nil {
		return errWOFF2
	}
	t.nContours, t.nPoints, t.flags, t.glyphs = streams[0], streams[1], streams[2], streams[3]
	t.composites, t.bboxes, t.instrs = streams[4], streams[5], streams[6]
	t.bboxBitmap = t.bboxes.bytes(4 * ((t.numGlyphs + 31) / 32))
	if t.bboxes.err != nil {
		return errWOFF2
	}
	return nil
}

// reconstructGlyf reverses the WOFF2 glyf transform, returning the glyf and
// loca tables.
func reconstructGlyf(b []byte, limit int) (glyf, loca []byte, err error) {
	var t glyfTransform
	if err := t.init(b); err != nil {
		return nil, nil, err
	}
	locaOffs := make([]int, t.numGlyphs+1)
	var out []byte
	for g := range t.numGlyphs {
		locaOffs[g] = len(out)
		start := len(out)
		if out, err = t.appendGlyph(out, g); err != nil {
			return nil, nil, err
		}
		// Pad each glyph to four bytes, which also keeps short loca
		// offsets even.
		for (len(out)-start)%4 != 0 {
			out = append(out, 0)
		}
		if len(out) > limit {
			return nil, nil, errLarge
		}
	}
	locaOffs[t.numGlyphs] = len(out)
	if loca, err = buildLoca(locaOffs, t.indexFormat, len(out)); err != nil {
		return nil, nil, err
	}
	return out, loca, nil
}

// appendGlyph decodes glyph g and appends it in the glyf format.
func (t *glyfTransform) appendGlyph(out []byte, g int) ([]byte, error) {
	nc := int(int16(t.nContours.u16()))
	hasBBox := t.bboxBitmap[g>>3]&(0x80>>(g&7)) != 0
	var err error
	switch {
	case nc == 0:
		if hasBBox {
			return nil, errWOFF2
		}
	case nc > 0:
		out, err = t.appendSimpleGlyph(out, g, nc, hasBBox)
	case nc == -1:
		out, err = t.appendCompositeGlyph(out, hasBBox)
	default:
		return nil, errWOFF2
	}
	if err != nil {
		return nil, err
	}
	if t.nContours.err != nil {
		return nil, errWOFF2
	}
	return out, nil
}

// appendSimpleGlyph decodes simple glyph g, of nc contours: contour end
// points, then the points.
func (t *glyfTransform) appendSimpleGlyph(out []byte, g, nc int, hasBBox bool) ([]byte, error) {
	if nc > len(t.nPoints.b)-t.nPoints.pos {
		return nil, errWOFF2
	}
	ends := make([]int, nc)
	total, err := t.readEndPoints(ends)
	if err != nil {
		return nil, err
	}
	t.readPoints(total)
	ilen := t.glyphs.u255()
	instr := t.instrs.bytes(ilen)
	bb := t.simpleBBox(hasBBox, total)
	if t.flags.err != nil || t.glyphs.err != nil || t.instrs.err != nil || t.bboxes.err != nil {
		return nil, errWOFF2
	}
	out = appendBE16(out, nc, bb[0], bb[1], bb[2], bb[3])
	for _, e := range ends {
		out = appendBE16(out, e)
	}
	out = appendBE16(out, ilen)
	out = append(out, instr...)
	firstFlag := byte(0)
	if len(t.overlap) != 0 && t.overlap[g>>3]&(0x80>>(g&7)) != 0 {
		firstFlag = 0x40 // OVERLAP_SIMPLE
	}
	return appendSimpleOutline(out, t.xs, t.ys, t.onCurve, firstFlag), nil
}

// readEndPoints reads the point counts of len(ends) contours, setting the
// end point index of each contour and returning the total number of points.
func (t *glyfTransform) readEndPoints(ends []int) (total int, err error) {
	for c := range ends {
		total += t.nPoints.u255()
		ends[c] = total - 1
	}
	if t.nPoints.err != nil || total > 0xFFFF || total > len(t.flags.b)-t.flags.pos {
		return 0, errWOFF2
	}
	return total, nil
}

// readPoints reads the flags and coordinates of n points into t.xs, t.ys
// and t.onCurve.
func (t *glyfTransform) readPoints(n int) {
	// n is at most the number of bytes left in the flag stream (see
	// readEndPoints), so it bounds the buffers.
	if cap(t.xs) < n {
		t.xs, t.ys, t.onCurve = make([]int, 0, n), make([]int, 0, n), make([]bool, 0, n)
	}
	t.xs, t.ys, t.onCurve = t.xs[:0], t.ys[:0], t.onCurve[:0]
	x, y := 0, 0
	for range n {
		f := t.flags.u8()
		dx, dy := tripletDecode(f&0x7f, t.glyphs)
		x += dx
		y += dy
		t.xs, t.ys, t.onCurve = append(t.xs, x), append(t.ys, y), append(t.onCurve, f&0x80 == 0)
	}
}

// simpleBBox returns the bounding box of a simple glyph of n points: the
// explicit one from the bbox stream, or else the one computed from the
// points.
func (t *glyfTransform) simpleBBox(hasBBox bool, n int) [4]int {
	var bb [4]int
	if hasBBox {
		for i := range bb {
			bb[i] = int(int16(t.bboxes.u16()))
		}
	} else if n > 0 {
		xs, ys := t.xs, t.ys
		bb = [4]int{xs[0], ys[0], xs[0], ys[0]}
		for i := range xs {
			bb[0], bb[1] = min(bb[0], xs[i]), min(bb[1], ys[i])
			bb[2], bb[3] = max(bb[2], xs[i]), max(bb[3], ys[i])
		}
	}
	return bb
}

// appendCompositeGlyph copies a composite glyph's component records.
func (t *glyfTransform) appendCompositeGlyph(out []byte, hasBBox bool) ([]byte, error) {
	if !hasBBox {
		return nil, errWOFF2
	}
	out = appendBE16(out, -1)
	out = append(out, t.bboxes.bytes(8)...)
	compStart := t.composites.pos
	hasInstr, err := t.skipComponents()
	if err != nil {
		return nil, err
	}
	out = append(out, t.composites.b[compStart:t.composites.pos]...)
	if hasInstr {
		ilen := t.glyphs.u255()
		out = appendBE16(out, ilen)
		out = append(out, t.instrs.bytes(ilen)...)
	}
	if t.bboxes.err != nil || t.glyphs.err != nil || t.instrs.err != nil {
		return nil, errWOFF2
	}
	return out, nil
}

// skipComponents reads past a composite glyph's component records,
// reporting whether any of them has instructions.
func (t *glyfTransform) skipComponents() (hasInstr bool, err error) {
	for more := true; more; {
		f := t.composites.u16()
		t.composites.bytes(componentSize(f))
		if t.composites.err != nil {
			return false, errWOFF2
		}
		hasInstr = hasInstr || f&haveInstructions != 0
		more = f&moreComponents != 0
	}
	return hasInstr, nil
}

// componentSize returns the size of a component record after its flags.
func componentSize(f uint16) int {
	n := 4 // glyph index, two byte arguments
	if f&argsAreWords != 0 {
		n += 2
	}
	switch {
	case f&haveScale != 0:
		n += 2
	case f&haveXYScale != 0:
		n += 4
	case f&haveTwoByTwo != 0:
		n += 8
	}
	return n
}

// buildLoca encodes the glyph offsets as a loca table of the given index
// format, for a glyf table of glyfLen bytes.
func buildLoca(locaOffs []int, indexFormat uint16, glyfLen int) ([]byte, error) {
	if indexFormat == 0 {
		if glyfLen > 2*0xFFFF {
			return nil, fmt.Errorf("%w: glyf too large for short loca", errWOFF2)
		}
		loca := make([]byte, 2*len(locaOffs))
		for i, o := range locaOffs {
			put16(loca, 2*i, uint16(o/2))
		}
		return loca, nil
	}
	loca := make([]byte, 4*len(locaOffs))
	for i, o := range locaOffs {
		put32(loca, 4*i, uint32(o))
	}
	return loca, nil
}

// tripletDecode decodes a point's coordinate deltas, given its flag (with
// the on-curve bit cleared) and the glyph stream holding its data.
func tripletDecode(flag byte, r *woff2Reader) (dx, dy int) {
	withSign := func(f byte, v int) int {
		if f&1 != 0 {
			return v
		}
		return -v
	}
	f := int(flag)
	switch {
	case f < 10:
		b0 := int(r.u8())
		return 0, withSign(flag, (f&14)<<7+b0)
	case f < 20:
		b0 := int(r.u8())
		return withSign(flag, ((f-10)&14)<<7+b0), 0
	case f < 84:
		b0, b1 := f-20, int(r.u8())
		return withSign(flag, 1+(b0&0x30)+b1>>4), withSign(flag>>1, 1+(b0&0x0c)<<2+b1&0x0f)
	case f < 120:
		b0 := f - 84
		b1, b2 := int(r.u8()), int(r.u8())
		return withSign(flag, 1+(b0/12)<<8+b1), withSign(flag>>1, 1+((b0%12)>>2)<<8+b2)
	case f < 124:
		b1, b2, b3 := int(r.u8()), int(r.u8()), int(r.u8())
		return withSign(flag, b1<<4+b2>>4), withSign(flag>>1, (b2&0x0f)<<8+b3)
	default:
		b1, b2, b3, b4 := int(r.u8()), int(r.u8()), int(r.u8()), int(r.u8())
		return withSign(flag, b1<<8+b2), withSign(flag>>1, b3<<8+b4)
	}
}

func appendBE16(b []byte, vals ...int) []byte {
	for _, v := range vals {
		b = append(b, byte(v>>8), byte(v))
	}
	return b
}

// Simple glyph flags.
const (
	onCurvePoint = 0x01
	xShort       = 0x02
	yShort       = 0x04
	repeatFlag   = 0x08
	xSameOrPos   = 0x10
	ySameOrPos   = 0x20
)

// appendSimpleOutline encodes a simple glyph's flags and coordinates in the
// glyf format, with flag repeats and short coordinates.
func appendSimpleOutline(out []byte, xs, ys []int, onCurve []bool, firstFlag byte) []byte {
	n := len(xs)
	flagBytes := make([]byte, n)
	var xb, yb []byte
	px, py := 0, 0
	for i := range n {
		f := byte(0)
		if i == 0 {
			f = firstFlag
		}
		if onCurve[i] {
			f |= onCurvePoint
		}
		var fx, fy byte
		xb, fx = appendCoord(xb, xs[i]-px, xShort, xSameOrPos)
		yb, fy = appendCoord(yb, ys[i]-py, yShort, ySameOrPos)
		px, py = xs[i], ys[i]
		flagBytes[i] = f | fx | fy
	}
	out = appendFlagRuns(out, flagBytes)
	out = append(out, xb...)
	return append(out, yb...)
}

// appendCoord appends a coordinate delta d in its shortest form, returning
// the flag bits that describe it, given the coordinate's short and
// same-or-positive flags.
func appendCoord(b []byte, d int, short, sameOrPos byte) (out []byte, flag byte) {
	switch {
	case d == 0:
		return b, sameOrPos
	case d > -256 && d < 256:
		if d > 0 {
			return append(b, byte(d)), short | sameOrPos
		}
		return append(b, byte(-d)), short
	default:
		return appendBE16(b, d), 0
	}
}

// appendFlagRuns appends glyph flags, encoding runs of equal flags with the
// repeat flag.
func appendFlagRuns(out, flags []byte) []byte {
	n := len(flags)
	for i := 0; i < n; {
		f := flags[i]
		run := 1
		for i+run < n && flags[i+run] == f && run < 256 {
			run++
		}
		if run > 1 {
			out = append(out, f|repeatFlag, byte(run-1))
		} else {
			out = append(out, f)
		}
		i += run
	}
	return out
}

// reconstructHmtx reverses the WOFF2 hmtx transform, taking omitted left
// side bearings from the glyphs' xMin.
func reconstructHmtx(b, glyf, loca []byte, head headTable, hhea hheaTable, maxp maxpTable) ([]byte, error) {
	numGlyphs := int(maxp.numGlyphs)
	numHMetrics := int(hhea.numHMetrics)
	longLoca := head.locFormat != 0
	if numHMetrics < 1 || numHMetrics > numGlyphs {
		return nil, errWOFF2
	}
	r := &woff2Reader{b: b}
	flags := r.u8()
	if flags&^3 != 0 || flags&3 == 0 {
		return nil, errWOFF2
	}
	xMin := func(g int) int { return glyphXMin(glyf, loca, longLoca, g) }
	advances := make([]int, numHMetrics)
	for i := range advances {
		advances[i] = int(r.u16())
	}
	lsbs := readHmtxLSBs(r, flags, numHMetrics, numGlyphs, xMin)
	if r.err != nil {
		return nil, errWOFF2
	}
	return encodeHmtx(advances, lsbs), nil
}

// glyphXMin returns the xMin of glyph g, or 0 for an empty glyph.
func glyphXMin(glyf, loca []byte, longLoca bool, g int) int {
	var start, end int
	if longLoca {
		start, end = int(u32(loca, 4*g)), int(u32(loca, 4*g+4))
	} else {
		start, end = 2*int(u16(loca, 2*g)), 2*int(u16(loca, 2*g+2))
	}
	if end-start < 10 {
		return 0 // empty glyph
	}
	return int(i16(glyf, start+2))
}

// readHmtxLSBs reads the left side bearings of a transformed hmtx table:
// those of the first numHMetrics glyphs (flags bit 0) and of the others
// (bit 1) are omitted when the flag is set and taken from xMin instead.
func readHmtxLSBs(r *woff2Reader, flags byte, numHMetrics, numGlyphs int, xMin func(int) int) []int {
	lsbs := make([]int, numGlyphs)
	for i := range lsbs {
		omitted := byte(2)
		if i < numHMetrics {
			omitted = 1
		}
		if flags&omitted != 0 {
			lsbs[i] = xMin(i)
		} else {
			lsbs[i] = int(int16(r.u16()))
		}
	}
	return lsbs
}

// encodeHmtx encodes an hmtx table: an advance and a left side bearing for
// each glyph with a metric, then bare left side bearings.
func encodeHmtx(advances, lsbs []int) []byte {
	numHMetrics, numGlyphs := len(advances), len(lsbs)
	out := make([]byte, 0, 4*numHMetrics+2*(numGlyphs-numHMetrics))
	for i := range numGlyphs {
		if i < numHMetrics {
			out = appendBE16(out, advances[i])
		}
		out = appendBE16(out, lsbs[i])
	}
	return out
}
