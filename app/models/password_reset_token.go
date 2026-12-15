package models

import "context"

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

// DeletePasswordResetToken removes the pending reset of the user.
func DeletePasswordResetToken(ctx context.Context, q Querier, userID int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM password_reset_tokens WHERE user_id = ?`, userID)
	return err
}
