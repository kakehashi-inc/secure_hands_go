package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const testKey = "shk_test"

// fakeSite is the part of the API of a site that perfcheck uses, kept in
// memory.
type fakeSite struct {
	t *testing.T

	mu       sync.Mutex
	files    map[int64][]byte
	names    map[int64]string
	uploads  map[string]*fakeUpload
	nextID   int64
	limited  bool
	statusOK bool
	// corrupt flips a byte of every download; fail5xx answers the downloads
	// with 500.
	corrupt bool
	fail5xx bool
}

type fakeUpload struct {
	name   string
	size   int64
	chunks map[int64][]byte
}

const fakeChunk = 64 * kib

func newFakeSite(t *testing.T) *fakeSite {
	return &fakeSite{t: t, files: map[int64][]byte{}, names: map[int64]string{}, uploads: map[string]*fakeUpload{}, statusOK: true}
}

func (s *fakeSite) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.t.Error(err)
	}
}

func (s *fakeSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+testKey {
		s.writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": "unauthenticated"}})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case r.Method == http.MethodGet && p == "/system/info":
		s.writeJSON(w, http.StatusOK, map[string]any{"version": "9.9.9"})
	case r.Method == http.MethodGet && p == "/system/config":
		s.writeJSON(w, http.StatusOK, map[string]any{"limits": map[string]any{
			"allow_no_expiry": true, "allow_unlimited_downloads": true, "parallel": 3, "max_file_bytes": 0,
		}})
	case r.Method == http.MethodGet && p == "/system/status":
		if !s.statusOK {
			s.writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{"code": "insufficient_scope"}})
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"memory": map[string]any{"total_bytes": 42 * mib}})
	case r.Method == http.MethodPost && p == "/uploads":
		var in map[string]any
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in["no_expiry"] != true || in["unlimited_downloads"] != true {
			s.t.Errorf("POST /uploads %v %v", in, err)
		}
		size := int64(in["size"].(float64))
		id := fmt.Sprintf("u%d", len(s.uploads))
		s.uploads[id] = &fakeUpload{name: in["name"].(string), size: size, chunks: map[int64][]byte{}}
		s.writeJSON(w, http.StatusCreated, map[string]any{"id": id, "chunk_size": fakeChunk, "chunk_count": max(1, (size+fakeChunk-1)/fakeChunk)})
	case r.Method == http.MethodPut && len(parts) == 4 && parts[0] == "uploads" && parts[2] == "chunks":
		u := s.uploads[parts[1]]
		i, _ := strconv.ParseInt(parts[3], 10, 64)
		b, _ := io.ReadAll(r.Body)
		if u == nil || int64(len(b)) != min(fakeChunk, u.size-i*fakeChunk) || r.ContentLength != int64(len(b)) {
			s.t.Errorf("chunk %s %d of %d bytes", parts[1], i, len(b))
		}
		u.chunks[i] = b
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "uploads" && parts[2] == "complete":
		u := s.uploads[parts[1]]
		var all []byte
		for i := int64(0); i < int64(len(u.chunks)); i++ {
			all = append(all, u.chunks[i]...)
		}
		s.nextID++
		s.files[s.nextID], s.names[s.nextID] = all, u.name
		s.writeJSON(w, http.StatusCreated, map[string]any{"id": s.nextID, "name": u.name, "size": len(all)})
	case r.Method == http.MethodPost && p == "/files":
		raw, err := base64.RawURLEncoding.DecodeString(r.Header.Get("X-Sh-Upload-Options"))
		var in map[string]any
		if err == nil {
			err = json.Unmarshal(raw, &in)
		}
		if err != nil || in["name"] == nil {
			s.t.Errorf("POST /files options %q: %v", raw, err)
		}
		if !s.limited {
			// The first small upload meets the request limit once.
			s.limited = true
			w.Header().Set("Retry-After", "1")
			s.writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]any{"code": "rate_limited"}})
			return
		}
		b, _ := io.ReadAll(r.Body)
		s.nextID++
		s.files[s.nextID], s.names[s.nextID] = b, in["name"].(string)
		s.writeJSON(w, http.StatusCreated, map[string]any{"id": s.nextID, "name": in["name"]})
	case r.Method == http.MethodGet && p == "/files":
		q := r.URL.Query()
		var items []map[string]any
		var total int64
		for id, name := range s.names {
			if strings.Contains(name, q.Get("q")) {
				total++
				if len(items) < 50 {
					items = append(items, map[string]any{"id": id, "name": name})
				}
			}
		}
		page := map[string]any{"items": items, "next_cursor": "c1"}
		if q.Get("with_total") == "true" {
			page["total"] = total
		}
		s.writeJSON(w, http.StatusOK, page)
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "files" && parts[2] == "content":
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		if s.fail5xx {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		b := bytes.Clone(s.files[id])
		if s.corrupt && len(b) > 0 {
			b[len(b)/2] ^= 1
		}
		_, _ = w.Write(b)
	case r.Method == http.MethodDelete && len(parts) == 2 && parts[0] == "files":
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		delete(s.files, id)
		delete(s.names, id)
		w.WriteHeader(http.StatusNoContent)
	default:
		s.t.Errorf("unexpected %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

// row returns the value of the row name of the table in out, or "".
func row(out, name string) string {
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, name+"  "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// runCheck runs perfcheck against site with small sizes and returns the
// exit code, the standard output and the standard error.
func runCheck(t *testing.T, site http.Handler, extra ...string) (int, string, string) {
	t.Helper()
	srv := httptest.NewServer(site)
	t.Cleanup(srv.Close)
	keyFile := filepath.Join(t.TempDir(), "key.txt")
	if err := os.WriteFile(keyFile, []byte(testKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{
		"-url", srv.URL, "-api-key-file", keyFile,
		"-large-size", "200KiB", "-parallel-size", "100000", "-parallel", "4",
		"-list-files", "3", "-list-runs", "2", "-q",
	}, extra...)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRunMeasures(t *testing.T) {
	t.Parallel()
	site := newFakeSite(t)
	code, out, errOut := runCheck(t, site)
	if code != exitSuccess || errOut != "" {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	for _, want := range []string{
		"site", "(version 9.9.9)",
		"upload large file 200.0 KiB", "download large file 200.0 KiB",
		"parallel downloads 4 x 97.7 KiB", "total ",
		"list files", "list scope=all sort=uploaded order=desc", "list scope=mine sort=downloads order=asc",
		"list scope=shared", "list scope=all next page", "list scope=all keyword (one file)", "median ",
		"memory max", "42.0 MiB",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for name, want := range map[string]string{
		"failed requests":          "0",
		"goroutines of the server": "not checked (no status command after --)",
		"checks":                   "passed",
	} {
		if got := row(out, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// The large and parallel files are deleted; the 3 list files stay.
	if len(site.files) != 3 {
		t.Errorf("files left: %v", site.names)
	}
	// A second run uploads no list file.
	before := site.nextID
	if code, out, errOut := runCheck(t, site, "-large-size", "0", "-parallel-size", "0"); code != exitSuccess || site.nextID != before {
		t.Errorf("second run: exit %d, %d new files\n%s\n%s", code, site.nextID-before, out, errOut)
	}
}

func TestRunFailsOnMismatch(t *testing.T) {
	t.Parallel()
	site := newFakeSite(t)
	site.corrupt = true
	code, out, errOut := runCheck(t, site, "-list-files", "0")
	if code != exitFailed || row(out, "downloads that differ") != "5" || !strings.Contains(errOut, "differs from the upload") {
		t.Errorf("exit %d\n%s\n%s", code, out, errOut)
	}
}

func TestRunFailsOnServerError(t *testing.T) {
	t.Parallel()
	site := newFakeSite(t)
	site.fail5xx = true
	code, out, _ := runCheck(t, site, "-list-files", "0", "-parallel-size", "0")
	if code != exitFailed || row(out, "5xx answers") != "1" || row(out, "checks") != "failed" {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestRunWithoutStatusPage(t *testing.T) {
	t.Parallel()
	site := newFakeSite(t)
	site.statusOK = false
	code, out, errOut := runCheck(t, site, "-list-files", "0", "-parallel-size", "0")
	if code != exitSuccess || !strings.Contains(out, "memory max") || !strings.Contains(out, "not measured") ||
		!strings.Contains(errOut, "WARN the memory is not measured") {
		t.Errorf("exit %d\n%s\n%s", code, out, errOut)
	}
}

// TestStatusHelper is the status command of the goroutine tests: it prints
// the goroutines of the next line of the file of PERFCHECK_STATUS_FILE
// (the last line once all are used).
func TestStatusHelper(t *testing.T) {
	file := os.Getenv("PERFCHECK_STATUS_FILE")
	if file == "" {
		t.Skip("run as the status command of the goroutine tests")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	fmt.Printf(`{"status":"running","goroutines":%s}`+"\n", lines[0])
	if len(lines) > 1 {
		lines = lines[1:]
	}
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

// statusCommand returns the arguments after "--" that run TestStatusHelper
// with the goroutine counts of values.
func statusCommand(t *testing.T, values ...int) []string {
	file := filepath.Join(t.TempDir(), "status")
	var b strings.Builder
	for _, v := range values {
		fmt.Fprintln(&b, v)
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERFCHECK_STATUS_FILE", file)
	return []string{"--", os.Args[0], "-test.run=^TestStatusHelper$"}
}

func TestRunGoroutinesReturn(t *testing.T) {
	args := append([]string{"-list-files", "0", "-large-size", "0"}, statusCommand(t, 20, 25, 20)...)
	code, out, errOut := runCheck(t, newFakeSite(t), args...)
	if code != exitSuccess || !strings.HasPrefix(row(out, "goroutines of the server"), "20 before, 20 after") {
		t.Errorf("exit %d\n%s\n%s", code, out, errOut)
	}
}

func TestRunGoroutineLeak(t *testing.T) {
	args := append([]string{"-list-files", "0", "-large-size", "0", "-leak-wait", "1ms"}, statusCommand(t, 20, 30)...)
	code, out, errOut := runCheck(t, newFakeSite(t), args...)
	if code != exitFailed || row(out, "goroutines of the server") != "20 before, still 30 after 1ms" || !strings.Contains(errOut, "did not return") {
		t.Errorf("exit %d\n%s\n%s", code, out, errOut)
	}
}

func TestParseArgs(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{},
		{"-url", "ftp://x", "-api-key-file", "k"},
		{"-url", "https://x"},
		{"-url", "https://x", "-api-key-file", "k", "-parallel", "0"},
		{"-url", "https://x", "-api-key-file", "k", "-large-size", "1 TB"},
		{"-url", "https://x", "-api-key-file", "k", "-list-runs", "0"},
	} {
		var stderr bytes.Buffer
		if _, code := parseArgs(args, &stderr); code != exitArgument || stderr.Len() == 0 {
			t.Errorf("%v: exit %d %q", args, code, stderr.String())
		}
	}
	opts, code := parseArgs([]string{"-url", "https://x/share", "-api-key-file", "-", "-large-size", "2GiB", "--", "status", "--json"}, io.Discard)
	if code != exitSuccess || opts.largeSize != 2*gib || opts.parallelSize != gib || len(opts.statusCmd) != 2 {
		t.Errorf("%+v %d", opts, code)
	}
}

func TestContentReader(t *testing.T) {
	t.Parallel()
	whole, _ := io.ReadAll(newContentReader(7, 0, 3*mib+5))
	part, _ := io.ReadAll(newContentReader(7, mib-3, mib+10))
	if !bytes.Equal(whole[mib-3:2*mib+7], part) {
		t.Error("a range differs from the same bytes of the whole content")
	}
	other, _ := io.ReadAll(newContentReader(8, 0, 64))
	if bytes.Equal(whole[:64], other) {
		t.Error("two seeds give the same content")
	}
	if contentSHA256(7, int64(len(whole))) != sha256.Sum256(whole) {
		t.Error("contentSHA256 differs from the SHA-256 of the content")
	}
}

func TestReadKey(t *testing.T) {
	t.Parallel()
	if k, err := readKey("-", strings.NewReader(" shk_abc \nrest")); err != nil || k != "shk_abc" {
		t.Errorf("%q %v", k, err)
	}
	if _, err := readKey("-", strings.NewReader("\n")); err == nil {
		t.Error("an empty key was accepted")
	}
}
