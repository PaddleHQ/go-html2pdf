package svg

import "github.com/PaddleHQ/go-html2pdf/internal/css"

// paint is a fill or stroke resolved for one element.
type paint struct {
	kind paintKind // paintNone or paintColor
	c    css.Color // the color; for gradients only the alpha is used
}

// resolvePaint turns a specified paint into a concrete one for an element.
// opacity is the element's fill-opacity or stroke-opacity.
func (c *compiler) resolvePaint(spec paintSpec, st *style, opacity float64) paint {
	var p paint
	switch spec.kind {
	case paintColor:
		p = paint{kind: paintColor, c: spec.c}
	case paintCurrent:
		p = paint{kind: paintColor, c: st.color}
	case paintNone:
		// Nothing to paint.
	}
	p.c.A *= opacity
	if p.kind == paintNone || p.c.A <= 0 {
		return paint{}
	}
	return p
}
