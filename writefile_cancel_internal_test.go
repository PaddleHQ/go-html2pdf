package html2pdf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWriteFileCanceledAfterWrite checks that a conversion canceled while
// the PDF is being written removes its temporary file and leaves the file
// it would replace as it was.
func TestWriteFileCanceledAfterWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.pdf")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sawTmp := false
	d := New(NoPDFCompression(true), panicHook(func(stage string) {
		if stage != "write" || ctx.Err() != nil {
			return
		}
		tmp, err := filepath.Glob(filepath.Join(dir, ".out.pdf.*.tmp"))
		require.NoError(t, err)
		sawTmp = len(tmp) == 1
		cancel()
	}))
	d.AddHTML(strings.Repeat("<p>"+strings.Repeat("Lorem ipsum dolor sit amet. ", 40)+"</p>", 100))
	require.ErrorIs(t, d.WriteFileContext(ctx, path), context.Canceled)
	assert.True(t, sawTmp, "the temporary file existed once output had started")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "old", string(data), "file after a canceled conversion")
	onlyFile(t, dir)
}
