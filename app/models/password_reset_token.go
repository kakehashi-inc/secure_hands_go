package models

import (
	"context"
	"database/sql"
	"errors"
)

// PasswordResetToken is one row of password_reset_tokens: the pending
// password reset of a user (at most one per user). The token is stored as its
// SHA-256 only.
type PasswordResetToken struct {
	UserID         int64
	TokenHash      string
	FailedAttempts int64
	ExpiresAt      int64
	CreatedAt      int64
}

// PutPasswordResetToken stores t as the pending reset of its user, replacing
// an earlier one.
func PutPasswordResetToken(ctx context.Context, q Querier, t PasswordResetToken) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO password_reset_tokens (user_id, token_hash, failed_attempts, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
		     token_hash = excluded.token_hash, failed_attempts = excluded.failed_attempts,
		     expires_at = excluded.expires_at, created_at = excluded.created_at`,
		t.UserID, t.TokenHash, t.FailedAttempts, t.ExpiresAt, t.CreatedAt)
	return err
}

// GetPasswordResetTokenByHash returns the pending reset whose token has
// tokenHash, or sql.ErrNoRows.
func GetPasswordResetTokenByHash(ctx context.Context, q Querier, tokenHash string) (PasswordResetToken, error) {
	var t PasswordResetToken
	err := q.QueryRowContext(ctx,
		`SELECT user_id, token_hash, failed_attempts, expires_at, created_at
		   FROM password_reset_tokens WHERE token_hash = ?`, tokenHash).
		Scan(&t.UserID, &t.TokenHash, &t.FailedAttempts, &t.ExpiresAt, &t.CreatedAt)
	return t, err
}

// DeletePasswordResetToken removes the pending reset of the user and reports
// whether there was one.
func DeletePasswordResetToken(ctx context.Context, q Querier, userID int64) (bool, error) {
	n, err := execAffected(ctx, q, `DELETE FROM password_reset_tokens WHERE user_id = ?`, userID)
	return n == 1, err
}

// UsePasswordResetToken removes the pending reset of the user when its token
// has tokenHash and it expires after now, and reports whether it removed it;
// of two requests with the same token only one removes it.
func UsePasswordResetToken(ctx context.Context, q Querier, userID int64, tokenHash string, now int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`DELETE FROM password_reset_tokens WHERE user_id = ? AND token_hash = ? AND expires_at > ?`,
		userID, tokenHash, now)
	return n == 1, err
}

// AddPasswordResetFailure counts a wrong second factor on the pending reset
// whose token has tokenHash: the count rises by one, and the reset is
// removed when the count would reach maxFailures. Each step is one
// statement on the row of tokenHash, so failures counted at the same time
// are all counted and a reset with a new token keeps its own count. It
// returns the new count (maxFailures when removed), or 0 when there is no
// such reset.
func AddPasswordResetFailure(ctx context.Context, q Querier, tokenHash string, maxFailures int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`UPDATE password_reset_tokens SET failed_attempts = failed_attempts + 1
		  WHERE token_hash = ? AND failed_attempts < ? RETURNING failed_attempts`,
		tokenHash, maxFailures-1).Scan(&n)
	if !errors.Is(err, sql.ErrNoRows) {
		return n, err
	}
	removed, err := execAffected(ctx, q, `DELETE FROM password_reset_tokens WHERE token_hash = ?`, tokenHash)
	if err != nil || removed == 0 {
		return 0, err
	}
	return maxFailures, nil
}

// NextPasswordResetExpiry returns the earliest expiry of the pending resets,
// or nil when there is none.
func NextPasswordResetExpiry(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q, `SELECT expires_at FROM password_reset_tokens ORDER BY expires_at LIMIT 1`)
}

// DeleteExpiredPasswordResetTokens removes at most limit pending resets, the
// earliest first, that expired at or before now, and returns how many it
// removed.
func DeleteExpiredPasswordResetTokens(ctx context.Context, q Querier, now int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`DELETE FROM password_reset_tokens WHERE user_id IN (
		     SELECT user_id FROM password_reset_tokens WHERE expires_at <= ? ORDER BY expires_at LIMIT ?)`, now, limit)
}
