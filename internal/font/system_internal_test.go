package font

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSystemFontDirs checks the per-OS search path: every OS has candidate
// directories, they are absolute, and the OS's own location is listed.
func TestSystemFontDirs(t *testing.T) {
	var dirs []string
	for _, d := range systemFontDirs() {
		if d != "" { // empty: no home directory
			dirs = append(dirs, d)
		}
	}
	require.NotEmpty(t, dirs, "no font directories for %s", runtime.GOOS)
	for _, d := range dirs {
		assert.True(t, filepath.IsAbs(d), "font directory %q is not absolute", d)
	}
	want := map[string]string{
		"darwin":  "/System/Library/Fonts",
		"linux":   "/usr/share/fonts",
		"windows": filepath.Join(os.Getenv("WINDIR"), "Fonts"),
	}[runtime.GOOS]
	if runtime.GOOS == "windows" && os.Getenv("WINDIR") == "" {
		want = `C:\Windows\Fonts`
	}
	if want == "" {
		return
	}
	assert.Contains(t, dirs, want, "%s font directories", runtime.GOOS)
}

func TestDedupeDirs(t *testing.T) {
	j := filepath.Join
	in := []string{"/usr/share/fonts", "", "/usr/local/share/fonts", "/usr/share/fonts/", j("/usr/share/fonts", "truetype"), "/opt/fonts", "/usr/local/share/fonts"}
	want := []string{filepath.Clean("/usr/share/fonts"), filepath.Clean("/usr/local/share/fonts"), filepath.Clean("/opt/fonts")}
	assert.Equal(t, want, dedupeDirs(in))
}
