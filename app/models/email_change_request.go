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
