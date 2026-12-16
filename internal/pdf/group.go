package pdf

import (
	"bytes"
	"fmt"
	"math"
)

// groupFrame is a transparency group being recorded by a page.
type groupFrame struct {
	start int // offset in the page content where the group's content begins
	depth int // length of the graphics state stack when the group began
	gs    gstate
	used  map[*resource]bool
}

// maskKind is the soft mask recorded content makes, if any.
type maskKind uint8

const (
	maskNone       maskKind = iota // a group painted with Do
	maskAlpha                      // the content's alpha
	maskLuminosity                 // the content's luminosity
)

// transparencyGroup is content recorded as a form XObject: a group that is
// composited as a unit, or the soft mask of an ExtGState.
type transparencyGroup struct {
	resource
	content []byte
	bbox    string
	used    map[*resource]bool
	mask    maskKind
	// transparency is set on a color glyph form that uses transparency, so
	// that a page painting it gets a transparency group.
	transparency bool
}

// BeginGroup starts recording content that EndGroup composites as one unit,
// so that overlapping objects in it do not show through each other when the
// group is painted with an opacity. Groups nest.
func (p *Page) BeginGroup() {
	p.begin(0, false) // close an open text object
	p.groups = append(p.groups, &groupFrame{start: p.buf.Len(), depth: len(p.stack), gs: p.gs, used: map[*resource]bool{}})
	// A group starts with opaque paint whatever the opacity it is drawn with.
	p.gs.fillAlpha, p.gs.strokeAlpha = 1, 1
}

// EndGroup ends the innermost group and paints it with the given opacity
// (0..1) in the coordinate system that was current at BeginGroup. Content
// outside the page is not recorded.
func (p *Page) EndGroup(opacity float64) {
	g := p.endRecording(maskNone)
	if g == nil {
		return
	}
	p.Save()
	p.SetOpacity(opacity, opacity)
	p.op("/" + g.name + " Do")
	p.Restore()
}

// BeginMask starts recording content that EndMask makes the soft mask. It
// nests with groups.
func (p *Page) BeginMask() { p.BeginGroup() }

// EndMask ends the content BeginMask started and makes its alpha, or with
// luminosity its luminosity, the soft mask until the enclosing Restore.
// Content painted under the mask shows where the mask is opaque or light.
// An empty mask hides everything.
func (p *Page) EndMask(luminosity bool) {
	kind := maskAlpha
	if luminosity {
		kind = maskLuminosity
	}
	g := p.endRecording(kind)
	if g == nil {
		p.SetOpacity(0, 0)
		return
	}
	p.op("/" + g.name + " gs")
}

// endRecording ends the innermost recording and registers it, or returns
// nil if it holds nothing drawable.
func (p *Page) endRecording(kind maskKind) *transparencyGroup {
	n := len(p.groups)
	if n == 0 {
		return nil
	}
	fr := p.groups[n-1]
	p.groups = p.groups[:n-1]
	for len(p.stack) > fr.depth {
		p.Restore()
	}
	p.begin(0, false)
	content := bytes.Clone(p.buf.Bytes()[fr.start:])
	p.buf.Truncate(fr.start)
	p.gs = fr.gs
	bbox, ok := p.groupBBox()
	if len(content) == 0 || !ok {
		return nil
	}
	g := &transparencyGroup{content: content, bbox: bbox, used: fr.used, mask: kind}
	res := resXObject
	if kind != maskNone {
		res = resExtGState
	}
	p.doc.register(&g.resource, res)
	p.doc.groups = append(p.doc.groups, g)
	p.use(&g.resource)
	p.transparency = true
	return g
}

// groupBBox returns the page area, or on a form's scratch page the form's
// box, as a rectangle of the current coordinate system; ok is false when
// that system is singular.
func (p *Page) groupBBox() (bbox string, ok bool) {
	full := p.gs.ctm.Mul(Matrix{1, 0, 0, -1, 0, p.height})
	corners := [4][2]float64{{0, 0}, {p.width, 0}, {0, p.height}, {p.width, p.height}}
	if p.formBBox != nil {
		full = p.gs.ctm
		b := *p.formBBox
		corners = [4][2]float64{{b[0], b[1]}, {b[2], b[1]}, {b[0], b[3]}, {b[2], b[3]}}
	}
	inv, ok := full.Invert()
	if !ok {
		return "", false
	}
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	for _, c := range corners {
		x, y := inv.Apply(c[0], c[1])
		x0, x1 = min(x0, x), max(x1, x)
		y0, y1 = min(y0, y), max(y1, y)
	}
	return nums(x0, y0, x1, y1), true
}

// SetBlendMode sets the blend mode, a name such as Multiply or SoftLight
// (ISO 32000-1 §11.3.5), until the enclosing Restore.
func (p *Page) SetBlendMode(mode string) {
	d := p.doc
	g := d.blends.get(mode)
	if g == nil {
		g = &extGState{blend: mode}
		d.register(&g.resource, resExtGState)
		d.blends.add(mode, g)
	}
	p.use(&g.resource)
	p.transparency = true
	p.op("/" + g.name + " gs")
}

func (d *Document) writeGroups(w *pdfWriter) {
	for _, g := range d.groups {
		formID := w.alloc()
		w.stream(formID, fmt.Sprintf("/Type /XObject /Subtype /Form /FormType 1 /BBox [%s]"+
			" /Group << /Type /Group /S /Transparency /CS /DeviceRGB >> /Resources << %s >>",
			g.bbox, d.resourceDict(g.used)), g.content, true)
		switch g.mask {
		case maskNone:
			g.id = formID
		case maskAlpha, maskLuminosity:
			s := "/Alpha"
			if g.mask == maskLuminosity {
				s = "/Luminosity"
			}
			g.id = w.alloc()
			w.object(g.id, fmt.Sprintf("<< /Type /ExtGState /SMask << /Type /Mask /S %s /G %s >> >>", s, ref(formID)))
		}
	}
}
