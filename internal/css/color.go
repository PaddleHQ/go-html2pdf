package css

import (
	"math"
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// Color is an sRGB color with components in 0..1.
type Color struct{ R, G, B, A float64 }

var namedColors = func() map[string]uint32 {
	const table = `aliceblue f0f8ff antiquewhite faebd7 aqua 00ffff aquamarine 7fffd4 azure f0ffff beige f5f5dc
bisque ffe4c4 black 000000 blanchedalmond ffebcd blue 0000ff blueviolet 8a2be2 brown a52a2a burlywood deb887
cadetblue 5f9ea0 chartreuse 7fff00 chocolate d2691e coral ff7f50 cornflowerblue 6495ed cornsilk fff8dc
crimson dc143c cyan 00ffff darkblue 00008b darkcyan 008b8b darkgoldenrod b8860b darkgray a9a9a9
darkgreen 006400 darkgrey a9a9a9 darkkhaki bdb76b darkmagenta 8b008b darkolivegreen 556b2f darkorange ff8c00
darkorchid 9932cc darkred 8b0000 darksalmon e9967a darkseagreen 8fbc8f darkslateblue 483d8b
darkslategray 2f4f4f darkslategrey 2f4f4f darkturquoise 00ced1 darkviolet 9400d3 deeppink ff1493
deepskyblue 00bfff dimgray 696969 dimgrey 696969 dodgerblue 1e90ff firebrick b22222 floralwhite fffaf0
forestgreen 228b22 fuchsia ff00ff gainsboro dcdcdc ghostwhite f8f8ff gold ffd700 goldenrod daa520
gray 808080 grey 808080 green 008000 greenyellow adff2f honeydew f0fff0 hotpink ff69b4 indianred cd5c5c
indigo 4b0082 ivory fffff0 khaki f0e68c lavender e6e6fa lavenderblush fff0f5 lawngreen 7cfc00
lemonchiffon fffacd lightblue add8e6 lightcoral f08080 lightcyan e0ffff lightgoldenrodyellow fafad2
lightgray d3d3d3 lightgreen 90ee90 lightgrey d3d3d3 lightpink ffb6c1 lightsalmon ffa07a
lightseagreen 20b2aa lightskyblue 87cefa lightslategray 778899 lightslategrey 778899 lightsteelblue b0c4de
lightyellow ffffe0 lime 00ff00 limegreen 32cd32 linen faf0e6 magenta ff00ff maroon 800000
mediumaquamarine 66cdaa mediumblue 0000cd mediumorchid ba55d3 mediumpurple 9370db mediumseagreen 3cb371
mediumslateblue 7b68ee mediumspringgreen 00fa9a mediumturquoise 48d1cc mediumvioletred c71585
midnightblue 191970 mintcream f5fffa mistyrose ffe4e1 moccasin ffe4b5 navajowhite ffdead navy 000080
oldlace fdf5e6 olive 808000 olivedrab 6b8e23 orange ffa500 orangered ff4500 orchid da70d6
palegoldenrod eee8aa palegreen 98fb98 paleturquoise afeeee palevioletred db7093 papayawhip ffefd5
peachpuff ffdab9 peru cd853f pink ffc0cb plum dda0dd powderblue b0e0e6 purple 800080 rebeccapurple 663399
red ff0000 rosybrown bc8f8f royalblue 4169e1 saddlebrown 8b4513 salmon fa8072 sandybrown f4a460
seagreen 2e8b57 seashell fff5ee sienna a0522d silver c0c0c0 skyblue 87ceeb slateblue 6a5acd
slategray 708090 slategrey 708090 snow fffafa springgreen 00ff7f steelblue 4682b4 tan d2b48c teal 008080
thistle d8bfd8 tomato ff6347 turquoise 40e0d0 violet ee82ee wheat f5deb3 white ffffff whitesmoke f5f5f5
yellow ffff00 yellowgreen 9acd32`
	f := strings.Fields(table)
	m := make(map[string]uint32, len(f)/2)
	for i := 0; i+1 < len(f); i += 2 {
		v, _ := strconv.ParseUint(f[i+1], 16, 32)
		m[f[i]] = uint32(v)
	}
	return m
}()

// ParseColor parses a CSS color as QtWebKit does: a keyword, #rgb,
// #rrggbb, rgb(), rgba(), hsl() or hsla(). currentColor is left to the
// caller.
func ParseColor(s string) (Color, bool) {
	s = ascii.ToLower(strings.TrimSpace(s))
	if s == "" {
		return Color{}, false
	}
	if s[0] == '#' {
		return parseHexColor(s[1:])
	}
	if s == "transparent" {
		return Color{}, true
	}
	if v, ok := namedColors[s]; ok {
		return Color{float64(v>>16) / 255, float64(v>>8&0xFF) / 255, float64(v&0xFF) / 255, 1}, true
	}
	return parseColorFunc(s)
}

// parseHexColor parses the digits of #rgb or #rrggbb; QtWebKit takes no
// other length.
func parseHexColor(h string) (Color, bool) {
	if len(h) != 3 && len(h) != 6 {
		return Color{}, false
	}
	n, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return Color{}, false
	}
	if len(h) == 3 {
		n = n>>8&0xF*0x110000 | n>>4&0xF*0x1100 | n&0xF*0x11
	}
	return Color{float64(n>>16) / 255, float64(n>>8&0xFF) / 255, float64(n&0xFF) / 255, 1}, true
}

// colorNumber parses a number as QtWebKit does inside a color function:
// an optional sign, digits and an optional fraction, but no exponent. It
// reports whether the number has a fraction.
func colorNumber(a string) (v float64, frac, ok bool) {
	i := 0
	if a != "" && (a[0] == '+' || a[0] == '-') {
		i++
	}
	i, digits := digitsFrom(a, i)
	if i < len(a) && a[i] == '.' {
		frac = true
		var n int
		i, n = digitsFrom(a, i+1)
		digits += n
	}
	if digits == 0 || i != len(a) {
		return 0, false, false
	}
	v, err := strconv.ParseFloat(a, 64)
	return v, frac, err == nil
}

// digitsFrom returns the index past the run of digits starting at a[i],
// and the run's length.
func digitsFrom(a string, i int) (end, n int) {
	end = i
	for end < len(a) && ascii.IsDigit(a[end]) {
		end++
	}
	return end, end - i
}

// colorArgs splits the arguments of a color function at commas, the only
// separator QtWebKit takes, and reports whether none is empty.
func colorArgs(s string) ([]string, bool) {
	args := strings.Split(s, ",")
	for i, a := range args {
		args[i] = strings.TrimFunc(a, ascii.IsSpaceRune)
		if args[i] == "" {
			return nil, false
		}
	}
	return args, true
}

// parseColorFunc parses rgb(), rgba(), hsl() or hsla() with the CSS 2
// syntax QtWebKit takes: rgb() and hsl() have three arguments, rgba()
// and hsla() four.
func parseColorFunc(s string) (Color, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 || s[len(s)-1] != ')' {
		return Color{}, false
	}
	fn := s[:open]
	args, ok := colorArgs(s[open+1 : len(s)-1])
	want := colorArity(fn)
	if !ok || len(args) != want {
		return Color{}, false
	}
	c := Color{A: 1}
	if want == 4 {
		a, _, ok := colorNumber(args[3])
		if !ok {
			return Color{}, false
		}
		c.A = clamp01(a)
	}
	if fn[0] == 'r' {
		c.R, c.G, c.B, ok = rgbArgs(args)
	} else {
		c.R, c.G, c.B, ok = hslArgs(args)
	}
	if !ok {
		return Color{}, false
	}
	return c, true
}

// colorArity returns how many arguments the color function fn takes, or 0
// if fn is not one.
func colorArity(fn string) int {
	switch fn {
	case "rgba", "hsla":
		return 4
	case "rgb", "hsl":
		return 3
	}
	return 0
}

// rgbArgs parses the red, green and blue arguments of rgb(): all whole
// numbers, or all percentages.
func rgbArgs(args []string) (r, g, b float64, ok bool) {
	pct := strings.HasSuffix(args[0], "%")
	var v [3]float64
	for i := range v {
		a, isPct := strings.CutSuffix(args[i], "%")
		x, frac, ok := colorNumber(a)
		if !ok || isPct != pct || frac && !pct {
			return 0, 0, 0, false
		}
		if pct {
			x = x / 100 * 255
		}
		v[i] = clamp01(x / 255)
	}
	return v[0], v[1], v[2], true
}

// hslArgs parses the hue, saturation and lightness arguments of hsl(): a
// number of degrees with no unit, then two percentages.
func hslArgs(args []string) (r, g, b float64, ok bool) {
	h, _, ok1 := colorNumber(args[0])
	sa, sPct := strings.CutSuffix(args[1], "%")
	la, lPct := strings.CutSuffix(args[2], "%")
	sat, _, ok2 := colorNumber(sa)
	l, _, ok3 := colorNumber(la)
	if !ok1 || !ok2 || !ok3 || !sPct || !lPct {
		return 0, 0, 0, false
	}
	r, g, b = hslToRGB(h, clamp01(sat/100), clamp01(l/100))
	return r, g, b, true
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	f := func(n float64) float64 {
		k := math.Mod(n+h/30, 12)
		a := s * min(l, 1-l)
		return l - a*max(-1, min(k-3, 9-k, 1))
	}
	return f(0), f(8), f(4)
}

func clamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
