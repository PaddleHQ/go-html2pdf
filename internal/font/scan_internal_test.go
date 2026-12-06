package font

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hostileTTC builds a TrueType collection of n faces whose directories all
// point at the same tables, padded with pad bytes of name and hmtx data.
// Each directory after the first claims a slightly shorter name and hmtx
// table, so no two faces share a (offset, length) pair.
func hostileTTC(t *testing.T, n, pad int) []byte {
	t.Helper()
	sf := testFont(4, "Evil", false, false)
	dir, err := readDir(bytes.NewReader(sf), 0)
	require.NoError(t, err)
	tables := map[string][]byte{}
	for tag, rec := range dir {
		tables[tag] = append([]byte(nil), sf[rec.offset:rec.offset+rec.length]...)
	}
	tables[tagName] = append(tables[tagName], make([]byte, pad)...)
	tables[tagHmtx] = append(tables[tagHmtx], make([]byte, pad)...)
	sf = buildSFNT(tables)

	nt := int(u16(sf, 4))
	dirSize := 12 + 16*nt
	base := 12 + 4*n
	out := make([]byte, base, base+len(sf)+(n-1)*dirSize)
	copy(out, "ttcf")
	put32(out, 4, sigTrueType)
	put32(out, 8, uint32(n))
	put32(out, 12, uint32(base))
	for i := 1; i < n; i++ {
		put32(out, 12+4*i, uint32(base+len(sf)+(i-1)*dirSize))
	}
	for i := range nt {
		put32(sf, 12+16*i+8, u32(sf, 12+16*i+8)+uint32(base))
	}
	out = append(out, sf...)
	for i := 1; i < n; i++ {
		d := append([]byte(nil), sf[:dirSize]...)
		for j := range nt {
			tag := string(d[12+16*j : 12+16*j+4])
			if tag == tagName || tag == tagHmtx {
				put32(d, 12+16*j+12, u32(d, 12+16*j+12)-uint32(4*i))
			}
		}
		out = append(out, d...)
	}
	return out
}

func TestHostileTTCReadsAreBounded(t *testing.T) {
	data := hostileTTC(t, 512, 1<<20)
	path := filepath.Join(t.TempDir(), "evil.ttc")
	require.NoError(t, os.WriteFile(path, data, 0o644))

	faces, err := scanFile(path)
	require.NoError(t, err)
	require.NotEmpty(t, faces)
	for _, f := range faces {
		f.load()
	}
	cache := faces[0].src.cache
	assert.LessOrEqual(t, cache.spent, cacheBudgetFactor*int64(len(data)), "table bytes read")
}

func TestFaceOffsetsDeduplicated(t *testing.T) {
	b := make([]byte, 12+4*4)
	copy(b, "ttcf")
	put32(b, 8, 4)
	for i := range 4 {
		put32(b, 12+4*i, 100)
	}
	offs, err := faceOffsets(bytes.NewReader(b))
	require.NoError(t, err)
	assert.Equal(t, []uint32{100}, offs)
}

func TestSharedTablesReadOnce(t *testing.T) {
	data := testFont(4, "Shared", false, false)
	cache := newTableCache(int64(len(data)))
	r := &cachedReader{ReaderAt: bytes.NewReader(data), cache: cache}
	dir, err := readDir(r, 0)
	require.NoError(t, err)
	a, b := dir.read(r, tagHmtx), dir.read(r, tagHmtx)
	require.NotEmpty(t, a)
	assert.Same(t, &a[0], &b[0])
}

func TestFontFilesFollowsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	store := t.TempDir()
	target := filepath.Join(store, "pkg", "share", "fonts", "truetype")
	require.NoError(t, os.MkdirAll(target, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(target, "a.ttf"), testFont(4, "Linked", false, false), 0o644))

	profile := t.TempDir()
	rootLink := filepath.Join(profile, "p1-fonts")
	require.NoError(t, os.Symlink(filepath.Join(store, "pkg", "share", "fonts"), rootLink))
	p2 := filepath.Join(profile, "p2-fonts")
	require.NoError(t, os.MkdirAll(p2, 0o755))
	require.NoError(t, os.Symlink(target, filepath.Join(p2, "truetype")))

	for _, dir := range []string{target, rootLink, p2} {
		assert.Len(t, fontFiles([]string{dir}), 1, filepath.Base(dir))
		assert.Len(t, scanDirs([]string{dir}).faces, 1, filepath.Base(dir))
	}
}

func TestFontFilesSymlinkLoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.ttf"), testFont(4, "Loop", false, false), 0o644))
	self := filepath.Join(dir, "self")
	require.NoError(t, os.Symlink(dir, self))
	assert.Len(t, fontFiles([]string{dir, self}), 1)
}

// TestAddFileErrorPrefix checks that AddFile's errors name the package once,
// whether the file is missing or is not a font.
func TestAddFileErrorPrefix(t *testing.T) {
	dir := t.TempDir()
	junk, missing := filepath.Join(dir, "junk.ttf"), filepath.Join(dir, "missing.ttf")
	require.NoError(t, os.WriteFile(junk, []byte("not a font"), 0o600))
	for path, want := range map[string]error{junk: errNotSFNT, missing: fs.ErrNotExist} {
		err := NewEmptyCollection().AddFile(path)
		require.ErrorIs(t, err, want)
		assert.Equal(t, 1, strings.Count(err.Error(), "font:"), "%q", err)
	}
}
