package pdf

// PathBuilder receives the segments of a path. *Page implements it; svg
// implements it to build paths it transforms before drawing.
type PathBuilder interface {
	MoveTo(x, y float64)
	LineTo(x, y float64)
	CurveTo(x1, y1, x2, y2, x3, y3 float64)
	ClosePath()
}

var _ PathBuilder = (*Page)(nil)

// Kappa is the distance of the control points of a cubic Bézier curve that
// approximates a quarter circle, as a fraction of the radius: 4/3·(√2−1).
const Kappa = 0.5522847498307936

// Ellipse appends a closed ellipse centered on (cx, cy) with radii rx and ry,
// starting at (cx+rx, cy). It appends nothing unless both radii are
// positive.
func Ellipse(b PathBuilder, cx, cy, rx, ry float64) {
	if !(rx > 0) || !(ry > 0) {
		return
	}
	kx, ky := rx*Kappa, ry*Kappa
	b.MoveTo(cx+rx, cy)
	b.CurveTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	b.CurveTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	b.CurveTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	b.CurveTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	b.ClosePath()
}

// CornerRadii are the horizontal and vertical radii of the corners of a
// rectangle: top-left, top-right, bottom-right, bottom-left.
type CornerRadii [4][2]float64

// RoundedRect appends a closed rectangle with elliptical corners, starting
// on the top edge. It appends nothing unless w and h are positive. A corner
// with a radius that is not positive is square. Radii that overlap are all
// scaled down by the same factor until they fit (CSS Backgrounds 3 §5.5);
// SVG callers clamp rx to w/2 and ry to h/2 first (SVG 2 §10.2), after which
// the radii already fit.
func RoundedRect(b PathBuilder, x, y, w, h float64, r CornerRadii) {
	if !(w > 0) || !(h > 0) {
		return
	}
	r = fitRadii(w, h, r)
	tl, tr, br, bl := r[0], r[1], r[2], r[3]
	k := 1 - Kappa
	b.MoveTo(x+tl[0], y)
	b.LineTo(x+w-tr[0], y)
	if tr[0] > 0 {
		b.CurveTo(x+w-tr[0]*k, y, x+w, y+tr[1]*k, x+w, y+tr[1])
	}
	b.LineTo(x+w, y+h-br[1])
	if br[0] > 0 {
		b.CurveTo(x+w, y+h-br[1]*k, x+w-br[0]*k, y+h, x+w-br[0], y+h)
	}
	b.LineTo(x+bl[0], y+h)
	if bl[0] > 0 {
		b.CurveTo(x+bl[0]*k, y+h, x, y+h-bl[1]*k, x, y+h-bl[1])
	}
	if tl[0] > 0 {
		b.LineTo(x, y+tl[1])
		b.CurveTo(x, y+tl[1]*k, x+tl[0]*k, y, x+tl[0], y)
	}
	b.ClosePath()
}

// fitRadii squares the corners with a radius that is not positive and
// scales the radii so that the two on each side fit its length.
func fitRadii(w, h float64, r CornerRadii) CornerRadii {
	for i, c := range r {
		if !(c[0] > 0) || !(c[1] > 0) {
			r[i] = [2]float64{}
		}
	}
	f := 1.0
	for _, s := range [4][3]float64{
		{w, r[0][0], r[1][0]}, // top
		{h, r[1][1], r[2][1]}, // right
		{w, r[2][0], r[3][0]}, // bottom
		{h, r[3][1], r[0][1]}, // left
	} {
		if sum := s[1] + s[2]; sum > s[0] {
			f = min(f, s[0]/sum)
		}
	}
	if f < 1 {
		for i := range r {
			r[i][0] *= f
			r[i][1] *= f
		}
	}
	return r
}
