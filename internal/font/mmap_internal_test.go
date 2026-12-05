package font

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeCFFFont writes the synthetic CFF font to a file and returns its path.
func writeCFFFont(t *testing.T, cid bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "synth.otf")
	require.NoError(t, os.WriteFile(path, cffSFNT(testCFF(cid), "Synth"), 0o600))
	return path
}

func TestCFFSubsetFromFileMatchesMemory(t *testing.T) {
	for _, cid := range []bool{false, true} {
		faces, err := scanFile(writeCFFFont(t, cid))
		require.NoError(t, err)
		require.Len(t, faces, 1)
		fromFile, err := faces[0].Subset([]uint16{3, 1})
		require.NoError(t, err)

		c := NewEmptyCollection()
		require.NoError(t, c.AddData(cffSFNT(testCFF(cid), "Synth"), "", 400, false))
		fromMemory, err := c.Match([]string{"Synth"}, 400, false).Subset([]uint16{3, 1})
		require.NoError(t, err)
		assert.Equal(t, fromMemory.Data, fromFile.Data, "cid %v", cid)
	}
}

func TestCFFSubsetOfTruncatedFile(t *testing.T) {
	path := writeCFFFont(t, true)
	faces, err := scanFile(path)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.Chmod(path, 0o600)) })
	tt := faces[0].load()
	require.NotNil(t, tt)
	r, err := openSized(path)
	require.NoError(t, err)
	defer r.close()
	// The file shrinks after it was opened and checked: reading the
	// mapped table faults, which must fail the subset, not the process.
	require.NoError(t, os.Truncate(path, 0))
	_, err = subsetCFF(r, tt.dir, []int{0, 1, 3})
	assert.Error(t, err)
}
