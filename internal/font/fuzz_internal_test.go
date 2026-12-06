package font

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// systemFontSeed returns a small real font from the machine, if one is found.
func systemFontSeed() []byte {
	var dirs []string
	switch runtime.GOOS {
	case "darwin":
		dirs = []string{"/System/Library/Fonts/Supplemental", "/Library/Fonts", "/System/Library/Fonts"}
	case "windows":
		dirs = []string{`C:\Windows\Fonts`}
	default:
		dirs = []string{"/usr/share/fonts", "/usr/local/share/fonts"}
	}
	var found []byte
	for _, d := range dirs {
		// The callback never fails: unreadable entries are skipped.
		_ = filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			if err == nil && found == nil && !e.IsDir() && isSmallTTF(p, e) {
				found, _ = os.ReadFile(p)
			}
			return nil
		})
		if found != nil {
			break
		}
	}
	return found
}

// isSmallTTF reports whether a directory entry is a .ttf file under 150 KB.
func isSmallTTF(p string, e os.DirEntry) bool {
	if ext := filepath.Ext(p); ext != ".ttf" && ext != ".TTF" {
		return false
	}
	info, err := e.Info()
	return err == nil && info.Size() < 150<<10
}

// FuzzAddData feeds arbitrary bytes through Collection.AddData and then
// exercises everything the renderer does with a face: matching, fallback,
// metrics, glyph lookup, advances, kerning and subsetting.
func FuzzAddData(f *testing.F) {
	var seeds [][]byte
	for _, format := range []int{4, 6, 12} {
		seeds = append(seeds, testFont(format, "Testy", format == 6, format == 12))
	}
	// FUZZ_NO_SYSFONT=1 drops the (large) real-font seed, which makes the
	// fuzzing engine much slower while it mutates and minimizes inputs.
	if sys := systemFontSeed(); sys != nil && os.Getenv("FUZZ_NO_SYSFONT") == "" {
		seeds = append(seeds, sys)
	}
	for _, s := range seeds {
		f.Add(s)
		for _, n := range []int{0, 4, 12, 40, 100, len(s) / 3, len(s) / 2, len(s) - 1} {
			if n >= 0 && n < len(s) {
				f.Add(append([]byte(nil), s[:n]...))
			}
		}
		// Mutated variants: corrupt a few header and table-directory bytes.
		for _, off := range []int{4, 5, 12, 16, 20, 24, 28, 32, 36, 44, 50} {
			if off >= len(s) {
				continue
			}
			m := append([]byte(nil), s...)
			m[off] ^= 0xFF
			f.Add(m)
			m2 := append([]byte(nil), s...)
			m2[off] = 0x7F
			f.Add(m2)
		}
	}
	f.Add([]byte("ttcf\x00\x01\x00\x00\x00\x00\x00\x01\x00\x00\x00\x10"))
	f.Add([]byte("OTTO\x00\x00\x00\x00"))
	f.Add([]byte("wOFF\x00\x01\x00\x00"))
	f.Add([]byte{0, 1, 0, 0, 0xFF, 0xFF, 0, 0, 0, 0, 0, 0})

	f.Fuzz(func(_ *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		c := NewEmptyCollection()
		if err := c.AddData(data, "", 400, false); err != nil {
			return
		}
		c.Match([]string{"nosuchfamily"}, 700, true)
		for _, r := range []rune{'A', ' ', 0xE9, 0x627, 0x4E2D, 0x1F600, 0xFFFF, -1} {
			c.Fallback(r, 400, false)
		}
		for _, face := range c.added.faces {
			_ = face.PostScriptName()
			_, _, _, _, _ = face.Family(), face.Bold(), face.Italic(), face.IsStandard(), face.NumGlyphs()
			_, _, _, _, _ = face.Ascent(), face.Descent(), face.LineGap(), face.XHeight(), face.CapHeight()
			_, _, _, _ = face.UnderlinePosition(), face.UnderlineThickness(), face.ItalicAngle(), face.StemV()
			_ = face.BBox()
			used := map[uint16]bool{0: true}
			for _, r := range []rune{'A', 'B', 'a', ' ', 0xE9, 0x627, 0x4E2D, 0x1F600, 0xFFFF, -1} {
				face.Has(r)
				face.Advance(r)
				if g := face.GlyphID(r); g != 0 {
					used[g] = true
					face.GlyphAdvance(g)
				}
			}
			face.GlyphAdvance(0xFFFF)
			for l := range used {
				for r := range used {
					face.Kern(l, r)
				}
			}
			face.Kern(0xFFFF, 0xFFFF)
			// Only panics matter: a malformed font may fail to subset.
			_, _ = face.Subset(gidList(used))
			_, _ = face.Subset([]uint16{0xFFFF, 1, 2, 3, 4})
		}
	})
}

// FuzzCFF checks that a CFF table that parses also subsets into one that
// parses.
func FuzzCFF(f *testing.F) {
	f.Add(testCFF(false))
	f.Add(testCFF(true))
	if c, err := parseCFF(testCFF(true)); err == nil {
		f.Add(c.subset(subsetKeep(c, 1, 3)))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := parseCFF(b)
		if err != nil {
			return
		}
		all := make([]int, len(c.charStrings))
		for i := range all {
			all[i] = i
		}
		sub := c.subset(all)
		_, err = parseCFF(sub)
		require.NoError(t, err, "subset of a valid font does not parse")
	})
}

// FuzzWOFF checks that decoding arbitrary WOFF data neither panics nor
// exceeds the size limit.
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

// FuzzWOFF2 is FuzzWOFF for WOFF2.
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

// fuzzDecode unwraps data and loads whatever sfnt comes out.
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
