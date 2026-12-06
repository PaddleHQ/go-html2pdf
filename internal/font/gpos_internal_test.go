package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCoverageIndex(t *testing.T) {
	arr := coverage1(2, 5, 9)
	for gid, want := range map[uint16]int{2: 0, 5: 1, 9: 2, 0: -1, 3: -1, 6: -1, 10: -1} {
		assert.Equal(t, want, coverageIndex(arr, gid), "format 1, glyph %d", gid)
	}
	// Ranges 2 to 4 (indexes from 0) and 10 to 12 (indexes from 3).
	rng := be(2, 2, 2, 4, 0, 10, 12, 3)
	for gid, want := range map[uint16]int{2: 0, 3: 1, 4: 2, 10: 3, 11: 4, 12: 5, 1: -1, 5: -1, 9: -1, 13: -1} {
		assert.Equal(t, want, coverageIndex(rng, gid), "format 2, glyph %d", gid)
	}
	assert.Equal(t, -1, coverageIndex(nil, 1))
	assert.Equal(t, -1, coverageIndex(be(3, 0), 1))
}

func TestClassOf(t *testing.T) {
	// Glyphs 5 to 7 in classes 1, 2 and 3.
	arr := be(1, 5, 3, 1, 2, 3)
	for gid, want := range map[uint16]int{5: 1, 6: 2, 7: 3, 4: 0, 8: 0} {
		assert.Equal(t, want, classOf(arr, gid), "format 1, glyph %d", gid)
	}
	// Glyphs 2 to 4 in class 1 and 10 to 12 in class 2.
	rng := be(2, 2, 2, 4, 1, 10, 12, 2)
	for gid, want := range map[uint16]int{2: 1, 4: 1, 10: 2, 12: 2, 1: 0, 5: 0, 13: 0} {
		assert.Equal(t, want, classOf(rng, gid), "format 2, glyph %d", gid)
	}
	assert.Equal(t, 0, classOf(nil, 1))
}

func TestSearchU16(t *testing.T) {
	b := be(1, 10, 3, 20, 5, 30)
	for key, want := range map[uint16]int{0: 0, 1: 0, 2: 1, 3: 1, 4: 2, 5: 2, 6: 3} {
		assert.Equal(t, want, searchU16(b, 0, 4, 3, key), "key %d", key)
	}
	assert.Equal(t, 0, searchU16(b, 0, 4, 0, 1), "no records")
}

// Tables cut short yield no coverage, no class and no adjustment.
func TestTruncatedLookupTables(t *testing.T) {
	assert.Equal(t, -1, coverageIndex(coverage1(1, 2, 3)[:5], 2))
	assert.Equal(t, -1, coverageIndex(be(2, 3, 1, 2, 0)[:6], 1))
	assert.Equal(t, 0, classOf(be(1, 1, 4, 1)[:7], 3))
	assert.Equal(t, 0, classOf(be(2, 2, 1, 2, 1)[:6], 1))

	cd1 := be(2, 1, gA, gA, 1)
	cd2 := be(1, gB, 1, 1)
	pp := pairPos2(coverage1(gA), cd1, cd2, [][]int{{0, 0}, {0, -40}})
	_, ok := parsePairPos(pp)
	require.True(t, ok)
	put16(pp, 12, 200) // Class1Count claims rows the subtable does not hold
	_, ok = parsePairPos(pp)
	assert.False(t, ok, "a class array that overruns the subtable")
}

// A truncated subtable does not hide the ones after it in its lookup.
func TestTruncatedSubtableDoesNotApply(t *testing.T) {
	cd1 := be(2, 1, gA, gA, 1)
	cd2 := be(1, gB, 1, 1)
	bad := pairPos2(coverage1(gA), cd1, cd2, [][]int{{0, 0}, {0, 7}})
	put16(bad, 12, 200)
	good := pairPos1(4, kpair{gA, gB, -50})
	f := withTables(t, false, map[string][]byte{"GPOS": gpos("kern", lookup(2, 0, bad, good))})
	checkKern(t, f, map[[2]uint16]float64{{gA, gB}: -50, {gB, gA}: 0})

	// A GPOS table cut at any length has the right kerning or none.
	table := gpos("kern", lookup(2, 0, good))
	for n := range table {
		if g := parseGPOSKern(table[:n], nil); g != nil {
			assert.Contains(t, []int{0, -50}, g.pair(gA, gB), "table cut at %d bytes", n)
			assert.Zero(t, g.pair(gB, gA), "table cut at %d bytes", n)
		}
	}
}
