package css

import (
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

var (
	sizedTags     = wordSet("img table td th col hr canvas iframe embed object video")
	alignTags     = wordSet("p div h1 h2 h3 h4 h5 h6 td th tr thead tbody tfoot caption col colgroup")
	valignTags    = wordSet("td th tr thead tbody tfoot col colgroup")
	bgcolorTags   = wordSet("body table thead tbody tfoot tr td th")
	fontSizes1to7 = [8]string{"", "10px", "13px", "16px", "18px", "24px", "32px", "48px"}
)

// dimAttr converts an HTML dimension attribute to a CSS length: a bare
// number is pixels, a trailing % is kept. Unparseable values yield "".
func dimAttr(v string) string {
	v = strings.TrimSpace(v)
	i := 0
	for i < len(v) && (isDigit(v[i]) || v[i] == '.') {
		i++
	}
	// i == 0 (typically an absent attribute) is checked first because a
	// failed ParseFloat allocates its error.
	if i == 0 {
		return ""
	}
	if _, err := strconv.ParseFloat(v[:i], 64); err != nil {
		return ""
	}
	if strings.HasPrefix(v[i:], "%") {
		return v[:i] + "%"
	}
	return v[:i] + "px"
}

// intAttr parses the leading non-negative integer of an attribute value.
func intAttr(v string) (int, bool) {
	v = strings.TrimSpace(v)
	i := 0
	for i < len(v) && i < 6 && isDigit(v[i]) {
		i++
	}
	if i == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(v[:i])
	return n, err == nil
}

// colorAttr normalises a legacy color attribute, adding the '#' that old
// markup often omits.
func colorAttr(v string) string {
	v = lower(strings.TrimSpace(v))
	if len(v) != 3 && len(v) != 6 {
		return v
	}
	for i := 0; i < len(v); i++ {
		if !isHex(v[i]) {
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
	v, ok := t.Attrs["border"]
	if !ok {
		return 0
	}
	if n, ok := intAttr(v); ok {
		return n
	}
	return 1
}

// hintList collects the declarations of presentational hints.
type hintList []Declaration

func (h *hintList) add(name, value string) {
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
	return lower(strings.TrimSpace(n.Attrs[name]))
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
	if valignTags[n.Tag] {
		h.valignHints(hintAttr(n, "valign"))
	}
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
	}
	return h
}

// listTypeHints adds the hint of a list or list item's type attribute.
func (h *hintList) listTypeHints(n *dom.Node) {
	// The type attribute is case-sensitive: "a" and "A" differ.
	if t, ok := listTypes[strings.TrimSpace(n.Attrs["type"])]; ok {
		h.add("list-style-type", t)
	}
}

// sizeHints adds the hidden, width and height hints.
func (h *hintList) sizeHints(n *dom.Node) {
	tag := n.Tag
	if n.HasAttr("hidden") {
		h.add("display", kwNone)
	}
	if sizedTags[tag] {
		if v := dimAttr(n.Attrs["width"]); v != "" {
			h.add(propWidth, v)
		}
	}
	if sizedTags[tag] || tag == "tr" {
		if v := dimAttr(n.Attrs["height"]); v != "" {
			h.add(propHeight, v)
		}
	}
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
	if bgcolorTags[tag] {
		if v := colorAttr(n.Attrs["bgcolor"]); v != "" {
			h.add("background-color", v)
		}
	}
	if tag == "body" {
		if v := colorAttr(n.Attrs["text"]); v != "" {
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
	case alignTags[tag]:
		switch v {
		case kwLeft, kwRight, kwCenter, "justify":
			h.add("text-align", v)
		case kwMiddle:
			h.add("text-align", kwCenter)
		}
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
	if v, ok := intAttr(n.Attrs["cellspacing"]); ok {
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
	if v, ok := intAttr(t.Attrs["cellpadding"]); ok {
		h.box("padding-", "", strconv.Itoa(v)+"px")
	}
}

// fontHints adds the color, face and size hints of a font element.
func (h *hintList) fontHints(n *dom.Node) {
	if v := colorAttr(n.Attrs["color"]); v != "" {
		h.add(propColor, v)
	}
	if v := normValue(n.Attrs["face"], ""); v != "" {
		h.add("font-family", v)
	}
	if v := strings.TrimSpace(n.Attrs["size"]); v != "" {
		size, err := strconv.Atoi(strings.TrimPrefix(v, "+"))
		if err == nil {
			if v[0] == '+' || v[0] == '-' {
				size += 3
			}
			h.add("font-size", fontSizes1to7[max(1, min(7, size))])
		}
	}
}

// listTypes maps the type attribute of a list or list item, which is
// case-sensitive, to list-style-type.
var listTypes = map[string]string{
	"1":      "decimal",
	"a":      "lower-alpha",
	"A":      "upper-alpha",
	"i":      "lower-roman",
	"I":      "upper-roman",
	kwDisc:   kwDisc,
	"circle": "circle",
	"square": "square",
	kwNone:   kwNone,
}
