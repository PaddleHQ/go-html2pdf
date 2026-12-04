package css_test

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/require"
)

// findID returns the element of doc with the given id, failing the test
// when there is none.
func findID(t *testing.T, doc *dom.Node, id string) *dom.Node {
	t.Helper()
	var found *dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if found == nil && n.Type == dom.ElementNode && n.Attr("id") == id {
			found = n
		}
		return found == nil
	})
	require.NotNil(t, found, "no element with id %q", id)
	return found
}
