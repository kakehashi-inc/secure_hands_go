package modules

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// logTimeLayout is the timestamp layout of log lines (local time).
const logTimeLayout = "2006-01-02 15:04:05"

// outputMu serializes the writes of log lines and error messages so that lines
// written from concurrent goroutines never interleave.
var outputMu sync.Mutex

// logHandler is a slog.Handler that writes each record as one line.
//
// Text mode writes "YYYY-MM-DD HH:MM:SS LEVEL message key=value ..." in local
// time and drops records below Info. JSON mode drops records below Warn and
// writes {"time":"YYYY-MM-DD HH:MM:SS","level":"WARN","message":"message key=value ..."}.
// In both modes records below Warn go to stdout and Warn and above to stderr.
type logHandler struct {
	stdout     io.Writer
	stderr     io.Writer
	jsonOutput bool
	attrs      string // " key=value" pairs rendered by WithAttrs
	group      string // "a.b." key prefix opened by WithGroup
}

// jsonLogLine is the JSON form of a log line.
type jsonLogLine struct {
	Time    string `json:"time,omitempty"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// NewLogHandler returns a slog.Handler writing log lines to stdout and stderr.
// jsonOutput selects the JSON mode.
func NewLogHandler(stdout, stderr io.Writer, jsonOutput bool) slog.Handler {
	return &logHandler{stdout: stdout, stderr: stderr, jsonOutput: jsonOutput}
}

// Enabled reports whether records at level are written.
func (h *logHandler) Enabled(_ context.Context, level slog.Level) bool {
	if h.jsonOutput {
		return level >= slog.LevelWarn
	}
	return level >= slog.LevelInfo
}

// Handle writes r as one line, appending its attributes to the message as
// " key=value" pairs.
func (h *logHandler) Handle(_ context.Context, r slog.Record) error {
	var msg strings.Builder
	msg.WriteString(r.Message)
	msg.WriteString(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(&msg, h.group, a)
		return true
	})

	var ts string
	if !r.Time.IsZero() {
		ts = r.Time.Local().Format(logTimeLayout)
	}
	var line []byte
	if h.jsonOutput {
		b, err := json.Marshal(jsonLogLine{Time: ts, Level: r.Level.String(), Message: msg.String()})
		if err != nil {
			return err
		}
		line = b
	} else {
		if ts != "" {
			line = append(line, ts...)
			line = append(line, ' ')
		}
		line = append(line, r.Level.String()...)
		line = append(line, ' ')
		line = append(line, msg.String()...)
	}
	line = append(line, '\n')

	w := h.stdout
	if r.Level >= slog.LevelWarn {
		w = h.stderr
	}
	outputMu.Lock()
	defer outputMu.Unlock()
	_, err := w.Write(line)
	return err
}

// WithAttrs returns a handler that appends attrs to every record's message.
func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	var b strings.Builder
	b.WriteString(h.attrs)
	for _, a := range attrs {
		appendAttr(&b, h.group, a)
	}
	h2 := *h
	h2.attrs = b.String()
	return &h2
}

// WithGroup returns a handler that prefixes the keys of later attributes with
// name and a dot.
func (h *logHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	h2 := *h
	h2.group = h.group + name + "."
	return &h2
}

// appendAttr writes a to b as " key=value", prefixing the key with group.
// Group values are flattened into dotted keys; empty attributes and empty
// groups are skipped.
func appendAttr(b *strings.Builder, group string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Key == "" && a.Value.Any() == nil {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		if a.Key != "" {
			group += a.Key + "."
		}
		for _, ga := range a.Value.Group() {
			appendAttr(b, group, ga)
		}
		return
	}
	b.WriteByte(' ')
	b.WriteString(group)
	b.WriteString(a.Key)
	b.WriteByte('=')
	b.WriteString(quoteIfNeeded(a.Value.String()))
}

// quoteIfNeeded returns s as a Go quoted string when it is empty or contains
// a space, '=', '"' or a non-printable character, and s unchanged otherwise.
func quoteIfNeeded(s string) string {
	if s == "" {
		return strconv.Quote(s)
	}
	for _, r := range s {
		if unicode.IsSpace(r) || r == '=' || r == '"' || !unicode.IsPrint(r) {
			return strconv.Quote(s)
		}
	}
	return s
}

// WriteError writes msg to w as the line "Error: msg", or as {"error":"msg"}
// when jsonOutput is set.
func WriteError(w io.Writer, msg string, jsonOutput bool) {
	line := "Error: " + msg + "\n"
	if jsonOutput {
		// Marshalling a struct holding a single string cannot fail.
		b, _ := json.Marshal(struct {
			Error string `json:"error"`
		}{msg})
		line = string(b) + "\n"
	}
	outputMu.Lock()
	defer outputMu.Unlock()
	_, _ = io.WriteString(w, line)
}
