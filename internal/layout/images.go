package layout

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// Resources lists, in document order and without duplicates, image URLs
// that Layout(doc, cfg) will pass to cfg.ImageSize: the sources of rendered
// <img> elements and the background images of rendered block-level boxes;
// and, with cfg.Fonts, the URLs of @font-face fonts that laying out the
// text of rendered elements will load (see font.Collection.Pending). It
// walks the elements the way build does, skipping what build skips, so the
// lists are a subset of what the layout asks for — never more, which lets a
// caller load them ahead of time without making requests the layout would
// not have made. It leaves out cases that depend on line layout
// (backgrounds of inline boxes) or on details it does not model (pseudo
// elements, images inside SVG, list markers).
//
// Only Cascade, ResolveURL, NoImages, NoBackground and Fonts of cfg are
// used.
func Resources(doc *dom.Node, cfg Config) (images, fonts []string) {
	html := doc
	if doc.Type != dom.ElementNode {
		html = doc.Find(elemHTML)
	}
	if html == nil || cfg.Cascade == nil {
		return nil, nil
	}
	c := &ctx{cfg: cfg, remSize: 16}
	c.remSize = c.computeStyle(cfg.Cascade.Compute(html), nil).FontSize
	w := &resourceWalker{c: c, seen: map[string]bool{}}
	w.walk(html, nil, nil)
	for _, k := range w.order {
		u := w.uses[k]
		for _, f := range cfg.Fonts.Pending(u.fam, k.weight, k.italic, strings.Join(u.text, "")) {
			w.add(&w.fonts, f)
		}
	}
	return w.images, w.fonts
}

// textKey groups the text of rendered elements by font-family list and
// style.
type textKey struct {
	fam    string
	weight int
	italic bool
}

// textUse is the text laid out in one font-family list and style.
type textUse struct {
	fam  []string
	text []string
}

// resourceWalker collects the resources of Resources.
type resourceWalker struct {
	c             *ctx
	seen          map[string]bool
	images, fonts []string
	uses          map[textKey]*textUse
	order         []textKey
}

// add appends u to out unless it is empty or already listed.
func (w *resourceWalker) add(out *[]string, u string) {
	if u != "" && !w.seen[u] {
		w.seen[u] = true
		*out = append(*out, u)
	}
}

func (w *resourceWalker) resolve(u string) string {
	if u != "" && w.c.cfg.ResolveURL != nil {
		return w.c.cfg.ResolveURL(u)
	}
	return u
}

func (w *resourceWalker) walk(n *dom.Node, ps *Style, pv *varEnv) {
	cfg := &w.c.cfg
	if n.Type == dom.TextNode && cfg.Fonts != nil && ps != nil && strings.TrimSpace(n.Data) != "" {
		w.text(n, ps)
		return
	}
	if n.Type != dom.ElementNode {
		return
	}
	st, vars := w.c.sharedStyleEnv(cfg.Cascade.Compute(n), ps, pv)
	if st.Display == displayNone || !w.element(n, st) {
		return
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		w.walk(ch, st, vars)
	}
}

// element records the images of the rendered element n, styled st, and
// reports whether its children are built.
func (w *resourceWalker) element(n *dom.Node, st *Style) bool {
	cfg := &w.c.cfg
	switch n.Tag {
	case elemImg: // buildImage
		if !cfg.NoImages {
			w.add(&w.images, w.resolve(n.Attr("src")))
		}
		return false
	case elemBr, elemWbr, elemInput, elemSelect, elemTextarea,
		elemSVG, "canvas", "iframe", "video", "audio", "object", "embed", "math":
		return false // no children are built
	}
	// boxItem, reached through layoutBlock (or the row painting of a
	// table) for every decorated block-level box that is not hidden.
	if !cfg.NoBackground && st.BgImage != "" && st.Visibility != visHidden && paintsBackground(st.Display) {
		w.add(&w.images, w.resolve(st.BgImage))
	}
	return true
}

// text records the text of the text node n, styled ps.
func (w *resourceWalker) text(n *dom.Node, ps *Style) {
	k := textKey{strings.Join(ps.Family, ","), ps.FontWeight(), ps.Italic}
	u := w.uses[k]
	if u == nil {
		if w.uses == nil {
			w.uses = map[textKey]*textUse{}
		}
		u = &textUse{fam: ps.Family}
		w.uses[k] = u
		w.order = append(w.order, k)
	}
	u.text = append(u.text, transform(n.Data, ps.TextTransform))
}

// paintsBackground reports whether a box of the given display paints its
// background image as a block-level box.
func paintsBackground(display Display) bool {
	switch display {
	case displayBlock, displayListItem, displayInlineBlock, displayFlex, displayInlineFlex,
		displayTable, displayInlineTable, displayTableCell, displayTableCaption, displayTableRow:
		return true
	default:
		return false
	}
}
