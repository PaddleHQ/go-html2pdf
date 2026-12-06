package svg

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Finding a character's paragraph is a search, not a scan, so many
// paragraph separators in right-to-left text stay linear.
func TestManyBidiParagraphsLinear(t *testing.T) {
	src := func(n int) string {
		return `<svg width="100" height="100"><text xml:space="preserve">` +
			strings.Repeat(" ", n) + "א</text></svg>"
	}
	small := fastestParse(t, src(20000))
	large := fastestParse(t, src(80000))
	assert.Less(t, large, 8*small+50*time.Millisecond, "80,000 paragraphs %v, 20,000 %v", large, small)
}
