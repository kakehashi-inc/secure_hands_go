package models_test

import (
	"database/sql"
	"slices"
	"testing"

	"secure_hands/app/models"
)

// addSession adds a session of the user with the token hash hex64(n), the
// state, and lastSeen as its creation, rotation and last use, and returns
// it.
func addSession(t *testing.T, db *sql.DB, user int64, n int, state string, lastSeen int64) models.Session {
	t.Helper()
	s := models.Session{
		UserID: user, TokenHash: hex64(n), State: state, CSRFSecret: make([]byte, 32),
		CreatedAt: lastSeen, RotatedAt: lastSeen, LastSeenAt: lastSeen,
		IdleExpiresAt: lastSeen + 100, AbsoluteExpiresAt: lastSeen + 1000,
	}
	if err := models.InsertSession(ctx, db, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSessionTokens(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	s := addSession(t, db, u, 1, models.SessionActive, 10)

	// A rotation with a grace keeps the old token as the previous one.
	until := int64(70)
	if ok, err := models.RotateSessionToken(ctx, db, s.ID, hex64(1), hex64(2), &until, 10); err != nil || !ok {
		t.Fatalf("RotateSessionToken = %v, %v", ok, err)
	}
	for _, n := range []int{1, 2} {
		if got, err := models.GetSessionByAnyTokenHash(ctx, db, hex64(n)); err != nil || got.ID != s.ID {
			t.Errorf("GetSessionByAnyTokenHash(%d) = %+v, %v", n, got, err)
		}
	}
	got, _ := models.GetSession(ctx, db, s.ID)
	if got.TokenHash != hex64(2) || got.PrevTokenHash == nil || *got.PrevTokenHash != hex64(1) || *got.PrevTokenValidUntil != 70 {
		t.Errorf("after the rotation: %+v", got)
	}
	// A rotation from a token that is no longer current changes nothing.
	if ok, err := models.RotateSessionToken(ctx, db, s.ID, hex64(1), hex64(3), &until, 11); err != nil || ok {
		t.Errorf("stale RotateSessionToken = %v, %v", ok, err)
	}
	// A rotation without a grace drops the previous token.
	if ok, err := models.RotateSessionToken(ctx, db, s.ID, hex64(2), hex64(4), nil, 12); err != nil || !ok {
		t.Fatalf("RotateSessionToken without grace = %v, %v", ok, err)
	}
	if _, err := models.GetSessionByAnyTokenHash(ctx, db, hex64(2)); err != sql.ErrNoRows {
		t.Errorf("the replaced token is still found: %v", err)
	}

	// Completing a login replaces the token and sets every deadline.
	if err := models.SetSessionState(ctx, db, s.ID, models.SessionMFAPending); err != nil {
		t.Fatal(err)
	}
	if ok, err := models.CompleteSessionLogin(ctx, db, s.ID, hex64(4), hex64(5), models.SessionActive, 20, 900, 500); err != nil || !ok {
		t.Fatalf("CompleteSessionLogin = %v, %v", ok, err)
	}
	got, _ = models.GetSession(ctx, db, s.ID)
	if got.TokenHash != hex64(5) || got.PrevTokenHash != nil || got.State != models.SessionActive || got.RotatedAt != 20 ||
		got.LastSeenAt != 20 || *got.ReauthAt != 20 || got.IdleExpiresAt != 500 || got.AbsoluteExpiresAt != 500 {
		t.Errorf("after CompleteSessionLogin: %+v", got)
	}
	if ok, err := models.CompleteSessionLogin(ctx, db, s.ID, hex64(4), hex64(6), models.SessionActive, 21, 30, 40); err != nil || ok {
		t.Errorf("stale CompleteSessionLogin = %v, %v", ok, err)
	}

	// A touch never moves the idle deadline past the absolute one.
	if err := models.TouchSession(ctx, db, s.ID, 30, 130); err != nil {
		t.Fatal(err)
	}
	if err := models.SetSessionReauth(ctx, db, s.ID, 31); err != nil {
		t.Fatal(err)
	}
	got, _ = models.GetSession(ctx, db, s.ID)
	if got.LastSeenAt != 30 || got.IdleExpiresAt != 130 || *got.ReauthAt != 31 {
		t.Errorf("after TouchSession: %+v", got)
	}
	if err := models.TouchSession(ctx, db, s.ID, 40, 9000); err != nil {
		t.Fatal(err)
	}
	if got, _ = models.GetSession(ctx, db, s.ID); got.IdleExpiresAt != 500 {
		t.Errorf("idle deadline past the absolute one: %d", got.IdleExpiresAt)
	}

	user, _ := models.GetUser(ctx, db, u)
	newHash := "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA"
	if ok, err := models.ReplaceUserPasswordHash(ctx, db, u, user.PasswordHash, newHash); err != nil || !ok {
		t.Errorf("ReplaceUserPasswordHash = %v, %v", ok, err)
	}
	if ok, err := models.ReplaceUserPasswordHash(ctx, db, u, user.PasswordHash, newHash); err != nil || ok {
		t.Errorf("stale ReplaceUserPasswordHash = %v, %v", ok, err)
	}
	if got, _ := models.GetUser(ctx, db, u); got.PasswordHash != newHash || got.RowVersion != user.RowVersion {
		t.Errorf("after ReplaceUserPasswordHash: %q, row_version %d", got.PasswordHash, got.RowVersion)
	}

	if err := models.SetUserLastSeen(ctx, db, u, 40); err != nil {
		t.Fatal(err)
	}
	if user, _ := models.GetUser(ctx, db, u); user.LastSeenAt == nil || *user.LastSeenAt != 40 {
		t.Errorf("users.last_seen_at = %v", user.LastSeenAt)
	}
}

func TestSessionCaps(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	other := newUser(t, db, "o@example.test", models.RoleUser)
	var ids []int64
	for i := range 4 {
		ids = append(ids, addSession(t, db, u, 10+i, models.SessionActive, int64(100-i)).ID)
	}
	pending := addSession(t, db, u, 20, models.SessionMFAPending, 1)
	kept := addSession(t, db, other, 30, models.SessionActive, 1)

	// The least recently used sessions go first; mfa_pending is counted
	// apart.
	removed, err := models.TrimUserSessions(ctx, db, u, false, 2)
	if err != nil || !slices.Equal(sortedIDs(removed), sortedIDs(ids[2:])) {
		t.Errorf("TrimUserSessions = %v, %v, want %v", removed, err, ids[2:])
	}
	if removed, err := models.TrimUserSessions(ctx, db, u, true, 1); err != nil || len(removed) != 0 {
		t.Errorf("TrimUserSessions(mfa_pending, 1) = %v, %v", removed, err)
	}
	if removed, err := models.TrimUserSessions(ctx, db, u, true, 0); err != nil || !slices.Equal(removed, []int64{pending.ID}) {
		t.Errorf("TrimUserSessions(mfa_pending, 0) = %v, %v", removed, err)
	}

	removed, err = models.DeleteUserSessions(ctx, db, u, ids[0])
	if err != nil || !slices.Equal(removed, []int64{ids[1]}) {
		t.Errorf("DeleteUserSessions(except) = %v, %v", removed, err)
	}
	if removed, err = models.DeleteUserSessions(ctx, db, u, 0); err != nil || !slices.Equal(removed, []int64{ids[0]}) {
		t.Errorf("DeleteUserSessions = %v, %v", removed, err)
	}
	if _, err := models.GetSession(ctx, db, kept.ID); err != nil {
		t.Errorf("a session of another user was removed: %v", err)
	}
}

func TestClampSessionDeadlines(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	s := addSession(t, db, u, 1, models.SessionActive, 100) // idle 200, absolute 1100
	short := addSession(t, db, u, 2, models.SessionActive, 100)
	mustExec(t, db, `UPDATE sessions SET idle_expires_at = 120, absolute_expires_at = 130 WHERE id = ?`, short.ID)

	if err := models.ClampSessionDeadlines(ctx, db, 50, 400); err != nil {
		t.Fatal(err)
	}
	got, _ := models.GetSession(ctx, db, s.ID)
	if got.IdleExpiresAt != 150 || got.AbsoluteExpiresAt != 500 {
		t.Errorf("clamped: idle %d absolute %d, want 150 500", got.IdleExpiresAt, got.AbsoluteExpiresAt)
	}
	if got, _ = models.GetSession(ctx, db, short.ID); got.IdleExpiresAt != 120 || got.AbsoluteExpiresAt != 130 {
		t.Errorf("shorter deadlines moved: %+v", got)
	}
	// The absolute limit also caps the idle deadline.
	if err := models.ClampSessionDeadlines(ctx, db, 1000, 20); err != nil {
		t.Fatal(err)
	}
	if got, _ = models.GetSession(ctx, db, s.ID); got.IdleExpiresAt != 120 || got.AbsoluteExpiresAt != 120 {
		t.Errorf("clamped by the absolute limit: idle %d absolute %d, want 120 120", got.IdleExpiresAt, got.AbsoluteExpiresAt)
	}
}

// sortedIDs returns a sorted copy of ids.
func sortedIDs(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}
