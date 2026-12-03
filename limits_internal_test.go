package html2pdf

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setPanicHook installs testPanicHook for one test.
func setPanicHook(t *testing.T, f func(stage string)) {
	t.Helper()
	testPanicHook = f
	t.Cleanup(func() { testPanicHook = nil })
}

// Every public conversion entry point turns a panic into a *PanicError.
func TestPanicContained(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "in.html")
	require.NoError(t, os.WriteFile(page, []byte("<p>x</p>"), 0o644))
	doc := func() *Document {
		d := New()
		d.AddHTML("<p>x</p>")
		return d
	}
	entries := map[string]func() error{
		"Write":        func() error { return doc().Write(io.Discard) },
		"WriteContext": func() error { return doc().WriteContext(t.Context(), io.Discard) },
		"Bytes":        func() error { _, err := doc().Bytes(); return err },
		"FromHTML":     func() error { _, err := FromHTML("<p>x</p>"); return err },
		"FromURL":      func() error { _, err := FromURL(page); return err },
	}
	for _, stage := range []string{"render", "paint", "write"} {
		setPanicHook(t, func(s string) {
			if s == stage {
				panic(fmt.Errorf("injected in %s: %w", s, io.ErrUnexpectedEOF))
			}
		})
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
	setPanicHook(t, func(string) {
		var m map[string]int
		m["x"]++ //nolint:staticcheck // SA5000: a deliberate runtime error, to test that it is contained
	})
	_, err := FromHTML("<p>x")
	assert.ErrorAs(t, err, new(*PanicError), "runtime error")

	// runtime.Goexit is not a panic and must not be turned into an error
	setPanicHook(t, func(string) { runtime.Goexit() })
	returned := make(chan bool, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = FromHTML("<p>x")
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
