package workers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// TestPublicRequestAPI follows an uploader through the routes of a link
// with an access password: the page, the acceptance token in its header,
// the uploader cookie and the write token of the session.
func TestPublicRequestAPI(t *testing.T) {
	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)
	rec := f.do(t, http.MethodPost, "/api/v1/file-requests", `{"title":"Docs","password":"long enough secret"}`, admin)
	var link struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	decode(t, rec, &link)
	if rec.Code != http.StatusCreated || rec.Header().Get("ETag") == "" {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	_, token, _ := strings.Cut(link.URL, "/r/")
	base := "/api/v1/public/requests/" + token

	expect(t, "page", f.do(t, http.MethodGet, "/r/"+token, "", nil), 200, "<")
	expect(t, "unknown page", f.do(t, http.MethodGet, "/r/"+strings.Repeat("a", 26), "", nil), 404, "<")
	expect(t, "locked", f.do(t, http.MethodGet, base, "", nil), 200, `"password_required":true`)
	expect(t, "wrong password", f.do(t, http.MethodPost, base+"/unlock", `{"password":"nope"}`, nil), 401,
		`"code":"password_incorrect"`)
	rec = f.do(t, http.MethodPost, base+"/unlock", `{"password":"long enough secret"}`, nil)
	var unlocked services.RequestUnlocked
	decode(t, rec, &unlocked)
	if rec.Code != 200 || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("unlock: %d %s %v", rec.Code, rec.Body, rec.Result().Cookies())
	}
	accept := []string{headerAcceptance, unlocked.AcceptanceToken}
	expect(t, "unlocked", f.do(t, http.MethodGet, base, "", nil, accept...), 200, `"password_required":false`)

	rec = f.do(t, http.MethodPost, base+"/uploads", `{"name":"a.txt","size":3,"comment":"hi"}`, nil, accept...)
	var created services.UploadCreated
	decode(t, rec, &created)
	cookies := rec.Result().Cookies()
	if rec.Code != 201 || !strings.HasPrefix(created.UploadToken, "shw_") || len(cookies) != 1 ||
		cookies[0].Name != f.c.site.uploaderCookieName(token) || !cookies[0].HttpOnly ||
		cookies[0].SameSite != http.SameSiteStrictMode || !strings.HasPrefix(cookies[0].Name, "__Host-sh_uploader_") {
		t.Fatalf("create upload: %d %s %v", rec.Code, rec.Body, cookies)
	}
	upload := "/api/v1/public/uploads/" + created.ID
	write := []string{headerUploadToken, created.UploadToken}
	expect(t, "session without its token", f.do(t, http.MethodGet, upload, "", nil), 404, `"code":"upload_not_found"`)
	expect(t, "session", f.do(t, http.MethodGet, upload, "", nil, write...), 200, `"status":"open"`)
	expect(t, "chunk", f.do(t, http.MethodPut, upload+"/chunks/0", "abc", nil,
		append([]string{"Content-Type", "application/octet-stream"}, write...)...), 204, "")
	rec = f.do(t, http.MethodPost, upload+"/complete", "", nil, write...)
	var mine services.MyFile
	decode(t, rec, &mine)
	if rec.Code != 201 || mine.Name != "a.txt" || mine.Comment != "hi" {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}

	uploader := append([]string{headerUploader, cookies[0].Value}, accept...)
	expect(t, "my files", f.do(t, http.MethodGet, base+"/my-files", "", nil, uploader...), 200, `"name":"a.txt"`)
	expect(t, "my files without the acceptance token", f.do(t, http.MethodGet, base+"/my-files", "", nil,
		headerUploader, cookies[0].Value), 404, `"code":"not_found"`)
	req := httptest.NewRequest(http.MethodGet, base+"/my-files/"+strconv.FormatInt(mine.ID, 10)+"/content", nil)
	req.RemoteAddr = "192.0.2.10:4000"
	req.AddCookie(cookies[0])
	if rec := serve(f.h, req); rec.Code != 200 || rec.Body.String() != "abc" {
		t.Errorf("download with the cookie: %d %q", rec.Code, rec.Body)
	}
	expect(t, "rename without If-Match", f.do(t, http.MethodPatch, base+"/my-files/"+strconv.FormatInt(mine.ID, 10),
		`{"name":"b.txt"}`, nil, uploader...), 400, `"field":"If-Match","rule":"required"`)
	expect(t, "received files", f.do(t, http.MethodGet, "/api/v1/received-files", "", admin), 200, `"name":"a.txt"`)
	expect(t, "files of the link", f.do(t, http.MethodGet, "/api/v1/file-requests/"+strconv.FormatInt(link.ID, 10)+"/files",
		"", admin), 200, `"name":"a.txt"`)
	expect(t, "delete without received", f.do(t, http.MethodDelete, "/api/v1/file-requests/"+strconv.FormatInt(link.ID, 10),
		"", admin), 400, `"field":"received","rule":"required"`)
}

// TestFileRequestSettingsAPI checks the settings of the links:
// requests.require_password refuses a link without an access password and
// stops the links that have none, and requests.enabled=false refuses new
// links and stops /r while the links stay readable.
func TestFileRequestSettingsAPI(t *testing.T) {
	ctx := context.Background()
	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)
	setSetting := func(key, value string) {
		t.Helper()
		if err := models.SetSetting(ctx, f.c.db, key, value); err != nil {
			t.Fatal(err)
		}
		if err := f.c.settings.Reload(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rec := f.do(t, http.MethodPost, "/api/v1/file-requests", `{"title":"Open box"}`, admin)
	var link struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	decode(t, rec, &link)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	_, token, _ := strings.Cut(link.URL, "/r/")
	path := "/api/v1/file-requests/" + strconv.FormatInt(link.ID, 10)
	expect(t, "page", f.do(t, http.MethodGet, "/r/"+token, "", nil), 200, "<")
	expect(t, "link", f.do(t, http.MethodGet, path, "", admin), 200, `"status":"accepting"`)

	setSetting(settings.RequestsRequirePassword, "true")
	expect(t, "create without a password", f.do(t, http.MethodPost, "/api/v1/file-requests", `{"title":"Bare"}`, admin), 400,
		`"policy":"password_required"`)
	expect(t, "create with a password", f.do(t, http.MethodPost, "/api/v1/file-requests",
		`{"title":"Locked","password":"long enough secret"}`, admin), 201, `"has_password":true`)
	expect(t, "link without a password", f.do(t, http.MethodGet, path, "", admin), 200, `"status":"stopped"`)
	expect(t, "page of a link without a password", f.do(t, http.MethodGet, "/r/"+token, "", nil), 404, "<")
	expect(t, "public view of a link without a password", f.do(t, http.MethodGet, "/api/v1/public/requests/"+token, "", nil),
		404, `"code":"not_found"`)
	setSetting(settings.RequestsRequirePassword, "false")

	setSetting(settings.RequestsEnabled, "false")
	expect(t, "create while turned off", f.do(t, http.MethodPost, "/api/v1/file-requests", `{"title":"Late"}`, admin), 403,
		`"code":"forbidden"`)
	expect(t, "page while turned off", f.do(t, http.MethodGet, "/r/"+token, "", nil), 404, "<")
	expect(t, "public view while turned off", f.do(t, http.MethodGet, "/api/v1/public/requests/"+token, "", nil), 404,
		`"code":"not_found"`)
	expect(t, "link while turned off", f.do(t, http.MethodGet, path, "", admin), 200, `"status":"stopped"`)
	setSetting(settings.RequestsEnabled, "true")
	expect(t, "page turned on again", f.do(t, http.MethodGet, "/r/"+token, "", nil), 200, "<")
}
