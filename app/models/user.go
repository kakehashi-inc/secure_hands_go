package models

import (
	"context"
	"errors"
)

// Roles of users.role.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Themes of users.theme.
const (
	ThemeAuto  = "auto"
	ThemeLight = "light"
	ThemeDark  = "dark"
)

// User is one row of users. The email is the login ID; rows are never
// physically deleted.
type User struct {
	ID                   int64
	Email                string
	DisplayName          string
	PasswordHash         string
	Role                 string
	Language             string
	Timezone             string
	Theme                string
	MustChangePassword   bool
	TOTPEnabled          bool
	TOTPSecretEnc        []byte
	TOTPLastStep         *int64
	TOTPPendingSecretEnc []byte
	TOTPPendingExpiresAt *int64
	QuotaBytes           *int64
	UploadLastValues     string // JSON object
	ListPreferences      string // JSON object
	PasswordChangedAt    *int64
	LastLoginAt          *int64
	LastSeenAt           *int64
	RowVersion           int64
	CreatedAt            int64
	UpdatedAt            int64
	DeletedAt            *int64
	AnonymizedAt         *int64
}

const userColumns = `id, email, display_name, password_hash, role, language, timezone, theme,
	must_change_password, totp_enabled, totp_secret_enc, totp_last_step,
	totp_pending_secret_enc, totp_pending_expires_at, quota_bytes, upload_last_values,
	list_preferences, password_changed_at, last_login_at, last_seen_at, row_version,
	created_at, updated_at, deleted_at, anonymized_at`

func scanUser(r rowScanner) (User, error) {
	var u User
	err := r.Scan(&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Language,
		&u.Timezone, &u.Theme, &u.MustChangePassword, &u.TOTPEnabled, &u.TOTPSecretEnc,
		&u.TOTPLastStep, &u.TOTPPendingSecretEnc, &u.TOTPPendingExpiresAt, &u.QuotaBytes,
		&u.UploadLastValues, &u.ListPreferences, &u.PasswordChangedAt, &u.LastLoginAt,
		&u.LastSeenAt, &u.RowVersion, &u.CreatedAt, &u.UpdatedAt, &u.DeletedAt, &u.AnonymizedAt)
	return u, err
}

// InsertUser adds u and sets u.ID and u.RowVersion. Empty Theme,
// UploadLastValues and ListPreferences take the column defaults.
func InsertUser(ctx context.Context, q Querier, u *User) error {
	if u.Theme == "" {
		u.Theme = ThemeAuto
	}
	if u.UploadLastValues == "" {
		u.UploadLastValues = "{}"
	}
	if u.ListPreferences == "" {
		u.ListPreferences = "{}"
	}
	id, err := insertRow(ctx, q,
		`INSERT INTO users (email, display_name, password_hash, role, language, timezone, theme,
		     must_change_password, totp_enabled, totp_secret_enc, totp_last_step,
		     totp_pending_secret_enc, totp_pending_expires_at, quota_bytes, upload_last_values,
		     list_preferences, password_changed_at, last_login_at, last_seen_at,
		     created_at, updated_at, deleted_at, anonymized_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Email, u.DisplayName, u.PasswordHash, u.Role, u.Language, u.Timezone, u.Theme,
		u.MustChangePassword, u.TOTPEnabled, u.TOTPSecretEnc, u.TOTPLastStep,
		u.TOTPPendingSecretEnc, u.TOTPPendingExpiresAt, u.QuotaBytes, u.UploadLastValues,
		u.ListPreferences, u.PasswordChangedAt, u.LastLoginAt, u.LastSeenAt,
		u.CreatedAt, u.UpdatedAt, u.DeletedAt, u.AnonymizedAt)
	if err != nil {
		return err
	}
	u.ID, u.RowVersion = id, 1
	return nil
}

// GetUser returns the user with id, deleted or not, or sql.ErrNoRows.
func GetUser(ctx context.Context, q Querier, id int64) (User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

// GetActiveUserByEmail returns the user that is not deleted and has the
// normalized address email, or sql.ErrNoRows.
func GetActiveUserByEmail(ctx context.Context, q Querier, email string) (User, error) {
	return scanUser(q.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE email = ? AND deleted_at IS NULL`, email))
}

// ListActiveUsers returns the users that are not deleted, ordered by id.
func ListActiveUsers(ctx context.Context, q Querier) ([]User, error) {
	return queryRows(ctx, q, scanUser,
		`SELECT `+userColumns+` FROM users WHERE deleted_at IS NULL ORDER BY id`)
}

// CountActiveAdmins returns the number of admins that are not deleted.
func CountActiveAdmins(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM users WHERE role = 'admin' AND deleted_at IS NULL`).Scan(&n)
	return n, err
}

// MarkUserDeleted sets deleted_at of the user to at. The schema triggers then
// remove the sessions, the group memberships, the link memberships and key
// shares, the pending reset and e-mail change, and revoke the API keys.
func MarkUserDeleted(ctx context.Context, q Querier, id, at int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE users SET deleted_at = ?, updated_at = ?, row_version = row_version + 1
		 WHERE id = ? AND deleted_at IS NULL`, at, at, id)
	return err
}

// SaveUser writes the columns that user operations change (email,
// display_name, password_hash, role, language, timezone, theme,
// must_change_password, quota_bytes, list_preferences and
// password_changed_at) of the user u that is not deleted, adds 1 to
// row_version and sets updated_at to at. It reports false, changing nothing,
// when the row is deleted or its row_version is no longer u.RowVersion; on
// success u.RowVersion and u.UpdatedAt hold the new values.
func SaveUser(ctx context.Context, q Querier, u *User, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE users SET email = ?, display_name = ?, password_hash = ?, role = ?, language = ?,
		     timezone = ?, theme = ?, must_change_password = ?, quota_bytes = ?, list_preferences = ?,
		     password_changed_at = ?, updated_at = ?, row_version = row_version + 1
		 WHERE id = ? AND row_version = ? AND deleted_at IS NULL`,
		u.Email, u.DisplayName, u.PasswordHash, u.Role, u.Language, u.Timezone, u.Theme,
		u.MustChangePassword, u.QuotaBytes, u.ListPreferences, u.PasswordChangedAt, at,
		u.ID, u.RowVersion)
	if err != nil || n != 1 {
		return false, err
	}
	u.RowVersion++
	u.UpdatedAt = at
	return true, nil
}

// UserFilter selects the users of ListUsers and CountUsers.
type UserFilter struct {
	// Deleted selects the deleted users only; otherwise only the users that
	// are not deleted.
	Deleted bool
	// Contains, when not empty, keeps the users whose email or display name
	// (with ASCII letters in lower case) contains it; it must be in lower
	// case.
	Contains string
}

// where returns the WHERE clause of f and its arguments.
func (f UserFilter) where() (string, []any) {
	clause := `deleted_at IS NULL`
	if f.Deleted {
		clause = `deleted_at IS NOT NULL`
	}
	if f.Contains == "" {
		return clause, nil
	}
	return clause + ` AND (instr(email, ?) > 0 OR instr(lower(display_name), ?) > 0)`, []any{f.Contains, f.Contains}
}

// ListUsers returns at most limit users selected by f whose id is greater
// than afterID, ordered by id.
func ListUsers(ctx context.Context, q Querier, f UserFilter, afterID int64, limit int) ([]User, error) {
	clause, args := f.where()
	args = append(args, afterID, limit)
	return queryRows(ctx, q, scanUser,
		`SELECT `+userColumns+` FROM users WHERE `+clause+` AND id > ? ORDER BY id LIMIT ?`, args...)
}

// CountUsers returns the number of users selected by f.
func CountUsers(ctx context.Context, q Querier, f UserFilter) (int64, error) {
	clause, args := f.where()
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE `+clause, args...).Scan(&n)
	return n, err
}

// SetUserLastLogin records at as the last completed login of the user.
func SetUserLastLogin(ctx context.Context, q Querier, id, at int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, at, id)
	return err
}

// SetUserLastSeen records at as the last use of the account by the user.
func SetUserLastSeen(ctx context.Context, q Querier, id, at int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET last_seen_at = ? WHERE id = ?`, at, id)
	return err
}

// ReplaceUserPasswordHash replaces the password hash of the user from
// oldHash to newHash (the same password hashed with other parameters)
// without counting it as a change of the user. It reports false, changing
// nothing, when the hash is no longer oldHash.
func ReplaceUserPasswordHash(ctx context.Context, q Querier, id int64, oldHash, newHash string) (bool, error) {
	n, err := execAffected(ctx, q, `UPDATE users SET password_hash = ? WHERE id = ? AND password_hash = ?`, newHash, id, oldHash)
	return n == 1, err
}

// SetUserTOTPPending stores secretEnc as the pending secret of the
// two-factor enrollment of the active user with id until expiresAt, without
// changing row_version. It reports false, changing nothing, when the user is
// deleted or already uses two-factor authentication.
func SetUserTOTPPending(ctx context.Context, q Querier, id int64, secretEnc []byte, expiresAt int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE users SET totp_pending_secret_enc = ?, totp_pending_expires_at = ?
		  WHERE id = ? AND deleted_at IS NULL AND totp_enabled = 0`, secretEnc, expiresAt, id)
	return n == 1, err
}

// EnableUserTOTP turns on two-factor authentication of the active user with
// id while its pending secret is still pendingEnc: secretEnc becomes the
// secret, lastStep the last accepted time step, the pending secret is
// removed, row_version grows by 1 and updated_at becomes at. It reports
// false, changing nothing, otherwise.
func EnableUserTOTP(ctx context.Context, q Querier, id int64, pendingEnc, secretEnc []byte, lastStep, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE users SET totp_enabled = 1, totp_secret_enc = ?, totp_last_step = ?,
		     totp_pending_secret_enc = NULL, totp_pending_expires_at = NULL,
		     updated_at = ?, row_version = row_version + 1
		  WHERE id = ? AND deleted_at IS NULL AND totp_enabled = 0 AND totp_pending_secret_enc = ?`,
		secretEnc, lastStep, at, id, pendingEnc)
	return n == 1, err
}

// ClearUserTOTP turns off two-factor authentication of the active user with
// id: the secret, the last accepted time step and any pending secret are
// removed, row_version grows by 1 and updated_at becomes at. It reports
// false, changing nothing, when the user is deleted or does not use
// two-factor authentication.
func ClearUserTOTP(ctx context.Context, q Querier, id, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE users SET totp_enabled = 0, totp_secret_enc = NULL, totp_last_step = NULL,
		     totp_pending_secret_enc = NULL, totp_pending_expires_at = NULL,
		     updated_at = ?, row_version = row_version + 1
		  WHERE id = ? AND deleted_at IS NULL AND totp_enabled = 1`, at, id)
	return n == 1, err
}

// ClearAllUserTOTPPending removes the pending secret of every user, without
// changing row_version, and returns how many it removed.
func ClearAllUserTOTPPending(ctx context.Context, q Querier) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE users SET totp_pending_secret_enc = NULL, totp_pending_expires_at = NULL
		  WHERE totp_pending_secret_enc IS NOT NULL`)
}

// ListActiveTOTPUserIDs returns the ids of the active users that use
// two-factor authentication, ordered by id.
func ListActiveTOTPUserIDs(ctx context.Context, q Querier) ([]int64, error) {
	return queryIDs(ctx, q, `SELECT id FROM users WHERE totp_enabled = 1 AND deleted_at IS NULL ORDER BY id`)
}

// UseUserTOTPStep records step as the last accepted time step of the user
// with id, who uses two-factor authentication, without changing
// row_version. It reports false, changing nothing, when step is not later
// than the last accepted one (the code was already used) or the user does
// not use two-factor authentication.
func UseUserTOTPStep(ctx context.Context, q Querier, id, step int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE users SET totp_last_step = ?
		  WHERE id = ? AND totp_enabled = 1 AND (totp_last_step IS NULL OR totp_last_step < ?)`, step, id, step)
	return n == 1, err
}

// ListUserEncryptedHeads returns the distinct first n bytes of the non-NULL
// totp_secret_enc and totp_pending_secret_enc values.
func ListUserEncryptedHeads(ctx context.Context, q Querier, n int) ([][]byte, error) {
	return queryRows(ctx, q, scanBytes,
		`SELECT substr(totp_secret_enc, 1, ?1) FROM users WHERE totp_secret_enc IS NOT NULL
		 UNION
		 SELECT substr(totp_pending_secret_enc, 1, ?1) FROM users WHERE totp_pending_secret_enc IS NOT NULL`, n)
}

// Columns of users that hold encrypted values.
const (
	UserTOTPSecretColumn        = "totp_secret_enc"
	UserTOTPPendingSecretColumn = "totp_pending_secret_enc"
)

// userEncryptedColumn checks that column is UserTOTPSecretColumn or
// UserTOTPPendingSecretColumn.
func userEncryptedColumn(column string) error {
	if column != UserTOTPSecretColumn && column != UserTOTPPendingSecretColumn {
		return errors.New("models: not an encrypted column of users: " + column)
	}
	return nil
}

// ListUserEncryptedNotOf returns, in id order, up to limit values of the
// encrypted column (UserTOTPSecretColumn or UserTOTPPendingSecretColumn)
// whose first 4 bytes (the key generation) are not head.
func ListUserEncryptedNotOf(ctx context.Context, q Querier, column string, head []byte, limit int) ([]SealedValue, error) {
	if err := userEncryptedColumn(column); err != nil {
		return nil, err
	}
	return queryRows(ctx, q, scanSealedValue,
		`SELECT id, `+column+` FROM users WHERE `+column+` IS NOT NULL AND substr(`+column+`, 1, 4) <> ?
		 ORDER BY id LIMIT ?`, head, limit)
}

// RewrapUserEncrypted replaces the value of the encrypted column of the
// user with id without changing row_version.
func RewrapUserEncrypted(ctx context.Context, q Querier, column string, id int64, value []byte) error {
	if err := userEncryptedColumn(column); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE users SET `+column+` = ? WHERE id = ?`, value, id)
	return err
}

// ListUsersByIDs returns the users among ids, deleted or not, ordered by id.
func ListUsersByIDs(ctx context.Context, q Querier, ids []int64) ([]User, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanUser,
		`SELECT `+userColumns+` FROM users WHERE id IN (SELECT value FROM json_each(?)) ORDER BY id`, int64sJSON(ids))
}

// SetUserUploadLastValues stores the values of the last upload of the user
// (a JSON object) without changing row_version.
func SetUserUploadLastValues(ctx context.Context, q Querier, id int64, values string) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET upload_last_values = ? WHERE id = ?`, values, id)
	return err
}

// ListActiveAdminIDs returns the ids of the administrators that are not
// deleted, ordered by id.
func ListActiveAdminIDs(ctx context.Context, q Querier) ([]int64, error) {
	return queryIDs(ctx, q, `SELECT id FROM users WHERE role = 'admin' AND deleted_at IS NULL ORDER BY id`)
}

// AnonymizeUser makes the deleted user id anonymous at at: the address
// becomes deleted-<id>@anonymized.invalid, the display name empty, and the
// secrets of two-factor authentication are removed. It reports whether the
// user was deleted and not yet anonymous.
func AnonymizeUser(ctx context.Context, q Querier, id, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE users SET email = 'deleted-' || id || '@anonymized.invalid', display_name = '', anonymized_at = ?,
		        totp_enabled = 0, totp_secret_enc = NULL, totp_last_step = NULL,
		        totp_pending_secret_enc = NULL, totp_pending_expires_at = NULL,
		        updated_at = ?, row_version = row_version + 1
		  WHERE id = ? AND deleted_at IS NOT NULL AND anonymized_at IS NULL`, at, at, id)
	return n == 1, err
}

// CountActiveUsers returns the number of users that are not deleted.
func CountActiveUsers(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}
