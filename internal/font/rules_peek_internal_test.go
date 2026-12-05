package font

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pending reports what FaceFor would load and nothing else.
func TestPendingMatchesFaceFor(t *testing.T) {
	for _, tc := range []struct {
		families []string
		loads    int32
	}{
		{[]string{"Courier", "Web"}, 0}, // Courier stands for a standard font that has é
		{[]string{"Web"}, 1},
		{[]string{"Web", "Courier"}, 1},
	} {
		var loads atomic.Int32
		c := NewEmptyCollection()
		c.AddRule(FaceRule{Family: "Web", Ranges: [][2]rune{{0xC0, 0xFF}}}, Source{
			URL:  "https://example.test/web-latin1.woff2",
			Load: func() ([]byte, error) { loads.Add(1); return nil, errNoGlyf },
		})
		pending := c.Pending(tc.families, 400, false, "é")
		assert.Equal(t, tc.loads > 0, len(pending) > 0, "%v: Pending %q", tc.families, pending)
		c.Select(tc.families, 400, false).FaceFor('é')
		assert.Equal(t, tc.loads, loads.Load(), "%v: loads", tc.families)
	}
}

// An absent family that stands for a standard font precedes the primary in
// the order FaceFor tries faces, so one run is not split between two fonts.
func TestStandInBeforePrimary(t *testing.T) {
	c := NewEmptyCollection()
	c.AddRule(FaceRule{Family: "Web"}, static("web", subsetFont("Web-Regular", 400, false, runeRange(' ', 'z'), 800, 200, false), nil))
	s := c.Select([]string{"Georgia", "Web"}, 400, false)
	assert.False(t, s.first)
	assert.Equal(t, "Times-Roman", psName(s.FaceFor('A')))
	assert.Equal(t, "Times-Roman", psName(s.FaceFor('é')))
}

// A Decoded source that reports a miss as (nil, nil) is a failed source.
func TestDecodedNilIsAMiss(t *testing.T) {
	c := NewEmptyCollection()
	c.AddRule(FaceRule{Family: "F"},
		Source{URL: "miss", Decoded: func() (*Decoded, error) { return nil, nil }},
		static("hit", latinSubset(), nil))
	assert.Equal(t, "SynthLatin-Regular", psName(c.Select([]string{"F"}, 400, false).Primary()))
	assert.Empty(t, c.Pending([]string{"F"}, 400, false, "A"))
}

// A face renamed by a rule is a new descriptor over the decoded font's
// source, which keeps its own names.
func TestAddDecodedSharesSource(t *testing.T) {
	d, err := Decode(latinSubset())
	require.NoError(t, err)
	c := NewEmptyCollection()
	require.NoError(t, c.AddDecoded(d, "Renamed", 700, false))
	f := c.Match([]string{"Renamed"}, 700, false)
	require.Equal(t, "Renamed", f.Family())
	assert.Same(t, d.faces[0].src, f.src)
	assert.NotEqual(t, "Renamed", d.faces[0].family)
}
