package workers

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"secure_hands/app/models"
)

// TestStorageAPI checks the storage routes (admin, scopes, re-authentication,
// the connection check) and the delivery of /dl by redirect.
func TestStorageAPI(t *testing.T) {
	f := newAPIFixture(t)
	backend := s3mem.New()
	if err := backend.CreateBucket("bkt"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	bearer := func(key string) []string { return []string{"Authorization", "Bearer " + key} }
	admin := f.addKey(t, f.admin, models.ScopeSettingsRead, models.ScopeSettingsWrite)
	reader := f.addKey(t, f.admin, models.ScopeSettingsRead)
	user := f.addKey(t, f.user, models.ScopeSettingsRead, models.ScopeSettingsWrite)
	reauth := `"reauth":{"password":"` + apiPassword + `"}`
	target := `{"kind":"s3","location":{"endpoint":"` + srv.URL + `","allow_http":true,"bucket":"bkt","prefix":"sh"},` +
		`"options":{"region":"us-east-1","access_key_id":"AKID"},"secret":"top-secret",` + reauth + `}`

	expect(t, "status", f.do(t, http.MethodGet, "/api/v1/system/storage", "", nil, bearer(reader)...), 200,
		`"items":[{"id":1,"kind":"local","name":"local","is_upload_target":true,"location":{},"options":{},"secret_set":false`)
	expect(t, "status for a user", f.do(t, http.MethodGet, "/api/v1/system/storage", "", nil, bearer(user)...), 403, "forbidden")
	expect(t, "test without settings:write", f.do(t, http.MethodPost, "/api/v1/system/storage/test", target, nil, bearer(reader)...),
		403, `"scope":"settings:write"`)
	noReauth := strings.Replace(target, ","+reauth, "", 1)
	expect(t, "test without reauth", f.do(t, http.MethodPost, "/api/v1/system/storage/test", noReauth, nil, bearer(admin)...),
		403, "reauth_required")
	expect(t, "test", f.do(t, http.MethodPost, "/api/v1/system/storage/test", target, nil, bearer(admin)...), 200,
		`{"ok":true,"steps":[{"step":"put_object","ok":true}`)
	expect(t, "nothing saved by the test", f.do(t, http.MethodGet, "/api/v1/system/storage", "", nil, bearer(reader)...), 200,
		`"is_upload_target":true,"location":{},`)
	missing := strings.Replace(target, `"bkt"`, `"nobucket"`, 1)
	expect(t, "set with a failed check", f.do(t, http.MethodPut, "/api/v1/system/storage", missing, nil, bearer(admin)...), 503,
		`"code":"storage_unavailable"`)
	rec := f.do(t, http.MethodPut, "/api/v1/system/storage", target, nil, bearer(admin)...)
	expect(t, "set", rec, 200, `"name":"s3-2","is_upload_target":true,"location":{"endpoint":"`+srv.URL+`","allow_http":true,"bucket":"bkt","prefix":"sh/"}`)
	if strings.Contains(rec.Body.String(), "top-secret") {
		t.Error("the answer shows the secret")
	}
	expect(t, "update", f.do(t, http.MethodPatch, "/api/v1/system/storage/2",
		`{"options":{"delivery":"redirect"},`+reauth+`}`, nil, bearer(admin)...), 200, `"delivery":"redirect"`)
	expect(t, "update of a missing row", f.do(t, http.MethodPatch, "/api/v1/system/storage/9",
		`{"options":{"delivery":"proxy"},`+reauth+`}`, nil, bearer(admin)...), 404, "not_found")

	s := f.newSession(t, f.user)
	file := f.uploadFile(t, s, `{"name":"r.txt","expires_in":3600,"unlimited_downloads":true,"server_encryption":false}`, "redirected")
	rec = f.public(http.MethodGet, "/dl/"+file.token(t), "198.51.100.7")
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc, srv.URL+"/bkt/sh/") ||
		rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" ||
		rec.Header().Get(headerResume) == "" {
		t.Errorf("redirect: %d %q %q", rec.Code, loc, rec.Header())
	}
	got, err := http.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	if got.StatusCode != http.StatusOK {
		t.Errorf("presigned URL: %d", got.StatusCode)
	}
	if rec := f.public(http.MethodHead, "/dl/"+file.token(t), "198.51.100.7"); rec.Code != http.StatusOK ||
		rec.Header().Get("Content-Length") != strconv.Itoa(len("redirected")) {
		t.Errorf("HEAD: %d %q", rec.Code, rec.Header())
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM access_logs WHERE event = ?`, models.EventFileDownloadRedirected); n != 1 {
		t.Errorf("access log rows %d", n)
	}
}
