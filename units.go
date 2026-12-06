package html2pdf

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

const mm = 72.0 / 25.4 // points per millimeter

// landscape is the Orientation value, and @page size keyword, that swaps
// the page's width and height.
const landscape = "landscape"

// ErrInvalidOption is wrapped by every error about an option value: a
// length, page size, orientation or other setting that cannot be used.
// Options are checked when they are given; Document.Err reports the
// problems, and converting the document fails with them before any work.
var ErrInvalidOption = errors.New("html2pdf: invalid option")

var (
	errInvalidLength       = errors.New("invalid length")
	errUnknownUnit         = errors.New("unknown unit in")
	errUnknownPageSize     = errors.New("unknown page size")
	errUnknownOrientation  = errors.New("unknown orientation")
	errInvalidPageSize     = errors.New("invalid page size")
	errUnknownErrorHandler = errors.New("unknown error handling")
	errOutOfRange          = errors.New("out of range")
	errUnknownEncoding     = errors.New("unknown encoding")
	errRelativeURL         = errors.New("not an absolute URL")
	errNotFont             = errors.New("data is not a TrueType, OpenType, WOFF or WOFF2 font")
	errUnknownPDFALevel    = errors.New("unknown PDF/A level")
)

// optionError reports the invalid value of the option name.
func optionError(name string, err error) error {
	return fmt.Errorf("%w %s: %w", ErrInvalidOption, name, err)
}

// parseUnitReal parses wkhtmltopdf's <unitreal>: digits with an optional
// decimal point, then an optional unit, millimeters by default. As in
// wkhtmltopdf, signs, exponents and spaces before the unit are invalid.
// The result is in points.
func parseUnitReal(s string) (float64, error) {
	s = strings.TrimSpace(s)
	i, ok := unitRealDigits(s)
	if !ok {
		return 0, fmt.Errorf("%w %q", errInvalidLength, s)
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%w %q", errInvalidLength, s)
	}
	if f, ok := unitPoints[ascii.ToLower(s[i:])]; ok {
		return v * f, nil
	}
	return 0, fmt.Errorf("%w %q", errUnknownUnit, s)
}

// unitRealDigits returns the end of the digits, with an optional decimal
// point, that start s, and whether there is any digit.
func unitRealDigits(s string) (end int, ok bool) {
	digits := 0
	for end < len(s) && ascii.IsDigit(s[end]) {
		end, digits = end+1, digits+1
	}
	if end < len(s) && s[end] == '.' {
		end++
		for end < len(s) && ascii.IsDigit(s[end]) {
			end, digits = end+1, digits+1
		}
	}
	return end, digits > 0
}

// unitPoints holds the points per unit of the units wkhtmltopdf's
// <unitreal> takes.
var unitPoints = map[string]float64{
	"": mm, "mm": mm, "millimeter": mm, "cm": 10 * mm, "centimeter": 10 * mm, "m": 1000 * mm, "meter": 1000 * mm,
	"in": 72, "inch": 72, "pt": 1, "point": 1, "pc": 12, "pica": 12, "px": 0.75, "pixel": 0.75,
	"didot": 0.375 * mm, "cicero": 4.5 * mm,
}

// Paper sizes accepted by --page-size (the QPrinter::PaperSize names), in mm.
// Ledger is 17 by 11 inches, landscape, as QPrinter defines it.
var pageSizes = map[string][2]float64{
	"a0": {841, 1189}, "a1": {594, 841}, "a2": {420, 594}, "a3": {297, 420}, "a4": {210, 297},
	"a5": {148, 210}, "a6": {105, 148}, "a7": {74, 105}, "a8": {52, 74}, "a9": {37, 52},
	"b0": {1000, 1414}, "b1": {707, 1000}, "b2": {500, 707}, "b3": {353, 500}, "b4": {250, 353},
	"b5": {176, 250}, "b6": {125, 176}, "b7": {88, 125}, "b8": {62, 88}, "b9": {44, 62}, "b10": {31, 44},
	"c5e": {163, 229}, "comm10e": {105, 241}, "dle": {110, 220}, "executive": {190.5, 254},
	"folio": {210, 330}, "ledger": {431.8, 279.4}, "legal": {215.9, 355.6}, "letter": {215.9, 279.4},
	"tabloid": {279.4, 431.8},
}

// pageSize returns the size of a --page-size name in mm.
func pageSize(name string) ([2]float64, error) {
	size, ok := pageSizes[ascii.ToLower(or(name, "A4"))]
	if !ok {
		return size, fmt.Errorf("%w %q", errUnknownPageSize, name)
	}
	return size, nil
}

// isLandscape parses an --orientation value.
func isLandscape(o string) (bool, error) {
	switch ascii.ToLower(o) {
	case "", "portrait":
		return false, nil
	case landscape:
		return true, nil
	}
	return false, fmt.Errorf("%w %q", errUnknownOrientation, o)
}

// customPageSize applies the PageWidth and PageHeight options to a page
// size of w by h points. As in wkhtmltopdf, one without the other is
// ignored.
func customPageSize(g *globalOptions, w, h float64) (width, height float64, err error) {
	if g.PageWidth == "" || g.PageHeight == "" {
		return w, h, nil
	}
	cw, err := parseUnitReal(g.PageWidth)
	if err != nil {
		return w, h, optionError("PageWidth", err)
	}
	ch, err := parseUnitReal(g.PageHeight)
	if err != nil {
		return w, h, optionError("PageHeight", err)
	}
	return cw, ch, nil
}

// pageGeometry returns the page size in points.
func pageGeometry(g *globalOptions) (w, h float64, err error) {
	size, err := pageSize(g.PageSize)
	if err != nil {
		return 0, 0, optionError("PageSize", err)
	}
	w, h = size[0]*mm, size[1]*mm
	if w, h, err = customPageSize(g, w, h); err != nil {
		return w, h, err
	}
	land, err := isLandscape(g.Orientation)
	if err != nil {
		return 0, 0, optionError("Orientation", err)
	}
	if land {
		w, h = h, w
	}
	w, h = math.Round(w), math.Round(h) // Qt's paper rectangle is in whole points
	if w <= 0 || h <= 0 {
		return 0, 0, optionError("PageWidth and PageHeight", fmt.Errorf("%w %gx%g", errInvalidPageSize, w, h))
	}
	return w, h, nil
}
