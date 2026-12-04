package pdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLineCapAndJoin(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(100, 100)
	p.SetLineCap(CapRound)
	p.SetLineCap(CapSquare)
	p.SetLineCap(LineCap(7))
	p.SetLineJoin(JoinBevel)
	p.SetLineJoin(JoinRound)
	p.SetLineJoin(LineJoin(7))
	pp := parsePDF(t, render(t, d))
	got := string(pp.data(t, refOf(t, pp.one(t, "/Type /Page ").dict, "/Contents")))
	assert.Equal(t, "1 0 0 -1 0 100 cm\n1 J\n2 J\n0 J\n2 j\n1 j\n0 j\n", got)
}
