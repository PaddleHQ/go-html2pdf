//go:build unix

package html2pdf

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A named pipe referenced by a document is refused instead of blocking the
// conversion until a writer appears.
func TestLocalNamedPipeRefused(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "img.png")
	require.NoError(t, syscall.Mkfifo(pipe, 0o600))
	for name, opts := range map[string]*pageOptions{
		"Allow":                 {Allow: []string{dir}},
		"EnableLocalFileAccess": {EnableLocalFileAccess: true},
		"FileSystem":            {FS: os.DirFS(dir), EnableLocalFileAccess: true},
	} {
		l, err := newLoader(t.Context(), &globalOptions{}, opts, nil)
		require.NoError(t, err)
		l.local = true
		done := make(chan *resource, 1)
		target := pipe
		if opts.FS != nil {
			target = "/img.png"
		}
		go func() { done <- l.fetch(fileURL(target), false) }()
		select {
		case r := <-done:
			assert.ErrorIs(t, r.err, errNotRegular, name)
		case <-time.After(5 * time.Second):
			w, err := os.OpenFile(pipe, os.O_WRONLY, 0) // release the blocked reader
			require.NoError(t, err)
			require.NoError(t, w.Close())
			t.Fatalf("%s: the fetch of a named pipe blocked", name)
		}
	}
}
