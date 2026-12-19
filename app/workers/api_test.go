package workers

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// apiPassword is the password of the users of the API fixture.
const apiPassword = "correct horse battery"

// apiFixture is the public listener with the route table, cheap password
// hashing, an administrator, a user and the API keys it created.
type apiFixture struct {
	c     *core
	h     http.Handler
	admin models.User
	user  models.User
	keys  map[string]int64 // API key -> api_keys.id
}

func newAPIFixture(t *testing.T) *apiFixture {
	t.Helper()
	return newAPIFixtureAt(t, "https://files.example.org")
}

// newAPIFixtureAt returns the API fixture of a server at publicURL.
func newAPIFixtureAt(t *testing.T, publicURL string) *apiFixture {
	t.Helper()
	old := security.UserPasswords
	security.UserPasswords = security.NewPasswordPool(security.Argon2Params{Memory: 64, Time: 1, Threads: 1}, 2, time.Second)
	t.Cleanup(func() { security.UserPasswords = old })
	c := newTestCore(t, publicURL)
	f := &apiFixture{c: c, h: c.webHandler(), keys: map[string]int64{}}
	f.admin = f.addUser(t, "admin@example.test", models.RoleAdmin)
	f.user = f.addUser(t, "user@example.test", models.RoleUser)
	return f
}

// addUser adds an active user with apiPassword.
func (f *apiFixture) addUser(t *testing.T, email, role string) models.User {
	t.Helper()
	hash, err := security.UserPasswords.Hash(context.Background(), apiPassword)
	if err != nil {
		t.Fatal(err)
	}
	u := models.User{
		Email: email, DisplayName: email, PasswordHash: hash, Role: role, Language: "en", Timezone: "UTC",
		CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUser(context.Background(), f.c.db, &u); err != nil {
		t.Fatal(err)
	}
	return u
}

// addKey creates an API key of user with scopes (at least one) through the
// CLI in local mode and returns it.
func (f *apiFixture) addKey(t *testing.T, user models.User, scopes ...string) string {
	t.Helper()
	k, err := f.c.keys.Create(context.Background(), services.LocalActor(), services.APIKeyCreate{
		Name: services.Optional[string]{Set: true, Value: "key"}, Scopes: services.Optional[[]string]{Set: true, Value: scopes},
		UserID: user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.keys[k.Key] = k.ID
	return k.Key
}

// apiSession is a logged-in browser session of the fixture.
type apiSession struct {
	token, csrf string
}

// login logs in through POST /api/v1/auth/login.
func (f *apiFixture) login(t *testing.T, email string) apiSession {
	t.Helper()
	rec := f.do(t, http.MethodPost, "/api/v1/auth/login", `{"email":"`+email+`","password":"`+apiPassword+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	var res services.LoginResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return apiSession{token: sessionCookieValue(t, rec), csrf: res.CSRFToken}
}

// sessionCookieValue returns the value of the session cookie that rec sets.
func sessionCookieValue(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-sh_session" {
			return c.Value
		}
	}
	t.Fatalf("no session cookie in %q", rec.Header().Values("Set-Cookie"))
	return ""
}

// do sends a request; s (nil for none) adds the session cookie and the CSRF
// token, and headers are name and value pairs.
func (f *apiFixture) do(t *testing.T, method, path, body string, s *apiSession, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.RemoteAddr = "192.0.2.10:4000"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if s != nil {
		req.AddCookie(&http.Cookie{Name: f.c.site.sessionCookie(s.token, 0).Name, Value: s.token})
		req.Header.Set("X-CSRF-Token", s.csrf)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return serve(f.h, req)
}

// decode decodes the body of rec into v.
func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
}

func TestAuthAndMeAPI(t *testing.T) {
	f := newAPIFixture(t)

	expect(t, "unknown member", f.do(t, http.MethodPost, "/api/v1/auth/login", `{"email":"user@example.test","password":"x","x":1}`, nil), 400, `"code":"bad_request"`)
	expect(t, "missing members", f.do(t, http.MethodPost, "/api/v1/auth/login", `{}`, nil), 400, `"field":"email","rule":"required"`)
	expect(t, "wrong password", f.do(t, http.MethodPost, "/api/v1/auth/login", `{"email":"user@example.test","password":"wrong"}`, nil), 401, `"code":"login_failed"`)
	s := f.login(t, "USER@example.test")

	rec := f.do(t, http.MethodGet, "/api/v1/me", "", &s)
	expect(t, "me", rec, 200, `"email":"user@example.test"`)
	if rec.Header().Get("ETag") != `"1"` || !strings.Contains(rec.Body.String(), `"csrf_token":"`+s.csrf+`"`) {
		t.Errorf("me: ETag %q, body %s", rec.Header().Get("ETag"), rec.Body)
	}
	expect(t, "me without CSRF", f.do(t, http.MethodPatch, "/api/v1/me", `{"display_name":"U"}`, &apiSession{token: s.token}), 403, "csrf_failed")
	rec = f.do(t, http.MethodPatch, "/api/v1/me", `{"display_name":" U ","theme":"dark"}`, &s)
	expect(t, "update me", rec, 200, `"display_name":"U"`)
	if rec.Header().Get("ETag") != `"2"` {
		t.Errorf("ETag after the update %q", rec.Header().Get("ETag"))
	}
	expect(t, "stale If-Match", f.do(t, http.MethodPatch, "/api/v1/me", `{"theme":"light"}`, &s, "If-Match", `"1"`), 412, "precondition_failed")
	expect(t, "null member", f.do(t, http.MethodPatch, "/api/v1/me", `{"theme":null}`, &s), 400, `"rule":"not_nullable"`)
	expect(t, "timezones", f.do(t, http.MethodGet, "/api/v1/system/timezones", "", &s), 200, `"tzdata_version":`)
	expect(t, "sessions", f.do(t, http.MethodGet, "/api/v1/me/sessions", "", &s), 200, `"current":true`)
	expect(t, "email change without SMTP", f.do(t, http.MethodPost, "/api/v1/me/email-change", `{"email":"x@example.test"}`, &s), 403, `"reason":"feature_disabled"`)
	expect(t, "reauth", f.do(t, http.MethodPost, "/api/v1/auth/reauth", `{"password":"`+apiPassword+`"}`, &s), 204, "")
	expect(t, "reauth without password", f.do(t, http.MethodPost, "/api/v1/auth/reauth", `{}`, &s), 400, `"field":"password"`)

	// A password change gives a new cookie and ends the other sessions.
	other := f.login(t, "user@example.test")
	rec = f.do(t, http.MethodPost, "/api/v1/me/password", `{"current_password":"`+apiPassword+`","new_password":"a brand new password"}`, &s)
	expect(t, "password", rec, 204, "")
	fresh := apiSession{token: sessionCookieValue(t, rec), csrf: s.csrf}
	expect(t, "old token", f.do(t, http.MethodGet, "/api/v1/me", "", &apiSession{token: s.token}), 401, "unauthenticated")
	expect(t, "other session", f.do(t, http.MethodGet, "/api/v1/me", "", &other), 401, "unauthenticated")
	expect(t, "new token", f.do(t, http.MethodGet, "/api/v1/me", "", &fresh), 200, `"must_change_password":false`)

	rec = f.do(t, http.MethodPost, "/api/v1/auth/logout", "", &fresh)
	expect(t, "logout", rec, 204, "")
	if got := rec.Header().Get("Set-Cookie"); !strings.Contains(got, "Max-Age=0") || rec.Header().Get("Clear-Site-Data") != `"cache"` {
		t.Errorf("logout headers %q", rec.Header())
	}
	expect(t, "after logout", f.do(t, http.MethodGet, "/api/v1/me", "", &fresh), 401, "unauthenticated")

	// Removing the own sessions deletes the cookie of the current one.
	s = f.login(t, "admin@example.test")
	rec = f.do(t, http.MethodDelete, "/api/v1/me/sessions", "", &s)
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("delete the own sessions: %d %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
}

// The session cookie outlives the browser only when the login asked to be
// remembered, also after the token was replaced.
func TestRememberLoginAPI(t *testing.T) {
	f := newAPIFixture(t)
	cookie := func(rec *httptest.ResponseRecorder) *http.Cookie {
		t.Helper()
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Value == "" {
			t.Fatalf("cookies = %v", cookies)
		}
		return cookies[0]
	}
	for _, tc := range []struct {
		member     string
		persistent bool
	}{{"", false}, {`,"remember":false`, false}, {`,"remember":null`, false}, {`,"remember":true`, true}} {
		rec := f.do(t, http.MethodPost, "/api/v1/auth/login", `{"email":"user@example.test","password":"`+apiPassword+`"`+tc.member+`}`, nil)
		expect(t, "login"+tc.member, rec, 200, `"state":"active"`)
		c := cookie(rec)
		if (c.MaxAge > 0) != tc.persistent {
			t.Errorf("login%s: Max-Age %d", tc.member, c.MaxAge)
		}
		if _, err := f.c.db.Exec(`UPDATE sessions SET rotated_at = rotated_at - 13 * 3600 WHERE token_hash = ?`, security.TokenHash(c.Value)); err != nil {
			t.Fatal(err)
		}
		rec = f.do(t, http.MethodGet, "/api/v1/me", "", &apiSession{token: c.Value})
		expect(t, "rotation"+tc.member, rec, 200, "")
		if c := cookie(rec); (c.MaxAge > 0) != tc.persistent {
			t.Errorf("rotation%s: Max-Age %d", tc.member, c.MaxAge)
		}
	}
	expect(t, "not a boolean", f.do(t, http.MethodPost, "/api/v1/auth/login",
		`{"email":"user@example.test","password":"`+apiPassword+`","remember":"yes"}`, nil), 400, `"code":"bad_request"`)
}

func TestMustChangePasswordAPI(t *testing.T) {
	f := newAPIFixture(t)
	if _, err := f.c.db.Exec(`UPDATE users SET must_change_password = 1 WHERE id = ?`, f.user.ID); err != nil {
		t.Fatal(err)
	}
	rec := f.do(t, http.MethodPost, "/api/v1/auth/login", `{"email":"user@example.test","password":"`+apiPassword+`"}`, nil)
	expect(t, "login", rec, 200, `"state":"password_change_required"`)
	var res services.LoginResult
	decode(t, rec, &res)
	s := apiSession{token: sessionCookieValue(t, rec), csrf: res.CSRFToken}
	expect(t, "me", f.do(t, http.MethodGet, "/api/v1/me", "", &s), 200, `"must_change_password":true`)
	expect(t, "sessions", f.do(t, http.MethodGet, "/api/v1/me/sessions", "", &s), 403, "password_change_required")
	rec = f.do(t, http.MethodPost, "/api/v1/me/password", `{"current_password":"`+apiPassword+`","new_password":"a brand new password"}`, &s)
	expect(t, "password", rec, 204, "")
	s.token = sessionCookieValue(t, rec)
	expect(t, "sessions after the change", f.do(t, http.MethodGet, "/api/v1/me/sessions", "", &s), 200, `"items":[`)
}

func TestUsersAPI(t *testing.T) {
	f := newAPIFixture(t)
	s := f.login(t, "admin@example.test")

	rec := f.do(t, http.MethodPost, "/api/v1/users", `{"email":"new@example.test","generate_password":true,"permissions":["shared.manage"]}`, &s)
	expect(t, "create", rec, 201, `"permissions":["shared.view","shared.manage"]`)
	var created struct {
		ID       int64  `json:"id"`
		Password string `json:"password"`
	}
	decode(t, rec, &created)
	id := strconv.FormatInt(created.ID, 10)
	if rec.Header().Get("Location") != "/api/v1/users/"+id || rec.Header().Get("ETag") != `"1"` || len(created.Password) != security.GeneratedPasswordLength {
		t.Errorf("create: Location %q, ETag %q, password %q", rec.Header().Get("Location"), rec.Header().Get("ETag"), created.Password)
	}
	expect(t, "taken", f.do(t, http.MethodPost, "/api/v1/users", `{"email":"NEW@example.test","generate_password":true}`, &s), 409, "email_taken")

	rec = f.do(t, http.MethodGet, "/api/v1/users?limit=2&with_total=true", "", &s)
	expect(t, "list", rec, 200, `"total":3`)
	var page struct {
		Items      []map[string]any `json:"items"`
		NextCursor *string          `json:"next_cursor"`
	}
	decode(t, rec, &page)
	if len(page.Items) != 2 || page.NextCursor == nil {
		t.Fatalf("page = %+v", page)
	}
	expect(t, "next page", f.do(t, http.MethodGet, "/api/v1/users?limit=2&cursor="+*page.NextCursor, "", &s), 200, `"next_cursor":null`)
	expect(t, "cursor of other conditions", f.do(t, http.MethodGet, "/api/v1/users?limit=2&q=x&cursor="+*page.NextCursor, "", &s), 400, "invalid_cursor")
	expect(t, "bad limit", f.do(t, http.MethodGet, "/api/v1/users?limit=x", "", &s), 400, `"field":"limit","rule":"invalid_format"`)
	expect(t, "limit twice", f.do(t, http.MethodGet, "/api/v1/users?limit=1&limit=2", "", &s), 400, `"field":"limit","rule":"not_allowed"`)
	expect(t, "limit out of range", f.do(t, http.MethodGet, "/api/v1/users?limit=201", "", &s), 400, `"rule":"out_of_range"`)
	expect(t, "bad boolean", f.do(t, http.MethodGet, "/api/v1/users?deleted=1", "", &s), 400, `"field":"deleted"`)

	rec = f.do(t, http.MethodGet, "/api/v1/users/"+id, "", &s)
	expect(t, "get", rec, 200, `"effective_permissions":["shared.view","shared.manage"]`)
	for _, bad := range []string{"0", "01", "x", "-1"} {
		expect(t, "bad id "+bad, f.do(t, http.MethodGet, "/api/v1/users/"+bad, "", &s), 404, "not_found")
	}
	expect(t, "stale If-Match", f.do(t, http.MethodPatch, "/api/v1/users/"+id, `{"display_name":"N"}`, &s, "If-Match", `"7"`), 412, "precondition_failed")
	rec = f.do(t, http.MethodPatch, "/api/v1/users/"+id, `{"display_name":"N","quota_bytes":null}`, &s, "If-Match", `"1"`)
	if rec.Code != 200 || rec.Header().Get("ETag") != `"2"` {
		t.Errorf("update: %d %q %s", rec.Code, rec.Header().Get("ETag"), rec.Body)
	}
	expect(t, "permissions", f.do(t, http.MethodPut, "/api/v1/users/"+id+"/permissions", `{"permissions":[]}`, &s), 200, `{"permissions":[]}`)
	expect(t, "reissue", f.do(t, http.MethodPost, "/api/v1/users/"+id+"/password-reissue", `{"password":"another long password"}`, &s), 200, `{}`)
	expect(t, "user sessions", f.do(t, http.MethodGet, "/api/v1/users/"+id+"/sessions", "", &s), 200, `{"items":[]}`)
	expect(t, "revoke user sessions", f.do(t, http.MethodDelete, "/api/v1/users/"+id+"/sessions", "", &s), 204, "")

	expect(t, "lookup", f.do(t, http.MethodGet, "/api/v1/users/lookup?email=new@example.test", "", &s), 200, `"display_name":"N"`)
	expect(t, "lookup without email", f.do(t, http.MethodGet, "/api/v1/users/lookup", "", &s), 400, `"field":"email","rule":"required"`)

	expect(t, "delete e2e flag", f.do(t, http.MethodDelete, "/api/v1/users/"+id+"?accept_e2e_loss=false", "", &s), 400, `"field":"accept_e2e_loss"`)
	expect(t, "delete bad destination", f.do(t, http.MethodDelete, "/api/v1/users/"+id+"?files=transfer&to_user_id=0", "", &s), 400, `"field":"to_user_id"`)
	expect(t, "delete self", f.do(t, http.MethodDelete, "/api/v1/users/"+strconv.FormatInt(f.admin.ID, 10), "", &s), 403, `"reason":"cannot_delete_self"`)
	expect(t, "delete", f.do(t, http.MethodDelete, "/api/v1/users/"+id+"?files=delete&received=delete", "", &s), 204, "")
	expect(t, "deleted list", f.do(t, http.MethodGet, "/api/v1/users?deleted=true", "", &s), 200, `"id":`+id)
	expect(t, "patch deleted", f.do(t, http.MethodPatch, "/api/v1/users/"+id, `{"display_name":"M"}`, &s), 404, "not_found")

	// A user is not an administrator and may not look up others without a
	// right.
	u := f.login(t, "user@example.test")
	expect(t, "list by a user", f.do(t, http.MethodGet, "/api/v1/users", "", &u), 403, `"code":"forbidden"`)
	expect(t, "lookup by a user", f.do(t, http.MethodGet, "/api/v1/users/lookup?email=admin@example.test", "", &u), 403, `"code":"forbidden"`)
}

func TestAPIKeyScopes(t *testing.T) {
	f := newAPIFixture(t)
	bearer := func(key string) []string { return []string{"Authorization", "Bearer " + key} }
	readOnly := f.addKey(t, f.admin, models.ScopeUsersRead, models.ScopeMeRead)
	writer := f.addKey(t, f.admin, models.ScopeUsersWrite)
	files := f.addKey(t, f.user, models.ScopeFilesRead)

	expect(t, "users:read", f.do(t, http.MethodGet, "/api/v1/users", "", nil, bearer(readOnly)...), 200, `"items":`)
	expect(t, "me:read", f.do(t, http.MethodGet, "/api/v1/me", "", nil, bearer(readOnly)...), 200, `"email":"admin@example.test"`)
	expect(t, "without users:write", f.do(t, http.MethodPost, "/api/v1/users", `{}`, nil, bearer(readOnly)...), 403, `"scope":"users:write"`)
	expect(t, "without me:read", f.do(t, http.MethodGet, "/api/v1/me", "", nil, bearer(writer)...), 403, `"code":"insufficient_scope"`)
	expect(t, "timezones need no scope", f.do(t, http.MethodGet, "/api/v1/system/timezones", "", nil, bearer(writer)...), 200, `"items":[`)
	expect(t, "revoke-others is for sessions", f.do(t, http.MethodPost, "/api/v1/me/sessions/revoke-others", "", nil, bearer(readOnly)...), 403, "session_required")
	expect(t, "lookup with files:read", f.do(t, http.MethodGet, "/api/v1/users/lookup?email=user@example.test", "", nil, bearer(files)...), 200, `"email":"user@example.test"`)

	// An API key re-authenticates in the body or the X-SH-Reauth header.
	body := `{"email":"k@example.test","generate_password":true}`
	expect(t, "create without reauth", f.do(t, http.MethodPost, "/api/v1/users", body, nil, bearer(writer)...), 403, "reauth_required")
	body = `{"email":"k@example.test","generate_password":true,"reauth":{"password":"` + apiPassword + `"}}`
	rec := f.do(t, http.MethodPost, "/api/v1/users", body, nil, bearer(writer)...)
	expect(t, "create with reauth", rec, 201, `"password":`)
	var created struct {
		ID int64 `json:"id"`
	}
	decode(t, rec, &created)
	path := "/api/v1/users/" + strconv.FormatInt(created.ID, 10)
	expect(t, "delete without reauth", f.do(t, http.MethodDelete, path, "", nil, bearer(writer)...), 403, "reauth_required")
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"password":"` + apiPassword + `"}`))
	expect(t, "delete with reauth", f.do(t, http.MethodDelete, path, "", nil, append(bearer(writer), "X-SH-Reauth", header)...), 204, "")

	rows, err := models.ListAuditLogs(context.Background(), f.c.db, 10)
	if err != nil || len(rows) == 0 || rows[0].Action != services.ActionUserDelete || rows[0].ActorType != models.ActorAPIKey || rows[0].APIKeyPrefix == nil {
		t.Errorf("audit = %+v, %v", rows, err)
	}
}

func TestIndexOfSignedInUser(t *testing.T) {
	f := newAPIFixture(t)
	s := f.login(t, "user@example.test")
	if rec := f.do(t, http.MethodPatch, "/api/v1/me", `{"language":"ja","theme":"dark"}`, &s); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /me: %d %s", rec.Code, rec.Body)
	}
	cases := []struct {
		name, path   string
		session      *apiSession
		lang, theme  string
		signedIn     bool
		acceptHeader string
	}{
		{"page after login", "/files", &s, "ja", "dark", true, "de"},
		{"root", "/", &s, "ja", "dark", true, "de"},
		{"unknown page", "/no/such/page", &s, "ja", "dark", true, "de"},
		{"login page", "/login", &s, "de", "", true, "de"},
		{"public page", "/s/abc", &s, "de", "", true, "de"},
		{"password reset", "/password/reset", &s, "de", "", true, "de"},
		{"no session", "/files", nil, "de", "", false, "de"},
		{"unknown session", "/files", &apiSession{token: "shs_" + strings.Repeat("A", 43)}, "fr", "", false, "fr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.do(t, http.MethodGet, tc.path, "", tc.session, "Accept-Language", tc.acceptHeader)
			body := rec.Body.String()
			// The download page of an unknown link is a 404 page.
			want := http.StatusOK
			if strings.HasPrefix(tc.path, "/s/") {
				want = http.StatusNotFound
			}
			if rec.Code != want || !strings.Contains(body, `<html lang="`+tc.lang+`"`) {
				t.Fatalf("%d, want lang %s in %s", rec.Code, tc.lang, body)
			}
			if got := rec.Header().Get("Content-Language"); got != tc.lang {
				t.Errorf("Content-Language = %q", got)
			}
			if got := strings.Contains(body, `<meta name="sh-signed-in" content="true">`); got != tc.signedIn {
				t.Errorf("sh-signed-in = %v", got)
			}
			theme := `<meta name="sh-theme" content="` + tc.theme + `">`
			if got := strings.Contains(body, `name="sh-theme"`); got != (tc.theme != "") || (got && !strings.Contains(body, theme)) {
				t.Errorf("want %q in %s", theme, body)
			}
			if rec.Header().Values("Set-Cookie") != nil {
				t.Errorf("Set-Cookie %q", rec.Header().Values("Set-Cookie"))
			}
		})
	}
}
