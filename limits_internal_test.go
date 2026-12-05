package html2pdf

import (
	"context"
	"fmt"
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
			"FromHTML":     func() error { _, err := FromHTML(t.Context(), "<p>x</p>", hook); return err },
			"FromURL":      func() error { _, err := FromURL(t.Context(), page, hook); return err },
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
