package models

import (
	"context"
	"strings"
)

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

// NextAPIKeyExpiry returns the earliest expires_at of the keys that still
// hold their encrypted value, or nil when there are none.
func NextAPIKeyExpiry(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q,
		`SELECT expires_at FROM api_keys WHERE key_enc IS NOT NULL ORDER BY expires_at LIMIT 1`)
}

// ClearExpiredAPIKeys drops the encrypted value of at most limit keys, the
// earliest first, that expired at or before now, and returns how many it
// changed. The rows stay as expired keys.
func ClearExpiredAPIKeys(ctx context.Context, q Querier, now int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE api_keys SET key_enc = NULL
		  WHERE id IN (SELECT id FROM api_keys
		                WHERE key_enc IS NOT NULL AND expires_at <= ? ORDER BY expires_at LIMIT ?)`, now, limit)
}

// OldestAPIKeyEnd returns the earliest end of a key, the revocation or the
// expiry, among all keys, or nil when there are none.
func OldestAPIKeyEnd(ctx context.Context, q Querier) (*int64, error) {
	revoked, err := oldestAt(ctx, q,
		`SELECT revoked_at FROM api_keys WHERE revoked_at IS NOT NULL ORDER BY revoked_at LIMIT 1`)
	if err != nil {
		return nil, err
	}
	expired, err := oldestAt(ctx, q, `SELECT expires_at FROM api_keys ORDER BY expires_at LIMIT 1`)
	if err != nil || revoked == nil {
		return expired, err
	}
	if expired != nil && *expired < *revoked {
		return expired, nil
	}
	return revoked, nil
}

// DeleteEndedAPIKeys deletes at most limit keys that were revoked or expired
// at or before cutoff, with their scopes, and returns how many it deleted.
func DeleteEndedAPIKeys(ctx context.Context, q Querier, cutoff int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`DELETE FROM api_keys WHERE id IN (
		     SELECT id FROM (SELECT id FROM api_keys WHERE expires_at <= ?1
		                     UNION
		                     SELECT id FROM api_keys WHERE revoked_at <= ?1)
		      LIMIT ?2)`, cutoff, limit)
}

// ListAPIKeysByMACs returns the keys whose key_mac is one of macs.
func ListAPIKeysByMACs(ctx context.Context, q Querier, macs []string) ([]APIKey, error) {
	if len(macs) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?, ", len(macs)-1) + "?"
	args := make([]any, len(macs))
	for i, m := range macs {
		args[i] = m
	}
	return queryRows(ctx, q, scanAPIKey,
		`SELECT `+apiKeyColumns+` FROM api_keys WHERE key_mac IN (`+placeholders+`)`, args...)
}

// SetAPIKeyEncrypted stores enc as the encrypted value of the key with id.
func SetAPIKeyEncrypted(ctx context.Context, q Querier, id int64, enc []byte) error {
	_, err := q.ExecContext(ctx, `UPDATE api_keys SET key_enc = ? WHERE id = ?`, enc, id)
	return err
}

// RewrapAPIKey replaces the encrypted full key and the MAC of the key with
// id. The row_version does not change.
func RewrapAPIKey(ctx context.Context, q Querier, id int64, enc []byte, mac string) error {
	_, err := q.ExecContext(ctx, `UPDATE api_keys SET key_enc = ?, key_mac = ? WHERE id = ?`, enc, mac, id)
	return err
}

// ListAPIKeyEncryptedNotOf returns, in id order, up to limit encrypted full
// keys whose first 4 bytes (the key generation) are not head.
func ListAPIKeyEncryptedNotOf(ctx context.Context, q Querier, head []byte, limit int) ([]SealedValue, error) {
	return queryRows(ctx, q, scanSealedValue,
		`SELECT id, key_enc FROM api_keys WHERE key_enc IS NOT NULL AND substr(key_enc, 1, 4) <> ?
		 ORDER BY id LIMIT ?`, head, limit)
}

// TouchAPIKey records at as the last use of the key with id unless a use
// after notBefore is recorded already, and reports whether it wrote. The
// row_version does not change.
func TouchAPIKey(ctx context.Context, q Querier, id, at, notBefore int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE api_keys SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at <= ?)`,
		at, id, notBefore)
	return n == 1, err
}

// SaveAPIKey writes the name and the expiry of k, adds 1 to row_version
// and replaces the scopes with scopes. It reports false, changing nothing,
// when the row_version of the row is no longer k.RowVersion; on success
// k.RowVersion holds the new value.
func SaveAPIKey(ctx context.Context, q Querier, k *APIKey, scopes []string) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE api_keys SET name = ?, expires_at = ?, row_version = row_version + 1
		 WHERE id = ? AND row_version = ?`, k.Name, k.ExpiresAt, k.ID, k.RowVersion)
	if err != nil || n != 1 {
		return false, err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM api_key_scopes WHERE api_key_id = ?`, k.ID); err != nil {
		return false, err
	}
	for _, s := range scopes {
		if err := AddAPIKeyScope(ctx, q, k.ID, s); err != nil {
			return false, err
		}
	}
	k.RowVersion++
	return true, nil
}

// RevokeAPIKey sets revoked_at of the key with id to at, drops its encrypted
// value and adds 1 to row_version. It reports false, changing nothing, when
// the key is revoked already.
func RevokeAPIKey(ctx context.Context, q Querier, id, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE api_keys SET revoked_at = ?, key_enc = NULL, row_version = row_version + 1
		 WHERE id = ? AND revoked_at IS NULL`, at, id)
	return n == 1, err
}

// ListActiveAPIKeys returns the keys that are neither revoked nor expired
// at now, of the user with userID or, when userID is 0, of every user,
// ordered by id.
func ListActiveAPIKeys(ctx context.Context, q Querier, userID, now int64) ([]APIKey, error) {
	return queryRows(ctx, q, scanAPIKey,
		`SELECT `+apiKeyColumns+` FROM api_keys
		  WHERE revoked_at IS NULL AND expires_at > ?1 AND (?2 = 0 OR user_id = ?2) ORDER BY id`, now, userID)
}

// APIKeyFilter selects the keys of ListAPIKeys and CountAPIKeys.
type APIKeyFilter struct {
	// UserID keeps the keys of that user; 0 keeps the keys of every user.
	UserID int64
}

// where returns the WHERE clause of f and its arguments.
func (f APIKeyFilter) where() (string, []any) {
	if f.UserID == 0 {
		return `1 = 1`, nil
	}
	return `user_id = ?`, []any{f.UserID}
}

// ListAPIKeys returns at most limit keys selected by f whose id is less
// than beforeID (any id when beforeID is 0), the newest (highest id) first.
func ListAPIKeys(ctx context.Context, q Querier, f APIKeyFilter, beforeID int64, limit int) ([]APIKey, error) {
	clause, args := f.where()
	args = append(args, beforeID, beforeID, limit)
	return queryRows(ctx, q, scanAPIKey,
		`SELECT `+apiKeyColumns+` FROM api_keys WHERE `+clause+` AND (? = 0 OR id < ?)
		  ORDER BY id DESC LIMIT ?`, args...)
}

// CountAPIKeys returns the number of keys selected by f.
func CountAPIKeys(ctx context.Context, q Querier, f APIKeyFilter) (int64, error) {
	clause, args := f.where()
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM api_keys WHERE `+clause, args...).Scan(&n)
	return n, err
}

// DeleteUserAPIKeys removes every key of the user and their scopes.
func DeleteUserAPIKeys(ctx context.Context, q Querier, userID int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM api_keys WHERE user_id = ?`, userID)
	return err
}
