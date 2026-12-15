package models

import "context"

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
	ReauthAt            *int64
	IP                  *string
	UserAgent           *string
}

const sessionColumns = `id, user_id, token_hash, prev_token_hash, prev_token_valid_until, state,
	csrf_secret, created_at, rotated_at, last_seen_at, idle_expires_at, absolute_expires_at,
	reauth_at, ip, user_agent`

func scanSession(r rowScanner) (Session, error) {
	var s Session
	err := r.Scan(&s.ID, &s.UserID, &s.TokenHash, &s.PrevTokenHash, &s.PrevTokenValidUntil,
		&s.State, &s.CSRFSecret, &s.CreatedAt, &s.RotatedAt, &s.LastSeenAt, &s.IdleExpiresAt,
		&s.AbsoluteExpiresAt, &s.ReauthAt, &s.IP, &s.UserAgent)
	return s, err
}

// InsertSession adds s and sets s.ID.
func InsertSession(ctx context.Context, q Querier, s *Session) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO sessions (user_id, token_hash, prev_token_hash, prev_token_valid_until, state,
		     csrf_secret, created_at, rotated_at, last_seen_at, idle_expires_at, absolute_expires_at,
		     reauth_at, ip, user_agent)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.UserID, s.TokenHash, s.PrevTokenHash, s.PrevTokenValidUntil, s.State, s.CSRFSecret,
		s.CreatedAt, s.RotatedAt, s.LastSeenAt, s.IdleExpiresAt, s.AbsoluteExpiresAt,
		s.ReauthAt, s.IP, s.UserAgent)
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
