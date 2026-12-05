package html2pdf

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each object keeps its computed styles only while it is laid out, so a
// conversion of many objects holds one object's styles at a time.
func TestStyleCachePerObject(t *testing.T) {
	dir := t.TempDir()
	footer := filepath.Join(dir, "footer.html")
	require.NoError(t, os.WriteFile(footer, []byte(`<p class="page"></p>`), 0o600))
	d := New()
	for range 3 {
		d.AddHTML(`<table><tr><td>a</td><td>b</td></tr></table>`, FooterHTML(footer), EnableLocalFileAccess(true))
	}
	r := render(t, d)
	require.Len(t, r.objs, 3)
	seen := map[any]bool{}
	for i, st := range r.objs {
		assert.Nil(t, st.styles, "object %d kept its styles after slicing", i)
		require.NotNil(t, st.footer)
		require.NotNil(t, st.footer.styles, "object %d footer", i)
		assert.False(t, seen[st.footer.styles], "object %d shares a footer cache", i)
		seen[st.footer.styles] = true
	}
}
