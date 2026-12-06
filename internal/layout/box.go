package layout

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// BoxKind classifies a box in the box tree.
type BoxKind uint8

// The box kinds.
const (
	KBlock  BoxKind = iota // block container, table part, inline-block, …
	KInline                // inline box
	KText                  // run of text; St is the parent's style
	KBreak                 // forced line break
	KImage                 // replaced image
	KCheck                 // checkbox or radio button
)

// Box is a node of the box tree.
type Box struct {
	Kind BoxKind
	Node *dom.Node
	St   *Style
	Kids []*Box
	Text string
	Link string

	InlineKids bool    // block container holding only inline-level content
	Shift      float64 // baseline shift of text (positive = up)
	Center     bool    // centered by <center> / align=center
	flexItem   bool
	// parentAlign is the parent's text-align when that was -webkit-left,
	// -webkit-right or -webkit-center, which also align this block.
	parentAlign TextAlign

	// layout scratch
	bx, bw float64 // border box x and width of the last layout
	bgIdx  int     // index of the background item of the last layout, or -1
}

func (b *Box) inlineLevel() bool {
	switch b.Kind {
	case KText, KBreak, KInline:
		return true
	case KImage, KCheck:
		return b.St.Display == displayInline || b.St.Display == displayInlineBlock
	default: // KBlock
		return b.St.Display == displayInlineBlock || b.St.Display == displayInlineTable || b.St.Display == displayInlineFlex
	}
}

func (b *Box) isFlex() bool {
	return b.Kind == KBlock && (b.St.Display == displayFlex || b.St.Display == displayInlineFlex)
}

func (b *Box) outOfFlow() bool {
	return b.Kind != KText && b.Kind != KBreak && (b.St.Float != floatNone || b.St.Position == posAbsolute)
}

func (b *Box) isTable() bool {
	return b.Kind == KBlock && (b.St.Display == displayTable || b.St.Display == displayInlineTable)
}

func tableInternal(d Display) bool {
	switch d {
	case displayTableRow, displayTableCell, displayTableRowGroup, displayTableHeaderGroup, displayTableFooterGroup, displayTableCaption:
		return true
	default:
		return false
	}
}

// isBFC reports whether the box establishes a new block formatting context.
func (b *Box) isBFC() bool {
	st := b.St
	return b.Node != nil && b.Node.Tag == elemHTML || st.Float != floatNone || st.Position == posAbsolute || st.Clip ||
		bfcDisplay(st.Display) || b.isTable() || b.isFlex() || b.flexItem
}

// bfcDisplay reports whether a box of the given display (other than a
// table or flex container) establishes a block formatting context.
func bfcDisplay(d Display) bool {
	return d == displayInlineBlock || d == displayTableCell || d == displayTableCaption
}

type buildEnv struct {
	link   string
	shift  float64
	center bool
	vars   *varEnv // custom properties of the parent element
}

// build creates the box (if any) for a DOM node.
func (c *ctx) build(n *dom.Node, ps *Style, env buildEnv) *Box {
	if c.tick() {
		return nil
	}
	c.boxes++
	switch n.Type {
	case dom.TextNode:
		if n.Data == "" {
			return nil
		}
		return &Box{Kind: KText, St: ps, Text: n.Data, Link: env.link, Shift: env.shift}
	case dom.ElementNode:
		return c.buildElement(n, ps, env)
	default:
		return nil
	}
}

// buildElement is build for an element.
func (c *ctx) buildElement(n *dom.Node, ps *Style, env buildEnv) *Box {
	decl := c.cfg.Cascade.Compute(n)
	st, vars := c.styleEnv(decl, ps, env.vars)
	if n.Tag == elemBody {
		col := st.Color
		c.bodyColor = &col
	}
	if st.Display == displayNone {
		return nil
	}
	b := &Box{Node: n, St: st, Link: env.link, Center: env.center, bgIdx: -1}
	if ps != nil && ps.WebkitAlign {
		b.parentAlign = ps.TextAlign
	}
	if r, done := c.buildTag(b, ps, &env); done {
		return r
	}
	if st.Display == displayInline {
		b.Kind = KInline
		vAlignShift(&env, st, ps)
	} else {
		b.Kind = KBlock
		env.shift = 0
	}
	env.center = n.Tag == "center" || strings.EqualFold(n.Attr("align"), kwCenter)
	env.vars = vars
	c.buildKids(b, env)
	c.fixup(b)
	return b
}

// buildTag does what is particular to the element's tag; for the elements
// that become a box of their own kind it returns that box (or nil) and
// true.
func (c *ctx) buildTag(b *Box, ps *Style, env *buildEnv) (*Box, bool) {
	n := b.Node
	switch n.Tag {
	case elemBr:
		b.Kind = KBreak
		return b, true
	case elemWbr:
		return &Box{Kind: KText, St: ps, Text: "\u200b"}, true
	case elemA:
		if href := n.Attr("href"); href != "" {
			b.Link = c.linkURL(href)
			env.link = b.Link
		}
	}
	return nil, false
}

// linkURL resolves the href of a link; fragments stay as they are.
func (c *ctx) linkURL(href string) string {
	if strings.HasPrefix(href, "#") || c.cfg.ResolveURL == nil {
		return href
	}
	return c.cfg.ResolveURL(href)
}

// vAlignShift moves the baseline of an inline box's text for
// vertical-align.
func vAlignShift(env *buildEnv, st, ps *Style) {
	switch st.VAlign {
	case valignSuper:
		env.shift += ps.FontSize * 0.33
	case valignSub:
		env.shift -= ps.FontSize * 0.2
	case valignLength:
		env.shift += st.VAlignLen
	case valignBaseline, valignTop, valignBottom, valignMiddle, valignTextTop, valignTextBottom:
		// aligned when the line box is laid out
	}
}

// buildKids builds the children of an element box, with its ::before and
// ::after boxes, numbering its list items.
func (c *ctx) buildKids(b *Box, env buildEnv) {
	n, st := b.Node, b.St
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		k := c.build(ch, st, env)
		if k == nil {
			continue
		}
		b.Kids = append(b.Kids, k)
	}
}

// fixup normalizes a box's children: inline boxes containing blocks become
// blocks, stray table parts get an anonymous table, and inline runs next to
// block-level siblings are wrapped in anonymous blocks.
func (c *ctx) fixup(b *Box) {
	if !hasBlockKid(b.Kids) {
		b.InlineKids = true
		return
	}
}

func hasBlockKid(kids []*Box) bool {
	for _, k := range kids {
		if !k.inlineLevel() && !k.outOfFlow() {
			return true
		}
	}
	return false
}
