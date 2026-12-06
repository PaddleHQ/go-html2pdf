package css

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPageIgnoresVar(t *testing.T) {
	c := NewCascade()
	c.Add(Parse(`:root{--m:2cm} @page{margin:1cm} @page{margin:var(--m); size:var(--s)}`, Options{}), OriginAuthor)
	got := c.Page()
	assert.Equal(t, "1cm", got["margin-top"])
	assert.NotContains(t, got, "size")
}
