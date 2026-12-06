package html2pdf

import (
	"fmt"
	"net/url"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// addFontFace declares the face of an @font-face rule for the fonts of the
// object (or header or footer) that loads with ld. As in wkhtmltopdf, where
// every object is a page of its own, the rule reaches no other object. Its sources are fetched (in order, until one loads) only when
// layout first needs the face: for a character in its unicode-range, or
// for the line metrics of its family when the range includes the space.
// They are taken decoded from the shared Cache when there is one that
// holds decoded fonts. A source that fails to load or decode is logged as a
// warning. A rule seen before, as in a header laid out for every page, is not
// declared again.
// A rule whose src reaches local() first is declared Local: wkhtmltopdf
// then draws the family with the installed fonts and never fetches its urls.
func (r *run) addFontFace(ff css.FontFace, ld *loader) {
	// The loader is part of the key: another object's loader may fetch
	// with other options (headers, preloaded fonts, file access).
	key := fmt.Sprintf("%p %q %v %v %d %d %v", ld, ff.Family, ff.Sources, ff.Italic, ff.MinWeight, ff.MaxWeight, ff.Ranges)
	if r.fontFaces[key] {
		return
	}
	if r.fontFaces == nil {
		r.fontFaces = map[string]bool{}
	}
	r.fontFaces[key] = true
	cache := ld.g.Cache
	if cache != nil && cache.kinds&CacheDecodedFonts == 0 {
		cache = nil
	}
	srcs := make([]font.Source, len(ff.Sources))
	for i, u := range ff.Sources {
		load := func() ([]byte, error) {
			res := ld.fetchFont(u)
			return res.data, res.err
		}
		srcs[i] = font.Source{URL: u, Load: load, Failed: func(err error) {
			r.log.WarnContext(r.ctx, "failed to load web font", failure(u, err)...)
		}}
		if cache != nil {
			srcs[i].Decoded = func() (*font.Decoded, error) {
				data, err := load()
				if err != nil {
					return nil, err
				}
				return cache.decodedFont(data)
			}
		}
	}
	r.ownFonts(ld).AddRule(font.FaceRule{
		Family: ff.Family, MinWeight: ff.MinWeight, MaxWeight: ff.MaxWeight,
		Italic: ff.Italic, Ranges: ff.Ranges, Local: ff.Local,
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

// checkPreload checks the arguments of PreloadFont.
func checkPreload(rawURL string, data []byte) error {
	if u, err := url.Parse(rawURL); err != nil || !u.IsAbs() {
		return fmt.Errorf("%w %q", errRelativeURL, rawURL)
	}
	if !font.IsFont(data) {
		return fmt.Errorf("%w for %s", errNotFont, rawURL)
	}
	return nil
}
