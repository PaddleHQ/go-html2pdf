package font

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// csInt encodes a Type 2 charstring integer operand.
func csInt(v int) []byte {
	if v >= -107 && v <= 107 {
		return []byte{byte(v + 139)}
	}
	return []byte{28, byte(v >> 8), byte(v)}
}

func cs(parts ...any) []byte {
	var b []byte
	for _, p := range parts {
		switch p := p.(type) {
		case int:
			b = append(b, csInt(p)...)
		case byte:
			b = append(b, p)
		case []byte:
			b = append(b, p...)
		}
	}
	return b
}

// Charstring operators.
const (
	tHstem     byte = 1
	tRlineto   byte = 5
	tCallsubr  byte = 10
	tReturn    byte = 11
	tEndchar   byte = 14
	tHintmask  byte = 19
	tRmoveto   byte = 21
	tCallgsubr byte = 29
)

// Synthetic glyphs: .notdef, A (calls local subr 0), B (stem hints, a
// hintmask and global subr 0), C (plain) and D (local subr 1). The global
// subr 1 is never called.
var (
	testCharStrings = [][]byte{
		cs(tEndchar),
		cs(100, 0, tRmoveto, -107, tCallsubr, tEndchar),
		cs(0, 50, tHstem, 10, 20, tHintmask, byte(0xC0), 100, 100, tRmoveto, -107, tCallgsubr, tEndchar),
		cs(50, 0, tRmoveto, 400, 0, -200, 600, tRlineto, tEndchar),
		cs(50, 0, tRmoveto, -106, tCallsubr, tEndchar),
	}
	testLocalSubrs  = [][]byte{cs(200, 0, -100, 300, tRlineto, tReturn), cs(300, 0, -150, 500, tRlineto, tReturn)}
	testGlobalSubrs = [][]byte{cs(300, 0, -150, 500, tRlineto, tReturn), cs(1, 1, tRlineto, tReturn)}
)

// testCFF builds a CFF table holding the synthetic glyphs, name-keyed or
// (cid) CID-keyed with two font dicts, the second for glyphs 3 and 4.
func testCFF(cid bool) []byte {
	private := func(subrs [][]byte) (dict, idx []byte) {
		dict = append(appendCFFInt(append(appendCFFInt(nil, 500), 20), 0), 21)        // defaultWidthX nominalWidthX
		dict = append(appendCFFInt(appendCFFInt(appendCFFInt(dict, -10), 0), 500), 6) // BlueValues
		dict = append(appendCFFInt5(dict, len(dict)+6), opSubrs)
		return dict, cffIndex(subrs)
	}
	type priv struct{ dict, subrs []byte }
	privs := []priv{}
	d, s := private(testLocalSubrs)
	privs = append(privs, priv{d, s})
	if cid {
		d, s = private([][]byte{testGlobalSubrs[1], testLocalSubrs[1]})
		privs = append(privs, priv{d, s})
	}
	// CID charset: glyph i has CID 10*i, unlike the subsets we write.
	charset := []byte{0}
	for g := 1; g < len(testCharStrings); g++ {
		v := g
		if cid {
			v = 10 * g
		}
		charset = append(charset, byte(v>>8), byte(v))
	}
	fdSelect := []byte{3, 0, 2, 0, 0, 0, 0, 3, 1, 0, 5}

	build := func(charsetOff, fdSelectOff, csOff, fdArrayOff int, privOffs []int) (top, fdArray []byte) {
		if cid {
			top = append(appendCFFInt(appendCFFInt(appendCFFInt(top, 391), 392), 3), 12, 30)
		}
		top = append(appendCFFInt(appendCFFInt(appendCFFInt(appendCFFInt(top, -20), -250), 1000), 900), 5) // FontBBox
		top = append(appendCFFInt(top, 391), 0)                                                            // version (SID)
		top = append(appendCFFInt5(top, charsetOff), opCharset)
		top = append(appendCFFInt5(top, csOff), opCharStrings)
		if cid {
			top = append(appendCFFInt5(top, fdArrayOff), 12, 36)
			top = append(appendCFFInt5(top, fdSelectOff), 12, 37)
			dicts := make([][]byte, 0, len(privs))
			for i, p := range privs {
				fd := append(appendCFFInt(nil, 393), 12, 38) // FontName
				fd = append(appendCFFInt5(appendCFFInt5(fd, len(p.dict)), privOffs[i]), opPrivate)
				dicts = append(dicts, fd)
			}
			fdArray = cffIndex(dicts)
		} else {
			top = append(appendCFFInt5(appendCFFInt5(top, len(privs[0].dict)), privOffs[0]), opPrivate)
		}
		return cffIndex([][]byte{top}), fdArray
	}
	names := cffIndex([][]byte{[]byte("Synth")})
	strs := cffIndex([][]byte{[]byte("Adobe"), []byte("Identity"), []byte("Synth-FD")})
	gsubrs := cffIndex(testGlobalSubrs)
	css := cffIndex(testCharStrings)
	layout := func(top, fdArray []byte) (charsetOff, fdSelectOff, csOff, fdArrayOff int, privOffs []int) {
		off := 4 + len(names) + len(top) + len(strs) + len(gsubrs)
		charsetOff, off = off, off+len(charset)
		if cid {
			fdSelectOff, off = off, off+len(fdSelect)
		}
		csOff, off = off, off+len(css)
		fdArrayOff, off = off, off+len(fdArray)
		for _, p := range privs {
			privOffs = append(privOffs, off)
			off += len(p.dict) + len(p.subrs)
		}
		return
	}
	top, fdArray := build(layout(build(0, 0, 0, 0, make([]int, len(privs)))))
	out := append([]byte{1, 0, 4, 4}, names...)
	out = append(append(append(append(out, top...), strs...), gsubrs...), charset...)
	if cid {
		out = append(out, fdSelect...)
	}
	out = append(append(out, css...), fdArray...)
	for _, p := range privs {
		out = append(append(out, p.dict...), p.subrs...)
	}
	return out
}

// checkCFFSubset parses a subset and checks it is CID-keyed with the
// original charstrings of the kept glyphs, whose CIDs are their original
// glyph ids.
func checkCFFSubset(t *testing.T, orig *cffTable, sub []byte, keep []int) *cffTable {
	t.Helper()
	c, err := parseCFF(sub)
	require.NoError(t, err, "subset does not parse")
	require.True(t, c.cid, "subset is not CID-keyed")
	ros, _ := c.top.ints(opROS, 3)
	assert.Equal(t, []int{391, 392, 0}, ros, "ROS")
	n, _ := c.top.ints(opCIDCount, 1)
	if assert.Len(t, n, 1, "CIDCount") {
		assert.Equal(t, keep[len(keep)-1]+1, n[0], "CIDCount")
	}
	require.Len(t, c.charStrings, len(keep), "subset glyph count")
	cso, _ := c.top.ints(opCharset, 1)
	require.Zero(t, sub[cso[0]], "charset format")
	for i, g := range keep {
		assert.Equal(t, orig.charStrings[g], c.charStrings[i], "glyph %d: charstring differs", g)
		if i > 0 {
			cidOf := int(u16(sub, cso[0]+1+2*(i-1)))
			assert.Equal(t, g, cidOf, "subset glyph %d CID", i)
		}
		// The glyph must reference the same private data as before, or none
		// if the subset's glyphs call no local subroutine of its font dict.
		fd := orig.fdOf(g)
		po, pn := orig.privates[fd], c.privates[0]
		if c.fdSelect != nil {
			pn = c.privates[c.fdSelect[i]]
		}
		if len(pn.subrs) == 0 && len(po.subrs) > 0 {
			use := cffSubrUse{lused: make([][]bool, len(orig.privates)), allL: make([]bool, len(orig.privates))}
			orig.findSubrs([]int{g}, &use)
			assert.False(t, use.allL[fd] || slices.Contains(use.lused[fd], true), "glyph %d: local subrs dropped but called", g)
			continue
		}
		assert.Len(t, pn.subrs, len(po.subrs), "glyph %d: local subrs", g)
	}
	assert.Len(t, c.gsubrs, len(orig.gsubrs), "global subrs")
	return c
}

func TestCFFSubsetSynthetic(t *testing.T) {
	for _, cid := range []bool{false, true} {
		raw := testCFF(cid)
		orig, err := parseCFF(raw)
		require.NoError(t, err, "cid %v", cid)
		require.Equal(t, cid, orig.cid, "cid %v: parsed %+v", cid, orig)
		require.Len(t, orig.charStrings, 5, "cid %v: parsed %+v", cid, orig)
		require.Len(t, orig.gsubrs, 2, "cid %v: parsed %+v", cid, orig)

		// A uses local subr 0 only.
		c := checkCFFSubset(t, orig, orig.subset(subsetKeep(orig, 1)), []int{0, 1})
		assert.NotEmpty(t, c.privates[0].subrs[0], "cid %v: local subrs not pruned: %q", cid, c.privates[0].subrs)
		assert.Empty(t, c.privates[0].subrs[1], "cid %v: local subrs not pruned: %q", cid, c.privates[0].subrs)
		assert.Empty(t, c.gsubrs[0], "cid %v: global subrs not pruned", cid)
		assert.Empty(t, c.gsubrs[1], "cid %v: global subrs not pruned", cid)
		// B: the hintmask must be skipped correctly to find the global call.
		c = checkCFFSubset(t, orig, orig.subset(subsetKeep(orig, 2)), []int{0, 2})
		assert.NotEmpty(t, c.gsubrs[0], "cid %v: global subrs %q", cid, c.gsubrs)
		assert.Empty(t, c.gsubrs[1], "cid %v: global subrs %q", cid, c.gsubrs)
		// D calls local subr 1 of its own font dict.
		c = checkCFFSubset(t, orig, orig.subset(subsetKeep(orig, 4, 3, 4)), []int{0, 3, 4})
		if cid {
			require.Len(t, c.privates, 2, "font dicts")
			assert.Equal(t, []byte{0, 1, 1}, c.fdSelect, "FDSelect")
			assert.Equal(t, testLocalSubrs[1], c.privates[1].subrs[1], "FD 1 subrs %q", c.privates[1].subrs)
			assert.Empty(t, c.privates[1].subrs[0], "FD 1 subrs %q", c.privates[1].subrs)
			_, ok := c.fdDicts[0].get(opFontName)
			assert.False(t, ok, "FontName (a string id) copied into the subset")
		} else {
			assert.Equal(t, testLocalSubrs[1], c.privates[0].subrs[1], "subrs %q", c.privates[0].subrs)
		}
		// Everything, and glyph ids out of range are ignored.
		checkCFFSubset(t, orig, orig.subset(subsetKeep(orig, 1, 2, 3, 4, 99)), []int{0, 1, 2, 3, 4})
		// The Private DICT values survive.
		bv, ok := c.privates[0].dict.get(6)
		if assert.True(t, ok, "BlueValues") {
			assert.Equal(t, []float64{-10, 0, 500}, bv.args, "BlueValues")
		}
		fb, ok := c.top.get(5)
		if assert.True(t, ok, "FontBBox") {
			assert.Equal(t, []float64{-20, -250, 1000, 900}, fb.args, "FontBBox")
		}
	}
}

// A charstring the scanner does not understand keeps every subroutine.
func TestCFFSubsetUnknownOperator(t *testing.T) {
	orig, err := parseCFF(testCFF(false))
	require.NoError(t, err)
	orig.charStrings[3] = cs(1, 2, byte(12), byte(10), tEndchar) // add
	c := checkCFFSubset(t, orig, orig.subset(subsetKeep(orig, 3)), []int{0, 3})
	for i := range c.gsubrs {
		require.NotEmpty(t, c.gsubrs[i], "subroutines pruned after an unknown operator")
		require.NotEmpty(t, c.privates[0].subrs[i], "subroutines pruned after an unknown operator")
	}
}

func TestCFFFace(t *testing.T) {
	for _, cid := range []bool{false, true} {
		c := NewEmptyCollection()
		require.NoError(t, c.AddData(cffSFNT(testCFF(cid), "Synth"), "", 400, false))
		f := c.Match([]string{"Synth"}, 400, false)
		require.Equal(t, "Synth", f.Family(), "matched %s (outlines %v)", f.Family(), f.Outlines())
		require.Equal(t, OutlineCFF, f.Outlines(), "matched %s (outlines %v)", f.Family(), f.Outlines())
		assert.Equal(t, uint16(3), f.GlyphID('C'), "metrics: gid")
		assert.InDelta(t, 600, f.Advance('A'), 1e-9, "metrics: adv")
		assert.InDelta(t, 800, f.Ascent(), 1e-9, "metrics: asc")
		assert.InDelta(t, 690, f.CapHeight(), 1e-9, "metrics: cap")
		assert.Equal(t, 5, f.NumGlyphs(), "metrics: n")
		prog, err := f.Subset([]uint16{3, 1})
		require.NoError(t, err)
		assert.Equal(t, OutlineCFF, prog.Format)
		orig, _ := parseCFF(testCFF(cid))
		checkCFFSubset(t, orig, prog.Data, []int{0, 1, 3})
	}
}

func TestCFFMalformed(t *testing.T) {
	for _, cid := range []bool{false, true} {
		raw := testCFF(cid)
		// Every truncation fails cleanly (or still parses, if only unused
		// trailing data is lost) and never panics.
		for n := range raw {
			if c, err := parseCFF(raw[:n]); err == nil {
				c.subset(subsetKeep(c, 1, 2, 3, 4))
			}
		}
		// So does every single-byte corruption.
		for i := range raw {
			for _, v := range []byte{0, 1, 12, 28, 29, 30, 0x7F, 0xFF} {
				b := append([]byte(nil), raw...)
				b[i] = v
				if c, err := parseCFF(b); err == nil {
					c.subset(subsetKeep(c, 1, 2, 3, 4))
				}
			}
		}
	}
	_, err := parseCFF([]byte{2, 0, 5, 0, 0})
	assert.ErrorIs(t, err, errCFF2, "CFF2 header")
	// An sfnt whose CFF table is broken is rejected when added.
	bad := testCFF(false)
	bad = bad[:12]
	assert.Error(t, NewEmptyCollection().AddData(cffSFNT(bad, "Bad"), "", 400, false), "AddData accepted a truncated CFF table")
}

func TestCFFDictNumbers(t *testing.T) {
	var b []byte
	vals := []int{0, 107, -107, 108, 1131, -108, -1131, 1132, -32768, 32767, 32768, -32769, 1 << 30}
	for _, v := range vals {
		b = appendCFFInt(b, v)
	}
	b = append(b,
		30, 0x1A, 0x25, 0xC3, 0xFF, // 1.25E-3
		30, 0xE2, 0xA5, 0xFF, // -2.5
		5)
	d, err := parseCFFDict(b)
	require.NoError(t, err)
	want := make([]float64, 0, len(vals)+2)
	for _, v := range vals {
		want = append(want, float64(v))
	}
	want = append(want, 1.25e-3, -2.5)
	require.Len(t, d, 1, "parsed %v, want %v", d, want)
	assert.Equal(t, want, d[0].args, "parsed %v", d)
	for _, bad := range [][]byte{{28, 1}, {29, 1, 2}, {30, 0x1A}, {22}, {139}, {12}} {
		_, err = parseCFFDict(bad)
		assert.Error(t, err, "parseCFFDict(% x) accepted", bad)
	}
}

// systemCFFFonts returns installed font files with CFF outlines, if any.
func systemCFFFonts(_ testing.TB) []string {
	var out []string
	for _, dir := range systemFontDirs() {
		if dir == "" {
			continue
		}
		// The callback never fails: unreadable entries are skipped.
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			switch filepath.Ext(p) {
			case ".otf", ".ttc", ".otc":
			default:
				return nil
			}
			file, err := os.Open(p)
			if err != nil {
				return nil
			}
			defer func() { _ = file.Close() }() // read-only
			offs, err := faceOffsets(file)
			if err != nil || len(offs) == 0 {
				return nil
			}
			if dir, err := readDir(file, offs[0]); err == nil && dir.has(tagCFF) {
				out = append(out, p)
			}
			return nil
		})
	}
	sort.Strings(out)
	return out
}

// TestCFFSystemFonts parses and subsets every installed CFF font.
func TestCFFSystemFonts(t *testing.T) {
	paths := systemCFFFonts(t)
	if len(paths) == 0 {
		t.Skip("no CFF fonts installed")
	}
	if testing.Short() && len(paths) > 8 {
		paths = paths[:8]
	}
	for _, p := range paths {
		faces, err := scanFile(p)
		if !assert.NoError(t, err, "%s", p) {
			continue
		}
		f := faces[0]
		if !assert.Equal(t, OutlineCFF, f.Outlines(), "%s: not loaded as CFF (%v)", p, f.src.err) {
			continue
		}
		used := map[uint16]bool{}
		for _, r := range "Hag中文한글あア" {
			if g := f.GlyphID(r); g != 0 {
				used[g] = true
			}
		}
		used[uint16(f.NumGlyphs()-1)] = true
		prog, err := f.Subset(gidList(used))
		if !assert.NoError(t, err, "%s", p) {
			continue
		}
		sub := prog.Data
		r, done, _ := f.src.open()
		dir, _ := readDir(r, f.src.offset)
		orig, err := parseCFF(dir.read(r, "CFF "))
		done()
		require.NoError(t, err)
		keep := make([]int, 1, 1+len(used))
		for g := range used {
			keep = append(keep, int(g))
		}
		sort.Ints(keep)
		checkCFFSubset(t, orig, sub, keep)
		t.Logf("%s (%s, cid %v, %d glyphs, %d fds): %d glyphs subset to %d bytes",
			filepath.Base(p), f.PostScriptName(), orig.cid, len(orig.charStrings), len(orig.privates), len(keep), len(sub))
	}
}

var updateCFF = flag.Bool("update-cff", false, "regenerate testdata/synth-cff.otf and synth-cid.otf")

// TestCFFFixtures keeps testdata/synth-*.otf, the synthetic CFF fonts other
// packages' tests embed, in step with testCFF.
func TestCFFFixtures(t *testing.T) {
	for name, cid := range map[string]bool{"synth-cff.otf": false, "synth-cid.otf": true} {
		family := "Synth CFF"
		if cid {
			family = "Synth CID"
		}
		want := cffSFNT(testCFF(cid), family)
		path := filepath.Join("testdata", name)
		if *updateCFF {
			require.NoError(t, os.WriteFile(path, want, 0o644))
		}
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, want, got, "%s is stale: run go test -run TestCFFFixtures -update-cff", path)
	}
}

// A CFF font whose directory claims a huge CFF table, or whose INDEXes claim
// more data than the table holds, must not make the parser allocate those
// sizes.
func TestCFFHugeClaimsDoNotAllocate(t *testing.T) {
	// The CFF table record claims 400 MB.
	huge := cffSFNT(testCFF(true), "Huge")
	for i := 0; i < int(u16(huge, 4)); i++ {
		if string(huge[12+16*i:16+16*i]) == "CFF " {
			put32(huge, 12+16*i+12, 400<<20)
		}
	}
	// The CharStrings INDEX claims 65535 entries with 4-byte offsets.
	big := testCFF(false)
	h, err := parseCFFHeader(big)
	require.NoError(t, err)
	cs, _ := h.top.ints(opCharStrings, 1)
	big[cs[0]], big[cs[0]+1], big[cs[0]+2] = 0xFF, 0xFF, 4

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		c := NewEmptyCollection()
		if err := c.AddData(huge, "", 400, false); err == nil {
			_, err = c.Match([]string{"Huge"}, 400, false).Subset([]uint16{1})
			require.Error(t, err, "subset a font whose CFF table lies outside the file")
		}
		_, err = parseCFF(big)
		require.Error(t, err, "accepted an INDEX larger than the table")
		c = NewEmptyCollection()
		if err := c.AddData(cffSFNT(big, "Big"), "", 400, false); err == nil {
			_, err = c.Match([]string{"Big"}, 400, false).Subset([]uint16{1})
			require.Error(t, err, "subset a font with a broken CharStrings INDEX")
		}
	}
	runtime.ReadMemStats(&after)
	mb := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, mb, uint64(16), "malformed CFF fonts allocated %d MB", mb)
}

// subsetKeep normalizes glyph ids for cffTable.subset.
func subsetKeep(c *cffTable, ids ...uint16) []int {
	return normalizeGlyphs(ids, len(c.charStrings))
}

// hostileCID builds a CID-keyed CFF table with nFD font dicts that all point
// at one Private DICT, whose Subrs INDEX has nSubrs items of subrLen bytes.
func hostileCID(nGlyphs, nFD, nSubrs, subrLen int) []byte {
	names := cffIndex([][]byte{[]byte("H")})
	strs := cffIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrs := cffIndex(nil)
	glyphs := make([][]byte, nGlyphs)
	for i := range glyphs {
		glyphs[i] = []byte{139, 139, 12, 10, 14}
	}
	css := cffIndex(glyphs)
	fdSelect := make([]byte, 1, 1+nGlyphs)
	for i := range nGlyphs {
		fdSelect = append(fdSelect, byte(i%nFD))
	}
	subr := make([]byte, subrLen)
	for i := range subr {
		subr[i] = 139
	}
	subr[subrLen-1] = 11
	subrs := make([][]byte, nSubrs)
	for i := range subrs {
		subrs[i] = subr
	}
	subrIdx := cffIndex(subrs)
	priv := append(appendCFFInt5(nil, 6), opSubrs)

	build := func(csOff, fdSelOff, fdArrOff, privOff int) (top, fdArray []byte) {
		top = append(appendCFFInt(appendCFFInt(appendCFFInt(nil, 391), 392), 0), 12, 30)
		top = append(appendCFFInt5(top, csOff), opCharStrings)
		top = append(appendCFFInt5(top, fdArrOff), 12, 36)
		top = append(appendCFFInt5(top, fdSelOff), 12, 37)
		dicts := make([][]byte, nFD)
		for i := range dicts {
			dicts[i] = append(appendCFFInt5(appendCFFInt5(nil, len(priv)), privOff), opPrivate)
		}
		return cffIndex([][]byte{top}), cffIndex(dicts)
	}
	top, fdArray := build(0, 0, 0, 0)
	off := 4 + len(names) + len(top) + len(strs) + len(gsubrs)
	csOff := off
	off += len(css)
	fdSelOff := off
	off += len(fdSelect)
	fdArrOff := off
	off += len(fdArray)
	top, fdArray = build(csOff, fdSelOff, fdArrOff, off)
	out := append([]byte{1, 0, 4, 4}, names...)
	for _, p := range [][]byte{top, strs, gsubrs, css, fdSelect, fdArray, priv, subrIdx} {
		out = append(out, p...)
	}
	return out
}

// Font dicts that share one Private DICT must not make the parser read its
// Subrs INDEX once each.
func TestCFFSharedPrivateIsRefused(t *testing.T) {
	b := hostileCID(1, 256, 65535, 1)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := parseCFF(b)
	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, errCFF)
	mb := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, mb, uint64(16), "parsing a %d KB CFF table allocated %d MB", len(b)>>10, mb)
}

// A subset whose kept glyphs call none of a font dict's local subroutines
// must not write a Subrs INDEX without data: FreeType, and so poppler,
// refuses a CFF that ends with one.
func TestCFFSubsetWritesNoEmptySubrs(t *testing.T) {
	for _, cid := range []bool{false, true} {
		orig, err := parseCFF(testCFF(cid))
		require.NoError(t, err)
		for g := 1; g < len(orig.charStrings); g++ {
			sub, err := parseCFF(orig.subset(subsetKeep(orig, uint16(g))))
			require.NoError(t, err)
			for i, p := range sub.privates {
				_, hasSubrs := p.dict.get(opSubrs)
				assert.Equal(t, hasSubrs, len(p.subrs) > 0, "cid=%v glyph %d font dict %d: Subrs operator without subroutines", cid, g, i)
				if hasSubrs {
					assert.True(t, hasData(p.subrs), "cid=%v glyph %d font dict %d: Subrs INDEX without data", cid, g, i)
				}
			}
		}
	}
}

// sharedPrivateCFF builds a CID-keyed CFF table with one glyph and nFD font
// dicts that all point at one n-byte Private DICT of one-byte operators.
func sharedPrivateCFF(nFD, n int) []byte {
	names := cffIndex([][]byte{[]byte("X")})
	strs, gsubrs := cffIndex(nil), cffIndex(nil)
	css := cffIndex([][]byte{{14}})
	fdSelect := []byte{0, 0}
	build := func(csOff, fdaOff, fdsOff, privOff int) (top, fda []byte) {
		t := append(appendCFFInt(appendCFFInt(appendCFFInt(nil, 391), 392), 0), 12, 30)
		t = append(appendCFFInt5(t, csOff), opCharStrings)
		t = append(appendCFFInt5(t, fdaOff), 12, 36)
		t = append(appendCFFInt5(t, fdsOff), 12, 37)
		dicts := make([][]byte, nFD)
		for i := range dicts {
			dicts[i] = append(appendCFFInt5(appendCFFInt5(nil, n), privOff), opPrivate)
		}
		return cffIndex([][]byte{t}), cffIndex(dicts)
	}
	top, fda := build(0, 0, 0, 0)
	csOff := 4 + len(names) + len(top) + len(strs) + len(gsubrs)
	fdsOff := csOff + len(css)
	fdaOff := fdsOff + len(fdSelect)
	privOff := fdaOff + len(fda)
	top, fda = build(csOff, fdaOff, fdsOff, privOff)
	out := []byte{1, 0, 4, 4}
	for _, p := range [][]byte{names, top, strs, gsubrs, css, fdSelect, fda} {
		out = append(out, p...)
	}
	return append(out, bytes.Repeat([]byte{14}, n)...)
}

// Font dicts that share one large Private DICT must not make the parser
// decode it once each: a 35 KB font used to allocate 2 GB here.
func TestCFFSharedPrivateDictIsCharged(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := parseCFF(sharedPrivateCFF(256, 32<<10))
	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, errCFF)
	mb := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, mb, uint64(16), "allocated %d MB", mb)

	// A few font dicts sharing a small Private DICT are fine, and parse it once.
	c, err := parseCFF(sharedPrivateCFF(4, 16))
	require.NoError(t, err)
	require.Len(t, c.privates, 4)
	assert.Same(t, &c.privates[0].dict[0], &c.privates[3].dict[0], "a shared Private DICT is parsed once")
}

// Every glyph calls a binary tree of subroutines that runs close to the
// per-glyph budget; the total budget bounds the whole subset.
func TestCFFScanBudgetIsPerSubset(t *testing.T) {
	const depth = 9
	bias := subrBias(depth + 1)
	subrs := make([][]byte, depth+1)
	for k := range depth {
		n := byte(k + 1 - bias + 139)
		subrs[k] = []byte{n, 10, n, 10, 11}
	}
	leaf := make([]byte, 0, 511)
	for range 170 {
		leaf = append(leaf, 139, 139, 5)
	}
	subrs[depth] = append(leaf, 11)
	glyph := []byte{byte(0 - bias + 139), 10, 14}
	const n = 300
	css := make([][]byte, n)
	for i := range css {
		css[i] = glyph
	}
	c := &cffTable{charStrings: css, privates: []cffPrivate{{subrs: subrs}}}
	keep := make([]int, n)
	for i := range keep {
		keep[i] = i
	}
	use := cffSubrUse{lused: make([][]bool, 1), allL: make([]bool, 1)}
	steps := c.findSubrs(keep, &use)
	assert.LessOrEqual(t, steps, csTotalBudget+csGlyphBudget)
	assert.True(t, use.allG, "an exhausted budget keeps every subroutine")
	assert.True(t, use.allL[0], "an exhausted budget keeps every subroutine")
}

// cffSFNT wraps a CFF table in the tables of testFont.
func cffSFNT(cff []byte, family string) []byte {
	tables := []sfntTable{{tagCFF, cff}}
	base := testFont(4, family, false, false)
	r := bytes.NewReader(base)
	dir, _ := readDir(r, 0)
	for tag := range dir {
		if tag != tagGlyf && tag != tagLoca {
			tables = append(tables, sfntTable{tag, dir.read(r, tag)})
		}
	}
	return assembleSFNT(0x4F54544F, tables) // 'OTTO'
}
