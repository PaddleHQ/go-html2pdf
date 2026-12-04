package font

import (
	"bytes"
	"compress/zlib"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Reading fonts back --------------------------------------------------

// sfntTables returns every table of an sfnt.
func sfntTables(t testing.TB, data []byte) map[string][]byte {
	t.Helper()
	r := bytes.NewReader(data)
	dir, err := readDir(r, 0)
	require.NoError(t, err)
	m := map[string][]byte{}
	for tag, rec := range dir {
		require.LessOrEqual(t, uint64(rec.offset)+uint64(rec.length), uint64(len(data)), "table %q out of range", tag)
		m[tag] = data[rec.offset : rec.offset+rec.length]
	}
	return m
}

// checkSFNT verifies the table directory checksums and the head
// checkSumAdjustment of an sfnt.
func checkSFNT(t testing.TB, data []byte) {
	t.Helper()
	n := int(u16(data, 4))
	for i := range n {
		e := data[12+16*i:]
		off, length := u32(e, 8), u32(e, 12)
		assert.Zero(t, off%4, "table %q not 4-byte aligned", e[:4])
		tbl := append([]byte(nil), data[off:off+length]...)
		if string(e[:4]) == "head" {
			put32(tbl, 8, 0)
		}
		assert.Equal(t, u32(e, 4), tableChecksum(tbl), "table %q checksum", e[:4])
	}
	assert.Equal(t, uint32(0xB1B0AFBA), tableChecksum(data), "font checksum (checkSumAdjustment)")
}

// glyphBytes returns glyph gid's glyf data.
func glyphBytes(tables map[string][]byte, gid int) []byte {
	loca, glyf := tables["loca"], tables["glyf"]
	var start, end int
	if u16(tables["head"], 50) != 0 {
		start, end = int(u32(loca, 4*gid)), int(u32(loca, 4*gid+4))
	} else {
		start, end = 2*int(u16(loca, 2*gid)), 2*int(u16(loca, 2*gid+2))
	}
	if start > end || end > len(glyf) {
		return nil
	}
	return glyf[start:end]
}

// outline is a glyph in a form independent of its byte encoding.
type outline struct {
	NContours int
	BBox      [4]int
	Ends      []int
	Instr     []byte
	On        []bool
	X, Y      []int
	Overlap   bool
	Composite []byte // component records
}

func parseOutline(t testing.TB, g []byte) outline {
	t.Helper()
	var o outline
	if len(g) == 0 {
		return o
	}
	o.NContours = int(i16(g, 0))
	for i := range o.BBox {
		o.BBox[i] = int(i16(g, 2+2*i))
	}
	p := 10
	if o.NContours < 0 {
		hasInstr := false
		for more := true; more; {
			f := u16(g, p)
			n := 6 // flags, glyph index, byte arguments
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
			p += n
			hasInstr = hasInstr || f&haveInstructions != 0
			more = f&moreComponents != 0
		}
		o.Composite = g[10:p]
		if hasInstr {
			n := int(u16(g, p))
			o.Instr = g[p+2 : p+2+n]
		}
		return o
	}
	for i := 0; i < o.NContours; i++ {
		o.Ends = append(o.Ends, int(u16(g, p)))
		p += 2
	}
	total := 0
	if o.NContours > 0 {
		total = o.Ends[len(o.Ends)-1] + 1
	}
	n := int(u16(g, p))
	o.Instr = g[p+2 : p+2+n]
	p += 2 + n
	var flags []byte
	for len(flags) < total {
		f := g[p]
		p++
		flags = append(flags, f)
		if f&8 != 0 {
			for r := int(g[p]); r > 0; r-- {
				flags = append(flags, f)
			}
			p++
		}
	}
	if total > 0 {
		o.Overlap = flags[0]&0x40 != 0
	}
	coords := func(short, same byte) []int {
		out := make([]int, 0, len(flags))
		v := 0
		for _, f := range flags {
			switch {
			case f&short != 0:
				d := int(g[p])
				p++
				if f&same == 0 {
					d = -d
				}
				v += d
			case f&same == 0:
				v += int(i16(g, p))
				p += 2
			}
			out = append(out, v)
		}
		return out
	}
	o.X = coords(2, 0x10)
	o.Y = coords(4, 0x20)
	for _, f := range flags {
		o.On = append(o.On, f&1 != 0)
	}
	return o
}

// compareFonts checks that decoded has the same tables as orig: identical
// bytes, except head.checkSumAdjustment and glyf/loca, which are compared
// glyph by glyph.
func compareFonts(t testing.TB, orig, decoded []byte) {
	t.Helper()
	checkSFNT(t, decoded)
	assert.Equal(t, u32(orig, 0), u32(decoded, 0), "flavor")
	a, b := sfntTables(t, orig), sfntTables(t, decoded)
	assert.Len(t, b, len(a), "table count")
	for tag, want := range a {
		got, ok := b[tag]
		switch {
		case !ok:
			assert.True(t, ok, "table %q missing", tag)
		case tag == "glyf" || tag == "loca":
		case tag == "head":
			assert.Equal(t, want[:8], got[:8], "head differs")
			assert.Equal(t, want[12:], got[12:], "head differs")
		default:
			assert.Equal(t, want, got, "table %q differs", tag)
		}
	}
	if _, ok := a["glyf"]; ok {
		n := int(u16(a["maxp"], 4))
		for g := range n {
			want, got := parseOutline(t, glyphBytes(a, g)), parseOutline(t, glyphBytes(b, g))
			assert.Equal(t, want, got, "glyph %d differs", g)
		}
	}
}

// --- Test fonts ----------------------------------------------------------

// encodeGlyph writes a simple glyph the plain way: every flag explicit and
// every coordinate a 16-bit word, so that it differs in bytes (not in
// meaning) from what the WOFF2 decoder writes.
func encodeGlyph(bbox [4]int, ends []int, instr []byte, on []bool, xs, ys []int, overlap bool) []byte {
	g := be(len(ends), bbox[0], bbox[1], bbox[2], bbox[3])
	for _, e := range ends {
		g = append(g, be(e)...)
	}
	g = append(g, be(len(instr), instr)...)
	for i := range xs {
		f := byte(0)
		if on[i] {
			f = 1
		}
		if i == 0 && overlap {
			f |= 0x40
		}
		g = append(g, f)
	}
	px := 0
	for _, x := range xs {
		g = append(g, be(x-px)...)
		px = x
	}
	py := 0
	for _, y := range ys {
		g = append(g, be(y-py)...)
		py = y
	}
	return g
}

// richFont extends testFont with glyphs that exercise every part of the
// WOFF2 glyf transform: all coordinate triplet classes, off-curve points,
// instructions, the overlap flag, an explicit bounding box, repeated flags
// and a composite glyph with every kind of transform and instructions.
// lsbOffset is added to glyph 1's left side bearing, so that it no longer
// equals its xMin.
func richFont(lsbOffset int) []byte {
	tables := map[string][]byte{}
	base := testFont(4, "Rich", false, false)
	r := bytes.NewReader(base)
	dir, _ := readDir(r, 0)
	for tag := range dir {
		tables[tag] = dir.read(r, tag)
	}

	tri := be(1, 0, 0, 500, 700, 2, 0, []byte{1, 1, 1}, 0, 500, -250, 0, 0, 700)

	// Glyph 1: two contours of deltas covering each triplet class.
	deltas := [][2]int{
		{0, 5},
		{0, -1000},
		{7, 0},
		{-1200, 0},
		{30, -40},
		{-64, 64},
		{500, -700},
		{-768, 10},
		{3000, -4000},
		{-4095, 4095},
		{5000, 6000},
		{-20000, 300},
		{1, 1},
		{-1, -1},
		{64, -64},
		{65, 65},
		{768, -768},
		{769, 0},
		{0, 1279},
		{0, 1280},
		{4096, 1},
		{0, 0},
	}
	xs, ys := make([]int, 0, len(deltas)), make([]int, 0, len(deltas))
	on := make([]bool, 0, len(deltas))
	x, y := 100, 100
	for i, d := range deltas {
		x, y = x+d[0], y+d[1]
		xs, ys, on = append(xs, x), append(ys, y), append(on, i%3 != 2)
	}
	minX, minY, maxX, maxY := xs[0], ys[0], xs[0], ys[0]
	for i := range xs {
		minX, minY, maxX, maxY = min(minX, xs[i]), min(minY, ys[i]), max(maxX, xs[i]), max(maxY, ys[i])
	}
	// A bounding box larger than the points' must be stored explicitly.
	complexGlyph := encodeGlyph([4]int{minX - 10, minY, maxX, maxY + 10}, []int{10, len(xs) - 1},
		[]byte{0xb0, 0x01, 0x2c}, on, xs, ys, true)

	// Glyph 2: composite of glyphs 0, 3 and 1.
	comp := be(-1, -50, -60, 7000, 8000,
		argsAreWords|0x2|haveScale|moreComponents, 0, 300, -200, 0x2000,
		0x2|haveXYScale|moreComponents, 3, []byte{1, 2}, 0x4000, 0x3000,
		0x2|haveTwoByTwo|haveInstructions, 1, []byte{5, 6}, 0x4000, 0, 0, 0x4000,
		2, []byte{0x4b, 0x52})

	// Glyph 3: a run of identical flags and an off-curve point.
	xs, ys, on = make([]int, 0, 12), make([]int, 0, 12), make([]bool, 0, 12)
	for i := range 11 {
		xs, ys, on = append(xs, 10+5*i), append(ys, 10), append(on, true)
	}
	xs, ys, on = append(xs, 60), append(ys, 5), append(on, false)
	run := encodeGlyph([4]int{10, 5, 60, 10}, []int{len(xs) - 1}, nil, on, xs, ys, false)

	pad := func(b []byte) []byte {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	outlines := [][]byte{tri, complexGlyph, comp, run, nil}
	glyf := make([]byte, 0, 256)
	loca := make([]byte, 0, 4*(len(outlines)+1))
	for _, g := range outlines {
		loca = append(loca, be(uint32(len(glyf)))...)
		glyf = append(glyf, pad(g)...)
	}
	loca = append(loca, be(uint32(len(glyf)))...)
	tables["glyf"], tables["loca"] = glyf, loca
	put16(tables["head"], 50, 1) // long loca
	// Left side bearings equal to xMin, as fonts normally have them.
	tables["hmtx"] = be(500, 0, 600, minX-10+lsbOffset, 700, -50, 800, 10, 0)
	return buildSFNT(tables)
}

// cffFont is an sfnt with CFF outlines (flavor OTTO, no glyf table).
func cffFont() []byte { return cffSFNT(testCFF(false), "Cff") }

// --- Encoders (test only) ------------------------------------------------

type tableList []sfntTable

func sortedTables(t testing.TB, sfnt []byte) tableList {
	m := sfntTables(t, sfnt)
	l := make(tableList, 0, len(m))
	for tag, data := range m {
		l = append(l, sfntTable{tag, data})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].tag < l[j].tag })
	return l
}

// encodeWOFF builds a WOFF 1.0 file; tables are zlib-compressed when that
// makes them smaller and compress is set.
func encodeWOFF(t testing.TB, sfnt []byte, compress bool) []byte {
	tables := sortedTables(t, sfnt)
	n := len(tables)
	dir := make([]byte, 0, 20*n)
	var body []byte
	off := 44 + 20*n
	for _, tb := range tables {
		data := tb.data
		if compress {
			var buf bytes.Buffer
			w := zlib.NewWriter(&buf)
			_, err := w.Write(data)
			require.NoError(t, err)
			require.NoError(t, w.Close())
			if buf.Len() < len(data) {
				data = buf.Bytes()
			}
		}
		dir = append(dir, be(tb.tag, uint32(off+len(body)), uint32(len(data)), uint32(len(tb.data)), tableChecksum(tb.data))...)
		body = append(body, data...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	total := 44 + len(dir) + len(body)
	hdr := be("wOFF", u32(sfnt, 0), uint32(total), n, 0, uint32(len(sfnt)), 1, 0,
		uint32(0), uint32(0), uint32(0), uint32(0), uint32(0))
	return append(append(hdr, dir...), body...)
}

func base128(v uint32) []byte {
	b := []byte{byte(v & 0x7f)}
	for v >>= 7; v != 0; v >>= 7 {
		b = append([]byte{byte(v&0x7f) | 0x80}, b...)
	}
	return b
}

func u255(v int) []byte {
	switch {
	case v < 253:
		return []byte{byte(v)}
	case v < 506:
		return []byte{255, byte(v - 253)}
	case v < 762:
		return []byte{254, byte(v - 506)}
	}
	return []byte{253, byte(v >> 8), byte(v)}
}

// storedBrotli wraps data in a Brotli stream of uncompressed meta-blocks.
func storedBrotli(data []byte) []byte {
	var out []byte
	var acc uint64
	var nacc uint
	bits := func(v uint64, n uint) {
		acc |= v << nacc
		nacc += n
		for nacc >= 8 {
			out = append(out, byte(acc))
			acc >>= 8
			nacc -= 8
		}
	}
	flush := func() {
		if nacc > 0 {
			bits(0, 8-nacc)
		}
	}
	bits(0, 1) // WBITS 16
	for len(data) > 0 {
		chunk := data[:min(len(data), 65536)]
		data = data[len(chunk):]
		bits(0, 1)                     // ISLAST
		bits(0, 2)                     // MNIBBLES = 4
		bits(uint64(len(chunk)-1), 16) // MLEN - 1
		bits(1, 1)                     // ISUNCOMPRESSED
		flush()
		out = append(out, chunk...)
	}
	bits(3, 2) // ISLAST, ISLASTEMPTY
	flush()
	return out
}

// transformGlyf applies the WOFF2 glyf transform.
func transformGlyf(t testing.TB, tables map[string][]byte) []byte {
	numGlyphs := int(u16(tables["maxp"], 4))
	indexFormat := int(u16(tables["head"], 50))
	nContours := make([]byte, 0, 2*numGlyphs)
	var nPoints, flags, glyphs, composites, bboxes, instrs []byte
	bboxBitmap := make([]byte, 4*((numGlyphs+31)/32))
	overlap := make([]byte, (numGlyphs+7)/8)
	useOverlap := false
	for g := range numGlyphs {
		o := parseOutline(t, glyphBytes(tables, g))
		nContours = append(nContours, be(o.NContours)...)
		switch {
		case o.NContours > 0:
			prev := -1
			for _, e := range o.Ends {
				nPoints = append(nPoints, u255(e-prev)...)
				prev = e
			}
			px, py := 0, 0
			for i := range o.X {
				f, data := tripletEncode(o.On[i], o.X[i]-px, o.Y[i]-py)
				flags = append(flags, f)
				glyphs = append(glyphs, data...)
				px, py = o.X[i], o.Y[i]
			}
			glyphs = append(glyphs, u255(len(o.Instr))...)
			instrs = append(instrs, o.Instr...)
			bb := [4]int{o.X[0], o.Y[0], o.X[0], o.Y[0]}
			for i := range o.X {
				bb = [4]int{min(bb[0], o.X[i]), min(bb[1], o.Y[i]), max(bb[2], o.X[i]), max(bb[3], o.Y[i])}
			}
			if bb != o.BBox {
				bboxBitmap[g>>3] |= 0x80 >> (g & 7)
				bboxes = append(bboxes, be(o.BBox[0], o.BBox[1], o.BBox[2], o.BBox[3])...)
			}
			if o.Overlap {
				overlap[g>>3] |= 0x80 >> (g & 7)
				useOverlap = true
			}
		case o.NContours < 0:
			bboxBitmap[g>>3] |= 0x80 >> (g & 7)
			bboxes = append(bboxes, be(o.BBox[0], o.BBox[1], o.BBox[2], o.BBox[3])...)
			composites = append(composites, o.Composite...)
			if o.Instr != nil {
				glyphs = append(glyphs, u255(len(o.Instr))...)
				instrs = append(instrs, o.Instr...)
			}
		}
	}
	bboxStream := make([]byte, 0, len(bboxBitmap)+len(bboxes))
	bboxStream = append(append(bboxStream, bboxBitmap...), bboxes...)
	options := 0
	if useOverlap {
		options = 1
	}
	out := be(0, options, numGlyphs, indexFormat)
	streams := [][]byte{nContours, nPoints, flags, glyphs, composites, bboxStream, instrs}
	for _, s := range streams {
		out = append(out, be(uint32(len(s)))...)
	}
	for _, s := range streams {
		out = append(out, s...)
	}
	if useOverlap {
		out = append(out, overlap...)
	}
	return out
}

// tripletEncode is the inverse of tripletDecode (as in the reference
// encoder).
func tripletEncode(onCurve bool, x, y int) (flagByte byte, data []byte) {
	ax, ay := max(x, -x), max(y, -y)
	f := 0
	if !onCurve {
		f = 128
	}
	xs, ys := 0, 0
	if x >= 0 {
		xs = 1
	}
	if y >= 0 {
		ys = 1
	}
	xy := xs + 2*ys
	switch {
	case x == 0 && ay < 1280:
		return byte(f + (ay&0xf00)>>7 + ys), []byte{byte(ay)}
	case y == 0 && ax < 1280:
		return byte(f + 10 + (ax&0xf00)>>7 + xs), []byte{byte(ax)}
	case ax < 65 && ay < 65:
		return byte(f + 20 + (ax-1)&0x30 + ((ay-1)&0x30)>>2 + xy), []byte{byte((ax-1)&0xf<<4 | (ay-1)&0xf)}
	case ax < 769 && ay < 769:
		return byte(f + 84 + 12*(((ax-1)&0x300)>>8) + ((ay-1)&0x300)>>6 + xy), []byte{byte(ax - 1), byte(ay - 1)}
	case ax < 4096 && ay < 4096:
		return byte(f + 120 + xy), []byte{byte(ax >> 4), byte((ax&0xf)<<4 | ay>>8), byte(ay)}
	}
	return byte(f + 124 + xy), []byte{byte(ax >> 8), byte(ax), byte(ay >> 8), byte(ay)}
}

// transformHmtx applies the WOFF2 hmtx transform, or returns nil if the
// side bearings do not allow it.
func transformHmtx(t testing.TB, tables map[string][]byte) []byte {
	numGlyphs, nhm := int(u16(tables["maxp"], 4)), int(u16(tables["hhea"], 34))
	hmtx := tables["hmtx"]
	lsb := func(g int) int {
		if g < nhm {
			return int(i16(hmtx, 4*g+2))
		}
		return int(i16(hmtx, 4*nhm+2*(g-nhm)))
	}
	xMin := func(g int) int { return parseOutline(t, glyphBytes(tables, g)).BBox[0] }
	flags := byte(3)
	for g := range numGlyphs {
		if lsb(g) != xMin(g) {
			if g < nhm {
				flags &^= 1
			} else {
				flags &^= 2
			}
		}
	}
	if flags == 0 {
		return nil
	}
	out := []byte{flags}
	for g := range nhm {
		out = append(out, be(int(u16(hmtx, 4*g)))...)
	}
	for g := range numGlyphs {
		if g < nhm && flags&1 == 0 || g >= nhm && flags&2 == 0 {
			out = append(out, be(lsb(g))...)
		}
	}
	return out
}

// encodeWOFF2 builds a WOFF2 file, optionally with the glyf, loca and hmtx
// transforms, compressing the table data with compress.
func encodeWOFF2(t testing.TB, sfnt []byte, transform bool, compress func([]byte) []byte) []byte {
	tables := sortedTables(t, sfnt)
	m := sfntTables(t, sfnt)
	var dir, stream []byte
	for _, tb := range tables {
		idx := 63
		for i, k := range &woff2KnownTags {
			if k == tb.tag {
				idx = i
			}
		}
		data, version, transformed := tb.data, 0, false
		switch tb.tag {
		case "glyf", "loca":
			version = 3
			if transform {
				version, transformed = 0, true
				data = nil
				if tb.tag == "glyf" {
					data = transformGlyf(t, m)
				}
			}
		case "hmtx":
			if transform && m["glyf"] != nil {
				if h := transformHmtx(t, m); h != nil {
					data, version, transformed = h, 1, true
				}
			}
		}
		dir = append(dir, byte(idx|version<<6))
		if idx == 63 {
			dir = append(dir, tb.tag...)
		}
		dir = append(dir, base128(uint32(len(tb.data)))...)
		if transformed {
			dir = append(dir, base128(uint32(len(data)))...)
		}
		stream = append(stream, data...)
	}
	comp := compress(stream)
	body := make([]byte, 0, len(dir)+len(comp)+3)
	body = append(append(body, dir...), comp...)
	for (48+len(body))%4 != 0 {
		body = append(body, 0)
	}
	hdr := be("wOF2", u32(sfnt, 0), uint32(48+len(body)), len(tables), 0, uint32(len(sfnt)),
		uint32(len(comp)), 1, 0, uint32(0), uint32(0), uint32(0), uint32(0), uint32(0))
	return append(hdr, body...)
}

// --- Tests ---------------------------------------------------------------

func testSFNTs() map[string][]byte {
	return map[string][]byte{
		"format 4":  testFont(4, "Test", false, false),
		"format 12": testFont(12, "Test", true, true),
		"rich":      richFont(0),
		"rich, lsb": richFont(5),
		"cff":       cffFont(),
	}
}

func TestWOFFRoundTrip(t *testing.T) {
	for name, sfnt := range testSFNTs() {
		for _, compress := range []bool{false, true} {
			got, err := unwrapFont(encodeWOFF(t, sfnt, compress))
			if !assert.NoError(t, err, "%s (compressed %v)", name, compress) {
				continue
			}
			compareFonts(t, sfnt, got)
		}
	}
}

func TestWOFF2RoundTrip(t *testing.T) {
	for name, sfnt := range testSFNTs() {
		for _, transform := range []bool{false, true} {
			w := encodeWOFF2(t, sfnt, transform, storedBrotli)
			got, err := unwrapFont(w)
			if !assert.NoError(t, err, "%s (transformed %v)", name, transform) {
				continue
			}
			compareFonts(t, sfnt, got)
		}
	}
}

func TestWOFF2Transforms(t *testing.T) {
	// The transformed encoding of the rich fonts really uses every
	// transform: no table is stored as is.
	for _, lsb := range []int{0, 5} {
		w := encodeWOFF2(t, richFont(lsb), true, storedBrotli)
		r := &reader{b: w, pos: 48}
		var transformed []string
		for i := 0; i < int(u16(w, 12)); i++ {
			f := r.u8()
			tag := woff2KnownTags[f&63]
			r.base128()
			if v := f >> 6; tag == "hmtx" && v == 1 || (tag == "glyf" || tag == "loca") && v == 0 {
				transformed = append(transformed, tag)
				r.base128()
			}
		}
		assert.Equal(t, []string{"glyf", "hmtx", "loca"}, transformed, "lsb offset %d: transformed tables", lsb)
	}
}

var updateFixtures = flag.Bool("update-woff", false, "regenerate testdata/rich.woff and rich.woff2 (needs the brotli command)")

// TestWOFFFixtures decodes testdata/rich.woff2, whose table data was
// compressed by the reference Brotli encoder (brotli 1.2.1, quality 11), and
// testdata/rich.woff. They were generated by
// `go test ./internal/font -run TestWOFFFixtures -update-woff`, which encodes
// richFont(0) with encodeWOFF and encodeWOFF2 (with the transforms). The
// package html2pdf tests use them too.
func TestWOFFFixtures(t *testing.T) {
	const path = "testdata/rich.woff2"
	if *updateFixtures {
		require.NoError(t, os.WriteFile("testdata/rich.woff", encodeWOFF(t, richFont(0), true), 0o644))
		w := encodeWOFF2(t, richFont(0), true, func(b []byte) []byte {
			cmd := exec.CommandContext(t.Context(), "brotli", "-c", "-q", "11")
			cmd.Stdin = bytes.NewReader(b)
			out, err := cmd.Output()
			require.NoError(t, err)
			return out
		})
		require.NoError(t, os.WriteFile(path, w, 0o644))
	}
	w, err := os.ReadFile(path)
	require.NoError(t, err)
	got, err := unwrapFont(w)
	require.NoError(t, err)
	compareFonts(t, richFont(0), got)
	w, err = os.ReadFile("testdata/rich.woff")
	require.NoError(t, err)
	got, err = unwrapFont(w)
	require.NoError(t, err)
	compareFonts(t, richFont(0), got)
}

func TestWOFFCollection(t *testing.T) {
	c := NewEmptyCollection()
	woff := encodeWOFF(t, testFont(4, "Woffy", false, false), true)
	woff2 := encodeWOFF2(t, richFont(0), true, storedBrotli)
	require.NoError(t, c.AddData(woff, "", 400, false), "AddData(WOFF)")
	require.NoError(t, c.AddData(woff2, "Web Font", 700, false), "AddData(WOFF2)")
	f := c.Match([]string{"woffy"}, 400, false)
	assert.False(t, f.IsStandard(), "WOFF face")
	assert.True(t, f.Has('A'), "WOFF face")
	assert.InDelta(t, 600, f.Advance('A'), 1e-9, "WOFF face: advance(A)")
	f = c.Match([]string{"Web Font"}, 700, false)
	require.False(t, f.IsStandard(), "WOFF2 face")
	require.Equal(t, "Web Font", f.Family(), "WOFF2 face")
	require.InDelta(t, 700, f.Advance('B'), 1e-9, "WOFF2 face: advance(B)")
	// The decoded font subsets, composite glyph and its components included.
	prog, err := f.Subset([]uint16{0, f.GlyphID('B')})
	require.NoError(t, err)
	st := sfntTables(t, prog.Data)
	for _, g := range []int{0, 1, 2, 3} {
		assert.NotEmpty(t, glyphBytes(st, g), "subset lacks glyph %d", g)
	}

	// Files work too, by content rather than extension.
	dir := t.TempDir()
	for name, data := range map[string][]byte{"a.woff2": woff2, "b.woff": woff, "c.ttf": woff2} {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, data, 0o644))
		assert.NoError(t, c.AddFile(p), "AddFile(%s)", name)
	}
	f = c.Match([]string{"rich"}, 400, false)
	assert.False(t, f.IsStandard(), "WOFF2 file not usable")
	assert.True(t, f.Has('D'), "WOFF2 file not usable")
}

func TestWOFFCFF(t *testing.T) {
	// CFF-flavored fonts decode to an OTTO sfnt, which is usable like any
	// other CFF font.
	for _, w := range [][]byte{encodeWOFF(t, cffFont(), true), encodeWOFF2(t, cffFont(), true, storedBrotli)} {
		sfnt, err := unwrapFont(w)
		require.NoError(t, err)
		assert.Equal(t, "OTTO", string(sfnt[:4]), "decoded CFF font: flavor")
		assert.NotNil(t, sfntTables(t, sfnt)["CFF "], "decoded CFF font: CFF table")
		c := NewEmptyCollection()
		require.NoError(t, c.AddData(w, "", 400, false), "AddData(CFF WOFF)")
		f := c.Match([]string{"Cff"}, 400, false)
		assert.Equal(t, OutlineCFF, f.Outlines(), "CFF WOFF face")
		assert.Equal(t, uint16(1), f.GlyphID('A'), "CFF WOFF face: gid")
		assert.InDelta(t, 700, f.Advance('B'), 1e-9, "CFF WOFF face: advance")
		_, err = f.Subset([]uint16{1})
		assert.NoError(t, err, "Subset")
	}
	// CFF2 (variable) fonts are rejected with a clear error.
	tables := sfntTables(t, cffFont())
	tables["CFF2"] = tables["CFF "]
	delete(tables, "CFF ")
	assert.ErrorIs(t, NewEmptyCollection().AddData(buildSFNT(tables), "", 400, false), errCFF2, "AddData(CFF2)")
}

func TestWOFFErrors(t *testing.T) {
	sfnt := richFont(0)
	woff := encodeWOFF(t, sfnt, true)
	woff2 := encodeWOFF2(t, sfnt, true, storedBrotli)
	// Every truncation fails cleanly.
	for n := 4; n < len(woff); n++ {
		_, err := unwrapFont(woff[:n])
		require.Error(t, err, "WOFF truncated to %d bytes", n)
	}
	for n := 4; n < len(woff2); n++ {
		_, err := unwrapFont(woff2[:n])
		require.Error(t, err, "WOFF2 truncated to %d bytes", n)
	}
	// Every single-byte corruption either fails or decodes, without
	// panicking.
	for i := range woff2 {
		b := append([]byte(nil), woff2...)
		b[i] ^= 0x5a
		_, _ = unwrapFont(b) // either result is fine
		b = append([]byte(nil), woff...)
		if i < len(b) {
			b[i] ^= 0x5a
			_, _ = unwrapFont(b)
		}
	}

	mod := func(b []byte, f func([]byte)) []byte {
		b = append([]byte(nil), b...)
		f(b)
		return b
	}
	ttcf := mod(woff2, func(b []byte) { copy(b[4:], "ttcf") })
	_, err := unwrapFont(ttcf)
	if assert.Error(t, err, "WOFF2 collection") {
		assert.Contains(t, err.Error(), "collection", "WOFF2 collection")
	}
	// A table declaring a huge decoded size is refused before decoding.
	bomb := mod(woff, func(b []byte) { put32(b, 44+12, 1<<30) })
	_, err = unwrapFont(bomb)
	assert.ErrorIs(t, err, errLarge, "WOFF bomb")
	_, err = unwrapFontLimit(woff2, 200)
	assert.ErrorIs(t, err, errLarge, "WOFF2 over limit")
	// Decompressed data longer or shorter than the directory says.
	long := encodeWOFF2(t, sfnt, true, func(b []byte) []byte { return storedBrotli(append(b, 0)) })
	short := encodeWOFF2(t, sfnt, true, func(b []byte) []byte { return storedBrotli(b[:len(b)-1]) })
	for name, w := range map[string][]byte{"long": long, "short": short} {
		_, err = unwrapFont(w)
		assert.Error(t, err, "WOFF2 with %s stream", name)
	}
	assert.Error(t, NewEmptyCollection().AddData(woff2[:100], "", 400, false), "AddData(truncated WOFF2)")
}

// TestLocalWOFFFiles decodes the WOFF and WOFF2 files listed in
// $HTML2PDF_WOFF_FILES (separated by the OS path list separator) and
// compares each glyph with a sibling .ttf or .woff of the same name when
// there is one. Third-party fonts are not committed, so this only runs on
// request.
func TestLocalWOFFFiles(t *testing.T) {
	list := os.Getenv("HTML2PDF_WOFF_FILES")
	if list == "" {
		t.Skip("HTML2PDF_WOFF_FILES not set")
	}
	for _, p := range filepath.SplitList(list) {
		data, err := os.ReadFile(p)
		require.NoError(t, err)
		sfnt, err := unwrapFont(data)
		if !assert.NoError(t, err, "%s", p) {
			continue
		}
		checkSFNT(t, sfnt)
		c := NewEmptyCollection()
		assert.NoError(t, c.AddData(data, "Local", 400, false), "%s: AddData", p)
		base := strings.TrimSuffix(p, filepath.Ext(p))
		for _, ext := range []string{".ttf", ".woff"} {
			ref := base + ext
			if ref == p {
				continue
			}
			rb, err := os.ReadFile(ref)
			if err != nil {
				continue
			}
			rb, err = unwrapFont(rb)
			if !assert.NoError(t, err, "%s", ref) {
				continue
			}
			a, b := sfntTables(t, rb), sfntTables(t, sfnt)
			n := int(u16(a["maxp"], 4))
			diff := 0
			for g := range n {
				if !reflect.DeepEqual(parseOutline(t, glyphBytes(a, g)), parseOutline(t, glyphBytes(b, g))) {
					diff++
				}
			}
			for _, tag := range []string{"hmtx", "cmap", "hhea"} {
				assert.Equal(t, a[tag], b[tag], "%s: %s differs from %s", p, tag, ref)
			}
			t.Logf("%s: %d glyphs, %d differ from %s", p, n, diff, ref)
			assert.Zero(t, diff, "%s: glyphs differ from %s", p, ref)
		}
	}
}

func FuzzWOFF(f *testing.F) {
	f.Add(encodeWOFF(f, testFont(4, "F", false, false), true))
	f.Add(encodeWOFF(f, richFont(0), false))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) >= 4 {
			copy(data, "wOFF")
		}
		fuzzDecode(t, data)
	})
}

func FuzzWOFF2(f *testing.F) {
	f.Add(encodeWOFF2(f, testFont(4, "F", false, false), false, storedBrotli))
	f.Add(encodeWOFF2(f, richFont(0), true, storedBrotli))
	f.Add(encodeWOFF2(f, richFont(5), true, storedBrotli))
	if w, err := os.ReadFile("testdata/rich.woff2"); err == nil {
		f.Add(w)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) >= 4 {
			copy(data, "wOF2")
		}
		fuzzDecode(t, data)
	})
}

func fuzzDecode(t *testing.T, data []byte) {
	const limit = 1 << 20
	out, err := unwrapFontLimit(data, limit)
	if err != nil {
		return
	}
	require.LessOrEqual(t, len(out), limit, "decoded %d bytes from %d", len(out), len(data))
	// The result is something the sfnt parser copes with.
	if faces, err := scanReader(bytes.NewReader(out)); err == nil {
		for _, f := range faces {
			f.src.data = out
			f.load()
		}
	}
}

// TestWOFFTableErrorsKeepTheCause checks that a table that does not inflate
// reports the zlib error, not only errWOFF.
func TestWOFFTableErrorsKeepTheCause(t *testing.T) {
	_, err := woffTableData(tagGlyf, []byte{1, 2, 3}, 100)
	require.ErrorIs(t, err, errWOFF)
	assert.ErrorIs(t, err, zlib.ErrHeader)
}
