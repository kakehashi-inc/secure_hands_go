package modules

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// textLine matches one text log line without its message.
var textLine = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} (INFO|WARN|ERROR) `)

func TestLogHandlerModes(t *testing.T) {
	for _, tc := range []struct {
		mode       OutputMode
		wantStdout string // substring, "" means empty
		wantStderr string
	}{
		{OutputText, "INFO started port=8080", "WARN slow name=\"a b\" cmd=<email>"},
		{OutputQuiet, "", "WARN slow name=\"a b\" cmd=<email>"},
		{OutputJSON, "", `"level":"WARN","message":"slow name=\"a b\" cmd=<email>"`},
	} {
		var stdout, stderr bytes.Buffer
		log := slog.New(NewLogHandler(&stdout, &stderr, tc.mode))
		log.Debug("hidden")
		log.Info("started", "port", 8080)
		log.Warn("slow", "name", "a b", "cmd", "<email>")

		if tc.wantStdout == "" {
			if stdout.Len() != 0 {
				t.Errorf("mode %d: stdout %q, want empty", tc.mode, stdout.String())
			}
		} else {
			if !strings.Contains(stdout.String(), tc.wantStdout) || !textLine.MatchString(stdout.String()) {
				t.Errorf("mode %d: stdout %q, want %q", tc.mode, stdout.String(), tc.wantStdout)
			}
		}
		if !strings.Contains(stderr.String(), tc.wantStderr) {
			t.Errorf("mode %d: stderr %q, want %q", tc.mode, stderr.String(), tc.wantStderr)
		}
		if strings.Contains(stdout.String()+stderr.String(), "hidden") {
			t.Errorf("mode %d: a Debug record was written", tc.mode)
		}
		if n := strings.Count(stderr.String(), "\n"); n != 1 {
			t.Errorf("mode %d: %d stderr lines, want 1", tc.mode, n)
		}
	}
}

func TestLogHandlerAttrs(t *testing.T) {
	var stdout bytes.Buffer
	log := slog.New(NewLogHandler(&stdout, &stdout, OutputText)).With("k", "v").WithGroup("g")
	log.Info("m", "a", "", slog.Group("h", "b", 1))
	if !strings.HasSuffix(stdout.String(), ` INFO m k=v g.a="" g.h.b=1`+"\n") {
		t.Errorf("line %q", stdout.String())
	}
}

func TestWriteError(t *testing.T) {
	var b bytes.Buffer
	WriteError(&b, "boom", "not_found", OutputText)
	WriteError(&b, "boom", "not_found", OutputQuiet)
	WriteError(&b, "boom", "not_found", OutputJSON)
	WriteError(&b, "boom", "", OutputJSON)
	WriteError(&b, "use <email> & more", "", OutputJSON)
	want := "Error: boom\nError: boom\n" + `{"error":"boom","code":"not_found"}` + "\n" + `{"error":"boom"}` + "\n" +
		`{"error":"use <email> & more"}` + "\n"
	if b.String() != want {
		t.Errorf("WriteError output %q, want %q", b.String(), want)
	}
}

func TestMarshalJSON(t *testing.T) {
	v := map[string]any{"a": "<x> & y", "b": []int{1}}
	b, err := MarshalJSON(v, false)
	if err != nil || string(b) != `{"a":"<x> & y","b":[1]}` {
		t.Errorf("compact = %s %v", b, err)
	}
	b, err = MarshalJSON(v, true)
	if err != nil || string(b) != "{\n  \"a\": \"<x> & y\",\n  \"b\": [\n    1\n  ]\n}" {
		t.Errorf("indented = %s %v", b, err)
	}
	if _, err := MarshalJSON(func() {}, false); err == nil {
		t.Error("a function was encoded")
	}
}

func TestExitCodeOf(t *testing.T) {
	if ExitCodeOf(nil) != ExitSuccess {
		t.Error("nil")
	}
	if ExitCodeOf(errors.New("x")) != ExitGeneral {
		t.Error("plain error")
	}
	err := &ExitError{Code: ExitAuth, Message: "denied", ErrorCode: "forbidden"}
	wrapped := errors.Join(errors.New("context"), err)
	if ExitCodeOf(wrapped) != ExitAuth || ErrorCodeOf(wrapped) != "forbidden" {
		t.Errorf("wrapped ExitError: %d %q", ExitCodeOf(wrapped), ErrorCodeOf(wrapped))
	}
}

// testZone is the OS time zone of the log file tests: UTC+9, so that the day
// of the files differs from the UTC day for part of the day.
var testZone = time.FixedZone("UTC+9", 9*3600)

// testClock is a clock that moves only when the test moves it.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newTestLogFiles returns log files of kinds in dataDir with the clock of c,
// the test time zone, the real file operations and std for the warnings.
func newTestLogFiles(dataDir string, c *testClock, std slog.Handler, kinds ...LogKind) *LogFiles {
	l := &LogFiles{
		dir:    filepath.Join(dataDir, LogsDirName),
		loc:    testZone,
		std:    std,
		now:    c.now,
		open:   openLogFile,
		rename: os.Rename,
		remove: os.Remove,
	}
	l.init(kinds)
	return l
}

// readLog returns the content of the log file at logs/<rel> under dataDir.
func readLog(t *testing.T, dataDir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dataDir, LogsDirName, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func TestLogFilesAppAndError(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{t: time.Date(2026, 12, 14, 14, 59, 0, 0, time.UTC)} // 23:59 in UTC+9
	var stdout, stderr bytes.Buffer
	std := NewLogHandler(&stdout, &stderr, OutputQuiet)
	files := newTestLogFiles(dir, clock, std, LogKinds...)
	changes := 0
	files.SetOnChange(func() { changes++ })
	log := slog.New(NewFileLogHandler(std, files)).With("k", "v")

	log.Debug("hidden")
	log.Info("started", "port", 8080)
	log.Warn("slow")
	log.Error("broken", "error", "x y")
	clock.advance(2 * time.Minute) // 00:01 of the next day in UTC+9
	log.Info("next day")

	if stdout.Len() != 0 {
		t.Errorf("quiet stdout %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "WARN slow k=v") || !strings.Contains(stderr.String(), "ERROR broken k=v error=\"x y\"") {
		t.Errorf("stderr %q", stderr.String())
	}
	app1 := readLog(t, dir, "app/app-2026-12-14.log")
	lines := strings.Split(strings.TrimSuffix(app1, "\n"), "\n")
	if len(lines) != 2 || !textLine.MatchString(lines[0]) || !strings.HasSuffix(lines[0], " INFO started k=v port=8080") ||
		!strings.HasSuffix(lines[1], " WARN slow k=v") || strings.Contains(app1, "hidden") || strings.Contains(app1, "broken") {
		t.Errorf("app file of the first day %q", app1)
	}
	// The file of a line follows the clock of the log files; its time stamp is
	// the time of the record.
	if got := readLog(t, dir, "error/error-2026-12-14.log"); !textLine.MatchString(got) || !strings.HasSuffix(got, ` ERROR broken k=v error="x y"`+"\n") {
		t.Errorf("error file %q", got)
	}
	if got := readLog(t, dir, "app/app-2026-12-15.log"); !textLine.MatchString(got) || !strings.HasSuffix(got, " INFO next day k=v\n") {
		t.Errorf("app file of the next day %q", got)
	}
	if changes != 2 {
		t.Errorf("onChange called %d times, want 2 (first app and first error file)", changes)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{"", "app", "error"} {
			if fi, err := os.Stat(filepath.Join(dir, LogsDirName, p)); err != nil || fi.Mode().Perm() != 0o700 {
				t.Errorf("directory logs/%s: %v %v", p, fi.Mode(), err)
			}
		}
		if fi, err := os.Stat(filepath.Join(dir, LogsDirName, "app", "app-2026-12-15.log")); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode: %v %v", fi.Mode(), err)
		}
	}
	files.Close()
}

func TestLogFilesAuthRotation(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{t: time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)}
	files := newTestLogFiles(dir, clock, nil, LogAuth)
	files.Write(LogAuth, []byte("day one\n"))
	clock.advance(24 * time.Hour)
	files.Write(LogAuth, []byte("day two\n"))
	if got := readLog(t, dir, "auth/auth-2026-12-14.log"); got != "day one\n" {
		t.Errorf("renamed file %q", got)
	}
	if got := readLog(t, dir, "auth/auth.log"); got != "day two\n" {
		t.Errorf("auth.log %q", got)
	}
	files.Close()

	// At start, an auth.log last written on an earlier day is renamed, and
	// appended to an existing file of that day.
	authLog := filepath.Join(dir, LogsDirName, "auth", "auth.log")
	if err := os.WriteFile(filepath.Join(dir, LogsDirName, "auth", "auth-2026-12-15.log"), []byte("earlier\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(authLog, clock.now(), clock.now()); err != nil {
		t.Fatal(err)
	}
	clock.advance(24 * time.Hour)
	files = newTestLogFiles(dir, clock, nil, LogAuth)
	if _, err := os.Stat(authLog); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("auth.log of an earlier day was not moved: %v", err)
	}
	if got := readLog(t, dir, "auth/auth-2026-12-15.log"); got != "earlier\nday two\n" {
		t.Errorf("appended file %q", got)
	}
	// An auth.log of the current day stays in use.
	files.Write(LogAuth, []byte("day three\n"))
	files.Close()
	if err := os.Chtimes(authLog, clock.now(), clock.now()); err != nil {
		t.Fatal(err)
	}
	files = newTestLogFiles(dir, clock, nil, LogAuth)
	files.Write(LogAuth, []byte("more\n"))
	files.Close()
	if got := readLog(t, dir, "auth/auth.log"); got != "day three\nmore\n" {
		t.Errorf("auth.log of the current day %q", got)
	}
}

// failingFile is a log file whose writes fail with err.
type failingFile struct{ err error }

func (f failingFile) Write([]byte) (int, error) { return 0, f.err }
func (f failingFile) Close() error              { return nil }

func TestLogFilesWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		openErr  error // returned by open
		writeErr error // returned by every write of the opened file
	}{
		{"disk full", nil, syscall.ENOSPC},
		{"no permission", syscall.EACCES, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			clock := &testClock{t: time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)}
			var stderr bytes.Buffer
			files := newTestLogFiles(dir, clock, NewLogHandler(io.Discard, &stderr, OutputJSON), LogAccess)
			opens := 0
			files.open = func(string) (io.WriteCloser, error) {
				opens++
				if tc.openErr != nil {
					return nil, tc.openErr
				}
				return failingFile{tc.writeErr}, nil
			}
			files.Write(LogAccess, []byte("{}\n"))
			if opens != 1 || files.Stats(LogAccess).Dropped != 1 || !files.Stats(LogAccess).LastFailureAt.Equal(clock.now()) {
				t.Fatalf("first failure: %d opens, %+v", opens, files.Stats(LogAccess))
			}
			// Within the retry delay the file is not opened again.
			clock.advance(LogFileRetryDelay - time.Second)
			files.Write(LogAccess, []byte("{}\n"))
			if opens != 1 || files.Stats(LogAccess).Dropped != 2 {
				t.Errorf("within the retry delay: %d opens, %+v", opens, files.Stats(LogAccess))
			}
			// After it, the next write opens the file again.
			clock.advance(time.Second)
			files.Write(LogAccess, []byte("{}\n"))
			if opens != 2 || files.Stats(LogAccess).Dropped != 3 {
				t.Errorf("after the retry delay: %d opens, %+v", opens, files.Stats(LogAccess))
			}
			// One warning per kind per warning interval.
			if n := strings.Count(stderr.String(), "log file write failed kind=access"); n != 1 {
				t.Errorf("%d warnings in the first interval: %q", n, stderr.String())
			}
			clock.advance(LogFileWarnInterval)
			files.Write(LogAccess, []byte("{}\n"))
			if n := strings.Count(stderr.String(), "log file write failed kind=access"); n != 2 {
				t.Errorf("%d warnings after the interval: %q", n, stderr.String())
			}
			if files.Stats(LogApp) != (LogFileStats{}) {
				t.Error("a kind that is not written has stats")
			}
			// The files work again once the failure is gone.
			files.open = openLogFile
			clock.advance(LogFileRetryDelay)
			files.Write(LogAccess, []byte("{\"ok\":true}\n"))
			if got := readLog(t, dir, "access/access-2026-12-14.jsonl"); got != "{\"ok\":true}\n" {
				t.Errorf("after recovery %q", got)
			}
			files.Close()
		})
	}
}

func TestLogFilesAuthRotateFailure(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{t: time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	files := newTestLogFiles(dir, clock, NewLogHandler(io.Discard, &stderr, OutputText), LogAuth)
	files.Write(LogAuth, []byte("one\n"))
	renames := 0
	files.rename = func(string, string) error {
		renames++
		return syscall.EACCES
	}
	clock.advance(24 * time.Hour)
	files.Write(LogAuth, []byte("two\n"))
	clock.advance(LogFileRetryDelay - time.Second)
	files.Write(LogAuth, []byte("three\n"))
	if renames != 1 {
		t.Errorf("%d renames within the retry delay, want 1", renames)
	}
	clock.advance(time.Second)
	files.Write(LogAuth, []byte("four\n"))
	if renames != 2 {
		t.Errorf("%d renames after the retry delay, want 2", renames)
	}
	if got := readLog(t, dir, "auth/auth.log"); got != "one\ntwo\nthree\nfour\n" {
		t.Errorf("auth.log %q", got)
	}
	if n := strings.Count(stderr.String(), "WARN log file rotate failed kind=auth"); n != 1 {
		t.Errorf("%d warnings: %q", n, stderr.String())
	}
	if files.Stats(LogAuth).Dropped != 0 {
		t.Errorf("lines dropped: %+v", files.Stats(LogAuth))
	}
	files.rename = os.Rename
	clock.advance(LogFileRetryDelay)
	files.Write(LogAuth, []byte("five\n"))
	if got := readLog(t, dir, "auth/auth-2026-12-14.log"); got != "one\ntwo\nthree\nfour\n" {
		t.Errorf("renamed file %q", got)
	}
	files.Close()
}

func TestLogFilesExpiry(t *testing.T) {
	dir := t.TempDir()
	// 2026-12-20 10:00 in UTC+9.
	clock := &testClock{t: time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)}
	mk := func(rel string) {
		p := filepath.Join(dir, LogsDirName, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{
		"app/app-2026-12-10.log", "app/app-2026-12-18.log", "app/notes.txt", "app/app-2026-1-1.log",
		"error/error-2026-12-01.log", "auth/auth-2026-12-17.log", "auth/auth.log",
	} {
		mk(rel)
	}
	authLog := filepath.Join(dir, LogsDirName, "auth", "auth.log")
	authTime := time.Date(2026, 12, 19, 12, 0, 0, 0, testZone)
	if err := os.Chtimes(authLog, authTime, authTime); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	files := newTestLogFiles(dir, clock, NewLogHandler(io.Discard, &stderr, OutputText), LogKinds...)
	// The auth.log of an earlier day was renamed when the files were opened.
	if _, err := os.Stat(filepath.Join(dir, LogsDirName, "auth", "auth-2026-12-19.log")); err != nil {
		t.Fatalf("auth.log of 2026-12-19 was not renamed: %v", err)
	}
	days := map[LogKind]int{LogApp: 5, LogError: 10, LogAuth: 1, LogAccess: 1, LogAudit: 1}
	dayOf := func(k LogKind) int { return days[k] }

	// error-2026-12-01 expires at 2026-12-12 00:00, the earliest.
	next, ok := files.NextExpiry(dayOf)
	if want := time.Date(2026, 12, 12, 0, 0, 0, 0, testZone); !ok || !next.Equal(want) {
		t.Errorf("NextExpiry = %v %v, want %v", next, ok, want)
	}
	if got := LogFileExpiry(time.Date(2026, 12, 19, 0, 0, 0, 0, testZone), 1); !got.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, testZone)) {
		t.Errorf("LogFileExpiry = %v", got)
	}

	removeErr := syscall.EACCES
	files.remove = func(p string) error {
		if filepath.Base(p) == "error-2026-12-01.log" {
			return removeErr
		}
		return os.Remove(p)
	}
	files.DeleteExpired(clock.now(), dayOf)
	for rel, want := range map[string]bool{
		"app/app-2026-12-10.log": false, "app/app-2026-12-18.log": true, "app/notes.txt": true, "app/app-2026-1-1.log": true,
		"error/error-2026-12-01.log": true, "auth/auth-2026-12-17.log": false, "auth/auth-2026-12-19.log": true,
	} {
		_, err := os.Stat(filepath.Join(dir, LogsDirName, rel))
		if got := err == nil; got != want {
			t.Errorf("%s exists = %v, want %v", rel, got, want)
		}
	}
	if !strings.Contains(stderr.String(), "WARN log file delete failed kind=error") {
		t.Errorf("stderr %q", stderr.String())
	}
	// The file that could not be deleted keeps the next expiry in the past.
	if next, ok := files.NextExpiry(dayOf); !ok || !next.Equal(time.Date(2026, 12, 12, 0, 0, 0, 0, testZone)) {
		t.Errorf("NextExpiry after a failed delete = %v %v", next, ok)
	}
	files.remove = os.Remove
	files.DeleteExpired(clock.now(), dayOf)
	// Left: app-2026-12-18 (2026-12-24) and auth-2026-12-19 (2026-12-21).
	if next, ok := files.NextExpiry(dayOf); !ok || !next.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, testZone)) {
		t.Errorf("NextExpiry after the deletes = %v %v", next, ok)
	}

	// An expired auth.log in use is closed, deleted and created again by the
	// next write.
	files.Write(LogAuth, []byte("a\n"))
	clock.advance(48 * time.Hour)
	if err := os.Chtimes(authLog, authTime, authTime); err != nil {
		t.Fatal(err)
	}
	files.DeleteExpired(clock.now(), dayOf)
	if _, err := os.Stat(authLog); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expired auth.log: %v", err)
	}
	files.Write(LogAuth, []byte("b\n"))
	if got := readLog(t, dir, "auth/auth.log"); got != "b\n" {
		t.Errorf("new auth.log %q", got)
	}
	files.Close()

	// A file that another process wrote counts after Rescan.
	before, _ := files.NextExpiry(dayOf)
	mk("audit/audit-2026-12-01.jsonl")
	if next, ok := files.NextExpiry(dayOf); !ok || !next.Equal(before) {
		t.Errorf("NextExpiry before Rescan = %v %v, want %v", next, ok, before)
	}
	files.Rescan()
	if next, ok := files.NextExpiry(dayOf); !ok || !next.Equal(time.Date(2026, 12, 3, 0, 0, 0, 0, testZone)) {
		t.Errorf("NextExpiry after Rescan = %v %v", next, ok)
	}

	var none *LogFiles
	none.Rescan()
	if _, ok := none.NextExpiry(dayOf); ok {
		t.Error("NextExpiry of nil log files")
	}
}
