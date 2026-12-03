package font

import (
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDecodedShared adds one decoded font to several collections under
// different family names and uses the faces concurrently: each collection
// sees its own names, and every face behaves like one added with AddData.
func TestDecodedShared(t *testing.T) {
	data, err := os.ReadFile("testdata/rich.woff2")
	require.NoError(t, err)
	d, err := Decode(data)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, d.Size(), int64(len(data)), "Size is less than the font file")
	ref := NewEmptyCollection()
	require.NoError(t, ref.AddData(data, "Ref", 400, false))
	want := ref.Match([]string{"Ref"}, 400, false)
	used := map[uint16]bool{want.GlyphID('A'): true, want.GlyphID('B'): true}
	wantSubset, err := want.Subset(gidList(used))
	require.NoError(t, err)

	names := []string{"One", "Two", "Three", ""}
	var wg sync.WaitGroup
	for _, name := range names {
		for range 4 {
			wg.Go(func() {
				c := NewEmptyCollection()
				if !assert.NoError(t, c.AddDecoded(d, name, boldWeight(name == "Two"), false)) {
					return
				}
				fam := name
				if fam == "" { // the font's own family
					fam = d.faces[0].family
				}
				f := c.Match([]string{fam}, boldWeight(name == "Two"), false)
				if f == nil || f.Family() != fam || f.Bold() != (name == "Two") {
					t.Errorf("%q: matched %v", name, f)
					return
				}
				for _, r := range "ABCabc" {
					assert.Equal(t, want.GlyphID(r), f.GlyphID(r), "%q: glyph %q", name, r)
					assert.InDelta(t, want.Advance(r), f.Advance(r), 1e-9, "%q: advance %q", name, r)
				}
				f.Kern(f.GlyphID('A'), f.GlyphID('B'))
				sub, err := f.Subset(gidList(used))
				if assert.NoError(t, err, "%q: subset", name) {
					assert.Equal(t, wantSubset, sub, "%q: subset", name)
				}
			})
		}
	}
	wg.Wait()
	// The shared faces keep the font's own names.
	assert.NotContains(t, []string{"One", "Two", "Three"}, d.faces[0].family, "shared face renamed")

	_, err = Decode([]byte("not a font"))
	assert.Error(t, err, "Decode accepted garbage")
}
