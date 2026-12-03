// Package layout turns a styled DOM into a paginated display list.
//
// All lengths are CSS pixels. Vertical positions are continuous document
// coordinates: page k of a paginated layout covers [k*PageHeight,
// (k+1)*PageHeight). Line boxes and other unbreakable boxes are pushed to
// the next page boundary during layout, so the display list can simply be
// sliced per page when painting.
package layout

import (
	"math"
	"strconv"
	"strings"
)

// Color is an RGBA color with components in 0..1.
type Color struct{ R, G, B, A float64 }

func rgb(v uint32) Color {
	return Color{float64(v>>16&255) / 255, float64(v>>8&255) / 255, float64(v&255) / 255, 1}
}

var namedColors = map[string]uint32{
	"aliceblue": 0xf0f8ff, "antiquewhite": 0xfaebd7, "aqua": 0x00ffff, "aquamarine": 0x7fffd4,
	"azure": 0xf0ffff, "beige": 0xf5f5dc, "bisque": 0xffe4c4, "black": 0x000000,
	"blanchedalmond": 0xffebcd, "blue": 0x0000ff, "blueviolet": 0x8a2be2, "brown": 0xa52a2a,
	"burlywood": 0xdeb887, "cadetblue": 0x5f9ea0, "chartreuse": 0x7fff00, "chocolate": 0xd2691e,
	"coral": 0xff7f50, "cornflowerblue": 0x6495ed, "cornsilk": 0xfff8dc, "crimson": 0xdc143c,
	"cyan": 0x00ffff, "darkblue": 0x00008b, "darkcyan": 0x008b8b, "darkgoldenrod": 0xb8860b,
	"darkgray": 0xa9a9a9, "darkgreen": 0x006400, "darkgrey": 0xa9a9a9, "darkkhaki": 0xbdb76b,
	"darkmagenta": 0x8b008b, "darkolivegreen": 0x556b2f, "darkorange": 0xff8c00, "darkorchid": 0x9932cc,
	"darkred": 0x8b0000, "darksalmon": 0xe9967a, "darkseagreen": 0x8fbc8f, "darkslateblue": 0x483d8b,
	"darkslategray": 0x2f4f4f, "darkslategrey": 0x2f4f4f, "darkturquoise": 0x00ced1, "darkviolet": 0x9400d3,
	"deeppink": 0xff1493, "deepskyblue": 0x00bfff, "dimgray": 0x696969, "dimgrey": 0x696969,
	"dodgerblue": 0x1e90ff, "firebrick": 0xb22222, "floralwhite": 0xfffaf0, "forestgreen": 0x228b22,
	"fuchsia": 0xff00ff, "gainsboro": 0xdcdcdc, "ghostwhite": 0xf8f8ff, "gold": 0xffd700,
	"goldenrod": 0xdaa520, "gray": 0x808080, "green": 0x008000, "greenyellow": 0xadff2f,
	"grey": 0x808080, "honeydew": 0xf0fff0, "hotpink": 0xff69b4, "indianred": 0xcd5c5c,
	"indigo": 0x4b0082, "ivory": 0xfffff0, "khaki": 0xf0e68c, "lavender": 0xe6e6fa,
	"lavenderblush": 0xfff0f5, "lawngreen": 0x7cfc00, "lemonchiffon": 0xfffacd, "lightblue": 0xadd8e6,
	"lightcoral": 0xf08080, "lightcyan": 0xe0ffff, "lightgoldenrodyellow": 0xfafad2, "lightgray": 0xd3d3d3,
	"lightgreen": 0x90ee90, "lightgrey": 0xd3d3d3, "lightpink": 0xffb6c1, "lightsalmon": 0xffa07a,
	"lightseagreen": 0x20b2aa, "lightskyblue": 0x87cefa, "lightslategray": 0x778899, "lightslategrey": 0x778899,
	"lightsteelblue": 0xb0c4de, "lightyellow": 0xffffe0, "lime": 0x00ff00, "limegreen": 0x32cd32,
	"linen": 0xfaf0e6, "magenta": 0xff00ff, "maroon": 0x800000, "mediumaquamarine": 0x66cdaa,
	"mediumblue": 0x0000cd, "mediumorchid": 0xba55d3, "mediumpurple": 0x9370db, "mediumseagreen": 0x3cb371,
	"mediumslateblue": 0x7b68ee, "mediumspringgreen": 0x00fa9a, "mediumturquoise": 0x48d1cc, "mediumvioletred": 0xc71585,
	"midnightblue": 0x191970, "mintcream": 0xf5fffa, "mistyrose": 0xffe4e1, "moccasin": 0xffe4b5,
	"navajowhite": 0xffdead, "navy": 0x000080, "oldlace": 0xfdf5e6, "olive": 0x808000,
	"olivedrab": 0x6b8e23, "orange": 0xffa500, "orangered": 0xff4500, "orchid": 0xda70d6,
	"palegoldenrod": 0xeee8aa, "palegreen": 0x98fb98, "paleturquoise": 0xafeeee, "palevioletred": 0xdb7093,
	"papayawhip": 0xffefd5, "peachpuff": 0xffdab9, "peru": 0xcd853f, "pink": 0xffc0cb,
	"plum": 0xdda0dd, "powderblue": 0xb0e0e6, "purple": 0x800080, "rebeccapurple": 0x663399,
	"red": 0xff0000, "rosybrown": 0xbc8f8f, "royalblue": 0x4169e1, "saddlebrown": 0x8b4513,
	"salmon": 0xfa8072, "sandybrown": 0xf4a460, "seagreen": 0x2e8b57, "seashell": 0xfff5ee,
	"sienna": 0xa0522d, "silver": 0xc0c0c0, "skyblue": 0x87ceeb, "slateblue": 0x6a5acd,
	"slategray": 0x708090, "slategrey": 0x708090, "snow": 0xfffafa, "springgreen": 0x00ff7f,
	"steelblue": 0x4682b4, "tan": 0xd2b48c, "teal": 0x008080, "thistle": 0xd8bfd8,
	"tomato": 0xff6347, "turquoise": 0x40e0d0, "violet": 0xee82ee, "wheat": 0xf5deb3,
	"white": 0xffffff, "whitesmoke": 0xf5f5f5, "yellow": 0xffff00, "yellowgreen": 0x9acd32,
}

// ParseColor parses a CSS color value.
func ParseColor(s string) (Color, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s == "":
		return Color{}, false
	case s == "transparent":
		return Color{}, true
	case s[0] == '#':
		return parseHexColor(s[1:])
	case strings.HasSuffix(s, ")"):
		return parseColorFunc(s)
	}
	if v, ok := namedColors[s]; ok {
		return rgb(v), true
	}
	return Color{}, false
}

// parseHexColor parses the digits of a #rgb, #rgba, #rrggbb or #rrggbbaa
// color.
func parseHexColor(h string) (Color, bool) {
	if len(h) == 3 || len(h) == 4 {
		var b strings.Builder
		for _, ch := range h {
			b.WriteRune(ch)
			b.WriteRune(ch)
		}
		h = b.String()
	}
	if len(h) != 6 && len(h) != 8 {
		return Color{}, false
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return Color{}, false
	}
	if len(h) == 8 {
		c := rgb(uint32(v >> 8))
		c.A = float64(v&255) / 255
		return c, true
	}
	return rgb(uint32(v)), true
}

// parseColorFunc parses an rgb(), rgba(), hsl() or hsla() color.
func parseColorFunc(s string) (Color, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 {
		return Color{}, false
	}
	fn := s[:open]
	args := strings.FieldsFunc(s[open+1:len(s)-1], isColorArgSep)
	if len(args) < 3 {
		return Color{}, false
	}
	alpha, ok := colorAlpha(args)
	if !ok {
		return Color{}, false
	}
	return colorFromArgs(fn, args, alpha)
}

func isColorArgSep(r rune) bool { return r == ',' || r == ' ' || r == '/' }

// colorAlpha parses the optional fourth (alpha) argument of a color
// function.
func colorAlpha(args []string) (float64, bool) {
	if len(args) < 4 {
		return 1, true
	}
	return colorNum(args[3], 1)
}

// colorFromArgs builds the color of the color function fn.
func colorFromArgs(fn string, args []string, alpha float64) (Color, bool) {
	switch fn {
	case "rgb", "rgba":
		r, ok1 := colorNum(args[0], 255)
		g, ok2 := colorNum(args[1], 255)
		b, ok3 := colorNum(args[2], 255)
		return Color{r, g, b, alpha}, ok1 && ok2 && ok3
	case "hsl", "hsla":
		h, err := strconv.ParseFloat(strings.TrimSuffix(args[0], "deg"), 64)
		sat, ok2 := colorNum(args[1], 100)
		l, ok3 := colorNum(args[2], 100)
		if err != nil || !ok2 || !ok3 {
			return Color{}, false
		}
		r, g, b := hslToRGB(h, sat, l)
		return Color{r, g, b, alpha}, true
	}
	return Color{}, false
}

// colorNum parses a color function argument: a percentage, or a number
// on the given scale, clamped to 0..1.
func colorNum(a string, scale float64) (float64, bool) {
	pct := strings.HasSuffix(a, "%")
	f, err := strconv.ParseFloat(strings.TrimSuffix(a, "%"), 64)
	if err != nil {
		return 0, false
	}
	if pct {
		return clamp(f/100, 0, 1), true
	}
	return clamp(f/scale, 0, 1), true
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	h = math.Mod(math.Mod(h, 360)+360, 360) / 360
	if s == 0 {
		return l, l, l
	}
	q := l + s - l*s
	if l < 0.5 {
		q = l * (1 + s)
	}
	p := 2*l - q
	f := func(t float64) float64 {
		t = math.Mod(t+1, 1)
		switch {
		case t < 1.0/6:
			return p + (q-p)*6*t
		case t < 0.5:
			return q
		case t < 2.0/3:
			return p + (q-p)*(2.0/3-t)*6
		}
		return p
	}
	return f(h + 1.0/3), f(h), f(h - 1.0/3)
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Unit is the kind of a Length.
type Unit uint8

// The length units.
const (
	UPx   Unit = iota // pixels
	UPct              // percent of the base
	UAuto             // auto
	UNone             // none
)

// Length is a resolved CSS length: pixels, a percentage, auto, none, or the
// result of a math function that still depends on the percentage base.
// It is kept to 16 bytes as every Style holds many.
type Length struct {
	V float64
	U Unit
}

// lenCtx carries what is needed to resolve relative units.
type lenCtx struct{ em, rem, vw, vh float64 }

func splitNum(s string) (f float64, unit string, ok bool) {
	i := numPrefixLen(s)
	if i == 0 {
		return 0, "", false
	}
	f, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, "", false
	}
	return f, s[i:], true
}

// numPrefixLen returns the length of the number at the start of s.
func numPrefixLen(s string) int {
	i := 0
	for i < len(s) && isNumByte(s[i]) {
		i++
	}
	// allow exponent only when followed by a digit ("1e3"), so "1em" stays a unit
	if i < len(s)-1 && s[i] == 'e' && isDigit(s[i+1]) {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
		}
	}
	return i
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isNumByte(b byte) bool { return b == '+' || b == '-' || b == '.' || isDigit(b) }

// parseLength parses a length or percentage (not keywords), including the
// math functions calc(), min(), max() and clamp().
func parseLength(s string, lc lenCtx) (Length, bool) {
	s = strings.TrimSpace(s)
	f, unit, ok := splitNum(s)
	if !ok {
		return Length{}, false
	}
	return unitLength(f, unit, lc)
}

// unitLength resolves f in the given unit ("" is taken as px).
func unitLength(f float64, unit string, lc lenCtx) (Length, bool) {
	switch unit {
	case "px", "":
		return Length{V: f}, true
	case "%":
		return Length{V: f, U: UPct}, true
	}
	if l, ok := absoluteLength(f, unit); ok {
		return l, true
	}
	return relativeLength(f, unit, lc)
}

// absoluteLength resolves f in an absolute unit other than px.
func absoluteLength(f float64, unit string) (Length, bool) {
	switch unit {
	case "pt":
		return Length{V: f * 96 / 72}, true
	case "pc":
		return Length{V: f * 16}, true
	case "in":
		return Length{V: f * 96}, true
	case "cm":
		return Length{V: f * 96 / 2.54}, true
	case "mm":
		return Length{V: f * 96 / 25.4}, true
	case "q":
		return Length{V: f * 96 / 101.6}, true
	}
	return Length{}, false
}

// relativeLength resolves f in a font- or viewport-relative unit.
func relativeLength(f float64, unit string, lc lenCtx) (Length, bool) {
	switch unit {
	case "em":
		return Length{V: f * lc.em}, true
	case "rem":
		return Length{V: f * lc.rem}, true
	case "ex", "ch":
		return Length{V: f * lc.em / 2}, true
	case "vw":
		return Length{V: f * lc.vw / 100}, true
	case "vh":
		return Length{V: f * lc.vh / 100}, true
	case "vmin":
		return Length{V: f * math.Min(lc.vw, lc.vh) / 100}, true
	case "vmax":
		return Length{V: f * math.Max(lc.vw, lc.vh) / 100}, true
	}
	return Length{}, false
}
