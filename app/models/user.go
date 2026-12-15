package models

import "context"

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

// ListUserEncryptedHeads returns the distinct first n bytes of the non-NULL
// totp_secret_enc and totp_pending_secret_enc values.
func ListUserEncryptedHeads(ctx context.Context, q Querier, n int) ([][]byte, error) {
	return queryRows(ctx, q, scanBytes,
		`SELECT substr(totp_secret_enc, 1, ?1) FROM users WHERE totp_secret_enc IS NOT NULL
		 UNION
		 SELECT substr(totp_pending_secret_enc, 1, ?1) FROM users WHERE totp_pending_secret_enc IS NOT NULL`, n)
}
