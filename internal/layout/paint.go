package layout

import (
	"math"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// ItemKind identifies a display list entry.
type ItemKind uint8

// The display list item kinds.
const (
	INone    ItemKind = iota // placeholder, ignored
	IRect                    // background and/or borders
	IText                    // a run of text on one line
	IImage                   // replaced image
	ILink                    // hyperlink area (URL)
	IAnchor                  // named destination (Anchor) at Y
	IHeading                 // h1–h6 (Heading, Text, Anchor) at Y
	IEllipse                 // filled ellipse, or a ring when Ring
	ICheck                   // checkbox, or a radio button when Radio
	IField                   // form field of kind Field named Name
	// IClipPush starts clipping the items that follow to its rectangle,
	// rounded by Deco.Radius when Deco is set (overflow other than visible);
	// a matching IClipPop ends it. Pairs nest and are balanced in a layout
	// result and on every page of a Pager.
	IClipPush
	IClipPop
)

// FieldKind is the kind of an IField form field.
type FieldKind uint8

// The form field kinds.
const (
	FieldText FieldKind = iota
	FieldMultiline
	FieldCheckbox
)

var fieldKindNames = [...]string{FieldText: "text", FieldMultiline: "multiline", FieldCheckbox: "checkbox"}

func (k FieldKind) String() string { return fieldKindNames[k] }

// Deco holds the less common decoration of a rectangle.
type Deco struct {
	BW     [4]float64
	BS     [4]BorderStyle
	BC     [4]Color
	Radius [4][2]float64 // horizontal and vertical radius per corner, from the top left
	Alpha  float64
	// background image
	Img, Repeat, Pos, Size string
	IW, IH                 float64
}

// Item is one entry of the display list, in document pixel coordinates.
type Item struct {
	Kind       ItemKind
	X, Y, W, H float64
	Color      Color
	Text       string
	Face       *font.Face
	Size, Base float64
	LetterSp   float64
	WordSp     float64
	URL        string    // ILink: the link target
	Anchor     string    // IAnchor, IHeading: the named destination
	Src        string    // IImage: the image source
	Name       string    // IField: the form field name
	Heading    int       // IHeading: the heading level, 1 to 6
	Field      FieldKind // IField
	Ring       bool      // IEllipse: a stroked ring, not a filled disc
	Radio      bool      // ICheck: a radio button, not a checkbox
	On         bool      // ICheck, IField: checked
	Kern       bool      // IText: apply the face's pair kerning
	SpaceAfter bool      // IText: a space in another run follows on the line
	Deco       *Deco
	// layer is the positioned box (see layers.go) the item belongs to.
	layer int32
	// Tag is the index in Result.Tags of the structure element owning the
	// item, 0 or TagArtifact for none (see tags.go).
	Tag int32
	// RTL marks, in a tagged layout, an IText of right-to-left text stored
	// in visual order.
	RTL bool
}

// Painter draws display items onto a PDF page. The caller sets up the
// page's transform so that item coordinates can be used directly.
type Painter struct {
	Page  *pdf.Page
	Image func(url string, w, h float64) *pdf.Image
	// Vector returns a function drawing the vector image (SVG) behind url
	// into a rectangle, or nil if url is not a vector image.
	Vector func(url string) func(x, y, w, h float64)
	// Stop, if set, is polled every few hundred items; Draw returns early
	// once it reports true (a canceled conversion).
	Stop  func() bool
	alpha float64
	clips []float64 // alpha at each open IClipPush
	// Struct, if set, makes Draw mark the content it paints for tagged PDF:
	// it returns the structure element of an Item.Tag, or nil to mark the
	// item as an artifact.
	Struct func(tag int32) *pdf.StructElem
	mk     markState
}

func (p *Painter) vector(url string) func(x, y, w, h float64) {
	if p.Vector == nil {
		return nil
	}
	return p.Vector(url)
}

func (p *Painter) fill(c Color) {
	p.Page.SetFillColor(c.R, c.G, c.B)
	p.opacity(c.A)
}

func (p *Painter) opacity(a float64) {
	if a != p.alpha {
		p.Page.SetOpacity(a, a)
		p.alpha = a
	}
}

// Draw paints the visual items; links, anchors, headings and form fields
// are left to the caller.
func (p *Painter) Draw(items []Item) {
	p.alpha = 1
	p.clips = p.clips[:0]
	for i := range items {
		if i%checkEvery == checkEvery-1 && p.Stop != nil && p.Stop() {
			break
		}
		it := &items[i]
		if p.Struct != nil {
			p.mark(it)
		}
		p.drawItem(it)
	}
	p.endMark()
	for len(p.clips) > 0 {
		p.unclip()
	}
	p.opacity(1)
}

// drawItem paints one item.
func (p *Painter) drawItem(it *Item) {
	switch it.Kind {
	case IRect:
		p.rect(it)
	case IText:
		p.text(it)
	case IImage:
		p.image(it)
	case IEllipse:
		p.ellipse(it)
	case ICheck:
		p.check(it)
	case IClipPush:
		p.clip(it)
	case IClipPop:
		p.unclip()
	default: // INone, links, anchors, headings and fields paint nothing
	}
}

// text draws a run of text.
func (p *Painter) text(it *Item) {
	if it.Color.A <= 0 {
		return
	}
	p.fill(it.Color)
	opts := pdf.TextOptions{CharSpacing: it.LetterSp, WordSpacing: it.WordSp, Kern: it.Kern, Fixed: !it.Kern, SpaceAfter: it.SpaceAfter}
	p.Page.DrawTextWith(it.Face, it.Size, it.X, it.Base, it.Text, opts)
}

// image draws a vector or raster image into the item's rectangle.
func (p *Painter) image(it *Item) {
	if it.W <= 0 || it.H <= 0 {
		return
	}
	if draw := p.vector(it.Src); draw != nil {
		p.opacity(it.Color.A)
		draw(it.X, it.Y, it.W, it.H)
	} else if img := p.Image(it.Src, it.W, it.H); img != nil {
		p.opacity(it.Color.A)
		p.Page.DrawImage(img, it.X, it.Y, it.W, it.H)
	}
}

// ellipse draws a filled ellipse, or a ring.
func (p *Painter) ellipse(it *Item) {
	pg := p.Page
	if it.Ring {
		lw := max(it.W/8, 0.5)
		pg.SetStrokeColor(it.Color.R, it.Color.G, it.Color.B)
		p.opacity(it.Color.A)
		pg.SetLineWidth(lw)
		if ellipseIn(pg, it.X+lw/2, it.Y+lw/2, it.W-lw, it.H-lw) {
			pg.Stroke()
		}
	} else {
		p.fill(it.Color)
		if ellipseIn(pg, it.X, it.Y, it.W, it.H) {
			pg.Fill()
		}
	}
}

// clip opens a clip to the item's (possibly rounded) rectangle.
func (p *Painter) clip(it *Item) {
	pg := p.Page
	pg.Save()
	p.clips = append(p.clips, p.alpha)
	if it.Deco != nil && it.Deco.Radius != [4][2]float64{} && roundRect(pg, it.X, it.Y, it.W, it.H, it.Deco.Radius) {
		pg.Clip()
	} else {
		pg.ClipRect(it.X, it.Y, max(it.W, 0), max(it.H, 0))
	}
}

// unclip ends the innermost clip; the restored graphics state brings back
// the opacity in force when it started.
func (p *Painter) unclip() {
	if n := len(p.clips); n > 0 {
		p.Page.Restore()
		p.alpha = p.clips[n-1]
		p.clips = p.clips[:n-1]
	}
}

// ellipseIn adds the ellipse inscribed in the box (x, y, w, h) to the
// path and reports whether it did: an empty box adds nothing.
func ellipseIn(pg *pdf.Page, x, y, w, h float64) bool {
	if !(w > 0) || !(h > 0) {
		return false
	}
	pdf.Ellipse(pg, x+w/2, y+h/2, w/2, h/2)
	return true
}

// roundRect adds a rectangle with elliptical corners of radii r (see
// Deco.Radius) to the path and reports whether it did: an empty rectangle
// adds nothing.
func roundRect(pg *pdf.Page, x, y, w, h float64, r [4][2]float64) bool {
	if !(w > 0) || !(h > 0) {
		return false
	}
	pdf.RoundedRect(pg, x, y, w, h, r)
	return true
}

func (p *Painter) rect(it *Item) {
	d := it.Deco
	rounded := d != nil && d.Radius != [4][2]float64{}
	p.background(it, rounded)
	if d == nil {
		return
	}
	if d.Img != "" && d.IW > 0 && d.IH > 0 && it.W > 0 && it.H > 0 {
		p.bgImage(it, d, rounded)
	}
	p.borders(it, d, rounded)
}

// background fills the item's rectangle with its color.
func (p *Painter) background(it *Item, rounded bool) {
	if it.Color.A <= 0 || it.W <= 0 || it.H <= 0 {
		return
	}
	p.fill(it.Color)
	if rounded {
		roundRect(p.Page, it.X, it.Y, it.W, it.H, it.Deco.Radius)
		p.Page.Fill()
	} else {
		p.Page.FillRect(it.X, it.Y, it.W, it.H)
	}
}

func (p *Painter) bgImage(it *Item, d *Deco, rounded bool) {
	pg := p.Page
	// the image is positioned in the padding box
	bx, by := it.X+d.BW[left], it.Y+d.BW[top]
	bw, bh := it.W-d.BW[left]-d.BW[right], it.H-d.BW[top]-d.BW[bottom]
	iw, ih := bgSize(d, bw, bh)
	if iw <= 0 || ih <= 0 {
		return
	}
	draw := p.vector(d.Img)
	if draw == nil {
		img := p.Image(d.Img, iw, ih)
		if img == nil {
			return
		}
		draw = func(x, y, w, h float64) { pg.DrawImage(img, x, y, w, h) }
	}
	ox, oy := bgOffset(d.Pos, bw-iw, bh-ih)
	repX, repY := bgRepeat(d.Repeat)
	x0, x1 := tileRange(repX, bx, bw, ox, iw)
	y0, y1 := tileRange(repY, by, bh, oy, ih)
	if (x1-x0)/iw*((y1-y0)/ih) > 4000 {
		return
	}
	alpha := p.alpha // Restore brings back the opacity set before clipTo
	p.clipTo(it, rounded)
	p.opacity(d.Alpha)
	for y := y0; y < y1-eps; y += ih {
		for x := x0; x < x1-eps; x += iw {
			draw(x, y, iw, ih)
		}
	}
	pg.Restore()
	p.alpha = alpha
}

// clipTo saves the graphics state and clips to the item's rectangle.
func (p *Painter) clipTo(it *Item, rounded bool) {
	pg := p.Page
	pg.Save()
	if rounded && roundRect(pg, it.X, it.Y, it.W, it.H, it.Deco.Radius) {
		pg.Clip()
	} else {
		pg.ClipRect(it.X, it.Y, it.W, it.H)
	}
}

// bgSize returns the size of a background image for background-size in a
// bw x bh padding box.
func bgSize(d *Deco, bw, bh float64) (iw, ih float64) {
	iw, ih = d.IW, d.IH
	switch size := valueFields(d.Size); {
	case len(size) == 0:
	case size[0] == "cover":
		s := max(bw/iw, bh/ih)
		iw, ih = iw*s, ih*s
	case size[0] == "contain":
		s := min(bw/iw, bh/ih)
		iw, ih = iw*s, ih*s
	default:
		iw, ih = explicitBgSize(size, iw, ih, bw, bh)
	}
	return iw, ih
}

// explicitBgSize applies a background-size given as one or two lengths to
// an iw x ih image, keeping its aspect ratio for a missing or auto one.
func explicitBgSize(size []string, iw, ih, bw, bh float64) (w, h float64) {
	ratio := ih / iw
	lw, okw := parseLength(size[0], lenCtx{})
	var lh Length
	okh := false
	if len(size) > 1 {
		lh, okh = parseLength(size[1], lenCtx{})
	}
	switch {
	case okw && okh:
		iw, ih = lw.px(bw), lh.px(bh)
	case okw:
		iw = lw.px(bw)
		ih = iw * ratio
	case okh:
		ih = lh.px(bh)
		iw = ih / ratio
	}
	return iw, ih
}

// bgOffset returns the offset of a background image for
// background-position, given the free space on each axis.
func bgOffset(pos string, freeX, freeY float64) (ox, oy float64) {
	f := valueFields(pos)
	if len(f) == 0 {
		return 0, 0
	}
	if f[0] == kwTop || f[0] == kwBottom {
		f = append(f[1:], f[0])
		if len(f) == 1 {
			f = []string{kwCenter, f[0]}
		}
	}
	ox = bgPosition(f[0], freeX)
	if len(f) > 1 {
		oy = bgPosition(f[1], freeY)
	} else {
		oy = freeY / 2
	}
	return ox, oy
}

// bgPosition resolves one background-position value against the free
// space on its axis.
func bgPosition(tok string, free float64) float64 {
	switch tok {
	case kwLeft, kwTop:
		return 0
	case kwCenter:
		return free / 2
	case kwRight, kwBottom:
		return free
	}
	if l, ok := parseLength(tok, lenCtx{}); ok {
		return l.px(free)
	}
	return 0
}

// bgRepeat reports on which axes background-repeat tiles the image.
func bgRepeat(repeat string) (x, y bool) {
	x = repeat == "" || repeat == "repeat" || repeat == "repeat-x"
	y = repeat == "" || repeat == "repeat" || repeat == "repeat-y"
	return x, y
}

// tileRange returns the span one axis of a background is tiled over: one
// image at start+off, or the whole box when the axis repeats.
func tileRange(repeat bool, start, size, off, tile float64) (lo, hi float64) {
	lo, hi = start+off, start+off+tile
	if repeat {
		lo -= math.Ceil(off/tile) * tile
		hi = start + size
	}
	return lo, hi
}

func shade(c Color, f float64) Color {
	return Color{R: c.R * f, G: c.G * f, B: c.B * f, A: c.A}
}

func (p *Painter) borders(it *Item, d *Deco, rounded bool) {
	x, y, w, h := it.X, it.Y, it.W, it.H
	if rounded && uniformBorder(d) {
		p.roundBorder(it, d)
		return
	}
	// outer and inner corner points
	ox := [4][2]float64{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
	ix := [4][2]float64{
		{x + d.BW[left], y + d.BW[top]},
		{x + w - d.BW[right], y + d.BW[top]},
		{x + w - d.BW[right], y + h - d.BW[bottom]},
		{x + d.BW[left], y + h - d.BW[bottom]},
	}
	for side := range 4 {
		p.borderSide(d, side, &ox, &ix)
	}
}

// uniformBorder reports whether all four sides have the same visible
// border.
func uniformBorder(d *Deco) bool {
	uniform := d.BW[0] > 0
	for i := 1; i < 4; i++ {
		if d.BW[i] != d.BW[0] || d.BC[i] != d.BC[0] || d.BS[i] != d.BS[0] {
			uniform = false
		}
	}
	return uniform
}

// stroke sets up the stroke of a border line.
func (p *Painter) stroke(c Color, lw float64, style BorderStyle, alpha float64) {
	pg := p.Page
	pg.SetStrokeColor(c.R, c.G, c.B)
	p.opacity(c.A * alpha)
	pg.SetLineWidth(lw)
	switch style {
	case borderDashed:
		pg.SetDash([]float64{lw * 3, lw * 3}, 0)
	case borderDotted:
		pg.SetDash([]float64{lw, lw}, 0)
	default: // solid line
	}
}

// roundBorder strokes a uniform border around a rounded rectangle.
func (p *Painter) roundBorder(it *Item, d *Deco) {
	pg := p.Page
	x, y, w, h := it.X, it.Y, it.W, it.H
	bw := d.BW[0]
	p.stroke(d.BC[0], bw, d.BS[0], d.Alpha)
	r := d.Radius
	for i := range r {
		r[i] = [2]float64{max(r[i][0]-bw/2, 0), max(r[i][1]-bw/2, 0)}
	}
	if w > bw && h > bw {
		roundRect(pg, x+bw/2, y+bw/2, w-bw, h-bw, r)
		pg.Stroke()
	} else {
		// the border is wider than half the box and covers all of it
		col := d.BC[0]
		col.A *= d.Alpha
		p.fill(col)
		if roundRect(pg, x, y, w, h, d.Radius) {
			pg.Fill()
		}
	}
	pg.SetDash(nil, 0)
}

// sideColor returns the color of a border side, shaded for the 3D styles.
func sideColor(col Color, style BorderStyle, side int) Color {
	switch style {
	case borderInset:
		if side == top || side == left {
			col = shade(col, 0.6)
		}
	case borderOutset:
		if side == bottom || side == right {
			col = shade(col, 0.6)
		}
	case borderGroove, borderRidge:
		col = shade(col, 0.8)
	default: // flat
	}
	return col
}

// borderSide draws one side of a border between the outer corner points
// ox and the inner ix.
func (p *Painter) borderSide(d *Deco, side int, ox, ix *[4][2]float64) {
	pg := p.Page
	bw, style, col := d.BW[side], d.BS[side], d.BC[side]
	if bw <= 0 || col.A <= 0 {
		return
	}
	a, b := side, (side+1)%4 // corners: top = 0→1, right = 1→2, bottom = 2→3, left = 3→0
	col = sideColor(col, style, side)
	switch style {
	case borderDashed, borderDotted:
		p.stroke(col, bw, style, d.Alpha)
		pg.Line((ox[a][0]+ix[a][0])/2, (ox[a][1]+ix[a][1])/2, (ox[b][0]+ix[b][0])/2, (ox[b][1]+ix[b][1])/2)
		pg.SetDash(nil, 0)
		return
	case borderDouble:
		if bw >= 3 {
			col.A *= d.Alpha
			p.fill(col)
			for _, t := range [2][2]float64{{0, 1.0 / 3}, {2.0 / 3, 1}} {
				x1, y1 := lerp(ox[a], ix[a], t[0])
				x2, y2 := lerp(ox[b], ix[b], t[0])
				x3, y3 := lerp(ox[b], ix[b], t[1])
				x4, y4 := lerp(ox[a], ix[a], t[1])
				pg.MoveTo(x1, y1)
				pg.LineTo(x2, y2)
				pg.LineTo(x3, y3)
				pg.LineTo(x4, y4)
				pg.ClosePath()
				pg.Fill()
			}
			return
		}
	default: // a solid band, drawn below
	}
	col.A *= d.Alpha
	p.fill(col)
	pg.MoveTo(ox[a][0], ox[a][1])
	pg.LineTo(ox[b][0], ox[b][1])
	pg.LineTo(ix[b][0], ix[b][1])
	pg.LineTo(ix[a][0], ix[a][1])
	pg.ClosePath()
	pg.Fill()
}

// lerp returns the point at fraction f of the way from o to i.
func lerp(o, i [2]float64, f float64) (x, y float64) {
	return o[0] + (i[0]-o[0])*f, o[1] + (i[1]-o[1])*f
}

func (p *Painter) check(it *Item) {
	pg := p.Page
	x, y, w, h := it.X, it.Y, it.W, it.H
	p.opacity(1)
	pg.SetFillColor(1, 1, 1)
	pg.SetStrokeColor(0.46, 0.46, 0.46)
	pg.SetLineWidth(1)
	if it.Radio {
		if ellipseIn(pg, x+0.5, y+0.5, w-1, h-1) {
			pg.Fill()
			ellipseIn(pg, x+0.5, y+0.5, w-1, h-1)
			pg.Stroke()
		}
		if it.On {
			pg.SetFillColor(0.15, 0.15, 0.15)
			if ellipseIn(pg, x+w*0.3, y+h*0.3, w*0.4, h*0.4) {
				pg.Fill()
			}
		}
		return
	}
	pg.FillRect(x+0.5, y+0.5, w-1, h-1)
	pg.StrokeRect(x+0.5, y+0.5, w-1, h-1)
	if it.On {
		pg.SetStrokeColor(0.15, 0.15, 0.15)
		pg.SetLineWidth(max(w/7, 1))
		pg.MoveTo(x+w*0.22, y+h*0.52)
		pg.LineTo(x+w*0.42, y+h*0.72)
		pg.LineTo(x+w*0.78, y+h*0.28)
		pg.Stroke()
	}
}
