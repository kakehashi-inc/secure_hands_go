package workers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// blockingWriter is a ResponseWriter whose first Write waits until release
// is closed; wrote is closed when that Write starts.
type blockingWriter struct {
	header  http.Header
	code    int
	wrote   chan struct{}
	release chan struct{}
	once    sync.Once
}

func newBlockingWriter(release chan struct{}) *blockingWriter {
	return &blockingWriter{header: http.Header{}, wrote: make(chan struct{}), release: release}
}

func (w *blockingWriter) Header() http.Header  { return w.header }
func (w *blockingWriter) WriteHeader(code int) { w.code = code }
func (w *blockingWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.wrote) })
	<-w.release
	return len(p), nil
}

// countRows returns the number of rows of query with args.
func (f *apiFixture) countRows(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.c.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestDownloadConcurrencyLimit checks that a ninth download from one IP
// while eight are being sent is 429 concurrency_limited without
// Retry-After, and that the slots are free again afterwards.
func TestDownloadConcurrencyLimit(t *testing.T) {
	f := newAPIFixture(t)
	file := f.uploadFile(t, f.newSession(t, f.user), `{"name":"c.txt","expires_in":3600,"unlimited_downloads":true}`, "concurrent")
	token := file.token(t)
	release := make(chan struct{})
	var wg sync.WaitGroup
	writers := make([]*blockingWriter, services.MaxAnonymousDownloads)
	for i := range writers {
		w := newBlockingWriter(release)
		writers[i] = w
		req := httptest.NewRequest(http.MethodGet, "/dl/"+token, nil)
		req.RemoteAddr = "198.51.100.9:5000"
		wg.Go(func() { f.h.ServeHTTP(w, req) })
	}
	for i, w := range writers {
		select {
		case <-w.wrote:
		case <-time.After(10 * time.Second):
			t.Fatalf("download %d did not start", i)
		}
	}
	rec := f.public(http.MethodGet, "/dl/"+token, "198.51.100.9")
	expect(t, "ninth download", rec, 429, `"code":"concurrency_limited"`)
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("ninth download: Retry-After %q", got)
	}
	expect(t, "another IP", f.public(http.MethodGet, "/dl/"+token, "198.51.100.10"), 200, "concurrent")
	close(release)
	wg.Wait()
	for i, w := range writers {
		if w.code != http.StatusOK {
			t.Errorf("download %d: %d", i, w.code)
		}
	}
	expect(t, "after the eight", f.public(http.MethodGet, "/dl/"+token, "198.51.100.9"), 200, "concurrent")
}

func TestRangeAndIfRange(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	file := f.uploadFile(t, s, `{"name":"r.txt","expires_in":3600,"unlimited_downloads":true}`, "0123456789")
	token := file.token(t)
	const ip = "198.51.100.20"
	rec := f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=2-5")
	if rec.Code != 206 || rec.Body.String() != "2345" || rec.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Errorf("range: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Range"))
	}
	etag := rec.Header().Get("ETag")
	if rec := f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=5-", "If-Range", etag); rec.Code != 206 || rec.Body.String() != "56789" {
		t.Errorf("If-Range of the same content: %d %q", rec.Code, rec.Body)
	}
	if rec := f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=5-", "If-Range", `"0-0"`); rec.Code != 200 || rec.Body.String() != "0123456789" {
		t.Errorf("If-Range of other content: %d %q", rec.Code, rec.Body)
	}
	if rec := f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=0-1,4-5"); rec.Code != 200 || rec.Body.String() != "0123456789" {
		t.Errorf("several ranges: %d %q", rec.Code, rec.Body)
	}
	rec = f.do(t, http.MethodGet, file.path("/content"), "", s, "Range", "bytes=3-4")
	if rec.Code != 206 || rec.Body.String() != "34" || rec.Header().Get("ETag") != etag {
		t.Errorf("content range: %d %q", rec.Code, rec.Body)
	}
	if rec := f.do(t, http.MethodGet, file.path("/content"), "", s, "Range", "bytes=3-4", "If-Range", `"0-0"`); rec.Code != 200 {
		t.Errorf("content If-Range of other content: %d %q", rec.Code, rec.Body)
	}
}

// hotlinkView is the part of a file of the API about its hotlink.
type hotlinkView struct {
	ID         int64   `json:"id"`
	HotlinkURL *string `json:"hotlink_url"`
}

// hotlinkPath returns the path of the hotlink URL u.
func hotlinkPath(t *testing.T, u string) string {
	t.Helper()
	_, path, ok := strings.Cut(u, "https://files.example.org")
	if !ok {
		t.Fatalf("hotlink URL %q", u)
	}
	return path
}

// TestHotlinkLifecycle checks that no upload or copy has a hotlink, that
// a hotlink goes away when the file gets a password, a name of another
// format or (a video) a download limit, that /i answers a 404 image for
// a hotlink that went away, and the settings hotlink.enabled and
// hotlink.allow_video.
func TestHotlinkLifecycle(t *testing.T) {
	f := newAPIFixture(t)
	ctx := context.Background()
	s := f.newSession(t, f.user)
	const ip = "198.51.100.30"
	png := string(tinyPNG(t))
	pic := f.uploadFile(t, s, `{"name":"p.png","expires_in":3600,"unlimited_downloads":true}`, png)
	var view hotlinkView
	decode(t, f.do(t, http.MethodGet, pic.path(""), "", s), &view)
	if view.HotlinkURL != nil {
		t.Errorf("upload has the hotlink %q", *view.HotlinkURL)
	}
	create := func(file fileView) string {
		t.Helper()
		var h services.Hotlink
		rec := f.do(t, http.MethodPost, file.path("/hotlink"), "", s)
		decode(t, rec, &h)
		if rec.Code != 200 || !strings.HasPrefix(h.HotlinkURL, "https://files.example.org/i/") {
			t.Fatalf("create hotlink: %d %s", rec.Code, rec.Body)
		}
		return hotlinkPath(t, h.HotlinkURL)
	}
	gone := func(what, path string) {
		t.Helper()
		rec := f.public(http.MethodGet, path, ip)
		if rec.Code != 404 || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(rec.Body.String(), "<svg") {
			t.Errorf("%s: %d %q %.40q", what, rec.Code, rec.Header().Get("Content-Type"), rec.Body)
		}
	}
	dropped := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		var v hotlinkView
		decode(t, rec, &v)
		if rec.Code != 200 || v.HotlinkURL != nil {
			t.Errorf("%s: %d hotlink %v", what, rec.Code, v.HotlinkURL)
		}
	}

	path := create(pic)
	if rec := f.public(http.MethodGet, path, ip); rec.Code != 200 || rec.Body.String() != png || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("hotlink: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var dup hotlinkView
	decode(t, f.do(t, http.MethodPost, pic.path("/duplicate"), `{}`, s), &dup)
	if dup.ID == 0 || dup.HotlinkURL != nil {
		t.Errorf("copy = %+v", dup)
	}

	// A name of another format, then a password.
	dropped("rename", f.do(t, http.MethodPatch, pic.path(""), `{"name":"p.txt"}`, s))
	gone("hotlink after the rename", path)
	expect(t, "hotlink of a text name", f.do(t, http.MethodPost, pic.path("/hotlink"), "", s), 409, `"cause":"unsupported_format"`)
	f.do(t, http.MethodPatch, pic.path(""), `{"name":"p.png"}`, s)
	path = create(pic)
	dropped("password", f.do(t, http.MethodPatch, pic.path(""), `{"password":"blue harbor lantern 42"}`, s))
	gone("hotlink after the password", path)
	expect(t, "hotlink with a password", f.do(t, http.MethodPost, pic.path("/hotlink"), "", s), 409, `"cause":"password"`)

	// hotlink.enabled.
	other := f.uploadFile(t, s, `{"name":"q.png","expires_in":3600,"unlimited_downloads":true}`, png)
	otherPath := create(other)
	setSetting := func(key, value string) {
		t.Helper()
		if err := models.SetSetting(ctx, f.c.db, key, value); err != nil {
			t.Fatal(err)
		}
		if err := f.c.settings.Reload(ctx); err != nil {
			t.Fatal(err)
		}
	}
	setSetting(settings.HotlinkEnabled, "false")
	gone("hotlinks turned off", otherPath)
	setSetting(settings.HotlinkEnabled, "true")
	if rec := f.public(http.MethodGet, otherPath, ip); rec.Code != 200 {
		t.Errorf("hotlinks turned on again: %d", rec.Code)
	}

	// Videos: hotlink.allow_video, and a download limit.
	video := f.uploadFile(t, s, `{"name":"v.webm","expires_in":3600,"unlimited_downloads":true}`, "\x1a\x45\xdf\xa3"+strings.Repeat("\x00", 60))
	videoPath := create(video)
	if !strings.HasSuffix(videoPath, ".webm") {
		t.Errorf("video hotlink %q", videoPath)
	}
	gone("video without hotlink.allow_video", videoPath)
	setSetting(settings.HotlinkAllowVideo, "true")
	if rec := f.public(http.MethodGet, videoPath, ip); rec.Code != 200 || rec.Header().Get("Content-Type") != "video/webm" {
		t.Errorf("video with hotlink.allow_video: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	dropped("download limit of a video", f.do(t, http.MethodPatch, video.path(""), `{"downloads_remaining":3}`, s))
	gone("video hotlink after the limit", videoPath)
	expect(t, "hotlink of a limited video", f.do(t, http.MethodPost, video.path("/hotlink"), "", s), 409, `"cause":"limited_video"`)
	gone("unknown hotlink", "/i/"+strings.Repeat("a", 26)+".png")
}

// TestRevivedFile checks that an exhausted file and an expired file stop
// being served, and are served again once their limits are changed.
func TestRevivedFile(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	const ip = "198.51.100.40"
	once := f.uploadFile(t, s, `{"name":"once.txt","expires_in":3600,"downloads_remaining":1}`, "once")
	expect(t, "last download", f.public(http.MethodGet, "/dl/"+once.token(t), ip), 200, "once")
	expect(t, "exhausted", f.public(http.MethodGet, "/dl/"+once.token(t), ip), 404, `"code":"not_found"`)
	expect(t, "more downloads", f.do(t, http.MethodPatch, once.path(""), `{"downloads_remaining":2}`, s), 200, `"downloads_remaining":2`)
	expect(t, "revived by the limit", f.public(http.MethodGet, "/dl/"+once.token(t), ip), 200, "once")

	old := f.uploadFile(t, s, `{"name":"old.txt","expires_in":3600,"unlimited_downloads":true}`, "old")
	if _, err := f.c.db.Exec(`UPDATE files SET expires_at = unixepoch() - 10 WHERE id = ?`, old.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, "expired", f.public(http.MethodGet, "/dl/"+old.token(t), ip), 404, `"code":"not_found"`)
	expect(t, "expired page", f.public(http.MethodGet, "/api/v1/public/shares/"+old.token(t), ip), 404, `"code":"not_found"`)
	expect(t, "new expiry", f.do(t, http.MethodPatch, old.path(""), `{"expires_in":3600}`, s), 200, `"expires_at"`)
	expect(t, "revived by the expiry", f.public(http.MethodGet, "/dl/"+old.token(t), ip), 200, "old")
}

// TestResumeAfterLastDownload checks that the rest of the last download of
// a file, and of a download that the expiry interrupted, is still sent with
// its resume permit, in the header and in the cookie, without counting, and
// that nothing else of the file is.
func TestResumeAfterLastDownload(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	const ip = "198.51.100.50"
	file := f.uploadFile(t, s, `{"name":"last.txt","expires_in":3600,"downloads_remaining":1}`, "hello world")
	token := file.token(t)
	rec := f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=0-4")
	resume := rec.Header().Get(headerResume)
	if rec.Code != 206 || rec.Body.String() != "hello" || resume == "" {
		t.Fatalf("first part: %d %q %q", rec.Code, rec.Body, resume)
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if strings.HasPrefix(c.Name, services.ResumeCookiePrefix) {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("no resume cookie in %v", rec.Result().Cookies())
	}
	if rec := f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=5-", headerResume, resume); rec.Code != 206 || rec.Body.String() != " world" {
		t.Errorf("rest with the header: %d %q", rec.Code, rec.Body)
	}
	if rec := f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=5-",
		"Cookie", (&http.Cookie{Name: cookie.Name, Value: cookie.Value}).String()); rec.Code != 206 || rec.Body.String() != " world" {
		t.Errorf("rest with the cookie: %d %q", rec.Code, rec.Body)
	}
	for _, tc := range []struct {
		name    string
		headers []string
	}{
		{"whole file", []string{headerResume, resume}},
		{"range from 0", []string{"Range", "bytes=0-", headerResume, resume}},
		{"rest without a permit", []string{"Range", "bytes=5-"}},
		{"rest with a forged permit", []string{"Range", "bytes=5-", headerResume, resume[:len(resume)-2] + "AA"}},
	} {
		expect(t, tc.name, f.public(http.MethodGet, "/dl/"+token, ip, tc.headers...), 404, `"code":"not_found"`)
	}
	row, err := models.GetFile(context.Background(), f.c.db, file.ID)
	if err != nil || row.DownloadCount != 1 || row.DownloadsRemaining == nil || *row.DownloadsRemaining != 0 {
		t.Errorf("file after the rest = %+v, %v", row, err)
	}

	// The rest of a download that the expiry interrupted is still sent.
	late := f.uploadFile(t, s, `{"name":"late.txt","expires_in":3600,"unlimited_downloads":true}`, "hello world")
	rec = f.public(http.MethodGet, "/dl/"+late.token(t), ip, "Range", "bytes=0-4")
	lateResume := rec.Header().Get(headerResume)
	if rec.Code != 206 || lateResume == "" {
		t.Fatalf("first part of the late file: %d %q", rec.Code, lateResume)
	}
	if _, err := f.c.db.Exec(`UPDATE files SET expires_at = unixepoch() - 10 WHERE id = ?`, late.ID); err != nil {
		t.Fatal(err)
	}
	if rec := f.public(http.MethodGet, "/dl/"+late.token(t), ip, "Range", "bytes=5-", headerResume, lateResume); rec.Code != 206 || rec.Body.String() != " world" {
		t.Errorf("rest of the expired file: %d %q", rec.Code, rec.Body)
	}
	expect(t, "expired file without a permit", f.public(http.MethodGet, "/dl/"+late.token(t), ip, "Range", "bytes=5-"), 404,
		`"code":"not_found"`)

	// A deleted file sends nothing, also with the permit.
	expect(t, "delete", f.do(t, http.MethodDelete, file.path(""), "", s), 204, "")
	expect(t, "rest of a deleted file", f.public(http.MethodGet, "/dl/"+token, ip, "Range", "bytes=5-", headerResume, resume), 404,
		`"code":"not_found"`)
}

// TestUnusableTokensDoNotCount checks that only tokens that name no file
// count toward the block of the public routes: the links of an exhausted
// file do not.
func TestUnusableTokensDoNotCount(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	const ip = "198.51.100.60"
	once := f.uploadFile(t, s, `{"name":"once.txt","expires_in":3600,"downloads_remaining":1}`, "once")
	live := f.uploadFile(t, s, `{"name":"live.txt","expires_in":3600,"unlimited_downloads":true}`, "live")
	expect(t, "last download", f.public(http.MethodGet, "/dl/"+once.token(t), "198.51.100.61"), 200, "once")
	for i := range 40 {
		path := "/dl/" + once.token(t)
		if i%2 == 1 {
			path = "/api/v1/public/shares/" + once.token(t)
		}
		if rec := f.public(http.MethodGet, path, ip); rec.Code != 404 {
			t.Fatalf("request %d to the exhausted file: %d", i, rec.Code)
		}
	}
	expect(t, "after the exhausted file", f.public(http.MethodGet, "/dl/"+live.token(t), ip), 200, "live")
	for range 31 {
		f.public(http.MethodGet, "/dl/"+strings.Repeat("z", 26), ip)
	}
	expect(t, "after unknown tokens", f.public(http.MethodGet, "/dl/"+live.token(t), ip), 429, `"code":"rate_limited"`)
}

// TestArchiveHeadAndTickets checks that HEAD on an archive uses neither
// the ticket nor a slot and audits nothing, and that a user keeps at most
// services.MaxArchiveTicketsPerUser tickets.
func TestArchiveHeadAndTickets(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	file := f.uploadFile(t, s, `{"name":"z.txt","expires_in":3600,"unlimited_downloads":true}`, "zipped")
	body := fmt.Sprintf(`{"file_ids":[%d]}`, file.ID)
	issue := func() string {
		t.Helper()
		var ticket services.ArchiveTicket
		decode(t, f.do(t, http.MethodPost, "/api/v1/files/archive", body, s), &ticket)
		return "/api/v1/files/archive/" + ticket.Ticket + "/content"
	}
	zips := func() int {
		return f.countRows(t, `SELECT count(*) FROM audit_logs WHERE action = ?`, services.ActionFileZipDownloaded)
	}
	path := issue()
	for range 3 {
		rec := f.do(t, http.MethodHead, path, "", s)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" ||
			!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") || rec.Body.Len() != 0 {
			t.Errorf("HEAD: %d %v", rec.Code, rec.Header())
		}
	}
	if n := zips(); n != 0 {
		t.Errorf("%d audit rows after HEAD", n)
	}
	expect(t, "GET after HEAD", f.do(t, http.MethodGet, path, "", s), 200, "")
	if n := zips(); n != 1 {
		t.Errorf("%d audit rows after GET", n)
	}
	expect(t, "HEAD of a used ticket", f.do(t, http.MethodHead, path, "", s), 404, "")

	first := issue()
	var last string
	for range services.MaxArchiveTicketsPerUser {
		last = issue()
	}
	expect(t, "the ticket over the limit", f.do(t, http.MethodGet, first, "", s), 404, `"code":"not_found"`)
	expect(t, "the newest ticket", f.do(t, http.MethodGet, last, "", s), 200, "")
}

// TestOwnerContentAudit checks that the content of a file is audited for
// a download from the start, and not for a later range.
func TestOwnerContentAudit(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	file := f.uploadFile(t, s, `{"name":"a.txt","expires_in":3600,"unlimited_downloads":true}`, "0123456789")
	audited := func() int {
		return f.countRows(t, `SELECT count(*) FROM audit_logs WHERE action = ? AND target_id = ?`,
			services.ActionFileContentDownloaded, file.ID)
	}
	for _, tc := range []struct {
		headers []string
		want    int
	}{
		{nil, 1},
		{[]string{"Range", "bytes=0-3"}, 2},
		{[]string{"Range", "bytes=4-"}, 2},
		{[]string{"Range", "bytes=-3"}, 2},
		{[]string{"Range", "bytes=4-", "If-Range", `"0-0"`}, 3},
	} {
		rec := f.do(t, http.MethodGet, file.path("/content"), "", s, tc.headers...)
		if rec.Code != 200 && rec.Code != 206 {
			t.Errorf("%q: %d", tc.headers, rec.Code)
		}
		if got := audited(); got != tc.want {
			t.Errorf("after %q: %d audit rows, want %d", tc.headers, got, tc.want)
		}
	}
	if rec := f.do(t, http.MethodHead, file.path("/content"), "", s); rec.Code != 200 || audited() != 3 {
		t.Errorf("HEAD: %d, %d audit rows", rec.Code, audited())
	}
}

// TestEncryptedDeliveryFailure alters a chunk of a file encrypted on the
// server: a download whose first chunk is the altered one is answered 500
// before anything is sent, and a download that reaches it later is cut off
// after its headers, so that the client sees an incomplete transfer. Both
// are audited.
func TestEncryptedDeliveryFailure(t *testing.T) {
	f := newAPIFixture(t)
	s := f.newSession(t, f.user)
	content := strings.Repeat("0123456789abcdef", 3*encryption.SHC1ChunkSize/16+1)
	file := f.uploadFile(t, s, `{"name":"e.bin","expires_in":3600,"unlimited_downloads":true,"server_encryption":true}`, content)
	token := file.token(t)
	var key string
	if err := f.c.db.QueryRow(`SELECT b.object_key FROM blobs b JOIN files f ON f.blob_id = b.id
		WHERE f.id = ? AND b.server_header IS NOT NULL`, file.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.c.dataDir, storage.BlobsDir, filepath.FromSlash(storage.ObjectPath(key)))
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(content[:64])) {
		t.Fatal("the object holds the plaintext")
	}
	expect(t, "intact", f.public(http.MethodGet, "/dl/"+token, "198.51.100.30"), 200, content[:32])
	stored[encryption.SHC1ChunkSize+encryption.TagSize+5] ^= 1
	if err := os.WriteFile(path, stored, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/dl/" + token)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err == nil || len(body) >= len(content) {
		t.Errorf("download through the altered chunk: %d, %d bytes, %v", resp.StatusCode, len(body), err)
	}
	rec := f.public(http.MethodGet, "/dl/"+token, "198.51.100.31", "Range", fmt.Sprintf("bytes=%d-", encryption.SHC1ChunkSize+10))
	expect(t, "range in the altered chunk", rec, 500, `"code":"internal_error"`)
	if n := f.countRows(t, `SELECT COUNT(*) FROM audit_logs WHERE action = 'blob.integrity_failure' AND target_type = 'blob'`); n != 2 {
		t.Errorf("integrity audit rows: %d", n)
	}
}
