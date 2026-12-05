package html2pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// panicHook sets globalOptions.PanicHook.
func panicHook(f func(stage string)) GlobalOption {
	return func(g *globalOptions) { g.PanicHook = f }
}

// Every public conversion entry point turns a panic into a *PanicError.
func TestPanicContained(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "in.html")
	require.NoError(t, os.WriteFile(page, []byte("<p>x</p>"), 0o644))
	for _, stage := range []string{"render", "paint", "write"} {
		hook := panicHook(func(s string) {
			if s == stage {
				panic(fmt.Errorf("injected in %s: %w", s, io.ErrUnexpectedEOF))
			}
		})
		doc := func() *Document {
			d := New(hook)
			d.AddHTML("<p>x</p>")
			return d
		}
		entries := map[string]func() error{
			"Write":        func() error { return doc().Write(io.Discard) },
			"WriteContext": func() error { return doc().WriteContext(t.Context(), io.Discard) },
			"Bytes":        func() error { _, err := doc().Bytes(); return err },
			"BytesContext": func() error { _, err := doc().BytesContext(t.Context()); return err },
			"WriteFile":    func() error { return doc().WriteFile(filepath.Join(dir, "out.pdf")) },
			"WriteFileContext": func() error {
				return doc().WriteFileContext(t.Context(), filepath.Join(dir, "out.pdf"))
			},
			"FromHTML": func() error { _, err := FromHTML(t.Context(), "<p>x</p>", hook); return err },
			"FromURL":  func() error { _, err := FromURL(t.Context(), page, hook); return err },
		}
		for name, f := range entries {
			err := f()
			var pe *PanicError
			if !assert.ErrorAs(t, err, &pe, "%s (%s)", name, stage) {
				continue
			}
			assert.NotEmpty(t, pe.Stack, "%s (%s): panic error lacks stack", name, stage)
			assert.Contains(t, pe.Error(), "injected in "+stage, "%s (%s): panic error lacks value", name, stage)
			assert.ErrorIs(t, err, io.ErrUnexpectedEOF, "%s (%s): an error panic value should be unwrappable", name, stage)
		}
	}

	// a contained panic leaves no output or temporary file behind
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("files left after contained panics: %v", names)
	}

	// a runtime error from a real fault is contained too
	fault := panicHook(func(string) {
		var m map[string]int
		m["x"]++ //nolint:staticcheck // SA5000: a deliberate runtime error, to test that it is contained
	})
	_, err := FromHTML(t.Context(), "<p>x", fault)
	assert.ErrorAs(t, err, new(*PanicError), "runtime error")

	// runtime.Goexit is not a panic and must not be turned into an error
	exit := panicHook(func(string) { runtime.Goexit() })
	returned := make(chan bool, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = FromHTML(t.Context(), "<p>x", exit)
		returned <- true
	}()
	<-done
	select {
	case <-returned:
		assert.Fail(t, "runtime.Goexit was swallowed: the conversion returned")
	default:
	}
}

func dataURI(mime string, data []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// pngHeader returns a PNG that declares w×h pixels but holds almost no data.
func pngHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
		b.WriteString(typ)
		b.Write(data)
		_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8-bit RGBA
	chunk("IHDR", ihdr)
	chunk("IDAT", []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	chunk("IEND", nil)
	return b.Bytes()
}

func grayPNG(w, h int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

// useBomb is an SVG whose <use> references fan out ten ways per level
// over a path of segs segments.
func useBomb(levels, segs int) string {
	var sb strings.Builder
	sb.WriteString("<svg width=100 height=100><defs><path id=a0 d='M0 0" + strings.Repeat(" L1 1", segs) + "'/>")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&sb, "<g id=a%d>%s</g>", i, strings.Repeat(fmt.Sprintf("<use href='#a%d'/>", i-1), 10))
	}
	fmt.Fprintf(&sb, "</defs><use href='#a%d'/></svg>", levels)
	return sb.String()
}

// Hostile documents finish quickly, with a PDF or with ErrLimitExceeded.
// Without the limits each case hangs, crashes or uses gigabytes.
//
// "Quickly" is at most 30s, or a hundred times the conversion of a benign
// 1000-paragraph document measured in the same process, whichever is
// longer: the race detector with coverage slows conversions fifty-fold or
// more (deep nesting most), and more when every package's tests run at once.
func TestHostileInputs(t *testing.T) {
	benign := strings.Repeat("<p>Paragraph with <b>bold</b> text.</p>", 1000)
	baseline := time.Duration(math.MaxInt64)
	for range 2 {
		start := time.Now()
		_, err := FromHTML(t.Context(), benign)
		require.NoError(t, err)
		baseline = min(baseline, time.Since(start))
	}
	bound := max(30*time.Second, 100*baseline)
	rep := strings.Repeat
	nest := func(open, end string, n int, mid string) string {
		return rep(open, n) + mid + rep(end, n)
	}
	cases := []struct {
		name    string
		html    string
		opts    []Option
		limit   bool  // the typed limit error is expected
		maxMB   int64 // bound on bytes allocated, in MB (0: not checked)
		withTOC bool
	}{
		{name: "nested divs", html: nest("<div>", "</div>", 10000, "x")},
		{name: "nested lists", html: nest("<ul><li>", "</li></ul>", 1500, "x")},
		{name: "unclosed formatting", html: rep("<b><i><u>", 10000) + "x"},
		{name: "unclosed tables", html: rep("<table><tr><td>", 1500) + "x"},
		{name: "descendant selector backtracking", html: "<style>p div div div div div div div div{color:red}</style>" +
			nest("<div>", "</div>", 400, "x")},
		{name: "deep @media", html: "<style>" + nest("@media all{", "}", 50000, "p{color:red}") + "</style><p>x"},
		{name: "deep :not", html: "<style>" + nest(":not(", ")", 50000, "p") + "{color:red}</style><p>x"},
		{name: "huge colspan", html: "<table><tr><td colspan=1000000000>x<td rowspan=1000000000>y</table>"},
		{name: "many colspans", html: "<table><tr>" + rep("<td colspan=1000>x", 3000) + "</table>", maxMB: 400},
		{name: "many rowspans", html: "<table>" + rep("<tr>"+rep("<td rowspan=65534>x", 20), 300) + "</table>", maxMB: 600},
		{name: "giant lengths", html: "<div style='width:1e300px;padding:1e300px;letter-spacing:1e300px;font-size:1e300px'>hi</div>", limit: true},
		{name: "NaN lengths", html: "<div style='width:calc(1e308px*10);font-size:calc(0px/0)'>x</div>"},
		{name: "1e9px tall", html: "<div style='height:1e9px'>x</div>", limit: true, maxMB: 50},
		{name: "huge line height", html: "<p style='line-height:1e7px'>" + rep("a ", 100) + "</p>", limit: true},
		{name: "page breaks", html: rep("<p style='page-break-before:always'>x</p>", 2000), opts: []Option{MaxPages(500)}, limit: true},
		{name: "copies", html: "<p>x", opts: []Option{Copies(1000000)}, limit: true},
		{name: "list numbering", html: "<ol start=9223372036854775807 type=a><li>a<li>b</ol><ol start=-2147483648 type=i><li>c</ol>"},
		{name: "many floats", html: rep("<div style='float:left;width:1px;height:1px'></div>", 20000)},
		{name: "big TOC", html: rep("<h1>Heading</h1>", 2000), withTOC: true},
		{name: "box budget", html: rep("<p>x</p>", 5000), opts: []Option{MaxBoxes(1000)}, limit: true},
		// Each level re-lays its rows at their screen offset; nested, that
		// must not multiply per level.
		{name: "nested tables over a page", html: nest("<table><tr><td>aaaa bbbb cccc dddd eeee ffff</td></tr><tr><td>",
			"</td></tr></table>", 16, rep("<p>x</p>", 60))},
		{name: "svg use cycles", html: "<svg><g id=a><use href='#a'/></g><use id=b href='#c'/><use id=c href='#b'/></svg>"},
		{name: "svg deep groups", html: "<svg>" + nest("<g>", "</g>", 50000, "<rect width=1 height=1/>") + "</svg>"},
		{name: "png declaring 16000x16000", html: "<img width=10 src='" + dataURI("image/png", pngHeader(16000, 16000)) + "'>", maxMB: 100},
		{
			name: "image budget", html: rep("<img width=5 src='"+dataURI("image/png", grayPNG(40, 40))+"'>", 1) +
				"<img width=5 src='" + dataURI("image/png", grayPNG(41, 40)) + "'>",
			opts: []Option{MaxTotalImagePixels(2000)}, limit: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := New(tc.opts...)
			d.AddHTML(tc.html)
			if tc.withTOC {
				d.AddTOC()
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			data, err := d.Bytes()
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			switch {
			case tc.limit:
				assert.ErrorIs(t, err, ErrLimitExceeded)
			case err != nil:
				assert.NoError(t, err)
			default:
				pdfPages(t, data)
			}
			assert.LessOrEqual(t, elapsed, bound, "bound is 100 x %v for a benign document", baseline)
			if tc.maxMB > 0 {
				mb := int64(after.TotalAlloc-before.TotalAlloc) >> 20
				assert.LessOrEqual(t, mb, tc.maxMB, "allocated MB")
			}
		})
	}
}

// Many SVG images, or one drawn many times, are stopped by the document's
// SVG budget (each image is bounded by its own budget in package svg).
func TestSVGBudget(t *testing.T) {
	budget := GlobalOption(func(g *globalOptions) { g.SVGWorkLimit = 1000000 })
	svg := "<svg xmlns='http://www.w3.org/2000/svg' width='10' height='10'>" + strings.Repeat("<rect width='1' height='1'/>", 1000) + "</svg>"
	img := "<img width=10 height=10 src='" + dataURI("image/svg+xml", []byte(svg)) + "'>"
	_, err := FromHTML(t.Context(), strings.Repeat(img, 20), budget)
	require.NoError(t, err, "within budget")
	for name, html := range map[string]string{
		"one image drawn often": strings.Repeat(img, 100),
		"inline use fan-outs":   strings.Repeat(useBomb(3, 100), 20),
	} {
		_, err = FromHTML(t.Context(), html, budget)
		assert.ErrorIs(t, err, ErrLimitExceeded, name)
	}
}

// An image above MaxImagePixels is left out like a broken image.
func TestMaxImagePixels(t *testing.T) {
	html := "<img src='" + dataURI("image/png", grayPNG(20, 20)) + "'>"
	has := func(opts ...Option) bool {
		d := New(opts...)
		d.AddHTML(html)
		data, err := d.Bytes()
		require.NoError(t, err)
		return bytes.Contains(data, []byte("/Subtype /Image"))
	}
	assert.True(t, has(), "image missing with the default limit")
	assert.False(t, has(MaxImagePixels(399)), "image kept above MaxImagePixels")
}

// A long layout stops promptly when its context expires or is canceled.
//
// Parsing and styling the document come before layout first checks the
// context, so "promptly" is measured against a conversion whose context is
// canceled up front, in the same process: on a fast machine that takes
// tens of milliseconds, under the race detector with coverage seconds,
// while the whole conversion takes about twenty times as long. The bound
// is four times that baseline, and never less than the original 3s.
func TestContextStopsLayout(t *testing.T) {
	var sb strings.Builder
	for range 30000 {
		sb.WriteString("<p>Paragraph with <b>bold</b> text that wraps over a line or two when it is laid out.</p>")
	}
	html := sb.String()

	baseline := time.Duration(math.MaxInt64)
	for range 2 {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		d := New()
		d.AddHTML(html)
		start := time.Now()
		assert.ErrorIs(t, d.WriteContext(ctx, io.Discard), context.Canceled, "canceled")
		baseline = min(baseline, time.Since(start))
	}
	bound := max(3*time.Second, 4*baseline)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	d := New()
	d.AddHTML(html)
	start := time.Now()
	err := d.WriteContext(ctx, io.Discard)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "deadline")
	assert.LessOrEqual(t, time.Since(start), bound, "deadline of 50ms stopped the conversion late (bound is 4 x %v, the time to stop a canceled one)", baseline)
}

// A contained panic still closes the idle HTTP connections of the
// transports the conversion cloned (here for its proxy option).
func TestPanicClosesConnections(t *testing.T) {
	var open atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<p>x</p>")
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed, http.StateHijacked:
			open.Add(-1)
		}
	}
	srv.Start()
	defer srv.Close()
	for _, stage := range []string{"paint", "write"} {
		d := New(panicHook(func(s string) {
			if s == stage {
				panic("boom")
			}
		}))
		d.AddPage(srv.URL, Proxy("none"))
		require.ErrorAs(t, d.Write(io.Discard), new(*PanicError), stage)
		assert.Eventually(t, func() bool { return open.Load() == 0 }, 5*time.Second, 10*time.Millisecond,
			"%s: a connection stayed open", stage)
	}
}
