package font

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDedupeDirs(t *testing.T) {
	j := filepath.Join
	in := []string{"/usr/share/fonts", "", "/usr/local/share/fonts", "/usr/share/fonts/", j("/usr/share/fonts", "truetype"), "/opt/fonts", "/usr/local/share/fonts"}
	want := []string{filepath.Clean("/usr/share/fonts"), filepath.Clean("/usr/local/share/fonts"), filepath.Clean("/opt/fonts")}
	assert.Equal(t, want, dedupeDirs(in))
}
