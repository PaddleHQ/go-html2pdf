package html2pdf

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFileURLRoundTrip checks file URL <-> path conversion, including
// Windows drive letters and UNC paths, on the paths of the running OS.
func TestFileURLRoundTrip(t *testing.T) {
	type tc struct {
		name string
		path string // native path
		want string // expected URL; "" to check only the round trip
	}
	var cases []tc
	if runtime.GOOS == "windows" {
		cases = []tc{
			{"drive", `C:\Users\me\page.html`, "file:///C:/Users/me/page.html"},
			{"drive lower case", `d:\docs\a.html`, "file:///d:/docs/a.html"},
			{"drive root", `C:\`, "file:///C:/"},
			{"spaces and hash", `C:\My Files\a#b.html`, "file:///C:/My%20Files/a%23b.html"},
			{"unicode", `C:\données\é.html`, ""},
			{"unc", `\\server\share\dir\f.html`, ""},
			{"long path prefix free", `C:\a\b\..\c.html`, ""},
		}
	} else {
		cases = []tc{
			{"absolute", "/tmp/page.html", "file:///tmp/page.html"},
			{"root", "/", "file:///"},
			{"spaces and hash", "/tmp/My Files/a#b.html", "file:///tmp/My%20Files/a%23b.html"},
			{"percent and question mark", "/tmp/100%/what?.html", "file:///tmp/100%25/what%3F.html"},
			{"unicode", "/tmp/données/é.html", ""},
			{"double slash", "//server/share/f.html", ""},
			{"backslash is a file name character", `/tmp/a\b.html`, "file:///tmp/a%5Cb.html"},
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := fileURL(c.path)
			if c.want != "" {
				assert.Equal(t, c.want, u, "fileURL(%q)", c.path)
			}
			assert.True(t, isURL(u), "isURL(%q)", u)
			parsed, err := url.Parse(u)
			require.NoError(t, err, "url.Parse(%q)", u)
			assert.Equal(t, c.path, filePath(parsed), "filePath(%q)", u)
		})
	}

	// A drive-letter URL maps to a drive path whatever the host OS, and
	// uses the OS separator.
	for _, in := range []struct{ url, want string }{
		{"file:///C:/Users/me/x.html", filepath.FromSlash("C:/Users/me/x.html")},
		{"file:///c:/x%20y.html", filepath.FromSlash("c:/x y.html")},
	} {
		u, err := url.Parse(in.url)
		require.NoError(t, err)
		assert.Equal(t, in.want, filePath(u), "filePath(%q)", in.url)
	}
}

// TestInputURL checks that inputs given as native absolute paths become file
// URLs that point back at the same file, and that URLs and Windows paths are
// told apart.
func TestInputURL(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"page.html", "with space.html", "ünï.html"} {
		p := filepath.Join(dir, name)
		u := inputURL(p)
		assert.True(t, strings.HasPrefix(u, "file:///"), "inputURL(%q) = %q, want a file:/// URL", p, u)
		parsed, err := url.Parse(u)
		require.NoError(t, err)
		assert.Equal(t, p, filePath(parsed), "inputURL(%q) = %q", p, u)
	}
	// A relative input is resolved against the working directory.
	abs, _ := filepath.Abs(filepath.Join("testdata", "layout", "lists.html"))
	parsed, _ := url.Parse(inputURL(filepath.Join("testdata", "layout", "lists.html")))
	assert.Equal(t, abs, filePath(parsed), "relative input")
	for in, want := range map[string]bool{
		"http://example.com/": true, "https://example.com": true, "file:///tmp/x": true, "data:text/html,x": true,
		`C:\dir\file.html`: false, "C:/dir/file.html": false, "page.html": false, "ftp://host/x": false,
		"relative/dir/file.html": false,
	} {
		assert.Equal(t, want, isURL(in), "isURL(%q)", in)
	}
}

// TestAllowDirectoryCheck checks the --allow folder test with the separators
// and case rules of the running OS: only the folder itself and files below it
// qualify, not siblings that merely share a name prefix.
func TestAllowDirectoryCheck(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "assets")
	for _, d := range []string{allowed, filepath.Join(allowed, "img"), filepath.Join(root, "assets-private"), filepath.Join(root, "other")} {
		require.NoError(t, os.MkdirAll(d, 0o755))
	}
	sep := string(filepath.Separator)
	newLoader := func(allow ...string) *loader {
		return &loader{local: true, opts: &pageOptions{Allow: allow}}
	}
	cases := []struct {
		name  string
		allow []string
		path  string
		want  bool
	}{
		{"the folder itself", []string{allowed}, allowed, true},
		{"file inside", []string{allowed}, filepath.Join(allowed, "a.png"), true},
		{"file in subfolder", []string{allowed}, filepath.Join(allowed, "img", "a.png"), true},
		{"trailing separator in Allow", []string{allowed + sep}, filepath.Join(allowed, "a.png"), true},
		{"sibling sharing the prefix", []string{allowed}, filepath.Join(root, "assets-private", "a.png"), false},
		{"sibling folder", []string{allowed}, filepath.Join(root, "other", "a.png"), false},
		{"parent", []string{allowed}, filepath.Join(root, "a.png"), false},
		{"dot-dot escape", []string{allowed}, filepath.Join(allowed, "..", "other", "a.png"), false},
		{"dot-dot staying inside", []string{allowed}, filepath.Join(allowed, "img", "..", "a.png"), true},
		{"unclean Allow", []string{filepath.Join(allowed, "img", "..")}, filepath.Join(allowed, "a.png"), true},
		{"several folders", []string{filepath.Join(root, "other"), allowed}, filepath.Join(allowed, "a.png"), true},
		{"no folders", nil, filepath.Join(allowed, "a.png"), false},
	}
	if runtime.GOOS == "windows" {
		upper := strings.ToUpper(allowed)
		cases = append(cases, []struct {
			name  string
			allow []string
			path  string
			want  bool
		}{
			{"Windows paths ignore case", []string{upper}, filepath.Join(allowed, "a.png"), true},
			{"forward slashes in Allow", []string{filepath.ToSlash(allowed)}, filepath.Join(allowed, "a.png"), true},
			{"forward slashes in path", []string{allowed}, filepath.ToSlash(filepath.Join(allowed, "a.png")), true},
			{"other drive", []string{allowed}, `Z:\assets\a.png`, false},
		}...)
	}
	for _, c := range cases {
		assert.Equal(t, c.want, newLoader(c.allow...).localAllowed(c.path), "%s: localAllowed(%q) with Allow %q", c.name, c.path, c.allow)
	}

	// Not local, or everything enabled.
	assert.False(t, (&loader{opts: &pageOptions{Allow: []string{allowed}}}).localAllowed(filepath.Join(allowed, "a.png")), "allowed although the document is not local")
	assert.True(t, (&loader{local: true, opts: &pageOptions{EnableLocalFileAccess: true}}).localAllowed(filepath.Join(root, "x")), "EnableLocalFileAccess does not allow everything")
}

// TestAllowInFileSystem checks Allow with a FileSystem, where folders are
// slash-separated names whatever the OS.
func TestAllowInFileSystem(t *testing.T) {
	l := &loader{local: true, opts: &pageOptions{
		FS:    fstest.MapFS{"assets/a.png": {}},
		Allow: []string{"assets", filepath.FromSlash("deep/er")},
	}}
	for path, want := range map[string]bool{
		"/assets/a.png": true, "/assets": true, "/assets-x/a.png": false, "/other/a.png": false,
		"/deep/er/a.png": true, "/deep/a.png": false, "/assets/../other/a.png": false,
	} {
		assert.Equal(t, want, l.localAllowed(path), "localAllowed(%q)", path)
	}
}

// TestLocalDocumentRoundTrip loads a local page with a relative image through
// its native path and through an explicit file URL.
func TestLocalDocumentRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "my docs")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	writePNG(t, filepath.Join(sub, "i.png"), 40, 20)
	page := filepath.Join(sub, "p.html")
	require.NoError(t, os.WriteFile(page, []byte(`<img src="i.png">`), 0o644))
	for name, input := range map[string]string{"native path": page, "file URL": fileURL(page)} {
		d := New()
		d.AddPage(input, Allow(sub))
		assert.True(t, hasImage(render(t, d).objs[0]), "%s: relative image not loaded", name)
	}
}
