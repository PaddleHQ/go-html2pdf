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

// transparencyGroup is page content recorded as a form XObject that is
// composited as a unit.
type transparencyGroup struct {
	resource
	content []byte
	bbox    string
	used    map[*resource]bool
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
	n := len(p.groups)
	if n == 0 {
		return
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
		return
	}
	g := &transparencyGroup{content: content, bbox: bbox, used: fr.used}
	p.doc.register(&g.resource, resXObject)
	p.doc.groups = append(p.doc.groups, g)
	p.use(&g.resource)
	p.transparency = true
	p.Save()
	p.SetOpacity(opacity, opacity)
	p.op("/" + g.name + " Do")
	p.Restore()
}

// groupBBox returns the page area as a rectangle of the current coordinate
// system; ok is false when that system is singular.
func (p *Page) groupBBox() (bbox string, ok bool) {
	full := p.gs.ctm.mul(matrix{1, 0, 0, -1, 0, p.height})
	inv, ok := full.invert()
	if !ok {
		return "", false
	}
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{0, 0}, {p.width, 0}, {0, p.height}, {p.width, p.height}} {
		x, y := inv.apply(c[0], c[1])
		x0, x1 = math.Min(x0, x), math.Max(x1, x)
		y0, y1 = math.Min(y0, y), math.Max(y1, y)
	}
	return nums(x0, y0, x1, y1), true
}

func (d *Document) writeGroups(w *pdfWriter) {
	for _, g := range d.groups {
		g.id = w.alloc()
		w.stream(g.id, fmt.Sprintf("/Type /XObject /Subtype /Form /FormType 1 /BBox [%s]"+
			" /Group << /Type /Group /S /Transparency /CS /DeviceRGB >> /Resources << %s >>",
			g.bbox, d.resourceDict(g.used)), g.content, true)
	}
}
