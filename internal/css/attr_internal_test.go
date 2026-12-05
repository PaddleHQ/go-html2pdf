package css

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An attribute name must start like an identifier, or WebKit drops the rule.
func TestAttributeNameIsIdentifier(t *testing.T) {
	for _, s := range []string{"[2]", "[-]", "[2x=y]", "[ 9 ]"} {
		_, ok := parseSelector(s)
		assert.False(t, ok, "%q should be invalid", s)
	}
	for _, s := range []string{"[data-x]", "[-x]", "[_a=b]", `[\32 ]`} {
		_, ok := parseSelector(s)
		assert.True(t, ok, "%q should be valid", s)
	}
}
