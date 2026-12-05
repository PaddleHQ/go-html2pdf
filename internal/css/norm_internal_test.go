package css

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormValueIdempotent(t *testing.T) {
	for _, v := range []string{`"a\d b"`, `"a\c b"`, "12px/**/serif", `"\a x"`} {
		once := normValue(v, "")
		assert.Equal(t, once, normValue(once, ""), "normValue(%q)", v)
	}
}
