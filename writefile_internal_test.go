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
	d := New()
	d.now = func() time.Time { return time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC) }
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
	assert.True(t, volatilePDF.ReplaceAllString(string(got), "") == volatilePDF.ReplaceAllString(string(want), ""), "WriteFile output differs from Bytes")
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
