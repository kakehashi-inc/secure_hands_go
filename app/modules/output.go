package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// OutputMode is the output form selected by the global flags: text (no
// flag), quiet (-q) or JSON (--json).
type OutputMode int

const (
	// OutputText prints results, status messages and Info logs as text.
	OutputText OutputMode = iota
	// OutputQuiet prints only the result; Info logs are not printed.
	OutputQuiet
	// OutputJSON prints the result, warnings and errors as JSON; Info logs
	// are not printed.
	OutputJSON
)

// logTimeLayout is the timestamp layout of log lines (OS time zone).
const logTimeLayout = "2006-01-02 15:04:05"

// logDateLayout is the date in the names of the log files.
const logDateLayout = "2006-01-02"

// outputMu serializes the writes of log lines and error messages so that lines
// written from concurrent goroutines never interleave.
var outputMu sync.Mutex

// initialSlogHandler is the handler of the default logger before any
// slog.SetDefault. It writes through the log package, which slog.SetDefault
// sends to the new default handler, so a default handler must not pass
// records to it.
var initialSlogHandler = slog.Default().Handler()

// consoleHandler returns h, or a text handler on os.Stdout and os.Stderr
// when h is initialSlogHandler.
func consoleHandler(h slog.Handler) slog.Handler {
	if h == nil || h == initialSlogHandler {
		return NewLogHandler(os.Stdout, os.Stderr, OutputText)
	}
	return h
}

// MarshalJSON returns the JSON encoding of v without a trailing newline,
// indented by two spaces when indent is set. Unlike json.Marshal it leaves
// "<", ">" and "&" as they are: the result is printed or served as JSON and
// never placed inside HTML.
func MarshalJSON(v any, indent bool) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// logHandler is a slog.Handler that writes each record as one line.
//
// The text form is "YYYY-MM-DD HH:MM:SS LEVEL message key=value ..." in the OS
// time zone. The JSON form is
// {"time":"YYYY-MM-DD HH:MM:SS","level":"WARN","message":"message key=value ..."}.
// Records below Warn go to stdout and Warn and above to stderr. The text mode
// writes Info and above; the quiet and JSON modes write Warn and above only.
type logHandler struct {
	stdout io.Writer
	stderr io.Writer
	mode   OutputMode
	attrs  string // " key=value" pairs rendered by WithAttrs
	group  string // "a.b." key prefix opened by WithGroup
}

// jsonLogLine is the JSON form of a log line.
type jsonLogLine struct {
	Time    string `json:"time,omitempty"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// NewLogHandler returns a slog.Handler writing log lines to stdout and stderr
// in the given output mode.
func NewLogHandler(stdout, stderr io.Writer, mode OutputMode) slog.Handler {
	return &logHandler{stdout: stdout, stderr: stderr, mode: mode}
}

// Enabled reports whether records at level are written.
func (h *logHandler) Enabled(_ context.Context, level slog.Level) bool {
	if h.mode == OutputText {
		return level >= slog.LevelInfo
	}
	return level >= slog.LevelWarn
}

// Handle writes r as one line, appending its attributes to the message as
// " key=value" pairs.
func (h *logHandler) Handle(_ context.Context, r slog.Record) error {
	msg := renderMessage(r, h.attrs, h.group)
	var ts string
	if !r.Time.IsZero() {
		ts = r.Time.Local().Format(logTimeLayout)
	}
	var line []byte
	if h.mode == OutputJSON {
		b, err := MarshalJSON(jsonLogLine{Time: ts, Level: r.Level.String(), Message: msg}, false)
		if err != nil {
			return err
		}
		line = append(b, '\n')
	} else {
		line = textLogLine(ts, r.Level, msg)
	}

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
	h2 := *h
	h2.attrs = renderAttrs(h.attrs, h.group, attrs)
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

// renderMessage returns the message of r followed by attrs and the
// attributes of r as " key=value" pairs, the latter prefixed with group.
func renderMessage(r slog.Record, attrs, group string) string {
	var msg strings.Builder
	msg.WriteString(r.Message)
	msg.WriteString(attrs)
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(&msg, group, a)
		return true
	})
	return msg.String()
}

// renderAttrs returns prev followed by attrs as " key=value" pairs prefixed
// with group.
func renderAttrs(prev, group string, attrs []slog.Attr) string {
	var b strings.Builder
	b.WriteString(prev)
	for _, a := range attrs {
		appendAttr(&b, group, a)
	}
	return b.String()
}

// textLogLine returns the text line "<ts> LEVEL msg\n"; the time stamp and
// its space are left out when ts is empty.
func textLogLine(ts string, level slog.Level, msg string) []byte {
	line := make([]byte, 0, len(ts)+len(msg)+8)
	if ts != "" {
		line = append(line, ts...)
		line = append(line, ' ')
	}
	line = append(line, level.String()...)
	line = append(line, ' ')
	line = append(line, msg...)
	return append(line, '\n')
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

// jsonError is the JSON form of an error message. Code is the API error code
// of the failure when it is known.
type jsonError struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

// WriteError writes msg to w as the line "Error: msg", or in the JSON mode as
// {"error":"msg","code":"<code>"} (code is omitted when empty).
func WriteError(w io.Writer, msg, code string, mode OutputMode) {
	line := "Error: " + msg + "\n"
	if mode == OutputJSON {
		// Marshalling a struct of strings cannot fail.
		b, _ := MarshalJSON(jsonError{Error: msg, Code: code}, false)
		line = string(b) + "\n"
	}
	outputMu.Lock()
	defer outputMu.Unlock()
	_, _ = io.WriteString(w, line)
}

// --- Log files ---

// LogKind is one kind of log file.
type LogKind int

const (
	// LogApp holds the Info and Warn records.
	LogApp LogKind = iota
	// LogError holds the Error records.
	LogError
	// LogAuth holds the authentication events.
	LogAuth
	// LogAccess holds the HTTP requests of the public listener.
	LogAccess
	// LogAudit holds the audit log rows.
	LogAudit

	numLogKinds
)

// LogKinds lists every kind of log file.
var LogKinds = []LogKind{LogApp, LogError, LogAuth, LogAccess, LogAudit}

// logKindNames are the names of the kinds: the name of the subdirectory and
// the prefix of the file names.
var logKindNames = [numLogKinds]string{"app", "error", "auth", "access", "audit"}

// String returns the name of k ("app", "error", "auth", "access", "audit").
func (k LogKind) String() string {
	if k < 0 || k >= numLogKinds {
		return "unknown"
	}
	return logKindNames[k]
}

// ext returns the extension of the files of k: ".jsonl" for the JSON Lines
// kinds and ".log" for the text kinds.
func (k LogKind) ext() string {
	if k == LogAccess || k == LogAudit {
		return ".jsonl"
	}
	return ".log"
}

// authLogName is the fixed name of the current auth file.
const authLogName = "auth.log"

// LogFileStats is the write state of one kind of log file since the log
// files were opened.
type LogFileStats struct {
	// Dropped counts the lines that could not be written.
	Dropped int64
	// LastFailureAt is the time of the last failure; zero without failures.
	LastFailureAt time.Time
}

// LogFiles writes the log files of a data directory: one subdirectory per
// kind in <data-dir>/logs, with one file per day of the OS time zone. The
// files of a day are named <kind>-YYYY-MM-DD.log (.jsonl for access and
// audit), except for auth, whose current file is always auth.log and is
// renamed to auth-YYYY-MM-DD.log by the first write of a later day.
//
// No goroutine or timer runs. A file is opened, and the day compared, only
// when a line is written. The oldest day of the files of each kind is kept in
// memory for NextExpiry; it is read from the directory when the log files are
// opened, when a write opens a file, and when DeleteExpired runs.
//
// A line that cannot be written is dropped and counted; the kind is not
// opened again until LogFileRetryDelay has passed. Warnings about the log
// files themselves go only to the standard error handler given to
// OpenLogFiles.
type LogFiles struct {
	dir   string // <data-dir>/logs
	loc   *time.Location
	std   slog.Handler
	files [numLogKinds]*logFile // nil for the kinds that are not written

	// now, open, rename and remove are the clock and the file operations.
	now    func() time.Time
	open   func(path string) (io.WriteCloser, error)
	rename func(oldPath, newPath string) error
	remove func(path string) error

	changeMu sync.Mutex
	onChange func()
}

// logFile is the state of one kind of log file.
type logFile struct {
	mu   sync.Mutex
	kind LogKind
	dir  string
	w    io.WriteCloser // the open file; nil when closed
	// day is the start of the day of the file: of the open file for the
	// dated kinds (zero when closed), and of the existing auth.log for auth
	// (zero when there is none).
	day time.Time
	// oldest is the start of the oldest day among the files of the kind;
	// zero when there are none.
	oldest time.Time

	retryAt        time.Time // no open before this time
	rotateRetryAt  time.Time // no rename of auth.log before this time
	writeWarnedAt  time.Time
	rotateWarnedAt time.Time
	stats          LogFileStats
}

// OpenLogFiles prepares the log files of the kinds in <dataDir>/logs. std
// receives the warnings about the log files themselves and must not write to
// these log files; the initial handler of slog is replaced by a text handler
// on the standard output and error. It reads the directory of each kind and
// renames an auth.log whose modification time is on an earlier day; no file
// is opened until a line is written.
func OpenLogFiles(dataDir string, std slog.Handler, kinds ...LogKind) *LogFiles {
	l := &LogFiles{
		dir:    filepath.Join(dataDir, LogsDirName),
		loc:    time.Local,
		std:    consoleHandler(std),
		now:    time.Now,
		open:   openLogFile,
		rename: os.Rename,
		remove: os.Remove,
	}
	l.init(kinds)
	return l
}

// init creates the state of kinds, reads their directories and renames an
// auth.log of an earlier day.
func (l *LogFiles) init(kinds []LogKind) {
	for _, k := range kinds {
		if k < 0 || k >= numLogKinds || l.files[k] != nil {
			continue
		}
		f := &logFile{kind: k, dir: filepath.Join(l.dir, k.String())}
		l.files[k] = f
		f.mu.Lock()
		if k == LogAuth {
			if fi, err := os.Lstat(filepath.Join(f.dir, authLogName)); err == nil && fi.Mode().IsRegular() {
				f.day = l.startOfDay(fi.ModTime())
				if f.day.Before(l.startOfDay(l.now())) {
					l.rotateAuth(f, l.now())
				}
			}
		}
		l.rescan(f)
		f.mu.Unlock()
	}
}

// openLogFile opens path for appending, creating it with mode 0600.
func openLogFile(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
}

// SetOnChange sets fn to be called when the oldest day of a kind changes
// because a write created a file. fn must not block or write log lines.
func (l *LogFiles) SetOnChange(fn func()) {
	l.changeMu.Lock()
	defer l.changeMu.Unlock()
	l.onChange = fn
}

// changed calls the function set by SetOnChange.
func (l *LogFiles) changed() {
	l.changeMu.Lock()
	fn := l.onChange
	l.changeMu.Unlock()
	if fn != nil {
		fn()
	}
}

// Writes reports whether l writes the files of kind.
func (l *LogFiles) Writes(kind LogKind) bool {
	return l != nil && kind >= 0 && kind < numLogKinds && l.files[kind] != nil
}

// Write appends line, which must end with a newline, to the file of kind for
// the current day with a single write. Nothing happens for a kind that l
// does not write. A line that cannot be written is dropped and counted.
func (l *LogFiles) Write(kind LogKind, line []byte) {
	if !l.Writes(kind) {
		return
	}
	f := l.files[kind]
	f.mu.Lock()
	defer f.mu.Unlock()
	now := l.now()
	day := l.startOfDay(now)
	if !f.day.IsZero() && !f.day.Equal(day) {
		if kind == LogAuth {
			if !now.Before(f.rotateRetryAt) {
				l.rotateAuth(f, now)
			}
		} else {
			f.close()
		}
	}
	if f.w == nil {
		if now.Before(f.retryAt) {
			f.drop(now)
			return
		}
		if err := l.openFile(f, day); err != nil {
			l.writeFailed(f, now, err)
			return
		}
	}
	if _, err := f.w.Write(line); err != nil {
		_ = f.w.Close()
		f.w = nil
		if kind != LogAuth {
			f.day = time.Time{}
		}
		l.writeFailed(f, now, err)
	}
}

// WriteText appends the text line "YYYY-MM-DD HH:MM:SS LEVEL msg key=value
// ..." (the time of the OS time zone) to the file of kind. Nothing happens
// for a kind that l does not write.
func (l *LogFiles) WriteText(kind LogKind, level slog.Level, msg string, attrs ...slog.Attr) {
	if !l.Writes(kind) {
		return
	}
	ts := l.now().In(l.loc).Format(logTimeLayout)
	l.Write(kind, textLogLine(ts, level, renderAttrs(msg, "", attrs)))
}

// openFile opens the file of f for day, creating its directory (0700) and
// the file (0600) when missing. A newly started file updates the oldest day.
func (l *LogFiles) openFile(f *logFile, day time.Time) error {
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return err
	}
	name := authLogName
	if f.kind != LogAuth {
		name = l.datedName(f.kind, day)
	}
	w, err := l.open(filepath.Join(f.dir, name))
	if err != nil {
		return err
	}
	f.w = w
	if f.day.IsZero() {
		f.day = day
		before := f.oldest
		l.rescan(f)
		if !f.oldest.Equal(before) {
			l.changed()
		}
	}
	return nil
}

// rotateAuth closes auth.log and moves it to auth-<day of f>.log, appending
// to that file when it exists. On failure auth.log stays in use, a warning is
// given at most once per LogFileWarnInterval, and the next attempt waits for
// LogFileRetryDelay.
func (l *LogFiles) rotateAuth(f *logFile, now time.Time) {
	f.close()
	src := filepath.Join(f.dir, authLogName)
	dst := filepath.Join(f.dir, l.datedName(LogAuth, f.day))
	err := l.moveFile(src, dst)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		f.day = time.Time{}
		f.rotateRetryAt = time.Time{}
		return
	}
	f.rotateRetryAt = now.Add(LogFileRetryDelay)
	if f.rotateWarnedAt.IsZero() || now.Sub(f.rotateWarnedAt) >= LogFileWarnInterval {
		f.rotateWarnedAt = now
		l.warn("log file rotate failed", f.kind, err)
	}
}

// moveFile renames src to dst, or appends src to dst and removes src when
// dst exists.
func (l *LogFiles) moveFile(src, dst string) error {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		return l.rename(src, dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := l.open(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = in.Close()
	return l.remove(src)
}

// writeFailed drops the line, keeps the kind closed for LogFileRetryDelay
// and gives a warning at most once per LogFileWarnInterval.
func (l *LogFiles) writeFailed(f *logFile, now time.Time, err error) {
	f.drop(now)
	f.retryAt = now.Add(LogFileRetryDelay)
	if f.writeWarnedAt.IsZero() || now.Sub(f.writeWarnedAt) >= LogFileWarnInterval {
		f.writeWarnedAt = now
		l.warn("log file write failed", f.kind, err)
	}
}

// drop counts a line that was not written.
func (f *logFile) drop(now time.Time) {
	f.stats.Dropped++
	f.stats.LastFailureAt = now
}

// close closes the open file of f. The dated kinds forget its day.
func (f *logFile) close() {
	if f.w != nil {
		_ = f.w.Close()
		f.w = nil
	}
	if f.kind != LogAuth {
		f.day = time.Time{}
	}
}

// warn writes a WARN line about kind to the standard error handler only.
func (l *LogFiles) warn(msg string, kind LogKind, err error) {
	if l.std == nil || !l.std.Enabled(context.Background(), slog.LevelWarn) {
		return
	}
	r := slog.NewRecord(time.Now(), slog.LevelWarn, msg, 0)
	r.AddAttrs(slog.String("kind", kind.String()))
	if err != nil {
		r.AddAttrs(slog.String("error", err.Error()))
	}
	_ = l.std.Handle(context.Background(), r)
}

// Stats returns the write state of kind; zero for a kind that l does not
// write and for a nil l.
func (l *LogFiles) Stats(kind LogKind) LogFileStats {
	if !l.Writes(kind) {
		return LogFileStats{}
	}
	f := l.files[kind]
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats
}

// Close closes the open files.
func (l *LogFiles) Close() {
	if l == nil {
		return
	}
	for _, f := range l.files {
		if f != nil {
			f.mu.Lock()
			if f.w != nil {
				_ = f.w.Close()
				f.w = nil
			}
			f.mu.Unlock()
		}
	}
}

// startOfDay returns 00:00 of the day of t in the time zone of l.
func (l *LogFiles) startOfDay(t time.Time) time.Time {
	y, m, d := t.In(l.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, l.loc)
}

// datedName returns the file name of kind for day.
func (l *LogFiles) datedName(kind LogKind, day time.Time) string {
	return kind.String() + "-" + day.Format(logDateLayout) + kind.ext()
}

// logEntry is one file of a kind with the start of the day it stands for.
type logEntry struct {
	name string
	day  time.Time
}

// scan returns the files of f: the regular files named <kind>-YYYY-MM-DD<ext>
// with the day of their name, and for auth also auth.log with the day of its
// modification time. Other entries are ignored.
func (l *LogFiles) scan(f *logFile) []logEntry {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return nil
	}
	prefix, ext := f.kind.String()+"-", f.kind.ext()
	var out []logEntry
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		if f.kind == LogAuth && name == authLogName {
			if info, err := e.Info(); err == nil {
				out = append(out, logEntry{name: name, day: l.startOfDay(info.ModTime())})
			}
			continue
		}
		date, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		if date, ok = strings.CutSuffix(date, ext); !ok || len(date) != len(logDateLayout) {
			continue
		}
		day, err := time.ParseInLocation(logDateLayout, date, l.loc)
		if err != nil {
			continue
		}
		out = append(out, logEntry{name: name, day: day})
	}
	return out
}

// rescan sets the oldest day of f from its directory. f.mu must be held.
func (l *LogFiles) rescan(f *logFile) {
	f.oldest = time.Time{}
	for _, e := range l.scan(f) {
		if f.oldest.IsZero() || e.day.Before(f.oldest) {
			f.oldest = e.day
		}
	}
}

// Rescan reads the directory of every kind again and updates the oldest
// days, so that files written by another process count for the retention.
func (l *LogFiles) Rescan() {
	if l == nil {
		return
	}
	for _, f := range l.files {
		if f == nil {
			continue
		}
		f.mu.Lock()
		l.rescan(f)
		f.mu.Unlock()
	}
}

// LogFileExpiry returns the time after which a log file of day is deleted
// when its kind keeps days days: 00:00 of the day after day, plus days
// days, in the time zone of day.
func LogFileExpiry(day time.Time, days int) time.Time {
	y, m, d := day.Date()
	return time.Date(y, m, d+1+days, 0, 0, 0, 0, day.Location())
}

// NextExpiry returns the earliest time at which a file of a kind written by
// l expires, given the days each kind keeps, from the oldest days in memory;
// ok is false when there are no files.
func (l *LogFiles) NextExpiry(days func(LogKind) int) (next time.Time, ok bool) {
	if l == nil {
		return time.Time{}, false
	}
	for _, f := range l.files {
		if f == nil {
			continue
		}
		f.mu.Lock()
		oldest := f.oldest
		f.mu.Unlock()
		if oldest.IsZero() {
			continue
		}
		if t := LogFileExpiry(oldest, days(f.kind)); !ok || t.Before(next) {
			next, ok = t, true
		}
	}
	return next, ok
}

// DeleteExpired deletes the files of every kind written by l that have
// expired at now, given the days each kind keeps, closing a file that is
// open first, and reads the oldest days again. For each kind with a file
// that could not be deleted it gives a warning; that file stays in the
// oldest day.
func (l *LogFiles) DeleteExpired(now time.Time, days func(LogKind) int) {
	if l == nil {
		return
	}
	for _, f := range l.files {
		if f == nil {
			continue
		}
		f.mu.Lock()
		var failure error
		for _, e := range l.scan(f) {
			if now.Before(LogFileExpiry(e.day, days(f.kind))) {
				continue
			}
			current := f.kind == LogAuth && e.name == authLogName ||
				f.kind != LogAuth && f.w != nil && e.name == l.datedName(f.kind, f.day)
			if current {
				f.close()
			}
			err := l.remove(filepath.Join(f.dir, e.name))
			switch {
			case err == nil || errors.Is(err, fs.ErrNotExist):
				if f.kind == LogAuth && e.name == authLogName {
					f.day = time.Time{}
				}
			case failure == nil:
				failure = err
			}
		}
		l.rescan(f)
		f.mu.Unlock()
		if failure != nil {
			l.warn("log file delete failed", f.kind, failure)
		}
	}
}

// fileHandler is a slog.Handler that passes every record to std and writes
// the Info and Warn records to the app file and the Error and higher records
// to the error file, as text lines "YYYY-MM-DD HH:MM:SS LEVEL message
// key=value ..." in the time zone of the log files. The files are written
// whatever the output mode of std; records below Info are not written.
type fileHandler struct {
	std   slog.Handler
	files *LogFiles
	attrs string
	group string
}

// NewFileLogHandler returns a slog.Handler that passes every record to std
// and also writes the app and error records to files. The initial handler of
// slog is replaced by a text handler on the standard output and error, so
// that the result can become the default handler.
func NewFileLogHandler(std slog.Handler, files *LogFiles) slog.Handler {
	return &fileHandler{std: consoleHandler(std), files: files}
}

// fileKind returns the kind of log file for records at level; ok is false
// for the levels that are not written to a file.
func fileKind(level slog.Level) (kind LogKind, ok bool) {
	switch {
	case level >= slog.LevelError:
		return LogError, true
	case level >= slog.LevelInfo:
		return LogApp, true
	}
	return 0, false
}

// Enabled reports whether std or a log file takes records at level.
func (h *fileHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if kind, ok := fileKind(level); ok && h.files.Writes(kind) {
		return true
	}
	return h.std.Enabled(ctx, level)
}

// Handle passes r to std when std takes its level and writes it to its log
// file.
func (h *fileHandler) Handle(ctx context.Context, r slog.Record) error {
	var err error
	if h.std.Enabled(ctx, r.Level) {
		err = h.std.Handle(ctx, r)
	}
	if kind, ok := fileKind(r.Level); ok && h.files.Writes(kind) {
		t := r.Time
		if t.IsZero() {
			t = h.files.now()
		}
		ts := t.In(h.files.loc).Format(logTimeLayout)
		h.files.Write(kind, textLogLine(ts, r.Level, renderMessage(r, h.attrs, h.group)))
	}
	return err
}

// WithAttrs returns a handler that adds attrs to every record.
func (h *fileHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	h2 := *h
	h2.std = h.std.WithAttrs(attrs)
	h2.attrs = renderAttrs(h.attrs, h.group, attrs)
	return &h2
}

// WithGroup returns a handler that prefixes the keys of later attributes with
// name and a dot.
func (h *fileHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	h2 := *h
	h2.std = h.std.WithGroup(name)
	h2.group = h.group + name + "."
	return &h2
}
