// Package font loads TrueType and OpenType fonts (with TrueType or CFF
// outlines) and the PDF standard fonts, exposes the metrics needed for text
// layout, and subsets fonts for PDF embedding.
//
// All metric values are expressed in 1/1000 em.
package font

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"

	gotext "github.com/go-text/typesetting/font"
)

// metrics are a face's line and descriptor metrics, in 1/1000 em.
type metrics struct {
	ascent, descent, lineGap float64
	xHeight, capHeight       float64
	ulPos, ulThick           float64
	italicAngle              float64
	bbox                     [4]float64
}

// unloaded answers for a TrueType face whose data failed to load.
var unloaded = metrics{
	ascent: 800, descent: 200, xHeight: 500, capHeight: 700,
	ulPos: 100, ulThick: 50, bbox: [4]float64{0, -200, 1000, 800},
}

const unloadedAdvance = 500

// source is the font data of a TrueType face; the tables are parsed on first
// use. Faces that differ only in their descriptor share one source.
type source struct {
	path   string
	data   []byte
	offset uint32
	once   sync.Once
	tt     *ttFont
	err    error
	cache  *tableCache // shared by the faces of one file

	goTextOnce sync.Once
	goText     *gotext.Font // see goTextFont

	shapeOnce sync.Once
	shape     *faceShaper // nil until Face.Shape, and for fonts go-text cannot read

	colorOnce sync.Once
	color     *colorTables // nil until Face.ColorGlyph, and for faces without usable COLR and CPAL
}

// Face is a single font face: either a TrueType/OpenType face (from a file or from
// memory) or one of the PDF standard fonts. It is safe for concurrent use.
type Face struct {
	psName       string
	family       string
	legacyFamily string // name ID 1 when it differs from the typographic family
	subfamily    string
	bold, italic bool
	weight       int  // usWeightClass
	width        int  // usWidthClass, 5 = normal
	colorBitmaps bool // sbix/CBDT color glyphs, which PDF output cannot show
	colorLayers  bool // COLR color glyphs, drawn by ColorGlyph

	std *stdFont // non-nil for a standard font
	src *source  // nil for a standard font
}

// open returns a reader for the font file.
func (s *source) open() (io.ReaderAt, func(), error) {
	if s.data != nil {
		return bytes.NewReader(s.data), func() {}, nil
	}
	if s.path == "" {
		return nil, nil, errNoTrueTypeData
	}
	file, err := openSized(s.path)
	if err != nil {
		return nil, nil, err
	}
	return file, file.close, nil
}

var errNoTrueTypeData = errors.New("font: face has no TrueType data")

// sizedFile is a font file that knows its size, so that table reads can
// be checked against it before allocating (see within). Reads go through
// the section reader, which also provides the size.
type sizedFile struct {
	*io.SectionReader
	file *os.File
}

// close closes the file. A read-only file has nothing to flush, so the
// error is of no use.
func (f sizedFile) close() { _ = f.file.Close() }

func openSized(path string) (sizedFile, error) {
	file, err := os.Open(path) //nolint:gosec // G304: opening the font file the caller named is the purpose
	if err != nil {
		return sizedFile{}, fmt.Errorf("font: %w", err)
	}
	fi, err := file.Stat()
	if err != nil {
		// Already failing: the Stat error is the one to report.
		_ = file.Close()
		return sizedFile{}, fmt.Errorf("font: %w", err)
	}
	return sizedFile{io.NewSectionReader(file, 0, fi.Size()), file}, nil
}

// load parses the face on first use and returns its tables, or nil for a
// standard face or one that failed to load.
func (f *Face) load() *ttFont {
	if f.src == nil {
		return nil
	}
	return f.src.load()
}

func (s *source) load() *ttFont {
	s.once.Do(func() {
		r, done, err := s.reader()
		if err != nil {
			s.err = err
			return
		}
		defer done()
		s.tt, s.err = loadTT(r, s.offset)
	})
	return s.tt
}

// reader opens the font data, reading whole tables through the file's
// table cache when it has one.
func (s *source) reader() (io.ReaderAt, func(), error) {
	r, done, err := s.open()
	if err != nil {
		return nil, nil, err
	}
	if s.cache != nil {
		r = &cachedReader{ReaderAt: r, cache: s.cache}
	}
	return r, done, nil
}

// m returns a copy of the face's metrics.
func (f *Face) m() metrics {
	if f.std != nil {
		return f.std.metrics
	}
	if t := f.load(); t != nil {
		return t.metrics
	}
	return unloaded
}

// usable reports whether the face can actually be used (loading succeeded).
func (f *Face) usable() bool { return f.std != nil || f.load() != nil }

// PostScriptName returns the face's PostScript name, e.g. "Arial-BoldMT".
func (f *Face) PostScriptName() string {
	if f.psName != "" {
		return f.psName
	}
	return strings.ReplaceAll(f.family+"-"+f.subfamily, " ", "")
}

// Family returns the family name, e.g. "Arial".
func (f *Face) Family() string { return f.family }

// Bold reports whether the face is bold (weight class 600 or more).
func (f *Face) Bold() bool { return f.bold }

// Italic reports whether the face is italic or oblique.
func (f *Face) Italic() bool { return f.italic }

// IsStandard reports whether the face is a PDF base-14 font, which is never
// embedded and covers only the WinAnsi (cp1252) repertoire.
func (f *Face) IsStandard() bool { return f.std != nil }

// Has reports whether the face has a glyph for r.
func (f *Face) Has(r rune) bool {
	if f.std != nil {
		_, ok := WinAnsi(r)
		return ok
	}
	return f.GlyphID(r) != 0
}

// Advance returns the advance width of r. A missing rune gets the width of
// .notdef (TrueType) or '?' (standard fonts).
func (f *Face) Advance(r rune) float64 {
	if f.std != nil {
		c, ok := WinAnsi(r)
		if !ok {
			c = '?'
		}
		return float64(f.std.widths[c-32])
	}
	return f.GlyphAdvance(f.GlyphID(r))
}

// Ascent returns the distance from the baseline to the top of the line box.
func (f *Face) Ascent() float64 { return f.m().ascent }

// Descent returns the (positive) distance from the baseline to the bottom of
// the line box.
func (f *Face) Descent() float64 { return f.m().descent }

// LineGap returns the recommended extra spacing between lines.
func (f *Face) LineGap() float64 { return f.m().lineGap }

// XHeight returns the height of lowercase letters such as 'x'.
func (f *Face) XHeight() float64 { return f.m().xHeight }

// CapHeight returns the height of capital letters.
func (f *Face) CapHeight() float64 { return f.m().capHeight }

// UnderlinePosition returns the distance of the underline below the baseline.
func (f *Face) UnderlinePosition() float64 { return f.m().ulPos }

// UnderlineThickness returns the suggested underline stroke width.
func (f *Face) UnderlineThickness() float64 { return f.m().ulThick }

// GlyphID returns the glyph index for r, or 0 if the face has none. It is
// always 0 for standard fonts.
func (f *Face) GlyphID(r rune) uint16 {
	t := f.load()
	if t == nil {
		return 0
	}
	if g, ok := t.gids.get(r); ok {
		return g
	}
	g := f.glyphIDUncached(t, r)
	t.gids.put(r, g)
	return g
}

// glyphIDUncached resolves r without consulting any cache.
func (f *Face) glyphIDUncached(t *ttFont, r rune) uint16 {
	if g := t.lookup(r); g != 0 {
		return g
	}
	// Non-breaking variants render like their plain counterparts.
	switch r {
	case 0xA0, 0x202F:
		return t.lookup(' ')
	case 0x2011:
		if g := t.lookup(0x2010); g != 0 {
			return g
		}
		return t.lookup('-')
	}
	return 0
}

// FixedAdvance returns an advance width adv (1/1000 em) at size, in the
// units of size, as Qt lays text out: truncated to its 26.6 fixed point,
// 1/64 of a unit.
func FixedAdvance(adv, size float64) float64 {
	return math.Floor(adv*size/1000*64+1e-6) / 64
}

// GlyphAdvance returns the advance width of a glyph.
func (f *Face) GlyphAdvance(gid uint16) float64 {
	if t := f.load(); t != nil {
		return t.advance(gid)
	}
	if f.std != nil {
		return float64(f.std.widths['?'-32])
	}
	return unloadedAdvance
}

// BBox returns the font bounding box: xMin, yMin, xMax, yMax.
func (f *Face) BBox() [4]float64 { return f.m().bbox }

// ItalicAngle returns the slant in degrees counter-clockwise from vertical
// (negative for ordinary italics).
func (f *Face) ItalicAngle() float64 { return f.m().italicAngle }

// StemV returns an estimate of the dominant vertical stem width, as wanted
// by PDF font descriptors.
func (f *Face) StemV() float64 {
	if f.std != nil {
		return f.std.stemV
	}
	// The usual heuristic used by PDF producers.
	w := float64(f.weight) / 65
	return 50 + w*w
}

// NumGlyphs returns the number of glyphs in a TrueType face (0 for standard
// fonts).
func (f *Face) NumGlyphs() int {
	if t := f.load(); t != nil {
		return t.numGlyphs
	}
	return 0
}
