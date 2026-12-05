package css

import (
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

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
	*h = append(*h, Declaration{Name: name, Value: value})
}

// box adds prefix+side+suffix: value for each of the four sides.
func (h *hintList) box(prefix, suffix, value string) {
	for _, s := range sides {
		h.add(prefix+s+suffix, value)
	}
}

// presentationalHints maps legacy HTML presentation attributes of n to
// longhand declarations.
func presentationalHints(n *dom.Node) []Declaration {
	cell := n.Tag == "td" || n.Tag == "th"
	if len(n.Attrs) == 0 && !cell {
		return nil
	}
	var h hintList
	switch n.Tag {
	case tagTable:
		h.tableHints(n)
	case "td", "th":
		h.cellHints(n)
	}
	return h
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
