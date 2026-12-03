package html2pdf

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// refuseTransport fails every HTTP request, so fuzzed documents cannot reach
// the network (data: URLs are decoded in memory and never use it).
type refuseTransport struct{}

func (refuseTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("fuzz: network access refused")
}

// isolated returns the options that keep a fuzzed conversion away from the
// disk and the network: an empty in-memory file system, no local file
// access, a transport that refuses everything and a short timeout.
func isolated() []PageOption {
	return []PageOption{
		FileSystem(fstest.MapFS{}),
		EnableLocalFileAccess(false),
		HTTPTransport(refuseTransport{}),
		Timeout(time.Second),
	}
}

// FuzzParseUnitReal covers the length parser behind margins and page sizes.
func FuzzParseUnitReal(f *testing.F) {
	for _, s := range []string{
		"", "0", "10", "10mm", "1.5cm", "2in", "2 inch", "12pt", "6pc", "96px", "1m", "3dd", "4cc", ".5", "5.", "-5mm", "1e3mm", "1e400", "NaN", "Inf", "+Inf",
		"--1", "1..2", "mm", " 10 mm ", "1\x00mm", "99999999999999999999999999mm", "0x10", "1_000", "1,5cm", "10Mm", "١٢mm",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := parseUnitReal(s)
		if err != nil {
			assert.Zero(t, v, "parseUnitReal(%q) with error %v", s, err)
			return
		}
		assert.False(t, math.IsNaN(v) || math.IsInf(v, 0), "parseUnitReal(%q) = %v", s, v)
	})
}

// FuzzPageGeometry covers page size, orientation and margin parsing through
// the public options.
func FuzzPageGeometry(f *testing.F) {
	for _, s := range []string{"A4", "Letter", "a0", "B10", "nosuch", "", "10mm", "1in", "-1", "1e9", "0", "NaN", "Inf", "100000cm"} {
		f.Add(s, s, "Landscape")
	}
	f.Add("A4", "10mm", "Portrait")
	f.Add("", "5cm", "")
	f.Fuzz(func(t *testing.T, size, length, orient string) {
		d := New(PageSize(size), PageWidth(length), PageHeight(length), Orientation(orient),
			Margins(length, length, length, length))
		d.AddHTML("<p>x</p>", isolated()...)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		var sink strings.Builder
		_ = d.WriteContext(ctx, &sink)
	})
}

// FuzzSubstitute covers [variable] substitution in headers and footers.
func FuzzSubstitute(f *testing.F) {
	for _, s := range []string{
		"", "[page]", "Page [page] of [topage]", "[PAGE]", "[date] [time] [isodate]", "[section]/[subsection]", "[webpage] [title] [doctitle]",
		"[", "]", "[]", "[[page]]", "[page", "page]", "[a-b]", "[ü]", "[x][y][z]", "[sitepage] of [sitepages]", "[frompage]-[topage]", "\x00[page]\xff",
		strings.Repeat("[page]", 100), strings.Repeat("[", 1000),
	} {
		f.Add(s)
	}
	vars := map[string]string{"page": "3", "topage": "10", "title": "T [page]", "x": "[x]", "section": "", "y": "<b>"}
	f.Fuzz(func(t *testing.T, s string) {
		out := substitute(s, vars)
		if !strings.Contains(s, "[") {
			assert.Equal(t, s, out, "no placeholder in %q", s)
		}
		// The same text through the public API as header and footer text.
		d := New()
		d.AddHTML("<h1>T</h1><p>body</p>", append(isolated(),
			HeaderLeft(s), HeaderCenter(s), HeaderRight(s), FooterLeft(s), FooterCenter(s), FooterRight(s),
			Replace("x", s), Replace(s, "v"))...)
		_, err := d.Bytes()
		require.NoError(t, err, "conversion failed")
	})
}
