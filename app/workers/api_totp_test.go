package workers

import (
	"context"
	"encoding/base32"
	"encoding/base64"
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

// rotated returns s with the session cookie that rec sets, when it sets one.
func rotated(t *testing.T, s apiSession, rec *httptest.ResponseRecorder) apiSession {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-sh_session" && c.Value != "" {
			s.token = c.Value
		}
	}
	return s
}

// pendingLogin logs in with the password of a user with two-factor
// authentication and returns the session that waits for the second factor.
func (f *apiFixture) pendingLogin(t *testing.T, email string) apiSession {
	t.Helper()
	rec := f.do(t, http.MethodPost, "/api/v1/auth/login", `{"email":"`+email+`","password":"`+apiPassword+`"}`, nil)
	expect(t, "login", rec, 200, `"state":"mfa_pending"`)
	var res services.LoginResult
	decode(t, rec, &res)
	return apiSession{token: sessionCookieValue(t, rec), csrf: res.CSRFToken}
}

func TestTwoFactorAPI(t *testing.T) {
	f := newAPIFixture(t)
	s := f.login(t, "user@example.test")
	other := f.login(t, "user@example.test")

	// Enrollment.
	rec := f.do(t, http.MethodPost, "/api/v1/me/totp/setup", `{}`, &s)
	expect(t, "setup", rec, 200, `"otpauth_uri":"otpauth://totp/SecureHands:user%40example.test?secret=`)
	var setup services.TOTPSetup
	decode(t, rec, &setup)
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	step := security.TOTPStep(time.Now())
	expect(t, "enable without code", f.do(t, http.MethodPost, "/api/v1/me/totp/enable", `{}`, &s), 400, `"field":"code","rule":"required"`)
	expect(t, "enable with a wrong code", f.do(t, http.MethodPost, "/api/v1/me/totp/enable", `{"code":"`+security.TOTPCode(secret, step+5)+`"}`, &s),
		401, `"code":"totp_failed"`)
	rec = f.do(t, http.MethodPost, "/api/v1/me/totp/enable", `{"code":"`+security.TOTPCode(secret, step)+`"}`, &s)
	expect(t, "enable", rec, 200, `"recovery_codes":[`)
	var codes services.RecoveryCodes
	decode(t, rec, &codes)
	s = rotated(t, s, rec)
	expect(t, "me", f.do(t, http.MethodGet, "/api/v1/me", "", &s), 200, `"totp_enabled":true,"totp_required":false,"recovery_codes_remaining":10`)
	expect(t, "other session", f.do(t, http.MethodGet, "/api/v1/me", "", &other), 401, "unauthenticated")
	expect(t, "setup again", f.do(t, http.MethodPost, "/api/v1/me/totp/setup", `{}`, &s), 409, `"reason":"totp_enabled"`)

	// The second step of the login.
	p := f.pendingLogin(t, "user@example.test")
	expect(t, "me while pending", f.do(t, http.MethodGet, "/api/v1/me", "", &p), 401, "unauthenticated")
	expect(t, "second step without CSRF", f.do(t, http.MethodPost, "/api/v1/auth/totp", `{"code":"000000"}`, &apiSession{token: p.token}),
		403, "csrf_failed")
	expect(t, "second step without a code", f.do(t, http.MethodPost, "/api/v1/auth/totp", `{}`, &p), 400, `"field":"code"`)
	expect(t, "second step with the used code", f.do(t, http.MethodPost, "/api/v1/auth/totp", `{"code":"`+security.TOTPCode(secret, step)+`"}`, &p),
		401, "totp_failed")
	rec = f.do(t, http.MethodPost, "/api/v1/auth/totp", `{"code":"`+security.TOTPCode(secret, step+1)+`"}`, &p)
	expect(t, "second step", rec, 200, `"state":"active"`)
	p = rotated(t, p, rec)
	expect(t, "me after the second step", f.do(t, http.MethodGet, "/api/v1/me", "", &p), 200, `"email":"user@example.test"`)
	expect(t, "second step of an active session", f.do(t, http.MethodPost, "/api/v1/auth/totp", `{"code":"000000"}`, &p), 409, "state_conflict")

	p = f.pendingLogin(t, "user@example.test")
	rec = f.do(t, http.MethodPost, "/api/v1/auth/totp", `{"recovery_code":"`+strings.ToUpper(codes.RecoveryCodes[0])+`"}`, &p)
	expect(t, "recovery code", rec, 200, `"state":"active"`)
	p = rotated(t, p, rec)
	expect(t, "remaining", f.do(t, http.MethodGet, "/api/v1/me", "", &p), 200, `"recovery_codes_remaining":9`)

	// Five wrong codes remove the session and its cookie.
	p = f.pendingLogin(t, "user@example.test")
	for i := range 4 {
		expect(t, "wrong code "+strconv.Itoa(i+1), f.do(t, http.MethodPost, "/api/v1/auth/totp", `{"code":"000000"}`, &p), 401, "totp_failed")
	}
	rec = f.do(t, http.MethodPost, "/api/v1/auth/totp", `{"code":"000000"}`, &p)
	expect(t, "fifth wrong code", rec, 401, "unauthenticated")
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].MaxAge >= 0 {
		t.Errorf("the cookie was not deleted: %q", rec.Header().Values("Set-Cookie"))
	}

	// The administrator resets it; not the own one, and an API key sends
	// the re-authentication in the header.
	admin := f.login(t, "admin@example.test")
	userPath := "/api/v1/users/" + strconv.FormatInt(f.user.ID, 10) + "/totp-reset"
	expect(t, "own reset", f.do(t, http.MethodPost, "/api/v1/users/"+strconv.FormatInt(f.admin.ID, 10)+"/totp-reset", "", &admin),
		403, `"reason":"self_service_required"`)
	key := "Bearer " + f.addKey(t, f.admin, models.ScopeUsersWrite)
	expect(t, "reset without reauth", f.do(t, http.MethodPost, userPath, "", nil, "Authorization", key), 403, "reauth_required")
	reauth := base64.RawURLEncoding.EncodeToString([]byte(`{"password":"` + apiPassword + `"}`))
	expect(t, "reset", f.do(t, http.MethodPost, userPath, "", nil, "Authorization", key, "X-SH-Reauth", reauth), 204, "")
	expect(t, "session after the reset", f.do(t, http.MethodGet, "/api/v1/me", "", &s), 401, "unauthenticated")
	expect(t, "reset again", f.do(t, http.MethodPost, userPath, "", &admin), 409, `"reason":"totp_not_enabled"`)

	// The policy requires enrollment at the next request, for sessions and
	// API keys alike; the key may still enroll.
	ctx := context.Background()
	if err := models.SetSetting(ctx, f.c.db, "security.totp_policy", "all"); err != nil {
		t.Fatal(err)
	}
	if err := f.c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	s = f.login(t, "user@example.test")
	expect(t, "enrollment required", f.do(t, http.MethodGet, "/api/v1/me/sessions", "", &s), 403, "totp_enrollment_required")
	expect(t, "me while enrolling", f.do(t, http.MethodGet, "/api/v1/me", "", &s), 200, `"totp_required":true`)
	userKey := "Bearer " + f.addKey(t, f.user, models.ScopeMeWrite, models.ScopeMeRead)
	expect(t, "key while enrolling", f.do(t, http.MethodGet, "/api/v1/me/sessions", "", nil, "Authorization", userKey), 403, "totp_enrollment_required")
	expect(t, "key setup without reauth", f.do(t, http.MethodPost, "/api/v1/me/totp/setup", `{}`, nil, "Authorization", userKey), 403, "reauth_required")
	rec = f.do(t, http.MethodPost, "/api/v1/me/totp/setup", `{"reauth":{"password":"`+apiPassword+`"}}`, nil, "Authorization", userKey)
	expect(t, "key setup", rec, 200, `"secret":`)
	decode(t, rec, &setup)
	secret, _ = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	rec = f.do(t, http.MethodPost, "/api/v1/me/totp/enable",
		`{"code":"`+security.TOTPCode(secret, security.TOTPStep(time.Now()))+`","reauth":{"password":"`+apiPassword+`"}}`, nil, "Authorization", userKey)
	expect(t, "key enable", rec, 200, `"recovery_codes":[`)
	expect(t, "key after enrolling", f.do(t, http.MethodGet, "/api/v1/me/sessions", "", nil, "Authorization", userKey), 200, `"items":`)
	expect(t, "disable under the policy", f.do(t, http.MethodPost, "/api/v1/me/totp/disable", `{"reauth":{"password":"x"}}`, nil, "Authorization", userKey),
		403, `"reason":"totp_required"`)
}
