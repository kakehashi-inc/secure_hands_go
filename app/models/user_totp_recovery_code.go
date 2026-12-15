package models

import "context"

// UserTOTPRecoveryCode is one row of user_totp_recovery_codes: the SHA-256 of
// one normalized recovery code of a user.
type UserTOTPRecoveryCode struct {
	ID        int64
	UserID    int64
	CodeHash  string
	CreatedAt int64
	UsedAt    *int64
}

// InsertUserTOTPRecoveryCode adds c and sets c.ID.
func InsertUserTOTPRecoveryCode(ctx context.Context, q Querier, c *UserTOTPRecoveryCode) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO user_totp_recovery_codes (user_id, code_hash, created_at, used_at) VALUES (?, ?, ?, ?)`,
		c.UserID, c.CodeHash, c.CreatedAt, c.UsedAt)
	if err != nil {
		return err
	}
	c.ID = id
	return nil
}

// ListUserTOTPRecoveryCodes returns the recovery codes of the user ordered by
// id.
func ListUserTOTPRecoveryCodes(ctx context.Context, q Querier, userID int64) ([]UserTOTPRecoveryCode, error) {
	return queryRows(ctx, q, func(r rowScanner) (UserTOTPRecoveryCode, error) {
		var c UserTOTPRecoveryCode
		err := r.Scan(&c.ID, &c.UserID, &c.CodeHash, &c.CreatedAt, &c.UsedAt)
		return c, err
	}, `SELECT id, user_id, code_hash, created_at, used_at FROM user_totp_recovery_codes
	    WHERE user_id = ? ORDER BY id`, userID)
}

// UseUserTOTPRecoveryCode marks the unused code with codeHash of the user as
// used at at. It reports whether such a code existed.
func UseUserTOTPRecoveryCode(ctx context.Context, q Querier, userID int64, codeHash string, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE user_totp_recovery_codes SET used_at = ?
		 WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`, at, userID, codeHash)
	return n == 1, err
}

// DeleteUserTOTPRecoveryCodes removes every recovery code of the user.
func DeleteUserTOTPRecoveryCodes(ctx context.Context, q Querier, userID int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM user_totp_recovery_codes WHERE user_id = ?`, userID)
	return err
}
