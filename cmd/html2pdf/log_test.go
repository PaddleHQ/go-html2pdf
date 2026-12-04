package main

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLogHandler(t *testing.T) {
	var b bytes.Buffer
	log := slog.New(newLogHandler(&b, slog.LevelInfo))
	ctx := t.Context()
	log.InfoContext(ctx, "Loading pages (1/3)")
	log.WarnContext(ctx, "failed to load resource", slog.String("url.full", "http://x/a b.png"), slog.String("exception.message", ""))
	log.With(slog.Int("n", 1)).WithGroup("g").ErrorContext(ctx, "stopped", slog.Group("h", slog.Bool("ok", false)), slog.String("s", `a"b`))
	assert.Equal(t, "Loading pages (1/3)\n"+
		"Warning: failed to load resource url.full=\"http://x/a b.png\" exception.message=\"\"\n"+
		"Error: stopped n=1 g.h.ok=false g.s=\"a\\\"b\"\n", b.String())
}

func TestLogHandlerLevel(t *testing.T) {
	for level, want := range map[slog.Level]string{
		slog.LevelInfo:  "i\nWarning: w\nError: e\n",
		slog.LevelWarn:  "Warning: w\nError: e\n",
		slog.LevelError: "Error: e\n",
		logOff:          "",
	} {
		var b bytes.Buffer
		h := newLogHandler(&b, level)
		log := slog.New(h)
		log.InfoContext(t.Context(), "i")
		h.print(t.Context(), slog.LevelWarn, "w")
		log.ErrorContext(t.Context(), "e")
		assert.Equal(t, want, b.String(), "level %v", level)
	}
}
