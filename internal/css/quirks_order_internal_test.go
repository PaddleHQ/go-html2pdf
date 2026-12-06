package css

import (
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
)

func TestSetQuirksAfterAdd(t *testing.T) {
	const author = `.Total{color:red} #Main{width:1px} .Outer p{height:2px}`
	c := NewCascade()
	c.Add(Parse(author, Options{}), OriginAuthor)
	c.SetQuirks(true)
	doc := dom.Parse(`<div class=outer><p id=t class=total></p></div><p id=MAIN>`)
	got := c.Compute(findID(t, doc, "t")).strs()
	assert.Equal(t, "red", got["color"], "class")
	assert.Equal(t, "2px", got["height"], "ancestor class")
	assert.Equal(t, "1px", c.Compute(findID(t, doc, "MAIN")).strs()["width"], "id")

	c.SetQuirks(false)
	assert.Empty(t, c.Compute(findID(t, doc, "t")).strs()["color"], "back to standards")
}

// A long class list repeating one name stays linear in quirks mode too.
func TestQuirksLongClassListLinear(t *testing.T) {
	timed := func(quirks bool) time.Duration {
		c := NewCascade()
		c.SetQuirks(quirks)
		c.Add(Parse(`.a{color:red}`, Options{}), OriginAuthor)
		doc := dom.Parse(`<p id=t class="` + strings.Repeat("a ", 100000) + `">`)
		start := time.Now()
		c.Compute(findID(t, doc, "t"))
		return time.Since(start)
	}
	standards, quirks := timed(false), timed(true)
	assert.Less(t, quirks, 20*standards+200*time.Millisecond, "quirks %v, standards %v", quirks, standards)
}
