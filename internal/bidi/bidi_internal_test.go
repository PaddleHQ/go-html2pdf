package bidi

import (
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	lre = "\u202a"
	rle = "\u202b"
	pdf = "\u202c"
	lro = "\u202d"
	rlo = "\u202e"
	lri = "\u2066"
	rli = "\u2067"
	fsi = "\u2068"
	pdi = "\u2069"
)

func levelString(levels []uint8) string {
	var b strings.Builder
	for _, l := range levels {
		if l > 9 {
			b.WriteByte('+')
			continue
		}
		b.WriteByte('0' + l)
	}
	return b.String()
}

func TestLevels(t *testing.T) {
	tests := []struct {
		name string
		text string
		base Direction
		want string // one digit per rune
		para uint8
	}{
		{"empty", "", Auto, "", 0},
		{"empty rtl", "", RTL, "", 1},
		{"neutrals only", " .", Auto, "00", 0},
		{"neutrals only rtl", " .", RTL, "11", 1},
		{"pure ltr", "abc def", LTR, "0000000", 0},
		{"ltr text in rtl paragraph", "abc", RTL, "222", 1},
		{"pure hebrew auto", "אבג", Auto, "111", 1},
		{"pure hebrew ltr base", "אבג", LTR, "111", 0},
		{"hebrew with points", "אֵב", Auto, "111", 1},
		{"hebrew with numbers", "אבג 123 דהו", Auto, "11112221111", 1},
		{"hebrew with numbers ltr base", "אבג 123 דהו", LTR, "11112221111", 0},
		{"english inside hebrew", "אבג abc דהו", Auto, "11112221111", 1},
		{"hebrew inside english", "abc אבג def", Auto, "00001110000", 0},
		{"arabic with arabic-indic digits", "عدد ١٢٣", Auto, "1111222", 1},
		{"arabic with european digits", "عدد 123", Auto, "1111222", 1},
		{"arabic with european digits in ltr", "abc عدد 123", LTR, "00001111222", 0},
		{"arabic-indic digits in ltr", "abc ١٢٣ def", LTR, "00002220000", 0},
		{"digits after latin stay ltr", "אב abc 123", RTL, "1112222222", 1},
		{"currency sign joins number", "אב $10", Auto, "111222", 1},
		{"separator inside number", "אב 1,5", Auto, "111222", 1},
		{"separator between number kinds", "אב 1,א", Auto, "111211", 1},
		{"trailing punctuation ltr", "abc אבג.", LTR, "00001110", 0},
		{"trailing punctuation rtl", "אבג abc.", RTL, "11112221", 1},
		{"trailing punctuation after hebrew in ltr", "אבג!", LTR, "1110", 0},
		{"trailing punctuation after latin in rtl", "abc!", RTL, "2221", 1},
		{"brackets follow established context", "אב (גד) a", LTR, "111111100", 0},
		{"brackets follow established context rtl", "a (b) אב", RTL, "22222111", 1},
		{"brackets around mixed text", "a (b אב) c", LTR, "0000011000", 0},
		{"brackets take embedding direction", "אב (a גד) ה", RTL, "11112111111", 1},
		{"unpaired bracket stays neutral", "אב) a", LTR, "11000", 0},
		{"rle embedding", "a" + rle + "b" + pdf + "c", LTR, "00220", 0},
		{"lre embedding in rtl", "א" + lre + "ב" + pdf + "ג", RTL, "11331", 1},
		{"rlo override", rlo + "abc" + pdf, LTR, "01111", 0},
		{"lro override", lro + "אבג" + pdf + "ד", RTL, "122221", 1},
		{"unmatched pdf", "a" + pdf + "b", LTR, "000", 0},
		{"rli isolate", "a" + rli + "b" + pdi + "c", LTR, "00200", 0},
		{"lri isolate in rtl", "א" + lri + "ב" + pdi + "ג", RTL, "11311", 1},
		{"fsi isolate", "a" + fsi + "א" + pdi + "b", LTR, "00100", 0},
		{"fsi isolate ltr content", "א" + fsi + "a" + pdi + "ב", RTL, "11211", 1},
		{"isolate hides its content from neutrals", "א" + lri + "a" + pdi + " ב", LTR, "112111", 0},
		{"unmatched pdi", "a" + pdi + "b", LTR, "000", 0},
		{"auto skips isolate", rli + "א" + pdi + " a", Auto, "01000", 0},
		{"auto ignores digits", "123 אבג", Auto, "2221111", 1},
		{"auto arabic", "ب a", Auto, "112", 1},
		{"auto first strong ltr", "a א", Auto, "001", 0},
		{"boundary neutral", "א\u200bב", LTR, "111", 0},
		{"paragraphs resolved separately", "abc\nאבג", Auto, "0000111", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := []rune(tt.text)
			levels, paras := Levels(text, tt.base)
			assert.Equal(t, tt.want, levelString(levels), "Levels(%+q, %d) levels", tt.text, tt.base)
			assert.Equal(t, tt.para, paras[0].Level, "Levels(%+q, %d) paragraph level", tt.text, tt.base)
		})
	}
}

func TestLevelsParagraphs(t *testing.T) {
	text := []rune("abc\nאבג 1")
	levels, paras := Levels(text, Auto)
	assert.Equal(t, "000011112", levelString(levels))
	assert.Equal(t, []Paragraph{{End: 4, Level: 0}, {End: 9, Level: 1}}, paras)

	_, paras = Levels(text, RTL)
	assert.Equal(t, []Paragraph{{End: 4, Level: 1}, {End: 9, Level: 1}}, paras)
}

func TestLineLevels(t *testing.T) {
	// "abc DEF GHI" with Hebrew in caps, wrapped after "DEF ".
	text := []rune("abc דהו זחט")
	levels, paras := Levels(text, Auto)
	line := text[:8]
	order := VisualOrder(LineLevels(line, levels[:8], paras[0].Level))
	got := make([]rune, len(order))
	for i, j := range order {
		got[i] = line[j]
	}
	assert.Equal(t, "abc והד ", string(got))
	assert.Equal(t, uint8(1), levels[7], "input levels are not modified")

	tab := []rune("א \tב  ")
	tabLevels, _ := Levels(tab, LTR)
	assert.Equal(t, "100100", levelString(LineLevels(tab, tabLevels, 0)))
}

func TestLevelsDepthLimit(t *testing.T) {
	for _, tt := range []struct {
		name string
		ctl  string
		want uint8
	}{
		{"rle", rle, 126},
		{"lre", lre, 124},
		{"rli", rli, 126},
		{"lri", lri, 124},
		{"rlo", rlo, 125},
	} {
		text := []rune(strings.Repeat(tt.ctl, 300) + "a")
		levels, _ := Levels(text, LTR)
		assert.Equal(t, tt.want, levels[len(levels)-1], "%s: innermost level", tt.name)
	}
}

func visual(s string, base Direction) string {
	text := []rune(s)
	levels, _ := Levels(text, base)
	out := make([]rune, len(text))
	for i, j := range VisualOrder(levels) {
		out[i] = text[j]
		if levels[j]&1 != 0 {
			out[i] = Mirror(text[j])
		}
	}
	return string(out)
}

func TestVisualOrder(t *testing.T) {
	tests := []struct {
		levels []uint8
		want   []int
	}{
		{nil, []int{}},
		{[]uint8{0, 0, 0}, []int{0, 1, 2}},
		{[]uint8{2, 2}, []int{0, 1}},
		{[]uint8{1, 1, 1}, []int{2, 1, 0}},
		{[]uint8{0, 0, 1, 1, 0}, []int{0, 1, 3, 2, 4}},
		{[]uint8{1, 1, 2, 2, 1}, []int{4, 2, 3, 1, 0}},
		{[]uint8{0, 1, 2, 1, 0}, []int{0, 3, 2, 1, 4}},
		{[]uint8{0, 1, 2, 2, 1, 0}, []int{0, 4, 2, 3, 1, 5}},
		{[]uint8{1, 2, 3, 3, 2, 1}, []int{5, 1, 3, 2, 4, 0}},
		{[]uint8{1, 0, 1}, []int{0, 1, 2}},
		{[]uint8{255, 255, 0}, []int{1, 0, 2}},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, VisualOrder(tt.levels), "VisualOrder(%v)", tt.levels)
	}

	for _, tt := range []struct {
		text string
		base Direction
		want string
	}{
		{"abc אבג def", LTR, "abc גבא def"},
		{"אבג abc דהו", RTL, "והד abc גבא"},
		{"אבג 123 דהו", RTL, "והד 123 גבא"},
		{"a (אב) b", RTL, "b (בא) a"},
		{"אב (גד) a", LTR, "(דג) בא a"},
	} {
		assert.Equal(t, tt.want, visual(tt.text, tt.base), "visual(%q, %d)", tt.text, tt.base)
	}
}

func TestMirror(t *testing.T) {
	pairs := "()[]{}<>«»≤≥∈∋⟨⟩「」"
	rs := []rune(pairs)
	for i := 0; i < len(rs); i += 2 {
		assert.Equal(t, rs[i+1], Mirror(rs[i]), "Mirror(%q)", rs[i])
		assert.Equal(t, rs[i], Mirror(rs[i+1]), "Mirror(%q)", rs[i+1])
	}
	for _, r := range []rune{'a', ' ', '-', 'א', 0, -1, 0x7FFFFFFF, 0x10FFFF} {
		assert.Equal(t, r, Mirror(r), "Mirror(%#x) should be unchanged", r)
	}
	for _, p := range mirrorPairs {
		assert.Equal(t, p[0], Mirror(Mirror(p[0])), "Mirror is not an involution at %#x", p[0])
	}
}

func TestHasRTL(t *testing.T) {
	tests := []struct {
		s    string
		want bool
	}{
		{"", false},
		{"hello, world", false},
		{"héllo wörld ¿qué?", false},
		{"日本語 Ελληνικά кириллица", false},
		{"😀", false},
		{"\u200e", false}, // LRM
		{"\xff\xfe\xd7", false},
		{"12 + 3", false},
		{"אב", true},
		{"abc ד", true},
		{"سلام", true},
		{"١٢٣", true},
		{"a\u200fb", true}, // RLM
		{"a" + rle + "b", true},
		{"a" + lre + "b", true},
		{"a" + pdf, true},
		{"a" + lri + "b", true},
		{"a" + pdi, true},
		{"\U00010900", true}, // Phoenician
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, HasRTL(tt.s), "HasRTL(%+q)", tt.s)
	}
	s := strings.Repeat("plain ascii, ünïcödé, 日本語 ", 20) + "א"
	assert.InDelta(t, 0, testing.AllocsPerRun(10, func() { HasRTL(s) }), 1e-9, "HasRTL allocations")
}

// TestHasRTLMatchesLevels checks that text HasRTL rejects really does
// resolve to level 0 everywhere.
func TestHasRTLMatchesLevels(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		text := randomText(rng, 1+rng.IntN(30))
		valid := []rune(string(text)) // HasRTL sees invalid runes as U+FFFD
		if HasRTL(string(valid)) {
			continue
		}
		levels, paras := Levels(valid, Auto)
		for _, p := range paras {
			require.Equal(t, uint8(0), p.Level, "HasRTL(%+q) = false but paragraph level is non-zero", string(valid))
		}
		require.Equal(t, uint8(0), slices.Max(levels), "HasRTL(%+q) = false but Levels = %v", string(valid), levels)
	}
}

func TestTables(t *testing.T) {
	for i := 1; i < len(classRanges); i++ {
		require.Greater(t, classRanges[i].lo, classRanges[i-1].hi, "classRanges not sorted at %d", i)
	}
	for r, want := range map[rune]class{
		'a': clL, '1': clEN, ' ': clWS, '\n': clB, '\t': clS, '+': clES, ',': clCS, '$': clET, '!': clON,
		0x00AD: clBN, 0x0300: clNSM, 0x05D0: clR, 0x0627: clAL, 0x0661: clAN, 0x066B: clAN,
		0x200E: clL, 0x200F: clR, 0x202A: clLRE, 0x202B: clRLE, 0x202C: clPDF, 0x202D: clLRO,
		0x202E: clRLO, 0x2066: clLRI, 0x2067: clRLI, 0x2068: clFSI, 0x2069: clPDI, 0x2029: clB,
		0x4E00: clL, 0x05FF: clR, 0xFE8D: clAL, 0x1F600: clON, 0x10FFFF: clBN, 0xD800: clL,
		-1: clL, math.MaxInt32: clL,
	} {
		assert.Equal(t, want, classOf(r), "classOf(%#x)", r)
	}
	for _, b := range bracketPairs {
		pair, open, ok := bracketOf(b.r)
		assert.True(t, ok, "bracketOf(%#x) ok", b.r)
		assert.Equal(t, b.open, open, "bracketOf(%#x) open", b.r)
		back, _, _ := bracketOf(pair)
		if b.r != 0x2329 && b.r != 0x232A {
			assert.Equal(t, b.r, back, "bracketOf(bracketOf(%#x))", b.r)
		}
	}
}

var runePool = []rune{
	'a', 'b', 'Z', '1', '2', ' ', '\t', '\n', '.', ',', '+', '-', '$', '%', '!',
	'(', ')', '[', ']', '{', '}', '<', '>', 0x2329, 0x232A, 0x3008, 0x3009,
	'א', 'ב', 'ג', 'ش', 'ل', 'ا', 'م', '١', '٢', 0x066B, 0x064E, 0x0300, 0x05B5,
	0x200B, 0x200C, 0x200D, 0x200E, 0x200F, 0x061C, 0x00AD, 0x0640,
	0x202A, 0x202B, 0x202C, 0x202D, 0x202E, 0x2066, 0x2067, 0x2068, 0x2069, 0x2029,
	0xD800, 0xDFFF, 0xFFFD, 0xFFFE, 0x10FFFF, 0x110000, -1, math.MaxInt32, math.MinInt32,
	0x1F600, 0x10900, 0x1E900, 0xFEFB, 0xFE91, 0x06AF, 0x06CC,
}

func randomText(rng *rand.Rand, n int) []rune {
	text := make([]rune, n)
	for i := range text {
		if rng.IntN(8) == 0 {
			text[i] = rune(rng.Uint32())
		} else {
			text[i] = runePool[rng.IntN(len(runePool))]
		}
	}
	return text
}

func checkInvariants(t *testing.T, text []rune) {
	t.Helper()
	for _, base := range []Direction{LTR, RTL, Auto, 7} {
		levels, paras := Levels(text, base)
		require.Len(t, levels, len(text), "Levels(%+q, %d)", string(text), base)
		require.NotEmpty(t, paras, "Levels(%+q, %d): paragraphs", string(text), base)
		require.Equal(t, len(text), paras[len(paras)-1].End, "Levels(%+q, %d): last paragraph end", string(text), base)
		for _, p := range paras {
			require.True(t, p.Level <= 1 && (base != LTR || p.Level == 0) && (base != RTL || p.Level == 1), "Levels(%+q, %d): paragraph level %d", string(text), base, p.Level)
		}
		for i, l := range levels {
			require.LessOrEqual(t, l, uint8(maxDepth+1), "Levels(%+q, %d): level at %d", string(text), base, i)
		}
		order := VisualOrder(levels)
		seen := make([]bool, len(order))
		for _, j := range order {
			require.True(t, j >= 0 && j < len(seen) && !seen[j], "VisualOrder(%v) = %v is not a permutation", levels, order)
			seen[j] = true
		}
	}
	for _, r := range text {
		Mirror(r)
	}
	HasRTL(string(text))
}

func TestRandomInput(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 1))
	n := 20000
	if testing.Short() {
		n = 2000
	}
	for range n {
		checkInvariants(t, randomText(rng, rng.IntN(40)))
	}
	// Long and deeply nested inputs.
	for _, s := range []string{
		strings.Repeat(rli, 500) + "a" + strings.Repeat(pdi, 600),
		strings.Repeat(rle+lri, 300) + "א" + strings.Repeat(pdf+pdi, 300),
		strings.Repeat("(", 200) + "א" + strings.Repeat(")", 200),
		strings.Repeat("(א)", 500),
		strings.Repeat(fsi, 200),
		strings.Repeat(pdi+pdf, 200) + "א",
		strings.Repeat("\n", 50),
		strings.Repeat("̀", 300) + "ل" + strings.Repeat("َ", 300) + "ا",
	} {
		checkInvariants(t, []rune(s))
	}
	checkInvariants(t, randomText(rng, 5000))
}

func FuzzLevels(f *testing.F) {
	f.Add("abc אבג (123) " + rli + "x" + pdi + rlo + "y" + pdf + " سلام لا")
	f.Add("\xff\xed\xa0\x80" + fsi + lre)
	f.Fuzz(func(t *testing.T, s string) {
		// Bytes are widened rather than decoded so invalid runes survive.
		text := make([]rune, 0, len(s)/2+1)
		for i := 0; i+1 < len(s); i += 2 {
			r := rune(s[i])<<8 | rune(s[i+1])
			if r&0xF000 == 0xF000 {
				r = runePool[int(r&0xFFF)%len(runePool)]
			}
			text = append(text, r)
		}
		checkInvariants(t, text)
		checkInvariants(t, []rune(s))
	})
}

func mixedText(n int) []rune {
	unit := []rune("Hello, world (שלום עולם 123) مرحبا بالعالم ١٢٣ — price: $4.50, [ok?] " + rli + "אבג" + pdi + " ")
	text := make([]rune, 0, n+len(unit))
	for len(text) < n {
		text = append(text, unit...)
	}
	return text[:n]
}

func BenchmarkLevels100k(b *testing.B) {
	text := mixedText(100_000)
	b.ReportAllocs()
	for b.Loop() {
		Levels(text, Auto)
	}
}

func BenchmarkLevelsASCII100k(b *testing.B) {
	text := []rune(strings.Repeat("The quick brown fox (jumps) over 13 lazy dogs. ", 2200))[:100_000]
	b.ReportAllocs()
	for b.Loop() {
		Levels(text, Auto)
	}
}

func BenchmarkHasRTL(b *testing.B) {
	s := strings.Repeat("The quick brown fox jumps over the lazy dog — ünïcödé 日本語. ", 100)
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		HasRTL(s)
	}
}
