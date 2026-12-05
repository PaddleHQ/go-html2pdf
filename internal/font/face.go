// Package font loads TrueType and OpenType fonts (with TrueType or CFF
// outlines) and the PDF standard fonts, exposes the metrics needed for text
// layout, and subsets fonts for PDF embedding.
//
// All metric values are expressed in 1/1000 em.
package font

import (
	"strings"
)

// Face is a single font face: either a TrueType/OpenType face (from a file or from
// memory) or one of the PDF standard fonts. It is immutable after loading and
// safe for concurrent use.
type Face struct {
	psName       string
	family       string
	subfamily    string
	bold, italic bool
	weight       int // usWeightClass
	width        int // usWidthClass, 5 = normal

	std *stdFont // non-nil for a standard font
}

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
