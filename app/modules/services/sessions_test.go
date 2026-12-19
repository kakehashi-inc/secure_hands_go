package services

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// testClock is a settable clock for the services under test.
type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

// testHash is a password hash of the right form that no password matches.
const testHash = "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA"

// addTestUser adds a user with the role and the password hash and returns
// it.
func addTestUser(t *testing.T, db *sql.DB, email, role, passwordHash string) models.User {
	t.Helper()
	u := models.User{
		Email: email, DisplayName: email, PasswordHash: passwordHash, Role: role,
		Language: "en", Timezone: "UTC", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUser(context.Background(), db, &u); err != nil {
		t.Fatal(err)
	}
	return u
}

// newTestSessions returns the sessions of db on clock with a new keyring.
func newTestSessions(t *testing.T, db *sql.DB, clock *testClock) *Sessions {
	t.Helper()
	k, err := encryption.Generate(clock.t)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSessions(db, k, loadSnapshot(t, db))
	if err != nil {
		t.Fatal(err)
	}
	s.now = clock.now
	return s
}

func TestSessionCreateAndLookup(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	ip := netip.MustParseAddr("192.0.2.7")

	token, sess, evicted, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive, Persistent: true, IP: ip, UserAgent: strings.Repeat("a", 600)})
	if err != nil || len(evicted) != 0 {
		t.Fatalf("Create = %v, %v", evicted, err)
	}
	if !security.ValidPrefixedToken(security.SessionTokenPrefix, token) || sess.TokenHash != security.TokenHash(token) {
		t.Errorf("token %q, hash %q", token, sess.TokenHash)
	}
	now := clock.t.Unix()
	if sess.IdleExpiresAt != now+168*3600 || sess.AbsoluteExpiresAt != now+720*3600 || sess.ReauthAt == nil || *sess.ReauthAt != now {
		t.Errorf("deadlines of an active session: %+v", sess)
	}
	if *sess.IP != "192.0.2.7" || len(*sess.UserAgent) != 512 || len(sess.CSRFSecret) != 32 {
		t.Errorf("recorded: ip %q, user agent %d, csrf secret %d", *sess.IP, len(*sess.UserAgent), len(sess.CSRFSecret))
	}
	auth, err := s.Lookup(ctx, token)
	if err != nil || auth.Session.ID != sess.ID || auth.User.ID != u.ID || auth.Previous {
		t.Errorf("Lookup = %+v, %v", auth, err)
	}

	for name, bad := range map[string]string{
		"empty":       "",
		"wrong form":  "shs_short",
		"other kind":  "shp_" + token[4:],
		"unknown":     "shs_" + strings.Repeat("A", 43),
		"upper case":  strings.ToUpper(token),
		"with spaces": " " + token,
	} {
		if _, err := s.Lookup(ctx, bad); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("Lookup(%s) = %v", name, err)
		}
	}

	// The idle and the absolute deadlines end the session.
	clock.t = time.Unix(sess.IdleExpiresAt, 0)
	if _, err := s.Lookup(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Lookup after the idle deadline = %v", err)
	}
	clock.t = time.Unix(now+10, 0)
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET absolute_expires_at = ?, idle_expires_at = ? WHERE id = ?`, now+10, now+10, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Lookup at the absolute deadline = %v", err)
	}

	// A deleted user has no sessions.
	clock.t = time.Unix(now, 0)
	token2, _, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive, IP: ip})
	if err != nil {
		t.Fatal(err)
	}
	if err := models.MarkUserDeleted(ctx, db, u.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, token2); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Lookup of a deleted user = %v", err)
	}
}

func TestSessionIPModes(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	for mode, want := range map[string]string{settings.IPModeTruncated: "2001:db8:1::/48", settings.IPModeNone: ""} {
		if err := models.SetSetting(ctx, db, settings.LogsIPMode, mode); err != nil {
			t.Fatal(err)
		}
		_, sess, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive,
			IP: netip.MustParseAddr("2001:db8:1:2::5"), UserAgent: "agent"})
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case want == "" && (sess.IP != nil || sess.UserAgent != nil):
			t.Errorf("%s: ip %v, user agent %v", mode, sess.IP, sess.UserAgent)
		case want != "" && (sess.IP == nil || *sess.IP != want || *sess.UserAgent != "agent"):
			t.Errorf("%s: ip %v", mode, sess.IP)
		}
	}
}

func TestSessionCaps(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	create := func(state string) (models.Session, []int64) {
		t.Helper()
		clock.t = clock.t.Add(time.Second)
		_, sess, evicted, err := s.Create(ctx, NewSession{UserID: u.ID, State: state})
		if err != nil {
			t.Fatal(err)
		}
		return sess, evicted
	}

	first, _ := create(models.SessionActive)
	for range MaxUserSessions - 1 {
		if _, evicted := create(models.SessionActive); len(evicted) != 0 {
			t.Fatalf("evicted %v below the cap", evicted)
		}
	}
	// Sessions waiting for the second factor neither count nor push out.
	var pending []models.Session
	for range MaxUserMFAPendingSessions {
		sess, evicted := create(models.SessionMFAPending)
		if len(evicted) != 0 {
			t.Fatalf("an mfa_pending session evicted %v", evicted)
		}
		if sess.ReauthAt != nil || sess.AbsoluteExpiresAt-sess.CreatedAt != 300 || sess.IdleExpiresAt != sess.AbsoluteExpiresAt {
			t.Errorf("mfa_pending session: %+v", sess)
		}
		pending = append(pending, sess)
	}
	if _, evicted := create(models.SessionMFAPending); len(evicted) != 1 || evicted[0] != pending[0].ID {
		t.Errorf("sixth mfa_pending evicted %v, want the oldest %d", evicted, pending[0].ID)
	}
	if _, evicted := create(models.SessionActive); len(evicted) != 1 || evicted[0] != first.ID {
		t.Errorf("51st session evicted %v, want the least recently used %d", evicted, first.ID)
	}

	// Completing a login applies the cap to the session that leaves
	// mfa_pending.
	if _, evicted, err := s.CompleteLogin(ctx, &pending[1], models.SessionActive); err != nil || len(evicted) != 1 {
		t.Errorf("CompleteLogin evicted %v, %v", evicted, err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE user_id = ? AND state <> 'mfa_pending'`, u.ID).Scan(&n); err != nil || n != MaxUserSessions {
		t.Errorf("sessions after CompleteLogin = %d, %v", n, err)
	}
}

func TestSessionTouchAndRotation(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	start := time.Unix(1_000_000, 0)
	clock := &testClock{t: start}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	token, sess, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive, Persistent: true})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(token string) SessionAuth {
		t.Helper()
		auth, err := s.Lookup(ctx, token)
		if err != nil {
			t.Fatalf("Lookup = %v", err)
		}
		return auth
	}

	// Within the touch interval nothing is written.
	clock.t = start.Add(SessionTouchInterval - time.Second)
	auth := lookup(token)
	if newToken, err := s.Touch(ctx, &auth); err != nil || newToken != "" {
		t.Errorf("Touch = %q, %v", newToken, err)
	}
	if got := lookup(token); got.Session.LastSeenAt != sess.LastSeenAt {
		t.Errorf("touched within the interval: %d", got.Session.LastSeenAt)
	}

	// After it, the last use and the idle deadline move.
	clock.t = start.Add(SessionTouchInterval)
	auth = lookup(token)
	if _, err := s.Touch(ctx, &auth); err != nil {
		t.Fatal(err)
	}
	got := lookup(token)
	if got.Session.LastSeenAt != clock.t.Unix() || got.Session.IdleExpiresAt != clock.t.Unix()+168*3600 {
		t.Errorf("after the touch: %+v", got.Session)
	}
	if user, _ := models.GetUser(ctx, db, u.ID); user.LastSeenAt == nil || *user.LastSeenAt != clock.t.Unix() {
		t.Errorf("users.last_seen_at = %v", user.LastSeenAt)
	}

	// After SessionRotateAfter the token is replaced; the old one works for
	// SessionPrevTokenGrace and never rotates again.
	clock.t = start.Add(SessionRotateAfter)
	auth = lookup(token)
	csrf := s.CSRFToken(&auth.Session)
	newToken, err := s.Touch(ctx, &auth)
	if err != nil || newToken == "" || newToken == token {
		t.Fatalf("rotation = %q, %v", newToken, err)
	}
	if got := lookup(newToken); got.Previous || got.Session.RotatedAt != clock.t.Unix() {
		t.Errorf("new token: %+v", got)
	}
	old := lookup(token)
	if !old.Previous {
		t.Error("the old token is not marked as previous")
	}
	clock.t = clock.t.Add(SessionPrevTokenGrace - time.Second)
	old = lookup(token)
	if again, err := s.Touch(ctx, &old); err != nil || again != "" {
		t.Errorf("Touch with the previous token = %q, %v", again, err)
	}
	if s.CSRFToken(&old.Session) != csrf {
		t.Error("the CSRF token changed with the rotation")
	}
	clock.t = clock.t.Add(time.Second)
	if _, err := s.Lookup(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("previous token after the grace = %v", err)
	}

	// A second request that rotates from the same token loses the race.
	stale := lookup(newToken)
	clock.t = clock.t.Add(SessionRotateAfter)
	first := stale
	if tok, err := s.Touch(ctx, &first); err != nil || tok == "" {
		t.Fatalf("first rotation = %q, %v", tok, err)
	}
	if tok, err := s.Touch(ctx, &stale); err != nil || tok != "" {
		t.Errorf("second rotation = %q, %v", tok, err)
	}
}

func TestSessionLoginAndRotate(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	start := time.Unix(1_000_000, 0)
	clock := &testClock{t: start}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	token, sess, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionMFAPending, Persistent: true})
	if err != nil {
		t.Fatal(err)
	}

	clock.t = start.Add(time.Minute)
	newToken, _, err := s.CompleteLogin(ctx, &sess, models.SessionActive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("the token of the first step still works: %v", err)
	}
	auth, err := s.Lookup(ctx, newToken)
	now := clock.t.Unix()
	if err != nil || auth.Session.State != models.SessionActive || *auth.Session.ReauthAt != now ||
		auth.Session.AbsoluteExpiresAt != now+720*3600 || auth.Session.IdleExpiresAt != now+168*3600 {
		t.Errorf("after CompleteLogin: %+v, %v", auth.Session, err)
	}
	if !reflect.DeepEqual(auth.Session, sess) {
		t.Errorf("the session in memory differs from the row:\n%+v\n%+v", sess, auth.Session)
	}
	stale := sess
	stale.TokenHash = security.TokenHash(token)
	if _, _, err := s.CompleteLogin(ctx, &stale, models.SessionActive); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("CompleteLogin with a replaced token = %v", err)
	}

	// A change of the own password replaces the token at once.
	rotated, err := s.Rotate(ctx, db, &sess, models.SessionActive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, newToken); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("the token before the password change still works: %v", err)
	}
	if auth, err := s.Lookup(ctx, rotated); err != nil || !reflect.DeepEqual(auth.Session, sess) {
		t.Errorf("Lookup after Rotate = %+v, %v", auth.Session, err)
	}
	if _, err := s.Rotate(ctx, db, &stale, models.SessionActive); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Rotate with a replaced token = %v", err)
	}
}

// A session that is not persistent ends after TransientSessionIdle without
// use, or after a shorter idle lifetime of the settings.
func TestTransientSession(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	start := time.Unix(1_000_000, 0)
	clock := &testClock{t: start}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	expectDeadlines := func(name string, id, idle int64) {
		t.Helper()
		got, err := models.GetSession(ctx, db, id)
		if now := clock.t.Unix(); err != nil || got.Persistent || got.IdleExpiresAt != now+idle*3600 {
			t.Errorf("%s: %+v, %v; want an idle deadline in %d hours", name, got, err, idle)
		}
	}

	token, sess, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive})
	if err != nil {
		t.Fatal(err)
	}
	expectDeadlines("created", sess.ID, 12)
	if sess.AbsoluteExpiresAt != start.Unix()+720*3600 {
		t.Errorf("absolute deadline = %d", sess.AbsoluteExpiresAt)
	}

	clock.t = start.Add(SessionTouchInterval)
	auth, err := s.Lookup(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Touch(ctx, &auth); err != nil {
		t.Fatal(err)
	}
	expectDeadlines("used", sess.ID, 12)
	clock.t = clock.t.Add(TransientSessionIdle)
	if _, err := s.Lookup(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Lookup after TransientSessionIdle = %v", err)
	}

	_, pending, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionMFAPending})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CompleteLogin(ctx, &pending, models.SessionActive); err != nil {
		t.Fatal(err)
	}
	expectDeadlines("second factor", pending.ID, 12)

	if err := models.SetSetting(ctx, db, settings.SecuritySessionIdleHours, "2"); err != nil {
		t.Fatal(err)
	}
	s.snapshot = loadSnapshot(t, db)
	_, short, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive})
	if err != nil {
		t.Fatal(err)
	}
	expectDeadlines("shorter setting", short.ID, 2)
}

func TestSessionCSRFAndReauth(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	start := time.Unix(1_000_000, 0)
	clock := &testClock{t: start}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	_, a, _, _ := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive})
	_, b, _, _ := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionMFAPending})

	ta, tb := s.CSRFToken(&a), s.CSRFToken(&b)
	if len(ta) != 43 || ta == tb || !s.VerifyCSRF(&a, ta) || s.VerifyCSRF(&a, tb) || s.VerifyCSRF(&a, "") || s.VerifyCSRF(&a, ta[:42]) {
		t.Errorf("CSRF tokens %q %q", ta, tb)
	}
	// Another keyring gives other tokens.
	other := newTestSessions(t, db, clock)
	if other.VerifyCSRF(&a, ta) {
		t.Error("a CSRF token verified under another key")
	}

	if !s.ReauthValid(&a) || s.ReauthValid(&b) {
		t.Error("ReauthValid right after the login")
	}
	clock.t = start.Add(ReauthValidity)
	if s.ReauthValid(&a) {
		t.Error("re-authentication valid after ReauthValidity")
	}
	if err := s.MarkReauth(ctx, &a); err != nil || !s.ReauthValid(&a) {
		t.Errorf("MarkReauth = %v", err)
	}
	if got, _ := models.GetSession(ctx, db, a.ID); *got.ReauthAt != clock.t.Unix() {
		t.Errorf("reauth_at = %d", *got.ReauthAt)
	}
}
