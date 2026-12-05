package golden_test

import (
	"math"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/golden"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"

	"github.com/stretchr/testify/assert"
)

func TestNum(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "0"},
		{-0.004, "0"},
		{1, "1"},
		{1.006, "1.01"},
		{12.3456, "12.35"},
		{-2.5, "-2.5"},
		{100, "100"},
		{0.1 + 0.2, "0.3"},
	} {
		assert.Equal(t, tc.want, golden.Num(tc.in), "Num(%v)", tc.in)
	}
}

func TestPaginateDump(t *testing.T) {
	res := &layout.Result{Height: 150, Items: []layout.Item{
		{Kind: layout.IRect, Y: 10, W: 20, H: 120, Color: layout.Color{R: 1, A: 1}},
		{Kind: layout.IText, X: 5, Y: 110, W: 30, H: 12, Base: 120, Size: 10, Color: layout.Color{A: 0.5}, Text: "hi"},
	}}
	want := `# header
page 1
  rect x=0 y=10 w=20 h=120 color=#ff0000
page 2
  rect x=0 y=10 w=20 h=120 color=#ff0000
  text x=5 y=110 w=30 h=12 base=120 size=10 color=#00000080 "hi"
`
	assert.Equal(t, want, golden.Dump("# header\n", golden.Paginate(res, 100)))
	assert.Len(t, golden.Paginate(res, 0), 1, "page height 0 is one page")
}
