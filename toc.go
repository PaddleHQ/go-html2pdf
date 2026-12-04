package html2pdf

import (
	"encoding/xml"
	"fmt"
	"html"
	"math"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// outlineItem is a node of the document outline (PDF bookmarks), which
// also feeds the table of contents.
type outlineItem struct {
	title string
	level int
	page  int     // document page index
	y     float64 // position on the page, points
	kids  []*outlineItem

	// headings only
	obj        *objState
	localPage  int
	hx, hw, hh float64 // heading box in px, for back links
	backPage   int
	backY      float64
}

// layoutTOCs assigns page numbers, builds the outline and lays out the
// table-of-contents objects. A TOC's length changes the page numbers it
// prints, so this iterates until the page counts are stable.
func (r *run) layoutTOCs() error {
	var tocs []*objState
	for _, st := range r.objs {
		if st.o.kind == kindTOC {
			tocs = append(tocs, st)
			st.pages = 1
		}
	}
	for range 5 {
		r.number()
		changed, err := r.layoutTOCPass(tocs)
		if err != nil {
			return err
		}
		if !changed {
			break
		}
	}
	r.number()
	for i, it := range r.flat {
		it.backPage = -1
		for _, st := range tocs {
			if p, y, ok := r.dest(st, fmt.Sprintf("__tocback_%d", i)); ok {
				it.backPage, it.backY = p, y
				break
			}
		}
	}
	return nil
}

// number assigns each object its first page in the document, counts the
// pages and rebuilds the outline.
func (r *run) number() {
	n := 0
	for _, st := range r.objs {
		st.first = n
		n += st.pages
	}
	r.total = n
	r.buildOutline()
}

// layoutTOCPass lays out the TOC objects with the current page numbers and
// reports whether any of them changed length.
func (r *run) layoutTOCPass(tocs []*objState) (bool, error) {
	changed := false
	for _, st := range tocs {
		prev := st.pages
		st.title = or(st.o.toc.HeaderText, "Table of Contents")
		st.doc = dom.Parse(r.tocHTML(st))
		st.cascade = nil
		if err := r.layoutObject(st); err != nil {
			return false, err
		}
		changed = changed || st.pages != prev
	}
	return changed, nil
}

func (r *run) buildOutline() {
	r.outline, r.flat = nil, nil
	depth := or(r.g.OutlineDepth, 4)
	for _, st := range r.objs {
		switch st.o.kind {
		case kindCover:
			continue
		case kindTOC:
			r.outline = append(r.outline, &outlineItem{title: or(st.o.toc.HeaderText, "Table of Contents"), page: st.first, y: r.mt})
			continue
		case kindPage:
		}
		if st.o.opts.ExcludeFromOutline {
			continue
		}
		top := &outlineItem{title: or(st.title, st.o.input), page: st.first, y: r.mt}
		r.outline = append(r.outline, top)
		stack := []*outlineItem{top}
		for _, h := range st.headings {
			for len(stack) > 1 && stack[len(stack)-1].level >= h.level {
				stack = stack[:len(stack)-1]
			}
			if len(stack) > depth {
				continue
			}
			it := &outlineItem{
				title: h.title, level: h.level, page: st.first + h.page, y: r.mt + h.y*st.scale,
				obj: st, localPage: h.page, hx: h.x, hw: h.w, hh: h.h, backPage: -1,
			}
			parent := stack[len(stack)-1]
			parent.kids = append(parent.kids, it)
			stack = append(stack, it)
			r.flat = append(r.flat, it)
		}
	}
}

// tocHTML generates the table of contents document. Its structure and
// styling follow wkhtmltopdf's default TOC style sheet.
func (r *run) tocHTML(st *objState) string {
	t := &st.o.toc
	title := html.EscapeString(or(t.HeaderText, "Table of Contents"))
	index := map[*outlineItem]int{}
	for i, it := range r.flat {
		index[it] = i
	}
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html><head><title>" + title + "</title><style>\n")
	b.WriteString("h1 {text-align: center; font-size: 20px; font-family: arial;}\n")
	if !t.DisableDottedLines {
		b.WriteString("div {border-bottom: 1px dashed rgb(200,200,200);}\n")
	}
	b.WriteString("span {float: right;}\nli {list-style: none;}\n")
	b.WriteString("ul {font-size: 20px; font-family: arial; padding-left: 0em; margin: 0;}\n")
	fmt.Fprintf(&b, "ul ul {font-size: %g%%; padding-left: %s;}\n", math.Round(or(t.TextSizeShrink, 0.8)*1000)/10,
		html.EscapeString(or(t.LevelIndentation, "1em")))
	b.WriteString("a {text-decoration: none; color: black;}\n</style></head><body>\n<h1>" + title + "</h1>\n")
	var write func(items []*outlineItem)
	write = func(items []*outlineItem) {
		b.WriteString("<ul>")
		for _, it := range items {
			i := index[it]
			b.WriteString("<li><div><a")
			if !t.DisableLinks {
				fmt.Fprintf(&b, ` href="#__toc_%d"`, i)
			}
			fmt.Fprintf(&b, ` name="__tocback_%d">%s</a> <span>%d</span></div>`, i, html.EscapeString(it.title),
				it.page+1+it.obj.o.opts.PageOffset)
			if len(it.kids) > 0 {
				write(it.kids)
			}
			b.WriteString("</li>\n")
		}
		b.WriteString("</ul>")
	}
	var entries []*outlineItem
	for _, top := range r.outline {
		entries = append(entries, top.kids...)
	}
	write(entries)
	b.WriteString("</body></html>")
	return b.String()
}

// xmlEscape escapes s for an XML attribute value. Unlike html.EscapeString
// it also escapes the control characters XML does not allow.
func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s)) // a strings.Builder does not fail
	return b.String()
}

// outlineXML renders the outline in wkhtmltopdf's --dump-outline format.
func (r *run) outlineXML() string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<outline xmlns=\"http://wkhtmltopdf.org/outline\">\n")
	index := map[*outlineItem]int{}
	for i, it := range r.flat {
		index[it] = i
	}
	var write func(items []*outlineItem, indent string)
	write = func(items []*outlineItem, indent string) {
		for _, it := range items {
			link, back := "", ""
			if i, ok := index[it]; ok {
				link, back = fmt.Sprintf("__toc_%d", i), fmt.Sprintf("__tocback_%d", i)
			}
			fmt.Fprintf(&b, `%s<item title="%s" page="%d" link="%s" backLink="%s"`, indent, xmlEscape(it.title), it.page+1, link, back)
			if len(it.kids) == 0 {
				b.WriteString("/>\n")
				continue
			}
			b.WriteString(">\n")
			write(it.kids, indent+"  ")
			b.WriteString(indent + "</item>\n")
		}
	}
	write(r.outline, "  ")
	b.WriteString("</outline>\n")
	return b.String()
}
