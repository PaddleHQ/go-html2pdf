// Package brotli implements a decoder for the Brotli compressed data format
// (RFC 7932), as used by WOFF2 fonts.
package brotli

import (
	"errors"
	"math/bits"
	"slices"
)

var (
	// ErrFormat reports a malformed or truncated stream.
	ErrFormat = errors.New("brotli: invalid compressed data")
	// ErrTooLarge reports a stream whose output exceeds the caller's limit.
	ErrTooLarge = errors.New("brotli: decompressed data too large")
)

// Decode decompresses a complete Brotli stream. It fails with ErrTooLarge
// rather than produce more than maxSize bytes. Bytes after the end of the
// stream are ignored.
func Decode(src []byte, maxSize int) ([]byte, error) {
	return decode(src, maxSize, nil)
}

func decode(src []byte, maxSize int, st *stats) (out []byte, err error) {
	d := decoder{br: bitReader{src: src, stats: st}, max: maxSize}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(failure)
			if !ok {
				panic(r)
			}
			out, err = nil, e.err
		}
	}()
	d.decode()
	return d.out, nil
}

// failure carries a decoding error up to Decode through panic/recover, which
// keeps the many bounds checks of the decoder terse. It never escapes the
// package.
type failure struct{ err error }

func fail() { panic(failure{ErrFormat}) }

// bitReader reads the stream least-significant bit first. Reading past the
// end yields zero bits; callers check overrun at safe points.
type bitReader struct {
	src []byte
	pos int // next byte of src to load into val
	val uint64
	n   uint // valid bits in val

	stats *stats // feature counters for tests; nil otherwise
}

// stats counts the stream features a decode used, so that tests can check
// their vectors cover what they claim to.
type stats struct {
	uncompressed, simpleCodes, complexCodes, copies, explicitDist, dictRefs int
}

func (b *bitReader) fill() {
	for b.n <= 56 {
		var c byte
		if b.pos < len(b.src) {
			c = b.src[b.pos]
		}
		b.pos++
		b.val |= uint64(c) << b.n
		b.n += 8
	}
}

// read returns the next n (at most 32) bits.
func (b *bitReader) read(n uint) int {
	if n == 0 {
		return 0
	}
	if b.n < n {
		b.fill()
	}
	v := int(b.val & (1<<n - 1))
	b.val >>= n
	b.n -= n
	return v
}

func (b *bitReader) consumed() int { return b.pos*8 - int(b.n) }

func (b *bitReader) overrun() bool { return b.consumed() > len(b.src)*8 }

func (b *bitReader) check() {
	if b.overrun() {
		fail()
	}
}

// alignZero skips to the next byte boundary; the skipped bits must be zero.
func (b *bitReader) alignZero() {
	if pad := (8 - b.consumed()%8) % 8; b.read(uint(pad)) != 0 {
		fail()
	}
}

// prefixCode is a canonical prefix (Huffman) code.
type prefixCode struct {
	single  int      // the only symbol of a one-symbol code, else -1
	root    []uint16 // indexed by the next rootBits bits: symbol<<4 | length, 0 = longer code
	rootLen uint
	counts  [16]uint16 // number of codes of each length
	symbols []uint16   // symbols ordered by code
}

const rootBits = 8

func newPrefixCode(lengths []uint8) *prefixCode {
	h := &prefixCode{single: -1}
	maxLen := 0
	for _, l := range lengths {
		h.counts[l]++
		maxLen = max(maxLen, int(l))
	}
	h.counts[0] = 0
	var offs [16]int
	for l := 1; l < 16; l++ {
		offs[l] = offs[l-1] + int(h.counts[l-1])
	}
	h.symbols = make([]uint16, offs[15]+int(h.counts[15]))
	for s, l := range lengths {
		if l != 0 {
			h.symbols[offs[l]] = uint16(s)
			offs[l]++
		}
	}
	h.rootLen = uint(min(maxLen, rootBits))
	h.root = make([]uint16, 1<<h.rootLen)
	code, idx := 0, 0
	for l := 1; l <= int(h.rootLen); l++ {
		for k := 0; k < int(h.counts[l]); k++ {
			rev := int(bits.Reverse16(uint16(code)) >> (16 - l))
			for r := rev; r < len(h.root); r += 1 << l {
				h.root[r] = h.symbols[idx]<<4 | uint16(l)
			}
			code++
			idx++
		}
		code <<= 1
	}
	return h
}

// symbol decodes one symbol.
func (b *bitReader) symbol(h *prefixCode) int {
	if h.single >= 0 {
		return h.single
	}
	if b.n < 16 {
		b.fill()
	}
	if e := h.root[b.val&(1<<h.rootLen-1)]; e != 0 {
		b.val >>= e & 15
		b.n -= uint(e & 15)
		return int(e >> 4)
	}
	// Long code: decode bit by bit (canonical decoding as in zlib's puff).
	code, first, index := 0, 0, 0
	for l := 1; l < 16; l++ {
		code |= int(b.val & 1)
		b.val >>= 1
		b.n--
		count := int(h.counts[l])
		if code-count < first {
			return int(h.symbols[index+code-first])
		}
		index += count
		first += count
		first <<= 1
		code <<= 1
	}
	fail()
	return 0
}

// Order in which code length code lengths are stored (RFC 7932 section 3.5).
var codeLengthOrder = [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// The fixed code for code length code lengths, indexed by the next 4 bits.
var (
	clclLength = [16]uint8{2, 2, 2, 3, 2, 2, 2, 4, 2, 2, 2, 3, 2, 2, 2, 4}
	clclValue  = [16]uint8{0, 4, 3, 2, 0, 4, 3, 1, 0, 4, 3, 2, 0, 4, 3, 5}
)

// readPrefixCode reads a prefix code over an alphabet of the given size.
func (b *bitReader) readPrefixCode(alphabet int) *prefixCode {
	lengths := make([]uint8, alphabet)
	hskip := b.read(2)
	if hskip == 1 {
		return b.readSimplePrefixCode(alphabet, lengths)
	}
	return b.readComplexPrefixCode(alphabet, lengths, hskip)
}

// readSimplePrefixCode reads a simple prefix code of up to four symbols.
func (b *bitReader) readSimplePrefixCode(alphabet int, lengths []uint8) *prefixCode {
	if b.stats != nil {
		b.stats.simpleCodes++
	}
	nsym := b.read(2) + 1
	nbits := uint(bits.Len(uint(alphabet - 1)))
	var buf [4]int
	syms := buf[:0]
	for range nsym {
		sym := b.read(nbits)
		if sym >= alphabet || slices.Contains(syms, sym) {
			fail()
		}
		syms = append(syms, sym)
	}
	switch nsym {
	case 1:
		return &prefixCode{single: syms[0]}
	case 2:
		lengths[syms[0]], lengths[syms[1]] = 1, 1
	case 3:
		lengths[syms[0]], lengths[syms[1]], lengths[syms[2]] = 1, 2, 2
	case 4:
		if b.read(1) == 0 {
			lengths[syms[0]], lengths[syms[1]], lengths[syms[2]], lengths[syms[3]] = 2, 2, 2, 2
		} else {
			lengths[syms[0]], lengths[syms[1]], lengths[syms[2]], lengths[syms[3]] = 1, 2, 3, 3
		}
	}
	return newPrefixCode(lengths)
}

// readComplexPrefixCode reads a complex prefix code, skipping the first
// hskip code length code lengths.
func (b *bitReader) readComplexPrefixCode(alphabet int, lengths []uint8, hskip int) *prefixCode {
	if b.stats != nil {
		b.stats.complexCodes++
	}
	clCode := b.readCodeLengthCode(hskip)

	lr := lengthReader{lengths: lengths, prev: 8, space: 32768}
	for lr.sym < alphabet && lr.space > 0 {
		b.check()
		p := b.symbol(clCode)
		if p < 16 {
			lr.literal(p)
			continue
		}
		lr.repeatCode(p, b, alphabet)
	}
	if lr.space != 0 {
		fail()
	}
	return newPrefixCode(lengths)
}

// readCodeLengthCode reads the code length code that precedes the symbol
// code lengths of a complex prefix code.
func (b *bitReader) readCodeLengthCode(hskip int) *prefixCode {
	var cl [18]uint8
	space, num, last := 32, 0, 0
	for i := hskip; i < 18; i++ {
		if b.n < 4 {
			b.fill()
		}
		k := b.val & 15
		b.val >>= clclLength[k]
		b.n -= uint(clclLength[k])
		v := clclValue[k]
		cl[codeLengthOrder[i]] = v
		if v != 0 {
			space -= 32 >> v
			num++
			last = int(codeLengthOrder[i])
			if space <= 0 {
				break
			}
		}
	}
	if num != 1 && space != 0 {
		fail()
	}
	if num == 1 {
		return &prefixCode{single: last}
	}
	return newPrefixCode(cl[:])
}

// lengthReader holds the state of reading the symbol code lengths of a
// complex prefix code.
type lengthReader struct {
	lengths   []uint8
	sym       int
	prev      uint8 // last non-zero length
	repeat    int
	repeatLen uint8
	space     int // remaining Kraft space, scaled by 1<<15
}

// literal stores an explicit code length.
func (lr *lengthReader) literal(p int) {
	lr.repeat = 0
	lr.lengths[lr.sym] = uint8(p)
	if p != 0 {
		lr.prev = uint8(p)
		lr.space -= 32768 >> p
	}
	lr.sym++
}

// repeatCode handles code 16 (repeat the previous length) or 17 (repeat zero).
func (lr *lengthReader) repeatCode(p int, b *bitReader, alphabet int) {
	extra, newLen := uint(2), lr.prev
	if p == 17 {
		extra, newLen = 3, 0
	}
	if lr.repeatLen != newLen {
		lr.repeat, lr.repeatLen = 0, newLen
	}
	old := lr.repeat
	if lr.repeat > 0 {
		lr.repeat = (lr.repeat - 2) << extra
	}
	lr.repeat += b.read(extra) + 3
	delta := lr.repeat - old
	if lr.sym+delta > alphabet {
		fail()
	}
	for k := range delta {
		lr.lengths[lr.sym+k] = lr.repeatLen
	}
	lr.sym += delta
	if lr.repeatLen != 0 {
		lr.space -= delta << (15 - lr.repeatLen)
	}
}

// readVarLen8 reads the VarLenUint8 of RFC 7932 section 9.2.
func (b *bitReader) readVarLen8() int {
	if b.read(1) == 0 {
		return 0
	}
	n := uint(b.read(3))
	if n == 0 {
		return 1
	}
	return b.read(n) + 1<<n
}

// Block length codes: base value and extra bits.
var (
	blockLenBase = [26]int{
		1, 5, 9, 13, 17, 25, 33, 41, 49, 65, 81, 97, 113,
		145, 177, 209, 241, 305, 369, 497, 753, 1265, 2289, 4337, 8433, 16625,
	}
	blockLenExtra = [26]uint{2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 7, 8, 9, 10, 11, 12, 13, 24}
)

func (b *bitReader) readBlockLen(h *prefixCode) int {
	s := b.symbol(h)
	return blockLenBase[s] + b.read(blockLenExtra[s])
}

// blockSwitch tracks the block types of one category (literal,
// insert-and-copy or distance).
type blockSwitch struct {
	ntypes    int
	types     *prefixCode
	lens      *prefixCode
	cur, prev int
	left      int // symbols left in the current block
}

func (b *bitReader) readBlockSwitch(s *blockSwitch) {
	s.ntypes = b.readVarLen8() + 1
	s.cur, s.prev = 0, 1
	if s.ntypes < 2 {
		s.left = 1 << 30
		return
	}
	s.types = b.readPrefixCode(s.ntypes + 2)
	s.lens = b.readPrefixCode(26)
	s.left = b.readBlockLen(s.lens)
}

// next accounts for one symbol of the category, switching block first if the
// current one is used up.
func (b *bitReader) next(s *blockSwitch) {
	if s.left == 0 {
		var t int
		switch c := b.symbol(s.types); c {
		case 0:
			t = s.prev
		case 1:
			t = s.cur + 1
		default:
			t = c - 2
		}
		if t >= s.ntypes {
			t -= s.ntypes
		}
		s.prev, s.cur = s.cur, t
		s.left = b.readBlockLen(s.lens)
	}
	s.left--
}

// readContextMap reads a context map of the given size over ntrees trees.
func (b *bitReader) readContextMap(size, ntrees int) []uint8 {
	m := make([]uint8, size)
	if ntrees < 2 {
		return m
	}
	rleMax := 0
	if b.read(1) == 1 {
		rleMax = b.read(4) + 1
	}
	h := b.readPrefixCode(ntrees + rleMax)
	for i := 0; i < size; {
		b.check()
		c := b.symbol(h)
		switch {
		case c == 0:
			i++
		case c <= rleMax:
			reps := 1<<c + b.read(uint(c))
			if i+reps > size {
				fail()
			}
			i += reps
		default:
			m[i] = uint8(c - rleMax)
			i++
		}
	}
	if b.read(1) == 1 {
		inverseMoveToFront(m)
	}
	return m
}

// inverseMoveToFront undoes the move-to-front transform of a context map.
func inverseMoveToFront(m []uint8) {
	var mtf [256]uint8
	for i := range mtf {
		mtf[i] = uint8(i)
	}
	for i, c := range m {
		idx := int(c)
		v := mtf[idx]
		m[i] = v
		copy(mtf[1:idx+1], mtf[:idx])
		mtf[0] = v
	}
}

// Insert and copy length codes (RFC 7932 section 5).
var (
	insBase   = [24]int{0, 1, 2, 3, 4, 5, 6, 8, 10, 14, 18, 26, 34, 50, 66, 98, 130, 194, 322, 578, 1090, 2114, 6210, 22594}
	insExtra  = [24]uint{0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 12, 14, 24}
	copyBase  = [24]int{2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 14, 18, 22, 30, 38, 54, 70, 102, 134, 198, 326, 582, 1094, 2118}
	copyExtra = [24]uint{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 24}
	insRange  = [9]int{0, 0, 8, 8, 0, 16, 8, 16, 16}
	copyRange = [9]int{0, 8, 0, 8, 16, 0, 16, 8, 16}
)

type decoder struct {
	br      bitReader
	out     []byte
	max     int
	window  int    // maximum backward distance
	dist    [4]int // ring buffer of recent distances
	distIdx int
}

func (d *decoder) decode() {
	br := &d.br
	d.window = 1<<d.windowBits() - 16
	d.dist = [4]int{16, 15, 11, 4}
	for {
		br.check()
		last := br.read(1) == 1
		if last && br.read(1) == 1 { // ISLASTEMPTY
			break
		}
		nibbles := br.read(2)
		if nibbles == 3 { // metadata block: skip it
			d.skipMetadata()
		} else {
			d.dataBlock(nibbles+4, last)
		}
		if last {
			break
		}
	}
	br.alignZero()
	br.check()
}

// skipMetadata skips a metadata meta-block.
func (d *decoder) skipMetadata() {
	br := &d.br
	if br.read(1) != 0 {
		fail()
	}
	nbytes := br.read(2)
	skip := 0
	for i := range nbytes {
		v := br.read(8)
		if i == nbytes-1 && nbytes > 1 && v == 0 {
			fail()
		}
		skip |= v << (8 * i)
	}
	if nbytes > 0 {
		skip++
	}
	br.alignZero()
	if (len(br.src)*8-br.consumed())/8 < skip {
		fail()
	}
	for ; skip > 0; skip-- {
		br.read(8)
	}
}

// dataBlock decodes a meta-block whose length is stored in n nibbles.
func (d *decoder) dataBlock(n int, last bool) {
	br := &d.br
	mlen := 0
	for i := range n {
		v := br.read(4)
		if i == n-1 && n > 4 && v == 0 {
			fail()
		}
		mlen |= v << (4 * i)
	}
	mlen++
	if mlen > d.max-len(d.out) {
		panic(failure{ErrTooLarge})
	}
	if !last && br.read(1) == 1 { // ISUNCOMPRESSED
		d.uncompressed(mlen)
		return
	}
	d.metaBlock(mlen)
}

// uncompressed copies an uncompressed meta-block of mlen bytes.
func (d *decoder) uncompressed(mlen int) {
	br := &d.br
	if br.stats != nil {
		br.stats.uncompressed++
	}
	br.alignZero()
	if (len(br.src)*8-br.consumed())/8 < mlen {
		fail()
	}
	for ; mlen > 0; mlen-- {
		d.out = append(d.out, byte(br.read(8)))
	}
}

func (d *decoder) windowBits() int {
	br := &d.br
	if br.read(1) == 0 {
		return 16
	}
	if n := br.read(3); n != 0 {
		return 17 + n
	}
	switch n := br.read(3); n {
	case 0:
		return 17
	case 1: // large window brotli, not part of RFC 7932
		fail()
	default:
		return 8 + n
	}
	return 0
}

// Context lookup tables for UTF8 and signed literal context modes (RFC 7932
// section 7.1).
var utf8Lut0 = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 4, 0, 0, 4, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	8, 12, 16, 12, 12, 20, 12, 16, 24, 28, 12, 12, 32, 12, 36, 12,
	44, 44, 44, 44, 44, 44, 44, 44, 44, 44, 32, 32, 24, 40, 28, 12,
	12, 48, 52, 52, 52, 48, 52, 52, 52, 48, 52, 52, 52, 52, 52, 48,
	52, 52, 52, 52, 52, 48, 52, 52, 52, 52, 52, 24, 12, 28, 12, 12,
	12, 56, 60, 60, 60, 56, 60, 60, 60, 56, 60, 60, 60, 60, 60, 56,
	60, 60, 60, 60, 60, 56, 60, 60, 60, 60, 60, 24, 12, 28, 12, 0,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
}

var utf8Lut1 = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1,
	1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1,
	1, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 1, 1, 1, 1, 0,
	// 128-223 are 0, 224-255 are 2.
	224: 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
}

var signedLut = func() (t [256]uint8) {
	for i := range t {
		switch {
		case i == 0:
			t[i] = 0
		case i < 16:
			t[i] = 1
		case i < 64:
			t[i] = 2
		case i < 128:
			t[i] = 3
		case i < 192:
			t[i] = 4
		case i < 240:
			t[i] = 5
		case i < 255:
			t[i] = 6
		default:
			t[i] = 7
		}
	}
	return t
}()

func literalContext(mode uint8, p1, p2 byte) int {
	switch mode {
	case 0: // LSB6
		return int(p1 & 63)
	case 1: // MSB6
		return int(p1 >> 2)
	case 2: // UTF8
		return int(utf8Lut0[p1] | utf8Lut1[p2])
	default: // signed
		return int(signedLut[p1]<<3 | signedLut[p2])
	}
}

// metaState holds the block switches, context maps and prefix codes of one
// compressed meta-block.
type metaState struct {
	lit, cmd, dst blockSwitch
	npostfix      uint
	ndirect       int
	modes         []uint8 // literal context mode per literal block type
	cmapL, cmapD  []uint8
	litCodes      []*prefixCode
	cmdCodes      []*prefixCode
	distCodes     []*prefixCode
}

// readSwitches reads the block switches and the distance parameters at the
// start of a compressed meta-block.
func (b *bitReader) readSwitches(ms *metaState) {
	b.readBlockSwitch(&ms.lit)
	b.readBlockSwitch(&ms.cmd)
	b.readBlockSwitch(&ms.dst)
	ms.npostfix = uint(b.read(2))
	ms.ndirect = b.read(4) << ms.npostfix
}

// readPrefixCodes fills codes with prefix codes over alphabets of the given
// size.
func (b *bitReader) readPrefixCodes(codes []*prefixCode, alphabet int) {
	for i := range codes {
		codes[i] = b.readPrefixCode(alphabet)
		b.check()
	}
}

// metaBlock decodes a compressed meta-block of mlen bytes.
func (d *decoder) metaBlock(mlen int) {
	br := &d.br
	// The buffers are made here, rather than in helpers returning them, so
	// that they stay on the stack.
	var ms metaState
	br.readSwitches(&ms)
	ms.modes = make([]uint8, ms.lit.ntypes)
	for i := range ms.modes {
		ms.modes[i] = uint8(br.read(2))
	}
	ntreesL := br.readVarLen8() + 1
	ms.cmapL = br.readContextMap(64*ms.lit.ntypes, ntreesL)
	ntreesD := br.readVarLen8() + 1
	ms.cmapD = br.readContextMap(4*ms.dst.ntypes, ntreesD)
	br.check()
	ms.litCodes = make([]*prefixCode, ntreesL)
	br.readPrefixCodes(ms.litCodes, 256)
	ms.cmdCodes = make([]*prefixCode, ms.cmd.ntypes)
	br.readPrefixCodes(ms.cmdCodes, 704)
	ms.distCodes = make([]*prefixCode, ntreesD)
	br.readPrefixCodes(ms.distCodes, 16+ms.ndirect+48<<ms.npostfix)

	// The output grows as it is produced (not by the declared mlen), so a
	// short malformed stream cannot make the decoder allocate much.
	end := len(d.out) + mlen
	for len(d.out) < end {
		br.check()
		if d.command(&ms, end) {
			break
		}
	}
}

// command decodes one insert-and-copy command, reporting whether the
// meta-block ended with its literals.
func (d *decoder) command(ms *metaState, end int) (done bool) {
	br := &d.br
	br.next(&ms.cmd)
	c := br.symbol(ms.cmdCodes[ms.cmd.cur])
	ilen, clen := br.insertCopyLengths(c)
	if ilen > end-len(d.out) {
		fail()
	}
	d.insertLiterals(ms, ilen)
	if len(d.out) == end {
		return true
	}

	code := 0 // insert-and-copy codes below 128 imply distance code 0
	if c >= 128 {
		code = br.distanceCode(ms, clen)
	}
	dist := d.distance(code, ms.npostfix, ms.ndirect)
	maxDist := min(d.window, len(d.out))
	if dist > maxDist {
		if code == 0 {
			d.distIdx++ // undo the roll of distance(); dictionary words do not touch the ring
		}
		if br.stats != nil {
			br.stats.dictRefs++
		}
		d.dictionaryWord(dist-maxDist-1, clen, end)
		return false
	}
	d.copyBack(code, dist, clen, end)
	return false
}

// copyBack appends clen bytes copied from dist bytes back and records the
// distance in the ring.
func (d *decoder) copyBack(code, dist, clen, end int) {
	if d.br.stats != nil {
		d.br.stats.copies++
		if code >= 16 {
			d.br.stats.explicitDist++
		}
	}
	// Distance code 0 rolled the ring back one slot; storing the same
	// distance again leaves it unchanged, as RFC 7932 requires.
	d.dist[d.distIdx&3] = dist
	d.distIdx++
	if clen > end-len(d.out) {
		fail()
	}
	from := len(d.out) - dist
	for i := range clen {
		d.out = append(d.out, d.out[from+i])
	}
}

// insertCopyLengths decodes an insert-and-copy command code into the insert
// and copy lengths.
func (b *bitReader) insertCopyLengths(c int) (ilen, clen int) {
	var ic, cc int
	if c < 128 {
		ic, cc = c>>3&7, c>>6<<3+c&7
	} else {
		cell := c>>6 - 2
		ic, cc = insRange[cell]+c>>3&7, copyRange[cell]+c&7
	}
	ilen = insBase[ic] + b.read(insExtra[ic])
	clen = copyBase[cc] + b.read(copyExtra[cc])
	return ilen, clen
}

// insertLiterals decodes ilen literals.
func (d *decoder) insertLiterals(ms *metaState, ilen int) {
	br := &d.br
	for ; ilen > 0; ilen-- {
		br.next(&ms.lit)
		var p1, p2 byte
		if n := len(d.out); n >= 2 {
			p1, p2 = d.out[n-1], d.out[n-2]
		} else if n == 1 {
			p1 = d.out[0]
		}
		tree := ms.cmapL[64*ms.lit.cur+literalContext(ms.modes[ms.lit.cur], p1, p2)]
		d.out = append(d.out, byte(br.symbol(ms.litCodes[tree])))
	}
}

// distanceCode reads the distance code of a copy of clen bytes.
func (b *bitReader) distanceCode(ms *metaState, clen int) int {
	b.next(&ms.dst)
	ctx := 3
	if clen <= 4 {
		ctx = clen - 2
	}
	return b.symbol(ms.distCodes[ms.cmapD[4*ms.dst.cur+ctx]])
}

// distance converts a distance code to a distance (RFC 7932 section 4).
func (d *decoder) distance(code int, npostfix uint, ndirect int) int {
	if code == 0 {
		d.distIdx--
		return d.dist[d.distIdx&3]
	}
	if code < 16 {
		return d.recentDistance(code)
	}
	if code < 16+ndirect {
		return code - 15
	}
	c := code - ndirect - 16
	ndistbits := uint(1 + c>>(npostfix+1))
	extra := d.br.read(ndistbits)
	hcode := c >> npostfix
	lcode := c & (1<<npostfix - 1)
	offset := (2+hcode&1)<<ndistbits - 4
	return (offset+extra)<<npostfix + lcode + ndirect + 1
}

// recentDistance converts a distance code 1 to 15, which refer to the ring
// of recent distances, to a distance.
func (d *decoder) recentDistance(code int) int {
	last, second := d.dist[(d.distIdx-1)&3], d.dist[(d.distIdx-2)&3]
	var v int
	switch code {
	case 1:
		v = second
	case 2:
		v = d.dist[(d.distIdx-3)&3]
	case 3:
		v = d.dist[(d.distIdx-4)&3]
	default:
		v = adjustedDistance(code, last, second)
	}
	if v <= 0 {
		fail()
	}
	return v
}

// adjustedDistance applies the small offsets of distance codes 4 to 15 to
// the last or second-to-last distance.
func adjustedDistance(code, last, second int) int {
	base := last
	k := code - 4
	if code >= 10 {
		base = second
		k = code - 10
	}
	delta := k/2 + 1
	if k%2 == 0 {
		delta = -delta
	}
	return base + delta
}

// dictionaryWord appends a transformed static dictionary word.
func (d *decoder) dictionaryWord(wordID, length, end int) {
	if length < 4 || length > 24 {
		fail()
	}
	dict, err := dictionary()
	if err != nil {
		panic(failure{err})
	}
	nbits := dictSizeBits[length]
	idx := wordID & (1<<nbits - 1)
	t := wordID >> nbits
	if t >= len(transforms) {
		fail()
	}
	off := dictOffset[length] + idx*length
	n := len(d.out)
	d.out = appendTransformed(d.out, dict[off:off+length], t)
	if len(d.out) > end {
		d.out = d.out[:n]
		fail()
	}
}
