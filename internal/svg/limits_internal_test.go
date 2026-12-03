package svg

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A <use> fan-out over a long path or text is cut off by the work budget:
// before it, ten levels of ten-way <use> over a 10,000-segment path made
// billions of segments.
func TestUseFanOutWorkBudget(t *testing.T) {
	old := maxWork
	maxWork = 200000
	t.Cleanup(func() { maxWork = old })
	for _, leaf := range []string{
		"<path id=a0 d='M0 0" + strings.Repeat(" L1 1", 10000) + "'/>",
	} {
		var sb strings.Builder
		sb.WriteString("<svg width=10 height=10><defs>" + leaf)
		for i := 1; i <= 10; i++ {
			fmt.Fprintf(&sb, "<g id=a%d>%s</g>", i, strings.Repeat(fmt.Sprintf("<use href='#a%d'/>", i-1), 10))
		}
		sb.WriteString("</defs><use href='#a10'/></svg>")
		start := time.Now()
		im, err := ParseBytes([]byte(sb.String()), Options{})
		require.NoError(t, err)
		assert.LessOrEqual(t, im.Work(), maxWork+20000, "work, want at most about %d", maxWork)
		assert.LessOrEqual(t, time.Since(start), 10*time.Second, "parse took too long")
	}
}

// A <use> fan-out over children that draw nothing is charged for every
// element it walks, not only for the render nodes it makes.
func TestUseFanOutInvisibleChildrenWorkBudget(t *testing.T) {
	old := maxWork
	maxWork = 200000
	t.Cleanup(func() { maxWork = old })
	var sb strings.Builder
	sb.WriteString("<svg width=10 height=10><defs><g id=a0>" + strings.Repeat("<q/>", 2000) + "<rect width=1 height=1/></g>")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&sb, "<g id=a%d><use href='#a%d'/><use href='#a%d'/></g>", i, i-1, i-1)
	}
	sb.WriteString("</defs><use href='#a20'/></svg>")
	im, err := ParseBytes([]byte(sb.String()), Options{})
	require.NoError(t, err)
	assert.LessOrEqual(t, im.Work(), maxWork+20000, "work, want at most about %d", maxWork)
}
