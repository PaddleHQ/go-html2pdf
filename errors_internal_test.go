package html2pdf

import (
	"context"
	"math"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The error values below wrap unexported sentinels; their text is what
// callers see and must stay as it is.
func TestErrorText(t *testing.T) {
	bytesErr := func(d *Document) error {
		_, err := d.Bytes()
		return err
	}
	docWith := func(opts ...Option) *Document {
		d := New(opts...)
		d.AddHTML("<p>x</p>")
		return d
	}
	errOf := func(_ any, err error) error { return err }
	errOf3 := func(_, _ any, err error) error { return err }
	tr := &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return nil, nil }}
	for _, c := range []struct {
		name     string
		err      error
		sentinel error
		text     string
	}{
		{"length", errOf(parseUnitReal(" -1 ")), errInvalidLength, `invalid length "-1"`},
		{"unit", errOf(parseUnitReal("3furlong")), errUnknownUnit, `unknown unit in "3furlong"`},
		{"no objects", bytesErr(New()), errNoObjects, "html2pdf: document has no objects"},
		{
			"page size", errOf3(pageGeometry(&globalOptions{PageSize: "A11"})), errUnknownPageSize,
			`html2pdf: invalid option PageSize: unknown page size "A11"`,
		},
		{"margins", bytesErr(docWith(Margins("150mm", "0", "150mm", "0"))), errNoContentArea, "html2pdf: invalid option: margins leave no room for content"},
		{
			"orientation", errOf3(pageGeometry(&globalOptions{Orientation: "sideways"})), errUnknownOrientation,
			`html2pdf: invalid option Orientation: unknown orientation "sideways"`,
		},
		{"PDF/A level", errOf(pdfaPart("4u")), errPDFALevel, `html2pdf: unsupported PDF/A level "4u" (supported: "2b", "3b")`},
		{
			"PDF/A-1", errOf(pdfaPart("1B")), errPDFA1,
			`html2pdf: PDF/A-1b is not supported: PDF/A-1 forbids the transparency used for opacity, soft masks and image alpha; use "2b"`,
		},
		{"cipher", bytesErr(docWith(EncryptionCipher(Cipher(7)))), errUnknownCipher, "html2pdf: unknown encryption cipher 7"},
		{
			"invalid page size", errOf3(pageGeometry(&globalOptions{PageWidth: "0", PageHeight: "297mm"})), errInvalidPageSize,
			"html2pdf: invalid option PageWidth and PageHeight: invalid page size 0x842",
		},
		{
			"page width", errOf3(pageGeometry(&globalOptions{PageWidth: "x", PageHeight: "1cm"})), errInvalidLength,
			`html2pdf: invalid option PageWidth: invalid length "x"`,
		},
		{
			"page height", errOf3(pageGeometry(&globalOptions{PageWidth: "1cm", PageHeight: "1q"})), errUnknownUnit,
			`html2pdf: invalid option PageHeight: unknown unit in "1q"`,
		},
		{
			"transport", errOf(newTransport(&globalOptions{Transport: roundTripFunc(nil)}, &pageOptions{Proxy: "p"})), errNeedsHTTPTransport,
			"html2pdf: invalid option HTTPTransport: Proxy, BypassProxyFor, SSLCrtPath, SSLKeyPath and BlockPrivateNetworks need an *http.Transport",
		},
		{
			"dial hooks", errOf(newTransport(&globalOptions{Transport: tr, BlockPrivateNetworks: true}, &pageOptions{})), errGuardDialHooks,
			"html2pdf: invalid option HTTPTransport: BlockPrivateNetworks cannot be enforced with Dial, DialTLS or DialTLSContext set",
		},
	} {
		assert.EqualError(t, c.err, c.text, c.name)
		assert.ErrorIs(t, c.err, c.sentinel, c.name)
		if strings.Contains(c.text, "invalid option") {
			assert.ErrorIs(t, c.err, ErrInvalidOption, c.name)
		}
	}
}

// Options are checked when they are given, not when the document is
// converted.
func TestInvalidOptionsAreReportedEagerly(t *testing.T) {
	d := New(PageSize("letter"), Orientation("LANDSCAPE"), PageWidth("10cm"), PageHeight("4in"),
		Margins("", "1in", "0", "2"), DPI(0), DPI(300))
	assert.NoError(t, d.Err())

	d = New(MarginTop("x"), Margins("1", "2", "3", "4furlong"), DPI(-1), Copies(-1), ImageDPI(-5), ImageQuality(101),
		OutlineDepth(-1), MaxResourceSize(-1), MaxPages(-1), MaxBoxes(-2), MaxImagePixels(-3), MaxTotalImagePixels(-4))
	err := d.Err()
	for _, want := range []error{ErrInvalidOption, errInvalidLength, errUnknownUnit, errOutOfRange} {
		assert.ErrorIs(t, err, want)
	}
	for _, name := range []string{
		"MarginLeft", "Copies", "ImageDPI", "ImageQuality", "OutlineDepth", "MaxResourceSize",
		"MaxPages", "MaxBoxes", "MaxImagePixels", "MaxTotalImagePixels",
	} {
		assert.ErrorContains(t, err, name)
	}
	d.AddHTML("<p>x</p>")
	_, rerr := d.render(t.Context())
	assert.Equal(t, err, rerr, "the conversion fails with Err before any work")

	d = New(PageSize("A11"), Orientation("sideways"), PageWidth("1e400"), PageHeight("NaN"))
	err = d.Err()
	assert.ErrorIs(t, err, ErrInvalidOption)
	for _, want := range []error{errUnknownPageSize, errUnknownOrientation, errInvalidLength} {
		assert.ErrorIs(t, err, want)
	}
	assert.ErrorContains(t, err, "PageHeight")
}

// Page options are checked when they are given, as defaults or for one
// object, and a default's error is reported once.
func TestInvalidPageOptions(t *testing.T) {
	d := New(Proxy("socks5://proxy:1080"), CustomHeader("X-Token", "a b"))
	d.AddPage("a.html", Proxy("none"), Proxy("proxy.example:3128"), LoadErrorHandling(LoadSkip), LoadMediaErrorHandling(LoadAbort),
		Encoding("Latin1"), Zoom(1.5), MinimumFontSize(8), HeaderFontSize(9), FooterSpacing(-2))
	d.AddTOC(TOCLevelIndentation("2.5em"), TOCLevelIndentation("10%"), TOCLevelIndentation("12"), TOCTextSizeShrink(0.9))
	assert.NoError(t, d.Err())

	d = New(Proxy("ftp://proxy"))
	d.AddTOC(TOCLevelIndentation("1em;} body {display:none"), TOCTextSizeShrink(-0.5))
	d.AddPage("a.html")
	d.AddPage("b.html", CustomHeader("Bad Name", "v"), CustomHeader("X", "a\r\nInjected: 1"), Proxy("http://"),
		LoadErrorHandling(LoadSkip+1), Encoding("klingon"), Zoom(math.NaN()), MinimumFontSize(-1),
		HeaderFontSize(-1), FooterFontSize(math.Inf(1)), HeaderSpacing(math.NaN()), FooterSpacing(math.Inf(-1)))
	err := d.Err()
	for _, want := range []error{
		ErrInvalidOption, errProxyScheme, errHeaderName, errHeaderValue, errProxyHost, errUnknownErrorHandler,
		errUnknownEncoding, errOutOfRange, errInvalidLength,
	} {
		assert.ErrorIs(t, err, want)
	}
	for _, name := range []string{
		"HeaderFontSize", "FooterFontSize", "HeaderSpacing", "FooterSpacing", "TOCLevelIndentation", "TOCTextSizeShrink",
	} {
		assert.ErrorContains(t, err, name)
	}
	assert.Equal(t, 1, strings.Count(err.Error(), "ftp"), "the default's error is reported once")
}

func TestErrorHandlingString(t *testing.T) {
	assert.Equal(t, []string{"", "abort", "ignore", "skip", "ErrorHandling(4)"},
		[]string{ErrorHandling(0).String(), LoadAbort.String(), LoadIgnore.String(), LoadSkip.String(), (LoadSkip + 1).String()})
}

// A margin with a sign is not a <unitreal>, as in wkhtmltopdf, which
// rejects "-5mm" and even "-0".
func TestNegativeMargin(t *testing.T) {
	for _, opt := range []GlobalOption{MarginTop("-50mm"), MarginLeft("-1"), Margins("0", "0", "-0.5in", "0"), MarginBottom("-0")} {
		err := New(opt).Err()
		assert.ErrorIs(t, err, ErrInvalidOption)
		assert.ErrorIs(t, err, errInvalidLength)
	}
	assert.NoError(t, New(MarginTop("0"), MarginBottom("0mm")).Err())
}

// Margins grown by the document's headers are not an invalid option.
func TestHeadersLeaveNoRoom(t *testing.T) {
	d := New()
	d.AddHTML("<p>x</p>", HeaderCenter("x"), HeaderSpacing(300))
	require.NoError(t, d.Err())
	_, err := d.Bytes()
	require.ErrorIs(t, err, errHeadersNoRoom)
	assert.NotErrorIs(t, err, ErrInvalidOption)
}
