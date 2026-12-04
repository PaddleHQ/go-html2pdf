package html2pdf

import (
	"fmt"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// addFontFace declares the face of an @font-face rule for the run's
// fonts. Its sources are fetched (in order, until one loads) only when
// layout first needs the face: for a character in its unicode-range, or
// for the line metrics of its family when the range includes the space.
// A source that fails to load or decode is logged as a warning. A rule seen before, as in a header laid out for
// every page, is not declared again.
func (r *run) addFontFace(ff css.FontFace, ld *loader) {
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
	r.fonts.AddRule(font.FaceRule{
		Family: ff.Family, MinWeight: ff.MinWeight, MaxWeight: ff.MaxWeight,
		Italic: ff.Italic, Ranges: ff.Ranges,
	}, srcs...)
}
