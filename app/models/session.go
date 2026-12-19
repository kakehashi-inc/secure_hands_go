package models

import (
	"context"
	"database/sql"
	"errors"
)

// States of sessions.state.
const (
	SessionMFAPending             = "mfa_pending"
	SessionTOTPEnrollmentRequired = "totp_enrollment_required"
	SessionPasswordChangeRequired = "password_change_required"
	SessionActive                 = "active"
)

// Session is one row of sessions: a browser login. Tokens are stored as
// their SHA-256 only.
type Session struct {
	ID                  int64
	UserID              int64
	TokenHash           string
	PrevTokenHash       *string
	PrevTokenValidUntil *int64
	State               string
	CSRFSecret          []byte // 32 bytes
	CreatedAt           int64
	RotatedAt           int64
	LastSeenAt          int64
	IdleExpiresAt       int64
	AbsoluteExpiresAt   int64
	// Persistent marks a login that the browser keeps after it is closed.
	Persistent bool
	ReauthAt   *int64
	// FailedAttempts counts the tries of a second factor taken by a session
	// waiting for its second factor.
	FailedAttempts int64
	IP             *string
	UserAgent      *string
}

const sessionColumns = `id, user_id, token_hash, prev_token_hash, prev_token_valid_until, state,
	csrf_secret, created_at, rotated_at, last_seen_at, idle_expires_at, absolute_expires_at,
	persistent, reauth_at, failed_attempts, ip, user_agent`

func scanSession(r rowScanner) (Session, error) {
	var s Session
	err := r.Scan(&s.ID, &s.UserID, &s.TokenHash, &s.PrevTokenHash, &s.PrevTokenValidUntil,
		&s.State, &s.CSRFSecret, &s.CreatedAt, &s.RotatedAt, &s.LastSeenAt, &s.IdleExpiresAt,
		&s.AbsoluteExpiresAt, &s.Persistent, &s.ReauthAt, &s.FailedAttempts, &s.IP, &s.UserAgent)
	return s, err
}

// InsertSession adds s and sets s.ID.
func InsertSession(ctx context.Context, q Querier, s *Session) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO sessions (user_id, token_hash, prev_token_hash, prev_token_valid_until, state,
		     csrf_secret, created_at, rotated_at, last_seen_at, idle_expires_at, absolute_expires_at,
		     persistent, reauth_at, ip, user_agent)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.UserID, s.TokenHash, s.PrevTokenHash, s.PrevTokenValidUntil, s.State, s.CSRFSecret,
		s.CreatedAt, s.RotatedAt, s.LastSeenAt, s.IdleExpiresAt, s.AbsoluteExpiresAt,
		s.Persistent, s.ReauthAt, s.IP, s.UserAgent)
	if err != nil {
		return err
	}
	s.ID = id
	return nil
}

// GetSession returns the session with id, or sql.ErrNoRows.
func GetSession(ctx context.Context, q Querier, id int64) (Session, error) {
	return scanSession(q.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
}

// GetSessionByTokenHash returns the session whose current token has
// tokenHash, or sql.ErrNoRows.
func GetSessionByTokenHash(ctx context.Context, q Querier, tokenHash string) (Session, error) {
	return scanSession(q.QueryRowContext(ctx,
		`SELECT `+sessionColumns+` FROM sessions WHERE token_hash = ?`, tokenHash))
}

// GetSessionByAnyTokenHash returns the session whose current or previous
// token has tokenHash, or sql.ErrNoRows.
func GetSessionByAnyTokenHash(ctx context.Context, q Querier, tokenHash string) (Session, error) {
	return scanSession(q.QueryRowContext(ctx,
		`SELECT `+sessionColumns+` FROM sessions WHERE token_hash = ? OR prev_token_hash = ?`, tokenHash, tokenHash))
}

// TouchSession records a use of the session at lastSeen and moves its idle
// deadline to idleExpires, but not past its absolute deadline.
func TouchSession(ctx context.Context, q Querier, id, lastSeen, idleExpires int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE sessions SET last_seen_at = ?, idle_expires_at = min(?, absolute_expires_at) WHERE id = ?`,
		lastSeen, idleExpires, id)
	return err
}

// RotateSessionToken replaces the token of the session from oldHash to
// newHash at rotatedAt. The old token stays valid as the previous token
// until prevValidUntil, or not at all when prevValidUntil is nil. It
// reports false, changing nothing, when the current token of the session
// is no longer oldHash.
func RotateSessionToken(ctx context.Context, q Querier, id int64, oldHash, newHash string, prevValidUntil *int64, rotatedAt int64) (bool, error) {
	var prevHash *string
	if prevValidUntil != nil {
		prevHash = &oldHash
	}
	n, err := execAffected(ctx, q,
		`UPDATE sessions SET token_hash = ?, prev_token_hash = ?, prev_token_valid_until = ?, rotated_at = ?
		 WHERE id = ? AND token_hash = ?`,
		newHash, prevHash, prevValidUntil, rotatedAt, id, oldHash)
	return n == 1, err
}

// CompleteSessionLogin replaces the token of the session, which waits for
// its second factor, from oldHash to newHash without keeping the old one,
// clears its failed attempts, and sets its state, its use, its
// re-authentication and its deadlines as of a login completed at now. It
// reports false, changing nothing, when the current token of the session
// is no longer oldHash or the session does not wait for a second factor.
func CompleteSessionLogin(ctx context.Context, q Querier, id int64, oldHash, newHash, state string, now, idleExpires, absoluteExpires int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE sessions SET token_hash = ?, prev_token_hash = NULL, prev_token_valid_until = NULL, state = ?,
		     rotated_at = ?, last_seen_at = ?, reauth_at = ?, idle_expires_at = ?, absolute_expires_at = ?,
		     failed_attempts = 0
		 WHERE id = ? AND token_hash = ? AND state = 'mfa_pending'`,
		newHash, state, now, now, now, min(idleExpires, absoluteExpires), absoluteExpires, id, oldHash)
	return n == 1, err
}

// SetSessionState sets the state of the session.
func SetSessionState(ctx context.Context, q Querier, id int64, state string) error {
	_, err := q.ExecContext(ctx, `UPDATE sessions SET state = ? WHERE id = ?`, state, id)
	return err
}

// TakeSessionAttempt takes, before a second factor of the session with id
// is checked, one of the maxAttempts tries of the session, which waits for
// its second factor, and returns the number of the try (1 to
// maxAttempts). Tries taken at the same time get different numbers. It
// returns 0, changing nothing, when there is no such session or its tries
// are all taken. Completing the login clears the tries.
func TakeSessionAttempt(ctx context.Context, q Querier, id, maxAttempts int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`UPDATE sessions SET failed_attempts = failed_attempts + 1
		  WHERE id = ? AND state = 'mfa_pending' AND failed_attempts < ? RETURNING failed_attempts`,
		id, maxAttempts).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// DeletePendingSession removes the session with id when it still waits for
// its second factor and reports whether it did.
func DeletePendingSession(ctx context.Context, q Querier, id int64) (bool, error) {
	n, err := execAffected(ctx, q, `DELETE FROM sessions WHERE id = ? AND state = 'mfa_pending'`, id)
	return n == 1, err
}

// SetSessionReauth records a re-authentication of the session at at.
func SetSessionReauth(ctx context.Context, q Querier, id, at int64) error {
	_, err := q.ExecContext(ctx, `UPDATE sessions SET reauth_at = ? WHERE id = ?`, at, id)
	return err
}

// DeleteUserSessions removes the sessions of the user except the one with
// exceptID (0 removes all) and returns the ids it removed.
func DeleteUserSessions(ctx context.Context, q Querier, userID, exceptID int64) ([]int64, error) {
	return queryIDs(ctx, q, `DELETE FROM sessions WHERE user_id = ? AND id <> ? RETURNING id`, userID, exceptID)
}

// DeleteAllSessions removes the sessions of every user and returns their
// ids.
func DeleteAllSessions(ctx context.Context, q Querier) ([]int64, error) {
	return queryIDs(ctx, q, `DELETE FROM sessions RETURNING id`)
}

// TrimUserSessions removes the least recently used sessions of the user so
// that at most keep remain, counting only the sessions in the state
// mfa_pending when mfaPending is set and only the others otherwise. It
// returns the ids it removed.
func TrimUserSessions(ctx context.Context, q Querier, userID int64, mfaPending bool, keep int) ([]int64, error) {
	cmp := "<>"
	if mfaPending {
		cmp = "="
	}
	return queryIDs(ctx, q,
		`DELETE FROM sessions WHERE id IN (
		     SELECT id FROM sessions WHERE user_id = ? AND state `+cmp+` ?
		     ORDER BY last_seen_at DESC, id DESC LIMIT -1 OFFSET ?)
		 RETURNING id`,
		userID, SessionMFAPending, keep)
}

// ClampSessionDeadlines moves the deadlines of every session that are later
// than its creation plus absoluteSeconds, or than its last use plus
// idleSeconds, back to those times.
func ClampSessionDeadlines(ctx context.Context, q Querier, idleSeconds, absoluteSeconds int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE sessions SET
		     absolute_expires_at = min(absolute_expires_at, created_at + ?1),
		     idle_expires_at = min(idle_expires_at, last_seen_at + ?2, absolute_expires_at, created_at + ?1)
		 WHERE absolute_expires_at > created_at + ?1 OR idle_expires_at > last_seen_at + ?2`,
		absoluteSeconds, idleSeconds)
	return err
}

// ListUserSessions returns the sessions of the user ordered by id.
func ListUserSessions(ctx context.Context, q Querier, userID int64) ([]Session, error) {
	return queryRows(ctx, q, scanSession,
		`SELECT `+sessionColumns+` FROM sessions WHERE user_id = ? ORDER BY id`, userID)
}

// DeleteSession removes the session with id.
func DeleteSession(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	return err
}

// DeleteUserSession removes the session with id when it belongs to the user
// and reports whether it did.
func DeleteUserSession(ctx context.Context, q Querier, userID, id int64) (bool, error) {
	n, err := execAffected(ctx, q, `DELETE FROM sessions WHERE id = ? AND user_id = ?`, id, userID)
	return n == 1, err
}

// NextSessionExpiry returns the earliest idle_expires_at of the sessions, or
// nil when there are none.
func NextSessionExpiry(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q, `SELECT idle_expires_at FROM sessions ORDER BY idle_expires_at LIMIT 1`)
}

// DeleteExpiredSessions removes at most limit sessions, the earliest first,
// whose idle deadline (never later than the absolute one) is at or before
// now, and returns their ids.
func DeleteExpiredSessions(ctx context.Context, q Querier, now int64, limit int) ([]int64, error) {
	return queryIDs(ctx, q,
		`DELETE FROM sessions WHERE id IN (
		     SELECT id FROM sessions WHERE idle_expires_at <= ? ORDER BY idle_expires_at LIMIT ?)
		 RETURNING id`, now, limit)
}

// AnonymizeSessionIPs removes the IP and the User-Agent of every session
// that has an IP (truncate false), or replaces the full IPs by the truncated
// network (truncate true), and returns how many sessions it changed.
func AnonymizeSessionIPs(ctx context.Context, q Querier, truncate bool) (int64, error) {
	if truncate {
		return execAffected(ctx, q, `UPDATE sessions SET ip = sh_ip_truncate(ip)
		  WHERE ip IS NOT NULL AND instr(ip, '/') = 0`)
	}
	return execAffected(ctx, q, `UPDATE sessions SET ip = NULL, user_agent = NULL
	  WHERE ip IS NOT NULL OR user_agent IS NOT NULL`)
}
