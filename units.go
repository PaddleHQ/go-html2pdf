package html2pdf

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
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
	errInvalidLength      = errors.New("invalid length")
	errUnknownUnit        = errors.New("unknown unit in")
	errUnknownPageSize    = errors.New("unknown page size")
	errUnknownOrientation = errors.New("unknown orientation")
	errInvalidPageSize    = errors.New("invalid page size")
)

// optionError reports the invalid value of the option name.
func optionError(name string, err error) error {
	return fmt.Errorf("%w %s: %w", ErrInvalidOption, name, err)
}

// parseUnitReal parses wkhtmltopdf's <unitreal>: a number with an optional
// unit, millimeters by default. The result is in points.
func parseUnitReal(s string) (float64, error) {
	s = strings.TrimSpace(s)
	i := len(s)
	for i > 0 && !ascii.IsDigit(s[i-1]) && s[i-1] != '.' {
		i--
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s[:i]), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%w %q", errInvalidLength, s)
	}
	if pt, ok := unitToPoints(v, ascii.ToLower(strings.TrimSpace(s[i:]))); ok {
		return pt, nil
	}
	return 0, fmt.Errorf("%w %q", errUnknownUnit, s)
}

// unitToPoints converts v in one of the units of <unitreal> to points. The
// CSS units come from the shared table; q is not a unitreal unit.
func unitToPoints(v float64, unit string) (float64, bool) {
	switch unit {
	case "":
		unit = "mm"
	case "m":
		return v * 1000 * mm, true
	case "inch":
		unit = "in"
	case "point":
		unit = "pt"
	case "pica":
		unit = "pc"
	case "pixel":
		unit = "px"
	case "dd", "didot":
		return v * 0.375 * mm, true
	case "cc", "cicero":
		return v * 4.5 * mm, true
	case "q":
		return 0, false
	}
	px, ok := css.AbsoluteUnitPx(unit)
	return v * px * 0.75, ok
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
// size of w by h points.
func customPageSize(g *globalOptions, w, h float64) (width, height float64, err error) {
	if g.PageWidth != "" {
		if w, err = parseUnitReal(g.PageWidth); err != nil {
			return w, h, optionError("PageWidth", err)
		}
	}
	if g.PageHeight != "" {
		if h, err = parseUnitReal(g.PageHeight); err != nil {
			return w, h, optionError("PageHeight", err)
		}
	}
	return w, h, nil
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
