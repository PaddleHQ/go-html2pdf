package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// logOff is a level above every message: --log-level none.
const logOff = slog.Level(math.MaxInt32)

// logHandler prints the library's messages on stderr as wkhtmltopdf does:
// progress as it is, problems after "Warning: " or "Error: ", each followed
// by its attributes as key=value.
type logHandler struct {
	w     io.Writer
	mu    *sync.Mutex // shared by the handlers WithAttrs and WithGroup derive
	level slog.Level
	attrs string // attributes added by WithAttrs, already formatted
	group string // the open groups as a key prefix, "a.b."
}

func newLogHandler(w io.Writer, level slog.Level) *logHandler {
	return &logHandler{w: w, mu: &sync.Mutex{}, level: level}
}

func (h *logHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func (h *logHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	switch {
	case r.Level >= slog.LevelError:
		b.WriteString("Error: ")
	case r.Level >= slog.LevelWarn:
		b.WriteString("Warning: ")
	}
	b.WriteString(r.Message)
	b.WriteString(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(&b, h.group, a)
		return true
	})
	b.WriteByte('\n')
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := io.WriteString(h.w, b.String()); err != nil {
		return fmt.Errorf("writing a log message: %w", err)
	}
	return nil
}

func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	var b strings.Builder
	for _, a := range attrs {
		appendAttr(&b, h.group, a)
	}
	c := *h
	c.attrs += b.String()
	return &c
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.group += name + "."
	return &c
}

// print prints a message of the command itself, whose text is not constant
// as the library's are, at level l.
func (h *logHandler) print(ctx context.Context, l slog.Level, msg string) {
	if h.Enabled(ctx, l) {
		_ = h.Handle(ctx, slog.NewRecord(time.Time{}, l, msg, 0)) // stderr has nowhere to report its own failure
	}
}

// appendAttr writes " key=value" for a, and for each attribute of a group.
func appendAttr(b *strings.Builder, prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, g := range a.Value.Group() {
			appendAttr(b, prefix, g)
		}
		return
	}
	b.WriteString(" " + prefix + a.Key + "=" + quoteValue(a.Value.String()))
}

// quoteValue quotes s when it would not read as one value: when it is empty
// or has a space, a quote, an equals sign or a character that does not print.
func quoteValue(s string) string {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool {
		return r == '"' || r == '=' || unicode.IsSpace(r) || !unicode.IsPrint(r)
	}) {
		return strconv.Quote(s)
	}
	return s
}
