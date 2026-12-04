package css

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseColor(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Color
		ok   bool
	}{
		{"red", Color{1, 0, 0, 1}, true},
		{" RebeccaPurple ", Color{0x66 / 255.0, 0x33 / 255.0, 0x99 / 255.0, 1}, true},
		{"#f00", Color{1, 0, 0, 1}, true},
		{"#F008", Color{1, 0, 0, 0x88 / 255.0}, true},
		{"#00ff00", Color{0, 1, 0, 1}, true},
		{"#0000ff80", Color{0, 0, 1, 0x80 / 255.0}, true},
		{"rgb(255, 0, 0)", Color{1, 0, 0, 1}, true},
		{"rgb(100%,0%,50%)", Color{1, 0, 0.5, 1}, true},
		{"rgb(300 -5 0)", Color{1, 0, 0, 1}, true},
		{"rgba(0,0,255,.5)", Color{0, 0, 1, 0.5}, true},
		{"rgb(0 0 255 / 50%)", Color{0, 0, 1, 0.5}, true},
		{"hsl(120, 100%, 50%)", Color{0, 1, 0, 1}, true},
		{"hsl(240deg 100% 50%)", Color{0, 0, 1, 1}, true},
		{"hsla(0,100%,50%,0.25)", Color{1, 0, 0, 0.25}, true},
		{"hsl(0, 0%, 50%)", Color{0.5, 0.5, 0.5, 1}, true},
		{"transparent", Color{}, true},
		{"rgb(255\r0\f0)", Color{1, 0, 0, 1}, true},
		{"rgb(2.55E2,0,0)", Color{1, 0, 0, 1}, true},
		{"rgb(0x10,0,0)", Color{}, false},
		{"", Color{}, false},
		{"#ff", Color{}, false},
		{"#ggg", Color{}, false},
		{"rgb(1,2)", Color{}, false},
		{"rgb(a,b,c)", Color{}, false},
		{"hsl(0,1,1)", Color{}, false},
		{"hsl(50%, 100%, 50%)", Color{}, false},
		{"hsl(1e308%, 100%, 50%)", Color{}, false},
		{"rgb(1e999, 0, 0)", Color{}, false},
		{"notacolor", Color{}, false},
		{"rgb(1,2,3", Color{}, false},
	} {
		got, ok := ParseColor(tc.in)
		assert.Equal(t, tc.ok, ok, "ParseColor(%q) ok", tc.in)
		assert.InDelta(t, tc.want.R, got.R, 1e-6, "ParseColor(%q) R", tc.in)
		assert.InDelta(t, tc.want.G, got.G, 1e-6, "ParseColor(%q) G", tc.in)
		assert.InDelta(t, tc.want.B, got.B, 1e-6, "ParseColor(%q) B", tc.in)
		assert.InDelta(t, tc.want.A, got.A, 1e-6, "ParseColor(%q) A", tc.in)
	}
	assert.Len(t, namedColors, 148, "named colors")
}

func TestParseColorFinite(t *testing.T) {
	for _, in := range []string{
		"hsl(1e308, 100%, 50%)",
		"hsl(-1e308deg, 100%, 50%)",
		"rgb(1e308%, 1e308%, 1e308%)",
		"hsl(0, 1e308%, 1e308%)",
		"rgba(0, 0, 0, 1e308%)",
	} {
		c, ok := ParseColor(in)
		if !ok {
			continue
		}
		for _, v := range []float64{c.R, c.G, c.B, c.A} {
			assert.False(t, math.IsNaN(v) || math.IsInf(v, 0), "ParseColor(%q) = %v", in, c)
		}
	}
}
