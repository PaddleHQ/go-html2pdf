package css

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		{"#F00", Color{1, 0, 0, 1}, true},
		{"#00ff00", Color{0, 1, 0, 1}, true},
		{"#0000ff80", Color{}, false},
		{"#F008", Color{}, false},
		{"rgb(255, 0, 0)", Color{1, 0, 0, 1}, true},
		{"rgb(100%,0%,50%)", Color{1, 0, 0.5, 1}, true},
		{"rgb(300, -5, +0)", Color{1, 0, 0, 1}, true},
		{"rgb(300 -5 0)", Color{}, false},
		{"rgba(0,0,255,.5)", Color{0, 0, 1, 0.5}, true},
		{"RGBA( 0 , 0 , 255 , 2 )", Color{0, 0, 1, 1}, true},
		{"rgb(0 0 255 / 50%)", Color{}, false},
		{"rgba(0,0,255,50%)", Color{}, false},
		{"rgb(255,,0,0)", Color{}, false},
		{"rgb(255,0,0,)", Color{}, false},
		{"rgb(255,0,0,1)", Color{}, false},
		{"rgba(255,0,0)", Color{}, false},
		{"rgb(100%,0,0)", Color{}, false},
		{"rgb(255.5,0,0)", Color{}, false},
		{"rgb(50.5%,0%,0%)", Color{0.505, 0, 0, 1}, true},
		{"hsl(120, 100%, 50%)", Color{0, 1, 0, 1}, true},
		{"hsl(240deg 100% 50%)", Color{}, false},
		{"hsl(240deg,100%,50%)", Color{}, false},
		{"hsl(0,100%,50%,0.5)", Color{}, false},
		{"hsl(0.5,100%,50%)", Color{1, 0.0083333, 0, 1}, true},
		{"hsla(0,100%,50%,0.25)", Color{1, 0, 0, 0.25}, true},
		{"hsl(0, 0%, 50%)", Color{0.5, 0.5, 0.5, 1}, true},
		{"transparent", Color{}, true},
		{"rgb(255,\r0\f,0)", Color{1, 0, 0, 1}, true},
		{"rgb(2.55E2,0,0)", Color{}, false},
		{"rgb(1e2,0,0)", Color{}, false},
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

// An invalid color declaration is dropped, so the valid one before it
// stays in force, as in QtWebKit.
func TestInvalidColorDropped(t *testing.T) {
	tests := []struct{ in, want string }{
		{"color: red; color: notacolor", "color:red"},
		{"color: red; color: oklch(60% .2 30)", "color:red"},
		{"color: red; color: color-mix(in srgb, red, blue)", "color:red"},
		{"color: red; color: #12345", "color:red"},
		{"background-color: red; background-color: 12px", "background-color:red"},
		{"border-left-color: red; border-left-color: auto", "border-left-color:red"},
		{"color: red; color: currentColor", "color:currentcolor"},
		{"color: red; color: ButtonText", "color:buttontext"},
		{"color: red; color: -webkit-link", "color:-webkit-link"},
		{"color: red; color: rgba(0, 0, 0, .5)", "color:rgba(0, 0, 0, .5)"},
		{"color: red; color: inherit", "color:inherit"},
	}
	for _, tt := range tests {
		ds := ParseDeclarations(tt.in, "")
		require.NotEmpty(t, ds, tt.in)
		last := ds[len(ds)-1]
		assert.Equal(t, tt.want, last.Name+":"+last.Value.s, tt.in)
	}
	got := ParseDeclarations("border: 1px solid red; border: 2px solid notacolor", "")
	for _, d := range got {
		if d.Name == "border-top-width" {
			assert.Equal(t, "1px", d.Value.s, "an invalid color drops the whole border shorthand")
		}
	}
}
