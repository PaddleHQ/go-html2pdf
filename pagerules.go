package html2pdf

import (
	"slices"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
)

// applyPageRules applies CSSPageRules: the page size and margins declared by
// the @page rules of the first page or cover object that declares either,
// for whatever the caller left unset. Explicit PageSize, PageWidth,
// PageHeight, Orientation and Margin* options always win. A size and margins
// that leave no room for content are ignored. The whole
// document keeps one page size. Only rules for every page count: @page
// :first, :left and :right rules are parsed but not applied.
//
// wkhtmltopdf 0.12.6 ignores @page rules altogether (its pages always take
// the command line's size and margins), which is why this is opt-in.
func (r *run) applyPageRules() {
	cw, ch := r.contentWidth(), r.contentHeight()
	var built []*objState
	defer func() {
		// The cascades were built for the media queries of the old content
		// box (with LayoutMediaQueries); rebuild them if it changed.
		if r.contentWidth() != cw || r.contentHeight() != ch {
			for _, st := range built {
				st.cascade, st.styles = nil, nil
			}
		}
	}()
	for _, st := range r.objs {
		if st.o.kind == kindTOC {
			continue
		}
		o := &st.o.opts
		_, vw := pageScale(o, cw, 0)
		base := st.url
		st.cascade = r.styles(st.doc, &base, st.ld, o, vw, st.styleCache())
		st.base = base
		built = append(built, st)
		decl := st.cascade.Page()
		size, sizeOK := decl["size"]
		margins := [4]string{decl["margin-top"], decl["margin-right"], decl["margin-bottom"], decl["margin-left"]}
		if !sizeOK && margins == [4]string{} {
			continue
		}
		saved := [6]float64{r.pw, r.ph, r.mt, r.mr, r.mb, r.ml}
		if sizeOK {
			r.applyPageSize(size)
		}
		r.applyPageMargins(margins)
		if r.noContentArea() {
			// ignored, as an invalid @page size is: the document cannot
			// make an option invalid
			r.pw, r.ph, r.mt, r.mr, r.mb, r.ml = saved[0], saved[1], saved[2], saved[3], saved[4], saved[5]
		}
		return
	}
}

// applyPageSize applies the value of an @page size declaration, for the
// dimensions and orientation the caller left unset.
func (r *run) applyPageSize(size string) {
	g := r.g
	w, h, orient, ok := pageSizeValue(size)
	if !ok {
		return
	}
	if callerDims := g.PageSize != "" || g.PageWidth != "" || g.PageHeight != ""; w > 0 && !callerDims {
		r.setPageDims(w, h)
	}
	if orient != "" && g.Orientation == "" {
		r.pw, r.ph = min(r.pw, r.ph), max(r.pw, r.ph)
		if orient == landscape {
			r.pw, r.ph = r.ph, r.pw
		}
	}
}

// setPageDims sets the page size from an @page size of w by h points.
func (r *run) setPageDims(w, h float64) {
	r.pw, r.ph = w, h
	if r.g.Orientation != "" {
		// the caller's orientation applies to the @page size
		r.pw, r.ph = min(w, h), max(w, h)
		if strings.EqualFold(r.g.Orientation, landscape) {
			r.pw, r.ph = r.ph, r.pw
		}
	}
}

// applyPageMargins applies the margin-top, -right, -bottom and -left
// values of @page rules, for the margins the caller left unset.
func (r *run) applyPageMargins(margins [4]string) {
	g := r.g
	set := [4]bool{g.MarginTop != "", g.MarginRight != "", g.MarginBottom != "", g.MarginLeft != ""}
	dst := [4]*float64{&r.mt, &r.mr, &r.mb, &r.ml}
	for i, m := range margins {
		ref := r.ph // percentages: of the page height for top and bottom,
		if i%2 == 1 {
			ref = r.pw // of its width for left and right
		}
		if v, ok := pageLength(m, ref); ok && !set[i] && v >= 0 && v <= maxPageSize {
			*dst[i] = v
		}
	}
}

// maxPageSize is the largest @page size accepted, in points: 200 inches,
// the largest page PDF viewers are required to support.
const maxPageSize = 14400

// jisPageSizes are the page size keywords of CSS Paged Media that are not
// PageSize names, in mm, portrait; the others (A3 to A5, B4, B5, letter,
// legal, ledger) are, with the same dimensions.
var jisPageSizes = map[string][2]float64{"jis-b4": {257, 364}, "jis-b5": {182, 257}}

// pageSizeValue parses the value of an @page size declaration: auto, one or two
// lengths, or a page size keyword and/or portrait or landscape. w and h
// are 0 when the value sets no dimensions; orient is "portrait",
// "landscape" or "".
func pageSizeValue(v string) (w, h float64, orient string, ok bool) {
	f := slices.Collect(ascii.Fields(ascii.ToLower(v)))
	if len(f) == 0 || len(f) > 2 {
		return 0, 0, "", false
	}
	if len(f) == 1 && f[0] == "auto" {
		return 0, 0, "", true
	}
	if a, okA := pageLength(f[0], -1); okA {
		return pageDims(f, a)
	}
	return pageKeywords(f)
}

// pageDims is pageSizeValue for one or two lengths, the first of which is a
// points long.
func pageDims(f []string, a float64) (w, h float64, orient string, ok bool) {
	b := a
	if len(f) == 2 {
		var okB bool
		if b, okB = pageLength(f[1], -1); !okB {
			return 0, 0, "", false
		}
	}
	if a <= 0 || b <= 0 || a > maxPageSize || b > maxPageSize {
		return 0, 0, "", false
	}
	return a, b, "", true
}

// pageKeywords is pageSizeValue for a page size keyword and/or an orientation.
func pageKeywords(f []string) (w, h float64, orient string, ok bool) {
	for _, word := range f {
		switch {
		case word == "portrait" || word == landscape:
			if orient != "" {
				return 0, 0, "", false
			}
			orient = word
		case jisPageSizes[word] != [2]float64{} || pageSizes[word] != [2]float64{}:
			if w > 0 {
				return 0, 0, "", false
			}
			s, jis := jisPageSizes[word]
			if !jis {
				s = pageSizes[word]
			}
			// CSS's ledger is portrait, 11 by 17 inches; PageSize's is landscape.
			w, h = min(s[0], s[1])*mm, max(s[0], s[1])*mm
		default:
			return 0, 0, "", false
		}
	}
	return w, h, orient, true
}

// pageLength parses a CSS length in an @page rule into points. A
// percentage is of ref, and not allowed when ref < 0.
func pageLength(s string, ref float64) (float64, bool) {
	v, unit, ok := css.SplitDimension(ascii.ToLower(strings.TrimSpace(s)))
	switch {
	case !ok:
		return 0, false
	case unit == "%":
		return v / 100 * ref, ref >= 0
	case unit == "" && v == 0:
		return 0, true
	}
	px, ok := css.AbsoluteUnitPx(unit)
	return v * px * 0.75, ok
}
