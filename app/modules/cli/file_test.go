package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// fakeUploads is an uploadBackend in memory whose answers the tests choose.
type fakeUploads struct {
	mu        sync.Mutex
	chunkSize int64
	chunks    map[int64][]byte
	aborted   []string
	completes int
	// create, put, complete and get, when set, answer instead of the
	// fake.
	create   func(n int) error
	put      func(ctx context.Context, index int64, n int) error
	complete func(n int) (services.File, error)
	get      func(n int) (services.UploadSession, error)
	creates  int
	puts     map[int64]int
	gets     int
}

func newFakeUploads(chunkSize int64) *fakeUploads {
	return &fakeUploads{chunkSize: chunkSize, chunks: map[int64][]byte{}, puts: map[int64]int{}}
}

func (f *fakeUploads) CreateUpload(_ context.Context, in services.UploadCreate) (services.UploadCreated, error) {
	f.mu.Lock()
	f.creates++
	n := f.creates
	f.mu.Unlock()
	if f.create != nil {
		if err := f.create(n); err != nil {
			return services.UploadCreated{}, err
		}
	}
	size := in.Size.Value
	return services.UploadCreated{ID: "u1", ChunkSize: f.chunkSize, ChunkCount: max(1, (size+f.chunkSize-1)/f.chunkSize)}, nil
}

func (f *fakeUploads) PutChunk(ctx context.Context, _ string, index int64, body io.Reader, length int64, sum []byte) error {
	f.mu.Lock()
	f.puts[index]++
	n := f.puts[index]
	f.mu.Unlock()
	if f.put != nil {
		if err := f.put(ctx, index, n); err != nil {
			return err
		}
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if got := sha256.Sum256(data); int64(len(data)) != length || !bytes.Equal(got[:], sum) {
		return errors.New("the chunk does not match its digest")
	}
	f.mu.Lock()
	f.chunks[index] = data
	f.mu.Unlock()
	return nil
}

func (f *fakeUploads) CompleteUpload(context.Context, string) (services.File, error) {
	f.mu.Lock()
	f.completes++
	n := f.completes
	f.mu.Unlock()
	if f.complete != nil {
		return f.complete(n)
	}
	return services.File{ID: 7}, nil
}

func (f *fakeUploads) GetUpload(context.Context, string) (services.UploadSession, error) {
	f.mu.Lock()
	f.gets++
	n := f.gets
	f.mu.Unlock()
	return f.get(n)
}

func (f *fakeUploads) AbortUpload(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aborted = append(f.aborted, id)
	return nil
}

// content returns the chunks received, in order.
func (f *fakeUploads) content() string {
	var b strings.Builder
	for i := int64(0); i < int64(len(f.chunks)); i++ {
		b.Write(f.chunks[i])
	}
	return b.String()
}

// fastRetries makes the waits of the retries short for the test.
func fastRetries(t *testing.T) {
	oldDelays, oldPoll := retryDelays, finalizingPoll
	retryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}
	finalizingPoll = time.Millisecond
	t.Cleanup(func() { retryDelays, finalizingPoll = oldDelays, oldPoll })
}

// transportFailure is a failed exchange with the server.
func transportFailure() error {
	return &client.TransportError{Exit: modules.NewExitError(modules.ExitExec, "cannot reach the server")}
}

// sendText sends text through s and returns the result.
func sendText(ctx context.Context, s *chunkSender[services.File], text string) (services.File, error) {
	in := services.UploadCreate{Size: services.Value(int64(len(text)))}
	return s.send(ctx, in, strings.NewReader(text), int64(len(text)))
}

func TestChunkSenderSendsEveryChunk(t *testing.T) {
	fastRetries(t)
	fake := newFakeUploads(4)
	fake.put = func(_ context.Context, index int64, n int) error {
		switch {
		case index == 1 && n == 1:
			return &services.Error{Code: services.CodeStateConflict, Params: map[string]any{"reason": services.ReasonChunkInProgress}, RetryAfter: 0}
		case index == 2 && n < 3:
			return transportFailure()
		}
		return nil
	}
	f, err := sendText(context.Background(), &chunkSender[services.File]{b: fake, parallel: 3}, "0123456789abcdefg")
	if err != nil || f.ID != 7 {
		t.Fatalf("send = %+v, %v", f, err)
	}
	if got := fake.content(); got != "0123456789abcdefg" || len(fake.aborted) != 0 {
		t.Errorf("received %q, aborted %v", got, fake.aborted)
	}
	if fake.puts[1] != 2 || fake.puts[2] != 3 {
		t.Errorf("sends of the chunks = %v", fake.puts)
	}
	empty := newFakeUploads(4)
	if _, err := sendText(context.Background(), &chunkSender[services.File]{b: empty, parallel: 2}, ""); err != nil || empty.puts[0] != 1 {
		t.Errorf("an empty file = %v, sends %v", err, empty.puts)
	}
}

func TestChunkSenderStops(t *testing.T) {
	fastRetries(t)
	for name, tc := range map[string]struct {
		put      func(ctx context.Context, index int64, n int) error
		code     int
		message  string
		aborted  bool
		canceled bool
	}{
		"retries run out": {
			put:  func(context.Context, int64, int) error { return transportFailure() },
			code: modules.ExitExec, message: uploadInterruptedMessage, aborted: true,
		},
		"interrupted": {
			put: func(ctx context.Context, _ int64, _ int) error {
				<-ctx.Done()
				return transportFailure()
			},
			code: modules.ExitExec, message: uploadInterruptedMessage, aborted: true, canceled: true,
		},
		"refused": {
			put: func(context.Context, int64, int) error {
				return services.NewError(services.CodeInsufficientStorage, "no space")
			},
			code: modules.ExitExec, message: "no space", aborted: true,
		},
		"expired": {
			put:  func(context.Context, int64, int) error { return services.ErrUploadExpired },
			code: modules.ExitExec, message: services.ErrUploadExpired.Message,
		},
		"unreadable chunk": {
			put:  nil,
			code: modules.ExitFileIO, aborted: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeUploads(4)
			fake.put = tc.put
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				go func() {
					time.Sleep(20 * time.Millisecond)
					cancel()
				}()
			}
			var r io.ReaderAt = strings.NewReader("0123456789")
			if tc.put == nil {
				r = failingReader{}
			}
			_, err := (&chunkSender[services.File]{b: fake, parallel: 2}).send(ctx, services.UploadCreate{Size: services.Value(int64(10))}, r, 10)
			err = client.ExitErrorOf(err)
			if modules.ExitCodeOf(err) != tc.code || (tc.message != "" && err.Error() != tc.message) {
				t.Errorf("send = exit %d %v", modules.ExitCodeOf(err), err)
			}
			if got := len(fake.aborted) == 1; got != tc.aborted {
				t.Errorf("aborted = %v", fake.aborted)
			}
		})
	}
}

// failingReader fails every read.
type failingReader struct{}

func (failingReader) ReadAt([]byte, int64) (int, error) { return 0, errors.New("disk failure") }

// secondReadFails reads its text once at each offset and fails the reads
// after, as a source that changed after its digest was computed.
type secondReadFails struct {
	mu   sync.Mutex
	text string
	read map[int64]bool
}

func (r *secondReadFails) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.read[off] {
		return 0, errSourceChanged
	}
	r.read[off] = true
	return strings.NewReader(r.text).ReadAt(p, off)
}

func TestChunkSenderSourceFailsWhileSending(t *testing.T) {
	fastRetries(t)
	fake := newFakeUploads(4)
	r := &secondReadFails{text: "0123456789", read: map[int64]bool{}}
	_, err := (&chunkSender[services.File]{b: fake, parallel: 1}).send(context.Background(),
		services.UploadCreate{Size: services.Value(int64(10))}, r, 10)
	err = client.ExitErrorOf(err)
	if modules.ExitCodeOf(err) != modules.ExitFileIO || !strings.Contains(err.Error(), errSourceChanged.Error()) {
		t.Errorf("send = exit %d %v", modules.ExitCodeOf(err), err)
	}
	if fake.puts[0] != 1 || len(fake.aborted) != 1 {
		t.Errorf("sends %v, aborted %v: a source failure is not retried", fake.puts, fake.aborted)
	}
}

func TestChunkSenderCreation(t *testing.T) {
	fastRetries(t)
	fake := newFakeUploads(4)
	fake.create = func(n int) error {
		if n < 3 {
			return services.ServerBusy(0)
		}
		return nil
	}
	if _, err := sendText(context.Background(), &chunkSender[services.File]{b: fake, parallel: 1}, "abc"); err != nil || fake.creates != 3 {
		t.Errorf("send after busy answers = %v, %d creations", err, fake.creates)
	}
	limited := newFakeUploads(4)
	limited.create = func(int) error { return services.RateLimited(120) }
	_, err := sendText(context.Background(), &chunkSender[services.File]{b: limited, parallel: 1}, "abc")
	if code, _, _, _, _ := failureOf(err); code != 429 || limited.creates != 1 || len(limited.aborted) != 0 {
		t.Errorf("a long rate limit = %v after %d creations", err, limited.creates)
	}
}

func TestChunkSenderFinalizing(t *testing.T) {
	fastRetries(t)
	finalizing := services.StateConflict(services.ReasonUploadFinalizing, "completing", 2)
	fake := newFakeUploads(4)
	fake.complete = func(n int) (services.File, error) {
		if n == 1 {
			return services.File{}, finalizing
		}
		return services.File{ID: 9}, nil
	}
	fake.get = func(n int) (services.UploadSession, error) {
		if n < 3 {
			return services.UploadSession{Status: models.UploadCompleting}, nil
		}
		return services.UploadSession{Status: models.UploadCompleted}, nil
	}
	f, err := sendText(context.Background(), &chunkSender[services.File]{b: fake, parallel: 1}, "abc")
	if err != nil || f.ID != 9 || fake.gets != 3 || fake.completes != 2 {
		t.Errorf("send = %+v, %v after %d checks and %d completions", f, err, fake.gets, fake.completes)
	}

	failed := newFakeUploads(4)
	failed.complete = func(int) (services.File, error) { return services.File{}, finalizing }
	code := services.CodeStorageUnavailable
	failed.get = func(int) (services.UploadSession, error) {
		return services.UploadSession{Status: models.UploadFailed, ErrorCode: &code}, nil
	}
	_, err = sendText(context.Background(), &chunkSender[services.File]{b: failed, parallel: 1}, "abc")
	if modules.ErrorCodeOf(err) != code || len(failed.aborted) != 1 {
		t.Errorf("a failed completion = %v, aborted %v", err, failed.aborted)
	}
}

// siteBackend is a Backend whose site values the tests choose; its other
// methods are not used.
type siteBackend struct {
	Backend
	parallel int64
	err      error
	reads    int
}

func (b *siteBackend) SystemConfig(context.Context) (services.SystemConfig, error) {
	b.reads++
	var cfg services.SystemConfig
	cfg.Limits.Parallel = b.parallel
	return cfg, b.err
}

func TestNewChunkSenderParallel(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ site, flag, want, reads int }{
		{site: 2, flag: 0, want: 2, reads: 1},
		{site: 2, flag: 4, want: 4, reads: 0},
		{site: 0, flag: 0, want: 3, reads: 1},
		{site: 5, flag: 0, want: 3, reads: 1},
	} {
		b := &siteBackend{parallel: int64(c.site)}
		s, err := newChunkSender(ctx, b, c.flag)
		if err != nil || s.parallel != c.want || b.reads != c.reads {
			t.Errorf("site %d, --parallel %d: %+v, %v after %d reads", c.site, c.flag, s, err, b.reads)
		}
	}
	for _, flag := range []int{-1, 5} {
		b := &siteBackend{parallel: 2}
		if _, err := newChunkSender(ctx, b, flag); modules.ExitCodeOf(err) != modules.ExitArgument || b.reads != 0 {
			t.Errorf("--parallel %d = %v after %d reads", flag, err, b.reads)
		}
	}
	unreachable := &siteBackend{err: transportFailure()}
	if _, err := newChunkSender(ctx, unreachable, 0); modules.ExitCodeOf(client.ExitErrorOf(err)) != modules.ExitExec {
		t.Errorf("unreachable site = %v", err)
	}
}

func TestCollectUploads(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(modules.NewLogHandler(&logs, &logs, modules.OutputQuiet)))
	t.Cleanup(func() { slog.SetDefault(old) })
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := collectUploads([]string{a, sub, b, dir}, nil)
	if err != nil || len(got) != 2 || got[0].name != "a.txt" || got[1].name != "b.txt" {
		t.Fatalf("collectUploads = %+v, %v", got, err)
	}
	if !strings.Contains(logs.String(), " WARN skipped 2 directories: folders are not supported") {
		t.Errorf("logs = %q", logs.String())
	}
	name := "named.txt"
	if got, err := collectUploads([]string{"-"}, &name); err != nil || got[0].path != "-" || got[0].name != name {
		t.Errorf("the standard input = %+v, %v", got, err)
	}
	for _, tc := range []struct {
		paths []string
		name  *string
		code  int
	}{
		{[]string{sub}, nil, modules.ExitArgument},
		{[]string{a, b}, &name, modules.ExitArgument},
		{[]string{"-"}, nil, modules.ExitArgument},
		{[]string{filepath.Join(dir, "missing")}, nil, modules.ExitFileIO},
	} {
		if _, err := collectUploads(tc.paths, tc.name); modules.ExitCodeOf(err) != tc.code {
			t.Errorf("collectUploads(%q) = %v", tc.paths, err)
		}
	}
}

func TestParseExpiryWallTime(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		// A time that the clocks skip moves forward by the hour skipped.
		"2027-03-14T02:30": "2027-03-14T07:30:00Z",
		// A time that the clocks show twice is the earlier instant.
		"2027-11-07T01:30":          "2027-11-07T05:30:00Z",
		"2027-07-01T12:00":          "2027-07-01T16:00:00Z",
		"2027-01-15":                "2027-01-16T04:59:59Z",
		"2027-01-15T10:00:00+09:00": "2027-01-15T01:00:00Z",
	} {
		got, err := parseExpiry("--expires-at", in, ny)
		if err != nil || got.UTC().Format(time.RFC3339) != want {
			t.Errorf("parseExpiry(%q) = %v, %v; want %s", in, got.UTC(), err, want)
		}
	}
}

func TestQRSVG(t *testing.T) {
	svg, err := qrSVG("HELLO")
	if err != nil {
		t.Fatal(err)
	}
	s := string(svg)
	// Version 1 has 21 modules a side; the margin adds 4 on each side.
	for _, want := range []string{`<svg xmlns="http://www.w3.org/2000/svg" width="232" height="232" viewBox="0 0 29 29"`,
		`<rect width="29" height="29" fill="#ffffff"/>`, `M4 4h7v1h-7z`, "</svg>\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("the SVG lacks %q:\n%s", want, s)
		}
	}
}

func TestItemResults(t *testing.T) {
	notFound := func() error { return services.ErrNotFound }
	for name, tc := range map[string]struct {
		failures []error
		ok       int
		code     int
	}{
		"all succeed":          {ok: 2, code: modules.ExitSuccess},
		"some fail":            {failures: []error{notFound()}, ok: 1, code: modules.ExitGeneral},
		"all fail the same":    {failures: []error{notFound(), notFound()}, code: modules.ExitArgument},
		"all fail differently": {failures: []error{notFound(), services.ErrForbidden}, code: modules.ExitGeneral},
	} {
		env, _, errb := newEnv(modules.OutputText)
		r := &itemResults{env: env}
		for range tc.ok {
			r.succeeded()
		}
		for i, err := range tc.failures {
			r.fail("file "+idText(int64(i)), err)
		}
		err := r.err()
		if modules.ExitCodeOf(err) != tc.code || (err != nil && err.Error() != "") {
			t.Errorf("%s: err = %v (exit %d)", name, err, modules.ExitCodeOf(err))
		}
		if got := strings.Count(errb.String(), "Error: file "); got != len(tc.failures) {
			t.Errorf("%s: stderr = %q", name, errb.String())
		}
	}
}

func TestShareLink(t *testing.T) {
	token := "abcdefghijklmnopqrstuvwxyz"
	for link, want := range map[string]string{
		"https://files.example.org/s/" + token:              "https://files.example.org",
		"https://files.example.org/share/dl/" + token:       "https://files.example.org/share",
		"http://127.0.0.1:8080/s/" + strings.ToUpper(token): "http://127.0.0.1:8080",
	} {
		server, got, err := shareLink(link)
		if err != nil || server.String() != want || got != token {
			t.Errorf("shareLink(%q) = %v, %q, %v", link, server, got, err)
		}
	}
	for _, link := range []string{"https://files.example.org/i/" + token, "ftp://files.example.org/s/" + token,
		"https://files.example.org/s/short", "/s/" + token} {
		if _, _, err := shareLink(link); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("shareLink(%q) = %v", link, err)
		}
	}
}

func TestFetchContentResumes(t *testing.T) {
	fastRetries(t)
	const content = "0123456789"
	out, err := createOutput(filepath.Join(t.TempDir(), "out"), false)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	var offsets []int64
	var resumes []string
	open := func(_ context.Context, offset int64, etag, resume string) (*fileContent, error) {
		calls++
		offsets, resumes = append(offsets, offset), append(resumes, resume)
		switch calls {
		case 1:
			// Four bytes, then the connection breaks.
			return &fileContent{Body: io.NopCloser(io.MultiReader(strings.NewReader(content[:4]), errReader{})), Size: 10,
				ETag: `"e"`, Resume: "permit"}, nil
		case 2:
			return nil, transportFailure()
		case 3:
			// The content changed: the server sends all of it.
			return &fileContent{Body: io.NopCloser(strings.NewReader(content[:6])), Size: 10, ETag: `"e2"`}, nil
		}
		return &fileContent{Body: io.NopCloser(strings.NewReader(content[offset:])), Start: offset, Size: 10, ETag: etag}, nil
	}
	n, err := fetchContent(context.Background(), open, out, nil)
	if err != nil || n != 10 {
		t.Fatalf("fetchContent = %d, %v", n, err)
	}
	if err := out.commit(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out.path)
	if err != nil || string(raw) != content {
		t.Errorf("wrote %q, %v", raw, err)
	}
	if want := []int64{0, 4, 4, 6}; !slices.Equal(offsets, want) || resumes[1] != "permit" || resumes[3] != "permit" {
		t.Errorf("offsets %v, resume permits %q", offsets, resumes)
	}
	if _, err := createOutput(out.path, false); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("createOutput over a file = %v", err)
	}
}

// errReader fails like a broken connection.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, transportFailure() }

func TestFileLimitFlags(t *testing.T) {
	env, _, _ := newEnv(modules.OutputText)
	ctx := context.Background()
	in := "3d"
	n := int64(4)
	f := FileLimitFlags{ExpiresIn: &in, Downloads: &n}
	l, err := f.limits(ctx, env)
	if err != nil || l.ExpiresIn.Value != 3*86400 || l.DownloadsRemaining.Value != 4 || l.NoExpiry.Set || l.UnlimitedDownloads.Set {
		t.Errorf("limits = %+v, %v", l, err)
	}
	var u services.FileUpdate
	f = FileLimitFlags{NoExpiry: true, Unlimited: true}
	if err := f.update(ctx, env, &u); err != nil || !u.ExpiresAt.Null || !u.DownloadsRemaining.Null {
		t.Errorf("update = %+v, %v", u, err)
	}
	for _, tc := range []struct {
		f        FileLimitFlags
		required bool
	}{
		{FileLimitFlags{NoExpiry: true}, true},
		{FileLimitFlags{Unlimited: true}, true},
		{FileLimitFlags{NoExpiry: true, ExpiresIn: &in, Unlimited: true}, false},
		{FileLimitFlags{Unlimited: true, Downloads: &n}, false},
	} {
		if err := tc.f.check(tc.required); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("check(%+v, %v) = %v", tc.f, tc.required, err)
		}
	}
}

func TestLocalFileName(t *testing.T) {
	for name, want := range map[string]string{
		"report.pdf":   "report.pdf",
		".npmrc":       "_npmrc",
		".git":         "_git",
		"..envrc":      "_.envrc",
		`a<b>:c?.txt`:  "a_b__c_.txt",
		"plain.tar.gz": "plain.tar.gz",
	} {
		if got := localFileName(name); got != want {
			t.Errorf("localFileName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSpoolStdin(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	env := &Env{Stdin: strings.NewReader("piped data")}
	sources := []uploadSource{{path: "-", name: "in.txt"}}
	cleanup, err := spoolStdin(context.Background(), env, sources)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(sources[0].path); err != nil || string(data) != "piped data" {
		t.Errorf("spooled file = %q, %v", data, err)
	}
	cleanup()
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("left after the cleanup: %v", entries)
	}

	// An interruption while the standard input is still open removes the
	// file at once.
	r, w := io.Pipe()
	defer w.Close()
	go func() { _, _ = w.Write([]byte("partial")) }()
	ctx, cancel := context.WithCancel(context.Background())
	env = &Env{Stdin: r}
	sources = []uploadSource{{path: "-", name: "in.txt"}}
	time.AfterFunc(50*time.Millisecond, cancel)
	cleanup, err = spoolStdin(ctx, env, sources)
	defer cleanup()
	if modules.ExitCodeOf(err) != modules.ExitExec || !strings.Contains(err.Error(), spoolInterruptedMessage) {
		t.Errorf("interrupted spool = %v", err)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("left after the interruption: %v", entries)
	}
}
