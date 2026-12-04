package html2pdf

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestDoc() *Document {
	d := New(Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)))
	d.AddHTML("<h1>Hello</h1><p>world</p>")
	return d
}

func onlyFile(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	require.NoError(t, err)
	if len(ents) != 1 {
		names := make([]string, 0, len(ents))
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %v, want only the PDF", names)
	}
}

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.pdf")
	want, err := newTestDoc().Bytes()
	require.NoError(t, err)
	require.NoError(t, newTestDoc().WriteFile(path))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, got, "WriteFile output differs from Bytes")
	onlyFile(t, dir)

	// The mode is that of os.WriteFile(…, 0o644), umask included.
	ref := filepath.Join(t.TempDir(), "ref")
	require.NoError(t, os.WriteFile(ref, nil, 0o644))
	refInfo, _ := os.Stat(ref)
	info, _ := os.Stat(path)
	assert.Equal(t, refInfo.Mode(), info.Mode(), "mode")

	// Replacing an existing file keeps its permissions.
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Chmod(path, 0o600))
		require.NoError(t, newTestDoc().WriteFileContext(t.Context(), path))
		info, _ := os.Stat(path)
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), "mode after replacing")
		onlyFile(t, dir)
	}
}

func TestWriteFileErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.pdf")

	// A failed conversion leaves an existing file alone and no temporary
	// file behind.
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
	require.Error(t, New().WriteFile(path), "empty document converted")
	data, _ := os.ReadFile(path)
	assert.Equal(t, "old", string(data), "file content")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d := New()
	d.AddPage("http://127.0.0.1:1/")
	assert.ErrorIs(t, d.WriteFileContext(ctx, path), context.Canceled)
	onlyFile(t, dir)

	// A missing directory gives the error os.WriteFile gives.
	missing := filepath.Join(dir, "nope", "out.pdf")
	err := newTestDoc().WriteFile(missing)
	var pe *fs.PathError
	if assert.ErrorAs(t, err, &pe, "want a *fs.PathError") {
		assert.Equal(t, missing, pe.Path)
	}
	assert.ErrorIs(t, err, fs.ErrNotExist)

	if runtime.GOOS == "windows" {
		return
	}
	// Special files are written in place.
	assert.NoError(t, newTestDoc().WriteFile(os.DevNull), "writing %s", os.DevNull)
	// A read-only file is not replaced.
	if os.Geteuid() != 0 {
		require.NoError(t, os.Chmod(path, 0o444))
		assert.ErrorIs(t, newTestDoc().WriteFile(path), fs.ErrPermission, "want a permission error")
		data, _ := os.ReadFile(path)
		assert.Equal(t, []byte("old"), data, "read-only file changed")
		onlyFile(t, dir)
	}
}

// A conversion that fails after output has started leaves the file as it
// was, through a symbolic link and where the file must be written in place.
func TestWriteFileFailsCleanly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links and directory permissions")
	}
	want, err := newTestDoc().Bytes()
	require.NoError(t, err)
	failing := func() *Document {
		d := New(panicHook(func(stage string) {
			if stage == "write" {
				panic("injected after a write")
			}
		}))
		d.AddHTML("<p>x</p>")
		return d
	}
	check := func(path, want string, msg string) {
		t.Helper()
		data, err := os.ReadFile(path)
		require.NoError(t, err, msg)
		assert.Equal(t, want, string(data), msg)
	}

	// A symbolic link stays one; its target is replaced.
	dir, other := t.TempDir(), t.TempDir()
	target := filepath.Join(other, "real.pdf")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o644))
	link := filepath.Join(dir, "link.pdf")
	require.NoError(t, os.Symlink(target, link))
	require.Error(t, failing().WriteFile(link))
	check(target, "old", "target after a failed conversion")
	onlyFile(t, other)
	require.NoError(t, newTestDoc().WriteFile(link))
	check(target, string(want), "target")
	fi, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, fi.Mode()&fs.ModeSymlink, "link replaced by a file")
	onlyFile(t, other)

	// In a directory that takes no new file the file is written in place,
	// only once the conversion has succeeded.
	if os.Geteuid() == 0 {
		return
	}
	ro := t.TempDir()
	path := filepath.Join(ro, "out.pdf")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
	require.NoError(t, os.Chmod(ro, 0o555))
	t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })
	require.Error(t, failing().WriteFile(path))
	check(path, "old", "file written in place after a failed conversion")
	require.NoError(t, newTestDoc().WriteFile(path))
	check(path, string(want), "file written in place")
}

// Writing through a dangling symbolic link creates its target and keeps the
// link, as os.WriteFile does; so does a chain of links.
func TestWriteFileDanglingLink(t *testing.T) {
	dir := t.TempDir()
	link, mid := filepath.Join(dir, "out.pdf"), filepath.Join(dir, "mid.pdf")
	if err := os.Symlink("mid.pdf", link); err != nil {
		t.Skip("cannot create symbolic links:", err)
	}
	require.NoError(t, os.Symlink(filepath.Join(dir, "sub", "..", "target.pdf"), mid))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o755))
	require.NoError(t, newTestDoc().WriteFile(link))
	fi, err := os.Lstat(link)
	require.NoError(t, err)
	assert.Equal(t, fs.ModeSymlink, fi.Mode().Type(), "the link stays a link")
	data, err := os.ReadFile(filepath.Join(dir, "target.pdf"))
	require.NoError(t, err)
	assert.Equal(t, "%PDF-", string(data[:5]))
}
