package svg

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var parseSeeds = []string{
	``, `<svg`, `<svg/>`, `<svg><`, `<svg width="1e308" height="-0" viewBox="0 0 0 0"/>`,
	`<svg viewBox="0 0 24 24"><path d="M1 1L5 5h3v-2A5 5 0 1 1 9 9zC1 2 3 4 5 6s1 2 3 4Q1 1 2 2t3 3"/></svg>`,
	`<svg><g transform="rotate(45 1 1) scale(2) skewX(1e308)"><rect width="1em" height="50%" rx="2"/></g></svg>`,
	`<svg><svg x="1" width="10" viewBox="0 0 1 1" preserveAspectRatio="xMaxYMin slice"><circle r="1"/></svg></svg>`,
	`<svg><switch><ellipse rx="1" ry="2"/><line x2="5"/></switch><polygon points="1 2 3 4 5"/></svg>`,
	`<svg font-size="2rem" fill="currentColor" opacity="0.5"><rect width="50vw" height="10vh"/></svg>`,
	`<svg><path d="M0 0 A1e160 1e160 30 0 0 10 0 A 1 1 0 1 1 . ."/></svg>`,
}

// FuzzParseBytes checks that no input makes ParseBytes panic.
func FuzzParseBytes(f *testing.F) {
	for _, s := range parseSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		_, _ = ParseBytes(data, testOptions)
	})
}

// TestParseDeepDOM checks the nesting cap on a DOM built by hand, which can
// be deeper than anything the parser produces.
func TestParseDeepDOM(t *testing.T) {
	root := dom.NewElement("svg")
	cur := root
	for range 100000 {
		g := dom.NewElement("g")
		cur.AppendChild(g)
		cur = g
	}
	rect := dom.NewElement("rect")
	rect.Attrs["width"] = "1"
	rect.Attrs["height"] = "1"
	cur.AppendChild(rect)
	im, err := Parse(root, testOptions)
	require.NoError(t, err)
	assert.Nil(t, im.root, "content below the nesting cap was rendered")
}
