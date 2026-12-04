package pdf

import (
	"math"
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
	_, page := pp.one(t, "/Type /Page ")
	got := string(pp.data(t, refOf(t, page.dict, "/Contents")))
	assert.Equal(t, "1 0 0 -1 0 100 cm\n1 J\n2 J\n0 J\n2 j\n1 j\n0 j\n", got)
}

func TestClamp01(t *testing.T) {
	for v, want := range map[float64]float64{-1: 0, 0: 0, 0.25: 0.25, 1: 1, 2: 1, math.NaN(): 0, math.Inf(1): 1, math.Inf(-1): 0} {
		assert.InDelta(t, want, Clamp01(v), 0, "Clamp01(%v)", v)
	}
}

func TestTextRenderMode(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(100, 100)
	p.SetTextRenderMode(TextStroke)
	p.SetTextRenderMode(TextInvisible)
	p.SetTextRenderMode(TextRenderMode(9))
	pp := parsePDF(t, render(t, d))
	_, page := pp.one(t, "/Type /Page ")
	got := string(pp.data(t, refOf(t, page.dict, "/Contents")))
	assert.Equal(t, "1 0 0 -1 0 100 cm\n1 Tr\n3 Tr\n0 Tr\n", got)
}
