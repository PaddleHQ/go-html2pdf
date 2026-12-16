package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// systemSet returns the system fonts of the faces.
func systemSet(faces ...*Face) *systemFonts {
	return systemWith(faces...)()
}

func TestSystemFallbackOrder(t *testing.T) {
	bitmap := fakeFace("aaa emoji", "Regular", 400)
	bitmap.colorBitmaps = true
	s := systemSet(fakeFace("zzz", "Regular", 400), bitmap, fakeFace("arial", "Regular", 400))

	// A family from the preferred list wins over the alphabetical sweep.
	assert.Equal(t, "arial", s.fallback('A', 400, false).family)

	// The sweep is alphabetical and skips color bitmap faces.
	s = systemSet(fakeFace("zzz", "Regular", 400), bitmap, fakeFace("mmm", "Regular", 400))
	assert.Equal(t, "mmm", s.fallback('A', 400, false).family)
}

func TestSystemFallbackCachesMisses(t *testing.T) {
	s := systemSet(fakeFace("arial", "Regular", 400))
	assert.Nil(t, s.fallback(0x4E2D, 400, false))
	f, ok := s.fallbacks[fallbackKey{r: 0x4E2D, weight: 400}]
	assert.True(t, ok, "a miss is cached")
	assert.Nil(t, f)
}

func TestSweepFamiliesUsesItsArgument(t *testing.T) {
	assert.Equal(t, []string{"a", "b", ".a"}, sweepFamilies([]string{"b", ".a", "a"}))
	assert.Equal(t, []string{"x", "y"}, sweepFamilies([]string{"y", "x"}))
}

func TestStyledFacesAreSortedOnce(t *testing.T) {
	s := systemSet(fakeFace("arial", "Regular", 400), fakeFace("arial", "Bold", 700))
	st := s.styled(700, false)
	assert.Same(t, st, s.styled(700, false), "styled faces are rebuilt")
	require.Len(t, st.byFamily["arial"], 2)
	assert.Equal(t, "Bold", st.byFamily["arial"][0].subfamily)
	assert.Len(t, st.sweep, 2)
}

func TestCollectionFallbackUsesInjectedSystem(t *testing.T) {
	c := &Collection{system: systemWith(fakeFace("arial", "Regular", 400))}
	f := c.Fallback('A', 400, false)
	require.NotNil(t, f)
	assert.Equal(t, "arial", f.family)
	assert.Nil(t, NewEmptyCollection().Fallback(0x4E2D, 400, false))
}

func TestStaleFallbackIsNotCached(t *testing.T) {
	c := NewEmptyCollection()
	c.mu.RLock()
	gen := c.gen
	c.mu.RUnlock()

	require.NoError(t, c.AddData(testFont(4, "Late", false, false), "", 400, false))
	key := fallbackKey{r: 'A'}
	c.storeFallback(key, nil, gen)
	c.mu.RLock()
	_, ok := c.fallbacks[key]
	c.mu.RUnlock()
	assert.False(t, ok, "a result computed before the add must not be cached")
	assert.Equal(t, "Late", c.Fallback('A', 400, false).Family())
}

// TestFallbackWeights checks that a weight finds the face Qt picks for it:
// QtWebKit asks for Light at 200, Normal from 300 to 500 and Bold above.
func TestFallbackWeights(t *testing.T) {
	faces := []*Face{
		fakeFace("arial", "Light", 300), fakeFace("arial", "Regular", 400),
		fakeFace("arial", "Medium", 500), fakeFace("arial", "Bold", 700),
	}
	c := &Collection{system: systemWith(faces...)}
	for weight, want := range map[int]string{200: "Light", 300: "Regular", 400: "Regular", 500: "Regular", 600: "Bold", 700: "Bold", 900: "Bold"} {
		assert.Equal(t, want, c.Fallback('A', weight, false).subfamily, "Fallback('A', %d)", weight)
	}
}

// TestFallbackStylesAreBounded checks that every weight from 1 to 1000
// sorts the system faces for at most 20 styles and that the process-wide
// cache of decisions stays bounded.
func TestFallbackStylesAreBounded(t *testing.T) {
	sys := systemWith(fakeFace("arial", "Regular", 400))
	c := &Collection{system: sys}
	for w := 1; w <= 1000; w++ {
		c.Fallback('A', w, false)
		c.Fallback('A', w, true)
	}
	s := sys()
	assert.LessOrEqual(t, len(s.styleSets), 20)
	assert.LessOrEqual(t, len(s.fallbacks), 20)
	for r := range rune(maxFallbacks + 10) {
		c.Fallback(0x10000+r, 400, false)
	}
	assert.LessOrEqual(t, len(s.fallbacks), maxFallbacks)
	assert.LessOrEqual(t, len(c.fallbacks), maxFallbacks)
}

func TestFallbackWeightRounding(t *testing.T) {
	for in, want := range map[int]int{-5: 100, 1: 100, 149: 100, 150: 200, 449: 400, 450: 500, 951: 1000, 5000: 1000} {
		assert.Equal(t, want, fallbackWeight(in), "fallbackWeight(%d)", in)
	}
}
