package models

import "context"

// UserE2EKey is one row of user_e2e_keys: the end-to-end encryption key of a
// user. The wrapped columns are nil once the key is revoked; the public key
// stays.
type UserE2EKey struct {
	ID                 int64
	UserID             int64
	Version            int64
	UMKByPassphrase    []byte
	UMKByRecovery      []byte
	ECDHPrivateWrapped []byte
	PassphraseKDF      string // JSON
	ECDHPublicKey      []byte // 65 bytes, uncompressed P-256 point
	CreatedAt          int64
	UpdatedAt          int64
	RevokedAt          *int64
}

const userE2EKeyColumns = `id, user_id, version, umk_by_passphrase, umk_by_recovery,
	ecdh_private_wrapped, passphrase_kdf, ecdh_public_key, created_at, updated_at, revoked_at`

func scanUserE2EKey(r rowScanner) (UserE2EKey, error) {
	var k UserE2EKey
	err := r.Scan(&k.ID, &k.UserID, &k.Version, &k.UMKByPassphrase, &k.UMKByRecovery,
		&k.ECDHPrivateWrapped, &k.PassphraseKDF, &k.ECDHPublicKey, &k.CreatedAt, &k.UpdatedAt,
		&k.RevokedAt)
	return k, err
}

// InsertUserE2EKey adds k and sets k.ID and k.Version.
func InsertUserE2EKey(ctx context.Context, q Querier, k *UserE2EKey) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO user_e2e_keys (user_id, umk_by_passphrase, umk_by_recovery, ecdh_private_wrapped,
		     passphrase_kdf, ecdh_public_key, created_at, updated_at, revoked_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.UserID, k.UMKByPassphrase, k.UMKByRecovery, k.ECDHPrivateWrapped, k.PassphraseKDF,
		k.ECDHPublicKey, k.CreatedAt, k.UpdatedAt, k.RevokedAt)
	if err != nil {
		return err
	}
	k.ID, k.Version = id, 1
	return nil
}

// GetUserE2EKey returns the key with id, or sql.ErrNoRows.
func GetUserE2EKey(ctx context.Context, q Querier, id int64) (UserE2EKey, error) {
	return scanUserE2EKey(q.QueryRowContext(ctx,
		`SELECT `+userE2EKeyColumns+` FROM user_e2e_keys WHERE id = ?`, id))
}

// GetActiveUserE2EKey returns the key of the user that is not revoked, or
// sql.ErrNoRows.
func GetActiveUserE2EKey(ctx context.Context, q Querier, userID int64) (UserE2EKey, error) {
	return scanUserE2EKey(q.QueryRowContext(ctx,
		`SELECT `+userE2EKeyColumns+` FROM user_e2e_keys WHERE user_id = ? AND revoked_at IS NULL`, userID))
}

// RevokeUserE2EKeys revokes the active key of the user at at and drops its
// wrapped columns.
func RevokeUserE2EKeys(ctx context.Context, q Querier, userID, at int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE user_e2e_keys
		    SET revoked_at = ?, updated_at = ?, umk_by_passphrase = NULL, umk_by_recovery = NULL,
		        ecdh_private_wrapped = NULL
		  WHERE user_id = ? AND revoked_at IS NULL`, at, at, userID)
	return err
}

// DeleteUnusedRevokedUserE2EKeys removes the revoked keys of the user that
// no file and no upload session points to.
func DeleteUnusedRevokedUserE2EKeys(ctx context.Context, q Querier, userID int64) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM user_e2e_keys
		  WHERE user_id = ? AND revoked_at IS NOT NULL
		    AND NOT EXISTS (SELECT 1 FROM files WHERE e2e_user_key_id = user_e2e_keys.id)
		    AND NOT EXISTS (SELECT 1 FROM upload_sessions WHERE e2e_user_key_id = user_e2e_keys.id)`, userID)
	return err
}

// ListUsersWithActiveE2EKey returns the ids of the users among userIDs that
// have a key that is not revoked, ordered by id.
func ListUsersWithActiveE2EKey(ctx context.Context, q Querier, userIDs []int64) ([]int64, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	return queryIDs(ctx, q,
		`SELECT user_id FROM user_e2e_keys
		  WHERE user_id IN (SELECT value FROM json_each(?)) AND revoked_at IS NULL ORDER BY user_id`,
		int64sJSON(userIDs))
}

// UpdateUserE2EKey writes the passphrase and recovery columns of k at at
// when the active key is still at k.Version, and then advances k.Version.
// It reports whether the row was written.
func UpdateUserE2EKey(ctx context.Context, q Querier, k *UserE2EKey, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE user_e2e_keys
		    SET passphrase_kdf = ?, umk_by_passphrase = ?, umk_by_recovery = ?, version = version + 1,
		        updated_at = ?
		  WHERE id = ? AND version = ? AND revoked_at IS NULL`,
		k.PassphraseKDF, k.UMKByPassphrase, k.UMKByRecovery, at, k.ID, k.Version)
	if err != nil || n == 0 {
		return false, err
	}
	k.Version++
	k.UpdatedAt = at
	return true, nil
}

// ListActiveUserE2EKeys returns the keys that are not revoked of the users
// among userIDs, ordered by user id.
func ListActiveUserE2EKeys(ctx context.Context, q Querier, userIDs []int64) ([]UserE2EKey, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanUserE2EKey,
		`SELECT `+userE2EKeyColumns+` FROM user_e2e_keys
		  WHERE user_id IN (SELECT value FROM json_each(?)) AND revoked_at IS NULL ORDER BY user_id`,
		int64sJSON(userIDs))
}
