package models

import "context"

// Values of api_keys.created_via.
const (
	CreatedViaWeb = "web"
	CreatedViaAPI = "api"
	CreatedViaCLI = "cli"
)

// APIKey is one row of api_keys. The full key is kept only as its HMAC and,
// until the key is revoked or expires, encrypted in KeyEnc.
type APIKey struct {
	ID         int64
	UserID     int64
	Name       string
	KeyPrefix  string // "shk_" and 8 characters
	KeyMAC     string
	KeyEnc     []byte
	CreatedVia string
	ExpiresAt  int64
	LastUsedAt *int64
	RevokedAt  *int64
	RowVersion int64
	CreatedAt  int64
}

const apiKeyColumns = `id, user_id, name, key_prefix, key_mac, key_enc, created_via, expires_at,
	last_used_at, revoked_at, row_version, created_at`

func scanAPIKey(r rowScanner) (APIKey, error) {
	var k APIKey
	err := r.Scan(&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyMAC, &k.KeyEnc, &k.CreatedVia,
		&k.ExpiresAt, &k.LastUsedAt, &k.RevokedAt, &k.RowVersion, &k.CreatedAt)
	return k, err
}

// InsertAPIKey adds k and sets k.ID and k.RowVersion.
func InsertAPIKey(ctx context.Context, q Querier, k *APIKey) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO api_keys (user_id, name, key_prefix, key_mac, key_enc, created_via, expires_at,
		     last_used_at, revoked_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.UserID, k.Name, k.KeyPrefix, k.KeyMAC, k.KeyEnc, k.CreatedVia, k.ExpiresAt,
		k.LastUsedAt, k.RevokedAt, k.CreatedAt)
	if err != nil {
		return err
	}
	k.ID, k.RowVersion = id, 1
	return nil
}

// GetAPIKey returns the key with id, or sql.ErrNoRows.
func GetAPIKey(ctx context.Context, q Querier, id int64) (APIKey, error) {
	return scanAPIKey(q.QueryRowContext(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE id = ?`, id))
}

// GetAPIKeyByMAC returns the key whose full value has the HMAC keyMAC, or
// sql.ErrNoRows.
func GetAPIKeyByMAC(ctx context.Context, q Querier, keyMAC string) (APIKey, error) {
	return scanAPIKey(q.QueryRowContext(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE key_mac = ?`, keyMAC))
}

// ListUserAPIKeys returns the keys of the user ordered by id.
func ListUserAPIKeys(ctx context.Context, q Querier, userID int64) ([]APIKey, error) {
	return queryRows(ctx, q, scanAPIKey,
		`SELECT `+apiKeyColumns+` FROM api_keys WHERE user_id = ? ORDER BY id`, userID)
}

// DeleteAPIKey removes the key with id and its scopes.
func DeleteAPIKey(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	return err
}

// ListAPIKeyEncryptedHeads returns the distinct first n bytes of the non-NULL
// key_enc values.
func ListAPIKeyEncryptedHeads(ctx context.Context, q Querier, n int) ([][]byte, error) {
	return queryRows(ctx, q, scanBytes,
		`SELECT DISTINCT substr(key_enc, 1, ?) FROM api_keys WHERE key_enc IS NOT NULL`, n)
}
