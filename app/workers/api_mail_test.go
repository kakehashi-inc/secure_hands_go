package workers

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/settings"
)

// TestMailRoutes checks the routes of the password resets, the email
// address change and the test mail without SMTP and with an SMTP server
// that refuses the connection.
func TestMailRoutes(t *testing.T) {
	ctx := context.Background()
	f := newAPIFixture(t)
	admin := f.newSession(t, f.admin)
	user := f.newSession(t, f.user)
	const reset = "/api/v1/auth/password-reset"

	expect(t, "availability without SMTP", f.do(t, http.MethodGet, reset, "", nil), 200, `{"available":false}`)
	expect(t, "request without SMTP", f.do(t, http.MethodPost, reset, `{"email":"user@example.test"}`, nil), 403, `"reason":"feature_disabled"`)
	expect(t, "check without SMTP", f.do(t, http.MethodPost, reset+"/check", `{"token":"shp_x"}`, nil), 403, `"reason":"feature_disabled"`)
	expect(t, "test mail without SMTP", f.do(t, http.MethodPost, "/api/v1/system/mail/test", `{}`, admin), 403, `"reason":"feature_disabled"`)
	expect(t, "test mail by a user", f.do(t, http.MethodPost, "/api/v1/system/mail/test", `{}`, user), 403, `"code":"forbidden"`)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	for k, v := range map[string]string{
		settings.SMTPHost: "127.0.0.1", settings.SMTPPort: strconv.Itoa(port), settings.SMTPSecurity: settings.SMTPSecurityNone,
		settings.SMTPFromAddress: "noreply@example.test", settings.SMTPTimeoutSeconds: "2", settings.SecurityPasswordResetEnabled: "true",
	} {
		if err := models.SetSetting(ctx, f.c.db, k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	expect(t, "availability", f.do(t, http.MethodGet, reset, "", nil), 200, `{"available":true}`)
	registered := f.do(t, http.MethodPost, reset, `{"email":"user@example.test"}`, nil)
	unknown := f.do(t, http.MethodPost, reset, `{"email":"nobody@example.test"}`, nil)
	if registered.Code != 204 || unknown.Code != 204 || registered.Body.String() != unknown.Body.String() {
		t.Errorf("requests: %d %q and %d %q", registered.Code, registered.Body, unknown.Code, unknown.Body)
	}
	expect(t, "bad address", f.do(t, http.MethodPost, reset, `{"email":"bad"}`, nil), 400, `"field":"email"`)
	expect(t, "unknown token", f.do(t, http.MethodPost, reset+"/check", `{"token":"shp_x"}`, nil), 404, `"code":"not_found"`)
	expect(t, "complete without a password", f.do(t, http.MethodPost, reset+"/complete", `{"token":"shp_x"}`, nil), 400, `"field":"password"`)
	expect(t, "complete with an unknown token", f.do(t, http.MethodPost, reset+"/complete",
		`{"token":"shp_x","password":"a brand new password"}`, nil), 404, `"code":"not_found"`)

	expect(t, "test mail", f.do(t, http.MethodPost, "/api/v1/system/mail/test", `{"to":"ops@example.test"}`, admin), 200,
		`{"ok":false,"failed_step":"connect"`)
	expect(t, "verify without a change", f.do(t, http.MethodPost, "/api/v1/me/email-change/verify", `{"code":"123456"}`, user), 409,
		`"reason":"verification_expired"`)
	expect(t, "verify a malformed code", f.do(t, http.MethodPost, "/api/v1/me/email-change/verify", `{"code":"12"}`, user), 400,
		`"field":"code"`)

	// The link of the registered user was stored and its mail failed in
	// the background.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var details string
		err := f.c.db.QueryRow(`SELECT details FROM audit_logs WHERE action = 'auth.password_reset_request'`).Scan(&details)
		if err == nil {
			if details != `{"mail":"failed"}` {
				t.Errorf("details = %s", details)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no audit row: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
