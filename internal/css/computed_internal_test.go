package css

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestComputedAccessors(t *testing.T) {
	t.Parallel()
	c := NewComputed(map[string]string{"color": "red", "--x": "1px"})
	v, ok := c.Get("color")
	assert.Equal(t, "red", v)
	assert.True(t, ok)
	assert.True(t, c.Has("--x"))
	assert.False(t, c.Has("margin-top"))
	assert.Equal(t, map[string]string{"color": "red", "--x": "1px"}, maps.Collect(c.All()))
	assert.Nil(t, c.Pending("color"))

	var none *Computed
	_, ok = none.Get("color")
	assert.False(t, ok, "nil Get")
	assert.False(t, none.Has("color"), "nil Has")
	assert.Empty(t, maps.Collect(none.All()), "nil All")
	assert.Nil(t, none.Pending("color"), "nil Pending")
	_, ok = none.Resolve("color", nil)
	assert.False(t, ok, "nil Resolve")
}
