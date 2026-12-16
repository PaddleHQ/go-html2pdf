package font

import (
	"bytes"
	"encoding/binary"
	"iter"
	"os"
	"strings"
	"sync"
	"unicode"

	"github.com/go-text/typesetting/di"
	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// ShapedGlyph is a glyph that shaping placed: its advance and its offset
// from the pen, in 1/1000 em with y up, and the index of the first character
// of the cluster it belongs to. Clusters never decrease.
type ShapedGlyph struct {
	ID         uint16
	Cluster    int
	Advance    float64
	XOff, YOff float64
}

// NeedsShaping reports whether s has a word that shaping draws differently
// from one glyph per character: see Segments.
func NeedsShaping(s string) bool {
	for _, r := range s {
		if needsShaping(r) {
			for _, shaped := range Segments(s) {
				if shaped {
					return true
				}
			}
			return false
		}
	}
	return false
}

// Segments yields s in pieces, each with whether it is a word to shape: one
// with a character of a complex script or a combining mark. A word ends at
// a space or after a hyphen. Layout measures and the PDF writer draws the
// same pieces, so their widths agree, and neither kerns a pair into or out
// of a shaped word. The rest, spaces included, keeps one glyph per
// character. A word with right-to-left characters is not shaped, as it
// reaches drawing already in visual order.
func Segments(s string) iter.Seq2[string, bool] {
	return func(yield func(string, bool) bool) {
		plain := 0 // start of the pending piece that is not shaped
		for i := 0; i < len(s); {
			if s[i] == ' ' {
				i++
				continue
			}
			end := wordEnd(s, i)
			if !shapedWord(s[i:end]) {
				i = end
				continue
			}
			if plain < i && !yield(s[plain:i], false) {
				return
			}
			if !yield(s[i:end], true) {
				return
			}
			i, plain = end, end
		}
		if plain < len(s) {
			yield(s[plain:], false)
		}
	}
}

func shapedWord(w string) bool {
	shaped := false
	for _, r := range w {
		if rightToLeft(r) {
			return false
		}
		shaped = shaped || needsShaping(r)
	}
	return shaped
}

// wordEnd returns where the word starting at i ends: at a space or after a
// hyphen, where layout breaks a word into pieces it measures apart.
func wordEnd(s string, i int) int {
	if n := strings.IndexAny(s[i:], " -"); n >= 0 {
		if s[i+n] == '-' {
			return i + n + 1
		}
		return i + n
	}
	return len(s)
}

// needsShaping reports whether r belongs to a complex script, is a
// combining mark or joins emoji into a sequence, which the font's ligatures
// draw as one glyph. Other variation selectors don't count.
func needsShaping(r rune) bool {
	if r < 0x300 {
		return false
	}
	if complexScript(r) || isEmojiSequenceChar(r) {
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me) && !unicode.Is(unicode.Variation_Selector, r)
}

// complexScript reports whether r belongs to a script whose characters
// combine or reorder: the Indic scripts, Sinhala, Thai, Lao, Tibetan,
// Myanmar and Khmer.
func complexScript(r rune) bool { return unicode.Is(complexScripts, r) }

var complexScripts = &unicode.RangeTable{R16: []unicode.Range16{
	{Lo: 0x0900, Hi: 0x109F, Stride: 1}, // Devanagari to Myanmar
	{Lo: 0x1780, Hi: 0x17FF, Stride: 1}, // Khmer
	{Lo: 0x19E0, Hi: 0x19FF, Stride: 1}, // Khmer symbols
	{Lo: 0x1CD0, Hi: 0x1CFF, Stride: 1}, // Vedic extensions
	{Lo: 0xA8E0, Hi: 0xA8FF, Stride: 1}, // Devanagari extended
	{Lo: 0xA9E0, Hi: 0xA9FF, Stride: 1}, // Myanmar extended-B
	{Lo: 0xAA60, Hi: 0xAA7F, Stride: 1}, // Myanmar extended-A
}}

func rightToLeft(r rune) bool {
	return unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko)
}

// Shape returns the glyphs that draw text, as go-text (a Go port of
// HarfBuzz) shapes it with its default features, kerning included. A face
// without TrueType data draws each character with its own glyph.
func (f *Face) Shape(text []rune) []ShapedGlyph {
	s := f.shaper()
	if s == nil {
		out := make([]ShapedGlyph, len(text))
		for i, r := range text {
			out[i] = ShapedGlyph{ID: f.GlyphID(r), Cluster: i, Advance: f.Advance(r)}
		}
		return out
	}
	st := s.states.Get().(*shapeState) //nolint:forcetypeassert // the pool holds only what its New makes
	defer s.states.Put(st)
	out := make([]ShapedGlyph, 0, len(text))
	for start, end := range scriptRuns(text) {
		shaped := st.shaper.Shape(shaping.Input{
			Text: text, RunStart: start, RunEnd: end, Direction: di.DirectionLTR,
			Face: st.face, Size: fixed.I(s.upem), Script: scriptOf(text[start:end]),
			Language: language.NewLanguage("und"),
		})
		for _, g := range shaped.Glyphs {
			out = append(out, ShapedGlyph{
				ID: uint16(g.GlyphID), Cluster: g.TextIndex(), Advance: s.units(g.Advance),
				XOff: s.units(g.XOffset), YOff: s.units(g.YOffset),
			})
		}
	}
	return out
}

// faceShaper shapes text in one face. go-text's Font is safe to share, but
// a Face and a shaper hold caches and buffers, so each call takes a pair
// from a pool: renders running at once shape in parallel.
type faceShaper struct {
	font   *gotext.Font
	upem   int
	states sync.Pool // of *shapeState

	charsOnce sync.Once
	chars     map[uint16]rune // glyph => the lowest character the cmap maps to it
}

type shapeState struct {
	face   *gotext.Face
	shaper shaping.HarfbuzzShaper
}

func newFaceShaper(ft *gotext.Font) *faceShaper {
	s := &faceShaper{font: ft, upem: int(ft.Upem())}
	s.states.New = func() any { return &shapeState{face: gotext.NewFace(ft)} }
	return s
}

// CharOf returns the character whose own glyph gid is, the lowest if the
// cmap maps several to it; false for a glyph only shaping reaches, such as a
// conjunct, or a face without TrueType data.
func (f *Face) CharOf(gid uint16) (rune, bool) {
	s := f.shaper()
	if s == nil {
		return 0, false
	}
	s.charsOnce.Do(func() {
		s.chars = map[uint16]rune{}
		for it := s.font.Cmap.Iter(); it.Next(); {
			r, g := it.Char()
			if 0xE000 <= r && r <= 0xF8FF {
				continue // a private-use code says nothing of the text a glyph draws
			}
			if prev, ok := s.chars[uint16(g)]; g != 0 && (!ok || r < prev) {
				s.chars[uint16(g)] = r
			}
		}
	})
	r, ok := s.chars[gid]
	return r, ok
}

// units converts font units at a size of one em to 1/1000 em.
func (s *faceShaper) units(v fixed.Int26_6) float64 {
	return float64(v) / 64 * 1000 / float64(s.upem)
}

// maxShapedGlyphs keeps faces with more glyphs, such as the CJK ones, on one
// glyph per character: go-text holds a face's outlines, some 20 MB for a CJK
// face, and their text needs shaping only for the odd combining mark.
const maxShapedGlyphs = 20000

// shaper returns the face's shaper, parsing the font on first use, or nil for
// a face without TrueType data or one go-text cannot read.
func (f *Face) shaper() *faceShaper {
	if f.src == nil {
		return nil
	}
	s := f.src
	s.shapeOnce.Do(func() {
		// A color font's glyphs are mostly emoji sequences, which need shaping.
		if f.NumGlyphs() > maxShapedGlyphs && !f.colorLayers {
			return
		}
		ft := s.goTextFont()
		if ft == nil || ft.Upem() == 0 {
			return
		}
		s.shape = newFaceShaper(ft)
	})
	return s.shape
}

// goTextFont returns the font parsed by go-text, parsing it on first use, or
// nil if go-text cannot read it. Shaping and color glyphs share it.
func (s *source) goTextFont() *gotext.Font {
	s.goTextOnce.Do(func() {
		if face := s.goTextFace(); face != nil {
			s.goText = face.Font
		}
	})
	return s.goText
}

// goTextFace parses the font for go-text, picking the face at the source's
// offset out of a collection, or returns nil if it cannot.
func (s *source) goTextFace() *gotext.Face {
	data := s.data
	if data == nil {
		var err error
		if data, err = os.ReadFile(s.path); err != nil {
			return nil
		}
	}
	if s.offset == 0 {
		face, _ := gotext.ParseTTF(bytes.NewReader(data))
		return face
	}
	faces, _ := gotext.ParseTTC(bytes.NewReader(data))
	// A collection header lists each face's offset from byte 12 on.
	for i := range faces {
		at := 12 + 4*i
		if at+4 <= len(data) && binary.BigEndian.Uint32(data[at:]) == s.offset {
			return faces[i]
		}
	}
	return nil
}

// scriptRuns yields the start and end of each run of text in one script.
// Common and inherited characters join the run before them, or the first
// run if they lead.
func scriptRuns(text []rune) iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		start, cur := 0, language.Common
		for i, r := range text {
			sc := language.LookupScript(r)
			if sc == language.Common || sc == language.Inherited || sc == language.Unknown || sc == cur {
				continue
			}
			if cur != language.Common && !yield(start, i) {
				return
			}
			if cur != language.Common {
				start = i
			}
			cur = sc
		}
		if len(text) > 0 {
			yield(start, len(text))
		}
	}
}

// scriptOf returns the script of the first character of text that has one.
func scriptOf(text []rune) language.Script {
	for _, r := range text {
		if sc := language.LookupScript(r); sc != language.Common && sc != language.Inherited && sc != language.Unknown {
			return sc
		}
	}
	return language.Common
}
