package workers

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// cliFile is the part of a file of the CLI output that the scenario reads.
type cliFile struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	ShareURL   *string `json:"share_url"`
	HotlinkURL *string `json:"hotlink_url"`
	ExpiresAt  *string `json:"expires_at"`
	Downloads  *int64  `json:"downloads_remaining"`
	OwnerUser  *struct {
		ID int64 `json:"id"`
	} `json:"owner_user"`
}

// writeScenarioFile writes content to name in dir and returns its path.
func writeScenarioFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// tinyPNG returns a PNG image of 2 by 2 pixels.
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// apiAnswer returns an error answer of the API with code and reason.
func apiAnswer(req *http.Request, status int, code, reason string) *http.Response {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	body := fmt.Sprintf(`{"error":{"code":%q,"message":"answer of the test","params":{"reason":%q}}}`, code, reason)
	h := http.Header{"Content-Type": {"application/json"}}
	if status == http.StatusConflict {
		h.Set("Retry-After", "2")
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)), Request: req}
}

// exitCode returns the exit code of running args in the text mode.
func (r *cliRunner) exitCode(args ...string) int {
	r.t.Helper()
	_, err := r.run(modules.OutputText, args...)
	return modules.ExitCodeOf(err)
}

// cliFileScenario runs the file commands that both modes have, and with rt
// (the remote mode, whose API key is key) those of the remote mode only.
func cliFileScenario(t *testing.T, f *apiFixture, r *cliRunner, rt *recordingTransport, key string) {
	logs := captureLogs(t)
	mode := "local"
	var owner []string
	if r.remote {
		mode = "remote"
	} else {
		owner = []string{"--owner", f.admin.Email}
	}
	with := func(args ...string) []string { return append(args, owner...) }
	dir := t.TempDir()
	alpha := writeScenarioFile(t, dir, "a.txt", []byte("alpha content\n"))
	pic := writeScenarioFile(t, dir, "pic.png", tinyPNG(t))
	secret := writeScenarioFile(t, dir, "secret.txt", []byte("secret content\n"))
	beta := writeScenarioFile(t, dir, "b.txt", []byte("beta content, longer\n"))
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Uploads: the folder is skipped with a WARN, the limits are required.
	var up []cliFile
	r.mustJSON(&up, with("file", "upload", alpha, pic, filepath.Join(dir, "folder"), "--expires-in", "7d", "--unlimited", "--parallel", "2")...)
	if len(up) != 2 || up[0].Name != "a.txt" || up[1].Name != "pic.png" || up[0].ShareURL == nil {
		t.Fatalf("%s: file upload = %+v", mode, up)
	}
	if !strings.Contains(logs.String(), "WARN skipped 1 directories: folders are not supported") {
		t.Errorf("%s: no WARN for the folder:\n%s", mode, logs.String())
	}
	aID, picID := strconv.FormatInt(up[0].ID, 10), strconv.FormatInt(up[1].ID, 10)
	pw := writeSecret(t, "download pass 1")
	secretURL := strings.TrimSpace(r.must(modules.OutputQuiet, with("file", "upload", secret, "--password-file", pw,
		"--expires-at", time.Now().AddDate(0, 0, 3).Format(time.DateOnly), "--downloads", "3")...))
	if !strings.HasPrefix(secretURL, "https://files.example.org/s/") {
		t.Errorf("%s: file upload -q printed %q", mode, secretURL)
	}
	for _, args := range [][]string{
		with("file", "upload", alpha),
		with("file", "upload", filepath.Join(dir, "folder"), "--no-expiry", "--unlimited"),
		with("file", "upload", alpha, beta, "--name", "x.txt", "--no-expiry", "--unlimited"),
		with("file", "upload", alpha, "--no-expiry", "--unlimited", "--parallel", "9"),
		{"file", "upload", alpha, "--no-expiry", "--unlimited", "--owner", f.admin.Email, "--shared"},
	} {
		if code := r.exitCode(args...); code != modules.ExitArgument {
			t.Errorf("%s: %q = exit %d", mode, args, code)
		}
	}
	if r.remote {
		if code := r.exitCode("file", "upload", alpha, "--no-expiry", "--unlimited", "--owner", f.admin.Email); code != modules.ExitArgument {
			t.Errorf("remote: file upload --owner = exit %d", code)
		}
	} else if code := r.exitCode("file", "upload", alpha, "--no-expiry", "--unlimited"); code != modules.ExitArgument {
		t.Errorf("local: file upload without an owner = exit %d", code)
	}

	// Lists.
	all := strings.Fields(r.must(modules.OutputQuiet, "file", "list", "--sort", "name", "--order", "asc", "--size-max", "1MiB",
		"--owner", f.admin.Email))
	if len(all) != 3 || all[0] != aID || all[1] != picID {
		t.Errorf("%s: file list = %q", mode, all)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, "file", "list", "--has-password")); len(got) != 1 {
		t.Errorf("%s: file list --has-password = %q", mode, got)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, "file", "list", "--no-has-password", "--type", "image")); !slices.Equal(got, []string{picID}) {
		t.Errorf("%s: file list --no-has-password --type image = %q", mode, got)
	}
	r.must(modules.OutputText, "file", "list", "--q", "a", "--expires-within-days", "30", "--uploaded-from", "2000-01-01")
	if code := r.exitCode("file", "list", "--owner", "nobody@example.test"); code != modules.ExitArgument {
		t.Errorf("%s: file list --owner of an unknown address = exit %d", mode, code)
	}

	// Show and edit.
	r.must(modules.OutputText, "file", "show", aID)
	if got := r.quietID("file", "show", aID); got != aID {
		t.Errorf("%s: file show -q = %s", mode, got)
	}
	var edited cliFile
	r.mustJSON(&edited, "file", "edit", aID, "--name", "renamed.txt", "--no-expiry", "--downloads", "5")
	if edited.Name != "renamed.txt" || edited.ExpiresAt != nil || edited.Downloads == nil || *edited.Downloads != 5 {
		t.Errorf("%s: file edit = %+v", mode, edited)
	}
	r.mustJSON(&edited, "file", "edit", aID, "--unlimited", "--expires-in", "12h")
	if edited.Downloads != nil || edited.ExpiresAt == nil {
		t.Errorf("%s: file edit --unlimited --expires-in = %+v", mode, edited)
	}
	if code := r.exitCode("file", "edit", aID); code != modules.ExitArgument {
		t.Errorf("%s: file edit without a change = exit %d", mode, code)
	}

	// Hotlinks and links.
	hot := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "hotlink", "create", picID))
	if !strings.HasPrefix(hot, "https://files.example.org/i/") {
		t.Errorf("%s: file hotlink create = %q", mode, hot)
	}
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "url", picID, "--kind", "hotlink")); got != hot {
		t.Errorf("%s: file url --kind hotlink = %q, want %q", mode, got, hot)
	}
	r.must(modules.OutputText, "file", "hotlink", "delete", picID)
	if code := r.exitCode("file", "url", picID, "--kind", "hotlink"); code != modules.ExitArgument {
		t.Errorf("%s: file url --kind hotlink without one = exit %d", mode, code)
	}
	if code := r.exitCode("file", "hotlink", "create", aID); code != modules.ExitArgument {
		t.Errorf("%s: file hotlink create of a text = exit %d", mode, code)
	}
	var regenerated cliFile
	r.mustJSON(&regenerated, "file", "regenerate-links", aID)
	if regenerated.ShareURL == nil || *regenerated.ShareURL == *up[0].ShareURL {
		t.Errorf("%s: file regenerate-links kept %v", mode, regenerated.ShareURL)
	}
	aURL := *regenerated.ShareURL
	urlOut := filepath.Join(dir, "links.txt")
	r.must(modules.OutputText, "file", "url", aID, picID, "--url-out", urlOut)
	if raw, err := os.ReadFile(urlOut); err != nil || len(strings.Fields(string(raw))) != 2 || !strings.HasPrefix(string(raw), aURL+"\n") {
		t.Errorf("%s: file url --url-out wrote %q, %v", mode, raw, err)
	}
	svg := filepath.Join(dir, "qr.svg")
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "url", aID, "--qr", "-o", svg)); got != aURL {
		t.Errorf("%s: file url --qr printed %q", mode, got)
	}
	if raw, err := os.ReadFile(svg); err != nil || !bytes.HasPrefix(raw, []byte("<svg ")) {
		t.Errorf("%s: file url --qr wrote %.30q, %v", mode, raw, err)
	}
	if info, err := os.Stat(svg); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
		t.Errorf("%s: the QR file has the mode %v, %v", mode, info.Mode(), err)
	}
	for args, want := range map[string]int{
		aID + " 999999":                       modules.ExitGeneral,
		"999998 999999":                       modules.ExitArgument,
		aID + " " + picID + " --qr -o " + svg: modules.ExitArgument,
	} {
		if code := r.exitCode(append([]string{"file", "url"}, strings.Fields(args)...)...); code != want {
			t.Errorf("%s: file url %s = exit %d, want %d", mode, args, code, want)
		}
	}

	// Downloads by ID and by link.
	out := filepath.Join(dir, "out.txt")
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "download", aID, "-o", out)); got != out {
		t.Errorf("%s: file download -q printed %q", mode, got)
	}
	if raw, err := os.ReadFile(out); err != nil || string(raw) != "alpha content\n" {
		t.Errorf("%s: file download wrote %q, %v", mode, raw, err)
	}
	if code := r.exitCode("file", "download", aID, "-o", out); code != modules.ExitArgument {
		t.Errorf("%s: file download over a file = exit %d", mode, code)
	}
	r.must(modules.OutputText, "file", "download", aID, "-o", out, "--force")
	downloads := t.TempDir()
	r.must(modules.OutputText, "file", "download", aID, "-o", downloads)
	if raw, err := os.ReadFile(filepath.Join(downloads, "renamed.txt")); err != nil || string(raw) != "alpha content\n" {
		t.Errorf("%s: file download into a directory wrote %q, %v", mode, raw, err)
	}
	urlFile := writeSecret(t, secretURL)
	r.must(modules.OutputText, "file", "download", "--url-file", urlFile, "--password-file", pw, "-o", filepath.Join(downloads, "s1"))
	r.must(modules.OutputText, "file", "download", strings.Replace(secretURL, "/s/", "/dl/", 1), "--password-file", pw,
		"-o", filepath.Join(downloads, "s2"))
	for _, name := range []string{"s1", "s2"} {
		if raw, err := os.ReadFile(filepath.Join(downloads, name)); err != nil || string(raw) != "secret content\n" {
			t.Errorf("%s: file download of the link wrote %q, %v", mode, raw, err)
		}
	}
	for _, args := range [][]string{
		{"file", "download", secretURL, "-o", filepath.Join(downloads, "s3")},
		{"file", "download", secretURL + "#k=abc", "--password-file", pw, "-o", filepath.Join(downloads, "s3")},
		{"file", "download", "https://files.example.org/x/y", "-o", filepath.Join(downloads, "s3")},
		{"file", "download", aID, "--password-file", pw, "-o", filepath.Join(downloads, "s3")},
	} {
		if code := r.exitCode(args...); code != modules.ExitArgument {
			t.Errorf("%s: %q = exit %d", mode, args, code)
		}
	}

	// Copies and replacements; the download link stays the same.
	if !r.remote {
		if code := r.exitCode("file", "duplicate", aID); code != modules.ExitArgument {
			t.Errorf("local: file duplicate without an owner = exit %d", code)
		}
	}
	dupID := r.quietID(with("file", "duplicate", aID, "--expires-in", "1d")...)
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "replace", aID, "--with-id", picID)); got != aURL {
		t.Errorf("%s: file replace --with-id printed %q, want %q", mode, got, aURL)
	}
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "replace", aID, "--with-file", beta, "--name", "beta.txt")); got != aURL {
		t.Errorf("%s: file replace --with-file printed %q, want %q", mode, got, aURL)
	}
	r.must(modules.OutputText, "file", "download", aID, "-o", out, "--force")
	if raw, err := os.ReadFile(out); err != nil || string(raw) != "beta content, longer\n" {
		t.Errorf("%s: the replaced file is %q, %v", mode, raw, err)
	}
	if code := r.exitCode("file", "replace", aID, "--with-id", picID, "--with-file", beta); code != modules.ExitArgument {
		t.Errorf("%s: file replace with both = exit %d", mode, code)
	}

	// Owners and the bulk operations.
	r.must(modules.OutputText, "file", "set-owner", dupID, f.user.Email)
	var shown cliFile
	r.mustJSON(&shown, "file", "show", dupID)
	if shown.OwnerUser == nil || shown.OwnerUser.ID != f.user.ID {
		t.Errorf("%s: file set-owner left %+v", mode, shown)
	}
	if code := r.exitCode("file", "set-owner", "999999", f.user.Email); code != modules.ExitArgument {
		t.Errorf("%s: file set-owner of a missing file = exit %d", mode, code)
	}
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "move-to-shared", dupID)); got != dupID {
		t.Errorf("%s: file move-to-shared -q = %q", mode, got)
	}
	if code := r.exitCode("file", "delete", dupID); code != modules.ExitArgument {
		t.Errorf("%s: file delete without -y = exit %d", mode, code)
	}
	if code := r.exitCode("file", "delete", dupID, "999999", "-y"); code != modules.ExitGeneral {
		t.Errorf("%s: file delete with a missing file = exit %d", mode, code)
	}
	var bulk struct {
		Results []struct {
			ID int64 `json:"id"`
			OK bool  `json:"ok"`
		} `json:"results"`
	}
	r.mustJSON(&bulk, "file", "restore", dupID)
	if len(bulk.Results) != 1 || !bulk.Results[0].OK {
		t.Errorf("%s: file restore = %+v", mode, bulk)
	}
	r.must(modules.OutputText, "file", "delete", dupID, "-y")

	// ZIP archives, audited as the actor of the mode.
	archive := filepath.Join(dir, "files.zip")
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "zip", aID, picID, "-o", archive)); got != archive {
		t.Errorf("%s: file zip -q printed %q", mode, got)
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 2 || zr.File[0].Name != "beta.txt" || zr.File[1].Name != "pic.png" {
		t.Errorf("%s: file zip wrote %d entries", mode, len(zr.File))
	}
	zr.Close()
	actorType := "api_key"
	if !r.remote {
		actorType = "cli_local"
	}
	if n := f.countRows(t, `SELECT count(*) FROM audit_logs WHERE action = ? AND actor_type = ?`,
		services.ActionFileZipDownloaded, actorType); n != 1 {
		t.Errorf("%s: %d file.zip_downloaded rows of %s", mode, n, actorType)
	}
	for _, args := range [][]string{
		{"file", "zip", aID, "-o", archive},
		{"file", "zip", aID, aID, "-o", filepath.Join(dir, "twice.zip")},
		{"file", "zip", "999999", "-o", filepath.Join(dir, "missing.zip")},
	} {
		if code := r.exitCode(args...); code != modules.ExitArgument {
			t.Errorf("%s: %q = exit %d", mode, args, code)
		}
	}

	if !r.remote {
		for _, args := range [][]string{
			{"upload", "list"},
			{"file", "list", "--filter", "docs"},
			{"file", "list", "--scope", "mine"},
			{"file", "list", "--scope", "group"},
			{"me", "filters", "list"},
		} {
			if code := r.exitCode(args...); code != modules.ExitArgument {
				t.Errorf("local: %q = exit %d", args, code)
			}
		}
		return
	}
	cliRemoteFileScenario(t, f, r, rt, key, dir, aID)
}

// cliRemoteFileScenario runs the file commands of the remote mode only and
// the failures of the uploads.
func cliRemoteFileScenario(t *testing.T, f *apiFixture, r *cliRunner, rt *recordingTransport, key, dir, aID string) {

	// Saved filters.
	fid := r.quietID("me", "filters", "save", "docs", "--type", "document", "--sort", "name")
	if got := strings.Fields(r.must(modules.OutputQuiet, "me", "filters", "list")); !slices.Equal(got, []string{fid}) {
		t.Errorf("me filters list = %q", got)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, "file", "list", "--filter", "docs", "--no-has-password")); !slices.Equal(got, []string{aID}) {
		t.Errorf("file list --filter = %q", got)
	}
	if code := r.exitCode("file", "list", "--filter", "missing"); code != modules.ExitArgument {
		t.Errorf("file list --filter of a missing filter = exit %d", code)
	}
	r.must(modules.OutputText, "me", "filters", "rename", "docs", "documents")
	r.must(modules.OutputText, "me", "filters", "list")
	r.must(modules.OutputText, "me", "filters", "delete", fid, "-y")

	// The unfinished uploads of the key owner.
	rec := f.do(t, http.MethodPost, "/api/v1/uploads", `{"name":"open.bin","size":3,"no_expiry":true,"unlimited_downloads":true}`, nil,
		"Authorization", "Bearer "+key, "Content-Type", "application/json")
	var created services.UploadCreated
	if err := json.Unmarshal(rec.Body.Bytes(), &created); rec.Code != http.StatusCreated || err != nil {
		t.Fatalf("POST /uploads: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, "upload", "list")); !slices.Equal(got, []string{created.ID}) {
		t.Errorf("upload list = %q", got)
	}
	r.must(modules.OutputText, "upload", "list")
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "upload", "show", created.ID)); got != created.ID {
		t.Errorf("upload show -q = %q", got)
	}
	r.must(modules.OutputText, "upload", "show", created.ID)
	r.must(modules.OutputText, "upload", "abort", created.ID)
	if got := r.must(modules.OutputQuiet, "upload", "list"); got != "" {
		t.Errorf("upload list after the abort = %q", got)
	}

	// A chunk that fails for good cancels the upload.
	gamma := writeScenarioFile(t, dir, "c.txt", []byte("gamma content\n"))
	setIntercept := func(fn func(*http.Request) *http.Response) {
		rt.mu.Lock()
		rt.intercept = fn
		rt.mu.Unlock()
	}
	setIntercept(func(req *http.Request) *http.Response {
		if req.Method == http.MethodPut && strings.Contains(req.URL.Path, "/chunks/") {
			return apiAnswer(req, http.StatusInsufficientStorage, services.CodeInsufficientStorage, "")
		}
		return nil
	})
	for _, args := range [][]string{
		{"file", "upload", gamma, "--no-expiry", "--unlimited"},
		{"file", "replace", aID, "--with-file", gamma},
	} {
		if code := r.exitCode(args...); code != modules.ExitExec {
			t.Errorf("%q with a failing chunk = exit %d", args, code)
		}
		if got := r.must(modules.OutputQuiet, "upload", "list"); got != "" {
			t.Errorf("%q left the uploads %q", args, got)
		}
	}

	// A completion that the server is finishing is checked until it ends.
	for _, args := range [][]string{
		{"file", "upload", gamma, "--no-expiry", "--unlimited"},
		{"file", "replace", aID, "--with-file", gamma},
	} {
		var answered atomic.Bool
		setIntercept(func(req *http.Request) *http.Response {
			if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/complete") && answered.CompareAndSwap(false, true) {
				return apiAnswer(req, http.StatusConflict, services.CodeStateConflict, services.ReasonUploadFinalizing)
			}
			return nil
		})
		if got := strings.TrimSpace(r.must(modules.OutputQuiet, args...)); !strings.HasPrefix(got, "https://files.example.org/s/") {
			t.Errorf("%q after upload_finalizing printed %q", args, got)
		}
	}
	setIntercept(nil)
}

// TestCLIDownloadResumesLastDownload checks that file download of a link
// whose last download it consumed gets the rest after the connection
// breaks, with the resume permit of the first answer.
func TestCLIDownloadResumesLastDownload(t *testing.T) {
	f := newAPIFixture(t)
	content := strings.Repeat("0123456789", 100)
	file := f.uploadFile(t, f.newSession(t, f.user), `{"name":"last.bin","expires_in":3600,"downloads_remaining":1}`, content)
	r := localRunner(t, f)
	rt := r.public.(*recordingTransport)
	var ranges []string
	var broke atomic.Bool
	rt.intercept = func(req *http.Request) *http.Response {
		if !strings.HasPrefix(req.URL.Path, "/dl/") {
			return nil
		}
		ranges = append(ranges, req.Header.Get("Range")+" "+strconv.FormatBool(req.Header.Get(headerResume) != ""))
		if !broke.CompareAndSwap(false, true) {
			return nil
		}
		// The first answer breaks after 100 bytes.
		r := req.Clone(req.Context())
		r.RemoteAddr = "192.0.2.20:4000"
		r.RequestURI = req.URL.RequestURI()
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, r)
		resp := rec.Result()
		resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(rec.Body.Bytes()[:100]), brokenReader{}))
		return resp
	}
	out := filepath.Join(t.TempDir(), "last.bin")
	r.must(modules.OutputText, "file", "download", *file.ShareURL, "-o", out)
	if raw, err := os.ReadFile(out); err != nil || string(raw) != content {
		t.Errorf("file download wrote %d bytes, %v", len(raw), err)
	}
	if want := []string{" false", "bytes=100- true"}; !slices.Equal(ranges, want) {
		t.Errorf("requests %q, want %q", ranges, want)
	}
	if n := f.countRows(t, `SELECT download_count FROM files WHERE id = ?`, file.ID); n != 1 {
		t.Errorf("download_count = %d", n)
	}
}

// brokenReader fails like a connection that broke.
type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
