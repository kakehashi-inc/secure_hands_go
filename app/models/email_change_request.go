package models

import "context"

// EmailChangeRequest is one row of email_change_requests: the e-mail address
// change of a user that waits for the confirmation code (at most one per
// user).
type EmailChangeRequest struct {
	UserID         int64
	NewEmail       string
	CodeMAC        string
	FailedAttempts int64
	ExpiresAt      int64
	CreatedAt      int64
}

// PutEmailChangeRequest stores r as the pending change of its user, replacing
// an earlier one.
func PutEmailChangeRequest(ctx context.Context, q Querier, r EmailChangeRequest) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO email_change_requests (user_id, new_email, code_mac, failed_attempts, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
		     new_email = excluded.new_email, code_mac = excluded.code_mac,
		     failed_attempts = excluded.failed_attempts, expires_at = excluded.expires_at,
		     created_at = excluded.created_at`,
		r.UserID, r.NewEmail, r.CodeMAC, r.FailedAttempts, r.ExpiresAt, r.CreatedAt)
	return err
}

// GetEmailChangeRequest returns the pending change of the user, or
// sql.ErrNoRows.
func GetEmailChangeRequest(ctx context.Context, q Querier, userID int64) (EmailChangeRequest, error) {
	var r EmailChangeRequest
	err := q.QueryRowContext(ctx,
		`SELECT user_id, new_email, code_mac, failed_attempts, expires_at, created_at
		   FROM email_change_requests WHERE user_id = ?`, userID).
		Scan(&r.UserID, &r.NewEmail, &r.CodeMAC, &r.FailedAttempts, &r.ExpiresAt, &r.CreatedAt)
	return r, err
}

// DeleteEmailChangeRequest removes the pending change of the user.
func DeleteEmailChangeRequest(ctx context.Context, q Querier, userID int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM email_change_requests WHERE user_id = ?`, userID)
	return err
}

// SetEmailChangeFailures stores failures as the count of wrong codes of the
// pending change of the user.
func SetEmailChangeFailures(ctx context.Context, q Querier, userID, failures int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE email_change_requests SET failed_attempts = ? WHERE user_id = ?`, failures, userID)
	return err
}

// NextEmailChangeExpiry returns the earliest expiry of the pending changes,
// or nil when there is none.
func NextEmailChangeExpiry(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q, `SELECT expires_at FROM email_change_requests ORDER BY expires_at LIMIT 1`)
}

// DeleteExpiredEmailChangeRequests removes at most limit pending changes,
// the earliest first, that expired at or before now, and returns how many
// it removed.
func DeleteExpiredEmailChangeRequests(ctx context.Context, q Querier, now int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`DELETE FROM email_change_requests WHERE user_id IN (
		     SELECT user_id FROM email_change_requests WHERE expires_at <= ? ORDER BY expires_at LIMIT ?)`, now, limit)
}

// DeleteEmailChangeRequestWithCode removes the pending change of the user
// when its code has codeMAC, leaving a newer request in place.
func DeleteEmailChangeRequestWithCode(ctx context.Context, q Querier, userID int64, codeMAC string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM email_change_requests WHERE user_id = ? AND code_mac = ?`, userID, codeMAC)
	return err
}
