package workers

import (
	"context"
	"encoding/base64"
	"fmt"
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

func TestSessionCookie(t *testing.T) {
	for _, tc := range []struct {
		url, name, path string
		secure          bool
	}{
		{"https://files.example.org", "__Host-sh_session", "/", true},
		{"https://files.example.org/share", "__Secure-sh_session", "/share/", true},
		{"http://files.example.org", "sh_session", "/", false},
		{"http://files.example.org/a/b", "sh_session", "/a/b/", false},
	} {
		s, err := newSite(tc.url)
		if err != nil {
			t.Fatal(err)
		}
		c := s.sessionCookie("shs_x", 60)
		want := fmt.Sprintf("%s=shs_x; Path=%s; Max-Age=60; HttpOnly", tc.name, tc.path)
		if tc.secure {
			want += "; Secure"
		}
		want += "; SameSite=Strict"
		if got := c.String(); got != want {
			t.Errorf("%s: %q, want %q", tc.url, got, want)
		}
		if got, want := s.sessionCookie("shs_x", 0).String(), strings.Replace(want, " Max-Age=60;", "", 1); got != want {
			t.Errorf("%s: until the browser is closed %q, want %q", tc.url, got, want)
		}
		if got := s.sessionCookie("", -1).String(); !strings.Contains(got, "Max-Age=0") {
			t.Errorf("%s: deletion %q", tc.url, got)
		}
	}
}

// authFixture is a public listener with test routes and a user.
type authFixture struct {
	c    *core
	h    http.Handler
	user models.User
	// key is an API key that the fake authenticator accepts for user.
	key string
}

// authRoutes are routes that answer with what the request carries: the
// user, how it authenticated and the X-SH-Reauth password.
func authRoutes(c *core) []route {
	echo := func(w http.ResponseWriter, r *http.Request) {
		a := actorOf(r)
		reauth := ""
		if a.HeaderReauth != nil {
			reauth = a.HeaderReauth.Password
		}
		_, _ = fmt.Fprintf(w, "user=%d session=%v ip=%s reauth=%s", a.User.ID, a.IsSession(), a.IP, reauth)
	}
	return append(c.routes(),
		route{pattern: "GET /api/v1/test/session", handler: echo, auth: authSession},
		route{pattern: "POST /api/v1/test/session", handler: echo, auth: authSession, body: bodyJSON},
		route{pattern: "POST /api/v1/test/second-factor", handler: echo, auth: authSession, body: bodyJSON, states: stateMFAPending},
		route{pattern: "GET /api/v1/test/any", handler: echo, auth: authAny},
		route{pattern: "GET /api/v1/test/me", handler: echo, auth: authAny, states: statePasswordChange | stateTOTPEnrollment},
		route{pattern: "DELETE /api/v1/test/header", handler: echo, auth: authAny, reauth: reauthHeader},
		route{pattern: "POST /api/v1/test/body", handler: echo, auth: authAny, body: bodyJSON, reauth: reauthBody},
	)
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	c := newTestCore(t, "https://files.example.org/share")
	u := models.User{
		Email: "u@example.test", DisplayName: "u", Role: models.RoleUser, Language: "en", Timezone: "UTC",
		PasswordHash: "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUser(context.Background(), c.db, &u); err != nil {
		t.Fatal(err)
	}
	key, err := security.NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	routes := authRoutes(c)
	for _, rt := range routes {
		checkRouteAuthRules(t, rt)
	}
	f := &authFixture{c: c, h: c.buildHandler(routes), user: u, key: key}
	c.apiKeys = func(ctx context.Context, k string) (models.APIKey, models.User, error) {
		switch k {
		case f.key:
			user, err := models.GetUser(ctx, c.db, f.user.ID)
			return models.APIKey{ID: 1, UserID: user.ID}, user, err
		}
		return models.APIKey{}, models.User{}, services.UnauthenticatedKey(services.ReasonKeyRevoked)
	}
	return f
}

// login creates a persistent session of the user in state and returns its token and
// its CSRF token.
func (f *authFixture) login(t *testing.T, state string) (token, csrf string, sess models.Session) {
	t.Helper()
	token, sess, _, err := f.c.sessions.Create(context.Background(), services.NewSession{UserID: f.user.ID, State: state, Persistent: true})
	if err != nil {
		t.Fatal(err)
	}
	return token, f.c.sessions.CSRFToken(&sess), sess
}

// send sends a request to the fixture; headers are name and value pairs, and
// "Cookie" adds the session cookie with the value.
func (f *authFixture) send(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/share"+path, r)
	req.RemoteAddr = "192.0.2.10:4000"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Cookie" {
			req.AddCookie(&http.Cookie{Name: "__Secure-sh_session", Value: headers[i+1]})
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	return serve(f.h, req)
}

// expect checks the status of rec and that its body contains want.
func expect(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	if rec.Code != status || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("%s: %d %.300q, want %d %q", what, rec.Code, rec.Body.String(), status, want)
	}
}

func TestSessionAuthentication(t *testing.T) {
	f := newAuthFixture(t)
	token, csrf, sess := f.login(t, models.SessionActive)
	userID := strconv.FormatInt(f.user.ID, 10)

	expect(t, "no cookie", f.send(http.MethodGet, "/api/v1/test/session", ""), 401, `"code":"unauthenticated"`)
	rec := f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", token)
	expect(t, "session", rec, 200, "user="+userID+" session=true ip=192.0.2.10 reauth=")
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("Set-Cookie without a rotation: %q", got)
	}

	// An unknown or expired cookie is deleted.
	rec = f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", "shs_"+strings.Repeat("A", 43))
	expect(t, "unknown session", rec, 401, `"code":"unauthenticated"`)
	if got := rec.Header().Get("Set-Cookie"); !strings.HasPrefix(got, "__Secure-sh_session=; Path=/share/; Max-Age=0;") {
		t.Errorf("deletion cookie %q", got)
	}

	// Requests that change state need the CSRF token; the body rule comes
	// first.
	expect(t, "no CSRF token", f.send(http.MethodPost, "/api/v1/test/session", "{}", "Cookie", token), 403, `"code":"csrf_failed"`)
	expect(t, "wrong CSRF token", f.send(http.MethodPost, "/api/v1/test/session", "{}", "Cookie", token, "X-CSRF-Token", csrf[1:]+"A"), 403, "csrf_failed")
	expect(t, "CSRF token", f.send(http.MethodPost, "/api/v1/test/session", "{}", "Cookie", token, "X-CSRF-Token", csrf), 200, "session=true")
	req := httptest.NewRequest(http.MethodPost, "/share/api/v1/test/session", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "text/plain")
	req.AddCookie(&http.Cookie{Name: "__Secure-sh_session", Value: token})
	expect(t, "body rule before CSRF", serve(f.h, req), 415, "unsupported_media_type")

	// An Authorization header disables the cookie, even when it is not a
	// Bearer key.
	expect(t, "Basic with a cookie", f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", token, "Authorization", "Basic dTpw"),
		401, `"reason":"invalid"`)

	// A session request may not send X-SH-Reauth.
	reauth := base64.RawURLEncoding.EncodeToString([]byte(`{"password":"pw"}`))
	expect(t, "X-SH-Reauth on a session", f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", token, "X-SH-Reauth", reauth), 400, `"code":"bad_request"`)

	// After SessionTouchInterval the use is recorded.
	ctx := context.Background()
	if _, err := f.c.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = last_seen_at - 600 WHERE id = ?`, sess.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, "touch", f.send(http.MethodGet, "/api/v1/test/any", "", "Cookie", token), 200, "session=true")
	if got, _ := models.GetSession(ctx, f.c.db, sess.ID); time.Now().Unix()-got.LastSeenAt > 5 {
		t.Errorf("last_seen_at not recorded: %d", got.LastSeenAt)
	}

	// After SessionRotateAfter a new cookie comes; the old token works for
	// the grace period without another rotation.
	if _, err := f.c.db.ExecContext(ctx, `UPDATE sessions SET rotated_at = rotated_at - 13 * 3600 WHERE id = ?`, sess.ID); err != nil {
		t.Fatal(err)
	}
	rec = f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", token)
	expect(t, "rotation", rec, 200, "session=true")
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !security.ValidPrefixedToken(security.SessionTokenPrefix, cookies[0].Value) || cookies[0].Value == token ||
		cookies[0].Path != "/share/" || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("rotated cookie: %+v", cookies)
	}
	if maxAge := int64(cookies[0].MaxAge); maxAge < sess.AbsoluteExpiresAt-time.Now().Unix()-5 || maxAge > sess.AbsoluteExpiresAt-time.Now().Unix() {
		t.Errorf("Max-Age %d, absolute deadline in %d s", maxAge, sess.AbsoluteExpiresAt-time.Now().Unix())
	}
	rec = f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", token)
	expect(t, "previous token", rec, 200, "session=true")
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("Set-Cookie for the previous token: %q", got)
	}
	expect(t, "new token", f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", cookies[0].Value), 200, "session=true")
	expect(t, "CSRF token after the rotation", f.send(http.MethodPost, "/api/v1/test/session", "{}", "Cookie", cookies[0].Value, "X-CSRF-Token", csrf), 200, "session=true")
}

func TestSessionStates(t *testing.T) {
	f := newAuthFixture(t)

	// A session waiting for the second factor is no session except where
	// the route accepts it.
	pending, csrf, _ := f.login(t, models.SessionMFAPending)
	expect(t, "mfa_pending on /me", f.send(http.MethodGet, "/api/v1/test/me", "", "Cookie", pending), 401, "unauthenticated")
	if rec := f.send(http.MethodGet, "/api/v1/test/me", "", "Cookie", pending); len(rec.Header().Values("Set-Cookie")) != 0 {
		t.Error("the cookie of an mfa_pending session was deleted")
	}
	expect(t, "mfa_pending without CSRF", f.send(http.MethodPost, "/api/v1/test/second-factor", "{}", "Cookie", pending), 403, "csrf_failed")
	expect(t, "mfa_pending", f.send(http.MethodPost, "/api/v1/test/second-factor", "{}", "Cookie", pending, "X-CSRF-Token", csrf), 200, "session=true")

	// The other states come from the user as read for each request, so
	// that a change of the user or of the policy applies at once.
	ctx := context.Background()
	token, _, _ := f.login(t, models.SessionActive)
	for _, c := range []struct {
		change, code string
	}{
		{`UPDATE users SET must_change_password = 1 WHERE id = ?`, "password_change_required"},
		{`UPDATE users SET must_change_password = 0, role = 'admin' WHERE id = ?`, "totp_enrollment_required"},
	} {
		if _, err := f.c.db.ExecContext(ctx, c.change, f.user.ID); err != nil {
			t.Fatal(err)
		}
		if c.code == "totp_enrollment_required" {
			if err := models.SetSetting(ctx, f.c.db, "security.totp_policy", "admins"); err != nil {
				t.Fatal(err)
			}
			if err := f.c.settings.Reload(ctx); err != nil {
				t.Fatal(err)
			}
		}
		expect(t, c.code, f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", token), 403, `"code":"`+c.code+`"`)
		expect(t, c.code+" on /me", f.send(http.MethodGet, "/api/v1/test/me", "", "Cookie", token), 200, "session=true")
	}
	if _, err := f.c.db.ExecContext(ctx, `UPDATE users SET totp_enabled = 1, totp_secret_enc = x'00' WHERE id = ?`, f.user.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, "enrolled", f.send(http.MethodGet, "/api/v1/test/session", "", "Cookie", token), 200, "session=true")
}

func TestAPIKeyAuthentication(t *testing.T) {
	f := newAuthFixture(t)
	bearer := "Bearer " + f.key
	userID := strconv.FormatInt(f.user.ID, 10)
	token, _, _ := f.login(t, models.SessionActive)

	expect(t, "API key", f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", bearer, "Cookie", token),
		200, "user="+userID+" session=false")
	expect(t, "lower-case scheme", f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", "bearer "+f.key), 200, "session=false")
	expect(t, "session-only route", f.send(http.MethodGet, "/api/v1/test/session", "", "Authorization", bearer), 403, `"code":"session_required"`)
	expect(t, "no CSRF for keys", f.send(http.MethodPost, "/api/v1/test/body", "{}", "Authorization", bearer), 200, "session=false")

	// X-SH-Reauth only on the routes that take it.
	reauth := base64.RawURLEncoding.EncodeToString([]byte(`{"password":"pw","totp_code":"123456"}`))
	expect(t, "header reauth", f.send(http.MethodDelete, "/api/v1/test/header", "", "Authorization", bearer, "X-SH-Reauth", reauth), 200, "reauth=pw")
	expect(t, "header route without reauth", f.send(http.MethodDelete, "/api/v1/test/header", "", "Authorization", bearer), 200, "reauth=")
	expect(t, "unreadable header", f.send(http.MethodDelete, "/api/v1/test/header", "", "Authorization", bearer, "X-SH-Reauth", reauth+"="), 400, "bad_request")
	expect(t, "header on a body route", f.send(http.MethodPost, "/api/v1/test/body", "{}", "Authorization", bearer, "X-SH-Reauth", reauth), 400, "bad_request")
	expect(t, "header on another route", f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", bearer, "X-SH-Reauth", reauth), 400, "bad_request")

	// The state of the user applies to its keys.
	ctx := context.Background()
	if _, err := f.c.db.ExecContext(ctx, `UPDATE users SET must_change_password = 1 WHERE id = ?`, f.user.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, "password change", f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", bearer), 403, "password_change_required")
	expect(t, "password change on /me", f.send(http.MethodGet, "/api/v1/test/me", "", "Authorization", bearer), 200, "session=false")
	if _, err := f.c.db.ExecContext(ctx, `UPDATE users SET must_change_password = 0, role = 'admin' WHERE id = ?`, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSetting(ctx, f.c.db, "security.totp_policy", "admins"); err != nil {
		t.Fatal(err)
	}
	if err := f.c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, "TOTP enrollment", f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", bearer), 403, "totp_enrollment_required")
	expect(t, "TOTP enrollment on /me", f.send(http.MethodGet, "/api/v1/test/me", "", "Authorization", bearer), 200, "session=false")
}

func TestAPIKeyFailures(t *testing.T) {
	logs := captureLogs(t)
	f := newAuthFixture(t)
	other, err := security.NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"malformed":      "Bearer shk_" + strings.Repeat("A", 46),
		"no token":       "Bearer",
		"other scheme":   "Token " + f.key,
		"two spaces":     "Bearer  " + f.key,
		"empty":          "",
		"session token":  "Bearer shs_" + strings.Repeat("A", 43),
		"trailing space": "Bearer " + f.key + " ",
	} {
		expect(t, name, f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", value), 401, `"params":{"reason":"invalid"}`)
	}
	expect(t, "revoked key", f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", "Bearer "+other), 401, `"reason":"revoked"`)

	// The 20th failure from an IP blocks every key from it for 10 minutes.
	for i := 8; i < security.APIKeyFailureLimit; i++ {
		f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", "Bearer "+other)
	}
	rec := f.send(http.MethodGet, "/api/v1/test/any", "", "Authorization", "Bearer "+f.key)
	expect(t, "blocked", rec, 429, `"code":"rate_limited"`)
	wantHeaders(t, "blocked", rec, "Retry-After", "600")

	// Another IP is not blocked; without a verifier every key is refused.
	req := httptest.NewRequest(http.MethodGet, "/share/api/v1/test/any", nil)
	req.RemoteAddr = "192.0.2.11:4000"
	req.Header.Set("Authorization", "Bearer "+f.key)
	expect(t, "other IP", serve(f.h, req), 200, "session=false")
	f.c.apiKeys = nil
	expect(t, "no verifier", serve(f.h, req), 401, `"reason":"invalid"`)
	if out := logs.String(); strings.Contains(out, f.key) || strings.Contains(out, other) {
		t.Errorf("a key was logged: %q", out)
	}
}

func TestClientIPOfRequests(t *testing.T) {
	f := newAuthFixture(t)
	token, _, _ := f.login(t, models.SessionActive)
	// The default trusted proxies are the loopback addresses.
	req := httptest.NewRequest(http.MethodGet, "/share/api/v1/test/session", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.4")
	req.AddCookie(&http.Cookie{Name: "__Secure-sh_session", Value: token})
	expect(t, "through a proxy", serve(f.h, req), 200, "ip=198.51.100.4 ")
	req.RemoteAddr = "192.0.2.20:5000"
	expect(t, "direct", serve(f.h, req), 200, "ip=192.0.2.20 ")
}

func TestWriteServiceError(t *testing.T) {
	logs := captureLogs(t)
	newRequest := func(ctx context.Context) *http.Request {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/me", nil)
		req.Pattern = "GET /api/v1/me"
		return req
	}

	rec := httptest.NewRecorder()
	writeServiceError(rec, newRequest(context.Background()), services.ServerBusy(5))
	expect(t, "services error", rec, 503, `"code":"server_busy"`)
	wantHeaders(t, "services error", rec, "Retry-After", "5")

	rec = httptest.NewRecorder()
	writeServiceError(rec, newRequest(context.Background()), fmt.Errorf("disk failure"))
	expect(t, "other error", rec, 500, `"code":"internal_error"`)
	if n := strings.Count(logs.String(), " ERROR request failed method=GET route=\"GET /api/v1/me\" error=\"disk failure\""); n != 1 {
		t.Errorf("ERROR lines of the other error = %d in %q", n, logs.String())
	}

	// A request whose client has gone gets neither an answer nor a log line.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := logs.String()
	for _, err := range []error{context.Canceled, fmt.Errorf("query: %w", context.Canceled), fmt.Errorf("interrupted"), services.ServerBusy(5)} {
		rec = httptest.NewRecorder()
		writeServiceError(rec, newRequest(ctx), err)
		if rec.Body.Len() != 0 || len(rec.Header()) != 0 {
			t.Errorf("ended request with %v: %d %q %v", err, rec.Code, rec.Body.String(), rec.Header())
		}
	}
	if after := logs.String(); after != before {
		t.Errorf("ended requests logged %q", strings.TrimPrefix(after, before))
	}
}
