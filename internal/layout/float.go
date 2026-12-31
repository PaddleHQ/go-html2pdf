package layout

import (
	"math"
	"sort"
)

// Floats and absolutely positioned boxes, the boxes taken out of the block
// flow.

type floatBox struct {
	x, y, w, h float64
	left       bool
	// reach is the largest bottom edge of this and every earlier float of
	// the list, so that floats wholly above a position can be skipped.
	reach float64
}

// live returns the floats that may reach below y: earlier floats whose
// bottom edges are all at or above y (plus eps) cannot affect anything at
// y or below, and skipping them keeps a long run of floats linear.
func (c *ctx) live(y float64) []floatBox {
	fl := *c.floats
	i := sort.Search(len(fl), func(i int) bool { return fl[i].reach > y+eps })
	return fl[i:]
}

// band returns the horizontal range free of floats for the vertical span
// [y, y+h) within [x0, x1].
func (c *ctx) band(y, h, x0, x1 float64) (bx0, bx1 float64) {
	fl := c.live(y)
	// floats are placed with non-decreasing tops (see placeFloat), so
	// those starting below the span end the search
	end := y + max(h, eps)
	fl = fl[:sort.Search(len(fl), func(i int) bool { return fl[i].y >= end })]
	for _, f := range fl {
		if f.y+f.h <= y+eps || f.y >= end {
			continue
		}
		if f.left {
			x0 = max(x0, f.x+f.w)
		} else {
			x1 = min(x1, f.x)
		}
	}
	return x0, x1
}

// nextFloatEdge returns the smallest float bottom edge below y, or y.
func (c *ctx) nextFloatEdge(y float64) float64 {
	best := math.Inf(1)
	for _, f := range c.live(y) {
		if b := f.y + f.h; b > y+eps && b < best {
			best = b
		}
	}
	if math.IsInf(best, 1) {
		return y
	}
	return best
}

func (c *ctx) clearY(y float64, clr Clear) float64 {
	if clr == clearNone {
		return y
	}
	for _, f := range c.live(y) {
		if clr == clearBoth || (clr == clearLeft) == f.left {
			y = max(y, f.y+f.h)
		}
	}
	return y
}

func (c *ctx) floatBottom() float64 {
	if fl := *c.floats; len(fl) > 0 {
		return fl[len(fl)-1].reach
	}
	return math.Inf(-1)
}

// placeFloat lays out a floated box at or below y inside [cx, cx+cw).
func (c *ctx) placeFloat(b *Box, cx, y, cw float64) {
	st := b.St
	y = c.clearY(y, st.Clear)
	if fl := *c.floats; len(fl) > 0 {
		// CSS 2 float rule 5: a float's top is not above an earlier
		// float's. Starting there also saves re-scanning the full rows
		// of floats above, which made long runs of floats quadratic.
		y = max(y, fl[len(fl)-1].y)
	}
	fw := c.usedWidth(b, cw, -1)
	mt, mb := st.Margin[top].px(cw), st.Margin[bottom].px(cw)
	outer := fw + st.Margin[left].px(cw) + st.Margin[right].px(cw) + c.hExtra(b, cw)
	x0, x1, y := c.floatSlot(y, cx, cw, outer)
	x := x0
	if st.Float == floatRight {
		x = x1 - outer
	}
	s := c.snap()
	h := c.layoutBlock(b, x, y+mt, cw, fw)
	// Like an in-flow block, a float moves to the next page only when it
	// cannot split there; otherwise its content breaks, as in wkhtmltopdf.
	if unbreakable(b) && c.straddles(y, h+mt+mb) {
		c.restore(s)
		y = c.nextPage(y)
		h = c.layoutBlock(b, x, y+mt, cw, fw)
	}
	c.addFloat(floatBox{x: x, y: y, w: outer, h: h + mt + mb, left: st.Float != floatRight})
}

// floatSlot finds the first position at or below y where a float of the
// given outer width fits beside the floats already placed, and returns the
// free range there and the position.
func (c *ctx) floatSlot(y, cx, cw, outer float64) (x0, x1, fy float64) {
	for {
		x0, x1 = c.band(y, 1, cx, cx+cw)
		if x1-x0 >= outer-eps || (x0 <= cx+eps && x1 >= cx+cw-eps) {
			return x0, x1, y
		}
		ny := c.nextFloatEdge(y)
		if ny <= y {
			return x0, x1, y
		}
		y = ny
	}
}

// addFloat appends a placed float to the float list.
func (c *ctx) addFloat(f floatBox) {
	f.reach = math.Inf(-1)
	if fl := *c.floats; len(fl) > 0 {
		f.reach = fl[len(fl)-1].reach
	}
	if b := f.y + f.h; b > f.reach { // a NaN edge never raises it
		f.reach = b
	}
	*c.floats = append(*c.floats, f)
}

// besideFloats places a block formatting context root beside the floats
// instead of under them: it returns its left edge and width, and its top,
// moved down until it fits.
func (c *ctx) besideFloats(k *Box, x, w, cy float64) (kx, kw, ky float64) {
	need := 0.0
	if k.St.W.set() {
		need = c.usedWidth(k, w, -1) + c.hExtra(k, w)
	}
	for {
		x0, x1 := c.band(cy, 1, x, x+w)
		if x1-x0 >= need-eps && x1-x0 > 1 || (x0 <= x+eps && x1 >= x+w-eps) {
			return x0, x1 - x0, cy
		}
		ny := c.nextFloatEdge(cy)
		if ny <= cy {
			return x, w, cy
		}
		cy = ny
	}
}

// layoutAbs lays out an absolutely positioned box against the padding box
// (px, py, pw, ph) of its containing block.
func (c *ctx) layoutAbs(e absEntry, px, py, pw, ph float64) {
	b, st := e.b, e.b.St
	c.noBreak++
	defer func() { c.noBreak-- }()
	ml, mr := st.Margin[left].px(pw), st.Margin[right].px(pw)
	mt, mb := st.Margin[top].px(pw), st.Margin[bottom].px(pw)
	stretch := -1.0
	if st.Left.set() && st.Right.set() {
		stretch = max(pw-st.Left.px(pw)-st.Right.px(pw)-ml-mr-c.hExtra(b, pw), 0)
	}
	fw := c.usedWidth(b, pw, stretch)
	outer := fw + ml + mr + c.hExtra(b, pw)
	x := e.x
	switch {
	case st.Left.set():
		x = px + st.Left.px(pw)
	case st.Right.set():
		x = px + pw - st.Right.px(pw) - outer
	}
	y := e.y
	if st.Top.set() {
		y = py + st.Top.px(ph)
	}
	if st.Top.set() && st.Bottom.set() && st.H.auto() && b.Kind != KImage && b.Kind != KCheck {
		sh := ph - st.Top.px(ph) - st.Bottom.px(ph) - mt - mb
		if !st.BorderBox {
			sh -= c.vExtra(b, pw)
		}
		orig := b.St
		cp := *orig
		cp.H = Length{V: max(sh, 0), U: UPx}
		b.St = &cp
		defer func() { b.St = orig }()
	}
	start := len(c.items)
	saved := c.floats
	c.floats = &[]floatBox{}
	h := c.layoutBlock(b, x, y+mt, pw, fw)
	c.floats = saved
	if !st.Top.set() && st.Bottom.set() {
		c.shift(start, len(c.items), 0, py+ph-st.Bottom.px(ph)-mb-h-(y+mt))
	}
}
