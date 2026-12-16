package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
)

// lineHandler writes each record as one line "YYYY-MM-DD HH:MM:SS LEVEL
// message key=value ...": Info and below to out, Warn and above to errOut.
type lineHandler struct {
	out, errOut io.Writer
	level       slog.Level
	mu          *sync.Mutex
	attrs       []slog.Attr
}

func newLineHandler(out, errOut io.Writer, level slog.Level) *lineHandler {
	return &lineHandler{out: out, errOut: errOut, level: level, mu: &sync.Mutex{}}
}

func (h *lineHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func (h *lineHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Time.Format("2006-01-02 15:04:05"))
	b.WriteByte(' ')
	b.WriteString(r.Level.String())
	b.WriteByte(' ')
	b.WriteString(r.Message)
	write := func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value.Any())
		return true
	}
	for _, a := range h.attrs {
		write(a)
	}
	r.Attrs(write)
	b.WriteByte('\n')
	w := h.out
	if r.Level >= slog.LevelWarn {
		w = h.errOut
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(w, b.String())
	return err
}

func (h *lineHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	return &c
}

// WithGroup returns h: the lines have no groups.
func (h *lineHandler) WithGroup(string) slog.Handler { return h }
