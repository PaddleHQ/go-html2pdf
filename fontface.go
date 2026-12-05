package html2pdf

import (
	"fmt"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// addFontFace declares the face of an @font-face rule for the fonts of the
// object (or header or footer) that loads with ld. As in wkhtmltopdf, where
// every object is a page of its own, the rule reaches no other object. Its sources are fetched (in order, until one loads) only when
// layout first needs the face: for a character in its unicode-range, or
// for the line metrics of its family when the range includes the space.
// A source that fails to load or decode is logged as a warning. A rule seen before, as in a header laid out for
// every page, is not declared again. A rule whose src reaches local() first
// is not declared either: wkhtmltopdf then draws the family with the
// installed fonts and never fetches its urls.
func (r *run) addFontFace(ff css.FontFace, ld *loader) {
	if ff.Local {
		return
	}
	// The loader is part of the key: another object's loader may fetch
	// with other options (headers, file access).
	key := fmt.Sprintf("%p %q %v %v %d %d %v", ld, ff.Family, ff.Sources, ff.Italic, ff.MinWeight, ff.MaxWeight, ff.Ranges)
	if r.fontFaces[key] {
		return
	}
	if r.fontFaces == nil {
		r.fontFaces = map[string]bool{}
	}
	r.fontFaces[key] = true
	srcs := make([]font.Source, len(ff.Sources))
	for i, u := range ff.Sources {
		load := func() ([]byte, error) {
			res := ld.fetch(u, false)
			return res.data, res.err
		}
		srcs[i] = font.Source{URL: u, Load: load, Failed: func(err error) {
			r.log.WarnContext(r.ctx, "failed to load web font", failure(u, err)...)
		}}
	}
	r.ownFonts(ld).AddRule(font.FaceRule{
		Family: ff.Family, MinWeight: ff.MinWeight, MaxWeight: ff.MaxWeight,
		Italic: ff.Italic, Ranges: ff.Ranges,
	}, srcs...)
}

// fontsFor returns the fonts of the object that loads with ld: the run's
// fonts, with the @font-face rules of the object's own style sheets.
func (r *run) fontsFor(ld *loader) *font.Collection {
	if c := r.objFonts[ld]; c != nil {
		return c
	}
	return r.fonts
}

// ownFonts returns the collection of the object that loads with ld, making
// one when its first @font-face rule is declared.
func (r *run) ownFonts(ld *loader) *font.Collection {
	if c := r.objFonts[ld]; c != nil {
		return c
	}
	if r.objFonts == nil {
		r.objFonts = map[*loader]*font.Collection{}
	}
	c := r.newFonts()
	r.objFonts[ld] = c
	return c
}
