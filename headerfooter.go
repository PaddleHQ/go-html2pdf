package html2pdf

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// hfState is a prepared header or footer of one object.
type hfState struct {
	hf     *headerFooter
	header bool
	// HTML header/footer, parsed once and laid out per page
	doc   *dom.Node
	slots []hfSlot
	base  string
	ld    *loader
	// the cascade, built once per viewport width: only the slot texts change
	// from page to page
	cascade *css.Cascade
	cbase   string // base after the document's <base>
	vw      float64
	styles  *layout.StyleCache // shared by the per-page layouts
}

// hfSlot is the text of an element of an HTML header or footer that shows
// the variable name.
type hfSlot struct {
	text *dom.Node
	name string
}

// hfVars are the names substituted in headers and footers, in the order
// wkhtmltopdf documents them.
var hfVars = []string{
	"page", "frompage", "topage", "webpage", "section", "subsection", "date", "isodate",
	"time", "title", "doctitle", "sitepage", "sitepages",
}

func (r *run) docTitle() string {
	if r.g.Title != "" {
		return r.g.Title
	}
	for _, st := range r.objs {
		if st.o.kind != kindTOC && st.title != "" {
			return st.title
		}
	}
	return ""
}

// vars returns the substitution variables for a page of an object.
func (r *run) vars(st *objState, local int) map[string]string {
	o := &st.o.opts
	section, subsection := "", ""
	// the headings up to the first one on a later page
	if i := sort.Search(len(st.sections), func(i int) bool { return st.sections[i].maxPage > local }); i > 0 {
		section, subsection = st.sections[i-1].section, st.sections[i-1].subsection
	}
	webpage := st.o.input
	if webpage == "" {
		webpage = st.o.opts.BaseURL
	}
	v := map[string]string{
		"page":       strconv.Itoa(o.PageOffset + st.first + local + 1),
		"frompage":   strconv.Itoa(o.PageOffset + 1),
		"topage":     strconv.Itoa(o.PageOffset + r.total),
		"webpage":    webpage,
		"section":    section,
		"subsection": subsection,
		"date":       r.now.Format(or(r.g.DateFormat, "1/2/06")),
		"isodate":    r.now.Format("2006-01-02"),
		"time":       r.now.Format(or(r.g.TimeFormat, "3:04 PM")),
		"title":      st.title,
		"doctitle":   r.docTitle(),
		"sitepage":   strconv.Itoa(local + 1),
		"sitepages":  strconv.Itoa(st.pages),
	}
	for _, rep := range o.Replace {
		v[ascii.ToLower(rep.Name)] = rep.Value
	}
	return v
}

// hfSection is the [section] and [subsection] in effect after a heading,
// with the highest page of the headings up to it.
type hfSection struct {
	maxPage             int
	section, subsection string
}

// sections precomputes the running section titles, so that the variables
// of every page are found by binary search rather than a scan of all
// headings.
func sections(hs []heading) []hfSection {
	out := make([]hfSection, len(hs))
	var cur hfSection
	for i, h := range hs {
		cur.maxPage = max(cur.maxPage, h.page)
		switch h.level {
		case 1:
			cur.section, cur.subsection = h.title, ""
		case 2:
			cur.subsection = h.title
		}
		out[i] = cur
	}
	return out
}

var varRE = regexp.MustCompile(`\[([A-Za-z0-9_]+)\]`)

// substitute replaces [name] placeholders, case-insensitively.
func substitute(s string, vars map[string]string) string {
	if !strings.Contains(s, "[") {
		return s
	}
	return varRE.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := vars[ascii.ToLower(m[1:len(m)-1])]; ok {
			return v
		}
		return m
	})
}

// prepareHeaders loads HTML headers and footers and grows the top and
// bottom margins to fit them when the margins were not set explicitly.
func (r *run) prepareHeaders() error {
	needTop, needBottom := 0.0, 0.0
	for _, st := range r.objs {
		if st.o.kind == kindCover {
			continue
		}
		if err := r.prepareObjectHF(st, &needTop, &needBottom); err != nil {
			return err
		}
		if st.o.opts.DefaultHeader {
			needTop = max(needTop, 20*mm)
		}
	}
	if r.g.MarginTop == "" {
		r.mt = max(r.mt, needTop)
	}
	if r.g.MarginBottom == "" {
		r.mb = max(r.mb, needBottom)
	}
	return nil
}

// header returns the header of an object with DefaultHeader's texts and
// line filled in. It returns a copy: a Document may be written by several
// goroutines at once, so its options are never changed.
func (p *pageOptions) header() headerFooter {
	h := p.Header
	if p.DefaultHeader {
		h.Left, h.Right, h.Line = or(h.Left, "[webpage]"), or(h.Right, "[page]/[toPage]"), true
	}
	return h
}

// prepareObjectHF prepares the header and footer of an object, raising
// needTop and needBottom to the heights they need.
func (r *run) prepareObjectHF(st *objState, needTop, needBottom *float64) error {
	o := &st.o.opts
	for _, header := range []bool{true, false} {
		hf := o.Footer
		if header {
			hf = o.header()
		}
		if !hf.active() {
			continue
		}
		hs, height, err := r.prepareHF(st, &hf, header)
		if err != nil {
			return err
		}
		if header {
			st.header = hs
			*needTop = max(*needTop, height)
		} else {
			st.footer = hs
			*needBottom = max(*needBottom, height)
		}
	}
	return nil
}

// prepareHF prepares the header (or footer) hf of an object and returns
// its state and the height it needs, spacing included, in points.
func (r *run) prepareHF(st *objState, hf *headerFooter, header bool) (hs *hfState, height float64, err error) {
	hs = &hfState{hf: hf, header: header}
	if hf.HTML != "" {
		if height, err = r.loadHF(st, hs); err != nil {
			return nil, 0, err
		}
	} else {
		f := r.fonts.Match([]string{or(hf.FontName, "Arial")}, 400, false)
		height = (f.Ascent() + f.Descent()) * or(hf.FontSize, 12) / 1000
	}
	height += hf.Spacing * mm
	return hs, height, nil
}

// loadHF loads the HTML of a header or footer and returns its height in
// points, laid out with sample values for the variables.
func (r *run) loadHF(st *objState, hs *hfState) (float64, error) {
	o, hf := &st.o.opts, hs.hf
	ld, err := newLoader(r.ctx, r.g, o, &r.net)
	if err != nil {
		return 0, err
	}
	hs.base = ld.inputURL(hf.HTML)
	ld.local = strings.HasPrefix(hs.base, "file:")
	res := ld.fetch(hs.base, true)
	if res.err != nil {
		return 0, fmt.Errorf("html2pdf: failed to load %s: %w", hf.HTML, res.err)
	}
	hs.ld = ld
	sample := map[string]string{}
	for _, name := range hfVars {
		sample[name] = "1"
	}
	for _, rep := range o.Replace {
		sample[ascii.ToLower(rep.Name)] = "1"
	}
	hs.doc, hs.slots = parseHF(decodeText(res.data, res.contentType, o.Encoding, true), sample)
	lr, scale := r.layoutHF(st, hs, sample)
	if lr.Err != nil {
		return 0, lr.Err
	}
	return lr.Height * scale, nil
}

// parseHF parses an HTML header or footer. Following the convention of
// wkhtmltopdf's documentation, an element whose class is a variable name
// shows that variable's value (there is no JavaScript to read it from the
// query string): its content becomes a slot that layoutHF fills per page.
func parseHF(src string, vars map[string]string) (*dom.Node, []hfSlot) {
	doc := dom.Parse(src)
	var slots []hfSlot
	doc.Walk(func(n *dom.Node) bool {
		if n.Type != dom.ElementNode {
			return true
		}
		for _, cls := range n.Classes() {
			name := ascii.ToLower(cls)
			if vars[name] == "" {
				continue
			}
			for _, ch := range n.Children() {
				n.RemoveChild(ch)
			}
			t := dom.NewText("")
			n.AppendChild(t)
			slots = append(slots, hfSlot{text: t, name: name})
			return false
		}
		return true
	})
	return doc, slots
}

// layoutHF lays out an HTML header or footer for one page.
// styleCache returns the style cache that the per-page layouts share.
func (hs *hfState) styleCache() *layout.StyleCache {
	if hs.styles == nil {
		hs.styles = layout.NewStyleCache()
	}
	return hs.styles
}

func (r *run) layoutHF(st *objState, hs *hfState, vars map[string]string) (res *layout.Result, scale float64) {
	for _, sl := range hs.slots {
		sl.text.Data = vars[sl.name]
	}
	doc := hs.doc
	// wkhtmltopdf prints HTML headers and footers like pages, with the same
	// smart shrinking (measured: the same 0.8 inner scale as the body).
	scale, vw := pageScale(&st.o.opts, r.contentWidth(), 0)
	if hs.cascade == nil || hs.vw != vw {
		hs.cbase, hs.vw = hs.base, vw
		hs.cascade = r.styles(doc, &hs.cbase, hs.ld, &st.o.opts, vw, hs.styleCache())
	}
	tmp := &objState{o: st.o, ld: hs.ld, scale: scale, cascade: hs.cascade, styles: hs.styleCache()}
	cfg := r.layoutConfig(tmp, hs.cbase, vw, 0)
	cfg.Forms, cfg.Tagged = false, false
	res = layout.Layout(doc, cfg)
	if res.Err != nil {
		r.fail(res.Err)
	}
	return res, scale
}

// hfEdge returns where a header ends or a footer starts: spacing points
// beyond the top or bottom of the content area as snapped to device pixels,
// where wkhtmltopdf places them.
func (r *run) hfEdge(header bool, spacing float64) float64 {
	if header {
		return r.mt - spacing
	}
	return r.mt + r.ch + spacing
}

func (r *run) paintHF(pg *pdf.Page, st *objState, hs *hfState, vars map[string]string) {
	hf := hs.hf
	pg.BeginArtifact(hfArtifact(hs)) // with TaggedPDF
	defer pg.EndMarked()
	cw := r.contentWidth()
	edge := r.hfEdge(hs.header, hf.Spacing*mm)
	if hf.HTML != "" {
		r.paintHTMLHF(pg, st, hs, vars, edge)
	} else {
		r.paintTextHF(pg, hs, vars, edge)
	}
	if hf.Line {
		pg.SetStrokeColor(0, 0, 0)
		pg.SetLineWidth(0.5)
		pg.Line(r.ml, edge, r.ml+cw, edge)
	}
}

// paintHTMLHF lays out and paints an HTML header or footer against edge,
// with its external links.
func (r *run) paintHTMLHF(pg *pdf.Page, st *objState, hs *hfState, vars map[string]string, edge float64) {
	cw := r.contentWidth()
	res, scale := r.layoutHF(st, hs, vars)
	y0 := edge
	if hs.header {
		y0 = edge - res.Height*scale
	}
	pg.Save()
	if bg := res.Background; bg.A > 0 {
		pg.SetFillColor(bg.R, bg.G, bg.B)
		pg.FillRect(r.ml, y0, cw, res.Height*scale)
	}
	pg.Translate(r.ml, y0)
	pg.Scale(scale, scale)
	painter := &layout.Painter{Page: pg, Vector: r.vector(hs.ld, pg), Image: func(u string, w, h float64) *pdf.Image {
		return r.pdfImage(hs.ld, u, w*scale, h*scale)
	}, Stop: func() bool { return r.stop() != nil }}
	painter.Draw(res.Items)
	pg.Restore()
	if st.o.opts.DisableExternalLinks {
		return
	}
	for i := range res.Items {
		if it := &res.Items[i]; it.Kind == layout.ILink && !strings.HasPrefix(it.URL, "#") {
			pg.LinkURI(r.ml+it.X*scale, y0+it.Y*scale, it.W*scale, it.H*scale, it.URL)
		}
	}
}

// paintTextHF paints the left, center and right texts of a header or
// footer against edge.
func (r *run) paintTextHF(pg *pdf.Page, hs *hfState, vars map[string]string, edge float64) {
	hf := hs.hf
	cw := r.contentWidth()
	size := or(hf.FontSize, 12)
	f := r.fonts.Match([]string{or(hf.FontName, "Arial")}, 400, false)
	asc, desc := f.Ascent()*size/1000, f.Descent()*size/1000
	base := edge - desc
	if !hs.header {
		base = edge + asc
	}
	width := func(s string) float64 {
		w := 0.0
		for _, c := range s {
			w += f.Advance(c) * size / 1000
		}
		return w
	}
	pg.SetFillColor(0, 0, 0)
	if s := substitute(hf.Left, vars); s != "" {
		pg.DrawText(f, size, r.ml, base, s, 0, 0)
	}
	if s := substitute(hf.Center, vars); s != "" {
		pg.DrawText(f, size, r.ml+(cw-width(s))/2, base, s, 0, 0)
	}
	if s := substitute(hf.Right, vars); s != "" {
		pg.DrawText(f, size, r.ml+cw-width(s), base, s, 0, 0)
	}
}
