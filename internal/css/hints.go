package css

import (
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

var (
	sizedTags     = ascii.Words("img table td th col hr canvas iframe embed object video")
	alignTags     = ascii.Words("p div h1 h2 h3 h4 h5 h6 td th tr thead tbody tfoot caption col colgroup")
	valignTags    = ascii.Words("td th tr thead tbody tfoot col colgroup")
	bgcolorTags   = ascii.Words("body table thead tbody tfoot tr td th")
	fontSizes1to7 = [8]string{"", "10px", "13px", "16px", "18px", "24px", "32px", "48px"}
)

// dimAttr converts an HTML dimension attribute to a CSS length: a bare
// number is pixels, a trailing % is kept. Unparseable values yield "".
func dimAttr(v string) string {
	v = strings.TrimSpace(v)
	i := 0
	for i < len(v) && (ascii.IsDigit(v[i]) || v[i] == '.') {
		i++
	}
	// An absent attribute returns before ParseFloat, whose error allocates
	// (TestMatchesReusesScratch counts the allocations of a cached Compute).
	if i == 0 {
		return ""
	}
	if _, err := strconv.ParseFloat(v[:i], 64); err != nil {
		return ""
	}
	num := strings.TrimSuffix(v[:i], ".") // QtWebKit reads "300." as 300
	if strings.HasPrefix(v[i:], "%") {
		return num + "%"
	}
	return num + "px"
}

// intAttr parses the leading non-negative integer of an attribute value.
func intAttr(v string) (int, bool) {
	v = strings.TrimSpace(v)
	i := 0
	for i < len(v) && i < 6 && ascii.IsDigit(v[i]) {
		i++
	}
	if i == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(v[:i])
	return n, err == nil
}

// colorAttr normalizes a legacy color attribute, adding the '#' that old
// markup often omits.
func colorAttr(v string) string {
	v = ascii.ToLower(strings.TrimSpace(v))
	if len(v) != 3 && len(v) != 6 {
		return v
	}
	for i := 0; i < len(v); i++ {
		if !ascii.IsHex(v[i]) {
			return v
		}
	}
	return "#" + v
}

// enclosingTable returns the table a cell belongs to.
func enclosingTable(cell *dom.Node) *dom.Node {
	n := cell.Parent
	for i := 0; i < 3 && n != nil && n.Type == dom.ElementNode; i++ {
		switch n.Tag {
		case tagTable:
			return n
		case "tr", "thead", "tbody", "tfoot":
			n = n.Parent
		default:
			return nil
		}
	}
	return nil
}

// tableBorder returns the pixel width requested by a table's border
// attribute; a valueless or unparseable attribute means 1.
func tableBorder(t *dom.Node) int {
	if !t.HasAttr("border") {
		return 0
	}
	if n, ok := intAttr(t.Attr("border")); ok {
		return n
	}
	return 1
}

// hintList collects the declarations of presentational hints.
type hintList []Declaration

func (h *hintList) add(name, value string) {
	if strings.IndexByte(value, pendingMark) >= 0 {
		return // a raw marker byte would forge a pending value
	}
	*h = append(*h, Declaration{Name: name, Value: value})
}

// box adds prefix+side+suffix: value for each of the four sides.
func (h *hintList) box(prefix, suffix, value string) {
	for _, s := range sides {
		h.add(prefix+s+suffix, value)
	}
}

// hintAttr returns the trimmed, lower-cased value of an attribute.
func hintAttr(n *dom.Node, name string) string {
	return ascii.ToLower(strings.TrimSpace(n.Attr(name)))
}

// presentationalHints maps legacy HTML presentation attributes of n to
// longhand declarations.
func presentationalHints(n *dom.Node) []Declaration {
	cell := n.Tag == "td" || n.Tag == "th"
	if len(n.Attrs) == 0 && !cell {
		return nil
	}
	var h hintList
	h.sizeHints(n)
	h.colorHints(n)
	h.alignHints(n.Tag, hintAttr(n, "align"))
	if valignTags.Has(n.Tag) {
		h.valignHints(hintAttr(n, "valign"))
	}
	h.tagHints(n)
	return h
}

// tagHints adds the hints that only one kind of element has.
func (h *hintList) tagHints(n *dom.Node) {
	switch n.Tag {
	case tagTable:
		h.tableHints(n)
	case "td", "th":
		h.cellHints(n)
	case tagFont:
		h.fontHints(n)
	case "br":
		h.clearHints(hintAttr(n, "clear"))
	case "ul", "ol", "li":
		h.listTypeHints(n)
	case "body":
		h.bodyMarginHints(n)
	case "img":
		h.imgHints(n)
	}
}

// bodyMarginHints adds the margins of the legacy body attributes, as
// WebKit maps them: marginwidth and marginheight set both sides, the
// others one.
func (h *hintList) bodyMarginHints(n *dom.Node) {
	for _, m := range [...]struct{ attr, side string }{
		{"marginwidth", kwLeft},
		{"marginwidth", kwRight},
		{"marginheight", kwTop},
		{"marginheight", kwBottom},
		{"leftmargin", kwLeft},
		{"rightmargin", kwRight},
		{"topmargin", kwTop},
		{"bottommargin", kwBottom},
	} {
		if v := dimAttr(n.Attr(m.attr)); v != "" {
			h.add("margin-"+m.side, v)
		}
	}
}

// imgHints adds the border, hspace and vspace hints of an image.
func (h *hintList) imgHints(n *dom.Node) {
	if b, ok := intAttr(n.Attr("border")); ok {
		h.box("border-", "-width", strconv.Itoa(b)+"px")
		h.box("border-", "-style", "solid")
	}
	if v := dimAttr(n.Attr("hspace")); v != "" {
		h.add("margin-left", v)
		h.add("margin-right", v)
	}
	if v := dimAttr(n.Attr("vspace")); v != "" {
		h.add("margin-top", v)
		h.add("margin-bottom", v)
	}
}

// listTypeHints adds the hint of a list or list item's type attribute, as
// QtWebKit maps it: ol takes only the case-sensitive numbering letters, ul
// any list-style-type keyword, and li either.
func (h *hintList) listTypeHints(n *dom.Node) {
	v := strings.TrimSpace(n.Attr("type"))
	if t, ok := listNumberings[v]; ok && n.Tag != "ul" {
		h.add("list-style-type", t)
		return
	}
	if v = ascii.ToLower(v); n.Tag != "ol" && listStyleTypes.Has(v) {
		h.add("list-style-type", v)
	}
}

// sizeHints adds the hidden, width and height hints.
func (h *hintList) sizeHints(n *dom.Node) {
	tag := n.Tag
	if n.HasAttr("hidden") {
		h.add("display", kwNone)
	}
	if sizedTags.Has(tag) {
		h.dimHint(n, propWidth)
	}
	if sizedTags.Has(tag) || tag == "tr" {
		h.dimHint(n, propHeight)
	}
}

// dimHint adds the hint of n's width or height attribute. A cell ignores
// one under 1, as in WebKit and HTML.
func (h *hintList) dimHint(n *dom.Node, prop string) {
	v := dimAttr(n.Attr(prop))
	if v == "" || (n.Tag == "td" || n.Tag == "th") && dimBelowOne(v) {
		return
	}
	h.add(prop, v)
}

// dimBelowOne reports whether a dimension from dimAttr is under 1.
func dimBelowOne(v string) bool {
	f, err := strconv.ParseFloat(strings.TrimRight(v, "px%"), 64)
	return err == nil && f < 1
}

// valignHints adds the hint of a (lower-cased) valign attribute.
func (h *hintList) valignHints(v string) {
	switch v {
	case kwTop, kwMiddle, kwBottom, "baseline":
		h.add("vertical-align", v)
	}
}

// clearHints adds the hint of a (lower-cased) br clear attribute.
func (h *hintList) clearHints(v string) {
	switch v {
	case kwLeft, kwRight, "both":
		h.add("clear", v)
	case kwAll:
		h.add("clear", "both")
	}
}

// colorHints adds the bgcolor and body text hints.
func (h *hintList) colorHints(n *dom.Node) {
	tag := n.Tag
	if bgcolorTags.Has(tag) {
		if v := colorAttr(n.Attr("bgcolor")); v != "" {
			h.add("background-color", v)
		}
	}
	if tag == "body" {
		if v := colorAttr(n.Attr("text")); v != "" {
			h.add(propColor, v)
		}
	}
}

// alignHints adds the hints of a (lower-cased) align attribute.
func (h *hintList) alignHints(tag, v string) {
	if v == "" {
		return
	}
	switch {
	case alignTags.Has(tag):
		h.blockAlignHints(v)
	case tag == tagTable:
		switch v {
		case kwLeft, kwRight:
			h.add("float", v)
		case kwCenter:
			h.add("margin-left", kwAuto)
			h.add("margin-right", kwAuto)
		}
	case tag == "img":
		h.imgAlignHints(v)
	case tag == "hr":
		h.hrAlignHints(v)
	}
}

// blockAlignHints adds the text-align hint of a block or cell. WebKit's
// -webkit- values also align block children, which an author's text-align
// does not.
func (h *hintList) blockAlignHints(v string) {
	switch v {
	case kwLeft, kwRight:
		h.add("text-align", "-webkit-"+v)
	case kwCenter, kwMiddle:
		h.add("text-align", "-webkit-center")
	case "justify":
		h.add("text-align", v)
	}
}

func (h *hintList) imgAlignHints(v string) {
	switch v {
	case kwLeft, kwRight:
		h.add("float", v)
	case kwTop, kwMiddle, kwBottom:
		h.add("vertical-align", strings.Replace(v, kwBottom, "baseline", 1))
	}
}

func (h *hintList) hrAlignHints(v string) {
	switch v {
	case kwLeft:
		h.add("margin-left", "0")
		h.add("margin-right", kwAuto)
	case kwRight:
		h.add("margin-left", kwAuto)
		h.add("margin-right", "0")
	}
}

// tableHints adds the border and cellspacing hints of a table.
func (h *hintList) tableHints(n *dom.Node) {
	if b := tableBorder(n); b > 0 {
		h.box("border-", "-width", strconv.Itoa(b)+"px")
		h.box("border-", "-style", "solid")
		h.box("border-", "-color", "gray")
	}
	if v, ok := intAttr(n.Attr("cellspacing")); ok {
		h.add("border-spacing", strconv.Itoa(v)+"px")
	}
}

// cellHints adds the nowrap hint of a table cell and the border and
// cellpadding hints inherited from its table.
func (h *hintList) cellHints(n *dom.Node) {
	if n.HasAttr("nowrap") {
		h.add("white-space", "nowrap")
	}
	t := enclosingTable(n)
	if t == nil {
		return
	}
	if tableBorder(t) > 0 {
		h.box("border-", "-width", "1px")
		h.box("border-", "-style", "solid")
		h.box("border-", "-color", "gray")
	}
	if v, ok := intAttr(t.Attr("cellpadding")); ok {
		h.box("padding-", "", strconv.Itoa(v)+"px")
	}
}

// fontHints adds the color, face and size hints of a font element.
func (h *hintList) fontHints(n *dom.Node) {
	if v := colorAttr(n.Attr("color")); v != "" {
		h.add(propColor, v)
	}
	if v := normValue(n.Attr("face"), ""); v != "" {
		h.add("font-family", v)
	}
	if v := strings.TrimSpace(n.Attr("size")); v != "" {
		size, err := strconv.Atoi(strings.TrimPrefix(v, "+"))
		if err == nil {
			if v[0] == '+' || v[0] == '-' {
				size += 3
			}
			h.add("font-size", fontSizes1to7[max(1, min(7, size))])
		}
	}
}

// listNumberings maps the case-sensitive numbering values of an ol or li
// type attribute to list-style-type.
var listNumberings = map[string]string{
	"1": "decimal",
	"a": "lower-alpha",
	"A": "upper-alpha",
	"i": "lower-roman",
	"I": "upper-roman",
}

// listStyleTypes are the list-style-type keywords of QtWebKit's CSS parser.
var listStyleTypes = ascii.Words("disc circle square decimal decimal-leading-zero lower-roman upper-roman " +
	"lower-greek lower-alpha lower-latin upper-alpha upper-latin hebrew armenian georgian cjk-ideographic " +
	"hiragana katakana hiragana-iroha katakana-iroha none")
