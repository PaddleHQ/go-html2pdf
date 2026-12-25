package layout

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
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

type formField struct {
	name, value string
	multiline   bool
}

// pageStrut is how a block moves to the next page as a whole: on is set
// when it does, to its new top.
type pageStrut struct {
	on bool
	to float64
}

// Box is a node of the box tree.
type Box struct {
	// brokenAlt marks an image that failed to load and is outlined in
	// place of its alt text (see brokenImage).
	brokenAlt bool
	// strut marks a block, as last laid out, that is to move to the next
	// page as a whole: its first line crossed a page boundary, or its first
	// child moved for that reason (QtWebKit's pagination strut).
	strut pageStrut

	Kind BoxKind
	Node *dom.Node
	St   *Style
	Kids []*Box
	Text string
	Link string

	InlineKids bool    // block container holding only inline-level content
	Shift      float64 // baseline shift of text (positive = up)
	Marker     string  // list marker text ("1.")
	MarkerKind MarkerKind
	Src        string  // image source
	IW, IH     float64 // intrinsic image size
	Radio      bool
	Checked    bool
	Field      *formField
	Center     bool // centered by <center> / align=center
	Anchor     string
	Heading    int
	flexItem   bool
	Dir        int8 // dir attribute of an inline element: 1 rtl, -1 ltr
	// parentAlign is the parent's text-align when that was -webkit-left,
	// -webkit-right or -webkit-center, which also align this block.
	parentAlign TextAlign

	// layout scratch
	bx, bw float64 // border box x and width of the last layout
	bgIdx  int     // index of the background item of the last layout, or -1
	mm     *[2]float64
	grid   *grid
	cols   *tCol  // the columns a table's <col> and <colgroup> elements describe
	spans  [2]int // a table cell's rowspan and colspan as its grid clamps them; zero until laid out
	ord    int    // position of the element in tree order (see layers.go)
	// tagged PDF (see tags.go): the Tag owning the box's content, and the
	// Lbl of a list item's marker
	tag, lbl int32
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

func (c *ctx) anon(p *Style, display Display) *Box {
	st := c.style(nil, p)
	st.Display = display
	return &Box{Kind: KBlock, St: st, bgIdx: -1}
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

// embeddedElems are the elements buildEmbedded builds: an inline SVG, or
// the box reserved for content the converter cannot show.
var embeddedElems = ascii.Words("svg canvas iframe video audio object embed math")

// leafElems are the elements buildTag builds whole, without building their
// children.
var leafElems = ascii.Words("br wbr img input select textarea svg canvas iframe video audio object embed math")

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
	c.treeOrd++
	b.ord = c.treeOrd
	applyDir(b, decl)
	if st.RTL {
		mirrorIndent(st, n.Tag, decl)
	}
	if env.center {
		uncenterText(st, decl)
	}
	b.Anchor = anchorOf(n)
	if r, done := c.buildTag(b, ps, &env, decl); done {
		return r
	}
	if st.Display == displayInline {
		b.Kind = KInline
		vAlignShift(&env, st, ps)
	} else {
		b.Kind = KBlock
		env.shift = 0
		c.setCols(b, vars)
	}
	env.center = n.Tag == "center" || strings.EqualFold(n.Attr("align"), kwCenter)
	env.vars = vars
	c.buildKids(b, env)
	c.fixup(b)
	return b
}

// uncenterText stops a table centered by <center> or align=center from
// centering its text, as browsers do in quirks mode.
func uncenterText(st *Style, decl *css.Computed) {
	if st.Display != displayTable && st.Display != displayInlineTable {
		return
	}
	if !decl.Has("text-align") {
		st.TextAlign = alignLeft
	}
}

// anchorOf returns the name of the element as a link target.
func anchorOf(n *dom.Node) string {
	if id := n.Attr("id"); id != "" {
		return id
	}
	if n.Tag == elemA && n.Attr("name") != "" {
		return n.Attr("name")
	}
	return ""
}

// applyDir applies the element's dir attribute, unless its style sets
// direction.
func applyDir(b *Box, decl *css.Computed) {
	st := b.St
	dir := ascii.ToLower(b.Node.Attr("dir"))
	if dir != kwRTL && dir != "ltr" {
		return
	}
	if !decl.Has("direction") {
		st.RTL = dir == kwRTL
	}
	b.Dir = -1
	if st.RTL {
		b.Dir = 1
	}
}

// mirrorIndent moves the left indent the UA sheet gives lists and quotes
// to the right in right-to-left text.
func mirrorIndent(st *Style, tag string, decl *css.Computed) {
	switch tag {
	case "ul", "ol", "menu", "dir", "dd", "blockquote", "figure":
	default:
		return
	}
	for _, prop := range [2]string{"padding", "margin"} {
		l, lok := decl.Get(prop + "-left")
		if !lok || l.String() != "40px" || decl.Has(prop+"-right") {
			continue
		}
		if prop == "padding" {
			st.Padding[left], st.Padding[right] = st.Padding[right], st.Padding[left]
		} else if tag == "dd" {
			st.Margin[left], st.Margin[right] = st.Margin[right], st.Margin[left]
		}
	}
}

// buildTag does what is particular to the element's tag; for the elements
// that become a box of their own kind it returns that box (or nil) and
// true.
func (c *ctx) buildTag(b *Box, ps *Style, env *buildEnv, decl *css.Computed) (*Box, bool) {
	n := b.Node
	if embeddedElems.Has(n.Tag) {
		return c.buildEmbedded(b, ps, env.vars), true
	}
	switch n.Tag {
	case elemBr:
		b.Kind = KBreak
		return b, true
	case elemWbr:
		return &Box{Kind: KText, St: ps, Text: "\u200b"}, true
	case elemImg:
		return c.buildImage(b), true
	case elemInput, elemSelect, elemTextarea:
		return c.buildControl(b, decl), true
	case elemA:
		if href := n.Attr("href"); href != "" {
			b.Link = c.linkURL(href)
			env.link = b.Link
		}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		b.Heading = int(n.Tag[1] - '0')
	case elemButton:
		c.controlDefaults(b.St, true, decl)
	}
	return nil, false
}

// buildEmbedded builds an embedded-content element: an inline SVG image
// when the caller renders it, else an empty block.
func (c *ctx) buildEmbedded(b *Box, ps *Style, vars *varEnv) *Box {
	n, st := b.Node, b.St
	if n.Tag == elemSVG && c.cfg.InlineSVG != nil {
		if key, w, h, ok := c.cfg.InlineSVG(n, svgInherited(ps, vars), c.remSize); ok && w > 0 && h > 0 {
			b.Kind, b.Src, b.IW, b.IH = KImage, key, w, h
			return b
		}
	}
	b.Kind = KBlock
	if st.Display == displayInline {
		st.Display = displayInlineBlock
	}
	return b
}

// svgInherited returns the computed values of an inline <svg>'s parent ps
// that the <svg> inherits, with the parent's custom properties.
func svgInherited(ps *Style, vars *varEnv) map[string]string {
	m := vars.all()
	if ps == nil {
		return m
	}
	col := ps.Color
	ch := func(v float64) int { return int(math.Round(v * 255)) }
	m["color"] = fmt.Sprintf("rgba(%d,%d,%d,%.4g)", ch(col.R), ch(col.G), ch(col.B), col.A)
	m["font-size"] = fmt.Sprintf("%.4gpx", ps.em())
	m["font-weight"] = strconv.Itoa(ps.FontWeight())
	m["visibility"] = ps.Visibility.String()
	if ps.Italic {
		m["font-style"] = "italic"
	}
	if len(ps.Family) > 0 {
		fams := make([]string, len(ps.Family))
		for i, f := range ps.Family {
			fams[i] = fmt.Sprintf("%q", f)
		}
		m["font-family"] = strings.Join(fams, ", ")
	}
	return m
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
	if pb := c.pseudo(n, "before", st, env); pb != nil {
		b.Kids = append(b.Kids, pb)
	}
	ord := 1
	if n.Tag == "ol" {
		if v, err := strconv.Atoi(n.Attr("start")); err == nil {
			ord = v
		}
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		k := c.build(ch, st, env)
		if k == nil {
			continue
		}
		if k.Kind == KBlock && k.St.Display == displayListItem {
			ord = numberItem(k, ch, ord)
		}
		b.Kids = append(b.Kids, k)
	}
	if pa := c.pseudo(n, "after", st, env); pa != nil {
		b.Kids = append(b.Kids, pa)
	}
}

// numberItem gives the list item k, built from ch, its marker for ordinal
// ord (or its value attribute) and returns the next ordinal.
func numberItem(k *Box, ch *dom.Node, ord int) int {
	if v, err := strconv.Atoi(ch.Attr("value")); err == nil {
		ord = v
	}
	k.Marker, k.MarkerKind = listMarker(k.St.ListType, ord)
	return ord + 1
}

func (c *ctx) pseudo(n *dom.Node, which string, ps *Style, env buildEnv) *Box {
	decl := c.cfg.Cascade.ComputePseudo(n, which)
	if decl == nil {
		return nil
	}
	st, _ := c.styleEnv(decl, ps, env.vars)
	if st.Display == displayNone || st.Content == "" || st.Content == kwNone || st.Content == kwNormal {
		return nil
	}
	b := &Box{St: st, Link: env.link, bgIdx: -1}
	c.treeOrd++
	b.ord = c.treeOrd
	if st.Display == displayInline {
		b.Kind = KInline
	}
	if txt := cssString(st.Content, n.Attr); txt != "" {
		b.Kids = []*Box{{Kind: KText, St: st, Text: txt, Link: env.link}}
	}
	c.fixup(b)
	return b
}

// fixup normalizes a box's children: inline boxes containing blocks become
// blocks, stray table parts get an anonymous table, and inline runs next to
// block-level siblings are wrapped in anonymous blocks.
func (c *ctx) fixup(b *Box) {
	if b.Kind == KInline {
		promoteInline(b)
		if b.Kind == KInline {
			return
		}
	}
	d := b.St.Display
	if b.isTable() {
		collapseTable(b)
		b.Kids = c.wrapInlineRuns(b) // text in a table goes in an anonymous cell
		return
	}
	if d == displayTableRow || d == displayTableRowGroup || d == displayTableHeaderGroup || d == displayTableFooterGroup {
		b.Kids = c.wrapInlineRuns(b)
		return
	}
	if b.isFlex() {
		c.flexItems(b)
		return
	}
	b.Kids = c.wrapTableParts(b)
	if !hasBlockKid(b.Kids) {
		b.InlineKids = true
		return
	}
	b.Kids = c.wrapInlineRuns(b)
}

// promoteInline makes an inline box that contains a block-level child a
// block.
func promoteInline(b *Box) {
	for _, k := range b.Kids {
		if !k.inlineLevel() && !k.outOfFlow() {
			b.Kind = KBlock
			b.St.Display = displayBlock
			return
		}
	}
}

// collapseTable drops the padding of a table in the collapsing border
// model, and its borders when a cell has one.
func collapseTable(b *Box) {
	if !b.St.Collapse {
		return
	}
	b.St.Padding = [4]Length{}
	eachCell(b, func(cell *Box) {
		if cell.St.hasBorder() {
			b.St.BorderW = [4]float64{}
		}
	})
}

// wrapTableParts returns the children of b with each run of stray table
// parts wrapped in an anonymous table.
func (c *ctx) wrapTableParts(b *Box) []*Box {
	var kids []*Box
	var tbl *Box
	for _, k := range b.Kids {
		if k.Kind == KBlock && tableInternal(k.St.Display) && k.St.Display != displayTableCaption {
			if tbl == nil {
				tbl = c.anon(b.St, displayTable)
				if b.St.WebkitAlign {
					tbl.parentAlign = b.St.TextAlign
				}
				kids = append(kids, tbl)
			}
			tbl.Kids = append(tbl.Kids, k)
			continue
		}
		if tbl != nil && k.Kind == KText && ascii.IsAllSpace(k.Text) {
			continue
		}
		tbl = nil
		kids = append(kids, k)
	}
	return kids
}

func hasBlockKid(kids []*Box) bool {
	for _, k := range kids {
		if !k.inlineLevel() && !k.outOfFlow() {
			return true
		}
	}
	return false
}

// wrapInlineRuns returns the children of b with each run of inline-level
// children wrapped in an anonymous block.
func (c *ctx) wrapInlineRuns(b *Box) []*Box {
	var kids []*Box
	var run *Box
	for _, k := range b.Kids {
		if k.inlineLevel() || (k.outOfFlow() && run != nil) {
			if run == nil {
				run = c.anon(b.St, displayBlock)
			}
			run.Kids = append(run.Kids, k)
			continue
		}
		kids = flushRun(kids, run)
		run = nil
		kids = append(kids, k)
	}
	return flushRun(kids, run)
}

// flushRun appends the anonymous block run to kids, or only its
// out-of-flow children when it has no other content.
func flushRun(kids []*Box, run *Box) []*Box {
	if run == nil {
		return kids
	}
	if runHasContent(run) {
		run.InlineKids = true
		return append(kids, run)
	}
	for _, k := range run.Kids {
		if k.outOfFlow() {
			kids = append(kids, k)
		}
	}
	return kids
}

func runHasContent(run *Box) bool {
	for _, k := range run.Kids {
		if (k.Kind != KText || !ascii.IsAllSpace(k.Text)) && !k.outOfFlow() {
			return true
		}
	}
	return false
}

func eachCell(b *Box, fn func(*Box)) {
	for _, k := range b.Kids {
		if k.Kind != KBlock {
			continue
		}
		switch k.St.Display {
		case displayTableCell:
			fn(k)
		case displayTableRow, displayTableRowGroup, displayTableHeaderGroup, displayTableFooterGroup:
			eachCell(k, fn)
		default: // captions and stray boxes hold no cells
		}
	}
}

func (c *ctx) buildImage(b *Box) *Box {
	if c.cfg.NoImages {
		return c.unloadedImage(b)
	}
	src := c.resolveURL(b.Node.Attr("src"))
	if src != "" && c.cfg.ImageSize != nil {
		if w, h, ok := c.cfg.ImageSize(src); ok && w > 0 && h > 0 {
			b.Kind, b.Src, b.IW, b.IH = KImage, src, float64(w), float64(h)
			return b
		}
	}
	return c.brokenImage(b)
}

// brokenImage lays out an image that cannot be loaded as QtWebKit does:
// with alt text, a box sized to the text (without the aspect ratio of the
// text box) whose content is outlined in light gray and holds the text
// only where it fits inside the outline; otherwise the space reserved for
// it, if any.
func (c *ctx) brokenImage(b *Box) *Box {
	if alt := b.Node.Attr("alt"); alt != "" {
		return c.altBox(b, alt)
	}
	if !b.St.W.set() && !b.St.H.set() {
		return nil
	}
	b.Kind = KBlock
	if b.St.Display == displayInline {
		b.St.Display = displayInlineBlock
	}
	return b
}

// controlDefaults gives form controls their native look in the parts the
// author's style does not declare: as in QtWebKit, "border:none" or
// "padding:0" is a style, not a missing one.
func (c *ctx) controlDefaults(st *Style, button bool, decl *css.Computed) {
	if st.Display == displayInline {
		st.Display = displayInlineBlock
	}
	if !declares(decl, borderLonghands) {
		controlBorder(st)
	}
	if !declares(decl, paddingLonghands) {
		h := 2.0
		if button {
			h = 6
		}
		st.Padding = [4]Length{{V: 1}, {V: h}, {V: 1}, {V: h}}
	}
	if !declares(decl, backgroundLonghands) && !c.cfg.NoBackground {
		if button {
			st.BgColor = Color{R: 0.94, G: 0.94, B: 0.94, A: 1}
		} else {
			st.BgColor = Color{R: 1, G: 1, B: 1, A: 1}
		}
	}
}

// The longhands whose declaration turns off a part of a control's native look.
var (
	borderLonghands = []string{
		"border-top-style", "border-right-style", "border-bottom-style", "border-left-style",
		"border-top-width", "border-right-width", "border-bottom-width", "border-left-width",
	}
	paddingLonghands    = []string{"padding-top", "padding-right", "padding-bottom", "padding-left"}
	marginLonghands     = []string{"margin-top", "margin-right", "margin-bottom", "margin-left"}
	backgroundLonghands = []string{"background-color", "background-image"}
)

// declares reports whether the cascade declares any of the properties.
func declares(decl *css.Computed, props []string) bool {
	return slices.ContainsFunc(props, decl.Has)
}

// controlBorder gives an unstyled form control its native border.
func controlBorder(st *Style) {
	for i := range st.BorderW {
		st.BorderW[i], st.BorderS[i], st.BorderC[i] = 1, borderSolid, Color{R: 0.46, G: 0.46, B: 0.46, A: 1}
	}
	if !st.rounded() {
		corner := [2]Length{{V: 2}, {V: 2}}
		st.Radius = [4][2]Length{corner, corner, corner, corner}
	}
}

// controlText is the text a form control shows.
type controlText struct {
	text        string
	placeholder bool // text is the placeholder, drawn grey
	button      bool // the control is a button
}

func (c *ctx) buildControl(b *Box, decl *css.Computed) *Box {
	n, st := b.Node, b.St
	b.Kind = KBlock
	var ctl controlText
	switch n.Tag {
	case elemInput:
		typ := ascii.ToLower(n.Attr("type"))
		switch typ {
		case "hidden", "image", "file", "range", "color":
			return nil
		case "checkbox", "radio":
			return c.buildCheck(b, typ, decl)
		}
		ctl = c.inputText(b, typ)
	case elemSelect:
		ctl.text = selectedOption(n)
		st.WhiteSpace = wsPre
	case elemTextarea:
		ctl = c.textareaText(b)
	}
	c.controlDefaults(st, ctl.button, decl)
	c.controlContent(b, ctl)
	return b
}

// buildCheck builds a checkbox or radio button.
func (c *ctx) buildCheck(b *Box, typ string, decl *css.Computed) *Box {
	n, st := b.Node, b.St
	b.Kind = KCheck
	b.Radio = typ == "radio"
	b.Checked = n.HasAttr("checked")
	if !declares(decl, marginLonghands) {
		st.Margin = [4]Length{{V: 3}, {V: 3}, {V: 3}, {V: 4}}
	}
	if c.cfg.Forms && !b.Radio {
		b.Field = &formField{name: n.Attr("name")}
	}
	return b
}

// inputText sets up a button or text <input> and returns its text.
func (c *ctx) inputText(b *Box, typ string) controlText {
	n := b.Node
	var ctl controlText
	switch typ {
	case "submit", "reset", "button":
		ctl.button = true
		ctl.text = n.Attr("value")
		if ctl.text == "" && typ != "button" {
			ctl.text = strings.ToUpper(typ[:1]) + typ[1:]
		}
	default:
		ctl = c.textInput(b, typ)
	}
	b.St.WhiteSpace = wsPre
	return ctl
}

// textInput sets up a text-like <input> and returns its text.
func (c *ctx) textInput(b *Box, typ string) controlText {
	n, st := b.Node, b.St
	ctl := controlText{text: n.Attr("value")}
	if typ == "password" {
		ctl.text = strings.Repeat("•", utf8.RuneCountInString(ctl.text))
	}
	if ctl.text == "" {
		ctl.text, ctl.placeholder = n.Attr("placeholder"), true
	}
	if st.W.auto() {
		st.W = Length{V: attrCount(n, "size", 20) * st.FontSize * 0.55}
	}
	if c.cfg.Forms {
		b.Field = &formField{name: n.Attr("name"), value: n.Attr("value")}
		ctl.text = ""
	}
	return ctl
}

// attrCount returns the positive integer attribute k of n, or def.
func attrCount(n *dom.Node, k string, def float64) float64 {
	if v, err := strconv.Atoi(n.Attr(k)); err == nil && v > 0 {
		return float64(v)
	}
	return def
}

// selectedOption returns the text of the selected (or first) option of a
// <select>.
func selectedOption(n *dom.Node) string {
	text := ""
	for _, o := range n.FindAll("option") {
		if text == "" || o.HasAttr("selected") {
			text = strings.TrimSpace(o.Text())
		}
		if o.HasAttr("selected") {
			break
		}
	}
	return text
}

// textareaText sets up a <textarea> and returns its text.
func (c *ctx) textareaText(b *Box) controlText {
	n, st := b.Node, b.St
	ctl := controlText{text: strings.TrimPrefix(n.Text(), "\n")}
	if ctl.text == "" {
		ctl.text, ctl.placeholder = n.Attr("placeholder"), true
	}
	st.WhiteSpace = wsPreWrap
	if st.W.auto() {
		st.W = Length{V: attrCount(n, "cols", 20) * st.FontSize * 0.6}
	}
	if st.H.auto() && st.MinH.V == 0 {
		st.MinH = Length{V: attrCount(n, "rows", 2) * st.FontSize * 1.2}
	}
	if c.cfg.Forms {
		b.Field = &formField{name: n.Attr("name"), value: ctl.text, multiline: true}
		if ctl.placeholder {
			b.Field.value = ""
		}
		ctl.text = ""
	}
	return ctl
}

// controlContent sizes a form control and gives it its text.
func (c *ctx) controlContent(b *Box, ctl controlText) {
	st := b.St
	if st.MinH.V == 0 && st.H.auto() {
		// keep empty controls one line tall
		_, _, lh := c.metrics(st)
		st.MinH = Length{V: lh}
	}
	if ctl.text != "" {
		ts := st
		if ctl.placeholder {
			cp := *st
			cp.Color = Color{R: 0.46, G: 0.46, B: 0.46, A: 1}
			ts = &cp
		}
		b.Kids = []*Box{{Kind: KText, St: ts, Text: ctl.text}}
	}
	b.InlineKids = true
}

// MarkerKind is the kind of marker a list item draws.
type MarkerKind uint8

// The marker kinds: markerText draws Box.Marker, the others a shape.
const (
	markerNone MarkerKind = iota
	markerText
	markerDisc
	markerCircle
	markerSquare
)

// listMarker returns the marker of list item n in list style typ.
func listMarker(typ ListStyle, n int) (marker string, kind MarkerKind) {
	switch typ {
	case listNone:
		return "", markerNone
	case listDisc:
		return "", markerDisc
	case listCircle:
		return "", markerCircle
	case listSquare:
		return "", markerSquare
	default:
		return numberMarker(typ, n), markerText
	}
}

// numberMarker is the text of the marker of list item n in a numbered
// list style.
func numberMarker(typ ListStyle, n int) string {
	switch typ {
	case listDecimalLeadingZero:
		if n >= 0 && n < 10 {
			return "0" + strconv.Itoa(n) + "."
		}
	case listLowerAlpha:
		return alpha(n, 'a') + "."
	case listUpperAlpha:
		return alpha(n, 'A') + "."
	case listLowerRoman:
		return strings.ToLower(roman(n)) + "."
	case listUpperRoman:
		return roman(n) + "."
	default: // decimal
	}
	return strconv.Itoa(n) + "."
}

func alpha(n int, base rune) string {
	if n <= 0 {
		return strconv.Itoa(n)
	}
	var out []rune
	for n > 0 {
		n--
		out = append([]rune{base + rune(n%26)}, out...)
		n /= 26
	}
	return string(out)
}

func roman(n int) string {
	if n <= 0 || n >= 4000 {
		return strconv.Itoa(n)
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}

// flexItems turns the children of a flex container into flex items: every
// element child is blockified and each run of text gets an anonymous item.
func (c *ctx) flexItems(b *Box) {
	var kids []*Box
	var run *Box
	for _, k := range b.Kids {
		if k.Kind == KText || k.Kind == KBreak {
			kids, run = c.flexText(b, k, kids, run)
			continue
		}
		run = nil
		if k.St.Position != posAbsolute {
			c.blockifyFlexItem(k)
		}
		kids = append(kids, k)
	}
	b.Kids = kids
}

// flexText adds the text or break k of flex container b to the anonymous
// item run, starting one at non-blank text, and returns kids and run.
func (c *ctx) flexText(b, k *Box, kids []*Box, run *Box) (newKids []*Box, newRun *Box) {
	if k.Kind == KText && !ascii.IsAllSpace(k.Text) {
		if run == nil {
			run = c.anon(b.St, displayBlock)
			run.InlineKids, run.flexItem = true, true
			kids = append(kids, run)
		}
		run.Kids = append(run.Kids, k)
	} else if run != nil {
		run.Kids = append(run.Kids, k)
	}
	return kids, run
}

// blockifyFlexItem makes the in-flow child k of a flex container a
// block-level flex item.
func (c *ctx) blockifyFlexItem(k *Box) {
	k.St.Float = floatNone
	k.flexItem = true
	switch k.St.Display {
	case displayInlineTable:
		k.St.Display = displayTable
	case displayInlineFlex:
		k.St.Display = displayFlex
	case displayInline, displayInlineBlock:
		k.St.Display = displayBlock
		if k.Kind == KInline {
			k.Kind = KBlock
			c.fixup(k)
		}
	default: // already block-level
	}
}

// unloadedImage lays out an image that is not loaded because images are
// off, as wkhtmltopdf --no-images does: an empty box of the specified width
// and height, each 0 when not given (there is no intrinsic size or ratio),
// with no alt text and no outline.
func (c *ctx) unloadedImage(b *Box) *Box {
	st := *b.St
	if !st.W.set() {
		st.W = Length{}
	}
	if !st.H.set() {
		st.H = Length{}
	}
	if st.Display == displayInline {
		st.Display = displayInlineBlock
	}
	b.Kind, b.St = KBlock, &st
	return b
}

// altBox turns the image b into the outlined box of its alt text.
func (c *ctx) altBox(b *Box, alt string) *Box {
	st := *b.St
	f := c.face(&st)
	// QtWebKit sizes the box by the alt text's width rounded to whole pixels.
	tw := pixelRound(c.textWidth(&st, f, alt))
	th := pixelCeil(f.Ascent()*st.FontSize/1000) + pixelCeil(f.Descent()*st.FontSize/1000)
	if !st.W.set() {
		st.W = Length{V: max(4, min(tw, 1024))}
	}
	if !st.H.set() {
		st.H = Length{V: max(4, min(th, 256))}
	}
	if st.Display == displayInline {
		st.Display = displayInlineBlock
	}
	b.Kind, b.St, b.brokenAlt = KBlock, &st, true
	if st.W.U == UPx && st.W.V-2 >= tw && (st.H.U != UPx || st.H.V >= th) {
		b.InlineKids = true
		b.Kids = []*Box{{Kind: KText, St: &st, Text: alt, Link: b.Link}}
	}
	return b
}
