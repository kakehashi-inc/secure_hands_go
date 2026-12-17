package workers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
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
	if rec.Code != 200 || len(rec.Result().Cookies()) != 1 {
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

// lockedLink is a file request link with an access password made for a
// test: its ID, the token of its URL and the path of its public routes.
type lockedLink struct {
	id     int64
	token  string
	public string
}

// newLockedLink creates a link with password through the API of the site
// under base.
func newLockedLink(t *testing.T, f *apiFixture, s *apiSession, base, password string) lockedLink {
	t.Helper()
	rec := f.do(t, http.MethodPost, base+"/api/v1/file-requests", `{"title":"Docs","password":"`+password+`"}`, s)
	var link struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	decode(t, rec, &link)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	_, token, _ := strings.Cut(link.URL, "/r/")
	return lockedLink{id: link.ID, token: token, public: base + "/api/v1/public/requests/" + token}
}

// cookieOf returns the cookie named name that rec sets, or nil.
func cookieOf(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// cookieHeader returns the Cookie header that sends name with value.
func cookieHeader(name, value string) string {
	return (&http.Cookie{Name: name, Value: value}).String()
}

// signAcceptance returns an acceptance token of the link with id at its
// password_version, issued at iat and valid until exp, signed as the
// server signs them.
func signAcceptance(t *testing.T, f *apiFixture, id, iat, exp int64) string {
	t.Helper()
	r, err := models.GetFileRequest(context.Background(), f.c.db, id)
	if err != nil {
		t.Fatal(err)
	}
	keyring, err := encryption.Load(f.c.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	key, err := keyring.Derive(encryption.PurposeRequest)
	if err != nil {
		t.Fatal(err)
	}
	nonce := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	at, until := strconv.FormatInt(iat, 10), strconv.FormatInt(exp, 10)
	m := hmac.New(sha256.New, key)
	m.Write([]byte("secure_hands/v1/accept|" + strconv.FormatInt(id, 10) + "|" + strconv.FormatInt(r.PasswordVersion, 10) +
		"||" + at + "|" + until + "|" + nonce))
	return "v1." + at + "." + until + "." + nonce + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// checkAcceptanceCookie checks that c is the acceptance cookie of the site
// of f holding value until exp: HttpOnly, SameSite=Strict, on the base path
// path, Secure over HTTPS only.
func checkAcceptanceCookie(t *testing.T, f *apiFixture, what string, c *http.Cookie, value, path string, exp int64) {
	t.Helper()
	left := exp - time.Now().Unix()
	if c == nil || c.Value != value || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != path ||
		c.Secure != f.c.site.https || c.Domain != "" || c.MaxAge < int(left)-5 || c.MaxAge > int(left) ||
		c.Expires.Unix() != exp {
		t.Errorf("%s: cookie %+v, want %q until %d (%d s) on %q", what, c, value, exp, left, path)
	}
}

// TestPublicRequestAcceptanceCookie checks the acceptance cookie of a link
// at the root, under a base path and over plain HTTP: set by the unlock,
// enough alone for the public routes, and set again with a renewed token.
// At the root, the header wins over the cookie, a token in the cookie of
// another link is refused, and a cookie made stale by a new access password
// is deleted.
func TestPublicRequestAcceptanceCookie(t *testing.T) {
	sites := []struct {
		url, base string
	}{
		{"https://files.example.org", ""},
		{"https://files.example.org/share", "/share"},
		{"http://files.example.org", ""},
	}
	for _, site := range sites {
		t.Run(site.url, func(t *testing.T) {
			f := newAPIFixtureAt(t, site.url)
			admin := f.newSession(t, f.admin)
			link := newLockedLink(t, f, admin, site.base, "long enough secret")
			name := f.c.files.CookieName(services.AcceptanceCookiePrefix, link.id)
			path := site.base + "/"

			rec := f.do(t, http.MethodPost, link.public+"/unlock", `{"password":"long enough secret"}`, nil)
			var unlocked services.RequestUnlocked
			decode(t, rec, &unlocked)
			if rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 1 {
				t.Fatalf("unlock: %d %s %v", rec.Code, rec.Body, rec.Result().Cookies())
			}
			checkAcceptanceCookie(t, f, "unlock", cookieOf(rec, name), unlocked.AcceptanceToken, path,
				unlocked.ExpiresAt.Time().Unix())
			if !strings.HasPrefix(name, services.AcceptanceCookiePrefix) || len(name) != len(services.AcceptanceCookiePrefix)+16 {
				t.Errorf("cookie name %q", name)
			}

			cookie := cookieHeader(name, unlocked.AcceptanceToken)
			rec = f.do(t, http.MethodGet, link.public, "", nil, "Cookie", cookie)
			expect(t, "view by the cookie", rec, 200, `"password_required":false`)
			if got := rec.Result().Cookies(); len(got) != 0 || rec.Header().Get(headerAcceptance) != "" {
				t.Errorf("view by a fresh cookie: %v %q", got, rec.Header().Get(headerAcceptance))
			}
			rec = f.do(t, http.MethodPost, link.public+"/uploads", `{"name":"a.txt","size":3}`, nil, "Cookie", cookie)
			expect(t, "upload by the cookie", rec, 201, `"upload_token":"shw_`)
			uploader := cookieOf(rec, f.c.site.uploaderCookieName(link.token))
			if uploader == nil {
				t.Fatalf("no uploader cookie in %v", rec.Result().Cookies())
			}
			expect(t, "my files by the cookie", f.do(t, http.MethodGet, link.public+"/my-files", "", nil,
				"Cookie", cookie, headerUploader, uploader.Value), 200, `"items":[]`)

			// A token with less than 30 minutes left is renewed in the header and the cookie.
			now := time.Now().Unix()
			old := signAcceptance(t, f, link.id, now-3000, now+600)
			for _, via := range [][]string{{"Cookie", cookieHeader(name, old)}, {headerAcceptance, old}} {
				rec = f.do(t, http.MethodGet, link.public, "", nil, via...)
				expect(t, "view with a token to renew via "+via[0], rec, 200, `"password_required":false`)
				renewed := rec.Header().Get(headerAcceptance)
				if renewed == "" || renewed == old {
					t.Fatalf("renewed token via %s: %q", via[0], renewed)
				}
				exp, err := strconv.ParseInt(strings.Split(renewed, ".")[2], 10, 64)
				if err != nil || exp < now+3600 || exp > now+3600+5 {
					t.Errorf("renewed expiry %d (%v), want about %d", exp, err, now+3600)
				}
				checkAcceptanceCookie(t, f, "renewal via "+via[0], cookieOf(rec, name), renewed, path, exp)
			}
		})
	}

	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)
	link := newLockedLink(t, f, admin, "", "long enough secret")
	other := newLockedLink(t, f, admin, "", "another long secret")
	name := f.c.files.CookieName(services.AcceptanceCookiePrefix, link.id)
	otherName := f.c.files.CookieName(services.AcceptanceCookiePrefix, other.id)
	if name == otherName {
		t.Fatalf("both links name their cookie %q", name)
	}
	rec := f.do(t, http.MethodPost, link.public+"/unlock", `{"password":"long enough secret"}`, nil)
	var unlocked services.RequestUnlocked
	decode(t, rec, &unlocked)
	token := unlocked.AcceptanceToken
	cookie := cookieHeader(name, token)
	locked := `"password_required":true`

	// The header wins over the cookie, whichever of them is valid.
	forged := []byte(token)
	forged[len(forged)-2] ^= 1
	rec = f.do(t, http.MethodGet, link.public, "", nil, "Cookie", cookie, headerAcceptance, string(forged))
	expect(t, "valid cookie with a forged header", rec, 200, locked)
	if got := rec.Result().Cookies(); len(got) != 0 {
		t.Errorf("a cookie that was not used is changed: %v", got)
	}
	rec = f.do(t, http.MethodGet, link.public, "", nil, "Cookie", cookieHeader(name, string(forged)), headerAcceptance, token)
	expect(t, "forged cookie with a valid header", rec, 200, `"password_required":false`)
	if got := rec.Result().Cookies(); len(got) != 0 {
		t.Errorf("a cookie that was not used is changed: %v", got)
	}

	// The token of one link opens no other link, in its cookie or in the cookie of the other link.
	expect(t, "cookie of the first link on the second", f.do(t, http.MethodGet, other.public, "", nil, "Cookie", cookie),
		200, locked)
	rec = f.do(t, http.MethodGet, other.public, "", nil, "Cookie", cookieHeader(otherName, token))
	expect(t, "token of the first link in the cookie of the second", rec, 200, locked)
	if c := cookieOf(rec, otherName); c == nil || c.MaxAge >= 0 || c.Value != "" || c.Path != "/" {
		t.Errorf("the refused cookie is not deleted: %v", rec.Result().Cookies())
	}
	expect(t, "upload to the second link", f.do(t, http.MethodPost, other.public+"/uploads", `{"name":"a.txt","size":3}`,
		nil, "Cookie", cookieHeader(otherName, token)), 404, `"code":"not_found"`)

	// A new access password makes the cookie stale: it is refused and deleted.
	expect(t, "view before the change", f.do(t, http.MethodGet, link.public, "", nil, "Cookie", cookie), 200,
		`"password_required":false`)
	rec = f.do(t, http.MethodGet, "/api/v1/file-requests/"+strconv.FormatInt(link.id, 10), "", admin)
	expect(t, "change the password", f.do(t, http.MethodPatch, "/api/v1/file-requests/"+strconv.FormatInt(link.id, 10),
		`{"password":"a brand new secret"}`, admin, "If-Match", rec.Header().Get("ETag")), 200, `"has_password":true`)
	for _, op := range []struct {
		what, method, path, body string
		status                   int
		want                     string
	}{
		{"view", http.MethodGet, link.public, "", 200, locked},
		{"upload", http.MethodPost, link.public + "/uploads", `{"name":"b.txt","size":3}`, 404, `"code":"not_found"`},
		{"my files", http.MethodGet, link.public + "/my-files", "", 404, `"code":"not_found"`},
	} {
		rec = f.do(t, op.method, op.path, op.body, nil, "Cookie", cookie)
		expect(t, op.what+" with the stale cookie", rec, op.status, op.want)
		if c := cookieOf(rec, name); c == nil || c.MaxAge >= 0 || c.Value != "" || c.Path != "/" || !c.HttpOnly ||
			c.SameSite != http.SameSiteStrictMode {
			t.Errorf("%s: the stale cookie is not deleted: %v", op.what, rec.Result().Cookies())
		}
	}
	rec = f.do(t, http.MethodGet, link.public, "", nil, headerAcceptance, token)
	expect(t, "stale header", rec, 200, locked)
	if got := rec.Result().Cookies(); len(got) != 0 {
		t.Errorf("a stale header deletes a cookie: %v", got)
	}
}
