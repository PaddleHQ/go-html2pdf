package font

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// Reading Compact Font Format (CFF) tables of OpenType fonts with PostScript
// outlines: Adobe Technical Notes #5176 (CFF) and #5177 (Type 2 charstrings).

var (
	errCFF            = errors.New("font: malformed CFF table")
	errCFF2           = errors.New("font: CFF2 (variable PostScript-outline) fonts are not supported")
	errNoCFF          = errors.New("font: no CFF table")
	errCFFTop         = errors.New("font: CFF table has no Top DICT")
	errCharstringType = errors.New("font: unsupported CFF charstring type")
	errFDSelectFormat = errors.New("font: unsupported CFF FDSelect format")
)

// DICT operators used here; two-byte operators are 1200 + second byte.
const (
	opCharset     = 15
	opEncoding    = 16
	opCharStrings = 17
	opPrivate     = 18
	opSubrs       = 19
	opROS         = 1230
	opCIDCount    = 1234
	opFDArray     = 1236
	opFDSelect    = 1237
	opFontName    = 1238
	opCharstrType = 1206
)

// Top DICT operators copied into a subset; the rest are rewritten, hold
// string ids or do not apply to a CID-keyed font.
var cffTopKeep = map[int]bool{
	1201: true, // isFixedPitch
	1202: true, // ItalicAngle
	1203: true, // UnderlinePosition
	1204: true, // UnderlineThickness
	1205: true, // PaintType
	1207: true, // FontMatrix
	1208: true, // StrokeWidth
	5:    true, // FontBBox
	1231: true, // CIDFontVersion
}

// cffDictEntry is one operator with its operands. raw holds the encoded
// operands and operator, so that the entry can be copied verbatim.
type cffDictEntry struct {
	op   int
	args []float64
	raw  []byte
}

type cffDict []cffDictEntry

func (d cffDict) get(op int) (cffDictEntry, bool) {
	for _, e := range d {
		if e.op == op {
			return e, true
		}
	}
	return cffDictEntry{}, false
}

// ints returns the n integer operands of op, or ok == false if op is absent
// or its operands are not n integers in a sane range.
func (d cffDict) ints(op, n int) ([]int, bool) {
	e, ok := d.get(op)
	if !ok || len(e.args) != n {
		return nil, false
	}
	out := make([]int, n)
	for i, v := range e.args {
		if v != math.Trunc(v) || v < -(1<<30) || v > 1<<30 {
			return nil, false
		}
		out[i] = int(v)
	}
	return out, true
}

// parseCFFDict decodes a DICT.
func parseCFFDict(b []byte) (cffDict, error) {
	var d cffDict
	var args []float64
	start := 0
	for i := 0; i < len(b); {
		if b[i] <= 21 {
			op, next, err := parseCFFOperator(b, i)
			if err != nil {
				return nil, err
			}
			i = next
			d = append(d, cffDictEntry{op: op, args: args, raw: b[start:i]})
			args, start = nil, i
			continue
		}
		v, n, err := parseCFFOperand(b, i)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
		i += n
		if len(args) > 96 {
			return nil, errCFF
		}
	}
	if len(args) != 0 {
		return nil, errCFF // operands without an operator
	}
	return d, nil
}

// parseCFFOperator decodes the DICT operator at b[i], returning it (two-byte
// operators as 1200 + second byte) and the offset just past it.
func parseCFFOperator(b []byte, i int) (op, next int, err error) {
	c := b[i]
	op = int(c)
	i++
	if c == 12 {
		if i >= len(b) {
			return 0, 0, errCFF
		}
		op = 1200 + int(b[i])
		i++
	}
	return op, i, nil
}

// parseCFFOperand decodes the DICT operand at b[i], returning its value and
// size.
func parseCFFOperand(b []byte, i int) (v float64, n int, err error) {
	c := b[i]
	switch {
	case c >= 32 && c <= 246:
		return float64(int(c) - 139), 1, nil
	case c >= 247 && c <= 254:
		if i+2 > len(b) {
			return 0, 0, errCFF
		}
		return cffTwoByteInt(c, b[i+1]), 2, nil
	case c == 28 || c == 29:
		return parseCFFIntOperand(b, i)
	case c == 30:
		v, n, err := parseCFFReal(b[i+1:])
		return v, 1 + n, err
	}
	return 0, 0, errCFF // reserved
}

// cffTwoByteInt decodes an integer encoded in two bytes, the first from 247
// to 254 (in DICTs and Type 2 charstrings alike).
func cffTwoByteInt(b0, b1 byte) float64 {
	v := (int(b0)-247)*256 + int(b1) + 108
	if b0 >= 251 {
		v = -(int(b0)-251)*256 - int(b1) - 108
	}
	return float64(v)
}

// parseCFFIntOperand decodes the three-byte (28) or five-byte (29) DICT
// integer at b[i].
func parseCFFIntOperand(b []byte, i int) (v float64, n int, err error) {
	if b[i] == 28 {
		if i+3 > len(b) {
			return 0, 0, errCFF
		}
		return float64(int16(u16(b, i+1))), 3, nil
	}
	if i+5 > len(b) {
		return 0, 0, errCFF
	}
	return float64(int32(u32(b, i+1))), 5, nil
}

// parseCFFReal decodes a nibble-encoded real number, returning the value and
// the number of bytes consumed.
func parseCFFReal(b []byte) (v float64, n int, err error) {
	var s []byte
	for i := 0; i < len(b) && i < 64; i++ {
		for _, nib := range [2]byte{b[i] >> 4, b[i] & 0xF} {
			if nib == 0xF {
				v, err := parseCFFRealString(s)
				if err != nil {
					return 0, 0, err
				}
				return v, i + 1, nil
			}
			var ok bool
			if s, ok = appendCFFNibble(s, nib); !ok {
				return 0, 0, errCFF
			}
		}
	}
	return 0, 0, errCFF
}

// appendCFFNibble appends the characters a real number nibble (other than
// the end nibble 0xF) stands for, or reports false for a reserved one.
func appendCFFNibble(s []byte, nib byte) ([]byte, bool) {
	switch {
	case nib <= 9:
		return append(s, '0'+nib), true
	case nib == 0xA:
		return append(s, '.'), true
	case nib == 0xB:
		return append(s, 'E'), true
	case nib == 0xC:
		return append(s, 'E', '-'), true
	case nib == 0xE:
		return append(s, '-'), true
	}
	return s, false
}

// parseCFFRealString parses the characters of a real number; none at all
// is zero.
func parseCFFRealString(s []byte) (float64, error) {
	if len(s) == 0 {
		return 0, nil
	}
	v, err := strconv.ParseFloat(string(s), 64)
	if err != nil || math.IsInf(v, 0) {
		return 0, errCFF
	}
	return v, nil
}

// parseCFFIndex decodes the INDEX at off, returning its items (sub-slices of
// b) and the offset just past it.
func parseCFFIndex(b []byte, off int) (items [][]byte, next int, err error) {
	count, offSize, err := parseCFFIndexHeader(b, off)
	if err != nil {
		return nil, 0, err
	}
	if count == 0 {
		return nil, off + 2, nil
	}
	offs := off + 3
	if offs+(count+1)*offSize > len(b) {
		return nil, 0, errCFF
	}
	base := offs + (count+1)*offSize - 1 // offsets are 1-based
	at := func(i int) int { return cffOffset(b[offs+i*offSize : offs+(i+1)*offSize]) }
	items = make([][]byte, count)
	prev := at(0)
	if prev != 1 {
		return nil, 0, errCFF
	}
	for i := range count {
		next := at(i + 1)
		if next < prev || base+next > len(b) {
			return nil, 0, errCFF
		}
		items[i] = b[base+prev : base+next : base+next]
		prev = next
	}
	return items, base + prev, nil
}

// parseCFFIndexHeader decodes the count and (for a non-empty INDEX) the
// offset size of the INDEX at off.
func parseCFFIndexHeader(b []byte, off int) (count, offSize int, err error) {
	if off < 0 || off+2 > len(b) {
		return 0, 0, errCFF
	}
	count = int(u16(b, off))
	if count == 0 {
		return 0, 0, nil
	}
	if off+3 > len(b) {
		return 0, 0, errCFF
	}
	offSize = int(b[off+2])
	if offSize < 1 || offSize > 4 {
		return 0, 0, errCFF
	}
	return count, offSize, nil
}

// cffOffset decodes a big-endian offset of len(b) bytes.
func cffOffset(b []byte) int {
	v := 0
	for _, c := range b {
		v = v<<8 | int(c)
	}
	return v
}

// cffPrivate is a Private DICT with its local subroutines.
type cffPrivate struct {
	dict  cffDict
	subrs [][]byte
}

// cffTable is a parsed CFF table.
type cffTable struct {
	name        []byte
	top         cffDict
	gsubrs      [][]byte
	charStrings [][]byte
	cid         bool
	fdDicts     []cffDict    // CID-keyed: the FDArray font dicts
	privates    []cffPrivate // one per font dict; a single one if name-keyed
	fdSelect    []byte       // CID-keyed: font dict index per glyph
}

// cffHeader is the start of a CFF table: the font name, the Top DICT and
// the offset of the String INDEX that follows them.
type cffHeader struct {
	name []byte
	top  cffDict
	next int
}

// parseCFFHeader decodes the header, Name INDEX and Top DICT.
func parseCFFHeader(b []byte) (cffHeader, error) {
	if err := checkCFFVersion(b); err != nil {
		return cffHeader{}, err
	}
	names, next, err := parseCFFIndex(b, int(b[2]))
	if err != nil {
		return cffHeader{}, err
	}
	tops, next, err := parseCFFIndex(b, next)
	if err != nil {
		return cffHeader{}, err
	}
	if len(names) == 0 || len(tops) == 0 {
		return cffHeader{}, errCFFTop
	}
	top, err := parseCFFDict(tops[0])
	if err != nil {
		return cffHeader{}, err
	}
	if err := checkCFFTop(top); err != nil {
		return cffHeader{}, err
	}
	return cffHeader{name: names[0], top: top, next: next}, nil
}

// checkCFFVersion checks the CFF header's version and header size.
func checkCFFVersion(b []byte) error {
	if len(b) < 4 {
		return errCFF
	}
	if b[0] == 2 {
		return errCFF2
	}
	if b[0] != 1 || b[2] < 4 {
		return errCFF
	}
	return nil
}

// checkCFFTop checks that the Top DICT describes Type 2 charstrings and
// locates them.
func checkCFFTop(top cffDict) error {
	if t, ok := top.ints(opCharstrType, 1); ok && t[0] != 2 {
		return fmt.Errorf("%w %d", errCharstringType, t[0])
	}
	if _, ok := top.ints(opCharStrings, 1); !ok {
		return errCFF
	}
	return nil
}

// parseCFF decodes everything needed to subset the font.
func parseCFF(b []byte) (*cffTable, error) {
	h, err := parseCFFHeader(b)
	if err != nil {
		return nil, err
	}
	top := h.top
	f := &cffTable{name: h.name, top: top}
	_, next, err := parseCFFIndex(b, h.next) // String INDEX
	if err != nil {
		return nil, err
	}
	if f.gsubrs, _, err = parseCFFIndex(b, next); err != nil {
		return nil, err
	}
	cs, _ := top.ints(opCharStrings, 1)
	if f.charStrings, _, err = parseCFFIndex(b, cs[0]); err != nil {
		return nil, err
	}
	n := len(f.charStrings)
	if n == 0 {
		return nil, errCFF
	}

	if _, f.cid = top.get(opROS); !f.cid {
		p, err := parseCFFPrivate(b, top)
		if err != nil {
			return nil, err
		}
		f.privates = []cffPrivate{p}
		return f, nil
	}
	if err := f.parseCIDFonts(b, n); err != nil {
		return nil, err
	}
	return f, nil
}

// parseCIDFonts decodes the FDArray (the font dicts with their Private
// DICTs) and FDSelect of a CID-keyed font of n glyphs.
func (f *cffTable) parseCIDFonts(b []byte, n int) error {
	fda, ok := f.top.ints(opFDArray, 1)
	if !ok {
		return errCFF
	}
	fds, _, err := parseCFFIndex(b, fda[0])
	if err != nil {
		return err
	}
	if len(fds) == 0 || len(fds) > 256 {
		return errCFF
	}
	if err := f.parseFontDicts(b, fds); err != nil {
		return err
	}
	fs, ok := f.top.ints(opFDSelect, 1)
	if !ok {
		return errCFF
	}
	f.fdSelect, err = parseFDSelect(b, fs[0], n, len(fds))
	return err
}

// parseFontDicts decodes the font dicts of an FDArray and their Private
// DICTs.
func (f *cffTable) parseFontDicts(b []byte, fds [][]byte) error {
	// Well-formed Private DICTs and Subrs do not overlap, so they fit in the
	// table. Each font dict is charged for its Private DICT and Subrs, which
	// a subset writes once per font dict; a shared one is parsed once.
	budget := len(b)
	parsed := map[[2]int]cffPrivate{}
	for _, raw := range fds {
		d, err := parseCFFDict(raw)
		if err != nil {
			return err
		}
		p, size, err := sharedPrivate(b, d, parsed)
		if err != nil {
			return err
		}
		budget -= size
		for _, s := range p.subrs {
			budget -= len(s) + 1
		}
		if budget < 0 {
			return errCFF
		}
		f.fdDicts = append(f.fdDicts, d)
		f.privates = append(f.privates, p)
	}
	return nil
}

// sharedPrivate returns the Private DICT of font dict d and its size,
// parsing each distinct one once into parsed.
func sharedPrivate(b []byte, d cffDict, parsed map[[2]int]cffPrivate) (cffPrivate, int, error) {
	pv, ok := d.ints(opPrivate, 2)
	if !ok {
		p, err := parseCFFPrivate(b, d)
		return p, 0, err
	}
	key := [2]int{pv[0], pv[1]}
	if p, seen := parsed[key]; seen {
		return p, pv[0], nil
	}
	p, err := parseCFFPrivate(b, d)
	if err != nil {
		return p, 0, err
	}
	parsed[key] = p
	return p, pv[0], nil
}

// parseCFFPrivate reads the Private DICT (and its Subrs) referenced by d. A
// font dict without one gets an empty Private DICT.
func parseCFFPrivate(b []byte, d cffDict) (cffPrivate, error) {
	var p cffPrivate
	pv, ok := d.ints(opPrivate, 2)
	if !ok {
		if _, present := d.get(opPrivate); present {
			return p, errCFF
		}
		return p, nil
	}
	size, off := pv[0], pv[1]
	if size < 0 || off < 0 || off > len(b) || size > len(b)-off {
		return p, errCFF
	}
	var err error
	if p.dict, err = parseCFFDict(b[off : off+size]); err != nil {
		return p, err
	}
	if p.subrs, err = parseCFFSubrs(b, off, p.dict); err != nil {
		return p, err
	}
	return p, nil
}

// parseCFFSubrs reads the local subroutines of a Private DICT at off, if it
// has any.
func parseCFFSubrs(b []byte, off int, dict cffDict) ([][]byte, error) {
	s, ok := dict.ints(opSubrs, 1)
	if !ok {
		return nil, nil
	}
	if s[0] <= 0 || s[0] > len(b)-off {
		return nil, errCFF
	}
	subrs, _, err := parseCFFIndex(b, off+s[0])
	return subrs, err
}

// parseFDSelect decodes an FDSelect (formats 0 and 3) into one font dict
// index per glyph.
func parseFDSelect(b []byte, off, nGlyphs, nFDs int) ([]byte, error) {
	if off <= 0 || off >= len(b) {
		return nil, errCFF
	}
	out := make([]byte, nGlyphs)
	switch b[off] {
	case 0:
		if off+1+nGlyphs > len(b) {
			return nil, errCFF
		}
		copy(out, b[off+1:])
	case 3:
		if err := parseFDSelectRanges(b, off, out); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%w %d", errFDSelectFormat, b[off])
	}
	for _, fd := range out {
		if int(fd) >= nFDs {
			return nil, errCFF
		}
	}
	return out, nil
}

// parseFDSelectRanges decodes the ranges of a format 3 FDSelect at off into
// out, which has one entry per glyph.
func parseFDSelectRanges(b []byte, off int, out []byte) error {
	nGlyphs := len(out)
	nr := int(u16(b, off+1))
	if nr == 0 || off+3+3*nr+2 > len(b) {
		return errCFF
	}
	if u16(b, off+3) != 0 {
		return errCFF
	}
	for i := range nr {
		r := off + 3 + 3*i
		first, fd, end := int(u16(b, r)), b[r+2], int(u16(b, r+3))
		if end < first || end > nGlyphs {
			return errCFF
		}
		for g := first; g < end; g++ {
			out[g] = fd
		}
	}
	if int(u16(b, off+3+3*nr)) != nGlyphs {
		return errCFF
	}
	return nil
}
