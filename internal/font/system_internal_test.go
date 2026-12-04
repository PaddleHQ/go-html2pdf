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

// TestSystemFontDiscovery checks that scanning the machine's fonts finishes
// without error on every OS and that the result is usable: either a system
// face is found for the generic families, or the standard fonts take over.
func TestSystemFontDiscovery(t *testing.T) {
	set := installedFonts()
	t.Logf("%s: %d system faces in %d families", runtime.GOOS, len(set.faces), len(set.families))
	c := NewCollection()
	for _, fam := range []string{"sans-serif", "serif", "monospace", "Arial", "no such family"} {
		for _, style := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
			f := c.Match([]string{fam}, boldWeight(style[0]), style[1])
			require.NotNil(t, f, "Match(%q, bold=%v, italic=%v)", fam, style[0], style[1])
			assert.Positive(t, f.Advance('A'), "Match(%q): %s has no usable metrics", fam, f.PostScriptName())
			assert.Positive(t, f.Advance(' '), "Match(%q): %s has no usable metrics", fam, f.PostScriptName())
			if len(set.faces) == 0 {
				assert.True(t, f.IsStandard(), "no system fonts, but Match(%q) is not a standard font: %s", fam, f.PostScriptName())
			}
		}
	}
	fb := c.Fallback('A', false, false)
	require.NotNil(t, fb, "no fallback face for 'A'")
	assert.True(t, fb.Has('A'), "no fallback face for 'A'")
	// A rune no font has may have no fallback; asking must not panic.
	c.Fallback(0x10FFFD, false, false)
}
