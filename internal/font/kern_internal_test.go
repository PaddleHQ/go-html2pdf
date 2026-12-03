package font

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Glyph ids of testFont.
const (
	gA = 1
	gB = 2
	gC = 3
	gD = 4
)

// fontWith returns testFont (TrueType) or the CFF test font with extra
// tables.
func fontWith(t testing.TB, cff bool, extra map[string][]byte) []byte {
	t.Helper()
	base := testFont(4, "Kerny", false, false)
	if cff {
		base = cffSFNT(testCFF(false), "Synth Kern")
	}
	r := bytes.NewReader(base)
	dir, err := readDir(r, 0)
	require.NoError(t, err)
	tables := map[string][]byte{}
	for tag := range dir {
		tables[tag] = dir.read(r, tag)
	}
	maps.Copy(tables, extra)
	tabs := make([]sfntTable, 0, len(tables))
	for tag, data := range tables {
		tabs = append(tabs, sfntTable{tag, data})
	}
	if cff {
		return assembleSFNT(0x4F54544F, tabs) // 'OTTO'
	}
	return assembleSFNT(0x00010000, tabs)
}

// withTables is fontWith, loaded.
func withTables(t testing.TB, cff bool, extra map[string][]byte) *Face {
	t.Helper()
	c := NewEmptyCollection()
	require.NoError(t, c.AddData(fontWith(t, cff, extra), "", false, false))
	return c.added.faces[0]
}

// kernFixture is testdata/synth-kern.otf, the CFF test font with GPOS
// kerning that other packages' tests use: A-B -50, B-A -30, A-C +20,
// C-D -80 and D-C -60 (by class), and, with glyph 0 (which a space maps
// to, the font having none), 0-A -25 and B-0 -15.
func kernFixture(t testing.TB) []byte {
	cd1 := be(1, gC, 2, 1, 2) // C: 1, D: 2
	cd2 := be(1, gC, 2, 2, 1) // C: 2, D: 1
	return fontWith(t, true, map[string][]byte{"GPOS": gpos("kern", lookup(2, 0,
		pairPos1(4, kpair{0, gA, -25}, kpair{gA, gB, -50}, kpair{gA, gC, 20}, kpair{gB, 0, -15}, kpair{gB, gA, -30}),
		pairPos2(coverage2(gC, gD), cd1, cd2, [][]int{{0, 0, 0}, {0, -80, 0}, {0, 0, -60}}),
	))})
}

func TestKernFixture(t *testing.T) {
	want := kernFixture(t)
	path := filepath.Join("testdata", "synth-kern.otf")
	if *updateCFF {
		require.NoError(t, os.WriteFile(path, want, 0o644))
	}
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, got, "%s is stale: run go test -run TestKernFixture -update-cff", path)
	c := NewEmptyCollection()
	require.NoError(t, c.AddData(got, "", false, false))
	checkKern(t, c.added.faces[0], map[[2]uint16]float64{
		{0, gA}: -25, {gA, gB}: -50, {gA, gC}: 20, {gB, 0}: -15,
		{gB, gA}: -30, {gC, gD}: -80, {gD, gC}: -60, {gC, gC}: 0, {gD, gD}: 0, {gA, gA}: 0,
	})
}

// joinAt lays out a header followed by blobs, returning the header with
// each blob's offset (from the start of the header) written at the given
// positions, and the concatenation. A nil blob gets offset 0.
func joinAt(head []byte, offs []int, wide bool, blobs ...[]byte) []byte {
	out := append([]byte(nil), head...)
	for i, b := range blobs {
		if b == nil {
			continue
		}
		if wide {
			put32(out, offs[i], uint32(len(out)))
		} else {
			put16(out, offs[i], uint16(len(out)))
		}
		out = append(out, b...)
	}
	return out
}

// list builds a table of count + 16-bit offsets to the items, with an
// optional prefix before the count (e.g. a lookup's type and flag) and a
// suffix after the offsets.
func list(prefix []byte, items ...[]byte) []byte {
	head := append(append([]byte(nil), prefix...), be(len(items))...)
	offs := make([]int, len(items))
	for i := range items {
		offs[i] = len(head)
		head = append(head, 0, 0)
	}
	return joinAt(head, offs, false, items...)
}

func coverage1(gids ...int) []byte {
	b := be(1, len(gids))
	for _, g := range gids {
		b = append(b, be(g)...)
	}
	return b
}

// coverage2 covers the range [first, last].
func coverage2(first, last int) []byte { return be(2, 1, first, last, 0) }

type kpair struct{ left, right, v int }

// pairPos1 builds a PairPos format 1 subtable with valueFormat1 vf1 (the
// XAdvance gets v, any other field 7) and an empty valueFormat2.
func pairPos1(vf1 int, pairs ...kpair) []byte {
	var firsts []int
	sets := map[int][]byte{}
	for _, p := range pairs {
		if sets[p.left] == nil {
			firsts = append(firsts, p.left)
			sets[p.left] = be(0)
		}
		s := sets[p.left]
		put16(s, 0, u16(s, 0)+1)
		s = append(s, be(p.right)...)
		for bit := 1; bit <= 0x80; bit <<= 1 {
			if vf1&bit != 0 {
				if bit == 4 {
					s = append(s, be(p.v)...)
				} else {
					s = append(s, be(7)...)
				}
			}
		}
		sets[p.left] = s
	}
	head := be(1, 0, vf1, 0, len(firsts))
	offs := make([]int, 1, 1+len(firsts))
	offs[0] = 2
	blobs := make([][]byte, 1, 1+len(firsts))
	blobs[0] = coverage1(firsts...)
	for i, f := range firsts {
		head = append(head, 0, 0)
		offs = append(offs, 10+2*i)
		blobs = append(blobs, sets[f])
	}
	return joinAt(head, offs, false, blobs...)
}

// pairPos2 builds a PairPos format 2 subtable (XAdvance only).
func pairPos2(cov, cd1, cd2 []byte, values [][]int) []byte {
	head := be(2, 0, 4, 0, 0, 0, len(values), len(values[0]))
	for _, row := range values {
		for _, v := range row {
			head = append(head, be(v)...)
		}
	}
	return joinAt(head, []int{2, 8, 10}, false, cov, cd1, cd2)
}

func lookup(typ, flag int, subs ...[]byte) []byte { return list(be(typ, flag), subs...) }

// extension wraps a subtable of the given type in an Extension subtable.
func extension(typ int, st []byte) []byte {
	return joinAt(be(1, typ, uint32(0)), []int{4}, true, st)
}

// gpos builds a GPOS table whose 'latn' default language system has one
// feature with the given tag using all the lookups.
func gpos(feature string, lookups ...[]byte) []byte {
	langSys := be(0, 0xFFFF, 1, 0)
	script := joinAt(be(0, 0), []int{0}, false, langSys)
	scripts := joinAt(be(1, "latn", 0), []int{6}, false, script)
	feat := be(0, len(lookups))
	for i := range lookups {
		feat = append(feat, be(i)...)
	}
	features := joinAt(be(1, feature, 0), []int{6}, false, feat)
	return joinAt(be(1, 0, 0, 0, 0), []int{4, 6, 8}, false, scripts, features, list(nil, lookups...))
}

// gdefMarks builds a GDEF table classing the given glyphs as marks.
func gdefMarks(marks ...int) []byte {
	cd := be(1, 0, gD+1)
	for g := 0; g <= gD; g++ {
		class := 1
		for _, m := range marks {
			if g == m {
				class = 3
			}
		}
		cd = append(cd, be(class)...)
	}
	return joinAt(be(1, 0, 0, 0, 0, 0), []int{4}, false, cd)
}

// kernTable0 builds a Microsoft kern table with one format 0 subtable per
// pair list (coverage flags in cov's low byte; format 0).
func kernTable0(covs []int, lists ...[]kpair) []byte {
	b := be(0, len(lists))
	for i, pairs := range lists {
		st := be(0, 14+6*len(pairs), covs[i], len(pairs), 0, 0, 0)
		for _, p := range pairs {
			st = append(st, be(p.left, p.right, p.v)...)
		}
		b = append(b, st...)
	}
	return b
}

func checkKern(t *testing.T, f *Face, want map[[2]uint16]float64) {
	t.Helper()
	for p, w := range want {
		assert.InDelta(t, w, f.Kern(p[0], p[1]), 1e-9, "Kern(%d, %d)", p[0], p[1])
		// again, from the cache
		assert.InDelta(t, w, f.Kern(p[0], p[1]), 1e-9, "cached Kern(%d, %d)", p[0], p[1])
	}
}

func TestKernGPOSFormat1(t *testing.T) {
	for _, cff := range []bool{false, true} {
		f := withTables(t, cff, map[string][]byte{"GPOS": gpos("kern", lookup(2, 0,
			pairPos1(4, kpair{gA, gB, -50}, kpair{gA, gD, -30}, kpair{gC, gA, 25}),
			// XPlacement + XAdvance + YAdvance: XAdvance is the second field
			pairPos1(0x0D, kpair{gB, gB, -11}),
		))})
		checkKern(t, f, map[[2]uint16]float64{
			{gA, gB}: -50, {gA, gD}: -30, {gC, gA}: 25, {gB, gB}: -11,
			{gA, gC}: 0, {gB, gA}: 0, {gD, gD}: 0, {0, gA}: 0, {gA, 0xFFFF}: 0,
		})
	}
}

func TestKernGPOSFormat2(t *testing.T) {
	cd1 := be(2, 1, gA, gB, 1) // A, B: class 1
	cd2 := be(1, gC, 2, 1, 2)  // C: 1, D: 2
	cov := coverage2(gA, gC)   // C is covered but in class 0
	vals := [][]int{{0, 5, 6}, {0, -40, -20}}
	f := withTables(t, false, map[string][]byte{"GPOS": gpos("kern", lookup(2, 0, pairPos2(cov, cd1, cd2, vals)))})
	checkKern(t, f, map[[2]uint16]float64{
		{gA, gC}: -40, {gA, gD}: -20, {gB, gC}: -40, {gB, gD}: -20,
		{gC, gC}: 5, {gC, gD}: 6, {gA, gA}: 0, {gD, gC}: 0,
	})
}

func TestKernGPOSPrecedence(t *testing.T) {
	cd1 := be(2, 1, gA, gB, 1)
	cd2 := be(1, gC, 2, 1, 2)
	classes := pairPos2(coverage2(gA, gB), cd1, cd2, [][]int{{0, 0, 0}, {0, -40, -20}})
	f := withTables(t, false, map[string][]byte{"GPOS": gpos("kern",
		// Within a lookup the first subtable that applies wins: the
		// specific pair overrides the class kerning, other pairs fall
		// through to it.
		lookup(2, 0, pairPos1(4, kpair{gA, gC, -10}), classes),
		// A second lookup adds to the first.
		lookup(2, 0, pairPos1(4, kpair{gA, gD, -1})),
	)})
	checkKern(t, f, map[[2]uint16]float64{{gA, gC}: -10, {gA, gD}: -21, {gB, gC}: -40, {gB, gD}: -20})
}

func TestKernGPOSExtension(t *testing.T) {
	f := withTables(t, true, map[string][]byte{"GPOS": gpos("kern",
		lookup(9, 0, extension(2, pairPos1(4, kpair{gA, gB, -70})), extension(1, be(1, 0, 0))),
	)})
	checkKern(t, f, map[[2]uint16]float64{{gA, gB}: -70, {gB, gA}: 0})
}

func TestKernGPOSLookupFlags(t *testing.T) {
	pairs := pairPos1(4, kpair{gA, gB, -30}, kpair{gA, gD, -50}, kpair{gD, gA, -40})
	f := withTables(t, false, map[string][]byte{
		"GPOS": gpos("kern", lookup(2, lookupIgnoreMarks, pairs)),
		"GDEF": gdefMarks(gD),
	})
	checkKern(t, f, map[[2]uint16]float64{{gA, gD}: 0, {gD, gA}: 0, {gA, gB}: -30})
	// Without GDEF nothing is a mark.
	f = withTables(t, false, map[string][]byte{"GPOS": gpos("kern", lookup(2, lookupIgnoreMarks, pairs))})
	checkKern(t, f, map[[2]uint16]float64{{gA, gD}: -50, {gD, gA}: -40})
}

func TestKernTable(t *testing.T) {
	kern := kernTable0([]int{1, 1, 1 | 8, 0, 1 | 4},
		[]kpair{{gA, gB, -50}, {gA, gC, -20}, {gB, gA, -10}},
		[]kpair{{gA, gB, -5}},  // adds
		[]kpair{{gC, gD, -99}}, // override
		[]kpair{{gA, gD, -77}}, // vertical: ignored
		[]kpair{{gA, gD, -66}}, // cross-stream: ignored
	)
	for _, cff := range []bool{false, true} {
		f := withTables(t, cff, map[string][]byte{"kern": kern})
		checkKern(t, f, map[[2]uint16]float64{{gA, gB}: -55, {gA, gC}: -20, {gB, gA}: -10, {gC, gD}: -99, {gA, gD}: 0, {gB, gB}: 0})
	}

	// Apple's version 1 header: horizontal format 0.
	apple := be(uint32(0x00010000), uint32(1), uint32(16+6*2), 0, 0, 2, 0, 0, 0, gA, gB, -12, gB, gC, -13)
	f := withTables(t, false, map[string][]byte{"kern": apple})
	checkKern(t, f, map[[2]uint16]float64{{gA, gB}: -12, {gB, gC}: -13, {gA, gC}: 0})

	// GPOS without a kern feature leaves the kern table in charge; with
	// one, the kern table is ignored.
	f = withTables(t, false, map[string][]byte{"kern": kern, "GPOS": gpos("mark", lookup(2, 0, pairPos1(4, kpair{gA, gB, -1})))})
	checkKern(t, f, map[[2]uint16]float64{{gA, gB}: -55})
	f = withTables(t, false, map[string][]byte{"kern": kern, "GPOS": gpos("kern", lookup(2, 0, pairPos1(4, kpair{gA, gB, -1})))})
	checkKern(t, f, map[[2]uint16]float64{{gA, gB}: -1, {gA, gC}: 0})
}

func TestKernNone(t *testing.T) {
	f := withTables(t, false, nil)
	assert.InDelta(t, 0, f.Kern(gA, gB), 1e-9, "Kern without tables")
	assert.InDelta(t, 0, Standard("Helvetica").Kern(1, 2), 1e-9, "standard font Kern")
}

func TestKernScaled(t *testing.T) {
	// testFont has 1000 units per em; at 2048 the values scale.
	f := withTables(t, false, map[string][]byte{"kern": kernTable0([]int{1}, []kpair{{gA, gB, -2048}})})
	f.src.tt.scale = 1000.0 / 2048
	assert.InDelta(t, -1000, f.Kern(gA, gB), 1e-9)
}

func TestKernConcurrent(t *testing.T) {
	f := withTables(t, false, map[string][]byte{"GPOS": gpos("kern", lookup(2, 0,
		pairPos1(4, kpair{gA, gB, -50}, kpair{gB, gA, -25})))})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for j := range 2000 {
				l, r := uint16(j%6), uint16(j/6%6)
				want := 0.0
				switch {
				case l == gA && r == gB:
					want = -50
				case l == gB && r == gA:
					want = -25
				}
				if !assert.InDelta(t, want, f.Kern(l, r), 1e-9, "Kern(%d, %d)", l, r) {
					return
				}
			}
		})
	}
	wg.Wait()
}

// The kerning cache is direct-mapped: colliding pairs must not read each
// other's values.
func TestKernCacheCollisions(t *testing.T) {
	src := kernFunc(func(l, r uint16) int { return int(l)*7 - int(r) })
	k := &kerning{src: src}
	for range 2 {
		for l := 0; l < 300; l += 3 {
			for r := 0; r < 300; r += 7 {
				require.Equal(t, l*7-r, k.get(uint16(l), uint16(r)), "get(%d, %d)", l, r)
			}
		}
	}
	assert.Equal(t, -32768, (&kerning{src: kernFunc(func(_, _ uint16) int { return -1 << 20 })}).get(1, 2), "clamped value")
}

type kernFunc func(l, r uint16) int

func (f kernFunc) pair(l, r uint16) int { return f(l, r) }

// systemKernFont returns a system font with kerning, or skips.
func systemKernFont(t testing.TB) *Face {
	t.Helper()
	var paths []string
	switch runtime.GOOS {
	case "darwin":
		paths = []string{"/System/Library/Fonts/Supplemental/Arial.ttf", "/Library/Fonts/Arial.ttf", "/System/Library/Fonts/Supplemental/Times New Roman.ttf"}
	case "windows":
		paths = []string{`C:\Windows\Fonts\arial.ttf`, `C:\Windows\Fonts\times.ttf`}
	default:
		paths = []string{
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf", "/usr/share/fonts/TTF/DejaVuSans.ttf",
			"/usr/share/fonts/dejavu-sans-fonts/DejaVuSans.ttf", "/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf",
			"/usr/share/fonts/liberation-sans/LiberationSans-Regular.ttf",
		}
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		c := NewEmptyCollection()
		if err := c.AddFile(p); err != nil || len(c.added.faces) == 0 {
			continue
		}
		f := c.added.faces[0]
		if f.Kern(f.GlyphID('A'), f.GlyphID('V')) < 0 {
			return f
		}
	}
	t.Skip("no system font with A-V kerning found")
	return nil
}

func TestKernSystemFont(t *testing.T) {
	f := systemKernFont(t)
	a, v := f.GlyphID('A'), f.GlyphID('V')
	k := f.Kern(a, v)
	t.Logf("%s: A=%v V=%v kern(A,V)=%v kern(V,A)=%v kern(T,o)=%v", f.PostScriptName(), f.Advance('A'), f.Advance('V'), k,
		f.Kern(v, a), f.Kern(f.GlyphID('T'), f.GlyphID('o')))
	assert.LessOrEqual(t, k, -20.0, "implausible A-V kerning")
	assert.GreaterOrEqual(t, k, -300.0, "implausible A-V kerning")
	assert.InDelta(t, 0, f.Kern(f.GlyphID('o'), f.GlyphID('o')), 1e-9, "o-o kerning")
}

func BenchmarkKern(b *testing.B) {
	f := systemKernFont(b)
	text := []rune("AVAVAVAV To To To P. P. Wa Wa. The quick brown fox jumps over the lazy dog.")
	gids := make([]uint16, len(text))
	for i, r := range text {
		gids[i] = f.GlyphID(r)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 1; j < len(gids); j++ {
			f.Kern(gids[j-1], gids[j])
		}
	}
}

// Kerning tables whose directory entries claim hundreds of megabytes must
// not make Kern allocate them.
func TestKernHugeClaimsDoNotAllocate(t *testing.T) {
	data := fontWith(t, false, map[string][]byte{
		"GPOS": gpos("kern", lookup(2, 0, pairPos1(4, kpair{gA, gB, -50}))),
		"kern": kernTable0([]int{1}, []kpair{{gA, gB, -50}}),
	})
	for i, n := 0, int(u16(data, 4)); i < n; i++ {
		if rec := data[12+16*i:]; string(rec[:4]) == "GPOS" || string(rec[:4]) == "kern" {
			put32(rec, 12, 400<<20)
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		c := NewEmptyCollection()
		require.NoError(t, c.AddData(data, "", false, false))
		assert.InDelta(t, 0, c.added.faces[0].Kern(gA, gB), 1e-9, "Kern from truncated tables")
	}
	runtime.ReadMemStats(&after)
	mb := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, mb, uint64(16), "allocated %d MB", mb)
}

// FuzzKern feeds arbitrary GPOS, GDEF and kern tables to the kerning
// parsers and looks pairs up: nothing may panic, loop or over-allocate.
func FuzzKern(f *testing.F) {
	cd1 := be(2, 1, gA, gB, 1)
	cd2 := be(1, gC, 2, 1, 2)
	f.Add(gpos("kern", lookup(2, 0, pairPos1(4, kpair{gA, gB, -50}, kpair{gC, gA, 25}), pairPos1(0x0D, kpair{gB, gB, -11}))), []byte(nil),
		kernTable0([]int{1, 1 | 8}, []kpair{{gA, gB, -50}}, []kpair{{gC, gD, -9}}))
	f.Add(gpos("kern", lookup(2, lookupIgnoreMarks, pairPos2(coverage2(gA, gC), cd1, cd2, [][]int{{0, 5, 6}, {0, -40, -20}}))), gdefMarks(gD),
		be(uint32(0x00010000), uint32(1), uint32(16+6*2), 0, 0, 2, 0, 0, 0, gA, gB, -12, gB, gC, -13))
	f.Add(gpos("kern", lookup(9, 0x0300, extension(2, pairPos1(4, kpair{gA, gB, -70})))), gdefMarks(gA, gB), []byte(nil))
	f.Fuzz(func(_ *testing.T, gposData, gdefData, kernData []byte) {
		var srcs []kernSource
		if g := parseGPOSKern(gposData, gdefData); g != nil {
			srcs = append(srcs, g)
		}
		if k := parseKernTable(kernData); k != nil {
			srcs = append(srcs, k)
		}
		for _, s := range srcs {
			k := &kerning{src: s}
			for l := range uint16(6) {
				for r := range uint16(6) {
					k.get(l, r)
				}
				k.get(l, 0xFFFF)
				k.get(0xFFFF, l)
			}
		}
	})
}
