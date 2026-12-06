package html2pdf

import (
	"encoding/base64"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An added font is used under its own family name.
func TestAddFont(t *testing.T) {
	d := New()
	d.newFonts = font.NewEmptyCollection
	d.AddFont("internal/font/testdata/rich.woff2")
	require.NoError(t, d.Err())
	d.AddHTML(`<p style="font-family: Rich">ABC</p>`)
	it := textItem(t, render(t, d).objs[0], "ABC")
	assert.Equal(t, "Rich-Regular", it.Face.PostScriptName())
}

// A font file that cannot be used is reported when it is added, naming its
// path once, and the conversion fails with the same error.
func TestAddFontFailsEarly(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.ttf")
	for _, c := range []struct {
		path string
		is   error
	}{
		{missing, fs.ErrNotExist},
		{"document.go", nil},
	} {
		d := New()
		d.AddFont(c.path)
		err := d.Err()
		require.Error(t, err, c.path)
		if c.is != nil {
			require.ErrorIs(t, err, c.is)
		}
		assert.Equal(t, 1, strings.Count(err.Error(), c.path), "path not named exactly once: %v", err)
		d.AddHTML("<p>x</p>")
		_, berr := d.Bytes()
		assert.EqualError(t, berr, err.Error())
	}
}

// AddFont reads its file once: the conversion uses the faces it scanned and
// does not parse the file again.
func TestAddFontReadsOnce(t *testing.T) {
	data, err := os.ReadFile("internal/font/testdata/rich.woff2")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "rich.woff2")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	d := New()
	d.newFonts = font.NewEmptyCollection
	d.AddFont(path)
	require.NoError(t, d.Err())
	require.NoError(t, os.WriteFile(path, []byte("not a font"), 0o600))
	d.AddHTML(`<p>x</p>`)
	_, err = d.Bytes()
	assert.NoError(t, err)
}

// An @font-face rule applies to the object that declares it only, as each
// object is a page of its own in wkhtmltopdf.
func TestFontFaceScopedToObject(t *testing.T) {
	data, err := os.ReadFile("internal/font/testdata/rich.woff2")
	require.NoError(t, err)
	d := New()
	d.newFonts = font.NewEmptyCollection
	d.AddHTML(`<style>@font-face { font-family: Web; src: url(data:font/woff2;base64,` +
		base64.StdEncoding.EncodeToString(data) + `) }</style><p style="font-family: Web">first</p>`)
	d.AddHTML(`<p style="font-family: Web">second</p>`)
	r := render(t, d)
	assert.Equal(t, "Rich-Regular", textItem(t, r.objs[0], "first").Face.PostScriptName())
	assert.NotEqual(t, "Rich-Regular", textItem(t, r.objs[1], "second").Face.PostScriptName())
}

// An @font-face rule whose src reaches local() before a usable url is not
// fetched: as in wkhtmltopdf, the family is drawn with the installed family
// of that name, or else with the default sans, not the next family listed.
func TestFontFaceLocalFirst(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.NotFound(w, nil)
	}))
	defer srv.Close()
	d := New()
	d.newFonts = font.NewEmptyCollection
	d.AddFont("internal/font/testdata/rich.woff2")
	require.NoError(t, d.Err())
	d.AddHTML(`<style>
		@font-face { font-family: Rich; src: local(Rich), url(` + srv.URL + `/rich.woff2) }
		@font-face { font-family: Absent; src: local("Absent Regular"), url(` + srv.URL + `/absent.woff2) }
		</style>
		<p style="font-family: Rich, serif">ABC</p>
		<p style="font-family: Absent, serif">absent</p>
		<p style="font-family: sans-serif">default</p>`)
	r := render(t, d)
	assert.Zero(t, requests.Load(), "local-first sources fetched")
	assert.Equal(t, "Rich-Regular", textItem(t, r.objs[0], "ABC").Face.PostScriptName())
	assert.Equal(t, textItem(t, r.objs[0], "default").Face, textItem(t, r.objs[0], "absent").Face)
}
