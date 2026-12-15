package services

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

func TestParseReauthHeader(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	if r, err := ParseReauthHeader(enc(`{"password":"pw","totp_code":"123456"}`)); err != nil || r.Password != "pw" || r.TOTPCode != "123456" {
		t.Errorf("valid = %+v, %v", r, err)
	}
	if r, err := ParseReauthHeader(enc(`{"password":"p\u00e4ss"}`)); err != nil || r.Password != "p\u00e4ss" || r.TOTPCode != "" {
		t.Errorf("without a code = %+v, %v", r, err)
	}
	for name, value := range map[string]string{
		"empty":            "",
		"padded":           base64.URLEncoding.EncodeToString([]byte(`{"password":"p"}`)),
		"standard base64":  base64.RawStdEncoding.EncodeToString([]byte(`{"password":"??>"}`)),
		"not base64":       "{}",
		"unknown member":   enc(`{"password":"p","code":"1"}`),
		"duplicate member": enc(`{"password":"p","password":"q"}`),
		"number":           enc(`{"password":1}`),
		"invalid UTF-8":    enc("{\"password\":\"\xff\"}"),
		"not an object":    enc(`"p"`),
		"trailing data":    enc(`{"password":"p"} {}`),
		"too long":         enc(`{"password":"` + strings.Repeat("a", MaxReauthHeaderBytes) + `"}`),
	} {
		if _, err := ParseReauthHeader(value); !errors.Is(err, ErrBadReauth) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ErrBadReauth.Status() != 400 || ErrBadReauth.Code != CodeBadRequest {
		t.Errorf("ErrBadReauth = %d %s", ErrBadReauth.Status(), ErrBadReauth.Code)
	}
}

// reauthFixture is a Reauthenticator over a test database with cheap
// password hashing and the auth log in a data directory.
type reauthFixture struct {
	reauth *Reauthenticator
	clock  *testClock
	user   models.User
	authFn string // the path of auth.log
}

func newReauthFixture(t *testing.T) *reauthFixture {
	t.Helper()
	db, dir := openTestDB(t)
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	pool := security.NewPasswordPool(security.Argon2Params{Memory: 64, Time: 1, Threads: 1}, 1, time.Second)
	hash, err := pool.Hash(context.Background(), "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	files := modules.OpenLogFiles(dir, slog.DiscardHandler, modules.LogAuth)
	t.Cleanup(files.Close)
	log := NewAuthLog(files)
	limits := NewAuthLimits(loadSnapshot(t, db), log)
	limits.now = clock.now
	sessions := newTestSessions(t, db, clock)
	r := NewReauthenticator(sessions, limits, log)
	r.passwords = pool
	return &reauthFixture{
		reauth: r, clock: clock,
		user:   addTestUser(t, db, "owner@example.test", models.RoleUser, hash),
		authFn: filepath.Join(dir, "logs", "auth", "auth.log"),
	}
}

// authLog returns the content of auth.log.
func (f *reauthFixture) authLog(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.authFn)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestReauthSession(t *testing.T) {
	ctx := context.Background()
	f := newReauthFixture(t)
	r := f.reauth
	_, sess, _, err := r.sessions.Create(ctx, NewSession{UserID: f.user.ID, State: models.SessionActive})
	if err != nil {
		t.Fatal(err)
	}
	actor := &Actor{User: f.user, Session: &sess, IP: netip.MustParseAddr("192.0.2.1")}

	// The login covers the first ReauthValidity.
	if err := r.Require(ctx, actor, nil); err != nil {
		t.Errorf("Require right after the login = %v", err)
	}
	if err := r.Require(ctx, actor, &Reauth{Password: "correct horse"}); !errors.Is(err, ErrBadReauth) {
		t.Errorf("Require with a body reauth on a session = %v", err)
	}
	f.clock.t = f.clock.t.Add(ReauthValidity)
	if err := r.Require(ctx, actor, nil); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("Require after ReauthValidity = %v", err)
	}

	var results []ReauthResult
	r.OnResult = func(_ context.Context, res ReauthResult) { results = append(results, res) }
	if err := r.Verify(ctx, actor, &Reauth{Password: "wrong"}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("Verify with a wrong password = %v", err)
	}
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse"}); err != nil {
		t.Fatalf("Verify = %v", err)
	}
	if err := r.Require(ctx, actor, nil); err != nil {
		t.Errorf("Require after POST /auth/reauth = %v", err)
	}
	if len(results) != 2 || results[0].OK || !results[1].OK || results[1].Actor != actor {
		t.Errorf("results = %+v", results)
	}
	log := f.authLog(t)
	for _, want := range []string{
		" WARN auth failure ip=192.0.2.1 kind=reauth\n",
		" INFO auth success ip=192.0.2.1 kind=reauth user_id=" + strconv.FormatInt(f.user.ID, 10) + "\n",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("auth.log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "owner@") || strings.Contains(log, "horse") || strings.Contains(log, "wrong") {
		t.Errorf("auth.log holds the login ID or a password:\n%s", log)
	}
}

func TestReauthAPIKey(t *testing.T) {
	ctx := context.Background()
	f := newReauthFixture(t)
	r := f.reauth
	actor := &Actor{User: f.user, APIKey: &models.APIKey{ID: 1}, IP: netip.MustParseAddr("2001:db8::1")}

	if err := r.Require(ctx, actor, nil); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("Require without a reauth = %v", err)
	}
	if err := r.Require(ctx, actor, &Reauth{Password: "correct horse"}); err != nil {
		t.Errorf("Require with the body reauth = %v", err)
	}
	// Every request re-authenticates: an earlier success does not count.
	if err := r.Require(ctx, actor, nil); !errors.Is(err, ErrReauthRequired) {
		t.Errorf("Require again without a reauth = %v", err)
	}
	actor.HeaderReauth = &Reauth{Password: "correct horse"}
	if err := r.Require(ctx, actor, nil); err != nil {
		t.Errorf("Require with the header = %v", err)
	}
	actor.HeaderReauth = &Reauth{Password: "wrong"}
	if err := r.Require(ctx, actor, nil); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("Require with a wrong header = %v", err)
	}
	// Passwords that cannot be one count as wrong.
	if err := r.Verify(ctx, actor, &Reauth{Password: strings.Repeat("a", 2000)}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("Verify with an overlong password = %v", err)
	}

	// A user with two-factor authentication also needs the code.
	actor.User.TOTPEnabled = true
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse", TOTPCode: "123456"}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("Verify without a TOTP verifier = %v", err)
	}
	r.VerifyTOTP = func(_ context.Context, u *models.User, code string) (bool, error) {
		return u.ID == f.user.ID && code == "123456", nil
	}
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse"}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("Verify without the code = %v", err)
	}
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse", TOTPCode: "654321"}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("Verify with a wrong code = %v", err)
	}
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse", TOTPCode: "123456"}); err != nil {
		t.Errorf("Verify with the code = %v", err)
	}
}

func TestReauthLimit(t *testing.T) {
	ctx := context.Background()
	f := newReauthFixture(t)
	r := f.reauth
	var locked bool
	r.OnResult = func(_ context.Context, res ReauthResult) { locked = locked || res.Locked }
	actor := &Actor{User: f.user, APIKey: &models.APIKey{ID: 1}, IP: netip.MustParseAddr("192.0.2.9")}
	for i := range 10 {
		if err := r.Verify(ctx, actor, &Reauth{Password: "wrong"}); !errors.Is(err, ErrReauthFailed) {
			t.Fatalf("failure %d = %v", i+1, err)
		}
	}
	if !locked {
		t.Error("the tenth failure did not report the lock")
	}
	// Blocked: even the right password is refused before it is checked.
	err := r.Verify(ctx, actor, &Reauth{Password: "correct horse"})
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeRateLimited || se.RetryAfter != 15*60 {
		t.Fatalf("Verify while blocked = %v", err)
	}
	if log := f.authLog(t); !strings.Contains(log, " WARN rate limited ip=192.0.2.9 kind=login\n") {
		t.Errorf("auth.log lacks the rate limited line:\n%s", log)
	}
	f.clock.t = f.clock.t.Add(15 * time.Minute)
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse"}); err != nil {
		t.Errorf("Verify after the window = %v", err)
	}
}

func TestReauthBusy(t *testing.T) {
	ctx := context.Background()
	f := newReauthFixture(t)
	r := f.reauth
	r.passwords = security.NewPasswordPool(security.Argon2Params{Memory: 64, Time: 1, Threads: 1}, 1, 10*time.Millisecond)
	lease, err := r.passwords.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	actor := &Actor{User: f.user, APIKey: &models.APIKey{ID: 1}, IP: netip.MustParseAddr("192.0.2.1")}
	err = r.Verify(ctx, actor, &Reauth{Password: "correct horse"})
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeServerBusy || se.RetryAfter != security.PasswordBusyRetryAfter {
		t.Errorf("Verify with a full pool = %v", err)
	}
	if log := f.authLog(t); strings.Contains(log, "auth failure") {
		t.Errorf("a busy pool counted as a failure:\n%s", log)
	}
}

func TestReauthRehash(t *testing.T) {
	ctx := context.Background()
	f := newReauthFixture(t)
	r := f.reauth
	old := security.NewPasswordPool(security.Argon2Params{Memory: 64, Time: 2, Threads: 1}, 1, time.Second)
	oldHash, err := old.Hash(ctx, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.sessions.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, oldHash, f.user.ID); err != nil {
		t.Fatal(err)
	}
	actor := &Actor{User: f.user, APIKey: &models.APIKey{ID: 1}, IP: netip.MustParseAddr("192.0.2.1")}
	actor.User.PasswordHash = oldHash
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse"}); err != nil {
		t.Fatalf("Verify = %v", err)
	}
	u, err := models.GetUser(ctx, r.sessions.db, f.user.ID)
	if err != nil || u.PasswordHash == oldHash || !strings.HasPrefix(u.PasswordHash, "$argon2id$v=19$m=64,t=1,p=1$") || u.PasswordHash != actor.User.PasswordHash {
		t.Errorf("stored hash %q, actor %q, %v", u.PasswordHash, actor.User.PasswordHash, err)
	}
	// A wrong code leaves the old hash.
	actor.User.PasswordHash, actor.User.TOTPEnabled = oldHash, true
	if _, err := r.sessions.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, oldHash, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Verify(ctx, actor, &Reauth{Password: "correct horse", TOTPCode: "1"}); !errors.Is(err, ErrReauthFailed) {
		t.Errorf("Verify with a wrong code = %v", err)
	}
	if u, _ := models.GetUser(ctx, r.sessions.db, f.user.ID); u.PasswordHash != oldHash {
		t.Errorf("rehashed after a wrong code: %q", u.PasswordHash)
	}
}
