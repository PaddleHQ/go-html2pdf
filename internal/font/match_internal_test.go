package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeFace returns a loadable face with the given descriptor.
func fakeFace(family, subfamily string, weight int) *Face {
	return &Face{
		family: family, subfamily: subfamily, weight: weight, bold: weight >= 600, width: 5,
		src: &source{data: testFont(4, family, false, false)},
	}
}

// systemWith returns a system font source holding the faces.
func systemWith(faces ...*Face) func() *systemFonts {
	var set faceSet
	for _, f := range faces {
		set.add(f)
	}
	s := newSystemFonts(set)
	return func() *systemFonts { return s }
}

func TestInstalledNamedWeights(t *testing.T) {
	c := &Collection{system: systemWith(
		fakeFace("Helvetica Neue", "UltraLight", 100), fakeFace("Helvetica Neue", "Thin", 200),
		fakeFace("Helvetica Neue", "Light", 300), fakeFace("Helvetica Neue", "Regular", 400),
		fakeFace("Helvetica Neue", "Medium", 500), fakeFace("Helvetica Neue", "Bold", 700),
		fakeFace("Avenir Next", "Regular", 400), fakeFace("Avenir Next", "Medium", 500),
		fakeFace("Avenir Next", "Demi Bold", 600), fakeFace("Avenir Next", "Bold", 700),
		fakeFace("Avenir Next", "Heavy", 900),
	)}
	for _, tc := range []struct {
		family string
		weight int
		want   string
	}{
		// QtWebKit asks Qt for Light at 100 and 200, Normal from 300 to
		// 500, DemiBold at 600, Bold at 700 and 800 and Black at 900.
		{"Helvetica Neue", 100, "Light"},
		{"Helvetica Neue", 200, "Light"},
		{"Helvetica Neue", 250, "Regular"},
		{"Helvetica Neue", 300, "Regular"},
		{"Helvetica Neue", 400, "Regular"},
		{"Helvetica Neue", 500, "Regular"},
		{"Helvetica Neue", 700, "Bold"},
		{"Avenir Next", 450, "Regular"},
		{"Avenir Next", 600, "Demi Bold"},
		{"Avenir Next", 800, "Bold"},
		{"Avenir Next", 900, "Heavy"},
	} {
		got := c.Select([]string{tc.family}, tc.weight, false).Primary()
		assert.Equal(t, tc.want, got.subfamily, "%s %d", tc.family, tc.weight)
	}
}

func TestSystemFontsAreInjected(t *testing.T) {
	c := &Collection{system: systemWith(fakeFace("Times New Roman", "Regular", 400))}
	for _, generic := range []string{"serif", "ui-serif"} {
		assert.Equal(t, "Times New Roman", c.Match([]string{generic}, 400, false).Family(), generic)
	}
	assert.Equal(t, "Times-Roman", NewEmptyCollection().Match([]string{"ui-serif"}, 400, false).PostScriptName())
}

// requireReadable fails unless the face's font data still parses.
func requireReadable(t *testing.T, f *Face) {
	t.Helper()
	r, done, err := f.src.open()
	require.NoError(t, err)
	defer done()
	_, err = readDir(r, f.src.offset)
	require.NoError(t, err)
}

func TestAddDataKeepsACopy(t *testing.T) {
	buf := testFont(4, "Owned", false, false)
	c := NewEmptyCollection()
	require.NoError(t, c.AddData(buf, "", 400, false))
	other := testFont(4, "Inner", false, false)
	require.NoError(t, c.AddData(other, "Declared", 400, false))
	clear(buf)
	clear(other)

	owned := c.Match([]string{"Owned"}, 400, false)
	require.Equal(t, "Owned", owned.Family())
	requireReadable(t, owned)
	declared := c.Match([]string{"Declared"}, 400, false)
	require.Equal(t, "Declared", declared.Family())
	requireReadable(t, declared)
}

func TestAdoptSharesSource(t *testing.T) {
	orig := fakeFace("Inner", "Regular", 400)
	e := newRuleFace(FaceRule{Family: "Declared", MinWeight: 700, MaxWeight: 700, Italic: true})
	got := e.adopt(orig)
	assert.Same(t, orig.src, got.src)
	assert.Equal(t, "Declared", got.family)
	assert.Equal(t, 700, got.weight)
	assert.True(t, got.bold)
	assert.True(t, got.italic)
	assert.Equal(t, "Inner", orig.family, "the original face is not renamed")
	assert.Equal(t, 400, orig.weight)
}

func TestStaleDecisionIsNotCached(t *testing.T) {
	c := NewEmptyCollection()
	c.mu.RLock()
	gen := c.gen
	c.mu.RUnlock()

	require.NoError(t, c.AddData(testFont(4, "Late", false, false), "", 400, false))
	k := candKey{name: "late", weight: 400}
	c.storeCands(k, nil, gen)
	c.mu.RLock()
	_, ok := c.cands[k]
	c.mu.RUnlock()
	assert.False(t, ok, "a decision computed before the add must not be cached")
	assert.Equal(t, "Late", c.Match([]string{"Late"}, 400, false).Family())

	c.mu.RLock()
	gen = c.gen
	c.mu.RUnlock()
	c.storeCands(k, nil, gen)
	c.mu.RLock()
	_, ok = c.cands[k]
	c.mu.RUnlock()
	assert.True(t, ok, "a current decision is cached")
}
