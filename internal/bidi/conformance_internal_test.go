package bidi

import (
	"bufio"
	"compress/gzip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const conformanceFile = "testdata/BidiCharacterTest.txt.gz"

var (
	headerVersion = regexp.MustCompile(`^# BidiCharacterTest-(\d+\.\d+\.\d+)\.txt`)
	genVersion    = regexp.MustCompile(`Public/(\d+\.\d+\.\d+)/ucd/`)
)

// TestUnicodeVersionsAgree keeps the generated tables, the vendored
// conformance data and the generator's documented source in step.
func TestUnicodeVersionsAgree(t *testing.T) {
	gen, err := os.ReadFile("gen.go")
	require.NoError(t, err)
	m := genVersion.FindSubmatch(gen)
	require.NotNil(t, m, "gen.go does not name a UCD version")
	assert.Equal(t, unicodeVersion, string(m[1]), "gen.go source version")

	f, err := os.Open(conformanceFile)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	require.NoError(t, err)
	first, err := bufio.NewReader(zr).ReadString('\n')
	require.NoError(t, err)
	m2 := headerVersion.FindStringSubmatch(first)
	require.NotNil(t, m2, "unexpected conformance header %q", first)
	assert.Equal(t, unicodeVersion, m2[1], "conformance data version")
}

// TestConformance runs the vendored BidiCharacterTest.txt from the Unicode
// Character Database. Bump it together with the tables.
func TestConformance(t *testing.T) {
	f, err := os.Open(conformanceFile)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	require.NoError(t, err)

	var total, failed int
	fail := func(line int, format string, args ...any) {
		failed++
		if failed <= 20 {
			t.Errorf("line %d: "+format, append([]any{line}, args...)...)
		}
	}
	sc := bufio.NewScanner(zr)
	for line := 1; sc.Scan(); line++ {
		s := sc.Text()
		if s == "" || s[0] == '#' {
			continue
		}
		fields := strings.Split(s, ";")
		require.Len(t, fields, 5, "line %d", line)
		var text []rune
		for h := range strings.FieldsSeq(fields[0]) {
			r, err := strconv.ParseUint(h, 16, 32)
			require.NoError(t, err, "line %d", line)
			text = append(text, rune(r))
		}
		base := auto
		switch fields[1] {
		case "0":
			base = LTR
		case "1":
			base = RTL
		}
		wantPara, err := strconv.Atoi(fields[2])
		require.NoError(t, err, "line %d", line)
		wantLevels := strings.Fields(fields[3])
		var wantOrder []int
		for v := range strings.FieldsSeq(fields[4]) {
			n, err := strconv.Atoi(v)
			require.NoError(t, err, "line %d", line)
			wantOrder = append(wantOrder, n)
		}
		require.Len(t, wantLevels, len(text), "line %d: levels per code point", line)

		total++
		levels, paras := Levels(text, base)
		para := paras[0].Level
		if int(para) != wantPara {
			fail(line, "paragraph level %d, want %d", para, wantPara)
			continue
		}
		levels = LineLevels(text, levels, para)
		ok := len(levels) == len(text)
		var kept []int
		var keptLevels []uint8
		for i, w := range wantLevels {
			if !ok || w == "x" {
				continue
			}
			kept = append(kept, i)
			keptLevels = append(keptLevels, levels[i])
			if strconv.Itoa(int(levels[i])) != w {
				ok = false
			}
		}
		if !ok {
			fail(line, "levels %v, want %s", levels, fields[3])
			continue
		}
		order := VisualOrder(keptLevels)
		for i, j := range order {
			order[i] = kept[j]
		}
		if !slices.Equal(order, wantOrder) {
			fail(line, "visual order %v, want %v", order, wantOrder)
		}
	}
	require.NoError(t, sc.Err())
	t.Logf("Unicode %s tables: %d of %d test cases passed (%.4f%%)",
		unicodeVersion, total-failed, total, 100*float64(total-failed)/float64(max(total, 1)))
	assert.NotZero(t, total, "no test cases found")
}
