package services

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
)

// authLogText returns the content of auth.log of the fixture.
func (f *accountFixture) authLogText(t *testing.T) string {
	t.Helper()
	return readFile(t, filepath.Join(f.dir, "logs", "auth", "auth.log"))
}

func TestLogin(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	user := f.addUser(t, "user@example.test", models.RoleUser)

	if _, _, err := f.auth.Login(ctx, LoginInput{Password: set("")}, testIP, "ua"); !reflect.DeepEqual(fieldRules(err), []string{"email:required", "password:required"}) {
		t.Errorf("empty input = %v", fieldRules(err))
	}

	token, sess, err := f.auth.Login(ctx, LoginInput{Email: set(" USER@example.test"), Password: set(testPassword)}, testIP, "ua")
	if err != nil || token == "" || sess.UserID != user.ID || sess.State != models.SessionActive {
		t.Fatalf("Login = %q %+v, %v", token, sess, err)
	}
	stored, _ := models.GetUser(ctx, f.db, user.ID)
	if stored.LastLoginAt == nil || *stored.LastLoginAt != sess.CreatedAt {
		t.Errorf("last_login_at = %v", stored.LastLoginAt)
	}
	rows := f.auditRows(t)
	if len(rows) != 1 || rows[0].Action != ActionLogin || rows[0].ActorType != models.ActorUser || *rows[0].ActorUserID != user.ID ||
		*rows[0].TargetType != TargetSession || *rows[0].TargetID != sess.ID || *rows[0].IP != testIP.String() || *rows[0].UserAgent != "ua" {
		t.Errorf("audit = %+v", rows)
	}
	if want := "INFO auth success ip=192.0.2.10 kind=login user_id=" + strconv.FormatInt(user.ID, 10); !strings.Contains(f.authLogText(t), want) {
		t.Errorf("auth.log lacks %q:\n%s", want, f.authLogText(t))
	}

	// Every failure is the same answer; the audit names the user when the
	// address is registered.
	f.clearAudit(t)
	for name, in := range map[string]LoginInput{
		"wrong password":    {Email: set("user@example.test"), Password: set("wrong password")},
		"unknown address":   {Email: set("nobody@example.test"), Password: set(testPassword)},
		"not an address":    {Email: set("nobody"), Password: set(testPassword)},
		"overlong password": {Email: set("user@example.test"), Password: set(strings.Repeat("a", 2000))},
	} {
		if _, _, err := f.auth.Login(ctx, in, testIP, "ua"); !errors.Is(err, ErrLoginFailed) {
			t.Errorf("%s = %v", name, err)
		}
	}
	targets := 0
	for _, row := range f.auditRows(t) {
		if row.Action != ActionLoginFailed || row.Result != models.ResultFailure || row.ActorType != models.ActorAnonymous || row.ActorUserID != nil {
			t.Errorf("failure row = %+v", row)
		}
		if row.TargetID != nil && *row.TargetID == user.ID {
			targets++
		}
	}
	if targets != 2 {
		t.Errorf("%d failures name the user, want 2", targets)
	}
	if n := strings.Count(f.authLogText(t), "WARN auth failure ip=192.0.2.10 kind=login"); n != 4 {
		t.Errorf("%d failure lines", n)
	}

	// A user who must change the password gets that state; a user with two
	// factors waits for the second one, and nothing is recorded yet.
	if _, err := f.db.Exec(`UPDATE users SET must_change_password = 1 WHERE id = ?`, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, sess, err := f.auth.Login(ctx, LoginInput{Email: set("user@example.test"), Password: set(testPassword)}, testIP, "ua"); err != nil || sess.State != models.SessionPasswordChangeRequired {
		t.Errorf("must change = %+v, %v", sess, err)
	}
	totp := f.addUser(t, "totp@example.test", models.RoleUser)
	if _, err := f.db.Exec(`UPDATE users SET totp_enabled = 1, totp_secret_enc = x'00' WHERE id = ?`, totp.ID); err != nil {
		t.Fatal(err)
	}
	f.clearAudit(t)
	if _, sess, err := f.auth.Login(ctx, LoginInput{Email: set("totp@example.test"), Password: set(testPassword)}, testIP, "ua"); err != nil || sess.State != models.SessionMFAPending {
		t.Errorf("two factors = %+v, %v", sess, err)
	}
	if stored, _ := models.GetUser(ctx, f.db, totp.ID); stored.LastLoginAt != nil || len(f.auditRows(t)) != 0 {
		t.Errorf("mfa_pending recorded a login: %v, %v", stored.LastLoginAt, f.actions(t))
	}

	// The failure that blocks the login ID records auth.account_locked.
	f.clearAudit(t)
	var locker netip.Addr
	for i := range 10 {
		ip := netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)})
		locker = ip
		if _, _, err := f.auth.Login(ctx, LoginInput{Email: set("user@example.test"), Password: set("wrong")}, ip, "ua"); !errors.Is(err, ErrLoginFailed) {
			t.Fatalf("failure %d = %v", i, err)
		}
	}
	rows = f.auditRows(t)
	if last := rows[len(rows)-1]; last.Action != ActionAccountLocked || last.ActorType != models.ActorAnonymous || *last.TargetID != user.ID ||
		*last.IP != locker.String() {
		t.Errorf("last row = %+v", last)
	}
	if _, _, err := f.auth.Login(ctx, LoginInput{Email: set("user@example.test"), Password: set(testPassword)}, netip.MustParseAddr("203.0.113.9"), "ua"); errCode(err) != CodeRateLimited {
		t.Errorf("blocked login ID = %v", err)
	}
}

func TestLogoutAndReauthAudit(t *testing.T) {
	ctx := context.Background()
	f := newAccountFixture(t)
	actor := f.session(t, f.admin)
	f.clearAudit(t)

	if err := f.reauth.Verify(ctx, actor, &Reauth{Password: testPassword}); err != nil {
		t.Fatalf("Verify = %v", err)
	}
	if err := f.reauth.Verify(ctx, actor, &Reauth{Password: "wrong"}); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("Verify wrong = %v", err)
	}
	key := f.apiKey(t, f.admin)
	if err := f.reauth.Require(ctx, key, &Reauth{Password: testPassword}); err != nil {
		t.Fatalf("Require of a key = %v", err)
	}
	recomputed := 0
	f.sessions.Recompute = func() { recomputed++ }
	if err := f.auth.Logout(ctx, actor); err != nil {
		t.Fatalf("Logout = %v", err)
	}
	if _, err := models.GetSession(ctx, f.db, actor.Session.ID); err == nil {
		t.Error("the session is still there")
	}
	if recomputed != 1 {
		t.Errorf("Logout asked the expiry timer to recompute %d times, want 1", recomputed)
	}
	rows := f.auditRows(t)
	if want := []string{ActionReauth, ActionReauthFailed, ActionReauth, ActionLogout}; !reflect.DeepEqual(f.actions(t), want) {
		t.Fatalf("actions = %v", f.actions(t))
	}
	if *rows[0].TargetID != actor.Session.ID || rows[1].Result != models.ResultFailure ||
		rows[2].ActorType != models.ActorAPIKey || *rows[2].APIKeyID != key.APIKey.ID || rows[2].TargetType != nil ||
		*rows[3].TargetID != actor.Session.ID {
		t.Errorf("rows = %+v", rows)
	}
}
