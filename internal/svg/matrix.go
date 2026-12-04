package svg

import (
	"math"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// finite reports whether every entry of m is a finite number.
func finite(m pdf.Matrix) bool {
	for _, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// similarity reports whether m scales uniformly (possibly with rotation or
// reflection), and by how much. Strokes keep their shape under such a
// transform, so they can be drawn with a scaled line width.
func similarity(m pdf.Matrix) (scale float64, ok bool) {
	sx := math.Hypot(m[0], m[1])
	sy := math.Hypot(m[2], m[3])
	tol := 1e-6 * math.Max(sx, sy)
	if math.Abs(sx-sy) > tol || math.Abs(m[0]*m[2]+m[1]*m[3]) > tol*math.Max(sx, sy) {
		return 0, false
	}
	return sx, true
}

func translate(x, y float64) pdf.Matrix { return pdf.Matrix{1, 0, 0, 1, x, y} }

func rotate(deg float64) pdf.Matrix {
	s, c := math.Sincos(deg * math.Pi / 180)
	return pdf.Matrix{c, s, -s, c, 0, 0}
}

// maxTransforms bounds the number of functions in one transform list.
const maxTransforms = 256

// parseTransform parses an SVG transform list, also accepting the CSS
// unit spelling. Parsing stops at the first malformed function; ok is false
// when a non-empty value yields nothing.
func parseTransform(s string) (m pdf.Matrix, ok bool) {
	m = pdf.Identity
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, keywordNone) {
		return m, true
	}
	for n := 0; s != "" && n < maxTransforms; n++ {
		name, args, rest, good := nextTransform(s)
		if !good {
			break
		}
		s = rest
		t, valid := transformFunc(name, args)
		if !valid {
			return m, ok
		}
		// The rightmost function is applied to the geometry first.
		m = t.Mul(m)
		ok = true
	}
	if !finite(m) {
		return pdf.Identity, false
	}
	return m, ok
}

// nextTransform splits the first function off a transform list. ok is
// false when it is malformed.
func nextTransform(s string) (name string, args []float64, rest string, ok bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 {
		return "", nil, s, false
	}
	end := strings.IndexByte(s[open:], ')')
	if end < 0 {
		return "", nil, s, false
	}
	name = strings.ToLower(strings.TrimSpace(s[:open]))
	args, ok = transformArgs(s[open+1 : open+end])
	rest = strings.TrimLeft(s[open+end+1:], " \t\r\n\f,")
	return name, args, rest, ok
}

// transformFunc builds the matrix of one transform function; ok is false
// for an unknown function or a wrong number of arguments.
func transformFunc(name string, args []float64) (pdf.Matrix, bool) {
	fn := transformFuncs[name]
	if fn == nil {
		return pdf.Identity, false
	}
	return fn(args)
}

// argOr returns args[i], or def when there are fewer arguments.
func argOr(args []float64, i int, def float64) float64 {
	if i < len(args) {
		return args[i]
	}
	return def
}

// transformFuncs builds the matrix of each transform function from its
// arguments; ok is false for a wrong number of arguments.
var transformFuncs = map[string]func(args []float64) (t pdf.Matrix, ok bool){
	"matrix": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 6 {
			return pdf.Identity, false
		}
		return pdf.Matrix(args), true
	},
	"translate": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 && len(args) != 2 {
			return pdf.Identity, false
		}
		return translate(args[0], argOr(args, 1, 0)), true
	},
	"translatex": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 {
			return pdf.Identity, false
		}
		return translate(args[0], 0), true
	},
	"translatey": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 {
			return pdf.Identity, false
		}
		return translate(0, args[0]), true
	},
	"scale": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 && len(args) != 2 {
			return pdf.Identity, false
		}
		return pdf.Matrix{args[0], 0, 0, argOr(args, 1, args[0]), 0, 0}, true
	},
	"scalex": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 {
			return pdf.Identity, false
		}
		return pdf.Matrix{args[0], 0, 0, 1, 0, 0}, true
	},
	"scaley": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 {
			return pdf.Identity, false
		}
		return pdf.Matrix{1, 0, 0, args[0], 0, 0}, true
	},
	"rotate": func(args []float64) (pdf.Matrix, bool) {
		switch len(args) {
		case 1:
			return rotate(args[0]), true
		case 3:
			return translate(-args[1], -args[2]).Mul(rotate(args[0])).Mul(translate(args[1], args[2])), true
		}
		return pdf.Identity, false
	},
	"skewx": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 {
			return pdf.Identity, false
		}
		return pdf.Matrix{1, 0, math.Tan(args[0] * math.Pi / 180), 1, 0, 0}, true
	},
	"skewy": func(args []float64) (pdf.Matrix, bool) {
		if len(args) != 1 {
			return pdf.Identity, false
		}
		return pdf.Matrix{1, math.Tan(args[0] * math.Pi / 180), 0, 1, 0, 0}, true
	},
}

// transformArgs parses the arguments of a transform function. CSS units are
// tolerated: px is dropped, angles are converted to degrees.
func transformArgs(s string) ([]float64, bool) {
	var out []float64
	for i := skipSep(s, 0); i < len(s); i = skipSep(s, i) {
		v, n, ok := scanNumber(s, i)
		if !ok {
			return nil, false
		}
		i = n
		for i < len(s) && (s[i]|0x20 >= 'a' && s[i]|0x20 <= 'z') {
			i++
		}
		if v, ok = transformUnit(v, s[n:i]); !ok {
			return nil, false
		}
		out = append(out, v)
		if len(out) > 6 {
			return nil, false
		}
	}
	return out, true
}

// transformUnit converts a transform argument with the given unit to px or
// degrees.
func transformUnit(v float64, unit string) (float64, bool) {
	switch strings.ToLower(unit) {
	case "", "px", "deg":
	case "rad":
		v *= 180 / math.Pi
	case "turn":
		v *= 360
	case "grad":
		v *= 0.9
	default:
		return 0, false
	}
	return v, true
}

// aspect is a parsed preserveAspectRatio value.
type aspect struct {
	none   bool
	ax, ay float64 // alignment: 0 min, 0.5 mid, 1 max
	slice  bool
}

var defaultAspect = aspect{ax: 0.5, ay: 0.5}

func parseAspect(s string) aspect {
	a := defaultAspect
	f := strings.Fields(s)
	if len(f) > 0 && f[0] == "defer" {
		f = f[1:]
	}
	if len(f) == 0 {
		return a
	}
	align := strings.ToLower(f[0])
	if align == keywordNone {
		return aspect{none: true}
	}
	ax, ay, ok := parseAlign(align)
	if !ok {
		return a
	}
	a.ax, a.ay = ax, ay
	a.slice = len(f) > 1 && strings.EqualFold(f[1], "slice")
	return a
}

// parseAlign parses an xMinYMid style alignment, lower-cased.
func parseAlign(align string) (ax, ay float64, ok bool) {
	if len(align) != 8 || align[0] != 'x' || align[4] != 'y' {
		return 0, 0, false
	}
	ax, ok1 := alignPos(align[1:4])
	ay, ok2 := alignPos(align[5:8])
	return ax, ay, ok1 && ok2
}

func alignPos(s string) (float64, bool) {
	switch s {
	case "min":
		return 0, true
	case "mid":
		return 0.5, true
	case "max":
		return 1, true
	}
	return 0, false
}

type rect struct{ x, y, w, h float64 }

func (r rect) empty() bool { return !(r.w > 0) || !(r.h > 0) }

// parseViewBox parses "minx miny width height". A missing or malformed value
// gives ok false; a non-positive size is reported through rect.empty.
func parseViewBox(s string) (rect, bool) {
	v := parseNumbers(s)
	if len(v) != 4 {
		return rect{}, false
	}
	return rect{v[0], v[1], v[2], v[3]}, true
}

// viewBoxMatrix maps the viewBox vb onto the viewport rectangle.
func viewBoxMatrix(vb rect, a aspect, vp rect) pdf.Matrix {
	if vb.empty() {
		return translate(vp.x, vp.y)
	}
	sx, sy := vp.w/vb.w, vp.h/vb.h
	if !a.none {
		s := math.Min(sx, sy)
		if a.slice {
			s = math.Max(sx, sy)
		}
		sx, sy = s, s
	}
	return pdf.Matrix{
		sx, 0, 0, sy,
		vp.x - vb.x*sx + (vp.w-vb.w*sx)*a.ax,
		vp.y - vb.y*sy + (vp.h-vb.h*sy)*a.ay,
	}
}
